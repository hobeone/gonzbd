pkg ./internal/app/
run ^(TestRenameJob_RefusedAfterAFailedFirstArticle|TestInstallVerification_FilenameWithoutRowsMarksBegun)$

# #825: DownloadBegun reads the file registration (a resolved filename), which
# the permanent-failure path sets, not the start stamp, which it does not.
[DownloadBegun reverted to the start stamp or a done article]
file internal/job/content.go
run ^TestRenameJob_RefusedAfterAFailedFirstArticle$
--- anchor
	for i := range j.progress.files {
		if j.progress.files[i].Filename != "" {
			return true
		}
	}
	return false
--- replace
	return !j.progress.downloadStarted.IsZero() || j.progress.articlesResolved > j.progress.articlesFailed
--- end

# Caller-side pin on the restart path: buildVerifications forwards the stored
# filename to job.InstallVerification even for a file with no written rows
# (job.InstallVerification's own restore is pinned in
# internal/job/testdata/install_file_verification.spec).
[buildVerifications drops the stored filename]
file internal/app/residency.go
run ^TestInstallVerification_FilenameWithoutRowsMarksBegun$
--- anchor
			Filename:      f.Filename,
--- replace
			Filename:      "",
--- end
