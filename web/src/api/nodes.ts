import { api } from './client'
import { asRecord, listOf, pick, pickNumber, pickString } from './normalize'

export type NodeStatus = 'online' | 'recently_lost' | 'offline' | 'revoked'

/** Where a runtime's model list came from (optional, additive node contract):
 * `probe` = measured on the node, `catalog` = curated candidate list,
 * `none` = the runtime has no model discovery. Older nodes omit it. */
export type RuntimeModelsSource = 'probe' | 'catalog' | 'none'

/** Model-list health for one runtime (optional, additive node contract):
 * `ok` = list usable; `error` = the probe failed (see `modelsError`);
 * `unsupported` = this runtime has no model discovery. Older nodes omit it. */
export type RuntimeModelsStatus = 'ok' | 'error' | 'unsupported'

export interface NodeRuntimeCapability {
  id: string
  version?: string
  models?: string[]
  modelsSource?: RuntimeModelsSource
  modelsStatus?: RuntimeModelsStatus
  modelsError?: string
  modelsFetchedAt?: string
}

function normalizeModelsSource(raw: string | undefined): RuntimeModelsSource | undefined {
  return raw === 'probe' || raw === 'catalog' || raw === 'none' ? raw : undefined
}

function normalizeModelsStatus(raw: string | undefined): RuntimeModelsStatus | undefined {
  return raw === 'ok' || raw === 'error' || raw === 'unsupported' ? raw : undefined
}

export interface ExecutionNode {
  id: string
  name: string
  status: NodeStatus
  /** True for the node running on the hub's own machine (additive; old hubs omit it). */
  local?: boolean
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
  /** `capabilities.modelsRefresh`: this node build supports the explicit
   * `POST /nodes/{id}/models/refresh` endpoint. Absent on older nodes. */
  modelsRefresh?: boolean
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
  const local = pick(raw, 'local', 'isLocal', 'is_local')
  const runtimes = listOf(pick(capabilities, 'runtimes')).map((item) => {
    const rt = asRecord(item)
    return {
      id: pickString(rt, 'id', 'name') ?? '',
      version: pickString(rt, 'version') ?? undefined,
      models: listOf(pick(rt, 'models')).map((model) => String(model)),
      // Additive node capabilities contract; unknown values degrade to
      // undefined so older nodes stay fully usable in the UI.
      modelsSource: normalizeModelsSource(pickString(rt, 'modelsSource')),
      modelsStatus: normalizeModelsStatus(pickString(rt, 'modelsStatus')),
      modelsError: pickString(rt, 'modelsError'),
      modelsFetchedAt: pickString(rt, 'modelsFetchedAt'),
    }
  })
  return {
    id: pickString(raw, 'id', 'nodeId') ?? '',
    name: pickString(raw, 'name', 'displayName') ?? '未命名节点',
    status: normalizeStatus(pickString(raw, 'status') ?? ''),
    local: typeof local === 'boolean' ? local : undefined,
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
    modelsRefresh: pick(capabilities, 'modelsRefresh') === true ? true : undefined,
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
 * Ask the node to re-probe its runtime model lists now
 * (POST /api/v1/nodes/{id}/models/refresh, contract v1). A 200 only means the
 * refresh flow ran on the node — per-runtime success still lives in each
 * runtime's `modelsStatus`/`modelsError`. When `runtime` is omitted the node
 * refreshes every runtime that supports model discovery. Returns the updated
 * node from the response envelope, normalized like `listNodes`.
 */
export async function refreshNodeModels(id: string, runtime?: string): Promise<ExecutionNode | undefined> {
  const data = asRecord(await api.post<unknown>(`/nodes/${encodeURIComponent(id)}/models/refresh`, {
    body: runtime ? { runtime } : {},
  }))
  const node = pick(data, 'node')
  return node ? normalizeNode(asRecord(node)) : undefined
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
