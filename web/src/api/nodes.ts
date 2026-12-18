import { api } from './client'
import { asRecord, listOf, pick, pickNumber, pickString } from './normalize'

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
  /** Hub↔node build compatibility projection; missing (old hub) defaults to true. */
  compatible: boolean
  /** Declared hub node range, e.g. ">=1.0.1 <1.1.0". */
  compatRange: string
  /** True when a newer compatible build is published in the hub's node-dist. */
  updateAvailable: boolean
  latestVersion: string
  lastSeenAt?: string
  createdAt?: string
  revokedAt?: string
  runtimes: NodeRuntimeCapability[]
}

export interface NodeJoinToken {
  token: string
  expiresAt: string
}

export interface NodeUpdateTicket {
  nodeId: string
  commandId: string
  version: string
  platform: string
  path: string
  sha256: string
  size: number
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
    compatible: pick(raw, 'compatible') !== false,
    compatRange: pickString(raw, 'compatRange') ?? '',
    updateAvailable: pick(raw, 'updateAvailable') === true,
    latestVersion: pickString(raw, 'latestVersion') ?? '',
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

/**
 * Ask the hub to push a hub-hosted node build to this node (POST
 * /api/v1/nodes/{id}/update). The node downloads, verifies sha256/size,
 * replaces its executable atomically and re-execs itself; it reconnects with
 * the new version. Returns the update target the hub announced.
 */
export async function requestNodeUpdate(id: string): Promise<NodeUpdateTicket> {
  const data = asRecord(await api.post<unknown>(`/nodes/${encodeURIComponent(id)}/update`, { body: {} }))
  return {
    nodeId: pickString(data, 'nodeId') ?? '',
    commandId: pickString(data, 'commandId') ?? '',
    version: pickString(data, 'version') ?? '',
    platform: pickString(data, 'platform') ?? '',
    path: pickString(data, 'path') ?? '',
    sha256: pickString(data, 'sha256') ?? '',
    size: pickNumber(data, 'size') ?? 0,
  }
}
