pkg ./internal/directunpack/
run TestDirectUnpack_ContainmentViolationFailsTheRun|TestDirectUnpack_LinkMembersAreNeverCreated|TestDirectUnpack_HardLinkMemberToAJobFileIsSkipped|TestDirectUnpacker_ExtractMember

[DirectUnpack accepts results without the containment gate]
file internal/directunpack/directunpack.go
--- anchor
	if cErr := fsutil.CheckContainment(d.extractDir); cErr != nil {
--- replace
	if cErr := fsutil.CheckContainment(d.extractDir); cErr != nil && false {
--- end

# DirectUnpack extracts into a staging directory inside the job directory;
# this re-enables hard-link creation over job files (symlink and file-reference
# extraction are pinned in internal/unpack/testdata/rar_links.spec).

[DirectUnpack creates hard-link members over job files]
file internal/unpack/go_unrar.go
--- anchor
		skipLinkEntry(fh, opts, log)
		return nil
--- replace
		if fh.LinkType == rarengine.LinkHardLink {
			_ = root.Remove(destRel)
			return root.Link(fh.LinkTarget, destRel)
		}
		skipLinkEntry(fh, opts, log)
		return nil
--- end
