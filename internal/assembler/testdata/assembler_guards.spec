# Small single-file mutation guards for internal/assembler/assembler.go (larger topic specs live alongside).
pkg ./internal/assembler/
run ^(TestOpenTargetFile_ClosedJobDropsTheArticle|TestOpenTargetFile_RefusesToWriteOutOfTheJobDirectory|TestDispatchRequest_ReleasesEveryArticleRequestOnce|TestDispatchRequest_ADuplicateIsReleasedOnItsOwn|TestWriteFault_IsRoutedOutOfTheAssembler)$

# --- closed_job ---
# An article whose resolver answers ErrJobClosed is dropped silently; it is
# not a storage fault and no file is opened.

[the closed-job branch in processRequest is unreachable]
file internal/assembler/assembler.go
run TestOpenTargetFile_ClosedJobDropsTheArticle$
--- anchor
		if errors.Is(err, ErrJobClosed) {
			// The resolver says the job no longer accepts writes. Dropped as
--- replace
		if false {
			// The resolver says the job no longer accepts writes. Dropped as
--- end

# --- os_root_open ---
# The writer opens a job's file with fsutil.OpenNoFollow on an os.Root on the
# job directory, so a symlink planted under the target's name, pointing out of
# the directory or at a sibling inside it, or a name that climbs out with
# "..", is refused at the open rather than followed to create or write
# another file.

[the target opened by plain path]
file internal/assembler/assembler.go
run TestOpenTargetFile_RefusesToWriteOutOfTheJobDirectory$
--- anchor
	return fsutil.OpenNoFollow(root, name, os.O_WRONLY|os.O_CREATE, 0o644)
--- replace
	return os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE, 0o644)
--- end

[the rooted open follows a link inside the job directory]
file internal/assembler/assembler.go
run TestOpenTargetFile_RefusesToWriteOutOfTheJobDirectory$
--- anchor
	return fsutil.OpenNoFollow(root, name, os.O_WRONLY|os.O_CREATE, 0o644)
--- replace
	return root.OpenFile(name, os.O_WRONLY|os.O_CREATE, 0o644)
--- end

# --- release ---

[the worker never calls an article request's Release]
file internal/assembler/assembler.go
run TestDispatchRequest_ReleasesEveryArticleRequestOnce|TestDispatchRequest_ADuplicateIsReleasedOnItsOwn
--- anchor
		defer req.Release()
--- replace
		defer func() {}()
--- end

# --- write_through ---

[routeOutcome drops the write-fault report]
file internal/assembler/assembler.go
run Test(WriteFault_IsRoutedOutOfTheAssembler)$
--- anchor
		a.noteArticlesUnwritten(req, []int32{req.ArtIdx})
		a.noteWriteFault(f.info.Path(), req, o.fault)
--- replace
		a.noteWriteFault(f.info.Path(), req, o.fault)
--- end

[routeOutcome reports the write fault twice]
file internal/assembler/assembler.go
run Test(WriteFault_IsRoutedOutOfTheAssembler)$
--- anchor
		a.noteArticlesUnwritten(req, []int32{req.ArtIdx})
		a.noteWriteFault(f.info.Path(), req, o.fault)
--- replace
		a.noteArticlesUnwritten(req, []int32{req.ArtIdx})
		a.noteArticlesUnwritten(req, []int32{req.ArtIdx})
		a.noteWriteFault(f.info.Path(), req, o.fault)
--- end
