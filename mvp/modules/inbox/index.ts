// 模块：inbox。agent 级通知（notice）：入队、按优先级取待办、合并成一条可投递文本、标记送达。
//
// notice 是独立通道：不进房间消息流、不占房间 seq、不占水位、不算未读
// （docs/design.md 附录 A2、docs/mvp.md M3 用例 4）。
//
// M3 补：pending（优先级降序 + createdAt 升序）、merge（会议中攒着，退出时合并推）、
// markDelivered（批量置 delivered 并写 delivered_at）。push 的 priority 从 M3 起落库。
// 通知何时投递由 hub 判断（会议中攒着），本模块只负责排序与合并，不改状态。

import { randomUUID } from 'node:crypto'
import type { Notice, Id, Timestamp } from '../../platform/contracts.ts'
import type { Store } from '../../platform/store.ts'

export const MODULE_NAME = 'inbox'

export type NoticeStatus = 'pending' | 'delivered'

export interface PushNoticeInput {
  agentId: Id
  /** 事件类型，如 room.invited / room.mentioned / task.assigned / approval.resolved。 */
  kind: string
  /** 结构化载荷，落库为 JSON 字符串。字符串入参按已序列化 JSON 原样保存。 */
  payload?: unknown
  /** 越大越优先；默认 0。 */
  priority?: number
}

export interface NoticeQuery {
  agentId?: Id
  status?: NoticeStatus
  kind?: string
  limit?: number
}

/** merge 的结果：不改变通知状态，只给 hub 一条可投递的合并文本。 */
export interface NoticeMerge {
  count: number
  /** 与 text 行号一一对应的 notice id（已按优先级排序）。 */
  ids: Id[]
  text: string
}

export interface Inbox {
  /** 入队一条通知，返回落库后的 Notice（payload 为 JSON 字符串）。 */
  push(input: PushNoticeInput): Notice
  list(query?: NoticeQuery): Notice[]
  get(noticeId: Id): Notice | null
  count(query?: NoticeQuery): number
  /** 某 agent 的待投递通知：priority 降序，同优先级按 createdAt 升序。 */
  pending(agentId: Id): Notice[]
  /** 把 pending 合并成一条可投递文本；不改状态。 */
  merge(agentId: Id): NoticeMerge
  /** 批量置 delivered 并写 delivered_at；返回实际更新条数（已 delivered 的不重复计数）。 */
  markDelivered(ids: readonly Id[]): number
}

export interface InboxOptions {
  now?: () => Timestamp
}

interface NoticeRow {
  id: string
  agent_id: string
  kind: string
  payload: string
  priority: number | null
  status: string
  created_at: string
  delivered_at: string | null
}

/** 合并文本里正文摘要最多取这么长，避免一屏塞不下。 */
const MAX_SUMMARY_LENGTH = 80

/** 载荷里优先拿来当摘要的字段（按顺序）。 */
const SUMMARY_FIELDS = ['title', 'text', 'summary', 'message', 'detail', 'reason'] as const

function isNonEmptyString(value: unknown): value is string {
  return typeof value === 'string' && value.trim().length > 0
}

function encodePayload(payload: unknown): string {
  if (payload === undefined || payload === null) return '{}'
  if (typeof payload === 'string') {
    // 约定 payload 是 JSON；字符串按原样保存，非法 JSON 直接报错而不是静默吞掉。
    try {
      JSON.parse(payload)
    } catch {
      throw new Error('[inbox] payload 字符串必须是合法 JSON')
    }
    return payload
  }
  return JSON.stringify(payload)
}

function noticeFromRow(row: NoticeRow): Notice {
  return {
    id: row.id,
    agentId: row.agent_id,
    kind: row.kind,
    payload: row.payload,
    priority: Number(row.priority ?? 0),
    status: row.status === 'delivered' ? 'delivered' : 'pending',
    createdAt: row.created_at,
    deliveredAt: row.delivered_at ?? undefined,
  }
}

function clipSummary(text: string): string {
  const flat = text.replace(/\s+/g, ' ').trim()
  if (flat.length <= MAX_SUMMARY_LENGTH) return flat
  return `${flat.slice(0, MAX_SUMMARY_LENGTH)}…`
}

/**
 * 从 payload 里抽一行摘要：优先 title / text / summary 等人类可读字段，
 * 抽不到就退化成紧凑 JSON；空对象返回空串。坏 JSON 按原文用。
 */
function summarizeNotice(notice: Notice): string {
  let payload: unknown
  try {
    payload = JSON.parse(notice.payload)
  } catch {
    return clipSummary(notice.payload)
  }
  if (typeof payload === 'string') return clipSummary(payload)
  if (payload === null || typeof payload !== 'object') return ''

  const record = payload as Record<string, unknown>
  for (const field of SUMMARY_FIELDS) {
    const value = record[field]
    if (isNonEmptyString(value)) return clipSummary(value)
  }
  const json = JSON.stringify(payload)
  if (!json || json === '{}' || json === '[]') return ''
  return clipSummary(json)
}

export function createInbox(store: Store, options: InboxOptions = {}): Inbox {
  const db = store.db
  const now = options.now ?? ((): Timestamp => new Date().toISOString())

  function push(input: PushNoticeInput): Notice {
    if (!isNonEmptyString(input?.agentId)) throw new Error('[inbox] push 需要 agentId')
    if (!isNonEmptyString(input.kind)) throw new Error('[inbox] push 需要 kind')
    const notice: Notice = {
      id: `ntc_${randomUUID()}`,
      agentId: input.agentId.trim(),
      kind: input.kind.trim(),
      payload: encodePayload(input.payload),
      priority: Number.isFinite(input.priority) ? Number(input.priority) : 0,
      status: 'pending',
      createdAt: now(),
    }
    db.prepare(
      'INSERT INTO notices (id, agent_id, kind, payload, priority, status, created_at, delivered_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)',
    ).run(notice.id, notice.agentId, notice.kind, notice.payload, notice.priority, notice.status, notice.createdAt, null)
    return notice
  }

  function whereOf(query: NoticeQuery): { sql: string; params: (string | number)[] } {
    const where: string[] = []
    const params: (string | number)[] = []
    if (query.agentId) {
      where.push('agent_id = ?')
      params.push(query.agentId)
    }
    if (query.status) {
      where.push('status = ?')
      params.push(query.status)
    }
    if (query.kind) {
      where.push('kind = ?')
      params.push(query.kind)
    }
    return { sql: where.length > 0 ? ` WHERE ${where.join(' AND ')}` : '', params }
  }

  function list(query: NoticeQuery = {}): Notice[] {
    const where = whereOf(query)
    let sql = `SELECT * FROM notices${where.sql} ORDER BY created_at, rowid`
    const params = [...where.params]
    if (query.limit != null && Number.isFinite(Number(query.limit))) {
      const limit = Math.max(1, Math.min(Math.floor(Number(query.limit)), 500))
      sql += ' LIMIT ?'
      params.push(limit)
    }
    return (db.prepare(sql).all(...params) as unknown as NoticeRow[]).map(noticeFromRow)
  }

  function get(noticeId: Id): Notice | null {
    const row = db.prepare('SELECT * FROM notices WHERE id = ?').get(noticeId) as unknown as NoticeRow | undefined
    return row ? noticeFromRow(row) : null
  }

  function count(query: NoticeQuery = {}): number {
    const where = whereOf(query)
    const row = db.prepare(`SELECT COUNT(*) AS total FROM notices${where.sql}`).get(...where.params) as unknown as
      | { total: number }
      | undefined
    return Number(row?.total ?? 0)
  }

  function pending(agentId: Id): Notice[] {
    if (!isNonEmptyString(agentId)) throw new Error('[inbox] pending 需要 agentId')
    const rows = db
      .prepare(
        `SELECT * FROM notices
         WHERE agent_id = ? AND status = 'pending'
         ORDER BY priority DESC, created_at ASC, rowid ASC`,
      )
      .all(agentId.trim()) as unknown as NoticeRow[]
    return rows.map(noticeFromRow)
  }

  function merge(agentId: Id): NoticeMerge {
    const notices = pending(agentId)
    const lines = notices.map((notice, index) => {
      const summary = summarizeNotice(notice)
      const head = `${index + 1}. [${notice.kind}]`
      return summary ? `${head} ${summary}` : head
    })
    return {
      count: notices.length,
      ids: notices.map((notice) => notice.id),
      text: [`你错过了 ${notices.length} 条通知：`, ...lines].join('\n'),
    }
  }

  function markDelivered(ids: readonly Id[]): number {
    if (!Array.isArray(ids)) throw new Error('[inbox] markDelivered 需要 id 数组')
    const unique = [...new Set(ids.filter(isNonEmptyString).map((id) => id.trim()))]
    if (unique.length === 0) return 0
    const deliveredAt = now()
    return store.tx(() => {
      const statement = db.prepare(
        "UPDATE notices SET status = 'delivered', delivered_at = ? WHERE id = ? AND status = 'pending'",
      )
      let updated = 0
      for (const id of unique) updated += Number(statement.run(deliveredAt, id).changes)
      return updated
    })
  }

  return { push, list, get, count, pending, merge, markDelivered }
}
