# Post-Processing Pipeline Contract

This document is the contract for `internal/postproc`, `internal/par2`, and
`internal/unpack`: the stage execution state machine, queue scheduling, repair and
extraction rules, script execution isolation, and per-job directory isolation.

`docs/ARCHITECTURE.md` describes post-processing high-level design. This document
establishes its contract-level invariants and error escalation rules.

**This states the contract in the present tense, including parts not yet built.**
That is deliberate — it is the target the code is held to, not a report on the
code as it stands. The Status section below records exactly what has landed.
Where the two disagree, the code is wrong and the gap is a bug, not a
documentation error.

## Why this exists

Post-processing transforms downloaded assemblies into final destination files. It
handles complex, non-deterministic operations: verification, PAR2 recovery block
calculations, archive decompression (RAR, 7z, TAR, split join), deobfuscate, file
renaming, and execution of arbitrary user-defined scripts.

Multi-stage post-processing introduces subtle failure modes:

- **Dirty working directories**: A failure in repair or unpack halting cleanup or
  logging stages, leaving temporary files and incomplete extractions in place.
- **Redundant PAR2 repair subprocesses**: Executing expensive multi-minute `par2`
  processes on files that already passed CRC32 checks or were successfully
  extracted by DirectUnpack.
- **Accidental deletion across downloads**: Deleting files in a shared or reused
  directory that belong to other jobs (#3462); prevented by per-job DownloadDir
  exclusivity (Invariant 4).
- **Environment leakage to user scripts**: User post-processing scripts failing
  or hanging due to unhandled environment variables, missing positional args, or
  un-capped log output.

## Pipeline Architecture & Queue Scheduling

Post-processing is orchestrated by a single `PostProcessor` instance owning a
single worker goroutine (`run`).

- **Queue primitive (`ppQueue`)**: A mutex-protected FIFO slice of `*Job` items.
  `Process(job)` appends to the queue; the single worker dequeues items via
  `q.Pop(ctx)`.
- **At most one run of a job instance**: `Process` accepts any job,
  including one whose ID is already queued or running. The app admits at most
  one post-processing run of a job instance, ever, in
  `Application.enqueuePostProc`, which keeps the admission record
  (`postProcAdmissions`). It has three callers
  (`git grep -n 'enqueuePostProc(' -- 'internal/*.go' ':!*_test.go'`
  returns them and the definition): `appRunner.runPostProc`,
  `fileOwedUnwantedFailure`, and `finalizeRegistered`, which hands over only
  the instance it is given while that instance is registered. It is the body
  of `maybeFinalizeJob`, which `runAssess` and the unwanted-extension ingest
  check call with the instance they hold; `Application.Fail` calls it with
  the instance its storage fault belongs to, and `finalizeHopeless`, the body
  of the downloader's and the pipeline's hopeless callbacks, with the
  instance it resolved
  (`git grep -n 'finalizeRegistered(' -- 'internal/*.go' ':!*_test.go'`
  returns those 3 call sites and the definition). An admission starts before the DirectUnpack wait and
  ends once `jobFinalizer.finalize` or `jobFinalizer.cancelled` has run, so it
  covers the two windows `HasJob` does not see: the wait before `Process`, and
  the callback tail after the worker clears its busy marker. Ending it does not
  deregister the instance: the dispatcher still holds one whose removal
  failed. So an ended admission leaves the instance recorded, held weakly
  until the job is collected, and a later call for it is refused rather than
  start a second run whose finalize would file the job in history again. It
  is keyed by job instance, so a retry
  registered under the ID of a job still being finalized is admitted. Such a
  retry registers only once `jobFinalizer.persistAndCommit` has returned,
  in the finalize tail that runs before the admission ends: while
  `persistAndCommit` commits, `RetryHistoryJob` refuses the ID, with or
  without the transition lock (`jobTransitions`). An
  admission a shutdown interrupts is never ended.
- **A removed job is not handed over**: `enqueuePostProc` calls `Process`
  only after `postProcAdmissions.beginHandOver`, which refuses a job instance
  `RemoveJob` has marked removed (`jobTransitions.markRemoved`); a refused
  enqueue runs nothing and hands the job to `jobFinalizer.cancelled`, which
  releases its launch claim and ends its admission. The claim is that
  enqueue's to release: at `Extracting` and `Finalizing` the dispatcher's
  cancel does not interrupt the job, so `appWorkers.Abort` never runs for it.
  After marking, `RemoveJob` calls `postProcAdmissions.withdraw`, which
  signals a DirectUnpack wait the enqueue is in to abort its unpacker —
  `duOrch.abortJob` cannot reach one `duOrch.collect` has already taken — and
  returns only once that wait has ended, so nothing `RemoveJob` deletes is
  still being written. An unpacker still in the orchestrator is aborted by
  `duOrch.abortJob`, which `RemoveJob` calls after marking, and
  `directUnpackOrchestrator.maybeStart` starts none for a marked instance, so
  a volume completing after that abort starts no unpacker
  (`TestRemoveJob_CompletionAfterTheAbort_StartsNoUnpacker`). `withdraw`
  likewise waits for a hand-over already past the
  check, so the `Cancel` it makes afterwards finds that job queued or
  running. A `RemoveJob` whose `dispatcher.Remove` fails keeps its mark, so
  every later hand-over of that instance is refused too, and a finalizer of
  it files nothing: the job is not filed in history, and the finalizer's own
  dispatcher removal is among the steps it skips. A later `RemoveJob` of the
  instance proceeds as the failed one would have
  (`TestFinalize_SkipsAJobWhoseRemovalFailed`).
- **A job at Assessing is handed over by its Assessing worker**:
  a deferring hand-over (`enqueuePostProc` with `deferAtAssessing`, as
  `Fail`, `finalizeHopeless` and `fileOwedUnwantedFailure` make it) admits no job
  whose open attempt is at `Assessing`, has
  `Assessing` recorded as its next state, or is complete at `Fetching`, where
  the download-complete report records it
  (`postProcAdmissions.admitUnlessAssessing`). Admitting one ran the finalize
  beside `runAssess`, which reads the manifest, the progress record and the
  download directory the finalize tears down, and whose report could move
  the admitted job on. The reason is kept for the job's Assessing worker
  instead. That worker hands the job over in place of its verdict, through
  `maybeFinalizeJob` and `FinishedJob(OutcomeFailed)` as a hopeless verdict
  does, and hands over a reason that arrived after its last look and before
  its report once the report is made. The state is read under the lock the
  admission is recorded under, so a job admitted by a deferring hand-over from
  `Fetching` was not complete when it was read. Both download-complete
  reports go through `Application.reportDownloadComplete`, which reads the
  job complete before it reads the admission, so it finds that admission and
  makes no report. A reason waits for a worker the tick has yet to launch, and
  the tick launches none for a paused job. A job `Stall` paused is resumed by
  the deferring hand-over (`enqueuePostProc`'s `handOverStall`), since the
  hand-over clears the stall record the re-evaluation would have resumed it
  from; a job the user paused keeps the reason until the user resumes it
  (`TestFail_OnAStalledCompleteJobAtFetching_ResumesItForAssessing`,
  `TestFail_OnAUserPausedJob_DefersWithoutResumingIt`,
  `TestFinalizeHopeless_OnAStalledJobAwaitingAssessing_ResumesItForAssessing`). A reason `Fail`
  deferred shows meanwhile as `Header.FailReason`, which `Fail` sets before
  it hands off; a hopeless callback sets no such field. It is held in memory, as an
  admission is, and dies with the process
  (`TestFail_AtAssessingWithALiveWorker_DefersToTheWorkersExit`,
  `TestFail_WithAssessingPending_DefersToTheWorkerTheTickLaunches`,
  `TestFail_OnACompleteJobAtFetching_DefersToAssessing`,
  `TestFail_BetweenTheVerdictAndItsReport_IsHandedOffAfterTheReport`).
- **An admitted job is not downloaded**: `finalizeRegistered` moves no persisted
  position, so a job it hands over from `Fetching` — `Fail`, the hopeless
  callbacks — keeps a dispatchable row (`IntentRun`, at `Fetching`) until the
  finalizer's `CancelJob`. The downloader skips an admitted job anyway, and no
  download-complete report is made for one, neither by its Fetching worker nor
  by a file completing after the hand-off: both reporters go through
  `Application.reportDownloadComplete`. The downloader and that report both
  read the admission record (`postProcAdmissions.has`, which is
  `downloader.Options.HandedOff`), and `enqueuePostProc` admits before it calls
  `CloseJobHandles`. A report would have the tick launch `runAssess` beside
  the run (`TestCompleteFinalizedFile_AdmittedJobIsNotReportedDownloaded`). "The downloader skips an admitted job anyway" bounds
  what dispatches a *new* article; it does not by itself stop one already
  queued before the hand-off — `fetchArticle`'s own per-request check
  (`docs/nntp-downloader-contract.md` invariant 6/7) is what drops that one
  before any network I/O. An article already in flight (past that check,
  mid-fetch) at the hand-off is refused at the assembler's open: the
  pipeline's resolver answers `assembler.ErrJobClosed` when the instance the
  write carries is admitted, and the admission precedes `CloseJobHandles`, so
  every write the worker processes after the close arm sees it, including one
  that arrives after `enqueuePostProc` forgot the job's cached file info.
  `TestFail_AJobInPostProcessingIsNotDispatched`,
  `TestWriteArticle_AfterTheJobClosedCreatesNoFile`, and (for the per-request
  check itself) `TestFetchArticle_HandedOffJobIsNotFetched` are the pins. A downloader
  reload leaves an admitted job's progress alone, and that of a job whose
  admission has ended: `ReloadDownloader` runs
  `Job.ClearEmittedForReload` under `postProcAdmissions.unlessHandedOff`, so
  it neither un-fails the articles whose failed bytes the run and its history
  entry read, nor overlaps an admission that begins during the reload
  (`TestReloadDownloader_LeavesAnAdmittedJobsProgressAlone`). Since no more
  files arrive for it, a job admitted before its download finished
  (`Job.IsComplete` false) has its DirectUnpacker aborted rather than awaited.
  `enqueuePostProc` reads that right after the admission, before it drops
  the job's file paths (`pipeline.forgetJob`) and collects the unpacker, and
  `directUnpackOrchestrator.maybeStart` starts no unpacker for an admitted
  job, so none is started after the collect while the admission lasts, and
  the collected one is awaited only once the download finished, when it
  has had every feed it will get; a volume it was not fed fails that set,
  which the unpack stage then re-extracts; see
  `docs/durability-contract.md` § "DirectUnpack streaming contract".
  Unless the user pauses it, such a job keeps its pool-A lease until the
  finalizer's `CancelJob`, as a `Repairing` job waiting in the queue does
  (`needsLease`, `internal/sched/requirements.go`); a per-job pause at
  `Fetching` returns the lease (`Dispatcher.PauseJob`) and keeps the job's
  manifest resident. Giving it back early otherwise is not a saving:
  a job parked at `Fetching` with `IntentRun` is granted a lease and launched
  again on the next tick, and while it holds none the dispatcher evicts its
  manifest (`docs/dispatch-contract.md` § "Manifest residency is derived from
  pool membership and pause"), which the run's download listing
  (`buildDownloadFileList`) reads. It degrades rather than fails on an evicted
  job: the listing records "File listing unavailable"
  (`internal/postproc/filelist.go`).
- **Which copy's information wins**: a refused call hands nothing over. The
  admitted call keeps everything it gathered, including the DirectUnpack
  results, which `duOrch.collect` hands out only once. The history entry's
  status reflects what the stages did. A refused call's failure reason becomes
  the run's `FailMsg` only if it arrives before `enqueuePostProc` builds the
  `postproc.Job`, which seals the admission, and only if the admission has no
  reason yet; the stages then skip, and the entry is Failed with that reason.
  Any other new reason is logged at warn and added to the entry's stage log as
  a `warnings` line, without changing its status. The admitted call offers
  one reason of its own the same way: any storage fault from its
  `CloseJobHandles`, permanent or retryable, which it offers before the seal;
  see `docs/durability-contract.md` for what a close-time fault and a close
  timeout with no fault observed mean there.
- **In-flight tracking & cancellation**: `PostProcessor` tracks the active job
  (`currentJob`) and an independent job context (`currentJobCancel`).
  Calling `CancelJob(j)` either removes a pending job from `ppQueue` or cancels
  the active job's context mid-stage so the running tool returns promptly without
  stopping the worker itself. It matches `j` by instance, as `HasJob` does, so
  it leaves alone another instance of the job under the same ID. A job
  `CancelJob` removed or interrupted is handed
  to `OnJobCancelled` rather than `OnJobDone` — synchronously, before `CancelJob`
  returns, for a pending job, and by the worker once the stage pipeline has
  returned, for the active one. A `CancelJob` that lands after the worker has seen
  the job finish still ends in `OnJobDone`, and a shutdown fires neither; the
  `Options.OnJobCancelled` doc has the full set. The app wires that callback to
  `jobFinalizer.cancelled`, which releases the job's dispatcher launch claim.
  Releasing it only after the stage returns is what keeps `RemoveJob` from
  tearing down files a stage is still using. That holds for `Repairing` as
  well as `Extracting`/`Finalizing`: the dispatcher's cancel aborts a running
  `Repairing` job, and `appWorkers.Abort` does not yield a job instance the
  post-processor holds (`HasJob`, which compares instances, so an earlier
  instance of the job still in post-processing does not count). Its claim is released on the post-processor's way
  out instead: by this callback, by `jobFinalizer.persistAndCommit` through
  `OnJobDone` for a job that finished, or by `Shutdown`'s yield after a stop.
  `RemoveJob` cancels in the dispatcher before it cancels here, so a job the
  runner hands over after the abort looked is still stopped by this `CancelJob`,
  though the abort has already released its claim and `RemoveJob` does not
  wait for its stage to return.
- **Crash recovery handoff**: nothing marks a job as in post-processing on
  disk. If the daemon crashes or shuts down while a job is being processed,
  `workerCtx` cancellation halts stage execution and the job stays in the
  queue, and the next startup resumes it from its persisted dispatcher state.
  A job at `Repairing`, `Extracting` or `Finalizing` is post-processed again
  (and if `finalize` had already moved its files into a per-job `FinalDir`
  before the crash, `processJob`'s pre-check skips up through `finalize` and
  runs only `script`; see Core Pipeline Invariant 2);
  one handed over from `Fetching` is back at `Fetching`, where it downloads
  again if it is incomplete. If it is complete, its Fetching worker reports it
  download-complete (`appRunner.runFetch`) and it reaches post-processing
  through `Assessing`, as a job whose last file completes in the process does.
  `Application.Start` hands no job to post-processing itself. Before the first
  tick it drops a queued job already filed in history
  (`Application.reconcileBeforeFirstTick`), so such a duplicate is not routed
  onward.

## Full 13-Stage Execution Sequence

The complete post-processing pipeline consists of 13 registered stages configured in
`internal/app/stages.go` and executed sequentially for every job:

```
[ 1. quickcheck ] ──► [ 2. repair ] ──► [ 3. rar_volume_recovery ] ──► [ 4. unpack ]
                                                                             │
                                                                             ▼
[ 7. recover_par2_names ] ◄── [ 6. sample_cleanup ] ◄───────────── [ 5. extracted_repair ]
       │
       ▼
[ 8. par2_cleanup ] ──► [ 9. deobfuscate ] ──► [ 10. unwanted_cleanup ] ──► [ 11. extension_cleanup ]
                                                                                       │
                                                                                       ▼
                                                     [ 13. script ] ◄── [ 12. finalize ]
```

### Stage Responsibilities & Self-Gating Matrix

Stages do NOT abort the loop on error. Each stage checks job flags (`ParError`,
`UnpackError`, `quickCheck`, PP level) to decide whether to execute, skip,
or modify its behavior. One gate is the pipeline's rather than the stage's:
`runStage` does not run a stage that deletes files from `DownloadDir` as it
runs (a `payloadDeleter`: `sample_cleanup`, `unwanted_cleanup`,
`extension_cleanup`) for a failed job (`Job.Failed`), so a failed job's
directory is left for a retry (#907):

| Stage Name | Responsibilities | Skip / Gating Condition | Key Flags Updated |
|---|---|---|---|
| **`quickcheck`** | Relocates flat files into expected subdirs; verifies file CRC32s against par2 headers without executing `par2`; defers each par2 set that protects what an archive extracts to until after unpack; records each set that reads as nothing while no recovery volume is held; records each set that protects only archives nobody posted. | Skipped if disabled or `PP < 1`. | Sets `quickCheck` to one of `NotRun` / `Clean` / `Damaged` / `Inconclusive` / `Unidentified`, `deferredPar2Sets`, `unverifiedPar2Sets` and `absentPar2Sets`. |
| **`repair`** | Executes native Go `go_par2` engine or external `par2` verify/repair if files are missing or corrupted, for every par2 set in none of `deferredPar2Sets`, `unverifiedPar2Sets` and `absentPar2Sets`. | Skipped if `PP < 1`, `quickCheck == Clean`, or `quickCheck == Unidentified`. Runs for every other outcome, `NotRun` included, whatever DirectUnpack extracted (#953). | Sets `ParError` and `Par2Renames`. |
| **`rar_volume_recovery`** | Renames obfuscated RAR5 volume files (e.g. `abc.001` → `abc.part001.rar`, or uniquely-stemmed `.partNN.rar` / `.rNN` volumes) using RAR5 header volume sequencing when no top-level RAR set is detected or any top-level RAR set lacks its first volume (#1096). | Skipped if disabled, every top-level detected RAR set already has its first volume (`.rar` or `.part0*1.rar`), or volume indexing is ambiguous. | Renames volume files in `DownloadDir`. |
| **`unpack`** | Decompresses archives (`RAR`, `7z`, `TAR`, `split join`) up to `maxUnpackDepth = 3` recursive passes using native pure-Go engines (`go_rar`, `go_7z`, `go_tar`, `filejoin`) with optional external CLI fallbacks (`unrar`, `7z`). Respects `DirectUnpackSets` to skip already-extracted archives. When archive cleanup is enabled (`enable_rar_cleanup`) and the job's `PP` is 3 (`+Delete`), records extracted archive parts in `Job.pendingDeletions` for deletion at `finalize` (#768, #1015); at `PP = 2` the archives stay beside the extracted files. An archive whose type is disabled (`enable_unrar`, `enable_7zip`, `enable_filejoin` or `enable_tar` off) is skipped, not extracted: `extractArchive` asks `archiveTypes.allows`, reports the archive as not attempted, and unpack neither records its parts for deletion nor counts it as an extraction, so `finalize` delivers it as it is (#943, #947). | Skipped if `PP < 2` OR `ParError == true` (skips extraction unconditionally on repair failure), or when all four `enable_*` archive toggles are off (the stage is disabled). | Sets `UnpackError`; appends extracted archive parts to `pendingDeletions`. |
| **`extracted_repair`** | Runs `repair`'s per-set verify/repair, with `repair`'s configuration, on the sets in `deferredPar2Sets`, against the files unpack extracted. | Does nothing when `deferredPar2Sets` is empty; skipped if `ParError` or `UnpackError` is set. | Sets `ParError` when a deferred set cannot be verified or repaired, or is gone; otherwise sets `deferredPar2Verified`. |
| **`sample_cleanup`** | Deletes sample video and proof files matching `(?i)(^\|[\W_])(sample\|proof)`, skipping entries recorded in `Job.pendingDeletions` (#768). Includes a false-positive guard where all non-pending files match the pattern. After removing at least one file, removes empty subdirectories under `DownloadDir` (#1099). | Skipped if disabled in config, if every non-pending file in the directory matches the sample pattern, or if the job has failed (`Job.Failed`; `runStage` skips every `payloadDeleter` on a failed job, #907). | Unlinks sample files and empty subdirectories from `DownloadDir`. |
| **`recover_par2_names`** | Restores original filenames by scanning `.par2` files on disk for 16KB MD5 hashes via `deobfuscate.Par2RenameExcluding`, skipping entries in `Job.pendingDeletions` (#768). | Runs unconditionally after unpack. | Renames files in `DownloadDir`. |
| **`par2_cleanup`** | Records `.par2` files and orphaned `.1`, `.2`, etc. backup files created during `par2 repair` in `Job.pendingDeletions` for deletion at `finalize` (#768), keeping them in `DownloadDir` until the final move so a crash before `finalize` can rerun cleanly. | Skipped if `PP < 1`, if `ParError` or `UnpackError` set (preserves par2 files for manual repair), or if `deferredPar2Sets` is non-empty and `deferredPar2Verified` is false (a deferred set protects extracted files par2 has not checked). | Appends `.par2` and `.1`/`.2` backup paths to `pendingDeletions`. |
| **`deobfuscate`** | Detects obfuscated file names and restores clean titles from job metadata (`deobfuscate.Excluding`), and performs subtitle alignment (`deobfuscate.SubtitlesExcluding`), skipping entries in `Job.pendingDeletions` (#768). | Skipped if disabled in config, or if `ParError` or `UnpackError` is set. | Renames files and subtitles in `DownloadDir`. |
| **`unwanted_cleanup`** | Deletes every file under `DownloadDir` (excluding `Job.pendingDeletions`, #768) whose extension the unwanted-extension rules (`downloads.unwanted_extensions`, `_mode`, `action_on_unwanted_extensions`) exclude, judged by final name, so it catches what the NZB-filename check at ingest and the in-download archive peek cannot see: archive members, obfuscated subjects, files par2 repair rebuilt or renamed, and files renamed by `recover_par2_names` or `deobfuscate`. Reads the live settings on every run. Removes empty subdirectories after deleting at least one file. Runs at every PP level, unlike SABnzbd, which removes only after its unpack. | Skipped if the action is `off`, the job is approved (`Unwanted == StateApproved`: the user resumed it or retried it anyway), or the job has failed (`Job.Failed`: `ParError`, `UnpackError` or `FailMsg`; `runStage` skips every `payloadDeleter` on a failed job, so its files stay for a retry). Settings that cannot be read, a directory that cannot be read, or a file that cannot be removed fail the job (`FailMsg`) rather than deliver unchecked files. | Deletes matching files from disk. |
| **`extension_cleanup`** | Deletes unwanted file extensions (`.sfv`, `.nfo`, etc.) based on user config. Explicitly protects `.nzb` files (`SkipNZB = true`), files in `ConsumedFiles`, and entries in `Job.pendingDeletions` (#768). Removes newly empty subdirectories. | Skipped if cleanup list empty, or if the job has failed (`Job.Failed`; `runStage` skips every `payloadDeleter` on a failed job, #907). | Unlinks matching extensions from `DownloadDir`. |
| **`finalize`** | Moves processed files from `DownloadDir` to `FinalDir` (`CompleteDir/job_name`), skipping `Job.pendingDeletions` in `moveFileByFile` and unlinking `Job.pendingDeletions` via `FinalizeStage.deletePending` (#768), which also removes parent directories emptied by each unlink up to `DownloadDir` (#1099). When the job has failed (`Job.Failed`: `ParError`, `UnpackError` or `FailMsg`), skips moving to `FinalDir` and instead prepends `_FAILED_` to `DownloadDir` in place (when `folder_rename: true`), leaving files in incomplete download area for retry; `RetryHistoryJob` moves it back first (see Failure & Degradation Rules). If moving to `FinalDir` fails, sets `job.FailMsg = "finalize: ..."` (recording moved and unmoved files on partial move), deletes nothing from `pendingDeletions`, and leaves `DownloadDir` at the incomplete directory; `_UNPACK_` prefix-strip failure remains a non-fatal warning. | Always runs unless pre-check aborted job or skipped stages through `finalize` on an already-delivered per-job `FinalDir` (#767). | Populates `FinalDir` (updating `DownloadDir`) and unlinks `pendingDeletions`, renames `DownloadDir` with `_FAILED_` prefix on prior failure, or sets `FailMsg` on move error. |
| **`script`** | Executes user-defined post-processing script with full environment (`SAB_*` vars, including Go-specific `SAB_FINAL_PROCESSING_DIR`) and 8 positional args ($1–$8). Supports `RedactSecrets` (`SAB_API_KEY`/`SAB_PASSWORD` masked as `**REDACTED**`) and `ScriptCanFail` (when true, a non-zero exit fails the job; default false logs it without failing the job). | Skipped if no script configured for job/category. | Captures script exit code and stdout/stderr log (capped at 512 KiB). `Job.recordScriptOutput` records the log and its one-line summary (`formatScriptLine`, SABnzbd's format; see `docs/sabnzbd_spec.md` § "8.4 Post-Processing Script Interface"), which history files as `script_log` and `script_line` (#908). |

> **`quickcheck` is a permanent stage (decided 2026-09-03).**
> The job-lifecycle rework's plan 2 listed it for deletion, on the premise that
> it duplicated the download path's par2 verification. (The plan document that
> said so was deleted with the rest of `docs/superpowers/plans/` in `6c1ca60a`;
> the decision is recorded here because this is now its only home.) That
> premise was retired when #494/#495 gave both
> consumers one shared computation (`par2.Assess`) and #491 closed without a
> unified `Verdict`: the two now read one assessment and answer different
> questions — *fetch the deferred volumes?* versus *relocate, and may repair
> skip the binary?*
>
> The two responsibilities in the row above are the ones that make it
> permanent, and neither is a verification decision:
> `par2.ApplyRenames` has exactly one caller in the tree
> (`stage_quickcheck.go:96`); and `QuickCheckClean` is the only
> verdict that lets `repair` skip spawning par2 on a set it has checked
> (`stage_repair.go:100`). The
> download path cannot host either — it *"decides; it never renames"*
> (`docs/ARCHITECTURE.md`) and performs no I/O by design.
>
> The lifecycle rework's obligation to this stage was a repoint of its
> `job.Queue` reads rather than a deletion, and that is discharged: the `Queue`
> type is gone with `internal/queue` (`b6651d43`), and `git grep -n 'job\.Queue'
> -- '*.go'` now matches only two historical comments in
> `internal/postproc`'s tests.

### Verification state is derived, never persisted (#533)

**There is no per-job admin directory.** A job's download directory holds no
state of ours that outlives a run, and `repair` recomputes which par2 sets
verify on every run rather than reading a record of the last one. A retried or
crash-restarted job therefore re-verifies.

The qualifier is load-bearing. The repair and extraction paths do write into
that directory transiently: `par2engine`'s `Decoder.Repair` writes each rebuilt
file into a `<target>.par2engine-<16 uppercase base32>.tmp` sibling,
`fsutil.RootedCreateTemp` and `fsutil.RootedCreateTempPerm` put a
`.gonzbd-tmp-<16 lowercase hex>` (`fsutil.IsTempFile` matches both) file beside
each entry they are about to rename into place (`writeEntrySafely` and
`FileJoin`), and the in-process `unpack` engines open their root at a
`.gonzbd-tmp-unpack-*` staging directory inside it. `par2engine` removes its
own `.tmp` siblings on normal and cancelled runs, `gonzbd` removes its
extraction temp files and staging directories on the deferred path, and any
orphan left behind by a crash or a kill mid-repair or mid-extraction is swept at
the start of the next post-processing run (`sweepTempFiles` in `processJob`).
What does not exist any more is a file we later READ BACK and act on — which is
the property that mattered, since it is the read that turns a forged write into
a decision.

This replaced a `__ADMIN__/__verified__` file, and the reasoning is worth keeping
because the file looked cheap:

- It was **inert on first runs.** Loading found nothing, so nothing was skipped.
  The cleanup stage deleted the directory on success, so the record survived only
  for jobs that had FAILED — its entire effect was letting a retry skip
  re-verification.
- It could be **stale in exactly that case.** `RetryHistoryJob` rebuilds from the
  NZB and may re-download into the same directory, so the record could assert a
  set verified whose files had since changed.
- It could be **forged by the content it was vouching for.** It lived inside the
  directory par2 relocation and archive extraction write into, so a
  poster-controlled par2 filename or archive entry naming it made `repair` return
  early on `AllVerified()` and skip verification for every set in the job, with
  no `ParError` and no "Damaged" state.

Sandboxing could not have fixed the third: `cmdutil`'s bwrap wrapper `--ro-bind`s
`/` and `--bind`s the job download directory read-write, so the admin directory
sat inside the sandbox's one writable root by construction. Nor could a
reserved-name check on our own writers, because the external `unrar` and `7z`
fallbacks are handed that directory and preserve archive paths themselves —
their entry names never pass through `unpack.SanitizeArchivePath`.

Standing Design Rule 2 states the general form: a derived value that is also
persisted acquires a second source of truth, and the stored copy is the one that
drifts. **Anything tempted back into the job directory as a sidecar inherits all
three problems**, so the answer is SQLite or the per-instance
`constants.AdminDirName`, not a new file next to the content.

Relocation itself is confined by `os.Root` rather than by a lexical path check —
see `par2.relocateFile`. That is a separate guarantee, and it survives
independently of the above: it bounds where a poster-controlled par2 name can
write at all, rather than protecting any particular file.

### No links in a job

gonzbd downloads media, and an archive has no legitimate need to put a link
into a job. Extraction therefore creates no symlink, junction or hard link, and
no RAR file reference: each such member is skipped with a log line and an
`OnLine` "Skipping link: <name>", and the rest of the set is extracted. There
is no option to turn this off. A link target is the archive author's choice,
and DirectUnpack extracts into a staging directory inside the job directory
itself, where a hard link could join a downloaded volume to another name so
that a write through one changes the other.

Where each extractor enforces it:

- **Pure-Go RAR** (`go_unrar` and DirectUnpack): `extractEntryRarengine` skips
  every member whose `LinkType` is not `LinkNone`, before reading it. Both
  extractors reach it through `ExtractMember`, its only production caller:
  `git grep -n 'extractEntryRarengine(' -- '*.go' ':!*_test.go'` returns 2
  lines, the definition and the call, both in `internal/unpack/go_unrar.go`. A RAR5 file reference
  (`rar -oi`) is skipped too: it names its source by path, and resolving that
  path in the job directory could copy a file that is not a member of the set,
  any number of times.
- **Pure-Go 7z and tar**: `extractSevenZipEntry` and `GoTar` extract only
  regular files and directories.
- **Every extractor, external `unrar` and `7z` included**: each extracts into
  a private staging directory (`unpack.ExtractStaged`; see "Unpack Failure"
  below), and `publishStagedExtraction` publishes only regular files. It publishes no
  name of a file that also has a name outside the staging directory, and only
  the first name (in lexical walk order) of a file whose several names are all
  inside it, so the name that survives a hard-linked pair is not necessarily
  the archive's original member.
  `unrar` 7.00 and later (the detected version, `UnrarInfo.Version`) is also
  passed `-ol-` and creates no symlinks at all. An older or undetected `unrar`
  is not, since it rejects the switch: it creates symlinks in the staging
  directory, which are not published, and itself refuses, failing the set, a
  symlink whose target leaves its destination. `unrar` 7.12's switch list has
  none that stops it creating hard links; it writes a file reference as an
  independent copy. `7z` 25.01 restores a symlink member as a symlink, which is
  not published either.

Moving a job creates no link either. When `finalize` falls back to moving file
by file and a rename fails with `EXDEV`, `fsutil.MoveFile` copies only a
regular file: a symlink, or anything else that is not a regular file, fails
that entry with `fsutil.ErrNotRegularFile`, stays in `DownloadDir`, and turns
the move into a partial move (see the `finalize` row above). A rename that
succeeds — the whole-directory rename, or a per-file rename on one device —
moves a name and creates nothing, so a link put into the download directory
from outside gonzbd travels with it. gonzbd puts none there itself: the
extractors above publish none, and every download write refuses a link in a
file's place (`docs/durability-contract.md` § "3. A restart trusts only what it read back").

## Post-Processing (PP) Level Enforcement

SABnzbd post-processing levels are cumulative integer levels on `postproc.Job.PP`
(`internal/postproc/stages.go:157`) — post-processing's own job struct, not
`internal/job.Job`. `PP` is held on `dispatch.Header.PP`
(`internal/dispatch/registry.go:116`), persisted in the queue row's `pp`
column (`internal/dispatch/store/store.go`, alongside the resolved
`job.Policy` booleans; see `docs/dispatch-contract.md`) and forwarded to
`postproc.Job.PP` (`internal/app/app.go:2493`):

- **PP = 0 (Download Only)**: Skips `quickcheck`, `repair`, `par2_cleanup`, and `unpack` (preserving `.par2` files since nothing verified or repaired). Runs the remaining cleanup stages (`sample_cleanup`, `unwanted_cleanup`, `extension_cleanup`), finalize, and script.
- **PP = 1 (Repair Only)**: Runs `quickcheck`, `repair`, and `par2_cleanup`. Skips `unpack`.
- **PP = 2 (Repair + Unpack)**: Runs `quickcheck`, `repair`, `unpack` (leaving the extracted archives in place), and `par2_cleanup`.
- **PP = 3 (Repair + Unpack + Delete)**: Runs the same stage set as `PP = 2` (`shouldSkipForPP` does not gate on `PPDelete`), and `UnpackStage.cleanupArchives` (`internal/postproc/stage_unpack.go`) additionally queues the extracted archives for deletion at `finalize` when `enable_rar_cleanup` is enabled (#1015). Level 3 does not gate `par2_cleanup`, which runs from `PP = 1` (`enable_par_cleanup`).

`shouldSkipForPP(stageName, pp)` enforces these bounds centrally. Stages like
`deobfuscate`, `sample_cleanup`, `unwanted_cleanup`, `finalize`, and `script` always run regardless of PP level.

## Native Engine Dispatch & External Fallback

`gonzbd` executes verification, repair, and archive decompression using native Go libraries by default:
- **`go_par2`**: Native Reed-Solomon verification and repair engine (`UseGoPar2`).
- **`go_rar`**: Pure-Go RAR extraction engine for RAR5 and the stored members of RAR 1.5-4.x (`UseGoRAR`; a compressed or encrypted RAR 1.5-4.x member is refused as `ErrUnsupportedFormat` and falls back to external `unrar`, as other unsupported formats do).
- **`go_7z`**: Pure-Go 7-Zip extraction engine (`UseGo7z`).
- **`go_tar` / `filejoin`**: Native TAR extraction and split file joining.

External command-line binaries (`par2`, `unrar`, `7z`, `7zz`) are invoked as automatic fallbacks only when native execution reports inconclusive errors or fails (`GoPar2Fallback`, `GoRarFallback`, `Go7zFallback`) or when native engines are explicitly disabled in configuration. A cancelled or expired context never starts a fallback: `dispatchRepairTool` and `extractWithDriver` each test `ctx.Err()` before starting a fallback (`internal/postproc/testdata/cancel_fallback.spec` pins both). Nor does a RAR set that does not start at its first volume (`unpack.IsNotFirstVolume`, rarengine's `ErrNotFirstVolume`): `unrar` is missing the same volumes, extracts at most the members that start later, and reports the failure under its own exit-code label in place of go_unrar's missing-volume one (`internal/postproc/testdata/not_first_volume_fallback.spec`, and its `integration`-tagged twin against a real `unrar`).

Whether a par2 set's content is correct is par2engine's verdict alone, and gonzbd does not hash the files again. `ShardCounts.RepairNeeded()` is true while any protected file is missing, the wrong size or fails its full-file MD5, including a damaged file whose every block was located somewhere (an intact copy under another name, its own blocks shifted by inserted bytes, or a block whose content recurs elsewhere in the file); `Repair` rebuilds such a file from those blocks, with no recovery data when none is missing, and installs it only once its MD5 matches. On top of that verdict `go_par2` requires a regular file at every name the par2 index protects (`protectedFilesIntact` in `internal/par2/go_par2.go`): the engine opens names through `os.Root`, which follows a symlink whose target resolves inside the directory, and a job holds no links. A set that fails the check makes the native run unsuccessful, which sends it to the external `par2` fallback above.

Both par2 engines are handed one candidate list, which `RepairStage.repairSets` computes once per stage run: the non-par2 files at the top of `DownloadDir`, less `Job.pendingDeletions`. External `par2` receives it as extra file arguments; `go_par2` registers exactly those files with par2engine (`GoRepair`'s `candidates`) and does not list the directory for them, so an archive volume unpack recorded for deletion is scanned by neither engine at `extracted_repair` (#906, `TestExtractedRepairStage_NativeEngineSkipsPendingDeletions`).

## Core Pipeline Invariants

1. **Non-aborting stage loop**: A stage returning a non-nil error records the error
   into `StageLogEntry.Err` but MUST NOT abort the pipeline loop. Subsequent
   stages (the cleanup stages, `finalize`, `script`) MUST still execute so
   directory hygiene is maintained and user scripts receive the failure status
   code.
2. **Pre-check abort**: If `job.FailMsg` is pre-populated (e.g. download health
   check failed) or `job.DownloadDir` is empty/missing, all processing stages are
   skipped, a synthetic `pre-check` entry is appended to `StageLog`, and the job
   completes directly to history as `Failed` — with one crash-recovery exception
   (#767): when `job.DownloadDir` is missing (`fs.ErrNotExist`) and
   `job.FinalDir` — the job's own directory — exists and is non-empty (`PostProcessor.recoverUnpackFinalDir` first completes any
   interrupted `_UNPACK_<FinalDir>` → `FinalDir` rename after sweeping the
   `.gonzbd-pending-deletions` sidecar via `FinalizeStage.deletePending`; then
   `Job.alreadyDelivered` checks `FinalDir`; #768), `processJob` treats the job as already
   delivered before the crash, sets `job.DownloadDir = job.FinalDir` before
   building the preamble log, skips all stages up to and including `finalize`
   (`stagesAfterFinalize`), runs `script` with its normal failure semantics, and
   files the history entry with `Path = FinalDir` and `Storage = FinalDir` as
   `Completed` when `script` succeeds (or `Failed` if `script` fails and
   `script_can_fail` is true) (`TestPreCheck_AlreadyDeliveredPerJobFinalDir`,
   `TestEnqueuePostProc_DeliveredCrashRecovery`). Because no other job delivers
   into `FinalDir`, its being non-empty is evidence of this job's delivery; a
   category `dir` ending in `*` (the retired flat layout) is refused by config
   validation, so no shared destination exists to weaken that.
   Residual risk until the delivery step is persisted as its own state: a stale
   same-named directory under `complete/` plus a manually removed `DownloadDir`
   is also treated as delivered.
3. **Verification bypass guarantees**: `repair` bypasses `par2` execution when
   `quickCheck == Clean` (verification already confirmed every CRC), or when
   `quickCheck == Unidentified`. The first eliminates multi-minute disk reads
   for healthy downloads.

   The second is not a verdict that the data is intact. It is reached when
   every par2 set that describes any file is **deferred**: judged a Layout B
   set — par2 protecting what an archive extracts to, which does not exist
   until `unpack` runs — so that a repair here has nothing to verify, and the
   `ParError` of a failed one would skip the `unpack` that produces the
   files. Deferral is judged per par2 set (`deferredSets` in
   `stage_quickcheck.go`, recorded in `Job.deferredPar2Sets`), on the entries
   no delivered file was identified as (`par2.Assessment.Undelivered`), and a
   set that fails any condition is repaired before `unpack` as usual:

   - `unpack` will run for the job: the stage is enabled and the job's PP is at
     least `PPUnpack` (`shouldSkipForPP`). At PP=1, or with unpack disabled,
     `repair` is the only check the job gets;
   - the set has at least one entry nothing delivered was identified as, by
     name or by content. Entries it did identify — a sidecar `.nfo` it also
     protects — do not stop the deferral; they are verified with the rest;
   - none of those undelivered entries is itself named as an archive
     (`unpack.Classify`). par2 names are the poster's real names, so such a
     set protects archives (Layout A), and an obfuscated archive damaged
     inside its first 16 KB is what matches nothing there;
   - each of those entries' base name is a member of a RAR or 7z archive in
     the directory whose type `unpack` extracts (`enable_unrar`,
     `enable_7zip`), read from headers (`unpack.MemberBaseNames`; for RAR only
     the first volume). An archive that names none of them — a `Subs.rar`
     beside a damaged obfuscated `Movie.mkv` — shows nothing about them, one
     whose type is disabled will not produce them, and a scan or listing
     error defers no set.

   The CRC verdict (`Clean`, `Damaged`, `Inconclusive`) is read over the sets
   that were not deferred (`par2.Assessment.CRCExcluding`), and `repair`
   skips the deferred ones, so a Layout B set beside an ordinary set leaves
   the ordinary one repaired before `unpack` and itself verified after.

   A deferred set is verified by `extracted_repair`, which runs straight
   after `unpack` and before `sample_cleanup` can delete anything it
   protects. It runs `repair`'s own per-set verify+repair
   (`RepairStage.repairSets`) with `repair`'s configuration, against the
   extracted files and whatever recovery volumes are on disk. The archive's
   own per-member checksum is not enough on its own: `go_rar` verifies CRC32
   and plain BLAKE2sp digests, but cannot check a key-derived MAC digest, an encrypted
   member's BLAKE2sp digest (rarengine hashes only a member that is not
   encrypted and not MAC-keyed), or a header that records no digest (`closeMember` filters
   `ErrChecksumUnsupported`), `go_7z` skips a member that records no CRC,
   and damage in a stored archive's member passes through. A set
   `extracted_repair` cannot verify or repair sets `ParError`, which fails
   the run; so does a deferred set it cannot find. A job that held its
   recovery volumes back is then retried with them (see "Held volumes after
   a failed repair (#651)"). It does not run after a
   failed `repair` or `unpack` (the files are not there, or not whole), and
   `par2_cleanup` keeps the par2 files of a job whose deferred sets were
   not verified.

   Known limits, by construction: archives are found by name
   (`unpack.Scan`), so obfuscated volumes that `rar_volume_recovery` renames
   later are not seen, and a member whose header starts in a later RAR
   volume is not listed; either leaves the set undeferred, so it is repaired
   before `unpack`. Members are matched by base name, while par2 looks for a
   file at the path it records, so a deferred set whose archive extracts a
   protected file into a different directory fails `extracted_repair`, and
   the job with it, unless the recovery volumes on disk can rebuild the file
   where par2 expects it.

   Every other outcome runs `repair`: `Damaged`, `Inconclusive` (quickcheck
   was attempted and could not complete, e.g. the job's manifest was
   unreadable), and `NotRun` (the stage was disabled or found no par2 sets).
   While the job holds a recovery volume (`Job.par2VolumesHeld`), a par2 set
   that reads as nothing (`par2.Identification.Unreadable`) leaves the job
   `Inconclusive` whatever the other sets show, ahead of both bypasses above:
   the files it protects were never checked, the failed repair is what the
   finalizer retries to fetch the volumes, and `FindPar2Files` then reads one
   in place of the index (#1008). Once the job holds none, nothing fetched
   later can make the set readable, so quickcheck records it
   (`Job.unverifiedPar2Sets`) and counts it as no set: the verdict is read
   over the other sets, `repair` skips it by that record, and the files it
   may protect are delivered unverified, as the files of a post with no par2
   are. quickcheck's log and output lines say so; `repair`'s log says so
   when it runs (`Damaged`, `Inconclusive`), since for `Clean` and
   `Unidentified` it returns before reading the record. The record is made
   ahead of quickcheck's manifest checks, so a job with no manifest to verify
   against still has the set skipped. A job whose every set is such a set
   stays `Inconclusive`, and `repair` runs for it and runs nothing.
   The record is quickcheck's alone, so with quickcheck disabled `repair`
   runs such a set and fails on it. One unreadable index thus costs the job
   the verification of that set's files, not the job (Standing Design
   Rule 3).

   A par2 set made over an archive that was never posted is a third kind of
   set `repair` skips. A poster who par2'd a RAR and then uploaded what it
   holds as loose files, with a par2 set of their own, leaves a set whose
   every entry matches no file in the directory and cannot be rebuilt without
   recovery blocks nobody posted. With none on disk a repair of it can only
   fail the job on a file it never had; the judgement does not check that none
   are, so a set with enough blocks held would be skipped rather than rebuilt
   into an archive nobody needs.
   quickcheck records such a set (`absentArchiveSets` in
   `stage_quickcheck.go`, `Job.absentPar2Sets`), leaves it out of the verdict
   as it does a deferred one, and `repair` skips it by that record. "Matches
   no file" is read from `par2.Identification` (`Files` against
   `Unaccounted`), so a file on disk that the manifest does not list, one
   DirectUnpack extracted, counts as a file. A set qualifies only when every
   one of its entries matched no file and is named as an archive
   (`unpack.Classify`; a plain name missing is a file the release lost, and an
   undescribed entry's placeholder names no archive); none of them has the
   first-16 KB hash and length of an entry that did match (a second set over a
   RAR another set already claimed leaves its own entry unmatched while the
   file is on disk); no data file in the directory went unclaimed by any
   entry (`par2.Identification.Unclaimed`: an obfuscated archive damaged
   inside its first 16 KB matches no entry, and is exactly what such a set
   repairs, Layout A; only top-level files are listed, as identification reads
   one directory level, and a job with DirectUnpack output or retry leftovers
   there is not judged); and the entries the other sets matched, of which
   there must be some so that a set still checks what was delivered, cover at
   least 95% of the combined size of the distinct archives the absent sets
   protect (`absentCoverage`), so that a sample's own set does not stand for a
   release whose payload was never in the NZB. A file matched by name at the
   wrong length credits no bytes. The ratio is a heuristic: the post that
   prompted it delivered 462,169,063 loose bytes against a 462,173,128-byte
   archive. The sizes come from par2 packets, so the sums saturate and the
   comparison is made at 128 bits. quickcheck makes the judgement only for a
   job whose content lost no article (`Job.ContentFailedBytes`): the archive
   may be the file that failed to download. A par2 file that lost one is not
   content, and the download path fetches recovery volumes for such a post, so
   a routine lost volume article does not undo it. The record is quickcheck's
   alone, so with quickcheck disabled `repair` runs such a set and fails on
   it. The download path's decision to fetch recovery volumes (`par2Verdict`)
   does not read the record; it still fetches them for such a post.
A DirectUnpack success does not bypass `repair`. It shows only that the RAR sets
   DirectUnpack extracted are intact, and says nothing of a loose file beside
   them — a payload `.mkv`, a sample, a `.zip` — or of an archive set
   `unpack.Scan` cannot see by name. Until #953 a `NotRun` job whose archives
   DirectUnpack had all extracted skipped par2, so with quickcheck disabled a
   damaged loose file was delivered unchecked; with no par2 sets, `repair`
   returns at once, so the bypass saved nothing there either.
   `QuickCheckOutcome` keeps `NotRun` and `Inconclusive` nameable (they were
   one `!QuickCheckRan` state until #294) and the switch in `stage_repair.go`
   exhaustive.

   **Where QuickCheck's CRCs come from.**
   The stage compares the par2 index's per-file checksums against
   `FileProgress.AssembledCRC32`, which `Job.SettleFileCRC` derives from the
   file's article rows (below). The assembler used to compute a
   whole-file value by folding the per-article CRCs it happened to see, which
   was #349 — a resumed run is never sent the articles an earlier run
   completed, so its parts do not tile the file — and that writer is gone with
   the rest of the assembler's authority (see
   [`docs/durability-contract.md`](durability-contract.md)).

   The replacement combines the per-article CRCs of the file's
   `written_articles` rows (`fileCRCFromRows`, `internal/job/verified.go`).
   The rows persist across restarts and a restart installs those it verified,
   so they account for every article of the file whichever process fetched
   it — a *resumed* file supplies a CRC as readily as a fresh one. No read of
   the file is involved (R24). `Job.SettleFileCRC` derives the value when the
   file completes (for a file a restart or a retry finishes,
   the verification install — `Job.AttachArticles` at a restart,
   `Job.InstallFileVerification` on a retry — runs the same derivation), and publishes it **only when every article of the file has
   exactly one row, none failed, the first row starts at offset 0, and each row
   starts where the previous one ends**. A file with a hole, a failed article,
   or rows that do not chain supplies no CRC rather than one describing bytes
   it may not hold (#387). The value is derived from the rows by one function
   and never set from a bare `uint32`, so there is no way to record a CRC
   without the record that earned it.

   **The consumer is `par2.Assess`.** This was once a distinction —
   "`par2.VerifyCRCs`, not `par2.QuickCheck`" — because relocation and CRC
   comparison were separate functions, and the *stage* being named quickcheck
   made them easy to conflate. They are one call now (#494): `Assess`
   identifies each delivered file against the par2 index, verifies it against
   the CRC recorded here, and reports the relocations that follow, all from a
   single pre-rename read of the directory. `stage_quickcheck.go` and
   `app.par2Verdict` both consume that one assessment.

   What our recorded CRC buys is unchanged and is the part worth keeping from
   the old wording: verification reads no payload. Identification pays 16 KB
   per file; the comparison itself pays nothing.

   A file that holds more than one run — a permanently failed article leaves a
   hole, and a hole means a gap between rows — reads as `NoCRC`, which is zero's documented
   "unavailable" meaning rather than a mismatch, so `unverifiable > 0` and the
   stage lands on `Damaged`. The consequences stay conservative in both places
   that consume the verdict: `repair` is not bypassed by clause one, and —
   provided the file was identified against the par2 index, which this
   scenario's earlier hole in the run record does not prevent —
   `app.par2Verdict` returns `outcomeRepair`, so on-demand par2 fetches the
   recovery volumes that cover the hole. That costs bandwidth and a par2 pass on a file with a
   hole; it never ships an unrepaired one. A file `Identify` cannot match
   against anything reads `outcomeUnknown` instead, not `outcomeRepair`: the
   volumes are held rather than fetched, which is the conservative branch for
   that case — still nothing ships unrepaired, but the mechanism differs from
   an identified file's `NoCRC` finding: the volumes are fetched only after
   post-processing fails par2, by a retry of the job (see "Held volumes after
   a failed repair (#651)" below).

   `Inconclusive` is also the **default** the quickcheck stage adopts as soon
   as it knows par2 sets exist, narrowing to `Clean`, `Damaged` or
   `Unidentified` only on paths that actually identified or verified
   something (#314). This inverts which state is
   free: the zero value used to be the permissive one, so while `NotRun` still
   let a DirectUnpack success skip par2 (until #953), any early `return` that
   forgot to assign handed repair consent to skip it — and one did, the guard
   in `recordVerdict` for a job that describes no files. With the
   default inverted, a future early return reports what it did not verify by
   construction rather than by review catching it.
4. **Per-job `DownloadDir` isolation**: Every cleanup stage (`sample_cleanup`,
   `extension_cleanup`, `unwanted_cleanup`) operates directly on the files under
   `DownloadDir`, which is exclusive to the job for its entire lifetime.
   `unwanted_cleanup` judges every file under `DownloadDir` except files
   recorded in `Job.pendingDeletions` (#768): `extracted_repair`,
   `sample_cleanup`, `recover_par2_names`, `deobfuscate`, `unwanted_cleanup`,
   and `extension_cleanup` skip `pendingDeletions` before `finalize`, and
   `finalize` skips moving `pendingDeletions` in `moveFileByFile` and unlinks
   them via `FinalizeStage.deletePending` (`TestDeferredCleanup_RerunAfterCrashBeforeFinalize`,
   `TestDeferredCleanup_CleanupFlagsHonouredAtFinalize`, and
   `TestDeferredCleanup_ExcludedFromIntermediateStages`).
   It is also the backstop for the archive peek (`app.peekArchiveForUnwanted`),
   which blocks a job early, while it downloads, from the member names in RAR
   volume headers (RAR5 and RAR 1.5-4.x) and the names a par2 file declares.
   The peek is an accelerator, lists in pure Go, and never forks `unrar`: a
   RAR volume the engine cannot list is skipped and its content is caught by
   this stage once it unpacks (a failed unpack fails the job, and `runStage`
   then skips this stage, keeping the files for a retry), while the par2 hint
   does not depend on the archive version. It reads no 7z, zip, nested or
   header-encrypted archive, skips a file with a failed article, and skips a job that is approved or
   whose action is `off`, so this stage still runs for every one of those.
   That directory is the download directory joined with the job's name, and
   no two jobs share a name, registered or reserved. The dispatcher owns that rule:
   `Dispatcher.admitNameLocked` is checked under `d.mu` when a job is
   registered (`Add`, and restore at startup), when it is renamed
   (`SetName`) and when a name is reserved (`ReserveName`, which a retry
   takes before it restores its directory), so of two callers that chose one
   name concurrently, only one is admitted. `AddJob` and `Application.RenameJob` (the API's rename)
   choose a name with `uniqueName` and `jobNameTaken`, which also rejects a
   name with something on disk under it (including `_FAILED_<name>` in the
   download directory, `postproc.FailedDir`, so a repost cannot collide with a
   failed attempt on retry or on its own failure), and choose again when the
   dispatcher refuses it (`claimJobName`). The same check also refuses, at
   every one of those doors, an empty name, `.`, `..`, a separator and NUL:
   `filepath.Join` cleans the joined path, so a name like `a/../../etc`
   would put the job outside the download directory. A rename moves no
   files, so `SetName` also refuses (`ErrJobStarted`, answered 409) a job
   whose download has begun, as `Job.DownloadBegun` reports it: some file
   has a resolved filename. The pipeline sets it when it registers the file,
   before the assembler creates it, whether the article was fetched or
   permanently failed, and verification restores it. That is not
   `HasRun`, which the tick sets for any ungated job before it fetches
   anything, nor the start stamp, which a permanent failure does not set
   and `ResetForRetry` clears while the file and its bytes stay under the
   name. A same-name rename is refused too, and a restored job is
   hydrated first (`Dispatcher.SetName` calls `LoadProgress`), so the check
   reads its verified filenames and not only the seeded ones. A retry takes the name
   rebuilt from its history entry rather than a freshly chosen one, because
   that directory is where its bytes are, and is refused if another
   registered job holds it.
5. **Script environment contract**: User scripts receive 8 positional arguments
   ($1–$8) matching Python SABnzbd:
   `script <complete_dir> <nzb_name> <job_name> <report_name> <category> <group> <status> <failure_url>`
   and environment variables: `SAB_COMPLETE_DIR`, `SAB_FILENAME`, `SAB_FINAL_NAME`,
   `SAB_CAT`, `SAB_GROUP`, `SAB_PP_STATUS`, `SAB_PP`, `SAB_SCRIPT`, `SAB_VERSION`,
   `SAB_API_KEY`, `SAB_FINAL_PROCESSING_DIR`, `SAB_FILES`, etc. `SAB_FILES` is a
   JSON array (`[]` when empty) of the job's regular files as sorted
   `/`-separated paths relative to `SAB_FINAL_PROCESSING_DIR`. `FinalizeStage`
   is its single owner: it records the list on the job (`recordOutputFiles`),
   by walking the job's own folder after the move; `ScriptStage` only reads it. The record is
   in memory, so the delivered-recovery branch of `processJob` re-derives it by
   walking `FinalDir`. No recorded list, or an array over `maxFilesEnvBytes`, fails the
   stage before the script runs. Scripts support `RedactSecrets` (masking `SAB_API_KEY`/`SAB_PASSWORD` as `**REDACTED**`) and `ScriptCanFail` (when true, a non-zero exit code fails the job; default false records the exit without failing the job).
6. **Log output cap**: Tool output lines (par2, unrar, script stdout) captured in
   `OutputLines` and `StageLogEntry.Lines` are capped at `MaxLogBytes = 512 KiB`
   per script execution to prevent memory exhaustion from verbose tools.

## On-Demand Par2: Fetch Policy and Verdict

A file's intent to download is a tri-state `FetchPolicy` (`internal/job/progress.go`),
not a bool: `FetchAlways` (every content file, the par2 index, and any
recovery volume the job has decided to fetch), `FetchIfNeeded` (a recovery
volume held back pending the CRC verdict), and `FetchNever` (a recovery volume
the verdict proved unnecessary). Only a recovery volume is ever set to
anything but `FetchAlways`.

Two predicates read the field for different questions, and the distinction is
load-bearing rather than stylistic (`internal/job/progress.go`'s own comments
on `HasDeferredPar2`/`UsesOnDemandPar2`/`DeferredRecoveryIndices` are the
source for this paragraph):

- **`!= FetchAlways`** — "is this file being withheld from download at all" —
  drives dispatch skipping, completion (`IsComplete`), byte accounting, and the
  `UsesOnDemandPar2` badge. It is true for both `FetchIfNeeded` and
  `FetchNever`, because both describe bandwidth already saved.
- **`== FetchIfNeeded`** — "is this file still awaiting the verdict" — is the
  one `HasDeferredPar2` and `DeferredRecoveryIndices` use, and the exclusion of
  `FetchNever` is deliberate: `DeferredRecoveryIndices` feeds
  `Job.ReleaseRecovery` (`internal/job/release.go`). Including a discarded
  volume there would let a release re-fetch exactly the volumes the CRC oracle
  already proved unnecessary, undoing the feature. Likewise `HasDeferredPar2` reporting a
  discarded volume as "held" would re-run full CRC verification on every
  subsequent completion event.

`DiscardDeferredPar2` (`internal/job/content.go`) is the only verdict that
moves `FetchIfNeeded` to `FetchNever` (the restart restore below re-applies a
recorded `FetchNever`): a walk over the file table setting the policy,
with no file-set mutation, deletion, or renumbering involved. A retry does not
carry the previous attempt's policy forward at all.

Across a restart there is one path back, and it is hydration rather than a
verdict: the first hydration after a restart restores every file's policy from
`job_files` via `Job.AttachArticles` (`installVerification`), so the job
resumes with whatever the row holds. That is only safe because every change to
the policy reaches the record: the field has one writer,
`JobProgress.setFileFetchPolicy`, which records each change it makes, and the
recorder's flush takes those changes (`Job.TakeFetchPolicyChanges`) for every
job the dispatcher holds; ingest also derives the policy before the row exists.
A change that reached no flush would be undone by the next restart, with no
error anywhere — which is what made this a real defect before #329 and #858.
The writer applies a restored policy as recorded: a restored `FetchIfNeeded`
stays held, and the Assessing verdict releases it again if it is still needed.

A retry is not that path back. It rebuilds the job from scratch through
`BuildIngestJob` (`internal/app/app.go`'s `rebuildJobFromNZB`), whose own
classification re-derives the policy from the config in force *now* — a
recovery volume becomes `FetchIfNeeded` while `downloads.on_demand_par2` is
enabled and `FetchAlways` once it is disabled. So a retry neither trusts a
downgrade computed against the previous download's damage profile, nor keeps
honouring on-demand par2 after the user has turned it off
(`TestRetryHistoryJob_ConfigurationIsHonoured`, #329).

### The verdict: identify, then verify

`par2.Assess` (`internal/par2/assess.go`) is the one function both consumers
call, and it composes two operations in one fixed order — identify each
on-disk file against the par2 index by content (`Hash16k`, falling back to an
unambiguous basename or a `{CRC32, size}` match), then verify the identified
files against the CRC recorded during download (a name match whose length is
not par2's counts `Unverified` without a CRC compare, #837) — before reporting the renames
that would relocate a file to its par2-recorded path. Identification and
verification are different questions (which entry is this file, versus is that
file intact), and computing both from one pre-rename read of the directory is
what removed the ordering bug this design exists to fix: an earlier version
relocated first and verified second, which invalidated the very names
verification matched against (#492, #494). `stage_quickcheck.go` and
`app.maybeReleaseRecoveryVolumes` (via `app.par2Verdict`) are the two callers
that consume one `Assessment`; renames are computed but not applied by
`Assess` itself — `par2.ApplyRenames` is the separate, second act.

`app.par2Verdict` (`internal/app/app.go`) turns an `Assessment` into one of
three outcomes:

| Outcome | Meaning | Action |
|---|---|---|
| `outcomeClean` | Every par2-tracked file was identified and its assembled CRC matched, and every par2 set on disk contributed an entry. | Recovery volumes discarded (`DiscardDeferredPar2`); job finalizes without them. |
| `outcomeRepair` | At least one par2-tracked file is corrupt, has no CRC to check, could not be verified, or a par2 entry matched no delivered file while others in the same set did. | If the job's `Policy.Repair` is true: the release is sized (see the "release is sized to the damage" paragraph below) and `Job.ReleaseRecovery` frees the held volumes that cover it (`FetchIfNeeded` to `FetchAlways`); job re-enters download if it freed at least one, and goes on to `Repairing` if it freed none. If `Policy.Repair` is false (PP=0): the volumes are held, like `outcomeUnknown`, and the release reason is still recorded. |
| `outcomeUnknown` | Nothing delivered matched any par2 entry, by name or by content; or the job would otherwise be clean, but a par2 set on disk contributed no entry (`par2.Identification.Unreadable`: its parse failed, or it holds neither a File Description nor a file its Main packet lists), so what it protects is unchecked. | Volumes are held, neither fetched nor discarded; job goes on to post-processing without them. If that fails par2, the finalizer retries the job with them released. |

**No verdict is acted on under cancellation.** Shutdown cancels the
assessment's ctx (first the signal context it derives from, then
`Dispatcher.Stop`), and a block-level verify or written-rows read it
cuts short reads as unsizable, which would release every held volume.
`maybeReleaseRecoveryVolumes` therefore acts on no outcome once ctx is
cancelled, and `runAssess` yields the job at Assessing instead of advancing
it, so the next start assesses it again (#1008).

**The verdict and the fetch decision are separate questions (#653).**
`par2Verdict` answers only "is repair possible" from the assessment; it does
not read `Policy`. `maybeReleaseRecoveryVolumes` decides whether to act on it
by releasing volumes, and checks `Policy.Repair` first, before calling
`releaseRecoveryVolumes` on an `outcomeRepair` verdict at download completion.
The other caller of `releaseRecoveryVolumes` is the finalizer's retry of a
failed par2 repair, which is triggered by a `ParError`
(`git grep -n 'releaseRecoveryVolumes(' -- '*.go' ':!*_test.go'` finds 3
lines: the declaration and those two calls). A PP=0 job's `repair`
stage self-gates and does no work regardless (`shouldSkipForPP` skips it
below PP=1), so fetching the volumes for one would spend bandwidth on bytes
nothing will use. This is a fetch-decision gate only — the Assessing→Repairing
edge itself stays legal at every policy, per `job.Policy`'s "every state runs
at every policy" (see `docs/job-lifecycle.md` § "Policy, not a PP level"); a
PP=0 job that reaches `Repairing` anyway just has nothing for the stage to do.

**The release is sized to the damage.** A permanent article failure during
download releases nothing: the volumes are fetched after the content is down,
in one extra Fetching and Assessing round. On `outcomeRepair`,
`recoveryDeficit` (`internal/app/par2_release.go`) counts the par2 slices the
identified files are missing — the gaps in each file's written rows
(`job.DamagedSlices`), at the post's par2 slice size — and subtracts the
`+MM` blocks of recovery volumes that are complete, `FetchAlways` and have no
failed article (`JobProgress.FetchedRecoveryBlocks`). Damage the rows do not
show (a CRC mismatch, or an entry that could not be checked) is sized by a
block-level verify instead (`par2.GoVerify`, whose `VerifyResult.BlocksNeeded`
is unusable data blocks less the usable recovery blocks on disk, so it is
already net of the volumes fetched and nothing is subtracted from it); when
both are available the larger need wins. `Job.ReleaseRecovery`
first frees every held volume that is already complete with no failed
article — a retried job re-holds the volumes its first run fetched, and a
cover that picked one would fetch nothing new — and then frees the held
volumes that cover the need at the fewest bytes (a 0/1
knapsack, `internal/job/cover.go`), choosing among volumes whose names carry a
block count of at most 65535 (the PAR2 per-volume limit; a larger count is
treated as no count); it frees every such held volume when those cannot reach the
need, when the need exceeds `job.MaxPar2Slices`, or when the cover table would
exceed `maxCoverCells`. Two copies of one par2 set under different names
(same SetID and slice size) are merged by FileID (`collectManifestsWithOptions`
in `internal/par2/fsops.go`), so a copy does not leave the other's entries
unaccounted, and a damaged copy that lost some File Description packets does
not hide the files only the other copy describes. A file the set's Main packet
lists in its recovery set that no copy describes is unaccounted, so the
verdict is not `outcomeClean`: `outcomeRepair` with every held volume released
when another file was identified, `outcomeUnknown` when none was. A copy that
contributes no entry at all cannot be told from a separate set that protects
unchecked files, so it is reported in `par2.Identification.Unreadable` and the
otherwise clean verdict is `outcomeUnknown`: the volumes are held, not
discarded.

- **One volume as the index**: no readable par2 set on disk (none at all, or
  only sets whose files describe nothing: `par2.Set.Readable`) and no
  recovery volume released yet. The release is `job.NeedBlocks(1)`, so the
  single byte-cheapest held volume whose name declares a block count is freed
  (every held volume if none declares one). Each volume repeats the Main,
  File Description and IFSC packets. `FindPar2Files` resolves each set's
  `ParseFile` to the first of its main file and its volumes that holds a File
  Description, else the first whose Main packet alone lists a file. A
  volume's repeated packets are kept once. So a volume is read in place of a
  main file that describes nothing, or that was cut short after its Main packet,
  by the verdict, the repair stage and the block-level verify alike, and the
  next Assessing sizes the rest. If that volume still yields no readable set,
  every held volume is released.
- **Sized by a block-level verify**: a CRC mismatch, or an unverified entry
  (a truncated, undelivered or length-mismatched file, or a file the set's
  Main packet lists and a File Description describes but no delivered file
  matched). `recoveryDeficit` runs the verify lazily, on the Assessing worker
  and only for these, over the one par2 set on disk and the candidate list
  `par2.CandidateFiles` that `repair` also hands its engine. The need is
  `max(verify, gaps)` when the written rows load, and the verify alone when
  they do not or an identified entry has no delivered file. A mismatch the
  recovery on disk covers is `job.NeedBlocks(0)`, which releases nothing.
- **Unsized, every held volume released**: more than one par2 set on disk, or
  no single set or slice size; a par2 set on disk that contributed no entry
  (`par2.Identification.Unreadable`), whose volumes the cover would count by
  name toward a need they cannot serve; a file the set's Main packet lists that no copy
  describes (`FileDesc.Undescribed`); a failed verify; a verify whose
  `DataBlocks` is not the sum of `ceil(size / slice size)` over the
  assessment's identified files and unaccounted entries (an engine that
  missed File Description packets would undercount); for damage the rows show,
  unreadable written rows or no durability store, or an entry with no
  delivered file; more than `job.MaxPar2Slices` (32768) slices; a file size
  above `MaxInt64`. The reason string says which.
- **Nothing released**: a job beyond repair (`RepairStateFrom` reports
  `Hopeless`), which fails at Assessing; and a zero deficit, which goes on as
  `runAssess`'s `RepairState` decides — `Repairing` when content failed (the
  volumes already fetched cover it), `Extracting` when none did. If repair then
  falls short, par2 fails with volumes held and
  `heldVolumesMightRepair` retries the job, sized to the shortfall par2
  reported, so an undercount costs a retry rather than a failed job.
- **Loop bound**: a second Assessing after a partial release re-runs the
  verdict, and releases more only while a deficit remains. Each Assessing
  releases at least one volume or proceeds, so the number of Assessing rounds
  is bounded by the number of held volumes.

`outcomeUnknown` covers two indistinguishable cases: a Layout B post (par2
protects the files an archive will extract to, which do not exist yet, so
nothing here can say whether the volumes will be needed) and an obfuscated
single-file post damaged inside its first 16 KB (defeating every
identification method at once). Both read the same because identification
found literally nothing to work with; holding rather than discarding avoids
asserting a verdict ("skipped") that was never earned, leaving it as "held"
instead.

Post-processing reads the same signature and narrows the ambiguity with facts
the download path does not look at, per par2 set: whether unpack will run,
whether the set's unmatched entries are named as archives, and whether each
of them is a member of a delivered RAR or 7z archive that unpack extracts. An
entry the set lists but does not describe has no name, so it is left out of
these checks, and a set with no other unmatched entry is not deferred. A
set where all hold is deferred: `repair` skips it, `unpack` extracts, and
`extracted_repair` runs par2 against the extracted files with whatever
volumes are on disk; any
other set is repaired before `unpack` as before (see Core Pipeline Invariant
3). Neither path fetches the held volumes within the run. A healthy
extraction verifies without them; a damaged one fails the run, and the job
is retried to fetch them, as the next section describes. A job whose
Assessing verdict released some of them has those on disk.

### Held volumes after a failed repair (#651)

A run that fails par2 (`ParError`) while its job still holds recovery
volumes (`Job.HasDeferredPar2`) is retried with them released.
`jobFinalizer.finalize` decides this before `persistAndCommit`
(`heldVolumesMightRepair`), files the Failed entry as usual, and once
`persistAndCommit` has returned calls `retryWithHeldVolumes`. That runs
`RetryHistoryJob`'s own body (`retryHistoryJob`) with one addition: after
`ResetForRetry`, and before job_files is seeded and the job registered, it
releases the volumes the retry's sizing asks for through
`releaseRecoveryVolumes`, the release the Assessing verdict's `outcomeRepair`
makes. The retry then
resumes the job from its retained progress, fetches only the volumes, and
reaches post-processing through Assessing, where `repair` or
`extracted_repair` has them on disk. Post-processing is not handed a job
back: the failed instance is finished and filed, and the retry is a new
instance, so the Production boundary and the one post-processing run per
instance (`postProcAdmissions`) both hold.

- **Notification**: the failure notification is sent only when the retry
  could not start. The retry deletes the Failed entry, as a user's retry
  does.
- **A retry that cannot start** — no NZB backup, a directory conflict, a job
  ID another actor holds — leaves the failure as filed: the Failed entry
  stays, the notification is sent, and a warning names the error and says
  the job can be retried to fetch its recovery volumes. The entry of every
  job the finalizer retries carries a stage-log warning saying so
  (`heldVolumesRetryNote`, added through `withFailureNotes` like the
  admission's notes). A retry that starts deletes the entry and the note
  with it, so the note is seen only beside a retry that could not start.
- **Shutdown**: a finalize already running when `Application.Shutdown`
  starts cannot start its retry. By then the assembler is stopped and
  `app.ctx` cancelled, so `retryHistoryJob` fails. (A run that finishes
  after the cancel never reaches the finalizer: the post-processor's worker
  context derives from `app.ctx`, and it leaves that run for recovery.) This
  is accepted rather than worked around. The user sees a Failed entry
  carrying the note. Its failure notification is sent under the same
  cancelled `app.ctx`, so a sink that honours the context may not deliver
  it. Retrying the entry heals the job: the retry is rebuilt
  through `BuildIngestJob`, which holds the volumes back again while
  `downloads.on_demand_par2` is on (`internal/app/ingest.go:146`), so its
  par2 failure is retried automatically with them released.
- **Shortfall**: `postproc.Job.RepairShortfall` is the recovery blocks the
  failed repair lacked, net of those on disk (par2engine's
  `ShardCounts.BlocksNeeded`). `handleRepairResult` returns a typed
  `*ShortfallError` for a set that needs more blocks, and
  `Job.recordStageFailure` is its one writer: it records the blocks when the
  stage that newly set `ParError` returned one, and clears them for any other
  cause. `repairSets` strips the type from a job with more than one par2 set
  in the directory, since one set's shortfall says nothing of the others.
  Unknown is `ok == false`, never a shortfall of 0, and the finalizer sizes
  an unknown shortfall `job.Unsized()`.
- **Retry bound**: at most two automatic retries of a job. `nextRetrySizing`
  sizes the first retry to the shortfall (`job.NeedBlocks`) when it is known
  and leaves it `job.Unsized()` otherwise; a sized retry still holds the
  volumes its cover left out, so if it too fails par2 the finalizer retries
  once more, `job.Unsized()` whatever the second failure reports; an unsized
  retry is final. The sizing of the last retry is kept per job ID in memory
  (`jobFinalizer.retries`, a `retryLedger`: `record` before the retry
  registers, `take` at the finalize of the retried instance, `forget` when the
  retry could not start); nothing is persisted, and a shutdown that aborts the
  retry is accepted as above. An unsized retry releases every volume its
  rebuilt job holds before job_files, which hydration restores the policy
  from, is seeded; and only ingest sets a volume to `FetchIfNeeded`. The
  policy field has one writer
  (`git grep -nE '\.Fetch\s*=[^=]' -- '*.go' ':!*_test.go'` returns 1
  line), `JobProgress.setFileFetchPolicy`. Construction writes
  nothing: every file starts at the zero value, `FetchAlways`. The writer's
  callers (`git grep -nE '[sS]etFileFetchPolicy\(' -- '*.go' ':!*_test.go'`
  returns 7 lines: the two declarations, `Job.SetFileFetchPolicy`'s call,
  and four calls) are ingest, passing `FetchIfNeeded` through
  `Job.SetFileFetchPolicy`; the release, passing `FetchAlways`; the discard,
  passing `FetchNever`; and hydration, passing the recorded policy, which is
  `FetchAlways` for a volume a retry released
  (`TestFinalize_RetriedJobIsNotRetriedAgain`,
  `TestFinalize_SizedRetryThatFallsShortRetriesOnceUnsized`). A retry the user
  starts is rebuilt by ingest and holds the volumes again, so it gets
  retries of its own.
- **Scope**: the trigger is any `ParError` with held volumes, not only
  `extracted_repair`'s. It also rescues an obfuscated single-file post
  damaged inside its first 16 KB, which `repair` failed for want of volumes;
  and a `ParError` the volumes cannot fix, such as a containment violation,
  costs one retry.
- **Ordering**: the retry starts after `persistAndCommit` has returned, so
  that function's transition lock, and anything else it holds on the job ID
  for its duration, has been released.

### `par2_release_reason`

Persisted in the `dispatch_jobs` table and exposed via `Job.Par2ReleaseReason()` / `SetPar2ReleaseReason`. It is not a
repair result and nothing branches on its text. **Only its emptiness is
load-bearing**: `JobProgress.HasPar2Verdict()` is defined as
`par2ReleaseReason != ""`, and that single predicate is what tells a job
resuming post-processing after a restart whether a verdict was ever already
reached — distinguishing "volumes held because nothing could be identified"
from "volumes still awaiting a verdict" so `buildDownloadFileList`
(`internal/postproc/filelist.go`) does not report an unverified job as
"verified clean". `ResetForRetry` is the only clearer, so a retry re-derives
the verdict rather than inheriting stale text from the previous attempt. The
`outcomeClean` path never calls `SetPar2ReleaseReason` — a clean verdict is
recorded entirely through the fetch-policy discard, not through this field.

## Failure & Degradation Rules

- **PAR2 Repair Failure (`ParError = true`)**: `unpack` is skipped unconditionally when `ParError = true`. `finalize` skips moving files to `FinalDir` and instead prepends `_FAILED_` to `DownloadDir` (when `folder_rename: true`), leaving files in the incomplete download directory so retries can find them.
  The history entry records the `_FAILED_` path. A retry writes to, and
  post-processing reads, `DownloadDir/<name>`, so `RetryHistoryJob` renames
  the `_FAILED_` directory back to it before queuing the job
  (`restoreFailedDir`, `internal/app/retry_failed_dir.go`), and back again if
  the retry aborts before the job is queued. Before that move it reserves the
  name in the dispatcher (`Dispatcher.ReserveName`), so a job that holds the
  name refuses the retry before anything moves, and no job can register or be
  renamed to the name until the retry returns; its own `Add` is admitted. The
  reservation is in memory and released by a defer, after the undo
  (`TestRetryHistoryJob_NoJobCanTakeItsNameAfterTheRestore`,
  `TestRetryHistoryJob_AbortedRetryReturnsItsDirectoryAndItsName`). It also
  refuses the retry, moving nothing, when `DownloadDir/<name>` already
  exists, or when the `_FAILED_` directory is gone but `DownloadDir/<name>`
  exists — each is a directory that may not be this job's.
  `TestRetryHistoryJob_ResumesInTheFailedDirectory` runs the real
  `finalize` stage through a failure and a retry, in process and after a
  restart.
- **Unpack Failure (`UnpackError = true`)**: Extraction errors (bad password,
  corrupt archive) set `UnpackError = true`. Original archive files and `.par2` recovery files are
  preserved in `DownloadDir` for manual recovery.
  An archive extraction changes `DownloadDir` only when it succeeds, except
  that a publish failing part way under `overwrite_files` leaves each name it
  replaced holding the new member (below): every
  archive extractor (`go_unrar`, `go_7z`, `go_tar`, `unrar`, `7z`, and
  DirectUnpack) writes into a `.gonzbd-tmp-unpack-*` staging directory inside
  it through `unpack.ExtractStaged`, which publishes the stage's files on
  success and removes the stage on every return. An attempt that fails or is
  cancelled before it publishes therefore leaves no member, no directory, and
  no replaced file behind, and a later attempt meets nothing of it
  (`TestInProcessExtraction_CancelledLeavesNothing`,
  `TestGoTar_FailedExtractionChangesNothing`). A publish that fails part way
  is undone: the files it renamed into names that were free and the
  directories it created are removed, and a removal that fails is returned in the error and leaves that
  entry in place. The undo removes only names that
  were free before the publish; under `overwrite_files` a name the publish
  replaced keeps the replacement, as without the undo, so the earlier content
  is lost at the rename and the name holds this failed set's member (it can be
  a file an earlier set of the same job published).
  `FileJoin` is not staged: it writes one
  temporary file and renames it into place only when the join completes.
- **Not enough disk space (`FailDiskFull`)**: Before it writes, each
  extraction by the `unpack` stage compares the unpacked size the archive's
  headers declare with the free space on `DownloadDir`'s filesystem, and
  refuses the archive (`unpack.ErrInsufficientSpace`) when it would leave less
  than `downloads.min_free_space` free (`unpack.checkFreeSpace`, called by
  every extractor and by `FileJoin`). An archive whose headers do not declare
  their size (RAR headers encrypted without the password) is not checked. An
  extraction that fills the disk anyway fails as `FailDiskFull` whichever
  engine ran it. There is no compression-ratio or total-size limit besides
  this (#901). DirectUnpack, which calls `unpack.ExtractStaged` directly,
  applies the same comparison to a set through
  `unpack.CheckRarVolumesFreeSpace` once volume 1 is on disk. It counts the
  volumes on disk then, from volume 1 up to the first one missing: a member
  whose header starts in one of them counts at the full size the header
  declares, and a member starting in a later volume is not counted. A set
  refused for space, or one that fills the disk, is a `FailedSet` of `Kind`
  `FailDiskFull` (`unpack.IsDiskFull`), and the unpack stage extracts it
  again under its own check.
  (`TestExtractors_RefuseWhatDoesNotFit`,
  `TestExtractInStage_DiskFullIsFailDiskFull`,
  `TestMinFreeSpace_ReachesUnpackStage`,
  `TestCheckRarVolumesFreeSpace`,
  `TestDirectUnpack_RefusesASetThatDoesNotFit`,
  `TestDirectUnpackOptsFromConfig`.)
- **Insufficient Recovery Blocks**: When `par2` reports it needs more blocks
  than are on disk, `repair` sets `ParError = true` and leaves the block count
  in its own log line rather than on `Job` — `unpack` reads `ParError` to skip
  extraction (`internal/postproc/stage_unpack.go:130`). Downstream stages
  continue running so the job still reaches a deterministic finished state.
  A job that held recovery volumes back is then retried, sized to this
  shortfall when the job has one par2 set (see "Held volumes after a failed
  repair (#651)").
- **Finalize Move Failure (`FailMsg = "finalize: ..."`)**: When `finalize`
  cannot move the job's files into `FinalDir` (`FinalDir` unset, destination
  parent creation or rename error, or a file-by-file fallback error),
  `FinalizeStage.Run` sets `job.FailMsg = "finalize: <err>"` and keeps
  `job.DownloadDir` at the incomplete directory (`TestFinalizeStage_MoveFailureSetsFailMsg`).
  In the partial-move branch (`moveFileByFile`), the error records both which
  files moved to the destination and which remained unmoved in `DownloadDir`.
  Downstream `script` receives non-zero status (`SAB_PP_STATUS=1`) with
  `SAB_FINAL_PROCESSING_DIR` pointing at `DownloadDir`, and `buildHistoryEntry`
  files the job as `Failed` with `Path = DownloadDir` and `Storage = DownloadDir`
  (`TestBuildHistoryEntry_FinalizeFailureUsesDownloadDir`). Stripping the
  `_UNPACK_` prefix after all files have moved into the destination directory
  remains a non-fatal warning, because the files are already delivered and
  accessible there.

## Status

### Landed
- Single worker goroutine with `ppQueue` FIFO scheduling and safe cancellation (`CancelJob`).
- At most one post-processing run of a job instance, including after that run has ended (`postProcAdmissions`); a failure reason reported before the run is handed over fails it, and a later one is recorded as a stage-log warning.
- A failure reason reported by job ID for a job at `Assessing` is handed over by the job's Assessing worker, so post-processing does not run beside `runAssess` (`postProcAdmissions.admitUnlessAssessing`).
- Complete 13-stage pipeline with strict stage self-gating and cumulative PP-level enforcement (`shouldSkipForPP`).
- `QuickCheckOutcome` (`NotRun`/`Clean`/`Damaged`/`Inconclusive`/`Unidentified`) bypass logic; a DirectUnpack success never bypasses `repair` (#953).
- Per-set deferral of Layout B par2 sets (`deferredPar2Sets`) and their par2 verify+repair after unpack (`extracted_repair`).
- A par2 failure with recovery volumes held back retries the job to fetch them (`jobFinalizer.retryWithHeldVolumes`, #651): sized to the repair's block shortfall, then once unsized, then final (#990).
- An `outcomeRepair` verdict releases the byte-minimal covering recovery volumes for the damage it measures, from the written rows or, for a CRC mismatch or an unchecked entry, from a block-level verify (`recoveryDeficit`, `Job.ReleaseRecovery`, #990).
- Per-job `DownloadDir` isolation across cleanup stages (`Dispatcher.admitNameLocked`, `ReserveName`).
- Python-compatible 8-arg positional and `SAB_*` environment contract for user scripts with 512 KiB log caps, `RedactSecrets`, and `ScriptCanFail` runtime toggleability (a non-zero script exit when `ScriptCanFail == true` sets `job.FailMsg`, pinned by `TestScriptStage_CanFailTrue_SetsFailMsg`).
- Native Go engine dispatch (`go_par2`, `go_rar`, `go_7z`, `go_tar`, `filejoin`) with external CLI fallbacks.
- Synthetic `download`, `direct unpack`, and `summary` StageLog cards for history UI rendering.

### Open Gaps (Target Invariants Not Yet Built)
- **Sized release for a job with several par2 sets (`internal/app`)**: a
  verdict that needs the block-level verify, and a failed repair of such a
  job, stay `job.Unsized()`: the verify takes one set, and one set's shortfall
  says nothing of the others.
