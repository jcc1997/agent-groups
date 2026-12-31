import { api } from './client'
import { asNumber, asRecord, listOf, pick, pickString } from './normalize'
import type {
  AgentKnowledgeHit,
  AgentKnowledgeSearchResult,
  AgentKnowledgeTree,
  KnowledgeFile,
  KnowledgeFileContent,
  KnowledgeFileWriteResult,
  KnowledgeTree,
} from './types'

/** Keep file content verbatim (markdown indentation/newlines are significant). */
function rawText(value: unknown): string | undefined {
  return typeof value === 'string' ? value : undefined
}

function normalizeFile(payload: unknown): KnowledgeFile {
  const record = asRecord(payload)
  return {
    path: pickString(record, 'path', 'file', 'name') ?? '',
    bytes: asNumber(pick(record, 'bytes', 'size')) ?? 0,
    modifiedAt: pickString(record, 'modifiedAt', 'modified_at', 'updatedAt', 'updated_at'),
  }
}

export async function getKnowledgeTree(projectId: string): Promise<KnowledgeTree> {
  const data = await api.get<unknown>(`/projects/${encodeURIComponent(projectId)}/knowledge/tree`)
  const record = asRecord(data)
  return {
    projectId: pickString(record, 'projectId', 'project_id') ?? projectId,
    files: listOf(record, 'files', 'items', 'list')
      .map(normalizeFile)
      .filter((file) => Boolean(file.path)),
  }
}

export async function getKnowledgeFile(projectId: string, path: string): Promise<KnowledgeFileContent> {
  const data = await api.get<unknown>(`/projects/${encodeURIComponent(projectId)}/knowledge/file`, {
    query: { path },
  })
  const record = asRecord(data)
  return {
    path: pickString(record, 'path') ?? path,
    content: rawText(pick(record, 'content', 'text')) ?? '',
    bytes: asNumber(pick(record, 'bytes', 'size')) ?? 0,
    ...(pickString(record, 'updatedAt', 'updated_at')
      ? { updatedAt: pickString(record, 'updatedAt', 'updated_at') }
      : {}),
  }
}

/** GET /api/v1/agents/{id}/knowledge/tree — Boss read of an agent's private root. */
export async function getAgentKnowledgeTree(agentId: string): Promise<AgentKnowledgeTree> {
  const data = await api.get<unknown>(`/agents/${encodeURIComponent(agentId)}/knowledge/tree`)
  const record = asRecord(data)
  return {
    agentId: pickString(record, 'agentId', 'agent_id') ?? agentId,
    files: listOf(record, 'files', 'items', 'list')
      .map(normalizeFile)
      .filter((file) => Boolean(file.path)),
  }
}

/** GET /api/v1/agents/{id}/knowledge/file?path=... — read one private document. */
export async function getAgentKnowledgeFile(agentId: string, path: string): Promise<KnowledgeFileContent> {
  const data = await api.get<unknown>(`/agents/${encodeURIComponent(agentId)}/knowledge/file`, {
    query: { path },
  })
  const record = asRecord(data)
  return {
    path: pickString(record, 'path') ?? path,
    content: rawText(pick(record, 'content', 'text')) ?? '',
    bytes: asNumber(pick(record, 'bytes', 'size')) ?? 0,
    ...(pickString(record, 'updatedAt', 'updated_at')
      ? { updatedAt: pickString(record, 'updatedAt', 'updated_at') }
      : {}),
  }
}

function normalizeAgentHit(payload: unknown): AgentKnowledgeHit {
  const record = asRecord(payload)
  const hit: AgentKnowledgeHit = { path: pickString(record, 'path', 'file', 'name') ?? '' }
  const snippet = pickString(record, 'snippet', 'excerpt', 'preview', 'text')
  if (snippet) hit.snippet = snippet
  const line = asNumber(pick(record, 'line', 'lineNumber', 'line_number'))
  if (line !== undefined) hit.line = line
  return hit
}

/** GET /api/v1/agents/{id}/knowledge/search?q=...&limit=... — keyword search. */
export async function searchAgentKnowledge(
  agentId: string,
  query: string,
  limit = 20,
): Promise<AgentKnowledgeSearchResult> {
  const data = await api.get<unknown>(`/agents/${encodeURIComponent(agentId)}/knowledge/search`, {
    query: { q: query, limit },
  })
  const record = asRecord(data)
  return {
    agentId: pickString(record, 'agentId', 'agent_id') ?? agentId,
    query: pickString(record, 'query', 'q') ?? query,
    hits: listOf(record, 'hits', 'results', 'items', 'list')
      .map(normalizeAgentHit)
      .filter((hit) => Boolean(hit.path)),
  }
}

/**
 * PUT /api/v1/projects/{id}/knowledge/file body `{path, content}`: Boss
 * whole-file overwrite/create of ordinary markdown (.md/.markdown).
 */
export async function updateKnowledgeFile(
  projectId: string,
  path: string,
  content: string,
): Promise<KnowledgeFileWriteResult> {
  if (!projectId) throw new Error('projectId is required')
  if (!path) throw new Error('path is required')
  const data = await api.request<unknown>('PUT', `/projects/${encodeURIComponent(projectId)}/knowledge/file`, {
    body: { path, content },
    timeoutMs: 20_000,
  })
  const record = asRecord(data)
  const updatedContent = rawText(pick(record, 'content')) ?? content
  return {
    projectId: pickString(record, 'projectId', 'project_id') ?? projectId,
    path: pickString(record, 'path') ?? path,
    content: updatedContent,
    bytes: asNumber(pick(record, 'bytes', 'size')) ?? updatedContent.length,
    ...(pickString(record, 'updatedAt', 'updated_at')
      ? { updatedAt: pickString(record, 'updatedAt', 'updated_at') }
      : {}),
  }
}
