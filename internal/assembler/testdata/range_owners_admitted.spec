pkg ./internal/assembler/
run ^TestFileWriter_RangeOwnersStayAdmitted$

# ownedRanges owns a range against every arrival, its owner included, because
# an owner stays in seenDone (#930). (admit's duplicate check and the write
# ordering are pinned in resolve.spec and interval_owner.spec.)

[Written takes the article out of seenDone]
file internal/assembler/filewriter.go
--- anchor
	case dispositionWritten:
		// The admission stands: seenDone kept, the part kept.
--- replace
	case dispositionWritten:
		delete(w.seenDone, artIdx)
--- end

[FetchFailed takes a written article out of seenDone]
file internal/assembler/filewriter.go
--- anchor
		if !wasDone && !wasFailed {
			w.partsWritten++
		}
--- replace
		if !wasDone && !wasFailed {
			w.partsWritten++
		}
		delete(w.seenDone, artIdx)
--- end
