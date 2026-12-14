import { api } from './client'
import { asRecord, listOf, pick, pickString } from './normalize'

export type NodeStatus = 'online' | 'recently_lost' | 'offline' | 'revoked'

export interface NodeRuntimeCapability {
  id: string
  version?: string
  models?: string[]
}

export interface ExecutionNode {
  id: string
  name: string
  status: NodeStatus
  version: string
  platform: string
  arch: string
  lastSeenAt?: string
  createdAt?: string
  revokedAt?: string
  runtimes: NodeRuntimeCapability[]
}

export interface NodeJoinToken {
  token: string
  expiresAt: string
}

function normalizeStatus(raw: string): NodeStatus {
  if (raw === 'online' || raw === 'recently_lost' || raw === 'offline' || raw === 'revoked') return raw
  return 'offline'
}

function normalizeNode(raw: Record<string, unknown>): ExecutionNode {
  const capabilities = asRecord(pick(raw, 'capabilities'))
  const runtimes = listOf(pick(capabilities, 'runtimes')).map((item) => {
    const rt = asRecord(item)
    return {
      id: pickString(rt, 'id', 'name') ?? '',
      version: pickString(rt, 'version') ?? undefined,
      models: listOf(pick(rt, 'models')).map((model) => String(model)),
    }
  })
  return {
    id: pickString(raw, 'id', 'nodeId') ?? '',
    name: pickString(raw, 'name', 'displayName') ?? '未命名节点',
    status: normalizeStatus(pickString(raw, 'status') ?? ''),
    version: pickString(raw, 'version') ?? '',
    platform: pickString(raw, 'platform') ?? '',
    arch: pickString(raw, 'arch') ?? '',
    lastSeenAt: pickString(raw, 'lastSeenAt') ?? undefined,
    createdAt: pickString(raw, 'createdAt') ?? undefined,
    revokedAt: pickString(raw, 'revokedAt') ?? undefined,
    runtimes: runtimes.filter((runtime) => runtime.id),
  }
}

export async function listNodes(): Promise<ExecutionNode[]> {
  const data = asRecord(await api.get<unknown>('/nodes'))
  return listOf(pick(data, 'nodes')).map((item) => normalizeNode(asRecord(item))).filter((node) => node.id)
}

export async function issueNodeJoinToken(): Promise<NodeJoinToken> {
  const data = asRecord(await api.post<unknown>('/nodes/join-token', { body: {} }))
  return {
    token: pickString(data, 'token') ?? '',
    expiresAt: pickString(data, 'expiresAt') ?? '',
  }
}

export async function renameNode(id: string, name: string): Promise<ExecutionNode | undefined> {
  const data = asRecord(await api.patch<unknown>(`/nodes/${encodeURIComponent(id)}`, { body: { name } }))
  const node = pick(data, 'node')
  return node ? normalizeNode(asRecord(node)) : undefined
}

export async function revokeNode(id: string): Promise<void> {
  await api.delete(`/nodes/${encodeURIComponent(id)}`)
}
