pkg ./internal/api/
run ^TestQueueAPI_VerifyingFiles$

[queueList drops VerifyingJobs snapshot]
file internal/api/queue.go
--- anchor
		inFlight = s.status.InFlightArticles()
		verifyingJobs = s.status.VerifyingJobs()
--- replace
		inFlight = s.status.InFlightArticles()
		_ = verifyingJobs
--- end

[queueList drops VerifyingJobs queue-level count]
file internal/api/queue.go
--- anchor
			Start:          start,
			VerifyingJobs:  len(verifyingJobs),
--- replace
			Start:          start,
			VerifyingJobs:  0,
--- end

[queueJobDetail ignores VerifyingJobs]
file internal/api/queue.go
--- anchor
		inFlight = s.status.InFlightArticles()[nzoID]
		verifying = s.status.VerifyingJobs()[nzoID]
--- replace
		inFlight = s.status.InFlightArticles()[nzoID]
		_ = verifying
--- end

[buildSlot drops VerifyingFiles field]
file internal/api/queue.go
--- anchor
		ProgressVerified:  progressVerified,
		VerifyingFiles:    verifyingFiles,
--- replace
		ProgressVerified:  progressVerified,
		VerifyingFiles:    false,
--- end
