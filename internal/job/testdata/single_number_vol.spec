pkg ./internal/job/
run TestIsRecoveryVolume$|TestRecoveryVolumeBlocks$|TestNewFileTable_VolDashIndexNotRecoveryVolume$

[single-number "-" recovery volumes require a leading block count again]
file internal/job/par2name.go
--- anchor
`(?i)\.vol(?:\d*-\d+|\d+\+(0*[1-9]\d*))\.par2(?:[^a-zA-Z0-9.]|$)`
--- replace
`(?i)\.vol\d+(?:-\d+|\+(0*[1-9]\d*))\.par2(?:[^a-zA-Z0-9.]|$)`
--- end

[vol-dash index reclassification skipped]
file internal/job/filetable.go
--- anchor
	reclassifyVolDashIndexes(t.files)
--- replace
	_ = t.files
--- end
