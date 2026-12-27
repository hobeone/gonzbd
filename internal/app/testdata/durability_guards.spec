# Small single-file mutation guards for internal/app/durability.go (larger topic specs live alongside).
pkg ./internal/app/
run ^(TestAppResidency_RehydrationKeepsAFailureRecordedWhileEvicted|TestHandleArticleRejected_RecordsTheFailureOfAnEvictedJob|TestHandleArticlesUnwritten_ClearsTheBitsOfAnEvictedJob|TestArticleHandlers_LogARecordTheJobRefuses|TestOverlapRefusal_ChargesOnlyTheUncoveredBytes|TestDropJobAlreadyInHistory_CancellationAfterRemoveStillClearsDurability|TestDropJobAlreadyInHistory_DoesNothingWithoutAHistoryDatabase|TestDropJobAlreadyInHistory_KeepsEverythingWhenTheDispatcherRemoveFails)$

# --- evicted_article_handlers ---

[the rejection handler discards the job's error]
file internal/app/durability.go
run TestHandleArticleRejected_RecordsTheFailureOfAnEvictedJob|TestHandleArticlesUnwritten_ClearsTheBitsOfAnEvictedJob|TestArticleHandlers_LogARecordTheJobRefuses|TestAppResidency_RehydrationKeepsAFailureRecordedWhileEvicted
--- anchor
	if err := j.MarkArticleFailed(int(artIdx), charge); err != nil {
		app.log.Warn("record rejected article as permanently failed",
--- replace
	if err := j.MarkArticleFailed(int(artIdx), charge); false && err != nil {
		app.log.Warn("record rejected article as permanently failed",
--- end

[the roll-back handler discards the job's error]
file internal/app/durability.go
run TestHandleArticleRejected_RecordsTheFailureOfAnEvictedJob|TestHandleArticlesUnwritten_ClearsTheBitsOfAnEvictedJob|TestArticleHandlers_LogARecordTheJobRefuses|TestAppResidency_RehydrationKeepsAFailureRecordedWhileEvicted
--- anchor
		if err := j.ClearArticleEmitted(int(artIdx)); err != nil {
--- replace
		if err := j.ClearArticleEmitted(int(artIdx)); false && err != nil {
--- end

# --- overlap_charge ---
# An overlap refusal reaches the job through handleArticleRejected, which
# charges the uncovered bytes the assembler reported rather than the whole
# article (#432).

[every rejection charges the whole article]
file internal/app/durability.go
run ^TestOverlapRefusal_ChargesOnlyTheUncoveredBytes$
--- anchor
	if uncovered == assembler.WholeArticle {
--- replace
	if uncovered == assembler.WholeArticle || true {
--- end

# --- reconcile_detach ---
# The second call site of RemoveJob's fix, reverted on its own.
# internal/app/testdata/remove_job_detach.spec covers the first.

[the detachment removed: the reconcile's cleanup runs on the startup context]
file internal/app/durability.go
run TestDropJobAlreadyInHistory_CancellationAfterRemoveStillClearsDurability
--- anchor
	delCtx, delCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	app.reclaim(delCtx, jobID)
--- replace
	delCtx, delCancel := context.WithTimeout(ctx, 5*time.Second)
	app.reclaim(delCtx, jobID)
--- end

# --- reconcile_nil_history ---
# The guard lives inside dropJobAlreadyInHistory rather than at its call site,
# so it is the only thing standing between a history-less Application and a
# nil dereference. It has two disjuncts, and each is mutated on its own: the
# test's "no repository" case dies without the first, and its "repository, no
# database" case without the second.

[no nil-repository check, so a nil repository is dereferenced]
file internal/app/durability.go
run TestDropJobAlreadyInHistory_DoesNothingWithoutAHistoryDatabase
--- anchor
	if app.historyRepo == nil || app.historyRepo.DB() == nil {
		return
	}
	dbCtx, dbCancel := context.WithTimeout(ctx, 5*time.Second)
--- replace
	if app.historyRepo.DB() == nil {
		return
	}
	dbCtx, dbCancel := context.WithTimeout(ctx, 5*time.Second)
--- end

[no nil-database check, so a repository with no database is queried]
file internal/app/durability.go
run TestDropJobAlreadyInHistory_DoesNothingWithoutAHistoryDatabase
--- anchor
	if app.historyRepo == nil || app.historyRepo.DB() == nil {
		return
	}
	dbCtx, dbCancel := context.WithTimeout(ctx, 5*time.Second)
--- replace
	if app.historyRepo == nil {
		return
	}
	dbCtx, dbCancel := context.WithTimeout(ctx, 5*time.Second)
--- end

# --- reconcile_remove_failure ---
# A duplicate whose removal fails must still be cancelled, which Remove does
# before the step that fails, so the tick does not route it onward. What it
# keeps is reclaim's to decide, and step3_call_sites.spec pins that.

[the duplicate is never handed to Dispatcher.Remove, so it stays runnable]
file internal/app/durability.go
run TestDropJobAlreadyInHistory_KeepsEverythingWhenTheDispatcherRemoveFails
--- anchor
	rmErr := app.dispatcher.Remove(rmCtx, jobID)
--- replace
	var rmErr error
	_ = rmCtx
--- end
