pkg ./internal/app/
run ^(TestRetryHistoryJob_PrepareErrorAbortsTheRetry|TestReclaim_TakesOnlyWhatNothingReaches|TestReclaim_LogsAFailureAndStillUnlinksTheManifest|TestRemoveJob_ReclaimsAJobSomeoneElseRemoved|TestRemoveJob_ReclaimsAJobThatLeftTheQueueBeforeTheCall|TestRemoveJob_DisconnectAfterDispatcherRemoveStillClearsDurability|TestFinalize_KeepsTheRunsWhenConflictingEntryIsFailed|TestFinalize_PreservesDurabilityWhenHistoryLookupReturnsError|TestDropJobAlreadyInHistory_AppliesTheFailedRetentionRule|TestRemoveHistoryJob_ReclaimsTheFailedEntrysRuns|TestMarkHistoryCompleted_ReclaimsTheFailedEntrysRuns|TestAddJob_FailedAddLeavesNoOrphanArtifacts|TestStart_SweepsWhatNoDepartureReclaimed|TestSweepOrphans_ReportsWhatItCouldNotSweep|TestSweepOrphans_PreservesManifestOfUnrestoredQueueRow|TestRetryHistoryJob_RefusesWhileAnotherHolderHasTheID|TestFinalizer_PersistError_CleanupExecutes|TestPersistAndCommit_DropsDurabilityForACompletedJob)$
timeout 1m

[RemoveJob reports instead of cleaning up after someone else removed the job]
file internal/app/app.go
run ^TestRemoveJob_ReclaimsAJobSomeoneElseRemoved$
--- anchor
	if rmErr != nil && !errors.Is(rmErr, dispatch.ErrNotFound) {
--- replace
	if rmErr != nil {
--- end

[RemoveJob skips the reclaim after its own Remove]
file internal/app/app.go
run ^TestRemoveJob_DisconnectAfterDispatcherRemoveStillClearsDurability$
--- anchor
	delCtx, delCancel := context.WithTimeout(cleanupCtx, 5*time.Second)
	app.reclaim(delCtx, id)
--- replace
	delCtx, delCancel := context.WithTimeout(cleanupCtx, 5*time.Second)
	_ = delCtx
--- end

[finalize skips the reclaim]
file internal/app/job_finalizer.go
run ^TestPersistAndCommit_DropsDurabilityForACompletedJob$
--- anchor
		app.reclaim(delCtx, ppJob.Job.ID())
--- replace
		_ = delCtx
--- end

[startup reconciliation skips the reclaim]
file internal/app/durability.go
run ^TestDropJobAlreadyInHistory_AppliesTheFailedRetentionRule$
--- anchor
	app.reclaim(delCtx, jobID)
	delCancel()
}
--- replace
	_ = delCtx
	delCancel()
}
--- end

[a history delete skips the reclaim]
file internal/app/app.go
run ^TestRemoveHistoryJob_ReclaimsTheFailedEntrysRuns$
--- anchor
	app.reclaim(delCtx, ids[0], ids[1:]...)
--- replace
	_ = delCtx
--- end

[mark-completed skips the reclaim]
file internal/app/app.go
run ^TestMarkHistoryCompleted_ReclaimsTheFailedEntrysRuns$
--- anchor
	if err := app.historyRepo.MarkCompleted(ctx, id); err != nil {
		return err
	}
	delCtx, delCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer delCancel()
	app.reclaim(delCtx, id)
--- replace
	if err := app.historyRepo.MarkCompleted(ctx, id); err != nil {
		return err
	}
--- end

[a failed AddJob skips the reclaim]
file internal/app/app.go
run ^TestAddJob_FailedAddLeavesNoOrphanArtifacts$
--- anchor
	defer delCancel()
	app.reclaim(delCtx, jobID)
}
--- replace
	defer delCancel()
	_ = delCtx
}
--- end

[a retry that never entered the queue skips the reclaim]
file internal/app/app.go
run ^TestRetryHistoryJob_PrepareErrorAbortsTheRetry$
--- anchor
		defer delCancel()
		app.reclaim(delCtx, jobID)
	}()
--- replace
		defer delCancel()
		_ = delCtx
	}()
--- end

[Start skips the sweep]
file internal/app/app.go
run ^TestStart_SweepsWhatNoDepartureReclaimed$
--- anchor
	app.sweepOrphans(app.ctx)
--- replace
--- end

[the sweep leaves stranded manifests]
file internal/app/durability.go
run ^TestStart_SweepsWhatNoDepartureReclaimed$
--- anchor
	app.unlinkDepartedManifests(ids)
}
--- replace
	_ = ids
}
--- end

[reclaim unlinks the manifest of a job the dispatcher still holds]
file internal/app/durability.go
run ^TestReclaim_TakesOnlyWhatNothingReaches$
--- anchor
		if _, held := app.dispatcher.Job(jobID); held {
--- replace
		if _, held := app.dispatcher.Job(jobID); held && false {
--- end

[unlinkDepartedManifests unlinks the manifest of an unrestored queue row]
file internal/app/durability.go
run ^TestSweepOrphans_PreservesManifestOfUnrestoredQueueRow$
--- anchor
		if app.hasUnrestoredQueueRow(jobID) {
			continue
		}
--- replace
		if false {
			continue
		}
--- end

[hasUnrestoredQueueRow fails open on a database error]
file internal/app/durability.go
run ^TestSweepOrphans_PreservesManifestOfUnrestoredQueueRow$
--- anchor
	if err != nil {
		app.log.Warn("could not check dispatch_jobs before unlinking manifest; keeping manifest",
			"job", jobID, "err", err)
		return true
	}
--- replace
	if err != nil {
		app.log.Warn("could not check dispatch_jobs before unlinking manifest; keeping manifest",
			"job", jobID, "err", err)
		return false
	}
--- end

[hasUnrestoredQueueRow swallows a database error without logging]
file internal/app/durability.go
run ^TestSweepOrphans_PreservesManifestOfUnrestoredQueueRow$
--- anchor
	if err != nil {
		app.log.Warn("could not check dispatch_jobs before unlinking manifest; keeping manifest",
			"job", jobID, "err", err)
		return true
	}
--- replace
	if err != nil {
		_ = err
		return true
	}
--- end

[reclaim swallows a failed reclaim]
file internal/app/durability.go
run ^TestReclaim_LogsAFailureAndStillUnlinksTheManifest$
--- anchor
			app.log.Warn("could not reclaim a departed job's rows; the next startup's sweep will",
				"job", id, "more", len(more), "err", err)
--- replace
			_ = err
--- end

[reclaim leaves manifests when the rows could not be reclaimed]
file internal/app/durability.go
run ^TestReclaim_LogsAFailureAndStillUnlinksTheManifest$
--- anchor
	for _, jobID := range ids {
--- replace
	for _, jobID := range ids[:0] {
--- end

[the sweep swallows a failed row sweep]
file internal/app/durability.go
run ^TestSweepOrphans_ReportsWhatItCouldNotSweep$
--- anchor
			app.log.Warn("startup sweep of unreachable durability rows failed", "err", err)
--- replace
			_ = err
--- end

[the sweep swallows a failed manifest listing]
file internal/app/durability.go
run ^TestSweepOrphans_ReportsWhatItCouldNotSweep$
--- anchor
			app.log.Warn("startup sweep could not list the manifests", "err", err)
--- replace
			_ = err
--- end

[the sweep reports a missing manifests directory as a failure]
file internal/app/durability.go
run ^TestSweepOrphans_ReportsWhatItCouldNotSweep$
--- anchor
		if !os.IsNotExist(err) {
			app.log.Warn("startup sweep could not list the manifests", "err", err)
--- replace
		if true {
			app.log.Warn("startup sweep could not list the manifests", "err", err)
--- end

[RemoveJob skips the reclaim for a job that had already left the queue]
file internal/app/app.go
run ^TestRemoveJob_ReclaimsAJobThatLeftTheQueueBeforeTheCall$
--- anchor
		delCtx, delCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		app.reclaim(delCtx, id)
		delCancel()
		return fmt.Errorf("job %q not found", id)
--- replace
		return fmt.Errorf("job %q not found", id)
--- end

[mark-completed tells nobody]
file internal/app/app.go
run ^TestMarkHistoryCompleted_ReclaimsTheFailedEntrysRuns$
--- anchor
	app.reclaim(delCtx, id)
	app.emit(Event{Type: "history_updated"})
--- replace
	app.reclaim(delCtx, id)
--- end
