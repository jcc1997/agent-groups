import { api } from './client'
import { asRecord, asNumber, asString, listOf, omitEmpty, pick, pickBool, pickString, pickNumber } from './normalize'
import type { Project, Requirement, Task } from './types'

function normalizeProject(payload: unknown): Project {
  const record = asRecord(payload)
  return {
    id: pickString(record, 'id', 'projectId', 'project_id') ?? '',
    name: pickString(record, 'name', 'title') ?? '未命名项目',
    description: pickString(record, 'description', 'desc'),
    status: (pickString(record, 'status', 'state') ?? 'active').toLowerCase(),
    createdAt: pickString(record, 'createdAt', 'created_at'),
    updatedAt: pickString(record, 'updatedAt', 'updated_at'),
    archivedAt: pickString(record, 'archivedAt', 'archived_at'),
  }
}

export function normalizeRequirement(payload: unknown): Requirement {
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
  // ownerRunning is informational and never makes a requirement in flight.
  const inFlight = pickBool(record, 'inFlight', 'in_flight') ?? inFlightTaskCount > 0
  return {
    id: pickString(record, 'id', 'requirementId', 'requirement_id') ?? '',
    projectId: pickString(record, 'projectId', 'project_id') ?? '',
    title: pickString(record, 'title', 'name') ?? '未命名需求',
    goal: pickString(record, 'goal', 'summary') ?? '',
    acceptance: pickString(record, 'acceptance', 'acceptanceCriteria', 'acceptance_criteria') ?? '',
    constraints: pickString(record, 'constraints', 'constraint') ?? '',
    ownerAgentId,
    ownerStatus,
    ownerName: pickString(record, 'ownerName', 'owner_name'),
    ownerRunning,
    inFlight,
    inFlightTaskIds,
    inFlightTaskCount,
    status: (pickString(record, 'status', 'state') ?? 'draft').toLowerCase(),
    acceptanceRound: pickNumber(record, 'acceptanceRound', 'acceptance_round', 'round') ?? 0,
    createdAt: pickString(record, 'createdAt', 'created_at'),
    updatedAt: pickString(record, 'updatedAt', 'updated_at'),
    closedAt: pickString(record, 'closedAt', 'closed_at'),
  }
}

export function normalizeTask(payload: unknown): Task {
  const record = asRecord(payload)
  return {
    id: pickString(record, 'id', 'taskId', 'task_id') ?? '',
    requirementId: pickString(record, 'requirementId', 'requirement_id') ?? '',
    title: pickString(record, 'title', 'name') ?? '未命名任务',
    description: pickString(record, 'description', 'detail'),
    status: (pickString(record, 'status', 'state') ?? 'backlog').toLowerCase(),
    ownerAgentId: pickString(record, 'ownerAgentId', 'owner_agent_id', 'owner') ?? undefined,
    branch: pickString(record, 'branch'),
    mrUrl: pickString(record, 'mrUrl', 'mr_url', 'mr'),
    dependsOn: pickString(record, 'dependsOn', 'depends_on'),
    worktree: pickString(record, 'worktree', 'worktreePath', 'worktree_path'),
    createdAt: pickString(record, 'createdAt', 'created_at'),
    updatedAt: pickString(record, 'updatedAt', 'updated_at'),
  }
}

export interface CreateProjectInput {
  name: string
  description?: string
}

/** POST /api/v1/projects (boss; task-32 setup flow). */
export async function createProject(input: CreateProjectInput): Promise<Project> {
  const data = asRecord(
    await api.post<unknown>('/projects', {
      body: omitEmpty({ name: input.name.trim(), description: input.description?.trim() }),
      timeoutMs: 30_000,
    }),
  )
  return normalizeProject(pick(data, 'project') ?? data)
}

export async function listProjects(): Promise<Project[]> {
  const data = await api.get<unknown>('/projects')
  return listOf(data, 'projects', 'items', 'list')
    .map(normalizeProject)
    .filter((project) => Boolean(project.id))
}

export interface ProjectDetail {
  project: Project
  requirements: Requirement[]
}

export async function getProject(id: string): Promise<ProjectDetail> {
  const data = await api.get<unknown>(`/projects/${encodeURIComponent(id)}`)
  const record = asRecord(data)
  return {
    project: normalizeProject(pick(record, 'project') ?? data),
    requirements: listOf(record, 'requirements').map(normalizeRequirement).filter((item) => Boolean(item.id)),
  }
}

export async function listRequirements(projectId: string): Promise<Requirement[]> {
  const data = await api.get<unknown>('/requirements', { query: { projectId } })
  return listOf(data, 'requirements', 'items', 'list')
    .map(normalizeRequirement)
    .filter((item) => Boolean(item.id))
}

export interface RequirementDetail {
  requirement: Requirement
  tasks: Task[]
}

export async function getRequirement(id: string): Promise<RequirementDetail> {
  const data = await api.get<unknown>(`/requirements/${encodeURIComponent(id)}`)
  const record = asRecord(data)
  return {
    requirement: normalizeRequirement(pick(record, 'requirement') ?? data),
    tasks: listOf(record, 'tasks').map(normalizeTask).filter((item) => Boolean(item.id)),
  }
}

export async function listTasks(requirementId: string): Promise<Task[]> {
  const data = await api.get<unknown>('/tasks', { query: { requirementId } })
  return listOf(data, 'tasks', 'items', 'list')
    .map(normalizeTask)
    .filter((item) => Boolean(item.id))
}

export async function getTask(id: string): Promise<Task> {
  const data = await api.get<unknown>(`/tasks/${encodeURIComponent(id)}`)
  const record = asRecord(data)
  return normalizeTask(pick(record, 'task') ?? data)
}

/** POST /requirements/{id}/cancel {reason?} → {requirement} (N14 boss UI). */
export async function cancelRequirement(id: string, reason?: string): Promise<Requirement> {
  const data = await api.post<unknown>(`/requirements/${encodeURIComponent(id)}/cancel`, {
    body: omitEmpty({ reason }),
    timeoutMs: 20_000,
  })
  const record = asRecord(data)
  return normalizeRequirement(pick(record, 'requirement') ?? data)
}

/** POST /requirements/{id}/reopen → {requirement} (accepted/closed only; round+1). */
export async function reopenRequirement(id: string): Promise<Requirement> {
  const data = await api.post<unknown>(`/requirements/${encodeURIComponent(id)}/reopen`, {
    timeoutMs: 20_000,
  })
  const record = asRecord(data)
  return normalizeRequirement(pick(record, 'requirement') ?? data)
}

/** Small helper used by list rows; keeps unknown status text visible. */
export function rawString(value: unknown): string {
  return asString(value) ?? asNumber(value)?.toString() ?? ''
}
