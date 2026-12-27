# Small single-file mutation guards for internal/app/runner.go (larger topic specs live alongside).
pkg ./internal/app/
run ^(TestAppRunner_EveryStateReportsExactlyOnce|TestAppRunner_EveryStateDischargesCompletionContract|TestApplication_Shutdown_WedgedComponent)$

# --- runner_report ---

[fetching fails to report]
file internal/app/runner.go
run TestAppRunner_EveryStateReportsExactlyOnce
--- anchor
	case job.Fetching:
		go r.runFetch(ctx, id)
--- replace
	case job.Fetching:
		// do not run or report
--- end

# --- runner_stopping_yield ---

[stopping does not yield immediately]
file internal/app/runner.go
run TestAppRunner_EveryStateDischargesCompletionContract|TestApplication_Shutdown_WedgedComponent
--- anchor
	if r.app.stopping.Load() {
--- replace
	if false {
--- end
