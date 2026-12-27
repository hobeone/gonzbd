pkg ./internal/app/
run TestBuildHistoryEntry_FinalizeFailureUsesDownloadDir

[the history entry ignores a failed job]
file internal/app/history_helper.go
--- anchor
	if ppJob.Failed() {
--- replace
	if false {
--- end

[failed job leaves Storage at FinalDir]
file internal/app/history_helper.go
--- anchor
		entry.Storage = ppJob.DownloadDir
--- replace
		_ = ppJob.DownloadDir
--- end

[failed job leaves Path at FinalDir]
file internal/app/history_helper.go
--- anchor
		entry.Path = ppJob.DownloadDir
--- replace
		_ = ppJob.DownloadDir
--- end
