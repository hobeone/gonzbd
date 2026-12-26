// Package app wires the download pipeline: dispatcher → downloader, which
// fetches and decodes each article → pipeline → assembler. It owns the
// lifecycle of each subsystem (Start, Shutdown) and bridges between them via a
// pipeline goroutine that hands the downloader's decoded articles to the
// assembler for pwrite-based out-of-order assembly.
package app

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/hobeone/gonzbd/internal/assembler"
	"github.com/hobeone/gonzbd/internal/bpsmeter"
	"github.com/hobeone/gonzbd/internal/config"
	"github.com/hobeone/gonzbd/internal/constants"
	"github.com/hobeone/gonzbd/internal/directunpack"
	"github.com/hobeone/gonzbd/internal/dispatch"
	dispatchstore "github.com/hobeone/gonzbd/internal/dispatch/store"
	"github.com/hobeone/gonzbd/internal/downloader"
	"github.com/hobeone/gonzbd/internal/durability"
	"github.com/hobeone/gonzbd/internal/history"
	"github.com/hobeone/gonzbd/internal/job"
	"github.com/hobeone/gonzbd/internal/nntp"
	"github.com/hobeone/gonzbd/internal/notifier"
	"github.com/hobeone/gonzbd/internal/nzb"
	"github.com/hobeone/gonzbd/internal/par2"
	"github.com/hobeone/gonzbd/internal/postproc"
	"github.com/hobeone/gonzbd/internal/storagefault"
	"github.com/hobeone/gonzbd/internal/types"
	"github.com/hobeone/gonzbd/internal/unwanted"
)

// ErrAlreadyStarted is returned by Start on the second call to a live
// Application.
var ErrAlreadyStarted = errors.New("app: already started")

const (
	// closeHandlesTimeout bounds the pre-post-processing handle close, a
	// control message that has to reach the single assembler worker goroutine.
	closeHandlesTimeout = 5 * time.Second

	// reloadQuiesceTimeout bounds ReloadDownloader's wait for the assembler
	// to process what the old downloader produced.
	reloadQuiesceTimeout = 10 * time.Second

	// defaultRecordInterval is the recorder's flush cadence. A crash loses at
	// most this much of the record, which costs a re-fetch of those articles.
	defaultRecordInterval = 5 * time.Second

	defaultLowDiskRecheckInterval = 5 * time.Second

	// lowDiskProbeTimeout bounds each DiskProbe.FreeBytes call in
	// tryAutoResumeLowDisk. Separate from defaultLowDiskRecheckInterval so
	// overriding the polling cadence in tests does not shrink the statfs
	// deadline.
	lowDiskProbeTimeout = 5 * time.Second
)

type pauseReason string

const (
	pauseReasonNone    pauseReason = ""
	pauseReasonUser    pauseReason = "user"
	pauseReasonLowDisk pauseReason = "low_disk"
)

// Downloader defines the lifecycle and control interface for the Usenet
// article downloader.
type Downloader interface {
	Start(ctx context.Context) error
	Stop() error
	Completions() <-chan *downloader.ArticleResult
	SetSpeedLimit(bytesPerSec int64)
	SetDispatchOptions(maxArtTries, maxArtOpt int, topOnly bool, propagationDelay time.Duration)
	UnblockServer(name string) bool
	Pause()
	Resume()
	DisconnectAll()
}

// DownloaderStats defines the read-only observability interface for the downloader.
type DownloaderStats interface {
	Speed() float64
	SpeedLimit() int64
	ServerStatus() []downloader.ServerSnapshot
	InFlightArticles() map[string]int
}

// DiskProbe queries free disk space on a directory path.
type DiskProbe interface {
	FreeBytes(ctx context.Context, dir string) (int64, error)
}

var (
	_ Downloader      = (*downloader.Downloader)(nil)
	_ DownloaderStats = (*downloader.Downloader)(nil)
	_ DiskProbe       = (*assembler.DiskProbe)(nil)
)

// Application manages the download and post-processing pipeline.
type Application struct {
	version string
	log     *slog.Logger

	// binaryVersions is populated once in New() from the startup probe
	// and never mutated afterward — safe to read from any goroutine
	// without synchronization (same pattern as the immutable version field).
	binaryVersions BinaryVersions
	mu             sync.Mutex
	pauseReason    pauseReason
	lowDiskCancel  context.CancelFunc
	lowDiskWg      sync.WaitGroup
	// lowDiskWarned is set by handleLowDisk's first warning of a pause and
	// cleared by resumeLocked; guarded by mu.
	lowDiskWarned bool
	// reloadMu serializes ReloadDownloader calls end-to-end. It is separate
	// from mu (which ReloadDownloader holds only for its opening snapshot and
	// the closing start and downloader/downloaderStats swap) so concurrent reloads queue up instead of interleaving their
	// Stop/setCompletions/Quiesce/ClearEmittedForReload/Start sequences, which
	// would otherwise risk wiring app.downloader and app.pipeline's
	// completions source to two different downloader instances.
	reloadMu sync.Mutex
	config   *config.Config
	emitter  EventEmitter
	meter    *bpsmeter.Meter

	// dispatcher is set by New and read without a nil check. New is the one
	// constructor of an Application (TestApplicationLiterals_OnlyInNew).
	dispatcher      *dispatch.Dispatcher
	residency       *appResidency
	runner          *appRunner
	historyRepo     *history.Repository
	downloader      Downloader
	downloaderStats DownloaderStats
	assembler       *assembler.Assembler
	// diskProbe bounds DownloadDirFreeBytes' and low-disk auto-resume's statfs
	// calls to at most one outstanding probe per directory — independent from
	// assembler's own diskProbe, since checkDiskSpace and DownloadDirFreeBytes
	// are separate call paths against the same directory. See assembler.DiskProbe.
	diskProbe        DiskProbe
	postProcessor    *postproc.PostProcessor
	pipeline         *pipeline
	jobComplete      chan JobComplete
	postProcComplete chan PostProcComplete
	notifyDispatcher *notifier.Dispatcher

	internalFileComplete chan FileComplete
	onFileComplete       func(owner assembler.Owner, fileIdx int)
	// resumedInFlight counts enqueueResumedCompletion's fallback senders that
	// have not yet delivered or given up. Production code only writes it;
	// `git grep -n 'resumedInFlight[.]Load' -- '*.go'` finds 2 lines, both in
	// internal/app/loose_record_helpers_internal_test.go, the test helper that
	// waits for the senders to exit.
	resumedInFlight atomic.Int32

	// durable is the store that owns a job's per-job rows: job_files and
	// written_articles. Nil when there is no history database.
	durable durabilityStore

	// recorder is the one writer of the article record: it buffers what the
	// assembler wrote and flushes it every recordInterval, and commits
	// verification and untrust verdicts synchronously. Never nil; with no
	// history database it writes to a store that discards.
	recorder       *recorder
	recordInterval time.Duration

	// syncFile, when non-nil, replaces the assembler's fsync of a file's
	// writing handle. New hands it to the assembler as Options.SyncFile, so a
	// test sets it through an option to New; production leaves it nil and the
	// assembler fsyncs the handle itself.
	syncFile func(*os.File) error

	// stallMu guards stalls. It is never held across I/O.
	stallMu sync.Mutex
	stalls  map[string]*stallRecord

	// transitions admits one actor at a time to a job ID's state; see
	// jobTransitions for who takes it. Its zero value is ready to use.
	transitions jobTransitions

	// postProcAdmissions admits at most one post-processing run of a job
	// instance; see enqueuePostProc. Its zero value is ready to use.
	postProcAdmissions postProcAdmissions

	// stallKick carries R19's "on user action" re-evaluation request from an
	// HTTP handler to the stall loop. Buffered and sent to non-blockingly: an
	// HTTP handler must never wait on that loop.
	stallKick chan struct{}

	// stallRecheckInterval is R19's interval cadence. A field rather than the
	// constant directly so a test can drive the ticker arm of runStallRecheck's
	// select without waiting 30 seconds.
	stallRecheckInterval   time.Duration
	lowDiskRecheckInterval time.Duration

	// maxPenalty overrides the maximum server penalty duration for tests.
	maxPenalty time.Duration

	wg     sync.WaitGroup
	ctx    context.Context //nolint:containedctx // ctx is the app's lifecycle context, stored by design
	cancel context.CancelFunc

	// starting is Start's entry gate, CAS'd true before app.ctx/app.cancel
	// exist, so a second Start call fails fast without ever leaking a context.
	starting atomic.Bool

	// started is true only once app.ctx/app.cancel are assigned; Shutdown
	// gates on it and then calls app.cancel().
	started atomic.Bool
	stopped atomic.Bool

	// stopping is set at the top of Shutdown, BEFORE any of its steps run.
	//
	// Among its readers, it feeds Application.stall's refusal to park a job
	// while the process is stopping; stall is the body of both Stall and
	// parkVerifyFault. Shutdown cancels app.ctx in joinAndStop, after the assembler
	// has stopped, so a fault raised while stopping the workers
	// would otherwise pause a job, and the pause would be persisted while the
	// stall list that re-evaluates it dies with the process.
	stopping atomic.Bool

	// postProcStopHook, when non-nil, overrides postProcessor.Stop during Shutdown.
	postProcStopHook func() error

	// removeJobHook, when non-nil, runs in RemoveJob just before
	// dispatcher.Remove, where the tick can evict the job RemoveJob has just
	// cancelled. Same discipline as syncFile.
	removeJobHook func(id string)

	// removeCancelGapHook, when non-nil, runs in RemoveJob between its
	// dispatcher cancel and its post-processing cancel, where a job the runner
	// is still handing over can reach the post-processor. Same discipline as
	// syncFile.
	removeCancelGapHook func(id string)

	// removeAbortGapHook, when non-nil, runs in RemoveJob right after its
	// duOrch.abortJob, before its dispatcher cancel, where a completion can
	// still reach the DirectUnpack orchestrator. Same discipline as
	// syncFile.
	removeAbortGapHook func(id string)

	// directUnpackWaitEndHook, when non-nil, runs in enqueuePostProc's
	// DirectUnpack-wait goroutine right after its wait step ends (endStep).
	// It runs from that same goroutine, after the awaitDirectUnpackOrAbort
	// call that precedes endStep, so a test reading the DirectUnpacker's own
	// state from inside the hook observes the two in the order this
	// goroutine actually executed them — no race against another goroutine's
	// unrelated work, unlike a hook that fires from RemoveJob's caller. Same
	// discipline as syncFile.
	directUnpackWaitEndHook func(id string)

	// directUnpackCollectHook, when non-nil, runs in enqueuePostProc right
	// before its collect of the job's DirectUnpacker, after its read of
	// whether the job's download finished, where a completion of the job's
	// last file can land. Same discipline as syncFile.
	directUnpackCollectHook func(id string)

	// finalizeHook, when non-nil, runs in jobFinalizer.finalize once the
	// post-processor has let the job go and before its admission ends. Same
	// discipline as syncFile.
	finalizeHook func(*postproc.Job)

	// retryClaimedHook, when non-nil, runs in retryHistoryJob once it holds
	// the job's transition lock and before it reads anything, where a
	// finalizer of the ID can start without that lock. Same discipline as
	// syncFile.
	retryClaimedHook func(id string)

	// retryRegisteringHook, when non-nil, runs in retryHistoryJob after its
	// last finalizing check and before dispatcher.Add registers the rebuilt
	// job. Same discipline as syncFile.
	retryRegisteringHook func(id string)

	// jobNameChosenHook, when non-nil, runs in claimJobName after a name is
	// chosen and before the registry is asked to take it. Same discipline as
	// syncFile.
	jobNameChosenHook func(name string)

	// nzbBackupChosenHook, when non-nil, runs in writeNZBBackup after a backup
	// name is chosen and before the file is published under it. Same
	// discipline as syncFile.
	nzbBackupChosenHook func(name string)

	// startedTransitionHook, when non-nil, runs in Start right after started
	// flips true. Same discipline as syncFile.
	startedTransitionHook func()

	// reloadBeforeStartHook, when non-nil, runs in ReloadDownloader after the
	// pause decision and before the new downloader's Start, with app.mu held.
	// Same discipline as syncFile.
	reloadBeforeStartHook func(newDownloader *downloader.Downloader)

	// downloadReportedHook, when non-nil, runs in completeFinalizedFile right
	// after the report that the job's download finished, where the tick can
	// already have launched the job's post-processing. Same discipline as
	// syncFile.
	downloadReportedHook func(id string)

	// peekedHook, when non-nil, runs in completeFinalizedFile right after the
	// archive peek and before the file is marked complete. Same discipline as
	// syncFile.
	peekedHook func()

	// residentCheckedHook, when non-nil, runs in completeFinalizedFile right
	// after the residency check and before the file is marked complete. Same
	// discipline as syncFile.
	residentCheckedHook func(j *job.Job)

	// assessHook, when non-nil, runs in runAssess once the worker has resolved
	// its job and before it assesses it, where the worker is live at
	// Assessing. Same discipline as syncFile.
	assessHook func(id string)

	// closeJobHandlesHook, when non-nil, overrides assembler.CloseJobHandles in
	// enqueuePostProc. It exists because no seam reaches a started
	// assembler's open file to fault its close. Same discipline as
	// syncFile.
	closeJobHandlesHook func(ctx context.Context, jobID string) error

	// writeFaultRoutedHook, when non-nil, runs in handleWriteFault's
	// goroutine before it stalls or fails the job it resolved. Same
	// discipline as syncFile.
	writeFaultRoutedHook func(j *job.Job)

	// dupAfterHistorySearchHook, when non-nil, runs in detectDuplicateNZB
	// after the history search completes and before scanning the queue snapshot.
	dupAfterHistorySearchHook func()

	shutdownStepTimeout time.Duration
	closeHandlesTimeout time.Duration
	metricsPushInterval time.Duration

	bandwidthMax  atomic.Int64 // configured bandwidth ceiling in bytes/sec
	bandwidthPerc atomic.Int32 // configured bandwidth percentage (1-100)

	// speedLimit is the rate cap in bytes per second, 0 for unlimited, that
	// newDownloaderLocked gives each downloader it builds. Guarded by mu. New
	// seeds it from config.DownloadConfig.SpeedLimit and SetSpeedLimit
	// replaces it, so a reload keeps the limit last in force:
	// `git grep -n 'app[.]speedLimit = ' -- '*.go' ':!*_test.go'` finds 2 lines.
	speedLimit int64

	customStages []postproc.Stage
	stages       builtStages
	// probe holds the external-tool detection results captured once in New().
	// Immutable after construction. ReloadPostProcOptions reads it to carry the
	// construction-only option fields (unrar HasProblem and version, par2 Caps) forward
	// through the whole-struct stage Apply on reload. Zero value on the
	// customStages branch, where the concrete stages are nil and Apply is skipped.
	probe binaryProbe

	// duOrch owns the in-flight DirectUnpackers and their concurrency counter
	// under its own mutex (see directUnpackOrchestrator). Constructed in New().
	duOrch *directUnpackOrchestrator

	// finalizer handles the queue→history transition when a job finishes
	// post-processing (see jobFinalizer). Constructed in New().
	finalizer *jobFinalizer

	// lastHeartbeat stores the unix timestamp of the last active pipeline/download event.
	lastHeartbeat atomic.Int64
}

// SetNotifier injects a notification dispatcher for lifecycle events.
func (app *Application) SetNotifier(d *notifier.Dispatcher) {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.notifyDispatcher = d
}

// New constructs an Application from cfg.
func New(cfg *config.Config, repo *history.Repository, opts ...func(*Application)) (*Application, error) {
	snap := cfg.Snapshot()
	gen := &snap.General
	dl := snap.Downloads
	dlDir := gen.DownloadDir
	completeDir := gen.CompleteDir
	adminDir := gen.AdminDir
	minFreeBytes := int64(dl.MinFreeSpace)
	maxActiveJobs := dl.MaxActiveJobs
	maxComputeSlots := dl.MaxComputeSlots
	sanitize := dl.SanitizeOptions()
	servers, err := snap.CheckedServers()
	if err != nil {
		return nil, fmt.Errorf("app: %w", err)
	}

	if dlDir == "" {
		return nil, errors.New("app: DownloadDir is required")
	}
	if completeDir == "" {
		return nil, errors.New("app: CompleteDir is required")
	}

	app := &Application{
		config:               cfg,
		historyRepo:          repo,
		emitter:              dummyEmitter{},
		internalFileComplete: make(chan FileComplete, 128),
		jobComplete:          make(chan JobComplete, 8),
		postProcComplete:     make(chan PostProcComplete, 8),
		ctx:                  context.Background(),
	}
	app.duOrch = newDirectUnpackOrchestrator(app)
	app.finalizer = newJobFinalizer(app)
	app.stalls = make(map[string]*stallRecord)
	app.stallKick = make(chan struct{}, 1)
	app.stallRecheckInterval = stallRecheckInterval
	app.recordInterval = defaultRecordInterval
	app.lowDiskRecheckInterval = defaultLowDiskRecheckInterval
	app.shutdownStepTimeout = 15 * time.Second
	app.closeHandlesTimeout = closeHandlesTimeout
	app.metricsPushInterval = 1000 * time.Millisecond
	for _, o := range opts {
		o(app)
	}
	if app.log == nil {
		app.log = slog.Default().With("component", "app")
	}
	log := app.log

	app.meter = bpsmeter.NewMeter(10*time.Second, time.Now)
	if state, err := bpsmeter.LoadState(app.meterStatePath()); err == nil {
		app.meter.Restore(state)
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Warn("load bpsmeter state", "err", err)
	}

	var dispatchStore dispatch.Store = nopDispatchStore{}
	var durStore *durability.Store
	var recStore recordStore = nopRecordStore{}
	var reader recordReader
	if repo != nil && repo.DB() != nil {
		dispatchStore = dispatchstore.New(repo.DB(), log)
		// repo.Path() is the one owner of this value (Standing Design Rule
		// 2): it reports the path history.Open was actually given, in
		// cmd/gonzbd/main.go. Re-deriving it here from adminDir would be a
		// second, independent computation of the same fact — and the two
		// disagreeing is exactly what used to make a commit-failure stall
		// name the wrong file.
		durStore = durability.NewStore(repo.DB())
		app.durable = durStore
		recStore = durStore
		reader = durStore
	}
	app.recorder = newRecorder(recStore, app.lookupCurrent, app.queuedJobs, log)
	mdir := manifestDir(adminDir)
	app.residency = newAppResidency(app.lookupJob, mdir, reader, log)
	app.residency.commit = func(ctx context.Context, j *job.Job, v []durability.FileVerdict) error {
		return app.recorder.apply(ctx, j, v)
	}
	app.residency.finished = app.enqueueResumedCompletion
	app.residency.peek = app.peekResumedFile
	app.residency.parked = app.parkVerifyFault
	app.residency.onVerifyChange = func() {
		app.emit(Event{Type: "queue_updated"})
	}
	app.runner = newAppRunner(app)
	app.dispatcher = dispatch.New(
		maxActiveJobs, // config.Validate refuses a value below 1
		maxComputeSlots,
		time.Second,
		time.Now,
		&appWorkers{app: app},
		app.residency,
		dispatchStore,
		app.runner,
	)
	app.runner.report = app.dispatcher

	// Probe sparse file support on the download directory. Out-of-order
	// WriteAt calls rely on sparse-capable filesystems.
	if supported, msg := assembler.CheckSparseSupport(dlDir); !supported {
		log.Warn(msg)
	} else {
		log.Info(msg)
	}

	dl = app.config.GetDownloads()
	app.bandwidthMax.Store(int64(dl.BandwidthMax))
	app.bandwidthPerc.Store(int32(dl.EffectiveBandwidthPerc())) //nolint:gosec // G115: EffectiveBandwidthPerc is 1-100
	app.speedLimit = dl.SpeedLimit()
	if app.downloader == nil {
		realDL := app.newDownloaderLocked(servers, app.buildDownloaderOptions())
		app.downloader = realDL
		app.downloaderStats = realDL
	} else {
		// A downloader WithDownloader injected runs at the limit a built one
		// would.
		app.downloader.SetSpeedLimit(app.speedLimit)
	}

	p := &pipeline{
		log:         log.With("component", "pipeline"),
		dispatcher:  app.dispatcher,
		completions: app.downloader.Completions(),
		downloadDir: dlDir,
		sanitize:    sanitize,
		onHeartbeat: app.RecordHeartbeat,
		onJobHopeless: func(jobID string) {
			app.finalizeHopeless(jobID, hopelessEarlyAbort)
		},
		markDirty: app.markFileDirty,
		handedOff: app.postProcAdmissions.has,
		updateCh:  make(chan completionSwap, 1),
		fileInfo:  make(map[fileKey]fileEntry),
	}
	app.pipeline = p
	app.residency.locate = p.jobFileLocation

	stageList := app.customStages
	if stageList == nil {
		probe := probeBinaries(app.ctx, cfg, log)
		app.binaryVersions = BinaryVersions{
			Par2Version:   probe.Par2Caps.Version,
			UnrarVersion:  probe.UnrarInfo.VersionStr,
			SevenzVersion: probe.SevenzInfo.Version,
		}
		built, err := buildStages(cfg, app.version, log, probe)
		if err != nil {
			return nil, err
		}
		stageList = built.Stages
		app.stages = built
		app.probe = probe
	}
	// else: app.customStages was supplied via WithPostProcStages, so
	// app.stages is left as the zero builtStages{} (all-nil pointers) —
	// behaviourally identical to the pre-refactor nil stage-pointer fields.
	pp := postproc.New(postproc.Options{
		Stages: stageList,
		OnOutput: func(jobID, tool, line string) {
			app.emit(Event{
				Type:  "postproc_output",
				NzoID: jobID,
				Tool:  tool,
				Line:  line,
			})
		},
		OnJobDone:      app.finalizer.finalize,
		OnJobCancelled: app.finalizer.cancelled,
		Logger:         log,
	})
	app.postProcessor = pp

	onFileComplete := func(owner assembler.Owner, fileIdx int) {
		fc := FileComplete{Job: instanceOf(owner), FileIdx: fileIdx}
		select {
		case app.internalFileComplete <- fc:
		default:
			// Channel full — spawn goroutine on app.wg to ensure delivery.
			// Ordering constraint: this is safe w.r.t. wg.Add-during-Wait only because OnFileComplete
			// runs on the assembler worker, which Shutdown stops (stopWorkers) before joinAndStop's app.wg.Wait().
			//
			// Blocking the worker instead would stall every job's writes on
			// this consumer.
			app.wg.Go(func() {
				app.internalFileComplete <- fc
			})
		}
	}
	app.onFileComplete = onFileComplete

	// The assembler is given no SUCCESS ack callback: an article is resolved
	// as downloaded by OnArticleWritten, after its write returned nil, through
	// the recorder, which buffers its row first. OnArticleRejected reports an
	// article the assembler refused, which handleArticleRejected fails;
	// ordinary permanent failures still go to Job.MarkArticleFailed from the
	// pipeline. OnFileUntrusted reports a file whose fsync failed, which
	// handleFileUntrusted returns to Outstanding in memory and in SQLite.
	asm := assembler.New(assembler.Options{
		FileInfo:            p.resolveForWrite,
		MinFreeBytes:        minFreeBytes,
		OnLowDisk:           app.handleLowDisk,
		OnWriteFault:        app.handleWriteFault,
		OnArticlesUnwritten: app.handleArticlesUnwritten,
		OnArticleRejected:   app.handleArticleRejected,
		OnArticleWritten:    app.handleArticleWritten,
		OnFileUntrusted:     app.handleFileUntrusted,
		OnFileComplete:      onFileComplete,
		SyncFile:            app.syncFile,
	}, log)
	app.assembler = asm
	p.assembler = asm
	if app.diskProbe == nil {
		app.diskProbe = assembler.NewDiskProbe(assembler.DefaultDiskProbeTTL)
	}
	app.RecordHeartbeat()

	return app, nil
}

// WithDiskProbe overrides the free-space probe used by DownloadDirFreeBytes
// and low-disk auto-resume.
func WithDiskProbe(p DiskProbe) func(*Application) {
	return func(a *Application) { a.diskProbe = p }
}

// WithLowDiskRecheckInterval overrides the low-disk auto-resume polling cadence.
func WithLowDiskRecheckInterval(d time.Duration) func(*Application) {
	return func(a *Application) { a.lowDiskRecheckInterval = d }
}

// WithStallRecheckInterval overrides R19's re-evaluation cadence.
func WithStallRecheckInterval(d time.Duration) func(*Application) {
	return func(a *Application) { a.stallRecheckInterval = d }
}

// WithRecordInterval overrides how often the recorder flushes written
// articles and file state to the database. It is for tests only: the external
// package app_test sets it (app_test.go, scenario_checkpoint_test.go,
// scenario_durability_test.go), and production keeps the default.
func WithRecordInterval(d time.Duration) func(*Application) {
	return func(a *Application) { a.recordInterval = d }
}

// WithShutdownStepTimeout overrides the per-step shutdown timeout for tests.
func WithShutdownStepTimeout(d time.Duration) func(*Application) {
	return func(a *Application) { a.shutdownStepTimeout = d }
}

// WithCloseHandlesTimeout overrides the handle close timeout before post-processing for tests.
func WithCloseHandlesTimeout(d time.Duration) func(*Application) {
	return func(a *Application) { a.closeHandlesTimeout = d }
}

// WithMetricsPushInterval overrides the interval at which metrics are pushed to the emitter.
func WithMetricsPushInterval(d time.Duration) func(*Application) {
	return func(a *Application) { a.metricsPushInterval = d }
}

// WithMaxPenalty overrides the maximum server penalty duration for tests.
func WithMaxPenalty(d time.Duration) func(*Application) {
	return func(a *Application) { a.maxPenalty = d }
}

func uniqueName(base string, exists func(string) bool) string {
	name := base
	for i := 1; exists(name); i++ {
		name = fmt.Sprintf("%s.%d", base, i)
	}
	return name
}

// Speed returns the current aggregate download speed in bytes/sec, or 0
// when downloading is idle or the downloader stats interface has not been wired yet.
func (app *Application) Speed() float64 {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.downloaderStats == nil {
		return 0
	}
	return app.downloaderStats.Speed()
}

// detectDuplicateNZB checks whether the job's MD5 already exists in the
// active queue (excluding OutcomeFailed/OutcomeUnrecoverable attempts and
// settled rows whose own ID already has a Failed history entry) or in a
// non-Failed entry in the history DB. Originals still in post-processing
// count as active until they settle and are filed Failed. filename is used
// only for logging.
//
// Accepted window: while an automatic held-volume par2 retry is running
// verifyRetry before re-registering, the job's only record is its Failed
// history entry, so an identical NZB added in that window downloads in a
// separate directory.
//
// Returns whether it's a duplicate and the DuplicateReason string AddJob should
// attach to the job (empty if not a duplicate). Split out of AddJob to isolate
// the duplicate-detection branching from queue insertion (OPT-9).
func (app *Application) detectDuplicateNZB(ctx context.Context, md5, filename string, force bool) (isDuplicate bool, duplicateReason string) {
	dupReason := ""
	// Snapshot before the history search: the finalizer files history first
	// and removes the queue row second, so this order cannot miss a finishing
	// job.
	var rows []dispatch.Row
	if md5 != "" {
		rows = app.dispatcher.List()
	}
	var failedHistoryIDs map[string]bool
	if app.historyRepo != nil && md5 != "" {
		results, err := app.historyRepo.Search(ctx, history.SearchOptions{MD5Sum: md5})
		if err != nil {
			app.log.Warn("duplicate probe: history search failed", "md5", md5, "err", err)
		} else {
			for _, entry := range results {
				if entry.Status == string(constants.StatusFailed) {
					if failedHistoryIDs == nil {
						failedHistoryIDs = make(map[string]bool)
					}
					failedHistoryIDs[entry.NzoID] = true
					continue
				}
				isDuplicate = true
				dupReason = fmt.Sprintf("found in history DB (MD5: %q)", entry.NzoID)
				break
			}
		}
	}
	if app.dupAfterHistorySearchHook != nil {
		app.dupAfterHistorySearchHook()
	}
	if !isDuplicate && md5 != "" {
		for _, row := range rows {
			if row.View.Outcome == job.OutcomeFailed || row.View.Outcome == job.OutcomeUnrecoverable {
				continue
			}
			if row.View.Outcome.IsSettled() && failedHistoryIDs[row.ID] {
				continue
			}
			if row.Header.MD5 != "" && row.Header.MD5 == md5 {
				isDuplicate = true
				dupReason = "found in active queue (MD5)"
				break
			}
		}
	}
	if !isDuplicate {
		return false, ""
	}
	app.log.Info("duplicate NZB detected", "filename", filename, "md5", md5, "reason", dupReason, "forced", force)
	if !force {
		return true, "Duplicate NZB"
	}
	return true, "Duplicate NZB (Forced)"
}

// AddJob validates, deduplicates, and enqueues a new download job. If force
// is false and a duplicate is detected, the job is added in a paused state.
//
// It also runs the unwanted-extension check (screenUnwanted), before
// anything is written. A job the check pauses is added paused. A job it
// fails is added paused, with its NZB backup when the caller supplied one,
// and then handed straight to
// post-processing with the failure message, which skips every stage and
// files it in history as Failed: the same route every other terminal
// failure takes, so the entry is retryable like any other. An error
// evaluating the check refuses the job.
func (app *Application) AddJob(ctx context.Context, j *job.Job, hdr dispatch.Header, rawNZB []byte, force bool) error {
	unwantedFail, err := app.screenUnwanted(j, &hdr, false, false)
	if err != nil {
		return fmt.Errorf("app: %w", err)
	}

	adminDir := app.config.GetGeneral().AdminDir
	nzbDir := filepath.Join(adminDir, "nzb")
	if err := os.MkdirAll(nzbDir, 0o750); err != nil {
		return fmt.Errorf("app: mkdir admin nzb: %w", err)
	}

	isDuplicate, dupReason := app.detectDuplicateNZB(ctx, hdr.MD5, hdr.Filename, force)
	if isDuplicate {
		if !force {
			_ = j.SetIntent(job.IntentPause) //nolint:errcheck // IntentPause is declared, and a cancel latched first rightly wins over this pause
		}
		// Its own field rather than appended to IngestAnomaly: BuildIngestJob
		// may already have set that field, and a job can be both a duplicate
		// and malformed. Two single-owner fields can't clobber each other the
		// way one shared string could.
		hdr.DuplicateReason = dupReason
	}

	// The name is chosen at the Add below, where the registry can refuse one
	// another job took meanwhile; nothing written before it depends on the name.
	snap := app.config.Snapshot()
	baseName := hdr.Name

	// Everything from here on writes something the job owns — NZB backup,
	// manifest, job_files rows — and until the job reaches dispatch_jobs only
	// the startup sweep would reclaim the last two, and nothing the first. So
	// every failure between here and admitted must take its own artifacts with
	// it, not just the Add that happens to be last.
	admitted := false
	defer func() {
		if !admitted {
			app.discardUnaddedJobArtifacts(ctx, j.ID(), hdr.NZBBackup)
		}
	}()

	if hdr.Filename != "" && len(rawNZB) > 0 {
		name, err := writeNZBBackup(nzbDir, hdr.Filename, rawNZB, app.nzbBackupChosenHook)
		if err != nil {
			app.log.Warn("failed to write gzipped NZB backup; job will not be retryable "+
				"(admin_dir must be on a filesystem that supports hard links)",
				"filename", hdr.Filename, "err", err)
		} else {
			hdr.NZBBackup = name
		}
	}

	if err := writeJobManifest(adminDir, j); err != nil {
		return fmt.Errorf("app: %w", err)
	}

	// Seed before handing the job to the dispatcher, the same order
	// RetryHistoryJob uses. The reason is the error path: registering first
	// means a failed seed returns an error to the caller while the job is
	// already in the dispatcher and downloading, with no job_files rows for the
	// recorder to update — ApplyRecord writes no written_articles row for a job
	// without one — so the attempt runs unrecorded and reports as a failure to
	// add.
	if app.durable != nil {
		if err := seedJobFiles(ctx, app.durable, j); err != nil {
			return err
		}
	}
	if _, err := app.claimJobName(snap, baseName, func(name string) error {
		hdr.Name = name
		if err := j.SetName(name); err != nil {
			return err
		}
		addCtx, addCancel := context.WithTimeout(context.WithoutCancel(ctx), addPersistTimeout)
		defer addCancel()
		return app.dispatcher.Add(addCtx, j, hdr)
	}); err != nil {
		return fmt.Errorf("app: add to dispatcher: %w", err)
	}
	admitted = true
	app.emit(Event{Type: "queue_updated"})
	app.log.Info("job added", "name", hdr.Name, "id", j.ID())
	if unwantedFail != "" {
		app.maybeFinalizeJob(j, unwantedFail)
	}
	return nil
}

// discardUnaddedJobArtifacts removes the trail of a job whose Dispatcher.Add
// failed: its NZB backup, and through reclaim its manifest and the job_files
// rows Admit seeded. Best effort and logged rather than returned — the caller
// is already returning the error that matters, and a failure here leaves a
// leak for the startup sweep, not a wrong answer.
func (app *Application) discardUnaddedJobArtifacts(ctx context.Context, jobID, nzbBackup string) {
	if nzbBackup != "" {
		app.removeNZBBackupIn(filepath.Join(app.config.GetGeneral().AdminDir, "nzb"), jobID, nzbBackup)
	}
	// Bounded: an unbounded context would let SQLite lock contention hang the
	// AddJob that is already failing.
	delCtx, delCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer delCancel()
	app.reclaim(delCtx, jobID)
}

// removeNZBBackupIn deletes one job's NZB backup from dir, confined the way
// removeManifestIn is: the name is resolved against an open handle on dir, so
// it cannot name anything outside it. filepath.Base alone does not settle
// that — Base("..") is "..", which names dir's parent.
//
// It is the only place that unlinks a backup, which is what makes the
// confinement hold for both provenances rather than for whichever caller
// someone remembered: `git grep -n 'app\.removeNZBBackupIn(' -- 'internal/app/*.go' ':!*_test.go'` returns 2 lines.
// discardUnaddedJobArtifacts passes a name the daemon just minted in
// writeNZBBackup; deleteHistoryEntries passes one read back out of a history
// row. Only the second is untrusted, and having one owner means that does not
// have to be re-decided per call site.
func (app *Application) removeNZBBackupIn(dir, jobID, nzbBackup string) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		if !os.IsNotExist(err) {
			app.log.Warn("failed to open the NZB backup directory",
				"job", jobID, "dir", dir, "err", err)
		}
		return
	}
	defer func() { _ = root.Close() }()
	name := filepath.Base(nzbBackup)
	if err := root.Remove(name); err != nil && !os.IsNotExist(err) {
		app.log.Warn("failed to remove NZB backup",
			"job", jobID, "backup", name, "err", err)
	}
}

// addPersistTimeout bounds the detached context AddJob and RetryHistoryJob hand
// to Dispatcher.Add once on-disk artifacts (NZB backup, manifest, job_files)
// have already been committed. Two SQLite busy_timeout windows (2 * 5s, see
// internal/history/db.go): Add's Save serializes on d.storeMu behind an
// in-flight tick Save before its own busy_timeout begins.
const addPersistTimeout = 10 * time.Second

// seedJobFiles seeds a job's job_files rows through the durability store from
// the job's file table and per-file fetch policy, translating them to the
// store's plain types. It refuses a job with no file table rather than
// seeding zero rows: a job without a table would run with no rows for the
// recorder to update. See durability.Store.Admit for why the seed must exist
// before the recorder's first write, and why it is one transaction.
func seedJobFiles(ctx context.Context, st durabilityStore, j *job.Job) error {
	ft := j.Files()
	if ft == nil {
		return fmt.Errorf("app: seed job_files for %s: job has no file table", j.ID())
	}
	specs := ft.Specs()
	files := make([]durability.AdmitFile, len(specs))
	for i, s := range specs {
		files[i] = durability.AdmitFile{
			Subject:      s.Subject,
			Bytes:        s.Bytes,
			ArticleCount: s.ArticleCount,
			FetchPolicy:  uint8(j.FileFetchPolicy(i)),
		}
	}
	return st.Admit(ctx, j.ID(), files)
}

// RemoveJob cancels and removes a job from the queue.
//
// deleteFiles says what happens to the bytes already on disk, and it governs
// every one of them: the whole-directory sweep at the end AND the assembler's
// per-file unlink of whatever it still holds open. Before #433 it gated only
// the sweep, so a caller asking to keep the job's data still lost the file
// that was mid-write — the one nothing else holds a copy of.
//
// What deleteFiles=false leaves behind is a partial: files preallocated to
// their expected size with holes where articles never arrived, in a directory
// nothing will reclaim, with no manifest or durable-run record left to
// interpret them (reclaim takes both, below). That is the meaning of
// asking to keep a removed job's bytes — the caller wanted the data, not a
// resumable job.
//
// It waits while another actor holds the job. If ctx ends during that wait it
// returns ctx's error before acting on anything; a job no one holds is taken
// even on an ended ctx.
func (app *Application) RemoveJob(ctx context.Context, id string, deleteFiles bool) error {
	claim, err := app.transitions.acquire(ctx, id)
	if err != nil {
		return fmt.Errorf("app: remove job %s: %w", id, err)
	}
	defer claim.release()
	j, ok := app.dispatcher.Job(id)
	if !ok {
		// The job left the queue before this call, and its rows and manifest
		// can still be here: a Remove that failed leaves the job registered
		// and cancelled, and the next tick evicts it, with no concurrency
		// needed. Reclaim before reporting, because the rule keeps whatever
		// something still reaches and this is the one call that asks.
		delCtx, delCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		app.reclaim(delCtx, id)
		delCancel()
		return fmt.Errorf("job %q not found", id)
	}
	// Before anything is torn down, so a finalizer of this instance that
	// could not wait for the lock still sees it (jobFinalizer.persistAndCommit).
	app.transitions.markRemoved(j)
	name := j.Name()

	// Abort any active DirectUnpacker for this job before removing files.
	// After markRemoved, so a completion landing after this abort starts no
	// new unpacker (directUnpackOrchestrator.maybeStart).
	app.duOrch.abortJob(id)
	if app.removeAbortGapHook != nil {
		app.removeAbortGapHook(id)
	}
	// After markRemoved, so an enqueue that has not yet handed the job over
	// refuses it. It returns once a DirectUnpack wait duOrch.abortJob could not
	// reach has aborted its unpacker, before any file below is deleted, and
	// once a hand-over that had already begun has queued the job for the
	// post-processing cancel below (postProcAdmissions).
	app.postProcAdmissions.withdraw(j)

	// The dispatcher cancel comes first. Its abort releases the launch claim
	// of a running job the post-processor does not hold, and leaves one it
	// holds to post-processing's release. The post-processing cancel follows,
	// before any file is removed. It is what stops a job the runner handed
	// over after that abort looked: the abort released that job's claim, so
	// dispatcher.Remove does not wait for its stage to return. The other
	// order let such a job run its whole pipeline uncancelled while
	// dispatcher.Remove waited on a claim nothing released until it ended.
	// A failed cancel is not returned: dispatcher.Remove below cancels again
	// and returns that refusal, after the post-processing cancel has run.
	warnUnlessGone(app.log, "remove: cancelling the job failed", id, app.dispatcher.Cancel(id))
	if app.removeCancelGapHook != nil {
		app.removeCancelGapHook(id)
	}
	app.postProcessor.CancelJob(j)
	if app.removeJobHook != nil {
		app.removeJobHook(id)
	}
	removeCtx, removeCancel := context.WithTimeout(ctx, 30*time.Second)
	rmErr := app.dispatcher.Remove(removeCtx, id)
	removeCancel()
	// ErrNotFound means someone else took the row between Job and Remove: the
	// tick evicts a cancelled job that never ran, which the Cancel above makes
	// of a queued one (E8), and a finalize files a job that completed. The row
	// is all they took. The cleanup below is this call's own — and deleteFiles
	// is a request no one else carries — so the removal continues rather than
	// reporting, and the rule decides the rows either way.
	if rmErr != nil && !errors.Is(rmErr, dispatch.ErrNotFound) {
		// The job stays registered and cancelled. The mark stays: a hand-over
		// of this instance is refused (beginHandOver) and a finalizer of it
		// files nothing and takes none of its by-ID steps (persistAndCommit),
		// so no teardown of this instance can act on a retry registered under
		// the ID once the tick has evicted it. The cost is that this instance
		// is never filed in history. A later RemoveJob of it proceeds as this
		// one would have.
		return rmErr
	}

	// Past dispatcher.Remove the job is gone from dispatch_jobs, and every
	// step below is cleanup that nothing else will ever perform. None of it
	// may be abandoned because the CALLER's context ended: api/queue.go passes
	// r.Context() into RemoveJob, so that context ends when a client closes a
	// browser tab. It needs no crash — a large job's removal spends real time
	// here, waiting on the assembler to close its file handles.
	//
	// Detached from ctx rather than from app.ctx, unlike
	// jobFinalizer.persistAndCommit, which applies the same detachment to the
	// same delete. Both express "do not let the caller's cancellation abort
	// this", and ctx is the one that cannot be nil: RemoveJob is reachable
	// before Start has set app.ctx, and context.WithoutCancel(nil) panics.
	// WithoutCancel keeps ctx's values and drops only its cancellation, which
	// is the whole intent.
	//
	// Each step still takes its own deadline, because detaching removes the
	// caller's cancellation and nothing else replaces it.
	cleanupCtx := context.WithoutCancel(ctx)

	disposition := assembler.KeepFiles
	if deleteFiles {
		disposition = assembler.DeleteFiles
	}
	// On a cancellable context this is where a disconnect did its damage.
	// CancelJob returns ctx.Err() before enqueueing anything when its context
	// is already done — deliberately, so that a cancelled caller cannot be
	// told "handles closed" by a racing select (assembler.go) — so the
	// worker's descriptors for this job were never closed and leaked for the
	// life of the process, and safeDeleteDir below then unlinked the directory
	// out from under them.
	//
	// Thirty seconds matches removeCtx above. They wait on DIFFERENT workers --
	// removeCtx on the dispatcher's launch latches and occupancy leases
	// (registry.go), this on the assembler's own worker goroutine -- so the
	// number is shared because the shape of the wait is comparable, not
	// because it is the same wait.
	//
	// Released inline rather than deferred, as removeCtx and delCtx also are,
	// because real work follows each: a deferred release keeps every timer
	// armed through safeDeleteDir's recursive unlink and the NNTP disconnect
	// at the end of this function. dropJobAlreadyInHistory does the same.
	cancelCtx, cancelCancel := context.WithTimeout(cleanupCtx, 30*time.Second)
	err = app.assembler.CancelJob(cancelCtx, id, disposition)
	cancelCancel()
	if err != nil {
		app.log.Warn("assembler cancel job did not confirm file handles closed",
			"job", id, "err", err)
	}
	// Forget the pipeline's cached file info now that no more articles can
	// be dispatched for this job.
	app.pipeline.forgetJob(id)
	// Five seconds matches dropJobAlreadyInHistory, the other path that
	// reclaims a job that DEPARTED rather than finished.
	delCtx, delCancel := context.WithTimeout(cleanupCtx, 5*time.Second)
	app.reclaim(delCtx, id)
	delCancel()
	if deleteFiles && name != "" {
		downloadDir := app.config.GetGeneral().DownloadDir
		path := filepath.Join(downloadDir, name)
		if err := safeDeleteDir(path, downloadDir); err != nil {
			app.log.Warn("failed to delete job directory", "path", path, "err", err)
		}
	}
	app.emit(Event{Type: "queue_updated"})

	// Disconnect NNTP servers if no downloadable jobs remain.
	if !app.hasDownloadableJobs() {
		app.mu.Lock()
		dl := app.downloader
		app.mu.Unlock()
		// --- No lock held below this line ---
		dl.DisconnectAll()
	}
	return nil
}

func (app *Application) hasDownloadableJobs() bool {
	if app.dispatcher.Paused() {
		return false
	}
	for _, row := range app.dispatcher.List() {
		if row.View.Reason.IsPause() {
			continue
		}
		if row.View.State == job.StateUnset || row.View.State == job.Fetching {
			return true
		}
	}
	return false
}

// ErrHistoryFilterMismatch is returned by RemoveHistoryJobIf when the fresh
// history entry read under the transition lock no longer matches the caller's
// predicate.
var ErrHistoryFilterMismatch = errors.New("history entry no longer matches delete filter")

// RemoveHistoryJob deletes a completed job from history. If deleteFiles is true,
// the job's output directory is also removed.
//
// It waits, for as long as ctx allows, while another actor holds the job, and
// reads the entry only once it holds it: a retry that ran meanwhile has
// requeued the job, and the entry this call would have acted on is gone.
func (app *Application) RemoveHistoryJob(ctx context.Context, id string, deleteFiles bool) error {
	return app.removeHistoryJob(ctx, id, deleteFiles, nil)
}

// RemoveHistoryJobIf behaves like RemoveHistoryJob, but only deletes the entry
// if match returns true for the fresh row read under the transition lock. If
// match returns false, it returns ErrHistoryFilterMismatch without touching
// files or database state.
func (app *Application) RemoveHistoryJobIf(ctx context.Context, id string, deleteFiles bool, match func(*history.Entry) bool) error {
	return app.removeHistoryJob(ctx, id, deleteFiles, match)
}

func (app *Application) removeHistoryJob(ctx context.Context, id string, deleteFiles bool, match func(*history.Entry) bool) error {
	if app.historyRepo == nil {
		return errors.New("history repository not wired")
	}
	claim, err := app.transitions.acquire(ctx, id)
	if err != nil {
		return fmt.Errorf("app: remove history %s: %w", id, err)
	}
	defer claim.release()
	entry, err := app.historyRepo.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("app: get history: %w", err)
	}
	if match != nil && !match(entry) {
		return ErrHistoryFilterMismatch
	}
	if deleteFiles && entry.Path != "" {
		gen := app.config.GetGeneral()
		downloadDir := gen.DownloadDir
		completeDir := gen.CompleteDir
		// A history job's files may live under the complete dir (finished)
		// or the download dir (failed); allow either, refuse anything else.
		if err := safeDeleteDir(entry.Path, completeDir, downloadDir); err != nil {
			app.log.Warn("failed to delete history job directory", "path", entry.Path, "err", err)
		}
	}
	if _, err := app.deleteHistoryEntries(ctx, claim, []history.Entry{*entry}); err != nil {
		return err
	}
	app.emit(Event{Type: "history_updated"})
	return nil
}

// deleteHistoryEntries removes history entries and the NZB backups they own.
//
// The retained per-file progress is cleaned up inside Repository.Delete, in
// the same transaction as the rows. The backups cannot be: they are files,
// and the history package has no business touching the admin directory. So
// this is the app-level choke point that every history deletion releasing a
// backup must route through — the SQL half closes by construction, this half
// by convention. The one other history delete is retryHistoryJob's, whose
// requeued job keeps the backup; history.Repository.Delete's doc carries the
// command that enumerates both.
//
// claim must hold every entry's job ID, so no other actor on those jobs
// interleaves; an entry outside it refuses the whole batch before anything is
// touched.
//
// A missing or unnamed backup is not an error. Entries written before the
// name was recorded have none, and the download itself never depended on it.
// Neither is it a reason to keep the entry: a stranded file must not outvote
// an operator asking for the row to go.
func (app *Application) deleteHistoryEntries(ctx context.Context, claim *transitionClaim, entries []history.Entry) (int, error) {
	if len(entries) == 0 {
		return 0, nil
	}
	for _, entry := range entries {
		if !claim.holds(entry.NzoID) {
			return 0, fmt.Errorf("app: delete history %s: the caller does not hold the job", entry.NzoID)
		}
	}
	// Backups are unlinked before the rows go, not after.
	//
	// Neither order is atomic, so pick the failure that is visible. This
	// way a failed transaction leaves entries whose backup is missing, and
	// retrying one reports "open NZB backup" and says which file. The
	// reverse leaves files no row refers to — an unowned leak with nothing
	// to notice it, which is the shape #298 spent a whole PR removing.
	nzbDir := filepath.Join(app.config.GetGeneral().AdminDir, "nzb")
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.NZBBackup != "" {
			app.removeNZBBackupIn(nzbDir, entry.NzoID, entry.NZBBackup)
		}
		ids = append(ids, entry.NzoID)
	}
	n, err := app.historyRepo.Delete(ctx, ids...)
	if err != nil {
		return n, err
	}
	// A FAILED entry kept its job's job_files and written_articles for a
	// retry; with the entry gone nothing reaches them.
	delCtx, delCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer delCancel()
	app.reclaim(delCtx, ids[0], ids[1:]...)
	return n, nil
}

// MarkHistoryCompleted marks a history entry completed. A FAILED entry kept
// its job's job_files and written_articles for a retry, and a completed
// one has nothing to retry, so they are reclaimed. It waits, for as long as
// ctx allows, while another actor holds the job.
func (app *Application) MarkHistoryCompleted(ctx context.Context, id string) error {
	if app.historyRepo == nil {
		return errors.New("history repository not wired")
	}
	claim, err := app.transitions.acquire(ctx, id)
	if err != nil {
		return fmt.Errorf("app: mark history %s completed: %w", id, err)
	}
	defer claim.release()
	if err := app.historyRepo.MarkCompleted(ctx, id); err != nil {
		return err
	}
	delCtx, delCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer delCancel()
	app.reclaim(delCtx, id)
	app.emit(Event{Type: "history_updated"})
	return nil
}

// PruneHistory removes history entries past the configured retention
// thresholds, returning how many went.
//
// Both thresholds at zero — the default — makes this a no-op that does not
// touch the database. Selecting the entries first and then deleting them
// through deleteHistoryEntries is what keeps retention from orphaning the
// artifacts an entry owns (#303); the pruner it replaces issued its own
// DELETE and released neither.
func (app *Application) PruneHistory(ctx context.Context) (int, error) {
	if app.historyRepo == nil {
		return 0, nil
	}
	gen := app.config.GetGeneral()
	expired, err := app.historyRepo.ExpiredEntries(ctx, gen.HistoryRetentionDays, gen.HistoryFailedRetentionDays)
	if err != nil {
		return 0, fmt.Errorf("app: history retention: %w", err)
	}
	if len(expired) == 0 {
		return 0, nil
	}
	// A job another actor holds is left for a later sweep rather than waited
	// on: the finalizer calls this after every job it files.
	ids := make([]string, 0, len(expired))
	for _, e := range expired {
		ids = append(ids, e.NzoID)
	}
	claim := app.transitions.tryAcquire(ids...)
	defer claim.release()
	current, err := app.stillExpired(ctx, claim, expired)
	if err != nil {
		return 0, err
	}
	if len(current) == 0 {
		return 0, nil
	}
	n, err := app.deleteHistoryEntries(ctx, claim, current)
	if err != nil {
		return 0, fmt.Errorf("app: history retention delete: %w", err)
	}
	app.log.Info("history retention removed expired entries",
		"count", n, "retain_days", gen.HistoryRetentionDays,
		"retain_failed_days", gen.HistoryFailedRetentionDays)
	app.emit(Event{Type: "history_updated"})
	return n, nil
}

// stillExpired re-reads each of expired that claim holds and returns the
// current entries, dropping the ones no longer there. An entry whose Completed
// differs from expired's was filed again since expired was read — a retry that
// failed again writes a new entry under the same ID — so it is dropped too.
func (app *Application) stillExpired(ctx context.Context, claim *transitionClaim, expired []history.Entry) ([]history.Entry, error) {
	current := make([]history.Entry, 0, len(expired))
	for _, e := range expired {
		if !claim.holds(e.NzoID) {
			continue
		}
		cur, err := app.historyRepo.Get(ctx, e.NzoID)
		if errors.Is(err, history.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("app: history retention: re-read %s: %w", e.NzoID, err)
		}
		if cur.Completed.Equal(e.Completed) {
			current = append(current, *cur)
		}
	}
	return current, nil
}

// GetHistory retrieves a single history entry by ID.
func (app *Application) GetHistory(ctx context.Context, id string) (*history.Entry, error) {
	if app.historyRepo == nil {
		return nil, errors.New("history repository not wired")
	}
	return app.historyRepo.Get(ctx, id)
}

// JobComplete returns the channel signalled when a job is handed to the
// post-processor (see the JobComplete type).
func (app *Application) JobComplete() <-chan JobComplete { return app.jobComplete }

// PostProcComplete returns the channel signalled when post-processing finishes.
func (app *Application) PostProcComplete() <-chan PostProcComplete { return app.postProcComplete }

// Start launches the download pipeline, assembler, and background goroutines.
// It blocks until all components are running. Call Shutdown to stop.
//
// Start is not retryable. On error the caller must surface it and exit; both
// production callers do (cmd/gonzbd/main.go, serve and one-shot modes), and a
// supervisor restarting the process gets a fresh Application anyway. Retrying
// in place would not work regardless: PostProcessor.Start has already flipped
// its own started flag by the time the later steps can fail, and it has no
// reset, so a second attempt fails with postproc.ErrAlreadyStarted.
//
// started is still reset to false on the failure path below, so the object is
// left in a clean rather than half-armed state — but that is hygiene, not a
// supported retry contract.
//
// Invariant: ReloadDownloader must not be called until Start has returned.
// started flips true, via a plain Store once app.ctx/app.cancel are already
// assigned (see below), before this method finishes constructing the
// pipeline, and a ReloadDownloader call that raced in during that window
// could Stop the same downloader instance this method is concurrently
// Starting. This is safe today because the only caller (the config-reload
// HTTP handler) can't run until the API server starts listening, which
// happens after Start returns — see cmd/gonzbd/main.go.
//
// Ordering: starting is CAS'd true first, purely for mutual exclusion, before
// app.ctx/app.cancel exist; started only flips true once those two fields are
// already assigned, so Shutdown can never observe it true while app.cancel is
// still nil.
func (app *Application) Start(ctx context.Context) error {
	if !app.starting.CompareAndSwap(false, true) {
		return ErrAlreadyStarted
	}
	// Leave the object in a clean rather than half-armed state on failure
	// (see the note on retryability above). The deferred function is disarmed
	// by setting succeeded=true before returning nil.
	succeeded := false
	defer func() {
		if succeeded {
			return
		}
		// Release the context created below. Shutdown cannot do it: its
		// started guard returns early once this defer clears the flag, so on
		// every error return nothing else would ever call cancel.
		//
		// It matters for the late failure paths. Every error return precedes
		// the goroutines Start launches on app.wg, but a failure of the
		// assembler's, the downloader's or the post-processor's Start comes
		// after the dispatcher, and then the assembler and the downloader,
		// were started with app.ctx.
		if err := app.dispatcher.Stop(); err != nil {
			app.log.Warn("start failed: stopping the dispatcher failed", "err", err)
		}
		if app.cancel != nil {
			app.cancel()
		}
		app.started.Store(false)
		app.starting.Store(false)
	}()

	//nolint:gosec // G118: cancel is stored on the struct rather than a local,
	// so gosec cannot see the calls. It is invoked by Shutdown on the success
	// path and by the failure defer above on every error return.
	app.ctx, app.cancel = context.WithCancel(ctx)
	app.started.Store(true)
	if app.startedTransitionHook != nil {
		app.startedTransitionHook()
	}
	// Dropping the jobs already in history, attaching each restored job's file
	// table and seeded progress (restoreProgress), and filing the owed
	// unwanted failures, run inside the dispatcher's start, between restoring the
	// registry and the first tick; reconcileBeforeFirstTick has that
	// placement's argument. A complete job restored at Fetching, or never run,
	// is reported download-complete by its Fetching worker (appRunner.runFetch)
	// and reaches post-processing through Assessing. A file a hydration here
	// finishes by path is queued as a Resumed completion, which
	// watchCompletions applies once it runs. A job restored paused at
	// Fetching is not hydrated here: the tick hydrates it once it is resumed.
	if err := app.dispatcher.StartWith(app.ctx, app.reconcileBeforeFirstTick); err != nil {
		return fmt.Errorf("app: start dispatcher: %w", err)
	}
	if err := app.assembler.Start(app.ctx); err != nil {
		return err
	}
	// Snapshot app.downloader under app.mu once and reuse it below. started
	// flips true (via a plain Store) before this point, so a concurrent
	// ReloadDownloader call could otherwise race an unguarded read of
	// app.downloader against its own field swap — the same torn-read class
	// fixed in #98. See stopWorkers for the same pattern.
	app.mu.Lock()
	dl := app.downloader
	app.mu.Unlock()
	// --- No lock held below this line ---
	if err := dl.Start(app.ctx); err != nil {
		_ = app.assembler.Stop() //nolint:errcheck // Start's own error is returned; Stop returns nil on every path (assembler.go)
		return err
	}
	if err := app.postProcessor.Start(app.ctx); err != nil {
		_ = dl.Stop()            //nolint:errcheck // Start's own error is returned; Stop returns nil on every path (downloader.go)
		_ = app.assembler.Stop() //nolint:errcheck // Start's own error is returned; Stop returns nil on every path (assembler.go)
		return err
	}
	app.pipeline.ctx = app.ctx // must be set before goroutine launch (setCompletions reads it)
	app.wg.Go(func() { app.pipeline.run(app.ctx) })
	app.wg.Go(func() { app.watchCompletions(app.ctx) })
	app.wg.Go(func() { app.runStallRecheck(app.ctx) })
	app.wg.Go(func() { app.runMetricsPush(app.ctx) })
	// Read only: recordInterval was set in New, before anything was running.
	interval := app.recordInterval
	app.wg.Go(func() { app.recorder.run(app.ctx, interval) })

	app.log.Info("application started")

	// Sweep expired history, after reconcileBeforeFirstTick and not before.
	//
	// That step identifies a crash between the history commit and
	// Dispatcher.Remove by looking a still-queued job up in history, and the
	// entry is the only evidence the job already finished. Pruning first can
	// delete it out from under the lookup, which turns into ErrNotFound and
	// leaves the job queued, to be post-processed and filed a second time.
	// The trigger is ordinary: a crash, a daemon down past the threshold, a
	// restart.
	//
	// A startup sweep is needed at all because the other trigger is job
	// finalization, matching upstream (sabnzbd/postproc.py calls
	// auto_history_purge there) — so a daemon that finishes nothing never
	// prunes, and the instance that sat idle over the threshold would keep
	// its expired history forever. Deliberately not on a ticker of its own:
	// the policy is measured in days.
	if _, err := app.PruneHistory(app.ctx); err != nil {
		app.log.Warn("history retention sweep failed at startup", "err", err)
	}

	// Last, so it sees every departure above, and inside Start, so it runs
	// before the API or the dir scanner can Admit a job it would reclaim.
	app.sweepOrphans(app.ctx)

	succeeded = true
	return nil
}

// waitBounded executes wait in a background goroutine and waits up to duration d for it to return.
// If wait completes within d, it returns wait's error.
// If duration d elapses first, it logs an error ("shutdown step exceeded budget; abandoning")
// and returns a step timeout error.
func waitBounded(name string, d time.Duration, wait func() error, log *slog.Logger) error { //nolint:unparam // d is configurable per step
	errCh := make(chan error, 1)
	go func() {
		errCh <- wait()
	}()

	timer := time.NewTimer(d)
	defer timer.Stop()

	select {
	case err := <-errCh:
		return err
	case <-timer.C:
		log.Error("shutdown step exceeded budget; abandoning", "step", name, "budget", d)
		return fmt.Errorf("step %s timed out after %v", name, d)
	}
}

const defaultShutdownStepTimeout = 15 * time.Second

func (app *Application) stepTimeout() time.Duration {
	if app.shutdownStepTimeout > 0 {
		return app.shutdownStepTimeout
	}
	return defaultShutdownStepTimeout
}

// stopWorkers stops the downloader, aborts active DirectUnpackers, and stops
// the assembler, in exactly that order. Shared between Shutdown and
// stopAndJoin (in export_test.go) so the head of the teardown ordering cannot
// drift between them.
//
// The assembler's stop fsyncs and closes every open file, and untrusts any
// file whose fsync fails, synchronously, before it returns.
func (app *Application) stopWorkers(stepTimeout time.Duration, errs *[]error) {
	app.stopLowDiskWatch()

	// Barrier on reloadMu: stopped is now true, so any ReloadDownloader call
	// that arrives after this point sees it and returns immediately without
	// doing any work. But a reload already past that check when we set
	// stopped could still be mid-flight, and would otherwise finish after we
	// tear down below — swapping in a new downloader nobody is left to stop.
	// Acquiring and releasing reloadMu here waits for any such in-flight
	// reload to finish before we snapshot app.downloader, so the snapshot
	// below always reflects the final, settled downloader.
	app.reloadMu.Lock()
	app.mu.Lock()
	dl := app.downloader
	app.mu.Unlock()
	app.reloadMu.Unlock()
	// --- No lock held below this line ---

	var dlErr error
	if dlErr = waitBounded("downloader", stepTimeout, dl.Stop, app.log); dlErr != nil && errs != nil {
		*errs = append(*errs, fmt.Errorf("downloader stop: %w", dlErr))
	}

	// If dl.Stop returned cleanly with no error, all downloader workers have definitely
	// exited and will not touch manifests again. Yield Fetching jobs so
	// Dispatcher.Stop can cleanly park and evict. If dl.Stop timed out, do NOT yield,
	// so Dispatcher.Stop observes wait worker timeout and skips eviction.
	if dlErr == nil {
		app.yieldStoppedWorkers(errs, job.Fetching)
	}

	// Abort all active DirectUnpackers before stopping the assembler.
	// Each stops its extraction, which removes its set's staging directory.
	app.duOrch.abortAll()

	if app.assembler != nil {
		if err := waitBounded("assembler", stepTimeout, app.assembler.Stop, app.log); err != nil && errs != nil {
			*errs = append(*errs, fmt.Errorf("assembler stop: %w", err))
		}
	}
}

// yieldStoppedWorkers yields every registered job at one of states, once the
// subsystem that works those states has stopped, so Dispatcher.Stop finds
// them parked. A refusal other than the job being gone (unlessGone) is
// appended to errs when errs is non-nil, as stopWorkers treats its own steps'
// errors.
func (app *Application) yieldStoppedWorkers(errs *[]error, states ...job.State) {
	for _, row := range app.dispatcher.List() {
		if !slices.Contains(states, row.View.State) {
			continue
		}
		if err := unlessGone(app.dispatcher.Yielded(row.ID)); err != nil && errs != nil {
			*errs = append(*errs, fmt.Errorf("yield %s: %w", row.ID, err))
		}
	}
}

// joinAndStop cancels the application context, waits for background goroutines
// on wg to finish, stops the post-processor, yields any active post-processing
// leases, and stops the dispatcher, in that order. Shared between Shutdown and
// stopAndJoin (in export_test.go) so the teardown tail cannot drift between them.
func (app *Application) joinAndStop(stepTimeout time.Duration, errs *[]error) {
	if app.cancel != nil {
		app.cancel()
	}

	if err := waitBounded("wg.Wait", stepTimeout, func() error {
		app.wg.Wait()
		return nil
	}, app.log); err != nil {
		*errs = append(*errs, fmt.Errorf("wg wait: %w", err))
	}

	ppStopFn := app.postProcessor.Stop
	if app.postProcStopHook != nil {
		ppStopFn = app.postProcStopHook
	}
	ppErr := waitBounded("postprocessor", stepTimeout, ppStopFn, app.log)
	if ppErr != nil {
		*errs = append(*errs, fmt.Errorf("postprocessor stop: %w", ppErr))
	}
	if ppErr == nil {
		app.yieldStoppedWorkers(errs, job.Repairing, job.Extracting, job.Finalizing)
	}

	if err := waitBounded("dispatcher", stepTimeout, app.dispatcher.Stop, app.log); err != nil {
		*errs = append(*errs, fmt.Errorf("dispatcher stop: %w", err))
	}
}

// meterStatePath returns the path to the persisted bandwidth meter state file.
func (app *Application) meterStatePath() string {
	return filepath.Join(app.config.GetGeneral().AdminDir, "bpsmeter.json")
}

// Shutdown stops the downloader, post-processor, and assembler, flushes the
// article record, and saves the bandwidth meter totals. Safe to call multiple
// times.
//
// Ordering matters:
//  1. Stop the downloader — no new articles are dispatched — and abort
//     active DirectUnpackers.
//  2. Stop the assembler — fsyncs and closes every open file, and delivers
//     any remaining OnFileComplete events to watchCompletions, which is still
//     running.
//  3. Cancel the context — watchCompletions drains and exits.
//  4. Wait for background goroutines to finish.
//  5. Stop the post-processor and the dispatcher.
//  6. Flush the recorder, so what was written since its last flush is not
//     refetched on the next start, and save the bandwidth meter totals.
//
// Steps 1-2 are stopWorkers and steps 3-5 are joinAndStop.
func (app *Application) Shutdown() error {
	if !app.started.Load() || !app.stopped.CompareAndSwap(false, true) {
		return nil
	}
	// Before any step, so the stall guard covers every fault the steps below
	// raise. See the field's doc.
	app.stopping.Store(true)

	// Pause the dispatcher queue immediately: sets q.paused, which blocks new
	// lease/slot grants by Advance and prevents job state moves during teardown,
	// eliminating state churn between worker yield and dispatcher stop.
	app.dispatcher.Pause()

	var errs []error
	stepTimeout := app.stepTimeout()

	app.stopWorkers(stepTimeout, &errs)
	app.joinAndStop(stepTimeout, &errs)

	flushCtx, flushCancel := context.WithTimeout(context.Background(), stepTimeout)
	if err := app.recorder.flush(flushCtx); err != nil {
		errs = append(errs, fmt.Errorf("recorder flush: %w", err))
	}
	flushCancel()
	if err := bpsmeter.SaveState(app.meterStatePath(), app.meter.Capture()); err != nil {
		app.log.Warn("save bpsmeter state", "err", err)
	}
	return errors.Join(errs...)
}

func (app *Application) watchCompletions(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			// Drain any pending completions so they're applied to
			// the queue before it's saved to disk during shutdown.
			app.drainCompletions(ctx)
			return
		case fc, ok := <-app.internalFileComplete:
			// A closed channel is permanently ready, so without this guard the
			// select would spin at full CPU forever, handing zero-value events
			// to handleFileComplete. Nothing closes internalFileComplete today.
			// No drain is needed on !ok: a closed buffered channel yields every
			// buffered value before ok goes false.
			//
			// Logged at Error because exiting here is not a clean shutdown: the
			// completion consumer disappears while the app keeps running, so
			// jobs stall at 100% and post-processing never starts. Silence would
			// make that harder to diagnose than the spin it replaces.
			if !ok {
				app.log.Error("internalFileComplete was closed; completion consumer exiting, jobs will stall")
				return
			}
			app.handleFileComplete(ctx, fc)
		}
	}
}

// logQueueWriteFailure reports a failed per-file queue write at a level that
// matches what the failure means.
//
// A job that was removed, or whose manifest was evicted, between the
// assembler producing this event and the queue receiving it is ordinary — the
// queue methods report it as dispatch.ErrNotFound/job.ErrNotResident precisely so a
// caller can recognise it rather than having it arrive as a silent nil (#261).
// Those get Debug. Anything else is a write that should have landed and did
// not, and gets Warn.
func (app *Application) logQueueWriteFailure(op, jobID string, fileIdx int, err error) {
	if errors.Is(err, job.ErrNotResident) || errors.Is(err, dispatch.ErrNotFound) {
		app.log.Debug(op+" skipped, job no longer resident in the queue",
			"job", jobID, "fileidx", fileIdx, "err", err)
		return
	}
	app.log.Warn(op+" failed", "job", jobID, "fileidx", fileIdx, "err", err)
}

// handleFileComplete processes a single file completion event. The file was
// finished before the event was sent: fsynced and trimmed on its writing handle
// by the assembler, or by path by the verifier.
func (app *Application) handleFileComplete(_ context.Context, fc FileComplete) {
	if err := app.completeFinalizedFile(fc); err != nil {
		// An instance no longer registered under its ID (removed, or replaced
		// by a retry) has nothing to mark. A Resumed completion
		// needs no manifest: the hydration that finished the file settled and
		// marked it. An assembler completion that finds the job evicted is not
		// marked in this process; its rows are in the record, so the next
		// start's verification finishes the file by path. The branches that
		// reach it are Shutdown, which evicts after the assembler has
		// stopped, and Remove, after which there is no job to mark. A paused
		// job keeps its manifest; the tick evicts a job whose Fetching lease
		// was returned otherwise only after a cancel or a settle, which end
		// the attempt, or the advance to Assessing, which requires every
		// required file already marked.
		app.log.Info("completion not delivered", "job", fc.Job.ID(), "fileidx", fc.FileIdx, "err", err)
	}
}

// completeFinalizedFile is everything the completion path does once the
// file's bytes on disk are known to be correct: derive its whole-file CRC,
// peek the archive, feed DirectUnpack (unless fc.Resumed), mark it complete,
// mark it dirty for the recorder, and report the job's download complete when
// this was its last file.
//
// A Resumed completion skips the CRC settle, the peek and the mark:
// installVerification did all three, in that order, while the manifest was
// attached, so a job evicted since still takes the rest, which reads only
// progress.
//
// It returns an error when the instance could not take the completion: it is
// no longer the one registered under its ID (removed, or replaced by a retry),
// or, for an assembler completion, it was evicted before the mark.
func (app *Application) completeFinalizedFile(fc FileComplete) error {
	j := fc.Job
	if !app.registered(j) {
		err := job.ErrNotResident
		app.logQueueWriteFailure("mark file complete", j.ID(), fc.FileIdx, err)
		return err
	}
	// Before MarkFileComplete, so the value is on the progress record by
	// the time the download-complete report below lets the job reach
	// post-processing through Assessing. A file whose rows do not chain
	// gaplessly gets zero, which par2 reads as NoCRC.
	if !fc.Resumed {
		if _, _, err := j.SettleFileCRC(fc.FileIdx); err != nil {
			app.logQueueWriteFailure("settle file CRC", fc.Job.ID(), fc.FileIdx, err)
		}
	}
	// The volume's headers are read before anything consumes it, so a
	// flagged one is never fed to DirectUnpack below: the peek that blocks
	// a job aborts its unpacker, and maybeStart refuses a Blocked job.
	//
	// A Resumed completion was peeked by installVerification, ahead of the
	// mark that lets the job reach Assessing, so it is not peeked again.
	unwantedFail := fc.FailMsg
	if !fc.Resumed {
		unwantedFail = app.peekArchiveForUnwanted(j, fc)
		if app.peekedHook != nil {
			app.peekedHook()
		}
	}
	// DirectUnpack is fed the volume before the file is marked complete,
	// and so before the download-finished report below. From that report
	// the tick can launch the job's post-processing, whose enqueuePostProc
	// collects the unpacker and waits for it: a feed after the collect
	// finds the job admitted and starts no unpacker (maybeStart), so the
	// collected one would fail the volume's set as never arrived.
	// enqueuePostProc reads the job complete only once every file is
	// marked, so a feed ahead of the mark is one the collected unpacker
	// has.
	//
	// A resumed completion is not fed: see FileComplete.Resumed.
	if pp := app.config.GetPostProc(); pp.DirectUnpack && pp.EnableUnrar && !fc.Resumed {
		app.duOrch.maybeStart(fc)
	}
	// A resumed completion neither marks the file nor dirties it: the
	// hydration or retry that finished it already committed complete = 1
	// (hydration through its SetComplete verdict; a retry through
	// verifyRetry's verdict and its retryFileStates row).
	//
	// The settle, the peek and the feed above each read the manifest and
	// do nothing for an evicted job, and the mark is what lets the job
	// reach Assessing. So a completion that finds the job evicted here is
	// not marked: one of them may have been skipped. The check reads
	// residency now, not at each step, so an eviction and a re-hydration
	// both landing after a step and before it go unseen. MarkFileComplete
	// itself needs only progress (#868), so an eviction after this check
	// still takes the mark, behind a settle, peek and feed that ran.
	if !fc.Resumed {
		if !j.Resident() {
			err := fmt.Errorf("job %s: %w", fc.Job.ID(), job.ErrNotResident)
			app.logQueueWriteFailure("mark file complete", fc.Job.ID(), fc.FileIdx, err)
			return err
		}
		if app.residentCheckedHook != nil {
			app.residentCheckedHook(j)
		}
		if err := j.MarkFileComplete(fc.FileIdx); err != nil {
			app.logQueueWriteFailure("mark file complete", fc.Job.ID(), fc.FileIdx, err)
			return err
		}
		app.markFileDirty(j, fc.FileIdx)
	}
	// A job the peek failed is filed only now: a finalize before the mark
	// above would evict the job so the residency check refused the mark. The
	// filing is owed by the job's state, not by unwantedFail, so a
	// completion that failed before here and is redelivered files it too.
	app.fileOwedUnwantedFailure(j, unwantedFail)
	// The Fetching worker's exit report. A stale one is a repeat for a
	// job that has already moved on, and must leave its next state alone.
	if reported, err := app.reportDownloadComplete(j, app.dispatcher); reported {
		if err != nil && !errors.Is(err, dispatch.ErrStaleReport) {
			app.logQueueWriteFailure("report download complete", fc.Job.ID(), fc.FileIdx, err)
		}
		if app.downloadReportedHook != nil {
			app.downloadReportedHook(fc.Job.ID())
		}
	}
	app.emit(Event{Type: "queue_updated"})
	return nil
}

// reportDownloadComplete is the Fetching worker's exit report: it reports
// Fetching -> Assessing for j through rep when j is complete and not admitted
// to post-processing, and returns whether it made the report and the report's
// error. Its callers are completeFinalizedFile and runFetch
// (`git grep -n 'reportDownloadComplete(' -- 'internal/app/*.go' ':!*_test.go'`
// returns 4 lines: the two calls, this citation and the definition).
//
// An admitted job is left to its post-processing run, as the downloader leaves
// it (downloader.Options.HandedOff): a hand-off from Fetching keeps the job
// registered at Fetching until the finalizer's CancelJob, and reporting it
// would have the tick launch runAssess beside the run.
//
// No lock spans the admission read and the report, so a job admitted between
// them is reported. That is the order of a hand-off made just after the
// report, which a lock here would not exclude: admit reads no dispatcher
// state.
//
// It flushes the recorder before the report, so the position the dispatcher
// then persists never runs ahead of the job's recorded files (#962). It also
// stamps the download finish, before the report, so a job reads as
// finished from the moment it can be seen at Assessing; the time spent waiting
// for a compute slot or in Assessing is not download time. A job that Assessing
// reports back to Fetching reopens the slot (appRunner.advance), so a stamp
// taken here is replaced by the next exit. A report that reads the job complete
// just before such a demotion and stamps just after it can leave a stale
// finish on a job at Fetching; the dispatcher's row withholds it while the job
// stays there, and the next exit does not replace it. The ErrNotResident branch
// is not expected to run: IsComplete reads true only for a job with progress,
// which MarkDownloadFinished needs. That progress can be the restore pass's
// unverified seed, whose complete flags are job_files' (restoreProgress), so
// IsComplete can read true before a restored job's files are verified. Both
// callers run on a verified job: runFetch is the Fetching worker the tick
// launches after it hydrates the job, and completeFinalizedFile handles a
// completion of a resident job or a Resumed one, which a hydration queues
// after its install marked every file verified (verifyAndAttach).
func (app *Application) reportDownloadComplete(j *job.Job, rep reporter) (bool, error) {
	if !j.IsComplete() || app.postProcAdmissions.has(j) {
		return false, nil
	}
	if err := j.MarkDownloadFinished(time.Now()); err != nil {
		app.log.Warn("could not record the download finish time", "job", j.ID(), "err", err)
	}
	// The dispatcher persists the job's position on its next tick, and a
	// position past Fetching restores with no completeness check (#962), so
	// the rows and complete flags that make the job complete reach SQLite
	// first. A flush that fails is logged and the report still goes out, as
	// at the hand-over: holding the job at Fetching would strand its lease,
	// since no later report is owed. The window then stays open until the
	// recorder's next successful flush. A runFetch report that reads
	// IsComplete between completeFinalizedFile's MarkFileComplete and
	// markFileDirty flushes the last file's rows but not its complete flag
	// (completeFinalizedFile's own report then gets ErrStaleReport). A crash
	// there costs the next start one verification read of that file, which
	// has rows and fsynced bytes. That read does not finish a last file with a
	// permanently failed article: failures are not restored for a complete=0
	// file (installVerification), so the job restores at Assessing incomplete.
	flushCtx, flushCancel := context.WithTimeout(context.Background(), recorderFlushTimeout)
	err := app.recorder.flush(flushCtx)
	flushCancel()
	if err != nil {
		app.log.Warn("recorder flush before the download-complete report failed", "job", j.ID(), "err", err)
	}
	return true, rep.AdvanceFrom(j, job.Fetching, job.Assessing)
}

// maybeReleaseRecoveryVolumes gives j's on-demand par2 verdict, acts on it on
// j alone, not on whatever instance holds j's ID by then, and reports whether
// it released at least one recovery volume to fetch.
func (app *Application) maybeReleaseRecoveryVolumes(ctx context.Context, j *job.Job) bool {
	if ctx.Err() != nil {
		return false
	}
	jobID := j.ID()

	if !j.HasDeferredPar2() {
		return false
	}
	jobName := j.Name()

	cfgSnap := app.config.Snapshot()
	downloadDir := cfgSnap.General.DownloadDir
	pp := &cfgSnap.PostProc
	parseOpts := par2.ParseOptionsFromConfig(pp)
	dir := filepath.Join(downloadDir, jobName)

	outcome, reason := outcomeRepair, "manifest unreadable, cannot verify integrity"
	// Every path that cannot size the release leaves it unsized, which
	// releases every held volume.
	sizing := job.Unsized()
	m, err := j.Manifest()
	if err != nil {
		app.log.Warn("on-demand par2: cannot verify without the manifest; post-processing will run a full par2 verify instead",
			"job", jobID, "err", err)
	} else if prog := j.Progress(); prog != nil {
		sets, sErr := par2.FindPar2Files(dir, parseOpts)
		switch {
		case sErr != nil || !slices.ContainsFunc(sets, par2.Set.Readable):
			outcome = outcomeRepair
			// With no readable set on disk (none at all, or only files that
			// describe nothing) and nothing released yet, one recovery
			// volume is fetched to serve as the index: each volume repeats
			// the Main, File Description and IFSC packets, FindPar2Files
			// reads a volume when the main file describes nothing, and the
			// post-fetch assessment sizes the rest. If that volume did not
			// parse, or the directory could not be read, every held volume
			// is released.
			fetched, _, _ := prog.RecoveryReleased(m.Files())
			switch {
			case sErr != nil:
				reason = fmt.Sprintf("no usable par2 index found (err: %v)", sErr)
			case fetched == 0:
				reason = "no readable par2 index on disk; fetching the smallest recovery volume to use as the index"
				sizing = job.NeedBlocks(1)
			default:
				reason = "no readable par2 index on disk, and the recovery volume fetched as one did not parse; fetching every recovery volume"
			}
			app.log.Info("on-demand par2: no usable par2 index to verify against",
				"job", jobID, "dir", dir, "err", sErr, "reason", reason)
		default:
			a, aErr := par2.AssessWithOptions(dir, sets, assembledFiles(m.Files(), prog), app.log, parseOpts)
			if aErr != nil {
				outcome = outcomeRepair
				reason = fmt.Sprintf("could not match downloaded files against the par2 index (err: %v)", aErr)
				app.log.Warn("on-demand par2: could not assess the download against the par2 index; fetching recovery volumes",
					"job", jobID, "dir", dir, "err", aErr)
				break
			}
			outcome, reason = par2Verdict(a, app.log)
			if outcome == outcomeRepair {
				var why string
				sizing, why = recoveryDeficit(m, prog, a, func() ([]durability.WrittenRow, error) {
					if app.durable == nil {
						return nil, errors.New("no durability store")
					}
					return app.durable.WrittenRows(ctx, jobID)
				}, func() (par2.VerifyResult, error) {
					if len(sets) != 1 {
						return par2.VerifyResult{}, fmt.Errorf("%d par2 sets on disk, block-level verify takes one", len(sets))
					}
					candidates, err := par2.CandidateFiles(dir)
					if err != nil {
						return par2.VerifyResult{}, err
					}
					return par2.GoVerify(ctx, app.log, sets[0].ParseFile(), candidates, nil)
				})
				if why != "" {
					reason += "; releasing every recovery volume: " + why
				}
			}
		}
	}
	// A cancelled verify or rows read leaves the release unsized, so a verdict
	// reached under cancellation would release every held volume. None is
	// acted on; runAssess yields the job at Assessing.
	if ctx.Err() != nil {
		return false
	}
	switch outcome {
	case outcomeClean:
		app.log.Info("on-demand par2: verified clean, skipping recovery volumes", "job", jobID)
		_ = j.DiscardDeferredPar2()
		return false
	case outcomeUnknown:
		// The reason says which: nothing identified, or a set that reads as
		// nothing. A retry of a job that failed with volumes held holds none.
		j.SetPar2ReleaseReason(reason)
		app.log.Info("on-demand par2: no verdict; finalizing with the recovery volumes as they are",
			"job", jobID, "reason", reason, "held_volumes", len(j.DeferredRecoveryIndices()))
		return false
	case outcomeRepair:
		if !j.Policy().Repair {
			// Repairing never runs for this job (Policy.Repair == false, a
			// PP=0 download-only job), so fetching the volumes would only
			// spend bandwidth nothing will use. A verdict WAS reached — it
			// is simply not acted on — so the release reason is still
			// recorded, matching HasPar2Verdict's "a verdict was reached"
			// meaning rather than "still awaiting one".
			j.SetPar2ReleaseReason(reason)
			app.log.Info("on-demand par2: repair needed but the job's policy forbids repair; holding the volumes and finalizing",
				"job", jobID, "reason", reason)
			return false
		}
		n, err := app.releaseRecoveryVolumes(j, reason, sizing)
		if err != nil {
			app.log.Warn("on-demand par2: un-defer failed; finalizing without recovery volumes",
				"job", jobID, "err", err)
			failReason := fmt.Sprintf("%s; could not fetch recovery volumes: %v", reason, err)
			j.SetPar2ReleaseReason(failReason)
			return false
		}
		if n == 0 {
			// The recovery blocks already fetched cover the damage, or the job
			// is beyond what its recovery could repair.
			app.log.Info("on-demand par2: repair needed, no further recovery volumes to fetch",
				"job", jobID, "reason", reason)
			return false
		}
		app.log.Info("on-demand par2: repair needed, fetching recovery volumes",
			"job", jobID, "volumes", n, "reason", reason)
		app.emit(Event{Type: "queue_updated"})
		return true
	default:
		app.log.Error("on-demand par2: unrecognized outcome; finalizing without acting on recovery volumes",
			"job", jobID, "outcome", outcome)
		return false
	}
}

// releaseRecoveryVolumes records reason and releases the held recovery volumes
// sizing asks for (job.Job.ReleaseRecovery), so the downloader fetches them,
// and returns how many it released. It is the release both the Assessing
// verdict's outcomeRepair and the finalizer's retry of a par2 failure
// (retryWithHeldVolumes) make; the retry passes the sizing nextRetrySizing chose.
func (app *Application) releaseRecoveryVolumes(j *job.Job, reason string, sizing job.RecoverySizing) (int, error) {
	j.SetPar2ReleaseReason(reason)
	return j.ReleaseRecovery(sizing)
}

// par2Outcome is what par2Verdict was able to determine about a completed
// job's deferred par2 recovery volumes.
//
// It replaces a two-valued needsRecovery bool, which could not express its
// third state and so collapsed two unrelated cases into one: "verified
// clean" and "nothing could be identified" both read as needsRecovery ==
// false, and the caller could not tell them apart. See outcomeUnknown for
// what that collapse cost.
type par2Outcome int

const (
	// outcomeClean means every par2-tracked file was identified and its
	// assembled CRC matched. The recovery volumes are spent for nothing and
	// may be discarded.
	outcomeClean par2Outcome = iota

	// outcomeRepair means at least one par2-tracked file is corrupt, has no
	// assembled CRC to check, could not be verified, or a par2 entry matched
	// no delivered file while others in the same set did match — repair is
	// possible and recovery volumes must be fetched (recoveryDeficit sizes how
	// many).
	outcomeRepair

	// outcomeUnknown means the assessment reached no verdict, for one of two
	// reasons the release reason tells apart. Either nothing delivered matched
	// any par2 entry, by name or by content: that is a Layout B post — par2
	// protecting the extracted contents rather than the delivered archives —
	// and it is ALSO an obfuscated single-file post damaged inside its first
	// 16 KB, which defeats identification passes 1, 2 and 3 together, and the
	// two are indistinguishable from this value. Or a par2 set on disk
	// describes no file (par2.Identification.Unreadable), so what it protects
	// was never checked. Neither must be reported as a clean verdict.
	//
	// The damaged case is not repaired from the hold itself. When the job's
	// post-processing then fails par2 with the volumes still held, the
	// finalizer retries it to fetch them (heldVolumesMightRepair,
	// jobFinalizer.retryWithHeldVolumes). A healthy post never fetches them.
	// What the hold buys here is an honest label — fileState
	// renders FetchIfNeeded as "held" and FetchNever as "skipped"
	// (internal/api/queue.go), and "skipped" would assert a verdict that was
	// never earned.
	outcomeUnknown
)

// allPar2Outcomes returns every declared outcome, so a test can assert that
// a switch over them handles each one rather than falling through silently.
// Kept in declaration order.
//
// It is hand-written, which on its own would make it a second copy of the
// enum carrying the same defect: a value added to the const block but not
// here is invisible to every loop over it, and every exhaustiveness test
// built on it passes vacuously. TestAllPar2Outcomes_Exhaustive closes that
// loop by parsing the const block itself, the same way
// postproc.AllQuickCheckOutcomes is pinned.
func allPar2Outcomes() []par2Outcome {
	return []par2Outcome{
		outcomeClean,
		outcomeRepair,
		outcomeUnknown,
	}
}

// String makes the outcome legible in logs and test failures rather than
// printing a bare integer.
func (o par2Outcome) String() string {
	switch o {
	case outcomeClean:
		return "clean"
	case outcomeRepair:
		return "repair"
	case outcomeUnknown:
		return "unknown"
	default:
		return "invalid"
	}
}

// par2Verdict decides whether a completed job needs its deferred par2
// recovery volumes, from an assessment already taken.
//
// It performs no I/O and reads no queue state, and that is the point of its
// shape. Deciding "does this need repair" and moving files to their par2 names
// used to share one call chain, and the ORDER between them was #492 and #494:
// the move invalidated the names the decision matched on. par2.Assess answers
// everything about the filesystem in one pass from pre-rename state, and this
// function only reads that answer, so there is no ordering left to get wrong.
//
// Repair is needed when any par2-tracked file is corrupt (Mismatched), has no
// recorded CRC to check against (NoCRC), or could not be checked at all
// (Unverified). A job with no readable par2 set (par2.Set.Readable) never
// reaches here —
// maybeReleaseRecoveryVolumes fetches a recovery volume to serve as the
// index, or every volume if that already happened.
func par2Verdict(a par2.Assessment, log *slog.Logger) (outcome par2Outcome, reason string) {
	id, r := a.ID, a.CRC

	// Accounting comes before verification, and it is a separate question.
	//
	// Identify asks which par2 entry each delivered file IS, by content where
	// the name does not say. An entry that matched nothing delivered means we
	// cannot rule out repair — whether because a file is missing or because a
	// name defeated us — and that wants the recovery volumes fetched.
	//
	// This replaces a guard that read "Matched == 0 && Mismatched == 0 &&
	// NoCRC == 0" as proof the par2 set described other files, and discarded
	// the volumes on it. That condition proved nothing: with obfuscated names
	// no delivered file matched a par2 entry by name, so all three counters
	// were zero whether the payload was pristine or shredded — the CRC was
	// never compared to anything. A real release reaching it was measured
	// (#492).
	if id.NothingIdentified() {
		// Nothing delivered matched ANY entry, by name or by content. That is
		// the Layout B signature — par2 protecting the EXTRACTED contents
		// rather than the delivered archives, so every entry names a file
		// that will not exist until unpack has run — and it is ALSO an
		// obfuscated single-file post damaged inside its first 16 KB, which
		// defeats identification passes 1, 2 and 3 together. The two are
		// indistinguishable from this value; see outcomeUnknown.
		//
		// The volumes are held (SetPar2ReleaseReason without discarding or
		// un-deferring, at the call site) rather than spent or dropped: for
		// Layout B nothing can say they are needed until unpack has produced
		// the files par2 protects (postproc's extracted_repair then runs par2
		// with whatever volumes are on disk), so fetching them here would
		// spend them on every healthy Layout B post. A damaged one fails par2
		// in post-processing, and the finalizer retries it with the volumes
		// released (jobFinalizer.retryWithHeldVolumes), which a discard would
		// prevent: it triggers on HasDeferredPar2, which FetchNever fails.
		// Holding rather than discarding also keeps the fetch policy FetchIfNeeded
		// ("held") instead of being marked FetchNever ("skipped"), so the
		// on-disk state does not assert a verdict that was never earned.
		//
		// Distinguishing this from a partial shortfall is safe ONLY because
		// identification is content-based. Under name-only matching, "nothing
		// matched" was equally what a perfectly healthy obfuscated release
		// looked like — which is exactly what made discarding on this
		// signature the #492 defect. For a healthy obfuscated post, Hash16k
		// would tell them apart, but damage inside the first 16 KB defeats
		// Hash16k and the whole-file CRC32 check together, making it
		// indistinguishable from Layout B; that is why the outcome is
		// outcomeUnknown rather than clean or repair. This test may not be
		// reintroduced anywhere that matches on names.
		log.Info("on-demand par2: no delivered file matches any par2 entry; identification is inconclusive",
			"entries", len(id.Unaccounted))
		return outcomeUnknown, fmt.Sprintf("no delivered file matched any of %d par2-protected entr(y/ies); "+
			"could be a Layout B post (par2 protects extracted contents) or damage inside the first 16 KB of an obfuscated file",
			len(id.Unaccounted))
	}
	if !id.Accounted() {
		names := make([]string, 0, len(id.Unaccounted))
		for _, fd := range id.Unaccounted {
			names = append(names, fd.FileName)
		}
		log.Info("on-demand par2: par2 entries matched no delivered file; fetching recovery volumes",
			"unaccounted", len(id.Unaccounted))
		reason := fmt.Sprintf("%d par2-protected file(s) not found in this download (%s)",
			len(id.Unaccounted), strings.Join(names, ", "))
		// The files that WERE identified may still carry their own CRC
		// findings; fold those in rather than discarding them, using the
		// same summary construction crcVerdictParts builds for the
		// all-accounted case below.
		if crcParts := crcVerdictParts(r); len(crcParts) > 0 {
			reason += "; also " + strings.Join(crcParts, "; ")
		}
		return outcomeRepair, reason
	}

	if r.Mismatched+r.NoCRC+r.Unverified == 0 {
		// A set on disk that contributed no entry protects files nothing here
		// checked, so the job is not shown clean. Any held volume stays held
		// rather than discarded: a par2 failure in post-processing then
		// retries the job with it (heldVolumesMightRepair). The caller logs
		// what is held.
		if len(id.Unreadable) > 0 {
			log.Info("on-demand par2: a par2 set on disk describes no file; no verdict",
				"sets", id.Unreadable)
			return outcomeUnknown, fmt.Sprintf("par2 set(s) on disk describe no file (%s)",
				strings.Join(id.Unreadable, ", "))
		}
		return outcomeClean, ""
	}

	return outcomeRepair, strings.Join(crcVerdictParts(r), "; ")
}

// crcVerdictParts renders par2.Assessment.CRC's per-category findings
// (mismatched, missing-CRC, unverified) as human-readable clauses, one per
// non-zero category, in Mismatched/NoCRC/Unverified order. It is the sole
// place this rendering happens — par2Verdict's !id.Accounted() branch and
// its all-accounted branch both call it, rather than each building its own
// copy: `git grep -n 'crcVerdictParts(' internal/app/app.go` finds 4 lines —
// this comment's own self-match, the declaration below, and the two call
// sites in par2Verdict above.
func crcVerdictParts(r par2.CRCVerifyResult) []string {
	var parts []string
	if r.Mismatched > 0 {
		var corruptFiles []string
		for _, f := range r.Files {
			if !f.Match {
				corruptFiles = append(corruptFiles, f.FileName)
			}
		}
		parts = append(parts, fmt.Sprintf("corruption/CRC mismatch in %d file(s) (%s)",
			r.Mismatched, strings.Join(corruptFiles, ", ")))
	}
	if r.NoCRC > 0 {
		parts = append(parts, fmt.Sprintf("failed download in %d file(s) (%s)",
			r.NoCRC, strings.Join(r.NoCRCFiles, ", ")))
	}
	if r.Unverified > 0 {
		parts = append(parts, fmt.Sprintf("%d file(s) unverified", r.Unverified))
	}
	return parts
}

// drainCompletions processes all buffered events on internalFileComplete.
func (app *Application) drainCompletions(ctx context.Context) {
	for {
		select {
		case fc, ok := <-app.internalFileComplete:
			// Without this guard a closed channel would keep this receive
			// permanently ready, so `default` would never be selected and the
			// drain would spin forever on zero-value events instead of
			// returning. Nothing closes internalFileComplete today; if that
			// changes, say so rather than exiting quietly.
			if !ok {
				app.log.Error("internalFileComplete was closed during drain; completions may be lost")
				return
			}
			app.handleFileComplete(ctx, fc)
		default:
			return
		}
	}
}

// hasFailedArticle reports whether any article of file fileIdx permanently failed
// (exhausted retries on all servers). Such a file can still reach the
// "complete" state — the assembler fires OnFileComplete once every article
// is Done-or-Failed, leaving gaps in the written file rather than blocking
// the job forever on data that will never arrive.
func hasFailedArticle(m *job.Manifest, p *job.JobProgress, fileIdx int) bool {
	lo, hi := m.FileRange(fileIdx)
	for i := lo; i < hi; i++ {
		if p.ArticleFailed(i) {
			return true
		}
	}
	return false
}

// DirectUnpackStatus returns the status of the direct unpacker for the given
// job. Delegates to the DirectUnpack orchestrator.
func (app *Application) DirectUnpackStatus(jobID string) (directunpack.Status, bool) {
	return app.duOrch.status(jobID)
}

// DirectUnpackStatuses returns a snapshot of every active direct-unpacker's
// status, keyed by job ID. Delegates to the DirectUnpack orchestrator, which
// takes its own private lock once regardless of job count — used by queueList
// to avoid re-locking per job in the listing hot path (OPT-12).
func (app *Application) DirectUnpackStatuses() map[string]directunpack.Status {
	return app.duOrch.statuses()
}

// maybeFinalizeJob hands j to post-processing with failMsg, only while j is the
// instance registered under its ID. RowJob reads the header in the same span
// that finds j registered, so a caller holding a removed instance hands over
// nothing, rather than a later attempt registered under the same ID.
func (app *Application) maybeFinalizeJob(j *job.Job, failMsg string) {
	app.finalizeRegistered(j, failMsg, false)
}

// finalizeRegistered is maybeFinalizeJob's body, and the hand-over Fail and
// finalizeHopeless make with the instance they hold. With deferAtAssessing a
// job at, or due at, Assessing (awaitsAssessing) is not handed over: failMsg
// is left for its Assessing worker, which hands the job over
// (postProcAdmissions.admitUnlessAssessing).
func (app *Application) finalizeRegistered(j *job.Job, failMsg string, deferAtAssessing bool) {
	row, ok := app.dispatcher.RowJob(j)
	if !ok {
		return
	}
	app.enqueuePostProc(j, row.Header, failMsg, deferAtAssessing)
}

// directUnpackWaiter is the subset of *directunpack.DirectUnpacker that
// awaitDirectUnpackOrAbort needs. Defined here (consumer side) so the wait
// logic can be unit-tested with a fake.
type directUnpackWaiter interface {
	Wait()
	Abort()
}

// awaitDirectUnpackOrAbort blocks until du finishes, ctx is cancelled, or
// removed is closed. On natural completion it returns true. On cancellation it
// calls du.Abort() — which makes du.Wait() return — waits for the wait
// goroutine to exit, and returns false so the caller can skip post-processing
// during shutdown. On removal it aborts du the same way and returns true,
// leaving the caller's hand-over to refuse the job (beginHandOver).
//
// This exists because a du handed to the async completion goroutine has already
// been removed from the orchestrator's unpackers map (via duOrch.collect), so
// neither Shutdown()'s abortAll nor RemoveJob's duOrch.abortJob can reach it;
// without this, a du.Wait() blocked in a long extraction would hold
// app.wg.Wait() during shutdown, and a removed job's admission until it ends.
func awaitDirectUnpackOrAbort(ctx context.Context, removed <-chan struct{}, du directUnpackWaiter) bool {
	waited := make(chan struct{})
	go func() {
		du.Wait()
		close(waited)
	}()
	select {
	case <-waited:
		return true
	case <-removed:
		du.Abort()
		<-waited
		return true
	case <-ctx.Done():
		du.Abort()
		<-waited
		return false
	}
}

// faultIn returns a *storagefault.Fault of either kind from anywhere in
// err's tree, or nil. errors.AsType stops at the first Fault it meets, and a
// joined error can carry more than one, as CloseJobHandles' does with one
// error per file.
func faultIn(err error) *storagefault.Fault {
	if f, ok := err.(*storagefault.Fault); ok { //nolint:errorlint // walks the tree itself, one node at a time
		return f
	}
	switch u := err.(type) { //nolint:errorlint // walks the tree itself, one node at a time
	case interface{ Unwrap() []error }:
		for _, e := range u.Unwrap() {
			if f := faultIn(e); f != nil {
				return f
			}
		}
	case interface{ Unwrap() error }:
		return faultIn(u.Unwrap())
	}
	return nil
}

// offerFaultToAdmission offers storage fault f, raised for j after j was
// admitted to post-processing, to j's admission as a failure reason, and logs
// where it went. source names what raised it: "close" for enqueuePostProc's
// handle close, "write" (a write or finish) or "verify" for a fault stall
// routed here (stallKind.source). Where the reason goes is the admitOutcome
// admit returns; see its constants.
func (app *Application) offerFaultToAdmission(j *job.Job, f *storagefault.Fault, source string) {
	var msg string
	switch outcome := app.postProcAdmissions.admit(j, faultReason(f)); outcome {
	case refusedReasonKept:
		msg = "storage fault after the hand-over to post-processing; the run fails with it"
	case refusedReasonNoted:
		msg = "storage fault after the hand-over to post-processing; the run already has a failure reason or is sealed, so this one is noted"
	case refused:
		msg = "storage fault after the hand-over to post-processing; the run already records this reason"
	case refusedEnded:
		msg = "storage fault after the job's post-processing run ended or while its history entry is being written; it reaches neither and is logged only"
	default:
		// admitted and deferredToAssessing: unreachable from both callers.
		// enqueuePostProc's close arm calls only after its own entry admit
		// admitted j, and stall only after unlessHandedOff refused because j
		// was admitted or its admission had ended. An admission leaves jobs
		// only through release, which records it in ended
		// (`git grep -n 'delete[(]a[.]jobs' -- 'internal/app/*.go'
		// ':!*_test.go'` returns 1 line, in release), so admit cannot admit
		// or defer j again.
		msg = "storage fault offered to an admission that was not held; outcome " + strconv.Itoa(int(outcome))
	}
	app.log.Error(msg, "job", j.ID(), "source", source, "fault", f.Error())
}

// enqueuePostProc hands j to the post-processor unless a post-processing run of
// this instance is already admitted, or has been and ended
// (postProcAdmissions). In the first case it does nothing but offer failMsg to
// the admitted run; in the second, nothing. With deferAtAssessing it hands over
// no job at, or due at, Assessing (awaitsAssessing), and leaves failMsg for the
// job's Assessing worker.
//
// It is every hand-over's door: `git grep -n 'enqueuePostProc[(]' -- '*.go'
// ':!*_test.go'` returns 4 lines, this definition and its callers
// finalizeRegistered, appRunner.runPostProc and fileOwedUnwantedFailure. So
// the job's stall record is settled here (handOverStall), on the admission
// and on the deferral, and no caller has to remember it.
func (app *Application) enqueuePostProc(j *job.Job, hdr dispatch.Header, failMsg string, deferAtAssessing bool) {
	admit := app.postProcAdmissions.admit
	if deferAtAssessing {
		admit = app.postProcAdmissions.admitUnlessAssessing
	}
	switch admit(j, failMsg) {
	case admitted:
		app.handOverStall(j, false)
	case deferredToAssessing:
		app.handOverStall(j, true)
		app.log.Info("postproc: job is at Assessing; its Assessing worker hands it over",
			"job", j.ID(), "fail_msg", failMsg)
		return
	case refused:
		// Debug: a refusal that brings no reason loses nothing.
		app.log.Debug("postproc: job already admitted; not enqueuing it again", "job", j.ID())
		return
	case refusedReasonKept:
		app.log.Info("postproc: job already admitted; its failure reason becomes the admitted run's",
			"job", j.ID(), "fail_msg", failMsg)
		return
	case refusedReasonNoted:
		app.log.Warn("postproc: job already admitted with another failure reason or already handed over; this reason is noted in its history entry's stage log and does not change its status",
			"job", j.ID(), "fail_msg", failMsg)
		return
	case refusedEnded:
		app.log.Warn("postproc: this job instance's post-processing has ended or its history entry is being written; not running it again, and this failure reason is not recorded",
			"job", j.ID(), "fail_msg", failMsg)
		return
	}

	// A job handed over while still at Fetching (Fail, a hopeless callback)
	// never makes the report reportDownloadComplete stamps on, so its download
	// ends here: the downloader skips an admitted job (downloader
	// Options.HandedOff), and an article still in flight cannot start the clock
	// again once a finish is set (setDownloadStartedOnce). A job that already
	// left Fetching, and was not demoted back, has its finish, and the slot is
	// first-wins, so this is a no-op for it. A restored job carries the restore
	// pass's progress whether or not it has been hydrated (restoreProgress),
	// so the stamp lands; one whose structure could not be read has none, and
	// the stamp fails with ErrNotResident.
	if err := j.MarkDownloadFinished(time.Now()); err != nil {
		app.log.Warn("postproc: could not record the download finish time", "job", j.ID(), "err", err)
	}

	// A job handed over before this process finished its download (Fail, a
	// hopeless callback, an unwanted-file failure) gets no more files, since
	// the downloader skips an admitted job, and it carries a FailMsg, so
	// post-processing runs no stage that would read its unpacker's output. Its
	// unpacker is aborted rather than awaited, so the failure is not held for
	// extraction nothing uses. A job that resumed past Fetching after a restart
	// can also read incomplete here, without a FailMsg, but it has no
	// unpacker: unpackers live only in duOrch, and maybeStart is not called
	// for a Resumed completion (completeFinalizedFile's `!fc.Resumed` guard on
	// its maybeStart call).
	//
	// Completeness is read after the admission, which is what stops the
	// download, and before the pipeline.forgetJob and the duOrch.collect below. completeFinalizedFile
	// feeds a volume before it marks the file complete, so a job that reads
	// complete here has had every feed it will get, each feed having resolved
	// its path before forgetJob drops the paths, and the collect takes the
	// unpacker that has them: maybeStart starts no unpacker for an admitted
	// job. A file that completes after this read leaves the job reading
	// incomplete, and its unpacker is aborted. An awaited unpacker missing a
	// volume, one completeFinalizedFile or maybeStart did not feed, fails
	// that volume's set rather than waiting for it (Wait).
	downloadFinished := j.IsComplete()

	// Close any open assembler file handles for this job so post-processing
	// operations (Par2 repair, unpack, cleanup) don't trigger NFS silly-rename
	// (.nfsXXXX) artifacts on open files.
	//
	// The admission above is what stops the job being dispatched from here on
	// (downloader Options.HandedOff), and it must precede the close: a job
	// handed off from Fetching keeps a dispatchable row until the finalizer's
	// CancelJob. An article already in flight that arrives after the close
	// is refused at the assembler's open: pipeline.resolveForWrite answers
	// ErrJobClosed for an admitted instance, with or without its cache entry
	// (the forgetJob below drops it), and the admission precedes the close,
	// so the worker sees it on every write past the close arm.
	closeTimeout := app.closeHandlesTimeout
	if closeTimeout <= 0 {
		closeTimeout = closeHandlesTimeout
	}
	closeJobHandles := app.assembler.CloseJobHandles
	if app.closeJobHandlesHook != nil {
		closeJobHandles = app.closeJobHandlesHook
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), closeTimeout)
	closeErr := closeJobHandles(closeCtx, j.ID())
	closeCancel()
	// A *storagefault.Fault on a file's close-time sync or close fails
	// the run, permanent or retryable: the job is admitted before this
	// close either way, so nothing ever retries it, and the lost bytes would
	// otherwise reach par2/unrar as a hole. It is offered to the admission as
	// any other reason is, and the admission is sealed only after this, by
	// the beginHandOver in enqueue below — its one call site:
	// `git grep -n 'beginHandOver(' -- '*.go' ':!*_test.go'` returns 3 lines:
	// that call, the definition, and this one. The reason becomes the run's
	// FailMsg unless the admission already has a different one, in which
	// case it is noted.
	//
	// Any other error — a timeout with no fault observed — is logged and the
	// run goes on: the control message may not have reached the worker yet,
	// or may reach it later, so the job's handles can still be open while
	// the stages run, and may still flush.
	if f := faultIn(closeErr); f != nil {
		app.offerFaultToAdmission(j, f, "close")
	} else if closeErr != nil {
		app.log.Warn("enqueuePostProc: failed to close assembler job handles with no fault observed (likely a timeout); post-processing runs anyway, and the handles may still be open or still flush",
			"job", j.ID(), "err", closeErr)
	}
	// The hand-over's synchronous flush: every file's rows and complete flag
	// reach SQLite before post-processing can change the bytes they describe.
	// A file whose close-time fsync faulted was untrusted before the close
	// returned, so its rows are already gone.
	// Bounded like persistAndCommit's flush: a stalled admin_dir must not hold
	// the admission indefinitely, and the next start's verification covers
	// what a flush that expired here did not write.
	flushCtx, flushCancel := context.WithTimeout(context.Background(), recorderFlushTimeout)
	err := app.recorder.flush(flushCtx)
	flushCancel()
	if err != nil {
		app.log.Warn("recorder flush at the hand-over to post-processing failed", "job", j.ID(), "err", err)
	}

	// Release cached file info for this job; the assembler no longer
	// needs it, and keeping it around leaks memory across many downloads.
	app.pipeline.forgetJob(j.ID())

	snap := app.config.Snapshot()
	gen := &snap.General
	downloadDirBase := gen.DownloadDir
	completeDir := gen.CompleteDir
	categories := snap.Categories
	sanitize := snap.Downloads.SanitizeOptions()
	downloadDir := filepath.Join(downloadDirBase, j.Name())

	// Log the handoff from download → postproc. This is the "entering
	// postproc" bookend; processJob logs the "exiting" bookend.
	var dlDuration time.Duration
	var failedBytes int64
	if prog := j.Progress(); prog != nil {
		if !prog.DownloadStarted().IsZero() && !prog.DownloadFinished().IsZero() {
			dlDuration = prog.DownloadFinished().Sub(prog.DownloadStarted())
		}
		failedBytes = prog.FailedBytes()
	}
	app.log.Info("postproc: job entering pipeline",
		"job", j.ID(),
		"name", j.Name(),
		"category", hdr.Category,
		"download_dir", downloadDir,
		"download_duration", dlDuration.Round(time.Second),
		"total_bytes", j.TotalBytes(),
		"failed_bytes", failedBytes,
		"fail_msg", failMsg,
	)

	// Log all files in the download directory so the history record
	// captures the exact starting state before any postproc stages.
	entries, err := os.ReadDir(downloadDir)
	if err == nil {
		for _, e := range entries {
			info, _ := e.Info() //nolint:errcheck // the size only decorates a log line; a nil info logs 0
			var sz int64
			if info != nil {
				sz = info.Size()
			}
			app.log.Info("postproc: download file",
				"job", j.ID(),
				"file", e.Name(),
				"size", sz,
				"dir", e.IsDir(),
			)
		}
	}

	cat := config.FindCategory(categories, hdr.Category)
	// Every job gets its own directory under the category's: config
	// validation refuses a category dir ending in "*".
	finalDir := filepath.Join(completeDir, cat.Dir, j.Name())
	// Collect DirectUnpack results (if any) before enqueuing post-processing.
	// When du != nil, Wait() is executed inside an asynchronous worker
	// goroutine on app.wg so the completion event consumer (watchCompletions)
	// never blocks waiting for disk unpacking to finish.
	//
	// The wait step begins before the collect: from the collect on,
	// duOrch.abortJob cannot reach du, so a RemoveJob's withdraw must already
	// find the step to wait on. A withdraw before this point follows its
	// RemoveJob's duOrch.abortJob, which aborted the unpacker the orchestrator
	// held, and maybeStart starts none for the instance once it is marked
	// removed, so the collect below finds none.
	removed, wait := app.postProcAdmissions.beginWait(j)
	if app.directUnpackCollectHook != nil {
		app.directUnpackCollectHook(j.ID())
	}
	du := app.duOrch.collect(j.ID())
	if du == nil {
		app.postProcAdmissions.endStep(j, wait)
	}

	enqueue := func(duResults map[string]directunpack.SuccessSet, duFailures map[string]directunpack.FailedSet, duSkipped map[string]directunpack.SkippedSet) {
		// Sealed now rather than taken from failMsg: the close fault above,
		// or an enqueuePostProc refused since the admission, such as during
		// the DirectUnpack wait, may have added a reason. A
		// reason arriving after the seal cannot reach the stages, so it is
		// only noted.
		admittedFailMsg, handOver, ok := app.postProcAdmissions.beginHandOver(j, &app.transitions)
		if !ok {
			// A RemoveJob took the job. It is handed back as a job the
			// post-processor's CancelJob took would be: jobFinalizer.cancelled
			// releases its launch claim, which dispatcher.Remove waits on, and
			// ends the admission. RemoveJob's own dispatcher cancel does not
			// release the claim at Extracting or Finalizing, where it does not
			// interrupt the job.
			app.log.Info("postproc: job was removed before it was handed to post-processing; not running it", "job", j.ID())
			app.finalizer.cancelled(&postproc.Job{Job: j})
			return
		}
		app.postProcessor.Process(&postproc.Job{
			Job:                  j,
			Filename:             hdr.Filename,
			NZBBackup:            hdr.NZBBackup,
			MD5:                  hdr.MD5,
			Category:             hdr.Category,
			Password:             hdr.Password,
			MetaPasswords:        readNZBMetaPasswords(gen.AdminDir, hdr.NZBBackup),
			Script:               hdr.Script,
			PP:                   hdr.PP.Int(),
			Priority:             int(hdr.Priority),
			URL:                  hdr.URL,
			DownloadDir:          downloadDir,
			FinalDir:             finalDir,
			Sanitize:             sanitize,
			Unwanted:             hdr.Unwanted,
			FailMsg:              admittedFailMsg,
			DirectUnpackSets:     duResults,
			DirectUnpackFailures: duFailures,
			DirectUnpackSkipped:  duSkipped,
		})
		app.postProcAdmissions.endStep(j, handOver)
		select {
		case app.jobComplete <- JobComplete{JobID: j.ID()}:
		default:
		}
	}

	if du != nil {
		app.wg.Go(func() {
			// du has already been removed from the orchestrator's unpackers map
			// above (via duOrch.collect), so neither Shutdown()'s abortAll nor
			// RemoveJob's duOrch.abortJob can reach it. du.Wait() blocks
			// for as long as a set's extraction runs, which would hold
			// Shutdown() at app.wg.Wait(). Watch the
			// lifecycle context and the admission's removal, and Abort() the du
			// on either so Wait() returns; skip dispatch on the first, since we
			// are tearing down. The wait step ends only once du has stopped, so
			// a withdrawing RemoveJob deletes nothing du is still writing.
			if !downloadFinished {
				du.Abort()
			}
			finished := awaitDirectUnpackOrAbort(app.ctx, removed, du)
			app.postProcAdmissions.endStep(j, wait)
			if app.directUnpackWaitEndHook != nil {
				app.directUnpackWaitEndHook(j.ID())
			}
			if !finished {
				return
			}
			duResults := du.Results()
			duFailures := du.Failures()
			duSkipped := du.Skipped()
			if len(duResults) > 0 {
				app.log.Info("directunpack: passing results to postproc",
					"job", j.ID(), "sets", len(duResults))
			}
			if len(duFailures) > 0 {
				app.log.Warn("directunpack: passing failures to postproc",
					"job", j.ID(), "failed_sets", len(duFailures))
			}
			if len(duSkipped) > 0 {
				app.log.Info("directunpack: passing skipped sets to postproc",
					"job", j.ID(), "skipped_sets", len(duSkipped))
			}
			enqueue(duResults, duFailures, duSkipped)
		})
		return
	}
	enqueue(nil, nil, nil)
}

// parseNZBBackup loads, decompresses, and parses a backed-up NZB file from adminDir/nzb/.
func parseNZBBackup(adminDir, nzbBackup string) (*nzb.NZB, error) {
	// filepath.Base defends against a stored value containing separators;
	// the column is written by us but is not a trust boundary we control
	// once the database is on disk.
	path := filepath.Join(adminDir, "nzb", filepath.Base(nzbBackup))

	f, err := os.Open(path) //nolint:gosec // path is adminDir-rooted with the basename taken above
	if err != nil {
		return nil, fmt.Errorf("open NZB backup %q: %w", nzbBackup, err)
	}
	defer func() { _ = f.Close() }() //nolint:errcheck // read-only NZB backup

	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("read NZB backup %q: %w", nzbBackup, err)
	}
	defer func() { _ = gz.Close() }()

	parsed, err := nzb.Parse(gz)
	if err != nil {
		return nil, fmt.Errorf("parse NZB backup %q: %w", nzbBackup, err)
	}
	return parsed, nil
}

// readNZBMetaPasswords extracts all <meta type="password"> values from the backed-up NZB.
// If nzbBackup is empty or cannot be opened/parsed, it returns nil.
func readNZBMetaPasswords(adminDir, nzbBackup string) []string {
	if nzbBackup == "" {
		return nil
	}
	parsed, err := parseNZBBackup(adminDir, nzbBackup)
	if err != nil {
		return nil
	}
	return allMeta(parsed, "password")
}

// rebuildJobFromNZB reconstructs a *job.Job for a history entry by
// re-parsing the gzipped NZB backup recorded on it.
//
// This is where the article message-IDs come back. They are not in SQLite —
// job_files holds per-file metadata, written_articles holds article INDICES,
// and neither holds the <id@host> strings a BODY command needs — and the job's
// manifest was unlinked when it finalized. The NZB is the only remaining copy,
// which is why the backup's name is recorded on the entry.
//
// The rebuilt job takes the entry's ID so its retained progress, its
// incomplete directory, and any later history entry all still line up.
func (app *Application) rebuildJobFromNZB(entry history.Entry) (*job.Job, dispatch.Header, error) {
	if entry.NZBBackup == "" {
		return nil, dispatch.Header{}, fmt.Errorf("app: retry %s: no NZB backup was recorded for this job", entry.NzoID)
	}
	parsed, err := parseNZBBackup(app.config.GetGeneral().AdminDir, entry.NZBBackup)
	if err != nil {
		return nil, dispatch.Header{}, fmt.Errorf("app: retry %s: %w", entry.NzoID, err)
	}

	pp := types.PPInherit
	if entry.PP != "" {
		if n, convErr := strconv.Atoi(entry.PP); convErr == nil {
			pp = n
		}
	}
	j, hdr, err := BuildIngestJob(app.config, parsed, entry.NzbName, types.FetchOptions{
		JobID:    entry.NzoID,
		NzbName:  entry.Name,
		Category: entry.Category,
		Script:   entry.Script,
		Password: entry.Password,
		PP:       pp,
	}, app.log)
	if err != nil {
		return nil, dispatch.Header{}, fmt.Errorf("app: retry %s: %w", entry.NzoID, err)
	}
	hdr.NZBBackup = entry.NZBBackup
	hdr.URL = entry.URL
	return j, hdr, nil
}

// errJobAlreadyQueued refuses a retry of a job the dispatcher holds although a
// FAILED history entry for it exists — a retry that requeued the job without
// deleting the entry leaves both, as does a finalizer that filed the entry but
// could not remove the job.
var errJobAlreadyQueued = errors.New("this job is already in the queue")

// RetryHistoryJob re-enqueues a failed history job for re-download.
//
// The job is rebuilt by re-parsing the NZB recorded on its history entry —
// the only place the article message-IDs survive once the manifest is
// unlinked at finalization — and then overlaid with the per-file progress
// retained for failed jobs, so only the articles that did not succeed are
// refetched. Where every article was already downloaded and only
// post-processing failed, the overlay leaves the job complete, and its
// Fetching worker reports it download-complete (appRunner.runFetch) instead
// of re-downloading it in full. It reaches post-processing through Assessing,
// as every downloaded job does.
//
// Only failed entries are retryable, matching SABnzbd, whose
// get_incomplete_path returns a path only for status = Failed. A completed
// job has nothing to retry.
//
// It refuses, before acting on anything, a job ID another actor holds or a
// finalizer is committing (errJobInTransition) and, for a FAILED entry, a job
// the dispatcher already holds (errJobAlreadyQueued). It then refuses, before
// changing any state, a job whose name another job holds, or whose _FAILED_
// download directory cannot be moved back to the path the retry writes to
// (errRetryDirConflict; see restoreFailedDir). A finalizer of the ID that
// starts after the transition claim is checked for once, after the
// registration check and before any state changes (errJobInTransition). One starting later is of an instance a
// RemoveJob marked removed, and persistAndCommit refuses to file it under the
// ID on its own (see jobTransitions).
//
// From before the restore until it returns, the retry holds its name in the
// dispatcher (Dispatcher.ReserveName), so no job can register or be renamed to
// it in between.
//
// The rebuilt job goes through the unwanted-extension check under the action
// configured now (screenUnwanted), unless its entry records an approval; an
// entry filed Blocked is held to that standing as well, whatever named the
// extension. A job the check fails is refused with ErrUnwantedRefused before any state
// changes, and its entry stays as it was; RetryHistoryJobAllowingUnwanted
// approves it instead.
//
// The history entry is deleted on success.
func (app *Application) RetryHistoryJob(ctx context.Context, jobID string) error {
	return app.retryHistoryJob(ctx, jobID, false, nil)
}

// RetryHistoryJobAllowingUnwanted is RetryHistoryJob with the user's approval
// of any unwanted extension the NZB names: the job is queued approved, so it
// is neither refused nor paused by the check, and its files are not removed
// after unpack. It is "Retry anyway" (mode=history&name=retry&allow_unwanted=1).
func (app *Application) RetryHistoryJobAllowingUnwanted(ctx context.Context, jobID string) error {
	return app.retryHistoryJob(ctx, jobID, true, nil)
}

// retryHistoryJob is RetryHistoryJob, with allowUnwanted approving the job
// for the unwanted-extension check, and with prepare, when it is not nil,
// applied to the rebuilt job before its job_files rows are seeded and it is
// registered. A prepare error aborts the retry as any other step's does.
func (app *Application) retryHistoryJob(ctx context.Context, jobID string, allowUnwanted bool, prepare func(*job.Job) error) error {
	// Held for the whole call, so no other lock holder on this job ID
	// interleaves with any step below; see jobTransitions for the finalizer's
	// bounded exception. A retry never waits for it: a second retry of the
	// same job, or one racing that job's finalization or removal, is refused.
	key := jobID
	claim := app.transitions.tryAcquire(key)
	defer claim.release()
	if !claim.holds(key) {
		return fmt.Errorf("app: retry %s: %w", jobID, errJobInTransition)
	}
	if app.retryClaimedHook != nil {
		app.retryClaimedHook(jobID)
	}

	entry, err := app.historyRepo.Get(ctx, jobID)
	if err != nil {
		return err
	}
	if entry.Status != string(constants.StatusFailed) {
		return fmt.Errorf("app: retry %s: only failed jobs can be retried, this one is %q",
			jobID, entry.Status)
	}
	if _, held := app.dispatcher.Job(jobID); held {
		return fmt.Errorf("app: retry %s: %w", jobID, errJobAlreadyQueued)
	}
	// After the registration check and before anything below changes state.
	// A finalizer that started after the claim above proceeds without the
	// lock, and the instance the check found gone may be the one it is
	// filing; see jobTransitions for why this check is late enough.
	if app.transitions.isFinalizing(jobID) {
		return fmt.Errorf("app: retry %s: a finalizer is committing it: %w", jobID, errJobInTransition)
	}

	j, hdr, err := app.rebuildJobFromNZB(*entry)
	if err != nil {
		return err
	}
	// Before anything below changes state, so a refusal leaves the entry
	// and the download directory exactly as they were.
	unwantedFail, err := app.screenUnwanted(j, &hdr, allowUnwanted || entry.Unwanted == unwanted.StateApproved, entry.Unwanted == unwanted.StateBlocked)
	if err != nil {
		return fmt.Errorf("app: retry %s: %w", jobID, err)
	}
	if unwantedFail != "" {
		return fmt.Errorf("app: retry %s: %s: %w", jobID, unwantedFail, ErrUnwantedRefused)
	}

	// The retry writes to, and post-processing reads, downloadDir/<name>; a
	// failed attempt the finalize stage renamed left its bytes under _FAILED_.
	downloadDir := app.downloadDir()
	if err := checkRecordedUnderCurrentBase(entry.Path, downloadDir, app.config.GetGeneral().CompleteDir); err != nil {
		return fmt.Errorf("app: retry %s refused: %w", jobID, err)
	}
	// The name is the directory the restore below moves bytes into, and the
	// registry is what refuses a second job that name, so it is claimed there
	// first: a refusal then happens before anything moves, and no other job can
	// register or be renamed to the name between the restore and the Add (both
	// go through admitNameLocked, which honours the reservation). The claim
	// is released when this call returns, after the restore's undo below (defers
	// run last to first) so the name stays held while that moves the directory
	// back, and after a successful Add, which holds the name itself.
	releaseName, err := app.dispatcher.ReserveName(jobID, j.Name())
	if err != nil {
		return fmt.Errorf("app: retry %s: %w: %w", jobID, errRetryDirConflict, err)
	}
	defer releaseName()
	restoredFrom, err := restoreFailedDir(entry.Path, downloadDir, j.Name())
	if err != nil {
		return fmt.Errorf("app: retry %s: restore download directory: %w", jobID, err)
	}
	restoreKept := false
	defer func() {
		if restoreKept {
			return
		}
		if err := undoRestoreFailedDir(restoredFrom, downloadDir, j.Name()); err != nil {
			app.log.Warn("retry aborted and its download directory could not be moved back "+
				"to the path its history entry records", "job", jobID, "path", restoredFrom, "err", err)
		}
	}()

	m, err := j.Manifest()
	if err != nil {
		return fmt.Errorf("app: retry %s: %w", jobID, err)
	}
	finished, err := app.verifyRetry(ctx, j, m)
	if err != nil {
		return fmt.Errorf("app: retry %s: %w", jobID, err)
	}
	j.ResetForRetry()
	// A failure aborts the retry. A per-file tombstone left by an attempt
	// whose close-handles message never reached the worker sends every
	// refetched article for that file to handleLateDuplicate, unwritten, so
	// a retry that kept it could sit at Fetching making no progress.
	// ErrNotStarted is the one exception: a worker that never ran holds no
	// tombstones. Whether the retry's instance accepts writes at all is the
	// resolver's answer (pipeline.resolveForWrite), and needs no forgetting.
	if app.assembler != nil {
		if err := app.assembler.ForgetJob(ctx, jobID); err != nil && !errors.Is(err, assembler.ErrNotStarted) {
			return fmt.Errorf("app: retry %s: clear the assembler's tombstones: %w", jobID, err)
		}
	}

	if err := writeJobManifest(app.config.GetGeneral().AdminDir, j); err != nil {
		return fmt.Errorf("app: retry %s: %w", jobID, err)
	}
	// Armed once the manifest is on disk, so every return between here and the
	// admission below takes it with it: the prepare, seedJobFiles and the
	// record commit return in this span as well as dispatcher.Add, and a retry
	// that never entered the queue would otherwise leave a manifest no queued
	// job owns until the next start's sweep.
	//
	// Unconditional because the write above always produces a file here: j was
	// rebuilt by BuildIngestJob, which attaches its manifest or fails, and
	// nothing can evict it before dispatcher.Add registers it. Job.Evict's one
	// production call is appResidency.Evict, which finds jobs through the
	// dispatcher: `git grep -n '[a-z]\.Evict()' -- '*.go' ':!*_test.go'` returns 1 line.
	admitted := false
	defer func() {
		if admitted {
			return
		}
		// Not the NZB backup: the history entry still owns it, and a later
		// retry reads it to rebuild the job. reclaim takes the manifest; the
		// entry is still FAILED, so the rule keeps the job's record rows.
		// Anything the recorder buffered for j is dropped by its instance
		// check, since j never became the dispatcher's.
		delCtx, delCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer delCancel()
		app.reclaim(delCtx, jobID)
	}()

	// Inside the defer's scope, and before seedJobFiles and the commit below,
	// which persist the fetch policy a prepare may change.
	if prepare != nil {
		if err := prepare(j); err != nil {
			return fmt.Errorf("app: retry %s: prepare the rebuilt job: %w", jobID, err)
		}
	}

	// Seed any job_files rows this attempt is missing, then commit every
	// file's state through the recorder's synchronous path, immediately before
	// dispatcher.Add. The background flush cannot carry it: its instance check
	// drops state for a job the dispatcher does not hold yet. A file the
	// verification finished keeps complete = 1.
	if app.durable != nil {
		if err := seedJobFiles(ctx, app.durable, j); err != nil {
			return fmt.Errorf("app: retry %s: seed job_files: %w", jobID, err)
		}
		// context.Background(): a client disconnect mid-request must not
		// abort a retry that has already mutated state.
		if err := app.recorder.apply(context.Background(), j, nil, retryFileStates(j)...); err != nil {
			return fmt.Errorf("app: retry %s: commit file state: %w", jobID, err)
		}
	}

	if app.retryRegisteringHook != nil {
		app.retryRegisteringHook(jobID)
	}
	addCtx, addCancel := context.WithTimeout(context.WithoutCancel(ctx), addPersistTimeout)
	addErr := app.dispatcher.Add(addCtx, j, hdr)
	addCancel()
	// A refusal for the name is not reachable here while ReserveName holds
	// it, so none is handled; the retry keeps its name rather than
	// choosing another as AddJob does, because it is the directory holding
	// the bytes the retained progress describes.
	if addErr != nil {
		return addErr
	}
	admitted = true
	restoreKept = true
	for _, fi := range finished {
		app.enqueueResumedCompletion(j, fi, "")
	}

	// Detached for the same reason Add is, and separately bounded so Add's
	// budget is not shared: the job is in dispatch_jobs by now, and a client
	// that disconnected during that write must not leave the old history row
	// behind. history.nzo_id is UNIQUE and the finalize path plain-INSERTs
	// (Repository.AddTx), so a surviving row does not get overwritten — this
	// attempt's finalization fails to persist instead.
	delCtx, delCancel := context.WithTimeout(context.WithoutCancel(ctx), addPersistTimeout)
	defer delCancel()
	if _, err := app.historyRepo.Delete(delCtx, jobID); err != nil {
		app.log.Warn("retry requeued but its history entry could not be deleted; "+
			"this attempt's finalization will fail to write history over the stale entry",
			"job", jobID, "err", err)
	}
	app.emit(Event{Type: "queue_updated"})
	app.emit(Event{Type: "history_updated"})
	return nil
}

// verifyRetry verifies a rebuilt job's written articles before it is
// registered, and installs what was verified on it. It returns the files the
// verification finished by path, which are owed a completion once the job is
// registered.
//
// A retried job is built by BuildIngestJob, which attaches its manifest, so
// Hydrate would return early and never verify it; this is its verification.
//
//  1. Shape check: every row must name an article inside its file's range in
//     the rebuilt job's file table. On a mismatch every row of the job is deleted,
//     unread.
//  2. complete is cleared on every file, because post-processing may have
//     repaired, moved or deleted the bytes since they were written. The
//     retry therefore reads every file with rows once.
//  3. verifyJobFiles with retry set, so an article an intersection failed is
//     not counted resolved: ResetForRetry is about to clear that failure.
//
// Each step's verdicts are committed through the recorder before the next.
func (app *Application) verifyRetry(ctx context.Context, j *job.Job, m *job.Manifest) ([]int, error) {
	if app.durable == nil {
		return nil, nil
	}
	files, err := app.durable.FileRows(ctx, j.ID())
	if err != nil {
		return nil, fmt.Errorf("read job_files: %w", err)
	}
	rows, err := app.durable.WrittenRows(ctx, j.ID())
	if err != nil {
		return nil, fmt.Errorf("read written_articles: %w", err)
	}
	var reset []durability.FileVerdict
	if !rowsFitManifest(rows, m) {
		app.log.Info("retry: the written rows do not fit the re-parsed NZB; every one is deleted",
			"job", j.ID(), "rows", len(rows))
		rows = nil
		for _, f := range files {
			reset = append(reset, durability.FileVerdict{FileIdx: f.FileIndex, DeleteAll: true, ClearComplete: true})
		}
	} else {
		for _, f := range files {
			reset = append(reset, durability.FileVerdict{FileIdx: f.FileIndex, ClearComplete: true})
		}
	}
	for i := range files {
		files[i].Complete = false
	}
	if len(reset) > 0 {
		if err := app.recorder.apply(ctx, j, reset); err != nil {
			return nil, fmt.Errorf("clear complete: %w", err)
		}
	}
	locate := func(fn string) (jobFile, error) { return app.pipeline.jobFileLocation(j.Name(), fn) }
	res, err := verifyJobFiles(ctx, m.Files(), files, rows, locate, true)
	if err != nil {
		return nil, fmt.Errorf("verify written articles: %w", err)
	}
	if len(res.Verdicts) > 0 {
		if err := app.recorder.apply(ctx, j, res.Verdicts); err != nil {
			return nil, fmt.Errorf("commit verdicts: %w", err)
		}
	}
	cleanUnrecordedRetryFiles(j.Name(), m.Files(), files, app.pipeline.sanitizeOptions(), locate, app.log)
	return installVerification(j, nil, files, rows, res, false, app.log, nil)
}

// rowsFitManifest reports whether every row names an article inside its
// file's range of m (Manifest.ArticleInFile). A retry deletes every row when
// one does not fit: the NZB it re-parsed is not the one the rows describe.
func rowsFitManifest(rows []durability.WrittenRow, m *job.Manifest) bool {
	for _, r := range rows {
		if !m.ArticleInFile(r.FileIdx, r.ArtIdx) {
			return false
		}
	}
	return true
}

// retryFileStates is every file's state of a retried job as its record should
// hold it before the job is registered. Complete is the job's own flag: a file
// verification finished by path was marked complete by installVerification and
// ResetForRetry keeps the flag of a file whose every article is still done.
func retryFileStates(j *job.Job) []durability.FileState {
	p := j.Progress()
	if p == nil {
		return nil
	}
	out := make([]durability.FileState, 0, p.NumFiles())
	for fi := range p.NumFiles() {
		out = append(out, durability.FileState{
			FileIdx:     fi,
			Complete:    p.FileComplete(fi),
			Filename:    p.FileFilename(fi),
			FetchPolicy: uint8(p.FileFetchPolicy(fi)),
		})
	}
	return out
}

// buildDownloaderOptions constructs a downloader.Options from the current
// app config. Used by both New() and ReloadDownloader() to ensure the same
// options are applied consistently.
func (app *Application) buildDownloaderOptions() downloader.Options {
	dl := app.config.GetDownloads()
	maxArtTries := dl.MaxArtTries
	maxArtOpt := dl.MaxArtOpt
	topOnly := dl.TopOnly
	noPenalties := dl.NoPenalties
	propDelay := dl.PropagationDelay
	return downloader.Options{
		MaxArtTries:      maxArtTries,
		MaxArtOpt:        maxArtOpt,
		TopOnly:          topOnly,
		NoPenalties:      noPenalties,
		MaxPenalty:       app.maxPenalty,
		PropagationDelay: time.Duration(propDelay) * time.Minute,
		OnJobHopeless: func(jobID string) {
			app.finalizeHopeless(jobID, hopelessHealthGate)
		},
		HandedOff: app.postProcAdmissions.has,
	}
}

// WithDownloader returns an option that overrides the Application's downloader.
func WithDownloader(d Downloader) func(*Application) {
	return func(a *Application) {
		a.downloader = d
		if ds, ok := d.(DownloaderStats); ok {
			a.downloaderStats = ds
		}
	}
}

// WithLogger returns an option that overrides the Application's logger.
func WithLogger(log *slog.Logger) func(*Application) {
	return func(a *Application) { a.log = log }
}

// WithPostProcStages returns an option that overrides the post-processing stages.
func WithPostProcStages(stages []postproc.Stage) func(*Application) {
	return func(a *Application) { a.customStages = stages }
}

// WithVersion returns an option that sets the application build version.
func WithVersion(v string) func(*Application) {
	return func(a *Application) { a.version = v }
}

// WithEventEmitter returns an option that sets the real-time event broadcaster.
// If e is nil, the application defaults to a no-op dummy emitter.
func WithEventEmitter(e EventEmitter) func(*Application) {
	return func(a *Application) {
		if e != nil {
			a.emitter = e
		} else {
			a.emitter = dummyEmitter{}
		}
	}
}

// newDownloaderLocked builds a downloader over scs that runs at app.speedLimit.
// Every downloader the Application builds comes from here, so none starts
// unlimited while a limit is in force:
// `git grep -n 'downloader[.]New(' -- 'internal/app/*.go' ':!*_test.go'`
// finds 1 line. The caller holds app.mu, or is New before the Application is
// shared.
func (app *Application) newDownloaderLocked(scs []config.Server, opts downloader.Options) *downloader.Downloader {
	servers := make([]*downloader.Server, len(scs))
	for i, sc := range scs {
		servers[i] = downloader.NewServer(sc)
	}
	d := downloader.New(app.dispatcher, servers, app.meter, opts, app.log)
	d.SetSpeedLimit(app.speedLimit)
	return d
}

// SetSpeedLimit updates the download speed limit, for the running downloader
// and every one a later reload builds. bytesPerSec <= 0 means unlimited.
func (app *Application) SetSpeedLimit(bytesPerSec int64) {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.speedLimit = bytesPerSec
	app.downloader.SetSpeedLimit(bytesPerSec)
}

// SetBandwidthMax updates the configured bandwidth ceiling reported to the UI.
func (app *Application) SetBandwidthMax(bytesPerSec int64) {
	app.bandwidthMax.Store(bytesPerSec)
}

// SetBandwidthPerc updates the configured bandwidth percentage reported to the UI.
func (app *Application) SetBandwidthPerc(perc int) {
	app.bandwidthPerc.Store(int32(perc)) //nolint:gosec // G115: perc is bounded 0-100
}

// ErrDownloadDirBusy is SetDownloadDir's refusal: the queue holds a job that
// has not settled.
var ErrDownloadDirBusy = errors.New("download_dir cannot change while the queue holds unfinished jobs")

// SetDownloadDir changes the download directory, refusing a change the queue
// cannot absorb. A job's directory is the base in force when it was queued
// joined with its name, but post-processing re-derives it from the base in
// force at hand-over, so a changed base while a job is registered would point
// post-processing at a directory the job never wrote to.
//
// It therefore refuses with ErrDownloadDirBusy while the dispatcher, when there
// is one, holds any row whose Outcome is not settled: queued, downloading,
// paused, and a job handed to post-processing, which stays registered at
// Fetching until the finalizer's CancelJob (see reportDownloadComplete).
// Setting the value already in force succeeds regardless. A job queued between
// the check and the swap is not covered. The caller is responsible for
// creating the directory.
func (app *Application) SetDownloadDir(dir string) error {
	if filepath.Clean(dir) == filepath.Clean(app.downloadDir()) {
		return nil
	}
	for _, row := range app.dispatcher.List() {
		if !row.View.Outcome.IsSettled() {
			return ErrDownloadDirBusy
		}
	}
	app.mu.Lock()
	app.config.With(func(c *config.Config) {
		c.General.DownloadDir = dir
	})
	if app.pipeline != nil {
		app.pipeline.mu.Lock()
		app.pipeline.downloadDir = dir
		app.pipeline.mu.Unlock()
	}
	app.mu.Unlock()
	// --- No lock held below this line ---
	app.log.Info("download dir updated", "dir", dir)
	return nil
}

// SetCompleteDir updates the complete directory used for new jobs.
// enqueuePostProc derives a job's FinalDir from the complete directory in
// force when the job is handed to post-processing, so a change applies to jobs
// still queued at that point. The caller is responsible for creating the
// directory.
func (app *Application) SetCompleteDir(dir string) {
	app.mu.Lock()
	app.config.With(func(c *config.Config) {
		c.General.CompleteDir = dir
	})
	app.mu.Unlock()
	// --- No lock held below this line ---
	app.log.Info("complete dir updated", "dir", dir)
}

// PauseDownloads records a user pause, stops any low-disk auto-resume watch,
// pauses the dispatcher queue and downloader (cancelling in-flight fetches and
// flushing the speed meter), and broadcasts queue_updated.
func (app *Application) PauseDownloads() {
	app.mu.Lock()
	app.pauseReason = pauseReasonUser
	app.stopLowDiskWatchLocked()
	app.dispatcher.Pause()
	app.downloader.Pause()
	app.mu.Unlock()
	// --- No lock held below this line ---
	app.emit(Event{Type: "queue_updated"})
}

// ResumeDownloads lifts any pause, user or low-disk, through resumeLocked,
// and broadcasts queue_updated.
func (app *Application) ResumeDownloads() {
	app.mu.Lock()
	app.resumeLocked()
	app.mu.Unlock()
	// --- No lock held below this line ---
	app.emit(Event{Type: "queue_updated"})
}

// resumeLocked is the body of both queue-wide resumes, ResumeDownloads and
// the low-disk auto-resume in tryAutoResumeLowDisk —
// `git grep -n 'app[.]resumeLocked()' -- '*.go' ':!*_test.go'` finds 2
// lines, one in each. It clears the pause
// reason, stops any low-disk auto-resume watch, resumes the dispatcher queue
// and downloader, and asks for a stall re-evaluation (R19): a job parked by a
// storage fault during the pause, such as an ENOSPC write, is otherwise left
// stalled until the next interval. ReevaluateStalls never blocks, so it is
// safe under app.mu. The caller holds app.mu.
func (app *Application) resumeLocked() {
	app.pauseReason = pauseReasonNone
	app.lowDiskWarned = false
	app.stopLowDiskWatchLocked()
	app.dispatcher.Resume()
	app.downloader.Resume()
	app.ReevaluateStalls()
}

// DisconnectAll drops all idle NNTP connections. Workers stay alive and
// will re-dial lazily when new work arrives.
func (app *Application) DisconnectAll() {
	app.mu.Lock()
	defer app.mu.Unlock()
	app.downloader.DisconnectAll()
}

// UnblockServer clears any active penalty on the named server, returning
// it to the dispatch pool immediately. Returns false if the server is not
// found.
func (app *Application) UnblockServer(name string) bool {
	app.mu.Lock()
	defer app.mu.Unlock()
	return app.downloader.UnblockServer(name)
}

// handleLowDisk is invoked by the assembler worker goroutine when free space
// on the target directory drops below the configured threshold. Under app.mu
// (matching PauseDownloads and ResumeDownloads so concurrent pause/resume
// transitions never leave dispatcher and downloader out of sync), it pauses
// both the dispatcher queue (setting sched.Queue.paused / GlobalPause, which
// makes /api?mode=queue and /api?mode=status report paused:true and gates
// every new state move in Advance — including Assessing, Repairing,
// Extracting, and Finalizing entry — while leaving any worker already launched
// before the pause running to completion) and the downloader, records
// pauseReasonLowDisk unless a user pause is already active, and starts the
// recurring free-space watch so downloads auto-resume once free space recovers
// at or above the threshold.
func (app *Application) handleLowDisk(dir string, freeBytes int64) {
	app.mu.Lock()
	// The assembler calls this every diskCheckInterval writes for as long as
	// free space stays below the floor; only the first call after a resume
	// warns, whether or not a user pause is already in force.
	transition := !app.lowDiskWarned
	app.lowDiskWarned = true
	if app.pauseReason != pauseReasonUser {
		app.pauseReason = pauseReasonLowDisk
	}
	app.dispatcher.Pause()
	app.downloader.Pause()
	if app.pauseReason == pauseReasonLowDisk && !app.stopping.Load() && !app.stopped.Load() && app.lowDiskRecheckInterval > 0 && app.lowDiskCancel == nil {
		watchCtx, cancel := context.WithCancel(app.ctx)
		app.lowDiskCancel = cancel
		interval := app.lowDiskRecheckInterval
		app.lowDiskWg.Go(func() {
			app.watchLowDisk(watchCtx, dir, interval)
		})
	}
	app.mu.Unlock()
	level := slog.LevelDebug
	if transition {
		level = slog.LevelWarn
	}
	app.log.Log(context.Background(), level, "low disk space, downloads paused",
		"dir", dir,
		"freeMB", freeBytes/(1024*1024))
	app.emit(Event{Type: "queue_updated"})
}

func (app *Application) stopLowDiskWatchLocked() {
	if app.lowDiskCancel != nil {
		app.lowDiskCancel()
		app.lowDiskCancel = nil
	}
}

func (app *Application) stopLowDiskWatch() {
	app.mu.Lock()
	if app.pauseReason == pauseReasonLowDisk {
		app.pauseReason = pauseReasonNone
	}
	app.stopLowDiskWatchLocked()
	app.mu.Unlock()
	app.lowDiskWg.Wait()
}

func (app *Application) watchLowDisk(ctx context.Context, dir string, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if app.tryAutoResumeLowDisk(ctx, dir) {
				return
			}
		}
	}
}

func (app *Application) tryAutoResumeLowDisk(ctx context.Context, dir string) bool {
	probeDir := dir
	probeCtx, cancel := context.WithTimeout(ctx, lowDiskProbeTimeout)
	free, err := app.diskProbe.FreeBytes(probeCtx, probeDir)
	if errors.Is(err, os.ErrNotExist) {
		if dlDir := app.downloadDir(); dlDir != "" && dlDir != probeDir {
			probeDir = dlDir
			free, err = app.diskProbe.FreeBytes(probeCtx, probeDir)
		}
	}
	cancel()
	if err != nil {
		app.log.Warn("low-disk auto-resume check failed", "dir", probeDir, "err", err)
		return false
	}
	// Exact complement of assembler.checkDiskSpace's `free < minFreeBytes`
	// check (internal/assembler/assembler.go): min_free_space is itself the
	// user-configured reserve margin. On Linux filesystems where fallocate
	// succeeds (internal/assembler/preallocate_linux.go), already-open files
	// preallocated their full ExpectedSize on their first segment write, so
	// subsequent writes to those open files do not consume additional blocks
	// (opening the next file, or writing on non-Linux / filesystems without
	// fallocate support where preallocateFile is a no-op, may still allocate
	// blocks and re-trip handleLowDisk if free space drops below MinFreeBytes).
	if free < app.assembler.MinFreeBytes() {
		return false
	}

	app.mu.Lock()
	if app.pauseReason != pauseReasonLowDisk || app.stopping.Load() || app.stopped.Load() {
		app.mu.Unlock()
		return true
	}
	app.resumeLocked()
	app.mu.Unlock()
	app.log.Info("disk space recovered, downloads auto-resumed",
		"dir", probeDir,
		"freeMB", free/(1024*1024))
	app.emit(Event{Type: "queue_updated"})
	return true
}

// ServerStatus returns a point-in-time snapshot of all servers,
// including per-connection article activity. Returns nil when the
// downloader reports no statistics: one WithDownloader injected that is not
// a DownloaderStats.
func (app *Application) ServerStatus() []downloader.ServerSnapshot {
	app.mu.Lock()
	defer app.mu.Unlock()
	if app.downloaderStats != nil {
		return app.downloaderStats.ServerStatus()
	}
	return nil
}

// InFlightArticles returns the count of active in-flight article fetches per
// registered job ID, or nil when the downloader reports no statistics.
func (app *Application) InFlightArticles() map[string]int {
	app.mu.Lock()
	ds := app.downloaderStats
	app.mu.Unlock()
	// --- No lock held below this line ---
	if ds != nil {
		return ds.InFlightArticles()
	}
	return nil
}

// hopelessTrigger names which detector declared a job hopeless while it was
// still downloading.
type hopelessTrigger uint8

const (
	// hopelessEarlyAbort is the pipeline's early-abort heuristic
	// (Job.CheckEarlyAbort): most resolved articles failed and par2 coverage is absent, insufficient or unknown.
	hopelessEarlyAbort hopelessTrigger = iota
	// hopelessHealthGate is the downloader's Early Health Gate: the job's
	// RepairState is Hopeless.
	hopelessHealthGate
)

// finalizeHopeless hands the job registered under jobID to post-processing with
// the reason hopelessReason gives for trigger. It is the body of both
// detectors' callbacks: the pipeline's onJobHopeless and the downloader's
// OnJobHopeless. The reason is worded from the instance it hands over.
func (app *Application) finalizeHopeless(jobID string, trigger hopelessTrigger) {
	j, ok := app.dispatcher.Job(jobID)
	if !ok {
		return
	}
	app.finalizeRegistered(j, hopelessReason(j, trigger), true)
}

// hopelessReason is the failure reason of a job a detector declared hopeless,
// and it is never "". failMsgForJob's verdict comes first, since it words the
// job's figures as they stand; when it has none, as for a job the early-abort
// heuristic stopped while its RepairState is RepairUnknown, the reason
// names the trigger.
func hopelessReason(j *job.Job, trigger hopelessTrigger) string {
	if msg := failMsgForJob(j); msg != "" {
		return msg
	}
	if trigger == hopelessEarlyAbort {
		return "Aborted: 80%+ of resolved articles failed (DMCA'd or expired)"
	}
	return "Aborted: failed articles exceeded the job's repair capacity. Job is beyond repair"
}

func failMsgForJob(j *job.Job) string {
	if j == nil {
		return ""
	}
	return failMsgForCounters(j.Progress(), string(j.RepairState()), j.RecoveryBytes(), j.RecoveryFiles(), j.RepairState().Hopeless())
}

type failureByteCounters interface {
	FailedBytes() int64
	ContentFailedBytes() int64
	ExpectedBytes() int64
}

func failMsgForCounters(p failureByteCounters, state string, recBytes int64, recFiles int, hopeless bool) string {
	if p == nil {
		return ""
	}

	// Promoted scalars and JobProgress, never job.Manifest(): failMsgForJob's
	// callers (hopelessReason, and appRunner's failHopeless
	// and runPostProc) check no residency first, and a manifest read on an
	// evicted job fails with job.ErrNotResident.
	//
	// Two different failure figures, and the difference matters. The
	// all-failed check below asks "did everything we set out to fetch fail",
	// so its numerator and denominator must cover the same file set —
	// FailedBytes against ExpectedBytes. The repair checks after it ask "is
	// the damage larger than what can rebuild it", which is a question about
	// content only: a failed par2 file is lost capacity, not damage, and
	// there is nothing to repair it with or any reason to.
	totalFailed := p.FailedBytes()
	if totalFailed == 0 {
		return ""
	}
	contentFailed := p.ContentFailedBytes()

	// If ALL bytes the job set out to fetch failed, it is hopeless regardless
	// of par2. job.TotalBytes() would also count deferred recovery volumes
	// that were never dispatched and so can never appear in the failed total,
	// making this comparison impossible to satisfy for an on-demand-par2 job
	// whose content entirely failed — hence ExpectedBytes.
	if totalFailed >= p.ExpectedBytes() {
		return fmt.Sprintf(
			"Aborted: All articles failed (%.1f MB). Job is beyond repair",
			float64(totalFailed)/(1024*1024),
		)
	}

	failedMB := float64(contentFailed) / (1024 * 1024)

	// The verdict itself lives in job.RepairStateFrom, which the dispatcher's
	// Early Health Gate and the queue listing also read. Only the wording of
	// each outcome belongs here: when these sites derived the comparison
	// separately they drifted, and appRunner.failHopeless passes this
	// function's result into maybeFinalizeJob with no fallback string — so a
	// hopeless verdict this function does not word hands the job over with an
	// empty reason and shows the user nothing. (The hopeless detectors'
	// callbacks go through hopelessReason, which words a "" by its trigger.)
	switch state {
	case string(job.RepairIntact), string(job.RepairPossible), string(job.RepairUnknown):
		// RepairIntact: only par2 failed, so there is nothing to repair and
		// the job merely cannot be verified. RepairPossible: within capacity.
		// RepairUnknown: par2 present but unrecognized, so capacity is
		// unmeasured rather than absent. All three proceed to
		// post-processing.
		return ""
	case string(job.RepairBeyondCapacity):
		// Capacity may be understated if some plainly-named par2 file also
		// carries slices, so this errs toward aborting.
		recoveryMB := float64(recBytes) / (1024 * 1024)
		return fmt.Sprintf(
			"Aborted: %.1f MB failed, exceeds repair capacity of %.1f MB (%d recovery volumes). Job is beyond repair",
			failedMB, recoveryMB, recFiles,
		)
	case string(job.RepairNoCapacity):
		return fmt.Sprintf(
			"Aborted: %.1f MB failed with no par2 files available. Job is beyond repair",
			failedMB,
		)
	default:
		// A state added to job.RepairState that nobody taught this function
		// to word. Falling through to "" would be the precise failure the
		// comment above warns about: Hopeless() is opt-in per state and the
		// wording above is opt-in per state, as two separate lists, so a new
		// hopeless state would fail the job at Assessing while this returned
		// no reason at all — and appRunner.failHopeless hands that straight to
		// maybeFinalizeJob with no fallback, showing the user nothing.
		//
		// TestFailMsgForJob_WordsEveryHopelessState fails when a state reaches
		// here; this arm only bounds the damage until someone reads it.
		if hopeless {
			return fmt.Sprintf(
				"Aborted: %.1f MB failed (%s). Job is beyond repair",
				failedMB, state,
			)
		}
		return ""
	}
}

// writeNZBBackup stores rawNZB gzipped under nzbDir and returns the basename
// it used, which the caller records on the job so a retry can find it again.
//
// The file keeps the name the NZB was submitted under, because admin/nzb/ is
// browsed by hand to find an NZB to re-add or inspect. When that name is
// already taken it takes the same ".1"/".2" suffix uniqueName gives
// colliding job names, rather than overwriting and losing the earlier NZB.
//
// Choosing the name and creating the file are one step. The content is staged
// under a private name and then hard-linked to the chosen one, and link fails
// with fs.ErrExist rather than replace, so a writer that loses a race for a
// name chooses the next one. So the name a call gets back was created by that
// call, and AddJob's failure cleanup, which removes it, cannot remove another
// ingest's backup. The link below is the one Root.Link call in non-test code
// under internal/app: `git grep -n 'root\.Link(' -- 'internal/app/*.go' ':!*_test.go'`
// returns 1 line. The staged file is complete and synced before it is linked,
// so a backup name shows complete content; the directory is not synced, as
// before.
//
// It needs a filesystem that supports hard links for admin/nzb. Where link
// fails for any reason but an existing name, no backup is written and the
// job is not retryable (AddJob logs it).
//
// chosen, when non-nil, runs after each name is chosen and before the link
// that claims it.
func writeNZBBackup(nzbDir, filename string, rawNZB []byte, chosen func(name string)) (string, error) {
	// Normalize before compressing: a caller's rawNZB is only guaranteed to
	// be "whatever dirscanner's extension-driven single unwrap produced,"
	// which can still carry an envelope layer nzb.Parse's own
	// content-driven single unwrap silently peeled for parsing alone (see
	// TestWriteNZBBackup_AlreadyEnvelopedInputIsNormalized). Parse does not
	// call StripEnvelope itself — it keeps its own single peel — but
	// running rawNZB through StripEnvelope here, before compressing, means
	// this function never persists less-plain bytes than what Parse actually
	// consumed.
	plain, err := nzb.StripEnvelope(rawNZB, nzb.ParserLimits{})
	if err != nil {
		return "", fmt.Errorf("normalize NZB before backup: %w", err)
	}
	staged, err := stageGzFile(nzbDir, plain)
	if err != nil {
		return "", err
	}
	// Every name below is resolved through a handle on nzbDir, as
	// removeNZBBackupIn does, so a name derived from the submitted filename
	// cannot reach outside it. The name is also one path element:
	// filepath.Base leaves no separator and the ".gz" suffix rules out "." and "..".
	root, err := os.OpenRoot(nzbDir)
	if err != nil {
		return "", errors.Join(fmt.Errorf("open NZB backup directory: %w", err), os.Remove(staged))
	}
	defer func() { _ = root.Close() }()
	stagedName := filepath.Base(staged)
	// The backup name is a second link to the same inode; this removes only
	// the staging name.
	defer func() { _ = root.Remove(stagedName) }() //nolint:errcheck // a leftover hidden .staging name links the published backup's inode and costs only its entry

	base := filepath.Base(filename)
	for range maxNZBBackupAttempts {
		name := uniqueName(base, func(candidate string) bool {
			// Lstat, not Stat, for the reason given on fsutil.GetUniqueRelPath:
			// this decides whether a name is free, and Stat answers about a
			// link's target, so a dangling symlink here would read as free and
			// burn an attempt on a link that must refuse it. The link below is
			// the authority; a name it refuses is seen by this on the next
			// pass, and maxNZBBackupAttempts bounds the passes.
			_, err := root.Lstat(candidate + ".gz")
			return err == nil
		})
		if chosen != nil {
			chosen(name + ".gz")
		}
		err := root.Link(stagedName, name+".gz")
		if err == nil {
			return name + ".gz", nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("publish NZB backup %s: %w", name+".gz", err)
		}
	}
	return "", fmt.Errorf("no free NZB backup name from %q after %d attempts", base, maxNZBBackupAttempts)
}

// maxNZBBackupAttempts bounds writeNZBBackup's choose-and-link loop. A link
// refusal means another writer took the name after it was chosen; the bound
// stops a pathological directory from spinning here.
const maxNZBBackupAttempts = 64

// stageGzFile writes data gzipped and fsynced to a new uniquely named file in
// dir and returns its path. The name starts with "." and ends ".staging", so
// it is never a backup name, which ends ".gz". On error nothing is left
// behind.
func stageGzFile(dir string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, ".nzb-*.staging")
	if err != nil {
		return "", fmt.Errorf("stage NZB backup: %w", err)
	}
	path := f.Name()
	gz := gzip.NewWriter(f)
	_, err = gz.Write(data)
	if err == nil {
		err = gz.Close()
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", errors.Join(fmt.Errorf("stage NZB backup: %w", err), os.Remove(path))
	}
	return path, nil
}

// NNTPTestResult holds outcome metrics for an on-demand NNTP server test connection.
type NNTPTestResult struct {
	Latency                 time.Duration
	ConnectionLimitExceeded bool
}

// TestNNTPServer dials an NNTP server to verify connectivity and credentials.
//
//testdouble:allow SABnzbd test_nntp_server API implementation
func (a *Application) TestNNTPServer(ctx context.Context, srv config.Server) (NNTPTestResult, error) {
	start := time.Now()
	log := slog.Default()
	if a != nil && a.log != nil {
		log = a.log.With("component", "nntp_test")
	}
	conn, err := nntp.Dial(ctx, srv, nntp.WithLogger(log))
	if err != nil {
		return NNTPTestResult{
			ConnectionLimitExceeded: errors.Is(err, nntp.ErrServerUnavailable),
		}, err
	}
	_ = conn.Close() //nolint:errcheck // test connection; close error is irrelevant
	return NNTPTestResult{
		Latency: time.Since(start),
	}, nil
}
