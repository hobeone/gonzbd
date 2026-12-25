pkg ./internal/app/
run ^(TestAppResidency_VerifyingJobsTracksHydrationAndEmitsChanges|TestApplication_VerifyingJobsAndNewWiring)$

[Hydrate skips setting verifying on enter]
file internal/app/residency.go
--- anchor
	if len(rows) > 0 {
		r.setVerifying(id, true)
		defer r.setVerifying(id, false)
	}
--- replace
	if len(rows) > 0 {
		defer r.setVerifying(id, false)
	}
--- end

[Hydrate skips clearing verifying on exit]
file internal/app/residency.go
--- anchor
	if len(rows) > 0 {
		r.setVerifying(id, true)
		defer r.setVerifying(id, false)
	}
--- replace
	if len(rows) > 0 {
		r.setVerifying(id, true)
	}
--- end

[Hydrate sets verifying even when no rows were recorded]
file internal/app/residency.go
--- anchor
	if len(rows) > 0 {
		r.setVerifying(id, true)
		defer r.setVerifying(id, false)
	}
--- replace
	if true {
		r.setVerifying(id, true)
		defer r.setVerifying(id, false)
	}
--- end

[VerifyingJobs returns internal map without cloning]
file internal/app/residency.go
--- anchor
	if len(r.verifying) == 0 {
		return nil
	}
	return maps.Clone(r.verifying)
--- replace
	if len(r.verifying) == 0 {
		return nil
	}
	_ = maps.Equal(r.verifying, r.verifying)
	return r.verifying
--- end

[New drops residency onVerifyChange wiring]
file internal/app/app.go
--- anchor
	app.residency.onVerifyChange = func() {
		app.emit(Event{Type: "queue_updated"})
	}
--- replace
	app.residency.onVerifyChange = nil
--- end
