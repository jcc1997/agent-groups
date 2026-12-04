// 模块：agent 本体。M1 范围：agent 记录与目录、状态流转、下属查询、实例配置。
//
// 边界（docs/mvp.md 第三部分）：
// - 只拥有 agents / agent_configs 两张表；不直接读写别的模块的表。
// - 目录固定为 `<数据根>/agents/<name>/`，数据根从 store 的 db 路径推出来
//   （hub 的 db 就是 `<AG_HOME>/hub.db`），也允许显式传 home，便于测试与 CLI。
// - 进程拉起、DSH_HOME/profile 物化不在这里，在 driver/launch.ts。
//
// 本文件同时被 hub/api.ts 以 `createAgent(store, { name, role, leaderId })`
// 的形式调用，签名不要随意改。
import crypto from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import type { Agent, AgentRole, AgentStatus, Id, Timestamp } from '../../platform/contracts.ts'
import type { Store } from '../../platform/store.ts'

export const MODULE_NAME = 'agent'

export type AgentErrorCode =
  | 'AGENT_NOT_FOUND'
  | 'AGENT_NAME_INVALID'
  | 'AGENT_NAME_TAKEN'
  | 'AGENT_ROLE_INVALID'
  | 'AGENT_LEADER_REQUIRED'
  | 'AGENT_LEADER_INVALID'
  | 'AGENT_BAD_STATUS'
  | 'AGENT_CONFIG_INVALID'
  | 'AGENT_HAS_SUBORDINATES'
  | 'AGENT_DIR_UNSAFE'

/** 结构化错误：与平台其它模块的 `{ code, message, hint, retryable }` 形状一致。 */
export class AgentError extends Error {
  readonly code: AgentErrorCode
  readonly hint?: string
  readonly retryable: boolean

  constructor(code: AgentErrorCode, message: string, hint?: string, retryable = false) {
    super(message)
    this.name = 'AgentError'
    this.code = code
    this.hint = hint
    this.retryable = retryable
  }

  toJSON(): { code: AgentErrorCode; message: string; hint?: string; retryable: boolean } {
    return { code: this.code, message: this.message, hint: this.hint, retryable: this.retryable }
  }

  /** hub/api.ts 的统一错误出口：`{ ok:false, error }`。 */
  toPayload(): { ok: false; error: { code: AgentErrorCode; message: string; hint?: string; retryable: boolean } } {
    return { ok: false, error: this.toJSON() }
  }
}

/** 便于调用方在不 import class 的情况下判断。 */
export function isAgentError(error: unknown): error is AgentError {
  return error instanceof AgentError
}

/**
 * agent 实例配置。按 docs/design-config.md，实例只存覆盖项，不存全量；
 * 未在此列出的键原样保留（M1 不锁死配置形状）。
 */
export interface AgentConfig {
  model?: string | { provider?: string; model?: string; reasoningEffort?: string }
  promptAppend?: string
  skills?: string[]
  [key: string]: unknown
}

export interface CreateAgentInput {
  name: string
  role: AgentRole
  /** niuma 必填，且必须指向一个存在的 leader；leader 不能有上级。 */
  leaderId?: Id
  /** 写入 agent_configs 的实例覆盖项，默认 `{}`。 */
  config?: AgentConfig
}

export interface AgentFilter {
  role?: AgentRole
  status?: AgentStatus
  leaderId?: Id
}

export interface AgentModuleOptions {
  /** 数据根，默认从 `store.path` 的目录推出来。 */
  home?: string
}

export interface DeleteAgentOptions extends AgentModuleOptions {
  /** 是否连同 `<home>/agents/<name>/` 一起删掉；默认保留目录。 */
  removeDir?: boolean
}

export interface DeleteAgentResult {
  agent: Agent
  removedDir: boolean
}

/** 允许的状态流转。同状态重复写入视为幂等，不算错误。 */
export const AGENT_STATUS_TRANSITIONS: Readonly<Record<AgentStatus, readonly AgentStatus[]>> = {
  starting: ['idle', 'running', 'offline', 'error'],
  idle: ['starting', 'running', 'offline', 'error'],
  running: ['idle', 'offline', 'error'],
  offline: ['starting', 'idle', 'running', 'error'],
  error: ['starting', 'idle', 'running', 'offline'],
}

const AGENT_ROLES: readonly AgentRole[] = ['leader', 'niuma']
const AGENT_STATUSES: readonly AgentStatus[] = ['starting', 'idle', 'running', 'offline', 'error']

// 允许中文等 Unicode 字母/数字，禁止路径分隔符与以点开头；长度按字符算。
const AGENT_NAME_PATTERN = /^[\p{L}\p{N}][\p{L}\p{N}._-]{0,63}$/u
const MAX_CONFIG_BYTES = 64 * 1024

interface AgentRow {
  id: string
  name: string
  role: string
  leader_id: string | null
  status: string
  agent_dir: string
  session_id: string | null
  created_at: string
}

interface ConfigRow {
  config: string
}

interface CountRow {
  n: number
}

function now(): Timestamp {
  return new Date().toISOString()
}

function newAgentId(): Id {
  return `a_${crypto.randomUUID().replace(/-/g, '').slice(0, 16)}`
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value)
}

function isAgentRole(value: unknown): value is AgentRole {
  return typeof value === 'string' && (AGENT_ROLES as readonly string[]).includes(value)
}

function isAgentStatus(value: unknown): value is AgentStatus {
  return typeof value === 'string' && (AGENT_STATUSES as readonly string[]).includes(value)
}

function rowToAgent(row: AgentRow): Agent {
  const agent: Agent = {
    id: row.id,
    name: row.name,
    role: row.role as AgentRole,
    status: row.status as AgentStatus,
    agentDir: row.agent_dir,
    createdAt: row.created_at,
  }
  if (row.leader_id !== null) agent.leaderId = row.leader_id
  if (row.session_id !== null) agent.sessionId = row.session_id
  return agent
}

function normalizeName(value: unknown): string {
  const name = typeof value === 'string' ? value.trim() : ''
  if (!name) {
    throw new AgentError('AGENT_NAME_INVALID', 'agent 名字不能为空', '用 1–64 个字母、数字、中文、点、下划线或短横线。')
  }
  if (!AGENT_NAME_PATTERN.test(name)) {
    throw new AgentError(
      'AGENT_NAME_INVALID',
      `agent 名字不合法：${name}`,
      '用 1–64 个字母、数字、中文、点、下划线或短横线，且不能以点或分隔符开头。',
    )
  }
  return name
}

function normalizeConfig(value: unknown): AgentConfig {
  if (value === undefined || value === null) return {}
  if (!isRecord(value)) {
    throw new AgentError('AGENT_CONFIG_INVALID', 'agent 配置必须是 JSON 对象', '例如 { "model": { "model": "deepseek-flash" } }。')
  }
  let text: string
  try {
    // 同时校验可序列化性（循环引用 / BigInt 会在这里失败）。
    text = JSON.stringify(value)
  } catch (error) {
    throw new AgentError('AGENT_CONFIG_INVALID', `agent 配置不能序列化为 JSON：${(error as Error).message}`)
  }
  if (Buffer.byteLength(text, 'utf8') > MAX_CONFIG_BYTES) {
    throw new AgentError('AGENT_CONFIG_INVALID', `agent 配置超过 ${MAX_CONFIG_BYTES} 字节上限`)
  }
  const parsed: unknown = JSON.parse(text)
  if (!isRecord(parsed)) {
    throw new AgentError('AGENT_CONFIG_INVALID', 'agent 配置必须是 JSON 对象')
  }
  return parsed as AgentConfig
}

/**
 * 数据根：显式 home > store.path 所在目录 > `AG_HOME` > `~/.agent-groups`。
 * hub 的 store 路径是 `<home>/hub.db`，所以默认与 platform/config 一致。
 */
export function resolveAgentHome(store: Store, home?: string): string {
  if (typeof home === 'string' && home.trim()) return path.resolve(home)
  const dbPath = typeof store.path === 'string' ? store.path : ''
  if (dbPath && dbPath !== ':memory:') {
    return path.dirname(path.resolve(dbPath))
  }
  const envHome = process.env.AG_HOME
  return path.resolve(envHome && envHome.trim() ? envHome : path.join(os.homedir(), '.agent-groups'))
}

/** `<home>/agents`。 */
export function agentsRootFor(home: string): string {
  return path.join(path.resolve(home), 'agents')
}

/** `<home>/agents/<name>`。这里只拼接，不做校验。 */
export function agentDirFor(home: string, name: string): string {
  return path.join(agentsRootFor(home), name)
}

function requireAgent(store: Store, agentId: Id): Agent {
  const agent = findAgent(store, agentId)
  if (!agent) {
    throw new AgentError('AGENT_NOT_FOUND', `找不到 agent：${agentId}`, '先确认 id，或列出 agents 再取。')
  }
  return agent
}

function ensureRole(role: unknown): AgentRole {
  if (!isAgentRole(role)) {
    throw new AgentError('AGENT_ROLE_INVALID', `未知 agent 角色：${String(role)}`, '角色只有 leader / niuma。')
  }
  return role
}

function writeIndividualInstructions(agentDir: string, agent: { name: string; role: AgentRole; leaderId?: Id; createdAt: Timestamp }): void {
  const file = path.join(agentDir, 'AGENTS.md')
  const lines = [
    `# ${agent.name}`,
    '',
    `- 角色：${agent.role === 'leader' ? 'leader（管理者）' : 'niuma（执行者）'}`,
    `- 所属 leader：${agent.leaderId ?? '无（直接向boss）'}`,
    `- 创建时间：${agent.createdAt}`,
    '',
    '<!-- 个体说明书：名字、角色、个人偏好。由平台生成；本文件会被 DSH 自动加载。 -->',
    '',
  ]
  try {
    fs.writeFileSync(file, lines.join('\n'), { flag: 'wx', mode: 0o644 })
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== 'EEXIST') throw error
  }
}

/** 列出 agent，按创建时间升序。 */
export function listAgents(store: Store, filter: AgentFilter = {}): Agent[] {
  const clauses: string[] = []
  const params: string[] = []
  if (filter.role !== undefined) {
    clauses.push('role = ?')
    params.push(ensureRole(filter.role))
  }
  if (filter.status !== undefined) {
    if (!isAgentStatus(filter.status)) {
      throw new AgentError('AGENT_BAD_STATUS', `未知 agent 状态：${String(filter.status)}`)
    }
    clauses.push('status = ?')
    params.push(filter.status)
  }
  if (filter.leaderId !== undefined) {
    clauses.push('leader_id = ?')
    params.push(filter.leaderId)
  }
  const where = clauses.length > 0 ? ` WHERE ${clauses.join(' AND ')}` : ''
  const rows = store.db
    .prepare(`SELECT * FROM agents${where} ORDER BY created_at ASC, rowid ASC`)
    .all(...params) as unknown as AgentRow[]
  return rows.map(rowToAgent)
}

/** 按 id 取 agent；不存在返回 undefined。 */
export function findAgent(store: Store, agentId: Id): Agent | undefined {
  if (!agentId) return undefined
  const row = store.db.prepare('SELECT * FROM agents WHERE id = ?').get(agentId) as unknown as AgentRow | undefined
  return row ? rowToAgent(row) : undefined
}

/** 按 id 取 agent；不存在抛 AGENT_NOT_FOUND。 */
export function getAgent(store: Store, agentId: Id): Agent {
  return requireAgent(store, agentId)
}

/** 按名字查（大小写不敏感，兼顾 macOS 大小写不敏感文件系统）。 */
export function findAgentByName(store: Store, name: string): Agent | undefined {
  const trimmed = typeof name === 'string' ? name.trim() : ''
  if (!trimmed) return undefined
  const row = store.db
    .prepare('SELECT * FROM agents WHERE lower(name) = lower(?) ORDER BY created_at ASC, rowid ASC LIMIT 1')
    .get(trimmed) as unknown as AgentRow | undefined
  return row ? rowToAgent(row) : undefined
}

/** leader 的下属，按创建时间升序；leaderId 必须是 leader。 */
export function listSubordinates(store: Store, leaderId: Id): Agent[] {
  const leader = requireAgent(store, leaderId)
  if (leader.role !== 'leader') {
    throw new AgentError('AGENT_LEADER_INVALID', `agent ${leader.name} 不是 leader，没有下属`, '只有 leader 能带下属。')
  }
  return listAgents(store, { leaderId })
}

/**
 * 创建 agent：校验名字/角色/归属 → 建 `<home>/agents/<name>/`（0700）与
 * `work/`、`AGENTS.md` → 写 agents 行与 agent_configs JSON。
 * 任一步失败都会把本函数新建的目录删掉，不留半个 agent。
 */
export function createAgent(store: Store, input: CreateAgentInput, options: AgentModuleOptions = {}): Agent {
  if (!isRecord(input)) {
    throw new AgentError('AGENT_NAME_INVALID', 'createAgent 需要 { name, role } 参数')
  }
  const name = normalizeName(input.name)
  const role = ensureRole(input.role)
  const home = resolveAgentHome(store, options.home)
  const agentDir = agentDirFor(home, name)

  const existing = findAgentByName(store, name)
  if (existing) {
    throw new AgentError('AGENT_NAME_TAKEN', `agent 名字已被占用：${name}`, `已有 agent ${existing.id}；换一个名字。`)
  }
  if (fs.existsSync(agentDir)) {
    throw new AgentError('AGENT_NAME_TAKEN', `agent 目录已存在：${agentDir}`, '换一个名字，或先清理该目录。')
  }

  let leaderId: Id | undefined
  if (role === 'leader') {
    if (input.leaderId !== undefined && input.leaderId !== null && String(input.leaderId).trim() !== '') {
      throw new AgentError('AGENT_LEADER_INVALID', 'leader 不能有上级', 'leaderId 只给 niuma 用。')
    }
  } else {
    if (input.leaderId === undefined || input.leaderId === null || String(input.leaderId).trim() === '') {
      throw new AgentError('AGENT_LEADER_REQUIRED', '创建 niuma 时必须指定 leaderId', '先建 leader，再由 leader 建 niuma。')
    }
    leaderId = String(input.leaderId).trim()
    const leader = findAgent(store, leaderId)
    if (!leader) {
      throw new AgentError('AGENT_LEADER_INVALID', `找不到 leader：${leaderId}`, '先建 leader 再建 niuma。')
    }
    if (leader.role !== 'leader') {
      throw new AgentError('AGENT_LEADER_INVALID', `agent ${leader.name} 不是 leader，不能作为上级`, 'niuma 只能挂在 leader 下。')
    }
  }

  const config = normalizeConfig(input.config)
  const id = newAgentId()
  const createdAt = now()
  let createdDir = false
  try {
    fs.mkdirSync(agentsRootFor(home), { recursive: true, mode: 0o700 })
    fs.mkdirSync(agentDir, { recursive: false, mode: 0o700 })
    createdDir = true
    try {
      fs.chmodSync(agentDir, 0o700)
    } catch {
      // 某些文件系统不支持 chmod，忽略。
    }
    fs.mkdirSync(path.join(agentDir, 'work'), { recursive: true, mode: 0o700 })
    writeIndividualInstructions(agentDir, { name, role, leaderId, createdAt })
    store.tx(() => {
      store.db
        .prepare(
          `INSERT INTO agents (id, name, role, leader_id, status, agent_dir, session_id, created_at)
           VALUES (?, ?, ?, ?, ?, ?, NULL, ?)`,
        )
        .run(id, name, role, leaderId ?? null, 'starting', agentDir, createdAt)
      store.db
        .prepare('INSERT INTO agent_configs (agent_id, config) VALUES (?, ?)')
        .run(id, JSON.stringify(config))
    })
  } catch (error) {
    if (createdDir) {
      try {
        fs.rmSync(agentDir, { recursive: true, force: true })
      } catch {
        // 清理失败不应覆盖原始错误。
      }
    }
    throw error
  }

  return requireAgent(store, id)
}

/** 状态流转；非法流转抛 AGENT_BAD_STATUS，同状态幂等。 */
export function setAgentStatus(store: Store, agentId: Id, status: AgentStatus): Agent {
  if (!isAgentStatus(status)) {
    throw new AgentError('AGENT_BAD_STATUS', `未知 agent 状态：${String(status)}`, `可用：${AGENT_STATUSES.join(' / ')}。`)
  }
  const agent = requireAgent(store, agentId)
  if (agent.status === status) return agent
  const allowed = AGENT_STATUS_TRANSITIONS[agent.status]
  if (!allowed.includes(status)) {
    throw new AgentError(
      'AGENT_BAD_STATUS',
      `agent ${agent.name} 不能从 ${agent.status} 转到 ${status}`,
      `允许的下一步：${allowed.join(' / ')}。`,
    )
  }
  store.db.prepare('UPDATE agents SET status = ? WHERE id = ?').run(status, agentId)
  return { ...agent, status }
}

/** 记录/清空持久化会话 id（恢复用）；sessionId 传 null 表示清空。 */
export function setAgentSession(store: Store, agentId: Id, sessionId: string | null): Agent {
  const agent = requireAgent(store, agentId)
  const next = sessionId === null ? null : String(sessionId).trim()
  if (sessionId !== null && !next) {
    throw new AgentError('AGENT_CONFIG_INVALID', 'sessionId 不能是空字符串', '要清空请显式传 null。')
  }
  store.db.prepare('UPDATE agents SET session_id = ? WHERE id = ?').run(next, agentId)
  const updated: Agent = { ...agent }
  if (next) updated.sessionId = next
  else delete updated.sessionId
  return updated
}

/** 读实例配置；没有配置行时返回 `{}`。 */
export function getAgentConfig(store: Store, agentId: Id): AgentConfig {
  requireAgent(store, agentId)
  const row = store.db.prepare('SELECT config FROM agent_configs WHERE agent_id = ?').get(agentId) as unknown as ConfigRow | undefined
  if (!row) return {}
  try {
    const parsed: unknown = JSON.parse(row.config)
    if (!isRecord(parsed)) throw new Error('not an object')
    return parsed as AgentConfig
  } catch {
    throw new AgentError('AGENT_CONFIG_INVALID', `agent ${agentId} 的配置不是合法 JSON 对象`, '重写该 agent 的配置。')
  }
}

/** 整体替换实例配置（upsert）。 */
export function writeAgentConfig(store: Store, agentId: Id, config: AgentConfig): AgentConfig {
  requireAgent(store, agentId)
  const normalized = normalizeConfig(config)
  store.db
    .prepare(
      `INSERT INTO agent_configs (agent_id, config) VALUES (?, ?)
       ON CONFLICT(agent_id) DO UPDATE SET config = excluded.config`,
    )
    .run(agentId, JSON.stringify(normalized))
  return normalized
}

/** 顶层合并更新实例配置；数组与嵌套对象整体替换。 */
export function updateAgentConfig(store: Store, agentId: Id, patch: AgentConfig): AgentConfig {
  const current = getAgentConfig(store, agentId)
  const merged = normalizeConfig({ ...current, ...normalizeConfig(patch) })
  store.db
    .prepare(
      `INSERT INTO agent_configs (agent_id, config) VALUES (?, ?)
       ON CONFLICT(agent_id) DO UPDATE SET config = excluded.config`,
    )
    .run(agentId, JSON.stringify(merged))
  return merged
}

/**
 * 删除 agent 记录与配置。默认保留目录（MVP 不做物理删除）；
 * `removeDir: true` 时才删 `<home>/agents/<name>/`，且目标必须正好在该目录下。
 */
export function deleteAgent(store: Store, agentId: Id, options: DeleteAgentOptions = {}): DeleteAgentResult {
  const agent = requireAgent(store, agentId)
  if (agent.role === 'leader') {
    const row = store.db.prepare('SELECT COUNT(*) AS n FROM agents WHERE leader_id = ?').get(agentId) as unknown as CountRow
    if (Number(row.n) > 0) {
      throw new AgentError(
        'AGENT_HAS_SUBORDINATES',
        `leader ${agent.name} 还有 ${row.n} 个下属，不能删除`,
        '先停掉并删除下属；归档前也要求下属全部停止。',
      )
    }
  }

  store.tx(() => {
    store.db.prepare('DELETE FROM agent_configs WHERE agent_id = ?').run(agentId)
    store.db.prepare('DELETE FROM agents WHERE id = ?').run(agentId)
  })

  let removedDir = false
  if (options.removeDir === true) {
    const home = resolveAgentHome(store, options.home)
    const root = path.resolve(agentsRootFor(home))
    const target = path.resolve(agent.agentDir)
    const base = path.basename(target)
    if (path.dirname(target) !== root || !base || base === '.' || base === '..') {
      throw new AgentError(
        'AGENT_DIR_UNSAFE',
        `拒绝删除不在 ${root} 下的目录：${target}`,
        'agent 记录已删除，但目录保留；请人工确认路径。',
      )
    }
    if (fs.existsSync(target)) {
      fs.rmSync(target, { recursive: true, force: true })
      removedDir = true
    }
  }

  return { agent, removedDir }
}
