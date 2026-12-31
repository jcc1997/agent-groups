#!/usr/bin/env bash
# Regression tests for scripts/dev/gc-worktrees.sh (#81 T81a).
#
# Runs entirely in a throwaway temp dir with its own bare remote: it never
# touches the real repo, the real .worktrees, ~/.agent-groups or the network.
#
# Covers:
#   - default mode is a dry-run: nothing is removed;
#   - --apply removes only merged+clean worktrees (and their merged branch),
#     keeping dirty (modified/untracked), unmerged, locked, --keep'd and
#     current-directory worktrees;
#   - merged local branches without a worktree are removed, unmerged are kept;
#   - --min-free-gb skips everything when enough free disk is available;
#   - --delete-remote deletes only merged origin branches (opt-in);
#   - a worktree used as cwd by a running process is kept (when lsof exists).
#
# Run: bash scripts/test-dev-gc-worktrees.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
GC="$ROOT/scripts/dev/gc-worktrees.sh"
TMPBASE="${TMPDIR:-/tmp}"
TMPBASE="${TMPBASE%/}"
T="$(mktemp -d "$TMPBASE/ag-gc-worktrees-test.XXXXXX")"
T="$(cd "$T" && pwd -P)"
cleanup() {
  [ -n "${BUSY_PID:-}" ] && kill "$BUSY_PID" 2>/dev/null || true
  rm -rf "$T"
}
trap cleanup EXIT

FAILURES=0
fail() { echo "FAIL: $*" >&2; FAILURES=$((FAILURES + 1)); }
ok() { echo "ok: $*"; }

RC=0
OUT=""
ERR=""
run() {
  set +e
  "$@" >"$T/last.out" 2>"$T/last.err"
  RC=$?
  set -e
  OUT="$(cat "$T/last.out")"
  ERR="$(cat "$T/last.err")"
}

assert_rc0() {
  local desc="$1"
  if [ "$RC" -ne 0 ]; then
    fail "$desc: expected exit 0, got $RC; stderr: $ERR"
  else
    ok "$desc"
  fi
}
assert_contains() {
  local desc="$1" hay="$2" needle="$3"
  case "$hay" in
    *"$needle"*) ok "$desc" ;;
    *) fail "$desc: missing [$needle] in: $hay" ;;
  esac
}
assert_not_contains() {
  local desc="$1" hay="$2" needle="$3"
  case "$hay" in
    *"$needle"*) fail "$desc: unexpected [$needle] in: $hay" ;;
    *) ok "$desc" ;;
  esac
}
assert_dir() {
  local desc="$1" path="$2"
  if [ -d "$path" ]; then ok "$desc"; else fail "$desc: missing dir $path"; fi
}
assert_no_dir() {
  local desc="$1" path="$2"
  if [ -e "$path" ]; then fail "$desc: unexpected path $path"; else ok "$desc"; fi
}
assert_branch_exists() {
  local desc="$1" dir="$2" branch="$3"
  if git -C "$dir" rev-parse --verify --quiet "refs/heads/$branch" >/dev/null; then
    ok "$desc"
  else
    fail "$desc: branch missing: $branch"
  fi
}
assert_branch_missing() {
  local desc="$1" dir="$2" branch="$3"
  if git -C "$dir" rev-parse --verify --quiet "refs/heads/$branch" >/dev/null; then
    fail "$desc: branch still exists: $branch"
  else
    ok "$desc"
  fi
}

export GIT_CONFIG_GLOBAL="$T/gitconfig"
git config --file "$GIT_CONFIG_GLOBAL" user.name "gc-worktrees-test"
git config --file "$GIT_CONFIG_GLOBAL" user.email "gc-worktrees-test@example.invalid"
git config --file "$GIT_CONFIG_GLOBAL" commit.gpgsign false

BARE="$T/remote.git"
git init --bare -q "$BARE"
git -C "$BARE" symbolic-ref HEAD refs/heads/main

SEED="$T/seed"
git init -q -b main "$SEED"
printf '.worktrees/\n' >"$SEED/.gitignore"
printf 'base\n' >"$SEED/README.md"
git -C "$SEED" add -A
git -C "$SEED" commit -qm "initial"
git -C "$SEED" remote add origin "$BARE"
git -C "$SEED" push -q origin main

git clone -q "$BARE" "$T/work"
WORK="$T/work"

# mk_wt <branch> <merged yes|no> <dirty none|modified|untracked>
# Prints the worktree path.
mk_wt() {
  local branch="$1" merged="$2" dirty="$3"
  local slug=${branch//\//-}
  local dir="$WORK/.worktrees/$slug"
  git -C "$WORK" worktree add -q -b "$branch" "$dir" main
  printf 'work %s\n' "$branch" >"$dir/${slug}.txt"
  git -C "$dir" add -A
  git -C "$dir" commit -qm "work on $branch"
  if [ "$merged" = "yes" ]; then
    git -C "$WORK" merge -q --no-ff "$branch" -m "merge $branch"
  fi
  case "$dirty" in
    modified) printf 'dirty\n' >>"$dir/${slug}.txt" ;;
    untracked) printf 'scratch\n' >"$dir/untracked.txt" ;;
  esac
  printf '%s\n' "$dir"
}

WT_MERGED="$(mk_wt issue/merged-clean yes none)"
WT_DIRTY="$(mk_wt issue/merged-dirty yes modified)"
WT_UNTRACKED="$(mk_wt issue/merged-untracked yes untracked)"
WT_UNMERGED="$(mk_wt issue/unmerged no none)"
WT_LOCKED="$(mk_wt issue/merged-locked yes none)"
git -C "$WORK" worktree lock "$WT_LOCKED"
WT_KEEP="$(mk_wt issue/merged-keep yes none)"
git -C "$WORK" push -q origin main

# merged local branch with no worktree, and an unmerged one
git -C "$WORK" branch issue/merged-branch-only main
git -C "$WORK" branch issue/unmerged-branch-only "$(git -C "$WORK" rev-parse issue/unmerged)"

# remote branches on origin: one merged, one unmerged
git -C "$WORK" push -q origin \
  issue/merged-clean:refs/heads/issue/merged-clean \
  issue/unmerged:refs/heads/issue/unmerged
git -C "$WORK" fetch -q origin

# old/new evidence files for the --prune-caches check (must survive plain runs)
mkdir -p "$WORK/.dev/evidence/gates"
printf 'old\n' >"$WORK/.dev/evidence/gates/old.log"
printf 'fresh\n' >"$WORK/.dev/evidence/gates/fresh.log"
touch -t 202001010000 "$WORK/.dev/evidence/gates/old.log"

remote_has_branch() { # <name>
  git -C "$WORK" ls-remote --heads origin "refs/heads/$1" 2>/dev/null | grep -q .
}

# gc must run with cwd inside the temp repo: the script finds the repo with
# `git rev-parse --git-common-dir`, so cwd picks which repo it touches.
gc() {
  run bash -c 'cd "$1" && shift && exec bash "$@"' _ "$WORK" "$GC" "$@"
}

# --- dry-run is the default: prints the plan, removes nothing ---------------
gc --integration origin/main --keep issue/merged-keep --no-inuse-check
assert_rc0 "dry-run exits 0"
assert_contains "gc targets the temp repo, not the real one" "$OUT" "root=$WORK"
assert_contains "dry-run reports the plan" "$OUT" "would remove worktree: $WT_MERGED"
assert_contains "dry-run reports merged local branch" "$OUT" "would remove local branch: issue/merged-branch-only"
assert_contains "dry-run reports mode" "$OUT" "dry-run"
assert_dir "dry-run keeps the merged+clean worktree" "$WT_MERGED"
assert_branch_exists "dry-run keeps the merged+clean branch" "$WORK" "issue/merged-clean"
assert_branch_exists "dry-run keeps the merged branch-only branch" "$WORK" "issue/merged-branch-only"

# --- --min-free-gb: skip when free disk >= threshold, act when it is below --
gc --apply --integration origin/main --keep issue/merged-keep --min-free-gb 1 --no-inuse-check
assert_rc0 "min-free-gb satisfied exits 0"
assert_contains "min-free-gb skip message" "$OUT" "nothing to do"
assert_dir "min-free-gb skip leaves the merged+clean worktree in place" "$WT_MERGED"
assert_branch_exists "min-free-gb skip leaves the merged branch in place" "$WORK" "issue/merged-clean"

# --- --apply: only merged+clean worktrees and merged branches go -----------
gc --apply --integration origin/main --keep issue/merged-keep --min-free-gb 1000000 --no-inuse-check
assert_rc0 "apply exits 0"
assert_contains "min-free-gb below threshold reclaims" "$OUT" "reclaiming"
assert_contains "apply reports removed worktree" "$OUT" "removed worktree: $WT_MERGED"
assert_contains "apply summary counts worktree" "$OUT" "worktrees removed: 1"
assert_no_dir "merged+clean worktree removed" "$WT_MERGED"
assert_branch_missing "merged+clean branch removed" "$WORK" "issue/merged-clean"
assert_branch_missing "merged branch-only branch removed" "$WORK" "issue/merged-branch-only"
assert_branch_exists "unmerged branch-only branch kept" "$WORK" "issue/unmerged-branch-only"

assert_dir "dirty (modified) worktree kept" "$WT_DIRTY"
assert_branch_exists "dirty (modified) branch kept" "$WORK" "issue/merged-dirty"
assert_dir "dirty (untracked) worktree kept" "$WT_UNTRACKED"
assert_dir "unmerged worktree kept" "$WT_UNMERGED"
assert_branch_exists "unmerged branch kept" "$WORK" "issue/unmerged"
assert_dir "locked worktree kept" "$WT_LOCKED"
assert_branch_exists "locked worktree branch kept" "$WORK" "issue/merged-locked"
assert_dir "--keep worktree kept" "$WT_KEEP"
assert_branch_exists "--keep branch kept" "$WORK" "issue/merged-keep"
if [ -f "$WORK/.dev/evidence/gates/old.log" ]; then
  ok "evidence kept unless --prune-caches"
else
  fail "evidence pruned without --prune-caches"
fi

# no --delete-remote: merged remote branch stays
if remote_has_branch issue/merged-clean; then
  ok "without --delete-remote the merged remote branch stays"
else
  fail "without --delete-remote the merged remote branch was removed"
fi

# --- --delete-remote: only merged origin branches are deleted --------------
gc --apply --integration origin/main --keep issue/merged-keep --delete-remote --no-inuse-check
assert_rc0 "delete-remote exits 0"
assert_contains "delete-remote reports removed remote branch" "$OUT" "removed remote branch: origin/issue/merged-clean"
if remote_has_branch issue/merged-clean; then
  fail "merged remote branch not removed with --delete-remote"
else
  ok "merged remote branch removed with --delete-remote"
fi
if remote_has_branch issue/unmerged; then
  ok "unmerged remote branch kept with --delete-remote"
else
  fail "unmerged remote branch was removed"
fi

# --- a worktree that is the current directory is in use and kept -----------
WT_CWD="$(mk_wt issue/merged-cwd yes none)"
git -C "$WORK" push -q origin main
run bash -c 'cd "$1" && exec bash "$2" --apply --integration origin/main --no-inuse-check' _ "$WT_CWD" "$GC"
assert_rc0 "run from inside a merged+clean worktree exits 0"
assert_contains "current-directory worktree kept" "$OUT" "keep (current directory): $WT_CWD"
assert_dir "current-directory worktree still exists" "$WT_CWD"
assert_branch_exists "current-directory branch still exists" "$WORK" "issue/merged-cwd"
gc --apply --integration origin/main --no-inuse-check
assert_rc0 "run from repo root exits 0"
assert_no_dir "current-directory worktree removed once not in use" "$WT_CWD"
assert_branch_missing "current-directory branch removed once not in use" "$WORK" "issue/merged-cwd"

# --- a worktree used as cwd by a running process is kept (needs lsof) ------
if command -v lsof >/dev/null 2>&1; then
  WT_BUSY="$(mk_wt issue/merged-busy yes none)"
  git -C "$WORK" push -q origin main
  (cd "$WT_BUSY" && exec sleep 60) &
  BUSY_PID=$!
  sleep 1
  gc --apply --integration origin/main
  assert_rc0 "in-use check exits 0"
  assert_contains "busy worktree kept" "$OUT" "keep (in use by a running process): $WT_BUSY"
  assert_dir "busy worktree still exists" "$WT_BUSY"
  kill "$BUSY_PID" 2>/dev/null || true
  wait "$BUSY_PID" 2>/dev/null || true
  BUSY_PID=""
  gc --apply --integration origin/main
  assert_rc0 "re-run after the busy process ends exits 0"
  assert_no_dir "busy worktree removed once idle" "$WT_BUSY"
else
  echo "skip: lsof not found (in-use check not exercised)"
fi

# --- a worktree another worktree symlinks node_modules into is kept --------
WT_SRC="$(mk_wt issue/merged-source yes none)"
git -C "$WORK" push -q origin main
mkdir -p "$WT_DIRTY/web" "$WT_SRC/web"
ln -s "$WT_SRC/web/node_modules" "$WT_DIRTY/web/node_modules"
gc --apply --integration origin/main --no-inuse-check
assert_rc0 "symlink-source run exits 0"
assert_contains "symlink source worktree kept" "$OUT" \
  "keep (node_modules symlink source for other worktrees): $WT_SRC"
assert_dir "symlink source worktree still exists" "$WT_SRC"
rm -f "$WT_DIRTY/web/node_modules"
gc --apply --integration origin/main --no-inuse-check
assert_rc0 "rerun after removing the symlink exits 0"
assert_no_dir "symlink source worktree removed once nothing links to it" "$WT_SRC"

# --- evidence pruning is opt-in and respects --evidence-days ---------------
gc --apply --integration origin/main --prune-caches --evidence-days 30 --no-inuse-check
assert_rc0 "run with --prune-caches exits 0"
if [ -f "$WORK/.dev/evidence/gates/old.log" ]; then
  fail "old evidence file not pruned"
else
  ok "old evidence file pruned with --prune-caches"
fi
if [ -f "$WORK/.dev/evidence/gates/fresh.log" ]; then
  ok "fresh evidence file kept"
else
  fail "fresh evidence file pruned"
fi

if [ "$FAILURES" -gt 0 ]; then
  echo "gc-worktrees tests: $FAILURES failure(s)" >&2
  exit 1
fi
echo "gc-worktrees tests: all checks passed"
