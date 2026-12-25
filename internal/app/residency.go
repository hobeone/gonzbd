package app

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"sync"

	"github.com/hobeone/gonzbd/internal/dispatch"
	"github.com/hobeone/gonzbd/internal/durability"
	"github.com/hobeone/gonzbd/internal/job"
	"github.com/hobeone/gonzbd/internal/keyedlatch"
	"github.com/hobeone/gonzbd/internal/storagefault"
)

// recordReader is what verification reads of the article record.
type recordReader interface {
	FileRows(ctx context.Context, jobID string) ([]durability.FileRow, error)
	WrittenRows(ctx context.Context, jobID string) ([]durability.WrittenRow, error)
}

// appResidency is the production dispatch.Residency: it loads a job's article
// list from the gzip-JSON file the ingest path wrote, over the file table the
// job already holds, verifies a restored job's written articles against the
// bytes on disk before attaching them, and drops the manifest again.
//
// It holds no registry of its own. The lookup function is the dispatcher's,
// which is what keeps "which jobs exist" a single owner (Rule 2) rather than
// two maps that can disagree.
type appResidency struct {
	lookup func(string) (*job.Job, bool)
	dir    string
	store  recordReader // nil when there is no history database
	log    *slog.Logger

	// locate resolves a recorded filename of the named job to the directory
	// and name its writer used (pipeline.jobFileLocation). commit applies verdicts through the
	// recorder's synchronous path. finished receives each file the verifier
	// finished by path, once the job is attached; peek is the archive peek
	// run on each such file before it is marked complete (installVerification),
	// whose failure message finished carries to the Resumed completion;
	// parked receives the fault of a verification that could not complete;
	// onVerifyChange, when non-nil, is called with mu released after a job
	// enters or leaves verification. All six are set by New before anything
	// can hydrate.
	locate         func(jobName, filename string) (jobFile, error)
	commit         func(ctx context.Context, j *job.Job, v []durability.FileVerdict) error
	finished       func(j *job.Job, fileIdx int, failMsg string)
	peek           func(j *job.Job, fileIdx int) string
	parked         func(j *job.Job, f *storagefault.Fault)
	onVerifyChange func()

	// hydrating holds a claim on each job ID a Hydrate is in flight for,
	// released when it returns; cancels holds the cancel of the context it
	// runs under, which is how Evict ends it rather than waiting for its
	// reads. Under mu, an ID is in cancels exactly while a hydration holds
	// its claim. Both change only under mu
	// (`git grep -n 'r\.hydrating\.\(TryClaim\|Release\)(' -- 'internal/app/*.go' ':!*_test.go'`
	// returns 3 lines: the claim, the release of a claim taken for a job
	// already resident, and the deferred release). The resident job's claim
	// is taken and given back inside one mu span and never enters cancels, so
	// no holder of mu sees it.
	//
	// verifying holds each job ID currently inside verifyAndAttach with at
	// least one recorded written row. Guarded by mu; updated by setVerifying.
	mu        sync.Mutex
	hydrating keyedlatch.Latch
	cancels   map[string]context.CancelFunc
	verifying map[string]bool
}

func newAppResidency(lookup func(string) (*job.Job, bool), dir string, store recordReader, log *slog.Logger) *appResidency {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return &appResidency{
		lookup:    lookup,
		dir:       dir,
		store:     store,
		log:       log,
		cancels:   make(map[string]context.CancelFunc),
		verifying: make(map[string]bool),
	}
}

// VerifyingJobs returns a snapshot of the job IDs currently verifying their
// recorded files against disk during hydration, or nil when none are active.
func (r *appResidency) VerifyingJobs() map[string]bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.verifying) == 0 {
		return nil
	}
	return maps.Clone(r.verifying)
}

func (r *appResidency) setVerifying(id string, active bool) {
	r.mu.Lock()
	if active {
		if r.verifying == nil {
			r.verifying = make(map[string]bool)
		}
		r.verifying[id] = true
	} else {
		delete(r.verifying, id)
	}
	cb := r.onVerifyChange
	r.mu.Unlock()
	// --- No lock held below this line ---
	if cb != nil {
		cb()
	}
}

// Hydrate makes the job's articles resident. It may block on disk I/O; the
// dispatcher calls it with no lock held (ports.go).
//
// It needs the file table the restore pass (Application.restoreProgress) or
// ingest attached, and refuses a job without one. The manifest is built from
// that table and the article list in the job's manifest file. A job with a
// file not yet verified in this process — every file of a job the restore
// pass seeded, at its first hydration — has its written articles verified
// first (verifyJobFiles) and the verdicts committed before its articles are
// attached; if either fails, nothing is attached and no file is marked
// verified, so the next hydration verifies again. The attach installs every
// file's verification in the same step (installVerification); a file whose
// install errors is logged and stays unverified with the articles attached;
// AllVerified is then false,
// and the next hydration after an eviction verifies again. The branch keys on
// Job.AllVerified, never on the table: a job whose every file was verified
// here (or that was ingested here, which has nothing to verify) has an
// authoritative progress record, and gets its articles back alone
// (Job.AttachArticles). A retry verifies its rebuilt job itself
// (Application.verifyRetry). A verification that could not complete for a
// reason about the device is parked through the stall and returned wrapping
// dispatch.ErrResidencyFault, which the dispatcher does not settle.
//
// One hydration of a job runs at a time. A call that finds one in flight
// waits for it, and is done if it attached; if it did not — it was cancelled,
// by its caller or by Evict, its own deadline passed, or it faulted — the
// waiter starts its own, under its own ctx. The waiter does not report the
// other's failure as its own: Dispatcher.reconcileResidency settles a job
// Failed on a hydration error that is neither a context error nor a residency
// fault, so a tick's hydration that waited on a rename's load of the job
// (Dispatcher.SetName's LoadProgress, under setNameLoadTimeout) must not turn
// that load's deadline into such an error.
func (r *appResidency) Hydrate(ctx context.Context, id string) error {
	j, ok := r.lookup(id)
	if !ok {
		return fmt.Errorf("residency: hydrate %s: no such job", id)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	for {
		r.mu.Lock()
		if r.hydrating.TryClaim(id) {
			// Taken and, for a resident job, given back in one mu span, so
			// Evict, which looks under mu, never finds it; a waiter that
			// finds it wakes at once and goes round again.
			if j.Resident() {
				r.hydrating.Release(id)
				r.mu.Unlock()
				return nil
			}
			if r.cancels == nil {
				r.cancels = make(map[string]context.CancelFunc)
			}
			r.cancels[id] = cancel
			r.mu.Unlock()
			break
		}
		r.mu.Unlock()
		if err := r.hydrating.Wait(ctx, id); err != nil {
			return err
		}
	}

	defer func() {
		r.mu.Lock()
		delete(r.cancels, id)
		r.hydrating.Release(id)
		r.mu.Unlock()
	}()

	ft := j.Files()
	if ft == nil {
		return fmt.Errorf("residency: hydrate %s: no file table attached: the restore pass did not run or could not rebuild this job's structure from job_files", id)
	}
	arts, err := r.readArticles(ctx, id)
	if err != nil {
		return fmt.Errorf("residency: hydrate %s: %w", id, err)
	}
	m, err := job.NewManifestFromArticles(ft, arts)
	if err != nil {
		return fmt.Errorf("residency: hydrate %s: %w", id, err)
	}
	if j.AllVerified() {
		_, err := j.AttachArticles(m, nil)
		return err
	}
	// No store means no restored job (restoreProgress), and only the restore
	// pass seeds an unverified file.
	if r.store == nil {
		return fmt.Errorf("residency: hydrate %s: a file is unverified and there is no record store to verify it from", id)
	}
	files, rows, err := r.readRecord(ctx, id)
	if err != nil {
		return r.fault(ctx, j, storagefault.Classify("read record", "", err), err)
	}
	if len(rows) > 0 {
		r.setVerifying(id, true)
		defer r.setVerifying(id, false)
	}
	return r.verifyAndAttach(ctx, j, m, files, rows)
}

// verifyAndAttach is Hydrate's verifying branch: verify the record it read,
// commit the verdicts, and only then attach the job's articles and install
// what was verified, which marks every file verified. The attach and the
// install are one step (installVerification with m), so the job never reads
// as resident with a verified article not yet Done. m was built over the
// table attached to j.
func (r *appResidency) verifyAndAttach(ctx context.Context, j *job.Job, m *job.Manifest,
	files []durability.FileRow, rows []durability.WrittenRow) error {
	locate := func(fn string) (jobFile, error) { return r.locate(j.Name(), fn) }
	res, err := verifyJobFiles(ctx, m.Files(), files, rows, locate, false)
	if err != nil {
		f := storagefault.Classify("verify", "", err)
		if vf, ok := errors.AsType[*errVerifyFault](err); ok {
			f = storagefault.Classify("verify", vf.File, vf.Err)
		}
		return r.fault(ctx, j, f, err)
	}
	if len(res.Verdicts) > 0 {
		if err := r.commit(ctx, j, res.Verdicts); err != nil {
			return r.fault(ctx, j, storagefault.Classify("commit verdicts", "", err), err)
		}
	}
	if j.State().State == job.Fetching {
		cleanUnrecordedFetchingFiles(j.Name(), files, locate, r.log)
	}
	// The message is a fact about the job, not the file: only the peek that
	// moved the job to Blocked returns one, and the first completion queued
	// may be an unflagged file's, which would file the job without the names.
	// So the first message goes to every completion of this hydration.
	var failMsg string
	var peek func(int)
	if r.peek != nil {
		peek = func(fi int) {
			if msg := r.peek(j, fi); failMsg == "" {
				failMsg = msg
			}
		}
	}
	finished, err := installVerification(j, m, files, rows, res, true, r.log, peek)
	if err != nil {
		return err
	}
	for _, fi := range finished {
		r.finished(j, fi, failMsg)
	}
	return nil
}

// readRecord reads a job's job_files and written_articles rows.
func (r *appResidency) readRecord(ctx context.Context, id string) ([]durability.FileRow, []durability.WrittenRow, error) {
	files, err := r.store.FileRows(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	rows, err := r.store.WrittenRows(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	return files, rows, nil
}

// fault returns a failed verification's error. A context error is returned
// as it is; anything else parks the job and is marked a residency fault, so
// the dispatcher leaves the job's outcome alone. An error that comes back
// after ctx ended is returned wrapping ctx's error, whatever it carries
// itself: Evict cancels a tick's hydration while the tick's own context is
// live, and Dispatcher.reconcileResidency settles the job Failed on a
// hydration error it cannot identify as a context error.
func (r *appResidency) fault(ctx context.Context, j *job.Job, f *storagefault.Fault, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil && !errors.Is(err, ctxErr) {
		return fmt.Errorf("residency: hydrate %s: %w: %w", j.ID(), ctxErr, err)
	}
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("residency: hydrate %s: %w", j.ID(), err)
	}
	r.parked(j, f)
	return fmt.Errorf("residency: hydrate %s: %w: %w", j.ID(), dispatch.ErrResidencyFault, err)
}

// installVerification installs one verification's outcome (verificationsOf)
// on a job that has no other record yet, and returns the files the verifier
// finished by path (finishInstalled).
//
// With m non-nil — a hydration — it attaches m and installs every file in one
// step (job.Job.AttachArticles): the job is registered, and a downloader pass
// that found it resident with a verified article not yet Done would fetch that
// article again (#1066). An error is the attach's refusal, with nothing
// installed. With m nil — a retry — the job's content is already attached,
// and each file's outcome is applied in one step under the job's content lock
// (job.Job.InstallFileVerification); the files go in one after another, which
// is sound because the rebuilt job is not registered with the dispatcher until
// the retry admits it, so no downloader pass can reach it.
func installVerification(j *job.Job, m *job.Manifest, files []durability.FileRow, rows []durability.WrittenRow,
	res verifyResult, restorePolicy bool, log *slog.Logger, peek func(fileIdx int)) (finished []int, err error) {
	vs := verificationsOf(files, rows, res, restorePolicy)
	var installs []job.FileInstall
	if m != nil {
		if installs, err = j.AttachArticles(m, vs); err != nil {
			return nil, err
		}
	} else {
		installs = make([]job.FileInstall, len(vs))
		for k, v := range vs {
			installs[k].Dropped, installs[k].Err = j.InstallFileVerification(v)
		}
	}
	return finishInstalled(j, vs, installs, log, peek), nil
}

// verificationsOf builds each file's verification outcome, one per file in
// files, for job.Job.AttachArticles or job.Job.InstallFileVerification, which
// own the order within a file: the recorded filename; the recorded fetch
// policy when restorePolicy is set; the rows, which for a complete=1 file are
// all its rows with every other article of its range failed, and for a
// complete=0 file the rows its read-back verified; the articles an
// intersection failed; and, for a complete=1 file or one the verifier
// finished, the settled CRC. A row that cannot be placed costs its own article
// (Standing Design Rule 3). A hydration restores the policy because the record
// is the current truth; a retry re-derives it. The policy's one writer records
// every change it makes, and the recorder's next flush writes it
// (job.Job.TakeFetchPolicyChanges), so the persisted value catches up to memory
// within a flush. A restored FetchIfNeeded stays held.
//
// Failed bits are in memory only, so what a restart re-derives is all there is:
// a complete=1 file's failed set is the complement of its rows, while a
// complete=0 file's earlier permanent failures are not restored — those
// articles are Outstanding and are fetched again.
func verificationsOf(files []durability.FileRow, rows []durability.WrittenRow,
	res verifyResult, restorePolicy bool) []job.FileVerification {
	byFile := rowsByFile(rows)
	setComplete := make(map[int]bool, len(res.Verdicts))
	for _, v := range res.Verdicts {
		if v.SetComplete {
			setComplete[v.FileIdx] = true
		}
	}
	vs := make([]job.FileVerification, 0, len(files))
	for _, f := range files {
		fi := f.FileIndex
		v := job.FileVerification{
			FileIdx:       fi,
			Filename:      f.Filename,
			RestorePolicy: restorePolicy,
			Policy:        job.FetchPolicy(f.FetchPolicy),
			Complete:      f.Complete,
			Rows:          res.Verified[fi],
			Failed:        res.Failed[fi],
			Settle:        setComplete[fi],
		}
		if f.Complete {
			v.Rows = byFile[fi]
		}
		vs = append(vs, v)
	}
	return vs
}

// finishInstalled reports each installed verification's outcome and returns
// the files the verifier finished by path. installs[k] is what installing
// vs[k] did. A file whose install failed is logged and left alone.
//
// Each finished file (Settle) is then peeked and marked complete
// (job.Job.MarkFileComplete), in that order, while the manifest is certainly
// attached; the completion the caller then queues (FileComplete.Resumed) runs
// only the steps that read progress, so it lands even if the job is evicted
// first.
//
// peek, when non-nil, is the archive peek for a finished file. It runs with no
// job lock held, between the install and the mark, because the mark is what
// lets the download-complete report take the job to Assessing: a last file
// marked first could reach post-processing unpeeked. A retry passes nil: its
// job is not registered yet, and the peek reads the registered job's unwanted
// state.
func finishInstalled(j *job.Job, vs []job.FileVerification, installs []job.FileInstall,
	log *slog.Logger, peek func(fileIdx int)) (finished []int) {
	for k, v := range vs {
		fi := v.FileIdx
		if err := installs[k].Err; err != nil {
			log.Warn("residency: install verified rows", "job", j.ID(), "fileidx", fi, "err", err)
			continue
		}
		if dropped := installs[k].Dropped; dropped > 0 {
			log.Warn("residency: dropped written rows that do not belong to their file; their articles are fetched again",
				"job", j.ID(), "fileidx", fi, "dropped", dropped)
		}
		if v.Settle {
			if peek != nil {
				peek(fi)
			}
			if err := j.MarkFileComplete(fi); err != nil {
				log.Warn("residency: mark a finished file complete", "job", j.ID(), "fileidx", fi, "err", err)
				continue
			}
			finished = append(finished, fi)
		}
	}
	return finished
}

// Evict drops the manifest. Progress stays resident by design.
//
// A hydration of the job in flight is cancelled and then waited for, and so
// is any that a waiting Hydrate starts in its place while Evict waits, so that
// none is in flight when it drops the manifest. A waiting Hydrate that wakes
// after Evict has dropped it may still start another. The wait ends when the
// hydration returns: its manifest read returns at the cancellation
// (readArticles) and its read-back checks the context between rows, but a
// read-back read blocked in the syscall holds the wait until it returns. That
// read is not abandoned as the manifest read is, because what follows it may
// truncate or fsync the file (verifyJobFiles).
func (r *appResidency) Evict(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for {
		// Done, not Wait: the channel is taken under mu with the cancel, so
		// Evict waits on the hydration it cancelled and not on one that
		// replaced it after mu was released.
		done := r.hydrating.Done(id)
		if done == nil {
			break
		}
		r.cancels[id]()
		r.mu.Unlock()
		<-done
		r.mu.Lock()
	}
	j, ok := r.lookup(id)
	if !ok {
		return
	}
	j.Evict()
}

// readArticles opens and decodes a job's manifest file, which holds its
// articles alone, and returns ctx's error as soon as ctx ends even if the read
// has not.
//
// Closing the file would not end a read blocked in the syscall: os.File.Close
// on a regular file releases the descriptor only once the read in flight
// returns. So the open and decode run on their own goroutine, which a
// cancelled caller leaves behind; it writes nothing, and it closes the file
// when the read returns.
func (r *appResidency) readArticles(ctx context.Context, id string) ([]job.JobArticle, error) {
	type result struct {
		arts []job.JobArticle
		err  error
	}
	done := make(chan result, 1)
	go func() {
		f, err := openManifestIn(r.dir, id)
		if err != nil {
			done <- result{err: err}
			return
		}
		arts, err := decodeArticles(f)
		done <- result{arts: arts, err: err}
	}()
	select {
	case res := <-done:
		return res.arts, res.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// decodeArticles reads a gzipped JSON job manifest, closing f.
//
// It takes an already-open file rather than a path so that every caller reaches
// a manifest through openManifestIn's os.Root, which confines the job ID to the
// manifest directory at the syscall.
//
// The read is untimed. AdminDir is ordinarily local, but a remote NFS/SMB mount
// can stall it — docs/durability-contract.md carries that failure class — so a
// caller under a deadline gets no help from this function; readArticles runs
// it on a goroutine it can abandon.
func decodeArticles(f *os.File) ([]job.JobArticle, error) {
	defer func() { _ = f.Close() }() //nolint:errcheck // read-only manifest file

	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("gzip: %w", err)
	}
	defer func() { _ = zr.Close() }()

	arts, err := job.DecodeArticles(zr)
	if err != nil {
		return nil, fmt.Errorf("decode manifest: %w", err)
	}
	return arts, nil
}
