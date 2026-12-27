pkg ./internal/app/
run TestPermanentArticleFailure_LeavesTheVolumeHeldUntilReleased|TestMaybeReleaseRecoveryVolumes_MarksThePolicyForCheckpointing

# A fetch policy reaches job_files because its one writer records the change
# (pinned in internal/job/testdata/fetch_policy_changes.spec) and the
# recorder's flush takes it (#858).

[the flush does not take the recorded changes]
file internal/app/record.go
--- anchor
	r.takeFetchPolicyChanges()
	live := r.liveInstances()
--- replace
	live := r.liveInstances()
--- end
