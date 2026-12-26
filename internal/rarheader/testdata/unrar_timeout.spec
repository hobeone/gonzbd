pkg ./internal/rarheader/
run ^TestInspectViaUnrar_(PreCanceledContextDoesNotLaunchSubprocess|AppliesTimeout|CancelsHangingProcessGroup|TimeoutReturnsDeadlineExceededEvenWithPasswordOutput)$
timeout 2m

# inspectViaUnrar honors caller context, applies unrarInspectTimeout, kills
# the entire child process group via cmdutil.BuildCommand, and reports
# runCtx.Err() before password classification.

[Inspect ignores caller context]
file internal/rarheader/rarheader.go
--- anchor
	info, err = inspectViaUnrar(ctx, p, ver)
--- replace
	info, err = inspectViaUnrar(context.Background(), p, ver)
--- end

[pre-canceled context check removed]
file internal/rarheader/rarheader.go
--- anchor
	if ctx.Err() != nil {
		return info, ctx.Err()
	}
--- replace
	if false {
		return info, ctx.Err()
	}
--- end

[unrar timeout removed]
file internal/rarheader/rarheader.go
--- anchor
	runCtx, cancel := context.WithTimeout(ctx, unrarInspectTimeout)
--- replace
	runCtx, cancel := context.WithCancel(ctx)
--- end

[process-group isolation removed]
file internal/rarheader/rarheader.go
--- anchor
var buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
	return cmdutil.BuildCommand(ctx, cmdutil.CmdConfig{}, name, args...)
}
--- replace
var buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
	return exec.CommandContext(ctx, name, args...), nil
}
--- end

[context cancellation in buildUnrarCommand removed]
file internal/rarheader/rarheader.go
--- anchor
var buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
	return cmdutil.BuildCommand(ctx, cmdutil.CmdConfig{}, name, args...)
}
--- replace
var buildUnrarCommand = func(_ context.Context, name string, args ...string) (*exec.Cmd, error) {
	return exec.Command(name, args...), nil
}
--- end

[runCtx.Err() not checked before isPasswordError]
file internal/rarheader/rarheader.go
--- anchor
		if runCtx.Err() != nil {
			return info, fmt.Errorf("rarheader: unrar vt: %w", runCtx.Err())
		}
--- replace
		if false {
			return info, fmt.Errorf("rarheader: unrar vt: %w", runCtx.Err())
		}
--- end

[checks parent ctx.Err() instead of runCtx.Err()]
file internal/rarheader/rarheader.go
--- anchor
		if runCtx.Err() != nil {
			return info, fmt.Errorf("rarheader: unrar vt: %w", runCtx.Err())
		}
--- replace
		if ctx.Err() != nil {
			return info, fmt.Errorf("rarheader: unrar vt: %w", ctx.Err())
		}
--- end
