pkg ./internal/api/
run ^TestHistoryDelete_OlderThanDays$

[older_than_days cutoff omitted]
file internal/api/history.go
--- anchor
		opts.CompletedBefore = time.Now().AddDate(0, 0, -days)
--- replace
		_ = days
--- end

[invalid older_than_days range check neutered]
file internal/api/history.go
--- anchor
		if err != nil || days <= 0 || days > 36500 {
--- replace
		if err != nil {
--- end

[older_than_days allowed with explicit nzo_id values]
file internal/api/history.go
--- anchor
		default:
			s.respondError(w, http.StatusBadRequest, "older_than_days cannot be combined with explicit nzo_id values")
			return
--- replace
		default:
--- end

[scope all ignores opts]
file internal/api/history.go
--- anchor
	case "all":
		var err error
		ids, err = s.history.ListIDs(r.Context(), opts)
--- replace
	case "all":
		var err error
		ids, err = s.history.ListIDs(r.Context(), history.SearchOptions{})
--- end

[scope failed ignores opts]
file internal/api/history.go
--- anchor
	case "failed":
		opts.Status = "Failed"
		var err error
		ids, err = s.history.ListIDs(r.Context(), opts)
--- replace
	case "failed":
		var err error
		ids, err = s.history.ListIDs(r.Context(), history.SearchOptions{Status: "Failed"})
--- end

[scope completed ignores opts]
file internal/api/history.go
--- anchor
	case "completed":
		opts.Status = "Completed"
		var err error
		ids, err = s.history.ListIDs(r.Context(), opts)
--- replace
	case "completed":
		var err error
		ids, err = s.history.ListIDs(r.Context(), history.SearchOptions{Status: "Completed"})
--- end

[delete_files=1 not forwarded to RemoveHistoryJob]
file internal/api/history.go
--- anchor
	deleteFiles := formValue(r, "delete_files") == "1" || formValue(r, "del_files") == "1" //nolint:gosec // body size bounded by MaxBytesReader middleware
--- replace
	deleteFiles := false
--- end
