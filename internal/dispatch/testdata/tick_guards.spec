# Small single-file mutation guards for internal/dispatch/tick.go (larger topic specs live alongside).
pkg ./internal/dispatch/
run ^(TestCancelledNeverRunJob_ManifestIsEvicted|TestDispatchNamesNoManifestType|TestReconcileResidency_DoesNotRehydrateAPausedSlotHolder)$

# --- cancelled_never_run_evict ---
# Removing a cancelled never-run job evicts its manifest before deregistering
# it, as removeFor does (#863).

[the cancelled never-run job is deregistered without an eviction]
file internal/dispatch/tick.go
run TestCancelledNeverRunJob_ManifestIsEvicted
--- anchor
	d.res.Evict(j.ID())
	rm.end()
	return true
--- replace
	rm.end()
	return true
--- end

[the job is deregistered before it is evicted]
file internal/dispatch/tick.go
run TestCancelledNeverRunJob_ManifestIsEvicted
--- anchor
	d.res.Evict(j.ID())
	rm.end()
	return true
--- replace
	rm.end()
	d.res.Evict(j.ID())
	return true
--- end

# --- manifest_boundary ---

[a manifest reference is introduced]
file internal/dispatch/tick.go
run TestDispatchNamesNoManifestType
--- anchor
func (d *Dispatcher) reconcileResidency(ctx context.Context, j *job.Job) error {
--- replace
func (d *Dispatcher) reconcileResidency(ctx context.Context, j *job.Job) error {
	var _ *job.Manifest
--- end

# --- paused_slot_hydrate ---
# A paused slot holder is not hydrated: a residency fault that parked it would
# otherwise re-read and re-fault it on every tick.

[the hydrate arm ignores the pause]
file internal/dispatch/tick.go
run TestReconcileResidency_DoesNotRehydrateAPausedSlotHolder
--- anchor
	case v.Holds && v.Intent != job.IntentPause && !d.isResident(j.ID()):
--- replace
	case v.Holds && !d.isResident(j.ID()):
--- end
