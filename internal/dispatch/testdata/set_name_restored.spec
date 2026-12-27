pkg ./internal/dispatch/
run TestSetName_RefusesARetriedJobRestoredBeforeHydration

[SetName trusts the restored row without loading progress]
file internal/dispatch/registry.go
--- anchor
	wasResident := j.Resident()
--- replace
	if ok {
		return nil
	}
	wasResident := j.Resident()
--- end
