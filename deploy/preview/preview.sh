#!/usr/bin/env bash
# Acceptance preview toolchain.
#
# Runs one isolated Hub container per unmerged PR on the Hub host, publishes it
# over HTTPS on a dedicated port (9000-9100) through Caddy, and prints the
# ready-to-open URL (boss login token in the query string). Every `up` wipes
# that preview's data directory first, so the Hub starts empty and generates a
# new random boss token; the printed link opens logged in. The production data
# directory is never touched.
#
# Usage:
#   preview.sh up   --pr <git-ref> [--name NAME] [--script NAME] [--port N]
#   preview.sh down --name NAME [--purge]
#   preview.sh gc   [--max-age-hours N] [--keep-data]
#   preview.sh list
#   preview.sh url  --name NAME
#   preview.sh logs --name NAME
#
# --script picks test/e2e/scripts/<NAME>.yaml for the scripted fake runtime
# (default: start). --script none starts a plain empty Hub with no fake
# runtime. The script runs where the repository lives and drives the Hub host
# over SSH (docker, Caddy). See deploy/preview/README.md for prerequisites.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
SELF_DIR="$REPO_ROOT/deploy/preview"
SCRIPTS_DIR="$REPO_ROOT/test/e2e/scripts"

# --- configuration (environment overridable) -------------------------------
PREVIEW_REMOTE="${PREVIEW_REMOTE:-root@43.153.79.19}"
# Team/project-level key and known_hosts; override with PREVIEW_SSH_KEY /
# PREVIEW_KNOWN_HOSTS (or PREVIEW_SSH_OPTS) when a different team key is used.
PREVIEW_SSH_KEY="${PREVIEW_SSH_KEY:-$HOME/.ssh/agent_groups_preview}"
PREVIEW_KNOWN_HOSTS="${PREVIEW_KNOWN_HOSTS:-$HOME/.ssh/known_hosts}"
PREVIEW_SSH_OPTS="${PREVIEW_SSH_OPTS:--o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=$PREVIEW_KNOWN_HOSTS -o ConnectTimeout=15}"
PREVIEW_ORIGIN="${PREVIEW_ORIGIN:-https://43-153-79-19.sslip.io}"
PREVIEW_DOMAIN="${PREVIEW_DOMAIN:-43-153-79-19.sslip.io}"
PREVIEW_ROOT="${PREVIEW_ROOT:-/opt/agent-groups-preview}"
PREVIEW_PORT_MIN="${PREVIEW_PORT_MIN:-9000}"
PREVIEW_PORT_MAX="${PREVIEW_PORT_MAX:-9100}"
PREVIEW_BACKEND_OFFSET="${PREVIEW_BACKEND_OFFSET:-10000}"
PREVIEW_PNPM="${PREVIEW_PNPM:-pnpm}"
PREVIEW_NODE="${PREVIEW_NODE:-node}"
PREVIEW_GO="${PREVIEW_GO:-go}"
# Release toolchain (see .github/workflows/ci.yml and go.mod): Node 24,
# pnpm 10, and the go version pinned in go.mod.
PREVIEW_NODE_MAJOR="${PREVIEW_NODE_MAJOR:-24}"
PREVIEW_PNPM_MAJOR="${PREVIEW_PNPM_MAJOR:-10}"
PREVIEW_ALLOW_TOOLCHAIN_MISMATCH="${PREVIEW_ALLOW_TOOLCHAIN_MISMATCH:-}"
PREVIEW_LOCK_TIMEOUT="${PREVIEW_LOCK_TIMEOUT:-30}"
PREVIEW_LOCK_TTL="${PREVIEW_LOCK_TTL:-300}"
PREVIEW_TTL_HOURS="${PREVIEW_TTL_HOURS:-24}"
CADDYFILE="${CADDYFILE:-/etc/caddy/Caddyfile}"
CADDY_PREVIEW_FILE="${CADDY_PREVIEW_FILE:-/etc/caddy/preview.caddy}"
PREVIEW_MEMORY="${PREVIEW_MEMORY:-1g}"
PREVIEW_CPUS="${PREVIEW_CPUS:-1}"

log()  { printf '%s\n' "$*" >&2; }
die()  { printf 'error: %s\n' "$*" >&2; exit 1; }

usage() {
  awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0"
  exit "${1:-0}"
}

ssh_run() {
  # shellcheck disable=SC2086
  ssh $PREVIEW_SSH_OPTS -i "$PREVIEW_SSH_KEY" "$PREVIEW_REMOTE" "$@"
}

valid_name() {
  local LC_ALL=C
  case "${1:-}" in
    ''|*[!a-z0-9._-]*) return 1 ;;
    [a-z0-9]*) return 0 ;;
    *) return 1 ;;
  esac
}

valid_container() {
  local LC_ALL=C
  case "${1:-}" in
    ''|*[!a-z0-9._-]*) return 1 ;;
    ag-preview-[a-z0-9]*) return 0 ;;
    *) return 1 ;;
  esac
}

valid_image() {
  local LC_ALL=C
  case "${1:-}" in
    ''|*[!a-z0-9.:_-]*) return 1 ;;
    ag-preview:[a-z0-9]*) return 0 ;;
    *) return 1 ;;
  esac
}

valid_token() {
  local LC_ALL=C
  case "${1:-}" in
    ''|*[!A-Za-z0-9._-]*) return 1 ;;
    [A-Za-z0-9]*) return 0 ;;
    *) return 1 ;;
  esac
}

require_name() {
  [ -n "${1:-}" ] || die "--name is required"
  valid_name "$1" || die "invalid name '$1' (want [a-z0-9][a-z0-9._-]*)"
}

require_uint() {
  case "${2:-}" in
    ''|*[!0-9]*) die "invalid $1: '${2:-}' (want a non-negative integer)" ;;
  esac
}

slugify() {
  printf '%s' "$1" | tr '[:upper:]' '[:lower:]' | sed 's#[^a-z0-9._-]#-#g; s#-\{2,\}#-#g; s#^-*##; s#-*$##'
}

# Remote-host mkdir lock shared by port reservation and Caddy config edits.
# Holds a timestamp in $lock/ts so a lock left by a dead process is reclaimed
# once it is older than $ttl seconds.
remote_lock_snippet() {
  cat <<'LOCK'
acquire_lock() {
  lock="$1"; timeout="$2"; ttl="$3"
  # On hosts with flock (Linux), hold a kernel lock in addition to the mkdir
  # convention so racing callers can never both create/reclaim $lock.
  if command -v flock >/dev/null 2>&1; then
    exec 9>"$lock.flock"
    if ! flock -w "$timeout" 9; then
      echo "preview lock is busy ($lock); remove it if stale" >&2
      exit 6
    fi
  fi
  start="$(date +%s)"
  while ! mkdir "$lock" 2>/dev/null; do
    now="$(date +%s)"
    ts="$(cat "$lock/ts" 2>/dev/null || echo 0)"
    case "$ts" in ''|*[!0-9]*) ts=0 ;; esac
    if [ "$ts" -gt 0 ] && [ $((now - ts)) -ge "$ttl" ]; then
      rm -rf "$lock"
      continue
    fi
    if [ $((now - start)) -ge "$timeout" ]; then
      echo "preview lock is busy ($lock); remove it if stale" >&2
      exit 6
    fi
    sleep 1
  done
  printf '%s\n' "$(date +%s)" > "$lock/ts"
  trap 'rm -rf "$lock"' EXIT
}
LOCK
}

# Atomically validate/allocate a preview port and write a reservation file
# under a remote lock, so concurrent `up` runs cannot pick the same port.
reserve_port() {
  local name="$1" explicit="$2" script="$3"
  { remote_lock_snippet; cat <<'SCRIPT'
set -euo pipefail
name="$1"; explicit="$2"; script="$3"; min="$4"; max="$5"; offset="$6"; root="$7"; timeout="$8"; ttl="${9}"
state="$root/state/$name.env"
reserve="$root/state/$name.reserve"
lock="$root/.lock"
acquire_lock "$lock" "$timeout" "$ttl"
if [ -e "$state" ] || [ -e "$reserve" ]; then
  echo "preview '$name' already exists (preview.sh down --name $name first)" >&2
  exit 2
fi
used="$(cat "$root"/state/*.env "$root"/state/*.reserve 2>/dev/null | sed -n 's/^PORT=//p' | tr '\n' ' ' || true)"
if [ -n "$explicit" ]; then
  case "$explicit" in ''|*[!0-9]*) echo "--port must be numeric" >&2; exit 3 ;; esac
  if [ "$explicit" -lt "$min" ] || [ "$explicit" -gt "$max" ]; then
    echo "--port out of range $min-$max" >&2
    exit 3
  fi
  case " $used " in
    *" $explicit "*) echo "--port $explicit is already in use by an existing preview" >&2; exit 4 ;;
  esac
  backend=$((explicit + offset))
  if ss -ltn 2>/dev/null | grep -q ":$backend "; then
    echo "--port $explicit is already in use (backend 127.0.0.1:$backend)" >&2
    exit 4
  fi
  port="$explicit"
else
  port=""
  p="$min"
  while [ "$p" -le "$max" ]; do    case " $used " in
      *" $p "*) ;;
      *)
        backend=$((p + offset))
        if ! ss -ltn 2>/dev/null | grep -q ":$backend "; then
          port="$p"
          break
        fi
        ;;
    esac
    p=$((p + 1))
  done
  if [ -z "$port" ]; then
    echo "no free preview port in $min-$max" >&2
    exit 5
  fi
fi
backend=$((port + offset))
umask 077
tmp="$root/state/.$name.reserve.$$"
printf 'NAME=%s\nPORT=%s\nBACKEND=%s\nSCRIPT=%s\n' "$name" "$port" "$backend" "$script" > "$tmp"
chmod 600 "$tmp"
mv "$tmp" "$reserve"
printf '%s\n' "$port"
SCRIPT
  } | ssh_run "bash -s -- '$name' '$explicit' '$script' '$PREVIEW_PORT_MIN' '$PREVIEW_PORT_MAX' '$PREVIEW_BACKEND_OFFSET' '$PREVIEW_ROOT' '$PREVIEW_LOCK_TIMEOUT' '$PREVIEW_LOCK_TTL'"
}

# Keep the preview build on the release toolchain (Node 24, pnpm 10, go from
# go.mod). A mismatch is rejected before building unless explicitly overridden.
check_toolchain() {
  local src="$1" expected_go got_go got_node got_pnpm problems=""
  expected_go=""
  if [ -f "$src/go.mod" ]; then
    expected_go="$(awk '$1 == "go" { print $2; exit }' "$src/go.mod")"
  fi
  got_go="$("$PREVIEW_GO" version 2>/dev/null | sed -n 's/^go version go\([^ ]*\).*/\1/p' | head -n1 || true)"
  if [ -n "$expected_go" ] && [ "$got_go" != "$expected_go" ]; then
    problems="${problems}go ${expected_go} (go.mod) != ${got_go:-missing}; "
  fi
  got_node="$("$PREVIEW_NODE" -v 2>/dev/null || true)"
  case "$got_node" in
    v"$PREVIEW_NODE_MAJOR".*) ;;
    *) problems="${problems}node ${PREVIEW_NODE_MAJOR}.x (release CI) != ${got_node:-missing}; " ;;
  esac
  got_pnpm="$(sh -c "$PREVIEW_PNPM -v" 2>/dev/null | head -n1 || true)"
  case "$got_pnpm" in
    "$PREVIEW_PNPM_MAJOR".*) ;;
    *) problems="${problems}pnpm ${PREVIEW_PNPM_MAJOR}.x (release CI) != ${got_pnpm:-missing}; " ;;
  esac
  if [ -n "$problems" ]; then
    if [ -n "$PREVIEW_ALLOW_TOOLCHAIN_MISMATCH" ]; then
      log "warning: preview build toolchain differs from release: ${problems%; }"
    else
      die "preview build toolchain differs from release: ${problems%; } (set PREVIEW_ALLOW_TOOLCHAIN_MISMATCH=1 to override)"
    fi
  fi
}

ensure_remote_layout() {
  ssh_run "umask 077 && mkdir -p '$PREVIEW_ROOT'/{state,caddy,data,scripts,context} && chmod 700 '$PREVIEW_ROOT' '$PREVIEW_ROOT/state' && touch '$CADDY_PREVIEW_FILE'"
}

ensure_caddy_import() {
  { remote_lock_snippet; cat <<'SCRIPT'
set -euo pipefail
caddyfile="$1"; previewfile="$2"; root="$3"; timeout="$4"; ttl="$5"
acquire_lock "$root/.lock" "$timeout" "$ttl"
if [ ! -f "$caddyfile" ]; then
  echo "missing $caddyfile" >&2
  exit 1
fi
if ! grep -qxF "import $previewfile" "$caddyfile"; then
  backup="$caddyfile.preview-backup"
  if [ ! -e "$backup" ]; then
    # Unique temp + rename: GNU cp opens a missing destination with O_EXCL,
    # so two unsynchronized copies to the same new backup fail with EEXIST.
    cp -p "$caddyfile" "$backup.$$"
    mv -f "$backup.$$" "$backup"
  fi
  # Write the updated Caddyfile via temp + rename as well, so a concurrent
  # writer (or a stale/reclaimed lock) can never leave a half-appended file
  # or duplicate the import line.
  tmp="$caddyfile.preview-tmp.$$"
  cp -p "$caddyfile" "$tmp"
  printf '\n# acceptance preview instances (deploy/preview/preview.sh)\nimport %s\n' "$previewfile" >> "$tmp"
  mv -f "$tmp" "$caddyfile"
fi
SCRIPT
  } | ssh_run "bash -s -- '$CADDYFILE' '$CADDY_PREVIEW_FILE' '$PREVIEW_ROOT' '$PREVIEW_LOCK_TIMEOUT' '$PREVIEW_LOCK_TTL'"
}

sync_caddy() {
  ssh_run "
    set -e
    tmp=\$(mktemp '$CADDY_PREVIEW_FILE.XXXXXX')
    log=\$(mktemp /tmp/preview-caddy-validate.XXXXXX)
    trap 'rm -f \"\$tmp\" \"\$log\"' EXIT
    { echo '# Generated by deploy/preview/preview.sh - do not edit by hand.'; cat '$PREVIEW_ROOT'/caddy/*.caddy 2>/dev/null || true; } > \"\$tmp\"
    mv \"\$tmp\" '$CADDY_PREVIEW_FILE'
    if ! caddy validate --config '$CADDYFILE' --adapter caddyfile >\"\$log\" 2>&1; then
      echo 'caddy config invalid; not reloading:' >&2
      cat \"\$log\" >&2
      exit 1
    fi
    caddy reload --config '$CADDYFILE' --adapter caddyfile >/dev/null
  "
}

state_path()   { printf '%s/state/%s.env' "$PREVIEW_ROOT" "$1"; }
reserve_path() { printf '%s/state/%s.reserve' "$PREVIEW_ROOT" "$1"; }

cmd_up() {
  ref=""; name=""; script="start"; port=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --pr) ref="$2"; shift 2 ;;
      --name) name="$2"; shift 2 ;;
      --script) script="$2"; shift 2 ;;
      --port) port="$2"; shift 2 ;;
      *) die "unknown option $1" ;;
    esac
  done
  [ -n "$ref" ] || die "--pr <git-ref> is required"
  sha="$(git -C "$REPO_ROOT" rev-parse --verify "$ref^{commit}" 2>/dev/null)" || die "cannot resolve git ref '$ref'"
  short="$(printf '%s' "$sha" | cut -c1-7)"
  if [ -z "$name" ]; then
    branch="$(git -C "$REPO_ROOT" rev-parse --abbrev-ref "$ref" 2>/dev/null || true)"
    [ "$branch" = "HEAD" ] || [ -z "$branch" ] && branch="$short"
    name="$(slugify "$branch")-$short"
  fi
  valid_name "$name" || die "invalid name '$name'"

  script_src=""
  if [ "$script" != "none" ]; then
    valid_name "$script" || die "invalid script '$script' (want [a-z0-9][a-z0-9._-]* or none)"
    script_src="$SCRIPTS_DIR/$script.yaml"
    [ -f "$script_src" ] || die "unknown script '$script' (no test/e2e/scripts/$script.yaml)"
  fi

  require_uint PREVIEW_PORT_MIN "$PREVIEW_PORT_MIN"
  require_uint PREVIEW_PORT_MAX "$PREVIEW_PORT_MAX"
  require_uint PREVIEW_BACKEND_OFFSET "$PREVIEW_BACKEND_OFFSET"
  require_uint PREVIEW_LOCK_TIMEOUT "$PREVIEW_LOCK_TIMEOUT"
  require_uint PREVIEW_LOCK_TTL "$PREVIEW_LOCK_TTL"
  require_uint PREVIEW_NODE_MAJOR "$PREVIEW_NODE_MAJOR"
  require_uint PREVIEW_PNPM_MAJOR "$PREVIEW_PNPM_MAJOR"
  [ "$PREVIEW_PORT_MIN" -le "$PREVIEW_PORT_MAX" ] || die "PREVIEW_PORT_MIN ($PREVIEW_PORT_MIN) is above PREVIEW_PORT_MAX ($PREVIEW_PORT_MAX)"

  explicit_port=""
  if [ -n "$port" ]; then
    case "$port" in
      ''|*[!0-9]*) die "--port must be numeric" ;;
    esac
    [ "$port" -ge "$PREVIEW_PORT_MIN" ] && [ "$port" -le "$PREVIEW_PORT_MAX" ] || die "--port out of range $PREVIEW_PORT_MIN-$PREVIEW_PORT_MAX"
    explicit_port="$port"
  fi

  ensure_remote_layout

  work=""
  state_file="$(state_path "$name")"
  reserve_file="$(reserve_path "$name")"
  caddy_file="$PREVIEW_ROOT/caddy/$name.caddy"
  image="ag-preview:$name"
  container="ag-preview-$name"
  owns=0
  started=0
  context_uploaded=0
  state_written=0
  caddy_written=0
  keep_container=0
  cleanup_up() {
    local rc=$?
    trap - EXIT
    if [ -n "$work" ]; then rm -rf "$work" || true; fi
    if [ "$keep_container" != 1 ] && [ "$owns" = 1 ]; then
      if [ "$started" = 1 ]; then
        ssh_run "docker rm -f '$container' >/dev/null 2>&1 || true" >/dev/null 2>&1 || true
      fi
      if [ "$state_written" = 1 ] || [ "$caddy_written" = 1 ]; then
        ssh_run "rm -f '$state_file' '$caddy_file'" >/dev/null 2>&1 || true
        if [ "$caddy_written" = 1 ]; then
          sync_caddy >/dev/null 2>&1 || true
        fi
      fi
      ssh_run "rm -f '$reserve_file'" >/dev/null 2>&1 || true
      if [ "$context_uploaded" = 1 ]; then
        ssh_run "rm -rf '$PREVIEW_ROOT/context/$name' '$PREVIEW_ROOT/data/$name'; docker image rm '$image' >/dev/null 2>&1 || true" >/dev/null 2>&1 || true
      fi
    fi
    exit "$rc"
  }
  trap cleanup_up EXIT
  trap 'exit 129' HUP
  trap 'exit 130' INT
  trap 'exit 143' TERM

  log "==> reserving a preview port"
  port="$(reserve_port "$name" "$explicit_port" "$script")" || die "could not reserve a preview port"
  owns=1
  backend=$((port + PREVIEW_BACKEND_OFFSET))

  work="$(mktemp -d "${TMPDIR:-/tmp}/ag-preview.XXXXXX")"

  log "==> building $ref ($short) with embedded web UI"
  mkdir -p "$work/src" "$work/ctx"
  git -C "$REPO_ROOT" archive "$sha" | tar -x -C "$work/src"
  check_toolchain "$work/src"
  (
    cd "$work/src/web"
    sh -c "$PREVIEW_PNPM install --frozen-lockfile"
    sh -c "$PREVIEW_PNPM build"
  )
  rm -rf "$work/src/internal/hub/webdist/files"
  mkdir -p "$work/src/internal/hub/webdist/files"
  cp -R "$work/src/web/dist/." "$work/src/internal/hub/webdist/files/"
  touch "$work/src/internal/hub/webdist/files/.gitkeep"
  (
    cd "$work/src"
    GOOS=linux GOARCH=amd64 CGO_ENABLED=0 "$PREVIEW_GO" build \
      -ldflags "-X main.version=preview-$short" \
      -o "$work/ctx/agent-groups" ./cmd/agent-groups
  )
  cp "$SELF_DIR/Dockerfile" "$SELF_DIR/entrypoint.sh" "$work/ctx/"

  log "==> uploading build context and building $image on $PREVIEW_REMOTE"
  context_uploaded=1
  tar -C "$work/ctx" -cf - . | ssh_run "mkdir -p '$PREVIEW_ROOT/context/$name' && tar -xf - -C '$PREVIEW_ROOT/context/$name'"
  ssh_run "cd '$PREVIEW_ROOT/context/$name' && docker build -q -t '$image' . >/dev/null"

  script_mount=""
  script_env=""
  if [ "$script" != "none" ]; then
    log "==> uploading script '$script'"
    ssh_run "mkdir -p '$PREVIEW_ROOT/scripts'"
    ssh_run "cat > '$PREVIEW_ROOT/scripts/$script.yaml'" < "$script_src"
    script_mount="-v '$PREVIEW_ROOT/scripts/$script.yaml:/scripts/$script.yaml:ro'"
    script_env="-e AG_E2E_FAKE_RUNTIME=1 -e AG_FAKE_SCRIPT='/scripts/$script.yaml' -e AG_FAKE_SCRIPT_SPEED=1"
  fi

  public_url="$PREVIEW_ORIGIN:$port"
  log "==> starting $container on 127.0.0.1:$backend (public $public_url)"
  started=1
  ssh_run "rm -rf '$PREVIEW_ROOT/data/$name' && mkdir -p '$PREVIEW_ROOT/data/$name' || exit 1
    docker rm -f '$container' >/dev/null 2>&1 || true
    docker run -d --name '$container' \
      --memory '$PREVIEW_MEMORY' --memory-swap '$PREVIEW_MEMORY' --cpus '$PREVIEW_CPUS' \
      --label agent-groups-preview='$name' \
      -p 127.0.0.1:$backend:4517 \
      -v '$PREVIEW_ROOT/data/$name:/data' \
      $script_mount \
      $script_env \
      -e PREVIEW_PUBLIC_URL='$public_url' \
      '$image' >/dev/null"

  log "==> waiting for the hub to answer"
  ok=""
  i=0
  while [ "$i" -lt 60 ]; do
    if ssh_run "curl -fsS -o /dev/null 'http://127.0.0.1:$backend/api/v1/health'" >/dev/null 2>&1; then ok=1; break; fi
    i=$((i + 1))
    sleep 1
  done
  if [ -z "$ok" ]; then
    ssh_run "docker logs --tail 80 '$container'" >&2 || true
    die "hub did not become healthy; container removed"
  fi

  # The empty data dir makes the Hub create a random boss token and print its
  # one-time access URL in the logs; read it (retrying: health can answer
  # before the hub prints the link while the local node is still starting).
  log "==> reading the first-run boss token"
  token=""
  i=0
  while [ "$i" -lt 30 ]; do
    token="$(ssh_run "docker logs '$container' 2>&1" 2>/dev/null | sed -n 's#^open: .*[?&]token=\([^[:space:]]*\).*$#\1#p' | head -n1 || true)"
    if [ -n "$token" ]; then break; fi
    i=$((i + 1))
    sleep 1
  done
  [ -n "$token" ] || die "could not determine the preview boss token"
  valid_token "$token" || die "invalid preview boss token"

  created="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  state_written=1
  {
    printf 'NAME=%s\n' "$name"
    printf 'PORT=%s\n' "$port"
    printf 'BACKEND=%s\n' "$backend"
    printf 'CONTAINER=%s\n' "$container"
    printf 'IMAGE=%s\n' "$image"
    printf 'SHA=%s\n' "$sha"
    printf 'SCRIPT=%s\n' "$script"
    printf 'TOKEN=%s\n' "$token"
    printf 'PUBLIC_URL=%s\n' "$public_url"
    printf 'CREATED_AT=%s\n' "$created"
  } | ssh_run "umask 077 && cat > '$state_file' && chmod 600 '$state_file' && rm -f '$reserve_file'"
  caddy_written=1
  {
    printf '%s:%s {\n' "$PREVIEW_DOMAIN" "$port"
    printf '\tencode zstd gzip\n'
    printf '\treverse_proxy 127.0.0.1:%s\n' "$backend"
    printf '}\n'
  } | ssh_run "cat > '$caddy_file'"

  ensure_caddy_import
  sync_caddy

  url="$(preview_url "$name")"
  log "==> preview ready"
  printf '%s\n' "$url"
  keep_container=1
}

preview_url() {
  st="$(ssh_run "cat '$(state_path "$1")' 2>/dev/null")" || return 1
  [ -n "$st" ] || return 1
  token="$(printf '%s\n' "$st" | sed -n 's/^TOKEN=//p' | head -n1)"
  pub="$(printf '%s\n' "$st" | sed -n 's/^PUBLIC_URL=//p' | head -n1)"
  printf '%s/?token=%s\n' "$pub" "$token"
}

# Remove one preview's container/state/Caddy block, its script file when no
# other preview references it, and (with purge) its data/context/image.
remove_preview() {
  name="$1"; purge="${2:-}"
  state_file="$(state_path "$name")"
  reserve_file="$(reserve_path "$name")"
  if ssh_run "test -f '$state_file'"; then
    container="$(ssh_run "sed -n 's/^CONTAINER=//p' '$state_file' | head -n1")"
    image="$(ssh_run "sed -n 's/^IMAGE=//p' '$state_file' | head -n1")"
    script_name="$(ssh_run "sed -n 's/^SCRIPT=//p' '$state_file' | head -n1")"
    valid_container "$container" || die "invalid state for '$name' (CONTAINER)"
    valid_image "$image" || die "invalid state for '$name' (IMAGE)"
    case "$script_name" in
      ''|none) script_name="" ;;
      *) valid_name "$script_name" || die "invalid state for '$name' (SCRIPT)" ;;
    esac
    ssh_run "docker rm -f '$container' >/dev/null 2>&1 || true
      rm -f '$state_file' '$reserve_file' '$PREVIEW_ROOT/caddy/$name.caddy'"
  else
    container="ag-preview-$name"
    image="ag-preview:$name"
    script_name="$(ssh_run "sed -n 's/^SCRIPT=//p' '$reserve_file' | head -n1")"
    case "$script_name" in
      ''|none) script_name="" ;;
      *) valid_name "$script_name" || die "invalid state for '$name' (SCRIPT)" ;;
    esac
    ssh_run "docker rm -f '$container' >/dev/null 2>&1 || true
      rm -f '$reserve_file' '$PREVIEW_ROOT/caddy/$name.caddy'"
  fi
  sync_caddy
  if [ -n "$script_name" ]; then
    ssh_run "if ! grep -lsxF 'SCRIPT=$script_name' '$PREVIEW_ROOT'/state/*.env >/dev/null 2>&1; then rm -f '$PREVIEW_ROOT/scripts/$script_name.yaml'; fi"
  fi
  if [ -n "$purge" ]; then
    ssh_run "rm -rf '$PREVIEW_ROOT/data/$name' '$PREVIEW_ROOT/context/$name'; docker image rm '$image' >/dev/null 2>&1 || true"
  fi
  log "preview '$name' removed"
}

cmd_down() {
  name=""; purge=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --name) name="$2"; shift 2 ;;
      --purge) purge=1; shift ;;
      *) die "unknown option $1" ;;
    esac
  done
  require_name "$name"
  if ! ssh_run "test -f '$(state_path "$name")' || test -f '$(reserve_path "$name")'"; then
    die "no preview named '$name'"
  fi
  remove_preview "$name" "$purge"
}

cmd_gc() {
  hours="$PREVIEW_TTL_HOURS"; purge=1
  while [ $# -gt 0 ]; do
    case "$1" in
      --max-age-hours) hours="$2"; shift 2 ;;
      --keep-data) purge=""; shift ;;
      *) die "unknown option $1" ;;
    esac
  done
  require_uint PREVIEW_TTL_HOURS "$hours"
  ensure_remote_layout
  minutes=$((hours * 60))
  old_files="$(ssh_run "find '$PREVIEW_ROOT/state' -maxdepth 1 -type f -mmin +$minutes -print 2>/dev/null")" || old_files=""
  old_names=""
  while IFS= read -r f; do
    [ -n "$f" ] || continue
    case "$f" in
      *.env)
        n="${f##*/}"; old_names="${old_names}${n%.env}"$'\n' ;;
      *.reserve)
        n="${f##*/}"; old_names="${old_names}${n%.reserve}"$'\n' ;;
    esac
  done <<< "$old_files"
  old_names="$(printf '%s' "$old_names" | sort -u)"
  removed=0; failed=0
  while IFS= read -r cname; do
    [ -n "$cname" ] || continue
    if ! valid_name "$cname"; then
      log "gc: skipping invalid preview name '$cname'"
      failed=$((failed + 1))
      continue
    fi
    if ( remove_preview "$cname" "$purge" ); then
      removed=$((removed + 1))
    else
      log "gc: failed to remove preview '$cname'"
      failed=$((failed + 1))
    fi
  done <<< "$old_names"
  log "gc: reclaimed $removed expired preview(s)"
  [ "$failed" -eq 0 ] || die "gc failed for $failed preview(s)"
}

cmd_list() {
  ensure_remote_layout
  # State files are data, not shell code: never source them on the Hub host.
  ssh_run "for f in '$PREVIEW_ROOT'/state/*.env; do
    [ -f \"\$f\" ] || continue
    name=\$(sed -n 's/^NAME=//p' \"\$f\" | head -n1)
    port=\$(sed -n 's/^PORT=//p' \"\$f\" | head -n1)
    backend=\$(sed -n 's/^BACKEND=//p' \"\$f\" | head -n1)
    container=\$(sed -n 's/^CONTAINER=//p' \"\$f\" | head -n1)
    script=\$(sed -n 's/^SCRIPT=//p' \"\$f\" | head -n1)
    if [ -z \"\$container\" ]; then
      status=missing
    else
      valid_container=0
      case \"\$container\" in
        ag-preview-[a-z0-9]*)
          case \"\$container\" in
            *[!a-z0-9._-]*) ;;
            *) valid_container=1 ;;
          esac
          ;;
      esac
      if [ \"\$valid_container\" = 1 ]; then
        status=\$(docker inspect -f '{{.State.Status}}' \"\$container\" 2>/dev/null || echo missing)
      else
        status=invalid
      fi
    fi
    printf '%-40s port=%s backend=%s status=%s script=%s\n' \"\$name\" \"\$port\" \"\$backend\" \"\$status\" \"\$script\"
  done"
}

cmd_url() {
  name=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --name) name="$2"; shift 2 ;;
      *) die "unknown option $1" ;;
    esac
  done
  require_name "$name"
  preview_url "$name" || die "no preview named '$name'"
}

cmd_logs() {
  name=""
  while [ $# -gt 0 ]; do
    case "$1" in
      --name) name="$2"; shift 2 ;;
      *) die "unknown option $1" ;;
    esac
  done
  require_name "$name"
  container="$(ssh_run "sed -n 's/^CONTAINER=//p' '$(state_path "$name")' | head -n1")"
  valid_container "$container" || die "invalid state for '$name' (CONTAINER)"
  ssh_run "docker logs --tail 200 '$container'"
}

main() {
  [ $# -gt 0 ] || usage 1
  cmd="$1"; shift
  case "$cmd" in
    up) cmd_up "$@" ;;
    down) cmd_down "$@" ;;
    gc) cmd_gc "$@" ;;
    list) cmd_list "$@" ;;
    url) cmd_url "$@" ;;
    logs) cmd_logs "$@" ;;
    -h|--help|help) usage 0 ;;
    *) die "unknown command '$cmd' (want up|down|gc|list|url|logs)" ;;
  esac
}

main "$@"
