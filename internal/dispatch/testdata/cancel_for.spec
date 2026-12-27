pkg ./internal/dispatch/
run TestCancelJob_(LeavesALaterInstanceAlone|NilJobReturnsErrNotFound)$|TestCancel_(NoJobReturnsError|LatchesAndKicksForARegisteredJob)$|TestYieldedFor_JobMismatch_NoOpsAndPreservesNewAttempt$

[the matched instance is not latched]
file internal/dispatch/dispatch.go
run TestCancelJob_(LeavesALaterInstanceAlone|NilJobReturnsErrNotFound)$|TestCancel_(NoJobReturnsError|LatchesAndKicksForARegisteredJob)$
--- anchor
	if err := d.q.Cancel(j); err != nil {
		return fmt.Errorf("dispatch: Cancel(%s): %w", id, err)
--- replace
	if _, err := j, error(nil); err != nil {
		return fmt.Errorf("dispatch: Cancel(%s): %w", id, err)
--- end

[YieldedFor passes nil expected instance to lookupFor]
file internal/dispatch/worker.go
run ^TestYieldedFor_JobMismatch_NoOpsAndPreservesNewAttempt$
--- anchor
func (d *Dispatcher) YieldedFor(id string, expected *job.Job) error {
	j, ok := d.lookupFor(id, expected)
--- replace
func (d *Dispatcher) YieldedFor(id string, expected *job.Job) error {
	j, ok := d.lookupFor(id, nil)
--- end
