pkg ./internal/par2/
run TestSetName_SingleNumberVolume$|TestIsVolume_SingleNumberVolume$|TestFindPar2Files$|TestFindPar2Files_VolDashIndexSetsStaySeparate$|TestFindPar2Files_VolDashIndexOnlyDifferentSetIDs$

[single-number "-" recovery volumes require a leading block count again]
file internal/par2/par2.go
--- anchor
`(?i)\.vol(?:\d*-\d+|\d+\+\d+)$`
--- replace
`(?i)\.vol\d+[-+]\d+$`
--- end

[vol-dash index treated as volume]
file internal/par2/par2.go
--- anchor
		if !isVolDashIndex && isVolume(base) {
--- replace
		if isVolume(base) {
--- end

[SetID check for deferred vol-dash indexes disabled]
file internal/par2/par2.go
--- anchor
				if !entryHasSetID[path] || setIDsByGroup[name][entrySetID[path]] < 2 {
--- replace
				if false {
--- end
