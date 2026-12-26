pkg ./internal/postproc/
run TestSampleCleanup_|TestDeletePending_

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
