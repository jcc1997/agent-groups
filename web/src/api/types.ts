/**
 * Boss-side domain view models (D3 §3). Hand-written per D6 §7.3; the API
 * layer normalizes hub JSON into these shapes.
 */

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
  containerAccess?: boolean
  networkAccess?: boolean
  // alias keys kept by the hub for compatibility
  allowWorkspaceOps?: boolean
  allowContainerOps?: boolean
  allowNetwork?: boolean
  dangerousNeedsApproval?: boolean
}

export interface EffectiveAgentConfig {
  role?: string
  runtime?: string
  model?: string
  roleTemplate?: string
  prompt?: string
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
  status: AgentStatus
  statusRaw: string
  /** Direct (boss↔leader) room id, when the hub reports it. */
  directRoomId?: string
  /** Parent leader for role=niuma agents (team UI). */
  leaderId?: string
  /** Current assigned task summary/id, when the hub reports it. */
  currentTask?: string
  currentTaskId?: string
  /** Agent's currently active room (room_enter), when reported. */
  activeRoomId?: string
  /** Read-only current room from GET /agents/{id} (lead ruling Q2). */
  currentRoomId?: string
  /** Boss-visible room id: leader=direct room, niuma=team room (kind=work). */
  roomId?: string
  effectiveConfig?: EffectiveAgentConfig
  inherited?: Record<string, boolean>
  /** D2 §8.1 last-turn outcome (未回复状态). */
  lastTurn?: AgentLastTurn
  /** Latest boss-visible room message (leader list preview). */
  lastMessage?: string
  /** Unread boss-visible messages after the boss read cursor. */
  unreadCount?: number
  roleTemplate?: string
  language?: string
  /** Convenience projection: workspace binding path. */
  workspace?: string
  workspaceBinding?: WorkspaceBinding
  worktree?: string
  branch?: string
  createdAt?: string
}

export type RoomKind = 'direct' | 'meeting' | 'acceptance' | string

export interface MeetingInfo {
  id: string
  roomId: string
  leaderId?: string
  requirementId?: string
  title: string
  status: string
  createdAt?: string
  closedAt?: string
}

export interface Room {
  id: string
  kind: RoomKind
  status: string
  agentId?: string
  title?: string
  latestSeq: number
  members: string[]
  meeting?: MeetingInfo
}

export type MessageKind = 'text' | 'notice' | 'approval_request' | 'acceptance' | 'decision' | string

export interface Message {
  id: string
  seq: number
  author: string
  authorName?: string
  kind: MessageKind
  text: string
  data: Record<string, unknown>
  ts?: string
  threadRootId?: string
  /** Echoed by the hub when it preserves idempotency keys. */
  clientRequestId?: string
}

/** Client-side message wrapper: optimistic send + failure/retry state (D6 §7.5). */
export interface ChatMessage extends Message {
  clientRequestId?: string
  pending?: boolean
  failed?: boolean
  errorText?: string
}

export interface DecisionInfo {
  refMessageId: string
  decision: 'approved' | 'rejected' | string
  note?: string
  messageId: string
}

export type TodoKind = 'meeting' | 'approval' | 'acceptance' | 'other'

export interface Todo {
  id: string
  kind: TodoKind
  kindRaw: string
  status: 'pending' | 'done' | 'other'
  agentId?: string
  roomId?: string
  messageId?: string
  title?: string
  createdAt?: string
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
  startedAt?: string
  logPath?: string
  logDir?: string
  logs: Record<string, string>
  runtimes: RuntimeInfo[]
  /** First-run onboarding completed marker (GET /meta; task-32). */
  onboardingCompleted?: boolean
  /** Local DSH CLI defaults inherited by the hub (no secrets). */
  dshDefaults?: DshDefaults
  /** Built-in platform/role prompt copy shown before an override. */
  promptDefaults?: PromptDefaults
}

export interface PromptDefaults {
  platformLeader?: string
  platformNiuma?: string
  roleGeneral?: string
  roleDev?: string
  roleQA?: string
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
  text?: string
  data?: Record<string, unknown>
  threadRootId?: string
  clientRequestId?: string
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
  containerConfig?: string
  createdAt?: string
  updatedAt?: string
  archivedAt?: string
}

export interface Requirement {
  id: string
  projectId: string
  title: string
  goal: string
  acceptance: string
  constraints: string
  ownerAgentId?: string
  status: string
  acceptanceRound: number
  createdAt?: string
  updatedAt?: string
  closedAt?: string
}

export interface Task {
  id: string
  requirementId: string
  title: string
  description?: string
  status: string
  ownerAgentId?: string
  branch?: string
  mrUrl?: string
  dependsOn?: string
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
}

export interface InstanceSettings {
  server: { host: string; port: number }
  obs: { enabled: boolean; logLevel: string; retentionDays: number; maxTotalMB: number }
  mcp: { toolTimeoutMs: number }
  autogit: { enabled: boolean; debounceMs: number }
  onboarding?: { completed: boolean }
  prompts: { platformLeader: string; platformNiuma: string; roleGeneral: string; roleDev: string; roleQA: string }
}

/** M4 whiteboard read model (GET /api/v1/boards/{requirementId}). */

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
  requirementId: string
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
