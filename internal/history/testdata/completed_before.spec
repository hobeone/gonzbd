pkg ./internal/history/
run ^TestSearchOptions_CompletedBefore$

[CompletedBefore filter ignored]
file internal/history/repository.go
--- anchor
	if !opts.CompletedBefore.IsZero() {
--- replace
	if false {
--- end

[strict less-than weakened to less-or-equal]
file internal/history/repository.go
--- anchor
		where = append(where, "completed < ?")
--- replace
		where = append(where, "completed <= ?")
--- end
