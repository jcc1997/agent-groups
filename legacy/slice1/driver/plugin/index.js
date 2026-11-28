/**
 * ag-driver-host — Agent Groups driver plugin (slice-1).
 *
 * A Host-only DSH bundle. It does exactly one job: make ONE DSH agent (the
 * agent owned by this Host process) reachable from the platform hub, and give
 * that agent the room tools. Every agent runs in its own `dsh --profile ag`
 * Host under its own `DSH_HOME`, so this plugin deliberately manages a single
 * agent and registers its tools globally in that Host.
 *
 * What it does (see docs/slice-1.md and driver/README.md):
 *   1. acquire the agent — `ctx.agents.resume({ resumeSessionId })` when the
 *      launcher passed a persisted session id, otherwise `ctx.agents.create()`;
 *   2. connect OUT to the hub's unix socket (JSONL protocol v1, see README),
 *      authenticate with `hello`, announce the session with `ready`, and keep
 *      reconnecting with capped backoff when the socket drops;
 *   3. register the room tools (`room_read`, `room_say`, `thread_say`,
 *      `room_enter`, `room_leave`) and forward each call to the hub as a
 *      `tool_call`; the hub answers with `tool_result`, which either becomes
 *      the tool's canonical result or a readable tool error;
 *   4. apply hub `deliver` frames with `agent.steer()` / `agent.followup()`
 *      and answer `{ ok, applied }`;
 *   5. report `turn.started` / `turn.finished` / `status` changes as `event`
 *      frames (buffered while disconnected, flushed after reconnect);
 *   6. register every resource through `ctx.effect` / `ctx.on` so plugin
 *      unload tears everything down (socket, timers, listeners, tools, agent,
 *      `<agentDir>/ready.json`).
 *
 * Configuration: every field falls back to an `AG_*` environment variable set
 * by driver/launch.mjs, so the installed bundle is reusable for every agent:
 *   AG_HUB_SOCKET    required  hub unix socket path
 *   AG_AGENT_ID      required  platform agent id (opaque)
 *   AG_AGENT_TOKEN   required  per-agent token for `hello`
 *   AG_AGENT_DIR     required  agent directory (cwd/log/ready marker parent)
 *   AG_SESSION_ID    optional  persisted DSH session id → resume instead of create
 *   AG_AGENT_NAME    optional  display name, diagnostics only
 *   AG_CWD           optional  session cwd (default: <agentDir>/work)
 *   AG_PROVIDER      optional  model provider route
 *   AG_MODEL         optional  model id
 *   AG_PLUGIN_LOG    optional  JSONL diagnostics log (default <agentDir>/plugin.jsonl)
 *   AG_READY_FILE    optional  ready marker (default <agentDir>/ready.json)
 *   AG_RECONNECT_MIN_MS / AG_RECONNECT_MAX_MS / AG_TOOL_TIMEOUT_MS /
 *   AG_AGENT_RETRY_MS / AG_RESUME_FALLBACK=0 / AG_PLUGIN_QUIET=1  optional tuning
 *
 * This file is plain ESM with Node built-ins only: it imports nothing from DSH
 * and nothing from the hub, which is what lets driver/test/ exercise it against
 * a fake host + fake hub without booting DSH.
 */
import fs from 'node:fs'
import path from 'node:path'
import net from 'node:net'
import crypto from 'node:crypto'

export const PLUGIN_NAME = 'ag-driver-host'
export const PROTOCOL = 1
export const TOOL_NAMES = ['room_read', 'room_say', 'thread_say', 'room_enter', 'room_leave']

/** Cordis services this plugin uses through the public Host API. */
export const inject = ['agents', 'tools']

/** Canonical output of every room tool: the hub always answers a JSON object. */
const RESULT_SCHEMA = { type: 'object', additionalProperties: true }

/**
 * Model-facing tool surface. Parameter schemas use only the DSH-supported JSON
 * Schema subset (type/description/required/properties/additionalProperties/
 * items/enum/const + annotations), so they may be passed to
 * `ctx.tools.register()` without importing `defineTool`.
 */
const TOOL_SPECS = [
  {
    name: 'room_read',
    description:
      '读取你当前订阅的房间里你还没读到的消息（房间层与线程）。发言前先用它追平水位，闸门拒绝时也先读再发。',
    parameters: {
      type: 'object',
      properties: {
        afterSeq: {
          type: 'integer',
          description: '只返回 seq 大于该值的消息；省略表示从你当前已读水位继续。',
        },
        limit: {
          type: 'integer',
          description: '最多返回多少条，默认 10，上限由平台定（通常 10）。',
        },
        rootMessageId: {
          type: 'string',
          description: '可选：只读这条根消息所属线程里的消息（线程场景用；房间层读时省略）。',
        },
        threadId: {
          type: 'string',
          description: '可选：只读指定线程的消息；与 rootMessageId 二选一即可。',
        },
      },
      additionalProperties: false,
    },
  },
  {
    name: 'room_say',
    description: '在房间层发言（会议房间/工作房间的公共时间线），可 @ 指定成员。房间层发言要求你已追平房间最新水位。',
    parameters: {
      type: 'object',
      properties: {
        text: { type: 'string', description: '要发送的正文（Markdown）。' },
        mentions: {
          type: 'array',
          items: { type: 'string' },
          description: '要 @ 的成员 id 或显示名列表；省略表示不 @ 任何人。',
        },
      },
      required: ['text'],
      additionalProperties: false,
    },
  },
  {
    name: 'thread_say',
    description: '在指定根消息所属的线程里回复。线程发言要求你已追平该线程水位；只有 followers 会收到通知。',
    parameters: {
      type: 'object',
      properties: {
        rootMessageId: { type: 'string', description: '线程根消息的 id（房间层的第一条消息）。' },
        text: { type: 'string', description: '要发送的正文（Markdown）。' },
        mentions: {
          type: 'array',
          items: { type: 'string' },
          description: '要 @ 的成员 id 或显示名列表；会被加入该线程 followers。',
        },
      },
      required: ['rootMessageId', 'text'],
      additionalProperties: false,
    },
  },
  {
    name: 'room_enter',
    description: '进入（订阅）一个房间。同一 agent 同时只有一个活跃订阅，进入新房间会自动离开旧房间。',
    parameters: {
      type: 'object',
      properties: {
        roomId: { type: 'string', description: '要进入的房间 id。' },
      },
      required: ['roomId'],
      additionalProperties: false,
    },
  },
  {
    name: 'room_leave',
    description: '离开当前订阅的房间，不再收到该房间的投递（之后仍可 room_enter 回来）。',
    parameters: { type: 'object', properties: {}, additionalProperties: false },
  },
]

// ---------------------------------------------------------------------------
// small helpers
// ---------------------------------------------------------------------------

/** Coerce an env/config value into a positive integer with a fallback. */
function positiveInt(value, fallback) {
  const number = Number(value)
  return Number.isFinite(number) && number > 0 ? Math.floor(number) : fallback
}

/** Short, JSON-safe description of an unknown thrown value. */
export function describeError(error, fallbackCode = 'ERROR') {
  const shape = { code: fallbackCode, message: '未知错误' }
  if (error === null || error === undefined) return shape
  if (typeof error === 'object') {
    const name = typeof error.name === 'string' ? error.name : ''
    if (typeof error.code === 'string' && error.code) shape.code = error.code
    else if (name && name !== 'Error') shape.code = name
    if (typeof error.message === 'string' && error.message) shape.message = error.message
    if (name) shape.name = name
    if (typeof error.hint === 'string' && error.hint) shape.hint = error.hint
  } else {
    shape.message = String(error)
  }
  return shape
}

/** Session ids are opaque strings; keep the generated prefix readable and safe. */
function makeSessionId(agentId) {
  const safe = String(agentId || 'agent')
    .replace(/[^A-Za-z0-9_-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 40) || 'agent'
  return `ag-${safe}-${Date.now().toString(36)}-${crypto.randomUUID().slice(0, 6)}`
}

/** Normalize one hub `tool_result.result` to the object output promised by the schema. */
function normalizeToolResult(tool, value) {
  if (value !== null && typeof value === 'object' && !Array.isArray(value)) return value
  return { ok: true, result: value, note: `${tool}: hub returned a non-object result; wrapped as .result` }
}

/** Render a canonical result as model-facing text (bounded, explicit truncation). */
function renderResultText(value) {
  let text
  try {
    text = JSON.stringify(value, null, 2)
  } catch {
    text = String(value)
  }
  if (text === undefined) text = String(value)
  const limit = 20000
  if (text.length > limit) {
    return `${text.slice(0, limit)}\n…<truncated ${text.length - limit} chars; narrow the read with afterSeq/limit>`
  }
  return text
}

/** Compose the readable tool error a model sees when the hub refuses the call. */
function formatHubToolError(tool, error) {
  const shape = error && typeof error === 'object' ? error : {}
  const code = typeof shape.code === 'string' && shape.code ? shape.code : 'HUB_TOOL_ERROR'
  const message = typeof shape.message === 'string' && shape.message
    ? shape.message
    : `平台拒绝了 ${tool}，但没有给出原因。`
  const hint = typeof shape.hint === 'string' && shape.hint ? `（提示：${shape.hint}）` : ''
  const retryable = shape.retryable === true ? '（可重试）' : ''
  const retryableFalse = shape.retryable === false ? '（不可重试）' : ''
  return `[${code}] ${message}${hint}${retryable || retryableFalse}`
}

/** Cancel a tool call without looking like an ordinary failure. */
function makeAbortError() {
  const error = new Error('tool call aborted')
  error.name = 'AbortError'
  return error
}

/**
 * Session-persistence failures that mean "this session id cannot be resumed".
 * Any OTHER resume error (notably `no agent factory registered`, which happens
 * when this plugin's apply() runs before dsh-agent-loop finishes composing) is
 * treated as transient and the whole acquisition is retried — creating a fresh
 * session there would silently drop the agent's history.
 */
const RESUME_FATAL_CODES = new Set([
  'SessionPersistenceNotFoundError',
  'SessionPersistenceCorruptionError',
  'SessionFormatUnsupportedError',
  'SessionAlreadyOwnedError',
])

/**
 * Read the whole configuration from `config` (tests) then `AG_*` env (Host).
 * @param {object} config - the bundle row config, possibly empty.
 * @returns {object} normalized settings.
 */
export function readSettings(config = {}) {
  const env = process.env
  const agentDir = config.agentDir || env.AG_AGENT_DIR
    || path.join(env.DSH_HOME || process.cwd(), 'agents', 'agent')
  return {
    agentDir,
    hubSocket: config.hubSocket || env.AG_HUB_SOCKET || '',
    agentId: config.agentId || env.AG_AGENT_ID || '',
    agentName: config.agentName || env.AG_AGENT_NAME || '',
    token: config.token || env.AG_AGENT_TOKEN || '',
    sessionId: config.sessionId || env.AG_SESSION_ID || '',
    cwd: config.cwd || env.AG_CWD || path.join(agentDir, 'work'),
    provider: config.provider || env.AG_PROVIDER || '',
    model: config.model || env.AG_MODEL || '',
    logFile: config.logFile || env.AG_PLUGIN_LOG || path.join(agentDir, 'plugin.jsonl'),
    readyFile: config.readyFile || env.AG_READY_FILE || path.join(agentDir, 'ready.json'),
    quiet: Boolean(config.quiet) || env.AG_PLUGIN_QUIET === '1',
    reconnectMinMs: positiveInt(config.reconnectMinMs ?? env.AG_RECONNECT_MIN_MS, 200),
    reconnectMaxMs: positiveInt(config.reconnectMaxMs ?? env.AG_RECONNECT_MAX_MS, 5000),
    toolTimeoutMs: positiveInt(config.toolTimeoutMs ?? env.AG_TOOL_TIMEOUT_MS, 120000),
    agentRetryMs: positiveInt(config.agentRetryMs ?? env.AG_AGENT_RETRY_MS, 3000),
    agentRetryInitialMs: positiveInt(config.agentRetryInitialMs ?? env.AG_AGENT_RETRY_INITIAL_MS, 100),
    maxQueuedEvents: positiveInt(config.maxQueuedEvents, 500),
    resumeFallback: config.resumeFallback === undefined
      ? env.AG_RESUME_FALLBACK !== '0'
      : config.resumeFallback !== false,
    resumeRetryAttempts: positiveInt(config.resumeRetryAttempts ?? env.AG_RESUME_RETRY_ATTEMPTS, 3),
    dshHome: env.DSH_HOME || null,
  }
}

// ---------------------------------------------------------------------------
// plugin entry
// ---------------------------------------------------------------------------

/**
 * Cordis Host plugin entry.
 * @param {object} ctx - Host context (needs `agents`, `tools`, `on`, `effect`).
 * @param {object} [config] - bundle row config; defaults come from AG_* env.
 */
export function apply(ctx, config = {}) {
  const settings = readSettings(config)

  // The web-mode auth token lands in host.log (launcher-owned), and this dir
  // holds the whole agent state: keep it 0700 and the files we create 0600.
  fs.mkdirSync(settings.agentDir, { recursive: true, mode: 0o700 })
  try {
    fs.chmodSync(settings.agentDir, 0o700)
  } catch {
    /* best effort: some filesystems reject chmod */
  }
  try {
    fs.mkdirSync(path.dirname(settings.logFile), { recursive: true, mode: 0o700 })
    if (!fs.existsSync(settings.logFile)) fs.writeFileSync(settings.logFile, '', { mode: 0o600 })
  } catch {
    /* logging must never break the plugin */
  }

  const log = (record) => {
    try {
      fs.appendFileSync(settings.logFile, `${JSON.stringify({
        ts: Date.now(),
        iso: new Date().toISOString(),
        pid: process.pid,
        plugin: PLUGIN_NAME,
        ...record,
      })}\n`)
    } catch {
      /* logging must never break the plugin */
    }
  }
  const say = (line) => {
    if (!settings.quiet) console.log(`[${PLUGIN_NAME}] ${line}`)
    log({ kind: 'console', line })
  }

  // ---- configuration sanity -------------------------------------------------
  const missing = []
  if (!settings.hubSocket) missing.push('AG_HUB_SOCKET')
  if (!settings.agentId) missing.push('AG_AGENT_ID')
  if (!settings.token) missing.push('AG_AGENT_TOKEN')
  if (missing.length > 0) {
    log({ kind: 'plugin/inactive', missing })
    say(`inactive: missing ${missing.join(', ')} — this Host is not attached to a hub`)
    return
  }
  // A stale ready marker from a previous Host must never satisfy a waiter.
  fs.rmSync(settings.readyFile, { force: true })

  // ---- live state -----------------------------------------------------------
  let disposed = false
  let toolCallSeq = 0
  let messageSeq = 0
  const pendingTools = new Map() // requestId -> { tool, resolve, reject }
  const outbox = [] // event frames buffered while hub is unreachable
  let outboxDropped = 0
  const toolDisposers = []

  const runtime = {
    agent: null, // live Agent handle body (steer/followup/status)
    handle: null, // AgentHandle (owns dispose)
    sessionId: '',
    resumed: false,
    ready: false,
    status: null,
    recovery: null,
    bootError: null,
    acquiring: false,
    bootAttempts: 0,
    resumeAttempts: 0,
  }
  let acquireTimer = null

  const conn = {
    socket: null,
    connected: false,
    helloAcked: false,
    readySent: false,
    buffer: '',
    backoffMs: settings.reconnectMinMs,
    reconnectTimer: null,
    readyRetryTimer: null,
  }

  // ---- hub connection: framing helpers -------------------------------------
  const canEmitEvents = () => conn.connected && conn.helloAcked

  const sendFrame = (frame) => {
    if (disposed) return false
    if (!conn.socket || !conn.connected) return false
    try {
      conn.socket.write(`${JSON.stringify(frame)}\n`)
      return true
    } catch (error) {
      log({ kind: 'hub/write-error', type: frame && frame.type, error: describeError(error) })
      return false
    }
  }

  const sendOrQueue = (frame) => {
    if (canEmitEvents() && sendFrame(frame)) return true
    if (outbox.length >= settings.maxQueuedEvents) {
      outbox.shift()
      outboxDropped += 1
    }
    outbox.push(frame)
    return false
  }

  const flushOutbox = () => {
    if (!canEmitEvents() || outbox.length === 0) return
    const pending = outbox.splice(0, outbox.length)
    for (const frame of pending) sendFrame(frame)
    if (outboxDropped > 0) {
      log({ kind: 'event/dropped', count: outboxDropped })
      outboxDropped = 0
    }
  }

  const failPendingTools = (code, message) => {
    for (const [requestId, entry] of [...pendingTools.entries()]) {
      pendingTools.delete(requestId)
      try {
        entry.reject(new Error(`[${code}] ${message}`))
      } catch {
        /* ignore */
      }
    }
  }

  // ---- ready marker ---------------------------------------------------------
  const writeReadyFile = () => {
    const record = {
      protocol: PROTOCOL,
      plugin: PLUGIN_NAME,
      agentId: settings.agentId,
      agentName: settings.agentName || undefined,
      sessionId: runtime.sessionId,
      resumed: runtime.resumed,
      recovery: runtime.recovery || undefined,
      pid: process.pid,
      hubSocket: settings.hubSocket,
      dshHome: settings.dshHome || undefined,
      cwd: settings.cwd,
      ts: Date.now(),
    }
    // driver/launch.mjs merges the web entry point (webUrl/webPort/webToken)
    // into this file after startup; a hub reconnect re-writes ready, and it
    // must not drop the leader's chat URL in the process.
    try {
      const previous = JSON.parse(fs.readFileSync(settings.readyFile, 'utf8'))
      if (previous && previous.webUrl) {
        record.web = true
        record.webUrl = previous.webUrl
        record.webPort = previous.webPort
        record.webToken = previous.webToken
      }
    } catch {
      /* no previous marker */
    }
    try {
      const tmp = `${settings.readyFile}.tmp-${process.pid}`
      fs.writeFileSync(tmp, `${JSON.stringify(record)}\n`, { mode: 0o600 })
      fs.renameSync(tmp, settings.readyFile)
      try {
        fs.chmodSync(settings.readyFile, 0o600)
      } catch {
        /* best effort */
      }
    } catch (error) {
      log({ kind: 'ready/write-failed', error: describeError(error) })
    }
  }

  // ---- outbound: hello / ready ---------------------------------------------
  const maybeSendReady = () => {
    if (disposed) return
    if (!conn.connected || !conn.helloAcked) return
    if (!runtime.ready || !runtime.sessionId) return
    if (conn.readySent) return
    conn.readySent = true
    const sent = sendFrame({
      type: 'ready',
      protocol: PROTOCOL,
      agentId: settings.agentId,
      sessionId: runtime.sessionId,
      resumed: runtime.resumed,
      recovery: runtime.recovery || null,
      cwd: settings.cwd,
      pid: process.pid,
    })
    log({ kind: 'hub/ready-sent', sessionId: runtime.sessionId, resumed: runtime.resumed, sent })
  }

  const sendHello = () => {
    // Never log the token.
    sendFrame({
      type: 'hello',
      protocol: PROTOCOL,
      plugin: PLUGIN_NAME,
      agentId: settings.agentId,
      agentName: settings.agentName || undefined,
      token: settings.token,
      pid: process.pid,
      agentDir: settings.agentDir,
      dshHome: settings.dshHome || undefined,
    })
    log({ kind: 'hub/hello-sent', agentId: settings.agentId, socket: settings.hubSocket })
  }

  // ---- hub connection: lifecycle -------------------------------------------
  const scheduleReconnect = () => {
    if (disposed || conn.reconnectTimer) return
    const delay = Math.min(conn.backoffMs, settings.reconnectMaxMs)
    conn.backoffMs = Math.min(conn.backoffMs * 2, settings.reconnectMaxMs)
    conn.reconnectTimer = setTimeout(() => {
      conn.reconnectTimer = null
      connectHub()
    }, delay)
    // Do not keep the Host process alive only for a retry timer.
    if (typeof conn.reconnectTimer.unref === 'function') conn.reconnectTimer.unref()
  }

  const destroySocket = () => {
    const socket = conn.socket
    conn.socket = null
    conn.connected = false
    conn.helloAcked = false
    conn.readySent = false
    conn.buffer = ''
    if (socket) {
      try {
        socket.removeAllListeners()
        socket.destroy()
      } catch {
        /* ignore */
      }
    }
  }

  const onSocketClose = (socket) => {
    if (disposed || conn.socket !== socket) return
    conn.socket = null
    conn.connected = false
    conn.helloAcked = false
    conn.readySent = false
    conn.buffer = ''
    log({ kind: 'hub/disconnected' })
    failPendingTools('HUB_DISCONNECTED', '等待 hub 应答时连接断开，本次操作是否生效未知；重试前先用 room_read 核对当前状态。')
    scheduleReconnect()
  }

  const connectHub = () => {
    if (disposed || conn.socket) return
    const socket = net.createConnection(settings.hubSocket)
    conn.socket = socket
    conn.buffer = ''
    socket.setEncoding('utf8')
    socket.once('connect', () => {
      if (disposed || conn.socket !== socket) return
      conn.connected = true
      conn.helloAcked = false
      conn.readySent = false
      conn.backoffMs = settings.reconnectMinMs
      log({ kind: 'hub/connected', socket: settings.hubSocket })
      say(`connected to hub ${settings.hubSocket}`)
      sendHello()
    })
    socket.on('data', (chunk) => {
      if (disposed || conn.socket !== socket) return
      conn.buffer += chunk
      let index
      while ((index = conn.buffer.indexOf('\n')) >= 0) {
        const line = conn.buffer.slice(0, index)
        conn.buffer = conn.buffer.slice(index + 1)
        if (line.trim()) handleHubLine(line)
      }
      // Guard against an unbounded half-frame from a broken peer.
      if (conn.buffer.length > 8 * 1024 * 1024) {
        log({ kind: 'hub/frame-too-large', bytes: conn.buffer.length })
        destroySocket()
        scheduleReconnect()
      }
    })
    socket.on('error', (error) => {
      log({ kind: 'hub/socket-error', code: error && error.code, error: String(error && error.message ? error.message : error) })
    })
    socket.on('close', () => onSocketClose(socket))
  }

  // ---- inbound frames -------------------------------------------------------
  const handleHubLine = (line) => {
    let frame
    try {
      frame = JSON.parse(line)
    } catch (error) {
      log({ kind: 'hub/bad-json', error: describeError(error), length: line.length })
      return
    }
    if (!frame || typeof frame !== 'object' || typeof frame.type !== 'string') {
      log({ kind: 'hub/bad-frame', frame: String(line).slice(0, 300) })
      return
    }
    switch (frame.type) {
      case 'hello_result':
        handleHelloResult(frame)
        return
      case 'ready_result':
        handleReadyResult(frame)
        return
      case 'tool_result':
        handleToolResult(frame)
        return
      case 'deliver':
        void handleDeliver(frame)
        return
      case 'ping':
        sendFrame({ type: 'pong', ts: Date.now() })
        return
      case 'error':
        log({ kind: 'hub/error-frame', error: frame.error || null, about: frame.about || null })
        return
      default:
        // Forward compatibility: a newer hub may send frames this driver does
        // not know yet. Ignore them without breaking the connection.
        log({ kind: 'hub/unknown-frame', type: frame.type })
    }
  }

  const handleHelloResult = (frame) => {
    if (frame.ok === true) {
      conn.helloAcked = true
      conn.backoffMs = settings.reconnectMinMs
      log({ kind: 'hub/hello-ok', agentId: settings.agentId })
      maybeSendReady()
      flushOutbox()
      return
    }
    const shape = describeError(frame.error, 'HELLO_REJECTED')
    log({ kind: 'hub/hello-rejected', error: shape })
    say(`hub rejected hello: ${shape.code}: ${shape.message}`)
    // A rejected handshake cannot be repaired on this socket. Drop it and let
    // capped backoff retry (the hub may be restarting or the token may be
    // rotated); the Host itself stays alive.
    destroySocket()
    scheduleReconnect()
  }

  const handleReadyResult = (frame) => {
    if (frame.ok === true) {
      log({ kind: 'hub/ready-ok', sessionId: runtime.sessionId })
      say(`hub accepted ready session=${runtime.sessionId}`)
      writeReadyFile()
      flushOutbox()
      return
    }
    const shape = describeError(frame.error, 'READY_REJECTED')
    log({ kind: 'hub/ready-rejected', error: shape })
    say(`hub rejected ready: ${shape.code}: ${shape.message}`)
    // Keep the connection; the hub may reject a stale session and the agent
    // can still be re-acquired. Retry ready after a short delay.
    conn.readySent = false
    if (!conn.readyRetryTimer) {
      conn.readyRetryTimer = setTimeout(() => {
        conn.readyRetryTimer = null
        maybeSendReady()
      }, Math.min(settings.reconnectMaxMs, 2000))
      if (typeof conn.readyRetryTimer.unref === 'function') conn.readyRetryTimer.unref()
    }
  }

  const handleToolResult = (frame) => {
    const requestId = String(frame.requestId || '')
    const entry = pendingTools.get(requestId)
    if (!entry) {
      log({ kind: 'tool/orphan-result', requestId, ok: frame.ok !== false })
      return
    }
    pendingTools.delete(requestId)
    if (frame.ok === false) {
      entry.reject(new Error(formatHubToolError(entry.tool, frame.error)))
      return
    }
    entry.resolve(normalizeToolResult(entry.tool, frame.result))
  }

  const handleDeliver = async (frame) => {
    const inputId = frame.inputId === undefined ? null : frame.inputId
    const mode = frame.mode
    const respond = (payload) => {
      sendFrame({ type: 'deliver_result', inputId, ...payload })
    }
    if (!runtime.ready || !runtime.agent) {
      log({ kind: 'deliver/not-ready', inputId, mode })
      respond({ ok: false, applied: null, error: { code: 'NOT_READY', message: 'agent 尚未就绪（会话仍在启动），请稍后重试投递。' } })
      return
    }
    if (mode !== 'steer' && mode !== 'followup') {
      log({ kind: 'deliver/bad-mode', inputId, mode })
      respond({ ok: false, applied: null, error: { code: 'BAD_MODE', message: `不支持的投递模式 ${String(mode)}；driver 支持 steer / followup。` } })
      return
    }
    const text = typeof frame.text === 'string' ? frame.text : String(frame.text ?? '')
    if (!text) {
      respond({ ok: false, applied: null, error: { code: 'EMPTY_TEXT', message: 'deliver.text 为空，未投递。' } })
      return
    }
    const message = {
      id: `ag-msg-${++messageSeq}-${crypto.randomUUID().slice(0, 8)}`,
      role: 'user',
      content: [{ type: 'text', text }],
      source: { kind: 'ag-hub' },
    }
    try {
      const returned = runtime.agent[mode](message)
      if (returned && typeof returned.then === 'function') await returned
      log({ kind: 'deliver/applied', inputId, mode, messageId: message.id, textLength: text.length })
      respond({ ok: true, applied: mode, messageId: message.id })
    } catch (error) {
      const shape = describeError(error, 'DELIVER_FAILED')
      log({ kind: 'deliver/failed', inputId, mode, error: shape })
      respond({ ok: false, applied: null, error: { code: shape.code === 'DELIVER_FAILED' ? 'DELIVER_FAILED' : shape.code, message: shape.message } })
    }
  }

  // ---- tools: forward calls to the hub --------------------------------------
  const callHubTool = (toolName, args, exec) => new Promise((resolve, reject) => {
    if (disposed) {
      reject(new Error(`[HUB_DISPOSED] driver 插件已卸载，${toolName} 未发出。`))
      return
    }
    if (!runtime.ready) {
      reject(new Error(`[NOT_READY] 平台 agent 尚未就绪，${toolName} 未发出；请稍后重试。`))
      return
    }
    if (!conn.connected || !conn.helloAcked) {
      reject(new Error(`[HUB_DOWN] 与平台 hub 的连接未就绪，${toolName} 未发出；请稍后重试。`))
      return
    }
    const requestId = `tc-${++toolCallSeq}-${crypto.randomUUID().slice(0, 8)}`
    let settled = false
    let timer = null
    let onAbort = null
    const cleanup = () => {
      if (timer) clearTimeout(timer)
      if (onAbort && exec && exec.signal) exec.signal.removeEventListener('abort', onAbort)
      pendingTools.delete(requestId)
    }
    const settle = (fn, value) => {
      if (settled) return
      settled = true
      cleanup()
      fn(value)
    }
    timer = setTimeout(() => {
      settle(reject, new Error(
        `[HUB_TIMEOUT] 等待 hub 应答 ${toolName} 超过 ${settings.toolTimeoutMs}ms，结果未知；重试前先用 room_read 核对当前状态。`,
      ))
    }, settings.toolTimeoutMs)
    if (typeof timer.unref === 'function') timer.unref()
    if (exec && exec.signal) {
      onAbort = () => settle(reject, makeAbortError())
      if (exec.signal.aborted) {
        onAbort()
        return
      }
      exec.signal.addEventListener('abort', onAbort, { once: true })
    }
    pendingTools.set(requestId, {
      requestId,
      tool: toolName,
      resolve: (value) => settle(resolve, value),
      reject: (error) => settle(reject, error),
    })
    const sent = sendFrame({
      type: 'tool_call',
      requestId,
      agentId: settings.agentId,
      sessionId: runtime.sessionId,
      tool: toolName,
      args: args && typeof args === 'object' ? args : {},
    })
    if (!sent) {
      settle(reject, new Error(`[HUB_DOWN] 与平台 hub 的连接已断开，${toolName} 未发出；请稍后重试。`))
    }
  })

  for (const spec of TOOL_SPECS) {
    try {
      const dispose = ctx.tools.register({
        name: spec.name,
        description: spec.description,
        parameters: spec.parameters,
        output: {
          schema: RESULT_SCHEMA,
          render: (_args, value) => [{ type: 'text', text: renderResultText(value) }],
        },
        isConcurrencySafe: () => false,
        execute: async (args, exec) => callHubTool(spec.name, args, exec),
      })
      if (typeof dispose === 'function') toolDisposers.push(dispose)
      log({ kind: 'tool/registered', tool: spec.name })
    } catch (error) {
      // A duplicate/invalid registration must not take the Host down; the
      // agent simply loses that tool and the hub sees it from tool errors.
      log({ kind: 'tool/register-failed', tool: spec.name, error: describeError(error) })
      say(`failed to register ${spec.name}: ${describeError(error).message}`)
    }
  }

  // ---- agent acquisition ----------------------------------------------------
  const scheduleAgentRetry = () => {
    if (disposed || acquireTimer) return
    // The Host applies plugin rows before some other plugins finish composing;
    // dsh-agent-loop's agent factory in particular may register slightly after
    // this plugin's apply(), making the first create() fail transiently. Retry
    // fast at first (100/200/400/800ms…) and only then fall back to the
    // configured steady-state interval.
    runtime.bootAttempts += 1
    const delay = Math.min(
      settings.agentRetryMs,
      settings.agentRetryInitialMs * 2 ** Math.max(0, runtime.bootAttempts - 1),
    )
    acquireTimer = setTimeout(() => {
      acquireTimer = null
      void ensureAgent()
    }, delay)
    if (typeof acquireTimer.unref === 'function') acquireTimer.unref()
  }

  const announceStatus = (status, extra = {}) => {
    if (!runtime.sessionId) return
    sendOrQueue({
      type: 'event',
      event: 'status',
      agentId: settings.agentId,
      sessionId: runtime.sessionId,
      status,
      ts: Date.now(),
      ...extra,
    })
  }

  const ensureAgent = async () => {
    if (disposed || runtime.ready || runtime.acquiring) return
    runtime.acquiring = true
    const route = {}
    if (settings.provider) route.provider = settings.provider
    if (settings.model) route.model = settings.model
    const agentOptions = Object.keys(route).length > 0 ? route : undefined
    let failure = null
    try {
      fs.mkdirSync(settings.cwd, { recursive: true })
      let handle = null
      let sessionId = ''
      let resumed = false
      let recovery = null
      if (settings.sessionId) {
        try {
          handle = await ctx.agents.resume({
            resumeSessionId: settings.sessionId,
            ...(agentOptions ? { agentOptions } : {}),
          })
          sessionId = String(handle.agent.id)
          resumed = true
          log({ kind: 'agent/resumed', requestedSessionId: settings.sessionId, sessionId, status: handle.agent.status })
          say(`resumed session ${sessionId}`)
        } catch (error) {
          runtime.resumeAttempts += 1
          const shape = describeError(error, 'RESUME_FAILED')
          const fatal = RESUME_FATAL_CODES.has(shape.code) || RESUME_FATAL_CODES.has(shape.name || '')
          log({
            kind: 'agent/resume-failed',
            sessionId: settings.sessionId,
            attempt: runtime.resumeAttempts,
            fatal,
            error: shape,
          })
          say(`resume ${settings.sessionId} failed (attempt ${runtime.resumeAttempts}): ${shape.code}: ${shape.message}`)
          if (!settings.resumeFallback) throw error
          if (!fatal && runtime.resumeAttempts < settings.resumeRetryAttempts) {
            // Transient (typically the agent factory is not composed yet):
            // retry the whole acquisition instead of creating a new session.
            throw error
          }
          recovery = { mode: 'created-after-resume-error', sessionId: settings.sessionId, error: shape }
        }
      }
      if (!handle) {
        const createdId = makeSessionId(settings.agentId)
        handle = await ctx.agents.create({
          sessionId: createdId,
          meta: { cwd: settings.cwd },
          ...(agentOptions ? { agentOptions } : {}),
        })
        sessionId = String(handle.agent.id)
        log({ kind: 'agent/created', sessionId, cwd: settings.cwd, agentOptions })
        say(`created session ${sessionId} cwd=${settings.cwd}`)
      }
      if (disposed) {
        try {
          await handle.dispose()
        } catch {
          /* ignore */
        }
        return
      }
      runtime.handle = handle
      runtime.agent = handle.agent
      runtime.sessionId = sessionId
      runtime.resumed = resumed
      runtime.recovery = recovery
      runtime.status = String(handle.agent.status ?? 'idle')
      runtime.ready = true
      runtime.bootError = null
      runtime.bootAttempts = 0
      runtime.resumeAttempts = 0
      // ready goes out first so the hub has the sessionId before any event.
      maybeSendReady()
      announceStatus(runtime.status, { reason: 'bootstrap' })
    } catch (error) {
      failure = describeError(error, 'AGENT_BOOT_FAILED')
      runtime.bootError = failure
      log({ kind: 'agent/boot-failed', error: failure, sessionId: settings.sessionId || null })
      say(`agent boot failed: ${failure.code}: ${failure.message}; retrying (attempt ${runtime.bootAttempts + 1})`)
      sendOrQueue({
        type: 'event',
        event: 'status',
        agentId: settings.agentId,
        sessionId: runtime.sessionId || settings.sessionId || null,
        status: 'error',
        error: failure,
        ts: Date.now(),
      })
      scheduleAgentRetry()
    } finally {
      runtime.acquiring = false
    }
  }

  // ---- Host event subscription ---------------------------------------------
  const offSessionEvent = ctx.on('session/event', (session, event) => {
    try {
      if (disposed || !runtime.ready) return
      const sessionId = String(session && session.id !== undefined ? session.id : session)
      if (sessionId !== runtime.sessionId) return
      const type = event && event.type
      const data = event && event.data && typeof event.data === 'object' ? event.data : {}
      const at = event && typeof event.time === 'number' ? event.time : Date.now()
      if (type === 'turn/start') {
        sendOrQueue({
          type: 'event',
          event: 'turn.started',
          agentId: settings.agentId,
          sessionId,
          turn: data.turn ?? null,
          ts: at,
        })
      } else if (type === 'turn/end') {
        const reason = data.reason && typeof data.reason === 'object' ? data.reason.kind : data.reason
        sendOrQueue({
          type: 'event',
          event: 'turn.finished',
          agentId: settings.agentId,
          sessionId,
          turn: data.turn ?? null,
          reason: reason === undefined ? null : String(reason),
          ts: at,
        })
      }
    } catch (error) {
      log({ kind: 'event/session-failed', error: describeError(error) })
    }
  })

  const offAgentStatus = ctx.on('agent/status', (payload) => {
    try {
      if (disposed || !runtime.ready) return
      const agent = payload && payload.agent
      const sessionId = agent ? String(agent.id) : ''
      if (!sessionId || sessionId !== runtime.sessionId) return
      const status = payload && payload.status
      if (typeof status !== 'string' || status === runtime.status) return
      runtime.status = status
      announceStatus(status)
    } catch (error) {
      log({ kind: 'event/status-failed', error: describeError(error) })
    }
  })

  // ---- lifecycle: one disposer owns every resource -------------------------
  ctx.effect(() => {
    return async () => {
      if (disposed) return
      disposed = true
      log({ kind: 'plugin/disposing' })
      if (acquireTimer) {
        clearTimeout(acquireTimer)
        acquireTimer = null
      }
      if (conn.reconnectTimer) {
        clearTimeout(conn.reconnectTimer)
        conn.reconnectTimer = null
      }
      if (conn.readyRetryTimer) {
        clearTimeout(conn.readyRetryTimer)
        conn.readyRetryTimer = null
      }
      failPendingTools('HUB_DISPOSED', 'driver 插件已卸载，操作结果未知；重连后先用 room_read 核对。')
      destroySocket()
      outbox.length = 0
      for (const off of [offSessionEvent, offAgentStatus]) {
        try {
          if (typeof off === 'function') off()
        } catch {
          /* ignore */
        }
      }
      for (const off of toolDisposers.splice(0)) {
        try {
          off()
        } catch {
          /* ignore */
        }
      }
      try {
        fs.rmSync(settings.readyFile, { force: true })
      } catch {
        /* ignore */
      }
      const handle = runtime.handle
      runtime.handle = null
      runtime.agent = null
      runtime.ready = false
      if (handle) {
        try {
          await handle.dispose()
          log({ kind: 'agent/disposed', sessionId: runtime.sessionId })
        } catch (error) {
          log({ kind: 'agent/dispose-failed', error: describeError(error) })
        }
      }
      log({ kind: 'plugin/disposed' })
    }
  }, `${PLUGIN_NAME}.lifecycle()`)

  // ---- start ----------------------------------------------------------------
  log({
    kind: 'plugin/starting',
    agentId: settings.agentId,
    agentName: settings.agentName || null,
    hubSocket: settings.hubSocket,
    agentDir: settings.agentDir,
    requestedSessionId: settings.sessionId || null,
    cwd: settings.cwd,
    dshHome: settings.dshHome,
    provider: settings.provider || null,
    model: settings.model || null,
  })
  say(`starting agent=${settings.agentId} hub=${settings.hubSocket} dir=${settings.agentDir}`)
  connectHub()
  void ensureAgent()
}

/** Exposed for tests and diagnostics; not part of the Host plugin contract. */
export const internals = { TOOL_SPECS, RESULT_SCHEMA, makeSessionId, renderResultText, formatHubToolError }
