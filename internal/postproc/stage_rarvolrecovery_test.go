package postproc

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/hobeone/gonzbd/internal/job"
	"github.com/hobeone/gonzbd/internal/unpack"
)

func copyRARFixture(t *testing.T, srcName, dstPath string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "unpack", "testdata", srcName))
	if err != nil {
		t.Fatalf("read fixture %s: %v", srcName, err)
	}
	if err := os.WriteFile(dstPath, data, 0o644); err != nil {
		t.Fatalf("write %s: %v", dstPath, err)
	}
}

// TestRarVolumeRecoveryStage_RecoversFullyObfuscatedSet proves the stage
// renames a RAR5 volume set with zero filename clues (no PAR2 set present)
// into canonical part-numbered names, so the immediately-following
// UnpackStage's own unpack.Scan() can find and extract it.
func TestRarVolumeRecoveryStage_RecoversFullyObfuscatedSet(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	obfuscated := map[string]string{
		"multi_new.part01.rar": "aaaaaaaaaaaa.dat",
		"multi_new.part02.rar": "bbbbbbbbbbbb.dat",
		"multi_new.part03.rar": "cccccccccccc.dat",
	}
	for canonical, name := range obfuscated {
		copyRARFixture(t, canonical, filepath.Join(dir, name))
	}

	before, err := unpack.Scan(dir)
	if err != nil {
		t.Fatalf("unpack.Scan (before): %v", err)
	}
	if len(before) != 0 {
		t.Fatalf("unpack.Scan found %d archive(s) before recovery; want 0", len(before))
	}

	stage := NewRarVolumeRecoveryStage()
	stage.SetEnabled(true)
	stage.Log = slog.New(slog.DiscardHandler)

	job := &Job{DownloadDir: dir, Job: newQueueJob(t, "test", 0)}
	if err := stage.Run(context.Background(), job); err != nil {
		t.Fatalf("RarVolumeRecoveryStage.Run: %v", err)
	}

	after, err := unpack.Scan(dir)
	if err != nil {
		t.Fatalf("unpack.Scan (after): %v", err)
	}
	if len(after) != 1 {
		t.Fatalf("unpack.Scan found %d archive(s) after recovery; want exactly 1", len(after))
	}
	if got := len(after[0].Parts); got != 3 {
		t.Errorf("recovered archive has %d part(s); want 3", got)
	}
}

// TestRarVolumeRecoveryStage_NoOpWhenScanFindsArchives proves the stage does
// nothing when every top-level RAR set detected by Scan already has its first
// volume -- the overwhelmingly common case, and the fast path this stage must
// not slow down.
func TestRarVolumeRecoveryStage_NoOpWhenScanFindsArchives(t *testing.T) {
	t.Parallel()

	t.Run("complete partNN.rar set", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyRARFixture(t, "multi_new.part01.rar", filepath.Join(dir, "multi_new.part01.rar"))
		copyRARFixture(t, "multi_new.part02.rar", filepath.Join(dir, "multi_new.part02.rar"))

		stage := NewRarVolumeRecoveryStage()
		stage.SetEnabled(true)
		stage.Log = slog.New(slog.DiscardHandler)

		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "test", 0)}
		if err := stage.Run(context.Background(), job); err != nil {
			t.Fatalf("RarVolumeRecoveryStage.Run: %v", err)
		}

		for _, name := range []string{"multi_new.part01.rar", "multi_new.part02.rar"} {
			if _, statErr := os.Stat(filepath.Join(dir, name)); statErr != nil {
				t.Errorf("%s was renamed away even though Scan already found complete set: %v", name, statErr)
			}
		}
	})

	t.Run("legacy .rar and .r00 set", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyRARFixture(t, "rar4_store_multi.rar", filepath.Join(dir, "legacy.rar"))
		copyRARFixture(t, "rar4_store_multi.r00", filepath.Join(dir, "legacy.r00"))

		stage := NewRarVolumeRecoveryStage()
		stage.SetEnabled(true)
		stage.Log = slog.New(slog.DiscardHandler)

		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "test", 0)}
		if err := stage.Run(context.Background(), job); err != nil {
			t.Fatalf("RarVolumeRecoveryStage.Run: %v", err)
		}

		for _, name := range []string{"legacy.rar", "legacy.r00"} {
			if _, statErr := os.Stat(filepath.Join(dir, name)); statErr != nil {
				t.Errorf("%s was renamed away even though legacy .rar exists: %v", name, statErr)
			}
		}
	})

	t.Run("mixed zero-padding part1.rar and part02.rar", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyRARFixture(t, "multi_new.part01.rar", filepath.Join(dir, "mixed.part1.rar"))
		copyRARFixture(t, "multi_new.part02.rar", filepath.Join(dir, "mixed.part02.rar"))

		stage := NewRarVolumeRecoveryStage()
		stage.SetEnabled(true)
		stage.Log = slog.New(slog.DiscardHandler)

		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "test", 0)}
		if err := stage.Run(context.Background(), job); err != nil {
			t.Fatalf("RarVolumeRecoveryStage.Run: %v", err)
		}

		for _, name := range []string{"mixed.part1.rar", "mixed.part02.rar"} {
			if _, statErr := os.Stat(filepath.Join(dir, name)); statErr != nil {
				t.Errorf("%s was renamed away even though mixed-padding part1.rar exists: %v", name, statErr)
			}
		}
	})
}

// TestRarVolumeRecoveryStage_RecoversUniqueStemPartRar proves that obfuscated
// RAR5 volumes whose stems differ per volume (e.g. c91d.part01.rar,
// b7e2.part02.rar, a8f3.part03.rar) are recovered into one unified canonical
// set even though unpack.Scan classifies each volume as its own single-part
// RarArchive.
func TestRarVolumeRecoveryStage_RecoversUniqueStemPartRar(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	copyRARFixture(t, "multi_new.part01.rar", filepath.Join(dir, "c91d.part01.rar"))
	copyRARFixture(t, "multi_new.part02.rar", filepath.Join(dir, "b7e2.part02.rar"))
	copyRARFixture(t, "multi_new.part03.rar", filepath.Join(dir, "a8f3.part03.rar"))

	before, err := unpack.Scan(dir)
	if err != nil {
		t.Fatalf("unpack.Scan (before): %v", err)
	}
	if len(before) != 3 {
		t.Fatalf("unpack.Scan found %d archive(s) before recovery; want 3", len(before))
	}

	stage := NewRarVolumeRecoveryStage()
	stage.SetEnabled(true)
	stage.Log = slog.New(slog.DiscardHandler)

	job := &Job{DownloadDir: dir, Job: newQueueJob(t, "release", 0)}
	if err := stage.Run(context.Background(), job); err != nil {
		t.Fatalf("RarVolumeRecoveryStage.Run: %v", err)
	}

	after, err := unpack.Scan(dir)
	if err != nil {
		t.Fatalf("unpack.Scan (after): %v", err)
	}
	if len(after) != 1 {
		t.Fatalf("unpack.Scan found %d archive(s) after recovery; want 1", len(after))
	}
	if got := len(after[0].Parts); got != 3 {
		t.Errorf("recovered archive has %d part(s); want 3", got)
	}
	for i := 1; i <= 3; i++ {
		want := filepath.Join(dir, "release.part00"+string(rune('0'+i))+".rar")
		if _, statErr := os.Stat(want); statErr != nil {
			t.Errorf("missing recovered volume %s: %v", want, statErr)
		}
	}
}

// TestRarVolumeRecoveryStage_RecoversObfuscatedSplitSuffixes proves that RAR5
// volumes named with numeric split suffixes (.001/.002, which unpack.Scan
// classifies as SplitArchive) or alongside non-RAR archives (.7z) are still
// recovered into canonical .partNNN.rar names.
func TestRarVolumeRecoveryStage_RecoversObfuscatedSplitSuffixes(t *testing.T) {
	t.Parallel()

	t.Run("unique stems with .001 and .002", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyRARFixture(t, "multi_new.part01.rar", filepath.Join(dir, "c91d.001"))
		copyRARFixture(t, "multi_new.part02.rar", filepath.Join(dir, "b7e2.002"))

		before, err := unpack.Scan(dir)
		if err != nil {
			t.Fatalf("unpack.Scan (before): %v", err)
		}
		if len(before) == 0 {
			t.Fatal("unpack.Scan found 0 archives before recovery; expected SplitArchive entries")
		}

		stage := NewRarVolumeRecoveryStage()
		stage.SetEnabled(true)
		stage.Log = slog.New(slog.DiscardHandler)

		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "splitrel", 0)}
		if err := stage.Run(context.Background(), job); err != nil {
			t.Fatalf("RarVolumeRecoveryStage.Run: %v", err)
		}

		after, err := unpack.Scan(dir)
		if err != nil {
			t.Fatalf("unpack.Scan (after): %v", err)
		}
		if len(after) != 1 || after[0].Type != unpack.RarArchive || len(after[0].Parts) != 2 {
			t.Fatalf("after recovery: got %+v; want 1 RarArchive with 2 parts", after)
		}
	})

	t.Run("7z archive does not suppress top-level RAR5 recovery", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyRARFixture(t, "flat_dir_file.7z", filepath.Join(dir, "extra.7z"))
		copyRARFixture(t, "multi_new.part01.rar", filepath.Join(dir, "aaaaaaaaaaaa.dat"))
		copyRARFixture(t, "multi_new.part02.rar", filepath.Join(dir, "bbbbbbbbbbbb.dat"))

		stage := NewRarVolumeRecoveryStage()
		stage.SetEnabled(true)
		stage.Log = slog.New(slog.DiscardHandler)

		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "with7z", 0)}
		if err := stage.Run(context.Background(), job); err != nil {
			t.Fatalf("RarVolumeRecoveryStage.Run: %v", err)
		}

		if _, statErr := os.Stat(filepath.Join(dir, "with7z.part001.rar")); statErr != nil {
			t.Errorf("missing with7z.part001.rar: %v", statErr)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "with7z.part002.rar")); statErr != nil {
			t.Errorf("missing with7z.part002.rar: %v", statErr)
		}
	})
}

// TestRarVolumeRecoveryStage_LegacyR00AndRAR3AndSubdirs covers legacy .r00
// without .rar, RAR3 .part02.rar safety, and subdirectory-scoped Scan sets.
func TestRarVolumeRecoveryStage_LegacyR00AndRAR3AndSubdirs(t *testing.T) {
	t.Parallel()

	t.Run("RAR5 .r00 without .rar recovers", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyRARFixture(t, "multi_new.part01.rar", filepath.Join(dir, "obf1.r00"))
		copyRARFixture(t, "multi_new.part02.rar", filepath.Join(dir, "obf2.r01"))

		stage := NewRarVolumeRecoveryStage()
		stage.SetEnabled(true)
		stage.Log = slog.New(slog.DiscardHandler)

		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "r00rel", 0)}
		if err := stage.Run(context.Background(), job); err != nil {
			t.Fatalf("RarVolumeRecoveryStage.Run: %v", err)
		}

		after, err := unpack.Scan(dir)
		if err != nil {
			t.Fatalf("unpack.Scan (after): %v", err)
		}
		if len(after) != 1 || len(after[0].Parts) != 2 {
			t.Fatalf("after recovery: got %+v; want 1 RarArchive with 2 parts", after)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "r00rel.part001.rar")); statErr != nil {
			t.Errorf("missing r00rel.part001.rar: %v", statErr)
		}
		if _, statErr := os.Stat(filepath.Join(dir, "r00rel.part002.rar")); statErr != nil {
			t.Errorf("missing r00rel.part002.rar: %v", statErr)
		}
	})

	t.Run("RAR3 .part02.rar is skipped safely", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		orig := filepath.Join(dir, "obf.part02.rar")
		copyRARFixture(t, "rar4_lz.rar", orig)

		stage := NewRarVolumeRecoveryStage()
		stage.SetEnabled(true)
		stage.Log = slog.New(slog.DiscardHandler)

		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "rar3rel", 0)}
		if err := stage.Run(context.Background(), job); err != nil {
			t.Fatalf("RarVolumeRecoveryStage.Run: %v", err)
		}

		if _, statErr := os.Stat(orig); statErr != nil {
			t.Errorf("RAR3 file was moved/deleted: %v", statErr)
		}
	})

	t.Run("subdirectory RAR set neither suppresses top-level recovery nor triggers on missing subdir part01", func(t *testing.T) {
		t.Parallel()

		// Case 1: complete RAR set in subdir does not suppress top-level obfuscated RAR5 recovery.
		dir1 := t.TempDir()
		sub1 := filepath.Join(dir1, "sub")
		if err := os.MkdirAll(sub1, 0o755); err != nil {
			t.Fatal(err)
		}
		copyRARFixture(t, "multi_new.part01.rar", filepath.Join(sub1, "sub.part01.rar"))
		copyRARFixture(t, "multi_new.part02.rar", filepath.Join(sub1, "sub.part02.rar"))
		copyRARFixture(t, "multi_new.part01.rar", filepath.Join(dir1, "aaaaaaaaaaaa.dat"))
		copyRARFixture(t, "multi_new.part02.rar", filepath.Join(dir1, "bbbbbbbbbbbb.dat"))

		stage := NewRarVolumeRecoveryStage()
		stage.SetEnabled(true)
		stage.Log = slog.New(slog.DiscardHandler)

		job1 := &Job{DownloadDir: dir1, Job: newQueueJob(t, "toprel", 0)}
		if err := stage.Run(context.Background(), job1); err != nil {
			t.Fatalf("RarVolumeRecoveryStage.Run (case 1): %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(dir1, "toprel.part001.rar")); statErr != nil {
			t.Errorf("missing toprel.part001.rar: %v", statErr)
		}
		if _, statErr := os.Stat(filepath.Join(sub1, "sub.part01.rar")); statErr != nil {
			t.Errorf("subdir file was unexpectedly touched: %v", statErr)
		}

		// Case 2: incomplete RAR set in subdir does not trigger recovery when top-level set is complete.
		dir2 := t.TempDir()
		sub2 := filepath.Join(dir2, "sub")
		if err := os.MkdirAll(sub2, 0o755); err != nil {
			t.Fatal(err)
		}
		copyRARFixture(t, "multi_new.part02.rar", filepath.Join(sub2, "sub.part02.rar"))
		copyRARFixture(t, "multi_new.part01.rar", filepath.Join(dir2, "clean.part01.rar"))
		copyRARFixture(t, "multi_new.part02.rar", filepath.Join(dir2, "clean.part02.rar"))

		job2 := &Job{DownloadDir: dir2, Job: newQueueJob(t, "cleanrel", 0)}
		if err := stage.Run(context.Background(), job2); err != nil {
			t.Fatalf("RarVolumeRecoveryStage.Run (case 2): %v", err)
		}
		if _, statErr := os.Stat(filepath.Join(dir2, "clean.part01.rar")); statErr != nil {
			t.Errorf("clean.part01.rar was unexpectedly renamed: %v", statErr)
		}
	})
}

// TestRarVolumeRecoveryStage_AmbiguousVolumeCollisionSkipsAll proves that when
// two different obfuscated candidates both resolve to the same recovered
// volume index (here, volume 0 -- one via a genuine single-volume RAR5
// archive, which always normalizes to volume index 0, and the other via the
// first volume of a multi-volume set, which reports volume index 0 through
// the "first volume, flag omitted" header path), the stage logs a warning and
// renames neither file, per the documented ambiguous-collision behavior.
func TestRarVolumeRecoveryStage_AmbiguousVolumeCollisionSkipsAll(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	firstObfuscated := filepath.Join(dir, "aaaaaaaaaaaa.dat")
	secondObfuscated := filepath.Join(dir, "bbbbbbbbbbbb.dat")
	copyRARFixture(t, "single_rar5.rar", firstObfuscated)
	copyRARFixture(t, "multi_new.part01.rar", secondObfuscated)

	stage := NewRarVolumeRecoveryStage()
	stage.SetEnabled(true)
	stage.Log = slog.New(slog.DiscardHandler)

	job := &Job{DownloadDir: dir, Job: newQueueJob(t, "test", 0)}
	if err := stage.Run(context.Background(), job); err != nil {
		t.Fatalf("RarVolumeRecoveryStage.Run: %v", err)
	}

	if _, statErr := os.Stat(firstObfuscated); statErr != nil {
		t.Errorf("first ambiguous candidate was renamed away: %v", statErr)
	}
	if _, statErr := os.Stat(secondObfuscated); statErr != nil {
		t.Errorf("second ambiguous candidate was renamed away: %v", statErr)
	}
}

// TestRarVolumeRecoveryStage_DisabledIsNoOp proves SetEnabled(false) skips
// recovery entirely.
func TestRarVolumeRecoveryStage_DisabledIsNoOp(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	copyRARFixture(t, "multi_new.part01.rar", filepath.Join(dir, "aaaaaaaaaaaa.dat"))
	copyRARFixture(t, "multi_new.part02.rar", filepath.Join(dir, "bbbbbbbbbbbb.dat"))

	stage := NewRarVolumeRecoveryStage()
	stage.SetEnabled(false)
	stage.Log = slog.New(slog.DiscardHandler)

	job := &Job{DownloadDir: dir, Job: newQueueJob(t, "test", 0)}
	if err := stage.Run(context.Background(), job); err != nil {
		t.Fatalf("RarVolumeRecoveryStage.Run: %v", err)
	}

	if _, statErr := os.Stat(filepath.Join(dir, "aaaaaaaaaaaa.dat")); statErr != nil {
		t.Errorf("file was renamed even though stage is disabled: %v", statErr)
	}
}

func TestRarVolumeRecoveryStage_DefaultLogger(t *testing.T) {
	t.Parallel()
	stage := NewRarVolumeRecoveryStage()
	stage.Log = nil
	job := &Job{}
	if log := stage.logger(job); log == nil {
		t.Fatal("logger returned nil")
	}
}

func TestRarVolumeRecoveryStage_EdgeCases(t *testing.T) {
	t.Parallel()

	// 1. Missing download dir
	stage := NewRarVolumeRecoveryStage()
	stage.SetEnabled(true)
	stage.Log = slog.New(slog.DiscardHandler)
	missingJob := &Job{DownloadDir: "/nonexistent/path/for/test", Job: newQueueJob(t, "test", 0)}
	if err := stage.Run(context.Background(), missingJob); err != nil {
		t.Fatalf("missing dir should return nil, got %v", err)
	}

	// 2. Standalone RAR (non-multiVol) and already renamed (newPath == p)
	dir := t.TempDir()
	copyRARFixture(t, "single_rar5.rar", filepath.Join(dir, "archive.part001.rar"))
	singleJob := &Job{DownloadDir: dir, Job: newQueueJob(t, "archive", 0)}
	if err := stage.Run(context.Background(), singleJob); err != nil {
		t.Fatalf("standalone RAR should return nil, got %v", err)
	}

	// 3. Fallback to JobID when Name is empty
	dir2 := t.TempDir()
	copyRARFixture(t, "single_rar5.rar", filepath.Join(dir2, "obf.bin"))
	jobNoName := &Job{DownloadDir: dir2}
	if err := stage.Run(context.Background(), jobNoName); err != nil {
		t.Fatalf("fallback to JobID should return nil, got %v", err)
	}
}

func TestHasFirstRarVolume(t *testing.T) {
	t.Parallel()

	cases := []struct {
		part string
		want bool
	}{
		{"/dl/movie.rar", true},
		{"/dl/MOVIE.RAR", true},
		{"/dl/movie.part1.rar", true},
		{"/dl/movie.part01.rar", true},
		{"/dl/movie.part001.rar", true},
		{"/dl/movie.PART001.RAR", true},
		{"/dl/movie.part0.rar", false},
		{"/dl/movie.part00.rar", false},
		{"/dl/movie.part02.rar", false},
		{"/dl/movie.part010.rar", false},
		{"/dl/movie.r00", false},
		{"/dl/movie.001", false},
	}

	for _, tc := range cases {
		if got := hasFirstRarVolume(tc.part); got != tc.want {
			t.Errorf("hasFirstRarVolume(%q) = %v, want %v", tc.part, got, tc.want)
		}
	}
}

func TestAllRarSetsHaveFirstVolume(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		dir   string
		found []unpack.Archive
		want  bool
	}{
		{
			name:  "empty scan",
			dir:   "/dl",
			found: nil,
			want:  false,
		},
		{
			name: "non-RAR archives only",
			dir:  "/dl",
			found: []unpack.Archive{
				{Type: unpack.SevenZipArchive, MainFile: "/dl/a.7z", Parts: []string{"/dl/a.7z"}},
				{Type: unpack.SplitArchive, MainFile: "/dl/b.001", Parts: []string{"/dl/b.001", "/dl/b.002"}},
			},
			want: false,
		},
		{
			name: "subdirectory RAR only",
			dir:  "/dl/",
			found: []unpack.Archive{
				{Type: unpack.RarArchive, MainFile: "/dl/sub/a.part01.rar", Parts: []string{"/dl/sub/a.part01.rar"}},
			},
			want: false,
		},
		{
			name: "mixed padding where MainFile is part02 but Parts has part1",
			dir:  "/dl/",
			found: []unpack.Archive{
				{Type: unpack.RarArchive, MainFile: "/dl/a.part02.rar", Parts: []string{"/dl/a.part02.rar", "/dl/a.part1.rar"}},
			},
			want: true,
		},
		{
			name: "one complete set and one missing part01",
			dir:  "/dl",
			found: []unpack.Archive{
				{Type: unpack.RarArchive, MainFile: "/dl/good.part01.rar", Parts: []string{"/dl/good.part01.rar"}},
				{Type: unpack.RarArchive, MainFile: "/dl/bad.part02.rar", Parts: []string{"/dl/bad.part02.rar"}},
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := allRarSetsHaveFirstVolume(tc.dir, tc.found); got != tc.want {
				t.Errorf("allRarSetsHaveFirstVolume(%q, ...) = %v, want %v", tc.dir, got, tc.want)
			}
		})
	}
}

func TestRarVolumeRecoveryStage_RefusesRawSplitAndMixedStandaloneAndNonContiguousAndCollision(t *testing.T) {
	t.Parallel()

	stage := NewRarVolumeRecoveryStage()
	stage.SetEnabled(true)
	stage.Log = slog.New(slog.DiscardHandler)

	t.Run("raw-split standalone RAR5 is not renamed (M1)", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		rawData, err := os.ReadFile(filepath.Join("..", "unpack", "testdata", "single_rar5.rar"))
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		if len(rawData) < 64 {
			t.Fatalf("fixture too small: %d bytes", len(rawData))
		}
		mid := len(rawData) / 2
		p1 := filepath.Join(dir, "movie.rar.001")
		p2 := filepath.Join(dir, "movie.rar.002")
		if err := os.WriteFile(p1, rawData[:mid], 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p2, rawData[mid:], 0o644); err != nil {
			t.Fatal(err)
		}
		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "movie", 0)}
		if err := stage.Run(context.Background(), job); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if _, err := os.Stat(p1); err != nil {
			t.Errorf("raw-split part .001 was renamed: %v", err)
		}
		if _, err := os.Stat(p2); err != nil {
			t.Errorf("raw-split part .002 was missing: %v", err)
		}
	})

	t.Run("standalone RAR is not merged with incomplete multi-volume set (M2)", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		standalone := filepath.Join(dir, "subs.dat")
		part2 := filepath.Join(dir, "movie.part02.rar")
		part3 := filepath.Join(dir, "movie.part03.rar")
		copyRARFixture(t, "single_rar5.rar", standalone)
		copyRARFixture(t, "multi_new.part02.rar", part2)
		copyRARFixture(t, "multi_new.part03.rar", part3)

		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "movie", 0)}
		if err := stage.Run(context.Background(), job); err != nil {
			t.Fatalf("Run: %v", err)
		}
		for _, p := range []string{standalone, part2, part3} {
			if _, err := os.Stat(p); err != nil {
				t.Errorf("%s was renamed even though standalone and multi-volume should not mix: %v", p, err)
			}
		}
	})

	t.Run("non-contiguous obfuscated set missing volume 0 returns error", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		part2 := filepath.Join(dir, "bbb.dat")
		part3 := filepath.Join(dir, "ccc.dat")
		copyRARFixture(t, "multi_new.part02.rar", part2)
		copyRARFixture(t, "multi_new.part03.rar", part3)

		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "movie", 0)}
		if err := stage.Run(context.Background(), job); err == nil {
			t.Fatal("Run = nil, want error for incomplete volume set missing volume 0")
		}
		if !job.Failed() || !job.UnpackError {
			t.Fatalf("job.Failed()=%v UnpackError=%v, want true/true for incomplete volume set", job.Failed(), job.UnpackError)
		}
		for _, p := range []string{part2, part3} {
			if _, err := os.Stat(p); err != nil {
				t.Errorf("%s was renamed despite missing volume 0: %v", p, err)
			}
		}
	})

	t.Run("resumes leftover .rarvolrecovery temp files", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyRARFixture(t, "multi_new.part01.rar", filepath.Join(dir, ".rarvolrecovery-0.tmp"))
		copyRARFixture(t, "multi_new.part02.rar", filepath.Join(dir, ".rarvolrecovery-1.tmp"))
		copyRARFixture(t, "multi_new.part03.rar", filepath.Join(dir, ".rarvolrecovery-2.tmp"))

		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "resumed", 0)}
		if err := stage.Run(context.Background(), job); err != nil {
			t.Fatalf("Run with leftover temp files: %v", err)
		}
		for _, name := range []string{"resumed.part001.rar", "resumed.part002.rar", "resumed.part003.rar"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
				t.Errorf("missing resumed volume %s: %v", name, err)
			}
		}
	})

	t.Run("swapped candidate target names recover cleanly without clobbering", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		// Intentionally put volume 1 at .part002, volume 2 at .part001, and
		// volume 3 at .part003 (distinct stems wouldn't group, so use swap.part001/002 + stray.part003).
		origVol0, err := os.ReadFile(filepath.Join("..", "unpack", "testdata", "multi_new.part01.rar"))
		if err != nil {
			t.Fatal(err)
		}
		origVol1, err := os.ReadFile(filepath.Join("..", "unpack", "testdata", "multi_new.part02.rar"))
		if err != nil {
			t.Fatal(err)
		}
		origVol2, err := os.ReadFile(filepath.Join("..", "unpack", "testdata", "multi_new.part03.rar"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "other.part002.rar"), origVol0, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "swap.part001.rar"), origVol1, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stray.part003.rar"), origVol2, 0o644); err != nil {
			t.Fatal(err)
		}

		qj := job.New("swap", "swap", job.PolicyFromPP(0))
		m := job.NewManifest([]job.JobFile{
			{Subject: "other.part002.rar", Bytes: int64(len(origVol0)), Articles: []job.JobArticle{{}}},
			{Subject: "swap.part001.rar", Bytes: int64(len(origVol1)), Articles: []job.JobArticle{{}}},
			{Subject: "stray.part003.rar", Bytes: int64(len(origVol2)), Articles: []job.JobArticle{{}}},
		})
		if err := qj.AttachContent(m); err != nil {
			t.Fatalf("AttachContent: %v", err)
		}
		for i, name := range []string{"other.part002.rar", "swap.part001.rar", "stray.part003.rar"} {
			if err := qj.RecordFileFilename(i, qj.Name(), name); err != nil {
				t.Fatalf("RecordFileFilename(%d, %s): %v", i, name, err)
			}
		}

		ppJob := &Job{DownloadDir: dir, Job: qj}
		if err := stage.Run(context.Background(), ppJob); err != nil {
			t.Fatalf("Run with swapped targets: %v", err)
		}
		got0, _ := os.ReadFile(filepath.Join(dir, "swap.part001.rar"))
		got1, _ := os.ReadFile(filepath.Join(dir, "swap.part002.rar"))
		got2, _ := os.ReadFile(filepath.Join(dir, "swap.part003.rar"))
		if string(got0) != string(origVol0) || string(got1) != string(origVol1) || string(got2) != string(origVol2) {
			t.Fatal("swapped candidates were clobbered or landed at wrong volume indices")
		}
		p := qj.Progress()
		for i, want := range []string{"swap.part001.rar", "swap.part002.rar", "swap.part003.rar"} {
			if got := p.FileFilename(i); got != want {
				t.Errorf("recorded filename[%d] = %q, want %q", i, got, want)
			}
		}
	})

	t.Run("complete RAR set is never merged with stray incomplete volume", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		a1 := filepath.Join(dir, "A.part1.rar")
		a2 := filepath.Join(dir, "A.part2.rar")
		b3 := filepath.Join(dir, "B.part3.rar")
		copyRARFixture(t, "multi_new.part01.rar", a1)
		copyRARFixture(t, "multi_new.part02.rar", a2)
		copyRARFixture(t, "multi_new.part03.rar", b3)

		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "merged", 0)}
		if err := stage.Run(context.Background(), job); err == nil {
			t.Fatal("Run = nil, want error because stray B.part3.rar alone is missing volumes 1 and 2")
		}
		for _, p := range []string{a1, a2, b3} {
			if _, err := os.Stat(p); err != nil {
				t.Errorf("%s was moved/deleted: %v", p, err)
			}
		}
	})

	t.Run("existing non-candidate target path blocks recovery (m1)", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		blocker := filepath.Join(dir, "rel.part002.rar")
		if err := os.WriteFile(blocker, []byte("not-a-rar"), 0o644); err != nil {
			t.Fatal(err)
		}
		p1 := filepath.Join(dir, "c91d.part01.rar")
		p2 := filepath.Join(dir, "b7e2.part02.rar")
		copyRARFixture(t, "multi_new.part01.rar", p1)
		copyRARFixture(t, "multi_new.part02.rar", p2)

		job := &Job{DownloadDir: dir, Job: newQueueJob(t, "rel", 0)}
		if err := stage.Run(context.Background(), job); err != nil {
			t.Fatalf("Run: %v", err)
		}
		got, err := os.ReadFile(blocker)
		if err != nil {
			t.Fatalf("blocker disappeared: %v", err)
		}
		if string(got) != "not-a-rar" {
			t.Fatalf("blocker was overwritten")
		}
		if _, err := os.Stat(p1); err != nil {
			t.Errorf("p1 was renamed despite collision: %v", err)
		}
	})
}
