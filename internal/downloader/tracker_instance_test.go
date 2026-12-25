package downloader

import (
	"context"
	"log/slog"
	"runtime"
	"testing"
	"time"
	"weak"

	"github.com/hobeone/gonzbd/internal/config"
	"github.com/hobeone/gonzbd/internal/dispatch"
	"github.com/hobeone/gonzbd/internal/job"
)

// TestTracker_TwoInstancesUnderOneIDAreTrackedSeparately: a retry registers a
// new instance under the ID of the one it replaces, and the two have separate
// entries.
func TestTracker_TwoInstancesUnderOneIDAreTrackedSeparately(t *testing.T) {
	tr := newDispatchTracker()
	removed, retry := bareJob("j1"), bareJob("j1")
	kRemoved, kRetry := keyFor(removed, 0), keyFor(retry, 0)
	var mask serverMask
	mask.set(0)

	tr.Lock()
	tr.IncrementInFlightLocked(kRetry)
	tr.SetTriedLocked(kRetry, mask)
	tr.IncrementInFlightLocked(kRemoved)
	tr.SetTriedLocked(kRemoved, mask)
	tr.Unlock()

	tr.DecrementInFlight(kRemoved)
	tr.UnmarkTried(kRemoved, 0)

	tr.Lock()
	n := tr.InFlightLocked(kRetry)
	got, ok := tr.TryListLocked(kRetry)
	nRemoved := tr.InFlightLocked(kRemoved)
	_, removedTried := tr.TryListLocked(kRemoved)
	tr.Unlock()
	if n != 1 || !ok || !got.has(0) {
		t.Errorf("the retry's entries changed with the removed instance's: in-flight=%d, try-list present=%v has server 0=%v; want 1, true, true", n, ok, got.has(0))
	}
	if nRemoved != 0 || removedTried {
		t.Errorf("the removed instance's own entries were not updated: in-flight=%d, try-list present=%v; want 0, false", nRemoved, removedTried)
	}
}

// trackUnreachable records a try-list entry and an in-flight count for a job
// instance nothing else refers to once it returns, and returns a weak pointer
// to that instance.
//
//go:noinline
func trackUnreachable(tr *dispatchTracker) weak.Pointer[job.Job] {
	j := bareJob("j-gone")
	var mask serverMask
	mask.set(0)
	tr.Lock()
	tr.SetTriedLocked(keyFor(j, 0), mask)
	tr.IncrementInFlightLocked(keyFor(j, 0))
	tr.Unlock()
	return weak.Make(j)
}

// TestTracker_AnEntryDoesNotKeepItsInstanceReachable: an entry an instance
// leaves behind does not hold its job, and with it the manifest, in memory.
func TestTracker_AnEntryDoesNotKeepItsInstanceReachable(t *testing.T) {
	tr := newDispatchTracker()
	wp := trackUnreachable(tr)
	runtime.GC()
	runtime.GC()
	if wp.Value() != nil {
		t.Error("a job instance referred to only by tracker entries is still reachable after GC")
	}
	if tryLen, inLen := tr.Len(); tryLen != 1 || inLen != 1 {
		t.Fatalf("fixture: try-list=%d in-flight=%d entries, want 1 and 1", tryLen, inLen)
	}
}

// trackerState reads the tracker's in-flight count and try-list for j's
// article artIdx.
func trackerState(d *Downloader, j *job.Job, artIdx int32) (inFlight int, mask serverMask, tried bool) {
	d.tracker.Lock()
	defer d.tracker.Unlock()
	key := keyFor(j, artIdx)
	mask, tried = d.tracker.TryListLocked(key)
	return d.tracker.InFlightLocked(key), mask, tried
}

// retryInFlight builds the state #665 is about: a request for a removed
// instance still outstanding, with its own in-flight count of 1 and server 0
// in its try-list, and a retry under the same ID whose own fetch of the same
// article is in flight on server 0. It returns the downloader, the removed
// instance's request and the retry.
func retryInFlight(t *testing.T) (*Downloader, *dispatch.Dispatcher, *articleRequest, *job.Job) {
	t.Helper()
	disp, req, second := staleRequest(t)
	// Two servers, so a second dispatch has somewhere to go once the retry's
	// first is no longer counted.
	backup := checkedServer(config.ServerConfig{Name: "s2", Enable: true, Host: "127.0.0.1", Port: 1, Connections: 1})
	d := New(disp, []*Server{unreachableServer(), backup}, nil, Options{}, slog.New(slog.DiscardHandler))
	d.pauseCtx = t.Context()

	// The removed instance's own entries, as tryDispatch left them when it
	// sent req to server 0.
	var mask serverMask
	mask.set(0)
	d.tracker.Lock()
	d.tracker.SetTriedLocked(keyFor(req.job, req.artIdx), mask)
	d.tracker.IncrementInFlightLocked(keyFor(req.job, req.artIdx))
	d.tracker.Unlock()

	a := UnfinishedArticle{Job: second, ArtIdx: req.artIdx, MessageID: "a@h", Bytes: 100, PartNumber: 1}
	if handled, exReq, _ := d.tryDispatch(t.Context(), a, defaultOpts(d.servers)); !handled || exReq != nil {
		t.Fatalf("fixture: the retry's article was not dispatched (handled=%v exReq=%v)", handled, exReq)
	}
	<-d.workCh["s1"] // the retry's fetch is now "on a connection"; free the slot for a second dispatch
	if n, mask, _ := trackerState(d, second, req.artIdx); n != 1 || !mask.has(0) {
		t.Fatalf("fixture: retry in-flight=%d mask has server 0=%v, want 1 and true", n, mask.has(0))
	}
	return d, disp, req, second
}

// TestTracker_ARemovedInstancesLateCompletionLeavesTheRetrysEntries pins
// #665: a fetch dispatched for an instance that has since been removed, and
// completes after a retry registered under the same ID dispatched the same
// article, must leave the retry's in-flight count and try-list alone. It must
// still update the removed instance's own entries, or they leak.
//
// Each case drives one production entry point that updates the tracker for a
// request:
//   - handleRequest, for a request fetchArticle drops before the fetch. That
//     runs unmarkTried, and handleRequest's deferred clearInFlight.
//   - processFetchedArticle, for a success and for a terminal decode error.
//     Each runs clearTried. It is called directly, so handleRequest's
//     deferred clearInFlight, which follows it in production, does not run.
//   - applyDispatchPlan, for a request whose try-list is exhausted. That runs
//     clearTried from a dispatch pass, not from a worker's completion, and
//     such a request was never counted in flight.
//
// So only the handleRequest case exercises clearInFlight.
func TestTracker_ARemovedInstancesLateCompletionLeavesTheRetrysEntries(t *testing.T) {
	cases := []struct {
		name string
		// complete runs the removed instance's completion.
		complete func(t *testing.T, d *Downloader, req *articleRequest)
		// decrementsInFlight reports whether the path runs clearInFlight, and
		// so whether in-flight counts are observable through it.
		decrementsInFlight bool
	}{
		{"a request dropped before the fetch", func(t *testing.T, d *Downloader, req *articleRequest) {
			d.handleRequest(t.Context(), d.servers[0], 0, &managedConn{}, req, "s1#0", nil)
		}, true},
		{"a successful fetch", func(t *testing.T, d *Downloader, req *articleRequest) {
			d.processFetchedArticle(t.Context(), checkedServer(config.ServerConfig{Name: "s1"}), req,
				yencBody("test.bin", []byte("payload")), nil)
		}, false},
		{"a terminal decode error", func(t *testing.T, d *Downloader, req *articleRequest) {
			d.processFetchedArticle(t.Context(), checkedServer(config.ServerConfig{Name: "s1"}), req,
				[]byte("neither yEnc nor UU\r\n"), nil)
		}, false},
		{"an exhausted try-list", func(t *testing.T, d *Downloader, req *articleRequest) {
			d.applyDispatchPlan(t.Context(), dispatchPlan{exhausted: []*articleRequest{req}}, dispatchOpts{})
		}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, _, req, second := retryInFlight(t)

			tc.complete(t, d, req)

			n, mask, tried := trackerState(d, second, req.artIdx)
			if !tried || !mask.has(0) {
				t.Errorf("the retry's try-list lost server 0 to a completion for the removed instance (entry present=%v)", tried)
			}
			// Every path frees the removed instance's server 0: unmarkTried
			// empties its one-server mask, and clearTried deletes the entry.
			ownN, _, ownTried := trackerState(d, req.job, req.artIdx)
			if ownTried {
				t.Error("the removed instance's own try-list entry is still present after its completion")
			}
			if !tc.decrementsInFlight {
				return
			}
			if ownN != 0 {
				t.Errorf("the removed instance's own in-flight count is %d after its completion, want 0", ownN)
			}
			if n != 1 {
				t.Errorf("the retry's in-flight count is %d after a completion for the removed instance, want 1", n)
			}
			// What the count is for: a dispatch pass must not send the retry's
			// article to a second connection while its own fetch is running.
			// Two fetches of it both carry the retry's instance, so the
			// pipeline would accept both results.
			a := UnfinishedArticle{Job: second, ArtIdx: req.artIdx, MessageID: "a@h", Bytes: 100, PartNumber: 1}
			if handled, _, _ := d.tryDispatch(context.Background(), a, defaultOpts(d.servers)); handled {
				t.Error("the retry's article was dispatched a second time while its own fetch is in flight")
			}
		})
	}
}

// trackOn records server 0 in j's try-list and one fetch in flight for its
// article 0, as tryDispatch leaves them after a send.
func trackOn(d *Downloader, j *job.Job) {
	var mask serverMask
	mask.set(0)
	d.tracker.Lock()
	d.tracker.SetTriedLocked(keyFor(j, 0), mask)
	d.tracker.IncrementInFlightLocked(keyFor(j, 0))
	d.tracker.Unlock()
}

// trackTryOnly records server 0 in j's try-list for its article 0, and
// leaves it with no in-flight entry at all, as an instance settled at
// Fetching whose one fetch already completed does.
func trackTryOnly(d *Downloader, j *job.Job) {
	var mask serverMask
	mask.set(0)
	d.tracker.Lock()
	d.tracker.SetTriedLocked(keyFor(j, 0), mask)
	d.tracker.Unlock()
}

// trackInFlightOnly records one fetch in flight for j's article 0, and
// leaves it with no try-list entry at all, as an instance whose first try is
// still outstanding does.
func trackInFlightOnly(d *Downloader, j *job.Job) {
	d.tracker.Lock()
	d.tracker.IncrementInFlightLocked(keyFor(j, 0))
	d.tracker.Unlock()
}

// TestDownloader_CancelJobReapsTheTracker: a cancel drops the entries of the
// instance under the cancelled ID, and of every instance no longer registered
// under its own ID, and keeps those of an instance that is.
//
// The fixture has:
//   - "j1": the removed first instance and the retry registered since, from
//     staleRequest. Neither is the one cancelled.
//   - "j2": registered and fetching; the cancel is for it.
//   - "j3": registered, given entries, then removed without an abort. A job
//     settled at Fetching is removed the same way: sched's Cancel of a
//     settled job does not call Abort.
//   - "j4": like j3, but tracked with trackTryOnly, so Instances finds it
//     only through the try-list loop.
//   - "j5": like j3, but tracked with trackInFlightOnly, so Instances finds
//     it only through the in-flight loop.
func TestDownloader_CancelJobReapsTheTracker(t *testing.T) {
	disp, req, retry := staleRequest(t)
	d := New(disp, []*Server{unreachableServer()}, nil, Options{}, slog.New(slog.DiscardHandler))
	aborted := bareJob("j2")
	addTestJob(t, disp, aborted, nil)
	settled := bareJob("j3")
	tryOnly := bareJob("j4")
	inFlightOnly := bareJob("j5")
	// Not ticked, as in staleRequest: a launched instance's removal waits for
	// a worker this fixture does not run.
	for _, j := range []*job.Job{settled, tryOnly, inFlightOnly} {
		if err := disp.Add(context.Background(), j, dispatch.Header{Name: j.ID()}); err != nil {
			t.Fatalf("Add(%s): %v", j.ID(), err)
		}
	}

	removed := req.job
	for _, j := range []*job.Job{removed, retry, aborted, settled} {
		trackOn(d, j)
	}
	trackTryOnly(d, tryOnly)
	trackInFlightOnly(d, inFlightOnly)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, j := range []*job.Job{settled, tryOnly, inFlightOnly} {
		if err := disp.Remove(ctx, j.ID()); err != nil {
			t.Fatalf("Remove(%s): %v", j.ID(), err)
		}
	}
	if tryLen, inLen := d.tracker.Len(); tryLen != 5 || inLen != 5 {
		t.Fatalf("fixture: try-list=%d in-flight=%d entries, want 5 and 5", tryLen, inLen)
	}

	d.CancelJob("j2")

	for _, c := range []struct {
		name string
		j    *job.Job
		kept bool
	}{
		{"the aborted instance", aborted, false},
		{"a registered instance not aborted", retry, true},
		{"a removed instance under a registered ID", removed, false},
		{"an instance removed without an abort", settled, false},
		{"an instance found only through the try-list loop", tryOnly, false},
		{"an instance found only through the in-flight loop", inFlightOnly, false},
	} {
		n, _, tried := trackerState(d, c.j, 0)
		switch {
		case c.kept && (n != 1 || !tried):
			t.Errorf("%s: in-flight=%d try-list present=%v after CancelJob(j2), want 1 and true", c.name, n, tried)
		case !c.kept && (n != 0 || tried):
			t.Errorf("%s: in-flight=%d try-list present=%v after CancelJob(j2), want 0 and false", c.name, n, tried)
		}
	}
}

// collectedRef builds an instanceRef for a job instance nothing else refers
// to once it returns, so the weak pointer it carries is collectible.
//
//go:noinline
func collectedRef(jobID string) instanceRef {
	j := bareJob(jobID)
	return instanceRef{jobID: jobID, inst: weak.Make(j)}
}

// TestDownloader_RegisteredRejectsACollectedUnregisteredInstance pins the
// `ok &&` conjunct in registered: for an instance whose ID has no entry in
// the dispatcher, ref.inst.Value() being nil (the instance was collected)
// must not make it compare equal to the dispatcher's (nil, false) miss.
func TestDownloader_RegisteredRejectsACollectedUnregisteredInstance(t *testing.T) {
	d := New(newTestDispatcher(t), []*Server{unreachableServer()}, nil, Options{}, slog.New(slog.DiscardHandler))

	ref := collectedRef("gone")
	runtime.GC()
	runtime.GC()
	if ref.inst.Value() != nil {
		t.Fatal("fixture: instance still reachable after GC")
	}

	if d.registered(ref) {
		t.Error("registered reported a collected, unregistered instance as registered")
	}
}

// TestDownloader_InFlightArticlesCountsOnlyRegisteredInstances pins that
// InFlightArticles aggregates active articles per registered job ID and
// ignores entries from a superseded or deregistered job instance.
func TestDownloader_InFlightArticlesCountsOnlyRegisteredInstances(t *testing.T) {
	t.Parallel()
	disp, req, retry := staleRequest(t)
	d := New(disp, []*Server{unreachableServer()}, nil, Options{}, slog.New(slog.DiscardHandler))

	// Empty state returns a non-nil empty map.
	if got := d.InFlightArticles(); got == nil || len(got) != 0 {
		t.Fatalf("empty InFlightArticles() = %#v; want non-nil empty map", got)
	}

	j2 := bareJob("j2")
	addTestJob(t, disp, j2, nil)
	removed := req.job // superseded instance under "j1"
	unregistered := bareJob("j-unregistered")

	d.tracker.Lock()
	// Two articles in flight on retry ("j1"), plus one stale article on the
	// superseded instance under the same ID.
	d.tracker.IncrementInFlightLocked(keyFor(retry, 0))
	d.tracker.IncrementInFlightLocked(keyFor(retry, 1))
	d.tracker.IncrementInFlightLocked(keyFor(removed, 0))
	// Three articles in flight on j2.
	d.tracker.IncrementInFlightLocked(keyFor(j2, 0))
	d.tracker.IncrementInFlightLocked(keyFor(j2, 1))
	d.tracker.IncrementInFlightLocked(keyFor(j2, 2))
	// One article on an unregistered job.
	d.tracker.IncrementInFlightLocked(keyFor(unregistered, 0))
	d.tracker.Unlock()

	got := d.InFlightArticles()
	if len(got) != 2 || got["j1"] != 2 || got["j2"] != 3 {
		t.Errorf("InFlightArticles() = %v; want map[j1:2 j2:3]", got)
	}
}

// TestDownloader_StopClearsBufferedInFlightArticles pins that Stop clears
// tracker in-flight entries left by requests still buffered in workCh when the
// workers exit, so InFlightArticles reports empty while a reload drains before
// swapping downloaders.
func TestDownloader_StopClearsBufferedInFlightArticles(t *testing.T) {
	t.Parallel()
	disp := newTestDispatcher(t)
	j := bareJob("j1")
	addTestJob(t, disp, j, nil)

	// Disabled server allocates workCh without spawning workers, so a buffered
	// request stays in workCh across Stop just as unhandled buffered requests do
	// when live workers exit on context cancel.
	srv := checkedServer(config.ServerConfig{Name: "s1", Enable: false, Host: "127.0.0.1", Port: 1, Connections: 1})
	d := New(disp, []*Server{srv}, nil, Options{}, slog.New(slog.DiscardHandler))
	if err := d.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	req := &articleRequest{job: j, artIdx: 0}
	d.tracker.Lock()
	d.tracker.IncrementInFlightLocked(keyFor(j, 0))
	d.tracker.Unlock()
	d.workCh["s1"] <- req

	if got := d.InFlightArticles(); got["j1"] != 1 {
		t.Fatalf("before Stop: InFlightArticles() = %v; want j1=1", got)
	}

	if err := d.Stop(); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if got := d.InFlightArticles(); len(got) != 0 {
		t.Errorf("after Stop: InFlightArticles() = %v; want empty", got)
	}
}
