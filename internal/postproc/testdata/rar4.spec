pkg ./internal/postproc/
run TestUnpackStage_RAR4_GoFirstThenUnrar

[the retry ignores go_rar_fallback]
file internal/postproc/stage_unpack.go
--- anchor
	if goErr != nil && ctx.Err() == nil && d.fallback && (d.noRetry == nil || !d.noRetry(goErr)) {
--- replace
	if goErr != nil && ctx.Err() == nil && (d.noRetry == nil || !d.noRetry(goErr)) {
--- end
