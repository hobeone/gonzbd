pkg ./internal/assembler/
run ^(TestOverlap_PartialRangeOverlapIsRefused|TestOverlap_ContainedOverlapStillCompletesTheFile)$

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
