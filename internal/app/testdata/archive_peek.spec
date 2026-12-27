# Red check for the archive peek (internal/app/archive_peek.go): each mutation
# neuters one decision and a named test must die.
#
#     go run ./scripts/mutate internal/app/testdata/archive_peek.spec
#
# TestArchivePeek_Pipeline_PauseActionHoldsTheJobUntilApproved is left out of
# the run line: a mutation that stops it passing costs one of its 30s waits.
# It kills 4 of the mutations below (the RAR magic, the pause action, and the
# two owed-filing ones) and none of them depends on it alone: the magic and
# pause ones also die to TestPeek_RARVolumeWithUnwantedMember_PausesTheJob,
# and both owed-filing ones to
# TestReconcile_FilesAFailBlockedJobAndHoldsAPauseBlockedOne. It still runs in
# go test.
#
# TestReconcile_FilesAFailBlockedJobAndHoldsAPauseBlockedOne calls the sweep
# itself, so the sweep's place in reconcileBeforeFirstTick is pinned by
# TestStart_FilesAnOwedJobInsideStart, which restarts over a
# real queue.

pkg ./internal/app/
run TestPeek_|TestArchivePeek_Pipeline_FailAction|TestBlockForUnwanted_|TestReevaluateStall_ABlocked|TestArchiveMemberNames|TestReconcile_FilesAFail|TestStart_FilesAnOwedJobInsideStart
timeout 10m

[a file with a failed article is read anyway]
file internal/app/archive_peek.go
run ^TestPeek_SkipsWhenItShould$
--- anchor
	if p == nil || hasFailedArticle(m, p, fc.FileIdx) {
--- replace
	if p == nil {
--- end

[the off action does not stop the peek]
file internal/app/archive_peek.go
run ^TestPeek_SkipsWhenItShould$
--- anchor
	if rules.Action() == unwanted.ActionOff {
--- replace
	if false {
--- end

[a par2 file is never identified]
file internal/app/archive_peek.go
run ^TestPeek_Par2DeclaredNameBlocks$
--- anchor
	if !isPar2 {
--- replace
	if !isPar2 || true {
--- end

[a RAR is never identified by its magic]
file internal/app/archive_peek.go
run ^TestPeek_ObfuscatedNameIsIdentifiedByMagic$
--- anchor
	if isRAR {
--- replace
	if isRAR && false {
--- end

[the pause action does not pause]
file internal/app/archive_peek.go
run ^TestPeek_RARVolumeWithUnwantedMember_PausesTheJob$
--- anchor
	moved, err := app.dispatcher.BlockUnwanted(j, action == unwanted.ActionPause)
--- replace
	moved, err := app.dispatcher.BlockUnwanted(j, false)
--- end

[the fail action does not file the job]
file internal/app/archive_peek.go
run ^TestPeek_RARVolumeWithUnwantedMember_FailsTheJob$
--- anchor
	if action == unwanted.ActionFail {
--- replace
	if false {
--- end

[the failed job is filed straight after the peek, before the file is marked complete]
file internal/app/app.go
run ^TestPeek_FailActionFilesTheJobAfterTheFileIsMarkedComplete$
--- anchor
		unwantedFail = app.peekArchiveForUnwanted(j, fc)
--- replace
		unwantedFail = app.peekArchiveForUnwanted(j, fc)
		if unwantedFail != "" {
			app.finalizeRegistered(j, unwantedFail, true)
			unwantedFail = ""
		}
--- end

[the failed job is never filed after the mark]
file internal/app/app.go
run ^TestPeek_FailActionFilesTheJobAfterTheFileIsMarkedComplete$
--- anchor
	app.fileOwedUnwantedFailure(j, unwantedFail)
--- replace
	_ = unwantedFail
--- end

[the filing is carried by the message alone, so a redelivery cannot file it]
file internal/app/app.go
run ^TestPeek_FailActionFilingSurvivesAnEvictionBeforeTheMark$
--- anchor
	app.fileOwedUnwantedFailure(j, unwantedFail)
--- replace
	if unwantedFail != "" {
		app.finalizeRegistered(j, unwantedFail, true)
	}
--- end

[the owed filing ignores the job's state]
file internal/app/unwanted.go
run ^TestReconcile_FilesAFailBlockedJobAndHoldsAPauseBlockedOne$
--- anchor
	if !ok || row.Header.Unwanted != unwanted.StateFailOwed {
--- replace
	if !ok {
--- end

[a pause-blocked job counts as owed]
file internal/app/unwanted.go
run ^TestReconcile_FilesAFailBlockedJobAndHoldsAPauseBlockedOne$
--- anchor
	if !ok || row.Header.Unwanted != unwanted.StateFailOwed {
--- replace
	if !ok || !row.Header.Unwanted.Blocked() {
--- end

[a paused job no longer owes its filing, as before #1033]
file internal/app/unwanted.go
run ^TestReconcile_FilesAFailBlockedJobAndHoldsAPauseBlockedOne$
--- anchor
	if !ok || row.Header.Unwanted != unwanted.StateFailOwed {
--- replace
	if !ok || row.Header.Unwanted != unwanted.StateFailOwed || j.Intent() != job.IntentRun {
--- end

[the startup sweep hydrates a job before checking that it owes a filing]
file internal/app/startup_reconcile.go
run ^TestReconcile_FilesAFailBlockedJobAndHoldsAPauseBlockedOne$
--- anchor
		if _, owed := app.unwantedFilingOwed(j); !owed {
--- replace
		if _, owed := app.unwantedFilingOwed(j); !owed && false {
--- end

[the startup sweep files nothing]
file internal/app/startup_reconcile.go
run ^TestStart_FilesAnOwedJobInsideStart$
--- anchor
	return app.fileOwedUnwantedFailures(ctx)
--- replace
	return nil
--- end

[a par2 file that fails to parse is not reported as an error]
file internal/app/archive_peek.go
run ^TestArchiveMemberNames$
--- anchor
		return nil, "par2", fmt.Errorf("parse par2 file: %w", err)
--- replace
		_ = err
--- end

[the recorded filename is never used to locate the file]
file internal/app/archive_peek.go
run ^TestPeek_PathFallsBackToTheRecordedFilename$
--- anchor
	} else if name := p.FileFilename(fc.FileIdx); name != "" {
--- replace
	} else if name := p.FileFilename(fc.FileIdx); name != "" && false {
--- end

[a call that lost the race to block still acts]
file internal/app/archive_peek.go
run ^TestBlockForUnwanted_ALoserOfTheRaceDoesNotAct$
--- anchor
	if !moved {
--- replace
	if false {
--- end

[a hit leaves the running unpacker alive]
file internal/app/archive_peek.go
run ^TestPeek_HitWhileDirectUnpackRuns_AbortsIt$
--- anchor
	app.duOrch.abortJob(jobID)
--- replace
	_ = jobID
--- end

[a retry does not read the entry's blocked standing]
file internal/app/unwanted.go
run ^TestArchivePeek_Pipeline_FailActionFiltersMidDownload$
--- anchor
	if len(found) == 0 && !priorBlock {
--- replace
	if len(found) == 0 && (!priorBlock || true) {
--- end

[a retry does not pass the entry's blocked standing to the check]
file internal/app/app.go
run ^TestArchivePeek_Pipeline_FailActionFiltersMidDownload$
--- anchor
allowUnwanted || entry.Unwanted == unwanted.StateApproved, entry.Unwanted == unwanted.StateBlocked)
--- replace
allowUnwanted || entry.Unwanted == unwanted.StateApproved, false)
--- end

[par2-declared archive volumes are judged]
file internal/app/archive_peek.go
run ^TestPeek_WhitelistRealPar2AndVolumeNamesStayExempt$
--- anchor
		if unpack.Classify(f.FileName) != unpack.UnknownArchive || par2.IsPar2Name(f.FileName) {
--- replace
		if unpack.Classify(f.FileName) != unpack.UnknownArchive && false || par2.IsPar2Name(f.FileName) {
--- end

[par2-declared par2 files are judged]
file internal/app/archive_peek.go
run ^TestPeek_WhitelistRealPar2AndVolumeNamesStayExempt$
--- anchor
		if unpack.Classify(f.FileName) != unpack.UnknownArchive || par2.IsPar2Name(f.FileName) {
--- replace
		if unpack.Classify(f.FileName) != unpack.UnknownArchive || par2.IsPar2Name(f.FileName) && false {
--- end

[a RAR 1.5-4.x volume is skipped by its version again]
file internal/app/archive_peek.go
run ^TestPeek_RAR4VolumeIsListedWithoutForkingUnrar$
--- anchor
	isRAR, err := rarheader.IsRAR(path)
--- replace
	isRAR, err := rarheader.IsRAR(path)
	if ver, _ := rarheader.Version(path); isRAR && ver != 5 {
		return nil, "rar", fmt.Errorf("rar 1.5-4.x volume skipped")
	}
--- end

[a volume the engine cannot list goes to the unrar fallback]
file internal/app/archive_peek.go
run ^TestPeek_RAR4VolumeIsListedWithoutForkingUnrar$
--- anchor
		info, err := rarheader.InspectNative(path)
--- replace
		info, err := rarheader.Inspect(nil, path)
--- end

[the par2 exemption is the substring test again, so evil.par2.exe is skipped]
file internal/app/archive_peek.go
run ^TestPeek_Par2LookalikeNamesAreJudged$
--- anchor
|| par2.IsPar2Name(f.FileName) {
--- replace
|| job.IsPar2File(f.FileName) {
--- end

[the unpacker feed does not refuse a blocked job]
file internal/app/directunpack_orchestrator.go
run ^TestPeek_FlaggedVolumeIsNotFedToDirectUnpack$
--- anchor
	if st, _ := app.dispatcher.UnwantedState(jobID); st.Blocked() {
--- replace
	if st, _ := app.dispatcher.UnwantedState(jobID); st.Blocked() && false {
--- end

[the unpacker feed refuses only a pause-blocked job]
file internal/app/directunpack_orchestrator.go
run ^TestPeek_FailOwedJobIsNotFedToDirectUnpack$
--- anchor
	if st, _ := app.dispatcher.UnwantedState(jobID); st.Blocked() {
--- replace
	if st, _ := app.dispatcher.UnwantedState(jobID); st.Blocked() && st.ForHistory() == st {
--- end
