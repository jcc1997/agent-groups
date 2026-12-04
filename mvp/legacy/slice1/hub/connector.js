/**
 * hub/connector.js — slice-1 connector：每个（成员 × 房间）一个，常驻只存索引。
 *
 * 规则（docs/slice-1.md「connector 规则」+ docs/td-runtime.md §3）：
 *   - 过滤：房间层全收；线程只收 thread.followers。作者自己不收（作者游标自动推进）。
 *   - 窗口 1000ms：只有过滤通过的消息才重置窗口计时。
 *   - 单批上限 20 条；一批只取一条时间线（房间层或某条线程），积压条数随批带提示。
 *   - 追平前不推：订阅时未读 > 0 → catchingUp，agent 自己 room_read 读平后转 pushing。
 *   - 信封渲染成固定骨架的纯文本，交给 delivery 层（server）投给 driver。
 *
 * 本模块不碰 socket / 进程；投递动作由注入的 sink 完成。
 */

import { kindLabel, roomScope, threadScope } from './room-domain.js'

export const DEFAULT_CONNECTOR_CONFIG = Object.freeze({
  windowMs: 1000,
  batchLimit: 20,
  leaseMs: 30_000,
})

export function formatHHmm(ts) {
  const date = new Date(ts)
  const hh = String(date.getHours()).padStart(2, '0')
  const mm = String(date.getMinutes()).padStart(2, '0')
  return `${hh}:${mm}`
}

/**
 * 渲染投递信封（固定骨架）：
 *   房间标题/类型、你的身份、位置与消息列表（#seq · 时间 · 作者）、回复指引。
 */
export function renderEnvelope({ room, member, scope, thread = null, rootMessage = null, messages, overflow = 0, latestSeq = 0 }) {
  const lines = []
  lines.push(`[房间 ${room.title} · ${kindLabel(room.kind)}]`)
  lines.push(`你是 ${member.displayName}（${member.role}）`)
  lines.push('')

  const first = messages.length > 0 ? messages[0].seq : 0
  const last = messages.length > 0 ? messages[messages.length - 1].seq : 0
  const isThread = scope.type === 'thread'

  if (isThread) {
    const rootSeq = rootMessage?.seq
    const rootPart = rootSeq != null ? `${thread.rootMessageId}，即房间层 #${rootSeq}` : String(thread.rootMessageId)
    lines.push(`线程消息（根消息 ${rootPart}；线程内第 ${first} 至 ${last} 条；线程最新 #${latestSeq}）：`)
  } else {
    lines.push(`新消息 ${messages.length} 条（房间层第 ${first} 至 ${last} 条；房间最新 #${latestSeq}）：`)
  }

  for (const message of messages) {
    const mentionMark = message.mentionedMe ? ' · @你' : ''
    lines.push(`#${message.seq} · ${formatHHmm(message.ts)} · ${message.author}${mentionMark}`)
    lines.push(message.text)
    lines.push('')
  }

  if (overflow > 0) {
    lines.push(`（本批已到 ${messages.length} 条上限，另有 ${overflow} 条积压；先回完再 room_read 继续读。）`)
  }
  if (isThread) {
    lines.push(`回复用 thread_say（rootMessageId="${thread.rootMessageId}"）；发言前须读完本线程。`)
  } else {
    lines.push('回复用 room_say；发言前须读完房间层时间线。')
  }
  if (messages.length > 0 && !messages.some((message) => message.mentionedMe)) {
    lines.push('本批没有 @ 你：不需要回就在 room_read 后结束本回合，不要为每条消息都发一条。')
  }
  return lines.join('\n')
}

/**
 * 单个 connector：成员 × 房间。
 * pending 只存索引 {messageId, seq, scopeKey, scopeType, threadId, rootMessageId, ts}，
 * 不存消息正文；正文由房间域在投递时现取。
 */
export class Connector {
  constructor({ roomId, memberId, agentId = null, config = DEFAULT_CONNECTOR_CONFIG, now = () => Date.now(), cursorOf, latestOf } = {}) {
    this.roomId = roomId
    this.memberId = memberId
    this.agentId = agentId
    this.config = { ...DEFAULT_CONNECTOR_CONFIG, ...config }
    this.now = now
    this.cursorOf = cursorOf ?? (() => 0)
    this.latestOf = latestOf ?? (() => 0)
    this.state = 'idle' // idle | catchingUp | pushing
    this.pending = []
    this.inFlight = null
    this.subscribed = false
    this.closed = false
    this.lastOfferTs = 0
    this.forceDue = false
    this.batchCounter = 0
  }

  // ---- 订阅 / 状态 --------------------------------------------------------

  subscribe({ unread = 0 } = {}) {
    this.subscribed = true
    this.state = unread > 0 ? 'catchingUp' : 'pushing'
    this.lastOfferTs = this.now()
    this.forceDue = false
    this.prune()
    return { state: this.state, unread }
  }

  unsubscribe() {
    this.subscribed = false
    this.state = 'idle'
    if (this.inFlight) this.inFlight = null
  }

  close() {
    this.closed = true
    this.subscribed = false
    this.state = 'idle'
    this.pending = []
    this.inFlight = null
  }

  /**
   * 重启恢复：用持久化的未确认通知（notices）重建 pending。
   * 这不是「新订阅」，所以不按未读 > 0 进 catchingUp；直接 pushing 并把窗口置为到期，
   * 让重启前没投出去的批次继续投（连接器窗口/租约本来就不落库，重启重算）。
   */
  restore({ entries = [], unread = 0 } = {}) {
    this.closed = false
    this.subscribed = true
    this.state = 'pushing'
    this.inFlight = null
    const seen = new Set()
    this.pending = []
    for (const entry of entries) {
      if (!entry || seen.has(entry.messageId)) continue
      seen.add(entry.messageId)
      this.pending.push(entry)
    }
    this.pending.sort((a, b) => a.ts - b.ts || a.seq - b.seq)
    this.prune()
    this.lastOfferTs = this.now()
    this.forceDue = true
    return { state: this.state, unread, pending: this.pending.length }
  }

  noteUnread(unread) {
    if (!this.subscribed) return
    this.state = unread > 0 ? 'catchingUp' : 'pushing'
  }

  noteRead({ scopeKey, throughSeq }) {
    this.pending = this.pending.filter((entry) => !(entry.scopeKey === scopeKey && entry.seq <= throughSeq))
    this.lastOfferTs = this.now()
  }

  markForceDue() {
    this.forceDue = true
  }

  // ---- 索引 ---------------------------------------------------------------

  offer(entry) {
    if (this.closed) return
    this.pending.push(entry)
    this.lastOfferTs = this.now()
    this.forceDue = false
  }

  prune() {
    if (this.pending.length === 0) return
    this.pending = this.pending.filter((entry) => entry.seq > this.cursorOf(entry.scopeKey))
  }

  pendingCount() {
    return this.pending.length
  }

  canPush() {
    return this.subscribed && !this.closed && this.state === 'pushing' && this.pending.length > 0
  }

  /**
   * 取一个到期批次；返回 null 表示现在不该推。
   * 一批只取一条时间线；throughSeq 是该时间线的最后一条。
   */
  due(now = this.now()) {
    if (!this.canPush()) return null
    this.prune()
    if (!this.canPush()) return null
    if (this.inFlight) {
      if (now - this.inFlight.at < this.config.leaseMs) return null
      this.inFlight = null
    }
    if (!this.forceDue && now - this.lastOfferTs < this.config.windowMs) return null

    const scopeKey = this.pending[0].scopeKey
    const picked = []
    for (const entry of this.pending) {
      if (entry.scopeKey !== scopeKey) continue
      picked.push(entry)
      if (picked.length >= this.config.batchLimit) break
    }
    const throughSeq = picked[picked.length - 1].seq
    const batch = {
      batchId: `b${++this.batchCounter}`,
      roomId: this.roomId,
      memberId: this.memberId,
      agentId: this.agentId,
      scopeKey,
      scopeType: picked[0].scopeType,
      threadId: picked[0].threadId,
      rootMessageId: picked[0].rootMessageId,
      entries: picked,
      firstSeq: picked[0].seq,
      throughSeq,
      overflow: this.pending.length - picked.length,
      issuedAt: now,
    }
    this.inFlight = { batchId: batch.batchId, at: now, scopeKey, throughSeq }
    return batch
  }

  markDelivered(now = this.now()) {
    const inFlight = this.inFlight
    if (!inFlight) return
    this.pending = this.pending.filter(
      (entry) => !(entry.scopeKey === inFlight.scopeKey && entry.seq <= inFlight.throughSeq),
    )
    this.inFlight = null
    this.lastOfferTs = now
    this.forceDue = false
  }

  release(now = this.now()) {
    this.inFlight = null
    // 投递失败：水位不动，1 个窗口后重试。
    this.lastOfferTs = now
  }
}

function connectorKey(roomId, memberId) {
  return `${roomId}|${memberId}`
}

/**
 * ConnectorManager：按（成员 × 房间）建 connector，吃房间域事件、产出到期批次。
 * sink(payload) 返回 Promise<{ok:true}|{ok:false}>；ok 才推进水位。
 */
export class ConnectorManager {
  constructor({ domain, now = () => Date.now(), config = {}, deliveryModes = null } = {}) {
    this.domain = domain
    this.now = now
    this.config = { ...DEFAULT_CONNECTOR_CONFIG, ...config }
    this.deliveryModes = deliveryModes // 可选：({agentId}) => 'steer'|'followup'
    this.connectors = new Map()
    this.byRoom = new Map()
    this.byAgent = new Map()
    this.activeByAgent = new Map()
    this.unsubscribeFns = []
    this._wire()
  }

  _wire() {
    this.unsubscribeFns.push(
      this.domain.on('member.added', ({ member }) => this.attachMember(member)),
      this.domain.on('message', (payload) => this.onMessage(payload)),
      this.domain.on('read', (payload) => this.onRead(payload)),
      this.domain.on('room.closed', ({ room }) => this.onRoomClosed(room)),
    )
  }

  dispose() {
    for (const off of this.unsubscribeFns) off()
    this.unsubscribeFns = []
  }

  attachMember(member) {
    if (!member || !member.agentId) return null
    const key = connectorKey(member.roomId, member.id)
    if (this.connectors.has(key)) return this.connectors.get(key)
    const connector = new Connector({
      roomId: member.roomId,
      memberId: member.id,
      agentId: member.agentId,
      config: this.config,
      now: this.now,
      cursorOf: (scopeKey) => this.domain.cursor(scopeKey, member.id),
      latestOf: (scopeKey) => this.domain.latestForScope(scopeKey),
    })
    this.connectors.set(key, connector)
    if (!this.byRoom.has(member.roomId)) this.byRoom.set(member.roomId, new Set())
    this.byRoom.get(member.roomId).add(connector)
    if (!this.byAgent.has(member.agentId)) this.byAgent.set(member.agentId, new Set())
    this.byAgent.get(member.agentId).add(connector)
    return connector
  }

  connectorFor(roomId, memberId) {
    return this.connectors.get(connectorKey(roomId, memberId)) ?? null
  }

  connectorsOfRoom(roomId) {
    return [...(this.byRoom.get(roomId) ?? [])]
  }

  activeConnector(agentId) {
    return this.activeByAgent.get(agentId) ?? null
  }

  /** 订阅：同一 agent 同时只有一个活跃 connector。返回 {state, unread}。 */
  subscribe(roomId, memberId) {
    const connector = this.connectorFor(roomId, memberId)
    if (!connector) return { ok: false, code: 'NO_CONNECTOR', message: `成员 ${memberId} 没有 connector（不是 agent）` }
    const previous = this.activeByAgent.get(connector.agentId)
    if (previous && previous !== connector) previous.unsubscribe()
    const unread = this.domain.unread({ roomId, memberId })
    const state = connector.subscribe({ unread })
    this.activeByAgent.set(connector.agentId, connector)
    return { ok: true, connector, state: state.state, unread }
  }

  /**
   * 重启恢复订阅：pending 来自持久化 notices，状态直接 pushing。
   * 同一 agent 同时只有一个活跃 connector（与 subscribe 一致）。
   */
  restore(roomId, memberId, { entries = [], unread = 0 } = {}) {
    const connector = this.connectorFor(roomId, memberId)
    if (!connector) return { ok: false, code: 'NO_CONNECTOR', message: `成员 ${memberId} 没有 connector（不是 agent）` }
    const previous = this.activeByAgent.get(connector.agentId)
    if (previous && previous !== connector) previous.unsubscribe()
    const result = connector.restore({ entries, unread })
    this.activeByAgent.set(connector.agentId, connector)
    return { ok: true, connector, state: result.state, unread, pending: result.pending }
  }

  unsubscribe(roomId, memberId) {
    const connector = this.connectorFor(roomId, memberId)
    if (!connector) return { ok: false, code: 'NO_CONNECTOR', message: `成员 ${memberId} 没有 connector` }
    connector.unsubscribe()
    if (this.activeByAgent.get(connector.agentId) === connector) this.activeByAgent.delete(connector.agentId)
    return { ok: true }
  }

  onMessage({ room, message, thread }) {
    const connectors = this.byRoom.get(room.id)
    if (!connectors) return
    for (const connector of connectors) {
      if (connector.closed) continue
      if (message.authorId === connector.memberId) {
        // 自己发的消息不投给自己；flushOnSend：立刻结算自己的窗口。
        connector.markForceDue()
        continue
      }
      if (message.threadRootId) {
        if (!thread || !thread.followers.includes(connector.memberId)) continue
        connector.offer({
          messageId: message.id,
          seq: message.seq,
          scopeKey: threadScope(thread.id),
          scopeType: 'thread',
          threadId: thread.id,
          rootMessageId: thread.rootMessageId,
          ts: message.ts,
        })
      } else {
        connector.offer({
          messageId: message.id,
          seq: message.seq,
          scopeKey: roomScope(room.id),
          scopeType: 'room',
          threadId: null,
          rootMessageId: null,
          ts: message.ts,
        })
      }
    }
  }

  onRead({ room, member, scopeKey, throughSeq }) {
    const connector = this.connectorFor(room.id, member.id)
    if (!connector) return
    connector.noteRead({ scopeKey, throughSeq })
    const unread = this.domain.unread({ roomId: room.id, memberId: member.id })
    connector.noteUnread(unread)
  }

  onRoomClosed(room) {
    for (const connector of this.byRoom.get(room.id) ?? []) connector.close()
  }

  /** 把批次解成投递载荷（房间/身份/线程/消息视图 + 渲染好的信封文本）。 */
  buildPayload(batch) {
    const connector = this.connectorFor(batch.roomId, batch.memberId)
    const room = this.domain.getRoom(batch.roomId)
    const member = this.domain.getMember(batch.memberId)
    const thread = batch.scopeType === 'thread' ? this.domain.getThread(batch.threadId) : null
    const rootMessage = thread ? this.domain.getRootMessageOfThread(thread) : null
    const messages = batch.entries
      .map((entry) => this.domain.getMessage(entry.messageId))
      .filter(Boolean)
      .map((message) => this.domain.messageView(message, batch.memberId))
    const latestSeq = this.domain.latestForScope(batch.scopeKey)
    const scope = thread
      ? { type: 'thread', threadId: thread.id, rootMessageId: thread.rootMessageId }
      : { type: 'room', roomId: room.id }
    const text = renderEnvelope({ room, member, scope, thread, rootMessage, messages, overflow: batch.overflow, latestSeq })
    return {
      agentId: batch.agentId,
      memberId: batch.memberId,
      roomId: batch.roomId,
      batch,
      scope,
      text,
      meta: {
        scope: scope.type,
        threadId: scope.threadId ?? null,
        rootMessageId: scope.rootMessageId ?? null,
        count: messages.length,
        firstSeq: batch.firstSeq,
        lastSeq: batch.throughSeq,
        overflow: batch.overflow,
      },
    }
  }

  /**
   * 把所有到期批次交给 sink 投递。
   * sink 返回 {ok:true} 才推进水位；否则水位不动、一个窗口后重试。
   */
  async flush(now = this.now(), sink) {
    const tasks = []
    for (const connector of this.connectors.values()) {
      const batch = connector.due(now)
      if (!batch) continue
      const payload = { ...this.buildPayload(batch), connector }
      tasks.push(
        (async () => {
          let result = null
          try {
            result = await sink(payload)
          } catch (error) {
            result = { ok: false, error: String(error && error.message ? error.message : error) }
          }
          if (result && result.ok) {
            connector.markDelivered(now)
            // 投递成功 = 该时间线水位推进到 throughSeq（TD D5）。
            this.domain.setCursor(batch.scopeKey, connector.memberId, batch.throughSeq)
            return { ok: true, batch }
          }
          connector.release(now)
          return { ok: false, batch, error: result?.error ?? 'deliver failed' }
        })(),
      )
    }
    if (tasks.length === 0) return []
    return Promise.all(tasks)
  }

  snapshot() {
    return [...this.connectors.values()].map((connector) => ({
      roomId: connector.roomId,
      memberId: connector.memberId,
      agentId: connector.agentId,
      state: connector.state,
      subscribed: connector.subscribed,
      pending: connector.pending.length,
    }))
  }
}

export function createConnectorManager(options) {
  return new ConnectorManager(options)
}
