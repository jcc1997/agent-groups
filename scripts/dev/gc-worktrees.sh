#!/usr/bin/env bash
# Reclaim merged, clean task worktrees and merged branches (#81 T81a).
#
# Safety rules (never bypassed):
#   - only worktrees under <root>/.worktrees/ are considered;
#   - a worktree is removed only when it is clean (git status --short empty:
#     no staged/unstaged/untracked changes), not `git worktree lock`ed, not the
#     current directory, not used as cwd/held by a running process, not
#     matched by --keep, and its branch HEAD is an ancestor of the integration
#     ref (default origin/main);
#   - dirty / unmerged / detached / locked / in-use worktrees are always kept;
#   - local branches are deleted only when fully merged into the integration
#     ref and not checked out in any worktree (branch -D after is-ancestor);
#   - remote branches are deleted only with --delete-remote and only when
#     merged into the integration ref and not checked out locally;
#   - the default is a dry-run; pass --apply to actually delete anything.
#
# Usage: scripts/dev/gc-worktrees.sh [--apply] [--integration <ref>]
#          [--min-free-gb <n>] [--delete-remote] [--prune-caches]
#          [--evidence-days <n>] [--keep <substr>]...
# See docs/engineering/worktree-gc.md for scheduling (launchd/cron) and the
# low-disk threshold workflow.
set -euo pipefail

usage() {
  cat <<'EOF'
usage: scripts/dev/gc-worktrees.sh [options]

  --apply               actually remove/delete (default: dry-run, prints the plan)
  --integration <ref>   merged target (default: $AG_INTEGRATION_BRANCH, then origin/main)
  --min-free-gb <n>     skip everything when free disk >= n GiB (0 = no check; default 0)
  --delete-remote       also delete origin/* branches merged into the integration ref
  --prune-caches        also prune the pnpm store and old .dev/evidence files
  --evidence-days <n>   keep .dev/evidence files newer than n days (default 14)
  --keep <substr>       protect worktrees/branches whose path or name contains
                        <substr> (repeatable; e.g. --keep verify-alpha5-main)
  --no-inuse-check      skip the lsof check for running processes whose cwd is
                        inside a worktree (default: check; slower on big hosts)
  -h, --help            show this help
EOF
}

APPLY=0
DELETE_REMOTE=0
PRUNE_CACHES=0
INUSE_CHECK=1
EVIDENCE_DAYS=14
MIN_FREE_GB=0
INTEGRATION=""
INTEGRATION_SOURCE="default"
KEEP=()

while [ $# -gt 0 ]; do
  case "$1" in
    --apply) APPLY=1; shift ;;
    --dry-run) APPLY=0; shift ;;
    --delete-remote) DELETE_REMOTE=1; shift ;;
    --prune-caches) PRUNE_CACHES=1; shift ;;
    --no-inuse-check) INUSE_CHECK=0; shift ;;
    --evidence-days)
      EVIDENCE_DAYS=${2:-}
      shift 2 || { usage >&2; exit 2; }
      ;;
    --evidence-days=*) EVIDENCE_DAYS=${1#*=}; shift ;;
    --min-free-gb)
      MIN_FREE_GB=${2:-}
      shift 2 || { usage >&2; exit 2; }
      ;;
    --min-free-gb=*) MIN_FREE_GB=${1#*=}; shift ;;
    --integration)
      INTEGRATION=${2:-}
      INTEGRATION_SOURCE="argument"
      shift 2 || { usage >&2; exit 2; }
      ;;
    --integration=*)
      INTEGRATION=${1#*=}
      INTEGRATION_SOURCE="argument"
      shift
      ;;
    --keep)
      KEEP+=("${2:-}")
      shift 2 || { usage >&2; exit 2; }
      ;;
    --keep=*) KEEP+=("${1#*=}"); shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "gc-worktrees: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

case "$MIN_FREE_GB" in
  ''|*[!0-9]*) echo "gc-worktrees: --min-free-gb needs a non-negative integer" >&2; exit 2 ;;
esac
case "$EVIDENCE_DAYS" in
  ''|*[!0-9]*) echo "gc-worktrees: --evidence-days needs a non-negative integer" >&2; exit 2 ;;
esac

if [ -z "$INTEGRATION" ]; then
  if [ -n "${AG_INTEGRATION_BRANCH:-}" ]; then
    INTEGRATION=$AG_INTEGRATION_BRANCH
    INTEGRATION_SOURCE="AG_INTEGRATION_BRANCH"
  else
    INTEGRATION=origin/main
  fi
fi

if ! git_dir=$(git rev-parse --path-format=absolute --git-common-dir 2>/dev/null); then
  echo "gc-worktrees: not inside a git repository" >&2
  exit 1
fi
root=$(dirname -- "$git_dir")

if ! git -C "$root" rev-parse --verify --quiet "${INTEGRATION}^{commit}" >/dev/null; then
  echo "gc-worktrees: integration ref not found: $INTEGRATION (from $INTEGRATION_SOURCE); run 'git fetch origin' or pass --integration <ref>" >&2
  exit 1
fi

disk_free_kb() {
  df -Pk "$root" | awk 'NR==2 {print $4}'
}

free_before=$(disk_free_kb)
free_before_gib=$(awk -v kb="$free_before" 'BEGIN { printf "%.1f", kb / 1048576 }')

echo "gc-worktrees: root=$root integration=$INTEGRATION mode=$([ "$APPLY" = 1 ] && echo apply || echo dry-run) free=${free_before_gib}GiB"

if [ "$MIN_FREE_GB" -gt 0 ]; then
  if [ "$((free_before / 1048576))" -ge "$MIN_FREE_GB" ]; then
    echo "gc-worktrees: disk free ${free_before_gib} GiB >= ${MIN_FREE_GB} GiB threshold; nothing to do"
    exit 0
  fi
  echo "gc-worktrees: disk free ${free_before_gib} GiB < ${MIN_FREE_GB} GiB threshold; reclaiming"
fi

is_kept() {
  local s="$1" k
  [ -n "$s" ] || return 1
  for k in ${KEEP[@]+"${KEEP[@]}"}; do
    [ -n "$k" ] || continue
    case "$s" in
      *"$k"*) return 0 ;;
    esac
  done
  return 1
}

# in_use_dirs lists cwds of running processes that live under .worktrees/ so a
# worktree with an active command (gate, test, editor shell) is never removed.
in_use_dirs=""
in_use_collected=0
collect_in_use_dirs() {
  [ "$in_use_collected" = "1" ] && return 0
  in_use_collected=1
  command -v lsof >/dev/null 2>&1 || return 0
  local out
  out=$(lsof -d cwd -Fn 2>/dev/null || true)
  in_use_dirs=$(printf '%s\n' "$out" | awk -v prefix="$root/.worktrees/" '
    /^n/ {
      cwd = substr($0, 2)
      if (index(cwd, prefix) == 1) print cwd
    }')
}

is_in_use() {
  local wt="$1" dir
  while IFS= read -r dir; do
    [ -n "$dir" ] || continue
    case "$dir" in
      "$wt"|"$wt"/*) return 0 ;;
    esac
  done <<EOF
$in_use_dirs
EOF
  return 1
}

# Worktrees that other worktrees symlink their node_modules into (e.g.
# web/node_modules -> ../verify-alpha5-main/web/node_modules) are "in use" as
# a dependency source and must be kept while such a symlink exists.
symlink_targets=""
collect_symlink_targets() {
  local link target
  for link in "$root"/.worktrees/*/web/node_modules "$root"/.worktrees/*/test/e2e/node_modules; do
    [ -L "$link" ] || continue
    target=$(readlink "$link" 2>/dev/null || true)
    [ -n "$target" ] || continue
    case "$target" in
      /*) ;;
      *)
        target=$(cd "$(dirname -- "$link")" 2>/dev/null && cd "$target" 2>/dev/null && pwd -P || true)
        ;;
    esac
    [ -n "$target" ] && symlink_targets="${symlink_targets}${target}"$'\n'
  done
}
collect_symlink_targets

is_symlink_source() {
  local wt="$1" t
  while IFS= read -r t; do
    [ -n "$t" ] || continue
    case "$t" in
      "$wt"|"$wt"/*) return 0 ;;
    esac
  done <<EOF
$symlink_targets
EOF
  return 1
}

# merged_local / merged_remote are computed once (one git call each) instead
# of per-branch merge-base calls: a branch is merged when it is reachable from
# the integration ref.
merged_local=$(git -C "$root" branch --merged "$INTEGRATION" --format='%(refname:short)' 2>/dev/null || true)
is_merged_local() {
  printf '%s\n' "$merged_local" | grep -qxF "$1"
}

removed_worktrees=0
planned_worktrees=0
failed=0
kept_dirty=0
kept_unmerged=0
kept_other=0

handle_worktree() { # <path> <branch-ref-or-empty> <locked: 0|1>
  local wt="$1" br="$2" locked="$3"
  case "$wt" in
    "$root/.worktrees/"*) ;;
    *) return 0 ;;
  esac
  if [ "$locked" = "1" ]; then
    echo "keep (git worktree lock): $wt"
    kept_other=$((kept_other + 1))
    return 0
  fi
  case "$PWD/" in
    "$wt"/*)
      echo "keep (current directory): $wt"
      kept_other=$((kept_other + 1))
      return 0
      ;;
  esac
  if is_kept "$wt" || { [ -n "$br" ] && is_kept "$br"; }; then
    echo "keep (--keep): $wt"
    kept_other=$((kept_other + 1))
    return 0
  fi
  if is_symlink_source "$wt"; then
    echo "keep (node_modules symlink source for other worktrees): $wt"
    kept_other=$((kept_other + 1))
    return 0
  fi
  local dirty
  dirty=$(git -C "$wt" status --short 2>/dev/null || true)
  if [ -n "$dirty" ]; then
    echo "keep (uncommitted changes): $wt"
    kept_dirty=$((kept_dirty + 1))
    return 0
  fi
  if [ -z "$br" ]; then
    echo "keep (detached HEAD, no branch): $wt"
    kept_other=$((kept_other + 1))
    return 0
  fi
  if ! is_merged_local "${br#refs/heads/}"; then
    echo "keep (not merged into $INTEGRATION): $wt ($br)"
    kept_unmerged=$((kept_unmerged + 1))
    return 0
  fi
  if [ "$INUSE_CHECK" = "1" ]; then
    collect_in_use_dirs
    if is_in_use "$wt"; then
      echo "keep (in use by a running process): $wt"
      kept_other=$((kept_other + 1))
      return 0
    fi
  fi
  if [ "$APPLY" = "1" ]; then
    if git -C "$root" worktree remove -- "$wt" >/dev/null 2>&1; then
      echo "removed worktree: $wt (${br#refs/heads/})"
      removed_worktrees=$((removed_worktrees + 1))
    else
      echo "skip (git worktree remove failed): $wt" >&2
      failed=$((failed + 1))
    fi
  else
    echo "would remove worktree: $wt (${br#refs/heads/})"
    planned_worktrees=$((planned_worktrees + 1))
  fi
}

wt_list=$(git -C "$root" worktree list --porcelain)
wt_path=""
wt_branch=""
wt_locked=0
while IFS= read -r line || [ -n "$line" ]; do
  case "$line" in
    "worktree "*)
      wt_path=${line#worktree }
      wt_branch=""
      wt_locked=0
      ;;
    "branch "*) wt_branch=${line#branch } ;;
    "locked"*) wt_locked=1 ;;
    "")
      if [ -n "$wt_path" ]; then
        handle_worktree "$wt_path" "$wt_branch" "$wt_locked"
        wt_path=""
      fi
      ;;
  esac
done <<EOF
$wt_list
EOF
if [ -n "$wt_path" ]; then
  handle_worktree "$wt_path" "$wt_branch" "$wt_locked"
fi

# --- merged local branches --------------------------------------------------

checked_out=$(git -C "$root" worktree list --porcelain | sed -n 's/^branch //p')
is_checked_out() {
  printf '%s\n' "$checked_out" | grep -qxF "$1"
}

branches=$(git -C "$root" for-each-ref --format='%(refname:short)' refs/heads)
removed_local=0
planned_local=0
kept_local_unmerged=0
while IFS= read -r b; do
  [ -n "$b" ] || continue
  ref="refs/heads/$b"
  if [ "$b" = "main" ] || is_checked_out "$ref"; then
    continue
  fi
  if is_kept "$b"; then
    echo "keep local branch (--keep): $b"
    continue
  fi
  if ! is_merged_local "$b"; then
    kept_local_unmerged=$((kept_local_unmerged + 1))
    continue
  fi
  if [ "$APPLY" = "1" ]; then
    if git -C "$root" branch -D -- "$b" >/dev/null 2>&1; then
      echo "removed local branch: $b"
      removed_local=$((removed_local + 1))
    else
      echo "skip (git branch -D failed): $b" >&2
      failed=$((failed + 1))
    fi
  else
    echo "would remove local branch: $b"
    planned_local=$((planned_local + 1))
  fi
done <<EOF
$branches
EOF

# --- merged remote branches (opt-in) ---------------------------------------

removed_remote=0
planned_remote=0
if [ "$DELETE_REMOTE" = "1" ]; then
  # Drop remote-tracking refs whose branch is already gone on origin, so the
  # push below never tries to delete a non-existent remote branch.
  if [ "$APPLY" = "1" ]; then
    git -C "$root" remote prune origin >/dev/null 2>&1 || true
  fi
  remote_list=$(git -C "$root" branch -r --merged "$INTEGRATION" --format='%(refname:short)' 2>/dev/null | sed 's|^origin/||')
  delete_remote=()
  while IFS= read -r r; do
    [ -n "$r" ] || continue
    case "$r" in
      HEAD|main|origin|"origin/HEAD"|"origin/main") continue ;;
    esac
    if is_kept "$r"; then
      echo "keep remote branch (--keep): origin/$r"
      continue
    fi
    if is_checked_out "refs/heads/$r"; then
      echo "keep remote branch (checked out locally): origin/$r"
      continue
    fi
    delete_remote+=("$r")
  done <<EOF
$remote_list
EOF
  if [ "${#delete_remote[@]}" -gt 0 ]; then
    if [ "$APPLY" = "1" ]; then
      if git -C "$root" push origin --delete "${delete_remote[@]}" >/dev/null 2>&1; then
        for r in "${delete_remote[@]}"; do
          echo "removed remote branch: origin/$r"
        done
        removed_remote=${#delete_remote[@]}
        git -C "$root" remote prune origin >/dev/null 2>&1 || true
      else
        echo "skip (git push origin --delete failed for ${#delete_remote[@]} merged remote branch(es))" >&2
        failed=$((failed + 1))
      fi
    else
      for r in "${delete_remote[@]}"; do
        echo "would remove remote branch: origin/$r"
      done
      planned_remote=${#delete_remote[@]}
    fi
  fi
fi

# --- optional cache/evidence pruning ---------------------------------------

pruned_files=0
planned_prune=0
prune_evidence_dir() { # <dir>
  local dir="$1"
  [ -d "$dir" ] || return 0
  local files
  files=$(find "$dir" -type f -mtime +"$EVIDENCE_DAYS" 2>/dev/null || true)
  [ -n "$files" ] || return 0
  local count
  count=$(printf '%s\n' "$files" | wc -l | tr -d ' ')
  if [ "$APPLY" = "1" ]; then
    printf '%s\n' "$files" | while IFS= read -r f; do
      [ -n "$f" ] && rm -f -- "$f"
    done
    pruned_files=$((pruned_files + count))
    echo "pruned evidence files older than ${EVIDENCE_DAYS}d: $count in $dir"
  else
    planned_prune=$((planned_prune + count))
    echo "would prune evidence files older than ${EVIDENCE_DAYS}d: $count in $dir"
  fi
}

if [ "$PRUNE_CACHES" = "1" ]; then
  if command -v pnpm >/dev/null 2>&1; then
    if [ "$APPLY" = "1" ]; then
      echo "pruning pnpm store..."
      pnpm store prune || echo "warn: pnpm store prune failed" >&2
    else
      echo "would run: pnpm store prune"
    fi
  else
    echo "pnpm not found; skipping pnpm store prune"
  fi
  prune_evidence_dir "$root/.dev/evidence"
  for d in "$root"/.worktrees/*/.dev/evidence; do
    [ -d "$d" ] && prune_evidence_dir "$d"
  done
fi

# --- report -----------------------------------------------------------------

free_after=$(disk_free_kb)
free_after_gib=$(awk -v kb="$free_after" 'BEGIN { printf "%.1f", kb / 1048576 }')

echo
echo "gc-worktrees summary ($([ "$APPLY" = 1 ] && echo apply || echo dry-run), integration=$INTEGRATION):"
if [ "$APPLY" = "1" ]; then
  echo "  worktrees removed: $removed_worktrees"
  echo "  local branches removed: $removed_local"
  echo "  remote branches removed: $removed_remote"
  echo "  evidence files pruned: $pruned_files"
else
  echo "  worktrees would be removed: $planned_worktrees"
  echo "  local branches would be removed: $planned_local"
  echo "  remote branches would be removed: $planned_remote"
  echo "  evidence files would be pruned: $planned_prune"
fi
echo "  kept: $kept_dirty dirty, $kept_unmerged unmerged worktrees, $kept_other other; $kept_local_unmerged unmerged local branches"
echo "  disk free: ${free_before_gib} GiB -> ${free_after_gib} GiB"
if [ "$failed" -gt 0 ]; then
  echo "  failures: $failed" >&2
  exit 1
fi
exit 0
