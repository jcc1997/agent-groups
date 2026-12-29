#!/usr/bin/env bash
# Regression tests for scripts/dev/task-new.sh and scripts/dev/task-done.sh
# (ENG-09).
#
# All git repos, worktrees, node/pnpm stubs and corepack caches live under a
# throwaway temp dir. Nothing here touches the real repo's worktrees, the
# real home cache, or ~/.agent-groups. No network access is used.
#
# Covers:
#   - task-new default base is origin/main (AG_TASK_BASE overrides it),
#     explicit local/remote base still works, missing base errors clearly.
#   - generated .dev/env.sh and .dev/bin/pnpm have no machine-specific
#     Node/pnpm paths or versions; Node major is read from .nvmrc and pnpm
#     version from web/package.json packageManager, with clear errors on
#     mismatch and a PATH fallback when packageManager is absent.
#   - task-done judges merged against the configured integration ref
#     (2nd arg > AG_INTEGRATION_BRANCH > origin/main), not the current
#     checkout HEAD, and explains when the integration ref cannot be found.
#
# Run: bash scripts/test-dev-task-scripts.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
TMPBASE="${TMPDIR:-/tmp}"
TMPBASE="${TMPBASE%/}"
T="$(mktemp -d "$TMPBASE/ag-dev-task-scripts-test.XXXXXX")"
T="$(cd "$T" && pwd -P)"
cleanup() { rm -rf "$T"; }
trap cleanup EXIT

FAILURES=0
fail() { echo "FAIL: $*" >&2; FAILURES=$((FAILURES + 1)); }
ok() { echo "ok: $*"; }

RC=0
OUT=""
ERR=""
run_cmd() {
  set +e
  "$@" >"$T/last.out" 2>"$T/last.err"
  RC=$?
  set -e
  OUT="$(cat "$T/last.out")"
  ERR="$(cat "$T/last.err")"
}
run_in() {
  local dir="$1"
  shift
  set +e
  (cd "$dir" && "$@") >"$T/last.out" 2>"$T/last.err"
  RC=$?
  set -e
  OUT="$(cat "$T/last.out")"
  ERR="$(cat "$T/last.err")"
}

expect_rc0() {
  local desc="$1"
  shift
  run_cmd "$@"
  if [ "$RC" -ne 0 ]; then
    fail "$desc: expected exit 0, got $RC; stderr: $ERR"
  else
    ok "$desc"
  fi
}
expect_rc_nonzero() {
  local desc="$1"
  shift
  run_cmd "$@"
  if [ "$RC" -eq 0 ]; then
    fail "$desc: expected non-zero exit; stdout: $OUT"
  else
    ok "$desc"
  fi
}
expect_in_rc0() {
  local desc="$1" dir="$2"
  shift 2
  run_in "$dir" "$@"
  if [ "$RC" -ne 0 ]; then
    fail "$desc: expected exit 0, got $RC; stderr: $ERR"
  else
    ok "$desc"
  fi
}
expect_in_rc_nonzero() {
  local desc="$1" dir="$2"
  shift 2
  run_in "$dir" "$@"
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
assert_not_contains() {
  local desc="$1" hay="$2" needle="$3"
  case "$hay" in
    *"$needle"*) fail "$desc: unexpected [$needle] in: $hay" ;;
    *) ok "$desc" ;;
  esac
}
assert_file() {
  local desc="$1" path="$2"
  if [ -f "$path" ]; then ok "$desc"; else fail "$desc: missing file $path"; fi
}
assert_no_file() {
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

# Isolate git from the developer's global config (signing, hooks, etc.).
export GIT_CONFIG_GLOBAL="$T/gitconfig"
git config --file "$GIT_CONFIG_GLOBAL" user.name "dev-task-test"
git config --file "$GIT_CONFIG_GLOBAL" user.email "dev-task-test@example.invalid"
git config --file "$GIT_CONFIG_GLOBAL" commit.gpgsign false
git config --file "$GIT_CONFIG_GLOBAL" advice.detachedHead false

REAL_NODE="$(command -v node || true)"
[ -n "$REAL_NODE" ] || { echo "FAIL: node not found (needed for test stubs)" >&2; exit 1; }
BASH_BIN="$(command -v bash)"

UTILS="$T/utils"
mkdir -p "$UTILS"
for tool in dirname sed head tr grep cut; do
  real="$(command -v "$tool" || true)"
  [ -n "$real" ] && ln -sf "$real" "$UTILS/$tool"
done

mk_node_stub() { # <dir> <version>
  local dir="$1" version="$2"
  mkdir -p "$dir"
  cat >"$dir/node" <<EOF
#!/bin/sh
case "\${1:-}" in
  -v|--version) echo "$version"; exit 0 ;;
esac
exec "$REAL_NODE" "\$@"
EOF
  chmod +x "$dir/node"
}
mk_node_stub "$T/node24" "v24.22.3"
mk_node_stub "$T/node20" "v20.19.6"

mk_pnpm_stub() { # <dir> <version>
  local dir="$1" version="$2"
  mkdir -p "$dir"
  cat >"$dir/pnpm" <<EOF
#!/bin/sh
if [ "\${1:-}" = "--version" ] || [ "\${1:-}" = "-v" ]; then
  echo "$version"
  exit 0
fi
echo "stub-pnpm $version: \$*"
EOF
  chmod +x "$dir/pnpm"
}
mk_pnpm_stub "$T/pnpm10" "10.18.3"
mk_pnpm_stub "$T/pnpm9" "9.9.9"

mkdir -p "$T/emptyhome" "$T/emptycorepack"

# Seed a repo that holds the current scripts under test, a minimal web/
# package.json, and .nvmrc. Push main (and an alt branch dev when requested)
# to a bare remote.
# setup_repo <base-dir> <with-alt: yes|no>
setup_repo() {
  local base="$1" with_alt="$2"
  local seed="$base/seed" bare="$base/remote.git"
  mkdir -p "$base"
  git init --bare -q "$bare"
  git -C "$bare" symbolic-ref HEAD refs/heads/main
  git init -q -b main "$seed"
  git -C "$seed" config user.name "dev-task-test"
  git -C "$seed" config user.email "dev-task-test@example.invalid"
  git -C "$seed" config commit.gpgsign false
  mkdir -p "$seed/scripts/dev" "$seed/web"
  cp "$ROOT/scripts/dev/task-new.sh" "$seed/scripts/dev/task-new.sh"
  cp "$ROOT/scripts/dev/task-done.sh" "$seed/scripts/dev/task-done.sh"
  cp "$ROOT/scripts/dev/common.md" "$seed/scripts/dev/common.md"
  cp "$ROOT/scripts/dev/brief-template.md" "$seed/scripts/dev/brief-template.md"
  chmod +x "$seed/scripts/dev/task-new.sh" "$seed/scripts/dev/task-done.sh"
  printf '24\n' >"$seed/.nvmrc"
  cat >"$seed/web/package.json" <<'JSON'
{
  "name": "fixture-web",
  "private": true,
  "packageManager": "pnpm@10.18.3"
}
JSON
  git -C "$seed" add -A
  git -C "$seed" commit -qm "initial"
  if [ "$with_alt" = yes ]; then
    git -C "$seed" checkout -q -b dev
    printf 'dev\n' >"$seed/dev-only.txt"
    git -C "$seed" add dev-only.txt
    git -C "$seed" commit -qm "dev work"
    git -C "$seed" checkout -q main
    printf 'main\n' >"$seed/main-only.txt"
    git -C "$seed" add main-only.txt
    git -C "$seed" commit -qm "main work"
    git -C "$seed" remote add origin "$bare"
    git -C "$seed" push -q origin main dev
  else
    printf 'main\n' >"$seed/main-only.txt"
    git -C "$seed" add main-only.txt
    git -C "$seed" commit -qm "main work"
    git -C "$seed" remote add origin "$bare"
    git -C "$seed" push -q origin main
  fi
  git clone -q "$bare" "$base/work"
  git -C "$base/work" config user.name "dev-task-test"
  git -C "$base/work" config user.email "dev-task-test@example.invalid"
  git -C "$base/work" config commit.gpgsign false
}

# ---------------------------------------------------------------------------
# task-new.sh: base selection
# ---------------------------------------------------------------------------
R1="$T/r1"
setup_repo "$R1" yes
WORK="$R1/work"
TASK_NEW="$WORK/scripts/dev/task-new.sh"

expect_in_rc0 "task-new default base succeeds" "$WORK" \
  env AG_NODE_BIN="$T/node24" "$TASK_NEW" feat/from-default
assert_contains "default base is origin/main" "$OUT" "(base origin/main)"
assert_file "default worktree uses main content" "$WORK/.worktrees/feat-from-default/main-only.txt"
assert_no_file "default worktree is not based on dev" "$WORK/.worktrees/feat-from-default/dev-only.txt"
if [ "$(git -C "$WORK" rev-parse feat/from-default)" = "$(git -C "$WORK" rev-parse origin/main)" ]; then
  ok "default branch commit equals origin/main"
else
  fail "default branch commit equals origin/main"
fi

expect_in_rc0 "task-new explicit remote base succeeds" "$WORK" \
  env AG_NODE_BIN="$T/node24" "$TASK_NEW" feat/explicit origin/dev
assert_contains "explicit remote base reported" "$OUT" "(base origin/dev)"
assert_file "explicit worktree uses dev content" "$WORK/.worktrees/feat-explicit/dev-only.txt"
assert_no_file "explicit worktree is not based on main" "$WORK/.worktrees/feat-explicit/main-only.txt"

git -C "$WORK" branch local-base origin/dev
expect_in_rc0 "task-new explicit local branch base succeeds" "$WORK" \
  env AG_NODE_BIN="$T/node24" "$TASK_NEW" feat/local local-base
assert_file "local-base worktree uses dev content" "$WORK/.worktrees/feat-local/dev-only.txt"

expect_in_rc_nonzero "task-new explicit missing base fails" "$WORK" \
  env AG_NODE_BIN="$T/node24" "$TASK_NEW" feat/missing does/not/exist
assert_contains "missing base error is clear" "$ERR" "base not found: does/not/exist"
assert_no_file "missing base leaves no worktree" "$WORK/.worktrees/feat-missing"

expect_in_rc0 "task-new AG_TASK_BASE overrides default" "$WORK" \
  env AG_NODE_BIN="$T/node24" AG_TASK_BASE=origin/dev "$TASK_NEW" feat/envbase
assert_contains "AG_TASK_BASE base reported" "$OUT" "(base origin/dev)"
assert_file "AG_TASK_BASE worktree uses dev content" "$WORK/.worktrees/feat-envbase/dev-only.txt"

# Default base not found: must error clearly instead of falling back to another base.
R2="$T/r2"
setup_repo "$R2" no
WORK2="$R2/work"
git -C "$WORK2" update-ref -d refs/remotes/origin/main
expect_in_rc_nonzero "task-new missing default base fails" "$WORK2" \
  env AG_NODE_BIN="$T/node24" "$WORK2/scripts/dev/task-new.sh" feat/no-default
assert_contains "missing default base names origin/main" "$ERR" "origin/main"
assert_no_file "missing default base leaves no worktree" "$WORK2/.worktrees/feat-no-default"

# ---------------------------------------------------------------------------
# Generated env.sh / pnpm wrapper: portable version resolution
# ---------------------------------------------------------------------------
FEAT_WT="$WORK/.worktrees/feat-from-default"
ENV_SH="$FEAT_WT/.dev/env.sh"
WRAPPER="$FEAT_WT/.dev/bin/pnpm"
ENV_BODY="$(cat "$ENV_SH" 2>/dev/null || true)"
WRAPPER_BODY="$(cat "$WRAPPER" 2>/dev/null || true)"

assert_not_contains "env.sh has no hardcoded fnm node version" "$ENV_BODY" "v24.22.3"
assert_not_contains "env.sh has no hardcoded pnpm cache version" "$ENV_BODY" "10.18.3"
assert_not_contains "pnpm wrapper has no hardcoded pnpm version" "$WRAPPER_BODY" "10.18.3"
assert_not_contains "pnpm wrapper has no hardcoded fnm path" "$WRAPPER_BODY" "fnm/node-versions"

# env.sh finds Node 24 dynamically (fnm layout under HOME) when PATH only has 20.
FAKEHOME="$T/fakehome"
mkdir -p "$FAKEHOME/.local/share/fnm/node-versions/v24.99.0/installation/bin"
mk_node_stub "$FAKEHOME/.local/share/fnm/node-versions/v24.99.0/installation/bin" "v24.99.0"
expect_rc0 "env.sh discovers Node 24 from fnm layout" \
  env -i HOME="$FAKEHOME" PATH="$T/node20:$UTILS" \
  "$BASH_BIN" -c '. "$1" && node -v' _ "$ENV_SH"
assert_contains "env.sh selected discovered Node 24" "$OUT" "v24.99.0"

expect_rc_nonzero "env.sh errors clearly when Node 24 is missing" \
  env -i HOME="$T/emptyhome" PATH="$T/node20:$UTILS" \
  "$BASH_BIN" -c '. "$1"' _ "$ENV_SH"
assert_contains "env.sh error names required Node major" "$ERR" "Node 24"
assert_contains "env.sh error mentions .nvmrc" "$ERR" ".nvmrc"

# Build isolated roots that reuse the generated wrapper with a chosen
# web/package.json packageManager value.
mk_wrap_root() { # <dir> <packageManager-or-empty>
  local dir="$1" spec="${2:-}"
  mkdir -p "$dir/.dev/bin" "$dir/web"
  cp "$WRAPPER" "$dir/.dev/bin/pnpm"
  chmod +x "$dir/.dev/bin/pnpm"
  printf '24\n' >"$dir/.nvmrc"
  if [ -n "$spec" ]; then
    printf '{\n  "name": "fixture-web",\n  "packageManager": "%s"\n}\n' "$spec" >"$dir/web/package.json"
  else
    printf '{\n  "name": "fixture-web"\n}\n' >"$dir/web/package.json"
  fi
}

W_MATCH="$T/w-match"
mk_wrap_root "$W_MATCH" "pnpm@10.18.3"
expect_rc0 "pnpm wrapper uses matching pnpm from PATH" \
  env -i PATH="$T/node24:$T/pnpm10:$UTILS" HOME="$T/emptyhome" COREPACK_HOME="$T/emptycorepack" \
  "$W_MATCH/.dev/bin/pnpm" install
assert_contains "matching pnpm executed" "$OUT" "stub-pnpm 10.18.3: install"

W_MISMATCH="$T/w-mismatch"
mk_wrap_root "$W_MISMATCH" "pnpm@10.18.3"
expect_rc_nonzero "pnpm wrapper rejects mismatched pnpm from PATH" \
  env -i PATH="$T/node24:$T/pnpm9:$UTILS" HOME="$T/emptyhome" COREPACK_HOME="$T/emptycorepack" \
  "$W_MISMATCH/.dev/bin/pnpm" install
assert_contains "mismatch error names required version" "$ERR" "10.18.3"
assert_contains "mismatch error names found version" "$ERR" "9.9.9"

W_MISSING="$T/w-missing"
mk_wrap_root "$W_MISSING" "pnpm@10.18.3"
expect_rc_nonzero "pnpm wrapper errors clearly when pnpm is missing" \
  env -i PATH="$T/node24:$UTILS" HOME="$T/emptyhome" COREPACK_HOME="$T/emptycorepack" \
  "$W_MISSING/.dev/bin/pnpm" install
assert_contains "missing pnpm error names packageManager version" "$ERR" "10.18.3"

W_FALLBACK="$T/w-fallback"
mk_wrap_root "$W_FALLBACK" ""
expect_rc0 "pnpm wrapper falls back to PATH pnpm without packageManager" \
  env -i PATH="$T/node24:$T/pnpm9:$UTILS" HOME="$T/emptyhome" COREPACK_HOME="$T/emptycorepack" \
  "$W_FALLBACK/.dev/bin/pnpm" install
assert_contains "fallback pnpm executed" "$OUT" "stub-pnpm 9.9.9: install"

W_OVERRIDE="$T/w-override"
mk_wrap_root "$W_OVERRIDE" "pnpm@10.18.3"
expect_rc_nonzero "pnpm wrapper validates AG_PNPM override" \
  env -i PATH="$T/node24:$UTILS" HOME="$T/emptyhome" COREPACK_HOME="$T/emptycorepack" \
  AG_PNPM="$T/pnpm9/pnpm" "$W_OVERRIDE/.dev/bin/pnpm" install
assert_contains "AG_PNPM mismatch error names override" "$ERR" "AG_PNPM"
assert_contains "AG_PNPM mismatch error names required version" "$ERR" "10.18.3"
assert_contains "AG_PNPM mismatch error names found version" "$ERR" "9.9.9"

W_CACHE="$T/w-cache"
mk_wrap_root "$W_CACHE" "pnpm@10.18.3"
CACHE_HOME="$T/home-corepack"
mkdir -p "$CACHE_HOME/.cache/node/corepack/v1/pnpm/10.18.3/bin"
cat >"$CACHE_HOME/.cache/node/corepack/v1/pnpm/10.18.3/bin/pnpm.cjs" <<'JS'
console.log("corepack-cjs:" + process.argv.slice(2).join(","));
JS
expect_rc0 "pnpm wrapper uses cached corepack pnpm matching packageManager" \
  env -i PATH="$T/node24:$UTILS" HOME="$CACHE_HOME" \
  "$W_CACHE/.dev/bin/pnpm" install
assert_contains "cached corepack pnpm executed" "$OUT" "corepack-cjs:install"

W_NODE="$T/w-node"
mk_wrap_root "$W_NODE" "pnpm@10.18.3"
expect_rc_nonzero "pnpm wrapper rejects wrong Node major" \
  env -i PATH="$T/node20:$T/pnpm10:$UTILS" HOME="$T/emptyhome" COREPACK_HOME="$T/emptycorepack" \
  "$W_NODE/.dev/bin/pnpm" install
assert_contains "Node mismatch error names required major" "$ERR" "Node 24"
assert_contains "Node mismatch error names current version" "$ERR" "v20.19.6"

# ---------------------------------------------------------------------------
# task-done.sh: merged check against configured integration ref
# ---------------------------------------------------------------------------
D1="$T/d1"
setup_repo "$D1" yes
DWORK="$D1/work"
TASK_DONE="$DWORK/scripts/dev/task-done.sh"

make_task_wt() { # <repo> <branch> <base>
  local repo="$1" branch="$2" base="$3"
  local dir="$repo/.worktrees/${branch//\//-}"
  git -C "$repo" worktree add -q -b "$branch" "$dir" "$base"
  printf '%s\n' "$branch" >"$dir/change.txt"
  git -C "$dir" add change.txt
  git -C "$dir" commit -qm "work $branch"
}

merge_into() { # <repo> <branch> <integration-branch>
  local repo="$1" branch="$2" target="$3"
  local tmp="$repo/.merge-tmp"
  if [ "$target" = "main" ]; then
    git -C "$repo" worktree add -q --detach "$tmp" origin/main
    git -C "$tmp" merge -q --no-ff -m "merge $branch" "$branch"
    git -C "$tmp" push -q origin HEAD:refs/heads/main
    git -C "$repo" fetch -q origin
  else
    git -C "$repo" worktree add -q "$tmp" "$target"
    git -C "$tmp" merge -q --no-ff -m "merge $branch" "$branch"
  fi
  git -C "$repo" worktree remove "$tmp"
}

# Merged into origin/main while the main checkout HEAD stays on its old commit.
make_task_wt "$DWORK" feat/merged origin/main
merge_into "$DWORK" feat/merged main
expect_in_rc0 "task-done deletes branch merged into origin/main" "$DWORK" \
  bash "$TASK_DONE" feat/merged
assert_contains "merged branch cleanup reports worktree removal" "$OUT" "removed worktree"
assert_not_contains "merged branch is not reported unmerged" "$OUT" "kept branch"
assert_no_file "merged worktree removed" "$DWORK/.worktrees/feat-merged"
assert_branch_missing "merged branch deleted" "$DWORK" feat/merged

# Not merged into origin/main: keep branch and say which ref was checked.
make_task_wt "$DWORK" feat/unmerged origin/main
expect_in_rc0 "task-done keeps branch not merged into origin/main" "$DWORK" \
  bash "$TASK_DONE" feat/unmerged
assert_contains "unmerged message names integration ref" "$OUT" "not merged into origin/main"
assert_no_file "unmerged worktree removed" "$DWORK/.worktrees/feat-unmerged"
assert_branch_exists "unmerged branch kept" "$DWORK" feat/unmerged

# AG_INTEGRATION_BRANCH overrides the default integration ref.
make_task_wt "$DWORK" feat/envinteg origin/main
git -C "$DWORK" branch issue/test-integ origin/main
merge_into "$DWORK" feat/envinteg issue/test-integ
expect_in_rc0 "task-done uses AG_INTEGRATION_BRANCH" "$DWORK" \
  env AG_INTEGRATION_BRANCH=issue/test-integ bash "$TASK_DONE" feat/envinteg
assert_no_file "AG_INTEGRATION_BRANCH worktree removed" "$DWORK/.worktrees/feat-envinteg"
assert_branch_missing "AG_INTEGRATION_BRANCH merged branch deleted" "$DWORK" feat/envinteg

# Explicit 2nd argument overrides the default integration ref.
make_task_wt "$DWORK" feat/arginteg origin/main
git -C "$DWORK" branch issue/arg-integ origin/main
merge_into "$DWORK" feat/arginteg issue/arg-integ
expect_in_rc0 "task-done accepts explicit integration arg" "$DWORK" \
  bash "$TASK_DONE" feat/arginteg issue/arg-integ
assert_no_file "arg integration worktree removed" "$DWORK/.worktrees/feat-arginteg"
assert_branch_missing "arg integration merged branch deleted" "$DWORK" feat/arginteg

# Explicit but unknown integration ref: fail before touching the worktree.
make_task_wt "$DWORK" feat/badint origin/main
expect_in_rc_nonzero "task-done rejects unknown explicit integration ref" "$DWORK" \
  env AG_INTEGRATION_BRANCH=no/such bash "$TASK_DONE" feat/badint
assert_contains "unknown integration ref error is clear" "$ERR" "integration ref not found: no/such"
if [ -d "$DWORK/.worktrees/feat-badint" ]; then
  ok "unknown integration ref keeps worktree"
else
  fail "unknown integration ref removed worktree unexpectedly"
fi
assert_branch_exists "unknown integration ref keeps branch" "$DWORK" feat/badint

# No origin/main and no configured integration ref: explain, do not claim "not merged".
D2="$T/d2"
setup_repo "$D2" no
DWORK2="$D2/work"
git -C "$DWORK2" update-ref -d refs/remotes/origin/main
make_task_wt "$DWORK2" feat/nointeg main
expect_in_rc0 "task-done without determinable integration ref still cleans worktree" "$DWORK2" \
  bash "$DWORK2/scripts/dev/task-done.sh" feat/nointeg
assert_contains "missing integration ref message names origin/main" "$OUT" "origin/main"
assert_contains "missing integration ref message explains config" "$OUT" "AG_INTEGRATION_BRANCH"
assert_no_file "no-integration worktree removed" "$DWORK2/.worktrees/feat-nointeg"
assert_branch_exists "no-integration branch kept" "$DWORK2" feat/nointeg

if [ "$FAILURES" -ne 0 ]; then
  echo "$FAILURES check(s) failed" >&2
  exit 1
fi
echo "dev task scripts OK"
