import { ApiError, errorMessage } from './client'
import {
  createAgent,
  getAgentDetail,
  listAgents,
  patchAgentConfigResult,
  startAgent,
  stopAgent,
  type AgentConfigPatchResult,
  type AgentDetail,
} from './agents'
import type { Agent } from './types'

/**
 * Boss-side team (niuma) API — lead ruling (2026-12-10, remediation):
 * one generic agents API, no separate worker endpoints.
 *
 * - GET  /api/v1/agents?leaderId=&role=      → {agents:[Agent]}
 * - POST /api/v1/agents {name, role:"niuma", leaderId, runtime?, model?,
 *        roleTemplate?, prompt?, skills?, defaultProjectId?,
 *        language?, inheritLeaderConfig?}    → {agent, token?, roomId}
 * - POST /api/v1/agents/{id}/start|stop     → {agent}   (generic, niuma too)
 * - PATCH /api/v1/agents/{id}/config        → {agent, config, roomId}
 * - GET  /api/v1/agents/{id}                → {agent, config, roomId, currentRoomId,
 *        workspace/worktree/branch fields} (read-only display)
 *
 * Workspace/worktree fields are read via agent detail (lead ruling Q3).
 */

export interface WorkerInput {
  /** Display name; omit/blank lets the hub generate one from the slug. */
  name?: string
  nodeId?: string
  runtime?: string
  model?: string
  roleTemplate?: 'general' | 'dev' | 'qa'
  projectId?: string
  prompt?: string
  skills?: string[]
  inherit?: boolean
  language?: string
  config?: Record<string, unknown>
}

export const ROLE_TEMPLATE_OPTIONS = [
  { id: 'general', label: '通用' },
  { id: 'dev', label: '开发' },
  { id: 'qa', label: 'QA' },
] as const

export function workersFromAgents(agents: Agent[], leaderId: string): Agent[] {
  return agents.filter((agent) => agent.leaderId === leaderId && agent.role !== 'leader')
}

/** GET /agents?leaderId=&role=niuma (additive filters; older hubs ignore them). */
export async function listWorkers(leaderId: string): Promise<Agent[]> {
  const agents = await listAgents({ leaderId, role: 'niuma' })
  return workersFromAgents(agents, leaderId)
}

/** Generic POST /agents with role=niuma + leaderId (lead ruling Q1). */
export async function createWorker(leaderId: string, input: WorkerInput): Promise<Agent> {
  return createAgent({
    ...(input.name?.trim() ? { name: input.name.trim() } : {}),
    role: 'niuma',
    leaderId,
    nodeId: input.nodeId,
    runtime: input.runtime ?? '',
    model: input.model,
    ...(input.roleTemplate ? { roleTemplate: input.roleTemplate } : {}),
    ...(input.projectId ? { defaultProjectId: input.projectId } : {}),
    ...(input.prompt ? { prompt: input.prompt } : {}),
    ...(input.skills?.length ? { skills: input.skills } : {}),
    ...(input.inherit !== undefined ? { inheritLeaderConfig: input.inherit } : {}),
    ...(input.language ? { language: input.language } : {}),
    ...(input.config ? { config: input.config } : {}),
  })
}

export async function startWorker(id: string): Promise<Agent | undefined> {
  return startAgent(id)
}

export async function stopWorker(id: string): Promise<Agent | undefined> {
  return stopAgent(id)
}

export async function updateWorkerConfig(
  id: string,
  patch: Record<string, unknown>,
): Promise<AgentConfigPatchResult> {
  return patchAgentConfigResult(id, patch)
}

export async function getWorkerDetail(id: string): Promise<AgentDetail> {
  return getAgentDetail(id)
}

/** Route/feature not yet shipped (team create is an existing POST /agents, so rare). */
export function isTeamApiUnavailable(error: unknown): boolean {
  if (error instanceof ApiError) {
    return error.code === 'NOT_FOUND' || error.status === 404 || error.status === 405
  }
  return false
}

export function teamErrorText(error: unknown): string {
  return errorMessage(error)
}

export function isWorker(agent: Agent): boolean {
  return agent.role !== 'leader'
}
