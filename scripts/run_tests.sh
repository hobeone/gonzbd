#!/bin/bash
# run_tests.sh - Comprehensive test suite for gonzbd
# Includes Go static analysis, linters, unit tests (-race), Go integration tests,
# the crash-consistency suite, Svelte UI checks/tests, parallel mutation tests,
# and Playwright E2E tests (skippable via SKIP_E2E=1 / SKIP_PLAYWRIGHT=1 / SKIP_UITEST=1).

set -e # Exit on first error

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[0;33m'
NC='\033[0m' # No Color

echo "===================================================="
echo "Starting Full Test Suite: gonzbd"
echo "===================================================="

# Check prerequisites
echo -e "\nChecking prerequisites..."
MISSING=0

echo "Required tools:"
for cmd in go bun golangci-lint govulncheck shellcheck actionlint hadolint par2 unrar 7z; do
    if cmd_path=$(command -v "$cmd" 2>/dev/null); then
        echo "  - $cmd: $cmd_path"
    else
        echo -e "${RED}ERROR: Required tool '$cmd' is missing from PATH.${NC}" >&2
        MISSING=1
    fi
done

if [ ! -d "ui" ]; then
    echo -e "${RED}ERROR: Required directory 'ui/' is missing.${NC}" >&2
    MISSING=1
fi

if [ "$MISSING" -ne 0 ]; then
    echo -e "${RED}Prerequisites check failed. Aborting test suite.${NC}" >&2
    exit 1
fi
echo -e "${GREEN}✓ All prerequisites met${NC}"

# 0. UI Validation & Build
echo -e "\n[0/7] Checking and Building UI..."
(
    cd ui
    # Install exactly what bun.lock records so the check, build and tests run
    # against the locked versions. Fails if bun.lock is out of date.
    echo "Installing locked UI dependencies..."
    bun install --frozen-lockfile
    bun prune
    echo "Running UI Checks (types, unused, lint, format)..."
    bun run check
    echo "Building UI..."
    bun run build
)
echo -e "${GREEN}✓ UI Checks & Build Passed${NC}"

# 1. Static Analysis & Linters
echo -e "\n[1/7] Running Static Analysis & Linters..."
echo "Running go vet..."
go vet ./...

# The same vet again, with the three build tags this repo defines
# (integration, uitest, crash). Two things to know about it:
#
# It is a SUPERSET of `go vet ./...` above, not a complement. Build tags are
# additive and nothing here carries a negative constraint (`git grep -c
# '^//go:build.*!\(integration\|uitest\|crash\)' -- '*.go'` prints nothing
# and exits 1, which is how git grep reports no match -- do not run it under
# `set -e`), so this pass analyses every package the plain pass does.
# The plain pass is kept anyway, deliberately: it runs first, so an untagged
# problem is reported on its own before a broken tagged file can fail a whole
# package and hide it. Measured cost of keeping it, on a cold cache: 6.9 s for
# the plain pass and 2.2 s for this one after it, against 6.9 s for this one
# alone -- so the duplication is ~2.2 s, not a second full pass.
#
# What it covers, exactly: files carrying one of those three tags, built for
# the HOST GOOS/GOARCH. It says nothing about files behind an OS constraint
# (e.g. `//go:build linux` in internal/cmdutil/sandbox_linux.go) -- those
# for other platforms are simply skipped on this host. GoNZBD is POSIX-only
# (see AGENTS.md), so this script does not need a foreign-GOOS pass; run
# `GOOS=darwin go vet ./...` / `GOOS=freebsd go vet ./...` by hand when a
# change touches an OS-constrained file.
#
# Why it is needed at all: the tagged suites below are each path-scoped (step 3
# to ./test/integration/... and ./internal/par2/..., step 4 to ./test/crash/,
# step 6 to ./test/uitest/...), so nothing else in this script would otherwise
# compile a tagged file outside its own path -- e.g. a build-tagged file added
# under internal/ that no path-scoped step happens to cover. That is the gap
# that let internal/app/integration_test.go sit uncompilable for six weeks
# (#475). Step 4 below also compiles test/crash/ as a side effect of running
# it, so this pass is redundant for that one tag specifically -- kept anyway
# because it is one flag away from the other two and confirms compilation
# before step 2's ~100s race run, rather than after it.
#
# -tags=e2e is absent on purpose: test/e2e carries no build constraint at all
# and is gated at runtime by E2E_CONFIG. See test/e2e/e2e_test.go's package doc.
echo "Running go vet over build-tagged files..."
go vet -tags=integration,uitest,crash ./...

echo "Running golangci-lint..."
golangci-lint run ./...

echo "Running shellcheck..."
# Discover tracked .sh files via git ls-files (excluding scripts/lib/*.sh,
# which shellcheck -x -P scripts checks in the context of the scripts that
# source them) plus extensionless shell scripts.
mapfile -d '' SHELLCHECK_FILES < <(git ls-files -z -- '*.sh' ':!scripts/lib/*.sh')
shellcheck -x -P scripts "${SHELLCHECK_FILES[@]}" scripts/docker-build

echo "Running actionlint..."
actionlint

echo "Running hadolint..."
hadolint Dockerfile

echo "Running Test Double Guard Check..."
go run scripts/check_test_doubles/main.go --all

# govulncheck and bun audit statuses are captured rather than left to `set -e`,
# and reported at the very end.
#
# govulncheck exits non-zero for any finding (including one in the Go standard
# library that is fixed only by upgrading the toolchain); under `set -e` that
# used to abort the script here before steps 2-6 ran. bun audit exits non-zero
# for findings at or above --audit-level (or on a registry/network error).
# Capturing both ensures an audit failure cannot hide the test results; the
# script still exits non-zero at the end after reporting everything.
echo "Running govulncheck..."
VULN_STATUS=0
govulncheck ./... || VULN_STATUS=$?
if [ "$VULN_STATUS" -ne 0 ]; then
    echo -e "${RED}✗ govulncheck failed (findings or error, status $VULN_STATUS) - continuing so the tests still run${NC}"
fi
echo "Running bun audit..."
UI_AUDIT_STATUS=0
(cd ui && bun audit --audit-level=high) || UI_AUDIT_STATUS=$?
if [ "$UI_AUDIT_STATUS" -ne 0 ]; then
    echo -e "${RED}✗ bun audit failed (findings or registry error, status $UI_AUDIT_STATUS) - continuing so the tests still run${NC}"
fi
if [ "$VULN_STATUS" -eq 0 ] && [ "$UI_AUDIT_STATUS" -eq 0 ]; then
    echo -e "${GREEN}✓ Static Analysis & Linters Passed${NC}"
else
    echo -e "${YELLOW}! Static Analysis & Linters completed with audit failures (reported at end)${NC}"
fi

# 2. Go Unit Tests (with Race Detector)
echo -e "\n[2/7] Running Go Unit Tests (with race detector)..."
go test -race -p 32 ./...
echo -e "${GREEN}✓ Go Unit Tests Passed${NC}"

# Go Test Alignment Check (unexported helpers coverage check).
# Scoped to changed files (git-diff mode) and gated at --min-complexity=8 so
# only substantive untested helpers block the build; trivial one-liners are
# reported for triage via `--all` but do not fail CI. Run
# `go run scripts/check_test_alignment/main.go --all --min-complexity=N` to
# survey the wider backlog.
echo -e "\nRunning Go Test Alignment Check..."
go run scripts/check_test_alignment/main.go --min-complexity=8
echo -e "${GREEN}✓ Go Test Alignment Check Passed${NC}"

# Go Test Coverage Check
echo -e "\nRunning Go Test Coverage Check..."
go run scripts/check_coverage/main.go
echo -e "${GREEN}✓ Go Test Coverage Check Passed${NC}"

# Mutex-held-during-I/O Check (see docs/go-standards.md).
echo -e "\nRunning Mutex-held-during-I/O Check..."
go run scripts/check_lock_io/main.go
echo -e "${GREEN}✓ Mutex-held-during-I/O Check Passed${NC}"

# The three whole-repository checks (alongside check_test_doubles above). Unlike
# the diff-scoped checks they are NOT scoped to the diff, because what they
# examine is invisible to every other gate here: comments and Markdown are
# neither compiled nor executed, so a duplicated comment block that
# authoritatively describes the wrong declaration, or an audit snapshot that
# does not admit it is frozen, passes vet, lint and the whole test suite.
# Both found a real defect on their first run.
echo -e "\nRunning Duplicated-Comment Check..."
go run ./scripts/check_dup_comments
echo -e "${GREEN}✓ Duplicated-Comment Check Passed${NC}"

echo -e "\nRunning Review-Banner Check..."
go run ./scripts/check_review_banner
echo -e "${GREEN}✓ Review-Banner Check Passed${NC}"

# Mutation Specs Check: verifies that all mutation specs belonging to THIS
# checkout compile against the codebase, match valid anchors, and kill all
# mutations.
#
# Discovery goes through git, not `find`, because a spec is only meaningful
# against the tree it was written for. `scripts/mutate` takes its root from
# `git rev-parse --show-toplevel` in the CWD (scripts/mutate/main.go, repoRoot),
# so a spec found under a nested checkout is read from there and then resolved
# and mutated HERE -- against a different branch's source. `find` walks the
# filesystem and knows nothing about git, so it descended into the sibling
# worktrees under `.claude/` (ignored by .gitignore) and ran their specs against
# this tree; that surfaced as `ANCHOR -- anchor matched no site`, and would have
# produced a bogus KILLED/LIVED verdict instead had the anchor text happened to
# exist in both branches. `git ls-files` cannot leave the current worktree.
#
# `--others --exclude-standard` keeps a newly written, not-yet-staged spec in
# scope: tracked-only discovery would silently skip the spec you just wrote,
# which is the failure mode this check exists to prevent.
#
# To minimize wall-clock time, specs are executed in parallel across isolated
# detached Git worktrees. Each worktree is created from an ephemeral snapshot
# commit of the full working tree (staged, unstaged, untracked, and deleted
# files via a temporary git index), giving complete filesystem isolation without
# touching the real index or stash. `ui/dist` is copied into each worktree to
# satisfy `//go:embed all:dist` (which rejects symlinks).
echo -e "\nRunning Mutation Specs Check..."
REPO_ROOT=$(pwd)

# Prune any stale mutation worktrees left over from previously hard-killed runs.
TMP_DIR="${TMPDIR:-/tmp}"
while IFS= read -r line; do
    case "$line" in
        worktree\ *)
            wt_path="${line#worktree }"
            case "$wt_path" in
                "$TMP_DIR"/gonzbd-mutate-wt.*)
                    base_dir="${wt_path%/wt-*}"
                    if [ -f "$base_dir/owner.pid" ]; then
                        owner_pid=$(cat "$base_dir/owner.pid" 2>/dev/null || true)
                        if [ -n "$owner_pid" ] && kill -0 "$owner_pid" 2>/dev/null; then
                            continue
                        fi
                    fi
                    git worktree remove --force "$wt_path" >/dev/null 2>&1 || true
                    ;;
            esac
            ;;
    esac
done < <(git worktree list --porcelain)
git worktree prune >/dev/null 2>&1 || true

MUTATE_BIN=$(mktemp -t gonzbd-mutate.XXXXXX)
WORKTREE_BASE=""
SNAP_INDEX=""
PIDS=()

cleanup_mutate() {
    # Terminate worker process groups if still running
    if [ "${#PIDS[@]}" -gt 0 ]; then
        for p in "${PIDS[@]}"; do
            kill -TERM -- "-$p" 2>/dev/null || true
        done
        for p in "${PIDS[@]}"; do
            wait "$p" 2>/dev/null || true
        done
        PIDS=()
    fi
    if [ -n "$SNAP_INDEX" ] && [ -f "$SNAP_INDEX" ]; then
        rm -f "$SNAP_INDEX"
    fi
    if [ -n "$MUTATE_BIN" ] && [ -f "$MUTATE_BIN" ]; then
        rm -f "$MUTATE_BIN"
    fi
    if [ -n "$WORKTREE_BASE" ] && [ -d "$WORKTREE_BASE" ]; then
        for wt in "$WORKTREE_BASE"/wt-*; do
            [ -e "$wt" ] || continue
            git worktree remove --force "$wt" >/dev/null 2>&1 || true
        done
        rm -rf "$WORKTREE_BASE"
        git worktree prune >/dev/null 2>&1 || true
    fi
}
trap cleanup_mutate EXIT
trap 'cleanup_mutate; exit 130' INT
trap 'cleanup_mutate; exit 143' TERM

go build -o "$MUTATE_BIN" ./scripts/mutate

# Anchor check: resolves every spec's anchors against the current source
# without compiling, running a test, or writing anything, so a stale or
# ambiguous anchor fails here in a file scan rather than minutes into the
# parallel mutation run below.
echo -e "\nRunning Mutation Anchor Check (--check-all)..."
if ! "$MUTATE_BIN" --check-all; then
    echo -e "${RED}ERROR: one or more mutation spec anchors do not resolve to exactly one site.${NC}" >&2
    cleanup_mutate
    trap - EXIT INT TERM
    exit 1
fi
echo -e "${GREEN}✓ Mutation Anchor Check Passed${NC}"

mapfile -t SPECS < <(git ls-files --cached --others --exclude-standard -- '*testdata/*.spec' | sort -u)
# MUTATE_SINCE=<ref> narrows the sweep to the specs `mutate -affected` selects
# for a diff against <ref> (see its usage text for the rule). It is a fast loop
# for iterating, not the gate: the selection cannot see a test that reads a .go
# file outside its own package by a path built at runtime, so the full sweep
# stays the check before a merge.
TOTAL_SPECS=${#SPECS[@]}
SWEEP_SCOPE="All"
SWEEP_COLOR="$GREEN"
SWEEP_NOTE=""
if [ -n "${MUTATE_SINCE:-}" ]; then
    if ! AFFECTED=$("$MUTATE_BIN" -affected "$MUTATE_SINCE"); then
        echo -e "${RED}ERROR: could not select specs for MUTATE_SINCE='$MUTATE_SINCE'.${NC}" >&2
        cleanup_mutate
        trap - EXIT INT TERM
        exit 1
    fi
    mapfile -t SPECS < <(printf '%s\n' "$AFFECTED" | sed '/^$/d')
    SWEEP_SCOPE="Selected"
    SWEEP_COLOR="$YELLOW"
    SWEEP_NOTE=" - MUTATE_SINCE=$MUTATE_SINCE: ${#SPECS[@]} of $TOTAL_SPECS specs, a fast loop and not the gate"
    echo -e "${SWEEP_COLOR}${SWEEP_NOTE# - }${NC}"
fi
NUM_SPECS=${#SPECS[@]}

if [ "$NUM_SPECS" -eq 0 ]; then
    echo "No mutation specs found."
    cleanup_mutate
    trap - EXIT INT TERM
    echo -e "${SWEEP_COLOR}✓ No Mutation Specs Found${SWEEP_NOTE}${NC}"
else
    NUM_CPUS=$(nproc 2>/dev/null || echo 4)
    if [ -n "${MUTATE_PARALLEL_WORKERS:-}" ]; then
        if ! [[ "$MUTATE_PARALLEL_WORKERS" =~ ^[0-9]+$ ]] || [ "$MUTATE_PARALLEL_WORKERS" -lt 1 ]; then
            echo -e "${RED}ERROR: MUTATE_PARALLEL_WORKERS must be a positive integer, got '$MUTATE_PARALLEL_WORKERS'${NC}" >&2
            exit 1
        fi
        WORKERS="$MUTATE_PARALLEL_WORKERS"
    else
        if [ "$NUM_CPUS" -ge 4 ]; then
            WORKERS=$(( NUM_CPUS * 3 / 4 ))
            if [ "$WORKERS" -gt 16 ]; then WORKERS=16; fi
            if [ "$WORKERS" -lt 4 ]; then WORKERS=4; fi
        else
            WORKERS="$NUM_CPUS"
        fi
    fi

    # Concurrency tuning:
    # WORKERS specifies the number of parallel git worktree workers (each running scripts/mutate).
    # WORKER_PROCS sets GOMAXPROCS for each worker process.
    # Below 24 CPUs, keep total concurrency strictly within physical cores (workers * procs <= nproc)
    # by assigning WORKER_PROCS=1 (workers <= nproc * 3/4 <= nproc).
    # On 24-core hosts or larger, WORKERS is capped at 16 with WORKER_PROCS=2 (32 threads, 1.33x oversubscription).
    # Flake-free execution was measured on a 24-core host across all 222 mutation specs (952 mutations) with
    # zero flakes, zero timeouts, and 100% kill rate.
    if [ -n "${MUTATE_GOMAXPROCS:-}" ]; then
        if ! [[ "$MUTATE_GOMAXPROCS" =~ ^[0-9]+$ ]] || [ "$MUTATE_GOMAXPROCS" -lt 1 ]; then
            echo -e "${RED}ERROR: MUTATE_GOMAXPROCS must be a positive integer, got '$MUTATE_GOMAXPROCS'${NC}" >&2
            exit 1
        fi
        WORKER_PROCS="$MUTATE_GOMAXPROCS"
    else
        WORKER_PROCS=$(( NUM_CPUS >= 24 ? 2 : 1 ))
    fi

    # TEST_PARALLEL (-parallel flag to scripts/mutate) controls go test in-process subtest parallelism
    # independent of OS threads (GOMAXPROCS).
    # Default to NUM_CPUS (bounded to [4, 32]). Measured on a 24-core host: archive_peek.spec [1/7]
    # (waiting-heavy app test) completed in 16.4s with TEST_PARALLEL=24 versus 31.6s with TEST_PARALLEL=4
    # (48% wall-clock reduction), confirming that waiting-heavy subtests under t.Parallel() benefit
    # from matching -parallel to host core count.
    DEFAULT_TEST_PARALLEL="$NUM_CPUS"
    if [ "$DEFAULT_TEST_PARALLEL" -lt 4 ]; then DEFAULT_TEST_PARALLEL=4; fi
    if [ "$DEFAULT_TEST_PARALLEL" -gt 32 ]; then DEFAULT_TEST_PARALLEL=32; fi
    TEST_PARALLEL="${MUTATE_TEST_PARALLEL:-$DEFAULT_TEST_PARALLEL}"
    if ! [[ "$TEST_PARALLEL" =~ ^[0-9]+$ ]] || [ "$TEST_PARALLEL" -lt 1 ]; then
        echo -e "${RED}ERROR: MUTATE_TEST_PARALLEL must be a positive integer, got '$TEST_PARALLEL'${NC}" >&2
        exit 1
    fi

    # mutate has its own -gcflags default. MUTATE_GCFLAGS replaces it when set,
    # and set but empty passes nothing.
    MUTATE_GCFLAGS_ARGS=()
    if [ -n "${MUTATE_GCFLAGS+x}" ]; then MUTATE_GCFLAGS_ARGS=(-gcflags "$MUTATE_GCFLAGS"); fi

    # Partition heavy specs into chunks to eliminate tail stragglers and minimize makespan.
    # All jobs pass -skip-baseline because the pre-sweep baseline below verifies
    # every distinct (pkg, tags, run) filter unmutated, at its tightest spec
    # timeout, in wt-0 before workers start.
    MAX_CHUNK_MUTATIONS="${MUTATE_MAX_CHUNK:-5}"
    if ! [[ "$MAX_CHUNK_MUTATIONS" =~ ^[0-9]+$ ]] || [ "$MAX_CHUNK_MUTATIONS" -lt 1 ]; then
        echo -e "${RED}ERROR: MUTATE_MAX_CHUNK must be a positive integer, got '$MAX_CHUNK_MUTATIONS'${NC}" >&2
        exit 1
    fi

    ALL_ITEMS=()
    QUEUE_ITEMS=()
    for s in "${SPECS[@]}"; do
        mut_count=$(grep -c '^\[' "$s" || true)
        mut_count="${mut_count:-0}"
        if [ "$mut_count" -lt 1 ]; then mut_count=1; fi
        pkg_weight=1
        case "$s" in
            internal/app/*) pkg_weight=4 ;;
            internal/downloader/*|internal/api/*|internal/history/*|internal/durability/*) pkg_weight=2 ;;
        esac
        if [ "$mut_count" -le "$MAX_CHUNK_MUTATIONS" ]; then
            ALL_ITEMS+=("$s")
            QUEUE_ITEMS+=("$(( mut_count * pkg_weight )) $s")
        else
            chunks=$(( (mut_count + MAX_CHUNK_MUTATIONS - 1) / MAX_CHUNK_MUTATIONS ))
            chunk_size=$(( (mut_count + chunks - 1) / chunks ))
            for ((c=1; c<=chunks; c++)); do
                item="$s:$c/$chunks"
                ALL_ITEMS+=("$item")
                QUEUE_ITEMS+=("$(( chunk_size * pkg_weight )) $item")
            done
        fi
    done
    mapfile -t ORDERED_QUEUE < <(printf "%s\n" "${QUEUE_ITEMS[@]}" | sort -rn | awk '{print $2}')

    NUM_JOBS=${#ALL_ITEMS[@]}
    if [ "$WORKERS" -gt "$NUM_JOBS" ]; then WORKERS="$NUM_JOBS"; fi

    WORKTREE_BASE=$(mktemp -d -t gonzbd-mutate-wt.XXXXXX)
    echo "$$" > "$WORKTREE_BASE/owner.pid"
    mkdir -p "$WORKTREE_BASE/logs"

    QUEUE_IDX_FILE="$WORKTREE_BASE/queue.idx"
    QUEUE_LOCK="$WORKTREE_BASE/queue.lock"
    RESULTS_FILE="$WORKTREE_BASE/results.txt"
    echo 0 > "$QUEUE_IDX_FILE"
    touch "$QUEUE_LOCK" "$RESULTS_FILE"

    # Create snapshot commit from a temporary index
    SNAP_INDEX=$(mktemp -t gonzbd-index.XXXXXX)
    cp "$(git rev-parse --git-path index)" "$SNAP_INDEX"
    GIT_INDEX_FILE="$SNAP_INDEX" git add -A
    SNAP_TREE=$(GIT_INDEX_FILE="$SNAP_INDEX" git write-tree)
    SNAP_COMMIT=$(git commit-tree "$SNAP_TREE" -p HEAD -m "mutation-worktree-snapshot")
    rm -f "$SNAP_INDEX"
    SNAP_INDEX=""

    # Create wt-0 first and run the pre-sweep baseline inside it so the baseline
    # verifies the exact snapshot tree (including newly tracked files and ui/dist)
    # under the workers' GOMAXPROCS, -gcflags, -parallel, and per-spec timeouts,
    # without locking the main checkout. (Machine load from concurrent mutation
    # workers still differs slightly from the pre-sweep baseline.)
    wt0="$WORKTREE_BASE/wt-0"
    git worktree add -q --detach "$wt0" "$SNAP_COMMIT"
    if [ -d "$REPO_ROOT/ui/dist" ]; then
        cp -a "$REPO_ROOT/ui/dist" "$wt0/ui/dist"
    fi

    echo -e "\nRunning Mutation Pre-Sweep Baseline..."
    set -m
    (
        cd "$wt0"
        exec "$MUTATE_BIN" -baseline \
            -parallel "$TEST_PARALLEL" \
            -jobs "$WORKERS" \
            -test-procs "${MUTATE_GOMAXPROCS:-$WORKER_PROCS}" \
            "${MUTATE_GCFLAGS_ARGS[@]}" \
            "${SPECS[@]}"
    ) &
    baseline_pid=$!
    PIDS=("$baseline_pid")
    set +m
    baseline_status=0
    wait "$baseline_pid" || baseline_status=$?
    PIDS=()
    if [ "$baseline_status" -ne 0 ]; then
        echo -e "${RED}ERROR: mutation pre-sweep baseline failed.${NC}" >&2
        cleanup_mutate
        trap - EXIT INT TERM
        exit 1
    fi
    echo -e "${GREEN}✓ Mutation Pre-Sweep Baseline Passed${NC}"

    echo "Running $NUM_SPECS mutation specs ($NUM_JOBS parallel jobs) across $WORKERS git worktrees..."

    for ((w=1; w<WORKERS; w++)); do
        wt="$WORKTREE_BASE/wt-$w"
        git worktree add -q --detach "$wt" "$SNAP_COMMIT"
        if [ -d "$REPO_ROOT/ui/dist" ]; then
            cp -a "$REPO_ROOT/ui/dist" "$wt/ui/dist"
        fi
    done

    # Pop next item atomically via an index counter into ORDERED_QUEUE under flock.
    pop_item() {
        (
            flock -x 200
            read -r idx < "$QUEUE_IDX_FILE"
            if [ "$idx" -lt "${#ORDERED_QUEUE[@]}" ]; then
                echo $((idx + 1)) > "$QUEUE_IDX_FILE"
                printf '%s\n' "${ORDERED_QUEUE[$idx]}"
            fi
        ) 200>"$QUEUE_LOCK"
    }

    # Enable job control so each worker subshell runs in its own process group
    set -m
    for ((w=0; w<WORKERS; w++)); do
        (
            export GOMAXPROCS="${MUTATE_GOMAXPROCS:-$WORKER_PROCS}"
            set -o pipefail
            cd "$WORKTREE_BASE/wt-$w"
            while true; do
                item=$(pop_item)
                [ -n "$item" ] || break
                spec="${item%%:*}"
                chunk=""
                if [ "$item" != "$spec" ]; then
                    chunk="${item#*:}"
                fi
                CHUNK_ARGS=()
                if [ -n "$chunk" ]; then
                    CHUNK_ARGS=(-chunk "$chunk")
                fi
                log_file="$WORKTREE_BASE/logs/$(echo "$item" | tr '/:' '__').log"
                # -q gives a passing spec one `ok` line and a failing one its
                # failing rows plus a rerun command. Output goes to a log and is
                # printed with one cat, which keeps workers' lines apart in the
                # common case of a short `ok` line. It is not atomic: a long
                # log, or the FAILED header followed by the log, can interleave.
                if "$MUTATE_BIN" -q -parallel "$TEST_PARALLEL" "${CHUNK_ARGS[@]}" "${MUTATE_GCFLAGS_ARGS[@]}" -skip-baseline -skip-runfilter "$spec" >"$log_file" 2>&1; then
                    cat "$log_file"
                    echo "$item PASSED" >> "$RESULTS_FILE"
                else
                    echo -e "${RED}FAILED: $item${NC}" >&2
                    cat "$log_file" >&2
                    echo "$item FAILED" >> "$RESULTS_FILE"
                    exit 1
                fi
            done
        ) &
        PIDS+=($!)
    done
    set +m

    # Wait for workers using wait -n to catch failures immediately
    ACTIVE_PIDS=("${PIDS[@]}")
    FAILED=0
    while [ "${#ACTIVE_PIDS[@]}" -gt 0 ]; do
        wait_status=0
        wait -n -p done_pid "${ACTIVE_PIDS[@]}" || wait_status=$?
        NEW_ACTIVE=()
        for p in "${ACTIVE_PIDS[@]}"; do
            if [ "$p" -ne "$done_pid" ]; then
                NEW_ACTIVE+=("$p")
            fi
        done
        ACTIVE_PIDS=("${NEW_ACTIVE[@]}")

        if [ "$wait_status" -ne 0 ]; then
            FAILED=1
            for p in "${ACTIVE_PIDS[@]}"; do
                kill -TERM -- "-$p" 2>/dev/null || true
            done
            for p in "${ACTIVE_PIDS[@]}"; do
                wait "$p" 2>/dev/null || true
            done
            break
        fi
    done

    if [ "$FAILED" -ne 0 ]; then
        echo -e "${RED}ERROR: One or more mutation specs failed.${NC}" >&2
        echo "Unrun / interrupted jobs:" >&2
        for item in "${ALL_ITEMS[@]}"; do
            if ! grep -q "^$item " "$RESULTS_FILE" 2>/dev/null; then
                echo "  [not run] $item" >&2
            fi
        done
        cleanup_mutate
        trap - EXIT INT TERM
        exit 1
    fi

    # Assert that all expected items passed via set equality
    PASSED_ITEMS=$(sed -n 's/ PASSED$//p' "$RESULTS_FILE" | sort -u)
    EXPECTED_ITEMS=$(printf '%s\n' "${ALL_ITEMS[@]}" | sort -u)
    if [ "$PASSED_ITEMS" != "$EXPECTED_ITEMS" ]; then
        echo -e "${RED}ERROR: Executed jobs do not match expected job list.${NC}" >&2
        cleanup_mutate
        trap - EXIT INT TERM
        exit 1
    fi

    cleanup_mutate
    trap - EXIT INT TERM

    echo -e "${SWEEP_COLOR}✓ ${SWEEP_SCOPE} Mutation Specs Killed ($NUM_SPECS specs across $NUM_JOBS jobs)${SWEEP_NOTE}${NC}"
fi

# 3. Go Integration Tests
echo -e "\n[3/7] Running Go Integration Tests..."
go test -v -tags=integration ./test/integration/... ./internal/par2/...
echo -e "${GREEN}✓ Go Integration Tests Passed${NC}"

# 4. Crash-Consistency Tests
#
# Linux-only: `TestMain` builds `./cmd/gonzbd` into a temp directory itself
# and SIGKILLs it as a real child process (docs/TESTING.md §3a), so this step
# assumes a Linux host that can build and signal a child process. It is not
# gated by `uname -s` the way the `crash && linux` build constraint itself is
# -- a non-Linux run fails loudly here rather than silently skipping, which
# is the intended behaviour: this script's other prerequisite checks (par2,
# unrar, 7z, bun) already fail the same way on a missing dependency rather
# than skip the step that needs it.
echo -e "\n[4/7] Running Crash-Consistency Tests..."
go test -tags=crash -timeout=20m ./test/crash/
echo -e "${GREEN}✓ Crash-Consistency Tests Passed${NC}"

# 5. UI Component Tests
echo -e "\n[5/7] Running UI Component Tests..."
(
    cd ui
    bun run test
)
echo -e "${GREEN}✓ UI Component Tests Passed${NC}"

# 6. UI E2E Tests (requires built UI + Playwright browsers)
UI_E2E_SKIPPED=0
if [ "${SKIP_E2E:-}" = "1" ] || [ "${SKIP_PLAYWRIGHT:-}" = "1" ] || [ "${SKIP_UITEST:-}" = "1" ]; then
    UI_E2E_SKIPPED=1
    echo -e "\n[6/7] Skipping UI E2E Tests (SKIP_E2E/SKIP_PLAYWRIGHT=1)..."
    echo "  To run them, install the Playwright browser first:"
    echo "    go run github.com/mxschmitt/playwright-go/cmd/playwright install --with-deps chromium"
else
    echo -e "\n[6/7] Running UI E2E Tests..."
    go test -tags=uitest -v ./test/uitest/... || {
        rc=$?
        echo -e "\n${YELLOW}TIP: errors from 'playwright.Run' or 'chromium.Launch' usually mean the"
        echo "     Playwright browser or its system libraries are not installed. Install"
        echo "     them, at the version pinned in go.mod, with:"
        echo "       go run github.com/mxschmitt/playwright-go/cmd/playwright install --with-deps chromium"
        echo "     (--with-deps installs system packages and asks for sudo.)"
        echo -e "     Or skip this step with SKIP_PLAYWRIGHT=1 (the run is then reported as partial).${NC}"
        exit "$rc"
    }
    echo -e "${GREEN}✓ UI E2E Tests Passed${NC}"
fi

AUDIT_EXIT=0
if [ "$VULN_STATUS" -ne 0 ]; then
    echo -e "\n${RED}===================================================="
    echo "TESTS PASSED, BUT govulncheck FAILED (findings or error)"
    echo "Re-run 'govulncheck ./...' for the details."
    echo -e "====================================================${NC}"
    AUDIT_EXIT=$VULN_STATUS
fi

if [ "$UI_AUDIT_STATUS" -ne 0 ]; then
    echo -e "\n${RED}===================================================="
    echo "TESTS PASSED, BUT bun audit FAILED (findings or registry error)"
    echo "Re-run '(cd ui && bun audit --audit-level=high)' for the details."
    echo -e "====================================================${NC}"
    if [ "$AUDIT_EXIT" -eq 0 ]; then
        AUDIT_EXIT=$UI_AUDIT_STATUS
    fi
fi

if [ "$AUDIT_EXIT" -ne 0 ]; then
    exit "$AUDIT_EXIT"
fi

if [ "$UI_E2E_SKIPPED" -eq 1 ]; then
    echo -e "\n${YELLOW}===================================================="
    echo "ALL TESTS PASSED (PARTIAL: UI E2E skipped, not the gate)"
    echo -e "====================================================${NC}"
else
    echo -e "\n${GREEN}===================================================="
    echo "ALL TESTS PASSED SUCCESSFULLY"
    echo -e "====================================================${NC}"
fi
