# Small single-file mutation guards for internal/app/app.go (larger topic specs live alongside).
pkg ./internal/app/
run ^(TestMaybeReleaseRecoveryVolumes_RespectsRepairPolicy|TestCompleteFinalizedFile_EvictedAfterTheResidencyCheckIsMarked|TestCompleteFinalizedFile_EvictedBeforeTheResidencyCheckIsNotMarked|TestCompleteFinalizedFile_FeedsTheLastVolumeBeforeReportingTheDownload|TestServerControls_DelegateToTheDownloader|TestFailMsgForCounters_UnwordedAndNil|TestLooseRecord_PausedJobReportsEstimateUntilResumed|TestStart_LeavesAJobRestoredPausedAtFetchingUnverified|TestPauseResumeDownloads_BroadcastQueueUpdated|TestReportDownloadComplete_RecordsTheFileBeforeTheReport|TestReportDownloadComplete_ReportsDespiteAFailedFlush|TestLooseRecord_ResumedCompletionSurvivesEviction|TestRetryHistoryJob_AbortsWhenTheAssemblerCannotForgetTheJob|TestRetryHistoryJob_InProcessRetryDownloads|TestRetryHistoryJob_NoJobCanTakeItsNameAfterTheRestore|TestRetryHistoryJob_AbortedRetryReturnsItsDirectoryAndItsName|TestRetryHistoryJob_RefusesANameAQueuedJobHasBeforeMovingAnything|TestLooseRecord_RetryShapeMismatchDeletesEveryRow|TestLooseRecord_UntrustedSurvivesEviction|TestLooseRecord_FailedCloseSyncReturnsArticlesToOutstanding)$

# --- assess_respects_policy ---
# maybeReleaseRecoveryVolumes's outcomeRepair branch un-deferring recovery
# volumes for a job whose Policy.Repair is false (#653: PP=0 never enters
# Repairing, so fetching them only spends bandwidth). Neutering the guard
# makes the branch release unconditionally, as it did before the fix.

[the outcomeRepair branch always releases, ignoring Policy.Repair]
file internal/app/app.go
run TestMaybeReleaseRecoveryVolumes_RespectsRepairPolicy$
--- anchor
		if !j.Policy().Repair {
--- replace
		if false {
--- end

# PR #686 review: a verdict WAS reached for a !Policy.Repair job even though
# it is not acted on, so the release reason must still be recorded. Dropping
# the call left the job looking like a verdict was never reached.

[PP=0 outcomeRepair drops SetPar2ReleaseReason]
file internal/app/app.go
run TestMaybeReleaseRecoveryVolumes_RespectsRepairPolicy$
--- anchor
			j.SetPar2ReleaseReason(reason)
			app.log.Info("on-demand par2: repair needed but the job's policy forbids repair; holding the volumes and finalizing",
--- replace
			app.log.Info("on-demand par2: repair needed but the job's policy forbids repair; holding the volumes and finalizing",
--- end

# --- complete_evict ---
# A completion whose job is evicted before the residency check is not marked,
# because the settle, the peek and the DirectUnpack feed may have been skipped
# (#868). (MarkFileComplete's own evicted-job path is pinned in
# internal/job/testdata/mark_complete_evicted.spec.)

[the residency check before the mark dropped]
file internal/app/app.go
run TestCompleteFinalizedFile_Evicted
--- anchor
		if !j.Resident() {
--- replace
		if false {
--- end

# --- directunpack_last_volume ---
# The last file's volume reaches the job's DirectUnpacker before the report
# that the download finished, from which the tick can launch the
# post-processing that collects the unpacker.

[the volume is fed after the download-finished report]
file internal/app/app.go
run TestCompleteFinalizedFile_FeedsTheLastVolumeBeforeReportingTheDownload$
--- anchor
	if pp := app.config.GetPostProc(); pp.DirectUnpack && pp.EnableUnrar && !fc.Resumed {
		app.duOrch.maybeStart(fc)
	}
	// A resumed completion neither marks the file nor dirties it: the
	// hydration or retry that finished it already committed complete = 1
	// (hydration through its SetComplete verdict; a retry through
	// verifyRetry's verdict and its retryFileStates row).
	//
	// The settle, the peek and the feed above each read the manifest and
	// do nothing for an evicted job, and the mark is what lets the job
	// reach Assessing. So a completion that finds the job evicted here is
	// not marked: one of them may have been skipped. The check reads
	// residency now, not at each step, so an eviction and a re-hydration
	// both landing after a step and before it go unseen. MarkFileComplete
	// itself needs only progress (#868), so an eviction after this check
	// still takes the mark, behind a settle, peek and feed that ran.
	if !fc.Resumed {
		if !j.Resident() {
			err := fmt.Errorf("job %s: %w", fc.Job.ID(), job.ErrNotResident)
			app.logQueueWriteFailure("mark file complete", fc.Job.ID(), fc.FileIdx, err)
			return err
		}
		if app.residentCheckedHook != nil {
			app.residentCheckedHook(j)
		}
		if err := j.MarkFileComplete(fc.FileIdx); err != nil {
			app.logQueueWriteFailure("mark file complete", fc.Job.ID(), fc.FileIdx, err)
			return err
		}
		app.markFileDirty(j, fc.FileIdx)
	}
--- replace
	if !fc.Resumed {
		if !j.Resident() {
			err := fmt.Errorf("job %s: %w", fc.Job.ID(), job.ErrNotResident)
			app.logQueueWriteFailure("mark file complete", fc.Job.ID(), fc.FileIdx, err)
			return err
		}
		if app.residentCheckedHook != nil {
			app.residentCheckedHook(j)
		}
		if err := j.MarkFileComplete(fc.FileIdx); err != nil {
			app.logQueueWriteFailure("mark file complete", fc.Job.ID(), fc.FileIdx, err)
			return err
		}
		app.markFileDirty(j, fc.FileIdx)
	}
	if reported, _ := app.reportDownloadComplete(j, app.dispatcher); reported && app.downloadReportedHook != nil {
		app.downloadReportedHook(fc.Job.ID())
	}
	if pp := app.config.GetPostProc(); pp.DirectUnpack && pp.EnableUnrar && !fc.Resumed {
		app.duOrch.maybeStart(fc)
	}
--- end

# --- downloader_delegation ---
# The server controls reach the downloader New installed.

[DisconnectAll drops the call]
file internal/app/app.go
run ^TestServerControls_DelegateToTheDownloader$
--- anchor
	app.downloader.DisconnectAll()
--- replace
	_ = app.downloader
--- end

[UnblockServer answers without asking the downloader]
file internal/app/app.go
run ^TestServerControls_DelegateToTheDownloader$
--- anchor
	return app.downloader.UnblockServer(name)
--- replace
	return name != ""
--- end

# --- failmsg_unworded ---
# A state failMsgForCounters' switch does not name is worded only when the
# caller says it is hopeless; with no progress there is no message at all.

[an unworded hopeless state gets no reason]
file internal/app/app.go
run TestFailMsgForCounters_UnwordedAndNil
--- anchor
		if hopeless {
			return fmt.Sprintf(
				"Aborted: %.1f MB failed (%s). Job is beyond repair",
--- replace
		if false {
			return fmt.Sprintf(
				"Aborted: %.1f MB failed (%s). Job is beyond repair",
--- end

[every unworded state is worded]
file internal/app/app.go
run TestFailMsgForCounters_UnwordedAndNil
--- anchor
		if hopeless {
			return fmt.Sprintf(
				"Aborted: %.1f MB failed (%s). Job is beyond repair",
--- replace
		if true {
			return fmt.Sprintf(
				"Aborted: %.1f MB failed (%s). Job is beyond repair",
--- end

# --- no_startup_verifier ---

[Start hydrates every paused job before it returns]
file internal/app/app.go
run ^(TestStart_LeavesAJobRestoredPausedAtFetchingUnverified|TestLooseRecord_PausedJobReportsEstimateUntilResumed)$
--- anchor
	app.sweepOrphans(app.ctx)
--- replace
	app.sweepOrphans(app.ctx)
	for _, row := range app.dispatcher.List() {
		if j, ok := app.dispatcher.Job(row.ID); ok && j.Intent() == job.IntentPause {
			_ = app.dispatcher.LoadProgress(app.ctx, row.ID)
		}
	}
--- end

# --- pause_event ---

[PauseDownloads stops broadcasting]
file internal/app/app.go
run TestPauseResumeDownloads_BroadcastQueueUpdated
--- anchor
	app.downloader.Pause()
	app.mu.Unlock()
	// --- No lock held below this line ---
	app.emit(Event{Type: "queue_updated"})
--- replace
	app.downloader.Pause()
	app.mu.Unlock()
--- end

[ResumeDownloads stops broadcasting]
file internal/app/app.go
run TestPauseResumeDownloads_BroadcastQueueUpdated
--- anchor
	app.resumeLocked()
	app.mu.Unlock()
	// --- No lock held below this line ---
	app.emit(Event{Type: "queue_updated"})
--- replace
	app.resumeLocked()
	app.mu.Unlock()
--- end

# --- report_download_complete_flush ---

[the flush before the report skipped]
file internal/app/app.go
run TestReportDownloadComplete_
--- anchor
	err := app.recorder.flush(flushCtx)
	flushCancel()
	if err != nil {
		app.log.Warn("recorder flush before the download-complete report failed", "job", j.ID(), "err", err)
--- replace
	err := flushCtx.Err()
	flushCancel()
	if err != nil {
		app.log.Warn("recorder flush before the download-complete report failed", "job", j.ID(), "err", err)
--- end

[a failed flush withholds the report]
file internal/app/app.go
run TestReportDownloadComplete_
--- anchor
	return true, rep.AdvanceFrom(j, job.Fetching, job.Assessing)
--- replace
	if err != nil {
		return false, nil
	}
	return true, rep.AdvanceFrom(j, job.Fetching, job.Assessing)
--- end

# --- resumed_single_writer ---

[a resumed completion dirties the file again]
file internal/app/app.go
run TestLooseRecord_ResumedCompletionSurvivesEviction
--- anchor
		if err := j.MarkFileComplete(fc.FileIdx); err != nil {
			app.logQueueWriteFailure("mark file complete", fc.Job.ID(), fc.FileIdx, err)
			return err
		}
		app.markFileDirty(j, fc.FileIdx)
	}
--- replace
		if err := j.MarkFileComplete(fc.FileIdx); err != nil {
			app.logQueueWriteFailure("mark file complete", fc.Job.ID(), fc.FileIdx, err)
			return err
		}
	}
	app.markFileDirty(j, fc.FileIdx)
--- end

# --- retry_forget_job ---
# A retry under the ID of a job that went through post-processing in this
# process needs the assembler's per-file tombstones cleared, so a ForgetJob
# that fails aborts the retry.

[a failed ForgetJob is only logged]
file internal/app/app.go
run Test(RetryHistoryJob_AbortsWhenTheAssemblerCannotForgetTheJob|RetryHistoryJob_InProcessRetryDownloads)$
--- anchor
			return fmt.Errorf("app: retry %s: clear the assembler's tombstones: %w", jobID, err)
--- replace
			_ = err
--- end

# --- retry_name_claim ---
# The retry claims its name in the registry before it moves the directory.

[the retry moves the directory without claiming its name]
file internal/app/app.go
run TestRetryHistoryJob_NoJobCanTakeItsNameAfterTheRestore|TestRetryHistoryJob_AbortedRetryReturnsItsDirectoryAndItsName|TestRetryHistoryJob_RefusesANameAQueuedJobHasBeforeMovingAnything
--- anchor
	releaseName, err := app.dispatcher.ReserveName(jobID, j.Name())
--- replace
	releaseName, err := func() {}, error(nil)
--- end

# The claim lives only as long as the retry.

[the retry never releases its name]
file internal/app/app.go
run TestRetryHistoryJob_NoJobCanTakeItsNameAfterTheRestore|TestRetryHistoryJob_AbortedRetryReturnsItsDirectoryAndItsName|TestRetryHistoryJob_RefusesANameAQueuedJobHasBeforeMovingAnything
--- anchor
	defer releaseName()
--- replace
	_ = releaseName
--- end

# --- rows_fit_manifest ---
# A retry deletes every row when one does not fit the re-parsed manifest, by
# the shared range predicate.

[rowsFitManifest drops the shared predicate]
file internal/app/app.go
run ^TestLooseRecord_RetryShapeMismatchDeletesEveryRow$
--- anchor
		if !m.ArticleInFile(r.FileIdx, r.ArtIdx) {
--- replace
		if r.FileIdx < 0 || r.FileIdx >= m.NumFiles() {
--- end

# --- sync_seam ---
# The syncFile seam reaches the assembler through New; production leaves it
# nil and the assembler fsyncs the handle itself.

[the seam is not handed to the assembler]
file internal/app/app.go
run ^(TestLooseRecord_UntrustedSurvivesEviction|TestLooseRecord_FailedCloseSyncReturnsArticlesToOutstanding)$
--- anchor
		SyncFile:            app.syncFile,
--- replace
		SyncFile:            nil,
--- end
