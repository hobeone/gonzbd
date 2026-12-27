# Small single-file mutation guards for internal/dispatch/store/store.go (larger topic specs live alongside).
pkg ./internal/dispatch/store/
run ^(TestStore_AllHeaderFieldsAndTimestampsSurviveRoundTrip|TestStore_RoundTripsEveryAxis|TestStore_RoundTripsEveryPolicyCombination|TestStore_RoundTripsEveryEnumMember|TestStore_RefusesAnUndeclaredUnwantedState|TestStore_LoadOrdersBySortKeyThenID|TestStore_SaveUpdatesAnExistingRow|TestStore_DeleteRemovesARow|TestStore_DeleteAnAbsentRowIsNotAnError|TestStore_LoadRejectsAnOutOfRangeEnum|TestStore_LoadSaturatesAnOutOfRangePP|TestStore_SurfacesDatabaseErrors)$

# --- par2_reason_persist ---

[Save stops persisting par2_release_reason]
file internal/dispatch/store/store.go
run TestStore_AllHeaderFieldsAndTimestampsSurviveRoundTrip
--- anchor
		p.Header.Added, p.DownloadStarted, p.DownloadFinished, p.Par2ReleaseReason,
--- replace
		p.Header.Added, p.DownloadStarted, p.DownloadFinished, "",
--- end

# --- stamp_codec ---

[Save stops persisting download_started]
file internal/dispatch/store/store.go
run TestStore_AllHeaderFieldsAndTimestampsSurviveRoundTrip
--- anchor
		p.Header.Added, p.DownloadStarted, p.DownloadFinished, p.Par2ReleaseReason,
--- replace
		p.Header.Added, int64(0), p.DownloadFinished, p.Par2ReleaseReason,
--- end

[Save stops persisting download_finished]
file internal/dispatch/store/store.go
run TestStore_AllHeaderFieldsAndTimestampsSurviveRoundTrip
--- anchor
		p.Header.Added, p.DownloadStarted, p.DownloadFinished, p.Par2ReleaseReason,
--- replace
		p.Header.Added, p.DownloadStarted, int64(0), p.Par2ReleaseReason,
--- end

# --- unwanted ---

[Save drops the unwanted state]
file internal/dispatch/store/store.go
run TestStore_
--- anchor
		p.Header.Unwanted,
--- replace
		0,
--- end
