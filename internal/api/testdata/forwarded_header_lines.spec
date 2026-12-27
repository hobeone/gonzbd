pkg ./internal/api/
run ^(TestRequestScheme_RepeatedForwardingLines|TestCallerLevel_RepeatedForwardedForLine)$

# Caller-side pins for API trust/scheme delegation to internal/config (the
# header-line parsing itself is pinned in internal/config/testdata/forwarded_header_lines.spec).

[cookie auth skips config.IsTrustedRequest]
file internal/api/middleware.go
run ^TestCallerLevel_RepeatedForwardedForLine$
--- anchor
		if trusted, reason := config.IsTrustedRequest(r, cfg.TrustedRanges, cfg.VerifyXFF, cfg.ForwardHeader); !trusted {
--- replace
		if trusted, reason := true, ""; !trusted {
--- end

[requestScheme bypasses config.RequestScheme]
file internal/api/middleware.go
run ^TestRequestScheme_RepeatedForwardingLines$
--- anchor
	return config.RequestScheme(r, cfg.TrustedRanges, cfg.VerifyXFF, cfg.ForwardHeader)
--- replace
	return "http"
--- end
