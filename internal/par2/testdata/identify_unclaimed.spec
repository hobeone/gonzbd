pkg ./internal/par2/
run ^TestIdentify_(UnclaimedIsTheDeliveredFilesNoEntryClaimed|ContentMatchedFileIsNotUnclaimed)$

# Identification.Unclaimed is the delivered data files no entry claimed.

[no file is ever reported unclaimed]
file internal/par2/identify.go
--- anchor
		if !claimedFile[name] {
			id.Unclaimed = append(id.Unclaimed, name)
--- replace
		if false {
			id.Unclaimed = append(id.Unclaimed, name)
--- end

[every candidate is reported unclaimed]
file internal/par2/identify.go
--- anchor
		if !claimedFile[name] {
			id.Unclaimed = append(id.Unclaimed, name)
--- replace
		if true {
			id.Unclaimed = append(id.Unclaimed, name)
--- end
