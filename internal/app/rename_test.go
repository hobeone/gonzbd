package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hobeone/gonzbd/internal/config"
	"github.com/hobeone/gonzbd/internal/dispatch"
	"github.com/hobeone/gonzbd/internal/nzb"
	"github.com/hobeone/gonzbd/internal/postproc"
)

// renameFixture adds two jobs, "first" and "second", and returns the app
// with the ID of "first".
func renameFixture(t *testing.T) (*Application, string) {
	t.Helper()
	a := newTestApplication(t)
	var firstID string
	for _, name := range []string{"first", "second"} {
		parsed := &nzb.NZB{Files: []nzb.File{{
			Subject:  name + ".bin",
			Bytes:    100,
			Articles: []nzb.Article{{ID: name + "-0@t", Bytes: 100, Number: 1}},
		}}}
		j, hdr, raw := buildTestIngestJob(t, a, parsed, name)
		if err := a.AddJob(t.Context(), j, hdr, raw, false); err != nil {
			t.Fatalf("AddJob(%s): %v", name, err)
		}
		if name == "first" {
			firstID = j.ID()
		}
	}
	return a, firstID
}

func nameOf(t *testing.T, a *Application, id string) string {
	t.Helper()
	row, ok := a.Dispatcher().Row(id)
	if !ok {
		t.Fatalf("job %s is gone", id)
	}
	return row.Header.Name
}

// TestRenameJob_RefusesNamesThatAreNoDirectory pins that a rename which
// would leave no name, or name the download directory or its parent, is
// refused and leaves the job's name alone.
func TestRenameJob_RefusesNamesThatAreNoDirectory(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"", "   ", ".", "..", "...", " . "} {
		a, id := renameFixture(t)
		if _, err := a.RenameJob(id, name); !errors.Is(err, ErrInvalidJobName) {
			t.Errorf("RenameJob(%q) = %v, want ErrInvalidJobName", name, err)
		}
		if got := nameOf(t, a, id); got != "first" {
			t.Errorf("after a refused RenameJob(%q) the name is %q", name, got)
		}
	}
}

// TestRenameJob_GivesASafeUniqueName pins that a rename is sanitised as an
// ingest name is and made unique the way AddJob makes it: never a path
// separator, never another job's name, never a name already on disk.
func TestRenameJob_GivesASafeUniqueName(t *testing.T) {
	t.Parallel()

	t.Run("path separators", func(t *testing.T) {
		t.Parallel()
		a, id := renameFixture(t)
		got, err := a.RenameJob(id, "a/b")
		if err != nil {
			t.Fatalf("RenameJob: %v", err)
		}
		if strings.ContainsAny(got, `/\`) || got != nameOf(t, a, id) {
			t.Errorf("RenameJob(a/b) = %q (stored %q), want one path component", got, nameOf(t, a, id))
		}
	})

	t.Run("another job's name", func(t *testing.T) {
		t.Parallel()
		a, id := renameFixture(t)
		got, err := a.RenameJob(id, "second")
		if err != nil {
			t.Fatalf("RenameJob: %v", err)
		}
		if got == "second" {
			t.Error("the rename took another queued job's name; the two would share a download directory")
		}
	})

	t.Run("a name already on disk", func(t *testing.T) {
		t.Parallel()
		a, id := renameFixture(t)
		if err := os.MkdirAll(filepath.Join(a.config.GetGeneral().DownloadDir, "taken"), 0o755); err != nil {
			t.Fatal(err)
		}
		got, err := a.RenameJob(id, "taken")
		if err != nil {
			t.Fatalf("RenameJob: %v", err)
		}
		if got == "taken" {
			t.Error("the rename took a name that exists in the download directory")
		}
	})

	t.Run("a failed directory already on disk", func(t *testing.T) {
		t.Parallel()
		a, id := renameFixture(t)
		if err := os.MkdirAll(postproc.FailedDir(filepath.Join(a.config.GetGeneral().DownloadDir, "taken")), 0o755); err != nil {
			t.Fatal(err)
		}
		got, err := a.RenameJob(id, "taken")
		if err != nil {
			t.Fatalf("RenameJob: %v", err)
		}
		if got != "taken.1" || nameOf(t, a, id) != "taken.1" {
			t.Errorf("RenameJob(taken) with _FAILED_taken = %q (stored %q), want taken.1", got, nameOf(t, a, id))
		}
	})

	t.Run("its own name", func(t *testing.T) {
		t.Parallel()
		a, id := renameFixture(t)
		got, err := a.RenameJob(id, "first")
		if err != nil || got != "first" {
			t.Errorf("RenameJob to its own name = %q, %v; want first, nil", got, err)
		}
		if n := nameOf(t, a, id); n != "first" {
			t.Errorf("a same-name rename left the name %q, want first", n)
		}
	})
}

// TestRenameJob_RefusesAJobWhoseDownloadHasStarted pins that the registry's
// refusal reaches RenameJob's caller as dispatch.ErrJobStarted and leaves
// the name alone.
func TestRenameJob_RefusesAJobWhoseDownloadHasStarted(t *testing.T) {
	t.Parallel()
	a, id := renameFixture(t)
	j, ok := a.Dispatcher().Job(id)
	if !ok {
		t.Fatalf("job %s is gone", id)
	}
	if err := j.RecordFileFilename(0, j.Name(), "first.bin"); err != nil { // as the pipeline's registerFile does
		t.Fatalf("RecordFileFilename: %v", err)
	}
	if _, err := a.RenameJob(id, "elsewhere"); !errors.Is(err, dispatch.ErrJobStarted) {
		t.Errorf("RenameJob after a download began = %v, want ErrJobStarted", err)
	}
	if got := nameOf(t, a, id); got != "first" {
		t.Errorf("a refused rename changed the name to %q", got)
	}
	// A same-name request is still a rename request: SetName refuses it too.
	if _, err := a.RenameJob(id, "first"); !errors.Is(err, dispatch.ErrJobStarted) {
		t.Errorf("same-name RenameJob after a download began = %v, want ErrJobStarted", err)
	}
}

// TestRenameJob_UnknownJob reports the dispatcher's not-found error.
func TestRenameJob_UnknownJob(t *testing.T) {
	t.Parallel()
	a, _ := renameFixture(t)
	if _, err := a.RenameJob("nope", "x"); !errors.Is(err, dispatch.ErrNotFound) {
		t.Errorf("RenameJob(nope) = %v, want ErrNotFound", err)
	}
}

// TestAddJob_AvoidsExistingFailedDir pins that a new job whose name matches an
// existing _FAILED_<name> directory in DownloadDir takes a suffixed name so it
// cannot collide with the failed attempt on retry or on its own failure.
func TestAddJob_AvoidsExistingFailedDir(t *testing.T) {
	t.Parallel()
	a := newTestApplication(t)
	if err := os.MkdirAll(postproc.FailedDir(filepath.Join(a.config.GetGeneral().DownloadDir, "repost")), 0o755); err != nil {
		t.Fatal(err)
	}
	parsed := &nzb.NZB{Files: []nzb.File{{
		Subject:  "repost.bin",
		Bytes:    100,
		Articles: []nzb.Article{{ID: "repost-0@t", Bytes: 100, Number: 1}},
	}}}
	j, hdr, raw := buildTestIngestJob(t, a, parsed, "repost")
	if err := a.AddJob(t.Context(), j, hdr, raw, false); err != nil {
		t.Fatalf("AddJob: %v", err)
	}
	if got := nameOf(t, a, j.ID()); got != "repost.1" {
		t.Errorf("AddJob with _FAILED_repost got name %q, want repost.1", got)
	}
}

// TestJobNameTaken pins each branch of jobNameTaken directly: free names are
// accepted while names held in the queue or present under DownloadDir,
// _FAILED_<name> in DownloadDir, CompleteDir, or a configured category dir are
// rejected.
func TestJobNameTaken(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		setup func(t *testing.T, a *Application, snap *config.Config, target string)
		want  bool
	}{
		{
			name:  "free name",
			setup: func(t *testing.T, a *Application, snap *config.Config, target string) {},
			want:  false,
		},
		{
			name: "queued job holding name",
			setup: func(t *testing.T, a *Application, snap *config.Config, target string) {
				parsed := &nzb.NZB{Files: []nzb.File{{
					Subject:  target + ".bin",
					Bytes:    100,
					Articles: []nzb.Article{{ID: target + "-0@t", Bytes: 100, Number: 1}},
				}}}
				j, hdr, raw := buildTestIngestJob(t, a, parsed, target)
				if err := a.AddJob(t.Context(), j, hdr, raw, false); err != nil {
					t.Fatalf("AddJob: %v", err)
				}
			},
			want: true,
		},
		{
			name: "existing DownloadDir entry",
			setup: func(t *testing.T, a *Application, snap *config.Config, target string) {
				if err := os.MkdirAll(filepath.Join(snap.General.DownloadDir, target), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			want: true,
		},
		{
			name: "existing _FAILED_ dir in DownloadDir",
			setup: func(t *testing.T, a *Application, snap *config.Config, target string) {
				if err := os.MkdirAll(postproc.FailedDir(filepath.Join(snap.General.DownloadDir, target)), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			want: true,
		},
		{
			name: "existing CompleteDir entry",
			setup: func(t *testing.T, a *Application, snap *config.Config, target string) {
				if err := os.MkdirAll(filepath.Join(snap.General.CompleteDir, target), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			want: true,
		},
		{
			name: "existing CompleteDir category dir entry",
			setup: func(t *testing.T, a *Application, snap *config.Config, target string) {
				snap.Categories = []config.CategoryConfig{
					{Name: "empty"},
					{Name: "tv", Dir: "tv"},
				}
				if err := os.MkdirAll(filepath.Join(snap.General.CompleteDir, "tv", target), 0o755); err != nil {
					t.Fatal(err)
				}
			},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			a := newTestApplication(t)
			snap := a.config.Snapshot()
			const target = "release"
			tc.setup(t, a, snap, target)
			if got := a.jobNameTaken(snap, target); got != tc.want {
				t.Errorf("jobNameTaken(%q) = %v, want %v", target, got, tc.want)
			}
		})
	}
}
