// Package apitest provides test doubles and stubs for the api package.
package apitest

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/hobeone/gonzbd/internal/app"
	"github.com/hobeone/gonzbd/internal/config"
	"github.com/hobeone/gonzbd/internal/directunpack"
	"github.com/hobeone/gonzbd/internal/dispatch"
	"github.com/hobeone/gonzbd/internal/downloader"
	"github.com/hobeone/gonzbd/internal/history"
	"github.com/hobeone/gonzbd/internal/job"
)

// NopApp is a no-op implementation of the api.AppServices aggregate (and
// therefore of every api role interface it embeds).
// It is intended for use in tests (unit, integration, and UI) to eliminate
// duplicate mock definitions of the 20+-method interface.
//
//testdouble:allow shared test double for api.AppServices
type NopApp struct {
	Dispatcher         *dispatch.Dispatcher
	History            *history.Repository
	SpeedVal           float64
	ServerSnapshotsVal []downloader.ServerSnapshot
	// StallReasonsVal is what StallReasons reports, keyed by job ID.
	StallReasonsVal map[string]string
	// InFlightArticlesVal is what InFlightArticles reports, keyed by job ID.
	InFlightArticlesVal map[string]int
	// VerifyingJobsVal is what VerifyingJobs reports, keyed by job ID.
	VerifyingJobsVal map[string]bool
	// ReevaluatedVal counts ReevaluateStalls calls when non-nil, so a test can
	// assert the API asked for one rather than only that it did not crash.
	ReevaluatedVal *atomic.Int64
}

// ReloadDownloader is a stub.
func (n NopApp) ReloadDownloader([]config.Server) error { return nil }

// RetryHistoryJob is a stub.
func (n NopApp) RetryHistoryJob(context.Context, string) error { return nil }

// RenameJob forwards to Dispatcher.SetName when a Dispatcher is set, without
// the sanitising and uniquifying Application.RenameJob adds.
func (n NopApp) RenameJob(id, name string) (string, error) {
	if n.Dispatcher == nil {
		return name, nil
	}
	return name, n.Dispatcher.SetName(id, name)
}

// RetryHistoryJobAllowingUnwanted is a stub.
func (n NopApp) RetryHistoryJobAllowingUnwanted(context.Context, string) error { return nil }

// SetSpeedLimit is a stub.
func (n NopApp) SetSpeedLimit(int64) {}

// SetBandwidthMax is a stub.
func (n NopApp) SetBandwidthMax(int64) {}

// SetBandwidthPerc is a stub.
func (n NopApp) SetBandwidthPerc(int) {}

// SetDownloadDir is a stub.
func (n NopApp) SetDownloadDir(string) error { return nil }

// SetCompleteDir is a stub.
func (n NopApp) SetCompleteDir(string) {}

// PauseDownloads forwards to Dispatcher.Pause when a Dispatcher is set.
func (n NopApp) PauseDownloads() {
	if n.Dispatcher != nil {
		n.Dispatcher.Pause()
	}
}

// ResumeDownloads forwards to Dispatcher.Resume when a Dispatcher is set.
func (n NopApp) ResumeDownloads() {
	if n.Dispatcher != nil {
		n.Dispatcher.Resume()
	}
}

// DisconnectAll is a stub.
func (n NopApp) DisconnectAll() {}

// ReloadPostProcOptions is a stub.
func (n NopApp) ReloadPostProcOptions(config.PostProcConfig, string) {}

// ReloadDownloadOptions is a stub.
func (n NopApp) ReloadDownloadOptions(config.DownloadConfig) {}

// ReloadGeneralOptions is a stub.
func (n NopApp) ReloadGeneralOptions(config.GeneralConfig) {}

// UnblockServer is a stub.
func (n NopApp) UnblockServer(string) bool { return true }

// ReevaluateStalls records that the API asked for a stall re-evaluation, which
// is R19's "on user action" half.
func (n NopApp) ReevaluateStalls() {
	if n.ReevaluatedVal != nil {
		n.ReevaluatedVal.Add(1)
	}
}

// ServerStatus returns the configured mock server snapshots.
func (n NopApp) ServerStatus() []downloader.ServerSnapshot { return n.ServerSnapshotsVal }

// Speed returns the configured mock speed value.
func (n NopApp) Speed() float64 { return n.SpeedVal }

// AddJob forwards the job adding to the wired dispatcher if present.
func (n NopApp) AddJob(ctx context.Context, j *job.Job, hdr dispatch.Header, rawNZB []byte, force bool) error { //nocover: test double stub
	if n.Dispatcher != nil {
		for _, row := range n.Dispatcher.List() {
			if row.View.Outcome == job.OutcomeFailed || row.View.Outcome == job.OutcomeUnrecoverable {
				continue
			}
			if hdr.MD5 != "" && row.Header.MD5 == hdr.MD5 {
				if force {
					hdr.DuplicateReason = "Duplicate NZB (Forced)"
				} else {
					hdr.DuplicateReason = "Duplicate NZB"
					_ = j.SetIntent(job.IntentPause) //nolint:errcheck // IntentPause is declared and a job being added has no latched intent, SetIntent's two refusals
				}
				break
			}
		}
		// The registry refuses a name another job holds; production's AddJob
		// then takes the next ".N" suffix (claimJobName), and so does this.
		base := hdr.Name
		for i := 1; ; i++ {
			err := n.Dispatcher.Add(ctx, j, hdr)
			if !errors.Is(err, dispatch.ErrJobNameTaken) || i > 32 {
				return err
			}
			hdr.Name = fmt.Sprintf("%s.%d", base, i)
			if err := j.SetName(hdr.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

// RemoveJob forwards the job removal to the wired dispatcher if present.
func (n NopApp) RemoveJob(ctx context.Context, id string, deleteFiles bool) error { //nocover: test double stub
	if n.Dispatcher != nil {
		return n.Dispatcher.Remove(ctx, id)
	}
	return nil
}

// RemoveHistoryJob forwards the history job deletion to the wired repository if present.
func (n NopApp) RemoveHistoryJob(ctx context.Context, id string, deleteFiles bool) error {
	if n.History != nil {
		_, err := n.History.Delete(ctx, id)
		return err
	}
	return nil
}

// RemoveHistoryJobIf checks match against the entry before deleting from the
// wired repository.
func (n NopApp) RemoveHistoryJobIf(ctx context.Context, id string, deleteFiles bool, match func(*history.Entry) bool) error {
	if n.History != nil {
		if match != nil {
			entry, err := n.History.Get(ctx, id)
			if err != nil {
				return err
			}
			if !match(entry) {
				return app.ErrHistoryFilterMismatch
			}
		}
		_, err := n.History.Delete(ctx, id)
		return err
	}
	return nil
}

// MarkHistoryCompleted forwards to the wired repository if present.
func (n NopApp) MarkHistoryCompleted(ctx context.Context, id string) error {
	if n.History != nil {
		return n.History.MarkCompleted(ctx, id)
	}
	return nil
}

// DirectUnpackStatus is a stub.
func (n NopApp) DirectUnpackStatus(jobID string) (directunpack.Status, bool) {
	return directunpack.Status{}, false
}

// DirectUnpackStatuses is a stub.
func (n NopApp) DirectUnpackStatuses() map[string]directunpack.Status { //nocover: no-op interface stub
	return nil
}

// StallReasons returns the configured per-job stall reasons, so a
// test can drive the queue listing's stall_reason field without standing up a
// real application.
func (n NopApp) StallReasons() map[string]string {
	return n.StallReasonsVal
}

// StallReason returns one job's configured stall state, or the zero value.
func (n NopApp) StallReason(jobID string) app.StallInfo {
	return app.StallInfo{Reason: n.StallReasonsVal[jobID]}
}

// InFlightArticles returns the configured per-job in-flight article counts.
func (n NopApp) InFlightArticles() map[string]int {
	return n.InFlightArticlesVal
}

// VerifyingJobs returns the configured per-job active file-verification flags.
func (n NopApp) VerifyingJobs() map[string]bool {
	return n.VerifyingJobsVal
}

// BinaryVersionsInfo is a stub.
func (n NopApp) BinaryVersionsInfo() app.BinaryVersions { return app.BinaryVersions{} }

// DownloadDirFreeBytes is a stub.
func (n NopApp) DownloadDirFreeBytes(context.Context) (int64, error) { return 0, nil }

// TestDownloadDirWriteSpeedMBPerSec is a stub.
//
//testdouble:allow implements AppServices.TestDownloadDirWriteSpeedMBPerSec
func (n NopApp) TestDownloadDirWriteSpeedMBPerSec(context.Context) (float64, error) { return 0, nil }

// PingDB is a stub.
func (n NopApp) PingDB(context.Context) error { return nil }

// IsPipelineHealthy is a stub.
func (n NopApp) IsPipelineHealthy(context.Context) bool { return true }

// TestNNTPServer is a stub.
//
//testdouble:allow implements AppServices.TestNNTPServer
func (n NopApp) TestNNTPServer(context.Context, config.Server) (app.NNTPTestResult, error) {
	return app.NNTPTestResult{}, nil
}
