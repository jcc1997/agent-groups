import { api } from './client'
import { asRecord, asNumber, asString, listOf, omitEmpty, pick, pickBool, pickString, pickNumber } from './normalize'
import type {
  Issue,
  IssueChange,
  IssueOwnerOverrideInput,
  IssueOwnerOverrideResult,
  IssuePatch,
  IssuePendingRequest,
  IssueRelatedDoc,
  Project,
  ProjectPatch,
  ProjectPlaybook,
  Task,
} from './types'
export type {
  IssueChange,
  IssueOwnerOverrideInput,
  IssueOwnerOverrideResult,
  IssuePatch,
  IssueRelatedDoc,
} from './types'

export function normalizeProject(payload: unknown): Project {
  const record = asRecord(payload)
  return {
    id: pickString(record, 'id', 'projectId', 'project_id') ?? '',
    name: pickString(record, 'name', 'title') ?? '未命名项目',
    description: pickString(record, 'description', 'desc'),
    status: (pickString(record, 'status', 'state') ?? 'active').toLowerCase(),
    repoUrl: pickString(record, 'repoUrl', 'repo_url'),
    defaultBranch: pickString(record, 'defaultBranch', 'default_branch'),
    nodeId: pickString(record, 'nodeId', 'node_id'),
    directory: pickString(record, 'directory', 'dir'),
    playbook: pickString(record, 'playbook', 'playbookContent', 'playbook_content'),
    createdAt: pickString(record, 'createdAt', 'created_at'),
    updatedAt: pickString(record, 'updatedAt', 'updated_at'),
    archivedAt: pickString(record, 'archivedAt', 'archived_at'),
  }
}

export function normalizeProjectPlaybook(
  payload: unknown,
  fallbackProjectId = '',
): ProjectPlaybook {
  const data = asRecord(payload)
  const nested = asRecord(pick(data, 'playbook'))
  const source = Object.keys(nested).length ? { ...data, ...nested } : data
  const contentRaw = source.content
  const content =
    typeof contentRaw === 'string'
      ? contentRaw
      : contentRaw === undefined || contentRaw === null
        ? ''
        : String(contentRaw)
  return {
    projectId: pickString(source, 'projectId', 'project_id') ?? fallbackProjectId,
    content,
    updatedAt: pickString(source, 'updatedAt', 'updated_at'),
  }
}

/** Only an object projection counts as a pending request (arrays/null ignored). */
export function normalizeIssuePendingRequest(raw: unknown): IssuePendingRequest | undefined {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return undefined
  const record = raw as Record<string, unknown>
  const result: IssuePendingRequest = { ...record }
  const assign = (key: keyof IssuePendingRequest, ...aliases: string[]): void => {
    const value = pickString(record, ...aliases)
    if (value !== undefined) result[key] = value
    else if (key in result && typeof result[key] !== 'string') delete result[key]
  }
  assign('messageId', 'messageId', 'message_id')
  assign('roomId', 'roomId', 'room_id')
  assign('authorId', 'authorId', 'author_id')
  assign('authorName', 'authorName', 'author_name')
  assign('kind', 'kind')
  assign('body', 'body', 'text')
  assign('createdAt', 'createdAt', 'created_at')
  assign('url', 'url')
  return result
}

export function normalizeIssue(payload: unknown): Issue {
  const record = asRecord(payload)
  const ownerAgentId = pickString(record, 'ownerAgentId', 'owner_agent_id', 'leaderId', 'leader_id')
  const rawOwnerStatus = (pickString(record, 'ownerStatus', 'owner_status') ?? '').toLowerCase()
  const ownerStatus =
    rawOwnerStatus === 'active' || rawOwnerStatus === 'left' || rawOwnerStatus === 'archived' || rawOwnerStatus === 'none'
      ? rawOwnerStatus
      : ownerAgentId
        ? 'active'
        : 'none'
  const rawInFlightIds = pick(record, 'inFlightTaskIds', 'in_flight_task_ids')
  const inFlightTaskIds = Array.isArray(rawInFlightIds)
    ? rawInFlightIds.map((value) => asString(value)).filter((value): value is string => Boolean(value))
    : []
  const inFlightTaskCount = pickNumber(record, 'inFlightTaskCount', 'in_flight_task_count') ?? inFlightTaskIds.length
  const ownerRunning = pickBool(record, 'ownerRunning', 'owner_running') ?? false
  // inFlight is derived from explicitly marked in_progress work only;
  // ownerRunning is informational and never makes an issue in flight.
  const inFlight = pickBool(record, 'inFlight', 'in_flight') ?? inFlightTaskCount > 0
  const pendingRequest = normalizeIssuePendingRequest(pick(record, 'pendingRequest', 'pending_request'))
  return {
    id: pickString(record, 'id', 'issueId', 'issue_id') ?? '',
    projectId: pickString(record, 'projectId', 'project_id') ?? '',
    number: pickNumber(record, 'number', 'issueNumber', 'issue_number') ?? 0,
    title: pickString(record, 'title', 'name') ?? '未命名 issue',
    goal: pickString(record, 'goal', 'summary') ?? '',
    frame: pickString(record, 'frame') ?? '',
    priority: (pickString(record, 'priority') ?? '').toLowerCase(),
    track: pickString(record, 'track'),
    waitingOnIssueId: pickString(record, 'waitingOnIssueId', 'waiting_on_issue_id'),
    ownerAgentId,
    ownerStatus,
    ownerName: pickString(record, 'ownerName', 'owner_name'),
    ownerRunning,
    inFlight,
    inFlightTaskIds,
    inFlightTaskCount,
    status: (pickString(record, 'status', 'state') ?? 'draft').toLowerCase(),
    acceptanceRound: pickNumber(record, 'acceptanceRound', 'acceptance_round', 'round') ?? 0,
    taskTotal: pickNumber(record, 'taskTotal', 'task_total') ?? 0,
    taskDone: pickNumber(record, 'taskDone', 'task_done') ?? 0,
    ...(pendingRequest !== undefined ? { pendingRequest } : {}),
    createdAt: pickString(record, 'createdAt', 'created_at'),
    updatedAt: pickString(record, 'updatedAt', 'updated_at'),
    closedAt: pickString(record, 'closedAt', 'closed_at'),
    archivedAt: pickString(record, 'archivedAt', 'archived_at'),
  }
}

export function normalizeTask(payload: unknown): Task {
  const record = asRecord(payload)
  const rawDepends = pick(record, 'dependsOnIds', 'depends_on_ids')
  const dependsOnIds = Array.isArray(rawDepends)
    ? rawDepends
        .map((value) => asString(value)?.trim() ?? '')
        .filter((value) => Boolean(value))
    : []
  return {
    id: pickString(record, 'id', 'taskId', 'task_id') ?? '',
    issueId: pickString(record, 'issueId', 'issue_id') ?? '',
    number: pickNumber(record, 'number', 'taskNumber', 'task_number') ?? 0,
    title: pickString(record, 'title', 'name') ?? '未命名任务',
    description: pickString(record, 'description', 'detail') ?? '',
    brief: pickString(record, 'brief') ?? '',
    completionCriteria: pickString(record, 'completionCriteria', 'completion_criteria') ?? '',
    status: (pickString(record, 'status', 'state') ?? 'backlog').toLowerCase(),
    ownerAgentId: pickString(record, 'ownerAgentId', 'owner_agent_id', 'owner') ?? undefined,
    branch: pickString(record, 'branch'),
    mrUrl: pickString(record, 'mrUrl', 'mr_url', 'mr'),
    dependsOn: pickString(record, 'dependsOn', 'depends_on'),
    dependsOnIds,
    worktree: pickString(record, 'worktree', 'worktreePath', 'worktree_path'),
    createdAt: pickString(record, 'createdAt', 'created_at'),
    updatedAt: pickString(record, 'updatedAt', 'updated_at'),
  }
}

export interface CreateProjectInput {
  name: string
  description?: string
  repoUrl?: string
  defaultBranch?: string
  nodeId?: string
  directory?: string
}

/** POST /api/v1/projects (boss; task-32 setup flow). */
export async function createProject(input: CreateProjectInput): Promise<Project> {
  const data = asRecord(
    await api.post<unknown>('/projects', {
      body: omitEmpty({
        name: input.name.trim(),
        description: input.description?.trim(),
        repoUrl: input.repoUrl?.trim(),
        defaultBranch: input.defaultBranch?.trim(),
        nodeId: input.nodeId?.trim(),
        directory: input.directory?.trim(),
      }),
      timeoutMs: 30_000,
    }),
  )
  return normalizeProject(pick(data, 'project') ?? data)
}

/** PATCH /api/v1/projects/{id}: omitted fields stay unchanged, empty strings clear. */
export async function updateProject(id: string, patch: ProjectPatch): Promise<Project> {
  const body: Record<string, unknown> = {}
  for (const key of [
    'name',
    'description',
    'repoUrl',
    'defaultBranch',
    'nodeId',
    'directory',
    'status',
  ] as const) {
    const value = patch[key]
    if (value !== undefined) body[key] = value
  }
  const data = asRecord(
    await api.patch<unknown>(`/projects/${encodeURIComponent(id)}`, {
      body,
      timeoutMs: 30_000,
    }),
  )
  return normalizeProject(pick(data, 'project') ?? data)
}

/** GET /api/v1/projects/{id}/playbook → {projectId, content, updatedAt}. */
export async function getProjectPlaybook(projectId: string): Promise<ProjectPlaybook> {
  const data = await api.get<unknown>(`/projects/${encodeURIComponent(projectId)}/playbook`)
  return normalizeProjectPlaybook(data, projectId)
}

/** PUT /api/v1/projects/{id}/playbook body {content} → {projectId, content, updatedAt}. */
export async function updateProjectPlaybook(
  projectId: string,
  content: string,
): Promise<ProjectPlaybook> {
  const data = await api.request<unknown>('PUT', `/projects/${encodeURIComponent(projectId)}/playbook`, {
    body: { content },
    timeoutMs: 30_000,
  })
  return normalizeProjectPlaybook(data, projectId)
}

export async function listProjects(): Promise<Project[]> {
  const data = await api.get<unknown>('/projects')
  return listOf(data, 'projects', 'items', 'list')
    .map(normalizeProject)
    .filter((project) => Boolean(project.id))
}

export interface ProjectDetail {
  project: Project
  issues: Issue[]
}

export async function getProject(id: string): Promise<ProjectDetail> {
  const data = await api.get<unknown>(`/projects/${encodeURIComponent(id)}`)
  const record = asRecord(data)
  return {
    project: normalizeProject(pick(record, 'project') ?? data),
    issues: listOf(record, 'issues').map(normalizeIssue).filter((item) => Boolean(item.id)),
  }
}

export async function listIssues(projectId: string): Promise<Issue[]> {
  const data = await api.get<unknown>('/issues', { query: { projectId } })
  return listOf(data, 'issues', 'items', 'list')
    .map(normalizeIssue)
    .filter((item) => Boolean(item.id))
}

/**
 * #73: normalize one issue related-document entry. `available` defaults to
 * true unless the Hub flags it missing/unavailable so older payloads keep
 * rendering as clickable links.
 */
export function normalizeIssueRelatedDoc(payload: unknown): IssueRelatedDoc {
  const record = asRecord(payload)
  const missing = pickBool(record, 'missing') ?? false
  const availableRaw = pickBool(record, 'available')
  const path = pickString(record, 'path') ?? ''
  return {
    issueId: pickString(record, 'issueId', 'issue_id'),
    path,
    title: pickString(record, 'title') ?? '',
    addedBy: pickString(record, 'addedBy', 'added_by'),
    addedAt: pickString(record, 'addedAt', 'added_at'),
    sortOrder: pickNumber(record, 'sortOrder', 'sort_order') ?? 0,
    available: availableRaw ?? !missing,
    missing,
  }
}

export function normalizeIssueRelatedDocs(payload: unknown): IssueRelatedDoc[] {
  return listOf(payload, 'docs', 'relatedDocs', 'items', 'list')
    .map(normalizeIssueRelatedDoc)
    .filter((doc) => Boolean(doc.path))
}

export interface IssueDetail {
  issue: Issue
  tasks: Task[]
  /** Detail projections returned by GET /issues/{id} (T7a). */
  project?: Project
  playbook?: string
  tracks?: string[]
  /** #73: linked project-knowledge documents (always an array). */
  relatedDocs: IssueRelatedDoc[]
}

export async function getIssue(id: string): Promise<IssueDetail> {
  const data = await api.get<unknown>(`/issues/${encodeURIComponent(id)}`)
  const record = asRecord(data)
  const projectRaw = pick(record, 'project')
  const playbookRaw = pick(record, 'playbook')
  const tracksRaw = pick(record, 'tracks')
  const tracks = Array.isArray(tracksRaw)
    ? tracksRaw
        .map((value) => asString(value)?.trim() ?? '')
        .filter((value) => Boolean(value))
    : []
  return {
    issue: normalizeIssue(pick(record, 'issue') ?? data),
    tasks: listOf(record, 'tasks').map(normalizeTask).filter((item) => Boolean(item.id)),
    ...(projectRaw && typeof projectRaw === 'object' ? { project: normalizeProject(projectRaw) } : {}),
    ...(typeof playbookRaw === 'string' ? { playbook: playbookRaw } : {}),
    ...(Array.isArray(tracksRaw) ? { tracks } : {}),
    relatedDocs: normalizeIssueRelatedDocs(pick(record, 'relatedDocs', 'related_docs')),
  }
}

/** GET /api/v1/issues/{id}/docs → {issueId, docs: IssueRelatedDoc[]}. */
export async function listIssueRelatedDocs(issueId: string): Promise<IssueRelatedDoc[]> {
  if (!issueId) throw new Error('issueId is required')
  const data = await api.get<unknown>(`/issues/${encodeURIComponent(issueId)}/docs`)
  return normalizeIssueRelatedDocs(asRecord(data))
}

export interface AddIssueRelatedDocResult {
  doc: IssueRelatedDoc
  /** False when the same (issue, path) pair was already linked (idempotent). */
  added: boolean
}

/**
 * POST /api/v1/issues/{id}/docs body `{path, title?, sortOrder?}` →
 * `{issueId, doc, added}`. `path` must be an existing project-knowledge file.
 */
export async function addIssueRelatedDoc(
  issueId: string,
  path: string,
  options: { title?: string; sortOrder?: number } = {},
): Promise<AddIssueRelatedDocResult> {
  if (!issueId) throw new Error('issueId is required')
  if (!path) throw new Error('path is required')
  const data = await api.post<unknown>(`/issues/${encodeURIComponent(issueId)}/docs`, {
    body: omitEmpty({ path, title: options.title, sortOrder: options.sortOrder }),
    timeoutMs: 20_000,
  })
  const record = asRecord(data)
  return {
    doc: normalizeIssueRelatedDoc(pick(record, 'doc') ?? data),
    added: pickBool(record, 'added') ?? false,
  }
}

export interface RemoveIssueRelatedDocResult {
  path: string
  /** False when the document was not linked to the issue (idempotent). */
  removed: boolean
}

/** DELETE /api/v1/issues/{id}/docs?path=<urlencoded> → {issueId, path, removed}. */
export async function removeIssueRelatedDoc(
  issueId: string,
  path: string,
): Promise<RemoveIssueRelatedDocResult> {
  if (!issueId) throw new Error('issueId is required')
  if (!path) throw new Error('path is required')
  const data = await api.delete<unknown>(`/issues/${encodeURIComponent(issueId)}/docs`, {
    query: { path },
    timeoutMs: 20_000,
  })
  const record = asRecord(data)
  return {
    path: pickString(record, 'path') ?? path,
    removed: pickBool(record, 'removed') ?? false,
  }
}

export async function listTasks(issueId: string): Promise<Task[]> {
  const data = await api.get<unknown>('/tasks', { query: { issueId } })
  return listOf(data, 'tasks', 'items', 'list')
    .map(normalizeTask)
    .filter((item) => Boolean(item.id))
}

export async function getTask(id: string): Promise<Task> {
  const data = await api.get<unknown>(`/tasks/${encodeURIComponent(id)}`)
  const record = asRecord(data)
  return normalizeTask(pick(record, 'task') ?? data)
}

/** POST /issues/{id}/cancel {reason?} → {issue} (N14 boss UI). */
export async function cancelIssue(id: string, reason?: string): Promise<Issue> {
  const data = await api.post<unknown>(`/issues/${encodeURIComponent(id)}/cancel`, {
    body: omitEmpty({ reason }),
    timeoutMs: 20_000,
  })
  const record = asRecord(data)
  return normalizeIssue(pick(record, 'issue') ?? data)
}

/** POST /issues/{id}/reopen → {issue} (accepted/closed only; round+1). */
export async function reopenIssue(id: string): Promise<Issue> {
  const data = await api.post<unknown>(`/issues/${encodeURIComponent(id)}/reopen`, {
    timeoutMs: 20_000,
  })
  const record = asRecord(data)
  return normalizeIssue(pick(record, 'issue') ?? data)
}

export interface CreateIssueInput {
  title: string
  goal?: string
  frame?: string
  track?: string
  priority?: string
  ownerAgentId?: string
  waitingOnIssueId?: string
}

/**
 * POST /api/v1/projects/{id}/issues → {issue}.
 *
 * Optional empty strings are omitted (omitEmpty), so a new issue only carries
 * the fields the Boss actually chose. Errors propagate as the API envelope.
 */
export async function createIssue(projectId: string, input: CreateIssueInput): Promise<Issue> {
  const data = await api.post<unknown>(`/projects/${encodeURIComponent(projectId)}/issues`, {
    body: omitEmpty({
      title: input.title.trim(),
      goal: input.goal?.trim(),
      frame: input.frame?.trim(),
      track: input.track?.trim(),
      priority: input.priority?.trim(),
      ownerAgentId: input.ownerAgentId?.trim(),
      waitingOnIssueId: input.waitingOnIssueId?.trim(),
    }),
    timeoutMs: 30_000,
  })
  const record = asRecord(data)
  return normalizeIssue(pick(record, 'issue') ?? data)
}

export function normalizeIssueChange(payload: unknown): IssueChange {
  const record = asRecord(payload)
  const rawId = pick(record, 'id', 'changeId', 'change_id')
  const id =
    typeof rawId === 'number' && Number.isFinite(rawId)
      ? rawId
      : pickNumber(record, 'id', 'changeId', 'change_id') ?? pickString(record, 'id', 'changeId', 'change_id') ?? ''
  const rawDetail = pick(record, 'detail')
  const roomId = pickString(record, 'roomId', 'room_id')
  const messageId = pickString(record, 'messageId', 'message_id')
  return {
    id,
    actorId: pickString(record, 'actorId', 'actor_id') ?? '',
    actorName: pickString(record, 'actorName', 'actor_name') ?? '',
    actorRole: (pickString(record, 'actorRole', 'actor_role') ?? '').toLowerCase(),
    isBoss: pickBool(record, 'isBoss', 'is_boss') ?? false,
    action: pickString(record, 'action') ?? '',
    summary: pickString(record, 'summary') ?? '',
    ...(rawDetail !== undefined && rawDetail !== null ? { detail: rawDetail } : {}),
    createdAt: pickString(record, 'createdAt', 'created_at') ?? '',
    ...(roomId ? { roomId } : {}),
    ...(messageId ? { messageId } : {}),
  }
}

/** GET /api/v1/issues/{id}/changes?limit=50 → {changes: IssueChange[]} (newest first). */
export async function getIssueChanges(issueId: string, limit = 50): Promise<IssueChange[]> {
  if (!issueId) throw new Error('issueId is required')
  const data = await api.get<unknown>(`/issues/${encodeURIComponent(issueId)}/changes`, {
    query: { limit },
  })
  return listOf(data, 'changes', 'items', 'list')
    .map(normalizeIssueChange)
    .filter((item) => item.id !== '' && item.id !== 0)
}

/**
 * POST /api/v1/issues/{id}/owner → {issue, previousOwnerAgentId, changed, action}.
 * `ownerAgentId: ""` releases ownership; reason + scope are required by the Hub.
 */
export async function overrideIssueOwner(
  issueId: string,
  input: IssueOwnerOverrideInput,
): Promise<IssueOwnerOverrideResult> {
  if (!issueId) throw new Error('issueId is required')
  const data = await api.post<unknown>(`/issues/${encodeURIComponent(issueId)}/owner`, {
    body: {
      ownerAgentId: input.ownerAgentId,
      reason: input.reason,
      scope: input.scope,
    },
    timeoutMs: 20_000,
  })
  const record = asRecord(data)
  return {
    issue: normalizeIssue(pick(record, 'issue') ?? data),
    previousOwnerAgentId:
      pickString(record, 'previousOwnerAgentId', 'previous_owner_agent_id') ?? '',
    changed: pickBool(record, 'changed') ?? false,
    action: pickString(record, 'action') ?? '',
  }
}

/**
 * PATCH /api/v1/issues/{id} → {issue}.
 *
 * Only keys present on the patch are sent (undefined omitted); explicit empty
 * strings clear string fields and `archived: false` clears archivedAt. Errors
 * propagate as the API envelope message.
 */
export async function updateIssue(issueId: string, patch: IssuePatch): Promise<Issue> {
  if (!issueId) throw new Error('issueId is required')
  const body: Record<string, unknown> = {}
  for (const key of [
    'title',
    'goal',
    'frame',
    'track',
    'priority',
    'waitingOnIssueId',
    'ownerAgentId',
    'status',
    'archived',
  ] as const) {
    const value = patch[key]
    if (value !== undefined) body[key] = value
  }
  const data = await api.patch<unknown>(`/issues/${encodeURIComponent(issueId)}`, {
    body,
    timeoutMs: 20_000,
  })
  const record = asRecord(data)
  return normalizeIssue(pick(record, 'issue') ?? data)
}

/** Small helper used by list rows; keeps unknown status text visible. */
export function rawString(value: unknown): string {
  return asString(value) ?? asNumber(value)?.toString() ?? ''
}
