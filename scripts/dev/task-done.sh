#!/usr/bin/env bash
# Remove a task worktree and drop its branch if it is merged.
# Usage: scripts/dev/task-done.sh <branch>
set -eu

usage() {
  echo "usage: $0 <branch>" >&2
  exit 2
}

[ $# -eq 1 ] || usage
branch=$1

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

git -C "$root" worktree remove "$dir"

if git -C "$root" branch --merged | sed 's/^[*+ ]*//' | grep -Fxq -- "$branch"; then
  git -C "$root" branch -d "$branch"
else
  echo "kept branch $branch: not merged (delete it yourself once it is)"
fi

echo "removed worktree: $dir"
