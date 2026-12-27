# Small single-file mutation guards for internal/nntp/conn.go (larger topic specs live alongside).
pkg ./internal/nntp/
run ^(TestDialHandshakeCtxCancelSurfacesAsContextCanceled|TestDialHandshakeCtxDeadlineSurfacesAsDeadlineExceeded|TestDialHandshakeServerRejectionNotWrappedWhenCtxEndsBeforeTheCheck|TestIdleTimeoutReaderForcesDeadlineWhenHandshakeCtxAlreadyDone)$

# --- handshake_ctx_wrap ---

[the ctx-ended check guarding Dial's handshake-failure wrap dropped]
file internal/nntp/conn.go
run TestDialHandshakeCtxCancelSurfacesAsContextCanceled|TestDialHandshakeCtxDeadlineSurfacesAsDeadlineExceeded|TestDialHandshakeServerRejectionNotWrappedWhenCtxEndsBeforeTheCheck
--- anchor
		if ctxErr := handshakeCtx.Err(); ctxErr != nil && errors.Is(err, os.ErrDeadlineExceeded) {
--- replace
		if ctxErr := handshakeCtx.Err(); false && errors.Is(err, os.ErrDeadlineExceeded) {
--- end

[the errors.Is(err, os.ErrDeadlineExceeded) discriminator dropped, leaving only ctx-ended]
file internal/nntp/conn.go
run TestDialHandshakeCtxCancelSurfacesAsContextCanceled|TestDialHandshakeCtxDeadlineSurfacesAsDeadlineExceeded|TestDialHandshakeServerRejectionNotWrappedWhenCtxEndsBeforeTheCheck
--- anchor
		if ctxErr := handshakeCtx.Err(); ctxErr != nil && errors.Is(err, os.ErrDeadlineExceeded) {
--- replace
		if ctxErr := handshakeCtx.Err(); ctxErr != nil && (errors.Is(err, os.ErrDeadlineExceeded) || true) {
--- end

# --- idle_timeout_reader_handshake_ctx ---

[the handshakeCtx-done check in idleTimeoutReader.Read dropped, restoring the pre-fix unconditional re-arm]
file internal/nntp/conn.go
run TestIdleTimeoutReaderForcesDeadlineWhenHandshakeCtxAlreadyDone
--- anchor
	if ctx := r.handshakeCtx; ctx != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
--- replace
	if ctx := r.handshakeCtx; ctx != nil {
		if false {
--- end
