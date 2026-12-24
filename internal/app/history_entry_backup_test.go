package app

import (
	"crypto/md5" //nolint:gosec // mirrors nzb.Parse digest for test fixtures
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/hobeone/gonzbd/internal/constants"
	"github.com/hobeone/gonzbd/internal/dispatch"
	"github.com/hobeone/gonzbd/internal/job"
	"github.com/hobeone/gonzbd/internal/nzb"
	"github.com/hobeone/gonzbd/internal/postproc"
	"github.com/hobeone/gonzbd/internal/types"
)

// TestBuildHistoryEntry_CarriesNZBBackup pins that the backup basename
// crosses the queue→history boundary. It is the only link from a history
// entry back to the NZB, so dropping it here strands the file: present on
// disk, unreachable from the entry that needs it.
func TestBuildHistoryEntry_CarriesNZBBackup(t *testing.T) {
	t.Parallel()
	entry := buildHistoryEntry(&postproc.Job{
		Filename:  "Show.S01E01.nzb",
		NZBBackup: "Show.S01E01.nzb.1.gz",
		Job:       job.New("carrybackup00001", "Show.S01E01", job.PolicyFromPP(3)),
	})

	if entry.NZBBackup != "Show.S01E01.nzb.1.gz" {
		t.Errorf("NZBBackup = %q, want %q", entry.NZBBackup, "Show.S01E01.nzb.1.gz")
	}
	if entry.NzbName != "Show.S01E01.nzb" {
		t.Errorf("NzbName = %q, want %q", entry.NzbName, "Show.S01E01.nzb")
	}
}

// TestBuildHistoryEntry_CarriesMD5 pins that the NZB MD5 crosses the
// queue→history boundary so completed jobs are detected as duplicates after
// leaving the active queue.
func TestBuildHistoryEntry_CarriesMD5(t *testing.T) {
	t.Parallel()
	const md5Hex = "0123456789abcdef0123456789abcdef"
	entry := buildHistoryEntry(&postproc.Job{
		Filename: "Show.S01E01.nzb",
		MD5:      md5Hex,
		Job:      job.New("carrymd500000001", "Show.S01E01", job.PolicyFromPP(3)),
	})
	if entry.MD5Sum != md5Hex {
		t.Errorf("MD5Sum = %q, want %q", entry.MD5Sum, md5Hex)
	}
}

// TestEnqueuePostProc_CompletedJobIsDuplicateAfterFinalizing pins the full
// production path hdr.MD5 -> postproc.Job.MD5 -> history.Entry.MD5Sum ->
// detectDuplicateNZB.
func TestEnqueuePostProc_CompletedJobIsDuplicateAfterFinalizing(t *testing.T) {
	t.Parallel()
	sum := md5.Sum([]byte("roundtrip@t")) //nolint:gosec // mirrors nzb.Parse digest for test fixtures
	md5Hex := hex.EncodeToString(sum[:])

	application, repo, _ := newLifecycleTestApp(t, WithPostProcStages([]postproc.Stage{postproc.NewFinalizeStage()}))
	application.ctx = t.Context()

	j := job.New("persistmd5000001", "Show.S01E01", job.PolicyFromPP(3))
	hdr := dispatch.Header{
		Name:     "Show.S01E01",
		Filename: "Show.S01E01.nzb",
		MD5:      md5Hex,
	}
	if err := application.dispatcher.Add(t.Context(), j, hdr); err != nil {
		t.Fatalf("dispatcher.Add: %v", err)
	}
	dlDir := filepath.Join(application.config.GetGeneral().DownloadDir, j.Name())
	if err := os.MkdirAll(dlDir, 0o750); err != nil {
		t.Fatalf("mkdir dlDir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dlDir, "file.bin"), []byte("data"), 0o600); err != nil {
		t.Fatalf("write file.bin: %v", err)
	}

	application.postProcessor.Start(t.Context())
	defer application.postProcessor.Stop()
	application.enqueuePostProc(j, hdr, "", false)
	awaitPostProcComplete(t, application, j.ID())

	entry, err := repo.Get(t.Context(), j.ID())
	if err != nil {
		t.Fatalf("repo.Get(%s): %v", j.ID(), err)
	}
	if entry.Status != string(constants.StatusCompleted) {
		t.Fatalf("history Status = %q (fail=%q), want %q", entry.Status, entry.FailMessage, constants.StatusCompleted)
	}
	if entry.MD5Sum != md5Hex {
		t.Fatalf("history MD5Sum = %q, want %q", entry.MD5Sum, md5Hex)
	}

	parsed := &nzb.NZB{
		MD5: sum,
		Files: []nzb.File{{
			Subject:  "file.bin",
			Bytes:    1024,
			Articles: []nzb.Article{{ID: "roundtrip@t", Bytes: 1024, Number: 1}},
		}},
	}
	readd, readdHdr, err := BuildIngestJob(application.config, parsed, "different-name.nzb", types.FetchOptions{NzbName: "different-name.nzb"}, nil)
	if err != nil {
		t.Fatalf("BuildIngestJob: %v", err)
	}
	if err := application.AddJob(t.Context(), readd, readdHdr, []byte("<nzb/>"), false); err != nil {
		t.Fatalf("AddJob readd: %v", err)
	}
	row, ok := application.dispatcher.Row(readd.ID())
	if !ok {
		t.Fatal("readd job not found in dispatcher")
	}
	if row.View.Intent != job.IntentPause || row.Header.DuplicateReason != "Duplicate NZB" {
		t.Errorf("readd Intent = %v, DuplicateReason = %q; want IntentPause, %q",
			row.View.Intent, row.Header.DuplicateReason, "Duplicate NZB")
	}
}
