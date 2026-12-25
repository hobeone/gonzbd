package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/hobeone/gonzbd/internal/api/apitest"
	"github.com/hobeone/gonzbd/internal/config"
	"github.com/hobeone/gonzbd/internal/constants"
	"github.com/hobeone/gonzbd/internal/dispatch"
	"github.com/hobeone/gonzbd/internal/job"
)

type inFlightSlotJSON struct {
	NzoID            string `json:"nzo_id"`
	Status           string `json:"status"`
	UserPaused       bool   `json:"user_paused"`
	CurrentStage     string `json:"current_stage"`
	InFlightArticles int    `json:"in_flight_articles"`
	ETASeconds       int    `json:"eta_seconds"`
	Timeleft         string `json:"timeleft"`
}

func getInFlightSlots(t *testing.T, s *Server, query string) (string, []inFlightSlotJSON) {
	t.Helper()
	rr := apiGet(t, s.Handler(), "/api?mode=queue"+query+"&apikey="+testAPIKey)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200", rr.Code)
	}
	var resp struct {
		Queue struct {
			Status string             `json:"status"`
			Slots  []inFlightSlotJSON `json:"slots"`
		} `json:"queue"`
	}
	if err := json.NewDecoder(rr.Body).Decode(&resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	return resp.Queue.Status, resp.Queue.Slots
}

// newInFlightQueueServer builds a queue server whose dispatcher grants 4
// concurrent Fetching leases (matching DefaultDownloads.MaxActiveJobs) and
// reports a caller-controlled per-job in-flight article map.
func newInFlightQueueServer(t *testing.T, speed float64, inFlight map[string]int) (*Server, *testQueueWrapper) {
	t.Helper()
	disp := dispatch.New(4, 2, time.Hour, time.Now, &apiStubWorkers{}, &apiStubResidency{}, &apiStubStore{}, &apiStubRunner{})
	if err := disp.Restore(context.Background()); err != nil {
		t.Fatalf("dispatcher.Restore: %v", err)
	}
	cfg := &config.Config{General: config.GeneralConfig{APIKey: testAPIKey, NZBKey: testNZBKey}}
	s := New(Options{
		Config:     cfg,
		Dispatcher: disp,
		App: apitest.NopApp{
			Dispatcher:          disp,
			SpeedVal:            speed,
			InFlightArticlesVal: inFlight,
		},
	})
	return s, &testQueueWrapper{disp: disp}
}

// TestQueueList_IdleFetchingLeaseHoldersRenderQueued pins #1111: with 4 jobs
// holding Fetching leases simultaneously, only jobs with active in-flight
// articles render Downloading (with ETA and in_flight_articles > 0); idle lease
// holders render Queued with current_stage "queued" and zero ETA.
func TestQueueList_IdleFetchingLeaseHoldersRenderQueued(t *testing.T) {
	t.Parallel()
	const speed = 2 * 1024 * 1024 // 2 MiB/s
	inFlight := map[string]int{}
	s, q := newInFlightQueueServer(t, speed, inFlight)

	j1 := addNamedLargeTestJob(t, q, "slot1", 10)
	j2 := addNamedLargeTestJob(t, q, "slot2", 10)
	j3 := addNamedLargeTestJob(t, q, "slot3", 10)
	j4 := addNamedLargeTestJob(t, q, "slot4", 10)
	q.disp.Tick(context.Background())
	q.disp.Tick(context.Background())
	for _, j := range []*testJob{j1, j2, j3, j4} {
		row, ok := q.disp.Row(j.ID)
		if !ok || !row.View.Running || row.View.State != job.Fetching {
			t.Fatalf("setup(%s): want Running+Fetching, got ok=%v view=%+v", j.ID, ok, row.View)
		}
	}

	// Only slot 1 has active NNTP fetches.
	inFlight[j1.ID] = 12

	qStatus, slots := getInFlightSlots(t, s, "")
	if qStatus != "Downloading" {
		t.Errorf("queue.status = %q; want Downloading", qStatus)
	}
	if len(slots) != 4 {
		t.Fatalf("slots len = %d; want 4", len(slots))
	}

	if slots[0].Status != "Downloading" || slots[0].CurrentStage != "download" || slots[0].InFlightArticles != 12 {
		t.Errorf("slot 0 = %+v; want Downloading/download/12", slots[0])
	}
	if slots[0].ETASeconds != 5 || slots[0].Timeleft != "0:00:05" {
		t.Errorf("slot 0 ETA = (%d, %q); want (5, 0:00:05)", slots[0].ETASeconds, slots[0].Timeleft)
	}

	for i := 1; i < 4; i++ {
		sl := slots[i]
		if sl.Status != "Queued" || sl.CurrentStage != "queued" || sl.InFlightArticles != 0 {
			t.Errorf("slot %d = %+v; want Queued/queued/0", i, sl)
		}
		if sl.ETASeconds != 0 || sl.Timeleft != "0:00:00" {
			t.Errorf("slot %d ETA = (%d, %q); want (0, 0:00:00)", i, sl.ETASeconds, sl.Timeleft)
		}
	}

	// status= filters must agree with rendered status.
	_, dlOnly := getInFlightSlots(t, s, "&status=Downloading")
	if len(dlOnly) != 1 || dlOnly[0].NzoID != j1.ID {
		t.Errorf("status=Downloading returned %+v; want only %s", dlOnly, j1.ID)
	}
	_, queuedOnly := getInFlightSlots(t, s, "&status=Queued")
	if len(queuedOnly) != 3 {
		t.Errorf("status=Queued returned %d slots; want 3", len(queuedOnly))
	}

	// Single-job detail endpoint must agree for both active and idle slots.
	_, activeDetail := getInFlightSlots(t, s, "&nzo_id="+j1.ID+"&files=1")
	if len(activeDetail) != 1 || activeDetail[0].Status != "Downloading" || activeDetail[0].InFlightArticles != 12 {
		t.Errorf("active detail = %+v; want Downloading with 12 in-flight", activeDetail)
	}
	_, idleDetail := getInFlightSlots(t, s, "&nzo_id="+j2.ID+"&files=1")
	if len(idleDetail) != 1 || idleDetail[0].Status != "Queued" || idleDetail[0].InFlightArticles != 0 || idleDetail[0].ETASeconds != 0 {
		t.Errorf("idle detail = %+v; want Queued with 0 in-flight and 0 ETA", idleDetail)
	}

	// Tail-end overlap: when slot 2 starts prefetching, both render Downloading.
	inFlight[j2.ID] = 3
	_, overlap := getInFlightSlots(t, s, "&status=Downloading")
	if len(overlap) != 2 || overlap[0].InFlightArticles != 12 || overlap[1].InFlightArticles != 3 {
		t.Errorf("overlap status=Downloading = %+v; want 2 slots (12, 3)", overlap)
	}
}

// TestQueueList_GlobalPauseRendersLeasedFetchingJobsPaused pins that a
// production-shaped global pause (Dispatcher.Pause without Yielded, leaving
// Fetching jobs holding their leases while downloader in-flight drops to 0)
// renders those leased slots as Paused rather than Queued.
func TestQueueList_GlobalPauseRendersLeasedFetchingJobsPaused(t *testing.T) {
	t.Parallel()
	inFlight := map[string]int{}
	s, q := newInFlightQueueServer(t, 0, inFlight)

	j1 := addNamedLargeTestJob(t, q, "leased1", 5)
	j2 := addNamedLargeTestJob(t, q, "leased2", 5)
	q.disp.Tick(context.Background())
	q.disp.Tick(context.Background())

	// Production PauseDownloads calls disp.Pause() without calling Yielded,
	// so leased Fetching jobs keep Running=true while in-flight drops to 0.
	q.disp.Pause()
	for _, j := range []*testJob{j1, j2} {
		row, ok := q.disp.Row(j.ID)
		if !ok || !row.View.Running || row.View.State != job.Fetching {
			t.Fatalf("setup(%s): want Running+Fetching under disp.Pause(), got ok=%v view=%+v", j.ID, ok, row.View)
		}
	}

	qStatus, slots := getInFlightSlots(t, s, "")
	if qStatus != "Paused" {
		t.Errorf("queue.status = %q; want Paused", qStatus)
	}
	if len(slots) != 2 {
		t.Fatalf("slots len = %d; want 2", len(slots))
	}
	for i, sl := range slots {
		if sl.Status != "Paused" || sl.CurrentStage != "paused" || sl.UserPaused {
			t.Errorf("slot %d = %+v; want Paused/paused with user_paused=false under global pause", i, sl)
		}
	}
	_, pausedOnly := getInFlightSlots(t, s, "&status=Paused")
	if len(pausedOnly) != 2 {
		t.Errorf("status=Paused returned %d slots; want 2", len(pausedOnly))
	}
	_, detail := getInFlightSlots(t, s, "&nzo_id="+j1.ID+"&files=1")
	if len(detail) != 1 || detail[0].Status != "Paused" || detail[0].CurrentStage != "paused" || detail[0].UserPaused {
		t.Errorf("detail under global pause = %+v; want Paused/paused with user_paused=false", detail)
	}

	// Individually pausing j2 while globally paused sets user_paused=true only on j2.
	if err := q.disp.PauseJob(j2.ID); err != nil {
		t.Fatalf("PauseJob(%s): %v", j2.ID, err)
	}
	_, slots = getInFlightSlots(t, s, "")
	if slots[0].UserPaused || slots[0].Status != "Paused" {
		t.Errorf("globally-paused-only slot 0 = %+v; want Paused with user_paused=false", slots[0])
	}
	if !slots[1].UserPaused || slots[1].Status != "Paused" {
		t.Errorf("globally+individually paused slot 1 = %+v; want Paused with user_paused=true", slots[1])
	}

	// Lifting the global pause leaves j2 individually paused (user_paused=true)
	// and j1 running/Queued (user_paused=false).
	q.disp.Resume()
	_, slots = getInFlightSlots(t, s, "")
	if slots[0].UserPaused || slots[0].Status != "Queued" {
		t.Errorf("after global resume, slot 0 = %+v; want Queued with user_paused=false", slots[0])
	}
	if !slots[1].UserPaused || slots[1].Status != "Paused" {
		t.Errorf("after global resume, slot 1 = %+v; want Paused with user_paused=true", slots[1])
	}
}

// TestQueueList_IdlePar2RefetchRendersQueued pins that an Assessed par2
// re-fetch (ToSABnzbd -> StatusFetching) also renders Queued when it has zero
// in-flight articles, and Fetching with its count when active.
func TestQueueList_IdlePar2RefetchRendersQueued(t *testing.T) {
	t.Parallel()
	inFlight := map[string]int{}
	s, q := newInFlightQueueServer(t, 0, inFlight)

	tj := addTestJob(t, q, testAddOptions{Filename: "par2refetch.nzb"})
	if err := q.SetStatusIf(tj.ID, constants.StatusDownloading, constants.StatusQueued); err != nil {
		t.Fatalf("SetStatusIf: %v", err)
	}
	j, ok := q.disp.Job(tj.ID)
	if !ok {
		t.Fatalf("Job(%s) missing", tj.ID)
	}
	// Move Fetching -> Assessing (latches Assessed) -> Fetching.
	if err := j.SetNext(job.Assessing); err != nil {
		t.Fatalf("SetNext(Assessing): %v", err)
	}
	if err := j.Transition(job.Assessing); err != nil {
		t.Fatalf("Transition(Assessing): %v", err)
	}
	if err := j.SetNext(job.Fetching); err != nil {
		t.Fatalf("SetNext(Fetching): %v", err)
	}
	if err := j.Transition(job.Fetching); err != nil {
		t.Fatalf("Transition(Fetching): %v", err)
	}
	q.disp.Tick(context.Background())
	q.disp.Tick(context.Background())

	row, ok := q.disp.Row(tj.ID)
	if !ok || row.Status() != constants.StatusFetching {
		t.Fatalf("setup: want Row.Status() == Fetching, got ok=%v status=%v view=%+v", ok, row.Status(), row.View)
	}

	// 0 in-flight → Queued.
	_, slots := getInFlightSlots(t, s, "")
	if len(slots) != 1 || slots[0].Status != "Queued" || slots[0].CurrentStage != "queued" || slots[0].InFlightArticles != 0 {
		t.Errorf("idle par2 re-fetch = %+v; want Queued/queued/0", slots)
	}

	// Active in-flight → Fetching with count.
	inFlight[tj.ID] = 4
	_, slots = getInFlightSlots(t, s, "")
	if len(slots) != 1 || slots[0].Status != "Fetching" || slots[0].CurrentStage != "download" || slots[0].InFlightArticles != 4 {
		t.Errorf("active par2 re-fetch = %+v; want Fetching/download/4", slots)
	}
}

// TestQueueList_ActivePar2RefetchHasSlotETA pins that an actively fetching
// par2 re-fetch slot (StatusFetching with in-flight articles and non-zero
// speed) computes its own slot ETA matching the queue-level timeleft, while
// idle and globally paused re-fetches keep a zero ETA.
func TestQueueList_ActivePar2RefetchHasSlotETA(t *testing.T) {
	t.Parallel()
	const speed = 2 * 1024 * 1024 // 2 MiB/s
	inFlight := map[string]int{}
	s, q := newInFlightQueueServer(t, speed, inFlight)

	tj := addNamedLargeTestJob(t, q, "par2eta", 10) // 10 MiB -> 5s at 2 MiB/s
	if err := q.SetStatusIf(tj.ID, constants.StatusDownloading, constants.StatusQueued); err != nil {
		t.Fatalf("SetStatusIf: %v", err)
	}
	j, ok := q.disp.Job(tj.ID)
	if !ok {
		t.Fatalf("Job(%s) missing", tj.ID)
	}
	if err := j.SetNext(job.Assessing); err != nil {
		t.Fatalf("SetNext(Assessing): %v", err)
	}
	if err := j.Transition(job.Assessing); err != nil {
		t.Fatalf("Transition(Assessing): %v", err)
	}
	if err := j.SetNext(job.Fetching); err != nil {
		t.Fatalf("SetNext(Fetching): %v", err)
	}
	if err := j.Transition(job.Fetching); err != nil {
		t.Fatalf("Transition(Fetching): %v", err)
	}
	q.disp.Tick(context.Background())
	q.disp.Tick(context.Background())

	// Active par2 re-fetch gets slot ETA and detail ETA.
	inFlight[tj.ID] = 5
	_, slots := getInFlightSlots(t, s, "")
	if len(slots) != 1 || slots[0].Status != "Fetching" {
		t.Fatalf("active par2 re-fetch = %+v; want 1 Fetching slot", slots)
	}
	if slots[0].ETASeconds != 5 || slots[0].Timeleft != "0:00:05" {
		t.Errorf("active par2 re-fetch ETA = (%d, %q); want (5, 0:00:05)", slots[0].ETASeconds, slots[0].Timeleft)
	}
	_, detail := getInFlightSlots(t, s, "&nzo_id="+tj.ID+"&files=1")
	if len(detail) != 1 || detail[0].Timeleft != "0:00:05" {
		t.Errorf("active par2 re-fetch detail = %+v; want timeleft 0:00:05", detail)
	}

	// Idle par2 re-fetch renders Queued with zero ETA.
	delete(inFlight, tj.ID)
	_, slots = getInFlightSlots(t, s, "")
	if len(slots) != 1 || slots[0].Status != "Queued" || slots[0].ETASeconds != 0 || slots[0].Timeleft != "0:00:00" {
		t.Errorf("idle par2 re-fetch = %+v; want Queued with zero ETA", slots)
	}

	// Globally paused par2 re-fetch renders Paused with zero ETA even if in-flight > 0.
	inFlight[tj.ID] = 5
	q.disp.Pause()
	_, slots = getInFlightSlots(t, s, "")
	if len(slots) != 1 || slots[0].Status != "Paused" || slots[0].ETASeconds != 0 || slots[0].Timeleft != "0:00:00" {
		t.Errorf("paused par2 re-fetch = %+v; want Paused with zero ETA", slots)
	}
}

type callCountingInFlightApp struct {
	apitest.NopApp
	calls *int
}

func (a callCountingInFlightApp) InFlightArticles() map[string]int {
	*a.calls++
	return a.InFlightArticlesVal
}

// TestQueueList_SnapshotsInFlightArticlesOncePerRequest pins that queueList
// snapshots InFlightArticles once per request rather than once per job.
func TestQueueList_SnapshotsInFlightArticlesOncePerRequest(t *testing.T) {
	t.Parallel()
	var calls int
	cfg := &config.Config{General: config.GeneralConfig{APIKey: testAPIKey, NZBKey: testNZBKey}}
	s, q := newTestQueueBridgeWithApp(t, cfg, func(disp *dispatch.Dispatcher) AppServices {
		return callCountingInFlightApp{
			Dispatcher:          disp,
			InFlightArticlesVal: map[string]int{},
			calls:               &calls,
		}
	})
	addTestJob(t, q, testAddOptions{Filename: "a.nzb"})
	addTestJob(t, q, testAddOptions{Filename: "b.nzb"})
	addTestJob(t, q, testAddOptions{Filename: "c.nzb"})

	rr := apiGet(t, s.Handler(), "/api?mode=queue&apikey="+testAPIKey)
	if rr.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200", rr.Code)
	}
	if calls != 1 {
		t.Errorf("InFlightArticles call count = %d; want 1", calls)
	}
}

func TestSlotDisplayStatus(t *testing.T) {
	t.Parallel()
	row := func(v job.RenderView) dispatch.Row { return dispatch.Row{ID: "j1", View: v} }
	tests := []struct {
		name     string
		view     job.RenderView
		paused   bool
		inFlight int
		want     constants.Status
	}{
		{"active first-pass download", job.RenderView{State: job.Fetching, Running: true}, false, 5, constants.StatusDownloading},
		{"idle first-pass lease holder", job.RenderView{State: job.Fetching, Running: true}, false, 0, constants.StatusQueued},
		{"active par2 re-fetch", job.RenderView{State: job.Fetching, Assessed: true, Running: true}, false, 2, constants.StatusFetching},
		{"idle par2 re-fetch", job.RenderView{State: job.Fetching, Assessed: true, Running: true}, false, 0, constants.StatusQueued},
		{"running Fetching under global pause", job.RenderView{State: job.Fetching, Running: true}, true, 0, constants.StatusPaused},
		{"running Fetching with in-flight under global pause", job.RenderView{State: job.Fetching, Running: true}, true, 3, constants.StatusPaused},
		{"individually paused", job.RenderView{State: job.Fetching, Reason: job.UserPaused}, false, 0, constants.StatusPaused},
		{"running extracting unaffected by zero in-flight", job.RenderView{State: job.Extracting, Running: true}, false, 0, constants.StatusExtracting},
		{"running extracting unaffected by global pause", job.RenderView{State: job.Extracting, Running: true}, true, 0, constants.StatusExtracting},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := slotDisplayStatus(row(tt.view), tt.paused, tt.inFlight); got != tt.want {
				t.Errorf("slotDisplayStatus(%+v, paused=%v, inFlight=%d) = %q; want %q", tt.view, tt.paused, tt.inFlight, got, tt.want)
			}
		})
	}
}
