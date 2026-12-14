// Package shared is the minimal shared kernel: cross-domain data types, error
// codes and DTOs used by the applications layer, the infrastructure adapters
// and the hub HTTP layer (D1 §3.3 item 3/6).
//
// It carries no business rules and imports nothing from other domain packages.
package shared

import "encoding/json"

// Runtime names supported by v1 (D2 §1.1).
const (
	RuntimeDSH    = "dsh"
	RuntimeCodex  = "codex"
	RuntimeClaude = "claude"
	RuntimePi     = "pi"
	// RuntimeFake is the in-process deterministic runtime used for dev/E2E.
	RuntimeFake = "fake"
)

// Runtimes returns the supported runtimes in display order.
func Runtimes() []string {
	return []string{RuntimeDSH, RuntimeCodex, RuntimeClaude, RuntimePi}
}

// IsRuntime reports whether rt is an agent runtime accepted by the agents
// domain (the four real runtimes plus the in-process fake used for dev/E2E).
func IsRuntime(rt string) bool {
	if rt == RuntimeFake {
		return true
	}
	for _, r := range Runtimes() {
		if r == rt {
			return true
		}
	}
	return false
}

// Agent roles (D4 agents.role).
const (
	RoleLeader = "leader"
	RoleNiuma  = "niuma"
	RoleBoss   = "boss" // room member role only
)

// Agent lifecycle states (D1 §5.2, D4 agents.status).
const (
	AgentCreated  = "created"
	AgentStarting = "starting"
	AgentIdle     = "idle"
	AgentRunning  = "running"
	AgentStalled  = "stalled"
	AgentStopped  = "stopped"
	AgentError    = "error"
	AgentArchived = "archived"
)

// Room kinds (D4 rooms.kind).
const (
	RoomDirect     = "direct"
	RoomMeeting    = "meeting"
	RoomAcceptance = "acceptance"
	RoomWork       = "work"
)

// Room statuses (D4 rooms.status).
const (
	RoomOpen    = "open"
	RoomClosing = "closing"
	RoomClosed  = "closed"
)

// Message kinds (D3 §2.5).
const (
	MessageText            = "text"
	MessageNotice          = "notice"
	MessageApprovalRequest = "approval_request"
	MessageAcceptance      = "acceptance"
	MessageDecision        = "decision"
)

// Author kinds (D4 messages.author_kind).
const (
	AuthorBoss   = "boss"
	AuthorLeader = "leader"
	AuthorNiuma  = "niuma"
	AuthorSystem = "system"
)

// Todo kinds / statuses (D4 todos).
const (
	TodoMeeting    = "meeting"
	TodoApproval   = "approval"
	TodoAcceptance = "acceptance"

	TodoPending = "pending"
	TodoDone    = "done"
)

// Notice statuses (D4 notices).
const (
	NoticePending   = "pending"
	NoticeDelivered = "delivered"
)

// Decision values carried by boss `decision` messages (D3 §2.5).
const (
	DecisionApproved = "approved"
	DecisionRejected = "rejected"
)

// Requirement statuses (D4 requirements.status).
const (
	RequirementDraft     = "draft"
	RequirementOpen      = "open"
	RequirementAccepting = "accepting"
	RequirementAccepted  = "accepted"
	RequirementRejected  = "rejected"
	RequirementClosed    = "closed"
	RequirementCancelled = "cancelled"
)

// Task statuses (D4 tasks.status).
const (
	TaskBacklog    = "backlog"
	TaskInProgress = "in_progress"
	TaskBlocked    = "blocked"
	TaskDone       = "done"
	TaskCancelled  = "cancelled"
)

// Project statuses (D4 projects.status).
const (
	ProjectActive   = "active"
	ProjectArchived = "archived"
)

// Acceptance statuses (D4 acceptances.status).
const (
	AcceptanceSubmitted = "submitted"
	AcceptanceAccepted  = "accepted"
	AcceptanceRejected  = "rejected"
)

// BossMemberID is the stable member_id used for boss cursors (the per-room
// room_members row has its own id; cursors only need a stable actor key).
const BossMemberID = "boss"

// Agent is a leader or niuma (D4 agents).
type Agent struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	Name      string `json:"name"`
	LeaderID  string `json:"leaderId,omitempty"`
	Status    string `json:"status"`
	Runtime   string `json:"runtime"`
	Model     string `json:"model,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	// NodeID is the execution node selected at creation (empty until M6 placement).
	NodeID     string `json:"nodeId,omitempty"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
	ArchivedAt string `json:"archivedAt,omitempty"`
	// RoomID is filled by list/detail APIs (leader: direct room; niuma: team room).
	RoomID string `json:"roomId,omitempty"`
	// ActiveRoomID/CurrentRoomID are the room_enter active room projections
	// (currentRoomId is the lead-approved field name; activeRoomId kept as alias).
	ActiveRoomID  string `json:"activeRoomId,omitempty"`
	CurrentRoomID string `json:"currentRoomId,omitempty"`
	// CurrentTaskID/Title are projections of the agent's latest non-terminal task.
	CurrentTaskID    string `json:"currentTaskId,omitempty"`
	CurrentTaskTitle string `json:"currentTaskTitle,omitempty"`
	// EffectiveConfig is the resolved config (projection, read APIs only).
	EffectiveConfig json.RawMessage `json:"effectiveConfig,omitempty"`
	// Inherited marks fields currently inherited from the parent layer.
	Inherited map[string]bool `json:"inherited,omitempty"`
	// LastTurn is the last runtime turn outcome (D2 §8.1; projection).
	LastTurn *LastTurn `json:"lastTurn,omitempty"`
	// LastMessage is the last boss-visible message text in the agent's room.
	LastMessage string `json:"lastMessage,omitempty"`
	// UnreadCount counts boss-visible messages after the boss read cursor.
	UnreadCount int `json:"unreadCount,omitempty"`
	// Workspace is the agent's project worktree binding (B2 projection).
	Workspace *WorkspaceBinding `json:"workspace,omitempty"`
	// RoleTemplate/Language are effective-config projections for list consumers.
	RoleTemplate string `json:"roleTemplate,omitempty"`
	Language     string `json:"language,omitempty"`
}

// Skill is one shared-repo skill row (Stage4 skills v2; schema v4).
type Skill struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	Body            string `json:"body"`
	CreatedBy       string `json:"createdBy"`
	CreatedByKind   string `json:"createdByKind"`
	DefaultSelected bool   `json:"defaultSelected"`
	Enabled         bool   `json:"enabled"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
}

// SuggestedName is GET /api/v1/agents/name-suggestion (onboarding setup v2):
// slug is the would-be agent id, name its title-cased display form.
type SuggestedName struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

// ConfigAudit is one agent-config change record (agent_config_audits; N16).
type ConfigAudit struct {
	ID        string          `json:"id"`
	AgentID   string          `json:"agentId"`
	ChangedBy string          `json:"changedBy"`
	Before    json.RawMessage `json:"before,omitempty"`
	After     json.RawMessage `json:"after,omitempty"`
	CreatedAt string          `json:"createdAt"`
}

// WorkspaceBinding is one agent's project worktree binding (B2).
type WorkspaceBinding struct {
	ProjectID string `json:"projectId"`
	Path      string `json:"path"`
	Branch    string `json:"branch"`
}

// LastTurn is the last turn outcome projected for boss UI / D2 §8.1.
type LastTurn struct {
	Status string `json:"status"` // replied|no_reply|deliveredNoReply
	RoomID string `json:"roomId,omitempty"`
	At     string `json:"at,omitempty"`
}

// Room is one room (D4 rooms).
type Room struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Title         string `json:"title"`
	RequirementID string `json:"requirementId,omitempty"`
	Status        string `json:"status"`
	CreatedAt     string `json:"createdAt"`
	ClosedAt      string `json:"closedAt,omitempty"`
}

// RoomMember is one room membership (D4 room_members).
type RoomMember struct {
	ID          string `json:"id"`
	RoomID      string `json:"roomId"`
	AgentID     string `json:"agentId,omitempty"`
	Role        string `json:"role"`
	DisplayName string `json:"displayName"`
	JoinedAt    string `json:"joinedAt"`
}

// Message is one room message, including card payloads (D4 messages).
type Message struct {
	ID           string          `json:"id"`
	RoomID       string          `json:"roomId"`
	ThreadRootID string          `json:"threadRootId,omitempty"`
	Seq          int64           `json:"seq"`
	AuthorID     string          `json:"authorId"`
	AuthorKind   string          `json:"authorKind"`
	Text         string          `json:"text"`
	Kind         string          `json:"kind"`
	Data         json.RawMessage `json:"data,omitempty"`
	Mentions     json.RawMessage `json:"mentions,omitempty"`
	Reference    string          `json:"reference,omitempty"`
	ClientMsgID  string          `json:"clientMsgId,omitempty"`
	CreatedAt    string          `json:"createdAt"`
}

// Todo is a boss-facing todo projected from a card message (D4 todos).
type Todo struct {
	ID         string          `json:"id"`
	LeaderID   string          `json:"leaderId"`
	Kind       string          `json:"kind"`
	Title      string          `json:"title"`
	RefID      string          `json:"refId,omitempty"`
	Context    json.RawMessage `json:"context,omitempty"`
	Status     string          `json:"status"`
	CreatedAt  string          `json:"createdAt"`
	ResolvedAt string          `json:"resolvedAt,omitempty"`
}

// Notice is an agent-inbox entry (D4 notices).
type Notice struct {
	ID          string          `json:"id"`
	AgentID     string          `json:"agentId"`
	Kind        string          `json:"kind"`
	Payload     json.RawMessage `json:"payload,omitempty"`
	Priority    int             `json:"priority"`
	Status      string          `json:"status"`
	CreatedAt   string          `json:"createdAt"`
	DeliveredAt string          `json:"deliveredAt,omitempty"`
}

// Delivery records one coalesced delivery batch (D4 deliveries).
type Delivery struct {
	ID            string `json:"id"`
	AgentID       string `json:"agentId"`
	RoomID        string `json:"roomId"`
	ThreadRootID  string `json:"threadRootId,omitempty"`
	MessageIDs    string `json:"messageIds"`
	RequestedMode string `json:"requestedMode"`
	AppliedMode   string `json:"appliedMode,omitempty"`
	Degraded      bool   `json:"degraded"`
	Status        string `json:"status"`
	Attempts      int    `json:"attempts"`
	LastError     string `json:"lastError,omitempty"`
	CreatedAt     string `json:"createdAt"`
}

// Node is one execution machine registered with the hub (D8).
type Node struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// TokenHash is store-only; never serialized to API clients.
	TokenHash    string          `json:"-"`
	Version      string          `json:"version,omitempty"`
	Platform     string          `json:"platform,omitempty"`
	Arch         string          `json:"arch,omitempty"`
	Capabilities json.RawMessage `json:"capabilities,omitempty"`
	LastSeenAt   string          `json:"lastSeenAt,omitempty"`
	CreatedAt    string          `json:"createdAt"`
	RevokedAt    string          `json:"revokedAt,omitempty"`
	// Status is a read projection: online|recently_lost|offline|revoked.
	Status string `json:"status,omitempty"`
}

// NodeStatus values exposed by the API (D8).
const (
	NodeOnline       = "online"
	NodeRecentlyLost = "recently_lost"
	NodeOffline      = "offline"
	NodeRevoked      = "revoked"
)

// NodeJoinInput is POST /api/v1/nodes/join.
type NodeJoinInput struct {
	Token        string          `json:"token"`
	Name         string          `json:"name"`
	Version      string          `json:"version"`
	Platform     string          `json:"platform"`
	Arch         string          `json:"arch"`
	Capabilities json.RawMessage `json:"capabilities"`
}

// NodeJoinResult returns the node token exactly once.
type NodeJoinResult struct {
	Node  Node   `json:"node"`
	Token string `json:"token"`
}

// Project is a work project (D4 projects).
type Project struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description"`
	Status          string `json:"status"`
	RepoURL         string `json:"repoUrl,omitempty"`
	DefaultBranch   string `json:"defaultBranch,omitempty"`
	ContainerConfig string `json:"containerConfig"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
	ArchivedAt      string `json:"archivedAt,omitempty"`
}

// Requirement is a work requirement (D4 requirements).
type Requirement struct {
	ID              string `json:"id"`
	ProjectID       string `json:"projectId"`
	Title           string `json:"title"`
	Goal            string `json:"goal"`
	Acceptance      string `json:"acceptance"`
	Constraints     string `json:"constraints"`
	OwnerAgentID    string `json:"ownerAgentId"`
	Status          string `json:"status"`
	AcceptanceRound int    `json:"acceptanceRound"`
	CreatedAt       string `json:"createdAt"`
	UpdatedAt       string `json:"updatedAt"`
	ClosedAt        string `json:"closedAt,omitempty"`
}

// Task is a work task (D4 tasks).
type Task struct {
	ID            string `json:"id"`
	RequirementID string `json:"requirementId"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	Status        string `json:"status"`
	OwnerAgentID  string `json:"ownerAgentId,omitempty"`
	Branch        string `json:"branch"`
	MRURL         string `json:"mrUrl"`
	DependsOn     string `json:"dependsOn"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
}

// Acceptance is one acceptance round (D4 acceptances; id = card message id).
type Acceptance struct {
	ID            string `json:"id"`
	RequirementID string `json:"requirementId"`
	LeaderID      string `json:"leaderId"`
	RoomID        string `json:"roomId"`
	Summary       string `json:"summary"`
	Branch        string `json:"branch"`
	Evidence      string `json:"evidence"`
	Round         int    `json:"round"`
	Status        string `json:"status"`
	CreatedAt     string `json:"createdAt"`
	ResolvedAt    string `json:"resolvedAt,omitempty"`
}

// RuntimeInfo is the detection result for one runtime (G3 /api/v1/meta).
type RuntimeInfo struct {
	Bin       string `json:"bin,omitempty"`
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	State     string `json:"state,omitempty"`
	Error     string `json:"error,omitempty"`
}

// RuntimeDetection maps runtime name -> detection result.
type RuntimeDetection map[string]RuntimeInfo

// Role template ids for agents (stage1 17-agent-configuration §1/§10).
const (
	RoleTemplateGeneral = "general"
	RoleTemplateDev     = "dev"
	RoleTemplateQA      = "qa"
)

// DefaultMaxNiuma is the platform default team limit (stage1 16 §6/17 §4).
const DefaultMaxNiuma = 5

// CreateAgentInput is the POST /api/v1/agents body (leader creation).
// CreateAgentInput is the boss POST /agents body.
//
// skillsSet distinguishes an omitted `skills` field (use repository defaults for
// a new leader) from an explicitly empty list (the human deselected all).
type CreateAgentInput struct {
	Name string `json:"name"`
	// Slug is an optional client-provided agent id (setup preview): validated by
	// the app (^[a-z0-9]+(-[a-z0-9]+)*$) and used as agents.id when free; omitted
	// means the platform generates one.
	Slug     string          `json:"slug,omitempty"`
	Runtime  string          `json:"runtime"`
	Model    string          `json:"model,omitempty"`
	Provider string          `json:"provider,omitempty"`
	Config   json.RawMessage `json:"config,omitempty"`
	// Role/LeaderID allow the boss API to create a niuma (role=niuma + leaderId);
	// empty role defaults to leader.
	Role     string `json:"role,omitempty"`
	LeaderID string `json:"leaderId,omitempty"`
	// Typed convenience fields merged into Config (stage1 create-leader form).
	RoleTemplate        string        `json:"roleTemplate,omitempty"`
	Prompt              string        `json:"prompt,omitempty"`
	Skills              []string      `json:"skills,omitempty"`
	CustomSkills        []CustomSkill `json:"customSkills,omitempty"`
	DefaultProjectID    string        `json:"defaultProjectId,omitempty"`
	Language            string        `json:"language,omitempty"`
	MaxNiuma            *int          `json:"maxNiuma,omitempty"`
	AllowCreateNiuma    *bool         `json:"allowCreateNiuma,omitempty"`
	InheritLeaderConfig *bool         `json:"inheritLeaderConfig,omitempty"`

	skillsSet bool
}

// UnmarshalJSON records whether the request carried a `skills` key.
func (in *CreateAgentInput) UnmarshalJSON(data []byte) error {
	type plain CreateAgentInput
	var decoded plain
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*in = CreateAgentInput(decoded)
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(data, &keys); err == nil {
		_, in.skillsSet = keys["skills"]
	}
	return nil
}

// SkillsProvided reports whether the request explicitly supplied skills.
func (in CreateAgentInput) SkillsProvided() bool {
	return in.skillsSet || in.Skills != nil
}

// CustomSkill is an agent-defined skill (name + description), stage1 17 §3.
type CustomSkill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// WorkerCreateInput is the worker_spawn / POST /leaders/{id}/workers body.
type WorkerCreateInput struct {
	Name         string          `json:"name"`
	Runtime      string          `json:"runtime,omitempty"`
	Model        string          `json:"model,omitempty"`
	Provider     string          `json:"provider,omitempty"`
	RoleTemplate string          `json:"roleTemplate,omitempty"`
	Role         string          `json:"role,omitempty"` // alias for RoleTemplate (dev|qa|general)
	ProjectID    string          `json:"projectId,omitempty"`
	Prompt       string          `json:"prompt,omitempty"`
	Skills       []string        `json:"skills,omitempty"`
	CustomSkills []CustomSkill   `json:"customSkills,omitempty"`
	Inherit      *bool           `json:"inherit,omitempty"`
	Config       json.RawMessage `json:"config,omitempty"`
}

// WorkerCreated is the worker_spawn result (token shown once to the leader agent).
type WorkerCreated struct {
	Agent  Agent           `json:"agent"`
	Token  string          `json:"token,omitempty"`
	RoomID string          `json:"roomId"`
	Config json.RawMessage `json:"config,omitempty"`
	// EffectiveConfig is the resolved inherited config for display.
	EffectiveConfig json.RawMessage `json:"effectiveConfig,omitempty"`
}

// WorkerSummary is worker_list / boss worker list item.
type WorkerSummary struct {
	Agent            Agent           `json:"agent"`
	RoomID           string          `json:"roomId,omitempty"`
	Config           json.RawMessage `json:"config,omitempty"`
	CurrentTaskID    string          `json:"currentTaskId,omitempty"`
	CurrentTaskTitle string          `json:"currentTaskTitle,omitempty"`
}

// Subscription is the room_enter active-room pointer (D4 subscriptions row).
type Subscription struct {
	AgentID          string `json:"agentId"`
	MemberID         string `json:"memberId"`
	RoomID           string `json:"roomId"`
	State            string `json:"state"`
	Epoch            int    `json:"epoch"`
	PreviousRoomID   string `json:"previousRoomId,omitempty"`
	PreviousMemberID string `json:"previousMemberId,omitempty"`
	EnteredAt        string `json:"enteredAt"`
	UpdatedAt        string `json:"updatedAt"`
}

// TaskNote is one task note (D4 task_notes).
type TaskNote struct {
	ID        string `json:"id"`
	TaskID    string `json:"taskId"`
	AuthorID  string `json:"authorId"`
	Text      string `json:"text"`
	CreatedAt string `json:"createdAt"`
}

// CreateAgentResult is returned once when an agent is created (token shown once).
type CreateAgentResult struct {
	Agent           Agent           `json:"agent"`
	Token           string          `json:"token"`
	RoomID          string          `json:"roomId"`
	Config          json.RawMessage `json:"config,omitempty"`
	EffectiveConfig json.RawMessage `json:"effectiveConfig,omitempty"`
}

// AgentDetail is GET /api/v1/agents/{id}.
type AgentDetail struct {
	Agent  Agent           `json:"agent"`
	Config json.RawMessage `json:"config,omitempty"`
	RoomID string          `json:"roomId,omitempty"`
	// ActiveRoomID mirrors the room_enter active room for the UI.
	ActiveRoomID string `json:"activeRoomId,omitempty"`
	// EffectiveConfig/Inherited expose the resolved config + inheritance flags.
	EffectiveConfig json.RawMessage `json:"effectiveConfig,omitempty"`
	Inherited       map[string]bool `json:"inherited,omitempty"`
	// CurrentRoomID is the room_enter active room (top-level convenience).
	CurrentRoomID string `json:"currentRoomId,omitempty"`
	// Workspace/Worktree/Branch expose the B2 worktree binding (top-level).
	Workspace *WorkspaceBinding `json:"workspace,omitempty"`
	Worktree  string            `json:"worktree,omitempty"`
	Branch    string            `json:"branch,omitempty"`
	// HotReloaded reports a niuma skills change that was applied by
	// stop+start (skills v2 hot reload); Warning explains a failed reload.
	HotReloaded bool   `json:"hotReloaded,omitempty"`
	Warning     string `json:"warning,omitempty"`
}

// RoomSummary is room-list entry; RoomDetail adds member data and latest seq.
type RoomSummary struct {
	Room      Room  `json:"room"`
	LatestSeq int64 `json:"latestSeq"`
}

// RoomDetail is GET /api/v1/rooms/{id}.
type RoomDetail struct {
	RoomSummary
	Members []RoomMember `json:"members"`
	// Meeting is set for kind=meeting rooms (M5 meeting page).
	Meeting *Meeting `json:"meeting,omitempty"`
}

// MessagePage is a page of room messages plus the current latest room seq.
type MessagePage struct {
	Messages  []Message `json:"messages"`
	LatestSeq int64     `json:"latestSeq"`
}

// BossMessageInput is POST /api/v1/rooms/{id}/messages (D3 §3.2).
type BossMessageInput struct {
	Kind            string          `json:"kind"`
	Text            string          `json:"text,omitempty"`
	Data            json.RawMessage `json:"data,omitempty"`
	ThreadRootID    string          `json:"threadRootId,omitempty"`
	ClientRequestID string          `json:"clientRequestId,omitempty"`
}

// DecisionData is the payload of a boss decision message (D3 §2.5).
type DecisionData struct {
	RefMessageID string `json:"refMessageId"`
	Decision     string `json:"decision"`
	Note         string `json:"note,omitempty"`
}

// ObsMeta is the /meta observability block (D5 / obs-shape §1).
type ObsMeta struct {
	Enabled     bool              `json:"enabled"`
	LogDir      string            `json:"log_dir"`
	Logs        map[string]string `json:"logs"`
	TurnsDir    string            `json:"turns_dir"`
	TracesFile  string            `json:"traces_file"`
	MetricsFile string            `json:"metrics_file"`
}

// MetaOutput is GET /api/v1/meta.
type MetaOutput struct {
	Version         string            `json:"version"`
	DBSchemaVersion int               `json:"db_schema_version"`
	DataDir         string            `json:"data_dir"`
	LogDir          string            `json:"log_dir"`
	Logs            map[string]string `json:"logs"`
	StartedAt       string            `json:"started_at"`
	PublicURL       string            `json:"publicUrl,omitempty"`
	Runtimes        RuntimeDetection  `json:"runtimes"`
	Obs             ObsMeta           `json:"obs"`
	// OnboardingCompleted mirrors config [onboarding].completed for first-run UI.
	OnboardingCompleted bool `json:"onboardingCompleted"`
	// DshDefaults mirrors the local DSH CLI default model/provider; secrets are
	// never included, only whether a credentials file exists.
	DshDefaults *DshDefaults `json:"dshDefaults,omitempty"`
	// PromptDefaults are built-in text shown in Settings before an override.
	PromptDefaults *PromptDefaults `json:"promptDefaults,omitempty"`
}

// PromptDefaults is the built-in platform/role layer text exposed to Settings
// so the global prompt editor starts from the real current copy.
type PromptDefaults struct {
	PlatformIntro string `json:"platformIntro"`
	RoleLeader    string `json:"roleLeader"`
	RoleNiuma     string `json:"roleNiuma"`
}

// DshDefaults is the safe subset of local DSH CLI configuration exposed to the
// first-run UI. Credential values never leave the host DSH home.
type DshDefaults struct {
	Model                string `json:"model,omitempty"`
	Provider             string `json:"provider,omitempty"`
	Profile              string `json:"profile,omitempty"`
	Source               string `json:"source,omitempty"`
	CredentialsAvailable bool   `json:"credentialsAvailable"`
}

// AcceptanceSubmitInput is the acceptance_submit tool arguments (D3 §2.4).
type AcceptanceSubmitInput struct {
	RequirementID string   `json:"requirementId"`
	Branch        string   `json:"branch,omitempty"`
	Summary       string   `json:"summary"`
	HowVerified   string   `json:"howVerified,omitempty"`
	Evidence      []string `json:"evidence,omitempty"`
	KnownLimits   string   `json:"knownLimits,omitempty"`
}

// ProjectDetail is GET /api/v1/projects/{id}.
type ProjectDetail struct {
	Project      Project       `json:"project"`
	Requirements []Requirement `json:"requirements"`
}

// RequirementDetail is GET /api/v1/requirements/{id}.
type RequirementDetail struct {
	Requirement Requirement `json:"requirement"`
	Tasks       []Task      `json:"tasks"`
}

// KnowledgeFile is one file under projects/<id>/knowledge (M4 read API).
type KnowledgeFile struct {
	Path       string `json:"path"`
	Bytes      int64  `json:"bytes"`
	ModifiedAt string `json:"modifiedAt,omitempty"`
}

// KnowledgeTree is GET /api/v1/projects/{id}/knowledge/tree.
type KnowledgeTree struct {
	ProjectID string          `json:"projectId"`
	Files     []KnowledgeFile `json:"files"`
}

// BossTokenRotated is POST /api/v1/token/rotate (raw token shown once).
type BossTokenRotated struct {
	Token     string `json:"token"`
	CreatedAt string `json:"createdAt"`
}

// SettingsPatchResult is PATCH /api/v1/settings.
type SettingsResult struct {
	Settings        any  `json:"settings"`
	RestartRequired bool `json:"restartRequired"`
}

// KBDoc is one knowledge document submitted to the derived FTS index.
type KBDoc struct {
	Path string
	Text string
}

// KBSearchHit is one kb_search hit.
type KBSearchHit struct {
	Path    string `json:"path"`
	Snippet string `json:"snippet,omitempty"`
}

// BossMemory is a boss-intent memory entry (D4 boss_memories).
type BossMemory struct {
	ID           string `json:"id"`
	ProjectID    string `json:"projectId"`
	Category     string `json:"category"`
	Text         string `json:"text"`
	Status       string `json:"status"`
	SupersedesID string `json:"supersedesId,omitempty"`
	Evidence     string `json:"evidence,omitempty"`
	Importance   int    `json:"importance"`
	UpdatedBy    string `json:"updatedBy,omitempty"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

// Image is a built project image (D4 images, async image_build state).
type Image struct {
	ID          string `json:"id"`
	ProjectID   string `json:"projectId"`
	Tag         string `json:"tag"`
	Dockerfile  string `json:"dockerfile"`
	ContextPath string `json:"contextPath"`
	Ref         string `json:"ref,omitempty"`
	Status      string `json:"status"`
	Error       string `json:"error,omitempty"`
	LogPath     string `json:"logPath,omitempty"`
	CreatedAt   string `json:"createdAt"`
	BuiltAt     string `json:"builtAt,omitempty"`
}

// Container is a project container (D4 containers).
type Container struct {
	ID        string          `json:"id"`
	DockerID  string          `json:"dockerId,omitempty"`
	ProjectID string          `json:"projectId"`
	ImageID   string          `json:"imageId"`
	Name      string          `json:"name,omitempty"`
	Mode      string          `json:"mode"`
	Ref       string          `json:"ref,omitempty"`
	Status    string          `json:"status"`
	Ports     json.RawMessage `json:"ports"`
	CreatedBy string          `json:"createdBy"`
	CreatedAt string          `json:"createdAt"`
	UpdatedAt string          `json:"updatedAt"`
}

// ContainerExec is one async container_exec (D4 container_execs).
type ContainerExec struct {
	ID          string `json:"id"`
	ContainerID string `json:"containerId"`
	AgentID     string `json:"agentId"`
	Command     string `json:"command"`
	Status      string `json:"status"`
	ExitCode    *int   `json:"exitCode,omitempty"`
	OutputPath  string `json:"outputPath,omitempty"`
	Error       string `json:"error,omitempty"`
	CreatedAt   string `json:"createdAt"`
	FinishedAt  string `json:"finishedAt,omitempty"`
}

// Image / container / exec statuses (D4).
const (
	ImageBuilding = "building"
	ImageReady    = "ready"
	ImageFailed   = "failed"

	ContainerCreated = "created"
	ContainerRunning = "running"
	ContainerStopped = "stopped"
	ContainerExited  = "exited"
	ContainerRemoved = "removed"
	ContainerFailed  = "failed"

	ExecRunning   = "running"
	ExecSucceeded = "succeeded"
	ExecFailed    = "failed"
	ExecUnknown   = "unknown"
)

// BoardBlock is one whiteboard block (content truth is markdown, D4 §2.2).
type BoardBlock struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Index int    `json:"index"`
}

// BoardPage is one whiteboard page (one markdown file).
type BoardPage struct {
	ID        string       `json:"pageId"`
	Title     string       `json:"title"`
	Path      string       `json:"path,omitempty"`
	UpdatedAt string       `json:"updatedAt,omitempty"`
	Blocks    []BoardBlock `json:"blocks"`
}

// BoardWarning reports a dangling cross-page reference (D1: 跨页引用失效要提示).
type BoardWarning struct {
	Kind          string `json:"kind"`
	PageID        string `json:"pageId"`
	BlockID       string `json:"blockId"`
	TargetPageID  string `json:"targetPageId"`
	TargetBlockID string `json:"targetBlockId"`
	Message       string `json:"message"`
}

// Board is GET /api/v1/boards/{requirementId} and board_read.
type Board struct {
	RequirementID string         `json:"requirementId"`
	ReadOnly      bool           `json:"readOnly"`
	Pages         []BoardPage    `json:"pages"`
	Warnings      []BoardWarning `json:"warnings"`
}

// Meeting is one meeting room lifecycle record (D4 meetings).
type Meeting struct {
	ID            string `json:"id"`
	RoomID        string `json:"roomId"`
	LeaderID      string `json:"leaderId"`
	RequirementID string `json:"requirementId,omitempty"`
	Title         string `json:"title"`
	Status        string `json:"status"`
	CreatedAt     string `json:"createdAt"`
	ClosedAt      string `json:"closedAt,omitempty"`
}

// Meeting statuses.
const (
	MeetingOpen   = "open"
	MeetingClosed = "closed"
)

// GitStatus is the auto-git committer status (D4 §3, /settings + E2E E8).
type GitStatus struct {
	Enabled           bool   `json:"enabled"`
	Initialized       bool   `json:"initialized"`
	DebounceMs        int    `json:"debounceMs"`
	LastCommitAt      string `json:"lastCommitAt,omitempty"`
	LastCommitMessage string `json:"lastCommitMessage,omitempty"`
	LastError         string `json:"lastError,omitempty"`
}

// Envelope is the delivery envelope text rendered for one agent (D3 §2.6).
type Envelope struct {
	RoomID       string   `json:"roomId"`
	RoomKind     string   `json:"roomKind"`
	LatestSeq    int64    `json:"latestSeq"`
	Unread       int      `json:"unread"`
	PendingNotes []Notice `json:"pendingNotices,omitempty"`
	PendingTodo  *Todo    `json:"pendingTodo,omitempty"`
}
