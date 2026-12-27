# Small single-file mutation guards for cmd/gonzbd/main.go (larger topic specs live alongside).
pkg ./cmd/gonzbd/
run ^(TestDownloadDirFlagIsRejected|TestLoadOrCreateConfig_PersistsGeneratedKeys)$

# --- dirflag ---

[the flag is defined again]
file cmd/gonzbd/main.go
run TestDownloadDirFlagIsRejected
--- anchor
	verbose := flag.Bool("v", false, "verbose logging")
--- replace
	verbose := flag.Bool("v", false, "verbose logging")
	_ = flag.String("download-dir", "", "x")
--- end

# --- genkeys ---

[serve mode does not write the generated keys back]
file cmd/gonzbd/main.go
run TestLoadOrCreateConfig_PersistsGeneratedKeys$
--- anchor
		if persist {
			if err := cfg.PersistGeneratedKeys(); err != nil {
--- replace
		if false {
			if err := cfg.PersistGeneratedKeys(); err != nil {
--- end

[one-shot mode writes them too]
file cmd/gonzbd/main.go
run TestLoadOrCreateConfig_PersistsGeneratedKeys$
--- anchor
		if persist {
			if err := cfg.PersistGeneratedKeys(); err != nil {
--- replace
		if true {
			if err := cfg.PersistGeneratedKeys(); err != nil {
--- end
