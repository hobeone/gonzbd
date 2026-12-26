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
--- replace
		if a.Type != unpack.RarArchive || (false && filepath.Dir(a.MainFile) != cleanDir) {
--- end

[check only MainFile instead of all Parts in allRarSetsHaveFirstVolume]
file internal/postproc/stage_rarvolrecovery.go
--- anchor
		if !slices.ContainsFunc(a.Parts, hasFirstRarVolume) {
--- replace
		if !slices.ContainsFunc([]string{a.MainFile}, hasFirstRarVolume) {
--- end
