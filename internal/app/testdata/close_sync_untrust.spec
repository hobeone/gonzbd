pkg ./internal/app/
run TestLooseRecord_FailedCloseSyncReturnsArticlesToOutstanding|TestLooseRecord_CloseTimeFsyncFaultUntrusts

# An article a failed close-time fsync covered was marked Done by the recorder
# when its WriteAt returned. The failed fsync untrusts its file, which is what
# clears that Done bit and withdraws the buffered row. (The assembler-side
# fsync untrust triggers are pinned in internal/assembler/testdata/fsync_untrust.spec.)

[the untrust leaves the articles Done in memory]
file internal/app/record.go
--- anchor
	if err := j.UntrustFile(fileIdx); err != nil {
--- replace
	if err := error(nil); err != nil {
--- end

[the untrust does not purge the file's buffered rows]
file internal/app/record.go
--- anchor
	if fv.DeleteAll || len(fv.DeleteArtIdxs) > 0 {
--- replace
	if false {
--- end
