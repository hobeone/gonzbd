# Red check for pre-sweep baseline (scripts/mutate/baseline.go): each mutation
# neuters one flag validation, planning, compilation, env, signal, or execution guard.
#
#     go run ./scripts/mutate scripts/mutate/testdata/baseline.spec
pkg ./scripts/mutate/
run TestBaseline_

[validateFlags allows combining multiple mode flags]
file scripts/mutate/baseline.go
run ^TestBaseline_ValidateFlags$
--- anchor
	if len(modes) > 1 {
		return fmt.Errorf("%s cannot be combined", strings.Join(modes, " and "))
	}
--- replace
	if false && len(modes) > 1 {
		return fmt.Errorf("%s cannot be combined", strings.Join(modes, " and "))
	}
--- end

[validateFlags allows -jobs/-test-procs outside -baseline]
file scripts/mutate/baseline.go
run ^TestBaseline_ValidateFlags$
--- anchor
	if !isBaseline && (f.jobs > 0 || f.testProcs > 0) {
--- replace
	if false && !isBaseline && (f.jobs > 0 || f.testProcs > 0) {
--- end

[validateFlags allows single-spec flags with -baseline/-check/-affected]
file scripts/mutate/baseline.go
run ^TestBaseline_ValidateFlags$
--- anchor
	if len(modes) == 1 {
		if f.verbose || f.quiet || f.chunk != "" || f.skipBaseline || f.skipRunfilter {
--- replace
	if len(modes) == 1 {
		if false && (f.verbose || f.quiet || f.chunk != "" || f.skipBaseline || f.skipRunfilter) {
--- end

[planBaselineGroups fails to keep the tightest timeout when deduping]
file scripts/mutate/baseline.go
run ^TestBaseline_PlanGroups$
--- anchor
					if to < cases[idx].timeout {
						cases[idx].timeout = to
					}
--- replace
					if false && to < cases[idx].timeout {
						cases[idx].timeout = to
					}
--- end

[planBaselineGroups drops per-mutation run overrides]
file scripts/mutate/baseline.go
run ^TestBaseline_PlanGroups$
--- anchor
			to := ps.spec.testTimeout()
			for _, r := range ps.spec.baselineRuns(ps.spec.mutations, listed) {
--- replace
			_ = listed
			to := ps.spec.testTimeout()
			for _, r := range []string{ps.spec.run} {
--- end

[planBaselineGroups does not route pattern packages to fallback]
file scripts/mutate/baseline.go
run ^TestBaseline_PlanGroups$
--- anchor
		if strings.Contains(ps.spec.pkg, "...") {
--- replace
		if false && strings.Contains(ps.spec.pkg, "...") {
--- end

[compileTestArgs drops -tags]
file scripts/mutate/baseline.go
run ^TestBaseline_ArgsAndEnv$
--- anchor
	args := []string{"test", "-c", "-vet=off"}
	if key.tags != "" {
		args = append(args, "-tags="+key.tags)
	}
--- replace
	args := []string{"test", "-c", "-vet=off"}
	if false && key.tags != "" {
		args = append(args, "-tags="+key.tags)
	}
--- end

[compileTestArgs drops -gcflags]
file scripts/mutate/baseline.go
run ^TestBaseline_ArgsAndEnv$
--- anchor
	if gcflags != "" {
		args = append(args, "-gcflags="+gcflags)
	}
--- replace
	if false && gcflags != "" {
		args = append(args, "-gcflags="+gcflags)
	}
--- end

[testBinaryArgs drops -test.paniconexit0]
file scripts/mutate/baseline.go
run ^TestBaseline_EndToEnd$
--- anchor
	args := []string{"-test.paniconexit0", "-test.count=1", "-test.timeout=" + timeout.String()}
--- replace
	args := []string{"-test.count=1", "-test.timeout=" + timeout.String()}
--- end

[testBinaryArgs drops -test.parallel]
file scripts/mutate/baseline.go
run ^TestBaseline_ArgsAndEnv$
--- anchor
	if parallel > 0 {
		args = append(args, "-test.parallel="+strconv.Itoa(parallel))
	}
--- replace
	if false && parallel > 0 {
		args = append(args, "-test.parallel="+strconv.Itoa(parallel))
	}
--- end

[baselineTestEnv does not strip stale GOROOT]
file scripts/mutate/baseline.go
run ^TestBaseline_ArgsAndEnv$
--- anchor
		case goroot != "" && strings.HasPrefix(kv, "GOROOT="):
			continue
--- replace
		case false && goroot != "" && strings.HasPrefix(kv, "GOROOT="):
			continue
--- end

[baselineTestEnv does not append GOROOT]
file scripts/mutate/baseline.go
run ^TestBaseline_ArgsAndEnv$
--- anchor
	if goroot != "" {
		out = append(out, "GOROOT="+goroot)
	}
--- replace
	if false && goroot != "" {
		out = append(out, "GOROOT="+goroot)
	}
--- end

[baselineTestEnv does not prepend GOROOT/bin to PATH]
file scripts/mutate/baseline.go
run ^TestBaseline_ArgsAndEnv$
--- anchor
	if gorootBin != "" {
		if hasPath && origPath != "" {
			out = append(out, "PATH="+gorootBin+string(os.PathListSeparator)+origPath)
		} else {
			out = append(out, "PATH="+gorootBin)
		}
	}
--- replace
	if false && gorootBin != "" {
		if hasPath && origPath != "" {
			out = append(out, "PATH="+gorootBin+string(os.PathListSeparator)+origPath)
		} else {
			out = append(out, "PATH="+gorootBin)
		}
	}
--- end

[baselineTestEnv does not set PWD]
file scripts/mutate/baseline.go
run ^TestBaseline_ArgsAndEnv$
--- anchor
	if pkgDir != "" {
		out = append(out, "PWD="+pkgDir)
	}
--- replace
	if false && pkgDir != "" {
		out = append(out, "PWD="+pkgDir)
	}
--- end

[baselineTestEnv does not override GOMAXPROCS]
file scripts/mutate/baseline.go
run ^TestBaseline_ArgsAndEnv$
--- anchor
	if testProcs > 0 {
		out = append(out, "GOMAXPROCS="+strconv.Itoa(testProcs))
	}
--- replace
	if false && testProcs > 0 {
		out = append(out, "GOMAXPROCS="+strconv.Itoa(testProcs))
	}
--- end

[baselineTestEnv skips testEnv wait budget]
file scripts/mutate/baseline.go
run ^TestBaseline_EndToEnd$
--- anchor
	env := testEnv()
--- replace
	env := os.Environ()
--- end

[runBaseline skips acquiring the run lock]
file scripts/mutate/baseline.go
run ^TestBaseline_EndToEnd$
--- anchor
	release, err := acquireRunLock(root)
	if err != nil {
		return fail("%v", err)
	}
	defer release()
--- replace
	_ = root
--- end

[runBaseline skips signal.NotifyContext so SIGTERM leaks temp dir]
file scripts/mutate/baseline.go
run ^TestBaseline_SIGTERM_CleansTempDir$
--- anchor
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
--- replace
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP)
--- end

[runBaseline ignores missing binary for package with no test files]
file scripts/mutate/baseline.go
run ^TestBaseline_EndToEnd$
--- anchor
				if _, statErr := os.Stat(binPath); statErr != nil {
--- replace
				if _, statErr := os.Stat(binPath); false && statErr != nil {
--- end

[baselineWaitDelayFor ignores timeout/10 scaling]
file scripts/mutate/baseline.go
run ^TestBaseline_ArgsAndEnv$
--- anchor
func baselineWaitDelayFor(timeout time.Duration) time.Duration {
	return max(baselineMinWaitDelay, timeout/10)
}
--- replace
func baselineWaitDelayFor(timeout time.Duration) time.Duration {
	_ = timeout
	return baselineMinWaitDelay
}
--- end

[baselineOuterSlackFor ignores WaitDelay scaling]
file scripts/mutate/baseline.go
run ^TestBaseline_ArgsAndEnv$
--- anchor
func baselineOuterSlackFor(timeout time.Duration) time.Duration {
	return max(baselineMinOuterSlack, baselineWaitDelayFor(timeout))
}
--- replace
func baselineOuterSlackFor(timeout time.Duration) time.Duration {
	_ = timeout
	return baselineMinOuterSlack
}
--- end

[runCommand drops WaitDelay so leaked child stdout passes]
file scripts/mutate/baseline.go
run ^TestBaseline_EndToEnd$
--- anchor
	if waitDelay > 0 {
		cmd.WaitDelay = waitDelay
	}
--- replace
	if false && waitDelay > 0 {
		cmd.WaitDelay = waitDelay
	}
--- end

[runCommand treats ErrWaitDelay as launch error instead of FAILED]
file scripts/mutate/baseline.go
run ^TestBaseline_EndToEnd$
--- anchor
		if errors.Is(err, exec.ErrWaitDelay) {
			return string(out) + "\nwait delay expired (leaked child process holding output pipe open)\n", 1, nil
		}
--- replace
		if false && errors.Is(err, exec.ErrWaitDelay) {
			return string(out) + "\nwait delay expired (leaked child process holding output pipe open)\n", 1, nil
		}
--- end

[runBaseline skips outer deadline classification]
file scripts/mutate/baseline.go
run ^TestBaseline_EndToEnd$
--- anchor
				case runCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil:
--- replace
				case false && runCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil:
--- end

[runBaseline ignores binary launchErr]
file scripts/mutate/baseline.go
run ^TestBaseline_EndToEnd$
--- anchor
				case launchErr != nil:
					itemFails[idx] = &baselineFailure{
						label: item.label, kind: "LAUNCH", cmd: item.repro, out: out, launchErr: launchErr,
					}
--- replace
				case false && launchErr != nil:
					itemFails[idx] = &baselineFailure{
						label: item.label, kind: "LAUNCH", cmd: item.repro, out: out, launchErr: launchErr,
					}
--- end

[runBaseline ignores non-zero exit code from test binary]
file scripts/mutate/baseline.go
run ^TestBaseline_EndToEnd$
--- anchor
				case code != 0:
					itemFails[idx] = &baselineFailure{
						label: item.label, kind: "FAILED", cmd: item.repro, out: out,
					}
--- replace
				case false && code != 0:
					itemFails[idx] = &baselineFailure{
						label: item.label, kind: "FAILED", cmd: item.repro, out: out,
					}
--- end

[runBaseline ignores ranNothing from test binary]
file scripts/mutate/baseline.go
run ^TestBaseline_EndToEnd$
--- anchor
				case ranNothing(out):
					itemFails[idx] = &baselineFailure{
						label: item.label, kind: "NO TESTS", cmd: item.repro, out: out,
					}
--- replace
				case false && ranNothing(out):
					itemFails[idx] = &baselineFailure{
						label: item.label, kind: "NO TESTS", cmd: item.repro, out: out,
					}
--- end

[runBaseline ignores non-zero exit code from pattern package fallback]
file scripts/mutate/baseline.go
run ^TestBaseline_EndToEnd$
--- anchor
					case code != 0:
						patFails[idx] = append(patFails[idx], baselineFailure{
							label: ps.display, kind: "FAILED", cmd: cmdStr, out: out,
						})
--- replace
					case false && code != 0:
						patFails[idx] = append(patFails[idx], baselineFailure{
							label: ps.display, kind: "FAILED", cmd: cmdStr, out: out,
						})
--- end

[runBaseline ignores ranNothing from pattern package fallback]
file scripts/mutate/baseline.go
run ^TestBaseline_EndToEnd$
--- anchor
					case ranNothing(out):
						patFails[idx] = append(patFails[idx], baselineFailure{
							label: ps.display, kind: "NO TESTS", cmd: cmdStr, out: out,
						})
--- replace
					case false && ranNothing(out):
						patFails[idx] = append(patFails[idx], baselineFailure{
							label: ps.display, kind: "NO TESTS", cmd: cmdStr, out: out,
						})
--- end
