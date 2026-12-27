pkg ./internal/app/
run TestCompleteFinalizedFile_Evicted

# A completion whose job is evicted before the residency check is not marked,
# because the settle, the peek and the DirectUnpack feed may have been skipped
# (#868). (MarkFileComplete's own evicted-job path is pinned in
# internal/job/testdata/mark_complete_evicted.spec.)

[the residency check before the mark dropped]
file internal/app/app.go
--- anchor
		if !j.Resident() {
--- replace
		if false {
--- end
