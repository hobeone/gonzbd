# Small single-file mutation guards for internal/app/verify.go (larger topic specs live alongside).
pkg ./internal/app/
run ^(TestRegisterFile_SuffixesANameAlreadyTakenOnDisk|TestVerifyJobFiles_AZeroLengthRowDoesNotMoveTheTrimBound)$

# --- register_unique_name ---
# registerFile names a new file through newJobFileLocation, which sanitizes it
# and then calls uniqueJobFileName, which Lstats through an os.Root on the job
# directory, so a name held by a file or a symlink gets a numeric suffix. Each
# half is reverted separately.

[registerFile skips the uniqueness check]
file internal/app/verify.go
run TestRegisterFile_SuffixesANameAlreadyTakenOnDisk$
--- anchor
	loc.Name = uniqueJobFileName(loc)
--- replace
	_ = uniqueJobFileName
--- end

[uniqueJobFileName never suffixes]
file internal/app/verify.go
run TestRegisterFile_SuffixesANameAlreadyTakenOnDisk$
--- anchor
	return fsutil.GetUniqueRelPath(root, loc.Name)
--- replace
	return loc.Name
--- end

# --- verify_trim_zero_length ---
# A zero-length row claims no range, so it does not move the bound a file
# finished by path is truncated to.

[a zero-length row counts toward the trim bound]
file internal/app/verify.go
run TestVerifyJobFiles_AZeroLengthRowDoesNotMoveTheTrimBound$
--- anchor
		if r.Length > 0 { // a zero-length article claims no range
--- replace
		if r.Length >= 0 { // a zero-length article claims no range
--- end
