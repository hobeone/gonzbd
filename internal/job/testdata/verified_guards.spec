# Small single-file mutation guards for internal/job/verified.go (larger topic specs live alongside).
pkg ./internal/job/
run ^(TestJobFileState|TestSettleFileCRC_CombinesWithoutTheLock|TestInstallVerified_ReplacesAnArticlesEarlierRow|TestInstallVerified_MergesALaterInstallWithTheResidentRows|TestFileRows_ReturnsACopy|TestInstallRows_KeepsACopyOfTheFirstInstall|TestMarkArticleWritten_ReplacesWithoutReachingAClone|TestMarkArticleWritten_MarksDoneAndKeepsTheRow|TestPlaceRows_KeepsOnlyRowsOfTheFile|TestInstallFileVerification_CompleteFileKeepsAZeroLengthRow|TestInstallVerified_KeepsAZeroLengthRow)$

# --- file_state ---
# Job.FileState reads each field of one file's progress, and reports no state
# for a file the job does not have.

[the filename is not read]
file internal/job/verified.go
run ^TestJobFileState$
--- anchor
	return durability.FileState{FileIdx: fi, Complete: f.Complete, Filename: f.Filename, FetchPolicy: uint8(f.Fetch)}
--- replace
	return durability.FileState{FileIdx: fi, Complete: f.Complete, FetchPolicy: uint8(f.Fetch)}
--- end

[the upper bound is not checked]
file internal/job/verified.go
run ^TestJobFileState$
--- anchor
	if p == nil || fi < 0 || fi >= len(p.files) {
		return durability.FileState{}, false
--- replace
	if p == nil || fi < 0 || fi > len(p.files) {
		return durability.FileState{}, false
--- end

# --- settle_crc_lock_span ---

[contentMu held across the sort and the combine]
file internal/job/verified.go
run TestSettleFileCRC_CombinesWithoutTheLock
--- anchor
	// --- No lock held below this line ---
	if j.settleCombineHook != nil {
--- replace
	j.contentMu.Lock()
	defer j.contentMu.Unlock()
	if j.settleCombineHook != nil {
--- end

[an unchanged file is combined again under the lock]
file internal/job/verified.go
run TestSettleFileCRC_CombinesWithoutTheLock
--- anchor
	if !sameSlice(j.progress.written[fileIdx], in.rows) {
--- replace
	if true {
--- end

# --- upsert_rows ---
# upsertRows is the one replace-or-append of resident rows: a row for an
# article that has one replaces it, in a new slice.

[an existing row is duplicated, not replaced]
file internal/job/verified.go
run ^(TestMarkArticleWritten_ReplacesWithoutReachingAClone|TestMarkArticleWritten_MarksDoneAndKeepsTheRow|TestInstallVerified_ReplacesAnArticlesEarlierRow|TestInstallVerified_MergesALaterInstallWithTheResidentRows|TestInstallRows_KeepsACopyOfTheFirstInstall|TestFileRows_ReturnsACopy)$
--- anchor
		k, ok := at[r.ArtIdx]
--- replace
		k, ok := at[r.ArtIdx]
		ok = ok && false
--- end

[a replacement edits the stored slice in place]
file internal/job/verified.go
run ^(TestMarkArticleWritten_ReplacesWithoutReachingAClone|TestMarkArticleWritten_MarksDoneAndKeepsTheRow|TestInstallVerified_ReplacesAnArticlesEarlierRow|TestInstallVerified_MergesALaterInstallWithTheResidentRows|TestInstallRows_KeepsACopyOfTheFirstInstall|TestFileRows_ReturnsACopy)$
--- anchor
		if !copied {
			out = slices.Clone(out)
			copied = true
		}
--- replace
		if !copied {
			copied = true
		}
--- end

# --- zero_length_row ---
# A zero-length row MarkArticleWritten accepts live is placed after a restart
# too.

[placeRows drops a zero-length row as it once did]
file internal/job/verified.go
run Test(InstallFileVerification_CompleteFileKeepsAZeroLengthRow|InstallVerified_KeepsAZeroLengthRow|PlaceRows_KeepsOnlyRowsOfTheFile)$
--- anchor
|| !r.HasValidShape() {
--- replace
|| !r.HasValidShape() || r.Length == 0 {
--- end

[placeRows places a row whatever its shape]
file internal/job/verified.go
run Test(InstallFileVerification_CompleteFileKeepsAZeroLengthRow|InstallVerified_KeepsAZeroLengthRow|PlaceRows_KeepsOnlyRowsOfTheFile)$
--- anchor
|| !r.HasValidShape() {
--- replace
|| false {
--- end
