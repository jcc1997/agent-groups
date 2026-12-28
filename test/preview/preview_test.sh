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

# docker stub: `run` gives each new container its own random-looking boss token
# (like a fresh empty hub data dir does), and `logs` prints the hub's first-run
# `open: .../?token=...` line. `exec` fails: preview.sh must not read a token
# file from inside the container.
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
  run)
    printf '%s\n' "$*" >> "${FAKE_DOCKER_RUN_LOG:-/dev/null}"
    name=""
    prev=""
    for arg in "$@"; do
      if [ "$prev" = "--name" ]; then name="$arg"; fi
      prev="$arg"
    done
    if [ -n "${FAKE_DOCKER_TOKEN_DIR:-}" ] && [ -n "$name" ]; then
      n=0
      if [ -f "$FAKE_DOCKER_TOKEN_DIR/count" ]; then n="$(cat "$FAKE_DOCKER_TOKEN_DIR/count")"; fi
      n=$((n + 1))
      printf '%s\n' "$n" > "$FAKE_DOCKER_TOKEN_DIR/count"
      printf 'agb_preview_token_%s\n' "$n" > "$FAKE_DOCKER_TOKEN_DIR/$name"
    fi
    if [ -n "${FAKE_DOCKER_STATE_DIR:-}" ] && [ -n "$name" ]; then
      : > "$FAKE_DOCKER_STATE_DIR/$name"
    fi
    ;;
  rm)
    printf '%s\n' "$*" >> "${FAKE_DOCKER_RM_LOG:-/dev/null}"
    if [ -n "${FAKE_DOCKER_STATE_DIR:-}" ]; then
      for arg in "$@"; do
        case "$arg" in
          -*) ;;
          *) rm -f "$FAKE_DOCKER_STATE_DIR/$arg" 2>/dev/null || true ;;
        esac
      done
    fi
    ;;
  logs)
    container="${!#}"
    token=""
    if [ -n "${FAKE_DOCKER_FORCE_TOKEN:-}" ]; then
      token="$FAKE_DOCKER_FORCE_TOKEN"
    elif [ -n "${FAKE_DOCKER_TOKEN_DIR:-}" ] && [ -f "$FAKE_DOCKER_TOKEN_DIR/$container" ]; then
      token="$(cat "$FAKE_DOCKER_TOKEN_DIR/$container")"
    fi
    if [ -n "$token" ]; then
      printf 'agent-groups 0.1.0 listening at http://0.0.0.0:4517\n'
      printf 'open: %s/?token=%s\n' "${FAKE_HUB_ORIGIN:-https://preview.invalid:9000}" "$token"
    fi
    ;;
  exec) exit 1 ;;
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
if [ -n "${FAKE_SS_LISTEN:-}" ]; then
  for p in $FAKE_SS_LISTEN; do
    printf 'LISTEN 0 128 127.0.0.1:%s 0.0.0.0:*\n' "$p"
  done
fi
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

reset_remote() {
  local root="$T/remote-$1"
  export PREVIEW_ROOT="$root/opt"
  export CADDYFILE="$root/etc/caddy/Caddyfile"
  export CADDY_PREVIEW_FILE="$root/etc/caddy/preview.caddy"
  export FAKE_DOCKER_RUN_LOG="$root/docker-run.log"
  export FAKE_DOCKER_INSPECT_LOG="$root/docker-inspect.log"
  export FAKE_DOCKER_RM_LOG="$root/docker-rm.log"
  export FAKE_DOCKER_STATE_DIR="$root/docker-state"
  export FAKE_DOCKER_TOKEN_DIR="$root/docker-tokens"
  mkdir -p "$(dirname "$CADDYFILE")" "$FAKE_DOCKER_TOKEN_DIR" "$FAKE_DOCKER_STATE_DIR"
  printf 'localhost:80 {\n}\n' > "$CADDYFILE"
}

# A tiny stand-in repo with the preview toolchain and scripts committed, so
# `up` can run with stubbed pnpm/go/docker/ssh without needing the real project
# tree. There are no preview fixtures: every `up` starts a fresh empty Hub.
REPO="$T/repo"
mkdir -p "$REPO/deploy/preview" "$REPO/test/e2e/scripts" "$REPO/web/dist"
cp "$PREVIEW_SRC/preview.sh" "$PREVIEW_SRC/Dockerfile" "$PREVIEW_SRC/entrypoint.sh" \
  "$REPO/deploy/preview/"
cp "$REPO_ROOT/test/e2e/scripts/start.yaml" "$REPO_ROOT/test/e2e/scripts/error-unknown-tool.yaml" \
  "$REPO/test/e2e/scripts/"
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

file_mode() {
  if [ "$(uname -s)" = "Darwin" ]; then
    stat -f '%Lp' "$1"
  else
    stat -c '%a' "$1"
  fi
}

test_up_wipes_data_dir_and_runs_script() {
  reset_remote scripted
  mkdir -p "$PREVIEW_ROOT/data/wiped"
  printf 'stale\n' > "$PREVIEW_ROOT/data/wiped/stale.txt"

  "$PREVIEW" up --pr "$SHA" --name wiped \
    > "$T/wiped.out" 2> "$T/wiped.err" || { cat "$T/wiped.err" >&2; fail "up failed"; }

  [ ! -e "$PREVIEW_ROOT/data/wiped/stale.txt" ] || fail "up did not wipe the preview data dir"
  [ -d "$PREVIEW_ROOT/data/wiped" ] || fail "up did not recreate the preview data dir"
  [ -f "$PREVIEW_ROOT/scripts/start.yaml" ] || fail "up did not ship the default script"
  cmp -s "$REPO/test/e2e/scripts/start.yaml" "$PREVIEW_ROOT/scripts/start.yaml" \
    || fail "shipped script differs from the repo script"

  runlog="$(cat "$FAKE_DOCKER_RUN_LOG")"
  case "$runlog" in *"$PREVIEW_ROOT/scripts/start.yaml:/scripts/start.yaml:ro"*) ;; *)
    fail "docker run did not mount the script read-only" ;; esac
  case "$runlog" in *"AG_E2E_FAKE_RUNTIME=1"*) ;; *)
    fail "docker run did not enable the fake runtime" ;; esac
  case "$runlog" in *"AG_FAKE_SCRIPT=/scripts/start.yaml"*) ;; *)
    fail "docker run did not point at the mounted script" ;; esac
  case "$runlog" in *"AG_FAKE_SCRIPT_SPEED=1"*) ;; *)
    fail "docker run did not set the readable script pace" ;; esac
  case "$runlog" in *"$PREVIEW_ROOT/data/wiped:/data"*) ;; *)
    fail "docker run did not mount the fresh data dir" ;; esac
  case "$runlog" in
    *fixtures*|*PREVIEW_SCENARIO*|*PREVIEW_FIXTURE*|*preview-token*) fail "docker run still uses fixture plumbing" ;;
  esac

  state="$PREVIEW_ROOT/state/wiped.env"
  # State contains the preview boss token: it must be readable by the owner
  # only (0600), and the state directory 0700.
  [ "$(file_mode "$state")" = "600" ] || fail "state file mode is $(file_mode "$state"), want 600"
  [ "$(file_mode "$PREVIEW_ROOT/state")" = "700" ] || fail "state dir mode is $(file_mode "$PREVIEW_ROOT/state"), want 700"
  grep -q '^SCRIPT=start$' "$state" || fail "state is missing SCRIPT=start"
  if grep -q '^SCENARIO=' "$state"; then fail "state still has SCENARIO"; fi
  grep -q '^TOKEN=agb_preview_token_1$' "$state" || fail "state token mismatch"
  grep -qxF 'https://preview.invalid:9000/?token=agb_preview_token_1' "$T/wiped.out" \
    || fail "printed URL mismatch: $(cat "$T/wiped.out")"

  "$PREVIEW" list > "$T/wiped-list.out" 2> "$T/wiped-list.err" || fail "list failed"
  grep -q 'script=start' "$T/wiped-list.out" || fail "list omitted script"
  if grep -q 'scenario=' "$T/wiped-list.out"; then fail "list still prints scenario"; fi
  "$PREVIEW" down --name wiped >/dev/null 2>&1 || fail "down failed"
  [ ! -e "$state" ] || fail "down left state behind"
}

test_up_with_named_script() {
  reset_remote namedscript
  "$PREVIEW" up --pr "$SHA" --name err --script error-unknown-tool \
    > "$T/named.out" 2> "$T/named.err" || { cat "$T/named.err" >&2; fail "up with named script failed"; }
  [ -f "$PREVIEW_ROOT/scripts/error-unknown-tool.yaml" ] || fail "up did not ship the named script"
  cmp -s "$REPO/test/e2e/scripts/error-unknown-tool.yaml" "$PREVIEW_ROOT/scripts/error-unknown-tool.yaml" \
    || fail "shipped named script differs from the repo script"
  runlog="$(cat "$FAKE_DOCKER_RUN_LOG")"
  case "$runlog" in *"$PREVIEW_ROOT/scripts/error-unknown-tool.yaml:/scripts/error-unknown-tool.yaml:ro"*) ;; *)
    fail "docker run did not mount the named script read-only" ;; esac
  case "$runlog" in *"AG_FAKE_SCRIPT=/scripts/error-unknown-tool.yaml"*) ;; *)
    fail "docker run did not point at the named script" ;; esac
  grep -q '^SCRIPT=error-unknown-tool$' "$PREVIEW_ROOT/state/err.env" || fail "state is missing SCRIPT"
  grep -qxF 'https://preview.invalid:9000/?token=agb_preview_token_1' "$T/named.out" \
    || fail "printed URL mismatch: $(cat "$T/named.out")"
}

test_up_script_none_starts_plain_hub() {
  reset_remote plain
  "$PREVIEW" up --pr "$SHA" --name plain --script none \
    > "$T/plain.out" 2> "$T/plain.err" || { cat "$T/plain.err" >&2; fail "up --script none failed"; }
  [ ! -e "$PREVIEW_ROOT/scripts/none.yaml" ] || fail "--script none shipped a script file"
  runlog="$(cat "$FAKE_DOCKER_RUN_LOG")"
  case "$runlog" in
    *AG_E2E_FAKE_RUNTIME*|*AG_FAKE_SCRIPT*|*/scripts/*) fail "plain hub still uses the fake runtime script" ;;
  esac
  grep -q '^SCRIPT=none$' "$PREVIEW_ROOT/state/plain.env" || fail "state is missing SCRIPT=none"
  grep -qxF 'https://preview.invalid:9000/?token=agb_preview_token_1' "$T/plain.out" \
    || fail "printed URL mismatch: $(cat "$T/plain.out")"
  "$PREVIEW" list > "$T/plain-list.out" 2>&1 || fail "list failed"
  grep -q 'script=none' "$T/plain-list.out" || fail "list omitted script=none"
}

test_two_ups_get_different_tokens() {
  reset_remote twotokens
  "$PREVIEW" up --pr "$SHA" --name one --script start \
    > "$T/one.out" 2> "$T/one.err" || { cat "$T/one.err" >&2; fail "first up failed"; }
  "$PREVIEW" up --pr "$SHA" --name two --script start \
    > "$T/two.out" 2> "$T/two.err" || { cat "$T/two.err" >&2; fail "second up failed"; }
  url1="$(head -n1 "$T/one.out")"
  url2="$(head -n1 "$T/two.out")"
  [ "$url1" = 'https://preview.invalid:9000/?token=agb_preview_token_1' ] || fail "first URL mismatch: $url1"
  [ "$url2" = 'https://preview.invalid:9001/?token=agb_preview_token_2' ] || fail "second URL mismatch: $url2"
  [ "$url1" != "$url2" ] || fail "two ups printed the same URL"
}

test_up_ref_is_not_executed_or_persisted() {
  reset_remote upref
  "$PREVIEW" up --pr "$MALICIOUS_REF" --name pwn \
    > "$T/up.out" 2> "$T/up.err" || { cat "$T/up.err" >&2; fail "preview up failed"; }
  [ ! -e "$MARKER_UP" ] || fail "up executed command substitution from --pr ref: $(cat "$MARKER_UP" 2>/dev/null)"
  state="$PREVIEW_ROOT/state/pwn.env"
  [ -f "$state" ] || fail "up did not write state file"
  if grep -q '^REF=' "$state"; then
    fail "state file still persists unused REF"
  fi
  grep -q "^SHA=$SHA\$" "$state" || fail "state file is missing SHA"
  grep -q '^SCRIPT=start$' "$state" || fail "state file is missing SCRIPT"
  want_url='https://preview.invalid:9000/?token=agb_preview_token_1'
  grep -qxF "$want_url" "$T/up.out" || fail "up output did not contain the ready URL"

  "$PREVIEW" list > "$T/list.out" 2> "$T/list.err" || fail "list failed"
  [ ! -e "$MARKER_UP" ] || fail "list executed command substitution from state"
  grep -q 'pwn' "$T/list.out" || fail "list omitted the preview"
  grep -q 'port=9000' "$T/list.out" || fail "list omitted port"
  grep -q 'status=running' "$T/list.out" || fail "list omitted status"
  grep -q 'script=start' "$T/list.out" || fail "list omitted script"

  got_url="$("$PREVIEW" url --name pwn)"
  [ "$got_url" = "$want_url" ] || fail "url subcommand returned '$got_url'"

  "$PREVIEW" logs --name pwn >/dev/null 2>&1 || fail "logs failed"
  "$PREVIEW" down --name pwn >/dev/null 2>&1 || fail "down failed"
  [ ! -e "$state" ] || fail "down did not remove state"
  [ ! -e "$PREVIEW_ROOT/caddy/pwn.caddy" ] || fail "down did not remove caddy block"
}

test_up_rejects_bad_script_before_remote() {
  reset_remote badscript

  for bad in '../scripts/start' 'Start' 'has space' 'no_such_script' ''; do
    rm -rf "$PREVIEW_ROOT"
    if "$PREVIEW" up --pr "$SHA" --name bad --script "$bad" \
        > "$T/script.out" 2> "$T/script.err"; then
      fail "up accepted invalid script '$bad'"
    fi
    [ ! -e "$PREVIEW_ROOT/state" ] || fail "invalid script '$bad' reached remote state"
    [ ! -e "$FAKE_DOCKER_RUN_LOG" ] || fail "invalid script '$bad' reached docker run"
    if [ "$bad" = 'no_such_script' ]; then
      grep -q 'unknown script' "$T/script.err" || fail "up did not report unknown script"
    else
      grep -q 'invalid script' "$T/script.err" || fail "up did not report invalid script '$bad'"
    fi
  done

  bad_script="$(printf 'start\ntouch %s' "$T/marker-script")"
  rm -rf "$PREVIEW_ROOT"
  if "$PREVIEW" up --pr "$SHA" --name bad --script "$bad_script" \
      > "$T/script2.out" 2> "$T/script2.err"; then
    fail "up accepted a multiline --script"
  fi
  [ ! -e "$T/marker-script" ] || fail "up executed a multiline --script"
  [ ! -e "$PREVIEW_ROOT/state" ] || fail "multiline --script reached remote state"
  grep -q 'invalid script' "$T/script2.err" || fail "up did not reject multiline --script in validator"
}

test_up_rejects_multiline_name() {
  reset_remote multiname
  bad_name="$(printf 'pwn\nid')"
  if "$PREVIEW" up --pr "$SHA" --name "$bad_name" --script start \
      > "$T/mln-name.out" 2> "$T/mln-name.err"; then
    fail "up accepted a multiline --name"
  fi
  grep -q 'invalid name' "$T/mln-name.err" || fail "up did not reject multiline --name in validator"
  [ ! -e "$PREVIEW_ROOT/state" ] || fail "multiline --name reached remote state"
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
    printf 'SCRIPT=start`touch %s`\n' "$T/marker-list-script"
    printf 'REF=feat/pwn$(touch %s)\n' "$T/marker-list-ref"
    printf 'TOKEN=agb_crafted_state_token\n'
    printf 'PUBLIC_URL=https://preview.invalid:9001\n'
    printf 'CREATED_AT=2026-12-20T00:00:00Z\n'
  } > "$state"
  "$PREVIEW" list > "$T/list2.out" 2> "$T/list2.err" || { cat "$T/list2.err" >&2; fail "list failed"; }
  [ ! -e "$T/marker-list-script" ] || fail "list executed SCRIPT from state file"
  [ ! -e "$T/marker-list-ref" ] || fail "list executed REF from state file"
  grep -q 'port=9001' "$T/list2.out" || fail "list omitted port"
  grep -q 'status=running' "$T/list2.out" || fail "list omitted status"
  grep -q 'script=start' "$T/list2.out" || fail "list omitted script"
  grep -q 'ag-preview-crafted' "$FAKE_DOCKER_INSPECT_LOG" || fail "list did not inspect the valid container"

  bad_state="$PREVIEW_ROOT/state/crafted-bad.env"
  {
    printf 'NAME=crafted-bad\n'
    printf 'PORT=9004\n'
    printf 'BACKEND=19004\n'
    printf "CONTAINER=ag-preview-x'; touch %s; #\n" "$T/marker-list-container"
    printf 'IMAGE=ag-preview:crafted-bad\n'
    printf 'SCRIPT=start\n'
    printf 'TOKEN=agb_crafted_state_token\n'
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
    printf 'SCRIPT=start\n'
    printf 'TOKEN=agb_crafted_state_token\n'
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
    printf 'SCRIPT=start\n'
    printf 'TOKEN=agb_crafted_state_token\n'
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
  export FAKE_DOCKER_FORCE_TOKEN="agb_crafted_\$(id>$marker)"
  if "$PREVIEW" up --pr "$SHA" --name tok \
      > "$T/tok.out" 2> "$T/tok.err"; then
    fail "up accepted a token with shell metacharacters"
  fi
  [ ! -e "$marker" ] || fail "up executed command substitution from the docker token"
  grep -qi 'token' "$T/tok.err" || fail "up did not report invalid token"
  [ ! -e "$PREVIEW_ROOT/state/tok.env" ] || fail "invalid token reached remote state"
}

test_invalid_token_failure_removes_container() {
  reset_remote tokorphan
  export FAKE_DOCKER_FORCE_TOKEN='bad;token'
  if "$PREVIEW" up --pr "$SHA" --name tokorphan \
      > "$T/tokorphan.out" 2> "$T/tokorphan.err"; then
    fail "up accepted an invalid token with a shell metacharacter"
  fi
  grep -qi 'token' "$T/tokorphan.err" || fail "up did not report invalid token"
  [ ! -e "$PREVIEW_ROOT/state/tokorphan.env" ] || fail "invalid token reached remote state"
  [ ! -e "$PREVIEW_ROOT/caddy/tokorphan.caddy" ] || fail "invalid token wrote a caddy block"
  [ ! -e "$FAKE_DOCKER_STATE_DIR/ag-preview-tokorphan" ] \
    || fail "token failure left the container running"
}

test_explicit_port_conflict_is_rejected() {
  reset_remote pconf
  export FAKE_SS_LISTEN="19002"
  if "$PREVIEW" up --pr "$SHA" --name pconf --port 9002 \
      > "$T/pconf.out" 2> "$T/pconf.err"; then
    fail "up accepted an explicit port whose backend is already in use"
  fi
  grep -q 'already in use' "$T/pconf.err" || fail "up did not explain the port conflict"
  [ ! -e "$PREVIEW_ROOT/state/pconf.env" ] || fail "port conflict wrote remote state"
  [ ! -e "$FAKE_DOCKER_RUN_LOG" ] || fail "port conflict reached docker run"
}

test_alloc_port_skips_busy_backend() {
  reset_remote portskip
  export FAKE_SS_LISTEN="19000"
  "$PREVIEW" up --pr "$SHA" --name autoport \
    > "$T/portskip.out" 2> "$T/portskip.err" \
    || { cat "$T/portskip.err" >&2; fail "up with busy 9000 failed"; }
  grep -qxF 'https://preview.invalid:9001/?token=agb_preview_token_1' "$T/portskip.out" \
    || fail "alloc_port did not skip the busy port 9000: $(cat "$T/portskip.out")"
}

test_normal_up_down_flow() {
  reset_remote normal
  "$PREVIEW" up --pr "$SHA" --name ok --script start \
    > "$T/normal.out" 2> "$T/normal.err" || { cat "$T/normal.err" >&2; fail "normal up failed"; }
  grep -qxF 'https://preview.invalid:9000/?token=agb_preview_token_1' "$T/normal.out" \
    || fail "normal up URL mismatch"
  [ -f "$PREVIEW_ROOT/state/ok.env" ] || fail "normal up did not write state"
  "$PREVIEW" list > "$T/normal-list.out" 2>&1 || fail "normal list failed"
  grep -q 'ok ' "$T/normal-list.out" || fail "normal list omitted preview"
  grep -q 'status=running' "$T/normal-list.out" || fail "normal list omitted status"
  grep -q 'script=start' "$T/normal-list.out" || fail "normal list omitted script"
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
run_test test_up_wipes_data_dir_and_runs_script
run_test test_up_with_named_script
run_test test_up_script_none_starts_plain_hub
run_test test_two_ups_get_different_tokens
run_test test_up_ref_is_not_executed_or_persisted
run_test test_up_rejects_bad_script_before_remote
run_test test_up_rejects_multiline_name
run_test test_list_does_not_source_state
run_test test_state_backed_docker_fields_are_validated
run_test test_token_output_is_not_executed_or_persisted
run_test test_invalid_token_failure_removes_container
run_test test_explicit_port_conflict_is_rejected
run_test test_alloc_port_skips_busy_backend
run_test test_normal_up_down_flow

if [ "$FAILED" -ne 0 ]; then
  printf '%s preview test(s) failed\n' "$FAILED" >&2
  exit 1
fi
printf 'all preview tests passed\n'
