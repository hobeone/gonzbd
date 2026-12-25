pkg ./internal/downloader/
run ^(TestDownloader_InFlightArticlesCountsOnlyRegisteredInstances|TestDownloader_StopClearsBufferedInFlightArticles)$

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

[Stop does not clear tracker in-flight entries]
file internal/downloader/downloader.go
--- anchor
	d.wg.Wait()
	d.tracker.ClearInFlight()
	close(d.completions)
--- replace
	d.wg.Wait()
	close(d.completions)
--- end
