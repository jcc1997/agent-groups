// 模块：boss-memory。项目级「boss 意图/认知」记忆。
//
// 边界：只碰 boss_memories 表；项目是否存在由调用方（hub）校验；
// category 是自由字符串，不做枚举校验；只有 leader / curator 可读写，niuma 不可见。
import type { Id, Timestamp } from '../../platform/contracts.ts'
import type { Store } from '../../platform/store.ts'

export const MODULE_NAME = 'boss-memory'

export type BossMemoryStatus = 'active' | 'superseded'

export interface BossMemory {
  id: Id
  projectId: Id
  category: string
  text: string
  source?: string
  status: BossMemoryStatus
  supersedesId?: Id
  evidence: string[]
  importance: number
  updatedBy?: string
  createdAt: Timestamp
  updatedAt: Timestamp
}

export interface AddBossMemoryInput {
  projectId: Id
  category: string
  text: string
  source?: string
  evidence?: string[] | string
  importance?: number
  updatedBy?: string
  supersedesId?: Id
}

export interface UpdateBossMemoryInput {
  /** 不传 id 时按 projectId + category 找最新一条。 */
  id?: Id
  projectId?: Id
  category?: string
  text?: string
  delete?: boolean
  /** true 时创建新记忆并让旧记忆失效（保留历史），而不是覆盖。 */
  supersede?: boolean
  evidence?: string[] | string
  importance?: number
  updatedBy?: string
}

interface Row {
  id: string
  project_id: string
  category: string
  text: string
  source: string | null
  status: string | null
  supersedes_id: string | null
  evidence: string | null
  importance: number | null
  updated_by: string | null
  created_at: string
  updated_at: string
}

function rowToMemory(row: Row): BossMemory {
  const memory: BossMemory = {
    id: row.id,
    projectId: row.project_id,
    category: row.category,
    text: row.text,
    status: row.status === 'superseded' ? 'superseded' : 'active',
    evidence: parseEvidence(row.evidence),
    importance: Number(row.importance ?? 0),
    createdAt: row.created_at,
    updatedAt: row.updated_at,
  }
  if (row.source !== null) memory.source = row.source
  if (row.supersedes_id !== null) memory.supersedesId = row.supersedes_id
  if (row.updated_by !== null) memory.updatedBy = row.updated_by
  return memory
}

function parseEvidence(value: string | null): string[] {
  if (!value) return []
  try {
    const parsed: unknown = JSON.parse(value)
    return Array.isArray(parsed) ? parsed.filter((item): item is string => typeof item === 'string') : []
  } catch {
    return [value]
  }
}

function normalizeEvidence(value: string[] | string | undefined): string[] {
  if (value === undefined || value === null) return []
  const list = Array.isArray(value) ? value : [value]
  return list.filter((item) => typeof item === 'string' && item.trim()).map((item) => item.trim())
}

function now(): Timestamp {
  return new Date().toISOString()
}

function newId(): Id {
  return `bm_${Math.random().toString(36).slice(2, 10)}${Date.now().toString(36).slice(-4)}`
}

function requireText(value: unknown, field: string): string {
  const text = typeof value === 'string' ? value.trim() : ''
  if (!text) throw new Error(`[boss-memory] ${field} 不能为空`)
  return text
}

function saveMemory(store: Store, input: {
  id?: Id
  projectId: Id
  category: string
  text: string
  source?: string
  supersedesId?: Id
  evidence?: string[]
  importance?: number
  updatedBy?: string
}): BossMemory {
  const at = now()
  const id = input.id ?? newId()
  const evidence = input.evidence ?? []
  const importance = Number.isFinite(input.importance) ? Math.max(0, Math.min(10, Math.floor(input.importance!))) : 0
  store.db
    .prepare(
      `INSERT INTO boss_memories
         (id, project_id, category, text, source, status, supersedes_id, evidence, importance, updated_by, created_at, updated_at)
       VALUES (?, ?, ?, ?, ?, 'active', ?, ?, ?, ?, ?, ?)`,
    )
    .run(
      id,
      input.projectId,
      input.category,
      input.text,
      input.source ?? null,
      input.supersedesId ?? null,
      JSON.stringify(evidence),
      importance,
      input.updatedBy ?? null,
      at,
      at,
    )
  const row = store.db.prepare('SELECT * FROM boss_memories WHERE id = ?').get(id) as unknown as Row
  return rowToMemory(row)
}

/** 只把一条记忆标记为失效，不新建条目（curator 去重时用）。 */
export function markBossMemorySuperseded(store: Store, id: Id, updatedBy?: string): BossMemory {
  const row = store.db.prepare('SELECT * FROM boss_memories WHERE id = ?').get(id) as unknown as Row | undefined
  if (!row) throw new Error(`[boss-memory] 记忆不存在：${id}`)
  store.db
    .prepare("UPDATE boss_memories SET status = 'superseded', updated_by = ?, updated_at = ? WHERE id = ?")
    .run(updatedBy ?? row.updated_by, now(), id)
  const saved = store.db.prepare('SELECT * FROM boss_memories WHERE id = ?').get(id) as unknown as Row
  return rowToMemory(saved)
}

export function listBossMemories(
  store: Store,
  projectId: Id,
  options: { includeSuperseded?: boolean } = {},
): BossMemory[] {
  const id = requireText(projectId, 'projectId')
  const where = options.includeSuperseded ? 'project_id = ?' : "project_id = ? AND status = 'active'"
  return store.db
    .prepare(`SELECT * FROM boss_memories WHERE ${where} ORDER BY updated_at DESC, rowid DESC`)
    .all(id)
    .map((row) => rowToMemory(row as unknown as Row))
}

export function addBossMemory(store: Store, input: AddBossMemoryInput): BossMemory {
  const projectId = requireText(input?.projectId, 'projectId')
  const category = requireText(input?.category, 'category')
  const text = requireText(input?.text, 'text')
  const source = typeof input?.source === 'string' && input.source.trim() ? input.source.trim() : undefined
  return saveMemory(store, {
    projectId,
    category,
    text,
    ...(source ? { source } : {}),
    evidence: normalizeEvidence(input?.evidence),
    importance: input?.importance,
    updatedBy: input?.updatedBy,
    ...(input?.supersedesId ? { supersedesId: input.supersedesId } : {}),
  })
}

export function updateBossMemory(
  store: Store,
  input: UpdateBossMemoryInput,
): { deleted: boolean; memory?: BossMemory; supersededId?: Id } {
  // 服务 leader：允许按类别更新该类别最新一条，不用记 id。
  if (!input?.id && input?.category) {
    if (!input?.projectId) throw new Error('[boss-memory] 按 category 更新时需要 projectId')
    const latest = listBossMemories(store, input.projectId).find((item) => item.category === input.category)
    if (!latest) throw new Error(`[boss-memory] 类别「${input.category}」还没有记忆`)
    return updateBossMemory(store, { ...input, id: latest.id })
  }
  const id = requireText(input?.id, 'id')
  const row = store.db.prepare('SELECT * FROM boss_memories WHERE id = ?').get(id) as unknown as Row | undefined
  if (!row) throw new Error(`[boss-memory] 记忆不存在：${id}`)
  if (input?.delete) {
    store.db.prepare('DELETE FROM boss_memories WHERE id = ?').run(id)
    return { deleted: true }
  }
  const category = input?.category === undefined ? row.category : requireText(input.category, 'category')
  const text = input?.text === undefined ? row.text : requireText(input.text, 'text')
  if (input?.category === undefined && input?.text === undefined && input?.evidence === undefined && input?.importance === undefined) {
    throw new Error('[boss-memory] 没有要更新的字段')
  }
  if (input?.supersede) {
    if (row.status === 'superseded') {
      // 已失效的条目不能再被 supersede，避免链式历史失控
      throw new Error('[boss-memory] 这条记忆已经失效，不能再次 supersede')
    }
    const evidence = input.evidence === undefined ? parseEvidence(row.evidence) : normalizeEvidence(input.evidence)
    const importance = input.importance === undefined ? Number(row.importance ?? 0) : input.importance
    store.db.prepare("UPDATE boss_memories SET status = 'superseded', updated_at = ? WHERE id = ?").run(now(), id)
    const memory = saveMemory(store, {
      projectId: row.project_id,
      category,
      text,
      ...(row.source ? { source: row.source } : {}),
      supersedesId: id,
      evidence,
      importance,
      updatedBy: input.updatedBy,
    })
    return { deleted: false, memory, supersededId: id }
  }
  const at = now()
  const evidence = input.evidence === undefined ? row.evidence : JSON.stringify(normalizeEvidence(input.evidence))
  const importance = input.importance === undefined ? Number(row.importance ?? 0) : Math.max(0, Math.min(10, Math.floor(input.importance)))
  store.db
    .prepare(
      'UPDATE boss_memories SET category = ?, text = ?, evidence = ?, importance = ?, updated_by = ?, updated_at = ? WHERE id = ?',
    )
    .run(category, text, evidence, importance, input.updatedBy ?? row.updated_by, at, id)
  const saved = store.db.prepare('SELECT * FROM boss_memories WHERE id = ?').get(id) as unknown as Row
  return { deleted: false, memory: rowToMemory(saved) }
}

/** 给 leader 看的一句话理解 + 同类冲突提示；只是提示，不要求怎么做。 */
export function summarizeBossMemories(memories: readonly BossMemory[]): {
  summary: string
  conflicts: Array<{ category: string; entries: BossMemory[] }>
} {
  const byCategory = new Map<string, BossMemory[]>()
  for (const memory of memories) {
    if (memory.status !== 'active') continue
    const list = byCategory.get(memory.category) ?? []
    list.push(memory)
    byCategory.set(memory.category, list)
  }
  const summary = [...byCategory.entries()]
    .map(([category, entries]) => `${category}：${entries[0]?.text ?? ''}`)
    .join('\n')
  const conflicts = [...byCategory.entries()]
    .filter(([, entries]) => entries.length > 1)
    .map(([category, entries]) => ({ category, entries }))
  return { summary, conflicts }
}

/** 汇总成注入文本：按 category 分组，最多 limitBytes 字节。 */
export function renderBossMemories(
  memories: readonly BossMemory[],
  limitBytes = 8192,
): { text: string; included: number; truncated: boolean } {
  const groups = new Map<string, string[]>()
  for (const memory of memories) {
    if (memory.status !== 'active') continue
    const lines = groups.get(memory.category) ?? []
    lines.push(`- ${memory.text}`)
    groups.set(memory.category, lines)
  }
  const out: string[] = []
  let bytes = 0
  let included = 0
  let truncated = false
  for (const [category, lines] of groups) {
    const header = `## ${category}`
    const headerSize = Buffer.byteLength(header + '\n', 'utf8')
    if (bytes + headerSize > limitBytes) {
      truncated = true
      continue
    }
    out.push(header)
    bytes += headerSize
    for (const line of lines) {
      const size = Buffer.byteLength(`${category}${line}\n`, 'utf8')
      if (bytes + size > limitBytes) {
        truncated = true
        continue
      }
      out.push(line)
      bytes += size
      included += 1
    }
  }
  if (truncated) out.push('- （记忆过多，已截断；可调 boss_memory_read 查看全部）')
  return { text: out.join('\n'), included, truncated }
}
