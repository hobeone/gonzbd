# Small single-file mutation guards for internal/dispatch/registry.go (larger topic specs live alongside).
pkg ./internal/dispatch/
run ^(TestAdd_NormalizesZeroOrNegativeAdded|TestDispatcherControlSurface_PerJobDoors|TestDispatcherRemove_IsIdempotentAndReturnsResources|TestSetName_RefusesUnsafeOrTakenNames|TestAdd_RefusesANameThatIsNotOnePathComponent|TestReserveName_RefusesANameThatIsNotOnePathComponent|TestRestore_SkipsARowWhoseNameIsNotOnePathComponent|TestOccupy_RemoveBypassesSelfDeadlock|TestRemove_PeerDeregistrationDuringRemoveIsSuccess|TestSetName_RefusesARetriedJobRestoredBeforeHydration|TestDispatcher_Mutators|TestSetName_LoadsUnderADeadline|TestRemove_WaitsForActiveWorkerBeforeEvicting)$

# --- add_zero_added ---

[Added not normalized on <= 0]
file internal/dispatch/registry.go
run TestAdd_NormalizesZeroOrNegativeAdded
--- anchor
	if h.Added <= 0 {
		h.Added = time.Now().UTC().Unix()
	}
--- replace
	if false {
		h.Added = time.Now().UTC().Unix()
	}
--- end

# --- control_surface ---

[PauseJob also sets the queue-wide flag]
file internal/dispatch/registry.go
run TestDispatcherControlSurface_PerJobDoors|TestDispatcherRemove_IsIdempotentAndReturnsResources
--- anchor
	if err := j.SetIntent(job.IntentPause); err != nil {
		return fmt.Errorf("dispatch: pause %s: %w", j.ID(), err)
--- replace
	d.q.Pause()
	if err := j.SetIntent(job.IntentPause); err != nil {
		return fmt.Errorf("dispatch: pause %s: %w", j.ID(), err)
--- end

[Remove deregisters before cancelling, stranding the lease and slot]
file internal/dispatch/registry.go
run TestDispatcherControlSurface_PerJobDoors|TestDispatcherRemove_IsIdempotentAndReturnsResources
--- anchor
	if err := d.Cancel(id); err != nil {
--- replace
	rm.end()
	if err := d.Cancel(id); err != nil {
--- end

# --- name_component ---

[a reservation does not apply the name check]
file internal/dispatch/registry.go
run ^(TestAdd_RefusesANameThatIsNotOnePathComponent|TestReserveName_RefusesANameThatIsNotOnePathComponent|TestRestore_SkipsARowWhoseNameIsNotOnePathComponent|TestSetName_RefusesUnsafeOrTakenNames)$
--- anchor
	if err := d.admitNameLocked(id, name); err != nil {
		return nil, fmt.Errorf("dispatch: reserve for %s: %w", id, err)
--- replace
	if err := d.admitNameLocked(id, name); false && err != nil {
		return nil, fmt.Errorf("dispatch: reserve for %s: %w", id, err)
--- end

# The job's name is what its directory is joined from, so it is the one
# checked: register takes the header's name from it.

[a job named unsafely registers under a safe header name]
file internal/dispatch/registry.go
run ^(TestAdd_RefusesANameThatIsNotOnePathComponent|TestReserveName_RefusesANameThatIsNotOnePathComponent|TestRestore_SkipsARowWhoseNameIsNotOnePathComponent|TestSetName_RefusesUnsafeOrTakenNames)$
--- anchor
	h.Name = j.Name()
--- replace
	_ = j.Name()
--- end

# --- occupy_bypass_deadlock ---

[self-deadlock bypass in Remove neutered]
file internal/dispatch/registry.go
run TestOccupy_RemoveBypassesSelfDeadlock
--- anchor
	if tok, ok := ctx.Value(occupyContextKey{}).(occupyToken); ok && tok.id == id {
--- replace
	if tok, _ := ctx.Value(occupyContextKey{}).(occupyToken); false {
--- end

# --- remove_peer_deregistered ---

[Remove reports Cancel's not-found after a peer deregistered the job]
file internal/dispatch/registry.go
run TestRemove_PeerDeregistrationDuringRemoveIsSuccess
--- anchor
		if !errors.Is(err, ErrNotFound) {
--- replace
		if true {
--- end

# --- set_name_restored ---

[SetName trusts the restored row without loading progress]
file internal/dispatch/registry.go
run TestSetName_RefusesARetriedJobRestoredBeforeHydration
--- anchor
	wasResident := j.Resident()
--- replace
	if ok {
		return nil
	}
	wasResident := j.Resident()
--- end

# --- set_pp_policy ---

[SetPP leaves the job's policy alone]
file internal/dispatch/registry.go
run TestDispatcher_Mutators$
--- anchor
	e.j.SetPolicy(pp.Policy())
--- replace
	e.j.SetPolicy(job.Policy{})
--- end

[SetPP leaves the header's level alone]
file internal/dispatch/registry.go
run TestDispatcher_Mutators$
--- anchor
	e.h.PP = pp
--- replace
	_ = pp
--- end

# --- setname_load_deadline ---

[a rename hydrates with no deadline]
file internal/dispatch/registry.go
run TestSetName_LoadsUnderADeadline
--- anchor
	ctx, cancel := context.WithTimeout(context.Background(), setNameLoadTimeout)
--- replace
	ctx, cancel := context.WithCancel(context.Background())
--- end

# --- worker_removal ---

[neutering waitLaunched in Remove]
file internal/dispatch/registry.go
run TestRemove_WaitsForActiveWorkerBeforeEvicting
--- anchor
	if err := d.waitLaunched(ctx, id); err != nil {
		return fmt.Errorf("dispatch: remove %s: wait worker: %w", id, err)
	}
--- replace
	if false {
		return nil
	}
--- end
