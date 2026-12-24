pkg ./internal/downloader/
run ^TestDownloader_InFlightArticlesCountsOnlyRegisteredInstances$

[InFlightArticles drops registered instance check]
file internal/downloader/downloader.go
--- anchor
		if d.registered(ref) {
			out[ref.jobID] += n
		}
--- replace
		out[ref.jobID] += n
--- end

[InFlightCounts overwrites instead of summing per-instance articles]
file internal/downloader/tracker.go
--- anchor
			out[instanceRef{jobID: k.jobID, inst: k.inst}] += n
--- replace
			out[instanceRef{jobID: k.jobID, inst: k.inst}] = n
--- end
