#!/usr/bin/env bash
# Regression tests for scripts/dev/migrate-repo.sh (#90 T90a).
#
# Runs entirely in throwaway temp dirs (own bare remote, repo, worktrees):
# never touches the real repo, ~/Desktop, ~/agent-group or the network.
#
# Covers:
#   - dry-run check lists worktrees, dirty/unmerged worktrees, absolute
#     node_modules symlinks, .dev/env.sh and gitdir pointer counts, and changes
#     nothing;
#   - refusal when the target exists and is not empty;
#   - refusal on dirty worktree (no --allow-dirty) before moving;
#   - refusal on unmerged worktree;
#   - after `mv`, --apply repairs gitdir both ways (git status works in every
#     worktree), rewrites the absolute node_modules symlink to a relative link
#     that resolves, and rewrites .dev/env.sh to the new path;
#   - --apply --move (+ --allow-dirty) moves the repo and repairs it in one go;
#   - the output root is a temp path, never the real repo.
#
# Run: bash scripts/test-dev-migrate-repo.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
MIG="$ROOT/scripts/dev/migrate-repo.sh"
TMPBASE="${TMPDIR:-/tmp}"
TMPBASE="${TMPBASE%/}"
T="$(mktemp -d "$TMPBASE/ag-dev-migrate-repo-test.XXXXXX")"
T="$(cd "$T" && pwd -P)"
cleanup() { rm -rf "$T"; }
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
assert_rc_nonzero() {
  local desc="$1"
  if [ "$RC" -eq 0 ]; then
    fail "$desc: expected non-zero exit; stdout: $OUT"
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
assert_dir() {
  local desc="$1" path="$2"
  if [ -d "$path" ]; then ok "$desc"; else fail "$desc: missing dir $path"; fi
}
assert_no_dir() {
  local desc="$1" path="$2"
  if [ -e "$path" ]; then fail "$desc: unexpected path $path"; else ok "$desc"; fi
}

export GIT_CONFIG_GLOBAL="$T/gitconfig"
git config --file "$GIT_CONFIG_GLOBAL" user.name "migrate-repo-test"
git config --file "$GIT_CONFIG_GLOBAL" user.email "migrate-repo-test@example.invalid"
git config --file "$GIT_CONFIG_GLOBAL" commit.gpgsign false

# mk_repo <base-dir>: bare remote + cloned work tree at <base-dir>/agent-group
mk_repo() {
  local base="$1" bare="$1/remote.git" seed="$1/seed" work="$1/agent-group"
  mkdir -p "$base"
  git init --bare -q "$bare"
  git -C "$bare" symbolic-ref HEAD refs/heads/main
  git init -q -b main "$seed"
  printf '.worktrees/\n.dev/\nnode_modules\n' >"$seed/.gitignore"
  printf 'base\n' >"$seed/README.md"
  git -C "$seed" add -A
  git -C "$seed" commit -qm "initial"
  git -C "$seed" remote add origin "$bare"
  git -C "$seed" push -q origin main
  git clone -q "$bare" "$work"
}

# mk_wt <work> <branch> <merged yes|no>: linked worktree with one commit
mk_wt() {
  local work="$1" branch="$2" merged="$3"
  local slug=${branch//\//-}
  local dir="$work/.worktrees/$slug"
  git -C "$work" worktree add -q -b "$branch" "$dir" main
  printf 'work %s\n' "$branch" >"$dir/${slug}.txt"
  git -C "$dir" add -A
  git -C "$dir" commit -qm "work on $branch"
  if [ "$merged" = "yes" ]; then
    git -C "$work" merge -q --no-ff "$branch" -m "merge $branch"
  fi
}

# ---------------------------------------------------------------------------
# Repo A: inventory + refusals + manual mv then --apply
# ---------------------------------------------------------------------------
mk_repo "$T/a"
OLD="$T/a/agent-group"
NEW="$T/b/agent-group"

mk_wt "$OLD" issue/merged-src yes
mk_wt "$OLD" issue/merged-clean yes
mk_wt "$OLD" issue/unmerged no
mk_wt "$OLD" issue/dirty yes
git -C "$OLD" push -q origin main

# absolute node_modules symlink (target lives in another worktree) + .dev/env.sh
SRC_WT="$OLD/.worktrees/issue-merged-src"
CLEAN_WT="$OLD/.worktrees/issue-merged-clean"
DIRTY_WT="$OLD/.worktrees/issue-dirty"
UNMERGED_WT="$OLD/.worktrees/issue-unmerged"
mkdir -p "$SRC_WT/web/node_modules"
printf 'deps\n' >"$SRC_WT/web/node_modules/keep.txt"
mkdir -p "$CLEAN_WT/web"
ln -s "$SRC_WT/web/node_modules" "$CLEAN_WT/web/node_modules"
mkdir -p "$CLEAN_WT/.dev"
printf '_ag_root=%s\nPATH="%s/.dev/bin:$PATH"\n' "$CLEAN_WT" "$CLEAN_WT" >"$CLEAN_WT/.dev/env.sh"
# make one worktree dirty
printf 'wip\n' >>"$DIRTY_WT/README.md"

WORKTREES_BEFORE="$(git -C "$OLD" worktree list --porcelain)"
SYMLINK_BEFORE="$(readlink "$CLEAN_WT/web/node_modules")"
ENV_BEFORE="$(cat "$CLEAN_WT/.dev/env.sh")"

# --- dry-run check: inventory only, changes nothing -------------------------
run bash "$MIG" --from "$OLD" --to "$NEW"
assert_rc0 "dry-run check exits 0"
assert_contains "check prints the temp root" "$OUT" "root=$OLD"
assert_contains "check reports worktree counts" "$OUT" "worktrees: 5 (4 linked under .worktrees/)"
assert_contains "check lists the dirty worktree" "$OUT" "dirty worktrees: 1"
assert_contains "check names the dirty worktree" "$OUT" "$DIRTY_WT"
assert_contains "check lists the unmerged worktree" "$OUT" "unmerged worktrees: 1"
assert_contains "check names the unmerged worktree" "$OUT" "$UNMERGED_WT"
assert_contains "check lists the absolute symlink" "$OUT" "$CLEAN_WT/web/node_modules -> $SRC_WT/web/node_modules"
assert_contains "check counts .dev/env.sh with the old path" "$OUT" "dev/env.sh with old path: 1 (of 1)"
assert_contains "check counts gitdir pointers" "$OUT" "gitdir pointers referencing old path: 4"
if [ "$(git -C "$OLD" worktree list --porcelain)" = "$WORKTREES_BEFORE" ]; then
  ok "dry-run leaves git worktree list unchanged"
else
  fail "dry-run changed git worktree list"
fi
if [ "$(readlink "$CLEAN_WT/web/node_modules")" = "$SYMLINK_BEFORE" ]; then
  ok "dry-run leaves the symlink unchanged"
else
  fail "dry-run rewrote the symlink"
fi
if [ "$(cat "$CLEAN_WT/.dev/env.sh")" = "$ENV_BEFORE" ]; then
  ok "dry-run leaves .dev/env.sh unchanged"
else
  fail "dry-run rewrote .dev/env.sh"
fi
assert_no_dir "dry-run does not create the target" "$NEW"

# --- refusal: target exists and is not empty --------------------------------
mkdir -p "$NEW"
printf 'x\n' >"$NEW/occupied.txt"
run bash "$MIG" --from "$OLD" --to "$NEW"
assert_rc_nonzero "target-exists check refuses"
assert_contains "target-exists refusal message" "$ERR" "target exists and is not empty"
run bash "$MIG" --apply --move --from "$OLD" --to "$NEW"
assert_rc_nonzero "target-exists --move refuses"
assert_dir "source repo still present after refusal" "$OLD"
rm -f "$NEW/occupied.txt"
rmdir "$NEW"

# --- refusal: dirty worktree without --allow-dirty --------------------------
run bash "$MIG" --apply --move --from "$OLD" --to "$NEW"
assert_rc_nonzero "dirty worktree --apply refuses"
assert_contains "dirty refusal message" "$ERR" "refusing --apply"
assert_contains "dirty refusal lists the worktree" "$OUT" "$DIRTY_WT"
assert_dir "dirty refusal leaves the source repo in place" "$OLD"
assert_no_dir "dirty refusal does not move the repo" "$NEW"

# clean the dirty change, then the remaining unmerged worktree still refuses
git -C "$DIRTY_WT" checkout -q -- README.md
run bash "$MIG" --apply --move --from "$OLD" --to "$NEW"
assert_rc_nonzero "unmerged worktree --apply refuses"
assert_contains "unmerged refusal lists the worktree" "$OUT" "$UNMERGED_WT"
assert_dir "unmerged refusal leaves the source repo in place" "$OLD"
assert_no_dir "unmerged refusal does not move the repo" "$NEW"

# drop the unmerged worktree so the move can proceed
git -C "$OLD" worktree remove "$UNMERGED_WT"
git -C "$OLD" branch -D issue/unmerged >/dev/null

# --- manual mv, then --apply repairs everything -----------------------------
mkdir -p "$(dirname "$NEW")"
mv "$OLD" "$NEW"
run bash "$MIG" --apply --from "$OLD" --to "$NEW"
assert_rc0 "apply after manual mv exits 0"
assert_contains "apply prints the temp root" "$OUT" "root=$NEW"
assert_contains "apply reports repaired worktrees" "$OUT" "repaired worktrees: 3"
assert_contains "apply reports rewritten symlink" "$OUT" "rewrote symlink: $NEW/.worktrees/issue-merged-clean/web/node_modules"
assert_contains "apply reports rewritten env.sh" "$OUT" "rewrote env.sh: $NEW/.worktrees/issue-merged-clean/.dev/env.sh"
assert_contains "apply summary worktree count" "$OUT" "worktrees: 4 (3 linked under .worktrees/)"
assert_contains "apply summary has no stale gitdir" "$OUT" "gitdir pointers still referencing old path: 0"
assert_contains "apply summary says old path is gone" "$OUT" "old path still present: no"

if [ "$(git -C "$NEW" worktree list --porcelain | grep -c '^worktree ')" = "4" ]; then
  ok "git worktree list in the new location shows 4 worktrees"
else
  fail "git worktree list in the new location: $(git -C "$NEW" worktree list)"
fi

NEW_SRC="$NEW/.worktrees/issue-merged-src"
NEW_CLEAN="$NEW/.worktrees/issue-merged-clean"
NEW_DIRTY="$NEW/.worktrees/issue-dirty"
for wt in "$NEW" "$NEW_SRC" "$NEW_CLEAN" "$NEW_DIRTY"; do
  if git -C "$wt" status --short >/dev/null 2>&1; then
    ok "git status works in ${wt##*/}"
  else
    fail "git status broken in $wt: $(git -C "$wt" status --short 2>&1 | head -1)"
  fi
done
if [ -d "$NEW/.git/worktrees/issue-merged-src" ] && [ -f "$NEW_SRC/.git" ]; then
  ok "worktree admin dir + .git file exist after repair"
else
  fail "worktree admin/gitdir missing after repair"
fi
if [ -L "$NEW_CLEAN/web/node_modules" ]; then
  link_target="$(readlink "$NEW_CLEAN/web/node_modules")"
  case "$link_target" in
    /*) fail "rewritten symlink is still absolute: $link_target" ;;
    *) ok "symlink is now relative: $link_target" ;;
  esac
  if [ -e "$NEW_CLEAN/web/node_modules/keep.txt" ]; then
    ok "rewritten symlink resolves to the existing target"
  else
    fail "rewritten symlink does not resolve: $NEW_CLEAN/web/node_modules -> $link_target"
  fi
else
  fail "symlink missing after apply"
fi
if grep -qF "$NEW/.worktrees/issue-merged-clean" "$NEW_CLEAN/.dev/env.sh" \
  && ! grep -qF "$OLD" "$NEW_CLEAN/.dev/env.sh"; then
  ok ".dev/env.sh rewritten to the new path"
else
  fail ".dev/env.sh not rewritten: $(cat "$NEW_CLEAN/.dev/env.sh")"
fi

# --- re-running --apply is a no-op (idempotent) -----------------------------
run bash "$MIG" --apply --from "$OLD" --to "$NEW"
assert_rc0 "second --apply exits 0"
assert_contains "second --apply rewrites nothing" "$OUT" "symlinks rewritten: 0"
assert_contains "second --apply rewrites no env.sh" "$OUT" "env.sh rewritten: 0"

# ---------------------------------------------------------------------------
# Repo B: --apply --move in one step, and --allow-dirty
# ---------------------------------------------------------------------------
mk_repo "$T/c"
OLD2="$T/c/agent-group"
NEW2="$T/d/agent-group"
mk_wt "$OLD2" issue/one yes
mk_wt "$OLD2" issue/two yes
git -C "$OLD2" push -q origin main
ONE_WT="$OLD2/.worktrees/issue-one"
TWO_WT="$OLD2/.worktrees/issue-two"
mkdir -p "$TWO_WT/web/node_modules"
printf 'deps\n' >"$TWO_WT/web/node_modules/keep.txt"
mkdir -p "$ONE_WT/web"
ln -s "$TWO_WT/web/node_modules" "$ONE_WT/web/node_modules"
printf 'wip\n' >>"$ONE_WT/README.md"

run bash "$MIG" --apply --move --from "$OLD2" --to "$NEW2"
assert_rc_nonzero "--move with dirty worktree refuses"
assert_dir "--move dirty refusal keeps source" "$OLD2"
assert_no_dir "--move dirty refusal keeps target absent" "$NEW2"

run bash "$MIG" --apply --move --allow-dirty --from "$OLD2" --to "$NEW2"
assert_rc0 "--apply --move --allow-dirty exits 0"
assert_contains "move reports the move" "$OUT" "moved: $OLD2 -> $NEW2"
assert_contains "move prints the new root" "$OUT" "root=$NEW2"
assert_dir "moved repo exists at the new path" "$NEW2"
assert_no_dir "old path removed by mv" "$OLD2"
if git -C "$NEW2" worktree list 2>/dev/null | grep -q "issue-one"; then
  ok "--move repaired the worktree list"
else
  fail "--move did not repair the worktree list: $(git -C "$NEW2" worktree list 2>&1)"
fi
if [ -e "$NEW2/.worktrees/issue-one/web/node_modules/keep.txt" ]; then
  ok "--move rewrote the symlink to a working relative target"
else
  fail "--move symlink broken: $(readlink "$NEW2/.worktrees/issue-one/web/node_modules" 2>&1)"
fi

if [ "$FAILURES" -gt 0 ]; then
  echo "migrate-repo tests: $FAILURES failure(s)" >&2
  exit 1
fi
echo "migrate-repo tests: all checks passed"
