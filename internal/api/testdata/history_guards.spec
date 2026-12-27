# Small single-file mutation guards for internal/api/history.go (larger topic specs live alongside).
pkg ./internal/api/
run ^(TestHistoryDefault_CategoryFilterNames|TestHistoryDefault_ScriptLineButNoScriptLog|TestParseStageLog_WarnsOnlyOnCorruption)$

# --- history_category ---

[the category name is ignored]
file internal/api/history.go
run TestHistoryDefault_CategoryFilterNames
--- anchor
	catFilter := cmp.Or(formValue(r, "cat"), formValue(r, "category"))
--- replace
	catFilter := cmp.Or(formValue(r, "cat"), "")
--- end

[category outranks cat]
file internal/api/history.go
run TestHistoryDefault_CategoryFilterNames
--- anchor
	catFilter := cmp.Or(formValue(r, "cat"), formValue(r, "category"))
--- replace
	catFilter := cmp.Or(formValue(r, "category"), formValue(r, "cat"))
--- end

# --- history_script_fields ---
# The handler copying the stored log into the slot is no longer a mutation: no
# history read selects script_log (history.entryColumns), on the paged path
# (Search) or the nzo_ids path (Get), so there is no log for the handler to
# copy. That half is pinned in internal/history by testdata/script_log_reads.spec.

[mode=history drops the script line]
file internal/api/history.go
run ^TestHistoryDefault_ScriptLineButNoScriptLog$
--- anchor
			ScriptLine:   e.ScriptLine,
--- replace
			ScriptLine:   "",
--- end

# --- stage_log_warn ---

[malformed JSON is not logged]
file internal/api/history.go
run TestParseStageLog_WarnsOnlyOnCorruption
--- anchor
		log.WarnContext(ctx, "history stage_log is not valid JSON", "id", nzoID, "error", err)
--- replace
		_ = log
--- end

[an empty stage log is treated as corruption]
file internal/api/history.go
run TestParseStageLog_WarnsOnlyOnCorruption
--- anchor
	if raw == "" || raw == "null" {
--- replace
	if raw == "null" {
--- end
