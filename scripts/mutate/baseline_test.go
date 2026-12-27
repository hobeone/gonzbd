package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestBaseline_ValidateFlags(t *testing.T) {
	t.Parallel()

	bad := []struct {
		name string
		f    cliFlags
		want string
	}{
		{"v and q", cliFlags{verbose: true, quiet: true}, "-v and -q"},
		{"negative parallel", cliFlags{parallel: -1}, "-parallel"},
		{"negative jobs", cliFlags{baseline: true, jobs: -1}, "-jobs"},
		{"negative test-procs", cliFlags{baseline: true, testProcs: -1}, "-test-procs"},
		{"check and baseline", cliFlags{check: true, baseline: true}, "cannot be combined"},
		{"check-all and baseline-all", cliFlags{checkAll: true, baselineAll: true}, "cannot be combined"},
		{"affected and baseline", cliFlags{affected: "HEAD", baseline: true}, "cannot be combined"},
		{"jobs outside baseline", cliFlags{jobs: 4}, "apply only to -baseline"},
		{"test-procs outside baseline", cliFlags{testProcs: 2}, "apply only to -baseline"},
		{"baseline with skip-baseline", cliFlags{baseline: true, skipBaseline: true}, "cannot be combined with"},
		{"baseline with chunk", cliFlags{baseline: true, chunk: "1/2"}, "cannot be combined with"},
		{"baseline with quiet", cliFlags{baseline: true, quiet: true}, "cannot be combined with"},
		{"check with skip-runfilter", cliFlags{check: true, skipRunfilter: true}, "cannot be combined with"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := validateFlags(tc.f)
			if err == nil {
				t.Fatalf("validateFlags(%+v) = nil, want error containing %q", tc.f, tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("validateFlags error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}

	good := []cliFlags{
		{verbose: true, parallel: 4, chunk: "1/2", skipBaseline: true, skipRunfilter: true},
		{baseline: true, parallel: 4, jobs: 8, testProcs: 2},
		{baselineAll: true, parallel: 4, jobs: 8, testProcs: 2},
		{checkAll: true},
		{affected: "HEAD"},
	}
	for _, f := range good {
		if err := validateFlags(f); err != nil {
			t.Errorf("validateFlags(%+v) = %v, want nil", f, err)
		}
	}
}

func TestBaseline_PlanGroups(t *testing.T) {
	t.Parallel()

	root := mustModule(t, "func TestA1(t *testing.T) {}\nfunc TestA2(t *testing.T) {}\n")
	specs := []parsedBaselineSpec{
		{display: "long.spec", spec: &spec{pkg: ".", run: "^TestA1$", timeout: 10 * time.Minute}},
		{display: "tight.spec", spec: &spec{pkg: ".", run: "^TestA1$", timeout: 8 * time.Second}},
		{display: "submut.spec", spec: &spec{
			pkg:       ".",
			run:       "^TestA1$",
			mutations: []mutation{{name: "m", run: "TestA2/sub"}},
		}},
		{display: "tagged.spec", spec: &spec{pkg: ".", tags: "integration", run: "^TestA2$"}},
		{display: "pattern.spec", spec: &spec{pkg: "./...", run: "^TestA1$"}},
	}

	groups, patternSpecs := planBaselineGroups(root, specs)
	if len(patternSpecs) != 1 || patternSpecs[0].display != "pattern.spec" {
		t.Fatalf("patternSpecs = %+v, want [pattern.spec]", patternSpecs)
	}
	if len(groups) != 2 {
		t.Fatalf("len(groups) = %d, want 2 (untagged and integration): %+v", len(groups), groups)
	}

	untagged := groups[0]
	if untagged.key != (baselinePkgKey{pkg: ".", tags: ""}) {
		t.Fatalf("groups[0].key = %+v, want {pkg:. tags:''}", untagged.key)
	}
	if len(untagged.cases) != 2 {
		t.Fatalf("untagged.cases = %+v, want 2 (^TestA1$ and TestA2/sub)", untagged.cases)
	}
	if untagged.cases[0].run != "^TestA1$" || untagged.cases[0].timeout != 8*time.Second {
		t.Errorf("cases[0] = %+v, want run=^TestA1$ timeout=8s (tightest wins)", untagged.cases[0])
	}
	if untagged.cases[1].run != "TestA2/sub" {
		t.Errorf("cases[1] = %+v, want per-mutation subtest run TestA2/sub", untagged.cases[1])
	}
	if groups[1].key != (baselinePkgKey{pkg: ".", tags: "integration"}) {
		t.Errorf("groups[1].key = %+v, want integration group", groups[1].key)
	}
}

func TestBaseline_ArgsAndEnv(t *testing.T) {
	cargs := compileTestArgs(baselinePkgKey{pkg: "./a/", tags: "integration"}, "/tmp/p.test", "-N -l")
	wantCompile := []string{"test", "-c", "-vet=off", "-tags=integration", "-gcflags=-N -l", "-o", "/tmp/p.test", "./a/"}
	if !slices.Equal(cargs, wantCompile) {
		t.Errorf("compileTestArgs = %v, want %v", cargs, wantCompile)
	}

	cargsPlain := compileTestArgs(baselinePkgKey{pkg: "./a/"}, "/tmp/p.test", "")
	wantCompilePlain := []string{"test", "-c", "-vet=off", "-o", "/tmp/p.test", "./a/"}
	if !slices.Equal(cargsPlain, wantCompilePlain) {
		t.Errorf("compileTestArgs(plain) = %v, want %v", cargsPlain, wantCompilePlain)
	}

	bargs := testBinaryArgs("^TestFoo$", 45*time.Second, 8)
	wantBin := []string{"-test.paniconexit0", "-test.count=1", "-test.timeout=45s", "-test.run=^TestFoo$", "-test.parallel=8"}
	if !slices.Equal(bargs, wantBin) {
		t.Errorf("testBinaryArgs = %v, want %v", bargs, wantBin)
	}

	bargsPlain := testBinaryArgs("", 3*time.Minute, 0)
	wantBinPlain := []string{"-test.paniconexit0", "-test.count=1", "-test.timeout=3m0s"}
	if !slices.Equal(bargsPlain, wantBinPlain) {
		t.Errorf("testBinaryArgs(plain) = %v, want %v", bargsPlain, wantBinPlain)
	}

	t.Setenv("GOROOT", "/stale/goroot")
	env := baselineTestEnv(2, "/custom/goroot", "/work/pkgdir")
	procsCount, pwdCount, pathCount, gorootCount := 0, 0, 0, 0
	hasWait := false
	wantBinPrefix := filepath.Join("/custom/goroot", "bin")
	for _, kv := range env {
		switch {
		case strings.HasPrefix(kv, "GOMAXPROCS="):
			procsCount++
			if kv != "GOMAXPROCS=2" {
				t.Errorf("GOMAXPROCS entry = %q, want GOMAXPROCS=2", kv)
			}
		case strings.HasPrefix(kv, "PWD="):
			pwdCount++
			if kv != "PWD=/work/pkgdir" {
				t.Errorf("PWD entry = %q, want PWD=/work/pkgdir", kv)
			}
		case strings.HasPrefix(kv, "GOROOT="):
			gorootCount++
			if kv != "GOROOT=/custom/goroot" {
				t.Errorf("GOROOT entry = %q, want GOROOT=/custom/goroot", kv)
			}
		case strings.HasPrefix(kv, "PATH="):
			pathCount++
			pathVal := strings.TrimPrefix(kv, "PATH=")
			if !strings.HasPrefix(pathVal, wantBinPrefix) {
				t.Errorf("PATH = %q, want prefix %q", pathVal, wantBinPrefix)
			}
		case strings.HasPrefix(kv, testWaitEnv+"="):
			hasWait = true
		}
	}
	if procsCount != 1 {
		t.Errorf("GOMAXPROCS entry count = %d, want 1", procsCount)
	}
	if pwdCount != 1 {
		t.Errorf("PWD entry count = %d, want 1", pwdCount)
	}
	if gorootCount != 1 {
		t.Errorf("GOROOT entry count = %d, want 1", gorootCount)
	}
	if pathCount != 1 {
		t.Errorf("PATH entry count = %d, want 1", pathCount)
	}
	if !hasWait {
		t.Errorf("baselineTestEnv missing %s", testWaitEnv)
	}

	// Verify cmd/go WaitDelay and outer-slack scaling.
	if got := baselineWaitDelayFor(3 * time.Minute); got != 18*time.Second {
		t.Errorf("baselineWaitDelayFor(3m) = %s, want 18s", got)
	}
	if got := baselineWaitDelayFor(10 * time.Second); got != 5*time.Second {
		t.Errorf("baselineWaitDelayFor(10s) = %s, want 5s minimum", got)
	}
	if got := baselineOuterSlackFor(3 * time.Minute); got != time.Minute {
		t.Errorf("baselineOuterSlackFor(3m) = %s, want 1m minimum", got)
	}
	if got := baselineOuterSlackFor(20 * time.Minute); got != 2*time.Minute {
		t.Errorf("baselineOuterSlackFor(20m) = %s, want 2m", got)
	}

	// Verify pasteable shell quoting of spaces and regex metacharacters.
	repro := formatGoCommand(2, []string{"test", "-gcflags=-N -l", "-run", "^(TestA|TestB)$", "./internal/app/"})
	if !strings.Contains(repro, "GOMAXPROCS=2") {
		t.Errorf("repro missing GOMAXPROCS=2: %s", repro)
	}
	if !strings.Contains(repro, "'-gcflags=-N -l'") {
		t.Errorf("repro did not quote -gcflags with space: %s", repro)
	}
	if !strings.Contains(repro, "'^(TestA|TestB)$'") {
		t.Errorf("repro did not quote regex filter: %s", repro)
	}
}

func TestBaseline_EndToEnd(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "go.mod"), "module baselinetest\n\ngo 1.24\n")
	if err := os.MkdirAll(filepath.Join(root, "a"), 0o750); err != nil {
		t.Fatalf("mkdir a: %v", err)
	}
	mustWrite(t, filepath.Join(root, "a", "a.go"), "package a\n\nfunc Val() int { return 1 }\n")
	mustWrite(t, filepath.Join(root, "a", "a_test.go"), `package a

import (
	"os"
	"runtime"
	"testing"
	"time"
)

func TestA1(t *testing.T) {
	if os.Getenv("GONZBD_TEST_WAIT") == "" {
		t.Fatal("GONZBD_TEST_WAIT not set")
	}
	if want := os.Getenv("WANT_PROCS"); want != "" {
		if runtime.GOMAXPROCS(0) != 1 {
			t.Fatalf("GOMAXPROCS = %d, want 1", runtime.GOMAXPROCS(0))
		}
	}
	if Val() != 1 {
		t.Fatal("unexpected Val")
	}
}

func TestA2(t *testing.T) {
	t.Run("present", func(t *testing.T) {})
}

func TestSlowTight(t *testing.T) {
	time.Sleep(150 * time.Millisecond)
}

func TestExitZero(t *testing.T) {
	os.Exit(0)
}

func TestAlwaysFails1(t *testing.T) {
	t.Fatal("boom-1")
}

func TestAlwaysFails2(t *testing.T) {
	t.Fatal("boom-2")
}
`)

	spec1 := filepath.Join(root, "s1.spec")
	spec2 := filepath.Join(root, "s2.spec")
	mustWrite(t, spec1, "pkg ./a/\nrun ^TestA1$\n[m]\nfile a/a.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")
	mustWrite(t, spec2, "pkg ./a/\nrun ^TestA2$\n[m]\nfile a/a.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")

	t.Run("compiles once, propagates GONZBD_TEST_WAIT and GOMAXPROCS, and passes", func(t *testing.T) {
		if prev, ok := os.LookupEnv(testWaitEnv); ok {
			_ = os.Unsetenv(testWaitEnv)
			t.Cleanup(func() { _ = os.Setenv(testWaitEnv, prev) })
		}
		if runtime.NumCPU() > 1 {
			t.Setenv("WANT_PROCS", "1")
		}
		var code int
		out, errOut := captureOutput(t, func() {
			code = runBaseline(root, []string{"s1.spec", "s2.spec"}, []string{spec1, spec2}, baselineOpts{
				parallel:  4,
				gcflags:   "-N -l",
				jobs:      2,
				testProcs: 1,
			})
		})
		if code != 0 {
			t.Fatalf("runBaseline = %d, want 0; out=%s err=%s", code, out, errOut)
		}
		if !strings.Contains(out, "2 spec(s) verified (1 package build(s), 2 filter run(s))") {
			t.Errorf("summary = %q, want 2 specs / 1 package build / 2 filter runs", out)
		}
	})

	t.Run("os.Exit(0) inside a test fails baseline via -test.paniconexit0", func(t *testing.T) {
		exitSpec := filepath.Join(root, "exit0.spec")
		mustWrite(t, exitSpec, "pkg ./a/\nrun ^TestExitZero$\n[m]\nfile a/a.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")
		var code int
		_, errOut := captureOutput(t, func() {
			code = runBaseline(root, []string{"exit0.spec"}, []string{exitSpec}, baselineOpts{gcflags: "-N -l"})
		})
		if code != 1 {
			t.Errorf("runBaseline(os.Exit(0)) = %d, want 1; err=%s", code, errOut)
		}
		if !strings.Contains(errOut, "BASELINE FAILED") {
			t.Errorf("stderr lacks BASELINE FAILED:\n%s", errOut)
		}
	})

	t.Run("per-mutation subtest missing fails with BASELINE RAN NO TESTS", func(t *testing.T) {
		subSpec := filepath.Join(root, "submut.spec")
		mustWrite(t, subSpec, "pkg ./a/\nrun ^TestA1$\n[m]\nfile a/a.go\nrun TestA2/missing_subtest\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")
		var code int
		_, errOut := captureOutput(t, func() {
			code = runBaseline(root, []string{"submut.spec"}, []string{subSpec}, baselineOpts{gcflags: "-N -l"})
		})
		if code != 1 {
			t.Errorf("runBaseline(missing per-mut subtest) = %d, want 1; err=%s", code, errOut)
		}
		if !strings.Contains(errOut, "BASELINE RAN NO TESTS") {
			t.Errorf("stderr lacks BASELINE RAN NO TESTS:\n%s", errOut)
		}
	})

	t.Run("sibling long timeout does not loosen tight spec timeout and prints timeout hint", func(t *testing.T) {
		longSpec := filepath.Join(root, "long.spec")
		tightSpec := filepath.Join(root, "tight.spec")
		mustWrite(t, longSpec, "pkg ./a/\nrun ^TestA1$\ntimeout 10m\n[m]\nfile a/a.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")
		mustWrite(t, tightSpec, "pkg ./a/\nrun ^TestSlowTight$\ntimeout 20ms\n[m]\nfile a/a.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")
		var code int
		_, errOut := captureOutput(t, func() {
			code = runBaseline(root, []string{"long.spec", "tight.spec"}, []string{longSpec, tightSpec}, baselineOpts{gcflags: "-N -l"})
		})
		if code != 1 {
			t.Errorf("runBaseline(tight timeout) = %d, want 1; err=%s", code, errOut)
		}
		if !strings.Contains(errOut, "BASELINE FAILED") {
			t.Errorf("stderr lacks BASELINE FAILED:\n%s", errOut)
		}
		if !strings.Contains(errOut, "go test -count=1") {
			t.Errorf("stderr should print reproducible go test command:\n%s", errOut)
		}
		if !strings.Contains(errOut, "give the spec a `timeout` line") {
			t.Errorf("stderr should print timeout hint:\n%s", errOut)
		}
	})

	t.Run("reports all failing specs rather than stopping at first", func(t *testing.T) {
		f1 := filepath.Join(root, "fail1.spec")
		f2 := filepath.Join(root, "fail2.spec")
		mustWrite(t, f1, "pkg ./a/\nrun ^TestAlwaysFails1$\n[m]\nfile a/a.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")
		mustWrite(t, f2, "pkg ./a/\nrun ^TestAlwaysFails2$\n[m]\nfile a/a.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")
		var code int
		_, errOut := captureOutput(t, func() {
			code = runBaseline(root, []string{"fail1.spec", "fail2.spec"}, []string{f1, f2}, baselineOpts{gcflags: "-N -l"})
		})
		if code != 1 {
			t.Errorf("runBaseline(two failures) = %d, want 1; err=%s", code, errOut)
		}
		if !strings.Contains(errOut, "fail1.spec") || !strings.Contains(errOut, "fail2.spec") {
			t.Errorf("stderr should report both fail1.spec and fail2.spec:\n%s", errOut)
		}
	})

	t.Run("binary launch error returns exit 2 and BASELINE LAUNCH ERROR", func(t *testing.T) {
		prev := runBaselineCmd
		runBaselineCmd = func(_ context.Context, _ string, _ []string, _ string, _ []string, _ time.Duration) (string, int, error) {
			return "", 0, errors.New("synthetic exec failure")
		}
		defer func() { runBaselineCmd = prev }()

		var code int
		_, errOut := captureOutput(t, func() {
			code = runBaseline(root, []string{"s1.spec"}, []string{spec1}, baselineOpts{gcflags: "-N -l"})
		})
		if code != 2 {
			t.Errorf("runBaseline(launchErr) = %d, want 2; err=%s", code, errOut)
		}
		if !strings.Contains(errOut, "BASELINE LAUNCH ERROR") {
			t.Errorf("stderr lacks BASELINE LAUNCH ERROR:\n%s", errOut)
		}
	})

	t.Run("outer deadline kills TestMain hang before m.Run() and reports deadline text", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(root, "hangmain"), 0o750); err != nil {
			t.Fatalf("mkdir hangmain: %v", err)
		}
		mustWrite(t, filepath.Join(root, "hangmain", "h.go"), "package hangmain\n\nfunc V() int { return 1 }\n")
		mustWrite(t, filepath.Join(root, "hangmain", "h_test.go"), `package hangmain

import (
	"testing"
	"time"
)

func TestMain(m *testing.M) {
	time.Sleep(10 * time.Second)
	m.Run()
}

func TestH(t *testing.T) {}
`)
		hSpec := filepath.Join(root, "hangmain.spec")
		mustWrite(t, hSpec, "pkg ./hangmain/\nrun ^TestH$\ntimeout 50ms\n[m]\nfile hangmain/h.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")

		prevDelay, prevSlack := baselineMinWaitDelay, baselineMinOuterSlack
		baselineMinWaitDelay = 50 * time.Millisecond
		baselineMinOuterSlack = 50 * time.Millisecond
		defer func() {
			baselineMinWaitDelay = prevDelay
			baselineMinOuterSlack = prevSlack
		}()

		var code int
		_, errOut := captureOutput(t, func() {
			code = runBaseline(root, []string{"hangmain.spec"}, []string{hSpec}, baselineOpts{gcflags: "-N -l"})
		})
		if code != 1 {
			t.Errorf("runBaseline(TestMain hang) = %d, want 1; err=%s", code, errOut)
		}
		if !strings.Contains(errOut, "outer baseline deadline exceeded") {
			t.Errorf("stderr lacks outer baseline deadline exceeded:\n%s", errOut)
		}
	})

	t.Run("leaked child holding stdout triggers WaitDelay and fails baseline", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(root, "leakpipe"), 0o750); err != nil {
			t.Fatalf("mkdir leakpipe: %v", err)
		}
		mustWrite(t, filepath.Join(root, "leakpipe", "l.go"), "package leakpipe\n\nfunc V() int { return 1 }\n")
		mustWrite(t, filepath.Join(root, "leakpipe", "l_test.go"), `package leakpipe

import (
	"os"
	"os/exec"
	"testing"
)

func TestLeakStdout(t *testing.T) {
	cmd := exec.Command("sh", "-c", "sleep 2")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
}
`)
		lSpec := filepath.Join(root, "leakpipe.spec")
		mustWrite(t, lSpec, "pkg ./leakpipe/\nrun ^TestLeakStdout$\ntimeout 2s\n[m]\nfile leakpipe/l.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")

		prevDelay := baselineMinWaitDelay
		baselineMinWaitDelay = 80 * time.Millisecond
		defer func() { baselineMinWaitDelay = prevDelay }()

		var code int
		_, errOut := captureOutput(t, func() {
			code = runBaseline(root, []string{"leakpipe.spec"}, []string{lSpec}, baselineOpts{gcflags: "-N -l"})
		})
		if code != 1 {
			t.Errorf("runBaseline(leaked stdout) = %d, want 1; err=%s", code, errOut)
		}
		if !strings.Contains(errOut, "wait delay expired") {
			t.Errorf("stderr lacks wait delay expired:\n%s", errOut)
		}
	})

	t.Run("package with no test files fails with BASELINE RAN NO TESTS", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(root, "notests"), 0o750); err != nil {
			t.Fatalf("mkdir notests: %v", err)
		}
		mustWrite(t, filepath.Join(root, "notests", "x.go"), "package notests\n\nfunc X() int { return 1 }\n")
		ntSpec := filepath.Join(root, "notests.spec")
		mustWrite(t, ntSpec, "pkg ./notests/\n[m]\nfile notests/x.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")
		var code int
		_, errOut := captureOutput(t, func() {
			code = runBaseline(root, []string{"notests.spec"}, []string{ntSpec}, baselineOpts{})
		})
		if code != 1 {
			t.Errorf("runBaseline(no test files) = %d, want 1; err=%s", code, errOut)
		}
		if !strings.Contains(errOut, "BASELINE RAN NO TESTS") {
			t.Errorf("stderr lacks BASELINE RAN NO TESTS:\n%s", errOut)
		}
	})

	t.Run("build error fails with BASELINE FAILED (build)", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join(root, "broken"), 0o750); err != nil {
			t.Fatalf("mkdir broken: %v", err)
		}
		mustWrite(t, filepath.Join(root, "broken", "b.go"), "package broken\n\nvar x int = \"bad\"\n")
		mustWrite(t, filepath.Join(root, "broken", "b_test.go"), "package broken\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {}\n")
		bSpec := filepath.Join(root, "broken.spec")
		mustWrite(t, bSpec, "pkg ./broken/\nrun ^TestB$\n[m]\nfile broken/b.go\n--- anchor\nvar x\n--- replace\nvar y\n--- end\n")
		var code int
		_, errOut := captureOutput(t, func() {
			code = runBaseline(root, []string{"broken.spec"}, []string{bSpec}, baselineOpts{})
		})
		if code != 1 {
			t.Errorf("runBaseline(build error) = %d, want 1; err=%s", code, errOut)
		}
		if !strings.Contains(errOut, "BASELINE FAILED (build)") {
			t.Errorf("stderr lacks BASELINE FAILED (build):\n%s", errOut)
		}
	})

	t.Run("pattern package runs via go test fallback (pass, fail, and no-match)", func(t *testing.T) {
		patSpec := filepath.Join(root, "pat.spec")
		mustWrite(t, patSpec, "pkg ./a/...\nrun ^TestA1$\n[m]\nfile a/a.go\nrun ^TestA2$\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")
		var code int
		out, errOut := captureOutput(t, func() {
			code = runBaseline(root, []string{"pat.spec"}, []string{patSpec}, baselineOpts{gcflags: "-N -l"})
		})
		if code != 0 {
			t.Errorf("runBaseline(pattern pass) = %d, want 0; out=%s err=%s", code, out, errOut)
		}
		if !strings.Contains(out, "2 filter run(s)") {
			t.Errorf("pattern summary = %q, want 2 filter run(s)", out)
		}

		failPatSpec := filepath.Join(root, "failpat.spec")
		mustWrite(t, failPatSpec, "pkg ./a/...\nrun ^TestAlwaysFails1$\n[m]\nfile a/a.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")
		_, errOut = captureOutput(t, func() {
			code = runBaseline(root, []string{"failpat.spec"}, []string{failPatSpec}, baselineOpts{gcflags: "-N -l"})
		})
		if code != 1 || !strings.Contains(errOut, "BASELINE FAILED") {
			t.Errorf("runBaseline(pattern fail) = %d, stderr:\n%s", code, errOut)
		}

		badPatSpec := filepath.Join(root, "badpat.spec")
		mustWrite(t, badPatSpec, "pkg ./a/...\nrun ^TestDoesNotExist$\n[m]\nfile a/a.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")
		_, errOut = captureOutput(t, func() {
			code = runBaseline(root, []string{"badpat.spec"}, []string{badPatSpec}, baselineOpts{gcflags: "-N -l"})
		})
		if code != 1 || !strings.Contains(errOut, "BASELINE RAN NO TESTS") {
			t.Errorf("runBaseline(pattern empty) = %d, stderr:\n%s", code, errOut)
		}
	})

	t.Run("refuses to run while another mutate holds the run lock", func(t *testing.T) {
		release, err := acquireRunLock(root)
		if err != nil {
			t.Fatalf("acquireRunLock: %v", err)
		}
		defer release()

		var code int
		_, errOut := captureOutput(t, func() {
			code = runBaseline(root, []string{"s1.spec"}, []string{spec1}, baselineOpts{})
		})
		if code != 2 {
			t.Errorf("runBaseline(locked) = %d, want 2; err=%s", code, errOut)
		}
		if !strings.Contains(errOut, "another mutate run is active") {
			t.Errorf("stderr lacks lock refusal message:\n%s", errOut)
		}
	})
}

func TestBaseline_SIGTERM_CleansTempDir(t *testing.T) {
	// Helper subprocess mode: run runBaseline directly inside a temp repo with
	// a slow test that signals readiness by writing a marker file.
	if specPath := os.Getenv("MUTATE_SIGTERM_HELPER_SPEC"); specPath != "" {
		root := os.Getenv("MUTATE_SIGTERM_HELPER_ROOT")
		os.Exit(runBaseline(root, []string{"slow.spec"}, []string{specPath}, baselineOpts{gcflags: "-N -l"}))
	}

	root := t.TempDir()
	isoTmp := t.TempDir()
	readyFile := filepath.Join(root, "ready")
	mustWrite(t, filepath.Join(root, "go.mod"), "module sigtermtest\n\ngo 1.24\n")
	mustWrite(t, filepath.Join(root, "s.go"), "package sigtermtest\n\nfunc V() int { return 1 }\n")
	mustWrite(t, filepath.Join(root, "s_test.go"), `package sigtermtest

import (
	"os"
	"testing"
	"time"
)

func TestHangUntilTerm(t *testing.T) {
	_ = os.WriteFile(os.Getenv("READY_FILE"), []byte("1"), 0o600)
	time.Sleep(30 * time.Second)
}
`)
	specPath := filepath.Join(root, "slow.spec")
	mustWrite(t, specPath, "pkg .\nrun ^TestHangUntilTerm$\n[m]\nfile s.go\n--- anchor\nreturn 1\n--- replace\nreturn 2\n--- end\n")

	cmd := exec.Command(os.Args[0], "-test.run=^TestBaseline_SIGTERM_CleansTempDir$")
	cmd.Env = append(os.Environ(),
		"MUTATE_SIGTERM_HELPER_SPEC="+specPath,
		"MUTATE_SIGTERM_HELPER_ROOT="+root,
		"READY_FILE="+readyFile,
		"TMPDIR="+isoTmp,
	)
	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper: %v", err)
	}

	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(readyFile); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(readyFile); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("helper test never became ready: %v", err)
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("send SIGTERM: %v", err)
	}
	waitErr := cmd.Wait()
	if waitErr == nil {
		t.Fatal("helper exited 0 after SIGTERM, want non-zero")
	}

	entries, err := os.ReadDir(isoTmp)
	if err != nil {
		t.Fatalf("readdir isoTmp: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "mutate-baseline-") {
			t.Errorf("leftover temp dir %q after SIGTERM", e.Name())
		}
	}
}
