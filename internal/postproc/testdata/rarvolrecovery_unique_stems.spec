pkg ./internal/postproc/
run TestRarVolumeRecoveryStage|TestAllRarSetsHaveFirstVolume|TestHasFirstRarVolume

[revert first-volume predicate to len(found) > 0]
file internal/postproc/stage_rarvolrecovery.go
--- anchor
	if allRarSetsHaveFirstVolume(job.DownloadDir, found) {
--- replace
	if len(found) > 0 {
--- end

[ignore subdirectory scoping in allRarSetsHaveFirstVolume]
file internal/postproc/stage_rarvolrecovery.go
--- anchor
		if a.Type != unpack.RarArchive || filepath.Dir(a.MainFile) != cleanDir {
			continue
		}
		rarCount++
--- replace
		if a.Type != unpack.RarArchive || (false && filepath.Dir(a.MainFile) != cleanDir) {
			continue
		}
		rarCount++
--- end

[check only MainFile instead of all Parts in allRarSetsHaveFirstVolume]
file internal/postproc/stage_rarvolrecovery.go
--- anchor
		if !slices.ContainsFunc(a.Parts, hasFirstRarVolume) {
--- replace
		if !slices.ContainsFunc([]string{a.MainFile}, hasFirstRarVolume) {
--- end

[raw-split archive guard disabled]
file internal/postproc/stage_rarvolrecovery.go
--- anchor
	if hasRawSplitArchive(job.DownloadDir, found) {
--- replace
	if false && hasRawSplitArchive(job.DownloadDir, found) {
--- end

[complete RAR set exclusion disabled]
file internal/postproc/stage_rarvolrecovery.go
--- anchor
		if _, inComplete := completeParts[p]; inComplete {
--- replace
		if false && func() bool { _, ok := completeParts[p]; return ok }() {
--- end

[mixed standalone and multi-volume guard disabled]
file internal/postproc/stage_rarvolrecovery.go
--- anchor
	if multiVolCount > 0 && standaloneCount > 0 {
--- replace
	if false && multiVolCount > 0 && standaloneCount > 0 {
--- end

[gap check returns nil instead of error]
file internal/postproc/stage_rarvolrecovery.go
--- anchor
			return failRarRecovery(job, fmt.Errorf("rar_volume_recovery: incomplete volume set (missing volume %d)", i+1))
--- replace
			return nil
--- end

[failRarRecovery does not mark UnpackError]
file internal/postproc/stage_rarvolrecovery.go
--- anchor
	job.UnpackError = true
--- replace
	_ = job
--- end

[leftover temp file not reused as staged]
file internal/postproc/stage_rarvolrecovery.go
--- anchor
		if ops[i].src == tmpPath {
--- replace
		if false && ops[i].src == tmpPath {
--- end

[RecordFileRename done only in phase 2 (swaps names)]
file internal/postproc/stage_rarvolrecovery.go
--- anchor
		job.RecordFileRename(filepath.Base(ops[i].src), tmpName)
		staged = append(staged, ops[i])
	}
	for i := range ops {
		if err := os.Rename(ops[i].tmp, ops[i].dst); err != nil {
			return failRarRecovery(job, fmt.Errorf("rar_volume_recovery: rename %s -> %s: %w", ops[i].tmp, ops[i].dst, err))
		}
		newName := filepath.Base(ops[i].dst)
		job.RecordFileRename(filepath.Base(ops[i].tmp), newName)
--- replace
		staged = append(staged, ops[i])
	}
	for i := range ops {
		if err := os.Rename(ops[i].tmp, ops[i].dst); err != nil {
			return failRarRecovery(job, fmt.Errorf("rar_volume_recovery: rename %s -> %s: %w", ops[i].tmp, ops[i].dst, err))
		}
		newName := filepath.Base(ops[i].dst)
		job.RecordFileRename(filepath.Base(ops[i].src), newName)
--- end

[non-candidate target collision check disabled]
file internal/postproc/stage_rarvolrecovery.go
--- anchor
			if _, statErr := os.Stat(newPath); statErr == nil || !os.IsNotExist(statErr) {
				logf(ctx, log, job, slog.LevelWarn,
					"rar_volume_recovery: target %s already exists and is not a candidate -- skipping recovery",
					newPath)
				return nil
			}
--- replace
			if false {
				logf(ctx, log, job, slog.LevelWarn,
					"rar_volume_recovery: target %s already exists and is not a candidate -- skipping recovery",
					newPath)
				return nil
			}
--- end
