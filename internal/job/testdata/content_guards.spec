# Small single-file mutation guards for internal/job/content.go (larger topic specs live alongside).
pkg ./internal/job/
run ^(TestAttachObserver_RunsOnlyForASuccessfulAttach|TestSetAttachObserver_NilUninstalls|TestAttachContent_IsTheSoleConstructorOfThePair|TestRepairState_FailedBytesComeFromArticleSizes|TestResetForRetry_ClearsDownloadStamps|TestResetForRetry_UncompletesAFileWhoseOnlyGapIsAFailedArticle|TestResetForRetry_UncompletesAFileWithUndoneArticles|TestResetForRetry_LeavesFetchNeverAlone|TestAttachFiles_SetsRecoveryBytesFromTheTable|TestAttachContent_RefusesASecondAttach|TestRestoreProgressState_FiltersStampsTheSameWayBeforeAndAfterHydration)$

# --- attach_observer ---

[a nil observer is stored as a nil function]
file internal/job/content.go
run ^Test(AttachObserver_RunsOnlyForASuccessfulAttach|SetAttachObserver_NilUninstalls)$
--- anchor
	if fn == nil {
		j.attachObserver.Store(nil)
		return
	}
--- replace
--- end

[the observer runs for a refused attach too]
file internal/job/content.go
run ^Test(AttachObserver_RunsOnlyForASuccessfulAttach|SetAttachObserver_NilUninstalls)$
--- anchor
		if attached {
			j.notifyAttached()
		}
--- replace
		_ = attached
		j.notifyAttached()
--- end

# --- content_owner ---

[AttachFiles stops deriving progress and leaves it nil]
file internal/job/content.go
run TestAttachContent_IsTheSoleConstructorOfThePair
--- anchor
	j.progress = newJobProgress(ft, seed)
--- replace
	j.progress = nil
--- end

[Manifest returns nil,nil instead of ErrNotResident]
file internal/job/content.go
run TestAttachContent_IsTheSoleConstructorOfThePair
--- anchor
		return nil, fmt.Errorf("job %s: %w", j.id, ErrNotResident)
--- replace
		return nil, nil
--- end

# --- failed_bytes_from_sizes ---

[content failed bytes read as zero]
file internal/job/content.go
run TestRepairState_FailedBytesComeFromArticleSizes
--- anchor
	return j.progress.ContentFailedBytes()
--- replace
	return 0
--- end

# --- fetch_policy_owner ---
# ResetForRetry used to downgrade FetchNever to FetchIfNeeded, a third writer
# that existed only to repair the second one (RestoreFileMeta's unguarded
# overwrite). With the overwrite gone the repair has nothing to repair, and
# keeping it would silently re-enable on-demand par2 for a job whose owner had
# turned the feature off between attempts (#329).
#
# This mutation lives in the internal/job spec, not the internal/app one,
# because a spec runs `go test <pkg>` and only an internal/job test can kill
# it. After the ownership fix nothing on the retry path is ever FetchNever, so
# restoring the branch is a no-op there -- an app-side spec would report
# SURVIVED while proving nothing.

[ResetForRetry downgrades a discarded volume back to held]
file internal/job/content.go
run TestResetForRetry
--- anchor
		if unresolved {
			fp := &j.progress.files[fi]
			fp.Complete = false
			fp.AssembledCRC32 = 0
		}
	}
--- replace
		if unresolved {
			fp := &j.progress.files[fi]
			fp.Complete = false
			fp.AssembledCRC32 = 0
		}
		if j.progress.files[fi].Fetch == FetchNever {
			j.progress.files[fi].Fetch = FetchIfNeeded
		}
	}
--- end

# --- recovery_bytes_owner ---

[AttachFiles does not derive recoveryBytes from the table]
file internal/job/content.go
run TestAttachFiles_SetsRecoveryBytesFromTheTable
--- anchor
	j.recoveryBytes = ft.RecoveryBytes()
--- replace
	j.recoveryBytes = 0
--- end

# --- reset_stamps ---

[ResetForRetry stops clearing the download stamps]
file internal/job/content.go
run TestResetForRetry_ClearsDownloadStamps
--- anchor
	j.progress.clearDownloadStamps()
--- replace
	_ = j.progress
--- end

# --- restore_guards ---

[the re-attach guard neutered, so a second AttachFiles replaces the live record]
file internal/job/content.go
run TestAttachContent_RefusesASecondAttach|TestRestoreProgressState_FiltersStampsTheSameWayBeforeAndAfterHydration
--- anchor
	if j.progress != nil || j.fileTable != nil {
		return fmt.Errorf("job %s: AttachFiles: files already attached; use AttachArticles to install a manifest alongside existing progress", j.id)
	}
--- replace
	if false {
		return fmt.Errorf("job %s: AttachFiles: files already attached; use AttachArticles to install a manifest alongside existing progress", j.id)
	}
--- end

[the pre-hydration stamp filter dropped, so the two tiers disagree about a stamp this process could not have minted]
file internal/job/content.go
run TestAttachContent_RefusesASecondAttach|TestRestoreProgressState_FiltersStampsTheSameWayBeforeAndAfterHydration
--- anchor
	j.restoredDLStarted = jobStampOrZero(started)
	j.restoredDLFinished = jobStampOrZero(finished)
--- replace
	j.restoredDLStarted = started
	j.restoredDLFinished = finished
--- end
