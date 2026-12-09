import { api } from './client'
import { asRecord, asNumber, listOf, pick, pickString } from './normalize'
import type { KnowledgeFile, KnowledgeFileContent, KnowledgeTree } from './types'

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
    content: pickString(record, 'content', 'text') ?? '',
    bytes: asNumber(pick(record, 'bytes', 'size')) ?? 0,
  }
}
