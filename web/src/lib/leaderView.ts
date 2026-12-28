import type { Agent, ChatMessage, CoSInfo } from '../api/types'
import type { ExecutionNode } from '../api/nodes'
import type { Leader, Message, CoS, CoSStatus, ThreadReply } from '../types'
import { messageFromOf } from './cards'
import { formatClock } from './format'
import { messageText } from './messageContent'
import { orderThreadReplies } from './threadSummary'

/**
 * Store/API → prototype view-model adapter for the Leader workspace.
 *
 * Leaf components consume prototype-shaped `Leader` / `Message` / `CoS`
 * objects; this module is the only place that knows about `Agent` and
 * `ChatMessage`.
 */

/* -------------------------------------------------------------------------- */
/* Nodes                                                                       */
/* -------------------------------------------------------------------------- */

export type NodeTone = 'ok' | 'warn' | 'bad' | 'muted'

export interface NodeMeta {
  label: string
  tone: NodeTone
  title: string
}

const NODE_STATUS: Record<string, { label: string; tone: NodeTone }> = {
  online: { label: '在线', tone: 'ok' },
  recently_lost: { label: '近期失联', tone: 'warn' },
  offline: { label: '离线', tone: 'muted' },
  revoked: { label: '已撤销', tone: 'bad' },
}

export function nodeMetaFor(nodes: ExecutionNode[] | undefined, nodeId?: string): NodeMeta {
  if (!nodeId) return { label: '未分配', tone: 'muted', title: '执行节点：未分配' }
  const node = (nodes ?? []).find((item) => item.id === nodeId)
  if (!node) return { label: nodeId, tone: 'muted', title: `执行节点：${nodeId}` }
  const meta = NODE_STATUS[node.status] ?? { label: node.status, tone: 'muted' as NodeTone }
  return { label: node.name, tone: meta.tone, title: `执行节点：${node.name} · ${meta.label}` }
}

/* -------------------------------------------------------------------------- */
/* Leader / cos view models                                              */
/* -------------------------------------------------------------------------- */

export interface LeaderView extends Leader {
  agent: Agent
  /** Direct (leader) room id from GET /agents + GET /rooms. */
  directRoomId: string
  nodeLabel: string
  nodeTone: NodeTone
  nodeTitle: string
  /** Selected shared-repo skill ids (composer `/skill` candidates). */
  skillIds: string[]
  unread: boolean
  unreadCount: number
  /** Soft-archived agent (statusRaw=archived); hidden from the list by default. */
  archived: boolean
}

export interface CoSView extends CoS {
  lastMessage?: string
}

/**
 * Archived agents are soft-deleted: the API keeps them (statusRaw=archived)
 * while the normalized `status` collapses to `stopped`, so the raw status is
 * the only reliable archive signal.
 */
export function isArchivedAgent(agent: Pick<Agent, 'statusRaw'>): boolean {
  return (agent.statusRaw ?? '').toLowerCase() === 'archived'
}

export function leaderToView(
  agent: Agent,
  nodes: ExecutionNode[] = [],
  fallbackDirectRoomId = '',
): LeaderView {
  const node = nodeMetaFor(nodes, agent.nodeId)
  const unreadCount = agent.unreadCount ?? 0
  const directRoomId = agent.directRoomId ?? agent.roomId ?? fallbackDirectRoomId
  return {
    id: agent.id,
    slug: agent.id,
    name: agent.name,
    runtime: agent.runtime,
    nodeId: agent.nodeId,
    model: agent.model,
    prompt: agent.effectiveConfig?.prompt,
    status: agent.status,
    messages: [],
    unread: unreadCount > 0,
    unreadCount,
    lastMessage: agent.lastMessage ?? '',
    currentRoomId: agent.currentRoomId,
    directRoomId,
    nodeLabel: node.label,
    nodeTone: node.tone,
    nodeTitle: node.title,
    skillIds: agent.effectiveConfig?.skills ?? [],
    archived: isArchivedAgent(agent),
    agent,
  }
}

export interface LeaderViewOptions {
  /** Keep soft-archived leaders in the list (default false: they are hidden). */
  includeArchived?: boolean
}

/**
 * Leader rows derived from GET /agents (cos + niuma are excluded).
 * Archived leaders are hidden by default; pass `includeArchived` to show them
 * (the leader index exposes that as a "显示已归档" toggle).
 */
export function buildLeaderViews(
  agents: Agent[],
  nodes: ExecutionNode[] = [],
  directRoomIds: Record<string, string> = {},
  options: LeaderViewOptions = {},
): LeaderView[] {
  return agents
    .filter((agent) => agent.role !== 'niuma' && agent.role !== 'cos')
    .filter((agent) => options.includeArchived === true || !isArchivedAgent(agent))
    .map((agent) => leaderToView(agent, nodes, directRoomIds[agent.id] ?? ''))
}

/**
 * Active leader id for the workspace: an explicit route leader always wins,
 * even when the row list hides it (archived + filter off), so archiving the
 * open leader can never silently redirect actions to another agent. Without a
 * route id, keep the current selection while visible, else take the first row.
 */
export function resolveActiveLeaderId(
  rows: LeaderView[],
  activeId: string,
  routeLeaderId = '',
): string {
  if (routeLeaderId) return routeLeaderId
  if (activeId && rows.some((row) => row.id === activeId)) return activeId
  return rows[0]?.id ?? ''
}

export function cosStatusOf(status: string | undefined): CoSStatus {
  if (
    status === 'busy' ||
    status === 'idle' ||
    status === 'stalled' ||
    status === 'stopped' ||
    status === 'starting' ||
    status === 'error'
  ) {
    return status
  }
  if (status === 'unreplied' || status === 'offline') return 'stalled'
  return 'unknown'
}

export function buildCoSView(
  info: CoSInfo | null,
  messages: Message[] = [],
): CoSView | null {
  if (!info) return null
  const agent = info.agent
  const effective = (info.effectiveConfig ?? {}) as Record<string, unknown>
  return {
    id: agent.id,
    name: agent.name,
    runtime: agent.runtime,
    nodeId: agent.nodeId,
    model: agent.model,
    provider: typeof effective.provider === 'string' ? effective.provider : undefined,
    prompt: info.prompt,
    skills: info.skills ?? [],
    status: cosStatusOf(agent.status),
    messages,
    unreadCount: info.unreadCount ?? 0,
    currentRoomId: info.currentRoomId,
    roomId: info.roomId,
    lastMessage: agent.lastMessage ?? '',
  }
}

export function cosPresence(status: CoSStatus | undefined): 'idle' | 'working' | 'stopped' {
  if (status === 'busy' || status === 'starting') return 'working'
  if (status === 'stopped' || status === 'stalled' || status === 'sleeping' || status === 'error') return 'stopped'
  return 'idle'
}

/** Latest preview line for the cos pin (boss room last message). */
export function cosLatestText(cos: CoSView | null): string {
  if (!cos) return ''
  if (cos.lastMessage) return cos.lastMessage
  const list = cos.messages ?? []
  for (let i = list.length - 1; i >= 0; i -= 1) {
    const message = list[i]
    if (message.text?.trim()) return message.text.trim()
  }
  return '还没有消息'
}

/* -------------------------------------------------------------------------- */
/* Message view models                                                         */
/* -------------------------------------------------------------------------- */

export interface MessageViewContext {
  leaderId: string
  leaderName: string
  cosName?: string
  /** Fallback display names for author ids (niuma/leader/cos). */
  nameOf?: (agentId: string) => string | undefined
}

export interface LeaderMessage extends Message {
  kind?: string
  authorId?: string
  threadRootId?: string
  /** Raw server timestamp (ISO), used to place page-flip lines in the timeline. */
  ts?: string
}

export interface MessageViews {
  top: LeaderMessage[]
  repliesByRoot: Map<string, ThreadReply[]>
}

export interface MessageQuoteRef {
  id: string
  name: string
  text: string
}

function nameOfMessage(chat: ChatMessage, ctx: MessageViewContext, from: Message['from']): string {
  if (from === 'boss') return '你'
  if (from === 'system') return '系统'
  if (from === 'cos') return ctx.cosName || chat.authorName || 'CoS'
  if (chat.author === ctx.leaderId) return ctx.leaderName
  if (chat.authorName) return chat.authorName
  return ctx.nameOf?.(chat.author) ?? chat.author ?? ctx.leaderName
}

function seedOfMessage(chat: ChatMessage, ctx: MessageViewContext, from: Message['from'], name: string): string {
  if (from === 'boss') return '你'
  if (from === 'cos') return 'cos'
  if (from === 'system') return 'system'
  if (chat.author === ctx.leaderId) return ctx.leaderId
  return chat.author || name
}

function roleOfMessage(from: Message['from']): string | undefined {
  if (from === 'boss') return 'Boss'
  if (from === 'cos') return 'CoS'
  return undefined
}

function baseMessageFields(chat: ChatMessage, ctx: MessageViewContext): LeaderMessage {
  const from = messageFromOf(chat)
  const name = nameOfMessage(chat, ctx, from)
  const text = messageText(chat)
  return {
    id: chat.id,
    from,
    name,
    text,
    content: chat.content,
    images: chat.images,
    reference: chat.reference,
    mentions: chat.mentions,
    at: formatClock(chat.ts),
    tokens: undefined,
    pending: chat.pending,
    failed: chat.failed,
    errorText: chat.errorText,
    authorId: chat.author,
    kind: chat.kind,
    seq: chat.seq,
    ts: chat.ts,
    threadRootId: chat.threadRootId,
    requests: chat.requests,
    decisions: chat.decisions,
    bossAuthored: chat.bossAuthored,
    viewId: chat.viewId,
    viewUrl: chat.viewUrl,
    seed: seedOfMessage(chat, ctx, from, name),
    role: roleOfMessage(from),
  } as LeaderMessage & { seed?: string; role?: string }
}

function threadReplyOf(chat: ChatMessage, ctx: MessageViewContext): ThreadReply {
  const from = messageFromOf(chat)
  return {
    id: chat.id,
    name: nameOfMessage(chat, ctx, from),
    role: from === 'boss' ? 'Boss' : from === 'cos' ? 'CoS' : undefined,
    seed: seedOfMessage(chat, ctx, from, nameOfMessage(chat, ctx, from)),
    text: messageText(chat),
    content: chat.content,
    images: chat.images,
    reference: chat.reference,
    mentions: chat.mentions,
    at: formatClock(chat.ts),
    seq: chat.seq,
    ts: chat.ts,
    threadRootId: chat.threadRootId,
    authorId: chat.author,
    requests: chat.requests,
    decisions: chat.decisions,
    bossAuthored: chat.bossAuthored,
    viewId: chat.viewId,
    viewUrl: chat.viewUrl,
    pending: chat.pending,
    failed: chat.failed,
    errorText: chat.errorText,
    clientRequestId: chat.clientRequestId,
  }
}

/**
 * Build the prototype message views for one room.
 * - top-level messages exclude thread replies; `replies` are attached per root;
 * - request/decision content parts keep their server projections.
 */
export function messageViews(raw: ChatMessage[], ctx: MessageViewContext): MessageViews {
  const all = raw ?? []
  const topRaw = all.filter((chat) => !chat.threadRootId)
  const repliesByRoot = new Map<string, ThreadReply[]>()
  for (const chat of all) {
    if (!chat.threadRootId) continue
    const list = repliesByRoot.get(chat.threadRootId) ?? []
    list.push(threadReplyOf(chat, ctx))
    repliesByRoot.set(chat.threadRootId, list)
  }
  for (const [rootId, list] of repliesByRoot) {
    repliesByRoot.set(rootId, orderThreadReplies(list))
  }
  const top = topRaw.map((chat) => {
    const view = baseMessageFields(chat, ctx)
    view.replies = repliesByRoot.get(chat.id) ?? []
    return view
  })
  return { top, repliesByRoot }
}

/**
 * Leader rooms have no thread UI: a reply (a message carrying `threadRootId`)
 * is shown inline in the main timeline as a one-line quote/reference of the
 * message it answers. Order follows the room sequence so replies stay where
 * they happened.
 */
export function messageTimelineWithQuotes(raw: ChatMessage[], ctx: MessageViewContext): LeaderMessage[] {
  const all = raw ?? []
  const byId = new Map<string, LeaderMessage>()
  for (const chat of all) byId.set(chat.id, baseMessageFields(chat, ctx))
  const timeline: LeaderMessage[] = []
  for (const chat of all) {
    const view = byId.get(chat.id)!
    if (chat.threadRootId) {
      const rootId = chat.threadRootId
      const rootView = byId.get(rootId)
      const rootChat = all.find((item) => item.id === rootId)
      const rootName = rootView?.name ?? rootChat?.authorName ?? ''
      const rootText = rootView?.text ?? (rootChat ? messageText(rootChat) : '')
      // If the root itself is outside the loaded window, still show the id as
      // a readable quote instead of dropping the reply.
      view.quote = { id: rootId, name: rootName || '消息', text: rootText }
    }
    timeline.push(view)
  }
  return timeline
}

/** Extra fields attached by baseMessageFields; keep the accessor typed for templates. */
export interface MessageMeta {
  seed?: string
  role?: string
}

export function messageSeed(message: Message): string {
  return (message as Message & MessageMeta).seed ?? (message.from === 'boss' ? '你' : message.from === 'cos' ? 'cos' : message.name)
}

export function messageRole(message: Message): string {
  return (message as Message & MessageMeta).role ?? (message.from === 'boss' ? 'Boss' : message.from === 'cos' ? 'CoS' : '')
}

/* -------------------------------------------------------------------------- */
/* Niuma team dialog form                                                       */
/* -------------------------------------------------------------------------- */

/** Form value shared by the LeaderConfig team section and NiumaDialog. */
export interface NiumaFormValue {
  name: string
  prompt: string
  skills: string[]
  nodeId?: string
  runtime?: string
  model?: string
  inheritLeaderConfig: boolean
  language: string
  projectId: string
}
