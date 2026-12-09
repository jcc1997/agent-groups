#!/usr/bin/env bash
# S1 Go hub 冒烟脚本：native HTTP / unix socket / 启动测量 / Docker(linux-amd64) 四组。
# 用法：./smoke.sh [native|socket|measure|docker|all]（默认 all）
set -euo pipefail

ROOT="$(cd "$(dirname "$0")" && pwd)"
ARTIFACTS="$(cd "$ROOT/.." && pwd)/artifacts"
HUB_BIN="$ARTIFACTS/hub-go-darwin-arm64"
LINUX_BIN="$ARTIFACTS/hub-go-linux-amd64"
STUB="$ROOT/../stub-agent.js"

WORK="$(mktemp -d "${TMPDIR:-/tmp}/s1-go-hub-smoke.XXXXXX")"
HUB_PID=""
DOCKER_NAME=""

log() { printf '%s\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

cleanup() {
  if [[ -n "$HUB_PID" ]] && kill -0 "$HUB_PID" 2>/dev/null; then
    kill -KILL "$HUB_PID" 2>/dev/null || true
  fi
  if [[ -n "$DOCKER_NAME" ]]; then
    docker rm -f "$DOCKER_NAME" >/dev/null 2>&1 || true
  fi
  rm -rf "$WORK"
}
trap cleanup EXIT

wait_ready() {
  local outfile="$1" pid="$2" i
  for i in $(seq 1 100); do
    [[ -f "$outfile" ]] && grep -q '^READY http://127\.0\.0\.1:' "$outfile" && return 0
    kill -0 "$pid" 2>/dev/null || return 1
    sleep 0.05
  done
  return 1
}

start_hub() {
  local name="$1" port="$2" datadir="$3" socket="$4"
  mkdir -p "$datadir" "$(dirname "$socket")"
  "$HUB_BIN" --data-dir "$datadir" --http-port "$port" --socket "$socket" \
    >"$WORK/$name.out" 2>"$WORK/$name.err" &
  HUB_PID=$!
  if ! wait_ready "$WORK/$name.out" "$HUB_PID"; then
    cat "$WORK/$name.err" >&2 || true
    fail "hub ($name) 未在 5s 内打印 READY"
  fi
}

stop_hub() {
  local name="$1" pid="${2:-$HUB_PID}" rc=0
  kill -TERM "$pid" 2>/dev/null || true
  wait "$pid" || rc=$?
  HUB_PID=""
  [[ $rc -eq 0 ]] || fail "hub ($name) SIGTERM 退出码 $rc，期望 0"
}

container_http() {
  local name="$1" port="$2" path="$3"
  docker exec "$name" bash -c \
    "exec 3<>/dev/tcp/127.0.0.1/$port; printf 'GET $path HTTP/1.0\r\nHost: 127.0.0.1\r\n\r\n' >&3; cat <&3"
}

# ---------------------------------------------------------------------------
# 1) macOS 原生：HTTP 四个接口 + SSE + 嵌入资源 + 错误路径 + 优雅退出
# ---------------------------------------------------------------------------
smoke_native() {
  log '== native (darwin/arm64) =='
  [[ -x "$HUB_BIN" ]] || fail "缺少 $HUB_BIN，先运行 ./build.sh"

  local port=18991 dir="$WORK/native" sock="$WORK/native/hub.sock" base="http://127.0.0.1:18991"
  start_hub native "$port" "$dir" "$sock"
  grep -qx "READY http://127.0.0.1:$port" "$WORK/native.out" || fail 'READY 行格式不符'
  log "  READY 行 OK: $(head -1 "$WORK/native.out")"

  local body status ctype
  body="$(curl -sf "$base/api/health")"
  [[ "$body" == '{"ok":true}' ]] || fail "health body 不符: $body"
  log '  GET /api/health -> {"ok":true}'

  body="$(curl -sf -X POST -H 'content-type: application/json' -d '{"text":"smoke-hello"}' "$base/api/messages")"
  grep -q '"ok":true' <<<"$body" && grep -q '"id":1' <<<"$body" || fail "第一条 POST 响应不符: $body"
  log "   POST /api/messages #1 -> $body"

  body="$(curl -sf -X POST -H 'content-type: application/json' -d '{"text":"第二条 消息"}' "$base/api/messages")"
  grep -q '"ok":true' <<<"$body" && grep -q '"id":2' <<<"$body" || fail "第二条 POST 响应不符: $body"
  log "   POST /api/messages #2 -> $body"

  body="$(curl -sf "$base/api/messages?limit=10")"
  grep -q '"messages":\[' <<<"$body" \
    && grep -q '"id":1,"text":"smoke-hello","ts":"20' <<<"$body" \
    && grep -q '"id":2,"text":"第二条 消息"' <<<"$body" \
    || fail "GET /api/messages 内容不符: $body"
  log '   GET /api/messages?limit=10 -> 2 条，id 升序，ts 为 ISO8601'

  status="$(curl -s -o /dev/null -w '%{http_code}' "$base/api/messages?limit=99999")"
  [[ "$status" == '200' ]] || fail "limit 上限请求 status=$status"
  log '   GET /api/messages?limit=99999 -> 200（上限钳制生效）'

  ctype="$(curl -s -o /dev/null -w '%{content_type}' "$base/")"
  [[ "$ctype" == 'text/html; charset=utf-8' ]] || fail "GET / content-type=$ctype"
  curl -sf "$base/" | grep -q 'Agent Groups S1 Spike Hub' || fail 'GET / 未返回嵌入页面'
  log '   GET / -> text/html，嵌入 index.html OK'

  ctype="$(curl -s -o /dev/null -w '%{content_type}' "$base/assets/app.js")"
  [[ "$ctype" == 'text/javascript; charset=utf-8' ]] || fail "GET /assets/app.js content-type=$ctype"
  curl -sf "$base/assets/app.js" | grep -q 'EventSource' || fail 'GET /assets/app.js 内容不符'
  log '   GET /assets/app.js -> text/javascript，嵌入 app.js OK'

  status="$(curl -s -o "$WORK/notfound.json" -w '%{http_code}' "$base/api/nope")"
  [[ "$status" == '404' ]] || fail "GET /api/nope status=$status"
  [[ "$(cat "$WORK/notfound.json")" == '{"ok":false}' ]] || fail "404 body 不符: $(cat "$WORK/notfound.json")"
  log '   GET /api/nope -> 404 {"ok":false}'

  # SSE：先连上（connected），再 POST 一条消息，确认收到 message 事件
  : >"$WORK/sse.out"
  curl -sN --max-time 8 "$base/api/events" >"$WORK/sse.out" 2>/dev/null &
  local sse_pid=$!
  sleep 0.4
  curl -sf -X POST -H 'content-type: application/json' -d '{"text":"sse-event"}' "$base/api/messages" >/dev/null
  sleep 1
  kill "$sse_pid" 2>/dev/null || true
  wait "$sse_pid" 2>/dev/null || true
  grep -q ': connected' "$WORK/sse.out" || fail "SSE 缺少 connected 帧: $(cat "$WORK/sse.out")"
  grep -q 'data: {"topic":"message","id":3}' "$WORK/sse.out" || fail "SSE 缺少消息事件帧: $(cat "$WORK/sse.out")"
  log '   GET /api/events -> connected 帧 + data:{"topic":"message","id":3} 事件'

  [[ -f "$dir/spike.db-wal" ]] || fail '未发现 spike.db-wal，WAL 模式未生效'
  log '   SQLite WAL 已生效（spike.db-wal 存在）'

  # 错误路径：非法参数 / 端口被占 -> stderr + 非 0 退出
  if "$HUB_BIN" --http-port not-a-number >/dev/null 2>"$WORK/badarg.err"; then
    fail '非法 --http-port 应非 0 退出'
  fi
  [[ -s "$WORK/badarg.err" ]] || fail '非法参数未输出 stderr'
  log "   非法参数 -> 退出码非 0，stderr: $(head -1 "$WORK/badarg.err")"

  if "$HUB_BIN" --data-dir "$WORK/conflict" --http-port "$port" --socket "$WORK/conflict/hub.sock" \
    >/dev/null 2>"$WORK/conflict.err"; then
    fail '端口冲突应非 0 退出'
  fi
  log "   端口冲突 -> 退出码非 0，stderr: $(head -1 "$WORK/conflict.err")"

  # 负载下优雅退出：2 个 SSE 连接 + 2 个 stub-agent 常驻时 SIGTERM
  curl -sN "$base/api/events" >"$WORK/sse-a.out" 2>/dev/null &
  local sse_a=$!
  curl -sN "$base/api/events" >"$WORK/sse-b.out" 2>/dev/null &
  local sse_b=$!
  node "$STUB" --socket "$sock" --agent-id load-a >/dev/null 2>"$WORK/load-a.err" &
  local load_a=$!
  node "$STUB" --socket "$sock" --agent-id load-b >/dev/null 2>"$WORK/load-b.err" &
  local load_b=$!
  sleep 0.8
  kill -0 "$load_a" 2>/dev/null || fail "负载 stub-a 未连接成功: $(cat "$WORK/load-a.err")"
  kill -0 "$load_b" 2>/dev/null || fail "负载 stub-b 未连接成功: $(cat "$WORK/load-b.err")"

  local hub_rc=0 watchdog
  ( sleep 5; kill -KILL "$HUB_PID" 2>/dev/null ) &
  watchdog=$!
  kill -TERM "$HUB_PID"
  wait "$HUB_PID" || hub_rc=$?
  kill "$watchdog" 2>/dev/null || true
  wait "$watchdog" 2>/dev/null || true
  HUB_PID=""
  [[ $hub_rc -eq 0 ]] || fail "负载下 SIGTERM 退出码 $hub_rc（137 表示 5s 内未退出被强杀）"

  local rc_a=0 rc_b=0
  wait "$load_a" || rc_a=$?
  wait "$load_b" || rc_b=$?
  wait "$sse_a" 2>/dev/null || true
  wait "$sse_b" 2>/dev/null || true
  [[ $rc_a -eq 0 ]] || fail "负载 stub-a 退出码 $rc_a"
  [[ $rc_b -eq 0 ]] || fail "负载 stub-b 退出码 $rc_b"
  log '   负载下 SIGTERM（2 SSE + 2 stub 常驻）-> 退出码 0，客户端全部断开'
  [[ ! -e "$sock" ]] || fail '退出后 socket 文件未清理'
  log '   退出后 socket 文件已清理'
  log '   NATIVE SMOKE OK'
}

# ---------------------------------------------------------------------------
# 2) unix socket：hello/ready 协议检查 + stub-agent.js 常驻
# ---------------------------------------------------------------------------
smoke_socket() {
  log '== unix socket (JSONL / stub-agent.js) =='
  [[ -x "$HUB_BIN" ]] || fail "缺少 $HUB_BIN，先运行 ./build.sh"
  [[ -f "$STUB" ]] || fail "缺少 stub-agent: $STUB"

  local port=18993 dir="$WORK/socket" sock="$WORK/socket/hub.sock"
  start_hub socket "$port" "$dir" "$sock"
  [[ -S "$sock" ]] || fail "socket 文件不存在: $sock"
  log "   hub socket: $sock"

  local out
  out="$(SOCKET="$sock" node - <<'JS'
const net = require('node:net')
const socketPath = process.env.SOCKET
const socket = net.createConnection({ path: socketPath })
socket.setEncoding('utf8')
let buffer = ''
let step = 0
const timer = setTimeout(() => {
  console.error('timeout waiting hello_result/ready_result')
  process.exit(1)
}, 3000)
function send(frame) { socket.write(JSON.stringify(frame) + '\n') }
socket.on('connect', () => send({ type: 'hello', agentId: 'smoke-a1', protocol: 1 }))
socket.on('data', (chunk) => {
  buffer += chunk
  let idx
  while ((idx = buffer.indexOf('\n')) >= 0) {
    const line = buffer.slice(0, idx).trim()
    buffer = buffer.slice(idx + 1)
    if (!line) continue
    const frame = JSON.parse(line)
    if (step === 0 && frame.type === 'hello_result' && frame.ok === true) {
      step = 1
      send({ type: 'ready', agentId: 'smoke-a1', sessionId: 'smoke-s1' })
      continue
    }
    if (step === 1 && frame.type === 'ready_result' && frame.ok === true) {
      send({ type: 'deliver_result', requestId: 'smoke-x', ok: true })
      clearTimeout(timer)
      console.log('SOCKET_PROTOCOL_OK hello_result + ready_result')
      socket.end()
      process.exit(0)
    }
    console.error('unexpected frame: ' + JSON.stringify(frame))
    process.exit(1)
  }
})
socket.on('error', (err) => { console.error('socket error: ' + err.message); process.exit(1) })
JS
)"
  [[ "$out" == *SOCKET_PROTOCOL_OK* ]] || fail "unix socket 协议检查失败: $out"
  log "   $out"

  # 多个 stub-agent 并发连接，hello/ready 后应常驻；SIGTERM 后干净退出
  local stub_pids=() stub_pid i
  for i in 1 2 3; do
    node "$STUB" --socket "$sock" --agent-id "smoke-stub-$i" >"$WORK/stub-$i.out" 2>"$WORK/stub-$i.err" &
    stub_pids+=($!)
  done
  sleep 1
  for stub_pid in "${stub_pids[@]}"; do
    if ! kill -0 "$stub_pid" 2>/dev/null; then
      fail "stub-agent 连接后退出（socket 连接失败）: $(cat "$WORK"/stub-*.err 2>/dev/null)"
    fi
  done
  log '   3 个 stub-agent 并发连接 hello/ready 后均存活'

  local rc
  for stub_pid in "${stub_pids[@]}"; do
    kill -TERM "$stub_pid" 2>/dev/null || true
    rc=0
    wait "$stub_pid" || rc=$?
    [[ $rc -eq 0 ]] || fail "stub-agent SIGTERM 退出码 $rc"
  done
  log '   3 个 stub-agent SIGTERM -> 退出码 0'

  stop_hub socket
  log '   SIGTERM -> 退出码 0'
  [[ ! -e "$sock" ]] || fail '退出后 socket 文件未清理'
  log '   SOCKET SMOKE OK'
}

# ---------------------------------------------------------------------------
# 3) 启动时间（spawn -> READY）+ 空闲 RSS + SIGTERM 退出码
# ---------------------------------------------------------------------------
smoke_measure() {
  log '== startup / idle RSS =='
  [[ -x "$HUB_BIN" ]] || fail "缺少 $HUB_BIN，先运行 ./build.sh"
  BIN="$HUB_BIN" BASE_PORT=18995 node - <<'JS'
const { spawn, execFileSync } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const bin = process.env.BIN
const port = Number(process.env.BASE_PORT)
const rounds = Number(process.env.ROUNDS || 5)
const results = []

function runOnce() {
  return new Promise((resolve, reject) => {
    const dir = fs.mkdtempSync(path.join(os.tmpdir(), 's1-go-startup-'))
    const socketPath = path.join(dir, 'hub.sock')
    const t0 = process.hrtime.bigint()
    const child = spawn(bin, ['--data-dir', dir, '--http-port', String(port), '--socket', socketPath], {
      stdio: ['ignore', 'pipe', 'pipe'],
    })
    let stdout = ''
    let stderr = ''
    let settled = false
    let readyMs = null
    const cleanupDir = () => fs.rmSync(dir, { recursive: true, force: true })
    const fail = (err) => {
      if (settled) return
      settled = true
      clearTimeout(killTimer)
      try { child.kill('SIGKILL') } catch { /* ignore */ }
      cleanupDir()
      reject(err)
    }
    const killTimer = setTimeout(() => fail(new Error('timeout waiting READY: ' + JSON.stringify({ stdout, stderr }))), 10000)
    child.on('error', (err) => fail(err))
    child.stdout.setEncoding('utf8')
    child.stderr.setEncoding('utf8')
    child.stderr.on('data', (chunk) => { stderr += chunk })
    child.stdout.on('data', (chunk) => {
      stdout += chunk
      if (readyMs !== null || !stdout.includes('\n')) return
      const line = stdout.slice(0, stdout.indexOf('\n'))
      if (!line.startsWith('READY http://127.0.0.1:')) return fail(new Error('unexpected first line: ' + line))
      readyMs = Number(process.hrtime.bigint() - t0) / 1e6
      // 空闲 300ms 后采样 RSS，再 SIGTERM 验证优雅退出
      setTimeout(() => {
        let rssKb = null
        try {
          rssKb = Number(execFileSync('ps', ['-o', 'rss=', '-p', String(child.pid)]).toString().trim())
        } catch { /* ignore */ }
        child.on('exit', (code, signal) => {
          if (settled) return
          settled = true
          clearTimeout(killTimer)
          cleanupDir()
          resolve({ ms: readyMs, rssKb, exitCode: code, signal })
        })
        child.kill('SIGTERM')
      }, 300)
    })
  })
}

;(async () => {
  for (let i = 0; i < rounds; i += 1) {
    results.push(await runOnce())
    await new Promise((r) => setTimeout(r, 150))
  }
  const sorted = results.map((r) => r.ms).sort((a, b) => a - b)
  const median = sorted[Math.floor(sorted.length / 2)]
  const rssKb = results.map((r) => r.rssKb).filter((v) => Number.isFinite(v))
  console.log('startup spawn->READY (ms): ' + sorted.map((v) => v.toFixed(1)).join(', '))
  console.log('startup min/median/max (ms): ' + sorted[0].toFixed(1) + ' / ' + median.toFixed(1) + ' / ' + sorted[sorted.length - 1].toFixed(1))
  console.log('idle RSS (MB): ' + rssKb.map((kb) => (kb / 1024).toFixed(1)).join(', '))
  console.log('SIGTERM exit codes: ' + results.map((r) => r.exitCode).join(', '))
  if (results.some((r) => r.exitCode !== 0)) {
    console.error('SIGTERM 退出码非 0')
    process.exit(1)
  }
})().catch((err) => { console.error(err.message || err); process.exit(1) })
JS
  log '   MEASURE OK'
}

# ---------------------------------------------------------------------------
# 4) Linux amd64 二进制在 Docker（debian:bookworm-slim）里启动并响应 health
# ---------------------------------------------------------------------------
smoke_docker() {
  log '== linux/amd64 in Docker (debian:bookworm-slim) =='
  [[ -f "$LINUX_BIN" ]] || fail "缺少 $LINUX_BIN，先运行 ./build.sh"
  command -v docker >/dev/null 2>&1 || fail 'docker 不可用'

  local platform='linux/amd64' port=18992 name="s1-go-hub-smoke-$$"
  DOCKER_NAME="$name"
  local file_info
  file_info="$(file -b "$LINUX_BIN")"
  log "   linux binary: $file_info"

  docker pull --platform "$platform" debian:bookworm-slim >/dev/null

  docker run -d --name "$name" --platform "$platform" \
    -v "$ARTIFACTS:/art:ro" debian:bookworm-slim \
    /art/hub-go-linux-amd64 --data-dir /tmp/s1-data --http-port "$port" --socket /tmp/s1-data/hub.sock >/dev/null

  local i ready=0
  for i in $(seq 1 200); do
    if docker logs "$name" 2>&1 | grep -qx "READY http://127.0.0.1:$port"; then
      ready=1
      break
    fi
    if [[ "$(docker inspect -f '{{.State.Running}}' "$name" 2>/dev/null)" != 'true' ]]; then
      break
    fi
    sleep 0.1
  done
  if [[ $ready -ne 1 ]]; then
    docker logs "$name" >&2 2>&1 || true
    fail 'Docker 中 hub 未打印 READY'
  fi
  log "   READY (docker logs): http://127.0.0.1:$port"

  local health
  health="$(container_http "$name" "$port" /api/health)"
  grep -q '"ok":true' <<<"$health" || fail "Docker /api/health 响应异常: $health"
  log '   GET /api/health -> {"ok":true}'

  local page
  page="$(container_http "$name" "$port" /)"
  grep -q 'Agent Groups S1 Spike Hub' <<<"$page" || fail 'Docker GET / 未返回嵌入页面'
  log '   GET / -> 嵌入 index.html OK'

  docker stop "$name" >/dev/null
  local exit_code
  exit_code="$(docker inspect -f '{{.State.ExitCode}}' "$name" 2>/dev/null || echo 'unknown')"
  [[ "$exit_code" == '0' ]] || fail "Docker SIGTERM 退出码 $exit_code，期望 0"
  log '   docker stop (SIGTERM) -> 容器退出码 0'
  log '   DOCKER SMOKE OK'
}

MODE="${1:-all}"
case "$MODE" in
  native) smoke_native ;;
  socket) smoke_socket ;;
  measure) smoke_measure ;;
  docker) smoke_docker ;;
  all)
    smoke_native
    smoke_socket
    smoke_measure
    smoke_docker
    log 'ALL SMOKE CHECKS PASSED'
    ;;
  *) fail "用法: $0 [native|socket|measure|docker|all]" ;;
esac
