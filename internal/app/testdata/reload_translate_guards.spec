# Small single-file mutation guards for internal/app/reload_translate.go (larger topic specs live alongside).
pkg ./internal/app/
run ^(TestUnpackConfigFromPP_ForwardsProbeHasProblem|TestUnpackConfigFromPP_ForwardsProbeUnrarVersion)$

# --- unpack_probe_wiring ---

[the probe's HasProblem never reaches the unpack config]
file internal/app/reload_translate.go
run TestUnpackConfigFromPP_ForwardsProbeHasProblem
--- anchor
			HasProblem:       probe.UnrarInfo.HasProblem,
--- replace
			HasProblem:       false,
--- end

# --- unrar_version_plumbing ---
# The detected unrar version must reach the unpack stage, which passes -ol-
# (create no symlinks) only from the unrar version that has the switch.

[the unrar version is not forwarded]
file internal/app/reload_translate.go
run TestUnpackConfigFromPP_ForwardsProbeUnrarVersion
--- anchor
			UnrarVersion:     probe.UnrarInfo.Version,
--- replace
			UnrarVersion:     0,
--- end
