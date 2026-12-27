# Red check for Dispatcher.BlockUnwanted (internal/dispatch/registry.go): each
# mutation neuters one decision and a named test must die.
#
#     go run ./scripts/mutate internal/dispatch/testdata/block_unwanted.spec
pkg ./internal/dispatch/
run TestBlockUnwanted_|TestResumeJob_Racing|TestResumeJobByUser_Racing|TestPersistIfChanged_NeverWrites
timeout 5m

[a blocked or approved job is moved again]
file internal/dispatch/registry.go
--- anchor
	if e.h.Unwanted != unwanted.StateNone {
--- replace
	if false {
--- end

[the move records approved, not blocked]
file internal/dispatch/registry.go
--- anchor
	e.h.Unwanted = unwanted.StateBlocked
--- replace
	e.h.Unwanted = unwanted.StateApproved
--- end

[the pause request is ignored]
file internal/dispatch/registry.go
--- anchor
	if pause {
		if err := j.SetIntent(job.IntentPause); err != nil {
--- replace
	if false {
		if err := j.SetIntent(job.IntentPause); err != nil {
--- end

[the fail action's move records a block the user's resume approves, not a filing owed]
file internal/dispatch/registry.go
--- anchor
	e.h.Unwanted = unwanted.StateFailOwed
--- replace
	e.h.Unwanted = unwanted.StateBlocked
--- end

[the pause action's move records a filing owed]
file internal/dispatch/registry.go
--- anchor
	if pause {
		e.h.Unwanted = unwanted.StateBlocked
--- replace
	if false {
		e.h.Unwanted = unwanted.StateBlocked
--- end

[ResumeJob lets go of d.mu between deciding and setting the intent]
file internal/dispatch/registry.go
run TestResumeJob_Racing
--- anchor
		d.resumeDecidedHook()
--- replace
		d.mu.Unlock()
		d.resumeDecidedHook()
		d.mu.Lock()
--- end

[ResumeJobByUser lets go of d.mu between deciding and setting the intent]
file internal/dispatch/registry.go
run TestResumeJobByUser_Racing
--- anchor
		d.resumeDecidedHook()
--- replace
		d.mu.Unlock()
		d.resumeDecidedHook()
		d.mu.Lock()
--- end

[the persisted row's intent is read after, not with, its header]
file internal/dispatch/tick.go
--- anchor
	h, seq, s, ok := d.entryFor(j)
--- replace
	h, seq, _, ok := d.entryFor(j)
	if ok && d.persistReadHook != nil {
		d.persistReadHook()
	}
	s := j.Snapshot()
--- end

[a stale instance blocks the job registered under its ID]
file internal/dispatch/registry.go
--- anchor
	if !ok || e.j != j {
		d.mu.Unlock()
		return false, fmt.Errorf("dispatch: block %s: %w", id, ErrNotFound)
--- replace
	if !ok {
		d.mu.Unlock()
		return false, fmt.Errorf("dispatch: block %s: %w", id, ErrNotFound)
--- end

[a block without the pause request pauses anyway]
file internal/dispatch/registry.go
--- anchor
	if pause {
		if err := j.SetIntent(job.IntentPause); err != nil {
--- replace
	if true {
		if err := j.SetIntent(job.IntentPause); err != nil {
--- end
