import { api } from './client'
import { asNumber, asRecord, listOf, pick, pickString } from './normalize'
import type {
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
