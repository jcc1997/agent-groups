// 模块：delivery。推送 / 订阅：agent 同一时刻只专注一个房间，房间消息按窗口攒批。
//
// M1 只定接口与队列形状；M2 打通了 notify → flush → hub 投递。M3 在这里补：
//   - 订阅状态机（subscriptions 表，一个 agent 一条）：进入时按未读判定
//     catchingUp / pushing，切房间 epoch+1 并记录 previous，leave 切回；
//   - 投递窗口（默认 1000ms）与单批上限（20 条），flushDue 只放当前房间、
//     当前 epoch、pushing 态的批次；未到期 / 未追平 / 旧 epoch 的批次留在队列；
//   - flushDue 顺带按水位剪掉已经被 read 过的消息，避免追平后重复推送。
//
// 通知对象由 rooms 模块计算（房间层全员除作者；线程 followers 除作者），
// delivery 只负责把 watcher 过滤成「有 agentId 的成员」，按（成员 × 房间 × 线程）攒批。
// 没有注 store 时退化成 M1/M2 的内存队列：notify / flush 照旧，订阅接口会明确报错。

import { randomUUID } from 'node:crypto'
import type { Id, Message, Subscription, SubscriptionState, Timestamp } from '../../platform/contracts.ts'
import type { Store } from '../../platform/store.ts'
import { roomScope, threadScope, type Rooms } from '../rooms/index.ts'

export const MODULE_NAME = 'delivery'

export type DeliveryMode = 'steer' | 'followup'

/** 没有运行时状态可用时的默认投递语义；M3 会按 agent 状态选 steer。 */
export const DEFAULT_DELIVERY_MODE: DeliveryMode = 'followup'

/** 投递窗口：最后一条消息入队后至少安静这么久才发（docs/td-runtime.md §3）。 */
export const DEFAULT_WINDOW_MS = 1000

/** 单批上限（docs/td-runtime.md §3）。超出拆批，不丢消息。 */
export const DEFAULT_BATCH_LIMIT = 20

/**
 * 一个待投递批次：同一成员的同一时间线（房间层或某条线程）合并成一批。
 * `messageIds` 按入队顺序排列，正文由渲染层现取。
 * `epoch` 是入队时该 agent 订阅的代数；flushDue 只放与当前订阅一致的批次。
 */
export interface DeliveryBatch {
  id: Id
  agentId: Id
  memberId: Id
  roomId: Id
  threadRootId?: Id
  messageIds: Id[]
  mode: DeliveryMode
  createdAt: Timestamp
  epoch: number | null
}

export interface DeliveryOptions {
  rooms: Rooms
  /** 订阅状态落 subscriptions 表；不传时订阅接口不可用（M1/M2 内存队列照旧）。 */
  store?: Store
  now?: () => Timestamp
  /** 固定模式，或按 agent 动态决定（M3：running → steer，idle → followup）。 */
  mode?: DeliveryMode | ((agentId: Id) => DeliveryMode)
  /** 投递窗口毫秒数；默认 DEFAULT_WINDOW_MS，0 表示不等待。 */
  windowMs?: number
}

export interface ConversationLock {
  agentId: Id
  roomId: Id
  reason: string
  lockedAt: Timestamp
}

export class DeliveryLockError extends Error {
  readonly code: 'LOCKED' | 'LOCK_FORBIDDEN'
  constructor(code: 'LOCKED' | 'LOCK_FORBIDDEN', message: string) {
    super(message)
    this.name = 'DeliveryLockError'
    this.code = code
  }
  toPayload(): { ok: false; error: { code: string; message: string; retryable: boolean } } {
    return { ok: false, error: { code: this.code, message: this.message, retryable: false } }
  }
}

/** 加锁由触发的业务流程直接完成（例如 leader 提交验收），不对外暴露给 agent。 */
export interface LockInput {
  agentId: Id
  roomId: Id
  reason: string
}

export interface UnlockInput {
  /** 解锁只跟在boss的动作后面（例如前端验收卡片裁决）。 */
  agentId: Id
  actor: 'boss' | 'system'
}

export interface SubscribeInput {
  agentId: Id
  /** members.id，必须属于 roomId 且绑定到 agentId。 */
  memberId: Id
  roomId: Id
}

/** leave 的切换结果：hub 据此决定把 connector 挂到哪个房间。 */
export interface LeaveResult {
  /** 是否原本有订阅；没有订阅时幂等返回 false。 */
  found: boolean
  /** 是否切回了 previous 房间；false 表示没有 previous，订阅已删除。 */
  switchedBack: boolean
  /** 切换后的订阅；删除时为 null。 */
  subscription: Subscription | null
  /** 从哪个房间退出（用于 hub 清理旧 connector）。 */
  fromRoomId?: Id
  fromMemberId?: Id
}

export interface Delivery {
  /** 把一条已落库消息按通知对象入队；没有 agentId 的成员（boss）不入队。 */
  notify(roomId: Id, message: Message): void
  /**
   * 取到期批次：只放「订阅 pushing + 当前房间/成员 + epoch 一致 + 窗口到期」的批次；
   * 单批最多 20 条，超出拆成多批。未到期 / 未追平 / 旧 epoch 的留在队列。
   */
  flushDue(nowMs?: number): DeliveryBatch[]
  /** 立即取全部待投递批次并清空队列（M2 兼容；不做窗口与订阅过滤）。 */
  flush(): DeliveryBatch[]
  /** 某 agent 的待投递消息条数（所有 epoch，用于观测积压）。 */
  pendingFor(agentId: Id): number
  /** 待投递的消息条数（不是批次条数）。 */
  pendingCount(): number
  /** 丢弃不再可能投递的批次（无订阅 / 房间不符 / 旧 epoch）；返回丢弃的消息条数。 */
  discardStale(agentId?: Id): number
  clear(): void

  /** 进入房间：upsert 唯一订阅；切房间 epoch+1 并记录 previous。 */
  subscribe(input: SubscribeInput): Subscription
  /** 当前订阅；没有订阅返回 null。 */
  current(agentId: Id): Subscription | null
  /** 退出当前房间：有 previous 就切回（epoch+1），否则删除订阅。 */
  leave(agentId: Id): LeaveResult
  /** 追平完成：catchingUp → pushing；没有订阅返回 null。 */
  markCaughtUp(agentId: Id): Subscription | null

  /** 锁住 agent 的对话流：只能留在这个房间，切走会被拒绝。 */
  lock(input: LockInput): ConversationLock
  /** 解锁：只有 boss 能解（前端验收卡片裁决即 boss 动作）。 */
  unlock(input: UnlockInput): { unlocked: boolean; lock: ConversationLock | null }
  /** 当前锁状态。 */
  lockState(agentId: Id): ConversationLock | null
}

interface PendingBatch {
  agentId: Id
  memberId: Id
  roomId: Id
  threadRootId?: Id
  messageIds: Id[]
  /** 入队时该 agent 的订阅代数；没有订阅为 null（这种批次 flushDue 永远不放）。 */
  epoch: number | null
  /** 最后一条消息入队的毫秒时间；窗口从这里重新计时。 */
  lastEnqueuedAtMs: number
}

interface SubscriptionRow {
  agent_id: string
  member_id: string
  room_id: string
  state: string
  previous_room_id: string | null
  previous_member_id: string | null
  epoch: number
  entered_at: string
  updated_at: string
  notice_flushed_at: string | null
  lock_room_id: string | null
  lock_reason: string | null
  lock_unlock_role: string | null
  lock_actor: string | null
  locked_at: string | null
}

function subscriptionFromRow(row: SubscriptionRow): Subscription {
  const state: SubscriptionState =
    row.state === 'catchingUp' || row.state === 'pushing' ? row.state : 'idle'
  return {
    agentId: row.agent_id,
    memberId: row.member_id,
    roomId: row.room_id,
    state,
    previousRoomId: row.previous_room_id ?? undefined,
    previousMemberId: row.previous_member_id ?? undefined,
    epoch: Number(row.epoch ?? 0),
    enteredAt: row.entered_at,
    updatedAt: row.updated_at,
    noticeFlushedAt: row.notice_flushed_at ?? undefined,
  }
}

function requireId(value: unknown, label: string): Id {
  if (typeof value !== 'string' || value.trim().length === 0) {
    throw new Error(`[delivery] ${label} 需要非空字符串`)
  }
  return value.trim()
}

function normalizeWindowMs(value: unknown): number {
  if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) return DEFAULT_WINDOW_MS
  return Math.floor(value)
}

export function createDelivery(options: DeliveryOptions): Delivery {
  const { rooms, store } = options
  const now = options.now ?? ((): Timestamp => new Date().toISOString())
  const modeOption = options.mode ?? DEFAULT_DELIVERY_MODE
  const windowMs = normalizeWindowMs(options.windowMs)

  // key = roomId | memberId | 线程根消息（房间层用空串） | epoch，顺序即首次入队顺序。
  const pending = new Map<string, PendingBatch>()

  function batchKey(roomId: Id, memberId: Id, threadRootId: Id | undefined, epoch: number | null): string {
    return `${roomId}|${memberId}|${threadRootId ?? ''}|${epoch ?? 'none'}`
  }

  function resolveMode(agentId: Id): DeliveryMode {
    const mode = typeof modeOption === 'function' ? modeOption(agentId) : modeOption
    return mode === 'steer' ? 'steer' : 'followup'
  }

  function requireStore(): Store {
    if (!store) {
      throw new Error('[delivery] 订阅状态需要 store：createDelivery({ rooms, store })')
    }
    return store
  }

  /**
   * 内部读取订阅：没有 store 时返回 null，让 M1/M2 的内存队列照常工作。
   * 公共 current() 则要求 store，避免 hub 漏接线时静默拿到 null。
   */
  function subscriptionOf(agentId: Id): Subscription | null {
    if (!store) return null
    const row = store.db.prepare('SELECT * FROM subscriptions WHERE agent_id = ?').get(agentId) as unknown as
      | SubscriptionRow
      | undefined
    return row ? subscriptionFromRow(row) : null
  }

  function lockOf(subscription: Subscription | null): ConversationLock | null {
    if (!store || !subscription) return null
    const row = store.db.prepare('SELECT * FROM subscriptions WHERE agent_id = ?').get(subscription.agentId) as unknown as SubscriptionRow | undefined
    if (!row || !row.lock_room_id) return null
    return {
      agentId: row.agent_id,
      roomId: row.lock_room_id,
      reason: row.lock_reason ?? '',
      lockedAt: row.locked_at ?? row.updated_at,
    }
  }

  function clockMs(): number {
    const parsed = Date.parse(now())
    return Number.isFinite(parsed) ? parsed : Date.now()
  }

  // -------------------------------------------------------------------------
  // 订阅状态机
  // -------------------------------------------------------------------------

  function subscribe(input: SubscribeInput): Subscription {
    const db = requireStore().db
    const agentId = requireId(input?.agentId, 'subscribe.agentId')
    const memberId = requireId(input?.memberId, 'subscribe.memberId')
    const roomId = requireId(input?.roomId, 'subscribe.roomId')

    if (!rooms.getRoom(roomId)) throw new Error(`[delivery] 房间不存在：${roomId}`)
    const member = rooms.getMemberInRoom(roomId, memberId)
    if (!member) throw new Error(`[delivery] 成员 ${memberId} 不在房间 ${roomId} 里`)
    if (member.agentId !== agentId) {
      throw new Error(`[delivery] 成员 ${memberId} 不属于 agent ${agentId}`)
    }

    const existing = subscriptionOf(agentId)
    const lock = lockOf(existing)
    if (lock && lock.roomId !== roomId) {
      throw new DeliveryLockError(
        'LOCKED',
        `对话流已锁定：只能在房间 ${lock.roomId} 内活动（${lock.reason}）`,
      )
    }
    const sameRoom = existing !== null && existing.roomId === roomId && existing.memberId === memberId
    const at = now()
    const latest = rooms.latestSeq(roomScope(roomId))
    const cursor = rooms.getCursor(roomScope(roomId), memberId)
    const state: SubscriptionState = cursor >= latest ? 'pushing' : 'catchingUp'
    const epoch = existing === null ? 0 : sameRoom ? existing.epoch : existing.epoch + 1
    const previousRoomId = sameRoom ? existing?.previousRoomId : existing?.roomId
    const previousMemberId = sameRoom ? existing?.previousMemberId : existing?.memberId
    const enteredAt = sameRoom && existing ? existing.enteredAt : at

    db.prepare(
      `INSERT INTO subscriptions
         (agent_id, member_id, room_id, state, previous_room_id, previous_member_id, epoch, entered_at, updated_at, notice_flushed_at)
       VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)
       ON CONFLICT(agent_id) DO UPDATE SET
         member_id = excluded.member_id,
         room_id = excluded.room_id,
         state = excluded.state,
         previous_room_id = excluded.previous_room_id,
         previous_member_id = excluded.previous_member_id,
         epoch = excluded.epoch,
         entered_at = excluded.entered_at,
         updated_at = excluded.updated_at,
         notice_flushed_at = excluded.notice_flushed_at`,
    ).run(
      agentId,
      memberId,
      roomId,
      state,
      previousRoomId ?? null,
      previousMemberId ?? null,
      epoch,
      enteredAt,
      at,
    )

    const saved = subscriptionOf(agentId)
    if (!saved) throw new Error(`[delivery] 订阅写入失败：${agentId}`)
    return saved
  }

  function current(agentId: Id): Subscription | null {
    requireStore()
    return subscriptionOf(requireId(agentId, 'current.agentId'))
  }

  function leave(agentId: Id): LeaveResult {
    const db = requireStore().db
    const id = requireId(agentId, 'leave.agentId')
    const existing = subscriptionOf(id)
    if (!existing) return { found: false, switchedBack: false, subscription: null }
    const lock = lockOf(existing)
    if (lock) {
      throw new DeliveryLockError('LOCKED', `对话流已锁定，不能离开房间 ${lock.roomId}（${lock.reason}）`)
    }

    const fromRoomId = existing.roomId
    const fromMemberId = existing.memberId
    if (!existing.previousRoomId || !existing.previousMemberId) {
      db.prepare('DELETE FROM subscriptions WHERE agent_id = ?').run(id)
      return { found: true, switchedBack: false, subscription: null, fromRoomId, fromMemberId }
    }

    const roomId = existing.previousRoomId
    const memberId = existing.previousMemberId
    const at = now()
    const latest = rooms.latestSeq(roomScope(roomId))
    const cursor = rooms.getCursor(roomScope(roomId), memberId)
    const state: SubscriptionState = cursor >= latest ? 'pushing' : 'catchingUp'
    // 切回后清掉 previous：一次 leave 只回退一层，再 leave 就是退出，不会来回弹。
    db.prepare(
      `UPDATE subscriptions
         SET member_id = ?, room_id = ?, state = ?, previous_room_id = NULL, previous_member_id = NULL,
             epoch = ?, entered_at = ?, updated_at = ?
       WHERE agent_id = ?`,
    ).run(memberId, roomId, state, existing.epoch + 1, at, at, id)

    return {
      found: true,
      switchedBack: true,
      subscription: subscriptionOf(id),
      fromRoomId,
      fromMemberId,
    }
  }

  function markCaughtUp(agentId: Id): Subscription | null {
    const db = requireStore().db
    const id = requireId(agentId, 'markCaughtUp.agentId')
    const existing = subscriptionOf(id)
    if (!existing) return null
    if (existing.state !== 'catchingUp') return existing
    db.prepare("UPDATE subscriptions SET state = 'pushing', updated_at = ? WHERE agent_id = ?").run(now(), id)
    return subscriptionOf(id)
  }

  function lockState(agentId: Id): ConversationLock | null {
    requireStore()
    return lockOf(subscriptionOf(requireId(agentId, 'lockState.agentId')))
  }

  function lock(input: LockInput): ConversationLock {
    const id = requireId(input?.agentId, 'lock.agentId')
    const roomId = requireId(input?.roomId, 'lock.roomId')
    const db = requireStore().db
    const existing = subscriptionOf(id)
    if (!existing) throw new DeliveryLockError('LOCKED', `agent ${id} 没有活跃订阅，无法锁定对话流`)
    if (existing.roomId !== roomId) {
      throw new DeliveryLockError('LOCKED', `agent ${id} 当前不在房间 ${roomId}，无法锁定`)
    }
    const at = now()
    db.prepare(
      `UPDATE subscriptions
         SET lock_room_id = ?, lock_reason = ?, lock_unlock_role = ?, lock_actor = ?, locked_at = ?, updated_at = ?
       WHERE agent_id = ?`,
    ).run(roomId, String(input.reason ?? ''), 'boss', 'platform', at, at, id)
    const saved = lockOf(subscriptionOf(id))
    if (!saved) throw new DeliveryLockError('LOCKED', `对话流锁写入失败：${id}`)
    return saved
  }

  function unlock(input: UnlockInput): { unlocked: boolean; lock: ConversationLock | null } {
    const id = requireId(input?.agentId, 'unlock.agentId')
    if (input.actor !== 'boss') {
      throw new DeliveryLockError('LOCK_FORBIDDEN', '只有boss能解除对话流锁')
    }
    const db = requireStore().db
    const before = lockOf(subscriptionOf(id))
    if (!before) return { unlocked: false, lock: null }
    const at = now()
    db.prepare(
      `UPDATE subscriptions
         SET lock_room_id = NULL, lock_reason = NULL, lock_unlock_role = NULL, lock_actor = NULL, locked_at = NULL, updated_at = ?
       WHERE agent_id = ?`,
    ).run(at, id)
    return { unlocked: true, lock: before }
  }

  // -------------------------------------------------------------------------
  // 入队 / 批次
  // -------------------------------------------------------------------------

  function notify(roomId: Id, message: Message): void {
    if (!message || typeof message.id !== 'string' || message.id.length === 0) {
      throw new Error('[delivery] notify 需要一条已落库的消息')
    }
    if (message.roomId !== roomId) {
      throw new Error(`[delivery] 消息 ${message.id} 不属于房间 ${roomId}`)
    }

    const at = clockMs()
    for (const memberId of rooms.computeWatchers(roomId, message.id)) {
      const member = rooms.getMember(memberId)
      // boss / 无会话成员没有 connector，不投递（docs/td-runtime.md D9）。
      if (!member?.agentId) continue
      const epoch = subscriptionOf(member.agentId)?.epoch ?? null
      const key = batchKey(roomId, memberId, message.threadRootId, epoch)
      let batch = pending.get(key)
      if (!batch) {
        batch = {
          agentId: member.agentId,
          memberId,
          roomId,
          threadRootId: message.threadRootId,
          messageIds: [],
          epoch,
          lastEnqueuedAtMs: at,
        }
        pending.set(key, batch)
      }
      if (!batch.messageIds.includes(message.id)) {
        batch.messageIds.push(message.id)
        // 只有过滤通过的新消息才重置窗口计时（docs/td-runtime.md §3）。
        batch.lastEnqueuedAtMs = at
      }
    }
  }

  function makeBatches(queued: PendingBatch, messageIds: Id[], createdAt: Timestamp): DeliveryBatch[] {
    const batches: DeliveryBatch[] = []
    for (let start = 0; start < messageIds.length; start += DEFAULT_BATCH_LIMIT) {
      batches.push({
        id: `dlv_${randomUUID()}`,
        agentId: queued.agentId,
        memberId: queued.memberId,
        roomId: queued.roomId,
        threadRootId: queued.threadRootId,
        messageIds: messageIds.slice(start, start + DEFAULT_BATCH_LIMIT),
        mode: resolveMode(queued.agentId),
        createdAt,
        epoch: queued.epoch,
      })
    }
    return batches
  }

  function flush(): DeliveryBatch[] {
    const createdAt = now()
    const batches: DeliveryBatch[] = []
    for (const queued of pending.values()) {
      if (queued.messageIds.length === 0) continue
      batches.push(...makeBatches(queued, queued.messageIds, createdAt))
    }
    pending.clear()
    return batches
  }

  /** 消息是否已经被该成员读掉（追平后不该再推一遍）。 */
  function alreadyRead(queued: PendingBatch, messageId: Id): boolean {
    const message = rooms.getMessage(messageId)
    if (!message) return true
    if (queued.threadRootId) {
      const thread = rooms.getThreadByRoot(queued.threadRootId)
      if (!thread) return true
      return message.seq <= rooms.getCursor(threadScope(thread.id), queued.memberId)
    }
    return message.seq <= rooms.getCursor(roomScope(queued.roomId), queued.memberId)
  }

  function flushDue(nowMs?: number): DeliveryBatch[] {
    const at = typeof nowMs === 'number' && Number.isFinite(nowMs) ? nowMs : clockMs()
    const createdAt = now()
    const batches: DeliveryBatch[] = []

    // 边遍历边删是 Map 支持的；删掉的都是已经取出或确定不会再投的批次。
    for (const [key, queued] of pending) {
      if (queued.messageIds.length === 0) {
        pending.delete(key)
        continue
      }
      const subscription = subscriptionOf(queued.agentId)
      // 单订阅：只有当前房间、当前成员、当前代、追平完成的批次才允许投递。
      if (!subscription || subscription.state !== 'pushing') continue
      if (subscription.roomId !== queued.roomId || subscription.memberId !== queued.memberId) continue
      if (queued.epoch === null || queued.epoch !== subscription.epoch) continue
      // 窗口：最后一条消息入队后还没安静够 windowMs，继续等。
      if (at - queued.lastEnqueuedAtMs < windowMs) continue

      // 追平期间 read 过的消息不再推：水位已经越过它们。
      const unread = queued.messageIds.filter((messageId) => !alreadyRead(queued, messageId))
      if (unread.length === 0) {
        pending.delete(key)
        continue
      }
      batches.push(...makeBatches(queued, unread, createdAt))
      pending.delete(key)
    }

    return batches
  }

  function pendingFor(agentId: Id): number {
    let count = 0
    for (const batch of pending.values()) {
      if (batch.agentId === agentId) count += batch.messageIds.length
    }
    return count
  }

  function pendingCount(): number {
    let count = 0
    for (const batch of pending.values()) count += batch.messageIds.length
    return count
  }

  function discardStale(agentId?: Id): number {
    const only = agentId == null ? null : requireId(agentId, 'discardStale.agentId')
    let dropped = 0
    for (const [key, queued] of pending) {
      if (only !== null && queued.agentId !== only) continue
      const subscription = subscriptionOf(queued.agentId)
      const stale =
        !subscription ||
        subscription.roomId !== queued.roomId ||
        subscription.memberId !== queued.memberId ||
        queued.epoch === null ||
        queued.epoch !== subscription.epoch
      if (!stale) continue
      dropped += queued.messageIds.length
      pending.delete(key)
    }
    return dropped
  }

  function clear(): void {
    pending.clear()
  }

  return {
    notify,
    flushDue,
    flush,
    pendingFor,
    pendingCount,
    discardStale,
    clear,
    subscribe,
    current,
    leave,
    markCaughtUp,
    lock,
    unlock,
    lockState,
  }
}
