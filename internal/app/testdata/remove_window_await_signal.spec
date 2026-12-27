pkg ./internal/app/
run Test(RemoveJob_EndsThePostProcessingAdmission|RemoveJob_DuringTheDirectUnpackWait_PostProcessingDoesNotRun|EnqueuePostProc_RemovedBeforeItsHandOver_ReleasesTheJob|RemoveJob_InterruptsTheDirectUnpackWait|RemoveJob_ReleasesAJobPostProcessingFinishesAfterTheAbort|Fail_FromFetching_AbortsTheDirectUnpack|HandOver_AfterTheDownloadFinished_KeepsTheDirectUnpackResults|Application_IsPipelineHealthy)$

# The waits in these tests end on an event (a Wake, a hook, the enqueue
# goroutines returning, the post-processor's worker stopping) and not on a
# clock; each mutation removes one of those events or what it reports.

[the Fetching worker never wakes the downloader]
file internal/app/runner.go
--- anchor
	if w, ok := dl.(interface{ Wake() }); ok {
		w.Wake()
	}
--- replace
	_ = dl
--- end

[RemoveJob never reaches its abort-gap hook]
file internal/app/app.go
--- anchor
	if app.removeAbortGapHook != nil {
		app.removeAbortGapHook(id)
	}
--- replace
	_ = id
--- end
