pkg ./internal/app/
run ^(TestAddJob_DifferentMD5RepostIsNotDuplicate|TestAddJob_HistoryMD5DuplicateSkipsFailedEntries|TestDetectDuplicateNZB|TestApplication_EdgeCases|TestBuildHistoryEntry_CarriesMD5|TestEnqueuePostProc_CompletedJobIsDuplicateAfterFinalizing)$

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

[failed history entry treated as duplicate again]
file internal/app/app.go
--- anchor
				if entry.Status != string(constants.StatusFailed) {
--- replace
				if true {
--- end

[history loop checks only first row]
file internal/app/app.go
--- anchor
					isDuplicate = true
					dupReason = fmt.Sprintf("found in history DB (MD5: %q)", entry.NzoID)
					break
				}
			}
--- replace
					isDuplicate = true
					dupReason = fmt.Sprintf("found in history DB (MD5: %q)", entry.NzoID)
				}
				break
			}
--- end

[history duplicate check disabled completely]
file internal/app/app.go
--- anchor
				if entry.Status != string(constants.StatusFailed) {
					isDuplicate = true
--- replace
				if false {
					isDuplicate = true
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
