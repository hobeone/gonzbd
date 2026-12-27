# Small single-file mutation guards for internal/api/queue.go (larger topic specs live alongside).
pkg ./internal/api/
run ^(TestQueueSetPaused_RefusalIsNotLoggedAsDone|TestQueueSetPaused_UnknownIDIsNotLogged|TestQueueList_SizeTotalsIgnorePagination|TestQueueRename_GoesThroughTheNameOwner)$

# --- queue_set_paused_refusal ---
# queueSetPaused logs a refused pause or resume at Warn instead of as done,
# and passes over an unknown ID silently (#286).

[a refusal is logged as done]
file internal/api/queue.go
run ^(TestQueueSetPaused_RefusalIsNotLoggedAsDone|TestQueueSetPaused_UnknownIDIsNotLogged)$
--- anchor
			if err != nil {
				// Logged rather than reported as done.
--- replace
			if false {
				// Logged rather than reported as done.
--- end

[an unknown ID is warned about]
file internal/api/queue.go
run ^(TestQueueSetPaused_RefusalIsNotLoggedAsDone|TestQueueSetPaused_UnknownIDIsNotLogged)$
--- anchor
			if errors.Is(err, dispatch.ErrNotFound) {
				continue
			}
			if err != nil {
--- replace
			if false {
				continue
			}
			if err != nil {
--- end

# --- queue_size_totals ---

[size totals summed over the page limit leaves (#749)]
file internal/api/queue.go
run TestQueueList_SizeTotalsIgnorePagination
--- anchor
	for _, sl := range slots {
		totalQueueBytes += sl.Bytes
--- replace
	for _, sl := range slots[:min(len(slots), 1)] {
		totalQueueBytes += sl.Bytes
--- end

[size totals summed from start onwards (#749)]
file internal/api/queue.go
run TestQueueList_SizeTotalsIgnorePagination
--- anchor
	for _, sl := range slots {
		totalQueueBytes += sl.Bytes
--- replace
	for _, sl := range slots[min(max(start, 0), len(slots)):] {
		totalQueueBytes += sl.Bytes
--- end

# --- rename_started ---

[a started job answers 500 instead of 409]
file internal/api/queue.go
run TestQueueRename_GoesThroughTheNameOwner
--- anchor
	case errors.Is(err, dispatch.ErrJobStarted):
--- replace
	case false && errors.Is(err, dispatch.ErrJobStarted):
--- end
