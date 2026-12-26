package postproc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/hobeone/gonzbd/internal/fsutil"
)

// FinalizeStage moves the completed job to its final destination directory.
type FinalizeStage struct {
	// Log is the component-scoped logger for this stage.
	Log *slog.Logger
	// folderRename enables the _UNPACK_/_FAILED_ prefix behavior.
	// Atomic so SetFolderRename can be called from any goroutine.
	folderRename atomic.Bool
}

// NewFinalizeStage constructs a FinalizeStage.
func NewFinalizeStage() *FinalizeStage { return &FinalizeStage{} }

// SetFolderRename enables or disables the _UNPACK_/_FAILED_ prefix behavior
// at runtime without restart. Thread-safe.
func (f *FinalizeStage) SetFolderRename(enabled bool) { f.folderRename.Store(enabled) }

// Name returns the stage identifier.
func (*FinalizeStage) Name() string { return "finalize" }

// Run moves the directory content or the directory itself to its final location.
func (f *FinalizeStage) Run(ctx context.Context, job *Job) error {
	log := f.Log
	if log == nil {
		log = slog.Default()
	}
	log = log.With("component", "finalize", "job", job.JobID())

	// Snapshot once; used in multiple branches below.
	folderRename := f.folderRename.Load()

	if job.Failed() {
		return f.handleFailure(ctx, log, job, folderRename)
	}

	if job.FinalDir == "" {
		err := errors.New("finalize: FinalDir not set")
		job.FailMsg = err.Error()
		recordWalkedOutputFiles(job)
		return err
	}

	if job.DownloadDir != "" {
		removePendingSidecar(log, job.DownloadDir)
	}

	if job.DownloadDir == job.FinalDir {
		logf(ctx, log, job, slog.LevelInfo, "Already at final location: %s", job.FinalDir)
		f.deletePending(ctx, log, job)
		recordWalkedOutputFiles(job)
		return nil // Already there (e.g. one-shot download directly to target)
	}

	// Determine the initial destination — with _UNPACK_ prefix when
	// folderRename is enabled or when pending deletions must be unlinked
	// before publishing a fresh job.FinalDir (#768).
	stageViaUnpackPrefix := folderRename
	if !stageViaUnpackPrefix && len(job.pendingDeletions) > 0 {
		if _, err := os.Lstat(job.FinalDir); errors.Is(err, os.ErrNotExist) {
			stageViaUnpackPrefix = true
		}
	}
	dest := job.FinalDir
	if stageViaUnpackPrefix {
		dest = prefixDirName(job.FinalDir, "_UNPACK_")
	}

	logf(ctx, log, job, slog.LevelInfo, "Moving %s → %s", job.DownloadDir, dest)
	if err := f.moveToDest(ctx, log, job, dest, stageViaUnpackPrefix); err != nil {
		job.FailMsg = err.Error()
		// The failed move left the unmoved files in the job's own
		// DownloadDir, which the script is still handed.
		recordWalkedOutputFiles(job)
		return err
	}
	return nil
}

const pendingDeletionsFile = ".gonzbd-pending-deletions"

// removePendingSidecar unlinks the pending-deletions sidecar in dir. A sidecar
// left behind moves with dir to the final location, and recoverUnpackFinalDir
// deletes what it lists, so a failure is logged; a sidecar already gone is
// not a failure. log may be nil.
func removePendingSidecar(log *slog.Logger, dir string) {
	err := os.Remove(filepath.Join(dir, pendingDeletionsFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) && log != nil {
		log.Warn("postproc: failed to remove the pending-deletions sidecar", "dir", dir, "err", err)
	}
}

// deletePending removes the extracted archives and par2/backup files recorded
// in job.pendingDeletions under job.DownloadDir (#768). When a top-level
// entry name was sanitized via job.Sanitize, it also checks the path with the
// first component sanitized.
func (f *FinalizeStage) deletePending(ctx context.Context, log *slog.Logger, job *Job) {
	if len(job.pendingDeletions) == 0 || job.DownloadDir == "" {
		return
	}
	var deleted int
	for _, rel := range job.pendingDeletions {
		target := filepath.Join(job.DownloadDir, rel)
		if !fsutil.PathWithin(job.DownloadDir, target) {
			continue
		}
		if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
			first, rest, hasSep := strings.Cut(rel, string(filepath.Separator))
			sanitized := fsutil.JoinSafe(job.DownloadDir, "", first, job.Sanitize)
			if hasSep {
				sanitized = filepath.Join(sanitized, rest)
			}
			if sanitized != target && fsutil.PathWithin(job.DownloadDir, sanitized) {
				target = sanitized
			}
		}
		if _, err := os.Lstat(target); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := fsutil.Remove(target); err != nil {
			logf(ctx, log, job, slog.LevelWarn, "Failed to delete %s after finalize: %v", rel, err)
			continue
		}
		deleted++
		logf(ctx, log, job, slog.LevelInfo, "Deleted %s", rel)
		rootDir := filepath.Clean(job.DownloadDir)
		for dir := filepath.Dir(target); dir != rootDir && fsutil.PathWithin(rootDir, dir); dir = filepath.Dir(dir) {
			if err := os.Remove(dir); err != nil {
				break
			}
		}
	}
	if deleted > 0 {
		logf(ctx, log, job, slog.LevelInfo, "Cleaned up %d pending file(s)", deleted)
	}
	removePendingSidecar(log, job.DownloadDir)
	job.clearPendingDeletions()
}

func (f *FinalizeStage) handleFailure(ctx context.Context, log *slog.Logger, job *Job, folderRename bool) error {
	// When FolderRename is enabled, rename the download directory
	// in-place with a _FAILED_ prefix so users can visually identify
	// it. The files stay in the incomplete/download area (NOT moved
	// to complete) so that retry can find them.
	if folderRename && job.DownloadDir != "" {
		failedDir := FailedDir(job.DownloadDir)
		if err := os.Rename(job.DownloadDir, failedDir); err == nil {
			logf(ctx, log, job, slog.LevelInfo, "Renamed to %s", failedDir)
			job.DownloadDir = failedDir
		} else {
			logf(ctx, log, job, slog.LevelWarn, "Failed to add _FAILED_ prefix: %v", err)
		}
	}

	recordWalkedOutputFiles(job)
	logf(ctx, log, job, slog.LevelInfo, "Skipped final move: files remain in download directory (%s)", job.FailReason())
	return nil // Skip move if failed, so files stay in DownloadDir for retry
}

func (f *FinalizeStage) moveToDest(ctx context.Context, log *slog.Logger, job *Job, dest string, folderRename bool) error {
	// Create parent directory for final destination
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return fmt.Errorf("finalize: mkdir %s: %w", filepath.Dir(dest), err)
	}

	sidecar := filepath.Join(job.DownloadDir, pendingDeletionsFile)
	if len(job.pendingDeletions) > 0 {
		if data, err := json.Marshal(job.pendingDeletions); err == nil {
			if err := fsutil.WriteAtomicBytesPerm(sidecar, data, 0o600); err != nil {
				logf(ctx, log, job, slog.LevelWarn, "Failed to write pending deletions sidecar: %v", err)
			}
		}
	}

	// If the source directory exists, rename it to the target.
	// Fall back to file-by-file move on cross-device (EXDEV) or
	// not-empty (ENOTEMPTY/EEXIST) errors — the latter allows
	// merging files into an existing destination directory.
	if err := os.Rename(job.DownloadDir, dest); err == nil {
		logf(ctx, log, job, slog.LevelInfo, "%s → %s (atomic rename)", job.DownloadDir, dest)
		job.DownloadDir = dest
		// Unlink pending archives and par2 files while the directory is still
		// at dest (with _UNPACK_ prefix when folderRename is enabled) before
		// publishing job.FinalDir (#768).
		f.deletePending(ctx, log, job)
		// If FolderRename is active, strip the _UNPACK_ prefix now.
		if folderRename {
			if err := os.Rename(dest, job.FinalDir); err != nil {
				logf(ctx, log, job, slog.LevelWarn, "Failed to strip _UNPACK_ prefix: %v", err)
				// Not fatal — files are in _UNPACK_ dir but accessible.
			} else {
				logf(ctx, log, job, slog.LevelInfo, "%s → %s (prefix stripped)", dest, job.FinalDir)
				job.DownloadDir = job.FinalDir
			}
		}
		recordWalkedOutputFiles(job)
		return nil
	} else if !fsutil.IsRenameMergeNeeded(err) {
		removePendingSidecar(log, job.DownloadDir)
		return fmt.Errorf("finalize: rename %s -> %s: %w", job.DownloadDir, dest, err)
	} else {
		removePendingSidecar(log, job.DownloadDir)
		logf(ctx, log, job, slog.LevelInfo, "Atomic rename failed (%v), falling back to file-by-file move", err)
	}

	return f.moveFileByFile(ctx, log, job, dest, folderRename)
}

func (f *FinalizeStage) moveFileByFile(ctx context.Context, log *slog.Logger, job *Job, dest string, folderRename bool) error {
	// Fallback: If os.Rename failed (e.g. cross-device), move file by file.
	entries, err := os.ReadDir(job.DownloadDir)
	if err != nil {
		return fmt.Errorf("finalize: readdir %s: %w", job.DownloadDir, err)
	}

	if err := os.MkdirAll(dest, 0o750); err != nil {
		return fmt.Errorf("finalize: mkdir %s: %w", dest, err)
	}

	var moved, failed []string
	var moveErrors []error
	for _, e := range entries {
		src := filepath.Join(job.DownloadDir, e.Name())
		if job.isPendingDeletion(src) {
			continue
		}
		dst := fsutil.JoinSafe(dest, "", e.Name(), job.Sanitize)
		if err := moveRecursive(ctx, src, dst, job.isPendingDeletion); err != nil {
			failed = append(failed, e.Name())
			moveErrors = append(moveErrors, fmt.Errorf("finalize: move %s -> %s: %w", src, dst, err))
			logf(ctx, log, job, slog.LevelWarn, "Failed to move %s → %s: %v", filepath.Base(src), dst, err)
			continue
		}
		moved = append(moved, e.Name())
		logf(ctx, log, job, slog.LevelInfo, "%s → %s", filepath.Base(src), dst)
	}

	if len(moveErrors) > 0 {
		// Some files failed to move — do NOT remove the source directory
		// to avoid data loss of the unmoved files.
		logf(ctx, log, job, slog.LevelWarn, "Partial move: %d file(s) failed (moved to %s: [%s]; unmoved in %s: [%s]), keeping source directory %s",
			len(moveErrors), dest, strings.Join(moved, ", "), job.DownloadDir, strings.Join(failed, ", "), job.DownloadDir)
		return fmt.Errorf("finalize: partial move (moved to %s: [%s]; unmoved in %s: [%s]): %w",
			dest, strings.Join(moved, ", "), job.DownloadDir, strings.Join(failed, ", "), errors.Join(moveErrors...))
	}

	// All payload files moved successfully — unlink pending archives/par2
	// files in place and clean up the source directory.
	f.deletePending(ctx, log, job)
	if err := fsutil.RemoveAll(job.DownloadDir); err != nil {
		// Every payload file already moved, so a leftover source directory
		// costs disk clutter, not data: warn and carry on.
		logf(ctx, log, job, slog.LevelWarn, "Failed to remove source directory %s: %v", job.DownloadDir, err)
	} else {
		logf(ctx, log, job, slog.LevelInfo, "Removed empty source directory: %s", job.DownloadDir)
	}

	// Update DownloadDir.
	job.DownloadDir = dest

	// Strip _UNPACK_ prefix if FolderRename is active.
	if folderRename {
		if err := os.Rename(dest, job.FinalDir); err != nil {
			logf(ctx, log, job, slog.LevelWarn, "Failed to strip _UNPACK_ prefix: %v", err)
		} else {
			logf(ctx, log, job, slog.LevelInfo, "%s → %s (prefix stripped)", dest, job.FinalDir)
			job.DownloadDir = job.FinalDir
		}
	}

	recordWalkedOutputFiles(job)
	return nil
}

// recordOutputFiles is the only writer of the job's SAB_FILES list, with
// recordOutputFilesErr: sorted, so the stored list is canonical.
func (j *Job) recordOutputFiles(files []string) {
	files = slices.Clone(files)
	slices.Sort(files)
	j.outputFiles = files
	j.outputFilesSet = true
	j.outputFilesErr = nil
}

// recordOutputFilesErr records that no list could be produced; the script
// stage then fails rather than export a wrong one.
func (j *Job) recordOutputFilesErr(err error) {
	j.outputFiles = nil
	j.outputFilesSet = false
	j.outputFilesErr = err
}

// recordWalkedOutputFiles records the regular files under job.DownloadDir.
// It is also what a resumed job's script stage relies on (postproc.go, the
// delivered-recovery branch).
func recordWalkedOutputFiles(job *Job) {
	files, err := walkFiles(job.DownloadDir)
	if err != nil {
		job.recordOutputFilesErr(fmt.Errorf("listing %s: %w", job.DownloadDir, err))
		return
	}
	job.recordOutputFiles(files)
}

// walkFiles returns the regular files under dir as slash-separated paths
// relative to dir. Directories are not listed. A symlink or other non-regular
// entry is skipped without being followed, since a job's output holds no
// links. The first walk error is returned and no partial list with it.
func walkFiles(dir string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

// FailedDir returns the path the finalize stage renames a failed job's
// download directory to when folder rename is enabled: dir with its last
// component prefixed by "_FAILED_". A retry of that job uses it to find the
// bytes the failed attempt left.
func FailedDir(dir string) string { return prefixDirName(dir, "_FAILED_") }

// prefixDirName prepends a prefix to the last path component of dir.
// Example: prefixDirName("/complete/movies/MyRelease", "_UNPACK_")
// returns "/complete/movies/_UNPACK_MyRelease".
func prefixDirName(dir, prefix string) string {
	parent, base := filepath.Split(dir)
	return filepath.Join(parent, prefix+base)
}

// moveRecursive handles moving files or directories, with cross-device
// support. On the cross-device fallback fsutil.MoveFile moves only regular
// files, so a symlink in the tree fails the move rather than being recreated
// at dst.
func moveRecursive(ctx context.Context, src, dst string, isPending func(string) bool) error {
	var skipped bool
	return moveRecursiveInner(ctx, src, dst, isPending, &skipped)
}

func moveRecursiveInner(ctx context.Context, src, dst string, isPending func(string) bool, skipped *bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if isPending != nil && isPending(src) {
		*skipped = true
		return nil
	}

	info, err := os.Lstat(src)
	if err != nil {
		return err
	}

	if !info.IsDir() {
		return fsutil.MoveFile(src, dst)
	}

	// It's a directory — preserve source permissions.
	_, statErr := os.Lstat(dst)
	created := errors.Is(statErr, os.ErrNotExist)
	if err := os.MkdirAll(dst, info.Mode().Perm()); err != nil {
		return err
	}

	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}

	var childSkipped bool
	for _, e := range entries {
		if err := moveRecursiveInner(ctx, filepath.Join(src, e.Name()), filepath.Join(dst, e.Name()), isPending, &childSkipped); err != nil {
			return err
		}
	}
	if childSkipped {
		*skipped = true
	}
	if created && childSkipped {
		// Remove dst when this move created it and pending skips left it empty.
		// os.Remove refuses a non-empty directory.
		_ = os.Remove(dst) //nolint:errcheck // best effort; non-empty dir fails harmlessly
	}

	if rem, rerr := os.ReadDir(src); rerr == nil && len(rem) > 0 {
		return nil
	}
	return fsutil.Remove(src)
}
