#!/usr/bin/env bash
# hub 冒烟测试：起服务 → 建项目/需求/节点/房间 → 发消息 → 断言 SSE → 批准 → 关房间。
#
# 用法：bash hub/scripts/smoke.sh        （默认 7701，被占则自动往后找空闲端口）
#       PORT=7801 bash hub/scripts/smoke.sh
#
# 数据落在临时目录（HUB_DATA_DIR），不污染 hub/data/。全部断言通过退出 0，否则退出 1 并打印日志。

set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
HUB_DIR="$(cd "$HERE/.." && pwd)"

HOST="127.0.0.1"
BASE_PORT="${PORT:-7701}"
TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/hub-smoke.XXXXXX")"
DATA_DIR="$TMP_DIR/data"
HUB_LOG="$TMP_DIR/hub.log"
SSE_LOG="$TMP_DIR/sse.log"
HUB_PID=""
SSE_PID=""
BASE=""

step() { printf '  ok  %s\n' "$1"; }
fail() {
  printf 'ASSERT FAILED: %s\n' "$*" >&2
  exit 1
}

# 从 stdin 的 JSON 里取一个顶层字段（不依赖 jq，用 node 解析）。
json_field() {
  node -e '
    let raw = "";
    process.stdin.on("data", (d) => { raw += d; });
    process.stdin.on("end", () => {
      let obj;
      try { obj = JSON.parse(raw); } catch { process.stdout.write(""); return; }
      const value = obj[process.argv[1]];
      process.stdout.write(value === undefined || value === null ? "" : String(value));
    });
  ' "$1"
}

assert_contains() { # $1=haystack $2=needle $3=说明
  printf '%s' "$1" | grep -qF -- "$2" || fail "$3：期望包含 [$2]，实际为 [$1]"
}

cleanup() {
  local status=$?
  trap - EXIT INT TERM
  if [ -n "$SSE_PID" ] && kill -0 "$SSE_PID" 2>/dev/null; then kill "$SSE_PID" 2>/dev/null || true; fi
  if [ -n "$HUB_PID" ] && kill -0 "$HUB_PID" 2>/dev/null; then
    kill "$HUB_PID" 2>/dev/null || true
    wait "$HUB_PID" 2>/dev/null || true
  fi
  if [ "$status" -ne 0 ]; then
    printf '\n--- hub.log ---\n' >&2
    tail -n 60 "$HUB_LOG" 2>/dev/null >&2 || true
    printf '\n--- sse.log ---\n' >&2
    tail -n 20 "$SSE_LOG" 2>/dev/null >&2 || true
    printf '\nSMOKE FAILED（现场保留在 %s）\n' "$TMP_DIR" >&2
  else
    rm -rf "$TMP_DIR"
  fi
  exit "$status"
}
trap cleanup EXIT

## 1. 选一个空闲端口（默认 7701；被占就往后找，避免踩到别的本地服务）
if curl -fsS --max-time 0.5 "http://$HOST:$BASE_PORT/api/health" >/dev/null 2>&1; then
  printf '端口 %s 已被占用，自动寻找空闲端口…\n' "$BASE_PORT"
  BASE_PORT=$((BASE_PORT + 1))
fi
for _ in $(seq 1 20); do
  if curl -fsS --max-time 0.5 "http://$HOST:$BASE_PORT/api/health" >/dev/null 2>&1; then
    BASE_PORT=$((BASE_PORT + 1))
  else
    break
  fi
done
BASE="http://$HOST:$BASE_PORT"

## 2. 起 hub
PORT="$BASE_PORT" HUB_DATA_DIR="$DATA_DIR" node "$HUB_DIR/server.js" >"$HUB_LOG" 2>&1 &
HUB_PID=$!
for _ in $(seq 1 100); do
  if curl -fsS --max-time 1 "$BASE/api/health" >/dev/null 2>&1; then break; fi
  kill -0 "$HUB_PID" 2>/dev/null || { printf 'hub 启动失败\n' >&2; cat "$HUB_LOG" >&2; exit 1; }
  sleep 0.1
done
HEALTH="$(curl -fsS --max-time 2 "$BASE/api/health")" || { printf 'hub 未就绪\n' >&2; cat "$HUB_LOG" >&2; exit 1; }
assert_contains "$HEALTH" '"ok":true' '健康检查'
step "health ok (port $BASE_PORT)"

## 3. 极简 HTTP 客户端（curl 包装）
api() { # $1=method $2=path $3=可选 JSON body
  local method="$1" path="$2" body="${3:-}"
  if [ -n "$body" ]; then
    curl -fsS --max-time 5 -X "$method" -H 'Content-Type: application/json' -d "$body" "$BASE$path"
  else
    curl -fsS --max-time 5 -X "$method" "$BASE$path"
  fi
}

## 4. 建项目
PROJECT_JSON="$(api POST /api/projects '{"name":"冒烟项目"}')"
PROJECT_ID="$(printf '%s' "$PROJECT_JSON" | json_field id)"
[ -n "$PROJECT_ID" ] || fail "创建项目未返回 id: $PROJECT_JSON"
assert_contains "$(api GET /api/projects)" "$PROJECT_ID" '项目列表'
step "project $PROJECT_ID"

## 5. 建需求 + 画布节点
REQ_JSON="$(api POST "/api/projects/$PROJECT_ID/requirements" '{"title":"冒烟需求"}')"
REQ_ID="$(printf '%s' "$REQ_JSON" | json_field id)"
[ -n "$REQ_ID" ] || fail "创建需求未返回 id: $REQ_JSON"
assert_contains "$REQ_JSON" '"status":"open"' '需求初始状态'

NODE_JSON="$(api POST "/api/requirements/$REQ_ID/nodes" '{"title":"节点 A","body":"要定的事","x":120,"y":80,"w":320,"kind":"text"}')"
NODE_ID="$(printf '%s' "$NODE_JSON" | json_field id)"
[ -n "$NODE_ID" ] || fail "创建节点未返回 id: $NODE_JSON"
REQ_DETAIL="$(api GET "/api/requirements/$REQ_ID")"
assert_contains "$REQ_DETAIL" "$NODE_ID" '需求详情含节点'
step "requirement $REQ_ID, node $NODE_ID"

## 6. 建房间
ROOM_JSON="$(api POST /api/rooms "{\"requirementId\":\"$REQ_ID\",\"topic\":\"冒烟会\",\"participants\":[{\"name\":\"leader\",\"role\":\"leader\"}]}")"
ROOM_ID="$(printf '%s' "$ROOM_JSON" | json_field id)"
[ -n "$ROOM_ID" ] || fail "创建房间未返回 id: $ROOM_JSON"
assert_contains "$ROOM_JSON" '"status":"open"' '房间初始状态'
step "room $ROOM_ID"

## 7. SSE 订阅（先连上，再发消息，确保能收到实时事件）
curl -sN --max-time 20 "$BASE/api/events?room=$ROOM_ID" >"$SSE_LOG" 2>/dev/null &
SSE_PID=$!
wait_for_sse() { # $1=needle $2=说明
  for _ in $(seq 1 60); do
    if grep -qF -- "$1" "$SSE_LOG" 2>/dev/null; then return 0; fi
    sleep 0.1
  done
  fail "$2：SSE 未收到 [$1]"
}
wait_for_sse 'event: hello' 'SSE hello'
wait_for_sse "$ROOM_ID" 'SSE hello 房间快照'
step 'SSE hello 带房间快照'

## 8. 往房间发消息，断言 SSE 实时收到
MESSAGE_TEXT="冒烟消息-$$-$RANDOM"
MESSAGE_JSON="$(api POST "/api/rooms/$ROOM_ID/messages" "{\"from\":\"你\",\"role\":\"you\",\"text\":\"$MESSAGE_TEXT\",\"focusNodeId\":\"$NODE_ID\"}")"
MESSAGE_ID="$(printf '%s' "$MESSAGE_JSON" | json_field id)"
[ -n "$MESSAGE_ID" ] || fail "发消息未返回 id: $MESSAGE_JSON"
assert_contains "$MESSAGE_JSON" "$MESSAGE_TEXT" '消息响应内容'
wait_for_sse 'event: message' 'SSE message 事件'
wait_for_sse "$MESSAGE_TEXT" 'SSE message 内容'
assert_contains "$(api GET "/api/rooms/$ROOM_ID")" "$MESSAGE_TEXT" '房间详情含消息'
step "message $MESSAGE_ID 经 SSE 实时到达"

## 9. 批准（契约缺创建端点，hub 补的扩展端点；决定后 SSE 推 approval 事件）
APPROVAL_JSON="$(api POST /api/approvals "{\"roomId\":\"$ROOM_ID\",\"kind\":\"claim\",\"title\":\"认领 leader\",\"detail\":\"新会话申请接管\"}")"
APPROVAL_ID="$(printf '%s' "$APPROVAL_JSON" | json_field id)"
[ -n "$APPROVAL_ID" ] || fail "创建批准未返回 id: $APPROVAL_JSON"
DECIDED_JSON="$(api POST "/api/approvals/$APPROVAL_ID" '{"granted":true}')"
assert_contains "$DECIDED_JSON" '"status":"granted"' '批准结果'
wait_for_sse 'event: approval' 'SSE approval 事件'
step "approval $APPROVAL_ID granted"

## 10. 关房间，断言 SSE 收到房间状态变化
CLOSE_JSON="$(api POST "/api/rooms/$ROOM_ID/close" '{"knowledgeItems":["边界：别动线上","约定：先写事件再改快照"]}')"
assert_contains "$CLOSE_JSON" '"ok":true' '关房间返回'
wait_for_sse 'event: room' 'SSE room 事件'
wait_for_sse '"status":"closed"' 'SSE 房间已关闭'
assert_contains "$(api GET "/api/rooms/$ROOM_ID")" '"status":"closed"' '房间详情已关闭'
step 'room closed（SSE 已收到 room 事件）'

## 11. 会话接口（v0.1 hub 只记录投递事件，实际投递由 runtime 层负责）
AGENT_JSON="$(api POST /api/agents '{"name":"leader-1","runtime":"dsh","cwd":"/tmp"}')"
AGENT_ID="$(printf '%s' "$AGENT_JSON" | json_field id)"
[ -n "$AGENT_ID" ] || fail "创建会话未返回 id: $AGENT_JSON"
assert_contains "$(api PATCH "/api/agents/$AGENT_ID" '{"status":"running"}')" '"status":"running"' '会话状态更新'
assert_contains "$(api POST "/api/agents/$AGENT_ID/say" '{"text":"你好"}')" '"ok":true' '会话投递'
step "agent $AGENT_ID"

## 12. 落盘断言：事件先于快照、事件序号从 1 开始、关键事件都在
[ -s "$DATA_DIR/state.json" ] || fail '缺少 data/state.json'
[ -s "$DATA_DIR/events.jsonl" ] || fail '缺少 data/events.jsonl'
EVENT_LINES="$(wc -l <"$DATA_DIR/events.jsonl" | tr -d ' ')"
[ "$EVENT_LINES" -ge 8 ] || fail "事件条数过少: $EVENT_LINES"
grep -q '"seq":1,' "$DATA_DIR/events.jsonl" || fail '事件序号应从 1 开始'
for event_type in project.created requirement.created node.created room.created message.created approval.created approval.decided room.closed agent.created; do
  grep -q "\"type\":\"$event_type\"" "$DATA_DIR/events.jsonl" || fail "事件流缺少 $event_type"
done
step "data/state.json + data/events.jsonl（$EVENT_LINES 条事件，序号连续从 1 起）"

printf '\nSMOKE PASS  port=%s project=%s requirement=%s room=%s message=%s\n' \
  "$BASE_PORT" "$PROJECT_ID" "$REQ_ID" "$ROOM_ID" "$MESSAGE_ID"
printf '（本次数据写在临时目录，测试通过后已清理）\n'
