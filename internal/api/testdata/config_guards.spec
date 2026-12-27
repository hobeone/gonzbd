# Small single-file mutation guards for internal/api/config.go (larger topic specs live alongside).
pkg ./internal/api/
run ^(TestModeGetConfig_SectionSelection|TestModeConfig_Dispatch|TestConfigSpeedLimit_Conversions|TestConfigTestServer_RequestParameters|TestSetConfigDownloadDir_RefusedWithAQueuedJob|TestSetConfigDownloadDir_AppliesWithAnEmptyQueue|TestSetConfigDownloadDir_SameValueSucceedsWithAQueuedJob|TestSetConfigDownloadDir_InvalidValueIsStillABadRequest|TestSetConfigDownloadDir_ApplicationGetsTheExpandedPath)$

# --- config_handlers ---

[plain speed limit numbers no longer read as KiB/s]
file internal/api/config.go
run TestModeConfig_Dispatch|TestConfigSpeedLimit_Conversions|TestConfigTestServer_RequestParameters|TestModeGetConfig_SectionSelection
--- anchor
		bytesPerSec = n * 1024
--- replace
		bytesPerSec = n
--- end

[an unknown section stops being an empty object]
file internal/api/config.go
run TestModeConfig_Dispatch|TestConfigSpeedLimit_Conversions|TestConfigTestServer_RequestParameters|TestModeGetConfig_SectionSelection
--- anchor
		if !ok {
			// Section not found
--- replace
		if !ok && false {
			// Section not found
--- end

# --- download_dir_refusal ---

[the application's refusal ignored by the handler]
file internal/api/config.go
run TestSetConfigDownloadDir_
--- anchor
		if err := s.downloads.SetDownloadDir(trial.General.DownloadDir); err != nil {
--- replace
		if err := s.downloads.SetDownloadDir(trial.General.DownloadDir); false {
--- end

[the raw request value passed to the application instead of the expanded one]
file internal/api/config.go
run TestSetConfigDownloadDir_
--- anchor
		if err := s.downloads.SetDownloadDir(trial.General.DownloadDir); err != nil {
--- replace
		if err := s.downloads.SetDownloadDir(value); err != nil {
--- end

# --- speedlimit_persist ---

[speedlimit keeps the saved bandwidth_perc]
file internal/api/config.go
run ^TestConfigSpeedLimit_Conversions$
--- anchor
			setErr = c.SetLocked("downloads", "bandwidth_perc", "100")
--- replace
			setErr = nil
--- end

[speedlimit does not save bandwidth_max]
file internal/api/config.go
run ^TestConfigSpeedLimit_Conversions$
--- anchor
			if setErr = c.SetLocked("downloads", "bandwidth_max", bsVal.String()); setErr == nil {
--- replace
			if _ = bsVal; setErr == nil {
--- end
