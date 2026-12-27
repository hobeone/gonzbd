package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

// baselineOpts configures a pre-sweep baseline run.
type baselineOpts struct {
	parallel  int
	gcflags   string
	jobs      int
	testProcs int
}

type cliFlags struct {
	verbose, quiet              bool
	check, checkAll             bool
	baseline, baselineAll       bool
	affected                    string
	skipRunfilter, skipBaseline bool
	chunk                       string
	parallel, jobs, testProcs   int
}

func validateFlags(f cliFlags) error {
	if f.verbose && f.quiet {
		return errors.New("-v and -q contradict each other; pass one")
	}
	if f.parallel < 0 {
		return errors.New("-parallel must not be negative")
	}
	if f.jobs < 0 {
		return errors.New("-jobs must not be negative")
	}
	if f.testProcs < 0 {
		return errors.New("-test-procs must not be negative")
	}

	var modes []string
	if f.affected != "" {
		modes = append(modes, "-affected")
	}
	if f.checkAll {
		modes = append(modes, "-check-all")
	}
	if f.check {
		modes = append(modes, "-check")
	}
	if f.baselineAll {
		modes = append(modes, "-baseline-all")
	}
	if f.baseline {
		modes = append(modes, "-baseline")
	}
	if len(modes) > 1 {
		return fmt.Errorf("%s cannot be combined", strings.Join(modes, " and "))
	}

	isBaseline := f.baseline || f.baselineAll
	if !isBaseline && (f.jobs > 0 || f.testProcs > 0) {
		return errors.New("-jobs and -test-procs apply only to -baseline and -baseline-all")
	}
	if len(modes) == 1 {
		if f.verbose || f.quiet || f.chunk != "" || f.skipBaseline || f.skipRunfilter {
			return fmt.Errorf("%s cannot be combined with -v, -q, -chunk, -skip-baseline, or -skip-runfilter", modes[0])
		}
	}
	return nil
}

type parsedBaselineSpec struct {
	display string
	spec    *spec
}

type baselinePkgKey struct {
	pkg  string
	tags string
}

type baselineCase struct {
	run     string
	timeout time.Duration
	specs   []string
}

type baselineGroup struct {
	key   baselinePkgKey
	cases []baselineCase
}

// planBaselineGroups groups parsed specs by (pkg, tags) and deduplicates the
// effective baseline -run filters within each group. When multiple specs share
// the same (pkg, tags, run) with different timeouts, the tightest timeout wins
// so a passing baseline proves every spec's deadline holds.
//
// Specs whose pkg contains "..." cannot be compiled with `go test -c -o` and
// are returned separately in patternSpecs to run through `go test`.
func planBaselineGroups(root string, specs []parsedBaselineSpec) (groups []baselineGroup, patternSpecs []parsedBaselineSpec) {
	byKey := make(map[baselinePkgKey][]parsedBaselineSpec)
	for _, ps := range specs {
		if strings.Contains(ps.spec.pkg, "...") {
			patternSpecs = append(patternSpecs, ps)
			continue
		}
		k := baselinePkgKey{pkg: ps.spec.pkg, tags: ps.spec.tags}
		byKey[k] = append(byKey[k], ps)
	}

	keys := make([]baselinePkgKey, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b baselinePkgKey) int {
		if c := strings.Compare(a.pkg, b.pkg); c != 0 {
			return c
		}
		return strings.Compare(a.tags, b.tags)
	})

	// List declared tests per (pkg, tags) so baselineRuns can skip per-mutation
	// overrides already covered by a spec's top-level run filter.
	listedByKey := make(map[baselinePkgKey][]string, len(keys))
	for _, k := range keys {
		if l, err := listTests(root, &spec{pkg: k.pkg, tags: k.tags}); err == nil {
			listedByKey[k] = l
		}
	}

	groups = make([]baselineGroup, 0, len(keys))
	for _, k := range keys {
		listed := listedByKey[k]
		caseIdx := make(map[string]int)
		var cases []baselineCase
		for _, ps := range byKey[k] {
			to := ps.spec.testTimeout()
			for _, r := range ps.spec.baselineRuns(ps.spec.mutations, listed) {
				if idx, ok := caseIdx[r]; ok {
					if to < cases[idx].timeout {
						cases[idx].timeout = to
					}
					if !slices.Contains(cases[idx].specs, ps.display) {
						cases[idx].specs = append(cases[idx].specs, ps.display)
					}
				} else {
					caseIdx[r] = len(cases)
					cases = append(cases, baselineCase{
						run:     r,
						timeout: to,
						specs:   []string{ps.display},
					})
				}
			}
		}
		groups = append(groups, baselineGroup{key: k, cases: cases})
	}
	return groups, patternSpecs
}

// compileTestArgs builds the `go test -c` argv that compiles one package's test
// binary under the exact tags and -gcflags the mutation workers will use.
func compileTestArgs(key baselinePkgKey, binPath, gcflags string) []string {
	args := []string{"test", "-c", "-vet=off"}
	if key.tags != "" {
		args = append(args, "-tags="+key.tags)
	}
	if gcflags != "" {
		args = append(args, "-gcflags="+gcflags)
	}
	args = append(args, "-o", binPath, key.pkg)
	return args
}

// testBinaryArgs builds the flags for executing a compiled Go test binary
// directly, matching `go test`: -test.paniconexit0 (so os.Exit(0) during a test
// fails instead of passing silently), -test.count=1, -test.timeout, optional
// -test.run, and optional -test.parallel.
func testBinaryArgs(run string, timeout time.Duration, parallel int) []string {
	args := []string{"-test.paniconexit0", "-test.count=1", "-test.timeout=" + timeout.String()}
	if run != "" {
		args = append(args, "-test.run="+run)
	}
	if parallel > 0 {
		args = append(args, "-test.parallel="+strconv.Itoa(parallel))
	}
	return args
}

// baselineTestEnv constructs the child environment for a compiled test binary:
// GONZBD_TEST_WAIT=3s (via testEnv), GOROOT/bin prepended to PATH and PWD set
// to pkgDir (matching `go test`), GOROOT set to the active toolchain root
// (matching Go's GOTOOLCHAIN switcher so a stale GOROOT exported by the caller
// cannot poison subprocess `go` invocations), and GOMAXPROCS overridden when
// testProcs > 0.
func baselineTestEnv(testProcs int, goroot, pkgDir string) []string {
	env := testEnv()
	gorootBin := ""
	if goroot != "" {
		gorootBin = filepath.Join(goroot, "bin")
	}

	out := make([]string, 0, len(env)+4)
	var origPath string
	hasPath := false
	for _, kv := range env {
		switch {
		case testProcs > 0 && strings.HasPrefix(kv, "GOMAXPROCS="):
			continue
		case pkgDir != "" && strings.HasPrefix(kv, "PWD="):
			continue
		case goroot != "" && strings.HasPrefix(kv, "GOROOT="):
			continue
		case gorootBin != "" && strings.HasPrefix(kv, "PATH="):
			origPath = strings.TrimPrefix(kv, "PATH=")
			hasPath = true
			continue
		}
		out = append(out, kv)
	}
	if goroot != "" {
		out = append(out, "GOROOT="+goroot)
	}
	if gorootBin != "" {
		if hasPath && origPath != "" {
			out = append(out, "PATH="+gorootBin+string(os.PathListSeparator)+origPath)
		} else {
			out = append(out, "PATH="+gorootBin)
		}
	}
	if pkgDir != "" {
		out = append(out, "PWD="+pkgDir)
	}
	if testProcs > 0 {
		out = append(out, "GOMAXPROCS="+strconv.Itoa(testProcs))
	}
	return out
}

func resolveGoRoot(ctx context.Context, root string) string {
	cmd := exec.CommandContext(ctx, "go", "env", "GOROOT")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func resolvePkgDir(ctx context.Context, root string, key baselinePkgKey) (string, error) {
	if key.pkg == "." || strings.HasPrefix(key.pkg, "./") {
		return filepath.Join(root, filepath.FromSlash(key.pkg)), nil
	}
	args := []string{"list", "-f", "{{.Dir}}"}
	if key.tags != "" {
		args = append(args, "-tags="+key.tags)
	}
	args = append(args, key.pkg)
	cmd := exec.CommandContext(ctx, "go", args...) //nolint:gosec // G204: pkg/tags come from the operator's own spec
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("resolve package dir for %s: %w", key.pkg, err)
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return "", fmt.Errorf("resolve package dir for %s: empty output", key.pkg)
	}
	return dir, nil
}

// Minimum WaitDelay and outer-deadline slack matching cmd/go's scaling
// (WaitDelay = max(5s, timeout/10), outer slack = max(1m, WaitDelay)).
// Package-level vars so tests can exercise both guards without waiting minutes.
var (
	baselineMinWaitDelay  = 5 * time.Second
	baselineMinOuterSlack = time.Minute
)

func baselineWaitDelayFor(timeout time.Duration) time.Duration {
	return max(baselineMinWaitDelay, timeout/10)
}

func baselineOuterSlackFor(timeout time.Duration) time.Duration {
	return max(baselineMinOuterSlack, baselineWaitDelayFor(timeout))
}

// formatGoCommand renders a pasteable `go` command line with env assignments
// (GONZBD_TEST_WAIT and optional GOMAXPROCS) and single-quoting around
// arguments containing whitespace or shell metacharacters.
func formatGoCommand(testProcs int, args []string) string {
	var parts []string
	waitVal := os.Getenv(testWaitEnv)
	if waitVal == "" {
		waitVal = defaultTestWait
	}
	parts = append(parts, testWaitEnv+"="+shellQuote(waitVal))
	if testProcs > 0 {
		parts = append(parts, "GOMAXPROCS="+strconv.Itoa(testProcs))
	}
	parts = append(parts, "go")
	for _, a := range args {
		parts = append(parts, shellQuote(a))
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	for i := range len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '/' || c == '=' || c == ':' || c == '+' || c == ',' {
			continue
		}
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}

// runBaselineCmd executes a command for runBaseline. Package-level var seam so
// tests can inject a launch failure without breaking real `go test -c`.
var runBaselineCmd = runCommand

func runCommand(ctx context.Context, dir string, env []string, name string, args []string, waitDelay time.Duration) (output string, exitCode int, launchErr error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: binary and args are constructed from operator specs
	cmd.Dir = dir
	cmd.Env = env
	if waitDelay > 0 {
		cmd.WaitDelay = waitDelay
	}
	cmd.Cancel = func() error {
		return cmd.Process.Signal(syscall.SIGQUIT)
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if errors.Is(err, exec.ErrWaitDelay) {
			return string(out) + "\nwait delay expired (leaked child process holding output pipe open)\n", 1, nil
		}
		ee, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			return string(out), 0, err
		}
		outStr := string(out)
		if !ee.Exited() {
			outStr += "\n" + ee.Error() + "\n"
		}
		return outStr, ee.ExitCode(), nil
	}
	return string(out), 0, nil
}

type baselineFailure struct {
	label     string
	kind      string // "LAUNCH", "BUILD", "NO TESTS", "FAILED"
	cmd       string
	out       string
	launchErr error
}

// runBaseline verifies the unmutated baseline for every spec in display/actual:
// each unique (pkg, tags) is compiled once with `go test -c` under the exact
// worker -gcflags, and the compiled test binary is executed once per distinct
// run filter (using the tightest spec timeout for each filter) under
// GONZBD_TEST_WAIT=3s, GOROOT set, GOROOT/bin on PATH, PWD set to the package
// dir, -test.paniconexit0, and opts.testProcs for GOMAXPROCS.
func runBaseline(root string, display, actual []string, opts baselineOpts) int {
	start := time.Now()
	release, err := acquireRunLock(root)
	if err != nil {
		return fail("%v", err)
	}
	defer release()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	parsed := make([]parsedBaselineSpec, 0, len(actual))
	for i, specPath := range actual {
		sp, err := parseSpec(specPath)
		if err != nil {
			return fail("%s: %v", display[i], err)
		}
		sp.parallel = opts.parallel
		sp.gcflags = opts.gcflags
		parsed = append(parsed, parsedBaselineSpec{display: display[i], spec: sp})
	}

	groups, patternSpecs := planBaselineGroups(root, parsed)

	tmpDir, err := os.MkdirTemp("", "mutate-baseline-*")
	if err != nil {
		return fail("create baseline temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }() //nolint:errcheck // best-effort temp cleanup

	goroot := resolveGoRoot(ctx, root)

	jobs := opts.jobs
	if jobs <= 0 {
		jobs = runtime.GOMAXPROCS(0)
	}
	compileWorkers := max(min(jobs, 8), 1)

	type compiledGroup struct {
		group   baselineGroup
		binPath string
		pkgDir  string
		failure *baselineFailure
	}

	compiled := make([]compiledGroup, len(groups))
	if len(groups) > 0 {
		sem := make(chan struct{}, compileWorkers)
		done := make(chan struct{}, len(groups))
		for i, g := range groups {
			go func(idx int, g baselineGroup) {
				sem <- struct{}{}
				defer func() {
					<-sem
					done <- struct{}{}
				}()
				binPath := filepath.Join(tmpDir, fmt.Sprintf("pkg-%d.test", idx))
				args := compileTestArgs(g.key, binPath, opts.gcflags)
				out, code, launchErr := runCommand(ctx, root, os.Environ(), "go", args, baselineMinWaitDelay)
				cmdStr := formatGoCommand(0, args)
				if launchErr != nil {
					compiled[idx] = compiledGroup{group: g, failure: &baselineFailure{
						label: g.key.pkg, kind: "LAUNCH", cmd: cmdStr, out: out, launchErr: launchErr,
					}}
					return
				}
				if code != 0 {
					compiled[idx] = compiledGroup{group: g, failure: &baselineFailure{
						label: g.key.pkg, kind: "BUILD", cmd: cmdStr, out: out,
					}}
					return
				}
				if _, statErr := os.Stat(binPath); statErr != nil {
					// `go test -c` exits 0 without writing a binary when a
					// package has no *_test.go files.
					compiled[idx] = compiledGroup{group: g, failure: &baselineFailure{
						label: g.key.pkg, kind: "NO TESTS", cmd: cmdStr, out: out,
					}}
					return
				}
				pkgDir, dirErr := resolvePkgDir(ctx, root, g.key)
				if dirErr != nil {
					compiled[idx] = compiledGroup{group: g, failure: &baselineFailure{
						label: g.key.pkg, kind: "LAUNCH", cmd: cmdStr, launchErr: dirErr,
					}}
					return
				}
				compiled[idx] = compiledGroup{group: g, binPath: binPath, pkgDir: pkgDir}
			}(i, g)
		}
		for range groups {
			<-done
		}
	}

	type runItem struct {
		label   string
		pkgDir  string
		binPath string
		args    []string
		timeout time.Duration
		repro   string
	}
	var failures []baselineFailure
	var runItems []runItem
	for _, cg := range compiled {
		if cg.failure != nil {
			failures = append(failures, *cg.failure)
			continue
		}
		for _, c := range cg.group.cases {
			equiv := spec{
				pkg:      cg.group.key.pkg,
				tags:     cg.group.key.tags,
				run:      c.run,
				timeout:  c.timeout,
				parallel: opts.parallel,
				gcflags:  opts.gcflags,
			}
			runItems = append(runItems, runItem{
				label:   fmt.Sprintf("%s (%s)", strings.Join(c.specs, ", "), cg.group.key.pkg),
				pkgDir:  cg.pkgDir,
				binPath: cg.binPath,
				args:    testBinaryArgs(c.run, c.timeout, opts.parallel),
				timeout: c.timeout,
				repro:   formatGoCommand(opts.testProcs, testArgs(&equiv)),
			})
		}
	}

	// Execute all compiled test binary invocations concurrently.
	if len(runItems) > 0 {
		itemFails := make([]*baselineFailure, len(runItems))
		sem := make(chan struct{}, jobs)
		done := make(chan struct{}, len(runItems))
		for i, item := range runItems {
			go func(idx int, item runItem) {
				sem <- struct{}{}
				defer func() {
					<-sem
					done <- struct{}{}
				}()
				waitDelay := baselineWaitDelayFor(item.timeout)
				outerBudget := item.timeout + baselineOuterSlackFor(item.timeout)
				runCtx, cancel := context.WithTimeout(ctx, outerBudget)
				defer cancel()
				env := baselineTestEnv(opts.testProcs, goroot, item.pkgDir)
				out, code, launchErr := runBaselineCmd(runCtx, item.pkgDir, env, item.binPath, item.args, waitDelay)
				switch {
				case runCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil:
					itemFails[idx] = &baselineFailure{
						label: item.label,
						kind:  "FAILED",
						cmd:   item.repro,
						out:   out + fmt.Sprintf("\nouter baseline deadline exceeded after %s\n", outerBudget),
					}
				case launchErr != nil:
					itemFails[idx] = &baselineFailure{
						label: item.label, kind: "LAUNCH", cmd: item.repro, out: out, launchErr: launchErr,
					}
				case code != 0:
					itemFails[idx] = &baselineFailure{
						label: item.label, kind: "FAILED", cmd: item.repro, out: out,
					}
				case ranNothing(out):
					itemFails[idx] = &baselineFailure{
						label: item.label, kind: "NO TESTS", cmd: item.repro, out: out,
					}
				}
			}(i, item)
		}
		for range runItems {
			<-done
		}
		for _, f := range itemFails {
			if f != nil {
				failures = append(failures, *f)
			}
		}
	}

	// Pattern packages ("...") fall back to `go test` directly.
	var patRuns atomic.Int64
	if len(patternSpecs) > 0 {
		patFails := make([][]baselineFailure, len(patternSpecs))
		patEnv := baselineTestEnv(opts.testProcs, goroot, "")
		sem := make(chan struct{}, min(jobs, 4))
		done := make(chan struct{}, len(patternSpecs))
		for i, ps := range patternSpecs {
			go func(idx int, ps parsedBaselineSpec) {
				sem <- struct{}{}
				defer func() {
					<-sem
					done <- struct{}{}
				}()
				var listed []string
				if l, lerr := listTests(root, ps.spec); lerr == nil {
					listed = l
				}
				for _, r := range ps.spec.baselineRuns(ps.spec.mutations, listed) {
					patRuns.Add(1)
					baseSpec := *ps.spec
					baseSpec.run = r
					args := testArgs(&baseSpec)
					waitDelay := baselineWaitDelayFor(baseSpec.testTimeout())
					out, code, launchErr := runCommand(ctx, root, patEnv, "go", args, waitDelay)
					cmdStr := formatGoCommand(opts.testProcs, args)
					switch {
					case launchErr != nil:
						patFails[idx] = append(patFails[idx], baselineFailure{
							label: ps.display, kind: "LAUNCH", cmd: cmdStr, out: out, launchErr: launchErr,
						})
					case code != 0:
						patFails[idx] = append(patFails[idx], baselineFailure{
							label: ps.display, kind: "FAILED", cmd: cmdStr, out: out,
						})
					case ranNothing(out):
						patFails[idx] = append(patFails[idx], baselineFailure{
							label: ps.display, kind: "NO TESTS", cmd: cmdStr, out: out,
						})
					}
				}
			}(i, ps)
		}
		for range patternSpecs {
			<-done
		}
		for _, fs := range patFails {
			failures = append(failures, fs...)
		}
	}

	if ctx.Err() != nil {
		return fail("baseline interrupted")
	}

	if len(failures) > 0 {
		hasLaunch := false
		for _, f := range failures {
			switch f.kind {
			case "LAUNCH":
				hasLaunch = true
				fmt.Fprintf(os.Stderr, "\nBASELINE LAUNCH ERROR — %s: %v\ncommand: %s\n", f.label, f.launchErr, f.cmd)
			case "BUILD":
				fmt.Fprintf(os.Stderr, "\nBASELINE FAILED (build) — %s.\ncommand: %s\n\n%s\n", f.label, f.cmd, indent(f.out))
			case "NO TESTS":
				fmt.Fprintf(os.Stderr, "\nBASELINE RAN NO TESTS — %s.\ncommand: %s\n\n%s\n", f.label, f.cmd, indent(f.out))
			default:
				fmt.Fprintf(os.Stderr, "\nBASELINE FAILED — %s.\ncommand: %s\n\n%s\n", f.label, f.cmd, indent(f.out))
				if d, ok := timedOut(f.out); ok {
					fmt.Fprintf(os.Stderr, "\nthe unmutated test ran out of time (-timeout %s). If it needs that\n"+
						"long, give the spec a `timeout` line; one that sets none gets %s.\n", d, defaultTestTimeout)
				}
			}
		}
		if hasLaunch {
			return 2
		}
		return 1
	}

	fmt.Printf("baseline: %d spec(s) verified (%d package build(s), %d filter run(s)) in %.2fs\n",
		len(parsed), len(groups), len(runItems)+int(patRuns.Load()), time.Since(start).Seconds())
	return 0
}
