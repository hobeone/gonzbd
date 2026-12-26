// Package rarheader provides read-only RAR archive header inspection.
//
// It inspects RAR3 and RAR5 archives to extract file metadata
// (internal filenames, encryption status, multi-volume flags)
// without performing any decompression.
//
// Primary use case: deobfuscation of Usenet downloads where outer filenames
// are randomized but the RAR headers contain the original content names.
package rarheader

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"

	"github.com/hobeone/rarengine"

	"github.com/hobeone/gonzbd/internal/cmdutil"
)

var (
	// rar3Sig is the RAR3 magic signature (7 bytes).
	rar3Sig = []byte{0x52, 0x61, 0x72, 0x21, 0x1A, 0x07, 0x00}

	// rar5Sig is the RAR5 magic signature (8 bytes).
	rar5Sig = []byte{0x52, 0x61, 0x72, 0x21, 0x1A, 0x07, 0x01, 0x00}
)

// ErrNotRAR is returned when a file does not start with a valid RAR signature.
var ErrNotRAR = errors.New("rarheader: not a RAR archive")

const unrarInspectTimeout = 30 * time.Second

var buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
	return cmdutil.BuildCommand(ctx, cmdutil.CmdConfig{}, name, args...)
}

// Info holds metadata extracted from a RAR archive's headers.
type Info struct {
	// Version is the RAR format version: 3 for RAR3, 5 for RAR5.
	// Zero if detection failed before version could be determined.
	Version int

	// Filenames lists the internal filenames from the archive's file headers.
	// These are the original names of the compressed files, which are often
	// the unobfuscated content names.
	Filenames []string

	// Encrypted is true if any file header indicates encryption.
	Encrypted bool

	// HeaderEncrypted is true if the file headers themselves are encrypted
	// (password required even to list contents).
	HeaderEncrypted bool
}

// IsRAR checks whether the file at path starts with a RAR3 or RAR5 magic
// signature. It reads at most 8 bytes and is suitable for fast pre-filtering.
func IsRAR(p string) (bool, error) {
	ver, err := readMagic(p)
	if errors.Is(err, ErrNotRAR) {
		return false, nil
	}
	return ver > 0, err
}

// IsRARReader checks whether the reader starts with a RAR3 or RAR5 magic
// signature.
func IsRARReader(r io.Reader) (bool, error) {
	buf := make([]byte, 8)
	n, err := io.ReadFull(r, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return false, err
	}
	if n >= len(rar5Sig) && bytes.Equal(buf[:len(rar5Sig)], rar5Sig) {
		return true, nil
	}
	if n >= len(rar3Sig) && bytes.Equal(buf[:len(rar3Sig)], rar3Sig) {
		return true, nil
	}
	return false, nil
}

// Version returns the RAR format version (3 or 5) of the file at path,
// based on its magic signature. It reads at most 8 bytes and performs no
// header parsing, so it is suitable for fast pre-filtering before choosing
// an extraction strategy. Returns ErrNotRAR if the file does not start
// with a valid RAR signature.
func Version(p string) (int, error) {
	return readMagic(p)
}

// Inspect opens the file at path and reads its RAR headers without
// decompressing any content. It returns an Info struct describing the
// archive's contents and properties.
//
// Returns ErrNotRAR if the file is not a valid RAR archive.
// For encrypted-header archives, returns partial Info with HeaderEncrypted=true.
// If rarengine cannot list the archive, Inspect falls back to `unrar vt`,
// bounded by ctx and unrarInspectTimeout.
func Inspect(ctx context.Context, p string) (Info, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ver, err := readMagic(p)
	if err != nil {
		return Info{}, err
	}
	info, nativeErr := inspectNative(p, ver)
	if nativeErr == nil {
		return info, nil
	}
	// A RAR archive rarengine cannot list -- encrypted headers, a RAR 2.x
	// block, a corrupt block -- falls back to unrar vt. When that fails too,
	// both errors are returned: with no unrar installed, the engine's is the
	// one that says what is wrong with the archive.
	info, err = inspectViaUnrar(ctx, p, ver)
	if err != nil {
		return info, errors.Join(nativeErr, err)
	}
	return info, nil
}

// InspectNative opens the file at path and lists it with the pure Go
// rarengine library, which lists the members of RAR5 and RAR 1.5-4.x archives,
// compressed or encrypted members included. It fails on an archive whose
// headers are encrypted, and on a RAR 1.5-4.x archive carrying a RAR 2.x
// block or comment (rarengine.ErrUnsupportedFormat). Returns ErrNotRAR if the
// file is not a valid RAR archive.
func InspectNative(p string) (Info, error) {
	ver, err := readMagic(p)
	if err != nil {
		return Info{}, err
	}
	return inspectNative(p, ver)
}

// inspectNative is InspectNative for a file whose signature readMagic has
// already read as RAR version ver.
func inspectNative(p string, ver int) (info Info, err error) {
	info.Version = ver
	err = cmdutil.SafeEngineRun("rarheader: rarengine panic", func() error {
		//nolint:gosec // p is trusted input from internal caller
		f, openErr := os.Open(p)
		if openErr != nil {
			return openErr
		}
		defer func() { _ = f.Close() }() //nolint:errcheck // read-only file

		// A listing, not an extraction: p may be any volume of its set, and
		// what is asked is which members start in it.
		// A member refused by name comes with a non-nil header and its
		// refusal; its name is still one the volume declares.
		for fh, listErr := range rarengine.ListVolume(f) {
			if fh == nil {
				return listErr
			}
			if !fh.IsDir {
				info.Filenames = append(info.Filenames, sanitizeName(fh.Name))
			}
			if fh.Encrypted {
				info.Encrypted = true
			}
		}
		return nil
	})
	return info, err
}

// VerifyPassword opens the RAR5 archive at mainFilePath and checks whether
// password matches its embedded password check value, without extracting
// or decompressing any file content. It inspects, in order:
//
//   - If the archive's own headers are encrypted (HEAD_CRYPT), it verifies
//     against the archive-wide check value.
//   - Otherwise, if the first file entry is content-encrypted, it verifies
//     against that file's per-file check value.
//   - If neither is present -- the archive isn't encrypted at all, or an
//     older archive carries no check value -- hasCheckValue is false and
//     verified is false: there is nothing to definitively check, and
//     callers must fall back to a real extraction attempt.
//
// Only RAR5 is supported (verified=false, hasCheckValue=false, err=nil for
// RAR3/4 archives) -- RAR3's SHA1-based check is out of scope for now.
func VerifyPassword(mainFilePath, password string) (verified, hasCheckValue bool, err error) {
	ver, err := readMagic(mainFilePath)
	if err != nil {
		return false, false, err
	}
	if ver != 5 {
		return false, false, nil
	}

	//nolint:gosec // mainFilePath is trusted input from internal caller
	f, err := os.Open(mainFilePath)
	if err != nil {
		return false, false, err
	}
	defer func() { _ = f.Close() }() //nolint:errcheck // read-only file

	return rarengine.VerifyPassword(f, password)
}

// RecoverVolumeExtension opens the RAR5 archive at path and reads its main
// archive header to recover volume sequencing information, without
// decompressing any file content. It is used to reconstruct a canonical
// filename (e.g. "name.part003.rar") for a RAR volume whose on-disk name
// carries no numbering clue at all.
//
// volumeIndex is 0-indexed: the first volume in a set has no explicit
// volume-number flag in the RAR5 format and is normalized to 0 here; the
// second volume is 1, the third is 2, and so on. multiVolume is false for a
// single, non-split archive, in which case volumeIndex is always 0.
//
// Only RAR5 is supported -- RAR3 has no equivalent field in its main
// archive header (the volume number lives in the RAR3 end-of-archive block,
// which this package does not parse). Returns ErrNotRAR if path is not a
// valid RAR archive at all, and a non-nil error (not ErrNotRAR) for a
// recognized RAR3 archive, since volume recovery cannot be performed for it.
func RecoverVolumeExtension(p string) (volumeIndex int, multiVolume bool, err error) {
	ver, err := readMagic(p)
	if err != nil {
		return 0, false, err
	}
	if ver != 5 {
		return 0, false, fmt.Errorf("rarheader: RAR%d volume recovery not supported (RAR5 only)", ver)
	}

	//nolint:gosec // p is trusted input from internal caller
	f, err := os.Open(p)
	if err != nil {
		return 0, false, err
	}
	defer func() { _ = f.Close() }() //nolint:errcheck // read-only file

	return rarengine.VolumeNumber(f)
}

func inspectViaUnrar(ctx context.Context, p string, ver int) (Info, error) {
	var info Info
	info.Version = ver

	if ctx.Err() != nil {
		return info, ctx.Err()
	}

	runCtx, cancel := context.WithTimeout(ctx, unrarInspectTimeout)
	defer cancel()

	//nolint:gosec // p is trusted input from internal caller
	cmd, err := buildUnrarCommand(runCtx, "unrar", "vt", "-p-", p)
	if err != nil {
		return info, fmt.Errorf("rarheader: build unrar command: %w", err)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	output := stdout.String()
	stderrStr := stderr.String()

	if runErr != nil {
		if runCtx.Err() != nil {
			return info, fmt.Errorf("rarheader: unrar vt: %w", runCtx.Err())
		}
		if isPasswordError(runErr, output, stderrStr) {
			info.HeaderEncrypted = true
			info.Encrypted = true
			return info, nil
		}
		return info, fmt.Errorf("rarheader: unrar vt failed: %w (stderr: %q)", runErr, stderrStr)
	}

	info.Filenames, info.Encrypted = parseUnrarVtOutput(output)
	return info, nil
}

// isPasswordError checks if the unrar error, stdout, or stderr indicates
// a password-related error (incorrect password or missing password).
func isPasswordError(err error, stdout, stderr string) bool {
	if strings.Contains(stdout, "Incorrect password") || strings.Contains(stderr, "Incorrect password") ||
		strings.Contains(stdout, "password") || strings.Contains(stderr, "password") {
		return true
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok && exitErr.ExitCode() == 11 {
		return true
	}
	return false
}

// parseUnrarVtOutput parses the stdout of 'unrar vt' to extract filenames
// and encryption status, filtering out directory entries.
func parseUnrarVtOutput(output string) (filenames []string, encrypted bool) {
	lines := strings.Split(output, "\n")
	var currentName string
	var isDir bool

	flush := func() {
		if currentName != "" && !isDir {
			filenames = append(filenames, sanitizeName(currentName))
		}
		currentName = ""
		isDir = false
	}

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(line, "Name:"); ok {
			flush()
			currentName = strings.TrimSpace(after)
			if strings.HasSuffix(currentName, "/") || strings.HasSuffix(currentName, "\\") {
				isDir = true
			}
		} else if after, ok := strings.CutPrefix(line, "Type:"); ok {
			val := strings.TrimSpace(after)
			if strings.EqualFold(val, "Directory") || strings.EqualFold(val, "Dir") {
				isDir = true
			}
		} else if after, ok := strings.CutPrefix(line, "Attributes:"); ok {
			attrs := strings.TrimSpace(after)
			if strings.HasPrefix(attrs, "d") || strings.Contains(attrs, "D") {
				isDir = true
			}
		} else if after, ok := strings.CutPrefix(line, "Flags:"); ok {
			flags := strings.TrimSpace(after)
			if strings.Contains(flags, "encrypted") {
				encrypted = true
			}
		}
	}
	flush()
	return filenames, encrypted
}

// readMagic opens p, reads up to 8 bytes, and returns the RAR version
// (3 or 5) based on the magic signature. Returns ErrNotRAR if the file
// does not start with a valid RAR signature.
func readMagic(p string) (int, error) {
	f, err := os.Open(p) //nolint:gosec // p from trusted internal callers
	if err != nil {
		return 0, fmt.Errorf("rarheader: open %s: %w", p, err)
	}
	defer func() { _ = f.Close() }() //nolint:errcheck // read-only file

	buf := make([]byte, 8)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return 0, fmt.Errorf("rarheader: read %s: %w", p, err)
	}

	if n >= len(rar5Sig) && bytes.Equal(buf[:len(rar5Sig)], rar5Sig) {
		return 5, nil
	}
	if n >= len(rar3Sig) && bytes.Equal(buf[:len(rar3Sig)], rar3Sig) {
		return 3, nil
	}

	return 0, ErrNotRAR
}

// sanitizeName strips directory traversal components from an untrusted
// RAR header filename.
func sanitizeName(name string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = strings.ReplaceAll(name, "\x00", "_")
	name = path.Base(name)
	if name == "" || name == "." || name == ".." || name == "/" {
		return "unknown"
	}
	return name
}
