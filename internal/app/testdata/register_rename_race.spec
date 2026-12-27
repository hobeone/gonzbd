pkg ./internal/app/
run TestRegisterFile_RenameBetweenNameReadAndFilenameWrite$|TestRegisterFile_GivesUpAfterRenamesKeepWinning$|TestRegisterFile_DoesNotRetryOtherFailures$

# A rename accepted between registerFile's read of the job's name and its
# recording of the file's filename must retry under the new name (#838).
# (RecordFileFilename's own name check is pinned in internal/job/testdata/rename_record.spec.)

[registerFile does not retry a stale name]
file internal/app/pipeline.go
--- anchor
		if !errors.Is(err, job.ErrNameChanged) || attempt == registerNameAttempts {
--- replace
		if true {
--- end

[registerFile retries past its bound]
file internal/app/pipeline.go
--- anchor
		if !errors.Is(err, job.ErrNameChanged) || attempt == registerNameAttempts {
--- replace
		if !errors.Is(err, job.ErrNameChanged) || attempt == registerNameAttempts+1 {
--- end

[registerFile retries every failure]
file internal/app/pipeline.go
--- anchor
		if !errors.Is(err, job.ErrNameChanged) || attempt == registerNameAttempts {
--- replace
		if err == nil || attempt == registerNameAttempts {
--- end
