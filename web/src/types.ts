/**
 * View-model types shared by the prototype-derived components.
 *
 * API responses are normalized once in `web/src/api/**` into the API
 * `ChatMessage`; the message view model below is derived from that single
 * source (see `messageViewOf` in `lib/leaderView.ts`) and only adds display
 * fields. Other view models are adapted by each slice's container /
 * view-model layer (`lib/*View.ts`). Leaf components only ever consume these
 * props + callbacks.
 */

import type { ChatImage } from './lib/chatImages'
import type { ReferenceCard } from './lib/referenceCards'
import type { ChatMessage as ApiChatMessage } from './api/types'

/** Room segment on the leader route view model (new URLs always map to `direct`). */
export type RoomKind = 'direct'

export type Route =
  | { name: 'dashboard' }
  | { name: 'leaders' }
  | { name: 'leader'; leaderId: string; room: RoomKind; thread?: string; hash?: string }
  | { name: 'leader-config'; leaderId: string }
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

export type MessageFrom = 'leader' | 'boss' | 'cos' | 'system'

/**
 * Display-only fields derived on top of a normalized API message by
 * `messageViewOf`. API fields (content, images, reference, mentions, ts,
 * requests, decisions, bossAuthored, viewId/viewUrl, pending/failed, ...) are
 * inherited from `ApiChatMessage` below so a new API field needs no second
 * declaration here.
 */
interface MessageViewFields {
  id: string
  from: MessageFrom
  /** Display name (agent name / 你 / 系统). */
  name: string
  text: string
  /** Formatted clock display derived from `ts`. */
  at?: string
  /** Avatar seed derived from the author role/id. */
  seed?: string
  /** Role label (Boss / CoS). */
  role?: string
  html?: string
  /** Leader-room reply-as-reference: one-line quote of the message being replied to. */
  quote?: { id: string; name: string; text: string }
  /** Team-room thread replies attached to this root message. */
  replies?: ThreadReplyView[]
  /** Prototype unread marker (leader-row fallback). */
  unread?: boolean
  tokens?: ComposerToken[]
  /** Normalized API `author` exposed under the prototype view name. */
  authorId?: string
}

/**
 * Single message view model for roots and thread replies: every normalized
 * API `ChatMessage` field (optional so hand-built view fixtures stay small)
 * plus the derived display fields.
 */
export type MessageView = Partial<Omit<ApiChatMessage, 'id'>> & MessageViewFields

/** Thread replies render from the same derived message model. */
export type ThreadReplyView = MessageView

export interface ComposerToken {
  type: string
  id: string
  label: string
  description?: string
}

/** Explicit issue refs chosen via `#` search, stored on message data for cross-project links. */
export interface ComposerIssueRef {
  number: number
  projectId: string
  issueId: string
  title?: string
  status?: string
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
  /** Explicit issue refs chosen from `#` search (kept in message `data.issueRefs`). */
  issueRefs?: ComposerIssueRef[]
  /** Quoted-reference card sent as message `data.ref`. */
  reference?: ReferenceCard
  /** Structured message data attached at send time (e.g. CoS project context). */
  data?: Record<string, unknown>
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
  messages: MessageView[]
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
  messages: MessageView[]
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
