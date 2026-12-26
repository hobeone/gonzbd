package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hobeone/gonzbd/internal/config"
	"github.com/hobeone/gonzbd/internal/dispatch"
	"github.com/hobeone/gonzbd/internal/fsutil"
	"github.com/hobeone/gonzbd/internal/postproc"
)

// ErrInvalidJobName reports a rename refused because the requested name,
// once spaces and dots are trimmed, leaves nothing to name a directory with.
var ErrInvalidJobName = errors.New("invalid job name")

// jobNameTaken reports whether name is unavailable as a job's directory
// name: another queued job has it, or something exists at that name (or at
// _FAILED_<name> in the download directory) in the download directory, the
// complete directory, or a category directory under it. AddJob and RenameJob
// both pass it to uniqueName. It does not see a name a retry has reserved
// (Dispatcher.ReserveName), which is held in the registry before anything is on
// disk; claimJobName absorbs the registry's refusal.
func (app *Application) jobNameTaken(snap *config.Config, name string) bool {
	if app.queuedName(name) {
		return true
	}
	gen := &snap.General
	// Lstat, not Stat, for the reason given on fsutil.GetUniqueRelPath:
	// this decides whether a job directory name is available to create, and
	// a dangling symlink at that name reads as absent under Stat. The
	// MkdirAll that follows would then resolve the link rather than make the
	// directory we chose.
	if _, err := os.Lstat(filepath.Join(gen.DownloadDir, name)); err == nil {
		return true
	}
	if _, err := os.Lstat(postproc.FailedDir(filepath.Join(gen.DownloadDir, name))); err == nil {
		return true
	}
	if _, err := os.Lstat(filepath.Join(gen.CompleteDir, name)); err == nil {
		return true
	}
	for _, cat := range snap.Categories {
		if cat.Dir == "" {
			continue
		}
		if _, err := os.Lstat(filepath.Join(gen.CompleteDir, cat.Dir, name)); err == nil {
			return true
		}
	}
	return false
}

// RenameJob renames a queued job whose download has not begun and returns the
// name it was given; Dispatcher.SetName refuses a job that has begun, with
// dispatch.ErrJobStarted, since a rename moves no files. The name
// is the job's download directory (DownloadDir/<name>), so it is sanitised
// with fsutil.SanitizeFolderName, as ingest does (ingest's spam-stripping
// CleanupName is not applied: the user chose this name), then made unique
// with uniqueName and jobNameTaken, as AddJob does. A name that trims
// to nothing is refused with ErrInvalidJobName. Dispatcher.SetName then
// refuses anything that is still not one path component or that another
// job took meanwhile.
func (app *Application) RenameJob(id, name string) (string, error) {
	if strings.Trim(name, " .") == "" {
		return "", fmt.Errorf("app: rename %s to %q: %w", id, name, ErrInvalidJobName)
	}
	row, ok := app.dispatcher.Row(id)
	if !ok {
		return "", app.dispatcher.SetName(id, name) // reports ErrNotFound
	}
	snap := app.config.Snapshot()
	name = fsutil.SanitizeFolderName(name, snap.Downloads.SanitizeOptions())
	if name == row.Header.Name {
		// Not uniqueName: the job's own name is not "taken" by itself. Not an
		// early return either: SetName owns the refusal of a started job, and
		// a same-name rename of one is still a rename request.
		if err := app.dispatcher.SetName(id, name); err != nil {
			return "", fmt.Errorf("app: rename %s: %w", id, err)
		}
		return name, nil
	}
	name, err := app.claimJobName(snap, name, func(n string) error { return app.dispatcher.SetName(id, n) })
	if err != nil {
		return "", fmt.Errorf("app: rename %s: %w", id, err)
	}
	return name, nil
}

// maxJobNameAttempts bounds claimJobName. Each refusal means another job was
// registered, renamed or reserved (by a retry) under the chosen name after it
// was chosen, so each
// retry follows a lost race; the bound only stops an unending run of them.
const maxJobNameAttempts = 32

// claimJobName chooses a name from base with uniqueName and jobNameTaken, and
// passes it to claim, the registry call that writes it: Dispatcher.Add for
// AddJob, Dispatcher.SetName for RenameJob. The registry refuses a name
// another job holds or has reserved (dispatch.ErrJobNameTaken), which happens
// when that job took it after it was chosen here, or when a retry reserved it
// and has not restored its directory yet, so jobNameTaken sees nothing. A name
// the registry refused is not chosen again, so the next choice is the next
// suffix either way. It returns the name claim accepted, or claim's first other
// error.
func (app *Application) claimJobName(snap *config.Config, base string, claim func(name string) error) (string, error) {
	refused := map[string]bool{}
	for range maxJobNameAttempts {
		name := uniqueName(base, func(n string) bool { return refused[n] || app.jobNameTaken(snap, n) })
		if app.jobNameChosenHook != nil {
			app.jobNameChosenHook(name)
		}
		err := claim(name)
		if !errors.Is(err, dispatch.ErrJobNameTaken) {
			return name, err
		}
		refused[name] = true
	}
	return "", fmt.Errorf("app: no free job name from %q after %d attempts: %w", base, maxJobNameAttempts, dispatch.ErrJobNameTaken)
}
