#!/usr/bin/env bash
# Regression tests for deploy/preview/preview.sh (LEAD-20261220-07).
#
# The script normally drives the Hub host over SSH. These tests replace
# ssh/docker/caddy/curl/ss/go with local stubs and a throwaway PREVIEW_ROOT /
# CADDYFILE, so nothing here opens a network connection, touches the Hub host,
# or reads/writes ~/.agent-groups.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
PREVIEW_SRC="$REPO_ROOT/deploy/preview"

TMPBASE="${TMPDIR:-/tmp}"
TMPBASE="${TMPBASE%/}"
T="$(mktemp -d "$TMPBASE/ag-preview-test.XXXXXX")"
cleanup() { rm -rf "$T"; }
trap cleanup EXIT

BIN="$T/bin"
mkdir -p "$BIN"

cat > "$BIN/ssh" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
while [ $# -gt 0 ]; do
  case "$1" in
    -o|-i|-p|-l) shift 2 ;;
    -*) shift ;;
    *) shift; break ;;
  esac
done
exec bash -c "$*"
STUB

cat > "$BIN/docker" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
sub="${1:-}"
shift || true
case "$sub" in
  inspect)
    printf '%s\n' "$*" >> "${FAKE_DOCKER_INSPECT_LOG:-/dev/null}"
    printf '%s\n' "${FAKE_DOCKER_STATUS:-running}"
    ;;
  exec) printf '%s\n' "${FAKE_PREVIEW_TOKEN:-agb_preview_demo}" ;;
  run) printf '%s\n' "$*" >> "${FAKE_DOCKER_RUN_LOG:-/dev/null}" ;;
  *) : ;;
esac
exit 0
STUB

cat > "$BIN/curl" <<'STUB'
#!/usr/bin/env bash
exit 0
STUB

cat > "$BIN/caddy" <<'STUB'
#!/usr/bin/env bash
exit 0
STUB

cat > "$BIN/ss" <<'STUB'
#!/usr/bin/env bash
exit 0
STUB

cat > "$BIN/go" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
out=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    *) shift ;;
  esac
done
if [ -n "$out" ]; then
  printf '#!/bin/sh\nexit 0\n' > "$out"
fi
STUB

chmod +x "$BIN"/*
export PATH="$BIN:$PATH"
export PREVIEW_REMOTE="root@preview.invalid"
export PREVIEW_SSH_KEY="$T/id_test"
export PREVIEW_ORIGIN="https://preview.invalid"
export PREVIEW_DOMAIN="preview.invalid"
export PREVIEW_PORT_MIN=9000
export PREVIEW_PORT_MAX=9005
export PREVIEW_BACKEND_OFFSET=10000
export PREVIEW_PNPM=true
export FAKE_PREVIEW_TOKEN=agb_preview_demo

reset_remote() {
  local root="$T/remote-$1"
  export PREVIEW_ROOT="$root/opt"
  export CADDYFILE="$root/etc/caddy/Caddyfile"
  export CADDY_PREVIEW_FILE="$root/etc/caddy/preview.caddy"
  export FAKE_DOCKER_RUN_LOG="$root/docker-run.log"
  export FAKE_DOCKER_INSPECT_LOG="$root/docker-inspect.log"
  mkdir -p "$(dirname "$CADDYFILE")"
  printf 'localhost:80 {\n}\n' > "$CADDYFILE"
}

# A tiny stand-in repo with the preview toolchain committed, so `up` can run
# with stubbed pnpm/go/docker/ssh without needing the real project tree.
REPO="$T/repo"
mkdir -p "$REPO/deploy/preview/fixtures/demo" "$REPO/web/dist"
cp "$PREVIEW_SRC/preview.sh" "$PREVIEW_SRC/Dockerfile" "$PREVIEW_SRC/entrypoint.sh" \
  "$REPO/deploy/preview/"
cp "$PREVIEW_SRC/fixtures/demo/data.tar.gz" "$PREVIEW_SRC/fixtures/demo/README.md" \
  "$PREVIEW_SRC/fixtures/demo/token" "$REPO/deploy/preview/fixtures/demo/"
chmod +x "$REPO/deploy/preview/preview.sh" "$REPO/deploy/preview/entrypoint.sh"
touch "$REPO/web/dist/.gitkeep"
git -C "$REPO" init -q
git -C "$REPO" config user.email preview-test@example.invalid
git -C "$REPO" config user.name preview-test
git -C "$REPO" add -A
git -C "$REPO" commit -qm baseline
SHA="$(git -C "$REPO" rev-parse HEAD)"
PREVIEW="$REPO/deploy/preview/preview.sh"

MARKER_UP="$T/marker-up"
# A git ref may legally contain command substitution; make sure the preview
# tool never executes it on the local machine or on the Hub host.
MALICIOUS_REF="feat/x\$(id>$MARKER_UP)"
git -C "$REPO" branch -- "$MALICIOUS_REF"

fail() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 1
}

test_up_ref_is_not_executed_or_persisted() {
  reset_remote upref
  "$PREVIEW" up --pr "$MALICIOUS_REF" --name pwn --scenario demo \
    > "$T/up.out" 2> "$T/up.err" || { cat "$T/up.err" >&2; fail "preview up failed"; }
  [ ! -e "$MARKER_UP" ] || fail "up executed command substitution from --pr ref: $(cat "$MARKER_UP" 2>/dev/null)"
  state="$PREVIEW_ROOT/state/pwn.env"
  [ -f "$state" ] || fail "up did not write state file"
  if grep -q '^REF=' "$state"; then
    fail "state file still persists unused REF"
  fi
  grep -q "^SHA=$SHA\$" "$state" || fail "state file is missing SHA"
  grep -q '^SCENARIO=demo$' "$state" || fail "state file is missing SCENARIO"
  want_url='https://preview.invalid:9000/?token=agb_preview_demo&scenario=demo'
  grep -qxF "$want_url" "$T/up.out" || fail "up output did not contain the ready URL"

  "$PREVIEW" list > "$T/list.out" 2> "$T/list.err" || fail "list failed"
  [ ! -e "$MARKER_UP" ] || fail "list executed command substitution from state"
  grep -q 'pwn' "$T/list.out" || fail "list omitted the preview"
  grep -q 'port=9000' "$T/list.out" || fail "list omitted port"
  grep -q 'status=running' "$T/list.out" || fail "list omitted status"
  grep -q 'scenario=demo' "$T/list.out" || fail "list omitted scenario"

  got_url="$("$PREVIEW" url --name pwn)"
  [ "$got_url" = "$want_url" ] || fail "url subcommand returned '$got_url'"

  "$PREVIEW" logs --name pwn >/dev/null 2>&1 || fail "logs failed"
  "$PREVIEW" down --name pwn >/dev/null 2>&1 || fail "down failed"
  [ ! -e "$state" ] || fail "down did not remove state"
  [ ! -e "$PREVIEW_ROOT/caddy/pwn.caddy" ] || fail "down did not remove caddy block"
}

test_up_rejects_invalid_scenario() {
  reset_remote badscenario
  if "$PREVIEW" up --pr "$SHA" --name bad --scenario '../fixtures/demo' \
      > "$T/scn.out" 2> "$T/scn.err"; then
    fail "up accepted a non-name scenario"
  fi
  grep -q 'invalid scenario' "$T/scn.err" || fail "up did not report invalid scenario"
  [ ! -e "$PREVIEW_ROOT/state/bad.env" ] || fail "invalid scenario reached remote state"
}

test_up_rejects_multiline_name() {
  reset_remote multiname
  bad_name="$(printf 'pwn\nid')"
  if "$PREVIEW" up --pr "$SHA" --name "$bad_name" --scenario demo \
      > "$T/mln-name.out" 2> "$T/mln-name.err"; then
    fail "up accepted a multiline --name"
  fi
  grep -q 'invalid name' "$T/mln-name.err" || fail "up did not reject multiline --name in validator"
  [ ! -e "$PREVIEW_ROOT/state" ] || fail "multiline --name reached remote state"
}

test_up_rejects_multiline_scenario() {
  reset_remote multiscenario
  bad_scenario="$(printf 'demo\nid')"
  if "$PREVIEW" up --pr "$SHA" --name mls --scenario "$bad_scenario" \
      > "$T/mln-scn.out" 2> "$T/mln-scn.err"; then
    fail "up accepted a multiline --scenario"
  fi
  grep -q 'invalid scenario' "$T/mln-scn.err" || fail "up did not reject multiline --scenario in validator"
  [ ! -e "$PREVIEW_ROOT/state" ] || fail "multiline --scenario reached remote state"
}

test_list_does_not_source_state() {
  reset_remote list
  mkdir -p "$PREVIEW_ROOT/state"
  state="$PREVIEW_ROOT/state/crafted.env"
  {
    printf 'NAME=crafted\n'
    printf 'PORT=9001\n'
    printf 'BACKEND=19001\n'
    printf 'CONTAINER=ag-preview-crafted\n'
    printf 'IMAGE=ag-preview:crafted\n'
    printf 'SCENARIO=demo`touch %s`\n' "$T/marker-list-scn"
    printf 'REF=feat/pwn$(touch %s)\n' "$T/marker-list-ref"
    printf 'TOKEN=agb_preview_demo\n'
    printf 'PUBLIC_URL=https://preview.invalid:9001\n'
    printf 'CREATED_AT=2026-12-20T00:00:00Z\n'
  } > "$state"
  "$PREVIEW" list > "$T/list2.out" 2> "$T/list2.err" || { cat "$T/list2.err" >&2; fail "list failed"; }
  [ ! -e "$T/marker-list-scn" ] || fail "list executed SCENARIO from state file"
  [ ! -e "$T/marker-list-ref" ] || fail "list executed REF from state file"
  grep -q 'port=9001' "$T/list2.out" || fail "list omitted port"
  grep -q 'status=running' "$T/list2.out" || fail "list omitted status"
  grep -q 'ag-preview-crafted' "$FAKE_DOCKER_INSPECT_LOG" || fail "list did not inspect the valid container"

  bad_state="$PREVIEW_ROOT/state/crafted-bad.env"
  {
    printf 'NAME=crafted-bad\n'
    printf 'PORT=9004\n'
    printf 'BACKEND=19004\n'
    printf "CONTAINER=ag-preview-x'; touch %s; #\n" "$T/marker-list-container"
    printf 'IMAGE=ag-preview:crafted-bad\n'
    printf 'SCENARIO=demo\n'
    printf 'TOKEN=agb_preview_demo\n'
    printf 'PUBLIC_URL=https://preview.invalid:9004\n'
    printf 'CREATED_AT=2026-12-20T00:00:00Z\n'
  } > "$bad_state"
  "$PREVIEW" list > "$T/list3.out" 2> "$T/list3.err" || { cat "$T/list3.err" >&2; fail "list with invalid CONTAINER failed"; }
  [ ! -e "$T/marker-list-container" ] || fail "list executed command from state CONTAINER"
  grep -q 'port=9004' "$T/list3.out" || fail "list omitted malformed entry port"
  grep -q 'status=invalid' "$T/list3.out" || fail "list did not mark unsafe CONTAINER invalid"
  if grep -q 'ag-preview-x' "$FAKE_DOCKER_INSPECT_LOG"; then
    fail "list passed unsafe CONTAINER to docker inspect"
  fi
}

test_state_backed_docker_fields_are_validated() {
  reset_remote downinj
  mkdir -p "$PREVIEW_ROOT/state"
  state="$PREVIEW_ROOT/state/x.env"
  {
    printf 'NAME=x\n'
    printf 'PORT=9002\n'
    printf 'BACKEND=19002\n'
    printf "CONTAINER=ag-preview-x'; touch %s; #\n" "$T/marker-down-container"
    printf 'IMAGE=ag-preview:x\n'
    printf 'SCENARIO=demo\n'
    printf 'TOKEN=agb_preview_demo\n'
    printf 'PUBLIC_URL=https://preview.invalid:9002\n'
    printf 'CREATED_AT=2026-12-20T00:00:00Z\n'
  } > "$state"
  if "$PREVIEW" down --name x > "$T/down.out" 2> "$T/down.err"; then
    fail "down accepted a crafted CONTAINER field"
  fi
  [ ! -e "$T/marker-down-container" ] || fail "down executed command from state CONTAINER"

  reset_remote purgeinj
  mkdir -p "$PREVIEW_ROOT/state"
  state="$PREVIEW_ROOT/state/y.env"
  {
    printf 'NAME=y\n'
    printf 'PORT=9003\n'
    printf 'BACKEND=19003\n'
    printf 'CONTAINER=ag-preview-y\n'
    printf "IMAGE=ag-preview:y'; touch %s; #\n" "$T/marker-down-image"
    printf 'SCENARIO=demo\n'
    printf 'TOKEN=agb_preview_demo\n'
    printf 'PUBLIC_URL=https://preview.invalid:9003\n'
    printf 'CREATED_AT=2026-12-20T00:00:00Z\n'
  } > "$state"
  if "$PREVIEW" down --name y --purge > "$T/down2.out" 2> "$T/down2.err"; then
    fail "down --purge accepted a crafted IMAGE field"
  fi
  [ ! -e "$T/marker-down-image" ] || fail "down executed command from state IMAGE"
}

test_token_output_is_not_executed_or_persisted() {
  reset_remote tokeninj
  marker="$T/marker-token"
  export FAKE_PREVIEW_TOKEN="agb_preview_\$(id>$marker)"
  if "$PREVIEW" up --pr "$SHA" --name tok --scenario demo \
      > "$T/tok.out" 2> "$T/tok.err"; then
    fail "up accepted a token with shell metacharacters"
  fi
  [ ! -e "$marker" ] || fail "up executed command substitution from the docker token"
  grep -qi 'token' "$T/tok.err" || fail "up did not report invalid token"
  [ ! -e "$PREVIEW_ROOT/state/tok.env" ] || fail "invalid token reached remote state"
}

test_normal_up_down_flow() {
  reset_remote normal
  "$PREVIEW" up --pr "$SHA" --name ok --scenario demo \
    > "$T/normal.out" 2> "$T/normal.err" || { cat "$T/normal.err" >&2; fail "normal up failed"; }
  grep -qxF 'https://preview.invalid:9000/?token=agb_preview_demo&scenario=demo' "$T/normal.out" \
    || fail "normal up URL mismatch"
  [ -f "$PREVIEW_ROOT/state/ok.env" ] || fail "normal up did not write state"
  "$PREVIEW" list > "$T/normal-list.out" 2>&1 || fail "normal list failed"
  grep -q 'ok ' "$T/normal-list.out" || fail "normal list omitted preview"
  grep -q 'status=running' "$T/normal-list.out" || fail "normal list omitted status"
  "$PREVIEW" down --name ok >/dev/null 2>&1 || fail "normal down failed"
  [ ! -e "$PREVIEW_ROOT/state/ok.env" ] || fail "normal down left state behind"
}

run_test() {
  local name="$1" rc
  set +e
  ( set -euo pipefail; "$name" ) > "$T/$name.log" 2>&1
  rc=$?
  set -e
  if [ "$rc" -eq 0 ]; then
    printf 'ok - %s\n' "$name"
  else
    printf 'not ok - %s\n' "$name"
    sed 's/^/    /' "$T/$name.log"
    FAILED=$((FAILED + 1))
  fi
}

FAILED=0
run_test test_up_ref_is_not_executed_or_persisted
run_test test_up_rejects_invalid_scenario
run_test test_up_rejects_multiline_name
run_test test_up_rejects_multiline_scenario
run_test test_list_does_not_source_state
run_test test_state_backed_docker_fields_are_validated
run_test test_token_output_is_not_executed_or_persisted
run_test test_normal_up_down_flow

if [ "$FAILED" -ne 0 ]; then
  printf '%s preview test(s) failed\n' "$FAILED" >&2
  exit 1
fi
printf 'all preview tests passed\n'
