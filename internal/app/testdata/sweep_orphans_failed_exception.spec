pkg ./internal/app/
run TestStart_SweepsWhatNoDepartureReclaimed|TestStart_SweepPreservesAFailedHistoryEntrysRuns
timeout 3m

[the startup sweep never runs]
file internal/app/durability.go
--- anchor
	if app.durable != nil {
		if err := app.durable.SweepOrphans(ctx); err != nil {
--- replace
	if false {
		if err := app.durable.SweepOrphans(ctx); err != nil {
--- end
