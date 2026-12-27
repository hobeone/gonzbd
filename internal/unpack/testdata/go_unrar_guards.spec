# Small single-file mutation guards for internal/unpack/go_unrar.go (larger topic specs live alongside).
pkg ./internal/unpack/
run ^(TestGoUnRAR_MiddleVolumeNamedAsFirstFails|TestGoUnRAR_RAR4StoredMultiVolume)$

# --- not_first_volume ---

[not-first-volume classification neutered]
file internal/unpack/go_unrar.go
run TestGoUnRAR_MiddleVolumeNamedAsFirstFails
--- anchor
	case IsNotFirstVolume(err):
		return FailMissingVolume
--- replace
	case false:
		return FailMissingVolume
--- end

[not-first-volume output line neutered]
file internal/unpack/go_unrar.go
run TestGoUnRAR_MiddleVolumeNamedAsFirstFails
--- anchor
				if IsNotFirstVolume(err) {
					what = "not the first volume of its set"
--- replace
				if false {
					what = "not the first volume of its set"
--- end

# --- rar4 ---
# GoUnRAR hands a RAR 1.5-4.x archive to rarengine, which extracts its stored
# members, rather than refusing it by its signature.

[RAR 1.5-4.x refused by signature again]
file internal/unpack/go_unrar.go
run TestGoUnRAR_RAR4StoredMultiVolume
--- anchor
	// A RAR 1.5-4.x archive (ver 3) goes to rarengine too: it extracts stored
--- replace
	if ver == 3 {
		return Result{Reason: FailUnknown}, rarengine.ErrUnsupportedFormat
	}
	// A RAR 1.5-4.x archive (ver 3) goes to rarengine too: it extracts stored
--- end
