pkg ./internal/app/
run ^(TestAddJob_DifferentMD5RepostIsNotDuplicate|TestAddJob_HistoryMD5DuplicateSkipsFailedEntries|TestAddJob_ForcedDuplicateKeepsBothBackups|TestDetectDuplicateNZB|TestDetectDuplicateNZB_SnapshotsQueueBeforeHistorySearch|TestApplication_EdgeCases|TestBuildHistoryEntry_CarriesMD5|TestEnqueuePostProc_CompletedJobIsDuplicateAfterFinalizing)$

[failed queue row treated as duplicate again]
file internal/app/app.go
--- anchor
			if row.View.Outcome == job.OutcomeFailed || row.View.Outcome == job.OutcomeUnrecoverable {
--- replace
			if row.View.Outcome == job.OutcomeUnrecoverable {
--- end

[unrecoverable queue row treated as duplicate again]
file internal/app/app.go
--- anchor
			if row.View.Outcome == job.OutcomeFailed || row.View.Outcome == job.OutcomeUnrecoverable {
--- replace
			if row.View.Outcome == job.OutcomeFailed {
--- end

[settled queue row with failed history treated as duplicate again]
file internal/app/app.go
--- anchor
			if row.View.Outcome.IsSettled() && failedHistoryIDs[row.ID] {
--- replace
			if false && failedHistoryIDs[row.ID] {
--- end

[unsettled queue row with failed history skipped]
file internal/app/app.go
--- anchor
			if row.View.Outcome.IsSettled() && failedHistoryIDs[row.ID] {
--- replace
			if failedHistoryIDs[row.ID] {
--- end

[failed history entry treated as duplicate again]
file internal/app/app.go
--- anchor
				if entry.Status == string(constants.StatusFailed) {
--- replace
				if false && entry.Status == string(constants.StatusFailed) {
--- end

[history loop checks only first row]
file internal/app/app.go
--- anchor
				if entry.Status == string(constants.StatusFailed) {
					if failedHistoryIDs == nil {
						failedHistoryIDs = make(map[string]bool)
					}
					failedHistoryIDs[entry.NzoID] = true
					continue
				}
				isDuplicate = true
				dupReason = fmt.Sprintf("found in history DB (MD5: %q)", entry.NzoID)
				break
--- replace
				if entry.Status == string(constants.StatusFailed) {
					if failedHistoryIDs == nil {
						failedHistoryIDs = make(map[string]bool)
					}
					failedHistoryIDs[entry.NzoID] = true
					break
				}
				isDuplicate = true
				dupReason = fmt.Sprintf("found in history DB (MD5: %q)", entry.NzoID)
				break
--- end

[history duplicate check disabled completely]
file internal/app/app.go
--- anchor
				isDuplicate = true
				dupReason = fmt.Sprintf("found in history DB (MD5: %q)", entry.NzoID)
--- replace
				isDuplicate = false
				dupReason = fmt.Sprintf("found in history DB (MD5: %q)", entry.NzoID)
--- end

[filename backup probe restored]
file internal/app/app.go
--- anchor
	if !isDuplicate {
		return false, ""
--- replace
	if !isDuplicate && filename != "" {
		if _, err := os.Stat(filepath.Join(app.config.GetGeneral().AdminDir, "nzb", filepath.Base(filename)+".gz")); err == nil {
			isDuplicate = true
		}
	}
	if !isDuplicate {
		return false, ""
--- end

[enqueuePostProc drops MD5 hand-over]
file internal/app/app.go
--- anchor
			NZBBackup:            hdr.NZBBackup,
			MD5:                  hdr.MD5,
			Category:             hdr.Category,
--- replace
			NZBBackup:            hdr.NZBBackup,
			Category:             hdr.Category,
--- end

[buildHistoryEntry drops MD5Sum]
file internal/app/history_helper.go
--- anchor
		NZBBackup:    ppJob.NZBBackup,
		MD5Sum:       ppJob.MD5,
		Category:     ppJob.Category,
--- replace
		NZBBackup:    ppJob.NZBBackup,
		Category:     ppJob.Category,
--- end

[queue snapshot taken after history search]
file internal/app/app.go
--- anchor
	if !isDuplicate && md5 != "" {
		for _, row := range rows {
--- replace
	if !isDuplicate && md5 != "" {
		rows = app.dispatcher.List()
		for _, row := range rows {
--- end
