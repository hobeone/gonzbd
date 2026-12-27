pkg ./internal/app/
run TestLooseRecord_RestoresTheStoredFetchPolicy|TestRetryHistoryJob_ConfigurationIsHonoured|TestRetryHistoryJob_PriorRulingDoesNotSurvive|TestRetryHistoryJob_SurvivesEviction|TestAddJob_FreshRecoveryVolumeSurvivesEviction|TestMaybeReleaseRecoveryVolumes_MarksThePolicyForCheckpointing|TestRetryHistoryJob_ResumesCompletedFilesFromTheRecord|TestInstallVerification_RestoresThePolicyOnlyWhenAsked

# A job's par2 fetch policy is derived at construction, from live config. Every
# mutation below reintroduces one of the ways a value that was NOT derived --
# a previous attempt's verdict, or a seed default -- reached a live job instead
# (#329).
#
# The four sites are separable and each is pinned by a different test, which is
# the point: they are four distinct doors onto one invariant, not one guard
# written four times.

# Hydration is the one case where the persisted policy IS the current truth, so
# residency must restore it. Dropping this call reverts every hydrated job to
# the FetchAlways zero value, re-activating volumes the oracle had ruled out.
[hydration does not restore the persisted policy]
file internal/app/residency.go
--- anchor
			RestorePolicy: restorePolicy,
--- replace
			RestorePolicy: false,
--- end

# The retry path must NOT apply the retained policy: it is the failed attempt's
# verdict, computed against contents the retry is about to change. The FAILED
# entry keeps its job_files rows, so the retry's verification reads that
# policy and must not install it.
[the retry path applies a policy it did not derive]
file internal/app/app.go
--- anchor
	return installVerification(j, nil, files, rows, res, false, app.log, nil)
--- replace
	return installVerification(j, nil, files, rows, res, true, app.log, nil)
--- end

# Correcting memory is not enough: the persisted row is a second door, which
# a restart's hydration reads. The retry commits every file's state through
# the recorder before the job is registered.
[the retry does not commit the corrected row before requeueing]
file internal/app/app.go
--- anchor
		if err := app.recorder.apply(context.Background(), j, nil, retryFileStates(j)...); err != nil {
--- replace
		if err := error(nil); err != nil {
--- end

# A verdict that moves the policy no longer marks the job itself: the policy's
# one writer records the change (pinned in internal/job/testdata/fetch_policy_changes.spec)
# and the recorder's flush takes it (#858, pinned in fetch_policy_record.spec against
# TestPermanentArticleFailure_LeavesTheVolumeHeldUntilReleased), while
# TestMaybeReleaseRecoveryVolumes_MarksThePolicyForCheckpointing, run here,
# pins that both verdicts' changes are taken.

# The ingest path's instance, and the unconditional one: seedJobFiles wrote a
# hardcoded 0 (FetchAlways) while BuildIngestJob had already put FetchIfNeeded
# in memory, so the row disagreed from the moment it existed -- for every
# on-demand-par2 job, with no retry involved.
#
# The policy handed to the store is mutated, NOT the SQL. Changing the
# statement's placeholder count produces a SQLite argument-count error, which
# is red for a reason that proves nothing about the test.
[the seed writes the default instead of the derived policy]
file internal/app/app.go
--- anchor
			FetchPolicy:  uint8(j.FileFetchPolicy(i)),
--- replace
			FetchPolicy:  0,
--- end
