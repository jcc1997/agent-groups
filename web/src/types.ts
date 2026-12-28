/**
 * View-model types shared by the prototype-derived components.
 *
 * These are deliberately decoupled from `api/types.ts`: API responses are
 * normalized once in `web/src/api/**` and adapted by each slice's container /
 * view-model layer (`lib/*View.ts`) into the shapes below. Leaf components only
 * ever consume these props + callbacks.
 */

import type { ChatImage } from './lib/chatImages'
import type { ReferenceCard } from './lib/referenceCards'
import type { DecisionState, MessageContent, RequestState } from './api/types'

/** Room segment on the leader route view model (new URLs always map to `direct`). */
export type RoomKind = 'direct'

export type Route =
  | { name: 'leaders' }
  | { name: 'leader'; leaderId: string; room: RoomKind; thread?: string; hash?: string }
  | { name: 'leader-config'; leaderId: string }
  | { name: 'cos' }
  | { name: 'projects' }
  | { name: 'project'; projectId: string }
  | { name: 'project-settings'; projectId: string }
  | { name: 'project-playbook'; projectId: string }
  | { name: 'project-knowledge'; projectId: string; fileId: string }
  | { name: 'project-issue'; projectId: string; issueId: string }
  | { name: 'settings'; section?: string }
  | { name: 'not-found' }

/** Uniform page contract injected by `RouteContent.vue` (A slice, frozen). */
export interface PageProps {
  route: Route
  onNavigate: (path: string) => void
}

/* -------------------------------------------------------------------------- */
/* Messages                                                                    */
/* -------------------------------------------------------------------------- */

export interface ThreadReply {
  id: string
  name: string
  role?: string
  seed?: string
  text: string
  /** Ordered message content array (text strings + typed card objects). */
  content?: MessageContent[]
  html?: string
  images?: ChatImage[]
  reference?: ReferenceCard
  tokens?: ComposerToken[]
  at?: string
  /** Room-wide message seq; thread replies render in this order. */
  seq?: number
  ts?: string
  threadRootId?: string
  authorId?: string
  mentions?: string[]
  pending?: boolean
  failed?: boolean
  errorText?: string
  clientRequestId?: string
  /** Derived request/decision projections when this reply is a request/decision. */
  requests?: RequestState[]
  decisions?: DecisionState[]
  /** Boss-authored CoS message (T6; Boss view only). */
  bossAuthored?: boolean
  /** Boss page context recorded with the original message (issue 7). */
  viewId?: string
  viewUrl?: string
}

export type MessageFrom = 'leader' | 'boss' | 'cos' | 'system'

export interface Message {
  id: string
  from: MessageFrom
  /** Display name (agent name / 你 / 系统). */
  name: string
  text: string
  /** Ordered message content array (text strings + typed card objects). */
  content?: MessageContent[]
  html?: string
  images?: ChatImage[]
  /** Quoted-reference card (message data.ref): board / knowledge / file. */
  reference?: ReferenceCard
  /** Leader-room reply-as-reference: one-line quote of the message being replied to. */
  quote?: { id: string; name: string; text: string }
  /** Agent ids mentioned by this message (`@name` mention chips). */
  mentions?: string[]
  replies?: ThreadReply[]
  at?: string
  /** Raw timestamp used for day separators, grouping and the full-date tooltip. */
  ts?: string
  tokens?: ComposerToken[]
  unread?: boolean
  /* Real-data extensions (optional; prototype components ignore them). */
  authorId?: string
  authorKind?: string
  seq?: number
  threadRootId?: string
  pending?: boolean
  failed?: boolean
  errorText?: string
  clientRequestId?: string
  /** Derived request/decision projections (T5). */
  requests?: RequestState[]
  decisions?: DecisionState[]
  /** Boss-authored CoS message (T6; Boss view only). */
  bossAuthored?: boolean
  /** Boss page context recorded with the original message (issue 7). */
  viewId?: string
  viewUrl?: string
}

export interface ChatMessage {
  id: string
  name: string
  from?: MessageFrom
  role?: string
  seed?: string
  text: string
  /** Ordered message content array (text strings + typed card objects). */
  content?: MessageContent[]
  html?: string
  images?: ChatImage[]
  reference?: ReferenceCard
  mentions?: string[]
  replies?: ThreadReply[]
  at?: string
  ts?: string
  tokens?: ComposerToken[]
  authorId?: string
  authorKind?: string
  seq?: number
  pending?: boolean
  failed?: boolean
  errorText?: string
  clientRequestId?: string
  /** Derived request/decision projections (T5). */
  requests?: RequestState[]
  decisions?: DecisionState[]
  /** Boss-authored CoS message (T6; Boss view only). */
  bossAuthored?: boolean
}

export interface ComposerToken {
  type: string
  id: string
  label: string
  description?: string
}

export interface ComposerPayload {
  html: string
  text: string
  /** Attached image files; the send path uploads them and keeps only references. */
  images: File[]
  /** Already-uploaded image references restored from a room draft. */
  imageRefs?: ChatImage[]
  tokens?: ComposerToken[]
  /** Derived from mention tokens: agent ids for `POST /rooms/{id}/messages`. */
  mentions?: string[]
  /** Quoted-reference card sent as message `data.ref`. */
  reference?: ReferenceCard
}

export type CoSStatus =
  | 'busy'
  | 'idle'
  | 'stalled'
  | 'sleeping'
  | 'stopped'
  | 'starting'
  | 'error'
  | 'unknown'

/** Global singleton cos. It always shares boss's site. */
export interface CoS {
  id: string
  name: string
  runtime: string
  nodeId?: string
  model?: string
  provider?: string
  prompt?: string
  skills: string[]
  status: CoSStatus
  messages: Message[]
  unreadCount?: number
  currentRoomId?: string
  roomId?: string
}

/** One row in the global 在场 / site panel. */
export interface SiteEntry {
  id: string
  name: string
  role: 'boss' | 'cos' | 'leader' | 'niuma'
  roleLabel: string
  site: string
  online?: boolean
  seed?: string
  currentRoomId?: string
}

export interface Leader {
  id: string
  slug: string
  name: string
  runtime: string
  /** Execution node the leader process runs on; locked after start. */
  nodeId?: string
  /** Model selected for the leader on that node. */
  model?: string
  /** Per-agent system prompt (专属 prompt). */
  prompt?: string
  status: 'busy' | 'idle' | 'stalled' | 'stopped' | 'starting' | 'error' | 'unknown' | string
  messages: Message[]
  unread?: boolean
  unreadCount?: number
  lastMessage?: string
  currentRoomId?: string
}

export interface Task {
  id: string
  title: string
  status: 'done' | 'in_progress' | 'blocked' | 'backlog' | string
  owner: string
  at: string
  detail?: string
  mr?: string
  branch?: string
}

export interface Issue {
  id: string
  title: string
  status: string
  leaderId?: string
  goal: string
  criteria: string
  tasks: Task[]
}

export interface Project {
  id: string
  name: string
  description?: string
  issues: Issue[]
}
