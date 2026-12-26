package postproc

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/hobeone/gonzbd/internal/fsutil"
	"github.com/hobeone/gonzbd/internal/rarheader"
	"github.com/hobeone/gonzbd/internal/unpack"
)

var (
	firstPartRarPattern = regexp.MustCompile(`(?i)\.part0*1\.rar$`)
	anyPartRarPattern   = regexp.MustCompile(`(?i)\.part\d+\.rar$`)
)

// RarVolumeRecoveryStage renames an obfuscated RAR5 volume set (either zero
// filename clues, split-style .001/.002 names, or uniquely-named stems where
// volumes carry .partNN.rar or .rNN suffixes) into canonical part-numbered
// names, using the volume sequencing embedded in each file's own RAR5 header.
// Runs immediately before UnpackStage; a no-op when every top-level RAR set
// detected by unpack.Scan already includes its first volume (.rar or
// .part0*1.rar). Handles one obfuscated set per job -- if more than one
// candidate claims the same volume position (ambiguous), it logs a warning and
// renames nothing.
type RarVolumeRecoveryStage struct {
	toggle
	Log *slog.Logger
}

// NewRarVolumeRecoveryStage constructs a RarVolumeRecoveryStage.
func NewRarVolumeRecoveryStage() *RarVolumeRecoveryStage { return &RarVolumeRecoveryStage{} }

// Name implements Stage.
func (*RarVolumeRecoveryStage) Name() string { return "rar_volume_recovery" }

// Run implements Stage.
func (s *RarVolumeRecoveryStage) Run(ctx context.Context, job *Job) error {
	if !s.enabled() {
		return nil
	}
	log := s.logger(job)

	found, err := unpack.Scan(job.DownloadDir)
	if err != nil {
		logf(ctx, log, job, slog.LevelWarn, "rar_volume_recovery: scan failed: %v", err)
		return nil
	}
	if allRarSetsHaveFirstVolume(job.DownloadDir, found) {
		return nil // every top-level RAR set already has its first volume
	}
	if hasRawSplitArchive(job.DownloadDir, found) {
		return nil // raw-split archive (not every part is a multi-volume RAR5)
	}

	entries, err := os.ReadDir(job.DownloadDir)
	if err != nil {
		logf(ctx, log, job, slog.LevelWarn, "rar_volume_recovery: read dir failed: %v", err)
		return nil
	}

	completeParts := completeRarParts(job.DownloadDir, found)
	byVolume := make(map[int]string) // volume index -> candidate path
	var ambiguous bool
	var multiVolCount, standaloneCount int
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		p := filepath.Join(job.DownloadDir, e.Name())
		if _, inComplete := completeParts[p]; inComplete {
			continue
		}
		isRAR, rarErr := rarheader.IsRAR(p)
		if rarErr != nil || !isRAR {
			continue
		}
		volIdx, multiVol, recErr := rarheader.RecoverVolumeExtension(p)
		if recErr != nil {
			logf(ctx, log, job, slog.LevelInfo, "rar_volume_recovery: skipping %s: %v", e.Name(), recErr)
			continue
		}
		if !multiVol {
			standaloneCount++
			// Treat a standalone RAR as volume 0 only when no multi-volume
			// candidates exist alongside it; otherwise refuse to merge them.
			volIdx = 0
		} else {
			multiVolCount++
		}
		if existingPath, ok := byVolume[volIdx]; ok {
			logf(ctx, log, job, slog.LevelWarn,
				"rar_volume_recovery: ambiguous volume %d claimed by both %s and %s -- skipping recovery",
				volIdx, existingPath, p)
			ambiguous = true
			continue
		}
		byVolume[volIdx] = p
	}

	if ambiguous || len(byVolume) == 0 {
		return nil
	}
	if multiVolCount > 0 && standaloneCount > 0 {
		logf(ctx, log, job, slog.LevelWarn,
			"rar_volume_recovery: refusing to mix %d standalone RAR(s) with %d multi-volume RAR5 candidate(s)",
			standaloneCount, multiVolCount)
		return nil
	}
	for i := range len(byVolume) {
		if _, ok := byVolume[i]; !ok {
			return failRarRecovery(job, fmt.Errorf("rar_volume_recovery: incomplete volume set (missing volume %d)", i+1))
		}
	}

	base := job.JobID()
	if job.Name() != "" {
		base = job.Name()
	}
	base = fsutil.SanitizeFilename(base, job.Sanitize)

	srcSet := make(map[string]struct{}, len(byVolume))
	for _, p := range byVolume {
		srcSet[p] = struct{}{}
	}
	var ops []rarRenameOp
	for volIdx := range len(byVolume) {
		p := byVolume[volIdx]
		newName := fmt.Sprintf("%s.part%03d.rar", base, volIdx+1)
		newPath := filepath.Join(job.DownloadDir, newName)
		if newPath == p {
			continue
		}
		if _, isCandidate := srcSet[newPath]; !isCandidate {
			if _, statErr := os.Stat(newPath); statErr == nil || !os.IsNotExist(statErr) {
				logf(ctx, log, job, slog.LevelWarn,
					"rar_volume_recovery: target %s already exists and is not a candidate -- skipping recovery",
					newPath)
				return nil
			}
		}
		ops = append(ops, rarRenameOp{volIdx: volIdx, src: p, dst: newPath})
	}
	if len(ops) == 0 {
		return nil
	}

	// Two-phase rename (and matching two-phase RecordFileRename) prevents
	// clobbering or swapping recorded names when candidates occupy each
	// other's target names. Leftover .rarvolrecovery-<volIdx>.tmp files from an
	// interrupted run are reused as already staged.
	var staged []rarRenameOp
	for i := range ops {
		tmpName := fmt.Sprintf(".rarvolrecovery-%d.tmp", ops[i].volIdx)
		tmpPath := filepath.Join(job.DownloadDir, tmpName)
		if ops[i].src == tmpPath {
			ops[i].tmp = tmpPath
			continue
		}
		if _, statErr := os.Stat(tmpPath); statErr == nil || !os.IsNotExist(statErr) {
			rollbackStaged(ctx, log, job, staged)
			return failRarRecovery(job, fmt.Errorf("rar_volume_recovery: temp path %s unavailable", tmpPath))
		}
		if err := os.Rename(ops[i].src, tmpPath); err != nil {
			rollbackStaged(ctx, log, job, staged)
			return failRarRecovery(job, fmt.Errorf("rar_volume_recovery: stage rename %s -> %s: %w", ops[i].src, tmpPath, err))
		}
		ops[i].tmp = tmpPath
		job.RecordFileRename(filepath.Base(ops[i].src), tmpName)
		staged = append(staged, ops[i])
	}
	for i := range ops {
		if err := os.Rename(ops[i].tmp, ops[i].dst); err != nil {
			return failRarRecovery(job, fmt.Errorf("rar_volume_recovery: rename %s -> %s: %w", ops[i].tmp, ops[i].dst, err))
		}
		newName := filepath.Base(ops[i].dst)
		job.RecordFileRename(filepath.Base(ops[i].tmp), newName)
		logf(ctx, log, job, slog.LevelInfo, "rar_volume_recovery: recovered %s as volume %d -> %s", filepath.Base(ops[i].src), ops[i].volIdx, newName)
	}

	return nil
}

func failRarRecovery(job *Job, err error) error {
	job.UnpackError = true
	if job.FailMsg == "" {
		job.FailMsg = err.Error()
	}
	return err
}

type rarRenameOp struct {
	volIdx int
	src    string
	dst    string
	tmp    string
}

func rollbackStaged(ctx context.Context, log *slog.Logger, job *Job, ops []rarRenameOp) {
	for _, op := range slices.Backward(ops) {
		if err := os.Rename(op.tmp, op.src); err != nil {
			logf(ctx, log, job, slog.LevelWarn, "rar_volume_recovery: rollback %s -> %s failed: %v", op.tmp, op.src, err)
			continue
		}
		job.RecordFileRename(filepath.Base(op.tmp), filepath.Base(op.src))
	}
}

func isCompleteRarSet(a unpack.Archive) bool {
	if !slices.ContainsFunc(a.Parts, hasFirstRarVolume) {
		return false
	}
	// A single-part .part01.rar may be the first volume of a uniquely-stemmed
	// obfuscated set (e.g. c91d.part01.rar, b7e2.part02.rar). Only treat a set
	// as complete when it already has multiple parts grouped together or uses
	// a plain .rar name.
	if len(a.Parts) > 1 {
		return true
	}
	return !anyPartRarPattern.MatchString(strings.ToLower(filepath.Base(a.MainFile)))
}

func completeRarParts(downloadDir string, found []unpack.Archive) map[string]struct{} {
	cleanDir := filepath.Clean(downloadDir)
	var parts map[string]struct{}
	for _, a := range found {
		if a.Type != unpack.RarArchive || filepath.Dir(a.MainFile) != cleanDir {
			continue
		}
		if !isCompleteRarSet(a) {
			continue
		}
		if parts == nil {
			parts = make(map[string]struct{})
		}
		for _, p := range a.Parts {
			parts[filepath.Clean(p)] = struct{}{}
		}
	}
	return parts
}

func hasRawSplitArchive(downloadDir string, found []unpack.Archive) bool {
	cleanDir := filepath.Clean(downloadDir)
	for _, a := range found {
		if a.Type != unpack.SplitArchive || filepath.Dir(a.MainFile) != cleanDir {
			continue
		}
		for _, part := range a.Parts {
			isRAR, rarErr := rarheader.IsRAR(part)
			if rarErr != nil || !isRAR {
				return true
			}
			_, multiVol, recErr := rarheader.RecoverVolumeExtension(part)
			if recErr != nil || !multiVol {
				return true
			}
		}
	}
	return false
}

func allRarSetsHaveFirstVolume(downloadDir string, found []unpack.Archive) bool {
	cleanDir := filepath.Clean(downloadDir)
	rarCount := 0
	for _, a := range found {
		if a.Type != unpack.RarArchive || filepath.Dir(a.MainFile) != cleanDir {
			continue
		}
		rarCount++
		if !slices.ContainsFunc(a.Parts, hasFirstRarVolume) {
			return false
		}
	}
	return rarCount > 0
}

func hasFirstRarVolume(part string) bool {
	base := strings.ToLower(filepath.Base(part))
	if firstPartRarPattern.MatchString(base) {
		return true
	}
	return strings.HasSuffix(base, ".rar") && !anyPartRarPattern.MatchString(base)
}

func (s *RarVolumeRecoveryStage) logger(job *Job) *slog.Logger {
	log := s.Log
	if log == nil {
		log = slog.Default()
	}
	return log.With("component", "rar_volume_recovery", "job", job.JobID())
}
