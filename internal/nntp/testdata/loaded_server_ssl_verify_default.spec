pkg ./internal/nntp/
run ^TestBuildTLSConfig_LoadedServerWithoutSSLVerifyVerifies$

# Caller-side pin for NNTP TLS verification on loaded servers (config's default
# SSLVerifyHostname parsing is pinned in internal/config/testdata/server_ssl_verify_default.spec).

[buildTLSConfig skips verification for SSLVerifyHostname/SSLVerifyStrict]
file internal/nntp/tls.go
--- anchor
	case config.SSLVerifyHostname, config.SSLVerifyStrict:
		// Both rely on the default chain+hostname verification. The
--- replace
	case config.SSLVerifyHostname, config.SSLVerifyStrict:
		cfg.InsecureSkipVerify = true
		// Both rely on the default chain+hostname verification. The
--- end
