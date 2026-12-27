#!/bin/bash
# run_mutate_sweep.sh - Parallel mutation-spec runner for gonzbd
#
# Shared by scripts/run_tests.sh and .github/workflows/ci.yml.
# Builds scripts/mutate once, runs --check-all, verifies every distinct
# (pkg, tags, run) baseline in snapshot worktree wt-0 via `mutate -baseline`,
# and executes all mutation jobs in parallel across isolated detached Git
# worktrees.
#
# Environment variables:
#   MUTATE_SINCE=<ref>            Select only specs affected since <ref> (fast loop, not the gate)
#   MUTATE_PARALLEL_WORKERS=<n>   Number of parallel git worktrees (default: 3/4 * nproc clamped 4..16 on >=4 CPUs, else nproc)
#   MUTATE_GOMAXPROCS=<n>         GOMAXPROCS per worker/test binary (default: 2 on >=24 CPUs, else 1)
#   MUTATE_TEST_PARALLEL=<n>      -parallel passed to go test (default: nproc, clamped 4..32)
#   MUTATE_GCFLAGS=<flags>        Custom -gcflags (set empty to pass none; unset keeps mutate's '-N -l')
#   MUTATE_MAX_CHUNK=<n>          Max mutations per chunked worker job (default: 5)

set -euo pipefail

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[0;33m'
NC='\033[0m'

REPO_ROOT=$(git rev-parse --show-toplevel)
cd "$REPO_ROOT"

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

# Prune any stale mutation worktrees left over from previously hard-killed runs.
TMP_DIR="${TMPDIR:-/tmp}"
TMP_DIR="${TMP_DIR%/}"
STALE_BASES=()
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
                    STALE_BASES+=("$base_dir")
                    ;;
            esac
            ;;
    esac
done < <(git worktree list --porcelain)
if [ "${#STALE_BASES[@]}" -gt 0 ]; then
    while IFS= read -r base_dir; do
        if [ -n "$base_dir" ]; then
            rm -rf "$base_dir" 2>/dev/null || true
        fi
    done < <(printf '%s\n' "${STALE_BASES[@]}" | sort -u)
fi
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
    exit 1
fi
echo -e "${GREEN}✓ Mutation Anchor Check Passed${NC}"

SPEC_LIST=$(git ls-files --cached --others --exclude-standard -- '*testdata/*.spec' | sort -u)
mapfile -t SPECS < <(printf '%s\n' "$SPEC_LIST" | sed '/^$/d')
# MUTATE_SINCE=<ref> narrows the sweep to the specs `mutate -affected` selects
# for a diff against <ref> (see its usage text for the rule). It is a fast loop
# for iterating, not the gate: the selection cannot see a test that reads a .go
# file outside its own package by a path built at runtime, so the full sweep
# stays the check before a merge.
TOTAL_SPECS=${#SPECS[@]}
if [ "$TOTAL_SPECS" -eq 0 ]; then
    echo -e "${RED}ERROR: no mutation specs discovered in checkout.${NC}" >&2
    exit 1
fi
SWEEP_SCOPE="All"
SWEEP_COLOR="$GREEN"
SWEEP_NOTE=""
if [ -n "${MUTATE_SINCE:-}" ]; then
    if ! AFFECTED=$("$MUTATE_BIN" -affected "$MUTATE_SINCE"); then
        echo -e "${RED}ERROR: could not select specs for MUTATE_SINCE='$MUTATE_SINCE'.${NC}" >&2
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
    echo -e "${SWEEP_COLOR}✓ No Mutation Specs Found${SWEEP_NOTE}${NC}"
    exit 0
fi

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
# Below 24 CPUs, keep total concurrency within physical cores (workers * procs <= nproc)
# by assigning WORKER_PROCS=1 (workers <= nproc).
# On 24-core hosts or larger, WORKERS is capped at 16 with WORKER_PROCS=2 (32 threads, 1.33x oversubscription).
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
# every distinct effective baseline (pkg, tags, run) filter (top-level `run`
# plus any per-mutation `run` not covered by it) unmutated, at its tightest
# spec timeout, in wt-0 before workers start.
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

# Create snapshot commit from a temporary index. Explicit author/committer
# identity avoids failing in fresh CI runners or minimal containers without
# git user.name / user.email configured.
SNAP_INDEX=$(mktemp -t gonzbd-index.XXXXXX)
cp "$(git rev-parse --git-path index)" "$SNAP_INDEX"
GIT_INDEX_FILE="$SNAP_INDEX" git add -A
SNAP_TREE=$(GIT_INDEX_FILE="$SNAP_INDEX" git write-tree)
SNAP_COMMIT=$(git -c user.name="gonzbd-mutate" -c user.email="mutate@local" commit-tree "$SNAP_TREE" -p HEAD -m "mutation-worktree-snapshot")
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
        ${MUTATE_GCFLAGS_ARGS[@]+"${MUTATE_GCFLAGS_ARGS[@]}"} \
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
            if "$MUTATE_BIN" -q -parallel "$TEST_PARALLEL" \
                ${CHUNK_ARGS[@]+"${CHUNK_ARGS[@]}"} \
                ${MUTATE_GCFLAGS_ARGS[@]+"${MUTATE_GCFLAGS_ARGS[@]}"} \
                -skip-baseline -skip-runfilter "$spec" >"$log_file" 2>&1; then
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
    ACTIVE_PIDS=(${NEW_ACTIVE[@]+"${NEW_ACTIVE[@]}"})

    if [ "$wait_status" -ne 0 ]; then
        FAILED=1
        for p in ${ACTIVE_PIDS[@]+"${ACTIVE_PIDS[@]}"}; do
            kill -TERM -- "-$p" 2>/dev/null || true
        done
        for p in ${ACTIVE_PIDS[@]+"${ACTIVE_PIDS[@]}"}; do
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
    exit 1
fi

# Assert that all expected items passed via set equality
PASSED_ITEMS=$(sed -n 's/ PASSED$//p' "$RESULTS_FILE" | sort -u)
EXPECTED_ITEMS=$(printf '%s\n' "${ALL_ITEMS[@]}" | sort -u)
if [ "$PASSED_ITEMS" != "$EXPECTED_ITEMS" ]; then
    echo -e "${RED}ERROR: Executed jobs do not match expected job list.${NC}" >&2
    exit 1
fi

echo -e "${SWEEP_COLOR}✓ ${SWEEP_SCOPE} Mutation Specs Killed ($NUM_SPECS specs across $NUM_JOBS jobs)${SWEEP_NOTE}${NC}"
