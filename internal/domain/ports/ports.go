// Package ports declares the persistence and infrastructure ports used by the
// application layer (D1 §4.3). Implementations live in internal/infra; the
// domain packages stay persistence-ignorant.
package ports

import (
	"context"
	"encoding/json"
	"time"

	"agent-groups/internal/domain/shared"
)

// Queries is the full persistence surface. Both the autocommit store and a
// transaction implement it, so use cases can compose several aggregates inside
// one SQL transaction via Store.WithTx.
type Queries interface {
	// ----- agents -----
	CreateAgent(ctx context.Context, a shared.Agent, configJSON string) error
	GetAgent(ctx context.Context, id string) (shared.Agent, bool, error)
	ListAgents(ctx context.Context) ([]shared.Agent, error)
	AgentsByLeader(ctx context.Context, leaderID string) ([]shared.Agent, error)
	UpdateAgentStatus(ctx context.Context, id, status, sessionID, updatedAt string) error
	UpdateAgentStatusFrom(ctx context.Context, id, status, sessionID, updatedAt string, from []string) (bool, error)
	UpdateAgentRuntimeModel(ctx context.Context, id, runtime, model, updatedAt string) error
	GetAgentConfig(ctx context.Context, agentID string) (json.RawMessage, error)

	// Execution nodes (D8/M6).
	CreateNodeJoinToken(ctx context.Context, tokenHash, expiresAt, createdAt string) error
	ConsumeNodeJoinToken(ctx context.Context, tokenHash, now string) (bool, error)
	CreateNode(ctx context.Context, node shared.Node) error
	GetNode(ctx context.Context, id string) (shared.Node, bool, error)
	GetNodeByTokenHash(ctx context.Context, tokenHash string) (shared.Node, bool, error)
	ListNodes(ctx context.Context) ([]shared.Node, error)
	UpdateNodeHeartbeat(ctx context.Context, id, version, platform, arch, capabilities, lastSeenAt string) error
	RenameNode(ctx context.Context, id, name, updatedAt string) (bool, error)
	RevokeNode(ctx context.Context, id, revokedAt string) (bool, error)
	PutAgentConfig(ctx context.Context, agentID, configJSON, changedBy, before, after, updatedAt string) error
	ListAgentConfigAudits(ctx context.Context, agentID string, limit int) ([]shared.ConfigAudit, error)
	GetAgentConfigAudit(ctx context.Context, id string) (shared.ConfigAudit, bool, error)
	ReplaceAgentToken(ctx context.Context, agentID, tokenHash, createdAt string) error
	UpdateAgentName(ctx context.Context, id, name, updatedAt string) error

	// ----- rooms -----
	CreateRoom(ctx context.Context, room shared.Room, members []shared.RoomMember) error
	GetRoom(ctx context.Context, id string) (shared.Room, bool, error)
	ListRooms(ctx context.Context) ([]shared.Room, error)
	ListRoomsByAgent(ctx context.Context, agentID string) ([]shared.Room, error)
	RoomMembers(ctx context.Context, roomID string) ([]shared.RoomMember, error)
	RoomAgentMembers(ctx context.Context, roomID string) ([]shared.RoomMember, error)
	GetRoomMemberByAgent(ctx context.Context, roomID, agentID string) (shared.RoomMember, bool, error)
	IsBossMember(ctx context.Context, roomID string) (bool, error)
	DirectRoomForAgent(ctx context.Context, agentID string) (shared.Room, bool, error)
	CloseRoom(ctx context.Context, roomID, closedAt string) error
	LatestSeq(ctx context.Context, roomID, threadRootID string) (int64, error)
	InsertMessage(ctx context.Context, m shared.Message) error
	MessagesByClientIDs(ctx context.Context, ids []string) ([]shared.Message, error)
	MessagesAfter(ctx context.Context, roomID, threadRootID string, afterSeq int64, limit int) ([]shared.Message, error)
	LatestMessage(ctx context.Context, roomID string) (shared.Message, bool, error)
	CountMessagesAfter(ctx context.Context, roomID string, afterSeq int64) (int, error)
	MessagesByIDs(ctx context.Context, ids []string) ([]shared.Message, error)
	GetMessage(ctx context.Context, id string) (shared.Message, bool, error)
	DecisionForRef(ctx context.Context, refID string) (shared.Message, bool, error)
	CursorGet(ctx context.Context, memberID, scope string) (int64, error)
	CursorSet(ctx context.Context, memberID, scope string, seq int64, updatedAt string) error
	UpdateRoomMemberDisplayName(ctx context.Context, roomID, agentID, displayName string) error

	// ----- team / active room (B1/B3) -----
	GetSubscription(ctx context.Context, agentID string) (shared.Subscription, bool, error)
	UpsertSubscription(ctx context.Context, sub shared.Subscription) error

	// ----- todos / notices / deliveries -----
	InsertTodo(ctx context.Context, t shared.Todo) error
	PendingTodo(ctx context.Context, leaderID string) (shared.Todo, bool, error)
	TodoByRef(ctx context.Context, refID string) (shared.Todo, bool, error)
	CloseTodoByRef(ctx context.Context, refID, resolvedAt string) (int64, error)
	ListTodos(ctx context.Context, status, leaderID string) ([]shared.Todo, error)
	InsertNotice(ctx context.Context, n shared.Notice) error
	ListNotices(ctx context.Context, agentID, status string, limit int) ([]shared.Notice, error)
	PendingNotices(ctx context.Context, agentID string) ([]shared.Notice, error)
	MarkNoticesDelivered(ctx context.Context, ids []string, deliveredAt string) error
	InsertDelivery(ctx context.Context, d shared.Delivery) error
	UpdateDelivery(ctx context.Context, id, status, appliedMode string, degraded bool, lastError string) error
	ListDeliveriesByStatus(ctx context.Context, status string, limit int) ([]shared.Delivery, error)
	FinalizeDelivery(ctx context.Context, id, status, appliedMode, lastError string) error

	// ----- work -----
	CreateProject(ctx context.Context, p shared.Project) error
	GetProject(ctx context.Context, id string) (shared.Project, bool, error)
	ListProjects(ctx context.Context) ([]shared.Project, error)
	UpdateProject(ctx context.Context, p shared.Project) error
	CreateRequirement(ctx context.Context, r shared.Requirement) error
	GetRequirement(ctx context.Context, id string) (shared.Requirement, bool, error)
	ListRequirements(ctx context.Context, projectID string) ([]shared.Requirement, error)
	UpdateRequirement(ctx context.Context, r shared.Requirement) error
	SetRequirementStatus(ctx context.Context, id, status, closedAt, updatedAt string) error
	CreateTask(ctx context.Context, t shared.Task) error
	GetTask(ctx context.Context, id string) (shared.Task, bool, error)
	ListTasks(ctx context.Context, requirementID string) ([]shared.Task, error)
	ListTasksByOwner(ctx context.Context, agentID string) ([]shared.Task, error)
	UpdateTask(ctx context.Context, t shared.Task) error
	InsertTaskNote(ctx context.Context, note shared.TaskNote) error

	// ----- acceptance / audit -----
	InsertAcceptance(ctx context.Context, a shared.Acceptance) error
	GetAcceptance(ctx context.Context, id string) (shared.Acceptance, bool, error)
	GetAcceptanceByRoom(ctx context.Context, roomID string) (shared.Acceptance, bool, error)
	SetAcceptanceStatus(ctx context.Context, id, status, resolvedAt string) error
	InsertAudit(ctx context.Context, actorID, action, target, detail, createdAt string) error

	// ----- skills repository (v4) -----
	ListSkills(ctx context.Context, q string, includeDisabled bool) ([]shared.Skill, error)
	GetSkill(ctx context.Context, id string) (shared.Skill, bool, error)
	SkillsByIDs(ctx context.Context, ids []string) ([]shared.Skill, error)
	CreateSkill(ctx context.Context, s shared.Skill) error
	UpdateSkill(ctx context.Context, id, name, description, body string, defaultSelected, enabled bool, updatedAt string) error
	RenameSkill(ctx context.Context, oldID, newID, updatedAt string) error
	DeleteSkill(ctx context.Context, id string) error

	// ----- knowledge / memory (M4) -----
	KBIndexReplace(ctx context.Context, projectID string, docs []shared.KBDoc) error
	KBIndexUpsert(ctx context.Context, projectID, path, text string) error
	KBIndexDelete(ctx context.Context, projectID, path string) error
	KBSearch(ctx context.Context, projectID, query string, limit int) ([]shared.KBSearchHit, error)
	// ----- meetings (M5) -----
	CreateMeeting(ctx context.Context, m shared.Meeting) error
	GetMeeting(ctx context.Context, id string) (shared.Meeting, bool, error)
	GetMeetingByRoom(ctx context.Context, roomID string) (shared.Meeting, bool, error)
	CloseMeetingByRoom(ctx context.Context, roomID, closedAt string) error

	InsertBossMemory(ctx context.Context, m shared.BossMemory) error
	ListBossMemories(ctx context.Context, projectID, status string, limit int) ([]shared.BossMemory, error)
	GetBossMemory(ctx context.Context, id string) (shared.BossMemory, bool, error)
	UpdateBossMemory(ctx context.Context, m shared.BossMemory) error

	// ----- containers / images / execs (M4 async domain state) -----
	CreateImage(ctx context.Context, img shared.Image) error
	GetImage(ctx context.Context, id string) (shared.Image, bool, error)
	ListImages(ctx context.Context, projectID string) ([]shared.Image, error)
	UpdateImageStatus(ctx context.Context, id, status, errMsg, logPath, builtAt string) error
	CreateContainer(ctx context.Context, c shared.Container) error
	GetContainer(ctx context.Context, id string) (shared.Container, bool, error)
	ListContainers(ctx context.Context, projectID string) ([]shared.Container, error)
	UpdateContainerStatus(ctx context.Context, id, status, updatedAt string) error
	CreateContainerExec(ctx context.Context, e shared.ContainerExec) error
	GetContainerExec(ctx context.Context, id string) (shared.ContainerExec, bool, error)
	UpdateContainerExec(ctx context.Context, id, status string, exitCode *int, outputPath, errMsg, finishedAt string) error
	RecoverAsyncState(ctx context.Context, now string) error

	// SchemaVersion returns PRAGMA user_version (D3 /api/v1/meta).
	SchemaVersion(ctx context.Context) (int, error)

	// LookupToken resolves a bearer token hash to its identity (D3 §3.1/§1.2).
	LookupToken(ctx context.Context, tokenHash string) (TokenInfo, bool, error)
	LookupTokenAny(ctx context.Context, tokenHash string) (TokenInfo, bool /*revoked*/, bool /*found*/, error)
	// RevokeBossTokens revokes all active boss tokens (token rotate, D3 §3.2).
	RevokeBossTokens(ctx context.Context, revokedAt string) error
	// InsertToken stores a new hashed access token.
	InsertToken(ctx context.Context, id, tokenHash, kind, agentID, createdAt string) error
}

// TokenInfo is the identity bound to one access token row.
type TokenInfo struct {
	Kind    string
	AgentID string
}

// Store is the transactional persistence root.
type Store interface {
	Queries
	// WithTx runs fn in one transaction; any error rolls everything back.
	WithTx(ctx context.Context, fn func(tx Queries) error) error
}

// RuntimeDetector detects installed runtimes for /api/v1/meta (D3 §3.2).
type RuntimeDetector interface {
	Detect(ctx context.Context) shared.RuntimeDetection
}

// GitCommitter is the auto-git port (ADR-0010/D4 §3): debounced commits of
// file-based data, no remote, failures never block business operations.
type GitCommitter interface {
	Trigger(trigger, summary string)
	Checkpoint(ctx context.Context, trigger string) error
	Status() shared.GitStatus
}

// WorkspaceManager owns project repos and per-agent worktrees (B2).
type WorkspaceManager interface {
	Available() bool
	RepoPath(projectID string) string
	WorktreePath(projectID, agentID string) string
	BranchName(agentID string) string
	EnsureRepo(ctx context.Context, project shared.Project) (path string, created bool, err error)
	EnsureWorktree(ctx context.Context, projectID, agentID, baseBranch string) (path string, created bool, err error)
	RemoveWorktree(ctx context.Context, projectID, agentID string) error
	RemoveProjectWorktrees(ctx context.Context, projectID string) error
	RepoExists(projectID string) bool
	BindingExists(projectID, agentID string) bool
	RepoDirForMount(projectID string) string
}

// BoardStore persists whiteboard markdown files below
// <data>/boards/<requirementId> (content truth is markdown, D4 §2.2).
type BoardStore interface {
	ListPages(ctx context.Context, requirementID string) ([]shared.BoardPage, error)
	ReadPage(ctx context.Context, requirementID, pageID string) (shared.BoardPage, bool, error)
	WritePage(ctx context.Context, requirementID string, page shared.BoardPage) error
	DeletePage(ctx context.Context, requirementID, pageID string) error
}

// DockerBuildRequest is one image build (async image_build).
type DockerBuildRequest struct {
	ProjectID   string
	ImageID     string
	Tag         string
	Dockerfile  string
	ContextPath string
	Ref         string
}

// DockerRunRequest creates one container from an image.
type DockerRunRequest struct {
	ContainerID string
	ImageRef    string
	Name        string
	Mode        string // mount|clone
	Ref         string
	Ports       []string
	// Mounts is a list of "host:container" bind mounts (mode=mount).
	Mounts []string
	// CloneFrom is the host directory copied into /workspace (mode=clone).
	CloneFrom string
}

// DockerExecRequest runs one command in a container (async container_exec).
type DockerExecRequest struct {
	ContainerID string
	Command     string
	Timeout     time.Duration
}

// DockerExecResult is the captured exec result.
type DockerExecResult struct {
	ExitCode int
	Output   string
}

// DockerRunner is the container/image execution port (D4 workspace tables).
// A fake implementation is injectable for tests/E2E (AG_FAKE_DOCKER=1).
type DockerRunner interface {
	Available(ctx context.Context) bool
	Build(ctx context.Context, req DockerBuildRequest) error
	Run(ctx context.Context, req DockerRunRequest) (dockerID string, err error)
	Start(ctx context.Context, dockerID string) error
	Stop(ctx context.Context, dockerID string) error
	Remove(ctx context.Context, dockerID string) error
	Exec(ctx context.Context, req DockerExecRequest) (DockerExecResult, error)
	Logs(ctx context.Context, dockerID string, tail int) ([]string, error)
}

// Knowledge stores markdown knowledge files below
// <data>/projects/<projectId>/knowledge (D4 §1/§4).
type Knowledge interface {
	WriteKnowledge(ctx context.Context, projectID, relPath, content string) (absPath string, err error)
	ReadKnowledge(ctx context.Context, projectID, relPath string) ([]byte, error)
	DeleteKnowledge(ctx context.Context, projectID, relPath string) error
	KnowledgeTree(ctx context.Context, projectID string) ([]shared.KnowledgeFile, error)
}
