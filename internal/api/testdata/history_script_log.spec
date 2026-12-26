pkg ./internal/api/
run ^TestHistoryScriptLog$

[history_script_log accepts NZB key instead of requiring LevelAdmin]
file internal/api/router.go
--- anchor
		"history_script_log": {handler: s.modeHistoryScriptLog, level: LevelAdmin},
--- replace
		"history_script_log": {handler: s.modeHistoryScriptLog, level: LevelProtected},
--- end

[modeHistoryScriptLog ignores ErrNotFound and returns 200/500]
file internal/api/history.go
--- anchor
	if errors.Is(err, history.ErrNotFound) {
		s.respondError(w, http.StatusNotFound, "history entry not found")
		return
	}
--- replace
	if false {
		s.respondError(w, http.StatusNotFound, "history entry not found")
		return
	}
--- end

[modeHistoryScriptLog skips ScriptLog lookup and returns empty]
file internal/api/history.go
--- anchor
	raw, err := s.history.ScriptLog(r.Context(), nzoID)
--- replace
	var raw []byte
	var err error
--- end
