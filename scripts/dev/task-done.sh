#!/usr/bin/env bash
# Remove a task worktree and drop its branch if it is merged into the
# configured integration ref.
# Usage: scripts/dev/task-done.sh <branch> [integration]
#   integration precedence: 2nd argument > $AG_INTEGRATION_BRANCH > origin/restart.
#   The merge check is against that ref, not the current checkout HEAD.
set -eu

usage() {
  echo "usage: $0 <branch> [integration]" >&2
  exit 2
}

[ $# -ge 1 ] && [ $# -le 2 ] || usage
branch=$1
if [ $# -eq 2 ]; then
  integration=$2
  integration_source="argument"
elif [ -n "${AG_INTEGRATION_BRANCH:-}" ]; then
  integration=$AG_INTEGRATION_BRANCH
  integration_source="AG_INTEGRATION_BRANCH"
else
  integration="origin/restart"
  integration_source="default"
fi

git_dir=$(git rev-parse --path-format=absolute --git-common-dir)
root=$(dirname -- "$git_dir")
slug=${branch//\//-}
dir="$root/.worktrees/$slug"

if [ ! -d "$dir" ]; then
  echo "no worktree at $dir; nothing to do"
  exit 0
fi

dirty=$(git -C "$dir" status --short)
if [ -n "$dirty" ]; then
  echo "refusing to remove $dir: uncommitted changes" >&2
  printf '%s\n' "$dirty" >&2
  exit 1
fi

integration_ref=""
if git -C "$root" rev-parse --verify --quiet "${integration}^{commit}" >/dev/null; then
  integration_ref=$integration
elif [ "$integration_source" != "default" ]; then
  echo "integration ref not found: $integration (from $integration_source); worktree left in place" >&2
  exit 1
fi

git -C "$root" worktree remove "$dir"

if ! git -C "$root" rev-parse --verify --quiet "refs/heads/$branch" >/dev/null; then
  echo "removed worktree: $dir"
  exit 0
fi

if [ -z "$integration_ref" ]; then
  echo "kept branch $branch: cannot determine integration ref (origin/restart not found; set AG_INTEGRATION_BRANCH or pass [integration])"
elif git -C "$root" merge-base --is-ancestor "refs/heads/$branch" "$integration_ref"; then
  # Verified merged against the configured integration ref above; -D avoids
  # git branch -d re-checking against whatever the root checkout has active.
  git -C "$root" branch -D -- "$branch" >/dev/null
else
  echo "kept branch $branch: not merged into $integration_ref (delete it yourself once it is)"
fi

echo "removed worktree: $dir"
