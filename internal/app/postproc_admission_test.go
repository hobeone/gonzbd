package app

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/hobeone/gonzbd/internal/directunpack"
	"github.com/hobeone/gonzbd/internal/history"
	"github.com/hobeone/gonzbd/internal/job"
	"github.com/hobeone/gonzbd/internal/postproc"
	"github.com/hobeone/gonzbd/internal/storagefault"
)

// admittedApp is heldRepairingApp with a download directory at the path
// enqueuePostProc derives, so a job it hands over runs its stages rather
// than failing the empty-directory pre-check.
func admittedApp(t *testing.T, stage gatedStage) (*Application, *job.Job) {
	t.Helper()
	application, j, _ := heldRepairingApp(t, stage)
	dir := filepath.Join(application.config.GetGeneral().DownloadDir, j.Name())
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "held.bin"), make([]byte, 100), 0o600); err != nil {
		t.Fatal(err)
	}
	return application, j
}

// awaitPostProcComplete blocks until finalize reports id finished on
// PostProcComplete, then checks what that report promises on the path a healthy
// run takes: the job has left the dispatcher and the post-processor no longer
// holds it. finalize sends after persistAndCommit returns, and the dispatcher
// removal runs inside persistAndCommit, so both are settled by the time the
// report arrives and the checks are assertions, not a race. (When both
// RemoveJob attempts fail, runCommit leaves the job registered and finalize
// still reports; the first assertion then fails, which is the intent.)
//
// finalize does not report when persistAndCommit returns an error (including
// errFinalizedJobRemoved and errFinalizedJobSuperseded), when a held-volumes
// retry takes over, or when the PostProcComplete buffer is full. The wait is
// bounded by lrWaitDeadline (lrWaitBudget normally, GONZBD_TEST_WAIT under
// mutate, clamped to t.Deadline()) so a missing completion fails promptly
// instead of waiting for the test binary's timeout.
//
// It is for an Application running one job: PostProcComplete is one shared
// channel, so a report for another job is consumed here and cannot be waited
// for afterwards. It fails the test instead of discarding the report.
func awaitPostProcComplete(t *testing.T, application *Application, id string) {
	t.Helper()
	c := lrAwait(t, "PostProcComplete for job "+id, application.PostProcComplete())
	if c.JobID != id {
		t.Fatalf("PostProcComplete reported job %q while waiting for %q", c.JobID, id)
	}
	if _, registered := application.dispatcher.Job(id); registered {
		t.Fatalf("job %s is still registered with the dispatcher after PostProcComplete", id)
	}
	if application.postProcessor.HasJobID(id) {
		t.Fatalf("post-processor still holds job %s after PostProcComplete", id)
	}
}

// admissionsHeld counts the admissions a has not ended.
func admissionsHeld(a *postProcAdmissions) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.jobs)
}

// historyEntry reads id's history entry.
func historyEntry(t *testing.T, application *Application, id string) *history.Entry {
	t.Helper()
	entry, err := application.historyRepo.Get(t.Context(), id)
	if err != nil {
		t.Fatalf("history Get: %v", err)
	}
	return entry
}

// stageLogLines returns every line of the entry's stage log whose stage is
// named stage.
func stageLogLines(t *testing.T, entry *history.Entry, stage string) []string {
	t.Helper()
	var log []struct {
		Stage string
		Lines []string
	}
	if err := json.Unmarshal([]byte(entry.StageLog), &log); err != nil {
		t.Fatalf("decode StageLog: %v", err)
	}
	var lines []string
	for _, e := range log {
		if e.Stage == stage {
			lines = append(lines, e.Lines...)
		}
	}
	return lines
}

// TestFail_WhilePostProcessing_IsNotedAndLeavesTheStatusToTheStages: a
// permanent storage fault on a job whose stages are running does not hand the
// job to the post-processor again. Its reason arrived too late for the stages
// to act on, so the history entry reports what the stages did and carries the
// reason as a warning.
func TestFail_WhilePostProcessing_IsNotedAndLeavesTheStatusToTheStages(t *testing.T) {
	t.Parallel()
	stage := gatedStage{entered: make(chan string, 4), finish: make(chan struct{})}
	application, j := admittedApp(t, stage)
	id := j.ID()

	application.maybeFinalizeJob(j, "")
	awaitStage(t, stage.entered)

	fault := storagefault.Classify("write", "/mnt/ro/held.bin", syscall.EROFS)
	application.Fail(j, fault)
	close(stage.finish)
	awaitPostProcComplete(t, application, id)

	if n := len(application.postProcessor.History()); n != 1 {
		t.Errorf("the post-processor finished %d copies of the job, want 1", n)
	}
	entry := historyEntry(t, application, id)
	if entry.Status != "Completed" || entry.FailMessage != "" {
		t.Errorf("history Status, FailMessage = %q, %q, want Completed with no message", entry.Status, entry.FailMessage)
	}
	warnings := stageLogLines(t, entry, "warnings")
	if len(warnings) != 1 || !strings.Contains(warnings[0], "Failed: "+fault.Error()) {
		t.Errorf("warnings stage lines = %q, want one naming the fault", warnings)
	}
	// finalize defers the admission's release, and the worker runs finalize
	// from OnJobDone, so Stop returning means the release has run. The job
	// reported finished above, so the worker is past choosing between finishing
	// and being interrupted, and Stop does not change which one this job got.
	_ = application.postProcessor.Stop()
	if n := admissionsHeld(&application.postProcAdmissions); n != 0 {
		t.Errorf("admissions held after the job finished = %d, want 0", n)
	}
}

// TestRemoveJob_EndsThePostProcessingAdmission: a job removed while its
// post-processing runs does not keep its admission.
func TestRemoveJob_EndsThePostProcessingAdmission(t *testing.T) {
	t.Parallel()
	stage := gatedStage{entered: make(chan string, 4), finish: make(chan struct{})}
	application, j := admittedApp(t, stage)

	application.maybeFinalizeJob(j, "")
	awaitStage(t, stage.entered)
	removeWithinBudget(t, application, j.ID())
	requireAdmissionsEndedAfterRun(t, application)
}

// TestJobFinalizerCancelled_EndsTheAdmissionOfAnUnregisteredJob: the
// admission is ended even where the dispatcher holds no claim to release.
func TestJobFinalizerCancelled_EndsTheAdmissionOfAnUnregisteredJob(t *testing.T) {
	t.Parallel()
	application := newTestApplication(t)
	f := newJobFinalizer(application)
	j := job.New("unregistered", "unregistered", job.Policy{})
	application.postProcAdmissions.admit(j, "")

	f.cancelled(&postproc.Job{Job: j})
	if n := admissionsHeld(&application.postProcAdmissions); n != 0 {
		t.Errorf("admissions held after cancelled = %d, want 0", n)
	}
}

// TestRunPostProc_DuringTheFinalizerTail_EnqueuesNoSecondCopy: once the worker
// has cleared its busy marker the post-processor no longer reports the job,
// but its finalizer has not yet taken it out of the dispatcher. A launch that
// lands then must not hand the job over again.
func TestRunPostProc_DuringTheFinalizerTail_EnqueuesNoSecondCopy(t *testing.T) {
	t.Parallel()
	stage := gatedStage{entered: make(chan string, 4), finish: make(chan struct{})}
	application, j := admittedApp(t, stage)
	id := j.ID()

	// Only the first finalize waits, so a second copy fails the assertions
	// below rather than hanging the test.
	inTail := make(chan struct{})
	leaveTail := make(chan struct{})
	var leaveOnce sync.Once
	releaseTail := func() { leaveOnce.Do(func() { close(leaveTail) }) }
	// Registered after admittedApp, so it runs before the post-processor's
	// Stop and a t.Fatal below cannot leave Stop waiting on the hook.
	t.Cleanup(releaseTail)
	var finalizes atomic.Int32
	application.finalizeHook = func(*postproc.Job) {
		if finalizes.Add(1) == 1 {
			close(inTail)
			<-leaveTail
		}
	}

	application.maybeFinalizeJob(j, "")
	awaitStage(t, stage.entered)
	close(stage.finish)
	<-inTail
	if application.postProcessor.HasJob(j) {
		t.Fatal("the post-processor still reports the job inside OnJobDone, so this would not test the tail")
	}

	application.runner.runPostProc(t.Context(), id, job.Repairing)
	queuedAgain := application.postProcessor.HasJob(j)
	releaseTail()
	awaitPostProcComplete(t, application, id)

	if queuedAgain {
		t.Error("a launch during the finalizer's tail handed the job to the post-processor again")
	}
	if n := len(application.postProcessor.History()); n != 1 {
		t.Errorf("the post-processor finished %d copies of the job, want 1", n)
	}
}

// TestEnqueue_DuringTheDirectUnpackWait_EnqueuesNoSecondCopy: while the
// admitted enqueue waits for the job's DirectUnpack, the post-processor has not
// been given the job. A launch or a Fail then must not hand it over, and the
// Fail's reason, arriving before the run's reason is sealed, must reach the
// admitted run before its stages and fail its history entry.
func TestEnqueue_DuringTheDirectUnpackWait_EnqueuesNoSecondCopy(t *testing.T) {
	t.Parallel()
	stage := gatedStage{entered: make(chan string, 4), finish: make(chan struct{})}
	close(stage.finish)
	application, j := admittedApp(t, stage)
	id := j.ID()

	// A DirectUnpacker given the first of two volumes waits for the second.
	rarData, err := os.ReadFile("../unpack/testdata/multi_new.part01.rar")
	if err != nil {
		t.Fatalf("read test archive: %v", err)
	}
	duDir := t.TempDir()
	rarPath := filepath.Join(duDir, "multi_new.part01.rar")
	if err := os.WriteFile(rarPath, rarData, 0o600); err != nil {
		t.Fatal(err)
	}
	// Joins the goroutine enqueuePostProc starts for the DirectUnpack wait.
	// Registered before du.Abort's cleanup, so Abort runs first and releases it.
	t.Cleanup(application.wg.Wait)
	du := directunpack.New(slog.New(slog.DiscardHandler), id, duDir, t.TempDir(), directunpack.Options{})
	du.SetAllFilenames([]string{"multi_new.part01.rar", "multi_new.part02.rar"})
	du.Add(t.Context(), "multi_new.part01.rar", rarPath)
	t.Cleanup(du.Abort)
	application.duOrch.inject(id, du)

	application.maybeFinalizeJob(j, "")
	fault := storagefault.Classify("write", "/mnt/ro/held.bin", syscall.EROFS)
	application.Fail(j, fault)
	application.runner.runPostProc(t.Context(), id, job.Repairing)
	handedOver := application.postProcessor.HasJob(j)

	du.Abort()
	awaitPostProcComplete(t, application, id)

	if handedOver {
		t.Error("the job was handed to the post-processor during its DirectUnpack wait")
	}
	if n := len(application.postProcessor.History()); n != 1 {
		t.Errorf("the post-processor finished %d copies of the job, want 1", n)
	}
	if n := len(stage.entered); n != 0 {
		t.Errorf("the stages ran %d times for a job the Fail had already failed, want 0", n)
	}
	entry := historyEntry(t, application, id)
	if want := "Failed: " + fault.Error(); entry.Status != "Failed" || entry.FailMessage != want {
		t.Errorf("history Status, FailMessage = %q, %q, want Failed, %q", entry.Status, entry.FailMessage, want)
	}
}

// TestPostProcAdmissions_AdmitsEachInstanceOnce: an instance is admitted once,
// and not again after its admission is released, and a second instance under
// the same ID is a different job with an admission of its own.
func TestPostProcAdmissions_AdmitsEachInstanceOnce(t *testing.T) {
	t.Parallel()
	var a postProcAdmissions
	first := job.New("same-id", "first", job.Policy{})
	retry := job.New("same-id", "retry", job.Policy{})

	if got := a.admit(first, ""); got != admitted {
		t.Fatalf("first admit(first) = %v, want admitted", got)
	}
	if got := a.admit(first, ""); got != refused {
		t.Errorf("second admit(first) = %v, want refused", got)
	}
	if got := a.admit(retry, ""); got != admitted {
		t.Errorf("admit(retry) under first's ID = %v, want admitted", got)
	}
	a.release(first)
	if got := a.admit(retry, ""); got != refused {
		t.Errorf("admit(retry) after releasing first = %v, want refused", got)
	}
	if got := a.admit(first, "late reason"); got != refusedEnded {
		t.Errorf("admit(first) after its release = %v, want refusedEnded", got)
	}
	if a.has(first) {
		t.Error("has(first) = true after a refused admit of a released instance")
	}
}

// TestPostProcAdmissions_HasIsPerInstance: has is the downloader's HandedOff,
// so it answers for the instance, and stops answering once the admission ends.
func TestPostProcAdmissions_HasIsPerInstance(t *testing.T) {
	t.Parallel()
	var a postProcAdmissions
	first := job.New("same-id", "first", job.Policy{})
	retry := job.New("same-id", "retry", job.Policy{})

	if a.has(first) {
		t.Fatal("has(first) = true before any admission")
	}
	a.admit(first, "")
	if !a.has(first) {
		t.Error("has(first) = false for an admitted instance; the downloader would dispatch it")
	}
	if a.has(retry) {
		t.Error("has(retry) = true for another instance under the same ID; a retry would never download")
	}
	a.release(first)
	if a.has(first) {
		t.Error("has(first) = true after its admission ended")
	}
}

// TestPostProcAdmissions_UnlessHandedOff: fn runs only for an instance that is
// neither admitted nor past its admission, and with the admission lock held,
// so that no admission of it can begin while fn runs. An instance whose
// admission ended can still be registered, when the finalizer's removal
// failed, and fn would then park or un-fail a job already filed in history.
func TestPostProcAdmissions_UnlessHandedOff(t *testing.T) {
	t.Parallel()
	var a postProcAdmissions
	first := job.New("same-id", "first", job.Policy{})
	retry := job.New("same-id", "retry", job.Policy{})
	ended := job.New("ended", "ended", job.Policy{})
	a.admit(first, "")
	a.admit(ended, "")
	a.release(ended)

	if a.unlessHandedOff(first, func() { t.Error("fn ran for an admitted instance") }) {
		t.Error("unlessHandedOff(first) = true for an admitted instance")
	}
	if a.unlessHandedOff(ended, func() { t.Error("fn ran for an instance whose admission has ended") }) {
		t.Error("unlessHandedOff(ended) = true for an instance whose admission has ended")
	}
	ran := false
	if !a.unlessHandedOff(retry, func() {
		ran = true
		if a.mu.TryLock() {
			a.mu.Unlock()
			t.Error("fn ran without the admission lock held; an admission could begin part-way through it")
		}
	}) || !ran {
		t.Errorf("unlessHandedOff(retry) did not run fn (ran = %v) for an instance that is not admitted", ran)
	}
}

// TestPostProcAdmissions_NoReasonAfterTheNotesAreTaken: once the finalizer
// has taken an admission's notes, a later reason reaches neither the run nor
// its history entry: a new reason is refused as refusedEnded, not reported as
// noted and then dropped, while a reason the entry already holds is still
// refused as refused. The instance stays admitted until release.
func TestPostProcAdmissions_NoReasonAfterTheNotesAreTaken(t *testing.T) {
	t.Parallel()
	var a postProcAdmissions
	j := job.New("taken", "taken", job.Policy{})
	a.admit(j, "")
	if got := a.admit(j, "Failed: before"); got != refusedReasonKept {
		t.Fatalf("precondition: admit with a first reason = %v, want refusedReasonKept", got)
	}
	if got := a.admit(j, "Failed: noted"); got != refusedReasonNoted {
		t.Fatalf("precondition: admit with a second reason = %v, want refusedReasonNoted", got)
	}
	a.closeAndTakeNotes(j)

	if got := a.admit(j, "Failed: after the notes were taken"); got != refusedEnded {
		t.Errorf("admit after the notes were taken = %v, want refusedEnded: the reason would be reported noted and then dropped", got)
	}
	for _, held := range []string{"Failed: before", "Failed: noted"} {
		if got := a.admit(j, held); got != refused {
			t.Errorf("admit of %q, which the entry holds, after the notes were taken = %v, want refused", held, got)
		}
	}
	if !a.has(j) {
		t.Error("has = false after the notes were taken; the instance is admitted until release")
	}
	if got := a.admit(j, ""); got != refused {
		t.Errorf("admit with no reason after the notes were taken = %v, want refused", got)
	}
}

// TestPostProcAdmissions_KeepsTheFirstFailureReason: a refused call's reason
// becomes the run's only while the admission has none and is not sealed; any
// other new reason is noted once.
func TestPostProcAdmissions_KeepsTheFirstFailureReason(t *testing.T) {
	t.Parallel()
	var a postProcAdmissions
	j := job.New("reasons", "reasons", job.Policy{})
	a.admit(j, "")
	if got := a.admit(j, "first"); got != refusedReasonKept {
		t.Errorf("admit with a first reason = %v, want refusedReasonKept", got)
	}
	if got := a.admit(j, "first"); got != refused {
		t.Errorf("admit repeating the kept reason = %v, want refused", got)
	}
	if got := a.admit(j, "second"); got != refusedReasonNoted {
		t.Errorf("admit with a second reason = %v, want refusedReasonNoted", got)
	}
	if got := a.admit(j, "second"); got != refused {
		t.Errorf("admit repeating a noted reason = %v, want refused", got)
	}
	if got := handOverReason(&a, j); got != "first" {
		t.Errorf("hand-over reason = %q, want %q", got, "first")
	}
	if got := a.closeAndTakeNotes(j); len(got) != 1 || got[0] != "second" {
		t.Errorf("notes = %q, want [second]", got)
	}

	sealed := job.New("sealed", "sealed", job.Policy{})
	a.admit(sealed, "")
	if got := handOverReason(&a, sealed); got != "" {
		t.Errorf("hand-over reason = %q, want empty", got)
	}
	if got := a.admit(sealed, "late"); got != refusedReasonNoted {
		t.Errorf("admit with a reason after seal = %v, want refusedReasonNoted", got)
	}
	if got := handOverReason(&a, sealed); got != "" {
		t.Errorf("hand-over reason after a late reason = %q, want empty", got)
	}
	if got := a.closeAndTakeNotes(sealed); len(got) != 1 || got[0] != "late" {
		t.Errorf("notes after a late reason = %q, want [late]", got)
	}
	if got := a.closeAndTakeNotes(job.New("absent", "absent", job.Policy{})); got != nil {
		t.Errorf("notes of an unadmitted job = %q, want nil", got)
	}
}

// TestWithFailureNotes_LeavesThePostProcessorsJobAlone: notes are added to a
// copy's stage log, never to the post-processor's own job, and change no
// field buildHistoryEntry derives the status from.
func TestWithFailureNotes_LeavesThePostProcessorsJobAlone(t *testing.T) {
	t.Parallel()
	ppJob := &postproc.Job{StageLog: []postproc.StageLogEntry{{Stage: "repair"}}}
	if got := withFailureNotes(ppJob, nil); got != ppJob {
		t.Error("withFailureNotes without notes did not return its argument")
	}
	got := withFailureNotes(ppJob, []string{"late"})
	if len(ppJob.StageLog) != 1 {
		t.Errorf("the original's StageLog has %d entries, want 1", len(ppJob.StageLog))
	}
	if n := len(got.StageLog); n != 2 || got.StageLog[1].Stage != "warnings" ||
		len(got.StageLog[1].Lines) != 1 || !strings.HasSuffix(got.StageLog[1].Lines[0], "late") {
		t.Errorf("copy's StageLog = %+v, want the original plus one warnings entry naming the note", got.StageLog)
	}
	if got.FailMsg != "" {
		t.Errorf("copy's FailMsg = %q, want empty", got.FailMsg)
	}
}
