/**
 * Boss-side domain view models (D3 §3). Hand-written per D6 §7.3; the API
 * layer normalizes hub JSON into these shapes.
 */

import type { ChatImage } from '../lib/chatImages'
import type { ReferenceCard } from '../lib/referenceCards'

export type AgentStatus =
  | 'idle'
  | 'busy'
  | 'stalled'
  | 'offline'
  | 'starting'
  | 'stopped'
  | 'error'
  | 'unreplied'
  | 'unknown'

/** B2 worktree binding (GET /agents + /agents/{id}). */
export interface WorkspaceBinding {
  projectId?: string
  path: string
  branch?: string
}

/** Legacy custom skill (kept for old rows; the shared repo replaces it). */
export interface CustomSkill {
  name: string
  description?: string
}

/** Shared skill repository entry (skills v2 contract §3). */
export interface Skill {
  id: string
  slug: string
  name: string
  description: string
  body: string
  createdBy?: string
  createdByKind?: string
  defaultSelected: boolean
  enabled: boolean
  createdAt?: string
  updatedAt?: string
}

export interface SkillInput {
  slug?: string
  name?: string
  description?: string
  body?: string
  defaultSelected?: boolean
  enabled?: boolean
}

/** Effective (resolved) agent config from GET /agents + /agents/{id}. */
export interface EffectiveAgentPermissions {
  allowCreateNiuma?: boolean
  maxNiuma?: number
  requireApproval?: boolean
  workspaceAccess?: boolean
  networkAccess?: boolean
  // alias keys kept by the hub for compatibility
  allowWorkspaceOps?: boolean
  allowNetwork?: boolean
  dangerousNeedsApproval?: boolean
}

export interface EffectiveAgentConfig {
  role?: string
  runtime?: string
  model?: string
  provider?: string
  roleTemplate?: string
  prompt?: string
  /** Provenance of the persona prompt only: template id or "none" (M9). */
  personaTemplateId?: string
  skills?: string[]
  customSkills?: CustomSkill[]
  permissions?: EffectiveAgentPermissions
  defaultProjectId?: string
  language?: string
  inheritLeaderConfig?: boolean
}

/** D2 §8.1 last-turn outcome projection on agent list/detail. */
export interface AgentLastTurn {
  status: 'replied' | 'no_reply' | 'deliveredNoReply' | string
  at?: string
  roomId?: string
}

export interface Agent {
  id: string
  name: string
  role: string
  runtime: string
  model?: string
  provider?: string
  status: AgentStatus
  statusRaw: string
  /** Direct (boss↔leader) room id, when the hub reports it. */
  directRoomId?: string
  /** Parent leader for role=niuma agents (team UI). */
  leaderId?: string
  /** Current assigned task summary/id, when the hub reports it. */
  currentTask?: string
  currentTaskId?: string
  /** Most recent runtime/spawn failure message (AgentDetail projection). */
  lastError?: string
  /** Explicit failure classification/code/timestamp persisted with lastError (T5a). */
  lastErrorKind?: string
  lastErrorCode?: string
  lastErrorAt?: string
  /** Agent's currently active room (room_enter), when reported. */
  activeRoomId?: string
  /** Execution node the agent is placed on (M6.3). */
  nodeId?: string
  /** Read-only node projection (T5a): node status and name of the placed node. */
  nodeStatus?: string
  nodeName?: string
  /** Current site room projection (GET /agents/{id} M7). */
  currentRoom?: { id: string; kind: string; title?: string }
  /** Read-only current room from GET /agents/{id} (lead ruling Q2). */
  currentRoomId?: string
  /** H3 read-only working indicator projection (server in-memory turn state; never persisted). */
  working?: boolean
  workingRoomId?: string
  workingSince?: string
  /** Boss-visible room id: leader=direct room, niuma=team room (kind=work). */
  roomId?: string
  effectiveConfig?: EffectiveAgentConfig
  inherited?: Record<string, boolean>
  /** D2 §8.1 last-turn outcome (未回复状态). */
  lastTurn?: AgentLastTurn
  /** Latest boss-visible room message (leader list preview). */
  lastMessage?: string
  /** Card preview kind for the leader list (`approval|notice|acceptance|meeting_request`). */
  lastMessageKind?: string
  /** Card projection of the newest message when it is a card (CR-004). */
  lastCard?: MessageCardPayload | null
  /** Unread boss-visible messages after the boss read cursor. */
  unreadCount?: number
  roleTemplate?: string
  language?: string
  /** Provenance of the persona prompt only: template id or "none" (M9). */
  personaTemplateId?: string
  /** Convenience projection: workspace binding path. */
  workspace?: string
  workspaceBinding?: WorkspaceBinding
  worktree?: string
  branch?: string
  createdAt?: string
}

export type RoomKind = 'boss' | 'leader' | 'office' | 'meeting' | 'acceptance' | string

export interface MeetingInfo {
  id: string
  roomId: string
  leaderId?: string
  issueId?: string
  title: string
  status: string
  createdAt?: string
  closedAt?: string
}

export interface RoomMember {
  id?: string
  roomId?: string
  agentId?: string
  role?: string
  displayName?: string
  joinedAt?: string
}

/** Legacy room payloads listed agent ids; T7 room summaries list member rows. */
export type RoomMemberLike = string | RoomMember

export interface RoomLatestMessage {
  id: string
  seq: number
  createdAt?: string
  authorId?: string
  authorName?: string
  authorRole?: string
  kind?: string
  text?: string
  threadRootId?: string
}

export interface Room {
  id: string
  kind: RoomKind
  status: string
  agentId?: string
  title?: string
  latestSeq: number
  /** Messages after the boss read cursor (room entry red dot). */
  unreadCount?: number
  members: RoomMemberLike[]
  /** Newest message projection from GET /rooms summaries (T7). */
  latestMessage?: RoomLatestMessage | null
  meeting?: MeetingInfo
  /** Issue bound to a meeting/acceptance room (M7). */
  issueId?: string
  /** Boss room id when the hub exposes it on a room payload (M7). */
  bossRoomId?: string
}

export type MessageKind = 'text' | 'notice' | 'approval_request' | 'acceptance' | 'decision' | 'meeting_request' | string

/** Read-only card projection attached to card messages (CR-004, §3). */
export interface MessageCardPayload {
  kind: 'approval' | 'notice' | 'acceptance' | 'meeting_request' | string
  id: string
  status?: string
  title?: string
  text?: string
  why?: string
  risk?: string
  summary?: string
  agenda?: string
  participantIds?: string[]
  meetingId?: string
  projectId?: string
  issueId?: string
  howVerified?: unknown
  evidence?: unknown
  knownLimits?: string
  branch?: string
  round?: number
  [key: string]: unknown
}

/** Who a request waits on or who decided it (T5 request projection). */
export interface RequestActor {
  id: string
  name: string
  role?: string
  isBoss?: boolean
}

/** Optional outcome line attached to an approved request (e.g. task 已完成). */
export interface RequestResult {
  label?: string
  refId?: string
  url?: string
}

/** Derived state of one request content part in a message (server projection). */
export interface RequestState {
  status: 'pending' | 'approved' | 'rejected' | 'withdrawn' | string
  pendingWith?: RequestActor
  decidedBy?: RequestActor
  decidedAt?: string
  decisionMessageId?: string
  reason?: string
  result?: RequestResult
}

/** Derived summary of one decision content part in a message (T5 projection). */
export interface DecisionState {
  request: string
  kind?: string
  title?: string
  url?: string
  approve: boolean
  decidedBy?: RequestActor
}

/** One card object in a message content array (PRD 4.4). */
export interface MessageContentObject {
  type: 'image' | 'link' | 'request' | 'decision'
  [key: string]: unknown
}

/** Message content array element: plain text string or a typed card object. */
export type MessageContent = string | MessageContentObject

export interface Message {
  id: string
  seq: number
  author: string
  authorName?: string
  /** Canonical author kind: boss | leader | niuma | cos | system. */
  authorKind?: string
  kind: MessageKind
  /** Ordered content array: text strings and typed card objects. */
  content: MessageContent[]
  data: Record<string, unknown>
  /** Chat images normalized from `data.images` (pool references or legacy inline data URLs). */
  images?: ChatImage[]
  /** Quoted-reference card normalized from `data.ref` (board / knowledge / file). */
  reference?: ReferenceCard
  /** Card projection for approval/notice/acceptance/meeting_request messages. */
  card?: MessageCardPayload
  /** Derived request states (aligned with request content parts, T5). */
  requests?: RequestState[]
  /** Derived decision summaries (aligned with decision content parts, T5). */
  decisions?: DecisionState[]
  /** True when this CoS-authored message was actually said by the Boss (T6; Boss view only). */
  bossAuthored?: boolean
  /** Page-context identity recorded when the Boss sent this message (issue 7). */
  viewId?: string
  /** Hub-internal URL the Boss was viewing when this message was sent (issue 7). */
  viewUrl?: string
  /** Agent ids mentioned by this message (`@cos` etc.). */
  mentions?: string[]
  ts?: string
  threadRootId?: string
  /** Echoed by the hub when it preserves idempotency keys. */
  clientRequestId?: string
  /** Client-side optimistic send flags (Room store merges these onto messages). */
  pending?: boolean
  failed?: boolean
  errorText?: string
}

/** Client-side message wrapper: optimistic send + failure/retry state (D6 §7.5). */
export interface ChatMessage extends Message {
  clientRequestId?: string
}

export interface DecisionInfo {
  refMessageId: string
  decision: 'approved' | 'rejected' | string
  note?: string
  messageId: string
}

/** H1 Boss pending-acceptance queue row (GET /api/v1/acceptances). */
export interface AcceptanceListItem {
  id: string
  issueId: string
  issueIds?: string[]
  issueTitle: string
  issueTitles?: string[]
  issueStatus: string
  projectId: string
  projectName: string
  round: number
  leaderId: string
  leaderName: string
  leaderStatus: string
  roomId: string
  roomStatus: string
  status: string
  summary: string
  howVerified: string
  knownLimits: string
  branch: string
  evidence: string[]
  urls: string[]
  images: string[]
  prs: string[]
  shas: string[]
  checks: string[]
  submittedAt: string
  resolvedAt?: string
  ageHours: number
  flags: string[]
  supersedeCandidates: string[]
}

/** Outcome response for reject / supersede (and MCP withdraw). */
export interface AcceptanceOutcomeResult {
  acceptance: {
    id: string
    issueId: string
    leaderId: string
    roomId: string
    round: number
    status: string
    resolvedAt?: string
  }
  issue: { id: string; status: string; closedAt?: string }
  room?: { id: string; status: string }
  changed: boolean
  message?: unknown
}

/** One audit_log row exposed by GET /api/v1/acceptances/{id}/audits. */
export interface AcceptanceAuditRow {
  id: number
  actorId: string
  action: string
  target?: string
  detail?: unknown
  createdAt: string
  delegatedBy?: string
  roomId?: string
  sourceMessageId?: string
}

export type RuntimeState = 'ready' | 'missing' | 'unsupported' | 'error' | 'unknown'

export interface RuntimeInfo {
  /** Stable id such as `dsh`, `codex`, `claude`, `pi`. */
  id: string
  /** Display name. */
  name: string
  state: RuntimeState
  stateRaw: string
  version?: string
  binPath?: string
  message?: string
  models: string[]
}

export interface MetaInfo {
  version: string
  apiVersion?: string
  dbSchemaVersion?: number
  dataDir?: string
  publicUrl?: string
  startedAt?: string
  logPath?: string
  logDir?: string
  logs: Record<string, string>
  runtimes: RuntimeInfo[]
  /** First-run onboarding completed marker (GET /meta; task-32). */
  onboardingCompleted?: boolean
  /**
   * Existing instance that finished onboarding but has no cos yet
   * (B4 `/meta.needsCoS` = completed && no cos). Such instances
   * land on /leaders (one-time CoS creation entry), never re-run the
   * 8-step onboarding; `onboardingCompleted` is false until a cos exists.
   */
  needsCoS?: boolean
  /** Local DSH CLI defaults inherited by the hub (no secrets). */
  dshDefaults?: DshDefaults
  /** Built-in platform/role prompt copy shown before an override. */
  promptDefaults?: PromptDefaults
}

/**
 * M9/prompt-v10 prompt layers exposed by GET /meta.promptDefaults. Fixed L0
 * texts are read-only; commonPrompt merges the legacy platformIntro and
 * collaborationWorkflow aliases (kept for compatibility), and the per-role
 * prompts feed the preview. Default persona texts feed CoS/Niuma defaults and
 * the default leader template id selects the initial template in pickers.
 */
export interface PromptDefaults {
  commonPrompt?: string
  cosPrompt?: string
  leaderPrompt?: string
  niumaPrompt?: string
  /** Legacy aliases for commonPrompt (both equal commonPrompt on prompt-v10). */
  platformIntro?: string
  collaborationWorkflow?: string
  hardRules?: string
  defaultCoSPersona?: string
  defaultNiumaPersona?: string
  defaultLeaderTemplateId?: string
  promptVersion?: string
}

/** Reusable leader persona template (M9 persona_templates, schema v9). */
export interface PersonaTemplate {
  id: string
  name: string
  description?: string
  body: string
  role: string
  builtin: boolean
  enabled: boolean
  sortOrder?: number
  createdBy?: string
  createdByKind?: string
  createdAt?: string
  updatedAt?: string
}

export interface PersonaTemplateInput {
  name?: string
  description?: string
  body?: string
  role?: string
  enabled?: boolean
  sortOrder?: number
}

/** One layer of GET /agents/{id}/prompt-preview (M9). */
export interface PromptPreviewLayer {
  key: string
  title?: string
  source?: string
  text: string
  templateId?: string
  included?: boolean
}

/** GET /api/v1/agents/{id}/prompt-preview: effective prompt layers (M9). */
export interface PromptPreview {
  agentId: string
  role?: string
  promptVersion?: string
  commonPrompt?: string
  rolePrompt?: string
  personaSource?: string
  personaTemplateId?: string
  skillMode?: string
  skillIds?: string[]
  layers: PromptPreviewLayer[]
  text?: string
}

export interface DshDefaults {
  model?: string
  provider?: string
  profile?: string
  source?: string
  credentialsAvailable?: boolean
}

export interface SettingsInfo {
  dataDir?: string
  logPath?: string
  tokenHash?: string
  autoGit?: boolean
  raw: Record<string, unknown>
}

export interface CreateLeaderInput {
  /** Execution node to place the agent on (M6.3; locked after start). */
  nodeId?: string
  /** Display name; omit/blank lets the hub generate one (slug-as-id, task-30). */
  name?: string
  /** Optional client-previewed slug; the hub uses it as agent.id when free (task-37). */
  slug?: string
  runtime: string
  model?: string
  provider?: string
}

/** POST /api/v1/agents body (lead ruling: one generic endpoint for leader/niuma). */
export interface CreateAgentInput extends CreateLeaderInput {
  role?: 'leader' | 'niuma'
  leaderId?: string
  roleTemplate?: string
  prompt?: string
  /** Persona template provenance: template id, or "none" for no persona (M9). */
  personaTemplateId?: string
  skills?: string[]
  customSkills?: CustomSkill[]
  defaultProjectId?: string
  projectId?: string
  language?: string
  inheritLeaderConfig?: boolean
  maxNiuma?: number
  allowCreateNiuma?: boolean
  config?: Record<string, unknown>
}

export interface SendMessageInput {
  kind: 'text' | 'decision'
  content?: MessageContent[]
  data?: Record<string, unknown>
  /** Mentioned agent ids (must be current room members). */
  mentions?: string[]
  threadRootId?: string
  clientRequestId?: string
  /** Additive Boss page-context fields (omitted when the Boss cancelled context). */
  viewId?: string
  viewUrl?: string
}

export interface SseEvent {
  id?: string
  type: string
  ts?: string
  data: Record<string, unknown>
}

/** M4 boss read models (D4 tables, hub camelCase). */

export interface Project {
  id: string
  name: string
  description?: string
  status: string
  /** Location: either a repo (repoUrl/defaultBranch) or a machine directory (nodeId/directory). */
  repoUrl?: string
  defaultBranch?: string
  nodeId?: string
  directory?: string
  /** Project Playbook Markdown projection (GET project/playbook also served separately). */
  playbook?: string
  createdAt?: string
  updatedAt?: string
  archivedAt?: string
}

/** PATCH /api/v1/projects/{id}: omitted fields stay unchanged, empty strings clear. */
export interface ProjectPatch {
  name?: string
  description?: string
  repoUrl?: string
  defaultBranch?: string
  nodeId?: string
  directory?: string
  status?: string
}

export interface ProjectPlaybook {
  projectId: string
  content: string
  updatedAt?: string
}

/** One audit entry in GET /api/v1/issues/{id}/changes (newest first). */
export interface IssueChange {
  id: string | number
  actorId: string
  actorName: string
  actorRole: string
  isBoss: boolean
  action: string
  summary: string
  detail?: unknown
  createdAt: string
  /** T5 adds these so Boss/CoS can jump to the decision/request message. */
  roomId?: string
  messageId?: string
}

/** POST /api/v1/issues/{id}/owner body: ownerAgentId="" releases ownership. */
export interface IssueOwnerOverrideInput {
  ownerAgentId: string
  reason: string
  scope: string
}

export interface IssueOwnerOverrideResult {
  issue: Issue
  previousOwnerAgentId: string
  changed: boolean
  action: string
}

/** PATCH /api/v1/issues/{id}: omitted fields stay unchanged, empty strings clear. */
export interface IssuePatch {
  title?: string
  goal?: string
  frame?: string
  track?: string
  priority?: string
  waitingOnIssueId?: string
  ownerAgentId?: string
  status?: string
  archived?: boolean
}

/** T5 pending request projection (additive; may be absent on older Hubs). */
export interface IssuePendingRequest {
  messageId?: string
  roomId?: string
  authorId?: string
  authorName?: string
  kind?: string
  body?: string
  createdAt?: string
  url?: string
  [key: string]: unknown
}

export interface Issue {
  id: string
  projectId: string
  title: string
  goal: string
  acceptance: string
  constraints: string
  /** 1-based per-project issue number (T6b read model; defaults to 0). */
  number?: number
  /** high | medium | low (empty when older payloads omit it). */
  priority?: string
  track?: string
  waitingOnIssueId?: string
  frame?: string
  ownerAgentId?: string
  /**
   * Ownership + in-flight read projection (derived by the Hub, additive):
   * ownerStatus is active|left|archived|none; inFlight is true only when an
   * in_progress task exists (ownerRunning is informational and never makes
   * the issue in flight); inFlightTask* detail the in_progress tasks.
   * Absent on older responses.
   */
  ownerStatus?: 'active' | 'left' | 'archived' | 'none' | string
  ownerName?: string
  ownerRunning?: boolean
  inFlight?: boolean
  inFlightTaskIds?: string[]
  inFlightTaskCount?: number
  status: string
  acceptanceRound: number
  /** Task rollup projection for the issue list (defaults to 0/0). */
  taskTotal?: number
  taskDone?: number
  /** T5 pending request projection (when present, counts as 等批准). */
  pendingRequest?: IssuePendingRequest
  createdAt?: string
  updatedAt?: string
  closedAt?: string
  archivedAt?: string
}

export interface Task {
  id: string
  issueId: string
  /** 1-based task number inside the issue (defaults to 0; >0 gives `#number`). */
  number?: number
  title: string
  description?: string
  /** Markdown Brief (T3); empty falls back to the legacy description. */
  brief?: string
  /** Markdown completion criteria; empty renders `—`. */
  completionCriteria?: string
  status: string
  ownerAgentId?: string
  branch?: string
  mrUrl?: string
  dependsOn?: string
  /** T3 dependency task ids; defaults to an empty array. */
  dependsOnIds?: string[]
  worktree?: string
  createdAt?: string
  updatedAt?: string
}

export interface KnowledgeFile {
  path: string
  bytes: number
  modifiedAt?: string
}

export interface KnowledgeTree {
  projectId: string
  files: KnowledgeFile[]
}

export interface KnowledgeFileContent {
  path: string
  content: string
  bytes: number
  updatedAt?: string
}

/** PUT /api/v1/projects/{id}/knowledge/file → updated ordinary markdown file. */
export interface KnowledgeFileWriteResult {
  projectId: string
  path: string
  content: string
  bytes: number
  updatedAt?: string
}

/** Board read model (GET /api/v1/projects/{id}/board?path=...). */
export type BoardNodeType = 'markdown' | 'mermaid' | 'image' | 'link' | string

export interface BoardNode {
  id: string
  rev: number
  type: BoardNodeType
  text?: string
  url?: string
  href?: string
}

export interface BoardBadLine {
  line: number
  /** 0-based combined-entry position; 0 may be omitted by the Hub JSON. */
  index: number
  raw: string
  error: string
  kind?: string
}

export interface BoardReadResult {
  projectId: string
  path: string
  nodes: BoardNode[]
  badLines: BoardBadLine[]
  href: string
}

/** POST /api/v1/projects/{id}/board/ops body op (T4 uses update/insert/move/delete). */
export interface BoardOp {
  op: 'update' | 'insert' | 'move' | 'delete' | string
  id?: string
  rev?: number
  after?: string
  before?: string
  type?: BoardNodeType
  text?: string
  url?: string
}

export interface BoardEditResult {
  projectId: string
  path: string
  changed: BoardNode[]
}

/** CONFLICT details for board ops: ApiError.details.actual. */
export interface BoardConflict {
  actual: BoardNode
}

export interface InstanceSettings {
  server: { host: string; port: number }
  obs: { enabled: boolean; logLevel: string; retentionDays: number; maxTotalMB: number }
  mcp: { toolTimeoutMs: number }
  autogit: { enabled: boolean; debounceMs: number }
  onboarding?: { completed: boolean }
}

/** M4 whiteboard read model (GET /api/v1/boards/{issueId}). */

export interface BoardBlock {
  id: string
  text: string
  index: number
}

export interface BoardPage {
  pageId: string
  title: string
  path: string
  updatedAt?: string
  blocks: BoardBlock[]
}

export interface BoardWarning {
  kind: string
  pageId?: string
  blockId?: string
  targetPageId?: string
  targetBlockId?: string
  message?: string
}

export interface Board {
  issueId: string
  readOnly: boolean
  pages: BoardPage[]
  warnings: BoardWarning[]
}

export interface AutoGitStatus {
  enabled: boolean
  initialized: boolean
  debounceMs?: number
  lastCommitAt?: string
  lastCommitMessage?: string
  lastError?: string
}


/* -------------------------------------------------------------------------- */
/* M7: CoS / sites / global meetings (backend plan §3)                        */
/* -------------------------------------------------------------------------- */

export interface CoSInfo {
  agent: Agent
  config: Record<string, unknown>
  effectiveConfig?: EffectiveAgentConfig
  prompt: string
  skills: string[]
  currentRoomId: string
  currentRoom?: { id: string; kind: string; title?: string }
  /** Boss room id (alias of currentRoomId). */
  roomId: string
  unreadCount: number
}

export interface CreateCoSInput {
  runtime: string
  model?: string
  provider?: string
  name?: string
  systemPrompt?: string
  prompt?: string
  skills?: string[]
  nodeId?: string
}

export interface CreateCoSResult {
  agent: Agent
  /** Raw agent token — returned once, never stored. */
  token?: string
  roomId: string
  config?: Record<string, unknown>
  currentRoomId?: string
}

export interface AgentSiteRoom {
  id: string
  kind: string
  title?: string
}

/** GET /api/v1/sites row. */
export interface AgentSite {
  agentId: string
  role: string
  displayName?: string
  currentRoomId: string
  room: AgentSiteRoom
  updatedAt?: string
}

export interface MeetingParticipant {
  agentId: string
  role?: string
  name?: string
}

/** GET /api/v1/meetings row / detail. */
export interface MeetingSummary {
  id: string
  roomId?: string
  title: string
  agenda?: string
  status: string
  createdBy?: string
  projectId?: string
  issueId?: string
  createdAt?: string
  confirmedAt?: string
  closedAt?: string
  /** Optional stored summary fields (never a close gate). */
  minutes?: string
  decisions?: string
  unresolved?: string
  participants: MeetingParticipant[]
}

export type MeetingDetail = MeetingSummary

/** POST /api/v1/meetings/{id}/close response: minimal state, not a full meeting. */
export interface CloseMeetingResult {
  meetingId: string
  roomId?: string
  status: string
  restored?: string[]
  stayed?: string[]
  /** Present only if the hub echoes a full meeting object. */
  meeting?: MeetingSummary
}

export interface ConfirmMeetingResult {
  meetingId: string
  roomId: string
  status: string
  participants?: MeetingParticipant[]
  entered?: boolean
}

export interface CreateMeetingInput {
  title: string
  agenda?: string
  participantIds?: string[]
  projectId?: string
  issueId?: string
}
