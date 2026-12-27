# Small single-file mutation guards for internal/app/record.go (larger topic specs live alongside).
pkg ./internal/app/
run ^(TestLooseRecord_CloseTimeFsyncFaultUntrusts|TestLooseRecord_FailedCloseSyncReturnsArticlesToOutstanding|TestRecorder_WriterLockWaitEndsWithTheWaitersCtx|TestRecorder_RunDoesNotFlushOnCancel|TestRecorder_CompleteNeverPrecedesItsRowUnderConcurrency|TestRecorder_UntrustPurgesPendingRows|TestRecorder_UntrustAfterInFlightSuccessfulFlushWins|TestRecorder_UntrustAfterInFlightFailedFlushWins|TestEnqueueResumedCompletion_StartDoesNotWaitForTheConsumer|TestEnqueueResumedCompletion_SenderExitsAtShutdown|TestHandleFileUntrusted_KeepsTheFilesNameForTheNextFlush|TestUntrustTimeout_LeavesTheCloseItsBudget)$

# --- close_sync_untrust ---
# An article a failed close-time fsync covered was marked Done by the recorder
# when its WriteAt returned. The failed fsync untrusts its file, which is what
# clears that Done bit and withdraws the buffered row. (The assembler-side
# fsync untrust triggers are pinned in internal/assembler/testdata/fsync_untrust.spec.)

[the untrust leaves the articles Done in memory]
file internal/app/record.go
run TestLooseRecord_FailedCloseSyncReturnsArticlesToOutstanding|TestLooseRecord_CloseTimeFsyncFaultUntrusts
--- anchor
	if err := j.UntrustFile(fileIdx); err != nil {
--- replace
	if err := error(nil); err != nil {
--- end

[the untrust does not purge the file's buffered rows]
file internal/app/record.go
run TestLooseRecord_FailedCloseSyncReturnsArticlesToOutstanding|TestLooseRecord_CloseTimeFsyncFaultUntrusts
--- anchor
	if fv.DeleteAll || len(fv.DeleteArtIdxs) > 0 {
--- replace
	if false {
--- end

# --- recorder_lock_wait ---
# The wait for wmu is bounded by each waiter's own ctx: an untrust on the
# assembler's worker must not wait out a holder that has no deadline.

[the writer lock is acquired ignoring the waiter's ctx]
file internal/app/record.go
run TestRecorder_WriterLockWaitEndsWithTheWaitersCtx$
--- anchor
	select {
	case r.wmu <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
--- replace
	r.wmu <- struct{}{}
	return nil
--- end

# --- recorder_run ---

[run flushes when cancelled]
file internal/app/record.go
run TestRecorder_RunDoesNotFlushOnCancel
--- anchor
		case <-ctx.Done():
			return
--- replace
		case <-ctx.Done():
			_ = r.flush(context.Background())
			return
--- end

# --- recorder_snapshot ---

[the dirty snapshot moved into a second critical section]
file internal/app/record.go
run TestRecorder_CompleteNeverPrecedesItsRowUnderConcurrency
--- anchor
	files := r.takeFilesLocked(live)
--- replace
	r.mu.Unlock()
	time.Sleep(time.Millisecond)
	r.mu.Lock()
	files := r.takeFilesLocked(live)
--- end

# --- recorder_untrust ---

[the purge dropped]
file internal/app/record.go
run TestRecorder_UntrustPurgesPendingRows
--- anchor
		r.purgeLocked(j, fv)
--- replace
		_ = fv
--- end

[the dirty-entry half of the purge dropped]
file internal/app/record.go
run TestRecorder_UntrustPurgesPendingRows
--- anchor
		delete(m, fv.FileIdx)
--- replace
		_ = fv
--- end

# --- recorder_writer_lock ---

[apply no longer takes the writer lock (successful in-flight flush)]
file internal/app/record.go
run ^TestRecorder_UntrustAfterInFlightSuccessfulFlushWins$
--- anchor
func (r *recorder) apply(ctx context.Context, j *job.Job, v []durability.FileVerdict, files ...durability.FileState) error {
	if err := r.lockWriter(ctx); err != nil {
		return err
	}
	defer r.unlockWriter()
--- replace
func (r *recorder) apply(ctx context.Context, j *job.Job, v []durability.FileVerdict, files ...durability.FileState) error {
--- end

[apply no longer takes the writer lock (failed in-flight flush)]
file internal/app/record.go
run ^TestRecorder_UntrustAfterInFlightFailedFlushWins$
--- anchor
func (r *recorder) apply(ctx context.Context, j *job.Job, v []durability.FileVerdict, files ...durability.FileState) error {
	if err := r.lockWriter(ctx); err != nil {
		return err
	}
	defer r.unlockWriter()
--- replace
func (r *recorder) apply(ctx context.Context, j *job.Job, v []durability.FileVerdict, files ...durability.FileState) error {
--- end

# --- resumed_sender ---
# A Resumed completion that finds the channel full is sent from a goroutine
# that gives up on app.ctx: it neither blocks Start, whose hydrations run
# before the consumer, nor outlives the app.

[the sender never gives up]
file internal/app/record.go
run ^(TestEnqueueResumedCompletion_StartDoesNotWaitForTheConsumer|TestEnqueueResumedCompletion_SenderExitsAtShutdown)$
--- anchor
		case <-ctx.Done():
			app.log.Info("resumed completion not delivered; the app is stopping",
--- replace
		case <-make(chan struct{}):
			_ = ctx
			app.log.Info("resumed completion not delivered; the app is stopping",
--- end

[the caller blocks on the send]
file internal/app/record.go
run ^(TestEnqueueResumedCompletion_StartDoesNotWaitForTheConsumer|TestEnqueueResumedCompletion_SenderExitsAtShutdown)$
--- anchor
	go func() {
		defer app.resumedInFlight.Add(-1)
--- replace
	func() {
		defer app.resumedInFlight.Add(-1)
--- end

# --- untrust_keeps_state ---

[the untrust no longer re-marks the file dirty]
file internal/app/record.go
run TestHandleFileUntrusted_KeepsTheFilesNameForTheNextFlush
--- anchor
		app.markFileDirty(j, fileIdx)
	}
	app.pipeline.forgetFile(jobID, fileIdx)
--- replace
	}
	app.pipeline.forgetFile(jobID, fileIdx)
--- end

# --- untrust_timeout ---
# An untrust runs inside CloseJobHandles, so its bound ends before the close's.

[the untrust bound equals the close bound]
file internal/app/record.go
run TestUntrustTimeout_LeavesTheCloseItsBudget$
--- anchor
const untrustTimeout = 2 * time.Second
--- replace
const untrustTimeout = 5 * time.Second
--- end
