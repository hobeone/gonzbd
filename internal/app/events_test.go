package app

import (
	"context"
	"sync"
	"testing"
	"time"
)

type metricsEventRecorder struct {
	mu       sync.Mutex
	onMetric func(tick int)
	ticks    int
	queueUpd int
}

func (r *metricsEventRecorder) Broadcast(ev Event) {
	r.mu.Lock()
	switch ev.Type {
	case "queue_updated":
		r.queueUpd++
		r.mu.Unlock()
	case "metrics":
		r.ticks++
		tick := r.ticks
		fn := r.onMetric
		r.mu.Unlock()
		if fn != nil {
			fn(tick)
		}
	default:
		r.mu.Unlock()
	}
}

func (r *metricsEventRecorder) queueUpdates() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.queueUpd
}

// TestRunMetricsPush_EmitsQueueUpdatedOnInFlightChangeAtZeroSpeed pins that
// runMetricsPush broadcasts queue_updated whenever the per-job in-flight map
// changes even while speed is 0 (e.g. a server hangs, speed decays to 0, then
// in-flight fetches time out to 0), while staying silent when idle and steady.
func TestRunMetricsPush_EmitsQueueUpdatedOnInFlightChangeAtZeroSpeed(t *testing.T) {
	t.Parallel()
	cfg := testConfig(t.TempDir(), t.TempDir(), t.TempDir())
	fd := newFakeDownloader()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var rec *metricsEventRecorder
	var seen [5]int
	rec = &metricsEventRecorder{
		onMetric: func(tick int) {
			// Record updates emitted on previous ticks, then set the state for
			// the next tick:
			//   tick 1: empty -> empty (idle, must stay silent)
			//   tick 2: empty -> {j1: 4} (started, must emit)
			//   tick 3: {j1: 4} -> {j1: 4} (unchanged at speed 0, must stay silent)
			//   tick 4: {j1: 4} -> empty (timed out to 0, must emit)
			//   tick 5: observe tick 4's emission and cancel
			switch tick {
			case 1:
				seen[0] = rec.queueUpdates()
				fd.mu.Lock()
				fd.inFlight = map[string]int{"j1": 4}
				fd.mu.Unlock()
			case 2:
				seen[1] = rec.queueUpdates()
			case 3:
				seen[2] = rec.queueUpdates()
				fd.mu.Lock()
				fd.inFlight = nil
				fd.mu.Unlock()
			case 4:
				seen[3] = rec.queueUpdates()
			case 5:
				seen[4] = rec.queueUpdates()
				cancel()
			}
		},
	}

	app, err := New(cfg, nil,
		WithDownloader(fd),
		WithEventEmitter(rec),
		WithMetricsPushInterval(5*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	app.runMetricsPush(ctx)

	// Note: "metrics" fires BEFORE "queue_updated" within each tick, so
	// seen[k] holds the cumulative queue_updated count after tick k.
	if seen[1] != 0 {
		t.Errorf("after idle tick 1: queue_updated count = %d; want 0", seen[1])
	}
	if seen[2] != 1 {
		t.Errorf("after empty->{j1:4} tick 2: queue_updated count = %d; want 1", seen[2])
	}
	if seen[3] != 1 {
		t.Errorf("after steady {j1:4} tick 3: queue_updated count = %d; want 1 (no extra emit)", seen[3])
	}
	if seen[4] != 2 {
		t.Errorf("after {j1:4}->empty tick 4: queue_updated count = %d; want 2", seen[4])
	}
}
