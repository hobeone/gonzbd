pkg ./internal/dispatch/
run ^(TestAdd_RefusesANameThatIsNotOnePathComponent|TestReserveName_RefusesANameThatIsNotOnePathComponent|TestRestore_SkipsARowWhoseNameIsNotOnePathComponent|TestSetName_RefusesUnsafeOrTakenNames)$

[a reservation does not apply the name check]
file internal/dispatch/registry.go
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
--- anchor
	h.Name = j.Name()
--- replace
	_ = j.Name()
--- end
