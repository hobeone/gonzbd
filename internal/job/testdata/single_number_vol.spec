pkg ./internal/job/
run TestIsRecoveryVolume$|TestRecoveryVolumeBlocks$

[single-number "-" recovery volumes require a leading block count again]
file internal/job/par2name.go
--- anchor
`(?i)\.vol(?:\d*-\d+|\d+\+(0*[1-9]\d*))\.par2(?:[^a-zA-Z0-9.]|$)`
--- replace
`(?i)\.vol\d+(?:-\d+|\+(0*[1-9]\d*))\.par2(?:[^a-zA-Z0-9.]|$)`
--- end
