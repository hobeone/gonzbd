package postproc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/hobeone/gonzbd/internal/fsutil"
	"github.com/hobeone/gonzbd/internal/par2"
)

// ShortfallError is the error of a par2 set that lacks Blocks recovery blocks
// to repair, net of the ones on disk. Job.recordStageFailure reads it.
type ShortfallError struct{ Blocks int }

func (e *ShortfallError) Error() string {
	return fmt.Sprintf("need %d more recovery blocks", e.Blocks)
}

// RepairStage verifies and repairs the downloaded files using par2 recovery
// data, before unpack. The sets quickcheck deferred are left to
// ExtractedRepairStage, which runs them against the extracted files.
type RepairStage struct {
	// mu guards par2Opts, useGoPar2 and goPar2Fallback. Apply writes them
	// (`git grep -nE 's[.](par2Opts|useGoPar2|goPar2Fallback) =' -- '*.go'`
	// finds 3 lines, all in Apply).
	mu sync.RWMutex
	// par2Opts configures the par2 binary path and turbo mode.
	par2Opts par2.RunOptions
	// ParseOpts defines safety limits for PAR2 parsing. Applied only at stage
	// construction; unlike the other fields it is not runtime-mutable (Apply
	// deliberately leaves it untouched).
	ParseOpts par2.ParseOptions
	// useGoPar2 enables the native par2engine library for verification
	// and repair. When true and native repair fails, falls back to the
	// external par2 binary if available (subject to goPar2Fallback).
	useGoPar2 bool
	// goPar2Fallback allows a failed native par2 repair to retry with the
	// external par2 binary. Only relevant when useGoPar2 is true.
	goPar2Fallback bool
	// Log is the component-scoped logger for this stage.
	Log *slog.Logger
}

// RepairConfig is the full set of runtime-mutable RepairStage settings, applied
// atomically by Apply. Like UnpackConfig it uses the stage's own option types
// (par2.RunOptions), keeping internal/postproc free of internal/config; the
// caller owns the config→RepairConfig translation.
//
// ParseOpts is deliberately absent: it has no runtime setter and is applied
// only at stage construction, so Apply must not touch it.
type RepairConfig struct {
	// Par2 is the full par2 option set, including the construction-only Caps
	// pointer, which the caller carries forward.
	Par2           par2.RunOptions
	UseGoPar2      bool
	GoPar2Fallback bool
}

// Apply atomically replaces all runtime-mutable state from c under a single
// lock. It supersedes the former per-field Set* methods. ParseOpts is
// preserved (construction-only). Thread-safe; takes effect for the next job.
func (s *RepairStage) Apply(c RepairConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.par2Opts = c.Par2
	s.useGoPar2 = c.UseGoPar2
	s.goPar2Fallback = c.GoPar2Fallback
}

// Config returns the settings the last Apply installed, read under the same
// lock. Thread-safe.
func (s *RepairStage) Config() RepairConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return RepairConfig{Par2: s.par2Opts, UseGoPar2: s.useGoPar2, GoPar2Fallback: s.goPar2Fallback}
}

// NewRepairStage constructs a RepairStage with default settings; Apply
// installs the configured ones.
func NewRepairStage() *RepairStage { return &RepairStage{} }

// Name returns the stage identifier.
func (*RepairStage) Name() string { return "repair" }

// Run finds par2 sets in job.DownloadDir and repairs each one quickcheck
// neither deferred until after unpack (Job.deferredPar2Sets), nor recorded as
// one nothing can make readable (Job.unverifiedPar2Sets), nor judged to
// protect only archives nobody posted (Job.absentPar2Sets). No-op when the job
// has no par2 files.
func (s *RepairStage) Run(ctx context.Context, job *Job) error {
	log := s.Log
	if log == nil {
		log = slog.Default()
	}
	log = log.With("component", "repair", "job", job.JobID())

	// This switch skips repair for two quickcheck outcomes, Clean and
	// Unidentified. DirectUnpack's success is not a reason to skip it: it
	// shows that the RAR sets DirectUnpack extracted are intact, and says
	// nothing of a loose file or an archive it never fed.
	switch job.quickCheck {
	case QuickCheckClean:
		// Verification already confirmed every par2-tracked CRC, so the
		// expensive par2 verify+repair subprocess buys nothing. Saves 10-30s
		// per healthy job; par2 cleanup is the separate par2_cleanup stage
		// that runs after unpack.
		logf(ctx, log, job, slog.LevelInfo, "[repair] Skipped: QuickCheck already verified all file CRCs")
		return nil
	case QuickCheckUnidentified:
		// Quickcheck judged every par2 set to protect files unpack has not
		// produced yet (a heuristic; see deferredSets for its basis). A repair
		// now has nothing to verify, and the ParError of a failed one would
		// stop unpack from producing them; extracted_repair runs the sets
		// after unpack instead.
		logf(ctx, log, job, slog.LevelInfo,
			"[repair] Skipped: QuickCheck judged every par2 set to protect the archive's extracted contents; they are verified after unpack")
		return nil
	case QuickCheckNotRun, QuickCheckDamaged, QuickCheckInconclusive:
		// Repair runs. Damaged has a verdict to act on; NotRun and
		// Inconclusive have none, which is the reason to look rather than a
		// reason not to. With no par2 sets, repairSets returns at once.
		logf(ctx, log, job, slog.LevelInfo, "[repair] Running: QuickCheck reported %s", job.quickCheck)
	default:
		// An outcome added to the enum and not handled above. Running repair
		// is the fail-safe reading, and saying so is the point: a silent
		// fall-through would look identical to a deliberate decision.
		// TestRepairStage_HandlesEveryQuickCheckOutcome is what makes this
		// arm unreachable in practice.
		logf(ctx, log, job, slog.LevelWarn, "[repair] Running: unhandled QuickCheck outcome %s", job.quickCheck)
	}

	_, err := s.repairSets(ctx, log, job, false)
	return err
}

// repairSets runs par2 verify+repair on the par2 sets in job.DownloadDir whose
// deferral (Job.par2Deferred) equals deferred, less the ones quickcheck
// recorded unverified (Job.par2Unverified) or absent (Job.par2Absent), and
// returns how many it ran:
// repair passes false for the sets it may verify before unpack, and
// extracted_repair passes true for the ones that waited for it. A failing set
// sets job.ParError and does not stop the others; the first error is
// returned.
func (s *RepairStage) repairSets(ctx context.Context, log *slog.Logger, job *Job, deferred bool) (int, error) {
	s.mu.RLock()
	par2Opts := s.par2Opts
	parseOpts := s.ParseOpts
	useGoPar2Val := s.useGoPar2
	goPar2FallbackVal := s.goPar2Fallback
	s.mu.RUnlock()

	logf(ctx, log, job, slog.LevelInfo, "Scanning for par2 files in %s", job.DownloadDir)

	found, err := par2.FindPar2Files(job.DownloadDir, parseOpts)
	if err != nil {
		job.ParError = true
		return 0, fmt.Errorf("repair: find par2 sets: %w", err)
	}

	if len(found) == 0 {
		logf(ctx, log, job, slog.LevelInfo, "No par2 files found")
		return 0, nil
	}

	sets := found[:0:0]
	for _, set := range found {
		if job.par2Deferred(set.Name) != deferred {
			if !deferred {
				logf(ctx, log, job, slog.LevelInfo, "Skipped par2 set %q: it is verified after unpack", set.Name)
			}
			continue
		}
		// A set that read as nothing fails par2 while a volume is held, and
		// the finalizer retries a failed repair to fetch that volume. With
		// none held nothing fetched later can make the set readable, so
		// quickcheck recorded it (unverifiedPar2Sets) and it costs the job
		// only the verification of its own files.
		if job.par2Unverified(set.Name) {
			logf(ctx, log, job, slog.LevelWarn,
				"Skipped par2 set %q: it describes no file and no recovery volume remains to read in its place; the files it protects are not verified", set.Name)
			continue
		}
		// A set that protects only archives nobody posted has nothing to
		// repair: no delivered file could be what it protects (see
		// absentArchiveSets), so with no blocks held a repair can only fail
		// on the shortfall of a file this job never had.
		if job.par2Absent(set.Name) {
			logf(ctx, log, job, slog.LevelInfo,
				"Skipped par2 set %q: it protects only archives this post does not contain", set.Name)
			continue
		}
		sets = append(sets, set)
	}
	if len(sets) == 0 {
		return 0, nil
	}

	logf(ctx, log, job, slog.LevelInfo, "Found %d par2 set(s)", len(sets))

	// The candidate files every set's par2 run may checksum-match, whatever
	// their names (obfuscated or renamed files): the non-par2 files in the
	// download directory less the ones recorded for deletion. This is the one
	// list both engines are handed, by dispatchRepairTool.
	dataFiles, scanErr := par2.CandidateFiles(job.DownloadDir)
	if scanErr != nil {
		job.ParError = true
		return 0, fmt.Errorf("repair: scan data files: %w", scanErr)
	}
	dataFiles = slices.DeleteFunc(dataFiles, job.isPendingDeletion)
	logf(ctx, log, job, slog.LevelInfo, "Found %d non-par2 data file(s) for checksum matching", len(dataFiles))

	// A failing set does not stop the others: each par2 set is independent,
	// and the first error is what the stage reports.
	var firstErr error
	for _, set := range sets {
		if err := s.processPar2Set(ctx, log, job, set, dataFiles, par2Opts, useGoPar2Val, goPar2FallbackVal); err != nil {
			if firstErr == nil {
				firstErr = err
			}
		}
	}

	if len(found) != 1 && firstErr != nil {
		// The shortfall of one set says nothing of the others, so the error
		// keeps its text and loses its type (see Job.RepairShortfall).
		firstErr = errors.New(firstErr.Error())
	}
	return len(sets), firstErr
}

// processPar2Set processes a single par2 set: dispatches the repair tool,
// captures tool output, and handles repair failure/success records.
//
// No set's verdict is read from a record an earlier run wrote. That is the
// property #533 restored, and it is narrower than "everything is always
// verified": a set reaching here is verified without consulting stored state,
// but six branches decide it never reaches here at all. Run returns early for
// QuickCheckClean and for QuickCheckUnidentified (its switch's two arms that
// return); repairSets passes over a set on the other side of
// quickcheck's deferral from the one it was asked for, over a set
// quickcheck recorded as one nothing can make readable (par2Unverified), and
// over one it judged to protect only archives nobody posted (par2Absent); and
// this function skips a set whose ParseFile is empty. Each of those is
// computed from THIS run's state, which is what makes it a different thing
// from trusting the last run's.
//
// See "Verification state is derived, never persisted" in
// docs/post-processing-contract.md for why the persisted record was removed
// rather than guarded.
func (s *RepairStage) processPar2Set(
	ctx context.Context,
	log *slog.Logger,
	job *Job,
	set par2.Set,
	dataFiles []string,
	par2Opts par2.RunOptions,
	useGoPar2Val, goPar2FallbackVal bool,
) error {
	main := set.ParseFile()
	if main == "" {
		logf(ctx, log, job, slog.LevelInfo, "Skipped par2 set %q: no main file", set.Name)
		return nil
	}

	repairOpts := par2Opts
	if repairOpts.Sandbox.TargetDir == "" {
		repairOpts.Sandbox.TargetDir = job.DownloadDir
	}
	repairOpts.OnLine = func(line string) {
		if job.OnOutput != nil {
			job.OnOutput("par2", line)
		}
	}
	repairOpts.OnCommand = func(cmdLine string) {
		logf(ctx, log, job, slog.LevelInfo, "Running: %s", cmdLine)
	}

	if cErr := fsutil.CheckContainment(job.DownloadDir); cErr != nil {
		job.ParError = true
		logf(ctx, log, job, slog.LevelWarn, "Error: pre-repair containment violation for %q: %v", set.Name, cErr)
		return fmt.Errorf("repair %q: pre-repair containment check: %w", set.Name, cErr)
	}

	beforeRepair := snapshotNonDirEntries(job.DownloadDir)

	// Dispatch: native par2engine vs external par2 binary.
	res, err := dispatchRepairTool(ctx, log, job, main, dataFiles, repairOpts, useGoPar2Val, goPar2FallbackVal)

	// Capture par2 tool output for the stage log.
	job.OutputLines = append(job.OutputLines, fmt.Sprintf("[par2] %s", set.Name))
	if res.CommandLine != "" {
		job.OutputLines = append(job.OutputLines, "Command: "+res.CommandLine)
	}
	if res.Output != "" {
		job.OutputLines = append(job.OutputLines, toolOutputLines(res.Output)...)
	}

	return s.handleRepairResult(ctx, log, job, set, beforeRepair, res, err)
}

// handleRepairResult evaluates the repair result: classifies errors, records failures,
// or registers successful repairs in job state.
func (s *RepairStage) handleRepairResult(
	ctx context.Context,
	log *slog.Logger,
	job *Job,
	set par2.Set,
	beforeRepair map[string]struct{},
	res par2.RepairResult,
	err error,
) error {
	if cErr := fsutil.CheckContainment(job.DownloadDir); cErr != nil {
		job.ParError = true
		logf(ctx, log, job, slog.LevelWarn, "Error: containment violation after par2 repair %q: %v", set.Name, cErr)
		return fmt.Errorf("repair %q: containment check: %w", set.Name, cErr)
	}

	if err != nil {
		job.ParError = true
		logf(ctx, log, job, slog.LevelWarn, "Error: par2 repair %q failed: %v", set.Name, err)
		return fmt.Errorf("repair %q: %w", set.Name, err)
	}

	if !res.Success {
		job.ParError = true

		// I3: Not enough recovery blocks
		if res.NeedMoreBlocks {
			logf(ctx, log, job, slog.LevelWarn,
				"Par2 repair %q needs %d more blocks — repair not possible with current data",
				set.Name, res.BlocksNeeded)
			return fmt.Errorf("repair %q: %w", set.Name, &ShortfallError{Blocks: res.BlocksNeeded})
		}

		// I4: Main par2 file corrupt/missing
		if res.Parsed != nil && res.Parsed.Status == par2.StatusInvalidPar2 {
			logf(ctx, log, job, slog.LevelWarn,
				"Par2 main file corrupt/missing for %q — repair not possible",
				set.Name)
			return fmt.Errorf("repair %q: main par2 file corrupt or missing", set.Name)
		}

		logf(ctx, log, job, slog.LevelWarn, "Error: par2 repair %q unsuccessful (exit=%d)", set.Name, res.ExitCode)
		return fmt.Errorf("repair %q: unsuccessful (exit=%d)", set.Name, res.ExitCode)
	}

	recordRepairSuccess(ctx, log, set, job, beforeRepair, res)
	return nil
}

// dispatchRepairTool selects and runs either the native Go par2engine or the
// external par2 binary, with optional fallback. It mirrors the
// GoUnRAR/UnRAR dispatch pattern in stage_unpack.go.
func dispatchRepairTool(
	ctx context.Context,
	log *slog.Logger,
	job *Job,
	main string,
	dataFiles []string,
	repairOpts par2.RunOptions,
	useGoPar2, fallback bool,
) (par2.RepairResult, error) {
	if !useGoPar2 {
		par2Bin := repairOpts.Bin()
		if _, lookErr := exec.LookPath(par2Bin); lookErr != nil {
			useGoPar2 = true // external not found, fall back to native
			logf(ctx, log, job, slog.LevelInfo, "%s not found in PATH, falling back to go_par2", par2Bin)
		}
	}

	if !useGoPar2 {
		return par2.RepairWith(ctx, repairOpts, main, dataFiles...)
	}

	logf(ctx, log, job, slog.LevelInfo, "Using go_par2 for PAR2 (native Go)")
	// onLine feeds job.OnOutput (UI/history) only — go_par2's teeHandler
	// already writes each engine log record to the structured log via its
	// embedded base handler, so re-logging here would duplicate every line.
	res, err := par2.GoRepair(ctx, log, main, dataFiles, func(line string) {
		if job.OnOutput != nil {
			job.OnOutput("par2", line)
		}
	})

	// Fallback: retry with the external par2 binary only when the native result
	// is inconclusive. A "not enough recovery data" verdict (NeedMoreBlocks) is
	// authoritative — external par2 re-scans the same content-matched files and
	// reaches the identical conclusion, so retrying only burns a full scan
	// without changing the outcome. Gated on fallback so users can disable the
	// retry entirely. A cancelled or expired context is a decision not to
	// continue, not an inconclusive result, and the retry would fail at once
	// on the same context.
	if fallback && ctx.Err() == nil && shouldFallbackToExternal(res, err) {
		par2Bin := repairOpts.Bin()
		if _, lookErr := exec.LookPath(par2Bin); lookErr == nil {
			reason := nativeRepairReason(res, err)
			logf(ctx, log, job, slog.LevelWarn,
				"go_par2 result inconclusive (%s), retrying with external %s", reason, par2Bin)
			if job.OnOutput != nil {
				job.OnOutput("go_par2",
					fmt.Sprintf("Native repair result: %s — retrying with external %s", reason, par2Bin))
			}
			return par2.RepairWith(ctx, repairOpts, main, dataFiles...)
		}
	}
	return res, err
}

// shouldFallbackToExternal reports whether a native go_par2 result warrants a
// retry with the external par2 binary. GoRepair returns err=nil for a definitive
// logical verdict, so the decision cannot key on err alone.
//
// The only definitive go_par2 verdict is "not enough recovery data"
// (NeedMoreBlocks): a deterministic Reed-Solomon shard count that the external
// binary must agree with, so retrying it only burns a redundant scan. Every
// other non-success — including a go_par2 decoder/parse failure (err != nil) —
// falls back, because a parse failure is ambiguous: the mature external par2
// may read a par2 file go_par2 could not, and if it also fails,
// handleRepairResult sets ParError. The job is then filed Failed, unless it
// still held recovery volumes back, in which case the app retries it to
// fetch them (jobFinalizer.retryWithHeldVolumes in internal/app).
func shouldFallbackToExternal(res par2.RepairResult, err error) bool {
	if err != nil {
		return true
	}
	if res.Success {
		return false
	}
	if res.NeedMoreBlocks {
		return false
	}
	return true
}

// nativeRepairReason describes why a native go_par2 result triggered a fallback,
// for logging. It prefers the engine error, then a specific block count, then a
// generic exit-code summary.
func nativeRepairReason(res par2.RepairResult, err error) string {
	if err != nil {
		return err.Error()
	}
	if res.NeedMoreBlocks {
		return fmt.Sprintf("needs %d more recovery blocks", res.BlocksNeeded)
	}
	return fmt.Sprintf("unsuccessful (exit=%d)", res.ExitCode)
}

// recordRepairSuccess updates job state after a successful par2 repair:
// records consumed par2 files, records par2's renames on Job.Par2Renames, and
// protects joinables and repair sources from premature cleanup deletion.
//
// The verdict itself is not recorded anywhere that outlives the run.
func recordRepairSuccess(ctx context.Context, log *slog.Logger, set par2.Set, job *Job, beforeRepair map[string]struct{}, res par2.RepairResult) {
	logf(ctx, log, job, slog.LevelInfo, "Par2 repair %q succeeded", set.Name)

	// M7: record par2 files as consumed for cleanup protection.
	if job.ConsumedFiles == nil {
		job.ConsumedFiles = make(map[string]struct{})
	}
	if set.MainFile != "" {
		job.ConsumedFiles[set.MainFile] = struct{}{}
	}
	for _, ef := range set.ExtraFiles {
		job.ConsumedFiles[ef] = struct{}{}
	}

	if res.Parsed == nil {
		return
	}

	// I1: Record par2 renames on the Job (see Job.Par2Renames for its readers).
	// Matches SABnzbd's nzo.renamed_file(renames) in par2cmdline_verify.
	if len(res.Parsed.Renames) > 0 {
		if job.Par2Renames == nil {
			job.Par2Renames = make(map[string]string)
		}
		for canonical, onDisk := range res.Parsed.Renames {
			job.Par2Renames[canonical] = onDisk
			job.RecordFileRename(onDisk, canonical)
			logf(ctx, log, job, slog.LevelInfo, "Par2 rename: %q → %q", onDisk, canonical)
		}
	}

	// I2: Wire used_joinables and used_for_repair into ConsumedFiles to
	// prevent premature cleanup deletion. Matches SABnzbd's
	// used_joinables/used_for_repair tracking.
	for _, jf := range res.Parsed.UsedJoinables {
		job.ConsumedFiles[filepath.Join(job.DownloadDir, jf)] = struct{}{}
	}
	for _, rf := range res.Parsed.UsedForRepair {
		job.ConsumedFiles[filepath.Join(job.DownloadDir, rf)] = struct{}{}
	}
	if n := len(res.Parsed.UsedJoinables) + len(res.Parsed.UsedForRepair); n > 0 {
		logf(ctx, log, job, slog.LevelInfo,
			"Par2 consumed %d joinable(s) + %d repair source(s) → protected from cleanup",
			len(res.Parsed.UsedJoinables), len(res.Parsed.UsedForRepair))
	}

	repairedTargets := make(map[string]struct{}, len(res.Parsed.DamagedTargets)+len(res.Parsed.Renames))
	for _, target := range res.Parsed.DamagedTargets {
		repairedTargets[target] = struct{}{}
	}
	for canonical := range res.Parsed.Renames {
		repairedTargets[canonical] = struct{}{}
	}
	for _, backup := range cleanupPar2Backups(job.DownloadDir, beforeRepair, repairedTargets, log) {
		job.recordPar2Backup(filepath.Join(job.DownloadDir, backup))
	}
}

func snapshotNonDirEntries(dir string) map[string]struct{} {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	snap := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			snap[e.Name()] = struct{}{}
		}
	}
	return snap
}

// cleanupPar2Backups finds ".N" backup files (".1"..".999", non-zero-padded)
// created by par2 during repair for targets in repairedTargets so
// RecoverPar2NamesStage skips them and Par2CleanupStage can queue them for
// deletion at finalize (#768).
// When par2 repairs a damaged file "movie.rar", it renames the damaged
// original to "movie.rar.1" and writes the repaired data to "movie.rar".
// A candidate "<target>.<N>" is returned when it was not present in
// beforeRepair, "<target>" is in repairedTargets, and "<target>" exists
// alongside the backup as a non-directory entry.
func cleanupPar2Backups(dir string, beforeRepair, repairedTargets map[string]struct{}, log *slog.Logger) []string {
	if len(repairedTargets) == 0 {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	// Build a set of existing non-directory filenames for the safety check.
	existing := make(map[string]bool, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			existing[e.Name()] = true
		}
	}

	var removed []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if _, existedBefore := beforeRepair[name]; existedBefore {
			continue
		}
		// Extract the original filename by stripping the trailing ".N" suffix.
		// e.g. "movie.part01.rar.1" → "movie.part01.rar"
		lastDot := strings.LastIndexByte(name, '.')
		if lastDot <= 0 || !par2.IsBackupNumber(name[lastDot+1:]) {
			continue
		}
		originalName := name[:lastDot]
		if _, ok := repairedTargets[originalName]; !ok {
			continue
		}
		// Schedule for deletion only if the repaired original exists alongside the backup.
		if !existing[originalName] {
			log.Info("repair: keeping par2 backup (repaired file missing)",
				"backup", name, "expected", originalName)
			continue
		}
		log.Info("repair: scheduled par2 backup for finalize deletion", "file", name)
		removed = append(removed, name)
	}
	return removed
}
