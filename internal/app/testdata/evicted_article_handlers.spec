pkg ./internal/app/
run TestHandleArticleRejected_RecordsTheFailureOfAnEvictedJob|TestHandleArticlesUnwritten_ClearsTheBitsOfAnEvictedJob|TestArticleHandlers_LogARecordTheJobRefuses|TestAppResidency_RehydrationKeepsAFailureRecordedWhileEvicted

[the rejection handler discards the job's error]
file internal/app/durability.go
--- anchor
	if err := j.MarkArticleFailed(int(artIdx), charge); err != nil {
		app.log.Warn("record rejected article as permanently failed",
--- replace
	if err := j.MarkArticleFailed(int(artIdx), charge); false && err != nil {
		app.log.Warn("record rejected article as permanently failed",
--- end

[the roll-back handler discards the job's error]
file internal/app/durability.go
--- anchor
		if err := j.ClearArticleEmitted(int(artIdx)); err != nil {
--- replace
		if err := j.ClearArticleEmitted(int(artIdx)); false && err != nil {
--- end
