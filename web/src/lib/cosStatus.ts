import type { Agent } from '../api/types'
import type { ExecutionNode } from '../api/nodes'

/** CoS/Agent error & offline projection shared by shell alert, topbar and Agent page. */

export type AgentErrorKind =
  | 'model_unavailable'
  | 'auth'
  | 'timeout'
  | 'node_offline'
  | 'runtime_unavailable'
  | 'other'

export interface AgentOfflineInfo {
  offline: boolean
  node?: ExecutionNode
  nodeName: string
  /** Whole minutes since the node's lastSeenAt, when computable. */
  minutes: number | null
  /** "机器 X 断开了（N 分钟）" without subject prefix. */
  reason: string
  /** "CoS 离线：机器 X 断开了（N 分钟）". */
  message: string
}

export interface CosStatus {
  state: 'ok' | 'error' | 'offline'
  message: string
  detail: string
  /** Short reason summary used by the topbar tooltip. */
  summary: string
  offline: AgentOfflineInfo
  node?: ExecutionNode
  nodeName: string
}

export function normalizeAgentErrorKind(raw?: string): AgentErrorKind {
  const key = (raw ?? '').trim().toLowerCase()
  switch (key) {
    case 'model_unavailable':
    case 'auth':
    case 'timeout':
    case 'node_offline':
    case 'runtime_unavailable':
      return key
    default:
      return 'other'
  }
}

export function isAgentError(agent: Agent | null | undefined): boolean {
  if (!agent) return false
  const raw = (agent.statusRaw ?? '').toLowerCase()
  return (
    agent.status === 'error' ||
    raw === 'error' ||
    raw === 'failed' ||
    raw === 'crashed'
  )
}

/** Plain reason for the Agent page "现在" section. */
export function agentErrorReason(agent: Agent | null | undefined): string {
  if (!agent) return ''
  const raw = (agent.lastError ?? '').trim()
  const kind = normalizeAgentErrorKind(agent.lastErrorKind)
  const model = (agent.model ?? '').trim()
  const errorStatus = isAgentError(agent)
  if (!raw && !errorStatus && !agent.lastErrorKind) return ''
  switch (kind) {
    case 'model_unavailable':
      return model ? `模型 ${model} 不可用` : '模型不可用'
    case 'timeout':
      return '这一轮超时了'
    case 'auth':
      return '认证失败'
    case 'runtime_unavailable':
      return 'Runtime 不可用'
    case 'node_offline':
      return raw || '所在节点离线'
    case 'other':
    default:
      return raw || (errorStatus ? '出错了' : '')
  }
}

/** Agent page display: friendly kind reason plus the raw lastError detail. */
export function agentErrorDisplay(agent: Agent | null | undefined): string {
  const reason = agentErrorReason(agent)
  const raw = (agent?.lastError ?? '').trim()
  if (!reason) return raw
  if (raw && raw !== reason && !reason.includes(raw)) return `${reason}（${raw}）`
  return reason
}

export function cosErrorText(agent: Agent | null | undefined): { message: string; detail: string } {
  const raw = (agent?.lastError ?? '').trim()
  const kind = normalizeAgentErrorKind(agent?.lastErrorKind)
  const model = (agent?.model ?? '').trim()
  let message = ''
  switch (kind) {
    case 'model_unavailable':
      message = model ? `CoS 出错了：模型 ${model} 不可用` : 'CoS 出错了：模型不可用'
      break
    case 'timeout':
      message = 'CoS 这一轮超时了'
      break
    case 'auth':
      message = 'CoS 认证失败'
      break
    case 'runtime_unavailable':
      message = 'CoS 的 Runtime 不可用'
      break
    case 'node_offline':
    case 'other':
    default:
      message = raw || 'CoS 出错了'
      break
  }
  const detail = raw && raw !== message && !message.includes(raw) ? raw : ''
  return { message, detail }
}

/** Node/agent offline projection; duration comes only from node.lastSeenAt. */
export function computeAgentOffline(
  agent: Agent | null | undefined,
  nodes: readonly ExecutionNode[] | null | undefined,
  now = Date.now(),
): AgentOfflineInfo {
  const list = nodes ?? []
  const node = agent?.nodeId
    ? list.find((item) => item.id === agent.nodeId)
    : agent?.nodeName
      ? list.find((item) => item.name === agent.nodeName)
      : undefined
  const nodeStatus = (node?.status ?? '').toLowerCase()
  const agentNodeStatus = (agent?.nodeStatus ?? '').toLowerCase()
  const agentStatus = (agent?.status ?? '').toLowerCase()
  const agentStatusRaw = (agent?.statusRaw ?? '').toLowerCase()
  // The nodes store is authoritative once it has the record (node.health
  // updates it live); the agent projection is the fallback.
  const offline = Boolean(agent) && (
    (node ? nodeStatus !== 'online' : ['offline', 'recently_lost', 'revoked'].includes(agentNodeStatus)) ||
    agentStatus === 'offline' ||
    agentStatusRaw === 'offline'
  )
  const nodeName =
    (node?.name ?? '').trim() || (agent?.nodeName ?? '').trim() || (agent?.nodeId ?? '').trim()
  let minutes: number | null = null
  const seen = (node?.lastSeenAt ?? '').trim()
  if (seen) {
    const seenMs = Date.parse(seen)
    const delta = now - seenMs
    if (Number.isFinite(seenMs) && Number.isFinite(delta) && delta >= 0) {
      minutes = Math.floor(delta / 60000)
    }
  }
  const base = nodeName ? `机器 ${nodeName} 断开了` : '所在机器断开了'
  const duration = minutes !== null ? `（${minutes} 分钟）` : ''
  const reason = `${base}${duration}`
  return {
    offline,
    node,
    nodeName,
    minutes,
    reason,
    message: `CoS 离线：${reason}`,
  }
}

export function resolveCosStatus(
  agent: Agent | null | undefined,
  nodes: readonly ExecutionNode[] | null | undefined,
  now = Date.now(),
): CosStatus {
  const offline = computeAgentOffline(agent, nodes, now)
  if (agent && isAgentError(agent)) {
    const { message, detail } = cosErrorText(agent)
    let fullDetail = detail
    if (offline.offline) {
      const note = `${offline.nodeName || '所在机器'} 也离线了`
      fullDetail = fullDetail ? `${fullDetail}；${note}` : note
    }
    return {
      state: 'error',
      message,
      detail: fullDetail,
      summary: [message, fullDetail].filter(Boolean).join(' · '),
      offline,
      node: offline.node,
      nodeName: offline.nodeName,
    }
  }
  if (agent && offline.offline) {
    return {
      state: 'offline',
      message: offline.message,
      detail: '',
      summary: offline.message,
      offline,
      node: offline.node,
      nodeName: offline.nodeName,
    }
  }
  return {
    state: 'ok',
    message: '',
    detail: '',
    summary: '',
    offline,
    node: offline.node,
    nodeName: offline.nodeName,
  }
}
