#!/usr/bin/env bash
# Regression tests for scripts/dev.sh hot-reload change detection (ENG-08).
#
# Builds a throwaway repo-like tree under a temp dir, sources the watch helpers
# from scripts/dev.sh and asserts which files trigger a rebuild:
#   - Go sources plus go:embed inputs (*.md, *.sql, *.json, *.yaml, *.toml,
#     webdist/files/**) and go.mod/go.sum are detected, with the file path
#     printed; one edit triggers once (no repeat on the next poll).
#   - Added and deleted watched files are detected.
#   - .dev/, .git/, node_modules/, bin/, data/ and editor/temp files are ignored.
#   - No changes means no output.
# No servers, Vite, Go builds or real data dirs are touched.
#
# Run: bash scripts/test-dev-watch.sh
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
# shellcheck source=dev.sh
. "$ROOT/scripts/dev.sh"

TMPBASE="${TMPDIR:-/tmp}"
TMPBASE="${TMPBASE%/}"
T="$(mktemp -d "$TMPBASE/ag-dev-watch-test.XXXXXX")"
T="$(cd "$T" && pwd -P)"
cleanup() { rm -rf "$T"; }
trap cleanup EXIT

W="$T/repo"
STATE="$T/state"
mkdir -p \
  "$W/cmd/agent-groups" \
  "$W/internal/domain/agents/prompts" \
  "$W/internal/domain/agents/skills" \
  "$W/internal/domain/agents/personas" \
  "$W/internal/infra/sqlite" \
  "$W/internal/hub/webdist/files/assets"
printf 'package main\n' > "$W/cmd/agent-groups/main.go"
printf 'prompt\n' > "$W/internal/domain/agents/prompts/common.md"
printf 'skill\n' > "$W/internal/domain/agents/skills/do-task.md"
printf '{}\n' > "$W/internal/domain/agents/personas/manifest.json"
printf 'CREATE TABLE t(x);\n' > "$W/internal/infra/sqlite/schema.sql"
printf 'server: {}\n' > "$W/internal/domain/agents/config.yaml"
printf 'x = 1\n' > "$W/internal/domain/agents/config.toml"
printf '<html></html>\n' > "$W/internal/hub/webdist/files/index.html"
printf 'console.log(1)\n' > "$W/internal/hub/webdist/files/assets/app.js"
printf 'module example\n' > "$W/go.mod"
printf '// sum\n' > "$W/go.sum"

fail() { echo "FAIL: $*" >&2; exit 1; }

poll() { dev_watch_poll "$W" "$STATE"; }

expect_none() {
  local desc="$1" out
  out="$(poll)"
  [ -z "$out" ] || fail "$desc: expected no changes, got: [$out]"
}

# expect_change <desc> <relative-path>
expect_change() {
  local desc="$1" rel="$2" out
  out="$(poll)"
  printf '%s\n' "$out" | grep -Fxq "$rel" ||
    fail "$desc: expected '$rel' in change list, got: [$out]"
  # A single edit must not keep triggering on later polls.
  expect_none "$desc (no repeat)"
}

bump() { sleep 0.05; printf 'edited\n' >> "$1"; }

# Baseline snapshot: existing tree is not reported.
expect_none "baseline"
expect_none "quiet tree"

# 1) Go source.
bump "$W/cmd/agent-groups/main.go"
expect_change "go source" "cmd/agent-groups/main.go"

# 2) Files embedded via go:embed: markdown prompts/skills, sql schema, json/yaml/toml.
bump "$W/internal/domain/agents/prompts/common.md"
expect_change "prompt markdown" "internal/domain/agents/prompts/common.md"

bump "$W/internal/domain/agents/skills/do-task.md"
expect_change "skill markdown" "internal/domain/agents/skills/do-task.md"

bump "$W/internal/infra/sqlite/schema.sql"
expect_change "sql schema" "internal/infra/sqlite/schema.sql"

bump "$W/internal/domain/agents/personas/manifest.json"
expect_change "json manifest" "internal/domain/agents/personas/manifest.json"

bump "$W/internal/domain/agents/config.yaml"
expect_change "yaml" "internal/domain/agents/config.yaml"

bump "$W/internal/domain/agents/config.toml"
expect_change "toml" "internal/domain/agents/config.toml"

# 3) Generated webdist/files assets embedded with all:files.
bump "$W/internal/hub/webdist/files/index.html"
expect_change "webdist index" "internal/hub/webdist/files/index.html"

bump "$W/internal/hub/webdist/files/assets/app.js"
expect_change "webdist asset" "internal/hub/webdist/files/assets/app.js"

# 4) Module files.
bump "$W/go.mod"
expect_change "go.mod" "go.mod"

bump "$W/go.sum"
expect_change "go.sum" "go.sum"

# 5) Added file (new embedded prompt) and deleted file (removed skill) both trigger.
sleep 0.05
printf 'new prompt\n' > "$W/internal/domain/agents/prompts/extra.md"
expect_change "added file" "internal/domain/agents/prompts/extra.md"

rm "$W/internal/domain/agents/skills/do-task.md"
expect_change "deleted file" "internal/domain/agents/skills/do-task.md"

# 6) Multiple edits in one poll are all listed.
sleep 0.05
bump "$W/internal/domain/agents/prompts/common.md"
bump "$W/internal/infra/sqlite/schema.sql"
out="$(poll)"
for rel in internal/domain/agents/prompts/common.md internal/infra/sqlite/schema.sql; do
  printf '%s\n' "$out" | grep -Fxq "$rel" ||
    fail "multi-change: expected '$rel' in: [$out]"
done
expect_none "multi-change (no repeat)"

# 7) Ignored directories and scratch/editor files must never trigger a rebuild.
sleep 0.05
mkdir -p \
  "$W/.dev/data" \
  "$W/.dev/watch" \
  "$W/.git" \
  "$W/node_modules/pkg" \
  "$W/bin" \
  "$W/data" \
  "$W/internal/domain/agents/.git" \
  "$W/internal/domain/agents/node_modules/pkg" \
  "$W/internal/domain/agents/.dev" \
  "$W/internal/domain/agents/bin" \
  "$W/internal/domain/agents/data" \
  "$W/internal/domain/agents/test-results"
printf 'x\n' > "$W/.dev/data/hub.db"
printf 'ref\n' > "$W/.git/HEAD"
printf 'x\n' > "$W/node_modules/pkg/index.js"
printf 'x\n' > "$W/bin/agent-groups"
printf 'x\n' > "$W/data/hub.db"
printf 'x\n' > "$W/internal/domain/agents/.git/index"
printf 'x\n' > "$W/internal/domain/agents/node_modules/pkg/index.js"
printf 'x\n' > "$W/internal/domain/agents/.dev/state"
printf 'x\n' > "$W/internal/domain/agents/bin/out"
printf 'x\n' > "$W/internal/domain/agents/data/dump.json"
printf 'x\n' > "$W/.dev/watch/files"
printf 'x\n' > "$W/internal/domain/agents/test-results/out.txt"
printf 'x\n' > "$W/internal/domain/agents/.DS_Store"
printf 'x\n' > "$W/internal/domain/agents/prompts/common.md.swp"
printf 'x\n' > "$W/internal/domain/agents/prompts/common.md~"
printf 'x\n' > "$W/internal/domain/agents/prompts/scratch.tmp"
printf 'x\n' > "$W/internal/domain/agents/prompts/run.log"
printf 'x\n' > "$W/internal/domain/agents/prompts/run.pid"
expect_none "ignored paths"

# Ignored writes must not mask a real change in the same poll.
sleep 0.05
bump "$W/internal/domain/agents/prompts/common.md"
printf 'x\n' > "$W/.dev/data/hub.db"
expect_change "real change with ignored noise" "internal/domain/agents/prompts/common.md"

echo "dev-watch OK"
