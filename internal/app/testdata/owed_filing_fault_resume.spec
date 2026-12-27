# Red check for #1033: a job the fail action blocked is filed after a restart
# whose hydration hit a storage fault, and its queue-only owed state is mapped
# via ForHistory when written to history. The dispatcher's resume-approval
# guards are pinned in internal/dispatch/testdata/{block_unwanted,unwanted_approval}.spec.
#
#     go run ./scripts/mutate internal/app/testdata/owed_filing_fault_resume.spec

pkg ./internal/app/
run ^TestFileOwedUnwantedFailures_StorageFaultThenUserResumeStillFiles$
timeout 5m

[the owed filing is read from the intent again, so the fault's pause drops it]
file internal/app/unwanted.go
--- anchor
	if !ok || row.Header.Unwanted != unwanted.StateFailOwed {
--- replace
	if !ok || !row.Header.Unwanted.Blocked() || j.Intent() != job.IntentRun {
--- end

[the history entry records the queue-only owed state]
file internal/app/history_helper.go
--- anchor
		Unwanted:     ppJob.Unwanted.ForHistory(),
--- replace
		Unwanted:     ppJob.Unwanted,
--- end
