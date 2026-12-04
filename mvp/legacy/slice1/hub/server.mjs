/**
 * hub/server.mjs — Agent Groups slice-1 hub 服务。
 *
 * 传输：unix domain socket + JSONL（一行一个 JSON，帧带 type，协议版本 protocol:1）。
 * 两类客户端：
 *   driver  —— DSH 插件（每个 agent 一个进程），hello / ready / tool_call / event 上行，
 *              deliver 下行。帧形状以 hub/INTEGRATION.md 为准。
 *   cli     —— boss 命令行（cli/ag.mjs），短连接，一帧 cli 请求 / 一帧 cli_result 响应。
 *
 * 本文件只做装配：房间域（room-domain.js）+ connector（connector.js）+ socket + 投递循环。
 * 不加载任何 DSH 代码、不写用户 ~/.dsh。
 */

import net from 'node:net'
import fs from 'node:fs'
import path from 'node:path'
import os from 'node:os'
import crypto from 'node:crypto'
import { fileURLToPath } from 'node:url'

import { createDomain, isAgentRole, kindLabel, roomScope, threadScope } from './room-domain.js'
import { openStore } from './store.mjs'
import { createConnectorManager } from './connector.js'

export const PROTOCOL = 1
export const TICK_MS = 50
export const DELIVERY_TIMEOUT_MS = 15_000
export const AUDIT_LIMIT = 2_000
const MAX_LINE_BYTES = 4 * 1024 * 1024

export function defaultHomeDir() {
  if (process.env.AG_HOME) return path.resolve(process.env.AG_HOME)
  return path.join(os.homedir(), '.ag')
}

export function defaultSocketPath(homeDir = defaultHomeDir()) {
  if (process.env.AG_HUB_SOCKET) return path.resolve(process.env.AG_HUB_SOCKET)
  return path.join(homeDir, 'hub.sock')
}

function fail(code, message, hint = null, extra = {}) {
  return { ok: false, code, message, hint, retryable: false, ...extra }
}

function isNonEmptyString(value) {
  return typeof value === 'string' && value.trim().length > 0
}

function sanitizeAgentId(name) {
  return String(name)
    .trim()
    .replace(/[^A-Za-z0-9_]/g, '_')
    .replace(/^_+|_+$/g, '') || 'agent'
}

function randomToken() {
  return crypto.randomBytes(16).toString('hex')
}

export class Hub {
  constructor({
    homeDir = defaultHomeDir(),
    socketPath = null,
    token = null,
    now = () => Date.now(),
    bossName = null,
    connectorConfig = {},
    tickMs = TICK_MS,
    deliveryTimeoutMs = DELIVERY_TIMEOUT_MS,
    databaseFile = null,
    autoStart = false,
  } = {}) {
    this.homeDir = path.resolve(homeDir)
    this.socketPath = socketPath ? path.resolve(socketPath) : defaultSocketPath(this.homeDir)
    this.tokenFile = path.join(this.homeDir, 'token')
    this.databaseFile = databaseFile ? path.resolve(databaseFile) : path.join(this.homeDir, 'hub.db')
    this.legacyAgentsFile = path.join(this.homeDir, 'agents.json')
    this.auditFile = path.join(this.homeDir, 'hub-events.jsonl')
    this.logFile = path.join(this.homeDir, 'logs', 'hub.log')
    this.pidFile = path.join(this.homeDir, 'hub.pid')
    this.now = now
    this.tickMs = tickMs
    this.deliveryTimeoutMs = deliveryTimeoutMs
    this.bossName = bossName ?? process.env.AG_BOSS_NAME ?? 'boss'
    this.autoStart = autoStart

    this.domain = createDomain({ now })
    this.manager = createConnectorManager({ domain: this.domain, now, config: connectorConfig })

    this.agents = new Map() // agentId -> record
    this.store = null // SQLite 持久化（start() 时打开并恢复）
    this.connections = new Set()
    this.pendingDeliveries = new Map() // inputId -> {resolve, at}
    this.auditRing = []
    this.recentEventKeys = new Set()
    this.recentEventOrder = []
    this.inputCounter = 0
    this.startedAt = null
    this.server = null
    this.timer = null
    this.ticking = false
    this.token = token ?? this._loadOrCreateToken()
    this._wireDomain()
  }

  // =========================================================================
  // 生命周期
  // =========================================================================

  async start() {
    fs.mkdirSync(this.homeDir, { recursive: true, mode: 0o700 })
    fs.mkdirSync(path.join(this.homeDir, 'agents'), { recursive: true })
    fs.mkdirSync(path.join(this.homeDir, 'logs'), { recursive: true })
    if (!fs.existsSync(this.tokenFile)) fs.writeFileSync(this.tokenFile, `${this.token}\n`, { mode: 0o600 })

    // 打开 SQLite（node:sqlite + WAL）并从库恢复：房间 / 成员 / 消息 / 线程 / 水位 / agent 注册。
    // connector 的窗口计时、在途批次与租约不落库，恢复后按水位/通知重算。
    this.store = await openStore({ file: this.databaseFile, now: this.now })
    this._recoverFromStore()

    // 清掉上次异常退出留下的 socket / pid
    try {
      fs.rmSync(this.socketPath, { force: true })
    } catch {
      /* ignore */
    }

    this.server = net.createServer((socket) => this._onConnection(socket))
    await new Promise((resolve, reject) => {
      const onError = (error) => reject(error)
      this.server.once('error', onError)
      this.server.listen(this.socketPath, () => {
        this.server.off('error', onError)
        resolve()
      })
    })
    try {
      fs.chmodSync(this.socketPath, 0o600)
    } catch {
      /* ignore */
    }
    fs.writeFileSync(this.pidFile, `${process.pid}\n`, { mode: 0o600 })
    this.startedAt = this.now()
    this.timer = setInterval(() => {
      this.tick().catch((error) => this.log('tick.error', { error: String(error?.stack ?? error) }))
    }, this.tickMs)
    this.audit('hub.started', {
      pid: process.pid,
      socket: this.socketPath,
      home: this.homeDir,
      agents: this.agents.size,
      store: this.store ? this.store.stats() : null,
    })
    return this
  }

  async stop({ reason = 'shutdown' } = {}) {
    if (this.timer) clearInterval(this.timer)
    this.timer = null
    for (const [inputId, pending] of this.pendingDeliveries) {
      this.pendingDeliveries.delete(inputId)
      pending.resolve({ ok: false, error: 'hub shutdown' })
    }
    for (const conn of this.connections) {
      try {
        conn.socket.destroy()
      } catch {
        /* ignore */
      }
    }
    this.connections.clear()
    if (this.server) {
      await new Promise((resolve) => this.server.close(() => resolve()))
      this.server = null
    }
    try {
      fs.rmSync(this.socketPath, { force: true })
    } catch {
      /* ignore */
    }
    try {
      fs.rmSync(this.pidFile, { force: true })
    } catch {
      /* ignore */
    }
    this.manager.dispose()
    this.audit('hub.stopped', { reason })
    this._closeStore()
  }

  // =========================================================================
  // token / 持久化
  // =========================================================================

  _loadOrCreateToken() {
    try {
      const existing = fs.readFileSync(this.tokenFile, 'utf8').trim()
      if (existing.length >= 16) {
        this.token = existing
        return existing
      }
    } catch {
      /* not exists */
    }
    const token = randomToken()
    fs.mkdirSync(this.homeDir, { recursive: true, mode: 0o700 })
    fs.writeFileSync(this.tokenFile, `${token}\n`, { mode: 0o600 })
    this.token = token
    return token
  }

  _closeStore() {
    if (!this.store) return
    try {
      this.store.close()
    } catch (error) {
      this.log('store.close.error', { error: String(error?.message ?? error) })
    }
    this.store = null
  }

  /** 兼容 slice-1 内存版留下的 agents.json：DB 里还没有 agent 时导入一次，然后改名留档。 */
  _importLegacyAgentsFile() {
    if (!this.store || this.store.countAgents() > 0) return
    let raw
    try {
      raw = JSON.parse(fs.readFileSync(this.legacyAgentsFile, 'utf8'))
    } catch {
      return
    }
    const agents = Array.isArray(raw?.agents) ? raw.agents : []
    if (agents.length === 0) return
    this.store.transaction(() => {
      for (const saved of agents) {
        if (!saved?.agentId) continue
        const agentDir = saved.agentDir ?? path.join(this.homeDir, 'agents', saved.agentId)
        this.store.upsertAgent({
          agentId: saved.agentId,
          name: saved.name ?? saved.agentId,
          role: saved.role ?? 'leader',
          token: saved.token ?? randomToken(),
          agentDir,
          homeDir: path.join(agentDir, 'dsh-home'),
          sessionId: saved.sessionId ?? null,
          status: 'offline',
          subscribedRoomId: null,
          createdAt: saved.createdAt ?? this.now(),
        })
      }
    })
    try {
      fs.renameSync(this.legacyAgentsFile, `${this.legacyAgentsFile}.imported`)
    } catch {
      /* ignore */
    }
    this.log('store.legacy-agents-imported', { count: agents.length })
  }

  _agentFromStoreRow(row) {
    return {
      agentId: row.agentId,
      name: row.name,
      role: row.role,
      token: row.token,
      agentDir: row.agentDir,
      homeDir: row.homeDir ?? path.join(row.agentDir, 'dsh-home'),
      sessionId: row.sessionId ?? null,
      createdAt: row.createdAt ?? null,
      // 运行时字段（不落库的部分）
      pid: null,
      connection: null,
      connected: false,
      ready: false,
      status: row.status ?? 'offline',
      subscribedRoomId: row.subscribedRoomId ?? null,
      web: row.web ?? { enabled: false, url: null, port: null, profile: null, portSource: null },
      cwd: null,
      turnsStarted: 0,
      turnsFinished: 0,
      deliveries: 0,
      lastDeliveredAt: null,
      lastEventAt: null,
      lastError: null,
      currentTurn: null,
      resumed: false,
      catchUpWakes: 0,
      lastCatchUpWakeAt: null,
      lastCatchUpWakeKey: null,
    }
  }

  _agentRow(agent) {
    return {
      agentId: agent.agentId,
      name: agent.name,
      role: agent.role,
      token: agent.token,
      agentDir: agent.agentDir,
      homeDir: agent.homeDir ?? path.join(agent.agentDir, 'dsh-home'),
      sessionId: agent.sessionId ?? null,
      status: agent.status ?? 'offline',
      subscribedRoomId: agent.subscribedRoomId ?? null,
      web: agent.web ?? null,
      createdAt: agent.createdAt ?? this.now(),
    }
  }

  _persistAgent(agent) {
    if (!this.store || !agent) return
    try {
      this.store.upsertAgent(this._agentRow(agent))
    } catch (error) {
      this.log('store.agent.error', { agentId: agent.agentId, error: String(error?.message ?? error) })
    }
  }

  /** 启动恢复：把库里的房间域快照灌回内存，重建 connector，并预载审计事件。 */
  _recoverFromStore() {
    this._importLegacyAgentsFile()
    const rooms = this.store.listRooms()
    const members = this.store.listAllMembers()
    const messages = this.store.listAllMessages()
    const threads = this.store.listAllThreads().map((thread) => ({
      ...thread,
      followers: this.store.listThreadFollowers(thread.id),
    }))
    this.domain.hydrate({ rooms, members, messages, threads })
    for (const cursor of this.store.listCursors()) {
      this.domain.setCursor(cursor.scopeKey, cursor.memberId, cursor.lastSeq)
    }
    this.agents.clear()
    for (const row of this.store.listAgents()) this.agents.set(row.agentId, this._agentFromStoreRow(row))
    for (const room of this.domain.listRooms()) {
      for (const member of this.domain.getMembers(room.id)) {
        if (member.agentId) this.manager.attachMember(member)
      }
    }
    this.auditRing = this.store.listEvents({ limit: AUDIT_LIMIT }).map((event) => ({
      ts: event.ts,
      iso: new Date(event.ts).toISOString(),
      type: event.type,
      agentId: event.agentId,
      agent: event.agentId ? this.agents.get(event.agentId)?.name ?? null : event.data?.agent ?? null,
      data: event.data,
    }))
    const stats = this.store.stats()
    this.log('store.recovered', stats)
    return stats
  }

  /**
   * ready 后决定订阅：优先恢复持久化过的订阅（重启续投，pending 来自 notices），
   * 否则按 slice-1 规则自动订阅（未读 > 0 → catchingUp）。
   */
  _restoreOrSubscribe(agent) {
    const persistedRoomId = agent.subscribedRoomId
    if (persistedRoomId) {
      const room = this.domain.getRoom(persistedRoomId)
      const member = room ? this.domain.findMemberByAgent(persistedRoomId, agent.agentId) : null
      if (room && room.status !== 'closed' && member) {
        const existing = this.manager.connectorFor(room.id, member.id)
        if (existing && existing.subscribed) {
          return {
            room,
            member,
            state: existing.state,
            unread: this.domain.unread({ roomId: room.id, memberId: member.id }),
            restored: true,
          }
        }
        const notices = this.store ? this.store.listUndeliveredNotices({ roomId: room.id, memberId: member.id }) : []
        const entries = notices.map((notice) => this._noticeToEntry(notice)).filter(Boolean)
        const unread = this.domain.unread({ roomId: room.id, memberId: member.id })
        const restored = this.manager.restore(room.id, member.id, { entries, unread })
        if (restored.ok) {
          this.audit('agent.subscription.restored', {
            agentId: agent.agentId,
            roomId: room.id,
            memberId: member.id,
            pending: restored.pending,
            unread,
          })
          return { room, member, state: restored.state, unread, pending: restored.pending, restored: true }
        }
      }
      // 持久化的房间已经不存在/已关闭：退回普通自动订阅
      agent.subscribedRoomId = null
      this._persistAgent(agent)
    }
    return this._autoSubscribe(agent)
  }

  _noticeToEntry(notice) {
    const message = this.domain.getMessage(notice.messageId)
    if (!message) return null
    return {
      messageId: message.id,
      seq: message.seq,
      scopeKey: notice.scopeKey,
      scopeType: notice.kind,
      threadId: message.threadId ?? null,
      rootMessageId: message.threadRootId ?? null,
      ts: message.ts,
    }
  }

  /** 一条消息的通知对象（房间层：全体 agent 成员；线程：followers 中的 agent 成员；都排除作者）。 */
  _noticesForMessage(room, message, thread) {
    const scopeKey = message.threadId ? threadScope(message.threadId) : roomScope(room.id)
    const audience = thread
      ? thread.followers.filter((id) => id !== message.authorId)
      : this.domain
          .getMembers(room.id)
          .map((member) => member.id)
          .filter((id) => id !== message.authorId)
    const notices = []
    for (const memberId of audience) {
      const member = this.domain.getMember(memberId)
      if (!member || !member.agentId) continue
      notices.push({
        roomId: room.id,
        threadId: message.threadId ?? null,
        scopeKey,
        messageId: message.id,
        memberId,
        seq: message.seq,
        kind: message.threadId ? 'thread' : 'room',
        ts: message.ts,
      })
    }
    return notices
  }

  /** 一条消息（+ 线程/followers + 通知 + 作者水位）落库，单事务。 */
  _persistSay({ room, message }) {
    if (!this.store || !room || !message) return
    this.store.transaction(() => {
      this.store.insertMessage(message)
      let thread = null
      if (message.threadId) {
        thread = this.domain.getThread(message.threadId)
        if (thread) {
          this.store.insertThread(thread)
          for (const followerId of thread.followers) {
            this.store.insertThreadFollower(thread.id, followerId, thread.createdAt)
          }
          this.store.touchThread(thread.id, thread.lastActivityAt)
        }
      }
      const notices = this._noticesForMessage(room, message, thread)
      if (notices.length > 0) this.store.insertNotices(notices)
      const scopeKey = message.threadId ? threadScope(message.threadId) : roomScope(room.id)
      this.store.setCursor(scopeKey, message.authorId, message.seq)
    })
  }

  /** 读一条时间线之后：水位 + 通知确认落库。 */
  _persistRead({ roomId, memberId, read }) {
    if (!this.store || !read || read.ok !== true) return
    const scopeKey = read.scope === 'thread' ? threadScope(read.threadId) : roomScope(roomId)
    this.store.transaction(() => {
      this.store.setCursor(scopeKey, memberId, read.yourSeq)
      this.store.markNoticesDelivered({ scopeKey, memberId, throughSeq: read.yourSeq, now: this.now() })
    })
  }

  // =========================================================================
  // 审计 / 日志
  // =========================================================================

  audit(type, data = {}) {
    const record = {
      ts: this.now(),
      iso: new Date(this.now()).toISOString(),
      type,
      agentId: data.agentId ?? null,
      agent: data.agentId ? this.agents.get(data.agentId)?.name ?? null : data.agent ?? null,
      data,
    }
    this.auditRing.push(record)
    if (this.auditRing.length > AUDIT_LIMIT) this.auditRing.splice(0, this.auditRing.length - AUDIT_LIMIT)
    if (this.store) {
      try {
        this.store.appendEvent({ ts: record.ts, type, agentId: record.agentId, roomId: data.roomId ?? null, data })
      } catch (error) {
        this.log('store.event.error', { type, error: String(error?.message ?? error) })
      }
    }
    try {
      fs.appendFile(this.auditFile, `${JSON.stringify(record)}\n`, () => {})
    } catch {
      /* ignore */
    }
    return record
  }

  log(kind, data = {}) {
    try {
      fs.appendFile(
        this.logFile,
        `${JSON.stringify({ ts: this.now(), iso: new Date(this.now()).toISOString(), kind, ...data })}\n`,
        () => {},
      )
    } catch {
      /* ignore */
    }
  }

  // =========================================================================
  // 域事件 → 装配层
  // =========================================================================

  _wireDomain() {
    this.domain.on('room.created', ({ room }) => {
      this.audit('room.created', { roomId: room.id, kind: room.kind, title: room.title })
    })
    this.domain.on('message', ({ room, message, thread }) => {
      this.audit('message.created', {
        roomId: room.id,
        messageId: message.id,
        seq: message.seq,
        threadRootId: message.threadRootId,
        threadId: message.threadId,
        authorId: message.authorId,
        author: this.domain.displayNameOf(message.authorId),
        mentions: message.mentions,
        text: message.text,
        threadFollowers: thread ? [...thread.followers] : null,
      })
    })
    this.domain.on('member.added', ({ room, member }) => {
      if (!member.agentId) return
      const agent = this.agents.get(member.agentId)
      if (!agent) return
      this.audit('member.agent-bound', { roomId: room.id, memberId: member.id, agentId: agent.agentId })
      if (agent.ready) this._autoSubscribe(agent, room)
    })
    this.domain.on('room.closed', ({ room }) => {
      this.audit('room.closed', { roomId: room.id })
      for (const agent of this.agents.values()) {
        if (agent.subscribedRoomId !== room.id) continue
        agent.subscribedRoomId = null
        this._autoSubscribe(agent)
      }
    })
  }

  /** 把 agent 自动订阅到它当前所在的房间（slice-1 里一个 agent 只有一个房间）。 */
  _autoSubscribe(agent, preferredRoom = null) {
    let membership = null
    if (preferredRoom) {
      const member = this.domain.findMemberByAgent(preferredRoom.id, agent.agentId)
      if (member && preferredRoom.status !== 'closed') membership = { room: preferredRoom, member }
    }
    if (!membership) membership = this.domain.findAgentMembership(agent.agentId)
    if (!membership) {
      agent.subscribedRoomId = null
      return null
    }
    // 已经订阅在这个房间（断线重连 / ready 重发）时不要重新 subscribe：
    // 重 subscribe 会按「订阅时未读 > 0 → catchingUp」把连接器打回追平态，
    // 断线期间保留的 pending 批次就再也推不出去了。
    const existing = this.manager.connectorFor(membership.room.id, membership.member.id)
    if (agent.subscribedRoomId === membership.room.id && existing && existing.subscribed) {
      const unread = this.domain.unread({ roomId: membership.room.id, memberId: membership.member.id })
      // 断线重连/ready 重发后仍处于 catchingUp：补一次追平唤醒（订阅语义的唤醒，不是房间消息）
      if (existing.state === 'catchingUp' && unread > 0) {
        this._wakeCatchUp(agent, membership.room, unread, { source: 'auto-subscribe-resume' })
      }
      return { ...membership, state: existing.state, unread }
    }
    const sub = this.manager.subscribe(membership.room.id, membership.member.id)
    if (!sub.ok) {
      this.log('agent.subscribe.error', { agentId: agent.agentId, error: sub.message })
      return null
    }
    agent.subscribedRoomId = membership.room.id
    this._persistAgent(agent)
    this.audit('agent.subscribed', {
      agentId: agent.agentId,
      roomId: membership.room.id,
      memberId: membership.member.id,
      state: sub.state,
      unread: sub.unread,
    })
    // 订阅语义的一部分：未读 > 0 进 catchingUp 时，主动投一条系统提示把 agent 叫醒去 room_read。
    // 没有它，任何「中途进已有积压房间」的路径（动态加成员 / 自动订阅 / 重连）都会卡死。
    if (sub.state === 'catchingUp' && sub.unread > 0) {
      this._wakeCatchUp(agent, membership.room, sub.unread, { source: 'auto-subscribe' })
    }
    return { ...membership, state: sub.state, unread: sub.unread }
  }

  /**
   * 追平唤醒（订阅语义）：订阅时未读 > 0 → connector 停在 catchingUp 且不投递，
   * 没有任何消息能叫醒 agent 去 room_read。这里绕过 connector 的 pushing 闸门，直接投一条
   * 系统提示（mode: steer），让任何中途进房间的路径都能被唤醒。
   * 它不是房间消息：不占时间线 seq、不进未读、不推进水位、不发 notice。
   */
  _wakeCatchUp(agent, room, unread, { source = 'subscribe' } = {}) {
    if (!agent || !room || !(unread > 0)) return false
    const conn = agent.connection
    if (!agent.ready || !conn || !conn.authenticated || conn.socket.destroyed) return false
    const now = this.now()
    const wakeKey = `${room.id}|${unread}`
    // 同一个订阅路径可能被 member.added / ready / room_enter 重复触发：1s 内同房间同未读数去抖。
    if (agent.lastCatchUpWakeKey === wakeKey && now - (agent.lastCatchUpWakeAt ?? 0) < 1_000) return false
    agent.lastCatchUpWakeKey = wakeKey
    agent.lastCatchUpWakeAt = now
    agent.catchUpWakes = (agent.catchUpWakes ?? 0) + 1
    const latest = this.domain.latestRoomSeq(room.id)
    const text = [
      '【系统提示·追平】',
      `你在房间「${room.title}」（${room.id}）有 ${unread} 条未读（房间层最新 #${latest}）。`,
      '请先调用 room_read 把房间层读完（可多次，直到 hasMore=false）；追平之前 room_say 会被闸门拒绝。',
      '读完后请调用一次 room_say 回一句「已读完」（只回这一句，不要逐条回复），然后再处理新消息。',
    ].join('\n')
    const inputId = `wake_${++this.inputCounter}`
    this.audit('connector.catchup-wake', {
      agentId: agent.agentId,
      roomId: room.id,
      unread,
      latest,
      source,
      inputId,
      mode: 'steer',
    })
    this._sendDeliver(conn, { type: 'deliver', inputId, text, mode: 'steer' }, inputId)
      .then((result) => {
        if (result.ok) {
          this.audit('connector.catchup-wake.applied', {
            agentId: agent.agentId,
            roomId: room.id,
            inputId,
            applied: result.applied ?? 'steer',
          })
        } else {
          this.audit('connector.catchup-wake.failed', {
            agentId: agent.agentId,
            roomId: room.id,
            inputId,
            error: result.error ?? null,
          })
        }
      })
      .catch((error) => {
        this.log('catchup-wake.error', { agentId: agent.agentId, error: String(error?.message ?? error) })
      })
    return true
  }

  // =========================================================================
  // socket / 帧
  // =========================================================================

  _onConnection(socket) {
    const conn = {
      socket,
      buffer: '',
      authenticated: false,
      role: null,
      agentId: null,
      connectedAt: this.now(),
    }
    this.connections.add(conn)
    socket.setEncoding('utf8')
    socket.on('data', (chunk) => this._onData(conn, chunk))
    socket.on('error', (error) => {
      this.log('conn.socket-error', { error: String(error?.message ?? error) })
    })
    socket.on('close', () => this._onClose(conn))
  }

  _onData(conn, chunk) {
    if (conn.socket.destroyed) return
    conn.buffer += chunk
    if (conn.buffer.length > MAX_LINE_BYTES) {
      this.log('conn.oversize-line', { bytes: conn.buffer.length })
      conn.buffer = ''
      conn.socket.destroy()
      return
    }
    let index
    while ((index = conn.buffer.indexOf('\n')) >= 0) {
      const line = conn.buffer.slice(0, index).trim()
      conn.buffer = conn.buffer.slice(index + 1)
      if (!line) continue
      let frame
      try {
        frame = JSON.parse(line)
      } catch (error) {
        this._send(conn, { type: 'error', error: { code: 'BAD_JSON', message: `无法解析 JSONL 帧：${error.message}` } })
        continue
      }
      if (!frame || typeof frame !== 'object') continue
      try {
        this._onFrame(conn, frame)
      } catch (error) {
        this.log('frame.error', { error: String(error?.stack ?? error) })
        if (frame.requestId || frame.id) {
          this._send(conn, {
            type: 'error',
            requestId: frame.requestId ?? null,
            id: frame.id ?? null,
            error: { code: 'INTERNAL', message: String(error?.message ?? error) },
          })
        }
      }
    }
  }

  _onFrame(conn, frame) {
    const type = frame.type ?? frame.method ?? null
    switch (type) {
      case 'hello':
        this._onHello(conn, frame)
        return
      case 'ready':
        this._onReady(conn, frame)
        return
      case 'tool_call':
        void this._onToolCall(conn, frame)
        return
      case 'event':
        this._onEvent(conn, frame)
        return
      case 'deliver_result':
        this._onDeliverResult(conn, frame)
        return
      case 'ping':
        this._send(conn, { type: 'pong', ts: this.now() })
        return
      case 'pong':
        return
      case 'cli':
        void this._onCli(conn, frame)
        return
      default:
        this.audit('frame.unknown', { type: String(type) })
        if (frame.requestId || frame.id) {
          this._send(conn, {
            type: 'error',
            requestId: frame.requestId ?? null,
            id: frame.id ?? null,
            error: { code: 'UNKNOWN_TYPE', message: `未知帧类型：${String(type)}` },
          })
        }
    }
  }

  _send(conn, payload) {
    if (!conn || !conn.socket || conn.socket.destroyed || !conn.socket.writable) return false
    try {
      conn.socket.write(`${JSON.stringify(payload)}\n`)
      return true
    } catch (error) {
      this.log('conn.write-error', { error: String(error?.message ?? error) })
      return false
    }
  }

  _onClose(conn) {
    this.connections.delete(conn)
    if (!conn.agentId) return
    const agent = this.agents.get(conn.agentId)
    if (!agent || agent.connection !== conn) return
    agent.connection = null
    agent.connected = false
    agent.ready = false
    agent.status = 'offline'
    this._persistAgent(agent)
    this.audit('agent.disconnected', { agentId: agent.agentId })
  }

  // =========================================================================
  // driver 帧：hello / ready / tool_call / event / deliver_result
  // =========================================================================

  _onHello(conn, frame) {
    const agentId = frame.agentId != null ? String(frame.agentId) : null
    const reply = (payload) => this._send(conn, { type: 'hello_result', protocol: PROTOCOL, ...payload })
    if (!agentId) return reply({ ok: false, error: { code: 'BAD_HELLO', message: 'hello 缺少 agentId' } })
    const agent = this.agents.get(agentId)
    if (!agent) {
      this.audit('agent.hello.unknown', { agentId })
      return reply({ ok: false, error: { code: 'UNKNOWN_AGENT', message: `hub 没有注册 agent ${agentId}` } })
    }
    if (frame.token !== agent.token) {
      this.audit('agent.hello.unauthorized', { agentId })
      return reply({ ok: false, error: { code: 'UNAUTHORIZED', message: 'agent token 不匹配' } })
    }
    // 同一 agent 重连：换掉旧连接
    const previous = this.agents.get(agentId)?.connection
    if (previous && previous !== conn) {
      previous.agentId = null
      try {
        previous.socket.destroy()
      } catch {
        /* ignore */
      }
    }
    conn.authenticated = true
    conn.role = 'driver'
    conn.agentId = agentId
    agent.connection = conn
    agent.connected = true
    agent.pid = frame.pid ?? agent.pid ?? null
    if (frame.agentDir) agent.agentDir = frame.agentDir
    this._persistAgent(agent)
    this.audit('agent.hello', { agentId, pid: agent.pid, agentDir: agent.agentDir ?? null })
    return reply({
      ok: true,
      agent: {
        agentId: agent.agentId,
        name: agent.name,
        role: agent.role,
        sessionId: agent.sessionId ?? null,
        roomId: agent.subscribedRoomId ?? null,
      },
    })
  }

  _onReady(conn, frame) {
    const reply = (payload) => this._send(conn, { type: 'ready_result', ...payload })
    const agentId = frame.agentId != null ? String(frame.agentId) : conn.agentId
    const agent = this.agents.get(agentId)
    if (!conn.authenticated || !agent || agent.connection !== conn) {
      return reply({ ok: false, error: { code: 'UNAUTHORIZED', message: 'ready 前必须先 hello' } })
    }
    agent.sessionId = frame.sessionId ?? agent.sessionId ?? null
    agent.resumed = Boolean(frame.resumed)
    agent.cwd = frame.cwd ?? agent.cwd ?? null
    agent.ready = true
    agent.connected = true
    agent.status = 'idle'
    agent.lastError = null
    if (frame.pid) agent.pid = frame.pid
    this._persistAgent(agent)
    this.audit('agent.ready', {
      agentId: agent.agentId,
      sessionId: agent.sessionId,
      resumed: agent.resumed,
      cwd: agent.cwd,
      recovery: frame.recovery ?? null,
    })
    const subscription = this._restoreOrSubscribe(agent)
    return reply({
      ok: true,
      agent: {
        agentId: agent.agentId,
        name: agent.name,
        role: agent.role,
        sessionId: agent.sessionId,
      },
      room: subscription ? this._roomSummary(subscription.room) : null,
      subscribed: subscription ? { state: subscription.state, unread: subscription.unread } : null,
    })
  }

  async _onToolCall(conn, frame) {
    const requestId = frame.requestId ?? frame.id ?? null
    const reply = (payload) => this._send(conn, { type: 'tool_result', requestId, ...payload })
    const agentId = frame.agentId != null ? String(frame.agentId) : conn.agentId
    const agent = this.agents.get(agentId)
    if (!conn.authenticated || !agent || agent.connection !== conn) {
      return reply({ ok: false, error: { code: 'UNAUTHORIZED', message: 'tool_call 前必须先 hello' } })
    }
    if (!agent.ready) {
      return reply({ ok: false, error: { code: 'NOT_READY', message: 'agent 还没 ready，稍后重试', retryable: true } })
    }
    const tool = frame.tool ?? frame.name ?? null
    const args = frame.args ?? frame.arguments ?? {}
    this.audit('tool.call', { agentId: agent.agentId, tool: String(tool), args })
    let result
    try {
      result = this._dispatchTool(agent, tool, args)
    } catch (error) {
      this.log('tool.error', { agentId: agent.agentId, tool: String(tool), error: String(error?.stack ?? error) })
      result = fail('INTERNAL', `hub 处理 ${String(tool)} 时出错：${String(error?.message ?? error)}`)
    }
    if (!result || result.ok !== true) {
      const failure = result ?? fail('INTERNAL', '未知错误')
      this.audit('tool.error', {
        agentId: agent.agentId,
        tool: String(tool),
        code: failure.code ?? 'INTERNAL',
        message: failure.message ?? '',
      })
      return reply({
        ok: false,
        error: {
          code: failure.code ?? 'INTERNAL',
          message: failure.message ?? '工具调用失败',
          hint: failure.hint ?? null,
          retryable: false,
        },
      })
    }
    this.audit('tool.ok', { agentId: agent.agentId, tool: String(tool) })
    return reply({ ok: true, result })
  }

  _dispatchTool(agent, tool, args = {}) {
    switch (tool) {
      case 'room_enter':
        return this._toolRoomEnter(agent, args)
      case 'room_leave':
        return this._toolRoomLeave(agent)
      case 'room_read':
        return this._toolRoomRead(agent, args)
      case 'room_say':
        return this._toolRoomSay(agent, args)
      case 'thread_say':
        return this._toolThreadSay(agent, args)
      default:
        return fail('UNKNOWN_TOOL', `hub 不认识工具 ${String(tool)}`, '可用工具：room_read / room_say / thread_say / room_enter / room_leave')
    }
  }

  _currentMembership(agent) {
    const roomId = agent.subscribedRoomId
    if (!roomId) return null
    const room = this.domain.getRoom(roomId)
    if (!room) return null
    const member = this.domain.findMemberByAgent(roomId, agent.agentId)
    if (!member) return null
    return { room, member }
  }

  _toolRoomEnter(agent, args) {
    const roomId = args?.roomId != null ? String(args.roomId) : null
    if (!roomId) return fail('BAD_ARG', 'room_enter 需要 roomId')
    const room = this.domain.getRoom(roomId)
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${roomId}`)
    if (room.status === 'closed') return fail('ROOM_CLOSED', `房间 ${roomId} 已关闭`)
    const member = this.domain.findMemberByAgent(roomId, agent.agentId)
    if (!member) return fail('NOT_MEMBER', `agent ${agent.agentId} 不是房间 ${roomId} 的成员`, '让 boss 先把该 agent 加进房间')
    const sub = this.manager.subscribe(roomId, member.id)
    if (!sub.ok) return fail('INTERNAL', sub.message ?? '订阅失败')
    agent.subscribedRoomId = roomId
    this.audit('agent.room_enter', { agentId: agent.agentId, roomId, memberId: member.id, state: sub.state, unread: sub.unread })
    if (sub.state === 'catchingUp' && sub.unread > 0) {
      this._wakeCatchUp(agent, room, sub.unread, { source: 'room-enter' })
    }
    return {
      ok: true,
      room: this._roomSummary(room),
      self: { memberId: member.id, displayName: member.displayName, role: member.role },
      state: sub.state,
      unread: sub.unread,
      hint: sub.state === 'catchingUp' ? `房间里有 ${sub.unread} 条未读，先 room_read 读平再发言。` : null,
    }
  }

  _toolRoomLeave(agent) {
    const membership = this._currentMembership(agent)
    if (membership) {
      this.manager.unsubscribe(membership.room.id, membership.member.id)
      this.audit('agent.room_leave', { agentId: agent.agentId, roomId: membership.room.id })
    }
    agent.subscribedRoomId = null
    return { ok: true, left: true }
  }

  _toolRoomRead(agent, args) {
    const membership = this._currentMembership(agent)
    if (!membership) {
      return fail('UNKNOWN_ROOM', '你当前没有订阅房间，先 room_enter', 'room_enter({roomId}) 需要 boss 先把你加进房间')
    }
    const threadRootId = args?.rootMessageId ?? null
    const threadId = args?.threadId ?? null
    if (threadRootId || threadId) {
      const read = this.domain.read({
        roomId: membership.room.id,
        memberId: membership.member.id,
        threadId,
        rootMessageId: threadRootId,
        afterSeq: args?.afterSeq ?? null,
        limit: args?.limit ?? undefined,
      })
      if (!read.ok) return read
      if (read.messages.length > 0) this._persistRead({ roomId: membership.room.id, memberId: membership.member.id, read })
      this.audit('agent.room_read', {
        agentId: agent.agentId,
        roomId: membership.room.id,
        scope: 'thread',
        count: read.messages.length,
        latestSeq: read.latestSeq,
        yourSeq: read.yourSeq,
      })
      return { ...read, room: this._roomSummary(membership.room) }
    }

    const read = this.domain.read({
      roomId: membership.room.id,
      memberId: membership.member.id,
      afterSeq: args?.afterSeq ?? null,
      limit: args?.limit ?? undefined,
    })
    if (!read.ok) return read
    if (read.messages.length > 0) this._persistRead({ roomId: membership.room.id, memberId: membership.member.id, read })
    this.audit('agent.room_read', {
      agentId: agent.agentId,
      roomId: membership.room.id,
      scope: 'room',
      count: read.messages.length,
      latestSeq: read.latestSeq,
      yourSeq: read.yourSeq,
    })
    return {
      ...read,
      room: this._roomSummary(membership.room),
      hint:
        read.hasMore
          ? `还有 ${read.latestSeq - read.nextAfterSeq} 条没读，继续 room_read(afterSeq=${read.nextAfterSeq})。`
          : read.hint,
    }
  }

  _toolRoomSay(agent, args) {
    const membership = this._currentMembership(agent)
    if (!membership) {
      return fail('UNKNOWN_ROOM', '你当前没有订阅房间，先 room_enter', 'room_enter({roomId}) 需要 boss 先把你加进房间')
    }
    if (!isNonEmptyString(args?.text)) return fail('BAD_ARG', 'room_say 需要非空 text')
    const mentions = this._resolveMentionRefs(membership.room, args?.mentions)
    if (!mentions.ok) return mentions
    const said = this.domain.say({
      roomId: membership.room.id,
      authorId: membership.member.id,
      text: args.text,
      mentions: mentions.ids,
    })
    if (!said.ok) return said
    this._persistSay({ room: membership.room, message: this.domain.getMessage(said.message.id) })
    this.audit('agent.room_say', {
      agentId: agent.agentId,
      roomId: membership.room.id,
      messageId: said.message.id,
      seq: said.message.seq,
    })
    return {
      ok: true,
      message: said.message,
      room: this._roomSummary(membership.room),
      hint: `已发到房间层 #${said.message.seq}（messageId=${said.message.id}）。`,
    }
  }

  _toolThreadSay(agent, args) {
    const membership = this._currentMembership(agent)
    if (!membership) {
      return fail('UNKNOWN_ROOM', '你当前没有订阅房间，先 room_enter', 'room_enter({roomId}) 需要 boss 先把你加进房间')
    }
    if (!isNonEmptyString(args?.text)) return fail('BAD_ARG', 'thread_say 需要非空 text')
    const rootMessageId = args?.rootMessageId != null ? String(args.rootMessageId) : null
    if (!rootMessageId) return fail('BAD_ARG', 'thread_say 需要 rootMessageId', '用信封里给出的 rootMessageId')
    const mentions = this._resolveMentionRefs(membership.room, args?.mentions)
    if (!mentions.ok) return mentions
    const said = this.domain.say({
      roomId: membership.room.id,
      authorId: membership.member.id,
      text: args.text,
      mentions: mentions.ids,
      threadRootId: rootMessageId,
    })
    if (!said.ok) return said
    this._persistSay({ room: membership.room, message: this.domain.getMessage(said.message.id) })
    this.audit('agent.thread_say', {
      agentId: agent.agentId,
      roomId: membership.room.id,
      threadRootId: rootMessageId,
      threadId: said.message.threadId,
      messageId: said.message.id,
      seq: said.message.seq,
    })
    return {
      ok: true,
      message: said.message,
      thread: said.thread ?? null,
      room: this._roomSummary(membership.room),
      hint: `已发到线程 ${said.thread?.id ?? said.message.threadId} 第 #${said.message.seq} 条（rootMessageId=${rootMessageId}）。`,
    }
  }

  /** mentions 支持 memberId / 显示名 / agentId / agent 名。 */
  _resolveMentionRefs(room, refs) {
    const ids = []
    if (refs == null) return { ok: true, ids }
    if (!Array.isArray(refs)) return fail('BAD_ARG', 'mentions 必须是数组')
    for (const ref of refs) {
      if (ref == null) continue
      const text = String(ref).trim()
      if (!text) continue
      let member = this.domain.getMemberInRoom(room.id, text)
      if (!member) member = this.domain.findMemberByName(room.id, text.replace(/^@/, ''))
      if (!member) {
        const agent = this._resolveAgentRef(text.replace(/^@/, ''))
        if (agent) member = this.domain.findMemberByAgent(room.id, agent.agentId)
      }
      if (!member) {
        return fail('BAD_MENTION', `@ 的成员「${text}」不在房间 ${room.id} 里`, 'mentions 只能是本房间成员的名字或 id')
      }
      if (!ids.includes(member.id)) ids.push(member.id)
    }
    return { ok: true, ids }
  }

  _onEvent(conn, frame) {
    const agentId = frame.agentId != null ? String(frame.agentId) : conn.agentId
    const agent = this.agents.get(agentId)
    if (!conn.authenticated || !agent || agent.connection !== conn) return
    const event = frame.event ?? frame.eventType ?? null
    if (frame.sessionId) agent.sessionId = frame.sessionId
    // 重连后 driver 会补发缓存事件：带 ts 的按 (agent,event,turn,ts) 容忍重复。
    if (frame.ts != null) {
      const dedupeKey = `${agentId}|${event}|${frame.turn ?? ''}|${frame.ts}`
      if (this.recentEventKeys.has(dedupeKey)) {
        this.audit('agent.event.duplicate', { agentId, event })
        return
      }
      this.recentEventKeys.add(dedupeKey)
      this.recentEventOrder.push(dedupeKey)
      if (this.recentEventOrder.length > 500) {
        const dropped = this.recentEventOrder.shift()
        this.recentEventKeys.delete(dropped)
      }
    }
    agent.lastEventAt = frame.ts ?? this.now()
    switch (event) {
      case 'turn.started':
        agent.status = 'running'
        agent.currentTurn = frame.turn ?? null
        agent.turnsStarted += 1
        this.audit('agent.turn.started', { agentId, turn: frame.turn ?? null })
        break
      case 'turn.finished':
        agent.status = 'idle'
        agent.currentTurn = null
        agent.turnsFinished += 1
        agent.lastTurnReason = frame.reason ?? null
        this.audit('agent.turn.finished', { agentId, turn: frame.turn ?? null, reason: frame.reason ?? null })
        break
      case 'status':
        if (frame.status) agent.status = frame.status
        this.audit('agent.status', { agentId, status: frame.status ?? null })
        break
      default:
        this.audit('agent.event', { agentId, event: String(event) })
    }
    if (event === 'turn.started' || event === 'turn.finished' || event === 'status') {
      this._persistAgent(agent)
    }
  }

  // =========================================================================
  // 投递
  // =========================================================================

  async tick() {
    if (this.ticking) return
    this.ticking = true
    try {
      await this.manager.flush(this.now(), (payload) => this._deliver(payload))
    } finally {
      this.ticking = false
    }
  }

  async _deliver(payload) {
    const agent = this.agents.get(payload.agentId)
    if (!agent) return { ok: false, error: { code: 'UNKNOWN_AGENT' } }
    const conn = agent.connection
    if (!agent.ready || !conn || !conn.authenticated || conn.socket.destroyed) {
      return { ok: false, error: { code: 'NOT_READY', message: 'agent 未连接或未 ready' } }
    }
    const inputId = `in_${++this.inputCounter}`
    const mode = agent.status === 'running' ? 'steer' : 'followup'
    const frame = { type: 'deliver', inputId, text: payload.text, mode }
    this.audit('deliver.sent', {
      agentId: agent.agentId,
      roomId: payload.roomId,
      inputId,
      mode,
      scope: payload.meta.scope,
      count: payload.meta.count,
      firstSeq: payload.meta.firstSeq,
      lastSeq: payload.meta.lastSeq,
      overflow: payload.meta.overflow,
    })
    const result = await this._sendDeliver(conn, frame, inputId)
    if (!result.ok) {
      this.audit('deliver.failed', {
        agentId: agent.agentId,
        roomId: payload.roomId,
        inputId,
        mode,
        error: result.error ?? null,
      })
      return { ok: false, error: result.error ?? { code: 'DELIVER_FAILED' } }
    }
    agent.deliveries += 1
    agent.lastDeliveredAt = this.now()
    agent.subscribedRoomId = payload.roomId
    this._persistAgent(agent)
    if (this.store) {
      // 投递成功 = 该时间线水位推进 + 对应通知确认；崩溃后重启据此重算 pending。
      this.store.transaction(() => {
        this.store.setCursor(payload.batch.scopeKey, payload.memberId, payload.batch.throughSeq)
        this.store.markNoticesDelivered({
          scopeKey: payload.batch.scopeKey,
          memberId: payload.memberId,
          throughSeq: payload.batch.throughSeq,
          now: this.now(),
        })
      })
    }
    this.audit('deliver.applied', {
      agentId: agent.agentId,
      roomId: payload.roomId,
      inputId,
      mode,
      applied: result.applied ?? null,
      scope: payload.meta.scope,
      count: payload.meta.count,
      firstSeq: payload.meta.firstSeq,
      lastSeq: payload.meta.lastSeq,
    })
    return { ok: true }
  }

  _sendDeliver(conn, frame, inputId) {
    return new Promise((resolve) => {
      const timer = setTimeout(() => {
        this.pendingDeliveries.delete(inputId)
        resolve({ ok: false, error: { code: 'TIMEOUT', message: `deliver 等待 driver 回执超时（${this.deliveryTimeoutMs}ms）` } })
      }, this.deliveryTimeoutMs)
      if (typeof timer.unref === 'function') timer.unref()
      this.pendingDeliveries.set(inputId, {
        at: this.now(),
        resolve: (result) => {
          clearTimeout(timer)
          resolve(result)
        },
      })
      if (!this._send(conn, frame)) {
        this.pendingDeliveries.delete(inputId)
        clearTimeout(timer)
        resolve({ ok: false, error: { code: 'WRITE_FAILED', message: '写 socket 失败' } })
      }
    })
  }

  _onDeliverResult(conn, frame) {
    const inputId = frame.inputId ?? frame.id ?? null
    if (!inputId) return
    const pending = this.pendingDeliveries.get(inputId)
    if (!pending) return
    this.pendingDeliveries.delete(inputId)
    if (frame.ok) {
      pending.resolve({ ok: true, applied: frame.applied ?? null })
    } else {
      pending.resolve({ ok: false, error: frame.error ?? { code: 'DELIVER_FAILED', message: 'driver 拒绝投递' } })
    }
  }

  // =========================================================================
  // CLI 协议（boss 命令行）
  // =========================================================================

  async _onCli(conn, frame) {
    const reply = (ok, payload) => this._send(conn, { type: 'cli_result', id: frame.id ?? null, ok, ...payload })
    if (frame.token !== this.token) {
      this.audit('cli.unauthorized', {})
      return reply(false, { error: { code: 'UNAUTHORIZED', message: `CLI token 不匹配（读 ${this.tokenFile}）` } })
    }
    conn.role = 'cli'
    const cmd = frame.cmd != null ? String(frame.cmd) : ''
    const params = frame.params ?? {}
    let result
    try {
      result = await this._cliCommand(cmd, params)
    } catch (error) {
      this.log('cli.error', { cmd, error: String(error?.stack ?? error) })
      return reply(false, { error: { code: 'INTERNAL', message: String(error?.message ?? error) } })
    }
    if (!result || result.ok !== true) {
      const failure = result ?? fail('INTERNAL', `CLI 命令失败：${cmd}`)
      return reply(false, { error: { code: failure.code ?? 'INTERNAL', message: failure.message ?? '', hint: failure.hint ?? null } })
    }
    return reply(true, { result })
  }

  async _cliCommand(cmd, params) {
    switch (cmd) {
      case 'ping':
        return { ok: true, pong: true, pid: process.pid, socket: this.socketPath, homeDir: this.homeDir, startedAt: this.startedAt }
      case 'status':
        return this.cliStatus()
      case 'agent.add':
        return this.cliAgentAdd(params)
      case 'agent.list':
        return { ok: true, agents: [...this.agents.values()].map((agent) => this._serializeAgent(agent)) }
      case 'agent.get': {
        const agent = this._resolveAgentRef(params?.ref)
        if (!agent) return fail('AGENT_NOT_FOUND', `没有这个 agent：${String(params?.ref)}`)
        return { ok: true, agent: this._serializeAgent(agent, { withToken: params?.withToken === true }) }
      }
      case 'agent.token': {
        // 只给本机运维用：CLI 已通过 unix socket（mode 600）+ hub CLI token 鉴权。
        // ag agent start 需要用它拿「该 agent 自己的 token」，不能拿 hub CLI token 冒充。
        const agent = this._resolveAgentRef(params?.ref ?? params?.agentId)
        if (!agent) return fail('AGENT_NOT_FOUND', `没有这个 agent：${String(params?.ref ?? params?.agentId)}`)
        return { ok: true, agentId: agent.agentId, name: agent.name, role: agent.role, token: agent.token }
      }
      case 'agent.setWeb':
        return this.cliAgentSetWeb(params)
      case 'agent.remove':
        return this.cliAgentRemove(params)
      case 'agent.setPid': {
        const agent = this._resolveAgentRef(params?.agentId ?? params?.ref)
        if (!agent) return fail('AGENT_NOT_FOUND', `没有这个 agent：${String(params?.agentId ?? params?.ref)}`)
        if (params?.pid != null) agent.pid = Number(params.pid)
        if (params?.sessionId) agent.sessionId = String(params.sessionId)
        this._persistAgent(agent)
        this.audit('agent.pid', { agentId: agent.agentId, pid: agent.pid })
        return { ok: true, agent: this._serializeAgent(agent) }
      }
      case 'room.create':
        return this.cliRoomCreate(params)
      case 'room.add-member':
        return this.cliRoomAddMember(params)
      case 'room.list':
        return { ok: true, rooms: this.domain.listRooms().map((room) => this._roomSummary(room)) }
      case 'room.get': {
        const room = this.domain.getRoom(String(params?.roomId))
        if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(params?.roomId)}`)
        return { ok: true, room: this._roomSummary(room), members: this.domain.getMembers(room.id).map((m) => this._memberSummary(m)) }
      }
      case 'room.log':
        return this.cliRoomLog(params)
      case 'room.close':
        return this.cliRoomClose(params)
      case 'say':
        return this.cliSay(params)
      case 'events.list':
        return this.cliEventsList(params)
      case 'state.dump':
        return { ok: true, rooms: this.domain.listRooms().map((room) => this._roomSummary(room)) }
      default:
        return fail('UNKNOWN_CMD', `未知 CLI 命令：${cmd}`)
    }
  }

  cliStatus() {
    return {
      ok: true,
      pid: process.pid,
      homeDir: this.homeDir,
      socket: this.socketPath,
      startedAt: this.startedAt,
      bossName: this.bossName,
      rooms: this.domain.listRooms().map((room) => this._roomSummary(room)),
      agents: [...this.agents.values()].map((agent) => this._serializeAgent(agent)),
      connectors: this.manager.snapshot(),
      database: this.store ? this.store.stats() : null,
    }
  }

  cliAgentAdd({ name, role } = {}) {
    if (!isNonEmptyString(name)) return fail('BAD_ARG', 'agent 名字不能为空')
    if (!isAgentRole(role)) return fail('BAD_ROLE', `agent 角色只能是 leader / niuma，收到 ${String(role)}`)
    const cleanName = name.trim()
    for (const agent of this.agents.values()) {
      if (agent.name === cleanName) return fail('AGENT_EXISTS', `已经有叫「${cleanName}」的 agent：${agent.agentId}`)
    }
    let agentId = `a_${sanitizeAgentId(cleanName)}`
    let suffix = 1
    while (this.agents.has(agentId)) agentId = `a_${sanitizeAgentId(cleanName)}_${++suffix}`
    const token = randomToken()
    const agentDir = path.join(this.homeDir, 'agents', agentId)
    fs.mkdirSync(agentDir, { recursive: true, mode: 0o700 })
    fs.mkdirSync(path.join(agentDir, 'work'), { recursive: true })
    const record = {
      agentId,
      name: cleanName,
      role,
      token,
      agentDir,
      sessionId: null,
      createdAt: this.now(),
      pid: null,
      connection: null,
      connected: false,
      ready: false,
      status: 'offline',
      subscribedRoomId: null,
      web: { enabled: false, url: null, port: null, profile: null, portSource: null },
      cwd: null,
      turnsStarted: 0,
      turnsFinished: 0,
      deliveries: 0,
      lastDeliveredAt: null,
      lastEventAt: null,
      lastError: null,
      currentTurn: null,
      resumed: false,
      catchUpWakes: 0,
      lastCatchUpWakeAt: null,
      lastCatchUpWakeKey: null,
    }
    this.agents.set(agentId, record)
    this._persistAgent(record)
    this.audit('agent.added', { agentId, name: cleanName, role })
    return {
      ok: true,
      agent: this._serializeAgent(record),
      token,
      agentDir,
      socket: this.socketPath,
      sessionId: record.sessionId,
    }
  }

  /**
   * 登记/清除 agent 的 web 模式信息（CLI 从 `<agentDir>/ready.json` 读到后写回来）。
   * webUrl 里含 web token：落库（hub.db 0600），但默认序列化只给端口/可用状态，不返回 url。
   */
  cliAgentSetWeb({ ref = null, agentId = null, webUrl = null, webPort = null, webProfile = null, webPortSource = null, enabled = null } = {}) {
    const agent = this._resolveAgentRef(ref ?? agentId)
    if (!agent) return fail('AGENT_NOT_FOUND', `没有这个 agent：${String(ref ?? agentId)}`)
    const shouldEnable = enabled === null ? Boolean(webUrl) : enabled === true
    if (!shouldEnable) {
      agent.web = { enabled: false, url: null, port: null, profile: null, portSource: null }
    } else {
      if (!webUrl) return fail('BAD_ARG', 'agent.setWeb 需要 webUrl（web 模式）')
      const parsed = new URL(String(webUrl))
      const loopback = ['127.0.0.1', 'localhost', '[::1]', '::1'].includes(parsed.hostname)
      if (!loopback) {
        return fail('BAD_ARG', `webUrl 必须是 loopback 地址（收到 ${parsed.hostname}）`, 'dsh web 只绑 127.0.0.1')
      }
      agent.web = {
        enabled: true,
        url: String(webUrl),
        port: webPort != null ? Number(webPort) : Number(parsed.port) || null,
        profile: webProfile ?? null,
        portSource: webPortSource ?? null,
      }
    }
    this._persistAgent(agent)
    this.audit('agent.web', {
      agentId: agent.agentId,
      enabled: agent.web.enabled,
      port: agent.web.port,
      profile: agent.web.profile,
    })
    // 给 CLI 返回一次（CLI 刚拿到，用于打印）；默认查询不会带 url
    return { ok: true, agent: this._serializeAgent(agent, { withToken: true }) }
  }

  /**
   * 删除 agent（动态停止 / 失败清理 / 运维清理）：内存注册表 + SQLite 行一起删，
   * 否则 hub 重启会把幽灵 agent 灌回来。默认顺手杀掉它的 Host 进程。
   */
  cliAgentRemove({ ref = null, agentId = null, killHost = true } = {}) {
    const agent = this._resolveAgentRef(ref ?? agentId)
    if (!agent) return fail('AGENT_NOT_FOUND', `没有这个 agent：${String(ref ?? agentId)}`)
    const removedId = agent.agentId
    const pid = agent.pid ?? null
    if (agent.connection) {
      try {
        agent.connection.socket.destroy()
      } catch {
        /* ignore */
      }
      agent.connection = null
      agent.connected = false
      agent.ready = false
    }
    this.agents.delete(removedId)
    // 公开 API：内存 + 库一起删，重启后不复活（ghost agent）
    const dbRemoved = this.store ? this.store.deleteAgent(removedId) : false
    if (killHost && pid) {
      try {
        process.kill(pid, 'SIGTERM')
      } catch {
        /* 进程可能已经退出 */
      }
    }
    this.audit('agent.removed', { agentId: removedId, pid, dbRemoved, killHost: Boolean(killHost) })
    return { ok: true, removed: true, agentId: removedId, pid, dbRemoved }
  }

  /** 中途把已注册 agent 加进现有房间（动态建人/中途进房间）；成员加入会触发订阅语义 + 追平唤醒。 */
  cliRoomAddMember({ roomId, ref = null, name = null, agentId = null } = {}) {
    const room = this.domain.getRoom(String(roomId))
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(roomId)}`)
    const agent = this._resolveAgentRef(ref ?? name ?? agentId)
    if (!agent) return fail('AGENT_NOT_FOUND', `没有这个 agent：${String(ref ?? name ?? agentId)}`)
    const added = this.domain.addMember(room.id, {
      role: agent.role,
      displayName: agent.name,
      agentId: agent.agentId,
    })
    if (!added.ok) return added
    if (this.store) this.store.insertMember(added.member)
    // domain 的 'member.added' 事件已经负责：已 ready 的 agent 自动订阅（未读 > 0 时连带追平唤醒）
    this.audit('room.member-added', {
      roomId: room.id,
      memberId: added.member.id,
      agentId: agent.agentId,
      displayName: agent.name,
    })
    return {
      ok: true,
      room: this._roomSummary(room),
      member: this._memberSummary(added.member),
      agent: this._serializeAgent(agent),
    }
  }

  cliRoomCreate({ kind = 'meeting', title, members = [], requirementId = null, bossName = null } = {}) {
    if (!Array.isArray(members)) return fail('BAD_ARG', 'members 必须是名字数组')
    const resolved = []
    for (const ref of members) {
      const agent = this._resolveAgentRef(ref)
      if (!agent) return fail('AGENT_NOT_FOUND', `member「${String(ref)}」不是已注册的 agent`, '先 ag agent add --role leader --name <名字>')
      if (resolved.includes(agent)) return fail('BAD_ARG', `member「${agent.name}」重复`)
      resolved.push(agent)
    }
    const created = this.domain.createRoom({
      kind,
      title,
      requirementId,
      bossName: bossName ?? this.bossName,
    })
    if (!created.ok) return created
    const memberViews = created.members.map((member) => this._memberSummary(member))
    for (const agent of resolved) {
      const added = this.domain.addMember(created.room.id, {
        role: agent.role,
        displayName: agent.name,
        agentId: agent.agentId,
      })
      if (!added.ok) continue
      memberViews.push(this._memberSummary(added.member))
    }
    if (this.store) {
      this.store.transaction(() => {
        this.store.insertRoom(created.room)
        for (const member of this.domain.getMembers(created.room.id)) this.store.insertMember(member)
      })
    }
    this.audit('room.create', {
      roomId: created.room.id,
      kind: created.room.kind,
      title: created.room.title,
      members: memberViews.map((member) => member.displayName),
    })
    return { ok: true, room: this._roomSummary(created.room), members: memberViews }
  }

  cliSay({ roomId, text, mentions = [], threadRootId = null, authorName = null } = {}) {
    const room = this.domain.getRoom(String(roomId))
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(roomId)}`)
    if (!isNonEmptyString(text)) return fail('BAD_ARG', '发言内容不能为空')
    const author = this.domain.findMemberByName(room.id, authorName ?? this.bossName)
    if (!author) return fail('NOT_MEMBER', `房间 ${room.id} 里没有叫「${String(authorName ?? this.bossName)}」的成员`)
    const mentionRefs = this._resolveMentionRefs(room, Array.isArray(mentions) ? mentions : mentions ? [mentions] : [])
    if (!mentionRefs.ok) return mentionRefs
    const said = this.domain.say({
      roomId: room.id,
      authorId: author.id,
      text,
      mentions: mentionRefs.ids,
      threadRootId: threadRootId ? String(threadRootId) : null,
    })
    if (!said.ok) return said
    this._persistSay({ room, message: this.domain.getMessage(said.message.id) })
    this.audit('cli.say', {
      roomId: room.id,
      authorId: author.id,
      messageId: said.message.id,
      seq: said.message.seq,
      threadRootId: said.message.threadRootId,
    })
    return { ok: true, room: this._roomSummary(room), message: said.message, thread: said.thread ?? null }
  }

  cliRoomLog({ roomId } = {}) {
    const room = this.domain.getRoom(String(roomId))
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(roomId)}`)
    const messages = []
    for (const message of this.domain.getRoomMessages(room.id)) {
      const entry = this.domain.messageView(message)
      const thread = this.domain.getThreadByRoot(message.id)
      if (thread) {
        entry.thread = {
          id: thread.id,
          rootMessageId: thread.rootMessageId,
          followers: [...thread.followers],
          followerNames: thread.followers.map((id) => this.domain.displayNameOf(id)),
          messages: this.domain.getThreadMessages(thread.id).map((threadMessage) => this.domain.messageView(threadMessage)),
        }
      }
      messages.push(entry)
    }
    return {
      ok: true,
      room: this._roomSummary(room),
      members: this.domain.getMembers(room.id).map((member) => this._memberSummary(member)),
      messages,
    }
  }

  cliRoomClose({ roomId } = {}) {
    const room = this.domain.getRoom(String(roomId))
    if (!room) return fail('UNKNOWN_ROOM', `房间不存在：${String(roomId)}`)
    const closed = this.domain.closeRoom(room.id)
    if (!closed.ok) return closed
    if (this.store) this.store.updateRoomStatus(closed.room.id, closed.room.status, closed.room.closedAt ?? null)
    return { ok: true, room: this._roomSummary(closed.room) }
  }

  cliEventsList({ agent = null, type = null, since = null, limit = 200 } = {}) {
    let agentRecord = null
    if (agent) {
      agentRecord = this._resolveAgentRef(agent)
      if (!agentRecord) return fail('AGENT_NOT_FOUND', `没有这个 agent：${String(agent)}`)
    }
    const sinceTs = since == null ? null : Number(since)
    const cap = Math.max(1, Math.min(Number(limit) || 200, 2_000))
    if (this.store) {
      const rows = this.store.listEvents({
        agentId: agentRecord?.agentId ?? null,
        type: type ?? null,
        since: sinceTs,
        limit: cap,
      })
      return {
        ok: true,
        events: rows.map((event) => ({
          ts: event.ts,
          iso: new Date(event.ts).toISOString(),
          type: event.type,
          agentId: event.agentId,
          agent: event.agentId ? this.agents.get(event.agentId)?.name ?? null : null,
          data: event.data,
        })),
      }
    }
    const matched = this.auditRing.filter((record) => {
      if (agentRecord) {
        if (record.agentId !== agentRecord.agentId && record.agent !== agentRecord.name) return false
      }
      if (type) {
        if (!(record.type === type || record.type.startsWith(`${type}.`))) return false
      }
      if (sinceTs != null && Number.isFinite(sinceTs) && record.ts <= sinceTs) return false
      return true
    })
    return { ok: true, events: matched.slice(-cap) }
  }

  // =========================================================================
  // 序列化
  // =========================================================================

  _serializeAgent(agent, { withToken = false } = {}) {
    return {
      agentId: agent.agentId,
      name: agent.name,
      role: agent.role,
      connected: agent.connected,
      ready: agent.ready,
      status: agent.status,
      sessionId: agent.sessionId ?? null,
      pid: agent.pid ?? null,
      agentDir: agent.agentDir,
      subscribedRoomId: agent.subscribedRoomId ?? null,
      cwd: agent.cwd ?? null,
      turnsStarted: agent.turnsStarted,
      turnsFinished: agent.turnsFinished,
      deliveries: agent.deliveries,
      lastDeliveredAt: agent.lastDeliveredAt ?? null,
      lastEventAt: agent.lastEventAt ?? null,
      lastTurnReason: agent.lastTurnReason ?? null,
      resumed: agent.resumed ?? false,
      catchUpWakes: agent.catchUpWakes ?? 0,
      web: this._agentWebSummary(agent, { withToken }),
      unread: this._agentUnread(agent),
      watermark: this._agentWatermark(agent),
    }
  }

  /**
   * agent 的 web 模式摘要。默认只给「端口 / 可用状态」，不给含 token 的 webUrl；
   * 只有 agent.get {withToken:true}（CLI `ag agent show --with-token`）才带 url。
   */
  _agentWebSummary(agent, { withToken = false } = {}) {
    const web = agent.web ?? {}
    const enabled = Boolean(web.enabled)
    const summary = {
      enabled,
      port: web.port ?? null,
      profile: web.profile ?? null,
      portSource: web.portSource ?? null,
      available: enabled && Boolean(agent.ready) && Boolean(agent.connected),
    }
    if (withToken && enabled && web.url) summary.url = web.url
    return summary
  }

  _agentUnread(agent) {
    const roomId = agent.subscribedRoomId
    if (!roomId) return null
    const member = this.domain.findMemberByAgent(roomId, agent.agentId)
    if (!member) return null
    return this.domain.unread({ roomId, memberId: member.id })
  }

  _agentWatermark(agent) {
    const roomId = agent.subscribedRoomId
    if (!roomId) return null
    const member = this.domain.findMemberByAgent(roomId, agent.agentId)
    if (!member) return null
    const scopeKey = roomScope(roomId)
    return {
      scope: scopeKey,
      seq: this.domain.cursor(scopeKey, member.id),
      latestSeq: this.domain.latestRoomSeq(roomId),
    }
  }

  _roomSummary(room) {
    return {
      id: room.id,
      kind: room.kind,
      kindLabel: kindLabel(room.kind),
      title: room.title,
      status: room.status,
      requirementId: room.requirementId ?? null,
      createdAt: room.createdAt,
      closedAt: room.closedAt ?? null,
      memberCount: this.domain.getMembers(room.id).length,
    }
  }

  _memberSummary(member) {
    return {
      id: member.id,
      roomId: member.roomId,
      role: member.role,
      displayName: member.displayName,
      agentId: member.agentId ?? null,
      joinedAt: member.joinedAt,
    }
  }

  _resolveAgentRef(ref) {
    if (ref == null) return null
    const text = String(ref).trim()
    if (!text) return null
    if (this.agents.has(text)) return this.agents.get(text)
    for (const agent of this.agents.values()) {
      if (agent.name === text) return agent
    }
    const lowered = text.toLowerCase()
    for (const agent of this.agents.values()) {
      if (agent.name.toLowerCase() === lowered) return agent
    }
    const prefixed = `a_${sanitizeAgentId(text)}`
    return this.agents.get(prefixed) ?? null
  }
}

export function createHub(options = {}) {
  return new Hub(options)
}

// ===========================================================================
// 直接运行：node hub/server.mjs（CLI 的 daemon 模式也用这个入口）
// ===========================================================================

const thisFile = fileURLToPath(import.meta.url)
const isMain = process.argv[1] && path.resolve(process.argv[1]) === path.resolve(thisFile)

if (isMain) {
  const homeDir = defaultHomeDir()
  const socketPath = defaultSocketPath(homeDir)
  const hub = new Hub({ homeDir, socketPath })
  let shuttingDown = false
  const shutdown = async (signal) => {
    if (shuttingDown) return
    shuttingDown = true
    try {
      await hub.stop({ reason: signal })
    } finally {
      process.exit(0)
    }
  }
  process.on('SIGTERM', () => void shutdown('SIGTERM'))
  process.on('SIGINT', () => void shutdown('SIGINT'))
  process.on('uncaughtException', (error) => {
    hub.log('uncaught-exception', { error: String(error?.stack ?? error) })
  })
  hub
    .start()
    .then(() => {
      process.stdout.write(`[hub] listening on ${socketPath} (home=${homeDir}, pid=${process.pid})\n`)
    })
    .catch((error) => {
      process.stderr.write(`[hub] 启动失败：${String(error?.message ?? error)}\n`)
      if (error?.code) process.stderr.write(`[hub] code=${error.code}\n`)
      if (error?.hint) process.stderr.write(`[hub] 提示：${error.hint}\n`)
      if (!error?.hint) process.stderr.write(`${String(error?.stack ?? '')}\n`)
      process.exit(2)
    })
}
