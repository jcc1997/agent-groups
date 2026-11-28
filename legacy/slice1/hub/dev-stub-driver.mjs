/**
 * hub/dev-stub-driver.mjs — 假 agent（dev 用，不是产品路径）。
 *
 * 遵守与 driver/ 完全相同的 hub↔driver JSONL 协议（见 hub/INTEGRATION.md）：
 *   hello → hello_result；ready → ready_result；tool_call → tool_result；
 *   event 单向上报；收 deliver → 回 deliver_result。
 *
 * 行为：收到信封后模拟一个真实回合——上报 turn.started，调 room_read 追平，
 * 只有信封里出现「· @你」标记时才回一条（room_say / thread_say），然后 turn.finished。
 * 这样 smoke --stub 能在 driver 未落地前先验证 hub 的房间域/connector/闸门/投递链路。
 *
 * 环境变量：AG_HUB_SOCKET / AG_AGENT_ID / AG_AGENT_TOKEN / AG_AGENT_NAME /
 *          AG_STUB_DELAY_MS（默认 120） / AG_STUB_LOG（JSONL 日志路径）
 */

import net from 'node:net'
import fs from 'node:fs'
import path from 'node:path'

const socketPath = process.env.AG_HUB_SOCKET
const agentId = process.env.AG_AGENT_ID
const token = process.env.AG_AGENT_TOKEN
const agentName = process.env.AG_AGENT_NAME || agentId || 'stub-agent'
const delayMs = Number(process.env.AG_STUB_DELAY_MS || 120)
const logPath = process.env.AG_STUB_LOG || null

if (!socketPath || !agentId || !token) {
  process.stderr.write('[stub] 缺环境变量 AG_HUB_SOCKET / AG_AGENT_ID / AG_AGENT_TOKEN\n')
  process.exit(2)
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

function log(kind, data = {}) {
  const record = { ts: Date.now(), iso: new Date().toISOString(), agent: agentName, kind, ...data }
  if (logPath) {
    try {
      fs.appendFileSync(logPath, `${JSON.stringify(record)}\n`)
    } catch {
      /* ignore */
    }
  }
  if (process.env.AG_STUB_VERBOSE === '1') process.stderr.write(`${JSON.stringify(record)}\n`)
}

let socket = null
let connected = false
let authenticated = false
let ready = false
let closedBySignal = false
let reconnectTimer = null
let helloTimeout = null
let buffer = ''
let inputCounter = 0
let requestCounter = 0
let turnCounter = 0
let processing = false
const pending = new Map() // requestId -> {resolve, reject, timer}
const deliverQueue = []

function send(payload) {
  if (!socket || socket.destroyed || !socket.writable) return false
  try {
    socket.write(`${JSON.stringify(payload)}\n`)
    return true
  } catch (error) {
    log('send.error', { error: String(error?.message ?? error) })
    return false
  }
}

function sendEvent(event, extra = {}) {
  if (!authenticated) return
  send({ type: 'event', event, agentId, sessionId: `stub-${agentId}`, ts: Date.now(), ...extra })
}

/** 发 tool_call 并等 tool_result（与 driver 插件一致：错误作为工具错误抛出）。 */
function toolCall(tool, args = {}, timeoutMs = 20_000) {
  const requestId = `tc-${++requestCounter}`
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {
      pending.delete(requestId)
      reject(Object.assign(new Error(`tool_call ${tool} 超时`), { code: 'TIMEOUT' }))
    }, timeoutMs)
    if (typeof timer.unref === 'function') timer.unref()
    pending.set(requestId, { resolve, reject, timer })
    const ok = send({ type: 'tool_call', requestId, agentId, tool, args })
    if (!ok) {
      pending.delete(requestId)
      clearTimeout(timer)
      reject(Object.assign(new Error('socket 写失败'), { code: 'WRITE_FAILED' }))
    }
  })
}

function onToolResult(frame) {
  const requestId = frame.requestId ?? frame.id
  const waiter = pending.get(requestId)
  if (!waiter) return
  pending.delete(requestId)
  clearTimeout(waiter.timer)
  if (frame.ok) {
    waiter.resolve(frame.result ?? {})
  } else {
    const error = frame.error ?? {}
    const wrapped = new Error(error.message ?? '工具调用失败')
    wrapped.code = error.code ?? 'TOOL_ERROR'
    wrapped.hint = error.hint ?? null
    waiter.reject(wrapped)
  }
}

/** 从固定骨架信封里解析：是不是线程、rootMessageId、有没有 @ 我。 */
function parseEnvelope(text) {
  const mentioned = /· @你/.test(text)
  const threadMatch = text.match(/rootMessageId="([^"]+)"/)
  const isThread = /回复用 thread_say/.test(text)
  return {
    mentioned,
    isThread,
    rootMessageId: threadMatch ? threadMatch[1] : null,
    noMentionHint: /本批没有 @ 你/.test(text),
  }
}

function enqueueDeliver(frame) {
  // 先回执（driver 同样是先回 {ok, applied}，再让 agent 跑回合）。
  send({ type: 'deliver_result', inputId: frame.inputId, ok: true, applied: frame.mode ?? 'followup' })
  deliverQueue.push({ text: frame.text, mode: frame.mode ?? 'followup', inputId: frame.inputId })
  void pumpQueue()
}

async function pumpQueue() {
  if (processing || !ready) return
  processing = true
  try {
    while (deliverQueue.length > 0) {
      const item = deliverQueue.shift()
      await processEnvelope(item)
    }
  } finally {
    processing = false
  }
}

async function processEnvelope({ text }) {
  const parsed = parseEnvelope(text)
  const isCatchUpWake = /【系统提示·追平】/.test(text)
  const turn = ++turnCounter
  log('turn.started', { turn, catchUpWake: isCatchUpWake, mentioned: parsed.mentioned, isThread: parsed.isThread, rootMessageId: parsed.rootMessageId })
  sendEvent('turn.started', { turn })
  try {
    await sleep(delayMs)
    if (isCatchUpWake) {
      // hub 订阅语义的追平唤醒：读到 hasMore=false，再 room_say 回一句「已读完」。
      let loops = 0
      let hasMore = false
      try {
        do {
          const read = await toolCall('room_read', {})
          hasMore = Boolean(read?.hasMore)
          loops += 1
        } while (hasMore && loops < 10)
        await toolCall('room_say', { text: `${agentName} 已读完（catch-up ack）` })
        log('catchup.ack', { loops })
      } catch (error) {
        log('catchup.failed', { code: error.code ?? null, message: error.message })
      }
      return
    }
    // 模拟真实 agent：先读平（读失败也不影响「只在 @ 我时回复」的判定）。
    try {
      await toolCall('room_read', {})
    } catch (error) {
      log('room_read.failed', { code: error.code ?? null, message: error.message })
    }
    if (parsed.mentioned) {
      const replyText = `${agentName} 收到：我是 ${agentName}，这边没问题。`
      try {
        let result
        if (parsed.isThread && parsed.rootMessageId) {
          result = await toolCall('thread_say', { rootMessageId: parsed.rootMessageId, text: replyText })
          log('thread_say.ok', { rootMessageId: parsed.rootMessageId, message: result?.message ?? null })
        } else {
          result = await toolCall('room_say', { text: replyText })
          log('room_say.ok', { message: result?.message ?? null })
        }
      } catch (error) {
        log('say.failed', { code: error.code ?? null, message: error.message, hint: error.hint ?? null })
      }
    } else {
      log('no_reply', { reason: parsed.noMentionHint ? 'not-mentioned' : 'unspecified' })
    }
  } finally {
    sendEvent('turn.finished', { turn, reason: 'completed' })
    log('turn.finished', { turn })
  }
}

function onFrame(frame) {
  switch (frame.type ?? frame.method) {
    case 'hello_result':
      if (helloTimeout) clearTimeout(helloTimeout)
      helloTimeout = null
      if (frame.ok) {
        authenticated = true
        log('hello.ok', {})
        send({ type: 'ready', agentId, sessionId: `stub-${agentId}`, resumed: false, cwd: process.cwd() })
      } else {
        log('hello.rejected', { error: frame.error ?? null })
        try {
          socket.destroy()
        } catch {
          /* ignore */
        }
        scheduleReconnect(1_500)
      }
      return
    case 'ready_result':
      if (frame.ok) {
        ready = true
        log('ready', { sessionId: `stub-${agentId}` })
        process.stdout.write(`[stub ${agentName}] ready (agentId=${agentId})\n`)
        void pumpQueue()
      } else {
        log('ready.rejected', { error: frame.error ?? null })
        setTimeout(() => {
          if (authenticated && !ready && !closedBySignal) {
            send({ type: 'ready', agentId, sessionId: `stub-${agentId}`, resumed: false, cwd: process.cwd() })
          }
        }, 1_500)
      }
      return
    case 'tool_result':
      onToolResult(frame)
      return
    case 'deliver':
      enqueueDeliver(frame)
      return
    case 'ping':
      send({ type: 'pong', ts: Date.now() })
      return
    case 'error':
      log('hub.error', { error: frame.error ?? null })
      return
    default:
      log('frame.unknown', { type: frame.type ?? null })
  }
}

function onData(chunk) {
  buffer += chunk
  let index
  while ((index = buffer.indexOf('\n')) >= 0) {
    const line = buffer.slice(0, index).trim()
    buffer = buffer.slice(index + 1)
    if (!line) continue
    let frame
    try {
      frame = JSON.parse(line)
    } catch {
      continue
    }
    onFrame(frame)
  }
}

function scheduleReconnect(delay = 500) {
  if (closedBySignal || reconnectTimer) return
  // 注意：不要 unref 重连定时器——hub 被杀后 socket 没了，若事件循环里只剩 unref 的定时器，
  // 进程会静默退出，永远不再重连（smoke 的 kill hub → 重启步骤会卡住）。
  reconnectTimer = setTimeout(() => {
    reconnectTimer = null
    connect()
  }, delay)
}

function connect() {
  if (closedBySignal) return
  socket = net.connect(socketPath)
  socket.setEncoding('utf8')
  socket.once('connect', () => {
    connected = true
    ready = false
    authenticated = false
    buffer = ''
    log('connected', { socketPath })
    send({ type: 'hello', protocol: 1, agentId, token, pid: process.pid, agentDir: process.env.AG_AGENT_DIR ?? null })
    helloTimeout = setTimeout(() => {
      if (!authenticated && !closedBySignal) {
        log('hello.timeout', {})
        try {
          socket.destroy()
        } catch {
          /* ignore */
        }
      }
    }, 10_000)
  })
  socket.on('data', onData)
  socket.on('error', (error) => {
    // hub 没起来/被关时会走到这里；静默退避重连。
    log('socket.error', { error: String(error?.message ?? error) })
  })
  socket.on('close', () => {
    if (helloTimeout) clearTimeout(helloTimeout)
    helloTimeout = null
    connected = false
    ready = false
    authenticated = false
    for (const [requestId, waiter] of pending) {
      pending.delete(requestId)
      clearTimeout(waiter.timer)
      waiter.reject(Object.assign(new Error('hub 断线'), { code: 'DISCONNECTED' }))
    }
    log('disconnected', {})
    scheduleReconnect(500)
  })
}

process.on('SIGTERM', () => shutdown('SIGTERM'))
process.on('SIGINT', () => shutdown('SIGINT'))
function shutdown(signal) {
  closedBySignal = true
  log('shutdown', { signal })
  try {
    socket?.destroy()
  } catch {
    /* ignore */
  }
  process.exit(0)
}

log('starting', { socketPath, agentId, agentName, delayMs, logPath })
connect()

// 极小的心跳，方便 smoke 发现 stub 卡住（不影响协议）。
setInterval(() => {
  if (connected && authenticated) send({ type: 'ping' })
}, 30_000)
