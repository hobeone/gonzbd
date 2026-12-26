# SABnzbd Reference

**Source**: SABnzbd v5.x (Python 3.9+)  
**Purpose**: Automated Usenet binary newsreader — downloads NZB files, verifies, repairs, and extracts archives with zero human interaction.

> **What is binding.** Only [§10 HTTP API](#10-http-api), which third-party
> tools call, and [§16.1 NZB XML Format](#161-nzb-xml-format) are requirements
> for GoNZBD. Every other section describes how SABnzbd works: background and
> prior art, not a specification. GoNZBD's own design may differ wherever that
> is simpler or faster, and matching SABnzbd behaviour that the API does not
> expose is never by itself a reason for a design. See `AGENTS.md` § "Reading
> Prior Art".

---

## Table of Contents

1. [System Overview](#1-system-overview)
2. [Architecture](#2-architecture)
3. [NNTP Protocol Engine](#3-nntp-protocol-engine)
4. [Queue Manager](#4-queue-manager)
5. [Article Cache](#5-article-cache)
6. [Decoder](#6-decoder)
7. [Assembler](#7-assembler)
8. [Post-Processing Pipeline](#8-post-processing-pipeline)
9. [Configuration System](#9-configuration-system)
10. [HTTP API](#10-http-api)
11. [History Database](#11-history-database)
12. [Directory Scanner](#12-directory-scanner)
13. [Scheduler](#13-scheduler)
14. [Notifications](#14-notifications)
15. [Bandwidth Metering and Quotas](#15-bandwidth-metering-and-quotas)
16. [Data Formats and Types](#16-data-formats-and-types)
17. [Security](#17-security)
18. [Suggested Agents for Spec Refinement](#18-suggested-agents-for-spec-refinement)

---

## 1. System Overview

SABnzbd automates the complete lifecycle of Usenet binary downloads:

1. Accept NZB files (via web UI, API, or watched folder)
2. Download article segments from one or more NNTP servers
3. Decode yEnc/UU-encoded segments
4. Assemble decoded segments into files
5. Verify and repair with par2
6. Extract archives (RAR, 7z, ZIP)
7. Sort/rename output files by detected content type (TV, movie, etc.)
8. Run user-provided post-processing scripts
9. Move final output to a configured completion directory

The application is long-running, daemon-capable, and provides a browser-based UI and a JSON/XML API for third-party integration.

---

## 2. Architecture

### Concurrency Model

The system is built around independent concurrent subsystems that communicate through shared, lock-protected state:

```
[NZB Sources] ──▶ [URL Grabber] ──▶ [NZB Parser] ──▶ [NzbQueue]
                                                           │
                                            ┌──────────────┘
                                            ▼
                                      [Downloader]
                                      (selector loop)
                                            │
                                   ┌────────┴────────┐
                                   ▼                 ▼
                             [NewsWrapper]     [NewsWrapper]
                             (NNTP conn 1)     (NNTP conn N)
                                   │
                                   ▼
                             [Decoder] ──▶ [ArticleCache]
                                                 │
                                          ┌──────┘
                                          ▼
                                     [Assembler]
                                          │
                                          ▼
                                   [PostProcessor]
                                          │
                          ┌──────┬────────┼────────┬──────┐
                          ▼      ▼        ▼        ▼      ▼
                        [par2] [unrar] [7zip] [script] [sort]
```

### Global Locks

Two primary locks coordinate the concurrent subsystems:

| Lock | Type | Purpose |
|------|------|---------|
| `NZBQUEUE_LOCK` | RLock | All queue mutations; also serves as the base for `DOWNLOADER_CV` |
| `DOWNLOADER_CV` | Condition (on NZBQUEUE_LOCK) | Wakes the downloader when queue state changes |
| `DOWNLOADER_LOCK` | RLock | Downloader internal state (server list, speed limit) |
| `CONFIG_LOCK` | RLock | Config reads/writes |

Queue-modifying operations must: acquire `NZBQUEUE_LOCK`, mutate state, call `DOWNLOADER_CV.notify_all()`.

### Startup Sequence

1. Parse command-line flags (`-f configfile`, `-d` daemon, `--server`, `--port`, etc.)
2. Load configuration INI file
3. Initialize logging
4. Acquire `gonzbd.lock` lock on the admin dir (prevent double-start)
5. Initialize database (`history.db`)
6. Load queue from disk (`history.db` + `queue/manifests/<id>.json.gz`)
7. Start BPS meter thread
8. Start scheduler
9. Start article cache thread
10. Start assembler thread
11. Start post-processor thread
12. Start dir scanner
13. Start downloader (connects to servers)
14. Start CherryPy HTTP server
15. (Optional) Launch browser
16. Enter main event loop

---

## 3. NNTP Protocol Engine

### 3.1 Protocol Commands

Only a subset of RFC 3977 is used:

| Command | Expected Response | Purpose |
|---------|------------------|---------|
| `AUTHINFO USER <user>` | 381 (need pass), 281 (ok), 482 (rejected) | Auth step 1 |
| `AUTHINFO PASS <pass>` | 281 (ok), 481/482 (failed) | Auth step 2 |
| `ARTICLE <message-id>` | 220 (ok), 430 (missing) | Fetch full article |
| `BODY <message-id>` | 222 (ok), 423/430 (missing), 500 (unsupported) | Fetch body only |
| `STAT <message-id>` | 223 (exists), 423/430 (missing), 500 (unsupported) | Check existence (pre-check) |
| `HEAD <message-id>` | 221 (ok), 423/430 (missing) | Fallback when STAT unsupported |

**Capability probing**: BODY and STAT support are assumed true on first connection. If a server returns 500 for BODY, the `have_body` flag is cleared and ARTICLE is used instead. Similarly for STAT → HEAD fallback. These flags are persisted per-server in memory for the lifetime of the process.

### 3.2 Connection State Machine

Each `NewsWrapper` (one per NNTP connection) progresses through these states:

```
DISCONNECTED
    │ TCP connect
    ▼
CONNECTED (received 200/201 greeting)
    │ send AUTHINFO USER
    ▼
USER_SENT
    │ receive 381
    ▼
USER_OK
    │ send AUTHINFO PASS
    ▼
PASS_SENT
    │ receive 281
    ▼
READY  ──── articles can be dispatched ────▶ READING/WRITING
    │ error / timeout
    ▼
DISCONNECTED (schedule reconnect with penalty)
```

**Response codes and transitions**:
- `200`/`201` greeting → proceed to auth
- `480` at any time → re-authenticate (set `force_login`)
- `400` → treat as disconnect, apply `PENALTY_SHARE` if "maximum connections" in message
- `502`/`503` → disconnect, apply `PENALTY_502`
- `481`/`482` → auth failed, apply `PENALTY_PERM`, log error

### 3.3 SSL/TLS

SSL verification levels (`ssl_verify` config, 0–3):

| Level | Behavior |
|-------|----------|
| 0 | `CERT_NONE`, no hostname check |
| 1 | Partial chain allowed, no hostname check |
| 2 | Partial chain allowed, hostname check enabled |
| 3 | `X509_STRICT`, full chain, hostname check |

- Minimum TLS version: **TLSv1.2** by default (older allowed via `allow_old_ssl_tls` config)
- Custom cipher string: applied via `SSLContext.set_ciphers()`. When set, TLSv1.3 is disabled (forced to TLSv1.2 max) because Go's `tls.Config.CipherSuites` only applies to TLS 1.0–1.2.
- `ssl_info` (protocol + cipher name) cached per connection for display in status.

### 3.4 Non-Blocking I/O and Selector Loop

The `Downloader` thread runs a single `selectors.DefaultSelector` loop across all NNTP sockets. This is equivalent to Go's `net.Conn` with goroutines per connection, but the Python design uses a single-thread multiplexing model.

**Go recommendation**: One goroutine per `NewsWrapper` (connection), communicating with the queue via channels. This is idiomatic Go and equivalent in result.

**Socket registration**: Each socket is registered for both `EVENT_READ` and `EVENT_WRITE`. Write interest is needed so the selector wakes up when the kernel send buffer drains, allowing queued pipeline commands to be sent without polling.

**Buffer sizes**:
- Receive buffer: **256 KB** (`NNTP_BUFFER_SIZE`)
- Max receive buffer: **10 MB** (`NTTP_MAX_BUFFER_SIZE`) — dynamically grown for large responses
- No explicit send buffer; `sendall()` is used (blocks until sent)

### 3.5 Pipelining

- Default in-flight requests per connection: **2** (`DEF_PIPELINING_REQUESTS`)
- Per-server configurable via `pipelining_requests` setting
- Tracked via a semaphore (bounded); acquire before sending, release on response
- Commands are queued; the selector's write-ready event drives flushing queued commands

### 3.6 Server Penalty and Backoff

Penalty constants (in minutes):

| Constant | Minutes | Trigger |
|----------|---------|---------|
| `PENALTY_UNKNOWN` | 3 | Unrecognized error |
| `PENALTY_VERYSHORT` | 0.1 | 400 error, unknown cause |
| `PENALTY_SHORT` | 1 | Used when `no_penalties` config is true |
| `PENALTY_502` | 5 | 502/503 response |
| `PENALTY_TIMEOUT` | 10 | Repeated timeouts |
| `PENALTY_SHARE` | 10 | 400 "maximum connections" (account sharing) |
| `PENALTY_TOOMANY` | 10 | Too many connections |
| `PENALTY_PERM` | 10 | Bad credentials |

**Optional server deactivation**: When `bad_connections / thread_count > 0.3`, optional servers are deactivated for the penalty period. Required servers are never deactivated.

**Resume planning**: A scheduler event is posted for `now + penalty_minutes` to re-enable the server.

### 3.7 Address Resolution

- `get_addrinfo.py` resolves server hostnames asynchronously (asyncio-based)
- Fastest address selected (first successful probe)
- Result cached per server for the session
- On reconnect after timeout, DNS is re-resolved

### 3.8 Article Request Flow

For each article:
1. Queue calls `get_article(server)` → returns `Article` or `None`
2. `Article.get_article(server, all_servers)` checks:
   - Is server already in try-list? → skip
   - Is there a higher-priority server not yet tried? → delay (don't assign yet, wait for better server)
   - Otherwise assign this server
3. `NewsWrapper.write()` selects command: STAT (if pre-check mode), else BODY or ARTICLE based on `have_body`
4. Response received → `on_response()` dispatches to decode or retry logic

---

## 4. Queue Manager

### 4.1 Data Model

Three-level hierarchy:

```
NzbObject (download job)
  ├─ metadata: name, category, priority, status, password, script
  ├─ stats: bytes_total, bytes_downloaded, bytes_missing, bytes_par2
  ├─ flags: repair, unpack, delete (post-processing)
  └─ NzbFile[] (files within the job)
        ├─ filename, type, subject
        ├─ state: completed, direct_unpack
        └─ Article[] (NNTP segments)
              ├─ article_id (message-id)
              ├─ bytes (segment size)
              ├─ tries, fetcher, fetcher_priority
              └─ TryList (set of already-tried servers)
```

### 4.2 Priority Levels

```
REPAIR_PRIORITY = 3    # Internal: par2 repair jobs
FORCE_PRIORITY  = 2    # Force: bypass pause, download immediately
HIGH_PRIORITY   = 1
NORMAL_PRIORITY = 0
LOW_PRIORITY    = -1
PAUSED_PRIORITY = -2   # Job is paused
STOP_PRIORITY   = -4   # Internal: stop signal
DEFAULT_PRIORITY = -100 # Inherit category default
```

GoNZBD keeps these values but not Force's pause bypass: a Force job sorts
first in dispatch order and obeys the global pause like any other job.
A job holds only Repair through Low. Default and Paused are requests: Default
takes the category's priority, then the Default category's, then Normal. On
an add, Paused pauses the new job, which takes what Default would; on
`name=priority`, it pauses the queued job and keeps its priority. A category
priority of Repair, Stop or an undefined value is refused by config
validation (`CategoryConfig.validate`). GoNZBD does not implement Stop:
`priority=` on `addfile`, `addlocalfile` and `addurl`, and `value2` on
`name=priority`, answer 400 for Stop or an undefined value, and for Repair,
which is reserved for internal use.
GoNZBD's queue (`mode=queue` slots and `index`) and its dispatch both follow
priority descending, then queue position (`docs/job-lifecycle.md` § Ordering).

### 4.3 Job Statuses

```
Queued, Downloading, Paused, Fetching, Propagating,
Checking, Repairing, Verifying, Extracting, Moving,
Running, QuickCheck, Completed, Failed, Deleted, Idle
```

**Propagating**: Job is waiting for propagation delay (article not yet available on all servers).

### 4.4 Queue Persistence

- **Format** (SABnzbd): Python pickle + gzip. **GoNZBD**: SQLite database (`history.db`) + gzipped JSON manifests (`queue/manifests/<id>.json.gz`).
- **Filename** (GoNZBD): `history.db` (SQLite store: job order, state, metadata, in the `dispatch_jobs` and `job_files` tables, plus the article record in `written_articles`) plus one `queue/manifests/<id>.json.gz` manifest per job, both under the admin directory. Queue state shares a single database file with history rather than having one of its own. (SABnzbd used a single `queue10.sab`.)
- **Postproc queue**: in-memory only in GoNZBD (not persisted; in-flight post-processing restarts from scratch after a crash). SABnzbd persisted `postproc2.sab`.
- **Repair modes** (on startup):
  - Mode 0: Use existing queue as-is
  - Mode 1: Use existing queue, re-add missing work-in-progress folders
  - Mode 2: Discard queue, reconstruct from `incomplete/` directory scan

**Go recommendation**: Persistence uses SQLite (`history.db`) for transaction-safe queue state and indexing, and immutable gzipped JSON files (`queue/manifests/<id>.json.gz`) for job article specifications.

**Download progress** is a separate concern from queue state, recorded per job
in two tables:

- `written_articles` — one row per article whose decoded bytes `pwrite`
  accepted: `{file_idx, art_idx, offset, length, crc32}`. It is not a
  durability claim; the recorder (`internal/app/record.go`) writes it every
  5 s and at shutdown, hand-over and filing.
- `job_files` — one row per file: `complete`, `filename`, `fetch_policy`.
  `complete=1` is written only after the file was fsynced and trimmed.

A permanent article failure is not persisted. On restart, the first hydration
of each job reads every row of an incomplete file back from the device and
keeps only those whose bytes match their CRC; the rest are deleted and their
articles fetched again. GoNZBD has no equivalent of SABnzbd's repair modes 1
and 2 (rescan/reconstruct from the incomplete directory); verification covers
the same ground from the recorded rows instead of a directory scan.
See [`docs/durability-contract.md`](durability-contract.md).

### 4.5 Duplicate Detection

- **Key**: Derived from NZB name (normalized: lowercase, stripped of release group tags, year, quality markers)
- **Duplicate status types**:
  - `DUPLICATE`: Same key found in queue/history
  - `DUPLICATE_ALTERNATIVE`: Found but different quality/release group
  - `SMART_DUPLICATE`: Detected via guessit title+season+episode matching
  - `SMART_DUPLICATE_ALTERNATIVE`: Smart match with differences
  - `DUPLICATE_IGNORED`: Configured to ignore duplicates

### 4.6 Article Assignment to Servers

Servers are sorted by `(priority ASC, name ASC)`. Priority 0 is highest (lowest number = highest priority).

`get_articles(server)` in the queue:
1. Iterate NzbObjects in priority order
2. For each object, iterate NzbFiles
3. For each file, iterate Articles
4. For each article: call `article.get_article(server, all_servers)`
5. Return batch of assignable articles

An article is assignable to `server` if:
- `server` not in `article.try_list`
- No higher-priority active server exists that hasn't tried this article

### 4.7 Server Configuration

```
Server:
  name        string   # unique ID
  host        string
  port        int      # Default: 119 (plain), 563 (SSL)
  username    string
  password    string
  connections int      # Number of simultaneous NNTP connections
  priority    int      # 0 = highest priority
  ssl         bool
  ssl_verify  int      # 0-3 (see §3.3)
  ssl_ciphers string   # OpenSSL cipher string, empty = defaults
  required    bool     # Never deactivate
  optional    bool     # Can deactivate temporarily
  retention   int      # Days; 0 = unlimited
  timeout     int      # Seconds; required, > 0 (no default)
  pipelining  int      # In-flight requests; required, > 0 (samples use 2)
  enabled     bool
```

---

## 5. Article Cache

### 5.1 Purpose

Buffers decoded article data in memory between the decoder and the assembler, with transparent disk spill when memory is exhausted.

### 5.2 Limits

| Parameter | Default | Config Key |
|-----------|---------|-----------|
| Memory limit | 500 MB (SABnzbd); GoNZBD has no article cache and writes each article synchronously | — |
| Max configurable | 1 GB | `DEF_ARTICLE_CACHE_MAX` |
| Flush trigger | 90% full | `ARTICLE_CACHE_NON_CONTIGUOUS_FLUSH_PERCENTAGE` |
| Flush interval | 0.5 sec | Assembler poll rate |

### 5.3 Operations

- `reserve_space(size)` → bool: Check if `size` bytes fit in remaining memory
- `save_article(article, data)`: Store in memory dict; if full, write to `{admin_path}/{article.article_id}`
- `load_article(article)` → bytes: Read from memory or disk
- `flush_cache()`: Signal assembler to consume and clear cache

### 5.4 Behavior

- Articles are stored by `article.article_id` (message-id) as key
- Disk-spilled articles: stored in the job's admin folder, deleted after assembly
- Non-contiguous flush: When cache is 90% full, force-flush to assembler even if not all articles in a file are ready — assembler handles out-of-order writes

---

## 6. Decoder

### 6.1 yEnc Decoding

yEnc is the dominant encoding on Usenet binary groups. Format:

```
=ybegin part=N total=T line=128 size=S name=filename.ext
=ypart begin=B end=E
<encoded binary data>
=yend size=S part=N pcrc32=XXXXXXXX
```

**Decoding steps**:
1. Locate `=ybegin`, `=ypart`, `=yend` markers
2. For each data byte: `decoded = (byte - 42) mod 256`; handle escape sequences (`=` prefix: `decoded = (byte - 64 - 42) mod 256`)
3. Verify CRC32 of decoded chunk against `pcrc32` value in `=yend`
4. Store `(begin_offset, end_offset, decoded_bytes)` per article

**UU decoding** (fallback, rare): Standard Unix-to-Unix encoding; begin/end markers are `begin <mode> <filename>` and `end`.

### 6.2 Performance

SABnzbd uses `sabctools` (C++ extension) for yEnc decode. A Go reimplementation should use an optimized yEnc library or implement the tight decode loop in Go (the algorithm is simple; performance comes from tight loops and avoiding allocations).

### 6.3 CRC Verification

- Per-article: CRC32 of decoded data verified against `pcrc32` in `=yend`
- Per-file: CRC32 accumulated across all articles verified against `=ybegin` `crc32` (if present)
- On mismatch: mark article as bad, trigger retry on another server

### 6.4 DMCA / Bad Data Detection

If an article returns data but CRC fails and all servers have been tried, the article is marked `bad`. A configurable number of bad articles (`max_art_tries`) will cause the job to be marked as incomplete.

---

## 7. Assembler

### 7.1 Responsibility

Write decoded article data to the target file in the correct position. Each article carries `(file_offset, length)` metadata from the yEnc header.

### 7.2 Write Strategy

- **Direct write**: If article metadata includes valid offset/size (yEnc), seek to `file_offset` and write. Allows out-of-order assembly.
- **Sequential**: Fallback when offset information is unavailable.
- File pre-allocated or grown as articles arrive.

### 7.3 Disk Space Checking

Before each write, verify that free disk space exceeds `min_free_space` (default 1 GB). If insufficient:
- Pause the downloader
- Notify user
- Resume when space is freed

### 7.4 File Completion

When all articles for an `NzbFile` are assembled:
1. Update NzbFile status to complete
2. If `DirectUnpacker` is active: signal it
3. When all NzbFiles in an NzbObject are complete: move job to PostProcessor queue

### 7.5 Write Performance

- Write interval: **5 seconds** (`ASSEMBLER_WRITE_INTERVAL`) — batches small writes
- Assembler queue: max **12 items** (`DEF_MAX_ASSEMBLER_QUEUE`) in-flight before backpressure

---

## 8. Post-Processing Pipeline

### 8.1 Stages

Post-processing runs sequentially through named stages:

| Stage | Index | Description |
|-------|-------|-------------|
| Source | 1 | Record source URL/metadata |
| Download | 2 | Record download statistics |
| Servers | 3 | Record which servers contributed |
| Repair | 4 | Run par2 verification/repair |
| Filejoin | 5 | Join split files (.001/.002/...) |
| Unpack | 6 | Extract archives |
| Deobfuscate | 7 | Rename obfuscated files |
| Script | 8 | Run user post-processing script |

The stage log is stored in the history database for display.

### 8.2 Post-Processing Flags (PP levels)

Controlled per-job and per-category as a cumulative integer level:

| Level | Flag | Meaning |
|-------|------|---------|
| 0 | none | Download only (skip repair and unpack) |
| 1 | +repair | Run par2 verify/repair (and par2 cleanup) |
| 2 | +unpack | Extract archives (implies repair) |
| 3 | +delete | Delete source archives after extraction (implies repair and unpack) |

PP value is a cumulative level (`0`–`3`). GoNZBD gates its separate `par2_cleanup` stage on `PP >= 1` via `shouldSkipForPP`. A `pp` above `3` in the API (`addfile`, `addlocalfile`, `addurl`, `change_opts`), such as the SABnzbd-style `7`, runs as `3` (`job.ClampPP`). A negative `pp` is refused by `change_opts` with HTTP 400 and runs as `0` on an add, except `-1`, which inherits the category's; the config refuses a category `pp` outside `[0,3]`.

### 8.3 External Tool Invocations

#### par2

```
par2 r <par2file> [<additional_par2_files>]
```

- Tool path: config `par2_command` (default: `par2` on PATH, or bundled binary)
- `par2_turbo`: Use `par2cmdline-turbo` for multi-threaded repair (faster on multi-core)
- Detection: scan assembled files for `.par2` extension
- Recovery: Run in job's work directory
- On success: source files verified or repaired
- On failure: mark job as incomplete

#### UnRAR

```
unrar e -y -p<password> -idp <rarfile> <outputdir>
```

- Tool path: config `unrar_command`
- Password: from NZB metadata or job password field (max 127 chars, UTF-16 encoded for UnRAR)
- Multi-volume: UnRAR handles `.part01.rar`, `.part02.rar`, etc. automatically
- Direct unpack: can extract while downloading (see §8.5)

#### 7-Zip

```
7zz e -y -p<password> <archive> -o<outputdir>
```

- Tool path: config `sevenz_command`
- Formats supported: 7z, zip, and many others

#### File Join

For split files (`.001`, `.002`, ...): concatenate in order to produce the original file.

### 8.4 Post-Processing Script Interface

User scripts receive job metadata via positional arguments **and** environment
variables. The canonical reference is the Python implementation in
`sabnzbd/newsunpack.py::external_processing` + `create_env`; the spec below
reflects what Python actually emits. Script authors rely on the env-var
forms — argv is unreliable (arg 4 is a hardcoded empty string) and incomplete.

1. **Command-line arguments** (positional, nine elements including argv[0]):
   ```
   script <complete_dir> <nzb_filename> <final_name> "" <category> <group>
          <pp_status> <failure_url>
   ```
   Notes:
   - `complete_dir` is the job-specific output directory (e.g. `/complete/MyJob`), not the root complete dir
   - `nzb_filename` is the original `.nzb` file name
   - `final_name` is the post-deobfuscation job name
   - Arg 4 is always the empty string (historical placeholder)
   - `pp_status` is an integer: 0 = all stages succeeded, non-zero otherwise
   - `failure_url` is the nzo's failure URL (empty if no failure)

2. **Environment variables**, grouped by source:

   **From NzbObject fields (`ENV_NZO_FIELDS`)**:
   ```
   SAB_BYTES, SAB_BYTES_DOWNLOADED, SAB_BYTES_TRIED, SAB_CAT,
   SAB_CORRECT_PASSWORD, SAB_DUPLICATE, SAB_DUPLICATE_KEY, SAB_ENCRYPTED,
   SAB_FAIL_MSG, SAB_FILENAME, SAB_FINAL_NAME, SAB_GROUP, SAB_NZO_ID,
   SAB_OVERSIZED, SAB_PASSWORD, SAB_PP, SAB_PRIORITY, SAB_REPAIR,
   SAB_SCRIPT, SAB_STATUS, SAB_UNPACK, SAB_UNWANTED_EXT, SAB_URL
   ```

   **From post-proc extras**:
   ```
   SAB_FAILURE_URL, SAB_COMPLETE_DIR, SAB_PP_STATUS, SAB_DOWNLOAD_TIME,
   SAB_AVG_BPS, SAB_AGE, SAB_ORIG_NZB_GZ
   ```
   When the script name ends in `.py`, `SAB_PYTHONUNBUFFERED=1` is also set.

   **Always included (by `create_env`)**:
   ```
   SAB_PROGRAM_DIR, SAB_API_KEY, SAB_API_URL, SAB_PAR2_COMMAND,
   SAB_RAR_COMMAND, SAB_7ZIP_COMMAND, SAB_VERSION
   ```

   The envelope key is `SAB_API_KEY` (with underscore), not `SAB_APIKEY`.
   `SAB_FINAL_PROCESSING_DIR` is NOT emitted by Python; use `SAB_COMPLETE_DIR`.

3. **Return code**: Non-zero is recorded in history; marks the job failed only when `script_can_fail` is `true` (default `false` logs without failing the job).
4. **stdout+stderr**: Combined stream captured and stored as `script_log` in history (SABnzbd: a zlib-compressed BLOB; GoNZBD: uncompressed, capped at 512 KiB). Its one-line summary is stored as `script_line`: the last non-blank line (markup replaced by spaces, cut to 147 characters plus `...` at 150 or more), `Exit(N): <line>` after a non-zero exit, `Script exit code is N` when that exit printed nothing, `Ran <script>` when a clean run printed nothing, and `Exit(-1): Cannot run script <script>` when the script could not start.

### 8.5 Direct Unpack

Allows extraction to begin while the job is still downloading:
- `DirectUnpacker` thread starts when first RAR volume is assembled
- Spawns `unrar` subprocess in streaming mode
- Subsequent RAR volumes fed to the process as they complete
- Requires all volumes to succeed; falls back to standard unpack on failure

**Enable**: `cfg.direct_unpack = true`

### 8.6 Deobfuscation

Many Usenet posts use randomized filenames. After extraction, SABnzbd attempts to rename files to meaningful names:
1. Use NZB subject line to derive filename hints
2. Apply `guessit` to parse TV/movie metadata from job name
3. Match extracted files to expected filenames using difflib similarity
4. Rename if confident match found

### 8.7 Sorting / Renaming — NOT IMPLEMENTED IN GONZBD

> **GoNZBD does not implement sorting.** File organization by media type (TV,
> movie, date) is handled by external tools such as Sonarr, Radarr, and similar
> media managers. The API returns `false` for all sorting-related config toggles
> to satisfy third-party app compatibility.

Sorters are configured as rules (category + content-type pairs) with rename templates:
- Content types: TV, Movie, Date, Unknown
- Detection: `guessit` library parses job name
- Template tokens: `%G.I<title>`, `%s<season>`, `%e<episode>`, `%y<year>`, etc.
- Output: files moved from work directory to final directory using template path

**Per-category default**: Categories have a default sorter; jobs inherit the category's sorter if none explicitly set.

### 8.8 Quick Check (Par2 Pre-Check)

Before downloading all data, SABnzbd can send STAT requests for par2 files to determine if any articles are missing. If article availability is >99%, skip par2 download entirely (saves bandwidth).

Enable: `cfg.enable_par_cleanup = true`

---

## 9. Configuration System

### 9.1 Format

YAML file (`gonzbd.yaml`) parsed by `gopkg.in/yaml.v3`. (SABnzbd used an INI file, `sabnzbd.ini`, managed by `configobj`.)

Key design: Configuration parameters are typed Go structs with validators. Config reads return the value or default; writes validate before storing. The YAML file is rewritten atomically on save (marshal under RLock, release, write temp file, fsync, rename). The internal top-level section is named `general`; the HTTP API accepts and returns `misc` as a SABnzbd-compatible alias for it.

### 9.2 General Settings

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `host` | string | `127.0.0.1` | HTTP bind address |
| `port` | int | `4289` | HTTP port |
| `https_port` | int | `0` | HTTPS port (0=disabled) |
| `https_cert` | path | | TLS certificate path |
| `https_key` | path | | TLS key path |
| `api_key` | string | (generated) | 16-char hex API key; empty or left out, generated at start and written back to the file |
| `nzb_key` | string | (generated) | 16-char hex NZB upload key; generated like `api_key` |
| `local_ranges` | list | | Client IP ranges (CIDRs or bare IPs) trusted to receive/use the web UI session cookie, in addition to loopback (always trusted). Empty = loopback-only; non-loopback clients (LAN/Docker/reverse-proxy) get no admin cookie unless listed. Does not affect API-key/NZB-key auth. |
| `verify_xff_header` | bool | `false` | When true, every hop in the header named by `trusted_forward_header` must also be trusted once the direct peer qualifies. When false, trust is based on the peer alone, except that a loopback peer with any forwarding header present fails closed (a same-host reverse proxy makes the peer look loopback regardless of the real client); a non-loopback peer in `local_ranges` is trusted with or without a forwarding header. Set true to also require every forwarded hop to be trusted. Never consulted for an untrusted peer, so it cannot be spoofed. |
| `trusted_forward_header` | string | `""` (→ `x-forwarded-for`) | Which single forwarding header your reverse proxy actually manages: `x-forwarded-for`, `forwarded` (RFC 7239), or `x-real-ip`. Only consulted when `verify_xff_header` is true. The other two headers are ignored for hop-trust purposes even if present — this prevents a client from injecting a forged value into whichever header you're not relying on (mirrors nginx's `real_ip_header` directive). |

| `download_dir` | path | `~/Downloads/incomplete` | Work-in-progress directory. `set_config` refuses a change (HTTP 409) while the queue holds any unsettled job |
| `complete_dir` | path | `~/Downloads/complete` | Final output directory |
| `dirscan_dir` | path | | Watched folder path |
| `dirscan_speed` | int | `5` | Watched folder scan interval (seconds) |
| `script_dir` | path | | Directory containing user scripts |
| `email_dir` | path | | Email template directory |
| `log_dir` | path | | Log file directory |
| `log_level` | string | `info` | Minimum log level (debug, info, warn, error) |
| `log_levels` | map | | Per-component log level overrides (e.g., `api: warn`, `nntp: error`, `downloader: debug`). Valid levels: debug, info, warn, error, off. Components not listed inherit `log_level`. |
| `admin_dir` | path | `admin` | Admin/state file directory; must not be empty |
| `history_retention_days` | int | `0` | Days to keep a finished job in history; 0 = keep forever. See §11.4 |
| `history_failed_retention_days` | int | `0` | Same threshold for failed jobs, so a failure can outlive a success; 0 = keep forever. See §11.4 |
| `language` | string | `en` | UI language |

### 9.3 Download Settings

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `bandwidth_max` | string | `` | Max bandwidth (e.g., `10M`, `1G`, `0`=unlimited) |
| `bandwidth_perc` | int | `100` | Percentage of max to use |
| `min_free_space` | string (`ByteSize`) | `1G` | Min free disk space before pause; an unpack that would leave less is refused (accepts K/M/G/T suffixes) |
| `max_art_tries` | int | `3` | Max tries per article before marking bad |
| `max_art_opt` | int | `1` | Max optional servers an article is tried on (0 = no limit) |
| `max_active_jobs` | int | `4` | Maximum number of active/processing jobs concurrently |
| `max_compute_slots` | int | `2` | Maximum number of concurrent compute/post-processing jobs; must be >= 1 |
| `top_only` | bool | false | Only use top-priority server |
| `no_penalties` | bool | false | Use minimal penalty times |
| `propagation_delay` | int | `0` | Minutes to wait before downloading |
| `unwanted_extensions` | list | `exe, com, scr, pif, bat, cmd, msi, vbs` | Extensions a job must not deliver (no dot, case-insensitive, glob patterns allowed; an entry containing `.` or `,` is rejected) |
| `unwanted_extensions_mode` | string | `blacklist` | `blacklist` (listed are unwanted) or `whitelist` (unlisted are unwanted); a name with no extension is never unwanted |
| `action_on_unwanted_extensions` | string | `pause` | `off`, `pause` (add paused, or pause on a hit found in a downloaded RAR volume or par2 file; labelled UNWANTED; resume approves) or `fail` (file as Failed at add with nothing downloaded, or when a downloaded RAR volume or par2 file names one). SABnzbd also inspects RAR members while downloading (`assembler.py`, `check_encrypted_and_unwanted`, RAR3 too via rarfile); gonzbd's early check reads RAR5 and RAR 1.5-4.x in pure Go, except volumes the engine cannot list, such as header-encrypted ones; reading par2 declared names is gonzbd's own addition. Under `fail` SABnzbd aborts even a job whose `unwanted_ext` is already approved, whereas gonzbd does not check an approved job (deliberate); unless `off`, unwanted files are also removed after unpack from a job not approved. SABnzbd stores the mode and action as integers |

### 9.4 Post-Processing Settings

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `enable_unrar` | bool | true | Enable RAR extraction |
| `enable_7zip` | bool | true | Enable 7z extraction |
| `enable_tar` | bool | true | Enable plain .tar extraction (not compressed variants like .tar.gz/.tgz) |
| `enable_filejoin` | bool | true | Enable split file joining (.001/.002) |
| `enable_tsjoin` | bool | true | Enable TS file joining (.ts.001/.ts.002) |
| `enable_recursive` | bool | true | Recursive unpack up to 3 levels |
| `direct_unpack` | bool | false | Extract RAR volumes during download (requires enable_unrar) |
| `direct_unpack_threads` | int | 3 | Max concurrent DirectUnpack workers (0=unlimited; negative is refused) |
| `enable_par_cleanup` | bool | true | Delete par2 after repair |
| `enable_rar_cleanup` | bool | true | Delete archive files after extraction |
| `process_unpacked_par2` | bool | true | Use unpacked par2 for filename recovery |
| `enable_rar_volume_recovery` | bool | true | Recover an obfuscated RAR5 volume set (no filename numbering, `.001`/`.002`, or uniquely-stemmed `.partNN.rar`/`.rNN` volumes) via each file's RAR5 header; skips only when every top-level detected RAR set already has its first volume (`.rar` or `.part0*1.rar`) (#1096) |
| `par2_command` | string | `par2` | par2 binary path |
| `unrar_command` | string | (auto-detected) | UnRAR binary path |
| `sevenz_command` | string | (auto-detected) | 7-Zip binary path |
| `par2_turbo` | bool | false | Use par2cmdline-turbo |
| `par2_max_packet_body_size` | int64 | 67108864 | Max PAR2 packet body size in bytes (64 MiB default; 0 uses the default; a non-zero value below the 64 KiB floor is rejected at validation — no unlimited setting) |
| `par2_max_junk_scan_bytes` | int64 | 65536 | Max non-PAR2 junk scan bytes before header match (64 KiB default; 0 uses the default; a non-zero value below the 1 KiB floor is rejected at validation) |
| `ignore_unrar_dates` | bool | false | Ignore timestamps in archives |
| `overwrite_files` | bool | false | Overwrite existing extracted files |
| `flat_unpack` | bool | false | Extract all to single folder |
| `use_go_rar` | bool | true | Use pure-Go rarengine for RAR5 extraction and stored RAR 1.5-4.x members (falls back to external unrar for compressed or encrypted RAR 1.5-4.x members and other unsupported formats) |
| `go_rar_fallback` | bool | true | When pure-Go RAR extraction fails, retry with the external unrar binary, except for a set that does not start at its first volume; only relevant when `use_go_rar` is true, and when false a go_unrar failure is final |
| `rar_decode_workers` | int | 0 | Goroutines the pure-Go RAR5 extractor uses to decode one compressed member; 0 = auto (min(CPU count, 4)), 1 = serial, above 8 clamped, negative treated as 0 |
| `extra_unrar_params` | string | `` | Extra unrar flags (allowlist: -mlp, -om*, -ri*) |
| `extra_par2_params` | string | `` | Extra par2 flags |
| `script_can_fail` | bool | false | When true, a non-zero script exit marks the job failed; when false, logs without failing the job |
| `redact_script_secrets` | bool | false | Replace SAB_API_KEY/SAB_PASSWORD with `**REDACTED**` in script env (log-hygiene, not a security boundary) |

### 9.5 Category Configuration

Categories are named groups with per-category defaults:

```
[categories]
[[categoryname]]
  pp = 7          # Post-processing flags (bitmask)
  script = ""     # Script name or "None"
  priority = 0    # Default priority
  dir = ""        # Subdirectory within complete_dir
  newzbin = ""    # (legacy)
  order = 0       # Display order
```

This is SABnzbd's own INI format. GoNZBD's YAML config takes `pp` as the cumulative `0`–`3` level of §8.2 and refuses `pp: 7` when the config loads.

**Special categories**: `Default` (fallback), `*` (catch-all).

### 9.6 Server Configuration

Each server is a subsection of `[servers]`:

```
[servers]
[[servername]]
  host = news.example.com
  port = 563
  username = user
  password = pass
  connections = 8
  ssl = 1
  ssl_verify = 2
  ssl_ciphers = ""
  priority = 0
  required = 0
  optional = 0
  retention = 0
  timeout = 60
  pipelining_requests = 2
  enable = 1
```

### 9.7 Sorter Configuration — NOT IMPLEMENTED IN GONZBD

> **GoNZBD does not implement sorting.** This section documents the original
> SABnzbd configuration for reference. External tools handle this.

```
[sorters]
[[sortername]]
  name = "TV sorter"
  order = 0
  min_size = 0         # Bytes; 0 = no minimum
  multipart_label = "" 
  sort_string = ""     # Rename template
  sort_cats = ["tv"]   # Categories this applies to
  sort_type = [1]      # 1=TV, 2=Movie, 4=Date (bitmask)
  is_active = 1
```

### 9.8 Schedule Configuration

```
[schedules]
[[schedulename]]
  enabled = 1
  arguments = ""       # Action arguments
  minute = "*"         # 0-59 or *
  hour = "*"           # 0-23 or *
  dayofweek = "*"      # 1-7 (1=Mon) or *
  action = "speedlimit" # Action name
```

### 9.9 Notifications Settings

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| `email.enable` | bool | `false` | Enable/disable email notifications |
| `email.host` | string | | SMTP server hostname |
| `email.port` | int | `0` | SMTP server port |
| `email.username` | string | | SMTP server username |
| `email.password` | string | | SMTP server password |
| `email.from` | string | | Sender email address |
| `email.to` | list | | Recipient email addresses |
| `email.use_tls` | bool | `false` | Use explicit TLS (STARTTLS) |
| `email.use_ssl` | bool | `false` | Use implicit SSL |
| `email.events` | list | | List of subscribed event names (empty = all) |
| `apprise.enable` | bool | `false` | Enable/disable Apprise notifications |
| `apprise.url` | string | | Apprise API endpoint url |
| `apprise.service_url` | string | | Apprise custom service url |
| `apprise.events` | list | | List of subscribed event names (empty = all) |
| `script.enable` | bool | `false` | Enable/disable custom script notifications |
| `script.path` | path | | Path to executable script (env vars / ~ expanded) |
| `script.timeout` | int | `30` | Timeout in seconds (0 or negative = 30s, `constants.DefaultScriptTimeout`) |
| `script.events` | list | | List of subscribed event names (empty = all) |

---

## 10. HTTP API

### 10.1 Authentication

- **API key** (`api_key`): Required for most operations. Pass as `?apikey=<key>` or POST field.
- **NZB key** (`nzb_key`): Alternative key for NZB upload only (addfile, addurl).
- **Session cookie**: Web UI sets a session-based auth cookie (`gonzbd_apikey`) automatically on navigation.

### 10.2 Endpoint

All API calls are `GET` or `POST` to `/api`:
```
GET /api?mode=<mode>&apikey=<key>[&output=json|xml][&params...]
```

Default output format: JSON. Specify `output=xml` for XML.

### 10.3 Response Envelope

Success:
```json
{"status": true, ...mode-specific fields...}
```

Error:
```json
{"status": false, "error": "description"}
```

### 10.4 API Modes Reference

#### Queue / Job Management

| Mode | Parameters | Response | Description |
|------|-----------|----------|-------------|
| `queue` | `start`, `limit`, `search`, `nzo_ids` | Queue object | Get queue; no sub-action |
| `queue` + `name=delete` | `value=nzo_id[,...]` | status | Delete job(s) |
| `queue` + `name=delete_nzf` | `value=nzo_id`, `value2=nzf_id` | status | Delete file from job — **NOT IMPLEMENTED** |
| `queue` + `name=rename` | `value=nzo_id`, `value2=name`, `value3=password` | status | Rename job. The name is the job's download directory, so it is sanitised with ingest's folder-name sanitiser (not its spam-prefix cleanup) and made unique (another queued job's name, one on disk, or `_FAILED_<name>` in the download directory gets a `.1` suffix); a name that trims to nothing, `.` or `..` answers 400; a job whose download has begun answers 409, because the rename moves no files |
| `queue` + `name=pause` | `value=nzo_id` | status | Pause specific job |
| `queue` + `name=resume` | `value=nzo_id` | status | Resume specific job |
| `queue` + `name=priority` | `value=nzo_id`, `value2=priority` | status, nzo_ids, position | Change priority. Default (-100) resolves through the job's category; Paused (-2) pauses the job and keeps its priority (§4.2); Repair (3), Stop (-4) and undefined values answer 400. `position` is the job's index in the queue listing after the change |
| `queue` + `name=sort` | `value=column`, `dir=asc/desc` | status | Sort queue — **NOT IMPLEMENTED** |
| `queue` + `name=change_complete_action` | `value=action` | status | Post-queue action |
| `queue` + `name=change_cat` | `value=nzo_id`, `value2=category` | status | Change category |
| `queue` + `name=change_script` | `value=nzo_id`, `value2=script` | status | Change script |
| `queue` + `name=change_opts` | `value=nzo_id`, `value2=pp_flags` | status | Change PP flags |
| `queue` + `name=purge` | | status | Empty queue |
| `addfile` | multipart: `nzbfile`, `cat`, `script`, `priority`, `pp`, `nzbname` | nzo_ids | Upload NZB |
| `addlocalfile` | `name=filepath`, `cat`, `script`, `priority`, `pp`, `nzbname` | nzo_ids | Add local NZB |
| `addurl` | `name=url`, `cat`, `script`, `priority`, `pp`, `nzbname` | nzo_ids | Add NZB URL |
These six are SABnzbd top-level modes that GoNZBD does not register. A request
for any of them is answered by `handleAPI`'s unknown-mode branch — they are
recorded here as parity gaps, not as endpoints. (`change_cat`, `change_script`
and `change_opts` are real, but as `queue` sub-actions; see the table above.)

| Mode | Parameters | Response | Description |
|------|-----------|----------|-------------|
| `switch` | `value=nzo_id`, `value2=position` | result, priority | Move job in queue — **NOT IMPLEMENTED** |
| `get_files` | `value=nzo_id` | files list | Get files in job — **NOT IMPLEMENTED** |
| `move_nzf_bulk` | `value=nzo_id`, `nzf_ids` | status | Move files between jobs — **NOT IMPLEMENTED** |
| `retry` | `value=nzo_id`, `password` | status | Retry failed job — **NOT IMPLEMENTED** |
| `retry_all` | | status | Retry all failed — **NOT IMPLEMENTED** |
| `cancel_pp` | `value=nzo_id` | status | Cancel post-processing — **NOT IMPLEMENTED** |

#### Downloader Control

| Mode | Parameters | Response | Description |
|------|-----------|----------|-------------|
| `pause` | | status | Pause downloader |
| `resume` | | status | Resume downloader |
| `pause_pp` | | 501 | Not implemented. gonzbd has no pause/resume control for post-processing independent of download pause; use `pause`/`resume` instead. Registered (not 404) for SABnzbd-API client compatibility. |
| `resume_pp` | | 501 | Not implemented. See `pause_pp`. |
| `disconnect` | | status | Force disconnect all NNTP |
| `speedlimit` | `value=bytes_or_perc` | status | Set speed limit (top-level alias for `config&name=speedlimit`; same handler). Plain integers are KiB/s. Saved as `bandwidth_max` with `bandwidth_perc` set to 100. Admin level. |

#### Status and Information

| Mode | Parameters | Response | Description |
|------|-----------|----------|-------------|
| `fullstatus` | `skip_dashboard` | Full status JSON | All queue, server, stats |
| `version` | | version string | The SABnzbd API generation gonzbd implements, as a constant (`sabnzbdAPIVersion` in `internal/api/router.go`), **not** gonzbd's own build version. Clients feature-gate on it: Sonarr and Radarr reject an unparseable string as "Unknown Version", and take a legacy `default_root_folder` path below 2.0. gonzbd's build version is reported by `about`, `status_overview` and `status&name=build_info`. |
| `auth` | | auth type | Validate API key |
| `warnings` | | warnings list | Recent warnings |
| `showlog` | | streaming text | Tail the log |
| `get_cats` | | categories list | All category names |
| `get_scripts` | | scripts list | All scripts in script_dir |
| `server_stats` | | per-server stats | Download counts per server |
| `gc_stats` | | memory stats | Garbage collector info |
| `status` + `name=unblock_server` | `value=server_id` | status | Re-enable blocked server |
| `status` + `name=delete_orphan` | `value=path` | status | Delete orphaned files |
| `status` + `name=add_orphan` | `value=path` | status | Re-queue orphaned job |
| `status_overview` | | General/System Info JSON | Aggregate snapshot for the `/status` UI page (gonzbd-only extension) |
| `status` + `name=test_connection` | `value=server_name` | connection test result | Ad-hoc NNTP dial test for one configured server (gonzbd-only extension) |
| `status` + `name=test_disk_speed` | | disk write-speed result | Write-speed test against the download directory (gonzbd-only extension) |
| `status` + `name=check_update` | | update-check result | Compare running version against latest GitHub release (gonzbd-only extension) |

#### History

| Mode | Parameters | Response | Description |
|------|-----------|----------|-------------|
| `history` | `start`, `limit`, `search`, `category`, `nzo_ids`, `failed_only` | history list | Get history entries. Each slot's `script_line` is the stored summary of the job's script run (§8.4); `script_log` is present and always empty, as SABnzbd's history list omits the log (use `history_script_log` to fetch it on demand). |
| `history_script_log` | `nzo_id` (or `value`) | status, nzo_id, script_log | Fetch the stored `script_log` for a single history entry on demand while `mode=history` keeps `script_log` empty. Requires `LevelAdmin` (the upload-only NZB key receives 403) (gonzbd-only extension). |
| `history` + `name=delete` | `value=nzo_id[,...]\|all\|failed\|completed`, `older_than_days`, `delete_files=1` | status, deleted, failed | Delete history entries. `older_than_days` (1–36500) restricts bulk deletes (`all`, `failed`, `completed`) to entries completed more than N days ago and returns 400 if invalid or combined with explicit `nzo_id` values; `delete_files=1` also removes downloaded files from disk. |
| `history` + `name=mark_as_completed` | `value=nzo_id` | status | Mark failed as completed |
| `history` + `name=retry` | `value=nzo_id`, `allow_unwanted=1` | status, nzo_id | Requeue a history entry. `allow_unwanted=1` approves the job's unwanted extensions, and needs the full API key (the NZB key gets 403); without it, a retry the unwanted-extension check refuses answers 409 with the reason. Each history slot carries `unwanted_ext` (0 none, 1 blocked, 2 approved). |

#### Configuration

| Mode | Parameters | Response | Description |
|------|-----------|----------|-------------|
| `get_config` | `section`, `keyword` | config value | Get one setting |
| `set_config` | `section`, `keyword`, `value` | config value | Set one setting |
| `set_config_default` | `keyword` | status | Reset to default — **NOT IMPLEMENTED** |
| `config` + `name=test_server` | server params | connection result | Test NNTP server |
| `config` + `name=speedlimit` | `value` | status | Speed limit. Saved as `bandwidth_max` with `bandwidth_perc` set to 100, so a restart keeps the same rate |
| `config` + `name=set_apikey` | | new_apikey | Regenerate API key — **NOT IMPLEMENTED** (400) |
| `config` + `name=set_nzbkey` | | new_nzbkey | Regenerate NZB key — **NOT IMPLEMENTED** (400) |
| `config` + `name=regenerate_certs` | | status | Create HTTPS certs — **NOT IMPLEMENTED** (400) |
| `config` + `name=create_backup` | | backup path | Backup config — **NOT IMPLEMENTED** (501) |
| `config` + `name=purge_log_files` | | status | Delete log files — **NOT IMPLEMENTED** (400) |

Only `speedlimit` and `test_server` are handled; every other `name=` value falls
to `modeConfig`'s default branch (`internal/api/config.go`).

#### Miscellaneous

| Mode | Parameters | Response | Description |
|------|-----------|----------|-------------|
| `watched_now` | | status | Trigger watched folder scan |
| `reset_quota` | | status | Reset bandwidth quota |
| `restart` | | status | Restart SABnzbd |
| `restart_repair` | | status | Restart with queue repair |
| `shutdown` | | status | Shut down |
| `browse` | `name=path` | file list | Browse filesystem |
| `eval_sort` | `job`, `sort_string`, `multipart_label` | result path | Test sorter — **NOT IMPLEMENTED** |
| `test_email` | | status | Send test email |
| `test_notif` | `service` | status | Test notification service |

### 10.5 Queue Response Schema

```json
{
  "queue": {
    "version": 1,
    "status": "Downloading",
    "paused": false,
    "pause_int": "0",
    "paused_all": false,
    "diskspace1": "50.00",
    "diskspace2": "50.00",
    "diskspace1_norm": "50.0 G",
    "diskspace2_norm": "50.0 G",
    "diskspacetotal1": "500.00",
    "diskspacetotal2": "500.00",
    "loadavg": "1.2",
    "speedlimit": "0",
    "speedlimit_abs": "",
    "have_warnings": "0",
    "finishaction": null,
    "quota": "0",
    "have_quota": false,
    "left_quota": "0",
    "cache_art": "0",
    "cache_size": "0 B",
    "cache_max": "500 M",
    "kbpersec": "5120.0",
    "speed": "5.0 MB/s",
    "timeleft": "0:04:06",
    "mbleft": "1234.5",
    "mb": "5678.9",
    "sizeleft": "1.2 GB",
    "size": "5.5 GB",
    "noofslots_total": 5,
    "noofslots": 5,
    "start": 0,
    "limit": 20,
    "finish": 120,
    "slots": [
      {
        "status": "Downloading",
        "index": 0,
        "password": "",
        "avg_age": "2h",
        "script": "None",
        "has_rating": false,
        "mb": "1234.5",
        "mbleft": "678.9",
        "mbmissing": "0.0",
        "size": "1.2 GB",
        "sizeleft": "678.9 MB",
        "filename": "My.Show.S01E01",
        "priority": "Normal",
        "cat": "tv",
        "eta": "0:05:00",
        "timeleft": "0:05:00",
        "percentage": "45",
        "nzo_id": "a1b2c3d47f8e2b09",
        "unpackopts": "7",
        "labels": []
      }
    ]
  }
}
```

GoNZBD's queue-level fields (`internal/api/queue.go`, `queueList`):

- `status` describes the whole queue, whatever the filters select. The first
  rule that applies wins: `Paused` while the global pause is on; `Downloading`
  while a job is downloading, or is waiting to download and not paused;
  `Paused` while a job is individually paused; otherwise `Idle` — an empty
  queue, or one holding only post-processing jobs.
- `slots` are in dispatch order — priority descending (Force, High, Normal,
  Low), then queue position — and a slot's `index` is its place in that
  order among the slots the `cat`, `status` and `search` filters select. It is the order the dispatcher grants jobs leases in, so raising a
  job's priority moves its slot. Each slot carries `in_flight_articles` (the
  downloader's live dispatched-and-unresolved article count for that job,
  including requests buffered in server work channels). A running `Fetching`
  job renders `status: "Paused"` under a global pause, and otherwise renders
  `status: "Queued"` (matching `status=Queued`, not
  `status=Downloading`/`Fetching`) when `in_flight_articles` is `0` — covering
  idle lease holders behind the lead job, jobs waiting on propagation delay or
  server backoff, and jobs draining final completions to disk.
- `mb`, `mbleft`, `size` and `sizeleft` total every slot the `cat`, `status`
  and `search` filters select, before `start` and `limit` cut the page.
- `speed` and `kbpersec` render one speed snapshot per request: `speed` in
  B/s, KB/s or MB/s with one decimal (binary units), `kbpersec` as KiB/s with
  one decimal. `timeleft` is `mbleft` over that speed as `h:mm:ss`, and
  `0:00:00` unless a job is actually downloading (not merely waiting to)
  and the speed is above 1 KiB/s. The `nzo_id=…&files=1` detail response reports that job's own `status` as well as its own `timeleft`.

---

## 11. History Database

### 11.1 Backend

SQLite. File: `history.db` in the admin directory.

### 11.2 Schema

The `history` table's DDL is maintained in
[`docs/post_processing_spec.md`](post_processing_spec.md) § 6.7, which is where
the post-processing pipeline that writes those rows is specified. It is not
repeated here: two copies of one `CREATE TABLE` is two things to update when a
column moves, and the copy nobody is looking at is the one that goes stale.

What belongs here rather than there is the PARITY story — which SABnzbd
columns GoNZBD does not carry, and why:

`report`, `series` and `duplicate_key` were carried here for parity with the
upstream Python schema and are gone. Nothing read them: each was written by the
INSERT and scanned back, and no other code in the tree referenced the field. The
annotation on `series` said "keep for migration", and Standing Design Rule 1
abolishes that migration — `history.Open` fails on an upstream file rather than
adopting it, so there is no upgrade for them to serve. (It fails in the
migration's own `CREATE TABLE history`, not in `refuseUnknownSchema`, which
compares goose versions and an upstream file records none.)

Its indexes are specified alongside it, in the same section.

### 11.3 History Entry Lifecycle

1. Created in PostProcessor on job start
2. Updated at each stage (stage_log accumulated)
3. Finalized with `status`, `completed` timestamp, `path` on success or failure
4. `script_log` stored as a BLOB (SABnzbd compresses it with zlib; GoNZBD stores it uncompressed), and `script_line` as text (§8.4)

### 11.4 Pruning

- History auto-purge: configurable `general.history_retention_days`
  (0 = keep forever)
- Failed jobs: separately configurable `general.history_failed_retention_days`
  (0 = keep forever), so a failure can outlive a success
- Deleting an entry releases what it owns: its `admin/nzb/<name>.gz` backup,
  and, for a FAILED entry, the `job_files` and `written_articles` rows it kept
  for a retry. A pruned job can no longer be retried.
- The sweep runs at startup and after each job finalizes. Both thresholds at
  0 makes it a no-op.
- No VACUUM runs on startup or after a prune: SQLite reuses the pages a
  deletion frees for later writes without one, and a VACUUM needs the whole
  file to itself, costs disk and time proportional to database size, and
  used to turn a transient failure into a fatal `Open` error on every daemon
  start.

The names differ from SABnzbd's `history_retention_option` /
`history_retention_number`, and so does the model: upstream selects among
`all` / `number-*` / `days-*` / `all-*` modes, applies them to completed jobs
only, and offers an archive-instead-of-delete variant. gonzbd keeps two day
thresholds split by outcome. The upstream keys are still emitted in the
`mode=get_config` misc section for client compatibility, but are not read.

---

---

## 12. Directory Scanner

### 12.1 Purpose

Watches a configured directory for NZB files and automatically adds them to the queue.

### 12.2 Accepted Formats

| Extension | Handling |
|-----------|---------|
| `.nzb` | Direct add |
| `.nzb.gz` | Decompress, then add |
| `.nzb.bz2` | Decompress, then add |
| `.zip` | Extract NZB from archive, then add |

### 12.3 Deduplication State

Per file, tracked in memory only (GoNZBD; SABnzbd persisted this to
`watched_data2.sab`). GoNZBD's `FileState` records only:
- `size`: File size in bytes
- `mtime`: Modification timestamp

(SABnzbd additionally tracked `inode` and `ctime`; GoNZBD's stability check
needs only size + mtime.) Not persisting this across a restart costs at most
one extra scan interval before a file that was mid-transfer at restart time
is considered stable again — internal/dirscanner/state.go's doc comment has
the full reasoning.

A file is "stable" (ready to process) when its size and mtime haven't changed between two consecutive scans.

### 12.4 Category/Priority Inference

If the watched folder has subdirectories matching category names (case-insensitive), files placed in those subdirectories inherit that category's settings.

### 12.5 Scan Interval

Default: **5 seconds** (`dirscan_speed`). Uses asyncio for non-blocking directory traversal.

---

## 13. Scheduler

### 13.1 Supported Actions

| Action | Arguments | Description |
|--------|-----------|-------------|
| `resume` | | Resume downloader |
| `pause` | | Pause downloader |
| `pause_all` | | Pause all (download + post-proc) |
| `shutdown` | | Shut down the program |
| `restart` | | Restart the program |
| `pause_post` | | Pause post-processor |
| `resume_post` | | Resume post-processor |
| `speedlimit` | `<value>` | Set speed limit (bytes or %) |
| `enable_server` | `<server_id>` | Re-enable a disabled server |
| `disable_server` | `<server_id>` | Disable a server |
| `scan_folder` | | Trigger watched folder scan |
| `create_backup` | | Backup config to zip |
| `remove_failed` | | Delete failed history entries |
| `remove_completed` | | Delete completed history entries |
| `enable_quota` | | Enable bandwidth quota |
| `disable_quota` | | Disable bandwidth quota |

### 13.2 Schedule Format

Each schedule entry has:
- `enabled`: bool
- `minute`: `0-59` or `*`
- `hour`: `0-23` or `*`
- `dayofweek`: `1-7` (Monday=1) or `*`
- `action`: action name (see table above)
- `arguments`: string (action-specific)

Schedules run via a cron-like mechanism. Evaluation is minute-granularity.

### 13.3 Server Resume Planning

After a server penalty, the scheduler posts a single-fire event at `now + penalty_minutes` to call `plan_server(server_id, 0)` — clearing the penalty and re-enabling the server.

---

## 14. Notifications

### 14.1 Notification Events

| Event key | Trigger |
|-----------|---------|
| `startup` | Program start or shutdown |
| `pause_resume` | Downloader paused or resumed |
| `download` | NZB added to queue |
| `pp` | Post-processing started for a job |
| `complete` | Job completed successfully |
| `failed` | Job failed post-processing |
| `warning` | Warning logged |
| `error` | Error logged |
| `disk_full` | Disk space too low |
| `quota` | Bandwidth quota reached |
| `queue_done` | Queue empty |
| `new_login` | New web UI login |
| `other` | Miscellaneous |

Each notification service can be configured to receive any subset of event types.

### 14.2 Notification Services

| Service | Platform | Config Section |
|---------|----------|---------------|
| Windows Toast | Windows | `ntpr_wintray` |
| D-Bus (notify2) | Linux | `ntpr_dbus` |
| Apprise | All | `ntpr_apprise` (URL-based config) |
| Pushover | All | `ntpr_pushover` |
| Prowl | iOS | `ntpr_prowl` |
| Pushbullet | All | `ntpr_pushbullet` |
| Custom script | All | `ntpr_script` |
| Email | All | `email_*` settings |

**Apprise**: Single URL encodes service + credentials (e.g., `discord://token/channel_id`). Supports 100+ services. Go equivalent: use an Apprise HTTP gateway or individual service clients.

### 14.3 Email Notifications

- **SMTP**: plain or STARTTLS (`cfg.email_server`, port 25 or 587)
- **SMTP_SSL**: TLS from connect (port 465)
- **Auth**: Username + password (optional)
- **Templates**: Per-notification-type (uses Cheetah; rewrite as Go templates)
- **Events**: Completion, failure, warnings, disk full, quota

---

## 15. Bandwidth Metering and Quotas

### 15.1 Real-Time Speed

- Current BPS computed as rolling average of recent N-second window
- Displayed in queue status as `kbpersec` and formatted `speed`

### 15.2 Speed Limiting

- `bandwidth_max`: Absolute ceiling in bytes/sec (or `"10M"` notation: k/m/g suffixes)
- `bandwidth_perc`: Percentage of `bandwidth_max` to actually use (1-100)
- Effective limit: `bandwidth_max * bandwidth_perc / 100`
- Applied by throttling the rate at which articles are dispatched to connections
- Scheduler can change `speedlimit` at scheduled times

### 15.3 Bandwidth Quota

| Setting | Description |
|---------|-------------|
| `quota_size` | Total quota (bytes, with k/m/g suffix) |
| `quota_period` | Period: `d` (day), `w` (week), `m` (month) |
| `quota_day` | Day of week/month quota resets (0=Monday for week; 1-28 for month) |
| `quota_resume_time` | Time of day quota resets (HH:MM) |

When quota is reached:
1. Downloader paused
2. Notification sent (`quota` event)
3. Auto-resume at quota reset time via scheduler

### 15.4 Statistics Tracking

Per-server cumulative download stats stored in `bpsmeter.json` (GoNZBD; SABnzbd used `bpsmeter.sab`):
- `bytes_today`, `bytes_this_week`, `bytes_this_month`, `bytes_total`
- Broken down per server by server ID

---

## 16. Data Formats and Types

### 16.1 NZB XML Format

NZB files conform to the NZB specification (DTD at `http://www.newzbin.com/DTD/nzb/`):

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE nzb PUBLIC "-//newzBin//DTD NZB 1.1//EN"
  "http://www.newzbin.com/DTD/nzb/nzb-1.1.dtd">
<nzb xmlns="http://www.newzbin.com/DTD/2003/nzb">
  <head>
    <meta type="title">My Show S01E01</meta>
    <meta type="password">secret</meta>
    <meta type="category">TV</meta>
    <meta type="tag">HDTV</meta>
  </head>
  <file poster="poster@example.com" date="1234567890"
        subject="My.Show.S01E01.HDTV.x264 [1/25] yEnc (1/50)">
    <groups>
      <group>alt.binaries.hdtv</group>
    </groups>
    <segments>
      <segment bytes="760000" number="1">
        unique-article-id@news.example.com
      </segment>
      ...
    </segments>
  </file>
  ...
</nzb>
```

Key parsing:
- `<meta type="password">`: Job password for RAR extraction
- `<meta type="category">`: Override category
- `<file subject>`: Parse part number `[X/Y]` and segment info
- `<segment number>` + `bytes`: Segment ordering and size
- `<group>`: Newsgroup(s) to fetch from

### 16.2 Internal ID Format

Job IDs (`nzo_id`): GoNZBD uses a bare 16-character lowercase hex string —
8 random bytes hex-encoded, no prefix (e.g. `a1b2c3d47f8e2b09`). See
`internal/job/job.go` `NewJobID`. (SABnzbd used `SABnzbd_nzo_<8 alnum>`,
e.g. `SABnzbd_nzo_a1b2c3d4`; GoNZBD drops the prefix.)

File IDs: GoNZBD does not expose a per-file `nzf_id` (the `delete_nzf` API
action is not implemented). SABnzbd used `SABnzbd_nzf_<8 alnum>`.

### 16.3 Size Notation

Human-readable sizes use binary prefixes (IEC): B, KB (1024), MB, GB, TB.
API inputs accept: `"500M"`, `"2G"`, `"1024K"` (case-insensitive).

### 16.4 Admin Files (State Persistence)

These are the GoNZBD admin files (the SABnzbd originals are noted for reference).

| File (GoNZBD) | Contents | Format | SABnzbd original |
|------|----------|--------|------------------|
| `history.db` + `queue/manifests/<id>.json.gz` | Download queue state, the per-article record of written articles, and immutable job manifests | SQLite + gzipped JSON | `queue10.sab` (pickle+gzip) |
| _(none — in-memory only)_ | Post-processing queue | not persisted | `postproc2.sab` |
| _(none — in-memory only)_ | Dir scanner state | not persisted | `watched_data2.sab` (pickle+gzip) |
| `bpsmeter.json` | Bandwidth statistics | JSON | `bpsmeter.sab` (pickle+gzip) |
| `history.db` | Completed job history | SQLite (goose migrations) | `history1.db` |
| `gonzbd.yaml` | Configuration | YAML | `sabnzbd.ini` (INI/configobj) |
| `gonzbd.lock` | Single-instance lock | lockfile | `zc.lockfile` |

---

## 17. Security

### 17.1 API Authentication

- **API key**: 16-character random alphanumeric string, generated on first run
- **NZB key**: Separate key allowing NZB uploads without full API access
- Keys stored in `gonzbd.yaml` in plaintext (protect file permissions)
- Regeneration: POST to `api?mode=config&name=set_apikey`

### 17.2 Web UI Authentication

- **No password**: Authentication is handled upstream (reverse proxy). No username/password configurations exist.
- **Session cookie**: `gonzbd_apikey` is issued only to trusted request sources — see §17.4. Untrusted clients still receive the SPA, but no cookie, and must authenticate with the real `api_key`.
- **HTTPS**: Self-signed cert generated when `https_port > 0` is configured.

### 17.3 NNTP Password Handling

- Stored in config as plaintext (protected by file permissions)
- NOT transmitted in log output (masked as `****`)

### 17.4 Access Control

- **Trusted sources**: Loopback (`127.0.0.1`/`::1`) is always trusted; this is the default and only trusted source. `general.local_ranges` (CIDRs or bare IPs) explicitly extends trust to additional ranges (e.g. a reverse proxy's IP, a Docker bridge, or a LAN) — there is no implicit RFC 1918 trust. The `gonzbd_apikey` session cookie is only issued to, and only accepted from, trusted sources; this is enforced independently at both issuance (`GET /`) and acceptance (every API request), so a leaked or forged cookie cannot be replayed from an untrusted address.
- **Forwarding headers (`X-Forwarded-For`, `Forwarded`, `X-Real-IP`)**: Consulted only after the direct peer already qualifies as trusted — a public client cannot spoof trust by appending a forged header, since its own peer IP fails the check first. When `general.verify_xff_header = true`, every hop in the single header named by `general.trusted_forward_header` (default `x-forwarded-for`) must also be trusted; the other two headers are not consulted at all, even if present — an explicit choice, not "whichever is present," because a proxy that reliably manages one header may pass another through from the client untouched, and auto-selecting by presence would let a client inject a forged value into the unmanaged header and have it silently win (mirrors nginx's `real_ip_header` directive). When `verify_xff_header` is `false` (the default), a request with **no** forwarding header trusts the peer alone; a request from a **loopback** peer where **any** of these three headers **is** present fails closed instead of trusting the peer, since the header's presence signals a same-host proxy may be interposed and a loopback peer address proves nothing about the real client — this closes the reverse-proxy-on-loopback gap where every proxied request otherwise arrives with `RemoteAddr = 127.0.0.1` (issue #94). A non-loopback peer within `local_ranges` is trusted in that case without inspecting the headers, so listing a proxy there with `verify_xff_header: false` trusts every client it forwards. Each of these three headers, when sent on several lines, is read as one comma-separated list of all of them, in order, both for whether it is present and, for the selected header, for its hops (issue #1052): some proxies (HAProxy's `option forwardfor`) add their own line rather than appending to the client's, so reading only the first line would verify the client's forged hop and miss the proxy's, and an empty first line would hide the header entirely. `X-Real-IP` carries one address, so with `verify_xff_header = true` and `trusted_forward_header` set to `x-real-ip`, one sent on several lines is unparseable and the request is refused. Request scheme derivation is unified in `config.RequestScheme` for both the same-origin check and the session cookie's `Secure` flag: when the request source is trusted, it reads all lines of `X-Forwarded-Proto`, `X-Forwarded-Scheme`, and `Forwarded` `proto=`, and ignores those headers otherwise (issue #1063).
- **API-key/NZB-key auth**: Unaffected by the above; works from any address.

### 17.5 Certificate Generation

Self-signed TLS certificates generated via `cryptography` library:
- 4096-bit RSA key
- `CN=sabnzbd`
- `subjectAltName=IP:127.0.0.1,DNS:localhost`
- Valid for 5 years
- Stored in admin directory

---

## 18. Suggested Agents for Spec Refinement

The following specialized agents or skills would produce a more accurate and complete specification for Go reimplementation:

### 18.1 Protocol Verification Agent

**Purpose**: Cross-reference the NNTP implementation against RFC 3977 (NNTP), RFC 4643 (AUTHINFO), and RFC 5536 (Article Format) to identify:
- Any RFC-compliant behaviors that the spec above missed
- Non-standard extensions (XOVER, HDR, etc.) that some servers support
- Edge cases in pipelining that the Go implementation must handle

**Skill to use**: `general-purpose` agent with web search + code grep  
**Query**: "Compare sabnzbd/newswrapper.py NNTP handling against RFC 3977 section by section"

### 18.2 Test Behavior Extractor Agent

**Purpose**: Read all tests in `tests/` to extract behavioral requirements that aren't obvious from the production code. Tests encode edge cases, known bugs, and regression scenarios.

**Files to focus on**: `test_newswrapper.py`, `test_nzbqueue.py`, `test_decoder.py`, `test_assembler.py`, `test_postproc.py`, `test_sorting.py`, `test_api_and_interface.py`

**Skill to use**: `feature-dev:code-explorer` agent  
**Output**: List of "the code must behave X in situation Y" requirements per subsystem

### 18.3 yEnc Specification Agent

**Purpose**: Produce a complete yEnc format spec including all edge cases (escape sequences, multi-part, CRC handling, malformed data tolerance). The current spec covers the happy path only.

**Skill to use**: `general-purpose` with `WebSearch` for the yEnc specification document + code analysis of `sabnzbd/decoder.py`

### 18.4 API Surface Completeness Agent

**Purpose**: Systematically enumerate every API parameter, response field, and edge case by:
1. Reading `sabnzbd/api.py` completely (it's large)
2. Reading the Glitter UI JavaScript (`interfaces/Glitter/static/`) to see how the UI calls the API — the UI reveals response fields the API spec doesn't document

**Skill to use**: `feature-dev:code-explorer`  
**Output**: Complete API reference with all request parameters and response field schemas

### 18.5 Integration Test Scenario Agent

**Purpose**: The functional tests (`test_functional_*.py`) exercise end-to-end scenarios including downloads, post-processing, sorting, and API calls. Extract all test scenarios as requirements — these represent the "must work" acceptance criteria for the reimplementation.

**Skill to use**: `pr-review-toolkit:pr-test-analyzer`  
**Framing**: "Treat this as if the functional tests are the acceptance tests for a Go reimplementation. Document every scenario as a requirement."

### 18.6 Performance Requirements Agent

**Purpose**: The Python code has several explicit performance choices (256 KB buffers, 2 pipelined requests, 500 MB cache, 12-item assembler queue). A Go reimplementation may differ, but the agent should:
- Extract all explicit tuning constants with their rationale
- Profile which subsystems are throughput-critical vs. latency-sensitive
- Recommend Go concurrency patterns for each

**Skill to use**: `python-development:python-performance-optimization` + `golang-performance`

### 18.7 sabctools Interface Agent

**Purpose**: `sabctools` is a C++ extension that SABnzbd relies on for yEnc decoding, CRC32, and SSL buffer handling. The Go reimplementation must match its behavior exactly. This agent should:
- Locate the `sabctools` source (likely at `github.com/sabnzbd/sabctools`)
- Document every function's inputs, outputs, and error behavior
- Flag any behavior that's non-obvious from Python (e.g., how it handles partial yEnc lines, malformed CRCs)

**Skill to use**: `general-purpose` with GitHub access + `WebFetch`

### 18.8 Sorting / guessit Behavior Agent

**Purpose**: `guessit` is a Python library that parses media filenames into structured metadata (title, season, episode, year, quality, etc.). The sorting subsystem depends heavily on it. The Go reimplementation needs either:
- A Go equivalent library (e.g., `github.com/nicholasgasior/gsfmt` or custom)
- A subprocess call to guessit
- A reimplementation of the relevant parsing rules

**Skill to use**: `general-purpose` with web search for Go media filename parsers + `guessit` documentation

### 18.9 Migration Compatibility Agent

**Purpose**: Real users will migrate from SABnzbd (Python) to the Go reimplementation. This agent should:
- Document exactly what needs to be migrated: queue format, history DB, config INI, bpsmeter stats
- Propose migration strategies (converter tool, compatible formats)
- Identify what can be kept as-is (SQLite history) vs. must be converted (pickle files)

**Skill to use**: `python-development:python-design-patterns` + `golang-design-patterns`

---

*Spec generated from SABnzbd source at commit `6ff8aa7ce` (v5.0.0RC3 branch `develop`). All line-number references are approximate; verify against current source.*
