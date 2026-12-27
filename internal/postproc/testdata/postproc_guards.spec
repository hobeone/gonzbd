# Small single-file mutation guards for internal/postproc/postproc.go (larger topic specs live alongside).
pkg ./internal/postproc/
run ^(TestPostProc_HelperMethods|TestShouldSkipForPP|TestPar2Cleanup_PP0Skipped_PPVerifyRuns)$

# --- du_failure_kind ---
# The history line of a DirectUnpack failure names its classification.

[a disk-full DirectUnpack failure is not named]
file internal/postproc/postproc.go
run ^TestPostProc_HelperMethods$
--- anchor
			if failure.Kind != unpack.FailUnknown {
--- replace
			if false {
--- end

# --- par2_cleanup_pp ---

[par2_cleanup omitted from shouldSkipForPP PPVerify gate]
file internal/postproc/postproc.go
run TestPar2Cleanup_PP0Skipped_PPVerifyRuns|TestShouldSkipForPP
--- anchor
	case "quickcheck", "repair", "par2_cleanup":
		return pp < types.PPVerify
--- replace
	case "quickcheck", "repair":
		return pp < types.PPVerify
--- end

[shouldSkipForPP gates par2_cleanup at PPUnpack instead of PPVerify]
file internal/postproc/postproc.go
run TestPar2Cleanup_PP0Skipped_PPVerifyRuns|TestShouldSkipForPP
--- anchor
	case "quickcheck", "repair", "par2_cleanup":
		return pp < types.PPVerify
	case "unpack":
		return pp < types.PPUnpack
--- replace
	case "quickcheck", "repair":
		return pp < types.PPVerify
	case "unpack", "par2_cleanup":
		return pp < types.PPUnpack
--- end
