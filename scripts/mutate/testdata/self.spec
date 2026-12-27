# The red check for this command, run by the command itself.
#
# Each mutation neuters one invariant the tool exists to enforce, and the test
# named beside it must die. Run it after changing anything in main.go:
#
#     go run ./scripts/mutate scripts/mutate/testdata/self.spec
#
# Every mutation neuters a condition rather than deleting a block, per
# AGENTS.md — a deletion usually breaks the build, and COMPILE_ERROR is not
# evidence that a test discriminates.
pkg ./scripts/mutate/
run TestTestArgs_|TestBuildFailed_|TestCompileErrRe_|TestRestore_|TestParseSpec_|TestCheckAnchor_|TestResolve_|TestRanNothing_|TestGoTest_|TestFirstAssertion_|TestWidenOnPass_|TestFatalRestoring_|TestConfirmExclusions_|TestNeedsConfirmation_|TestFailingTests_|TestWriteBackup_|TestFilterMatchesName_|TestNote_|TestPlainAlternation_|TestDeadRunFilterNames_|TestCheckSpecAnchors_|TestRunCheck_|TestDiscoverSpecs_|TestClassifyWiderFailure_|TestRunSpec_|TestAcquireRunLock_
timeout 5m

[-count=1 dropped from the test command]
file scripts/mutate/main.go
run ^TestTestArgs_AlwaysPassesCount1$
--- anchor
	args := []string{"test", "-count=1", "-vet=off", sp.pkg}
--- replace
	args := []string{"test", "-vet=off", sp.pkg}
--- end

[build-failure detection widened to a substring scan]
file scripts/mutate/main.go
run ^TestBuildFailed_IgnoresTheMarkerInsideATestMessage$
--- anchor
var buildFailedRe = regexp.MustCompile(`(?m)^FAIL\s+\S+\s+\[(?:build|setup) failed\]`)
--- replace
var buildFailedRe = regexp.MustCompile(`\[(?:build|setup) failed\]`)
--- end

[compiler diagnostics matched without a column]
file scripts/mutate/main.go
run ^TestCompileErrRe_RequiresAColumn$
--- anchor
var compileErrRe = regexp.MustCompile(`^\S*\.go:\d+:\d+: .+`)
--- replace
var compileErrRe = regexp.MustCompile(`^\S*\.go:\d+: .+`)
--- end

[restore trusts the write instead of proving it]
file scripts/mutate/main.go
run ^TestRestore_ReportsAReadBackThatDisagrees$
--- anchor
	if !bytes.Equal(got, original) {
		return fmt.Errorf("file differs from the original after restore")
	}
--- replace
	if false && !bytes.Equal(got, original) {
		return fmt.Errorf("file differs from the original after restore")
	}
--- end

[a no-op mutation is accepted]
file scripts/mutate/spec.go
run ^TestParseSpec_Rejects$
--- anchor
		case cur.anchor == cur.replace:
--- replace
		case false && cur.anchor == cur.replace:
--- end

[anchor uniqueness not required]
file scripts/mutate/main.go
run ^TestCheckAnchor_RequiresExactlyOneSite$
--- anchor
	switch n := strings.Count(content, anchor); n {
	case 1:
		return nil
--- replace
	switch n := strings.Count(content, anchor); n {
	case 1, 2:
		return nil
--- end

[containment dropped: paths may escape the repository]
file scripts/mutate/main.go
run ^TestResolve_RefusesPathsOutsideTheRepository$
--- anchor
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
--- replace
	if rel == ".." && false {
--- end

[an empty anchor is accepted]
file scripts/mutate/spec.go
run ^TestParseSpec_Rejects$
--- anchor
		case cur.anchor == "":
--- replace
		case false && cur.anchor == "":
--- end

[a run filter matching no test passes the baseline]
file scripts/mutate/main.go
run ^TestRanNothing_CatchesARunFilterThatMatchesNoTest$
--- anchor
	return ranNothingRe.MatchString(out) || strings.Contains(out, "warning: no tests to run")
--- replace
	return ranNothingRe.MatchString(out) && strings.Contains(out, "warning: no tests to run")
--- end

[a launch failure is reported as a test failure]
file scripts/mutate/main.go
run ^TestGoTest_ReportsALaunchFailureRatherThanAFailedTest$
--- anchor
		ee, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			return string(out), 0, err
		}
--- replace
		ee, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			return string(out), 1, nil
		}
--- end

[setup logs may donate the evidence line]
file scripts/mutate/main.go
run ^TestFirstAssertion_IgnoresSetupLogsBeforeTheFailure$
--- anchor
	for _, line := range lines[start:] {
--- replace
	for _, line := range lines[start*0:] {
--- end

[a symlink may escape the repository]
file scripts/mutate/main.go
run ^TestResolve_RefusesASymlinkOutOfTheRepository$
--- anchor
	realAbs, err := filepath.EvalSymlinks(abs)
--- replace
	realAbs, err := abs, error(nil)
--- end

[a CRLF spec keeps its carriage returns]
file scripts/mutate/spec.go
run ^TestParseSpec_HandlesCRLFSpecFiles$
--- anchor
		raw := strings.TrimRight(rawLine, "\r")
--- replace
		raw := rawLine
--- end

[a missing replace section is accepted]
file scripts/mutate/spec.go
run ^TestParseSpec_Rejects$
--- anchor
		case !sawReplace:
--- replace
		case false && !sawReplace:
--- end

[a global directive inside a block is accepted]
file scripts/mutate/spec.go
run ^TestParseSpec_Rejects$
--- anchor
		if cur != nil && key != "file" && key != "run" {
--- replace
		if false && cur != nil && key != "file" && key != "run" {
--- end

[a passing mutation is never widened past the run filter]
file scripts/mutate/main.go
run ^TestWidenOnPass_NamesTheTestTheRunFilterLeavesOut$
--- anchor
	if effRun == "" {
--- replace
	if true {
--- end

[the wider run is made even when the spec has no filter]
file scripts/mutate/main.go
run ^TestWidenOnPass_SkipsTheWiderRunWhenTheSpecHasNoFilter$
--- anchor
	if effRun == "" {
--- replace
	if false {
--- end

[a confirming run that never starts is treated as a red package]
file scripts/mutate/main.go
run ^TestConfirmExclusions_ErrorsWhenTheConfirmingRunCannotStart$
--- anchor
	if launchErr != nil {
		return nil, fmt.Errorf("could not run the confirming package-wide test: %w", launchErr)
	}
--- replace
	if launchErr != nil && false {
		return nil, fmt.Errorf("could not run the confirming package-wide test: %w", launchErr)
	}
--- end

[an exit between the write and the verdict leaves the tree mutated]
file scripts/mutate/main.go
run ^TestFatalRestoring_PutsTheFileBackBeforeExiting$
--- anchor
	if rerr := restore(path, backup, original); rerr != nil {
		fatal("%s\nRESTORE ALSO FAILED: %v\nRecover from %s.", msg, rerr, backup)
	}
--- replace
	if rerr := error(nil); rerr != nil {
		fatal("%s\nRESTORE ALSO FAILED: %v\nRecover from %s.", msg, rerr, backup)
	}
--- end

[an exclusion is claimed even when the package is green]
file scripts/mutate/main.go
run ^TestWidenOnPass_ReportsSurvivedWhenTheWholePackageIsGreen$
--- anchor
	if launchErr != nil || code == 0 || buildFailed(out) {
--- replace
	if launchErr != nil || (code == 0 && false) || buildFailed(out) {
--- end

[the confirmation runs whether or not anything claimed an exclusion]
file scripts/mutate/main.go
run ^TestNeedsConfirmation_OnlyWhenSomethingClaimedAnExclusion$
--- anchor
	return slices.ContainsFunc(results, func(r result) bool { return r.verdict == excluded || r.verdict == flaky })
--- replace
	return true || slices.ContainsFunc(results, func(r result) bool { return r.verdict == excluded || r.verdict == flaky })
--- end

[an exclusion is trusted without confirming the package is green unmutated]
file scripts/mutate/main.go
run ^TestConfirmExclusions_DowngradesWhenThePackageIsRedUnmutated$
--- anchor
	if code == 0 && !ranNothing(out) {
--- replace
	if true || (code == 0 && !ranNothing(out)) {
--- end

[a failing subtest is named instead of its parent]
file scripts/mutate/main.go
run ^TestFailingTests_FoldsASubtestIntoItsParent$
--- anchor
		name, _, _ := strings.Cut(p, "/")
--- replace
		name := p
--- end

[the backup temp dir leaks on a failed write]
file scripts/mutate/main.go
run ^TestWriteBackup_RemovesItsTempDirWhenTheWriteFails$
--- anchor
		return "", errors.Join(err, os.RemoveAll(dir))
--- replace
		return "", err
--- end

[filterMatchesName never shortens n to the name's segment count]
file scripts/mutate/runfilter.go
run ^TestFilterMatchesName_UnanchoredSubstringLikeGoTest$
--- anchor
	n := min(len(runParts), len(nameParts))
--- replace
	n := len(runParts)
--- end

[filterMatchesName matches through an invalid regexp fragment instead of refusing it]
file scripts/mutate/runfilter.go
run ^TestFilterMatchesName_InvalidRegexpIsNonSelecting$
--- anchor
		re, err := regexp.Compile(runParts[i])
		if err != nil {
--- replace
		re, err := regexp.Compile(runParts[i])
		if false && err != nil {
--- end

[a FLAKY verdict loses its own note and reads as an unexplained blank]
file scripts/mutate/main.go
run ^TestNote_TellsFlakyApartFromExcludedAndSurvived$
--- anchor
	case flaky:
		return "the test named in the evidence column is already selected by `run` —\n" +
			"  widening the filter changes nothing. It killed this mutation once and\n" +
			"  passed on it once, so the inconsistency is in the test, not the spec.\n" +
			"  Investigate that test's determinism before trusting either run of it."
--- replace
	case flaky:
		return ""
--- end

[a leading caret is never stripped]
file scripts/mutate/runfilter.go
run ^TestPlainAlternation_SplitsAndStripsCapturingAnchoring$
--- anchor
	if strings.HasPrefix(s, "^") {
--- replace
	if false {
--- end

[a leading caret is recorded as unanchored]
file scripts/mutate/runfilter.go
run ^TestPlainAlternation_SplitsAndStripsCapturingAnchoring$
--- anchor
		startAnchored = true
--- replace
		startAnchored = false
--- end

[a prefixed group's trailing $ is not required]
file scripts/mutate/runfilter.go
run ^TestPlainAlternation_FallsBackForAnythingThatIsNotABareNameList$
--- anchor
	if idx := strings.IndexByte(s, '('); idx >= 0 && strings.HasSuffix(s, ")$") {
--- replace
	if idx := strings.IndexByte(s, '('); idx >= 0 {
--- end

[a prefixed group's alternatives forget their shared prefix]
file scripts/mutate/runfilter.go
run ^TestPlainAlternation_SplitsAndStripsCapturingAnchoring$
--- anchor
			name := prefix + p
--- replace
			name := p + prefix[:0]
--- end

[an invalid expansion of a prefixed group is accepted]
file scripts/mutate/runfilter.go
run ^TestPlainAlternation_FallsBackForAnythingThatIsNotABareNameList$
--- anchor
			if !testNameRe.MatchString(name) {
--- replace
			if false {
--- end

[a prefixed group is never marked end-anchored]
file scripts/mutate/runfilter.go
run ^TestPlainAlternation_SplitsAndStripsCapturingAnchoring$
--- anchor
		endAnchored = true
--- replace
		endAnchored = false
--- end

[a leading caret without a group is accepted instead of falling back]
file scripts/mutate/runfilter.go
run ^TestPlainAlternation_FallsBackForAnythingThatIsNotABareNameList$
--- anchor
	if startAnchored {
		// A leading `^` with no `(`…`)$` group — e.g. the single-name
--- replace
	if false {
		// A leading `^` with no `(`…`)$` group — e.g. the single-name
--- end

[a test name pattern matches a subtest path too]
file scripts/mutate/runfilter.go
run ^TestPlainAlternation_FallsBackForAnythingThatIsNotABareNameList$
--- anchor
var testNameRe = regexp.MustCompile(`^Test[A-Za-z0-9_]*$`)
--- replace
var testNameRe = regexp.MustCompile(`^Test[A-Za-z0-9_]*`)
--- end

[selects ignores the end anchor]
file scripts/mutate/runfilter.go
run ^TestDeadRunFilterNames_PrefixedGroupEndAnchorRejectsAPrefixOfALongerName$
--- anchor
	if endAnchored {
		pat += "$"
	}
--- replace
	if false && endAnchored {
		pat += "$"
	}
--- end

[selects ignores the start anchor]
file scripts/mutate/runfilter.go
run ^TestDeadRunFilterNames_LeadingCaretOnAPrefixedGroupRequiresExactEquality$
--- anchor
	if startAnchored {
		pat = "^" + pat
	}
--- replace
	if false && startAnchored {
		pat = "^" + pat
	}
--- end

[selects never matches anything]
file scripts/mutate/runfilter.go
run ^TestDeadRunFilterNames_ReportsNothingWhenEveryAlternativeExists$
--- anchor
	re := regexp.MustCompile(pat)
	return slices.ContainsFunc(listed, re.MatchString)
--- replace
	re := regexp.MustCompile(pat)
	return slices.ContainsFunc(listed, re.MatchString) && false
--- end

[a run filter alternative that matches a real test is reported dead, and vice versa]
file scripts/mutate/runfilter.go
run ^TestDeadRunFilterNames_NamesTheAlternativeThatMatchesNoTest$
--- anchor
			if !selects(listed, alt, startAnchored, endAnchored) && !slices.Contains(dead, alt) {
--- replace
			if selects(listed, alt, startAnchored, endAnchored) && !slices.Contains(dead, alt) {
--- end

[per-mutation run lines are skipped by the dead-name check]
file scripts/mutate/runfilter.go
run TestDeadRunFilterNames_ChecksPerMutationRunLines|TestRunCheck_NamesDeadPerMutationRunFilterAlternative
--- anchor
	for _, m := range sp.mutations {
		if m.run != "" {
			filters = append(filters, m.run)
		}
	}
--- replace
	for _, m := range sp.mutations {
		if false && m.run != "" {
			filters = append(filters, m.run)
		}
	}
--- end

[a mutated run omits -failfast]
file scripts/mutate/main.go
run TestRunSpec_StopsAfterFirstFailingTestOnMutation
--- anchor
	mutSpec.failfast = true
--- replace
	mutSpec.failfast = false
--- end

[a mutation's own run line is ignored in favor of the top-level run]
file scripts/mutate/main.go
run TestParseSpec_ParsesPerMutationRun|TestWidenOnPass_UsesTheMutationsOwnRunFilter|TestRunSpec_PerMutationRunOverridesSpecRun
--- anchor
	if m.run != "" {
		return m.run
	}
--- replace
	if false && m.run != "" {
		return m.run
	}
--- end

[-check accepts an anchor that does not resolve to exactly one site]
file scripts/mutate/check.go
run ^TestCheckSpecAnchors_ReportsAStaleAndAnAmbiguousAnchorButNotAClean$
--- anchor
		if n := strings.Count(content, m.anchor); n != 1 {
--- replace
		if n := strings.Count(content, m.anchor); false {
--- end

[-check reports issues but still exits 0]
file scripts/mutate/check.go
run ^TestRunCheck_NamesTheStaleAnchorAndReturnsNonZero$
--- anchor
	if len(issues) > 0 {
		fmt.Printf("\nStatus: %d anchor(s) across %d spec(s) do not resolve to exactly one site.\n", len(issues), len(actual))
		ok = false
	}
--- replace
	if len(issues) > 0 {
		fmt.Printf("\nStatus: %d anchor(s) across %d spec(s) do not resolve to exactly one site.\n", len(issues), len(actual))
		ok = true
	}
--- end

[-check-all discovers nothing: the git ls-files pathspec is wrong]
file scripts/mutate/check.go
run ^TestDiscoverSpecs_FindsTrackedAndUntrackedButNotOutsideTestdata$
--- anchor
	cmd := exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard", "--", "*testdata/*.spec")
--- replace
	cmd := exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard", "--", "*nonexistent-pattern*.spec")
--- end

[a banner-less package failure is read as FLAKY on an empty test name]
file scripts/mutate/main.go
run ^TestClassifyWiderFailure_NoFailBannerReportsExcludedNotFlaky$
--- anchor
	if len(names) == 0 {
--- replace
	if false && len(names) == 0 {
--- end

[a subtest's failure is credited to the whole top-level name when excluding it]
file scripts/mutate/main.go
run ^TestWidenOnPass_SubtestFilterReportsExcludedForAnUnselectedSibling$
--- anchor
			top, _, _ := strings.Cut(p, "/")
--- replace
			top := p
--- end

[a real spec gap is never reported once any failure is FLAKY-shaped]
file scripts/mutate/main.go
run ^TestWidenOnPass_ReportsFlakyWhenTheSelectedTestIsWhatDisagrees$
--- anchor
	if len(left) > 0 {
--- replace
	if true {
--- end

[an excluded test's gap is hidden behind a FLAKY verdict]
file scripts/mutate/main.go
run ^TestWidenOnPass_MixedFailuresReportExcludedForTheOmittedName$
--- anchor
	if len(left) > 0 {
--- replace
	if false {
--- end

[every failing test is treated as already selected by `run`]
file scripts/mutate/main.go
run ^TestWidenOnPass_NamesTheTestTheRunFilterLeavesOut$
--- anchor
		if !filterMatchesName(run, p) {
--- replace
		if false {
--- end

[every failing test is treated as excluded, so FLAKY is never reached]
file scripts/mutate/main.go
run ^TestWidenOnPass_ReportsFlakyWhenTheSelectedTestIsWhatDisagrees$
--- anchor
		if !filterMatchesName(run, p) {
--- replace
		if true {
--- end

[a FLAKY row is never confirmed against the unmutated package]
file scripts/mutate/main.go
run ^TestConfirmExclusions_DowngradesFlakyWhenThePackageIsRedUnmutated$
--- anchor
		if results[i].verdict == excluded || results[i].verdict == flaky {
--- replace
		if results[i].verdict == excluded {
--- end

[an EXCLUDED row is never confirmed against the unmutated package]
file scripts/mutate/main.go
run ^TestConfirmExclusions_DowngradesWhenThePackageIsRedUnmutated$
--- anchor
		if results[i].verdict == excluded || results[i].verdict == flaky {
--- replace
		if results[i].verdict == flaky {
--- end

[a spec with only a FLAKY row skips the confirming run]
file scripts/mutate/main.go
run ^TestNeedsConfirmation_OnlyWhenSomethingClaimedAnExclusion$
--- anchor
	return slices.ContainsFunc(results, func(r result) bool { return r.verdict == excluded || r.verdict == flaky })
--- replace
	return slices.ContainsFunc(results, func(r result) bool { return r.verdict == excluded })
--- end

[runSpec returns 0 on a spec parse error]
file scripts/mutate/main.go
run ^TestRunSpec_ReturnsExitCodeTwoOnErrors$
--- anchor
	sp, err := parseSpec(path)
	if err != nil {
		return fail("%s: %v", path, err)
	}
--- replace
	sp, err := parseSpec(path)
	if err != nil {
		return 0
	}
--- end

[runSpec returns 0 on an invalid -chunk flag]
file scripts/mutate/main.go
run ^TestRunSpec_ReturnsExitCodeTwoOnErrors$
--- anchor
		if err := sp.applyChunk(opts.chunk); err != nil {
			return fail("%v", err)
		}
--- replace
		if err := sp.applyChunk(opts.chunk); err != nil {
			return 0
		}
--- end

[runSpec returns 0 on a deadRunFilterNames error]
file scripts/mutate/main.go
run ^TestRunSpec_ReturnsExitCodeTwoOnErrors$
--- anchor
		if dead, err := deadRunFilterNames(root, sp); err != nil {
			return fail("%v", err)
		} else if len(dead) > 0 {
--- replace
		if dead, err := deadRunFilterNames(root, sp); err != nil {
			return 0
		} else if len(dead) > 0 {
--- end

[runSpec returns 0 on a baseline goTest launch error]
file scripts/mutate/main.go
run ^TestRunSpec_ReturnsExitCodeTwoOnErrors$
--- anchor
			out, code, launchErr := goTest(root, &baseSpec)
			if launchErr != nil {
				return fail("could not run go test: %v", launchErr)
			}
--- replace
			out, code, launchErr := goTest(root, &baseSpec)
			if launchErr != nil {
				return 0
			}
--- end

[baselineRuns ignores per-mutation run overrides]
file scripts/mutate/main.go
run ^TestRunSpec_BaselinesPerMutationRun$
--- anchor
		if !slices.Contains(runs, r) && !coveredByTopLevel(sp.run, r, listed) {
			runs = append(runs, r)
		}
--- replace
		if false && !slices.Contains(runs, r) && !coveredByTopLevel(sp.run, r, listed) {
			runs = append(runs, r)
		}
--- end

[coveredByTopLevel treats an uncovered test as covered]
file scripts/mutate/main.go
run ^TestRunSpec_BaselinesPerMutationRun$
--- anchor
			if !topRe.MatchString(name) {
				return false
			}
--- replace
			if false && !topRe.MatchString(name) {
				return false
			}
--- end

[coveredByTopLevel treats a zero-match filter as covered]
file scripts/mutate/main.go
run ^TestRunSpec_BaselinesPerMutationRun$
--- anchor
	return matched
--- replace
	return matched || true
--- end

[coveredByTopLevel ignores subtest slashes]
file scripts/mutate/main.go
run ^TestRunSpec_BaselinesPerMutationRun$
--- anchor
	if strings.Contains(topRun+blockRun, "/") {
		return false
	}
--- replace
	if false && strings.Contains(topRun+blockRun, "/") {
		return false
	}
--- end

[runSpec baselines only the current chunk's mutations instead of the full spec]
file scripts/mutate/main.go
run ^TestRunSpec_BaselinesPerMutationRun$
--- anchor
		for _, r := range sp.baselineRuns(allMutations, listed) {
--- replace
		_ = allMutations
		for _, r := range sp.baselineRuns(sp.mutations, listed) {
--- end

[runSpec returns 0 on a confirmExclusions error]
file scripts/mutate/main.go
run ^TestRunSpec_ReturnsExitCodeTwoOnErrors$
--- anchor
	confirmed, err := confirmExclusions(root, sp, results)
	if err != nil {
		return fail("%v", err)
	}
--- replace
	confirmed, err := confirmExclusions(root, sp, results)
	if err != nil {
		return 0
	}
--- end

[fail returns 0 instead of 2]
file scripts/mutate/main.go
run ^TestRunSpec_ReturnsExitCodeTwoOnErrors$
--- anchor
func fail(format string, args ...any) int {
	fmt.Fprintf(os.Stderr, "mutate: "+format+"\n", args...)
	return 2
}
--- replace
func fail(format string, args ...any) int {
	fmt.Fprintf(os.Stderr, "mutate: "+format+"\n", args...)
	return 0
}
--- end

[the run lock admits a second holder]
file scripts/mutate/runlock.go
run ^TestAcquireRunLock_RefusesASecondRunInTheSameTree$
--- anchor
syscall.LOCK_EX|syscall.LOCK_NB
--- replace
syscall.LOCK_SH|syscall.LOCK_NB
--- end

[a non-git tree shares one lock with every other]
file scripts/mutate/runlock.go
run ^TestAcquireRunLock_DifferentTreesDoNotBlockEachOther$
--- anchor
	fallback := filepath.Join(root, runLockName)
--- replace
	fallback := filepath.Join(os.TempDir(), runLockName)
--- end

[the lock moves back under TMPDIR]
file scripts/mutate/runlock.go
run ^TestAcquireRunLock_ConflictsAcrossDifferentTMPDIRs$
--- anchor
	p := strings.TrimSpace(string(out))
--- replace
	p := filepath.Join(os.TempDir(), runLockName) + string(out)[:0]
--- end

[runSpec stops taking the lock]
file scripts/mutate/main.go
run ^TestRunSpec_RefusesWhileAnotherRunHoldsTheTree$
--- anchor
release, err := acquireRunLock(root)
--- replace
release, err := func() (func(), error) { return func() {}, nil }()
--- end

[go test runs without the wait budget]
file scripts/mutate/main.go
run ^TestGoTest_GivesTheTestTheWaitBudget$
--- anchor
	cmd.Env = testEnv()
--- replace
	cmd.Env = os.Environ()
--- end

[the wait budget overrides the caller's own]
file scripts/mutate/main.go
run ^TestGoTest_GivesTheTestTheWaitBudget$
--- anchor
	if _, ok := os.LookupEnv(testWaitEnv); !ok {
--- replace
	if _, ok := os.LookupEnv(testWaitEnv); ok || !ok {
--- end
