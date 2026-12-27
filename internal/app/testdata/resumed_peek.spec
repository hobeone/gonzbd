pkg ./internal/app/
run Test(InstallVerification_PeeksAFinishedFileBeforeMarkingItComplete|InstallVerification_TheResidencyPeekBlocksTheJobBeforeTheMark|CompleteFinalizedFile_ResumedCompletionIsNotPeeked|Hydrate_PeeksEachFileTheVerifierFinishedBeforeItIsMarked|Hydrate_RealPeekBlocksTheJobFromInsideTheTicksHydration)$

[the hydration drops the peek's failure message]
file internal/app/residency.go
run ^TestHydrate_RealPeekBlocksTheJobFromInsideTheTicksHydration$
--- anchor
		if msg := r.peek(j, fi); failMsg == "" {
--- replace
		if msg := r.peek(j, fi); false && failMsg == "" {
--- end

[the Resumed completion is enqueued without the message]
file internal/app/record.go
run ^TestHydrate_RealPeekBlocksTheJobFromInsideTheTicksHydration$
--- anchor
	fc := FileComplete{Job: j, FileIdx: fileIdx, Resumed: true, FailMsg: failMsg}
--- replace
	fc := FileComplete{Job: j, FileIdx: fileIdx, Resumed: true}
--- end

[the message reaches only the flagged file's completion, not the job's]
file internal/app/residency.go
run ^TestHydrate_RealPeekBlocksTheJobFromInsideTheTicksHydration$
--- anchor
		r.finished(j, fi, failMsg)
--- replace
		r.finished(j, fi, func() string {
			if fi == 1 {
				return failMsg
			}
			return ""
		}())
--- end

[the consumer ignores the carried message]
file internal/app/app.go
run ^TestHydrate_RealPeekBlocksTheJobFromInsideTheTicksHydration$
--- anchor
	unwantedFail := fc.FailMsg
--- replace
	unwantedFail := ""
--- end

[installVerification marks a finished file before it peeks it]
file internal/app/residency.go
run ^TestInstallVerification_PeeksAFinishedFileBeforeMarkingItComplete$
--- anchor
			if peek != nil {
				peek(fi)
			}
			if err := j.MarkFileComplete(fi); err != nil {
--- replace
			_ = j.MarkFileComplete(fi)
			if peek != nil {
				peek(fi)
			}
			if err := j.MarkFileComplete(fi); err != nil {
--- end

[installVerification never peeks a finished file]
file internal/app/residency.go
run ^TestInstallVerification_PeeksAFinishedFileBeforeMarkingItComplete$
--- anchor
			if peek != nil {
				peek(fi)
			}
--- replace
--- end

[Hydrate does not hand the peek to installVerification]
file internal/app/residency.go
run ^TestHydrate_PeeksEachFileTheVerifierFinishedBeforeItIsMarked$
--- anchor
		peek = func(fi int) {
--- replace
		_ = func(fi int) {
--- end

[the application installs no peek on its residency]
file internal/app/app.go
run ^TestHydrate_RealPeekBlocksTheJobFromInsideTheTicksHydration$
--- anchor
	app.residency.peek = app.peekResumedFile
--- replace
--- end

[the Resumed consumer peeks again]
file internal/app/app.go
run ^TestCompleteFinalizedFile_ResumedCompletionIsNotPeeked$
--- anchor
	if !fc.Resumed {
		unwantedFail = app.peekArchiveForUnwanted(j, fc)
--- replace
	if true {
		unwantedFail = app.peekArchiveForUnwanted(j, fc)
--- end
