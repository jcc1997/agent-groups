import { reactive, ref } from 'vue'

/**
 * Execution nodes (prototype-local, in-memory).
 *
 * A hub can own several execution nodes; an agent process runs on exactly one
 * node and the node owns the runtime / model catalog. The node workspace is
 * daemon-managed, so the UI never asks for repo / clone / worktree paths.
 */
export type NodeStatus = 'online' | 'recent' | 'offline' | 'revoked'

export interface NodeRuntime {
  id: string
  name: string
  version: string
  /** Options for the model select; the first entry is the runtime default. */
  models: string[]
}

export interface ExecutionNode {
  id: string
  name: string
  status: NodeStatus
  platform: string
  arch: string
  daemon: string
  runtimes: NodeRuntime[]
  agentCount: number
  lastHeartbeat: string
  /** Daemon-managed workspace root, shown as node config summary. */
  workspaceRoot: string
  /** Idle timeout used when reclaiming sleeping agent processes. */
  idleTimeout: string
  /** The node that hosts this hub (joined by default). */
  host?: boolean
  note?: string
}

export interface NodeStatusMeta {
  label: string
  tone: 'ok' | 'warn' | 'muted' | 'bad'
  hint: string
}

export const nodeStatusMeta: Record<NodeStatus, NodeStatusMeta> = {
  online: {
    label: '在线',
    tone: 'ok',
    hint: 'daemon 心跳正常，可创建 / 启动 agent。',
  },
  recent: {
    label: '最近失联',
    tone: 'warn',
    hint: '心跳短暂中断；runtime session 仍在，恢复后按需唤醒 agent。',
  },
  offline: {
    label: '离线',
    tone: 'muted',
    hint: '心跳超过宽限未恢复；该节点上的 agent 投影离线，消息排队，不能启动新 agent。',
  },
  revoked: {
    label: '已吊销',
    tone: 'bad',
    hint: '已从 hub 移除，runtime session 与 agent 进程全部回收。',
  },
}

export const nodeStatusOrder: NodeStatus[] = ['online', 'recent', 'offline', 'revoked']

export const nodes = reactive<ExecutionNode[]>([
  {
    id: 'node-mac-laptop',
    name: 'mac-laptop',
    status: 'online',
    platform: 'macOS 14.5',
    arch: 'arm64',
    daemon: '0.2.2',
    runtimes: [
      { id: 'dsh', name: 'DSH', version: '0.2.2', models: ['runtime 默认', 'deepseek-v4.1-flash'] },
      { id: 'codex', name: 'Codex', version: '0.4.1', models: ['runtime 默认', 'gpt-5.2-codex'] },
      { id: 'claude', name: 'Claude Code', version: '2.1.7', models: ['runtime 默认', 'claude-sonnet-4.6'] },
    ],
    agentCount: 5,
    lastHeartbeat: '12 秒前',
    workspaceRoot: '~/.agent-groups-workspace',
    idleTimeout: '10 分钟',
    host: true,
    note: '本机 hub',
  },
  {
    id: 'node-linux-box',
    name: 'linux-box',
    status: 'recent',
    platform: 'Ubuntu 24.04',
    arch: 'x86_64',
    daemon: '0.2.2',
    runtimes: [
      { id: 'dsh', name: 'DSH', version: '0.2.2', models: ['runtime 默认', 'deepseek-v4.1-flash'] },
      { id: 'pi', name: 'Pi', version: '0.7.3', models: ['runtime 默认', 'pi-mini'] },
    ],
    agentCount: 2,
    lastHeartbeat: '20 秒前',
    workspaceRoot: '/srv/agent-groups-workspace',
    idleTimeout: '10 分钟',
    note: '心跳刚中断，等待 daemon 重连',
  },
  {
    id: 'node-remote-lab',
    name: 'remote-lab',
    status: 'offline',
    platform: 'macOS 13.6',
    arch: 'x86_64',
    daemon: '0.1.9',
    runtimes: [{ id: 'dsh', name: 'DSH', version: '0.2.2', models: ['runtime 默认'] }],
    agentCount: 0,
    lastHeartbeat: '3 小时前',
    workspaceRoot: '~/.agent-groups-workspace',
    idleTimeout: '10 分钟',
    note: 'daemon 未启动；需要重新执行 join',
  },
])

/** Revoked nodes are kept as an audit line only; they are not selectable. */
export const revokedNodes = [
  { id: 'node-old-mini', name: 'old-mini', platform: 'macOS 13.6 · x86_64', revokedAt: '12-03' },
]

export function nodeById(id: string | undefined): ExecutionNode | undefined {
  if (!id) return undefined
  return nodes.find((node) => node.id === id)
}

export function nodeName(id: string | undefined): string {
  return nodeById(id)?.name ?? '未分配'
}

export function nodeStatusMetaOf(status: NodeStatus): NodeStatusMeta {
  return nodeStatusMeta[status]
}

export function nodeTone(status: NodeStatus): NodeStatusMeta['tone'] {
  return nodeStatusMeta[status].tone
}

export function isNodeUsable(node: ExecutionNode | undefined): boolean {
  return node?.status === 'online'
}

/** Default selection for create flows; changed from Settings → 执行节点. */
export const defaultNodeId = ref('node-mac-laptop')

/** First online node, host node first — used as the default selection. */
export function defaultNode(): ExecutionNode | undefined {
  const preferred = nodeById(defaultNodeId.value)
  if (preferred && preferred.status === 'online') return preferred
  return nodes.find((node) => node.host && node.status === 'online')
    ?? nodes.find((node) => node.status === 'online')
    ?? nodes[0]
}

export function runtimeById(node: ExecutionNode | undefined, runtimeId: string | undefined): NodeRuntime | undefined {
  if (!node || !runtimeId) return undefined
  return node.runtimes.find((runtime) => runtime.id === runtimeId)
}

export function runtimeNames(node: ExecutionNode | undefined): string {
  if (!node || !node.runtimes.length) return '—'
  return node.runtimes.map((runtime) => `${runtime.name} ${runtime.version}`).join(' / ')
}

/** Mock daemon join: the new node starts empty and becomes selectable when online. */
export function addJoinedNode(name: string): ExecutionNode {
  const node: ExecutionNode = {
    id: `node-${name}-${Date.now()}`,
    name,
    status: 'online',
    platform: 'macOS 14.5',
    arch: 'arm64',
    daemon: '0.2.2',
    runtimes: [{ id: 'dsh', name: 'DSH', version: '0.2.2', models: ['runtime 默认', 'deepseek-v4.1-flash'] }],
    agentCount: 0,
    lastHeartbeat: '刚刚',
    workspaceRoot: '~/.agent-groups-workspace',
    idleTimeout: '10 分钟',
    note: '刚通过 join 命令接入',
  }
  nodes.push(node)
  return node
}
