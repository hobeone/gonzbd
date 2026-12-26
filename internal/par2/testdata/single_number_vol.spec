pkg ./internal/par2/
run TestSetName_SingleNumberVolume$|TestIsVolume_SingleNumberVolume$|TestFindPar2Files$

[single-number "-" recovery volumes require a leading block count again]
file internal/par2/par2.go
--- anchor
`(?i)\.vol(?:\d*-\d+|\d+\+\d+)$`
--- replace
`(?i)\.vol\d+[-+]\d+$`
--- end
