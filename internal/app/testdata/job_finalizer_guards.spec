# Small single-file mutation guards for internal/app/job_finalizer.go (larger topic specs live alongside).
pkg ./internal/app/
run ^(TestPersistAndCommit_DropsTheJobsFileInfo|TestFinalizer_RemoveError_RetriesAndSucceeds)$

# --- finalizer_forget_fileinfo ---
# Once the job has left the dispatcher nothing can re-register its files, so
# this forget is the one that bounds the pipeline's file-info cache.

[the finalizer leaves the job's file info]
file internal/app/job_finalizer.go
run TestPersistAndCommit_DropsTheJobsFileInfo$
--- anchor
			app.pipeline.forgetJob(jobID)
--- replace
			_ = jobID
--- end

# --- finalizer_remove_retry ---

[finalizer dispatcher remove retry neutered]
file internal/app/job_finalizer.go
run TestFinalizer_RemoveError_RetriesAndSucceeds
--- anchor
		if err != nil && !errors.Is(err, dispatch.ErrNotFound) && occupyCtx.Err() == nil {
--- replace
		if false {
--- end
