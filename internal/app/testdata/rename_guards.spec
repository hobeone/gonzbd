# Small single-file mutation guards for internal/app/rename.go (larger topic specs live alongside).
pkg ./internal/app/
run ^(TestAddJob_ConcurrentCallsUnderOneNameGetDistinctNames|TestAddJob_ANameTakenAfterItWasChosenIsChosenAgain|TestRenameJob_ANameTakenAfterItWasChosenIsChosenAgain|TestAddJob_ChoosesAnotherNameWhileARetryHoldsItsName|TestRenameJob_GivesASafeUniqueName|TestRenameJob_RefusesAJobWhoseDownloadHasStarted)$

# --- job_name_race ---

[a refused name is not chosen again]
file internal/app/rename.go
run ^(TestAddJob_ConcurrentCallsUnderOneNameGetDistinctNames|TestAddJob_ANameTakenAfterItWasChosenIsChosenAgain|TestRenameJob_ANameTakenAfterItWasChosenIsChosenAgain)$
--- anchor
		if !errors.Is(err, dispatch.ErrJobNameTaken) {
--- replace
		if true {
--- end

# --- name_choice_refused ---
# A name the registry refused is not offered again by the chooser.

[a refused name is chosen again]
file internal/app/rename.go
run TestAddJob_ChoosesAnotherNameWhileARetryHoldsItsName
--- anchor
		refused[name] = true
--- replace
		_ = refused
--- end

# --- rename_same_name ---

[a same-name rename skips SetName, so a started job is not refused]
file internal/app/rename.go
run TestRenameJob_RefusesAJobWhoseDownloadHasStarted|TestRenameJob_GivesASafeUniqueName
--- anchor
	if name == row.Header.Name {
--- replace
	if name == row.Header.Name {
		return name, nil
	}
	if false {
--- end

[a same-name rename of an unstarted job changes the name]
file internal/app/rename.go
run TestRenameJob_RefusesAJobWhoseDownloadHasStarted|TestRenameJob_GivesASafeUniqueName
--- anchor
		if err := app.dispatcher.SetName(id, name); err != nil {
--- replace
		if err := app.dispatcher.SetName(id, name+"x"); err != nil {
--- end
