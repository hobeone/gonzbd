# Small single-file mutation guards for internal/job/progress.go (larger topic specs live alongside).
pkg ./internal/job/
run ^(TestDownloadSeconds|TestAllFetchPolicies_Exhaustive|TestWrittenBytes)$

# --- download_seconds_clamp ---

[the one-second floor removed from DownloadSeconds]
file internal/job/progress.go
run TestDownloadSeconds
--- anchor
	return max(int64(p.downloadFinished.Sub(p.downloadStarted).Seconds()), 1)
--- replace
	return max(int64(p.downloadFinished.Sub(p.downloadStarted).Seconds()), -1<<62)
--- end

# --- fetch_policy_exhaustive ---

[a declared policy dropped from the list]
file internal/job/progress.go
run TestAllFetchPolicies_Exhaustive
--- anchor
		FetchAlways,
		FetchIfNeeded,
		FetchNever,
--- replace
		FetchAlways,
		FetchIfNeeded,
--- end

[the list carrying a duplicate instead of the third value]
file internal/job/progress.go
run TestAllFetchPolicies_Exhaustive
--- anchor
		FetchAlways,
		FetchIfNeeded,
		FetchNever,
--- replace
		FetchAlways,
		FetchIfNeeded,
		FetchIfNeeded,
--- end

# --- written_bytes_clamp ---

[written bytes does not clamp a torn read]
file internal/job/progress.go
run TestWrittenBytes
--- anchor
	return max(expected-failed-remaining, 0)
--- replace
	return expected - failed - remaining
--- end
