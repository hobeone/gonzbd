package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hobeone/gonzbd/internal/api/apitest"
	"github.com/hobeone/gonzbd/internal/dispatch"
	"github.com/hobeone/gonzbd/internal/job"
)

// restoredUnverifiedJob builds a two-file job the way a restart does: file
// table and progress seeded from the record, every file unverified, articles
// attached so a file can then be verified.
func restoredUnverifiedJob(t *testing.T) (*job.Job, dispatch.Row) {
	t.Helper()
	m := job.NewManifest([]job.JobFile{
		{Subject: "a.bin", Bytes: 200, Articles: []job.JobArticle{{ID: "<a0@x>", Bytes: 100}, {ID: "<a1@x>", Bytes: 100}}},
		{Subject: "b.bin", Bytes: 100, Articles: []job.JobArticle{{ID: "<b0@x>", Bytes: 100}}},
	})
	j := job.New("v1", "v.nzb", job.Policy{})
	seeds := []job.FileSeed{{Filename: "a.bin"}, {Filename: "b.bin"}}
	if err := j.AttachFiles(m.Files(), seeds); err != nil {
		t.Fatalf("AttachFiles: %v", err)
	}
	if _, err := j.AttachArticles(m, nil); err != nil {
		t.Fatalf("AttachArticles: %v", err)
	}
	row := dispatch.Row{
		ID:     "v1",
		Header: dispatch.Header{Name: "v.nzb", Filename: "v.nzb", Bytes: m.Files().TotalBytes()},
		View:   job.RenderView{StateView: job.StateView{State: job.Fetching}},
	}
	return j, row
}

// A restored job's figures are an estimate until each file is verified, and
// the slot must say so.
func TestBuildSlot_ProgressVerified(t *testing.T) {
	t.Parallel()
	j, row := restoredUnverifiedJob(t)
	if j.AllVerified() {
		t.Fatal("fixture guard: seeded job reports AllVerified")
	}
	if slot := buildSlot(row, j, false, 0, 0, nil, "", 0, false); slot.ProgressVerified {
		t.Error("ProgressVerified = true for a job whose files are all unverified")
	}
	for fi := range 2 {
		if _, err := j.InstallFileVerification(job.FileVerification{FileIdx: fi}); err != nil {
			t.Fatalf("InstallFileVerification(%d): %v", fi, err)
		}
	}
	if slot := buildSlot(row, j, false, 0, 0, nil, "", 0, false); !slot.ProgressVerified {
		t.Error("ProgressVerified = false after every file was verified")
	}
}

// One unverified file is enough to keep the slot unverified.
func TestBuildSlot_ProgressVerified_PartiallyVerified(t *testing.T) {
	t.Parallel()
	j, row := restoredUnverifiedJob(t)
	if _, err := j.InstallFileVerification(job.FileVerification{FileIdx: 0}); err != nil {
		t.Fatalf("InstallFileVerification: %v", err)
	}
	if slot := buildSlot(row, j, false, 0, 0, nil, "", 0, false); slot.ProgressVerified {
		t.Error("ProgressVerified = true with file 1 still unverified")
	}
}

// A freshly ingested job (nil seed) has every file verified.
func TestBuildSlot_ProgressVerified_FreshJob(t *testing.T) {
	t.Parallel()
	m := job.NewManifest([]job.JobFile{{Subject: "x", Bytes: 10, Articles: []job.JobArticle{{ID: "<x@x>", Bytes: 10}}}})
	j := job.New("f1", "f.nzb", job.Policy{})
	if err := j.AttachContent(m); err != nil {
		t.Fatalf("AttachContent: %v", err)
	}
	row := dispatch.Row{ID: "f1", Header: dispatch.Header{Name: "f.nzb", Bytes: 10}}
	if slot := buildSlot(row, j, false, 0, 0, nil, "", 0, false); !slot.ProgressVerified {
		t.Error("ProgressVerified = false for a freshly ingested job")
	}
}

// A registered job whose job_files could not be restored has no progress; its
// figure is the header's, with no estimate to check, so it reads verified
// rather than promising a check that will not run (the tick fails it at first
// hydration).
func TestBuildSlot_ProgressVerified_NoProgress(t *testing.T) {
	t.Parallel()
	j := job.New("np", "np.nzb", job.Policy{})
	row := dispatch.Row{ID: "np", Header: dispatch.Header{Name: "np.nzb", Bytes: 300}}
	if slot := buildSlot(row, j, false, 0, 0, nil, "", 0, false); !slot.ProgressVerified {
		t.Error("ProgressVerified = false for a job with no progress record")
	}
	if got := buildQueueFiles(j); len(got) != 0 {
		t.Errorf("buildQueueFiles = %d entries for a job with no progress, want none", len(got))
	}
}

// A row whose job is already gone is being removed; nothing is left to verify.
func TestBuildSlot_ProgressVerified_JobGone(t *testing.T) {
	t.Parallel()
	row := dispatch.Row{ID: "gone", Header: dispatch.Header{Name: "g.nzb", Bytes: 300}}
	if slot := buildSlot(row, nil, false, 0, 0, nil, "", 0, false); !slot.ProgressVerified {
		t.Error("ProgressVerified = false for a row with no job")
	}
}

func TestBuildQueueFiles_ReportsPerFileVerified(t *testing.T) {
	t.Parallel()
	j, _ := restoredUnverifiedJob(t)
	got := buildQueueFiles(j)
	if len(got) != 2 || got[0].Verified || got[1].Verified {
		t.Fatalf("before verification = %+v, want two unverified files", got)
	}
	if _, err := j.InstallFileVerification(job.FileVerification{FileIdx: 1}); err != nil {
		t.Fatalf("InstallFileVerification: %v", err)
	}
	got = buildQueueFiles(j)
	if got[0].Verified || !got[1].Verified {
		t.Errorf("after verifying file 1 = %+v, want only file 1 verified", got)
	}
}

type callCountingVerifyingApp struct {
	apitest.NopApp
	calls *int
}

func (a callCountingVerifyingApp) VerifyingJobs() map[string]bool {
	*a.calls++
	return a.VerifyingJobsVal
}

// TestQueueAPI_VerifyingFiles pins that both the queue listing and the
// single-job detail endpoint populate verifying_files from StatusReporter
// without altering the SABnzbd §10 status string, and that queueList snapshots
// VerifyingJobs once per request.
func TestQueueAPI_VerifyingFiles(t *testing.T) {
	t.Parallel()
	s, q := testQueueServer(t)
	j1 := addTestJob(t, q, testAddOptions{Filename: "verifying.nzb"})
	j2 := addTestJob(t, q, testAddOptions{Filename: "idle.nzb"})

	calls := 0
	s.status = callCountingVerifyingApp{
		Dispatcher:       q.disp,
		VerifyingJobsVal: map[string]bool{j1.ID: true},
		calls:            &calls,
	}

	type slotWire struct {
		NzoID          string `json:"nzo_id"`
		Status         string `json:"status"`
		VerifyingFiles bool   `json:"verifying_files"`
	}
	type queueWire struct {
		VerifyingJobs int        `json:"verifying_jobs"`
		Slots         []slotWire `json:"slots"`
	}
	decodeQueue := func(t *testing.T, url string) queueWire {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, url, nil)
		rr := httptest.NewRecorder()
		s.queueList(rr, req)
		if rr.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, want 200 (body: %s)", url, rr.Code, rr.Body.String())
		}
		var resp struct {
			Queue queueWire `json:"queue"`
		}
		if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
			t.Fatalf("decode %s: %v", url, err)
		}
		return resp.Queue
	}

	listed := decodeQueue(t, "/api?mode=queue")
	if len(listed.Slots) != 2 {
		t.Fatalf("len(slots) = %d, want 2", len(listed.Slots))
	}
	if listed.VerifyingJobs != 1 {
		t.Errorf("list verifying_jobs = %d, want 1", listed.VerifyingJobs)
	}
	if calls != 1 {
		t.Errorf("VerifyingJobs call count on list = %d, want 1", calls)
	}
	byID := map[string]slotWire{listed.Slots[0].NzoID: listed.Slots[0], listed.Slots[1].NzoID: listed.Slots[1]}
	if !byID[j1.ID].VerifyingFiles {
		t.Errorf("list slot %s: VerifyingFiles = false, want true", j1.ID)
	}
	if byID[j1.ID].Status != "Queued" {
		t.Errorf("list slot %s: Status = %q, want Queued (SABnzbd §10 unchanged)", j1.ID, byID[j1.ID].Status)
	}
	if byID[j2.ID].VerifyingFiles {
		t.Errorf("list slot %s: VerifyingFiles = true, want false", j2.ID)
	}

	// Queue-level verifying_jobs stays unfiltered when the verifying job is
	// excluded by pagination or search.
	paged := decodeQueue(t, "/api?mode=queue&start=1&limit=1")
	if len(paged.Slots) != 1 || paged.Slots[0].NzoID != j2.ID {
		t.Fatalf("paged slots = %+v, want only %s", paged.Slots, j2.ID)
	}
	if paged.VerifyingJobs != 1 {
		t.Errorf("paged verifying_jobs = %d, want 1", paged.VerifyingJobs)
	}
	filtered := decodeQueue(t, "/api?mode=queue&search=idle")
	if len(filtered.Slots) != 1 || filtered.Slots[0].NzoID != j2.ID {
		t.Fatalf("search=idle slots = %+v, want only %s", filtered.Slots, j2.ID)
	}
	if filtered.VerifyingJobs != 1 {
		t.Errorf("search=idle verifying_jobs = %d, want 1", filtered.VerifyingJobs)
	}
	emptySearch := decodeQueue(t, "/api?mode=queue&search=nomatch")
	if len(emptySearch.Slots) != 0 || emptySearch.VerifyingJobs != 1 {
		t.Errorf("search=nomatch = %+v, want 0 slots and verifying_jobs=1", emptySearch)
	}

	detail1 := decodeQueue(t, "/api?mode=queue&nzo_id="+j1.ID+"&files=1").Slots
	if len(detail1) != 1 || !detail1[0].VerifyingFiles {
		t.Errorf("detail slot %s = %+v, want VerifyingFiles=true", j1.ID, detail1)
	}
	detail2 := decodeQueue(t, "/api?mode=queue&nzo_id="+j2.ID+"&files=1").Slots
	if len(detail2) != 1 || detail2[0].VerifyingFiles {
		t.Errorf("detail slot %s = %+v, want VerifyingFiles=false", j2.ID, detail2)
	}
}
