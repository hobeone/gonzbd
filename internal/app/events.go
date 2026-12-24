package app

import (
	"context"
	"maps"
	"time"

	"github.com/hobeone/gonzbd/internal/downloader"
	"github.com/hobeone/gonzbd/internal/job"
)

// FileComplete is emitted when a file assembly is finished: the assembler
// finished the file on its writing handle, or verification finished it by path.
//
// Job is the instance the file was finished for: the owner the assembler
// reported, or the instance the verifier hydrated. The consumer acts on it
// only while it is the instance registered under its ID (#1056).
//
// It carries no CRC32. The whole-file CRC is derived from the file's written
// rows when the completion is consumed (Job.SettleFileCRC).
type FileComplete struct {
	Job     *job.Job
	FileIdx int
	// Resumed marks a completion the verifier produced at hydration rather
	// than one this process assembled. The hydration already settled the
	// file's CRC, peeked its archive for unwanted names and marked it
	// complete, so its consumer skips all three and needs no manifest. It is
	// not fed to DirectUnpack: an unpacker starts only from volume 1 of a live
	// download, and post-processing's normal unpack is the backstop. A file
	// the retry's verification finished is not peeked: that job is not
	// registered when installVerification runs.
	Resumed bool
	// FailMsg is the failure message of the archive peek that blocked the
	// job during the hydration that finished this file, naming the flagged
	// files, or "". It is job-level: every Resumed completion of that
	// hydration carries it, flagged file or not. Only enqueueResumedCompletion
	// sets it; the consumer passes it to fileOwedUnwantedFailure in place of a
	// peek of its own.
	FailMsg string
}

// JobComplete is emitted when enqueuePostProc hands a job to the
// post-processor: after a complete download, or after a failure (such as a
// storage fault or a hopeless verdict) handed it over before every file was
// assembled.
// The send does not block; it is dropped when the channel is full.
type JobComplete struct {
	JobID string
}

// PostProcComplete is emitted when post-processing finished.
type PostProcComplete struct {
	JobID string
}

// EventEmitter defines the interface for broadcasting real-time events.
type EventEmitter interface {
	Broadcast(event Event)
}

// Event represents a real-time notification sent to the UI.
type Event struct {
	Type          string                      `json:"event"`
	Speed         int64                       `json:"speed,omitempty"`
	Remaining     int64                       `json:"remaining,omitempty"`
	SpeedLimit    int64                       `json:"speed_limit"`
	BandwidthMax  int64                       `json:"bandwidth_max"`
	BandwidthPerc int                         `json:"bandwidth_perc"`
	NzoID         string                      `json:"nzo_id,omitempty"`
	Tool          string                      `json:"tool,omitempty"`
	Line          string                      `json:"line,omitempty"`
	Stage         string                      `json:"stage,omitempty"`
	Servers       []downloader.ServerSnapshot `json:"servers,omitempty"`
}

type dummyEmitter struct{}

func (d dummyEmitter) Broadcast(_ Event) {} //nocover: no-op interface stub

// emit broadcasts e through the currently-registered emitter. Because emitter
// is assigned strictly during New() and never mutated afterward, reading it
// requires no mutex synchronization. emitter is never nil — it is initialized
// to dummyEmitter by default.
func (app *Application) emit(e Event) {
	app.emitter.Broadcast(e)
}

func (app *Application) runMetricsPush(ctx context.Context) {
	interval := app.metricsPushInterval
	if interval <= 0 {
		interval = 1000 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var prevInFlight map[string]int
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			var remaining int64
			for _, row := range app.dispatcher.List() {
				remaining += row.RemainingBytes
			}
			app.mu.Lock()
			stats := app.downloaderStats
			app.mu.Unlock()
			// --- No lock held below this line ---
			var speed float64
			var limit int64
			var servers []downloader.ServerSnapshot
			var inFlight map[string]int
			if stats != nil {
				speed = stats.Speed()
				limit = stats.SpeedLimit()
				servers = stats.ServerStatus()
				inFlight = stats.InFlightArticles()
			}
			app.emit(Event{
				Type:          "metrics",
				Speed:         int64(speed),
				Remaining:     remaining,
				SpeedLimit:    limit,
				BandwidthMax:  app.bandwidthMax.Load(),
				BandwidthPerc: int(app.bandwidthPerc.Load()),
				Servers:       servers,
			})
			// Note: comparing 1s samples misses a zero-byte (all-error) burst
			// that both starts and finishes between two ticks while speed stays
			// 0 and no file completes; an HTTP poll caught inside that window
			// clears on the next queue event, user action, or reconnect.
			inFlightChanged := !maps.Equal(inFlight, prevInFlight)
			prevInFlight = inFlight
			if speed > 0 || inFlightChanged {
				app.emit(Event{Type: "queue_updated"})
			}
		}
	}
}
