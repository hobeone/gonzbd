package rarheader

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestIsRAR_RAR3Signature(t *testing.T) {
	path := writeTemp(t, "test.rar", rar3Sig)
	ok, err := IsRAR(path)
	if err != nil {
		t.Fatalf("IsRAR(%s) error: %v", path, err)
	}
	if !ok {
		t.Error("IsRAR returned false for RAR3 signature")
	}
}

func TestIsRAR_RAR5Signature(t *testing.T) {
	path := writeTemp(t, "test.rar", rar5Sig)
	ok, err := IsRAR(path)
	if err != nil {
		t.Fatalf("IsRAR(%s) error: %v", path, err)
	}
	if !ok {
		t.Error("IsRAR returned false for RAR5 signature")
	}
}

func TestIsRAR_NotRAR(t *testing.T) {
	// MKV magic: 0x1A 0x45 0xDF 0xA3
	path := writeTemp(t, "video.mkv", []byte{0x1A, 0x45, 0xDF, 0xA3, 0x00, 0x00, 0x00, 0x00})
	ok, err := IsRAR(path)
	if err != nil {
		t.Fatalf("IsRAR(%s) error: %v", path, err)
	}
	if ok {
		t.Error("IsRAR returned true for MKV file")
	}
}

func TestIsRAR_TooShort(t *testing.T) {
	path := writeTemp(t, "tiny", []byte{0x52, 0x61})
	ok, err := IsRAR(path)
	if err != nil {
		t.Fatalf("IsRAR(%s) error: %v", path, err)
	}
	if ok {
		t.Error("IsRAR returned true for file shorter than signature")
	}
}

func TestIsRAR_EmptyFile(t *testing.T) {
	path := writeTemp(t, "empty", []byte{})
	ok, err := IsRAR(path)
	if err != nil {
		t.Fatalf("IsRAR(%s) error: %v", path, err)
	}
	if ok {
		t.Error("IsRAR returned true for empty file")
	}
}

func TestIsRAR_RAR3WithTrailingData(t *testing.T) {
	// RAR3 signature followed by arbitrary data — should still be detected.
	data := append([]byte{}, rar3Sig...)
	data = append(data, 0xFF, 0xFE, 0xFD, 0xFC, 0x00, 0x00, 0x00, 0x00)
	path := writeTemp(t, "test.bin", data)
	ok, err := IsRAR(path)
	if err != nil {
		t.Fatalf("IsRAR(%s) error: %v", path, err)
	}
	if !ok {
		t.Error("IsRAR returned false for RAR3 signature with trailing data")
	}
}

func TestIsRAR_FileNotFound(t *testing.T) {
	_, err := IsRAR("/nonexistent/path/to/file.rar")
	if err == nil {
		t.Error("IsRAR returned nil error for nonexistent file")
	}
}

func TestDetectVersion_RAR3(t *testing.T) {
	data := append([]byte{}, rar3Sig...)
	data = append(data, 0x00) // extra byte
	path := writeTemp(t, "v3.rar", data)
	ver, err := readMagic(path)
	if err != nil {
		t.Fatalf("readMagic error: %v", err)
	}
	if ver != 3 {
		t.Errorf("readMagic = %d, want 3", ver)
	}
}

func TestDetectVersion_RAR5(t *testing.T) {
	data := append([]byte{}, rar5Sig...)
	data = append(data, 0x00) // extra byte
	path := writeTemp(t, "v5.rar", data)
	ver, err := readMagic(path)
	if err != nil {
		t.Fatalf("readMagic error: %v", err)
	}
	if ver != 5 {
		t.Errorf("readMagic = %d, want 5", ver)
	}
}

func TestDetectVersion_NotRAR(t *testing.T) {
	path := writeTemp(t, "text.txt", []byte("hello world"))
	_, err := readMagic(path)
	if !errors.Is(err, ErrNotRAR) {
		t.Errorf("readMagic error = %v, want ErrNotRAR", err)
	}
}

func TestInspect_NotRAR(t *testing.T) {
	path := writeTemp(t, "notrar.bin", []byte("this is not a RAR file at all, just plain text"))
	_, err := Inspect(t.Context(), path)
	if !errors.Is(err, ErrNotRAR) {
		t.Errorf("Inspect error = %v, want ErrNotRAR", err)
	}
}

func TestSanitizeName(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"plain", "movie.mkv", "movie.mkv"},
		{"unix_traversal", "../../etc/passwd", "passwd"},
		{"windows_traversal", `..\..\etc\passwd`, "passwd"},
		{"deep_traversal", "../../../../../../../tmp/evil.sh", "evil.sh"},
		{"absolute_unix", "/etc/shadow", "shadow"},
		{"absolute_windows", `C:\Windows\System32\cmd.exe`, "cmd.exe"},
		{"mixed_separators", `foo/bar\baz/qux.txt`, "qux.txt"},
		{"null_bytes", "file\x00name.txt", "file_name.txt"},
		{"empty", "", "unknown"},
		{"dot", ".", "unknown"},
		{"slash", "/", "unknown"},
		{"just_slashes", "///", "unknown"},
		{"backslash_only", `\`, "unknown"},
		{"current_dir_prefix", "./file.txt", "file.txt"},
		{"dotdot", "..", "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := sanitizeName(tc.in)
			if got != tc.want {
				t.Errorf("sanitizeName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// writeTemp creates a temporary file with the given content and returns its path.
// The file is cleaned up when the test finishes.
func writeTemp(t *testing.T, name string, data []byte) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0644); err != nil {
		t.Fatalf("writeTemp: %v", err)
	}
	return path
}

func TestIsPasswordError(t *testing.T) {
	// Subprocess helper to get an exit status 11 error.
	cmd := exec.Command(os.Args[0], "-test.run=TestHelperProcess")
	cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
	exit11Err := cmd.Run()
	if exit11Err == nil {
		t.Fatal("expected helper process to fail with exit status 11")
	}

	cases := []struct {
		name      string
		err       error
		stdout    string
		stderr    string
		wantRetry bool
	}{
		{"no error", nil, "", "", false},
		{"incorrect password stdout", nil, "Incorrect password", "", true},
		{"incorrect password stderr", nil, "", "Incorrect password", true},
		{"password stdout", nil, "password required", "", true},
		{"password stderr", nil, "", "password required", true},
		{"exit code 11", exit11Err, "", "", true},
		{"generic error", errors.New("unrar failed"), "", "", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := isPasswordError(tc.err, tc.stdout, tc.stderr)
			if got != tc.wantRetry {
				t.Errorf("isPasswordError(%v, %q, %q) = %v, want %v", tc.err, tc.stdout, tc.stderr, got, tc.wantRetry)
			}
		})
	}
}

func TestParseUnrarVtOutput(t *testing.T) {
	output := `
Name: file1.txt
Type: File
Flags: encrypted
Name: path/to/dir1
Type: Directory
Attributes: drwxr-xr-x
Name: file2.txt
Type: File
Name: path/to/empty
Type: Directory
Name: path/to/file3.txt
Type: File
Flags: encrypted, solid
`
	filenames, encrypted := parseUnrarVtOutput(output)
	if !encrypted {
		t.Error("parseUnrarVtOutput did not detect encrypted flag")
	}
	want := []string{"file1.txt", "file2.txt", "file3.txt"}
	if !slices.Equal(filenames, want) {
		t.Fatalf("parseUnrarVtOutput() = %v, want %v", filenames, want)
	}
}

// Helper process for TestIsPasswordError to produce exit status 11.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	os.Exit(11)
}

func TestIsRAR_FileNotFound_CheckBool(t *testing.T) {
	ok, err := IsRAR("/nonexistent/path/to/file.rar")
	if err == nil {
		t.Error("IsRAR returned nil error for nonexistent file")
	}
	if ok {
		t.Error("IsRAR returned true for nonexistent file")
	}
}

func TestInspectNative_FileNotFound(t *testing.T) {
	_, err := InspectNative("/nonexistent/path/to/file.rar")
	if err == nil {
		t.Error("InspectNative returned nil error for nonexistent file")
	}
}

func TestInspectNative_Corrupted(t *testing.T) {
	data := append([]byte{}, rar5Sig...)
	data = append(data, bytes.Repeat([]byte{0xFF}, 1000)...)
	path := writeTemp(t, "corrupt.rar", data)
	_, err := InspectNative(path)
	if err == nil {
		t.Error("expected error for corrupted RAR5 file in InspectNative")
	}
}

func TestInspect_CorruptedRAR5_Fallback(t *testing.T) {
	data := append([]byte{}, rar5Sig...)
	data = append(data, bytes.Repeat([]byte{0xFF}, 1000)...)
	path := writeTemp(t, "corrupt.rar", data)
	_, err := Inspect(t.Context(), path)
	if err == nil {
		t.Error("expected error for corrupted RAR5 file in Inspect")
	}
}

func TestInspect_ValidRAR_Fixtures(t *testing.T) {
	// Test on sample.rar
	path5 := filepath.Join("..", "..", "test", "fixtures", "rar", "sample.rar")
	if _, err := os.Stat(path5); err == nil {
		info, err := Inspect(t.Context(), path5)
		if err != nil {
			t.Fatalf("Inspect(%s) error: %v", path5, err)
		}
		if info.Version != 5 && info.Version != 3 {
			t.Errorf("unexpected version: %d", info.Version)
		}
		if len(info.Filenames) == 0 {
			t.Errorf("expected filenames in sample.rar, got none")
		}
	}

	// Test on multi-volume segment
	pathPart := filepath.Join("..", "..", "test", "fixtures", "rar", "multivolume", "du_test.part1.rar")
	if _, err := os.Stat(pathPart); err == nil {
		// Test Inspect (fallback or pure Go)
		info, err := Inspect(t.Context(), pathPart)
		if err != nil {
			t.Fatalf("Inspect(%s) error: %v", pathPart, err)
		}
		if info.Version != 5 {
			t.Errorf("expected version 5, got %d", info.Version)
		}
		if len(info.Filenames) == 0 {
			t.Errorf("expected filenames in du_test.part1.rar, got none")
		}

		// Directly test InspectNative to bypass Inspect fallback and kill mutants
		infoRar5, err := InspectNative(pathPart)
		if err != nil {
			t.Fatalf("InspectNative(%s) error: %v", pathPart, err)
		}
		if len(infoRar5.Filenames) == 0 {
			t.Errorf("expected filenames in InspectNative(du_test.part1.rar), got none")
		}
	}
}

// TestInspect_RAR4_ListsWithoutUnrar proves Inspect() reads a RAR 1.5-4.x
// archive's names through rarengine, compressed members included, and starts
// no unrar process.
func TestInspect_RAR4_ListsWithoutUnrar(t *testing.T) {
	oldBuild := buildUnrarCommand
	defer func() { buildUnrarCommand = oldBuild }()
	forked := false
	buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		forked = true
		return oldBuild(ctx, name, args...)
	}

	rar3Path := filepath.Join("testdata", "rar3-comment-plain.rar")
	info, err := Inspect(t.Context(), rar3Path)
	if err != nil {
		t.Fatalf("Inspect(%s) error: %v", rar3Path, err)
	}
	if forked {
		t.Error("Inspect started unrar for a RAR 1.5-4.x archive rarengine can list")
	}
	if info.Version != 3 {
		t.Errorf("Version = %d, want 3", info.Version)
	}
	if want := []string{"file1.txt", "file2.txt"}; !slices.Equal(info.Filenames, want) {
		t.Errorf("Filenames = %q, want %q", info.Filenames, want)
	}
}

// TestInspect_RAR4_EngineFailureRoutesToUnrar proves a RAR 1.5-4.x archive
// rarengine cannot list -- an encrypted-header one, or here a corrupt one --
// still goes to inspectViaUnrar, without calling the real unrar binary.
func TestInspect_RAR4_EngineFailureRoutesToUnrar(t *testing.T) {
	oldBuild := buildUnrarCommand
	defer func() { buildUnrarCommand = oldBuild }()

	var capturedName string
	var capturedArgs []string
	buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		capturedName = name
		capturedArgs = args
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess_UnrarSuccess")
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
		return cmd, nil
	}

	data := append([]byte{}, rar3Sig...)
	data = append(data, bytes.Repeat([]byte{0xFF}, 64)...)
	rar3Path := writeTemp(t, "corrupt3.rar", data)
	info, err := Inspect(t.Context(), rar3Path)
	if err != nil {
		t.Fatalf("Inspect(%s) error: %v", rar3Path, err)
	}
	if info.Version != 3 {
		t.Errorf("Version = %d, want 3", info.Version)
	}
	if capturedName != "unrar" {
		t.Errorf("command = %q, want unrar", capturedName)
	}
	wantArgs := []string{"vt", "-p-", rar3Path}
	if !slices.Equal(capturedArgs, wantArgs) {
		t.Errorf("args = %v, want %v", capturedArgs, wantArgs)
	}
	if len(info.Filenames) != 1 || info.Filenames[0] != "movie.mkv" {
		t.Errorf("unexpected filenames: %v", info.Filenames)
	}
}

func TestInspectViaUnrar_Success(t *testing.T) {
	oldBuild := buildUnrarCommand
	defer func() { buildUnrarCommand = oldBuild }()

	buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess_UnrarSuccess")
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
		return cmd, nil
	}

	info, err := inspectViaUnrar(t.Context(), "dummy.rar", 3)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !info.Encrypted {
		t.Error("expected encrypted=true")
	}
	if len(info.Filenames) != 1 || info.Filenames[0] != "movie.mkv" {
		t.Errorf("unexpected filenames: %v", info.Filenames)
	}
}

// TestInspectNativeHelper covers inspectNative's contract with Inspect: it
// lists with the version it is given, skips directory members, reports a
// member's encryption, and keeps that version on an engine error.
func TestInspectNativeHelper(t *testing.T) {
	t.Run("lists files, not directories", func(t *testing.T) {
		info, err := inspectNative(filepath.Join("testdata", "rar3-subdirs.rar"), 3)
		if err != nil {
			t.Fatalf("inspectNative: %v", err)
		}
		if info.Version != 3 || info.Encrypted {
			t.Errorf("Version = %d, Encrypted = %v; want 3, false", info.Version, info.Encrypted)
		}
		want := []string{"file2.txt", "long fn.txt", "file.txt", "file1.txt"}
		if !slices.Equal(info.Filenames, want) {
			t.Errorf("Filenames = %q, want %q", info.Filenames, want)
		}
	})
	t.Run("encrypted member", func(t *testing.T) {
		info, err := inspectNative(filepath.Join("..", "unpack", "testdata", "rar4_encrypted.rar"), 3)
		if err != nil {
			t.Fatalf("inspectNative: %v", err)
		}
		if !info.Encrypted || !slices.Equal(info.Filenames, []string{"hello.txt"}) {
			t.Errorf("info = %+v, want hello.txt, Encrypted", info)
		}
	})
	t.Run("engine error keeps the version", func(t *testing.T) {
		data := append([]byte{}, rar3Sig...)
		data = append(data, bytes.Repeat([]byte{0xFF}, 64)...)
		info, err := inspectNative(writeTemp(t, "corrupt3.rar", data), 3)
		if err == nil {
			t.Fatal("inspectNative: want an error for a corrupt archive")
		}
		if info.Version != 3 {
			t.Errorf("Version = %d, want 3", info.Version)
		}
	})
}

// TestInspect_BothRoutesFail_KeepsTheEngineError proves that when the unrar
// fallback fails too, Inspect returns the engine's error with unrar's, so a host
// without unrar still learns what is wrong with the archive.
func TestInspect_BothRoutesFail_KeepsTheEngineError(t *testing.T) {
	oldBuild := buildUnrarCommand
	defer func() { buildUnrarCommand = oldBuild }()
	buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess_UnrarFailure")
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
		return cmd, nil
	}

	data := append([]byte{}, rar3Sig...)
	data = append(data, bytes.Repeat([]byte{0xFF}, 64)...)
	_, err := Inspect(t.Context(), writeTemp(t, "corrupt3.rar", data))
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("err = %v, want the engine's io.ErrUnexpectedEOF in it", err)
	}
	if err == nil || !strings.Contains(err.Error(), "unrar vt failed") {
		t.Errorf("err = %v, want unrar's failure in it", err)
	}
}

func TestInspectViaUnrar_Failure(t *testing.T) {
	oldBuild := buildUnrarCommand
	defer func() { buildUnrarCommand = oldBuild }()

	buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess_UnrarFailure")
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
		return cmd, nil
	}

	_, err := inspectViaUnrar(t.Context(), "dummy.rar", 3)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "unrar vt failed") {
		t.Errorf("expected unrar vt failed error, got: %v", err)
	}
}

func TestInspectViaUnrar_PasswordError(t *testing.T) {
	oldBuild := buildUnrarCommand
	defer func() { buildUnrarCommand = oldBuild }()

	buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess_UnrarPasswordError")
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
		return cmd, nil
	}

	info, err := inspectViaUnrar(t.Context(), "dummy.rar", 3)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !info.Encrypted {
		t.Error("expected encrypted=true")
	}
	if !info.HeaderEncrypted {
		t.Error("expected headerEncrypted=true")
	}
}

func TestInspect_NilContextNormalized(t *testing.T) {
	oldBuild := buildUnrarCommand
	defer func() { buildUnrarCommand = oldBuild }()
	buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess_UnrarSuccess")
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
		return cmd, nil
	}

	data := append([]byte{}, rar3Sig...)
	data = append(data, bytes.Repeat([]byte{0xFF}, 64)...)
	//nolint:staticcheck // intentionally testing nil context normalization
	info, err := Inspect(nil, writeTemp(t, "corrupt3.rar", data))
	if err != nil {
		t.Fatalf("Inspect(nil, ...) error: %v", err)
	}
	if len(info.Filenames) != 1 || info.Filenames[0] != "movie.mkv" {
		t.Errorf("Filenames = %v, want [movie.mkv]", info.Filenames)
	}
}

func TestInspectViaUnrar_PreCanceledContextDoesNotLaunchSubprocess(t *testing.T) {
	oldBuild := buildUnrarCommand
	defer func() { buildUnrarCommand = oldBuild }()

	called := false
	buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		called = true
		return oldBuild(ctx, name, args...)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	data := append([]byte{}, rar3Sig...)
	data = append(data, bytes.Repeat([]byte{0xFF}, 64)...)
	info, err := Inspect(ctx, writeTemp(t, "corrupt3.rar", data))
	if called {
		t.Fatal("buildUnrarCommand was called with a pre-canceled context")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if info.Version != 3 {
		t.Errorf("Version = %d, want 3", info.Version)
	}
}

func TestInspectViaUnrar_AppliesTimeout(t *testing.T) {
	oldBuild := buildUnrarCommand
	defer func() { buildUnrarCommand = oldBuild }()

	var hasDeadline bool
	var remaining time.Duration
	buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		var dl time.Time
		dl, hasDeadline = ctx.Deadline()
		remaining = time.Until(dl)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestHelperProcess_UnrarSuccess")
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
		return cmd, nil
	}

	if _, err := inspectViaUnrar(context.Background(), "dummy.rar", 5); err != nil {
		t.Fatalf("inspectViaUnrar error: %v", err)
	}
	if !hasDeadline {
		t.Fatal("buildUnrarCommand received a context without a deadline")
	}
	if remaining <= 0 || remaining > unrarInspectTimeout {
		t.Errorf("remaining deadline = %v, want in (0, %v]", remaining, unrarInspectTimeout)
	}
}

func TestInspectViaUnrar_BuildCommandError(t *testing.T) {
	oldBuild := buildUnrarCommand
	defer func() { buildUnrarCommand = oldBuild }()

	boom := errors.New("boom")
	buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		return nil, boom
	}

	_, err := inspectViaUnrar(t.Context(), "dummy.rar", 3)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want errors.Is(boom)", err)
	}
}

func TestInspectViaUnrar_CancelsHangingProcessGroup(t *testing.T) {
	oldBuild := buildUnrarCommand
	defer func() { buildUnrarCommand = oldBuild }()

	readyR, readyW, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe ready: %v", err)
	}
	defer readyR.Close() //nolint:errcheck
	holdR, holdW, err := os.Pipe()
	if err != nil {
		_ = readyW.Close()
		t.Fatalf("os.Pipe hold: %v", err)
	}
	defer holdR.Close() //nolint:errcheck

	var closePipesOnce sync.Once
	closePipes := func() {
		closePipesOnce.Do(func() {
			_ = readyW.Close()
			_ = holdW.Close()
		})
	}

	buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		cmd, berr := oldBuild(ctx, os.Args[0], "-test.run=TestHelperProcess_UnrarHang")
		if berr != nil {
			return nil, berr
		}
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1")
		cmd.ExtraFiles = []*os.File{readyW, holdW}
		return cmd, nil
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	data := append([]byte{}, rar3Sig...)
	data = append(data, bytes.Repeat([]byte{0xFF}, 64)...)
	rarPath := writeTemp(t, "corrupt3.rar", data)

	type result struct {
		err error
	}
	doneCh := make(chan result, 1)
	finished := make(chan struct{})
	var grandchildPID atomic.Int64

	t.Cleanup(func() {
		cancel()
		if pid := grandchildPID.Load(); pid > 0 {
			_ = syscall.Kill(int(pid), syscall.SIGKILL)
		}
		<-finished
		closePipes()
	})

	go func() {
		defer close(finished)
		_, ierr := Inspect(ctx, rarPath)
		doneCh <- result{err: ierr}
	}()

	line, rerr := bufio.NewReader(readyR).ReadString('\n')
	if rerr != nil {
		t.Fatalf("ReadString ready: %v", rerr)
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(line))
	if perr != nil || pid <= 0 {
		t.Fatalf("invalid grandchild PID %q: %v", line, perr)
	}
	grandchildPID.Store(int64(pid))

	cancel()

	select {
	case res := <-doneCh:
		if !errors.Is(res.err, context.Canceled) {
			t.Fatalf("Inspect err = %v, want context.Canceled", res.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Inspect did not return promptly after context cancellation")
	}

	<-finished
	closePipes()

	eofCh := make(chan error, 1)
	go func() {
		_, err := io.ReadAll(holdR)
		eofCh <- err
	}()
	select {
	case <-eofCh:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("grandchild process %d still holding pipe open after context cancellation", pid)
	}
}

func TestInspectViaUnrar_TimeoutReturnsDeadlineExceededEvenWithPasswordOutput(t *testing.T) {
	oldBuild := buildUnrarCommand
	oldTimeout := unrarInspectTimeout
	unrarInspectTimeout = 200 * time.Millisecond
	defer func() {
		buildUnrarCommand = oldBuild
		unrarInspectTimeout = oldTimeout
	}()

	readyR, readyW, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe ready: %v", err)
	}
	defer readyR.Close() //nolint:errcheck
	holdR, holdW, err := os.Pipe()
	if err != nil {
		_ = readyW.Close()
		t.Fatalf("os.Pipe hold: %v", err)
	}
	defer holdR.Close() //nolint:errcheck

	var closePipesOnce sync.Once
	closePipes := func() {
		closePipesOnce.Do(func() {
			_ = readyW.Close()
			_ = holdW.Close()
		})
	}

	buildUnrarCommand = func(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
		cmd, berr := oldBuild(ctx, os.Args[0], "-test.run=TestHelperProcess_UnrarHang")
		if berr != nil {
			return nil, berr
		}
		cmd.Env = append(os.Environ(), "GO_WANT_HELPER_PROCESS=1", "GO_UNRAR_PRINT_PASSWORD=1")
		cmd.ExtraFiles = []*os.File{readyW, holdW}
		return cmd, nil
	}

	var grandchildPID atomic.Int64
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	type result struct {
		info Info
		err  error
	}
	doneCh := make(chan result, 1)
	finished := make(chan struct{})

	t.Cleanup(func() {
		cancel()
		if pid := grandchildPID.Load(); pid > 0 {
			_ = syscall.Kill(int(pid), syscall.SIGKILL)
		}
		<-finished
		closePipes()
	})

	go func() {
		defer close(finished)
		info, ierr := inspectViaUnrar(ctx, "dummy.rar", 3)
		doneCh <- result{info: info, err: ierr}
	}()

	// Bound the readiness read so a child dying before writing cannot hang the package.
	_ = readyR.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, rerr := bufio.NewReader(readyR).ReadString('\n')
	if rerr != nil {
		t.Fatalf("ReadString ready: %v", rerr)
	}
	pid, perr := strconv.Atoi(strings.TrimSpace(line))
	if perr != nil || pid <= 0 {
		t.Fatalf("invalid grandchild PID %q: %v", line, perr)
	}
	grandchildPID.Store(int64(pid))

	// Keep parent ctx live so only unrarInspectTimeout fires.
	select {
	case res := <-doneCh:
		if !errors.Is(res.err, context.DeadlineExceeded) {
			t.Fatalf("inspectViaUnrar err = %v, want context.DeadlineExceeded", res.err)
		}
		if res.info.HeaderEncrypted {
			t.Fatal("HeaderEncrypted = true on timed-out process; want false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("inspectViaUnrar did not return after internal timeout")
	}

	<-finished
	closePipes()
	_, _ = io.ReadAll(holdR)
}

func TestHelperProcess_UnrarHang(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	if os.Getenv("GO_UNRAR_PRINT_PASSWORD") == "1" {
		_, _ = os.Stdout.WriteString("Incorrect password\n")
	}
	holdW := os.NewFile(4, "holdW")
	cmd := exec.Command("sleep", "30")
	cmd.ExtraFiles = []*os.File{holdW}
	if err := cmd.Start(); err != nil {
		os.Exit(2)
	}
	readyW := os.NewFile(3, "readyW")
	_, _ = readyW.WriteString(strconv.Itoa(cmd.Process.Pid) + "\n")
	_ = readyW.Close()
	_ = holdW.Close()
	_ = cmd.Wait()
	os.Exit(1)
}

func TestHelperProcess_UnrarPasswordError(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	os.Stdout.WriteString("Access denied: incorrect password?\n")
	os.Exit(11)
}

func TestHelperProcess_UnrarSuccess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	// Output valid unrar vt output
	os.Stdout.WriteString("Name: movie.mkv\nFlags: encrypted\n")
	os.Exit(0)
}

func TestHelperProcess_UnrarFailure(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		return
	}
	os.Stderr.WriteString("some unrar error")
	os.Exit(1)
}

func TestIsRARReader(t *testing.T) {
	t.Parallel()

	t.Run("RAR5 reader", func(t *testing.T) {
		r := bytes.NewReader(rar5Sig)
		ok, err := IsRARReader(r)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !ok {
			t.Error("expected true for RAR5 signature")
		}
	})

	t.Run("RAR3 reader", func(t *testing.T) {
		r := bytes.NewReader(rar3Sig)
		ok, err := IsRARReader(r)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !ok {
			t.Error("expected true for RAR3 signature")
		}
	})

	t.Run("non-RAR reader", func(t *testing.T) {
		r := bytes.NewReader([]byte("not a rar file"))
		ok, err := IsRARReader(r)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ok {
			t.Error("expected false for non-RAR signature")
		}
	})
}

func TestVerifyPassword_ContentEncrypted(t *testing.T) {
	path := filepath.Join("..", "unpack", "testdata", "password_rar5.rar")
	if _, err := os.Stat(path); err != nil {
		t.Skipf("fixture not present: %v", err)
	}

	t.Run("correct password", func(t *testing.T) {
		verified, hasCheckValue, err := VerifyPassword(path, "testpass")
		if err != nil {
			t.Fatalf("VerifyPassword() unexpected error: %v", err)
		}
		if !hasCheckValue {
			t.Fatalf("VerifyPassword() hasCheckValue = false, want true")
		}
		if !verified {
			t.Errorf("VerifyPassword() verified = false, want true for correct password")
		}
	})

	t.Run("wrong password", func(t *testing.T) {
		verified, hasCheckValue, err := VerifyPassword(path, "definitely-wrong")
		if err != nil {
			t.Fatalf("VerifyPassword() unexpected error: %v", err)
		}
		if !hasCheckValue {
			t.Fatalf("VerifyPassword() hasCheckValue = false, want true")
		}
		if verified {
			t.Errorf("VerifyPassword() verified = true, want false for wrong password")
		}
	})
}

func TestVerifyPassword_HeaderEncrypted(t *testing.T) {
	path := filepath.Join("..", "unpack", "testdata", "encrypted_header.rar")
	if _, err := os.Stat(path); err != nil {
		t.Skipf("fixture not present: %v", err)
	}

	t.Run("correct password", func(t *testing.T) {
		verified, hasCheckValue, err := VerifyPassword(path, "testpass")
		if err != nil {
			t.Fatalf("VerifyPassword() unexpected error: %v", err)
		}
		if !hasCheckValue {
			t.Fatalf("VerifyPassword() hasCheckValue = false, want true")
		}
		if !verified {
			t.Errorf("VerifyPassword() verified = false, want true for correct password")
		}
	})

	t.Run("wrong password", func(t *testing.T) {
		verified, hasCheckValue, err := VerifyPassword(path, "definitely-wrong")
		if err != nil {
			t.Fatalf("VerifyPassword() unexpected error: %v", err)
		}
		if !hasCheckValue {
			t.Fatalf("VerifyPassword() hasCheckValue = false, want true")
		}
		if verified {
			t.Errorf("VerifyPassword() verified = true, want false for wrong password")
		}
	})
}

func TestVerifyPassword_NotEncrypted(t *testing.T) {
	path := filepath.Join("..", "unpack", "testdata", "single_rar5.rar")
	if _, err := os.Stat(path); err != nil {
		t.Skipf("fixture not present: %v", err)
	}

	verified, hasCheckValue, err := VerifyPassword(path, "anything")
	if err != nil {
		t.Fatalf("VerifyPassword() unexpected error: %v", err)
	}
	if hasCheckValue {
		t.Fatalf("VerifyPassword() hasCheckValue = true, want false for an unencrypted archive")
	}
	if verified {
		t.Fatalf("VerifyPassword() verified = true, want false for an unencrypted archive")
	}
}

func TestVerifyPassword_NotRAR5(t *testing.T) {
	path := writeTemp(t, "test.rar", rar3Sig)
	_, _, err := VerifyPassword(path, "anything")
	if err != nil {
		t.Fatalf("VerifyPassword() unexpected error for non-RAR5 archive: %v", err)
	}
}

func TestVerifyPassword_FileNotFound(t *testing.T) {
	_, _, err := VerifyPassword("/nonexistent/path/to/file.rar", "anything")
	if err == nil {
		t.Error("VerifyPassword() returned nil error for nonexistent file")
	}
}

func TestRecoverVolumeExtension_MultiVolumeRAR5(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		file          string
		wantVolumeIdx int
		wantMultiVol  bool
	}{
		{"first volume, no explicit flag", "../unpack/testdata/multi_new.part01.rar", 0, true},
		{"second volume", "../unpack/testdata/multi_new.part02.rar", 1, true},
		{"tenth volume", "../unpack/testdata/multi_new.part10.rar", 9, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			idx, multiVol, err := RecoverVolumeExtension(tt.file)
			if err != nil {
				t.Fatalf("RecoverVolumeExtension(%s): %v", tt.file, err)
			}
			if idx != tt.wantVolumeIdx {
				t.Errorf("volumeIndex = %d; want %d", idx, tt.wantVolumeIdx)
			}
			if multiVol != tt.wantMultiVol {
				t.Errorf("multiVolume = %v; want %v", multiVol, tt.wantMultiVol)
			}
		})
	}
}

func TestRecoverVolumeExtension_NotRAR(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	p := dir + "/not-a-rar.txt"
	if err := os.WriteFile(p, []byte("plain text, not a RAR archive"), 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	_, _, err := RecoverVolumeExtension(p)
	if !errors.Is(err, ErrNotRAR) {
		t.Errorf("err = %v; want ErrNotRAR", err)
	}
}

func TestRecoverVolumeExtension_RAR3ReturnsError(t *testing.T) {
	t.Parallel()

	// encrypted_header.rar in testdata is RAR5; use a RAR3 fixture if one
	// exists in internal/unpack/testdata, otherwise construct a minimal
	// RAR3-signature-only file (RAR3 support is explicitly out of scope --
	// this test only needs to prove the function doesn't panic or silently
	// return a wrong answer for RAR3 input, not exercise real RAR3 parsing).
	dir := t.TempDir()
	p := dir + "/rar3.rar"
	if err := os.WriteFile(p, rar3Sig, 0o644); err != nil {
		t.Fatalf("write: %v", err)
	}

	_, _, err := RecoverVolumeExtension(p)
	if err == nil {
		t.Error("RecoverVolumeExtension on RAR3 signature: expected an error (RAR3 unsupported), got nil")
	}
}
