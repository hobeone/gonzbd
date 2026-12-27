# Small single-file mutation guards for internal/history/repository.go (larger topic specs live alongside).
pkg ./internal/history/
run ^(TestSearchOptions_CompletedBefore|TestRepository_Path|TestAddGetRoundTrip_EveryFieldDistinct)$

# --- completed_before ---

[CompletedBefore filter ignored]
file internal/history/repository.go
run ^TestSearchOptions_CompletedBefore$
--- anchor
	if !opts.CompletedBefore.IsZero() {
--- replace
	if false {
--- end

[strict less-than weakened to less-or-equal]
file internal/history/repository.go
run ^TestSearchOptions_CompletedBefore$
--- anchor
		where = append(where, "completed < ?")
--- replace
		where = append(where, "completed <= ?")
--- end

# --- repository_path ---

[Repository.Path returns empty instead of forwarding the wrapped DB's path]
file internal/history/repository.go
run TestRepository_Path
--- anchor
func (r *Repository) Path() string { return r.path }
--- replace
func (r *Repository) Path() string { return "" }
--- end

# --- unwanted ---

[AddTx drops the unwanted state]
file internal/history/repository.go
run TestAddGetRoundTrip_EveryFieldDistinct
--- anchor
		e.Archive, toUnix(e.TimeAdded), e.NZBBackup, e.Unwanted,
--- replace
		e.Archive, toUnix(e.TimeAdded), e.NZBBackup, 0,
--- end
