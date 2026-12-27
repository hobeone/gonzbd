# Small single-file mutation guards for internal/postproc/stage_unpack.go (larger topic specs live alongside).
pkg ./internal/postproc/
run ^(TestUnpackStage_CleanupArchives_RequiresDeleteLevel|TestUnpackStage_RAR4_GoFirstThenUnrar|TestUnpackStage_MinFreeSpaceReachesExtraction)$

# --- archive_cleanup_pp ---

[the PP = +Delete requirement neutered to always true]
file internal/postproc/stage_unpack.go
run TestUnpackStage_CleanupArchives_RequiresDeleteLevel
--- anchor
	if u.cleanup.Load() && job.PP >= types.PPDelete && len(allSuccessful) > 0 {
--- replace
	if u.cleanup.Load() && (job.PP >= types.PPDelete || true) && len(allSuccessful) > 0 {
--- end

[the requirement lowered to the unpack level]
file internal/postproc/stage_unpack.go
run TestUnpackStage_CleanupArchives_RequiresDeleteLevel
--- anchor
	if u.cleanup.Load() && job.PP >= types.PPDelete && len(allSuccessful) > 0 {
--- replace
	if u.cleanup.Load() && job.PP >= types.PPUnpack && len(allSuccessful) > 0 {
--- end

# --- rar4 ---

[the retry ignores go_rar_fallback]
file internal/postproc/stage_unpack.go
run TestUnpackStage_RAR4_GoFirstThenUnrar
--- anchor
	if goErr != nil && ctx.Err() == nil && d.fallback && (d.noRetry == nil || !d.noRetry(goErr)) {
--- replace
	if goErr != nil && ctx.Err() == nil && (d.noRetry == nil || !d.noRetry(goErr)) {
--- end

# --- unpack_min_free ---
# The unpack stage hands downloads.min_free_space to every extraction, so the
# free-space guard in internal/unpack refuses what would not fit (#901).

[Run does not pass the stage's min free space]
file internal/postproc/stage_unpack.go
run ^TestUnpackStage_MinFreeSpaceReachesExtraction$
--- anchor
	opts.MinFreeSpace = u.minFreeSpace.Load()
--- replace
	_ = u.minFreeSpace.Load()
--- end

[SetMinFreeSpace stores nothing]
file internal/postproc/stage_unpack.go
run ^TestUnpackStage_MinFreeSpaceReachesExtraction$
--- anchor
func (u *UnpackStage) SetMinFreeSpace(bytes int64) { u.minFreeSpace.Store(bytes) }
--- replace
func (u *UnpackStage) SetMinFreeSpace(bytes int64) { _ = bytes }
--- end
