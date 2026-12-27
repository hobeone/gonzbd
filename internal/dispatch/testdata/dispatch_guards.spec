# Small single-file mutation guards for internal/dispatch/dispatch.go (larger topic specs live alongside).
pkg ./internal/dispatch/
run ^(TestRestoreJobMetadata_Coverage|TestOccupy_StopSkipsParkAndEvictOnOccupancyTimeout)$

# --- nonresident_stamps ---

[restore transposes the download stamps it applies to a restored job]
file internal/dispatch/dispatch.go
run TestRestoreJobMetadata_Coverage
--- anchor
	j.RestoreProgressState(p.Par2ReleaseReason, started, finished)
--- replace
	j.RestoreProgressState(p.Par2ReleaseReason, finished, started)
--- end

# --- occupy_skip_evict ---

[neutering waitLive in Stop]
file internal/dispatch/dispatch.go
run TestOccupy_StopSkipsParkAndEvictOnOccupancyTimeout
--- anchor
			if err := d.waitLive(jobCtx, j.ID()); err != nil {
				// Wait timed out or context cancelled. Active occupiers for this job
				// have not drained. Skip Park and Evict to preserve memory safety and
				// prevent panics / null dereference under active finalization.
				stopErrs = append(stopErrs, fmt.Errorf("dispatch: Stop: wait live %s: %w", j.ID(), err))
				jobCancel()
				continue
			}
--- replace
			if false {
				continue
			}
--- end
