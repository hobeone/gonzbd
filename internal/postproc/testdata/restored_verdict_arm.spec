pkg ./internal/postproc/
run ^(TestBuildDownloadFileList_RestoredVerdictIsNotReportedClean|TestBuildDownloadFileList_RepairedJobReportsFetchedVolumesAfterRestart)$

[AttachContent stops seeding the restored reason, as before #504: the verdict is lost across the restart and the job reports verified clean]
file internal/job/content.go
run ^TestBuildDownloadFileList_RestoredVerdictIsNotReportedClean$
--- anchor
	j.progress.restorePar2ReleaseReason(j.restoredPar2Reason)
--- replace
	j.progress.restorePar2ReleaseReason("")
--- end

[arm C1 neutered with the fixture intact, so the job falls through to the bare heldVols arm — pins the assertions rather than the fixture guard]
file internal/postproc/filelist.go
run ^TestBuildDownloadFileList_RestoredVerdictIsNotReportedClean$
--- anchor
	case heldVols > 0 && p.HasPar2Verdict():
--- replace
	case false:
--- end

[the fetched arm neutered with the fixture intact, so the repaired job falls past the only arm that can speak for it and prints nothing]
file internal/postproc/filelist.go
run ^TestBuildDownloadFileList_RepairedJobReportsFetchedVolumesAfterRestart$
--- anchor
	case fetchedVols > 0:
--- replace
	case false:
--- end
