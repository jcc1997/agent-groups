// 模块：work —— 项目 / 需求 / 任务 / 知识库注入。
//
// 边界：只碰 projects / requirements / tasks 三张表，统一通过 platform/store 的 db 与事务；
// 跨模块不读别人的表；知识库文件在 knowledge.ts 里按项目独立成 git 仓库。
//
// 用法：hub 启动时 openStore 后调用 initWork(store)；之后直接用导出的函数。
// 知识库需要额外调用 initKnowledge(store, { rootDir? }) 绑定根目录（见 knowledge.ts）。
import { randomUUID } from 'node:crypto'
import type {
  Id,
  Project,
  Requirement,
  RequirementStatus,
  Task,
  TaskNote,
  TaskStatus,
  Timestamp,
} from '../../platform/contracts.ts'
import type { Store } from '../../platform/store.ts'
import { buildInjectionPackage, type InjectionPackage } from './knowledge.ts'

export const MODULE_NAME = 'work'

// ---------------------------------------------------------------------------
// 错误：结构化错误（code / message / hint / retryable），工具层可直接转成 MCP 错误体。
// ---------------------------------------------------------------------------

export type WorkErrorCode =
  | 'VALIDATION_ERROR'
  | 'PROJECT_NOT_FOUND'
  | 'REQUIREMENT_NOT_FOUND'
  | 'REQUIREMENT_CLOSED'
  | 'REQUIREMENT_OWNED_BY_OTHER'
  | 'INVALID_REQUIREMENT_STATUS'
  | 'TASK_NOT_FOUND'
  | 'INVALID_TASK_STATUS'

export interface WorkErrorPayload {
  ok: false
  error: {
    code: WorkErrorCode
    message: string
    hint: string
    retryable: boolean
  }
}

export interface WorkErrorOptions {
  hint?: string
  retryable?: boolean
}

export class WorkError extends Error {
  readonly code: WorkErrorCode
  readonly hint: string
  readonly retryable: boolean

  constructor(code: WorkErrorCode, message: string, options: WorkErrorOptions = {}) {
    super(message)
    this.name = 'WorkError'
    this.code = code
    this.hint = options.hint ?? ''
    this.retryable = options.retryable ?? false
  }

  toPayload(): WorkErrorPayload {
    return {
      ok: false,
      error: {
        code: this.code,
        message: this.message,
        hint: this.hint,
        retryable: this.retryable,
      },
    }
  }
}

export function isWorkError(error: unknown): error is WorkError {
  return error instanceof WorkError
}

// ---------------------------------------------------------------------------
// 初始化与通用工具
// ---------------------------------------------------------------------------

let boundStore: Store | undefined

/** 绑定存储。hub 启动时调用一次；测试可对每个临时库重复调用。 */
export function initWork(store: Store): void {
  boundStore = store
}

/** 解绑（主要给测试收尾用）。 */
export function disposeWork(): void {
  boundStore = undefined
}

function db(): Store {
  if (!boundStore) {
    throw new Error('[work] 未初始化：先调用 initWork(store)')
  }
  return boundStore
}

function now(): Timestamp {
  return new Date().toISOString()
}

function newId(prefix: string): string {
  return `${prefix}_${randomUUID().replace(/-/g, '').slice(0, 14)}`
}

function requireText(value: unknown, field: string, hint?: string): string {
  if (typeof value !== 'string') {
    throw new WorkError('VALIDATION_ERROR', `${field} 必须是字符串`, {
      hint: hint ?? `请传入非空的 ${field}`,
    })
  }
  const text = value.trim()
  if (!text) {
    throw new WorkError('VALIDATION_ERROR', `${field} 不能为空`, {
      hint: hint ?? `请传入非空的 ${field}`,
    })
  }
  return text
}

function optionalText(value: unknown): string {
  return typeof value === 'string' ? value.trim() : ''
}

function str(value: unknown): string {
  return typeof value === 'string' ? value : ''
}

function nullableStr(value: unknown): string | undefined {
  return typeof value === 'string' && value !== '' ? value : undefined
}

function changedRows(result: { changes: number | bigint }): number {
  return Number(result.changes)
}

// ---------------------------------------------------------------------------
// 状态取值（运行时校验用，前端/工具层共用）
// ---------------------------------------------------------------------------

export const TASK_STATUSES: readonly TaskStatus[] = ['todo', 'in_progress', 'done', 'parked']
const TASK_STATUS_SET: ReadonlySet<string> = new Set(TASK_STATUSES)

export function isTaskStatus(value: unknown): value is TaskStatus {
  return typeof value === 'string' && TASK_STATUS_SET.has(value)
}

export const REQUIREMENT_STATUSES: readonly RequirementStatus[] = ['open', 'closed']
const REQUIREMENT_STATUS_SET: ReadonlySet<string> = new Set(REQUIREMENT_STATUSES)

export function isRequirementStatus(value: unknown): value is RequirementStatus {
  return typeof value === 'string' && REQUIREMENT_STATUS_SET.has(value)
}

// ---------------------------------------------------------------------------
// 行映射
// ---------------------------------------------------------------------------

function rowToProject(row: Record<string, unknown>): Project {
  return {
    id: str(row['id']),
    name: str(row['name']),
    description: str(row['description']),
    createdAt: str(row['created_at']),
  }
}

function rowToRequirement(row: Record<string, unknown>): Requirement {
  const requirement: Requirement = {
    id: str(row['id']),
    projectId: str(row['project_id']),
    title: str(row['title']),
    description: str(row['description']),
    goal: str(row['goal']),
    acceptance: str(row['acceptance']),
    constraints: str(row['constraints']),
    ownerAgentId: str(row['owner_agent_id']),
    status: str(row['status']) === 'closed' ? 'closed' : 'open',
    createdAt: str(row['created_at']),
  }
  const closedAt = nullableStr(row['closed_at'])
  if (closedAt) requirement.closedAt = closedAt
  return requirement
}

function parseNotes(raw: unknown): TaskNote[] {
  if (typeof raw !== 'string' || raw === '') return []
  let parsed: unknown
  try {
    parsed = JSON.parse(raw)
  } catch {
    return []
  }
  if (!Array.isArray(parsed)) return []
  const notes: TaskNote[] = []
  for (const item of parsed) {
    if (typeof item !== 'object' || item === null) continue
    const record = item as Record<string, unknown>
    const authorId = str(record['authorId'])
    const text = str(record['text'])
    const ts = str(record['ts'])
    if (!authorId || !text) continue
    notes.push({ authorId, text, ts })
  }
  return notes
}

function rowToTask(row: Record<string, unknown>): Task {
  const task: Task = {
    id: str(row['id']),
    requirementId: str(row['requirement_id']),
    title: str(row['title']),
    description: str(row['description']),
    status: isTaskStatus(row['status']) ? row['status'] : 'todo',
    notes: parseNotes(row['notes']),
    createdAt: str(row['created_at']),
    updatedAt: str(row['updated_at']),
  }
  const assignee = nullableStr(row['assignee_agent_id'])
  if (assignee) task.assigneeAgentId = assignee
  return task
}

const PROJECT_COLUMNS = 'id, name, description, created_at'
const REQUIREMENT_COLUMNS =
  'id, project_id, title, description, goal, acceptance, constraints, owner_agent_id, status, created_at, closed_at'
const TASK_COLUMNS =
  'id, requirement_id, title, description, status, assignee_agent_id, notes, created_at, updated_at'

// ---------------------------------------------------------------------------
// 项目
// ---------------------------------------------------------------------------

export interface CreateProjectInput {
  name: string
  description?: string
}

export function createProject(input: CreateProjectInput): Project {
  const name = requireText(input?.name, 'name', '项目名不能为空')
  const project: Project = {
    id: newId('p'),
    name,
    description: optionalText(input?.description),
    createdAt: now(),
  }
  const store = db()
  store.tx(() => {
    store.db
      .prepare('INSERT INTO projects (id, name, description, created_at) VALUES (?, ?, ?, ?)')
      .run(project.id, project.name, project.description, project.createdAt)
  })
  return project
}

export function getProject(projectId: string): Project {
  const id = requireText(projectId, 'projectId')
  const row = db().db.prepare(`SELECT ${PROJECT_COLUMNS} FROM projects WHERE id = ?`).get(id)
  if (!row) {
    throw new WorkError('PROJECT_NOT_FOUND', `项目不存在：${id}`, {
      hint: '先用 createProject 创建项目，或检查 projectId',
    })
  }
  return rowToProject(row)
}

export function listProjects(): Project[] {
  const rows = db().db.prepare(`SELECT ${PROJECT_COLUMNS} FROM projects ORDER BY created_at ASC, rowid ASC`).all()
  return rows.map(rowToProject)
}

// ---------------------------------------------------------------------------
// 需求
// ---------------------------------------------------------------------------

export interface CreateRequirementInput {
  projectId: Id
  ownerAgentId: Id
  title: string
  description?: string
  goal?: string
  acceptance?: string
  constraints?: string
}

function findRequirement(requirementId: string): Requirement | undefined {
  const row = db()
    .db.prepare(`SELECT ${REQUIREMENT_COLUMNS} FROM requirements WHERE id = ?`)
    .get(requirementId)
  return row ? rowToRequirement(row) : undefined
}

function mustRequirement(requirementId: string): Requirement {
  const requirement = findRequirement(requireText(requirementId, 'requirementId'))
  if (!requirement) {
    throw new WorkError('REQUIREMENT_NOT_FOUND', `需求不存在：${requirementId}`, {
      hint: '先用 createRequirement 创建需求，或检查 requirementId',
    })
  }
  return requirement
}

function requirementClosed(requirementId: string): WorkError {
  return new WorkError('REQUIREMENT_CLOSED', `需求已关闭：${requirementId}`, {
    hint: '已关闭的需求不能再认领、转交或新建任务；验收通过后需求才关闭',
  })
}

export function createRequirement(input: CreateRequirementInput): Requirement {
  const projectId = requireText(input?.projectId, 'projectId')
  const ownerAgentId = requireText(input?.ownerAgentId, 'ownerAgentId', '需求必须有唯一负责人 leader')
  const title = requireText(input?.title, 'title', '需求标题不能为空')
  const store = db()

  return store.tx(() => {
    const projectRow = store.db.prepare('SELECT id FROM projects WHERE id = ?').get(projectId)
    if (!projectRow) {
      throw new WorkError('PROJECT_NOT_FOUND', `项目不存在：${projectId}`, {
        hint: '需求必须挂在已创建的项目下',
      })
    }
    const requirement: Requirement = {
      id: newId('req'),
      projectId,
      title,
      description: optionalText(input?.description),
      goal: optionalText(input?.goal),
      acceptance: optionalText(input?.acceptance),
      constraints: optionalText(input?.constraints),
      ownerAgentId,
      status: 'open',
      createdAt: now(),
    }
    store.db
      .prepare(
        `INSERT INTO requirements
          (id, project_id, title, description, goal, acceptance, constraints, owner_agent_id, status, created_at, closed_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
      )
      .run(
        requirement.id,
        requirement.projectId,
        requirement.title,
        requirement.description,
        requirement.goal,
        requirement.acceptance,
        requirement.constraints,
        requirement.ownerAgentId,
        requirement.status,
        requirement.createdAt,
      )
    return requirement
  })
}

export function getRequirement(requirementId: string): Requirement {
  return mustRequirement(requirementId)
}

export interface ListRequirementsOptions {
  status?: RequirementStatus
}

export function listRequirements(
  projectId: string,
  options: ListRequirementsOptions = {},
): Requirement[] {
  const id = requireText(projectId, 'projectId')
  const status = options?.status
  if (status !== undefined && !isRequirementStatus(status)) {
    throw new WorkError('INVALID_REQUIREMENT_STATUS', `需求状态非法：${String(status)}`, {
      hint: `可用值：${REQUIREMENT_STATUSES.join(' / ')}`,
    })
  }
  const store = db()
  const projectRow = store.db.prepare('SELECT id FROM projects WHERE id = ?').get(id)
  if (!projectRow) {
    throw new WorkError('PROJECT_NOT_FOUND', `项目不存在：${id}`, {
      hint: '先创建项目，或检查 projectId',
    })
  }
  const rows = status
    ? store.db
        .prepare(
          `SELECT ${REQUIREMENT_COLUMNS} FROM requirements
           WHERE project_id = ? AND status = ?
           ORDER BY created_at ASC, rowid ASC`,
        )
        .all(id, status)
    : store.db
        .prepare(
          `SELECT ${REQUIREMENT_COLUMNS} FROM requirements
           WHERE project_id = ?
           ORDER BY created_at ASC, rowid ASC`,
        )
        .all(id)
  return rows.map(rowToRequirement)
}

export interface ClaimRequirementResult {
  requirement: Requirement
  injectionPackage: InjectionPackage
}

/**
 * 认领需求：只有需求的 owner 能认领；返回需求 + 知识库注入包（M4 前是占位）。
 * 已关闭的需求不能认领。
 */
export function claimRequirement(requirementId: string, agentId: string): ClaimRequirementResult {
  const requirement = mustRequirement(requireText(requirementId, 'requirementId'))
  const claimant = requireText(agentId, 'agentId')
  if (requirement.status === 'closed') {
    throw requirementClosed(requirement.id)
  }
  if (requirement.ownerAgentId !== claimant) {
    throw new WorkError(
      'REQUIREMENT_OWNED_BY_OTHER',
      `需求 ${requirement.id} 的负责人是 ${requirement.ownerAgentId}，不是 ${claimant}`,
      { hint: '需求转交只能由boss发起；先确认需求归属' },
    )
  }
  return {
    requirement,
    injectionPackage: kbContext(requirement.projectId, requirement.id),
  }
}

/** 转交需求负责人。权限（只有boss能转交）由工具层校验。 */
export function transferRequirement(requirementId: string, newOwnerAgentId: string): Requirement {
  const id = requireText(requirementId, 'requirementId')
  const newOwner = requireText(newOwnerAgentId, 'newOwnerAgentId', '新负责人不能为空')
  const store = db()
  return store.tx(() => {
    const requirement = mustRequirement(id)
    if (requirement.status === 'closed') throw requirementClosed(requirement.id)
    if (requirement.ownerAgentId === newOwner) return requirement
    store.db
      .prepare('UPDATE requirements SET owner_agent_id = ? WHERE id = ?')
      .run(newOwner, requirement.id)
    return { ...requirement, ownerAgentId: newOwner }
  })
}

/**
 * 关闭需求。唯一触发途径是boss验收通过（由编排层调用）。
 * 幂等：重复关闭返回同一个 closedAt，不刷新时间。
 */
export interface UpdateRequirementPatch {
  title?: string
  description?: string
  goal?: string
  acceptance?: string
  constraints?: string
}

/** 方向变更时改需求口径；不改负责人与状态。 */
export function updateRequirement(requirementId: string, patch: UpdateRequirementPatch): Requirement {
  const id = requireText(requirementId, 'requirementId')
  const fields: ('title' | 'description' | 'goal' | 'acceptance' | 'constraints')[] = [
    'title',
    'description',
    'goal',
    'acceptance',
    'constraints',
  ]
  const present = fields.filter((field) => patch?.[field] !== undefined)
  if (present.length === 0) {
    throw new WorkError('VALIDATION_ERROR', '没有要更新的字段', {
      hint: '至少传 title / description / goal / acceptance / constraints 之一',
    })
  }
  const values: Record<string, string> = {}
  for (const field of present) {
    const value = patch[field]
    values[field] = field === 'title' ? requireText(value, 'title', '需求标题不能为空') : optionalText(value)
  }
  const store = db()
  return store.tx(() => {
    const requirement = mustRequirement(id)
    if (requirement.status === 'closed') throw requirementClosed(requirement.id)
    const next: Requirement = { ...requirement, ...values }
    store.db
      .prepare('UPDATE requirements SET title = ?, description = ?, goal = ?, acceptance = ?, constraints = ? WHERE id = ?')
      .run(next.title, next.description, next.goal, next.acceptance, next.constraints, requirement.id)
    return next
  })
}

export function closeRequirement(requirementId: string): Requirement {
  const id = requireText(requirementId, 'requirementId')
  const store = db()
  return store.tx(() => {
    const requirement = mustRequirement(id)
    if (requirement.status === 'closed') return requirement
    const closedAt = now()
    store.db
      .prepare("UPDATE requirements SET status = 'closed', closed_at = ? WHERE id = ?")
      .run(closedAt, requirement.id)
    return { ...requirement, status: 'closed', closedAt }
  })
}

// ---------------------------------------------------------------------------
// 任务
// ---------------------------------------------------------------------------

export interface CreateTaskInput {
  requirementId: Id
  title: string
  description?: string
  assigneeAgentId?: Id | null
}

function findTask(taskId: string): Task | undefined {
  const row = db().db.prepare(`SELECT ${TASK_COLUMNS} FROM tasks WHERE id = ?`).get(taskId)
  return row ? rowToTask(row) : undefined
}

function mustTask(taskId: string): Task {
  const id = requireText(taskId, 'taskId')
  const task = findTask(id)
  if (!task) {
    throw new WorkError('TASK_NOT_FOUND', `任务不存在：${id}`, {
      hint: '先按需求列出任务，或检查 taskId',
    })
  }
  return task
}

export function createTask(input: CreateTaskInput): Task {
  const requirementId = requireText(input?.requirementId, 'requirementId')
  const title = requireText(input?.title, 'title', '任务标题不能为空')
  const rawAssignee = input?.assigneeAgentId
  const assignee =
    rawAssignee === undefined || rawAssignee === null
      ? undefined
      : requireText(rawAssignee, 'assigneeAgentId', '负责人必须是 agent id，或留空表示 leader 自己做')
  const store = db()
  return store.tx(() => {
    const requirement = mustRequirement(requirementId)
    if (requirement.status === 'closed') throw requirementClosed(requirement.id)
    const ts = now()
    const task: Task = {
      id: newId('task'),
      requirementId: requirement.id,
      title,
      description: optionalText(input?.description),
      status: 'todo',
      notes: [],
      createdAt: ts,
      updatedAt: ts,
    }
    if (assignee) task.assigneeAgentId = assignee
    store.db
      .prepare(
        `INSERT INTO tasks
          (id, requirement_id, title, description, status, assignee_agent_id, notes, created_at, updated_at)
         VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
      )
      .run(
        task.id,
        task.requirementId,
        task.title,
        task.description,
        task.status,
        task.assigneeAgentId ?? null,
        JSON.stringify(task.notes),
        task.createdAt,
        task.updatedAt,
      )
    return task
  })
}

export function getTask(taskId: string): Task {
  return mustTask(taskId)
}

export function listTasks(requirementId: string): Task[] {
  const id = requireText(requirementId, 'requirementId')
  mustRequirement(id)
  const rows = db()
    .db.prepare(
      `SELECT ${TASK_COLUMNS} FROM tasks
       WHERE requirement_id = ?
       ORDER BY created_at ASC, rowid ASC`,
    )
    .all(id)
  return rows.map(rowToTask)
}

/** 改任务标题/描述（方向变更时重排任务用）。状态与负责人用各自接口。 */
export function updateTask(taskId: string, patch: { title?: string; description?: string }): Task {
  const id = requireText(taskId, 'taskId')
  const title = patch?.title === undefined ? undefined : requireText(patch.title, 'title', '任务标题不能为空')
  const description = patch?.description === undefined ? undefined : optionalText(patch.description)
  if (title === undefined && description === undefined) {
    throw new WorkError('VALIDATION_ERROR', '没有要更新的字段', { hint: '至少传 title 或 description' })
  }
  const store = db()
  return store.tx(() => {
    const task = mustTask(id)
    const updatedAt = now()
    const next: Task = { ...task, updatedAt }
    if (title !== undefined) next.title = title
    if (description !== undefined) next.description = description
    const result = store.db
      .prepare('UPDATE tasks SET title = ?, description = ?, updated_at = ? WHERE id = ?')
      .run(next.title, next.description, updatedAt, task.id)
    if (changedRows(result) === 0) {
      throw new WorkError('TASK_NOT_FOUND', `任务不存在：${task.id}`, { hint: '任务可能已被删除' })
    }
    return next
  })
}

export function updateTaskStatus(taskId: string, status: TaskStatus): Task {
  const id = requireText(taskId, 'taskId')
  if (!isTaskStatus(status)) {
    throw new WorkError('INVALID_TASK_STATUS', `任务状态非法：${String(status)}`, {
      hint: `可用值：${TASK_STATUSES.join(' / ')}`,
    })
  }
  const store = db()
  return store.tx(() => {
    const task = mustTask(id)
    const updatedAt = now()
    const result = store.db
      .prepare('UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?')
      .run(status, updatedAt, task.id)
    if (changedRows(result) === 0) {
      throw new WorkError('TASK_NOT_FOUND', `任务不存在：${task.id}`, { hint: '任务可能已被删除' })
    }
    return { ...task, status, updatedAt }
  })
}

/** 改负责人；传 null 表示清空（leader 自己做）。 */
export function updateTaskAssignee(taskId: string, assigneeAgentId: string | null): Task {
  const id = requireText(taskId, 'taskId')
  const assignee =
    assigneeAgentId === null
      ? null
      : requireText(assigneeAgentId, 'assigneeAgentId', '负责人必须是 agent id，或传 null 清空')
  const store = db()
  return store.tx(() => {
    const task = mustTask(id)
    const updatedAt = now()
    const result = store.db
      .prepare('UPDATE tasks SET assignee_agent_id = ?, updated_at = ? WHERE id = ?')
      .run(assignee, updatedAt, task.id)
    if (changedRows(result) === 0) {
      throw new WorkError('TASK_NOT_FOUND', `任务不存在：${task.id}`, { hint: '任务可能已被删除' })
    }
    const updated: Task = { ...task, updatedAt }
    if (assignee) updated.assigneeAgentId = assignee
    else delete updated.assigneeAgentId
    return updated
  })
}

/** 追加一条进度备注；作者与时间由平台写入，agent 不能伪造。 */
export function addTaskNote(taskId: string, authorId: string, text: string): Task {
  const id = requireText(taskId, 'taskId')
  const author = requireText(authorId, 'authorId')
  const noteText = requireText(text, 'text', '进度备注不能为空')
  const store = db()
  return store.tx(() => {
    const task = mustTask(id)
    const ts = now()
    const note: TaskNote = { authorId: author, text: noteText, ts }
    const notes = [...task.notes, note]
    const result = store.db
      .prepare('UPDATE tasks SET notes = ?, updated_at = ? WHERE id = ?')
      .run(JSON.stringify(notes), ts, task.id)
    if (changedRows(result) === 0) {
      throw new WorkError('TASK_NOT_FOUND', `任务不存在：${task.id}`, { hint: '任务可能已被删除' })
    }
    return { ...task, notes, updatedAt: ts }
  })
}

/** 删除任务，返回删除前的快照（便于工具层回执与审计）。 */
export function deleteTask(taskId: string): Task {
  const id = requireText(taskId, 'taskId')
  const store = db()
  return store.tx(() => {
    const task = mustTask(id)
    const result = store.db.prepare('DELETE FROM tasks WHERE id = ?').run(task.id)
    if (changedRows(result) === 0) {
      throw new WorkError('TASK_NOT_FOUND', `任务不存在：${task.id}`, { hint: '任务可能已被删除' })
    }
    return task
  })
}

// ---------------------------------------------------------------------------
// 知识库注入与知识库 API
// ---------------------------------------------------------------------------
//
// 实现与文件布局在 ./knowledge.ts（一个项目一个 git 仓库，记忆一条一个文件）。
// 这里保留 kbContext(projectId, requirementId?) 的旧签名与 InjectionPackage 字段：
//   - 参数校验仍是 WorkError（保持 claimRequirement / 老调用方兼容）；
//   - 内容改为真实注入包（MEMORY.md ≤2KB、最近 8 条记忆、未完成任务 ≤10、总预算 8KB）；
//   - 其余 kb_* / memory_capture 能力原样 re-export，hub 统一从 modules/work/index.ts 引入。

export {
  KB_INJECTION_BUDGET_BYTES,
  KB_MEMORY_INDEX_MAX_BYTES,
  KB_OPEN_TASK_LIMIT,
  KB_READ_MAX_LINES,
  KB_RECENT_MEMORY_LIMIT,
  KB_SEARCH_DEFAULT_LIMIT,
  KB_SEARCH_MAX_LIMIT,
  KnowledgeError,
  MEMORY_KINDS,
  buildInjectionPackage,
  disposeKnowledge,
  initKnowledge,
  isKnowledgeError,
  kbIndex,
  kbRead,
  kbSearch,
  knowledgeDirFor,
  knowledgeRootDir,
  memoryCapture,
} from './knowledge.ts'
export type {
  InjectionMemorySummary,
  InjectionPackage,
  InjectionPackageScope,
  InjectionPackageSummary,
  InjectionTaskSummary,
  KbReadRange,
  KbReadResult,
  KbSearchHit,
  KbSearchOptions,
  KbSearchResult,
  KnowledgeEntry,
  KnowledgeEntryType,
  KnowledgeErrorCode,
  KnowledgeErrorPayload,
  KnowledgeInitOptions,
  MemoryCaptureInput,
  MemoryCaptureResult,
  MemoryKind,
} from './knowledge.ts'

/**
 * 知识库注入包。
 *
 * requirementId 可选：不传时只给项目级内容（没有 openTasks / requirementReadme）。
 * 参数为空仍抛 WorkError('VALIDATION_ERROR')，与旧接口一致。
 */
export function kbContext(projectId: string, requirementId?: string): InjectionPackage {
  const project = requireText(projectId, 'projectId')
  const requirement = requirementId === undefined ? undefined : requireText(requirementId, 'requirementId')
  return buildInjectionPackage(project, requirement, boundStore)
}

