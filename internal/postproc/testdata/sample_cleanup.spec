pkg ./internal/postproc/
run TestSampleCleanup_|TestDeletePending_|TestFinalize_MoveFileByFile_DropsPendingOnlyDirs

[emptied directories are left behind after sample cleanup]
file internal/postproc/sample_cleanup.go
--- anchor
	if removed > 0 {
		cleanupEmptyDirs(root)
	}
--- replace
	if removed > 0 {
		_ = root
	}
--- end

[empty directories are pruned even when no sample was removed]
file internal/postproc/sample_cleanup.go
--- anchor
	if removed > 0 {
		cleanupEmptyDirs(root)
	}
--- replace
	if true {
		cleanupEmptyDirs(root)
	}
--- end

[removed counter is not incremented]
file internal/postproc/sample_cleanup.go
--- anchor
		removed++
--- replace
		_ = removed
--- end

[deletePending leaves emptied parent directories behind]
file internal/postproc/stage_finalize.go
--- anchor
		for dir := filepath.Dir(target); dir != rootDir && fsutil.PathWithin(rootDir, dir); dir = filepath.Dir(dir) {
			if err := os.Remove(dir); err != nil {
				break
			}
		}
--- replace
		_ = rootDir
--- end

[deletePending removes only the immediate parent directory]
file internal/postproc/stage_finalize.go
--- anchor
		for dir := filepath.Dir(target); dir != rootDir && fsutil.PathWithin(rootDir, dir); dir = filepath.Dir(dir) {
			if err := os.Remove(dir); err != nil {
				break
			}
		}
--- replace
		if dir := filepath.Dir(target); dir != rootDir && fsutil.PathWithin(rootDir, dir) {
			_ = os.Remove(dir)
		}
--- end

[deletePending removes DownloadDir itself when all files are pending]
file internal/postproc/stage_finalize.go
--- anchor
		for dir := filepath.Dir(target); dir != rootDir && fsutil.PathWithin(rootDir, dir); dir = filepath.Dir(dir) {
--- replace
		for dir := filepath.Dir(target); fsutil.PathWithin(rootDir, dir); dir = filepath.Dir(dir) {
--- end

[moveRecursive leaves pending-only destination directory behind]
file internal/postproc/stage_finalize.go
--- anchor
	if created && childSkipped {
		// Remove dst when this move created it and pending skips left it empty.
		// os.Remove refuses a non-empty directory.
		_ = os.Remove(dst) //nolint:errcheck // best effort; non-empty dir fails harmlessly
	}
--- replace
	if false && created && childSkipped {
		_ = os.Remove(dst)
	}
--- end

[moveRecursive does not propagate childSkipped to parent directory]
file internal/postproc/stage_finalize.go
--- anchor
	if childSkipped {
		*skipped = true
	}
--- replace
	if false && childSkipped {
		*skipped = true
	}
--- end

[moveRecursive removes pre-existing empty directory on merge]
file internal/postproc/stage_finalize.go
--- anchor
	if created && childSkipped {
--- replace
	if (created || true) && childSkipped {
--- end

[moveRecursive removes EmptyFromSource with no pending deletions]
file internal/postproc/stage_finalize.go
--- anchor
	if created && childSkipped {
--- replace
	if created {
--- end
