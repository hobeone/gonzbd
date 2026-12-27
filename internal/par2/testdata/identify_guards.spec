# Small single-file mutation guards for internal/par2/identify.go (larger topic specs live alongside).
pkg ./internal/par2/
run ^(TestIdentify_UnclaimedIsTheDeliveredFilesNoEntryClaimed|TestIdentify_ContentMatchedFileIsNotUnclaimed|TestIdentification_NothingIdentified)$

# --- identify_unclaimed ---
# Identification.Unclaimed is the delivered data files no entry claimed.

[no file is ever reported unclaimed]
file internal/par2/identify.go
run ^TestIdentify_(UnclaimedIsTheDeliveredFilesNoEntryClaimed|ContentMatchedFileIsNotUnclaimed)$
--- anchor
		if !claimedFile[name] {
			id.Unclaimed = append(id.Unclaimed, name)
--- replace
		if false {
			id.Unclaimed = append(id.Unclaimed, name)
--- end

[every candidate is reported unclaimed]
file internal/par2/identify.go
run ^TestIdentify_(UnclaimedIsTheDeliveredFilesNoEntryClaimed|ContentMatchedFileIsNotUnclaimed)$
--- anchor
		if !claimedFile[name] {
			id.Unclaimed = append(id.Unclaimed, name)
--- replace
		if true {
			id.Unclaimed = append(id.Unclaimed, name)
--- end

# --- nothing_identified ---

[NothingIdentified ignores identified files]
file internal/par2/identify.go
run TestIdentification_NothingIdentified
--- anchor
	return len(id.Files) == 0 && len(id.Unaccounted) > 0
--- replace
	return len(id.Unaccounted) > 0
--- end

# A set with no entries is not the Layout B signature of anything.

[NothingIdentified ignores whether the set names any file]
file internal/par2/identify.go
run TestIdentification_NothingIdentified
--- anchor
	return len(id.Files) == 0 && len(id.Unaccounted) > 0
--- replace
	return len(id.Files) == 0
--- end
