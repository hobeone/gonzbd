pkg ./internal/par2/
run TestIdentify|TestAssess|TestApplyRenames|TestVerifyIdentified|TestComputeHash16k|TestRelocateFile|TestJoinKey

# Identify is a pure function over a directory and a par2 manifest, so its
# properties are expressible as mutations. Each block below covers one claim
# the design rests on; a test suite that survives any of them is asserting
# something weaker than it reads.

# The property that makes extending identification to flat sets safe at all.
# The matchers this replaces relocated a file as an inseparable part of
# matching it, so a flat set would have self-moved every correctly-named file.
# If NeedsRename can be forced true without a test dying, nothing pins that.
[every identification claims it needs a rename]
file internal/par2/identify.go
--- anchor
	return filepath.ToSlash(i.Desc.FileName) != filepath.ToSlash(i.OnDisk)
--- replace
	return true
--- end

# The mirror. Forcing it false must kill the obfuscated and subdirectory
# tests, which are the two cases where a rename is the entire point.
[no identification ever needs a rename]
file internal/par2/identify.go
--- anchor
	return filepath.ToSlash(i.Desc.FileName) != filepath.ToSlash(i.OnDisk)
--- replace
	return false
--- end

# Content matching is what resolves obfuscation. Neutered at the guard rather
# than at the lookup: hashIndex is still built above, so the mutated tree
# compiles and the tests get a real answer instead of COMPILE_ERROR.
[content matching never runs]
file internal/par2/identify.go
--- anchor
	if len(hashIndex) > 0 {
--- replace
	if false {
--- end

# (A mutation named "an ambiguous hash silently picks the second entry" lived
# here, anchored on `hashIndex[fd.Hash16k] = -1`. That sentinel is gone -- it
# was read back as manifest[prev] and panicked on a THIRD duplicate -- so the
# anchor went stale with the fix. "a shared Hash16k lets the first entry win",
# below, is its replacement against the sentinel-free code.)

# par2 cannot describe its own files, and a sidecar must never be claimed in
# place of a protected file. Without this the .nfo fixture — deliberately
# given the SAME bytes as the real file — becomes a candidate.
#
# Emptied at the DATA rather than at isIgnoredForIdentification's return:
# replacing that return drops the last use of "strings" and the mutated tree
# fails to build, which says nothing about whether the test discriminates.
# That is not hypothetical — it is what the first draft of this mutation did.
[sidecars become identification candidates]
file internal/par2/identify.go
--- anchor
var ignoredExtensions = []string{".par2", ".sfv", ".nfo"}
--- replace
var ignoredExtensions = []string{}
--- end

# Flattened-name matching survived the move out of matchByFlattenedName. Made
# a duplicate of the basename candidate rather than removed, so "strings" keeps
# its other use in isIgnoredForIdentification and the tree still builds.
[flattened-name matching never fires]
file internal/par2/identify.go
--- anchor
		claimName(ei, fd, strings.ReplaceAll(filepath.ToSlash(fd.FileName), "/", "_"), MatchFlattenedName)
--- replace
		claimName(ei, fd, filepath.Base(filepath.ToSlash(fd.FileName)), MatchFlattenedName)
--- end

# Pass 3 exists for entries sharing a Hash16k. Inverted rather than disabled:
# only CRC-less entries enter the index, so it is empty for any fixture that
# has IFSC data, while fd and ei both stay used and the tree builds.
[whole-file CRC32 matching never fires]
file internal/par2/identify.go
--- anchor
		if claimedEntry[ei] || fd.FileCRC32 == 0 || fd.FileSize == 0 {
--- replace
		if claimedEntry[ei] || fd.FileCRC32 != 0 || fd.FileSize == 0 {
--- end

# The guard that makes extending identification to flat sets safe, checked
# where it actually acts. Without it QuickCheck self-moves every correctly
# named file in an ordinary job, which no unit test of Identify can see.
# Ambiguity must be refused, not resolved by arrival order. Reintroducing the
# "first one wins" form is the shape the original code had via a sentinel, and
# with three entries that sentinel was read back as manifest[-1] and panicked.
[a shared Hash16k lets the first entry win]
file internal/par2/identify.go
--- anchor
		if _, dup := hashIndex[fd.Hash16k]; dup {
			ambiguous[fd.Hash16k] = true
			continue
		}
--- replace
		if _, dup := hashIndex[fd.Hash16k]; dup {
			continue
		}
--- end

# Pass 3's ambiguity, same rule. This is the literal original defect: an
# unconditional overwrite, so the LAST entry sharing a CRC and length wins.
[a shared CRC32 and length lets the last entry win]
file internal/par2/identify.go
--- anchor
		if _, dup := crcIndex[key]; dup {
			crcAmbiguous[key] = true
			continue
		}
--- replace
		if _, dup := crcIndex[key]; dup {
			crcIndex[key] = ei
			continue
		}
--- end

# Hash16k covers 16 KB, so the length has to agree too. Inverted rather than
# removed, which keeps info used and the tree building.
[a Hash16k match ignores the recorded length]
file internal/par2/identify.go
--- anchor
			(manifest[ei].FileSize > 0 && uint64(info.Size()) != manifest[ei].FileSize) { //nolint:gosec // size is non-negative
--- replace
			(manifest[ei].FileSize > 0 && uint64(info.Size()) == manifest[ei].FileSize) { //nolint:gosec // size is non-negative
--- end

# Every basename must be tried before any flattened form. Swapping the sweeps
# is the cheapest way to express the weaker ordering; merging them per-entry
# has the same effect and was the original bug.
[flattened names are matched before basenames]
file internal/par2/identify.go
--- anchor
	for ei, fd := range manifest {
		claimName(ei, fd, filepath.Base(filepath.ToSlash(fd.FileName)), MatchName)
	}
	for ei, fd := range manifest {
		claimName(ei, fd, strings.ReplaceAll(filepath.ToSlash(fd.FileName), "/", "_"), MatchFlattenedName)
	}
--- replace
	for ei, fd := range manifest {
		claimName(ei, fd, strings.ReplaceAll(filepath.ToSlash(fd.FileName), "/", "_"), MatchFlattenedName)
	}
	for ei, fd := range manifest {
		claimName(ei, fd, filepath.Base(filepath.ToSlash(fd.FileName)), MatchName)
	}
--- end

[relocation ignores whether a file needs renaming]
file internal/par2/assess.go
--- anchor
	for _, f := range id.Files {
		if !f.NeedsRename() {
			continue
		}
		a.Renames = append(a.Renames, Rename{From: f.OnDisk, To: f.Desc.FileName})
	}
--- replace
	for _, f := range id.Files {
		a.Renames = append(a.Renames, Rename{From: f.OnDisk, To: f.Desc.FileName})
	}
--- end

# ApplyRenames must act on Assessment.Renames, not re-derive the moves from the
# identifications. Re-deriving made Renames a second, parallel statement of the
# same thing, so a caller that filtered it was silently ignored and the two
# could drift with nothing to notice -- the owner-model violation Rule 2 names.
[relocation re-derives the moves instead of reading them]
file internal/par2/assess.go
--- anchor
	applied := make([]Rename, 0, len(a.Renames))
	for _, r := range a.Renames {
		fd, ok := descOf[r.From]
--- replace
	applied := make([]Rename, 0, len(a.Renames))
	for _, f := range a.ID.Files {
		r := Rename{From: f.OnDisk, To: f.Desc.FileName}
		if !f.NeedsRename() {
			continue
		}
		fd, ok := descOf[r.From]
--- end

# The ambiguity refusal on the CRC join. Two delivered files sharing a basename
# ("CD1/track01.flac", "CD2/track01.flac") would otherwise both resolve to
# whichever CRC was inserted last, so an intact release reports a mismatch and
# is sent to repair.
[an ambiguous basename resolves to the last file inserted]
file internal/par2/assess.go
--- anchor
		if _, dup := byBase[base]; dup {
			ambiguousBase[base] = true
			continue
		}
--- replace
		if _, dup := byBase[base]; dup {
			byBase[base] = d
			continue
		}
--- end

# The mirror: the exact-name lookup must come first, or two files that name
# themselves unambiguously would collide on their shared basename and both be
# refused, turning a verifiable release into one that fetches its recovery set.
[the join skips the exact-name lookup]
file internal/par2/assess.go
--- anchor
	if d, ok := idx.byName[onDisk]; ok {
		return d, true
	}
	d, ok := idx.byBase[joinKey(onDisk)]
	return d, ok
--- replace
	d, ok := idx.byBase[joinKey(onDisk)]
	return d, ok
--- end

# Verification must join on the BASENAME. Joining on the full path misses a
# file a previous run already relocated -- identification answers
# "Screens/shot.jpg" where the caller still says "shot.jpg" -- and reports an
# intact file unverified, which every caller reads as damage. Run against
# TestAssess_VerifiesAFileAPreviousRunRelocated rather than TestJoinKey so the
# behavioural consequence is pinned instead of the helper's own return value.
[the identification/CRC join uses the full path]
file internal/par2/assess.go
run ^TestAssess_VerifiesAFileAPreviousRunRelocated$
--- anchor
	return filepath.Base(filepath.ToSlash(name))
--- replace
	return filepath.ToSlash(name)
--- end

# Assess must not move anything. The whole ordering guarantee is that a verdict
# is computed from pre-rename state, so an Assess that relocated would describe
# a directory that no longer exists by the time it returned.
[assess relocates while it identifies]
file internal/par2/assess.go
--- anchor
		a.Renames = append(a.Renames, Rename{From: f.OnDisk, To: f.Desc.FileName})
--- replace
		a.Renames = append(a.Renames, Rename{From: f.OnDisk, To: f.Desc.FileName})
		if injectedRoot, injectedErr := os.OpenRoot(dir); injectedErr == nil {
			relocateFile(injectedRoot, f.OnDisk, f.Desc, log)
			_ = injectedRoot.Close()
		}
--- end
