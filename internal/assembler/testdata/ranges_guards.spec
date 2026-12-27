# Small single-file mutation guards for internal/assembler/ranges.go (larger topic specs live alongside).
pkg ./internal/assembler/
run ^(TestOverlap_PartialRangeOverlapIsRefused|TestOverlap_ContainedOverlapStillCompletesTheFile|TestOwnedRanges_ClaimKeepsOffsetOrder)$

# --- interval_owner_straddle ---

[only a shared start offset collides (partial overlap)]
file internal/assembler/ranges.go
run ^TestOverlap_PartialRangeOverlapIsRefused$
--- anchor
		if o.s[i].r.intersects(r) {
--- replace
		if o.s[i].r.Off == r.Off {
--- end

[only a shared start offset collides (contained overlap)]
file internal/assembler/ranges.go
run ^TestOverlap_ContainedOverlapStillCompletesTheFile$
--- anchor
		if o.s[i].r.intersects(r) {
--- replace
		if o.s[i].r.Off == r.Off {
--- end

# --- owned_ranges_order ---
# claim inserts each range at its offset position, so ownerOf's binary search,
# which assumes the slice is sorted, finds every entry's owner.

[claim appends instead of inserting in offset order]
file internal/assembler/ranges.go
run TestOwnedRanges_ClaimKeepsOffsetOrder$
--- anchor
	o.s = slices.Insert(o.s, lo, ownedRange{r: r, id: id})
--- replace
	o.s = slices.Insert(o.s, len(o.s), ownedRange{r: r, id: id})
--- end

[claim prepends instead of inserting in offset order]
file internal/assembler/ranges.go
run TestOwnedRanges_ClaimKeepsOffsetOrder$
--- anchor
	o.s = slices.Insert(o.s, lo, ownedRange{r: r, id: id})
--- replace
	o.s = slices.Insert(o.s, 0, ownedRange{r: r, id: id})
--- end
