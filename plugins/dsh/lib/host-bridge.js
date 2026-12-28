// HostBridge: the DSH Host side of the hub control plane (D2 §3.1).
//
// Responsibilities:
//   - connect to AG_HUB_SOCKET and run the JSONL handshake (hello/hello_result,
//     ready/ready_result) with exponential-backoff reconnect;
//   - own exactly one DSH agent: resume from AG_SESSION_ID (fallback create) or
//     create a fresh session, retrying until the Host's agent factory exists;
//   - apply `deliver` frames through agent.steer()/agent.followup(), replying
//     `deliver_result` with the *applied* mode (idle steer degrades to followup
//     explicitly, never silently);
//   - forward turn/status/fatal events from DSH session events;
//   - be idempotent per requestId across reconnects, and survive a plugin
//     unload/reload (HMR upgrade) by resuming the persisted session.
//
// The module has no DSH imports: it only uses the public Host context surface
// (`ctx.agents`, `ctx.on`, `ctx.effect`), so the protocol tests can drive it
// with a fake context and a fake hub socket.
import crypto from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import { describeError } from './frames.js'
import { HubSocket } from './hub-socket.js'
import { PLUGIN_NAME } from './settings.js'

/** @param {NodeJS.Timeout} timer */
const unref = (timer) => {
  if (timer && typeof timer.unref === 'function') timer.unref()
  return timer
}

const isThenable = (value) => value !== null && value !== undefined && typeof value.then === 'function'

function makeSessionId(agentId) {
  const safe =
    String(agentId || 'agent')
      .replace(/[^A-Za-z0-9_-]+/g, '-')
      .replace(/^-+|-+$/g, '')
      .slice(0, 40) || 'agent'
  return `ag-${safe}-${Date.now().toString(36)}-${crypto.randomUUID().slice(0, 6)}`
}

function normalizeStatus(status) {
  const value = typeof status === 'string' ? status.trim().toLowerCase() : ''
  return value || 'unknown'
}

function normalizeReason(reason) {
  if (reason === null || reason === undefined) return null
  if (typeof reason === 'object') {
    const kind = /** @type {Record<string, unknown>} */ (reason).kind
    if (kind !== undefined && kind !== null) return String(kind)
    return JSON.stringify(reason)
  }
  return String(reason)
}

/** Per-turn token usage accumulator matching the hub runtime.Event Usage shape. */
function emptyUsageCounts() {
  return { input: 0, output: 0, reasoning: 0, cacheRead: 0, cacheWrite: 0 }
}

// DSH TokenUsage (assistant/message.data.usage) field -> accumulator field.
// totalTokens is intentionally ignored (input/output are authoritative and a
// total would double count).
const USAGE_SOURCE_FIELDS = [
  ['input', 'inputTokens'],
  ['output', 'outputTokens'],
  ['reasoning', 'reasoningTokens'],
  ['cacheRead', 'cacheReadTokens'],
  ['cacheWrite', 'cacheWriteTokens'],
]

/** Add one DSH TokenUsage object (assistant/message step usage) into totals. */
function addStepUsage(totals, usage) {
  if (!usage || typeof usage !== 'object' || Array.isArray(usage)) return false
  let found = false
  for (const [dst, src] of USAGE_SOURCE_FIELDS) {
    const value = usage[src]
    if (typeof value === 'number' && Number.isFinite(value)) {
      totals[dst] += value
      found = true
    }
  }
  return found
}

/** Render accumulated totals as the shared runtime.Event Usage tokens shape. */
function usageCountsToMap(counts) {
  return {
    input: counts.input,
    output: counts.output,
    reasoning: counts.reasoning,
    cache: { read: counts.cacheRead, write: counts.cacheWrite },
  }
}

/** Collect visible text parts from an AssistantMessage (debug turn.text only). */
function extractAssistantText(message) {
  if (!message || typeof message !== 'object') return ''
  const content = Array.isArray(message.content) ? message.content : []
  const parts = []
  for (const part of content) {
    if (part && typeof part === 'object' && part.type === 'text' && typeof part.text === 'string') {
      parts.push(part.text)
    }
  }
  return parts.join('')
}

export class HostBridge {
  /**
   * @param {object} deps
   * @param {any} deps.ctx DSH Host context (only agents/on/effect are used).
   * @param {import('./settings.js').readSettings extends (...args: any[]) => infer R ? R : never} deps.settings
   * @param {{info: Function, warn: Function, error: Function, debug: Function}} deps.log
   */
  constructor({ ctx, settings, log }) {
    this.ctx = ctx
    this.settings = settings
    this.log = log
    this.disposed = false
    /** @type {import('./hub-socket.js').HubSocket | null} */
    this.conn = null
    this.helloAcked = false
    this.readySent = false
    this.helloTimer = null
    this.readyRetryTimer = null
    this.reconnectTimer = null
    this.agentRetryTimer = null
    this.backoffMs = settings.reconnectMinMs
    this.reconnectAttempts = 0
    /** @type {Array<() => void>} */
    this.offHandlers = []
    this.runtime = {
      handle: null,
      agent: null,
      sessionId: '',
      resumed: false,
      recovery: null,
      ready: false,
      status: null,
      turnStartedAt: null,
      acquiring: false,
      acquireAttempts: 0,
    }
    /** @type {object[]} */
    this.outbox = []
    this.outboxDropped = 0
    /** @type {Map<string, object>} */
    this.delivered = new Map()
    this.currentTraceparent = '' 
    /** @type {Map<string, Promise<object>>} */
    this.inflightDeliveries = new Map()
    /** @type {Set<string>} */
    this.fatalEmitted = new Set()
    this.messageSeq = 0
    /**
     * Current turn's accumulated step usage from assistant/message events.
     * Reset on turn/start and flushed on the matching turn/end.
     * @type {{ active: boolean, turn: unknown, counts: Record<string, number>, seen: boolean }}
     */
    this.turnUsage = { active: false, turn: null, counts: emptyUsageCounts(), seen: false }
  }

  /** Start a fresh usage accumulator for one DSH turn. */
  startTurnUsage(turn) {
    this.turnUsage = { active: true, turn: turn ?? null, counts: emptyUsageCounts(), seen: false }
  }

  /** Drop the current usage accumulator without reporting it. */
  clearTurnUsage() {
    this.turnUsage = { active: false, turn: null, counts: emptyUsageCounts(), seen: false }
  }

  /**
   * Accumulate one assistant/message step's usage for its turn. Events for a
   * different (stale) turn are ignored so late events cannot leak into the
   * current turn.
   */
  recordStepUsage(turn, usage) {
    if (!usage || typeof usage !== 'object' || Array.isArray(usage)) return
    const current = this.turnUsage
    if (current.active && current.turn !== null && turn !== undefined && turn !== null && current.turn !== turn) {
      return
    }
    if (!current.active) this.startTurnUsage(turn)
    const target = this.turnUsage
    if (target.turn === null && turn !== undefined && turn !== null) target.turn = turn
    if (addStepUsage(target.counts, usage)) target.seen = true
  }

  /**
   * Return this turn's usage map (or null when none was reported) and clear
   * the accumulator. A turn/end for a different turn never reports another
   * turn's counts.
   */
  takeTurnUsage(turn) {
    const current = this.turnUsage
    const matches =
      current.active &&
      current.seen &&
      (current.turn === null || turn === undefined || turn === null || current.turn === turn)
    const usage = matches ? usageCountsToMap(current.counts) : null
    this.clearTurnUsage()
    return usage
  }

  // -------------------------------------------------------------------------
  // Lifecycle
  // -------------------------------------------------------------------------

  start() {
    this.registerHostListeners()
    this.connect()
  }

  registerHostListeners() {
    try {
      const offSession = this.ctx.on('session/event', (session, event) => this.onSessionEvent(session, event))
      if (typeof offSession === 'function') this.offHandlers.push(offSession)
      const offStatus = this.ctx.on('agent/status', (payload) => this.onAgentStatus(payload))
      if (typeof offStatus === 'function') this.offHandlers.push(offStatus)
    } catch (error) {
      this.log.warn(`无法注册 Host 事件监听：${describeError(error).message}`)
    }
  }

  async dispose() {
    if (this.disposed) return
    this.disposed = true
    this.log.info('plugin disposing')
    this.clearTimers()
    this.destroyConnection('dispose')
    for (const off of this.offHandlers.splice(0)) {
      try {
        off()
      } catch {
        /* ignore */
      }
    }
    this.removeReadyFile()
    const handle = this.runtime.handle
    this.runtime.handle = null
    this.runtime.agent = null
    this.runtime.ready = false
    if (handle && typeof handle.dispose === 'function') {
      try {
        await handle.dispose()
        this.log.info(`agent disposed session=${this.runtime.sessionId || '?'}`)
      } catch (error) {
        this.log.warn(`agent dispose 失败：${describeError(error).message}`)
      }
    }
  }

  clearTimers() {
    for (const timer of [this.helloTimer, this.readyRetryTimer, this.reconnectTimer, this.agentRetryTimer]) {
      if (timer) clearTimeout(timer)
    }
    this.helloTimer = null
    this.readyRetryTimer = null
    this.reconnectTimer = null
    this.agentRetryTimer = null
  }

  // -------------------------------------------------------------------------
  // Hub connection + handshake
  // -------------------------------------------------------------------------

  connect() {
    if (this.disposed || this.conn) return
    const conn = new HubSocket({
      socketPath: this.settings.hubSocket,
      maxFrameBytes: this.settings.maxFrameBytes,
      onFrame: (frame) => {
        if (this.conn === conn) this.handleFrame(frame)
      },
      onOpen: () => {
        if (this.conn === conn) this.onOpen()
      },
      onClose: () => {
        if (this.conn === conn) this.onClose()
      },
      onError: (error) => this.log.debug(`socket 错误：${describeError(error).message}`),
      onBadLine: (problem) => this.log.warn(`丢弃非法帧 ${problem.code}: ${problem.message}`),
    })
    this.conn = conn
    conn.connect()
  }

  scheduleReconnect() {
    if (this.disposed || this.reconnectTimer) return
    const delayMs = Math.min(this.backoffMs, this.settings.reconnectMaxMs)
    this.backoffMs = Math.min(this.backoffMs * 2, this.settings.reconnectMaxMs)
    this.reconnectAttempts += 1
    this.log.warn(`hub 断开，${delayMs}ms 后重连（第 ${this.reconnectAttempts} 次）`)
    this.reconnectTimer = unref(
      setTimeout(() => {
        this.reconnectTimer = null
        this.connect()
      }, delayMs),
    )
  }

  destroyConnection(reason) {
    const conn = this.conn
    this.conn = null
    this.helloAcked = false
    this.readySent = false
    if (this.helloTimer) {
      clearTimeout(this.helloTimer)
      this.helloTimer = null
    }
    if (this.readyRetryTimer) {
      clearTimeout(this.readyRetryTimer)
      this.readyRetryTimer = null
    }
    if (conn) conn.destroy()
    if (reason && !this.disposed) this.log.debug(`连接已关闭：${reason}`)
  }

  sendFrame(frame) {
    if (this.disposed) return false
    const conn = this.conn
    if (!conn || !conn.connected) return false
    return conn.send(frame)
  }

  sendHello() {
    const sent = this.sendFrame({
      type: 'hello',
      protocol: this.settings.protocol,
      plugin: this.settings.pluginName,
      pluginVersion: this.settings.pluginVersion || undefined,
      agentId: this.settings.agentId,
      // The token appears only in this frame and is never logged.
      token: this.settings.token,
      pid: process.pid,
    })
    this.log.debug(`sent hello agentId=${this.settings.agentId} sent=${sent}`)
  }

  onOpen() {
    if (this.disposed) return
    this.log.info(`connected to hub ${this.settings.hubSocket}`)
    this.sendHello()
    if (this.helloTimer) clearTimeout(this.helloTimer)
    this.helloTimer = unref(
      setTimeout(() => {
        this.helloTimer = null
        if (this.disposed || this.helloAcked) return
        this.log.warn('等待 hello_result 超时，重置连接')
        this.destroyConnection('hello timeout')
        this.scheduleReconnect()
      }, this.settings.helloTimeoutMs),
    )
  }

  onClose() {
    if (this.disposed) return
    this.log.warn('hub 连接断开')
    this.helloAcked = false
    this.readySent = false
    if (this.helloTimer) {
      clearTimeout(this.helloTimer)
      this.helloTimer = null
    }
    if (this.readyRetryTimer) {
      clearTimeout(this.readyRetryTimer)
      this.readyRetryTimer = null
    }
    this.conn = null
    this.scheduleReconnect()
  }

  onHelloResult(frame) {
    if (this.helloTimer) {
      clearTimeout(this.helloTimer)
      this.helloTimer = null
    }
    if (frame.ok === true) {
      this.helloAcked = true
      this.backoffMs = this.settings.reconnectMinMs
      this.reconnectAttempts = 0
      this.log.info(`hub accepted hello agentId=${this.settings.agentId}`)
      void this.ensureAgent()
      this.maybeSendReady()
      return
    }
    const shape = describeError(frame.error, 'HELLO_REJECTED')
    this.log.warn(`hub rejected hello：${shape.code}: ${shape.message}`)
    if (shape.retryable === false || shape.code === 'PROTOCOL_MISMATCH') {
      this.emitFatal({ code: shape.code, message: shape.message, retryable: false })
    }
    this.destroyConnection('hello rejected')
    this.scheduleReconnect()
  }

  onReadyResult(frame) {
    if (this.readyRetryTimer) {
      clearTimeout(this.readyRetryTimer)
      this.readyRetryTimer = null
    }
    if (frame.ok === true) {
      this.log.info(`hub accepted ready session=${this.runtime.sessionId} resumed=${this.runtime.resumed}`)
      this.writeReadyFile()
      this.flushOutbox()
      this.emitStatus(this.currentStatus(), { reason: 'ready' })
      return
    }
    const shape = describeError(frame.error, 'READY_REJECTED')
    this.log.warn(`hub rejected ready：${shape.code}: ${shape.message}`)
    if (shape.retryable === false) this.emitFatal({ code: shape.code, message: shape.message, retryable: false })
    this.readySent = false
    if (this.readyRetryTimer) clearTimeout(this.readyRetryTimer)
    this.readyRetryTimer = unref(
      setTimeout(() => {
        this.readyRetryTimer = null
        if (!this.disposed) this.maybeSendReady()
      }, this.settings.readyRetryMs),
    )
  }

  maybeSendReady() {
    if (this.disposed || !this.helloAcked || this.readySent) return
    if (!this.runtime.ready || !this.runtime.sessionId) return
    this.readySent = true
    const sent = this.sendFrame({
      type: 'ready',
      protocol: this.settings.protocol,
      plugin: this.settings.pluginName,
      pluginVersion: this.settings.pluginVersion || undefined,
      runtime: 'dsh',
      agentId: this.settings.agentId,
      sessionId: this.runtime.sessionId,
      resumed: this.runtime.resumed,
      recovery: this.runtime.recovery,
      status: this.currentStatus(),
      model: this.settings.model || undefined,
      provider: this.settings.provider || undefined,
      cwd: this.settings.cwd || undefined,
      pid: process.pid,
    })
    this.log.debug(`sent ready session=${this.runtime.sessionId} resumed=${this.runtime.resumed} sent=${sent}`)
    if (this.readyRetryTimer) clearTimeout(this.readyRetryTimer)
    this.readyRetryTimer = unref(
      setTimeout(() => {
        this.readyRetryTimer = null
        if (this.disposed || !this.helloAcked) return
        this.readySent = false
        this.log.warn('等待 ready_result 超时，重发 ready')
        this.maybeSendReady()
      }, this.settings.readyRetryMs),
    )
  }

  // -------------------------------------------------------------------------
  // Agent acquisition (resume > create) and status
  // -------------------------------------------------------------------------

  agentOptions() {
    const route = {}
    if (this.settings.provider) route.provider = this.settings.provider
    if (this.settings.model) route.model = this.settings.model
    return Object.keys(route).length > 0 ? route : undefined
  }

  async ensureAgent() {
    const runtime = this.runtime
    if (this.disposed || runtime.ready || runtime.acquiring) return
    runtime.acquiring = true
    try {
      if (this.settings.cwd) fs.mkdirSync(this.settings.cwd, { recursive: true, mode: 0o700 })
      const agentOptions = this.agentOptions()
      let handle = null
      let resumed = false
      let recovery = null
      if (this.settings.sessionId) {
        try {
          handle = await this.ctx.agents.resume({
            resumeSessionId: this.settings.sessionId,
            ...(agentOptions ? { agentOptions } : {}),
          })
          resumed = true
          this.log.info(`resumed session ${String(handle.agent?.id ?? this.settings.sessionId)}`)
        } catch (error) {
          const shape = describeError(error, 'RESUME_FAILED')
          this.log.warn(`resume ${this.settings.sessionId} 失败：${shape.code}: ${shape.message}`)
          if (!this.settings.resumeFallback) throw error
          recovery = { mode: 'created-after-resume-error', sessionId: this.settings.sessionId, error: shape }
        }
      }
      if (!handle) {
        handle = await this.ctx.agents.create({
          sessionId: makeSessionId(this.settings.agentId),
          ...(this.settings.cwd ? { meta: { cwd: this.settings.cwd } } : {}),
          ...(agentOptions ? { agentOptions } : {}),
        })
        this.log.info(`created session ${String(handle.agent?.id ?? '?')}`)
      }
      if (this.disposed) {
        try {
          await handle.dispose()
        } catch {
          /* ignore */
        }
        return
      }
      runtime.handle = handle
      runtime.agent = handle.agent
      runtime.sessionId = String(handle.agent?.id ?? '')
      runtime.resumed = resumed
      runtime.recovery = recovery
      runtime.status = normalizeStatus(handle.agent?.status)
      runtime.ready = true
      runtime.acquireAttempts = 0
      this.maybeSendReady()
      this.emitStatus(runtime.status, { reason: 'bootstrap' })
    } catch (error) {
      const shape = describeError(error, 'AGENT_ACQUIRE_FAILED')
      runtime.acquireAttempts += 1
      this.log.error(`agent 获取失败（第 ${runtime.acquireAttempts} 次）：${shape.code}: ${shape.message}`)
      this.emitError(shape, { phase: 'agent-acquire' })
      this.emitStatus('error', { error: shape })
      const max = this.settings.agentMaxAttempts
      if (max > 0 && runtime.acquireAttempts >= max) {
        this.emitFatal({
          code: shape.code || 'AGENT_ACQUIRE_FAILED',
          message: `连续 ${runtime.acquireAttempts} 次未能创建/恢复 DSH agent：${shape.message}`,
          retryable: true,
        })
      }
      this.scheduleAgentRetry()
    } finally {
      runtime.acquiring = false
    }
  }

  scheduleAgentRetry() {
    if (this.disposed || this.agentRetryTimer) return
    const attempts = Math.max(1, this.runtime.acquireAttempts)
    const delayMs = Math.min(
      this.settings.agentRetryMaxMs,
      this.settings.agentRetryInitialMs * 2 ** Math.max(0, attempts - 1),
    )
    this.agentRetryTimer = unref(
      setTimeout(() => {
        this.agentRetryTimer = null
        void this.ensureAgent()
      }, delayMs),
    )
  }

  /**
   * Live DSH status is preferred when it is explicit, but a tracked running
   * turn wins over a stale live "idle": turn/start can arrive at the step
   * boundary just before the agent status flips, and a steer in that window
   * must not be degraded to followup.
   */
  currentStatus() {
    const live = typeof this.runtime.agent?.status === 'string' ? this.runtime.agent.status : ''
    if (live === 'running') return 'running'
    if (this.runtime.status === 'running') return 'running'
    if (live === 'idle') return 'idle'
    return this.runtime.status || 'idle'
  }

  isRunning() {
    return this.currentStatus() === 'running'
  }

  // -------------------------------------------------------------------------
  // Inbound frames
  // -------------------------------------------------------------------------

  handleFrame(frame) {
    switch (frame.type) {
      case 'hello_result':
        this.onHelloResult(frame)
        return
      case 'ready_result':
        this.onReadyResult(frame)
        return
      case 'deliver':
        void this.handleDeliver(frame)
        return
      case 'cancel':
        void this.handleCancel(frame)
        return
      case 'ping':
        this.sendFrame({ type: 'pong', ts: Date.now() })
        return
      case 'pong':
        return
      case 'error':
        this.log.warn(`hub 错误帧：${describeError(frame.error, 'HUB_ERROR').message}`)
        return
      default:
        this.log.debug(`忽略未知帧 type=${String(frame.type)}`)
    }
  }

  // -------------------------------------------------------------------------
  // Cancel
  // -------------------------------------------------------------------------

  async handleCancel(frame) {
    const requestId = typeof frame.requestId === 'string' ? frame.requestId : ''
    const respond = (payload) => {
      this.sendFrame({
        type: 'cancel_result',
        ...(requestId ? { requestId } : {}),
        ...payload,
        ts: Date.now(),
      })
    }
    if (!this.runtime.ready || !this.runtime.agent) {
      respond({ ok: false, error: { code: 'NOT_READY', message: 'agent 尚未就绪，无法取消回合。', retryable: true } })
      return
    }
    const running = this.isRunning()
    try {
      // DSH cancel aborts the active turn; keepInbox preserves queued work so a
      // cancel interrupts the current turn without dropping pending deliveries.
      this.runtime.agent.cancel({ kind: 'user' }, { keepInbox: true })
      this.log.info(`cancel requested running=${running}`)
      respond({ ok: true, cancelled: running })
    } catch (error) {
      const shape = describeError(error, 'CANCEL_FAILED')
      this.log.warn(`cancel 失败：${shape.code}: ${shape.message}`)
      respond({ ok: false, error: { code: shape.code, message: shape.message, retryable: false } })
    }
  }

  // -------------------------------------------------------------------------
  // Deliver
  // -------------------------------------------------------------------------

  deliverResult(payload) {
    return {
      type: 'deliver_result',
      ...payload,
      ts: Date.now(),
    }
  }

  rememberDeliveredResult(requestId, frame) {
    if (!requestId) return
    this.delivered.set(requestId, frame)
    while (this.delivered.size > this.settings.maxCachedResults) {
      const oldest = this.delivered.keys().next().value
      if (oldest === undefined) break
      this.delivered.delete(oldest)
    }
  }

  async handleDeliver(frame) {
    const requestId = typeof frame.requestId === 'string' ? frame.requestId : ''
    const inputId = frame.inputId === undefined ? null : frame.inputId
    const respond = (payload) => {
      const result = this.deliverResult({
        ...(requestId ? { requestId } : {}),
        ...(inputId === null ? {} : { inputId }),
        ...payload,
      })
      this.rememberDeliveredResult(requestId, result)
      if (!this.sendFrame(result)) {
        this.log.debug(`deliver_result 未能发送（连接不可用），等待 hub 重投 requestId=${requestId || '?'}`)
      }
      return result
    }

    if (requestId) {
      const cached = this.delivered.get(requestId)
      if (cached) {
        this.log.debug(`重复 deliver（幂等：直接回放结果）requestId=${requestId}`)
        this.sendFrame(cached)
        return
      }
      const inflight = this.inflightDeliveries.get(requestId)
      if (inflight) {
        this.log.debug(`重复 deliver（进行中：等待首个结果）requestId=${requestId}`)
        await inflight.catch(() => undefined)
        const result = this.delivered.get(requestId)
        if (result) this.sendFrame(result)
        return
      }
    }

    const promise = this.applyDelivery(frame)
    if (requestId) this.inflightDeliveries.set(requestId, promise)
    let result
    try {
      result = await promise
    } catch (error) {
      const shape = describeError(error, 'DELIVER_FAILED')
      result = {
        ok: false,
        appliedMode: null,
        applied: null,
        error: shape,
      }
    } finally {
      if (requestId) this.inflightDeliveries.delete(requestId)
    }
    respond(result)
  }

  async applyDelivery(frame) {
    if (!this.runtime.ready || !this.runtime.agent) {
      return {
        ok: false,
        appliedMode: null,
        applied: null,
        error: { code: 'NOT_READY', message: 'agent 尚未就绪（会话仍在启动），请稍后重试投递。', retryable: true },
      }
    }
    const requested = frame.mode
    if (requested !== 'steer' && requested !== 'followup') {
      return {
        ok: false,
        appliedMode: null,
        applied: null,
        error: { code: 'BAD_MODE', message: `不支持的投递模式 ${String(requested)}；只支持 steer / followup。`, retryable: false },
      }
    }
    const text = typeof frame.text === 'string' ? frame.text : ''
    if (!text) {
      return {
        ok: false,
        appliedMode: null,
        applied: null,
        error: { code: 'EMPTY_TEXT', message: 'deliver.text 为空，未投递。', retryable: false },
      }
    }

    // D2: steer targets the nearest step of a running turn. With no running
    // turn the message would never start one, so apply followup instead and
    // report the applied mode explicitly (no silent degradation).
    let appliedMode = requested
    let degraded = false
    let degradeReason = null
    if (requested === 'steer' && !this.isRunning()) {
      appliedMode = 'followup'
      degraded = true
      degradeReason = 'agent-idle'
    }

    const message = {
      id: `ag-msg-${++this.messageSeq}-${crypto.randomUUID().slice(0, 8)}`,
      role: 'user',
      content: [{ type: 'text', text }],
      source: { kind: this.settings.sourceKind },
    }
    try {
      const agent = this.runtime.agent
      const applied = agent[appliedMode](message)
      if (isThenable(applied)) await applied
      this.log.info(`delivered ${appliedMode}${degraded ? ` (requested ${requested}, degraded: ${degradeReason})` : ''} messageId=${message.id}`)
      return {
        ok: true,
        appliedMode,
        applied: appliedMode,
        degraded,
        ...(degradeReason ? { degradeReason } : {}),
        messageId: message.id,
        sessionId: this.runtime.sessionId || undefined,
      }
    } catch (error) {
      const shape = describeError(error, 'DELIVER_FAILED')
      this.log.warn(`deliver 失败（${appliedMode}）：${shape.code}: ${shape.message}`)
      return { ok: false, appliedMode: null, applied: null, error: { ...shape, retryable: shape.retryable ?? true } }
    }
  }

  // -------------------------------------------------------------------------
  // Host events -> hub event frames
  // -------------------------------------------------------------------------

  onSessionEvent(session, event) {
    try {
      if (this.disposed || !this.runtime.ready) return
      const sessionId = String(session?.id ?? session ?? '')
      if (sessionId !== this.runtime.sessionId) return
      const type = event?.type
      const data = event?.data && typeof event.data === 'object' ? event.data : {}
      const at = typeof event?.time === 'number' ? event.time : Date.now()
      if (type === 'turn/start') {
        this.runtime.status = 'running'
        this.runtime.turnStartedAt = at
        this.startTurnUsage(data.turn)
        this.emitEvent('turn.started', { turn: data.turn ?? null })
      } else if (type === 'turn/end') {
        const durationMs =
          typeof this.runtime.turnStartedAt === 'number' ? Math.max(0, at - this.runtime.turnStartedAt) : undefined
        this.runtime.status = 'idle'
        this.runtime.turnStartedAt = null
        // DSH turn/end carries no usage; the turn's step usage was reported
        // on each assistant/message event (assistant/message.usage), so sum it
        // across the turn's steps here.
        const usage = this.takeTurnUsage(data.turn)
        this.emitEvent('turn.finished', {
          turn: data.turn ?? null,
          reason: normalizeReason(data.reason),
          ...(durationMs === undefined ? {} : { durationMs }),
          ...(usage ? { usage } : {}),
        })
      } else if (type === 'assistant/message') {
        // Each completed step (tool loop / retries) carries its own usage;
        // accumulate it for the enclosing turn's turn.finished event.
        this.recordStepUsage(data.turn, data.usage)
        // D2 §8: assistant text is not chat data; forwarding it is opt-in debugging.
        if (this.settings.emitText) {
          const text = extractAssistantText(data.message)
          if (text) this.emitEvent('turn.text', { turn: data.turn ?? null, step: data.step ?? null, text })
        }
      }
    } catch (error) {
      this.log.warn(`处理 session/event 失败：${describeError(error).message}`)
    }
  }

  onAgentStatus(payload) {
    try {
      if (this.disposed || !this.runtime.ready) return
      const agent = payload?.agent
      const sessionId = agent ? String(agent.id) : ''
      if (!sessionId || sessionId !== this.runtime.sessionId) return
      const status = normalizeStatus(payload?.status)
      this.runtime.status = status
      this.emitStatus(status)
    } catch (error) {
      this.log.warn(`处理 agent/status 失败：${describeError(error).message}`)
    }
  }

  emitStatus(status, extra = {}) {
    this.emitEvent('status', { status: normalizeStatus(status), ...extra })
  }

  /** Runtime error event (D2 §1.2 `event:error`); the hub maps it to agent error state. */
  emitError(error, extra = {}) {
    const shape = describeError(error, 'RUNTIME_ERROR')
    this.emitEvent('error', { code: shape.code, message: shape.message, retryable: shape.retryable ?? true, ...extra })
  }

  /**
   * Fatal is a TOP-LEVEL frame (`{type:'fatal', error}`) per D2 §1.2 and the
   * hub-side contract, not an event frame. It marks an unrecoverable plugin
   * state; the plugin never exits the Host itself (that would kill the agent
   * session) — the hub decides whether to SIGTERM/restart the Host.
   */
  emitFatal(error) {
    const shape = describeError(error, 'FATAL')
    const key = `${shape.code}:${shape.message}`
    if (this.fatalEmitted.has(key)) return
    this.fatalEmitted.add(key)
    this.log.error(`fatal：${shape.code}: ${shape.message}`)
    this.sendOrQueue({
      type: 'fatal',
      error: { code: shape.code, message: shape.message, retryable: shape.retryable },
      // Harmless extras for parsers that look for a typed event instead.
      event: 'fatal',
      data: { error: { code: shape.code, message: shape.message, retryable: shape.retryable } },
      agentId: this.settings.agentId,
      ts: Date.now(),
    })
  }

  /**
   * Emit one normalized event frame. The canonical payload lives in `data`
   * (D2 adapter-style); scalar fields are mirrored at the top level so both
   * strict `data` readers and MVP-style flat readers can consume the frame.
   */
  emitEvent(event, data) {
    const payload = {
      ...data,
      agentId: this.settings.agentId,
      ...(this.runtime.sessionId ? { sessionId: this.runtime.sessionId } : {}),
    }
    const frame = {
      type: 'event',
      event,
      data: payload,
      // flat mirrors (compat with the MVP driver frame style)
      agentId: this.settings.agentId,
      ...(this.runtime.sessionId ? { sessionId: this.runtime.sessionId } : {}),
      ...(payload.turn === undefined ? {} : { turn: payload.turn }),
      ...(payload.reason === undefined ? {} : { reason: payload.reason }),
      ...(payload.status === undefined ? {} : { status: payload.status }),
      ...(payload.durationMs === undefined ? {} : { durationMs: payload.durationMs }),
      ...(payload.error === undefined ? {} : { error: payload.error }),
      ...(this.currentTraceparent ? { traceparent: this.currentTraceparent } : {}),
      ts: Date.now(),
    }
    this.sendOrQueue(frame)
  }

  sendOrQueue(frame) {
    if (this.helloAcked && this.sendFrame(frame)) return true
    if (this.outbox.length >= this.settings.maxQueuedEvents) {
      this.outbox.shift()
      this.outboxDropped += 1
    }
    this.outbox.push(frame)
    return false
  }

  flushOutbox() {
    if (this.disposed || !this.helloAcked || this.outbox.length === 0) return
    const pending = this.outbox.splice(0, this.outbox.length)
    for (const frame of pending) this.sendFrame(frame)
    if (this.outboxDropped > 0) {
      this.log.warn(`断线期间丢弃了 ${this.outboxDropped} 个事件（队列上限）`)
      this.outboxDropped = 0
    }
  }

  // -------------------------------------------------------------------------
  // ready marker file (optional; the hub may also use the ready frame)
  // -------------------------------------------------------------------------

  writeReadyFile() {
    if (!this.settings.readyFile) return
    const record = {
      protocol: this.settings.protocol,
      plugin: PLUGIN_NAME,
      pluginVersion: this.settings.pluginVersion || undefined,
      agentId: this.settings.agentId,
      sessionId: this.runtime.sessionId,
      resumed: this.runtime.resumed,
      recovery: this.runtime.recovery || undefined,
      status: this.currentStatus(),
      cwd: this.settings.cwd || undefined,
      hubSocket: this.settings.hubSocket,
      pid: process.pid,
      ts: Date.now(),
    }
    try {
      fs.mkdirSync(path.dirname(this.settings.readyFile), { recursive: true, mode: 0o700 })
      const tmp = `${this.settings.readyFile}.tmp-${process.pid}`
      fs.writeFileSync(tmp, `${JSON.stringify(record)}\n`, { mode: 0o600 })
      fs.renameSync(tmp, this.settings.readyFile)
      try {
        fs.chmodSync(this.settings.readyFile, 0o600)
      } catch {
        /* ignore */
      }
    } catch (error) {
      this.log.warn(`写 ready 标记失败：${describeError(error).message}`)
    }
  }

  removeReadyFile() {
    if (!this.settings.readyFile) return
    try {
      fs.rmSync(this.settings.readyFile, { force: true })
    } catch {
      /* ignore */
    }
  }
}
