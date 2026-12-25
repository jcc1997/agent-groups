#!/usr/bin/env bash
# Create a task worktree for a branch and prepare its .dev/ sandbox.
# Usage: scripts/dev/task-new.sh <branch> [base]   (base defaults to main)
set -eu

usage() {
  echo "usage: $0 <branch> [base]" >&2
  exit 2
}

[ $# -ge 1 ] && [ $# -le 2 ] || usage
branch=$1
base=${2:-main}

script_dir=$(CDPATH= cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
git_dir=$(git rev-parse --path-format=absolute --git-common-dir)
root=$(dirname -- "$git_dir")
slug=${branch//\//-}
dir="$root/.worktrees/$slug"

if [ -e "$dir" ]; then
  echo "worktree dir already exists: $dir" >&2
  exit 1
fi
if git -C "$root" rev-parse --verify --quiet "refs/heads/$branch" >/dev/null; then
  echo "branch already exists: $branch" >&2
  exit 1
fi
if ! git -C "$root" rev-parse --verify --quiet "$base^{commit}" >/dev/null; then
  echo "base not found: $base" >&2
  exit 1
fi

mkdir -p "$root/.worktrees"
git -C "$root" worktree add -b "$branch" "$dir" "$base"

mkdir -p "$dir/.dev/bin"

cat >"$dir/.dev/bin/pnpm" <<'EOF'
#!/bin/sh
cjs="$HOME/.cache/node/corepack/v1/pnpm/10.18.3/bin/pnpm.cjs"
if [ -f "$cjs" ]; then
  exec node "$cjs" "$@"
fi
self_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
old_ifs=$IFS
IFS=:
for d in $PATH; do
  [ -n "$d" ] || continue
  [ "$d" = "$self_dir" ] && continue
  if [ -x "$d/pnpm" ] && [ ! -d "$d/pnpm" ]; then
    IFS=$old_ifs
    exec "$d/pnpm" "$@"
  fi
done
IFS=$old_ifs
echo "pnpm: not found (missing $cjs and no other pnpm on PATH)" >&2
exit 127
EOF
chmod +x "$dir/.dev/bin/pnpm"

cat >"$dir/.dev/env.sh" <<EOF
NODE24_BIN="\${NODE24_BIN:-\$HOME/.local/share/fnm/node-versions/v24.22.3/installation/bin}"
export PATH="$dir/.dev/bin:\$NODE24_BIN:\$PATH" COREPACK_ENABLE_PROJECT_SPEC=0
EOF

# Copy the task rules and Brief template from the main root when it has them,
# otherwise from this checkout's scripts/dev.
src_dir="$root/scripts/dev"
if [ ! -f "$src_dir/common.md" ] || [ ! -f "$src_dir/brief-template.md" ]; then
  src_dir="$script_dir"
fi
cp "$src_dir/common.md" "$dir/.dev/common.md"
cp "$src_dir/brief-template.md" "$dir/.dev/brief.md"

deps_note="web + e2e ok"
if [ -f "$dir/web/pnpm-lock.yaml" ]; then
  echo "installing web dependencies..."
  if ! (cd "$dir/web" && . "$dir/.dev/env.sh" && pnpm install --frozen-lockfile --prefer-offline); then
    deps_note="web deps install failed; rerun it in $dir/web"
    echo "warning: $deps_note" >&2
  fi
else
  echo "skip web deps: no $dir/web/pnpm-lock.yaml"
  deps_note="no web deps"
fi

if [ -f "$dir/test/e2e/package-lock.json" ]; then
  if [ -d "$root/test/e2e/node_modules" ]; then
    if [ "$(uname -s)" = Darwin ]; then
      cp -Rc "$root/test/e2e/node_modules" "$dir/test/e2e/node_modules"
    else
      cp -R "$root/test/e2e/node_modules" "$dir/test/e2e/node_modules"
    fi
  else
    echo "skip e2e node_modules: $root/test/e2e/node_modules not found"
  fi
else
  echo "skip e2e node_modules: no $dir/test/e2e/package-lock.json"
fi

echo
echo "worktree: $dir"
echo "branch:   $branch (base $base)"
echo "deps:     $deps_note"
echo "next:     write $dir/.dev/brief.md, then run '. .dev/env.sh' in each shell"
