pkg ./internal/assembler/
run TestOverlap_PartialRangeOverlapIsRefused|TestOwnedRanges_IntersectionIsOwned|TestFileWriter_FaultedWriteOwnsNothing|TestOverlap_ArrivalStartingBeforeTheIncumbentIsRefused|TestOverlap_ZeroLengthArrivalInsideOwnedRangeIsAccepted|TestFaultedIncumbent_TakenOverThenRedeliveryRefused

[intersection never reported]
file internal/assembler/ranges.go
--- anchor
		if o.s[i].r.intersects(r) {
--- replace
		if false {
--- end

[range claimed before the write returned]
file internal/assembler/filewriter.go
run ^TestFileWriter_FaultedWriteOwnsNothing$
--- anchor
	_, err := w.writeAt(data, off)
--- replace
	w.owned.claim(Range{Off: off, Len: int64(len(data))}, id)
	_, err := w.writeAt(data, off)
--- end

[a faulted incumbent claims its range before the write returns]
file internal/assembler/filewriter.go
run ^TestFaultedIncumbent_TakenOverThenRedeliveryRefused$
--- anchor
	_, err := w.writeAt(data, off)
--- replace
	w.owned.claim(Range{Off: off, Len: int64(len(data))}, id)
	_, err := w.writeAt(data, off)
--- end

[acceptArticle probes only the arrival's first byte]
file internal/assembler/assembler.go
--- anchor
	if _, settled := f.w.owned.ownerOf(rng); settled {
--- replace
	if _, settled := f.w.owned.ownerOf(Range{Off: rng.Off, Len: min(rng.Len, 1)}); settled {
--- end
