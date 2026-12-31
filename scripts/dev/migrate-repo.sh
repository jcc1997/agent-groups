#!/usr/bin/env bash
# Prepare / repair a work-mac repo move out of ~/Desktop (macOS TCC protected)
# to ~/agent-group (#90 T90a).
#
# Two steps, both safe to run repeatedly:
#   1. before the move (dry-run inventory, the default):
#        scripts/dev/migrate-repo.sh --from <old> --to <new>
#      prints worktree count, dirty/unmerged worktrees, absolute node_modules
#      symlinks pointing at the old path, .dev/env.sh / gitdir pointer counts.
#   2. after `mv <old> <new>` (or in one go with --move):
#        scripts/dev/migrate-repo.sh --apply [--move]
#      runs `git worktree repair <path>` for every linked worktree, rewrites
#      absolute node_modules symlinks that point at the old path into relative
#      symlinks, rewrites the old path inside .dev/env.sh, then prints
#      `git worktree list` counts + a summary.
#
# Safety: the old directory is never deleted; --to must not exist (or must be
# empty) before the move; --apply refuses when dirty/unmerged worktrees exist
# unless --allow-dirty is passed. Default is dry-run: --apply is required to
# change anything.
set -euo pipefail

usage() {
  cat <<'EOF'
usage: scripts/dev/migrate-repo.sh [options]

  --from <dir>     old repo path (default: $HOME/Desktop/agent/agent-group)
  --to <dir>       new repo path (default: $HOME/agent-group)
  --check          inventory only, no changes (same as the default dry-run)
  --apply          repair after the move (run in/against --to): git worktree
                   repair per linked worktree, relative node_modules symlinks,
                   .dev/env.sh path rewrite, final worktree list summary
  --move           with --apply: mv --from to --to first (default: off; the
                   usual window flow is to run `mv` yourself then --apply)
  --allow-dirty    with --apply: proceed despite dirty/unmerged worktrees
  -h, --help       show this help
EOF
}

FROM=""
TO=""
APPLY=0
MOVE=0
ALLOW_DIRTY=0

while [ $# -gt 0 ]; do
  case "$1" in
    --from)
      FROM=${2:-}
      shift 2 || { usage >&2; exit 2; }
      ;;
    --from=*) FROM=${1#*=}; shift ;;
    --to)
      TO=${2:-}
      shift 2 || { usage >&2; exit 2; }
      ;;
    --to=*) TO=${1#*=}; shift ;;
    --check) shift ;;
    --apply) APPLY=1; shift ;;
    --move) MOVE=1; shift ;;
    --allow-dirty) ALLOW_DIRTY=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "migrate-repo: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

[ -n "$FROM" ] || FROM="$HOME/Desktop/agent/agent-group"
[ -n "$TO" ] || TO="$HOME/agent-group"
FROM=${FROM%/}
TO=${TO%/}

if [ "$MOVE" = "1" ] && [ "$APPLY" != "1" ]; then
  echo "migrate-repo: --move only makes sense with --apply" >&2
  exit 2
fi

die() {
  echo "migrate-repo: $*" >&2
  exit 1
}

is_git_repo() { # <dir>
  [ -d "$1" ] && git -C "$1" rev-parse --git-common-dir >/dev/null 2>&1
}

dir_empty() { # <dir>
  [ -d "$1" ] && [ -z "$(ls -A "$1" 2>/dev/null)" ]
}

# integration_merge_ref picks the ref used for the "merged" check: explicit
# $AG_INTEGRATION_BRANCH, then origin/main, then main.
integration_merge_ref() { # <repo-root>
  local candidate
  for candidate in ${AG_INTEGRATION_BRANCH:-} origin/main main; do
    [ -n "$candidate" ] || continue
    if git -C "$1" rev-parse --verify --quiet "${candidate}^{commit}" >/dev/null 2>&1; then
      printf '%s\n' "$candidate"
      return 0
    fi
  done
  printf '%s\n' ""
}

# --- worktree helpers -------------------------------------------------------

# worktree_rows prints one "<path><TAB><branch-or-empty>" per linked worktree
# (worktrees under <root>/.worktrees/) from `git worktree list --porcelain`.
worktree_rows() { # <repo-root>
  local root="$1" list path branch
  list=$(git -C "$root" worktree list --porcelain 2>/dev/null || true)
  path=""
  branch=""
  while IFS= read -r line || [ -n "$line" ]; do
    case "$line" in
      "worktree "*)
        path=${line#worktree }
        branch=""
        ;;
      "branch "*) branch=${line#branch } ;;
      "")
        if [ -n "$path" ]; then
          case "$path" in
            "$root/.worktrees/"*) printf '%s\t%s\n' "$path" "$branch" ;;
          esac
          path=""
        fi
        ;;
    esac
  done <<EOF
$list
EOF
  if [ -n "$path" ]; then
    case "$path" in
      "$root/.worktrees/"*) printf '%s\t%s\n' "$path" "$branch" ;;
    esac
  fi
}

# worktree_state prints the dirty and unmerged linked worktrees of <root>.
# Sets DIRTY_WORKTREES / UNMERGED_WORKTREES (newline separated "path (branch)").
DIRTY_WORKTREES=""
UNMERGED_WORKTREES=""
worktree_state() { # <repo-root>
  local root="$1" merge_ref merged row path branch dirty
  DIRTY_WORKTREES=""
  UNMERGED_WORKTREES=""
  merge_ref=$(integration_merge_ref "$root")
  merged=""
  if [ -n "$merge_ref" ]; then
    merged=$(git -C "$root" branch --merged "$merge_ref" --format='%(refname:short)' 2>/dev/null || true)
  fi
  while IFS= read -r row; do
    [ -n "$row" ] || continue
    path=${row%%	*}
    branch=${row#*	}
    dirty=$(git -C "$path" status --short 2>/dev/null || true)
    if [ -n "$dirty" ]; then
      DIRTY_WORKTREES="${DIRTY_WORKTREES}${path} (${branch#refs/heads/})"$'\n'
    fi
    if [ -z "$branch" ]; then
      UNMERGED_WORKTREES="${UNMERGED_WORKTREES}${path} (detached HEAD)"$'\n'
    else
      local name=${branch#refs/heads/}
      if ! printf '%s\n' "$merged" | grep -qxF "$name"; then
        UNMERGED_WORKTREES="${UNMERGED_WORKTREES}${path} (${name})"$'\n'
      fi
    fi
  done <<EOF
$(worktree_rows "$root")
EOF
}

count_lines() { # <text>
  if [ -z "$1" ]; then
    printf '0\n'
  else
    printf '%s\n' "$1" | grep -c . || true
  fi
}

print_list() { # <header> <newline-separated items>
  local header="$1" items="$2" line
  echo "${header}: $(count_lines "$items")"
  while IFS= read -r line; do
    [ -n "$line" ] || continue
    echo "  - $line"
  done <<EOF
$items
EOF
}

# abs_symlinks prints "<link> -> <target>" for node_modules symlinks inside
# .worktrees/* that point at an absolute path under <from>.
abs_symlinks() { # <root> <from>
  local root="$1" from="$2" link target
  for link in "$root"/.worktrees/*/web/node_modules "$root"/.worktrees/*/test/e2e/node_modules; do
    [ -L "$link" ] || continue
    target=$(readlink "$link" 2>/dev/null || true)
    case "$target" in
      "$from"/*) printf '%s -> %s\n' "$link" "$target" ;;
    esac
  done
}

# env_files_with_old_path prints .dev/env.sh files that mention the old path.
env_files_with_old_path() { # <root> <from>
  local root="$1" from="$2" f
  for f in "$root/.dev/env.sh" "$root"/.worktrees/*/.dev/env.sh; do
    [ -f "$f" ] || continue
    if grep -qF "$from" "$f" 2>/dev/null; then
      printf '%s\n' "$f"
    fi
  done
}

env_files_total() { # <root>
  local root="$1" f n=0
  for f in "$root/.dev/env.sh" "$root"/.worktrees/*/.dev/env.sh; do
    [ -f "$f" ] || continue
    n=$((n + 1))
  done
  printf '%s\n' "$n"
}

# gitdir_refs_with_old_path counts .git/worktrees/*/gitdir files that still
# point into <from>.
gitdir_refs_with_old_path() { # <root> <from>
  local root="$1" from="$2" gd n=0
  for gd in "$root"/.git/worktrees/*/gitdir; do
    [ -f "$gd" ] || continue
    if grep -qF "$from" "$gd" 2>/dev/null; then
      n=$((n + 1))
    fi
  done
  printf '%s\n' "$n"
}

print_inventory() { # <root> <from> <to>
  local root="$1" from="$2" to="$3" rows n_rows n_linked
  rows=$(worktree_rows "$root")
  n_linked=$(count_lines "$rows")
  n_rows=$(git -C "$root" worktree list --porcelain 2>/dev/null | grep -c '^worktree ' || true)
  worktree_state "$root"
  echo "worktrees: $n_rows ($n_linked linked under .worktrees/)"
  print_list "dirty worktrees" "$DIRTY_WORKTREES"
  print_list "unmerged worktrees" "$UNMERGED_WORKTREES"
  print_list "node_modules absolute symlinks" "$(abs_symlinks "$root" "$from")"
  echo "dev/env.sh with old path: $(count_lines "$(env_files_with_old_path "$root" "$from")") (of $(env_files_total "$root"))"
  echo "gitdir pointers referencing old path: $(gitdir_refs_with_old_path "$root" "$from")"
  echo "target: $to (exists: $([ -e "$to" ] && echo yes || echo no))"
}

refuse_if_dirty() { # <root> <label>
  worktree_state "$1"
  local n_dirty n_unmerged
  n_dirty=$(count_lines "$DIRTY_WORKTREES")
  n_unmerged=$(count_lines "$UNMERGED_WORKTREES")
  if [ "$n_dirty" -gt 0 ] || [ "$n_unmerged" -gt 0 ]; then
    print_list "dirty worktrees" "$DIRTY_WORKTREES"
    print_list "unmerged worktrees" "$UNMERGED_WORKTREES"
    if [ "$ALLOW_DIRTY" != "1" ]; then
      die "$2: refusing --apply: $n_dirty dirty, $n_unmerged unmerged worktree(s); clean/merge them first or pass --allow-dirty"
    fi
    echo "migrate-repo: --allow-dirty: continuing with $n_dirty dirty, $n_unmerged unmerged worktree(s)"
  fi
}

# --- mode: check (default dry-run) -----------------------------------------

if [ "$APPLY" = "0" ]; then
  if ! is_git_repo "$FROM"; then
    die "source repo not found: $FROM (pass --from <dir>)"
  fi
  if [ -e "$TO" ] && ! dir_empty "$TO"; then
    die "target exists and is not empty: $TO (refusing to plan over it)"
  fi
  echo "migrate-repo: from=$FROM to=$TO mode=check"
  echo "migrate-repo: root=$FROM"
  print_inventory "$FROM" "$FROM" "$TO"
  exit 0
fi

# --- mode: apply ------------------------------------------------------------

if [ "$MOVE" = "1" ]; then
  if ! is_git_repo "$FROM"; then
    die "source repo not found: $FROM (pass --from <dir>)"
  fi
  if [ -e "$TO" ] && ! dir_empty "$TO"; then
    die "target exists and is not empty: $TO (refusing to move over it)"
  fi
  echo "migrate-repo: from=$FROM to=$TO mode=apply move=yes"
  echo "migrate-repo: root=$FROM"
  refuse_if_dirty "$FROM" "--move preflight"
  if [ -d "$TO" ]; then
    rmdir "$TO" 2>/dev/null || die "cannot remove empty target directory: $TO"
  fi
  mkdir -p "$(dirname -- "$TO")" || die "cannot create parent directory of target: $(dirname -- "$TO")"
  mv "$FROM" "$TO" || die "mv $FROM $TO failed"
  echo "moved: $FROM -> $TO"
else
  if ! is_git_repo "$TO"; then
    die "target repo not found: $TO (move the repo first or pass --move)"
  fi
  if [ -e "$FROM" ]; then
    die "both --from and --to exist: $FROM and $TO (move first or pass --move)"
  fi
  echo "migrate-repo: from=$FROM to=$TO mode=apply move=no"
fi

root=$TO
echo "migrate-repo: root=$root"

# 1. repair every linked worktree: pass the path explicitly; a bare
#    `git worktree repair` cannot find worktrees whose stored gitdir is stale.
repair_paths=""
add_repair_path() {
  local p="$1"
  [ -n "$p" ] || return 0
  [ -d "$p" ] || return 0
  case "$repair_paths" in
    *"$p"$'\n'*) return 0 ;;
  esac
  repair_paths="${repair_paths}${p}"$'\n'
}
if [ -d "$root/.git/worktrees" ]; then
  for gd in "$root"/.git/worktrees/*/gitdir; do
    [ -f "$gd" ] || continue
    old_wt=$(cat "$gd" 2>/dev/null || true)
    old_wt=${old_wt%$'\n'}
    case "$old_wt" in
      "$FROM"/*) new_wt="${TO}${old_wt#"$FROM"}" ;;
      *) new_wt="$old_wt" ;;
    esac
    add_repair_path "${new_wt%/.git}"
  done
fi
for d in "$root"/.worktrees/*; do
  [ -d "$d" ] || continue
  [ -e "$d/.git" ] || continue
  add_repair_path "$d"
done

repaired=0
if [ -n "$repair_paths" ]; then
  # one repair call handles all existing worktrees (batch)
  repair_args=()
  while IFS= read -r p; do
    [ -n "$p" ] || continue
    repair_args+=("$p")
  done <<EOF
$repair_paths
EOF
  if git -C "$root" worktree repair "${repair_args[@]}" >/dev/null 2>&1; then
    repaired=${#repair_args[@]}
    echo "repaired worktrees: $repaired"
  else
    # fall back to one call per path so a single bad path cannot block others
    for p in "${repair_args[@]}"; do
      if git -C "$root" worktree repair "$p" >/dev/null 2>&1; then
        repaired=$((repaired + 1))
      else
        echo "warn: git worktree repair failed: $p" >&2
      fi
    done
    echo "repaired worktrees: $repaired (per-path fallback)"
  fi
fi

# 2. dirty/unmerged guard (worktree links work again after the repair above)
refuse_if_dirty "$root" "post-move"

# 3. rewrite absolute node_modules symlinks that point into the old path
symlinks_rewritten=0
for link in "$root"/.worktrees/*/web/node_modules "$root"/.worktrees/*/test/e2e/node_modules; do
  [ -L "$link" ] || continue
  target=$(readlink "$link" 2>/dev/null || true)
  case "$target" in
    "$FROM"/*) new_target="${TO}${target#"$FROM"}" ;;
    *) continue ;;
  esac
  if [ ! -e "$new_target" ]; then
    echo "warn: symlink target missing after move, left as is: $link -> $new_target" >&2
    continue
  fi
  rel=$(python3 - "$new_target" "$link" <<'PY'
import os
import sys
print(os.path.relpath(sys.argv[1], os.path.dirname(sys.argv[2])))
PY
)
  ln -sfn "$rel" "$link"
  echo "rewrote symlink: $link -> $rel"
  symlinks_rewritten=$((symlinks_rewritten + 1))
done

# 4. rewrite .dev/env.sh files that mention the old path
env_rewritten=0
while IFS= read -r f; do
  [ -n "$f" ] || continue
  OLD="$FROM" NEW="$TO" python3 - "$f" <<'PY'
import os
import sys

path = sys.argv[1]
old = os.environ["OLD"]
new = os.environ["NEW"]
with open(path, "r", encoding="utf-8") as fh:
    text = fh.read()
if old in text:
    with open(path, "w", encoding="utf-8") as fh:
        fh.write(text.replace(old, new))
PY
  echo "rewrote env.sh: $f"
  env_rewritten=$((env_rewritten + 1))
done <<EOF
$(env_files_with_old_path "$root" "$FROM")
EOF

# 5. final worktree list + summary
final_rows=$(worktree_rows "$root")
final_total=$(git -C "$root" worktree list --porcelain 2>/dev/null | grep -c '^worktree ' || true)
worktree_state "$root"

echo
echo "migrate-repo summary (apply, root=$root):"
echo "  worktrees: $final_total ($(count_lines "$final_rows") linked under .worktrees/)"
echo "  repaired worktrees: $repaired"
echo "  symlinks rewritten: $symlinks_rewritten"
echo "  env.sh rewritten: $env_rewritten"
echo "  dirty worktrees: $(count_lines "$DIRTY_WORKTREES"); unmerged worktrees: $(count_lines "$UNMERGED_WORKTREES")"
echo "  gitdir pointers still referencing old path: $(gitdir_refs_with_old_path "$root" "$FROM")"
echo "  old path still present: $([ -e "$FROM" ] && echo yes || echo no)"
exit 0
