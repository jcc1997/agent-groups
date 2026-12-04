// Memory Curator：一次性 LLM 任务。
//
// 边界：不常驻、无会话、无 MCP 工具；输入由 hub 组装，输出结构化操作，hub 负责校验与应用。
// 触发：直聊静默 30s、验收裁决、需求关闭、新需求开始（后续接入）；手动接口也走这里。
import fs from 'node:fs'
import { randomUUID } from 'node:crypto'
import { builtinModels } from '@earendil-works/pi-ai/providers/all'
import * as bossMemory from '../../modules/boss-memory/index.ts'
import { readProjectProfile, writeProjectProfile } from '../../modules/work/knowledge.ts'
import type { Message } from '../../platform/contracts.ts'
import type { PlatformConfig } from '../../platform/config.ts'
import type { Services } from '../services.ts'
import type { Trace } from '../../platform/trace.ts'

export interface CuratorDeps {
  services: Services
  config: PlatformConfig
  trace: Trace
  /** 测试注入：接收 prompt，返回模型原始文本。 */
  complete?: (input: { systemPrompt: string; user: string; modelRoute: string }) => Promise<string>
}

export interface CuratorRunInput {
  projectId?: string
  trigger?: string
  roomId?: string
  /** 忽略游标，强制重跑（手动排查用）。 */
  force?: boolean
  /** 额外跑一次 LLM 语义合并（默认在验收/关闭时自动执行）。 */
  consolidate?: boolean
}

export interface CuratorOperation {
  op: 'add' | 'update' | 'supersede' | 'noop'
  id?: string
  category?: string
  text?: string
  evidence?: string[]
  importance?: number
}

export interface CuratorOutput {
  profile?: string
  operations: CuratorOperation[]
  warnings?: string[]
}

export interface CuratorJobResult {
  id: string
  projectId: string
  trigger: string
  status: 'ok' | 'error' | 'skipped'
  inputCursor: number
  applied: number
  errors: string[]
  output?: CuratorOutput
}

const MODEL_ROUTE_FALLBACK = 'opencode-go/deepseek-v4.1-flash'
const MAX_OPERATIONS = 20
const MAX_TEXT_CHARS = 2000
const MAX_PROFILE_BYTES = 8 * 1024

const CURATOR_SYSTEM_PROMPT = `你是 Agent Groups 的 Memory Curator。你的唯一任务：阅读 boss 与 leader 的最近对话、现有 boss memory 和项目 profile，输出结构化的记忆更新。

只输出一个 JSON 对象，不要 Markdown、不要解释：
{
  "profile": "可选的完整项目 profile 文本（会整体覆盖）",
  "operations": [
    {"op":"add","category":"自由字符串","text":"一句语义记忆","evidence":["msg-id"],"importance":0},
    {"op":"update","id":"bm_xxx","category":"可选","text":"可选","evidence":["msg-id"]},
    {"op":"supersede","id":"bm_xxx","text":"新的口径","evidence":["msg-id"]},
    {"op":"noop"}
  ]
}

规则：
- 只记「关于 boss 的认知」：目标、已确认口径、偏好、否决、术语、待确认问题；不记项目技术细节（那是知识库）。
- 不重复已有记忆：已有记忆里若表达同一件事（即使措辞不同），必须对那条用 supersede，不要 add 新条；只有真正新的信息才 add。
- 只写有证据的内容：evidence 放消息 id 或验收 id；没有证据就不写。
- profile 只写稳定的核心内容：目标、硬约束、术语、当前口径；不超过 8KB。
- 没有值得记的就返回 {"operations":[]}。
- 不要输出操作之外的任何文字。`

const CONSOLIDATOR_SYSTEM_PROMPT = `你是 Agent Groups 的记忆整理器。给你项目当前的 active boss memory 列表，找出「确实在说同一件事」的重复/可合并组。

只输出一个 JSON 对象，不要 Markdown、不要解释：
{
  "groups": [
    {"keepId":"保留的记忆 id","supersededIds":["要失效的 id"],"mergedText":"可选：合并后的文本"}
  ]
}

规则：
- 只有语义确实重复才合并；不同偏好、不同确认事项不要合并。
- keepId 选信息最完整的一条；mergedText 只在需要补全时给。
- 没有重复就输出 {"groups":[]}。
- 不要输出 JSON 之外的内容。`

interface ConsolidationGroup {
  keepId: string
  supersededIds: string[]
  mergedText?: string
}

interface JobRow {
  id: string
  project_id: string
  trigger: string
  room_id: string | null
  input_cursor: number
  status: string
  output: string | null
  error: string | null
  attempts: number
  created_at: string
  finished_at: string | null
}

function nowIso(): string {
  return new Date().toISOString()
}

function truncate(text: string, max: number): string {
  return text.length <= max ? text : `${text.slice(0, max)}…`
}

/** 轻量文本相似度：归一化后按字符 bigram 的 Jaccard + 包含度取较大值。 */
export function textSimilarity(a: string, b: string): number {
  const normalize = (value: string): string =>
    value
      .normalize('NFKC')
      .toLowerCase()
      .replace(/\s+/g, '')
      .replace(/[，。！？、；：,.!?;:()（）\[\]【】"'“”‘’《》<>\-_/\\|@#$%^&*+=~`]/g, '')
  const left = normalize(a)
  const right = normalize(b)
  if (!left || !right) return 0
  if (left === right) return 1
  const bigrams = (value: string): Set<string> => {
    const set = new Set<string>()
    for (let index = 0; index < value.length - 1; index += 1) set.add(value.slice(index, index + 2))
    return set
  }
  const setA = bigrams(left)
  const setB = bigrams(right)
  let intersection = 0
  for (const item of setA) if (setB.has(item)) intersection += 1
  const union = setA.size + setB.size - intersection
  const jaccard = union === 0 ? 0 : intersection / union
  const containment = intersection / Math.max(1, Math.min(setA.size, setB.size))
  return Math.max(jaccard, containment)
}

function readCredential(config: PlatformConfig, envName: string): string {
  try {
    const text = fs.readFileSync(config.credentialsFile, 'utf8')
    const match = text.match(new RegExp(`^\\s*${envName}:\\s*(\\S+)\\s*$`, 'm'))
    return match?.[1] ?? ''
  } catch {
    return ''
  }
}

function ensureProviderCredential(config: PlatformConfig): void {
  if (process.env.OPENCODE_API_KEY) return
  for (const envName of [config.curatorApiKeyEnv, config.apiKeyEnvName]) {
    if (!envName || envName === 'OPENCODE_API_KEY') continue
    const value = readCredential(config, envName)
    if (value) {
      process.env.OPENCODE_API_KEY = value
      return
    }
  }
}

function communityText(content: unknown): string {
  if (!Array.isArray(content)) return ''
  const parts: string[] = []
  for (const block of content) {
    if (block && typeof block === 'object' && (block as { type?: unknown }).type === 'text') {
      const text = (block as { text?: unknown }).text
      if (typeof text === 'string') parts.push(text)
    }
  }
  return parts.join('')
}

async function completeWithPiAi(config: PlatformConfig, systemPrompt: string, user: string): Promise<string> {
  ensureProviderCredential(config)
  const route = (config.curatorModel || config.model || MODEL_ROUTE_FALLBACK).trim()
  const slash = route.indexOf('/')
  if (slash <= 0) throw new Error(`[curator] 模型路由非法：${route}`)
  const provider = route.slice(0, slash)
  const modelName = route.slice(slash + 1)
  const models = builtinModels()
  const model = models.getModel(provider, modelName)
  if (!model) throw new Error(`[curator] 模型不存在：${route}`)
  const result = await models.complete(model, {
    systemPrompt,
    messages: [{ role: 'user', content: user, timestamp: Date.now() }],
  }, {
    transformHeaders: async (headers) => ({
      ...headers,
      'x-opencode-session': `ag-curator-${provider}`,
    }),
  })
  return communityText(result.content)
}

/** 从模型输出里提取 JSON 对象；兼容 markdown 围栏。 */
export function parseCuratorOutput(raw: string): CuratorOutput {
  const text = raw.trim()
  const start = text.indexOf('{')
  const end = text.lastIndexOf('}')
  if (start < 0 || end <= start) throw new Error('[curator] 输出不是 JSON 对象')
  let parsed: unknown
  try {
    parsed = JSON.parse(text.slice(start, end + 1))
  } catch (error) {
    throw new Error(`[curator] JSON 解析失败：${String(error)}`)
  }
  if (!parsed || typeof parsed !== 'object') throw new Error('[curator] 输出不是对象')
  const record = parsed as { profile?: unknown; operations?: unknown }
  const profile = typeof record.profile === 'string' && record.profile.trim() ? record.profile.trim() : undefined
  if (profile && Buffer.byteLength(profile, 'utf8') > MAX_PROFILE_BYTES) throw new Error('[curator] profile 超过 8KB')
  const rawOps = Array.isArray(record.operations) ? record.operations : []
  if (rawOps.length > MAX_OPERATIONS) throw new Error(`[curator] 操作超过 ${MAX_OPERATIONS} 条`)
  const operations: CuratorOperation[] = []
  const warnings: string[] = []
  for (const item of rawOps) {
    if (!item || typeof item !== 'object') continue
    const op = (item as { op?: unknown }).op
    if (op === 'noop') continue
    if (op !== 'add' && op !== 'update' && op !== 'supersede') {
      warnings.push(`跳过未知操作：${String(op)}`)
      continue
    }
    const recordOp = item as Record<string, unknown>
    const textValue = typeof recordOp.text === 'string' ? recordOp.text.trim() : ''
    const id = typeof recordOp.id === 'string' ? recordOp.id.trim() : ''
    const category = typeof recordOp.category === 'string' ? recordOp.category.trim() : ''
    const evidence = Array.isArray(recordOp.evidence)
      ? recordOp.evidence.filter((entry): entry is string => typeof entry === 'string').slice(0, 10)
      : []
    const importance = Number(recordOp.importance)
    if (op === 'add' && (!textValue || !category)) {
      warnings.push('跳过 add：缺 category 或 text')
      continue
    }
    if ((op === 'update' || op === 'supersede') && !id) {
      warnings.push(`跳过 ${op}：缺 id`)
      continue
    }
    if (op === 'supersede' && !textValue) {
      warnings.push('跳过 supersede：缺 text')
      continue
    }
    if (op === 'update' && !textValue && !category) {
      warnings.push(`跳过 update ${id}：没有 text/category`)
      continue
    }
    operations.push({
      op,
      ...(id ? { id } : {}),
      ...(category ? { category } : {}),
      ...(textValue ? { text: truncate(textValue, MAX_TEXT_CHARS) } : {}),
      ...(evidence.length ? { evidence } : {}),
      ...(Number.isFinite(importance) ? { importance: Math.max(0, Math.min(10, Math.floor(importance))) } : {}),
    })
  }
  return { ...(profile ? { profile } : {}), operations, ...(warnings.length ? { warnings } : {}) }
}

export function parseConsolidationOutput(raw: string): ConsolidationGroup[] {
  const text = raw.trim()
  const start = text.indexOf('{')
  const end = text.lastIndexOf('}')
  if (start < 0 || end <= start) throw new Error('[curator] consolidation 输出不是 JSON 对象')
  const parsed = JSON.parse(text.slice(start, end + 1)) as { groups?: unknown }
  if (!Array.isArray(parsed.groups)) return []
  const groups: ConsolidationGroup[] = []
  for (const item of parsed.groups.slice(0, 10)) {
    if (!item || typeof item !== 'object') continue
    const record = item as Record<string, unknown>
    const keepId = typeof record.keepId === 'string' ? record.keepId.trim() : ''
    const supersededIds = Array.isArray(record.supersededIds)
      ? record.supersededIds.filter((id): id is string => typeof id === 'string' && id.trim() !== '').slice(0, 10)
      : []
    if (!keepId || supersededIds.length === 0) continue
    const mergedText = typeof record.mergedText === 'string' && record.mergedText.trim() ? record.mergedText.trim() : undefined
    groups.push({ keepId, supersededIds, ...(mergedText ? { mergedText } : {}) })
  }
  return groups
}

async function consolidateBossMemories(
  deps: CuratorDeps,
  complete: (input: { systemPrompt: string; user: string; modelRoute: string }) => Promise<string>,
  projectId: string,
): Promise<{ merged: number; warnings: string[] }> {
  const active = bossMemory.listBossMemories(deps.services.store, projectId)
  if (active.length < 2) return { merged: 0, warnings: [] }
  const payload = JSON.stringify({
    projectId,
    memories: active.map((memory) => ({ id: memory.id, category: memory.category, text: memory.text, importance: memory.importance })),
  })
  try {
    const raw = await complete({
      systemPrompt: CONSOLIDATOR_SYSTEM_PROMPT,
      user: payload,
      modelRoute: deps.config.curatorModel || deps.config.model || MODEL_ROUTE_FALLBACK,
    })
    const groups = parseConsolidationOutput(raw)
    let merged = 0
    const warnings: string[] = []
    for (const group of groups) {
      const keep = active.find((memory) => memory.id === group.keepId)
      if (!keep) {
        warnings.push(`consolidate 跳过：keepId 不存在 ${group.keepId}`)
        continue
      }
      for (const id of group.supersededIds) {
        if (id === keep.id) continue
        const target = active.find((memory) => memory.id === id)
        if (!target) {
          warnings.push(`consolidate 跳过：supersededId 不存在 ${id}`)
          continue
        }
        bossMemory.markBossMemorySuperseded(deps.services.store, id, 'curator')
        merged += 1
      }
      if (group.mergedText) {
        bossMemory.updateBossMemory(deps.services.store, {
          id: keep.id,
          text: group.mergedText,
          ...(keep.evidence.length ? { evidence: keep.evidence } : {}),
          importance: keep.importance,
          updatedBy: 'curator',
        })
      }
    }
    return { merged, warnings }
  } catch (error) {
    return { merged: 0, warnings: [`consolidate 失败：${String(error)}`] }
  }
}

function findProjectId(services: Services, input: CuratorRunInput): string {
  if (input.projectId) {
    const exists = services.work.listProjects().some((project) => project.id === input.projectId)
    if (!exists) throw new Error(`[curator] 项目不存在：${input.projectId}`)
    return input.projectId
  }
  const projects = services.work.listProjects()
  if (projects.length === 1) return projects[0]!.id
  throw new Error('[curator] 需要 projectId（项目不唯一）')
}

function projectRequirements(services: Services, projectId: string) {
  return services.work.listRequirements(projectId)
}

function findDirectRoom(services: Services, projectId: string, explicitRoomId?: string): { roomId: string; latestSeq: number } | null {
  if (explicitRoomId) {
    const room = services.rooms.getRoom(explicitRoomId)
    if (room?.kind === 'direct') return { roomId: room.id, latestSeq: services.rooms.latestSeq(`room:${room.id}`) }
    return null
  }
  const leaderIds = new Set(projectRequirements(services, projectId).map((requirement) => requirement.ownerAgentId))
  for (const room of services.rooms.listRooms({ kind: 'direct' })) {
    const hasLeader = services.rooms
      .listMembers(room.id)
      .some((member) => member.agentId && leaderIds.has(member.agentId))
    if (hasLeader) return { roomId: room.id, latestSeq: services.rooms.latestSeq(`room:${room.id}`) }
  }
  return null
}

function lastCursor(services: Services, projectId: string, roomId: string): number {
  const row = services.store.db
    .prepare("SELECT input_cursor FROM curator_jobs WHERE project_id = ? AND room_id = ? AND status = 'ok' ORDER BY rowid DESC LIMIT 1")
    .get(projectId, roomId) as { input_cursor?: number } | undefined
  return Number(row?.input_cursor ?? 0)
}

function messageLines(services: Services, messages: Message[]): Array<{ id: string; seq: number; author: string; role: string; text: string }> {
  return messages.map((message) => {
    const member = services.rooms.getMember(message.authorId)
    return {
      id: message.id,
      seq: message.seq,
      author: member?.displayName ?? message.authorId,
      role: member?.role ?? 'unknown',
      text: truncate(message.text, 1200),
    }
  })
}

function buildContext(services: Services, projectId: string, roomId: string, messages: Message[]): string {
  const profile = readProjectProfile(projectId)?.text ?? ''
  const memories = bossMemory.listBossMemories(services.store, projectId).map((memory) => ({
    id: memory.id,
    category: memory.category,
    text: memory.text,
    importance: memory.importance,
    evidence: memory.evidence,
  }))
  const requirements = projectRequirements(services, projectId).map((requirement) => ({
    id: requirement.id,
    title: requirement.title,
    status: requirement.status,
  }))
  const accepted = services.store.db
    .prepare("SELECT id, requirement_id, status, summary FROM acceptances WHERE requirement_id IN (SELECT id FROM requirements WHERE project_id = ?) ORDER BY rowid DESC LIMIT 10")
    .all(projectId) as Array<{ id: string; requirement_id: string; status: string; summary: string | null }>
  return JSON.stringify({
    projectId,
    roomId,
    profile,
    bossMemories: memories,
    messages: messageLines(services, messages),
    requirements,
    acceptances: accepted.map((item) => ({ ...item, summary: truncate(item.summary ?? '', 800) })),
  })
}

function applyOutput(services: Services, projectId: string, output: CuratorOutput): { applied: number; errors: string[]; warnings: string[] } {
  let applied = 0
  const errors: string[] = []
  const warnings: string[] = []
  if (output.profile) {
    try {
      writeProjectProfile({ projectId, agentId: 'curator', text: output.profile })
      applied += 1
    } catch (error) {
      errors.push(`profile: ${String(error)}`)
    }
  }
  for (const operation of output.operations) {
    try {
      if (operation.op === 'add') {
        const active = bossMemory.listBossMemories(services.store, projectId)
        const sameCategory = active.filter((memory) => memory.category === operation.category)
        let best: { memory: (typeof active)[number]; score: number } | null = null
        for (const memory of sameCategory) {
          const score = textSimilarity(memory.text, operation.text!)
          if (!best || score > best.score) best = { memory, score }
        }
        if (best && best.score >= 0.85) {
          warnings.push(`跳过 add（与 ${best.memory.id} 高度相似 ${best.score.toFixed(2)}）：${operation.text!.slice(0, 40)}`)
          continue
        }
        if (best && best.score >= 0.55) {
          bossMemory.updateBossMemory(services.store, {
            id: best.memory.id,
            text: operation.text!,
            ...(operation.evidence ? { evidence: operation.evidence } : {}),
            importance: operation.importance,
            supersede: true,
            updatedBy: 'curator',
          })
          warnings.push(`add 改为 supersede（与 ${best.memory.id} 相似 ${best.score.toFixed(2)}）`)
          applied += 1
          continue
        }
        bossMemory.addBossMemory(services.store, {
          projectId,
          category: operation.category!,
          text: operation.text!,
          evidence: operation.evidence ?? [],
          importance: operation.importance,
          updatedBy: 'curator',
        })
      } else if (operation.op === 'update') {
        const active = bossMemory.listBossMemories(services.store, projectId)
        let best: { memory: (typeof active)[number]; score: number } | null = null
        for (const memory of active) {
          if (memory.id === operation.id) continue
          const score = textSimilarity(memory.text, operation.text ?? '')
          if (!best || score > best.score) best = { memory, score }
        }
        if (best && best.score >= 0.85) {
          bossMemory.markBossMemorySuperseded(services.store, operation.id!, 'curator')
          warnings.push(`update ${operation.id} 与 ${best.memory.id} 高度相似 ${best.score.toFixed(2)}，只标记旧条失效`)
          applied += 1
          continue
        }
        if (best && best.score >= 0.55) {
          bossMemory.markBossMemorySuperseded(services.store, best.memory.id, 'curator')
          warnings.push(`update ${operation.id} 前先失效相似条目 ${best.memory.id}（${best.score.toFixed(2)}）`)
        }
        bossMemory.updateBossMemory(services.store, {
          id: operation.id!,
          ...(operation.category ? { category: operation.category } : {}),
          ...(operation.text ? { text: operation.text } : {}),
          ...(operation.evidence ? { evidence: operation.evidence } : {}),
          ...(operation.importance === undefined ? {} : { importance: operation.importance }),
          updatedBy: 'curator',
        })
      } else if (operation.op === 'supersede') {
        const active = bossMemory.listBossMemories(services.store, projectId)
        const target = active.find((memory) => memory.id === operation.id)
        let best: { memory: (typeof active)[number]; score: number } | null = null
        for (const memory of active) {
          if (memory.id === operation.id) continue
          const score = textSimilarity(memory.text, operation.text ?? '')
          if (!best || score > best.score) best = { memory, score }
        }
        if (best && best.score >= 0.85) {
          bossMemory.markBossMemorySuperseded(services.store, operation.id!, 'curator')
          warnings.push(`supersede ${operation.id} 与 ${best.memory.id} 高度相似 ${best.score.toFixed(2)}，只标记旧条失效`)
          applied += 1
          continue
        }
        if (best && best.score >= 0.55) {
          bossMemory.markBossMemorySuperseded(services.store, best.memory.id, 'curator')
          warnings.push(`supersede ${operation.id} 前先失效相似条目 ${best.memory.id}（${best.score.toFixed(2)}）`)
        }
        if (!target) {
          warnings.push(`跳过 supersede：目标 ${operation.id} 不在 active 列表`)
          continue
        }
        bossMemory.updateBossMemory(services.store, {
          id: operation.id!,
          ...(operation.category ? { category: operation.category } : {}),
          text: operation.text!,
          ...(operation.evidence ? { evidence: operation.evidence } : {}),
          ...(operation.importance === undefined ? {} : { importance: operation.importance }),
          supersede: true,
          updatedBy: 'curator',
        })
      }
      applied += 1
    } catch (error) {
      errors.push(`${operation.op} ${operation.id ?? ''}: ${String(error)}`)
    }
  }
  return { applied, errors, warnings }
}

export async function runCurator(deps: CuratorDeps, input: CuratorRunInput = {}): Promise<CuratorJobResult> {
  const { services, config, trace } = deps
  const projectId = findProjectId(services, input)
  const direct = findDirectRoom(services, projectId, input.roomId)
  if (!direct) throw new Error('[curator] 找不到 leader 直聊房间')
  const cursor = lastCursor(services, projectId, direct.roomId)
  if (!input.force && direct.latestSeq <= cursor) {
    return { id: '', projectId, trigger: input.trigger ?? 'manual', status: 'skipped', inputCursor: cursor, applied: 0, errors: [] }
  }
  const messages = services.rooms.getMessages({
    roomId: direct.roomId,
    afterSeq: input.force ? Math.max(0, direct.latestSeq - 15) : cursor,
    limit: 100,
  })
  const context = buildContext(services, projectId, direct.roomId, messages)
  if (Buffer.byteLength(context, 'utf8') > config.curatorMaxInputBytes) {
    throw new Error(`[curator] 输入超过 ${config.curatorMaxInputBytes} 字节，先缩小范围`)
  }
  const jobId = `cj_${randomUUID()}`
  const createdAt = nowIso()
  services.store.db
    .prepare('INSERT INTO curator_jobs (id, project_id, trigger, room_id, input_cursor, status, attempts, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)')
    .run(jobId, projectId, input.trigger ?? 'manual', direct.roomId, direct.latestSeq, 'running', 1, createdAt)
  trace.write('curator.run', { jobId, projectId, trigger: input.trigger ?? 'manual', messages: messages.length, cursor })
  try {
    const complete = deps.complete ?? ((args) => completeWithPiAi(config, args.systemPrompt, args.user))
    const raw = await complete({ systemPrompt: CURATOR_SYSTEM_PROMPT, user: context, modelRoute: config.curatorModel || config.model || MODEL_ROUTE_FALLBACK })
    trace.write('curator.model_output', { jobId, projectId, raw: truncate(raw, 4000) })
    const output = parseCuratorOutput(raw)
    const { applied, errors, warnings: dedupeWarnings } = applyOutput(services, projectId, output)
    const dedupe = [...(output.warnings ?? []), ...dedupeWarnings]
    let consolidated = 0
    if (input.consolidate || input.trigger === 'requirement-close' || (input.trigger ?? '').startsWith('acceptance')) {
      const result = await consolidateBossMemories({ services, config, trace, complete }, complete, projectId)
      consolidated = result.merged
      dedupe.push(...result.warnings)
    }
    const allWarnings = dedupe
    const detail = JSON.stringify({ jobId, applied, consolidated, errors, warnings: allWarnings, operations: output.operations.length, profile: Boolean(output.profile) })
    services.store.db
      .prepare("UPDATE curator_jobs SET status = 'ok', output = ?, error = ?, finished_at = ? WHERE id = ?")
      .run(JSON.stringify({ ...output, warnings: allWarnings }), [...errors, ...allWarnings].join('; ') || null, nowIso(), jobId)
    services.store.db
      .prepare('INSERT INTO audits(actor_id, action, detail, ts) VALUES (?, ?, ?, ?)')
      .run('curator', 'curator.apply', detail, nowIso())
    trace.write('curator.apply', { jobId, projectId, applied, errors })
    trace.write('curator.consolidate', { jobId, projectId, consolidated })
    return { id: jobId, projectId, trigger: input.trigger ?? 'manual', status: 'ok', inputCursor: direct.latestSeq, applied, errors, output }
  } catch (error) {
    const message = error instanceof Error ? error.message : String(error)
    services.store.db
      .prepare("UPDATE curator_jobs SET status = 'error', error = ?, finished_at = ? WHERE id = ?")
      .run(message, nowIso(), jobId)
    trace.write('curator.error', { jobId, projectId, error: message })
    return { id: jobId, projectId, trigger: input.trigger ?? 'manual', status: 'error', inputCursor: direct.latestSeq, applied: 0, errors: [message] }
  }
}
