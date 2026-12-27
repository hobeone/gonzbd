pkg ./internal/app/
run ^(TestRecorder_UntrustAfterInFlightSuccessfulFlushWins|TestRecorder_UntrustAfterInFlightFailedFlushWins)$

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
