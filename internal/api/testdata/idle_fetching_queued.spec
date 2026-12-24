pkg ./internal/api/
run ^(TestQueueList_IdleFetchingLeaseHoldersRenderQueued|TestQueueList_GlobalPauseRendersLeasedFetchingJobsPaused|TestQueueList_IdlePar2RefetchRendersQueued|TestQueueList_SnapshotsInFlightArticlesOncePerRequest|TestSlotDisplayStatus)$

[slotDisplayStatus neutered (#1111)]
file internal/api/queue.go
--- anchor
	if r.View.Running && r.View.State == job.Fetching {
		if paused {
			return constants.StatusPaused
		}
		if inFlight == 0 {
			return constants.StatusQueued
		}
	}
--- replace
	if false {
		_ = paused
		_ = inFlight
	}
--- end

[slotDisplayStatus drops Running guard]
file internal/api/queue.go
--- anchor
	if r.View.Running && r.View.State == job.Fetching {
--- replace
	if r.View.State == job.Fetching {
--- end

[slotDisplayStatus drops Fetching state guard]
file internal/api/queue.go
--- anchor
	if r.View.Running && r.View.State == job.Fetching {
--- replace
	if r.View.Running {
--- end

[slotDisplayStatus drops global pause branch]
file internal/api/queue.go
--- anchor
		if paused {
			return constants.StatusPaused
		}
		if inFlight == 0 {
--- replace
		if false && paused {
			return constants.StatusPaused
		}
		if inFlight == 0 {
--- end

[slotDisplayStatus drops inFlight == 0 guard]
file internal/api/queue.go
--- anchor
		if inFlight == 0 {
			return constants.StatusQueued
		}
--- replace
		if true || inFlight == 0 {
			return constants.StatusQueued
		}
--- end

[filterQueueSlots filters on raw Row.Status instead of slotDisplayStatus]
file internal/api/queue.go
--- anchor
		active := inFlight[r.ID]
		st := string(slotDisplayStatus(r, paused, active))
--- replace
		active := inFlight[r.ID]
		st := string(r.Status())
--- end

[buildSlot drops InFlightArticles field]
file internal/api/queue.go
--- anchor
		ArticlesRemaining: pendingArticles,
		InFlightArticles:  inFlight,
--- replace
		ArticlesRemaining: pendingArticles,
		InFlightArticles:  0,
--- end

[queueJobDetail ignores InFlightArticles]
file internal/api/queue.go
--- anchor
		stallReason = s.status.StallReason(nzoID).Reason
		inFlight = s.status.InFlightArticles()[nzoID]
--- replace
		stallReason = s.status.StallReason(nzoID).Reason
		_ = inFlight
--- end

[queueList drops InFlightArticles snapshot]
file internal/api/queue.go
--- anchor
		stallReasons = s.status.StallReasons()
		inFlight = s.status.InFlightArticles()
--- replace
		stallReasons = s.status.StallReasons()
		_ = inFlight
--- end

[buildSlot derives UserPaused from displayStatus instead of IntentPause]
file internal/api/queue.go
--- anchor
		UserPaused:        r.View.Intent == job.IntentPause,
--- replace
		UserPaused:        displayStatus == constants.StatusPaused,
--- end
