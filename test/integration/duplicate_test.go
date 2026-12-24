//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hobeone/gonzbd/internal/constants"
)

// TestIntegration_DuplicateDetection covers MD5 duplicate detection across
// the active queue and the NZB backup created on each add.
//
// PAST FLAKE — read this before assuming a failure here is your change.
//
// This test spent part of #298 failing at ~14% (13 runs in 90) with
// "database is locked" out of app.AddJob → sqlite store insert job, both as
// plain SQLITE_BUSY (5) and BUSY_SNAPSHOT (517). It is fixed; history.TestOpen_TakesTheWriteLockAtBegin
// (named below) is now the deterministic check, as this test no longer overlaps
// job 1's history commit with jobs 2 and 3.
//
// What it was. SQLiteStore.Add opened a deferred transaction, read
// SELECT MAX(sort_key), and then wrote. Under WAL that has to upgrade to the
// write lock, and if another connection holds it SQLite returns
// SQLITE_BUSY immediately rather than invoking the busy handler — waiting
// while already holding a read snapshot could deadlock. So busy_timeout(5000)
// in internal/history/db.go never applied to it, and the only recourse was
// to restart the transaction. Add also wrote the manifest file, and its
// fsync, inside that transaction, which held the write lock for as long as
// the disk took.
//
// Why here. When this flaked, the first job failed and finalized into history
// (now jobFinalizer.persistAndCommit; the old MoveToHistory helper is gone)
// while jobs two and three were being added — a genuine concurrent commit, not
// test scaffolding. The first job now completes and the test waits for it to
// leave the queue and land in history with its MD5 before adding jobs two and
// three, so the history duplicate path is exercised deterministically. #298
// then gave every add an NZB backup write, whose fsync widened the gap between
// Add's read and its write enough to lose the race regularly. Nothing about
// the failure was specific to duplicate detection; this test just had three
// sequential adds overlapping a live pipeline.
//
// What fixed it: _txlock=immediate in internal/history/db.go, which takes
// the write lock at BEGIN so there is no upgrade to contend on and
// busy_timeout finally applies, plus Add writing the manifest before the
// transaction opens rather than holding the write lock across its fsync.
// Measured 0 in 40 runs afterwards, from 13 in 90 before. The unit pin that
// held the property directly, TestSQLiteStore_AddSurvivesConcurrentCommits,
// went with internal/queue; history.TestOpen_TakesTheWriteLockAtBegin replaces
// it and is the deterministic one, asserting that a second BeginTx blocks
// while a write transaction is open. This test remains the end-to-end check,
// but it should not be relied on to catch a dropped DSN parameter: its
// unpatched failure rate was 13 in 90, so a regression passes it most of the
// time.
//
// A retry loop was tried and removed. It was not merely redundant once the
// DSN change landed but actively harmful: contention moved to BeginTx, which
// blocks for the full busy_timeout (5.01s measured) rather than failing
// fast, so retrying multiplied the wait instead of avoiding it — 48.8s for
// ten attempts, all of it under q.mu, which Queue.Add holds across both
// store.Add and store.ShiftSortKey. See withWriteTx's doc comment.
//
// If it returns: reproduce it standalone in a loop rather than trusting a
// single run — an early read of this as "only under full-suite load" came
// from a lucky streak of isolated passes and was wrong. Then check whether
// a new read-then-write transaction has been added without withWriteTx.
func TestIntegration_DuplicateDetection(t *testing.T) {
	t.Parallel()
	payload := []byte("dummy content")
	files := []TestFile{{Name: "duplicate.bin", Payload: payload}}
	rawNZB := BuildNZB(files)
	// Serve the file so job 1 completes (writing its MD5 to history) rather
	// than failing, which is skipped by duplicate detection.
	srv := newMockServer(t, files)
	// We need a stable directory to check the admin/nzb folder
	dir := t.TempDir()
	a := newTestAppWithDir(t, srv.Addr(), dir)

	// 1. Add first NZB
	job1 := addNZBJob(t, a, rawNZB, "duplicate")

	// Verify NZB backup exists under the original filename.
	//
	// newTestAppWithDir sets AdminDir = downloadDir (dir here), and AddJob
	// backs up under filepath.Join(app.cfg.AdminDir, "nzb") -- see
	// buildAppConfig in testhelpers_test.go.
	nzbBackupDir := filepath.Join(dir, "nzb")
	backupPath := filepath.Join(nzbBackupDir, "duplicate.nzb.gz")
	if _, err := os.Stat(backupPath); err != nil {
		t.Errorf("NZB gzip backup missing: %v", err)
	}

	// Wait for job 1 to leave the active queue and land in history with its
	// MD5 so jobs 2 and 3 strictly exercise the history duplicate path.
	if !waitForHistory(t, a, "duplicate", 10*time.Second) {
		t.Fatal("timed out waiting for job 1 to enter history")
	}
	entry1, err := a.GetHistory(t.Context(), job1.ID())
	if err != nil || entry1 == nil {
		t.Fatalf("GetHistory(%s): entry=%v err=%v", job1.ID(), entry1, err)
	}
	if entry1.Status != string(constants.StatusCompleted) {
		t.Fatalf("job 1 history Status = %q (fail=%q), want %q", entry1.Status, entry1.FailMessage, constants.StatusCompleted)
	}
	if entry1.MD5Sum == "" {
		t.Fatalf("job 1 history MD5Sum is empty; expected persisted NZB digest")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, ok := a.Dispatcher().Row(job1.ID()); !ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for job 1 (%s) to leave the dispatcher", job1.ID())
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 2. Add same NZB again (same MD5 trigger against history)
	job2 := addNZBJob(t, a, rawNZB, "duplicate")

	// 3. Verify it is paused and has duplicate warning
	row2, ok := a.Dispatcher().Row(job2.ID())
	if !ok {
		t.Fatalf("duplicate job not in dispatcher")
	}
	if row2.Status() != constants.StatusPaused {
		t.Errorf("duplicate job status = %q, want Paused", row2.Status())
	}
	if row2.Header.DuplicateReason != "Duplicate NZB" {
		t.Errorf("duplicate job DuplicateReason = %q, want 'Duplicate NZB'", row2.Header.DuplicateReason)
	}

	// A duplicate now gets a backup of its own, under a suffixed name.
	//
	// This reverses the earlier behaviour of skipping the write. The backup
	// is the only surviving copy of the article message-IDs once a job's
	// manifest is unlinked at finalization, so a job without one cannot be
	// retried — and a non-forced duplicate is enqueued paused, meaning the
	// operator can resume it, download it, and have it fail. The original
	// file is left intact rather than overwritten, because admin/nzb/ is
	// browsed by hand for the name a job was submitted under.
	if row2.Header.NZBBackup == "" {
		t.Error("duplicate job recorded no NZB backup, so it cannot be retried if resumed")
	}
	if row2.Header.NZBBackup == "duplicate.nzb.gz" {
		t.Error("duplicate job reused the first job's backup name; the original would be overwritten")
	}
	if _, err := os.Stat(filepath.Join(nzbBackupDir, row2.Header.NZBBackup)); err != nil {
		t.Errorf("duplicate job's backup %q missing: %v", row2.Header.NZBBackup, err)
	}
	if _, err := os.Stat(backupPath); err != nil {
		t.Errorf("first job's backup was clobbered by the duplicate: %v", err)
	}

	// 4. Add same NZB again with DIFFERENT filename (MD5 trigger).
	// Still detected as a duplicate, still paused.
	job3 := addNZBJob(t, a, rawNZB, "duplicate-renamed")
	row3, ok := a.Dispatcher().Row(job3.ID())
	if !ok {
		t.Fatalf("MD5 duplicate job not in dispatcher")
	}
	if row3.Status() != constants.StatusPaused {
		t.Errorf("MD5 duplicate job status = %q, want Paused", row3.Status())
	}

	// Same reasoning as above: paused, but resumable, so it needs a backup.
	// This one takes its own filename with no suffix, since nothing else
	// claims it.
	if row3.Header.NZBBackup != "duplicate-renamed.nzb.gz" {
		t.Errorf("MD5 duplicate NZBBackup = %q, want %q", row3.Header.NZBBackup, "duplicate-renamed.nzb.gz")
	}
	if _, err := os.Stat(filepath.Join(nzbBackupDir, "duplicate-renamed.nzb.gz")); err != nil {
		t.Errorf("MD5 duplicate's backup missing: %v", err)
	}
}

func TestIntegration_DirectoryCollision(t *testing.T) {
	t.Parallel()
	srv := newMockServer(t, nil)
	dir := t.TempDir()

	// Pre-create a directory that would collide
	collidingDir := filepath.Join(dir, "collision")
	if err := os.MkdirAll(collidingDir, 0755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	a := newTestAppWithDir(t, srv.Addr(), dir)

	payload := []byte("dummy content")
	files := []TestFile{{Name: "data.bin", Payload: payload}}
	rawNZB := BuildNZB(files)

	// Add job with name "collision"
	job := addNZBJob(t, a, rawNZB, "collision")

	// Verify job was renamed to collision.1
	if job.Name() != "collision.1" {
		t.Errorf("job name = %q, want collision.1", job.Name())
	}
}
