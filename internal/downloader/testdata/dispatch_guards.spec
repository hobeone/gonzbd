# Small single-file mutation guards for internal/downloader/dispatch.go (larger topic specs live alongside).
pkg ./internal/downloader/
run ^(TestFetchArticle_FetchCountsNNTPNoArticle|TestBuildDispatchPlan_PropagationDelayHoldsBack|TestBuildDispatchPlan_SkipsNonFetchingJob|TestHasDownloadableJobs_SkipsNonFetchingJob|TestDecodePayload_UUPartGreaterThanOneRejected|TestDecodePayload_UUFirstSegmentStillDecodes|TestDecodePayload_YencNoYPartRejectedForNonFirstSegment|TestDecodePayload_YencNoYPartStillDecodesForFirstSegment|TestProcessFetchedArticle_OffsetUnknownForPartIsTerminal)$

# --- body_430_good_connection ---

[neuter srv.RecordGoodConnection on BODY 430 ErrNoArticle]
file internal/downloader/dispatch.go
run TestFetchArticle_FetchCountsNNTPNoArticle$
--- anchor
			// The server definitively said no. Try-list entry is
			// retained so we won't retry here; connection is
			// healthy — reuse it.
			srv.RecordGoodConnection()
			telemetry.PipelineErrors.Add(telemetry.ErrClassNNTPNoArticle, 1)
--- replace
			// The server definitively said no. Try-list entry is
			// retained so we won't retry here; connection is
			// healthy — reuse it.
			telemetry.PipelineErrors.Add(telemetry.ErrClassNNTPNoArticle, 1)
--- end

# --- downloadable_semantics ---

[a propagation-delayed job is dispatched anyway]
file internal/downloader/dispatch.go
run TestBuildDispatchPlan_PropagationDelayHoldsBack
--- anchor
		if opts.propagationDelay > 0 && opts.now.Before(j.Added().Add(opts.propagationDelay)) {
--- replace
		if false {
--- end

# --- fetching_gate ---

[forEachUnfinishedArticle never skips a non-Fetching job]
file internal/downloader/dispatch.go
run TestBuildDispatchPlan_SkipsNonFetchingJob|TestHasDownloadableJobs_SkipsNonFetchingJob
--- anchor
		if !row.View.Running || row.View.State != job.Fetching {
--- replace
		if false {
--- end

[hasDownloadableJobs never skips a non-Fetching job]
file internal/downloader/dispatch.go
run TestBuildDispatchPlan_SkipsNonFetchingJob|TestHasDownloadableJobs_SkipsNonFetchingJob
--- anchor
		if row.View.State == job.Fetching || (row.View.State == job.StateUnset && row.View.Next == job.Fetching) {
--- replace
		if true {
--- end

# --- offset_unknown_for_part ---

[E5 guard neutered on the UU branch: a UU decode for segment > 1 claims offset 0 instead of being rejected — the shipped #346 bug]
file internal/downloader/dispatch.go
run TestDecodePayload_UUPartGreaterThanOneRejected|TestDecodePayload_UUFirstSegmentStillDecodes|TestDecodePayload_YencNoYPartRejectedForNonFirstSegment|TestDecodePayload_YencNoYPartStillDecodesForFirstSegment|TestProcessFetchedArticle_OffsetUnknownForPartIsTerminal
--- anchor
			if requestedPartNumber > 1 {
--- replace
			if false {
--- end

[E5 guard neutered on the yEnc branch: a yEnc body with no =ypart line claims offset 0 for segment > 1 instead of being rejected — the same #346 bug from the other decoder]
file internal/downloader/dispatch.go
run TestDecodePayload_UUPartGreaterThanOneRejected|TestDecodePayload_UUFirstSegmentStillDecodes|TestDecodePayload_YencNoYPartRejectedForNonFirstSegment|TestDecodePayload_YencNoYPartStillDecodesForFirstSegment|TestProcessFetchedArticle_OffsetUnknownForPartIsTerminal
--- anchor
		if !article.HasOffset && requestedPartNumber > 1 {
--- replace
		if false {
--- end
