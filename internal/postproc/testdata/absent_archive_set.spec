pkg ./internal/postproc/
run ^(TestQuickCheck_(SetForAnArchiveNobodyPostedDoesNotFailTheJob|DeliveredFileNothingClaimedKeepsTheArchiveSetRepaired|ArchiveSetAloneIsNotAbsent|SetForAMissingPlainFileIsNotAbsent|FailedArticleKeepsTheArchiveSetRepaired)|TestRepair_SkipsAnAbsentSetWhileRepairingTheOthers|TestAbsentArchiveSets)$

# A par2 set that protects only archives nobody posted is skipped, not repaired
# into a failure. Each mutation removes one half of that judgement.

[the judgement is never made]
file internal/postproc/stage_quickcheck.go
--- anchor
		absent = absentArchiveSets(a)
--- replace
		absent = nil
--- end

[a failed article no longer disqualifies the judgement]
file internal/postproc/stage_quickcheck.go
--- anchor
	if job.Job.FailedBytes() == 0 {
--- replace
	if true {
--- end

[the verdict still counts the absent set's entries]
file internal/postproc/stage_quickcheck.go
--- anchor
	for _, name := range absent {
		skip[name] = true
--- replace
	for _, name := range absent {
		_ = name
--- end

[repair attempts the absent set]
file internal/postproc/stage_repair.go
--- anchor
		if job.par2Absent(set.Name) {
--- replace
		if false {
--- end

[an unclaimed delivered file no longer disqualifies the judgement]
file internal/postproc/stage_quickcheck.go
--- anchor
	if len(a.ID.Unclaimed) > 0 {
--- replace
	if false {
--- end

[a set no other set backs is judged absent]
file internal/postproc/stage_quickcheck.go
--- anchor
	if len(absent) == 0 || claimedBytes == 0 || claimedBytes*100 < absentSize*absentCoverage {
--- replace
	if len(absent) == 0 || claimedBytes*100 < absentSize*absentCoverage {
--- end

[a set with a delivered entry is judged absent]
file internal/postproc/stage_quickcheck.go
--- anchor
		if len(fds) < entries[set] {
--- replace
		if false {
--- end

[a missing plain file is judged an absent archive]
file internal/postproc/stage_quickcheck.go
--- anchor
			return kind == unpack.UnknownArchive || deliveredContent[content{fd.Hash16k, fd.FileSize}]
--- replace
			_ = kind
			return deliveredContent[content{fd.Hash16k, fd.FileSize}]
--- end

[a set with some entries delivered is judged on its undelivered ones alone]
file internal/postproc/stage_quickcheck.go
--- anchor
		if len(fds) < entries[set] {
--- replace
		if len(fds) == 0 {
--- end

[delivered entries of the other sets need not cover the archive]
file internal/postproc/stage_quickcheck.go
--- anchor
	if len(absent) == 0 || claimedBytes == 0 || claimedBytes*100 < absentSize*absentCoverage {
--- replace
	if len(absent) == 0 || claimedBytes == 0 {
--- end

[coverage is judged against a looser threshold]
file internal/postproc/stage_quickcheck.go
--- anchor
const absentCoverage = 95
--- replace
const absentCoverage = 94
--- end

[an entry with a delivered one's content is still judged absent]
file internal/postproc/stage_quickcheck.go
--- anchor
			return kind == unpack.UnknownArchive || deliveredContent[content{fd.Hash16k, fd.FileSize}]
--- replace
			return kind == unpack.UnknownArchive
--- end
