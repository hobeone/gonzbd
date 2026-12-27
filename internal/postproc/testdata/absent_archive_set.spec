pkg ./internal/postproc/
run ^(TestQuickCheck_(SetForAnArchiveNobodyPostedDoesNotFailTheJob|DeliveredFileNothingClaimedKeepsTheArchiveSetRepaired|ArchiveSetAloneIsNotAbsent|SetForAMissingPlainFileIsNotAbsent|FailedContentArticleKeepsTheArchiveSetRepaired|FailedRecoveryVolumeArticleDoesNotBlockTheJudgement|FileOnDiskOutsideTheManifestIsNotAbsent|NameMatchAtTheWrongLengthCreditsNoBytes)|TestRepair_SkipsAnAbsentSetWhileRepairingTheOthers|TestAbsentArchiveSets)$

# A par2 set that protects only archives nobody posted is skipped, not repaired
# into a failure. Each mutation removes one half of that judgement.

[the judgement is never made]
file internal/postproc/stage_quickcheck.go
run ^TestQuickCheck_SetForAnArchiveNobodyPostedDoesNotFailTheJob$
--- anchor
		absent = absentArchiveSets(a)
--- replace
		absent = nil
--- end

[a failed content article no longer disqualifies the judgement]
file internal/postproc/stage_quickcheck.go
run ^TestQuickCheck_FailedContentArticleKeepsTheArchiveSetRepaired$
--- anchor
	if job.Job.ContentFailedBytes() == 0 {
--- replace
	if true {
--- end

[a failed par2 article disqualifies the judgement]
file internal/postproc/stage_quickcheck.go
run ^TestQuickCheck_FailedRecoveryVolumeArticleDoesNotBlockTheJudgement$
--- anchor
	if job.Job.ContentFailedBytes() == 0 {
--- replace
	if job.Job.FailedBytes() == 0 {
--- end

[the verdict still counts the absent set's entries]
file internal/postproc/stage_quickcheck.go
run ^TestQuickCheck_SetForAnArchiveNobodyPostedDoesNotFailTheJob$
--- anchor
	for _, name := range absent {
		skip[name] = true
--- replace
	for _, name := range absent {
		_ = name
--- end

[repair attempts the absent set]
file internal/postproc/stage_repair.go
run ^TestRepair_SkipsAnAbsentSetWhileRepairingTheOthers$
--- anchor
		if job.par2Absent(set.Name) {
--- replace
		if false {
--- end

[an unclaimed file in the directory no longer disqualifies the judgement]
file internal/postproc/stage_quickcheck.go
run ^TestQuickCheck_DeliveredFileNothingClaimedKeepsTheArchiveSetRepaired$
--- anchor
	if len(a.ID.Unclaimed) > 0 || len(a.ID.Unaccounted) == 0 {
--- replace
	if len(a.ID.Unaccounted) == 0 {
--- end

[a set with a matched entry is judged absent]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
		if len(fds) < entries[set] {
--- replace
		if false {
--- end

[a set with some entries matched is judged on its unmatched ones alone]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
		if len(fds) < entries[set] {
--- replace
		if len(fds) == 0 {
--- end

[a missing plain file is judged an absent archive]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
			return kind == unpack.UnknownArchive || matchedContent[contentOf(fd)]
--- replace
			_ = kind
			return matchedContent[contentOf(fd)]
--- end

[an entry with a matched one's content is still judged absent]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
			return kind == unpack.UnknownArchive || matchedContent[contentOf(fd)]
--- replace
			return kind == unpack.UnknownArchive
--- end

[matched entries need not cover the archives]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
	if len(absent) == 0 || absentSize == 0 || !covers(claimedBytes, absentSize) {
--- replace
	if len(absent) == 0 || absentSize == 0 {
--- end

[nothing matched is enough when the archives have no size]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
	if len(absent) == 0 || absentSize == 0 || !covers(claimedBytes, absentSize) {
--- replace
	if len(absent) == 0 || !covers(claimedBytes, absentSize) {
--- end

[coverage is judged against a looser threshold]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
const absentCoverage = 95
--- replace
const absentCoverage = 94
--- end

[a size sum wraps]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
		return math.MaxUint64
--- replace
		_ = uint64(math.MaxUint64)
		return sum
--- end

[the coverage product wraps]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
	return claimedHi > absentHi || (claimedHi == absentHi && claimedLo >= absentLo)
--- replace
	_, _ = claimedHi, absentHi
	return claimedLo >= absentLo
--- end

[matched bytes of one set overwrite each other]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
			matchedBytes[f.Desc.Set] = saturatingAdd(matchedBytes[f.Desc.Set], f.Desc.FileSize)
--- replace
			matchedBytes[f.Desc.Set] = f.Desc.FileSize
--- end

[matched bytes of two sets overwrite each other]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
			claimedBytes = saturatingAdd(claimedBytes, matchedBytes[set])
--- replace
			claimedBytes = matchedBytes[set]
--- end

[absent archive sizes overwrite each other]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
				absentSize = saturatingAdd(absentSize, fd.FileSize)
--- replace
				absentSize = fd.FileSize
--- end

[two sets over one archive count it twice]
file internal/postproc/stage_quickcheck.go
run ^TestAbsentArchiveSets$
--- anchor
			if !absentContent[contentOf(fd)] {
--- replace
			if true {
--- end

[a name match at the wrong length credits its declared size]
file internal/postproc/stage_quickcheck.go
run ^TestQuickCheck_NameMatchAtTheWrongLengthCreditsNoBytes$
--- anchor
		if !f.LengthDiffers() {
--- replace
		if true {
--- end
