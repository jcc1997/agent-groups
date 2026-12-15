export type RoomKind = 'direct' | 'acceptance'
export type BoardViewKind = 'board' | 'chat'

export type Route =
  | { name: 'leaders' }
  | { name: 'leader'; leaderId: string; room: RoomKind }
  | { name: 'leader-config'; leaderId: string }
  | { name: 'secretary' }
  | { name: 'meetings' }
  | { name: 'meeting'; meetingId: string; boardView?: BoardViewKind }
  | { name: 'projects' }
  | { name: 'project'; projectId: string }
  | { name: 'project-settings'; projectId: string }
  | { name: 'project-knowledge'; projectId: string; fileId: string }
  | { name: 'project-requirement'; projectId: string; requirementId: string }
  | { name: 'settings'; section?: string }

export interface ApprovalCard {
  kind: 'approval'
  id: string
  title: string
  why: string
  risk: string
  status: 'pending' | 'approved' | 'rejected'
}

export interface NoticeCard {
  kind: 'notice'
  id: string
  text: string
}

export interface MeetingRequestCard {
  kind: 'meeting_request'
  id: string
  title: string
  agenda?: string
  participantIds: string[]
  status: 'pending' | 'confirmed' | 'declined'
}

export type MessageCard = ApprovalCard | NoticeCard | MeetingRequestCard

export interface ThreadReply {
  id: string
  name: string
  role?: string
  text: string
  html?: string
  images?: string[]
  tokens?: ComposerToken[]
  at?: string
}

export type MessageFrom = 'leader' | 'boss' | 'secretary'

export interface Message {
  id: string
  from: MessageFrom
  name: string
  text: string
  html?: string
  images?: string[]
  replies?: ThreadReply[]
  at?: string
  tokens?: ComposerToken[]
  card?: MessageCard
  unread?: boolean
}

export interface ChatMessage {
  id: string
  name: string
  from?: MessageFrom
  role?: string
  seed?: string
  text: string
  html?: string
  images?: string[]
  replies?: ThreadReply[]
  at?: string
  tokens?: ComposerToken[]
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
  images: string[]
  tokens?: ComposerToken[]
}

/** Mobile page-stack contextbar payload. */
export interface DetailContext {
  title: string
  subtitle?: string
  backLabel?: string
  avatarName?: string
  avatarSeed?: string
  onBack: () => void
  onConfig?: () => void
  actionLabel?: string
}

/** Meeting room state: whiteboard page, discussion, draft. */
export interface MeetingState {
  pageId: string
  messages: ChatMessage[]
  draft: string
  chatOpen: boolean
}

/** A multi-leader meeting pulled out of leader rooms into the global 会议 space. */
export interface Meeting {
  id: string
  title: string
  status: 'open' | 'closed'
  participantIds: string[]
  projectId?: string
  requirementId?: string
  createdAt: string
  closedAt?: string
  /** Site each participant came from; restored on close if still in the meeting. */
  preMeetingSites: Record<string, string>
  state: MeetingState
  minutes?: string
  sourceRequestId?: string
}

/** Global singleton secretary. It always shares boss's site. */
export interface Secretary {
  id: 'secretary'
  name: string
  runtime: string
  nodeId?: string
  model?: string
  prompt?: string
  skills: string[]
  status: 'busy' | 'idle' | 'stalled' | 'sleeping'
  messages: Message[]
}

/** One row in the global 在场 / site panel. */
export interface SiteEntry {
  id: string
  name: string
  role: 'boss' | 'secretary' | 'leader' | 'niuma'
  roleLabel: string
  site: string
  online?: boolean
  seed?: string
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
  status: 'busy' | 'idle' | 'stalled'
  pending?: { type: 'meeting' | 'acceptance'; title: string; summary: string }
  messages: Message[]
}

export interface Task {
  id: string
  title: string
  status: 'done' | 'in_progress' | 'blocked' | 'backlog'
  owner: string
  at: string
  detail?: string
  mr?: string
  branch?: string
}

export interface Requirement {
  id: string
  title: string
  status: string
  leaderId?: string
  goal: string
  criteria: string
  constraints: string
  tasks: Task[]
}

export interface Project {
  id: string
  name: string
  description?: string
  requirements: Requirement[]
}

export interface BoardBlock {
  id: string
  type: 'heading' | 'paragraph' | 'list' | 'table' | 'diagram'
  text: string
}

export interface BoardPage {
  id: string
  title: string
  blocks: BoardBlock[]
}
