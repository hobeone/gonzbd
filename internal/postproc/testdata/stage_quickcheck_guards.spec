# Small single-file mutation guards for internal/postproc/stage_quickcheck.go (larger topic specs live alongside).
pkg ./internal/postproc/
run ^(TestQuickCheckStage_VerifiesBeforeRenaming|TestDeferredSets_UndescribedEntryIsNotJudged)$

# --- quickcheck_ownership ---
# THE ORDERING, which is what #494 is about.
#
# Relocating before assessing restores the sequence every defect came from: the
# moves land on disk, and the verdict is then computed against names that no
# longer describe anything. Under the old code this needed a local rename map
# to paper over; here it must simply be caught.
#
# Expressed by applying the renames FIRST and re-assessing after, which is the
# most faithful form of the old shape that still compiles.

[the verdict is taken after the renames are applied]
file internal/postproc/stage_quickcheck.go
run TestQuickCheckStage_VerifiesBeforeRenaming
--- anchor
	renames := par2.ApplyRenames(job.DownloadDir, a, log)
--- replace
	renames := par2.ApplyRenames(job.DownloadDir, a, log)
	a, _ = q.assess(job, sets, log)
--- end

# --- undescribed_deferral ---
# An undescribed par2 entry has no name, so deferredSets leaves it out of the
# Layout B judgement.

[an undescribed entry is judged by its placeholder name]
file internal/postproc/stage_quickcheck.go
run ^TestDeferredSets_UndescribedEntryIsNotJudged$
--- anchor
		if !fd.Undescribed {
--- replace
		if true {
--- end
