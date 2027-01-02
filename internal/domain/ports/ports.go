// Package ports declares the persistence and infrastructure ports used by the
// application layer (D1 §4.3). Implementations live in internal/infra; the
// domain packages stay persistence-ignorant.
package ports

import (
	"context"
	"encoding/json"

	"agent-groups/internal/domain/shared"
)

// Queries is the full persistence surface. Both the autocommit store and a
// transaction implement it, so use cases can compose several aggregates inside
// one SQL transaction via Store.WithTx.
type Queries interface {
	// ----- agents -----
	CreateAgent(ctx context.Context, a shared.Agent, configJSON string) error
	// DeleteUnstartedNiuma hard-deletes a niuma row only while it is still in
	// status=created, together with the rows owned by that just-created agent
	// (config, access tokens, site, room membership). When deleteOfficeRoom is
	// true the office room created alongside the niuma is removed too. Returns
	// false without deleting when the agent is missing or has moved past
	// created. Callers run it inside Store.WithTx so the status check and
	// deletes share one immediate transaction.
	DeleteUnstartedNiuma(ctx context.Context, agentID, officeRoomID string, deleteOfficeRoom bool) (bool, error)
	GetAgent(ctx context.Context, id string) (shared.Agent, bool, error)
	GetAgentByRole(ctx context.Context, role string) (shared.Agent, bool, error)
	ListAgents(ctx context.Context) ([]shared.Agent, error)
	AgentsByLeader(ctx context.Context, leaderID string) ([]shared.Agent, error)
	UpdateAgentStatus(ctx context.Context, id, status, sessionID, updatedAt string) error
	UpdateAgentStatusFrom(ctx context.Context, id, status, sessionID, updatedAt string, from []string) (bool, error)
	// SetAgentRuntimeStartedAt records when the node-reported runtime came up.
	SetAgentRuntimeStartedAt(ctx context.Context, id, startedAt string) error
	// ClearAgentRuntimeStartedAt forgets the recorded runtime start.
	ClearAgentRuntimeStartedAt(ctx context.Context, id string) error
	SetAgentSession(ctx context.Context, id, sessionID, updatedAt string) error
	// SetAgentRestartPendingIfActive atomically marks a deferred "restart when
	// idle" intent only while the agent is active (starting/running/stalled)
	// and not already pending; returns whether this call set it (idempotent).
	SetAgentRestartPendingIfActive(ctx context.Context, id, updatedAt string) (bool, error)
	// ClearAgentRestartPending atomically clears a pending restart intent;
	// returns whether it had been set (the single consumer of an intent).
	ClearAgentRestartPending(ctx context.Context, id, updatedAt string) (bool, error)
	UpdateAgentRuntimeModel(ctx context.Context, id, runtime, model, updatedAt string) error
	UpdateAgentNode(ctx context.Context, id, nodeID, updatedAt string) error
	SetAgentLastError(ctx context.Context, id, message, kind, code, at string) error
	ClearAgentLastError(ctx context.Context, id string) error
	InsertAgentErrorEvent(ctx context.Context, event shared.AgentErrorEvent) error
	GetLatestAgentErrorEvent(ctx context.Context, agentID string) (shared.AgentErrorEvent, bool, error)
	UpdateAgentErrorEvent(ctx context.Context, event shared.AgentErrorEvent) error
	ListAgentErrorEvents(ctx context.Context, agentID string, limit int) ([]shared.AgentErrorEvent, error)
	GetAgentConfig(ctx context.Context, agentID string) (json.RawMessage, error)
	RevokeAgentTokens(ctx context.Context, agentID, revokedAt string) error

	// ----- agent token usage (tokens only; no cost) -----
	AddAgentTokenUsage(ctx context.Context, agentID string, usage shared.TokenUsage, updatedAt string) error
	GetAgentTokenUsage(ctx context.Context, agentID string) (shared.AgentTokenUsage, bool, error)
	ListAgentTokenUsage(ctx context.Context) ([]shared.AgentTokenUsage, error)
	// Append-only token usage events behind the dashboard time series (issue 99).
	AddAgentTokenUsageEvent(ctx context.Context, event shared.AgentTokenUsageEvent) error
	// ListAgentTokenUsageEvents returns events at or after `since` ("" = all),
	// ordered by at then id.
	ListAgentTokenUsageEvents(ctx context.Context, since string) ([]shared.AgentTokenUsageEvent, error)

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
	AddRoomMember(ctx context.Context, m shared.RoomMember) error
	LeaderRoomForAgent(ctx context.Context, agentID string) (shared.Room, bool, error)
	OfficeRoomForLeader(ctx context.Context, leaderID string) (shared.Room, bool, error)
	BossRoom(ctx context.Context) (shared.Room, bool, error)
	CloseRoom(ctx context.Context, roomID, closedAt string) error
	LatestSeq(ctx context.Context, roomID, threadRootID string) (int64, error)
	InsertMessage(ctx context.Context, m shared.Message) error
	MessagesByClientIDs(ctx context.Context, ids []string) ([]shared.Message, error)
	MessagesAfter(ctx context.Context, roomID, threadRootID string, afterSeq int64, limit int) ([]shared.Message, error)
	MessagesBefore(ctx context.Context, roomID, threadRootID string, beforeSeq int64, limit int) ([]shared.Message, error)
	MessagesAround(ctx context.Context, roomID, threadRootID string, aroundSeq int64, limit int) ([]shared.Message, error)
	// RoomMessagesAfter returns all room messages (main and thread replies)
	// ordered by the room-global seq.
	RoomMessagesAfter(ctx context.Context, roomID string, afterSeq int64, limit int) ([]shared.Message, error)
	// Threads / thread_followers: thread rows are keyed by their root message.
	EnsureThread(ctx context.Context, threadID, roomID, rootMessageID, createdAt string) (string, error)
	AddThreadFollower(ctx context.Context, rootMessageID, memberID string) error
	IsThreadFollower(ctx context.Context, rootMessageID, memberID string) (bool, error)
	LatestMessage(ctx context.Context, roomID string) (shared.Message, bool, error)
	CountMessagesAfter(ctx context.Context, roomID string, afterSeq int64) (int, error)
	MessagesByIDs(ctx context.Context, ids []string) ([]shared.Message, error)
	GetMessage(ctx context.Context, id string) (shared.Message, bool, error)
	// PRD 4.4 request decision records: one row per request message; the PK is
	// the atomic "only decided once" constraint.
	InsertRequestDecision(ctx context.Context, d shared.RequestDecisionRecord) error
	GetRequestDecision(ctx context.Context, requestMessageID string) (shared.RequestDecisionRecord, bool, error)
	UpdateRequestDecisionResult(ctx context.Context, requestMessageID string, result shared.RequestResult, updatedAt string) (bool, error)
	WithdrawRequestDecision(ctx context.Context, requestMessageID, updatedAt string) (bool, error)
	// SupersedeRequestDecision marks an undecided request message as
	// superseded (replaced by a newer request or closed when its target was
	// completed/reassigned). Same no-op rules as WithdrawRequestDecision.
	SupersedeRequestDecision(ctx context.Context, requestMessageID, updatedAt string) (bool, error)
	// UndecidedRequestMessages returns every message that carries at least one
	// request content part and has no request_decisions row yet, ordered by
	// (room_id, seq). Used by cancel/archive convergence to withdraw requests
	// tied to a cancelled issue or task without scanning unrelated rooms.
	UndecidedRequestMessages(ctx context.Context) ([]shared.Message, error)
	CursorGet(ctx context.Context, memberID, scope string) (int64, error)
	CursorSet(ctx context.Context, memberID, scope string, seq int64, updatedAt string) error
	UpdateRoomMemberDisplayName(ctx context.Context, roomID, agentID, displayName string) error

	// ----- site (M7): one row per agent principal (boss has no site row) -----
	GetSite(ctx context.Context, agentID string) (shared.Site, bool, error)
	SetSite(ctx context.Context, agentID, roomID, updatedAt string) error
	DeleteSite(ctx context.Context, agentID string) error
	ListSites(ctx context.Context) ([]shared.Site, error)

	// ----- notices / deliveries -----
	InsertNotice(ctx context.Context, n shared.Notice) error
	ListNotices(ctx context.Context, agentID, status string, limit int) ([]shared.Notice, error)
	PendingNotices(ctx context.Context, agentID string) ([]shared.Notice, error)
	MarkNoticesDelivered(ctx context.Context, ids []string, deliveredAt string) error
	InsertDelivery(ctx context.Context, d shared.Delivery) error
	// InsertDeliveryWithSeq atomically allocates the next per-agent seq
	// (COALESCE(MAX(seq),0)+1, ignoring d.Seq), inserts d and returns it with
	// Seq set. Empty Status defaults to pending; legacy queued/sent are
	// normalized to pending/dispatched.
	InsertDeliveryWithSeq(ctx context.Context, d shared.Delivery) (shared.Delivery, error)
	// UpdateDelivery updates a non-terminal row (pending/dispatched); it is a
	// no-op once the row is terminal (applied/failed) so a late result can
	// never revive or overwrite a cancelled delivery.
	UpdateDelivery(ctx context.Context, id, status, appliedMode string, degraded bool, lastError string) error
	ListDeliveriesByStatus(ctx context.Context, status string, limit int) ([]shared.Delivery, error)
	// ListDeliveriesForReplay returns one agent's deliveries ordered by seq
	// ASC; empty statuses means pending+dispatched (D8 §7.2 replay set).
	ListDeliveriesForReplay(ctx context.Context, agentID string, statuses []string) ([]shared.Delivery, error)
	// ListDeliveriesForAgentAfterSeq pages one agent's deliveries (any status)
	// ordered by seq ASC after afterSeq. Used to prove the contiguous resolved
	// prefix of a room without a full-table scan.
	ListDeliveriesForAgentAfterSeq(ctx context.Context, agentID string, afterSeq int64, limit int) ([]shared.Delivery, error)
	// ListPendingDeliveryAgents returns distinct agents with pending/dispatched
	// deliveries for hub-startup replay enumeration.
	ListPendingDeliveryAgents(ctx context.Context) ([]string, error)
	// FinalizeDelivery sets a terminal/non-terminal status on a still-active
	// row (no attempts increment). It never overwrites a terminal row
	// (applied/failed).
	FinalizeDelivery(ctx context.Context, id, status, appliedMode, lastError string) error
	// FinalizeDeliveryCAS is FinalizeDelivery that reports whether the row was
	// actually updated: false means the row was already terminal (applied or
	// failed) and was left untouched. Used to fence late applied results
	// against a concurrent site-change / node-revoke cancellation.
	FinalizeDeliveryCAS(ctx context.Context, id, status, appliedMode, lastError string) (bool, error)
	// FinalizeDeliveryFailure finalises a row as failed with its I1 class
	// (abandoned = dead-letter, deferred = re-offered later). An applied row
	// is terminal and is never overwritten; a failed row may be re-classified
	// (deferred → abandoned).
	FinalizeDeliveryFailure(ctx context.Context, id, failureClass, lastError string) error
	// FinalizeDeliveryFailureCAS transitions an active (non-terminal) row to
	// failed and reports whether it won; false means the row was already
	// applied/failed and was left untouched.
	FinalizeDeliveryFailureCAS(ctx context.Context, id, failureClass, lastError string) (bool, error)
	// GetDelivery returns one delivery row by id.
	GetDelivery(ctx context.Context, id string) (shared.Delivery, bool, error)
	// RequeueDelivery moves a failed row back to pending (same id/seq),
	// resetting its retry budget. Returns false when it is no longer failed.
	RequeueDelivery(ctx context.Context, id string) (bool, error)

	// ----- work -----
	CreateProject(ctx context.Context, p shared.Project) error
	GetProject(ctx context.Context, id string) (shared.Project, bool, error)
	ListProjects(ctx context.Context) ([]shared.Project, error)
	UpdateProject(ctx context.Context, p shared.Project) error
	// GetProjectPlaybook returns the stored playbook content + project
	// updated_at. An empty stored playbook is returned raw (the app layer
	// applies the starter draft on reads without writing it back).
	GetProjectPlaybook(ctx context.Context, projectID string) (content, updatedAt string, found bool, err error)
	// UpdateProjectPlaybook overwrites playbook and updated_at; false = not found.
	UpdateProjectPlaybook(ctx context.Context, projectID, content, updatedAt string) (bool, error)
	CreateIssue(ctx context.Context, r shared.Issue) error
	GetIssue(ctx context.Context, id string) (shared.Issue, bool, error)
	ListIssues(ctx context.Context, projectID string) ([]shared.Issue, error)
	// ListAllIssues returns every issue regardless of project (dashboard series).
	ListAllIssues(ctx context.Context) ([]shared.Issue, error)
	UpdateIssue(ctx context.Context, r shared.Issue) error
	// UpdateIssueCAS conditionally updates only the columns that differ
	// between expected and next, but only when the stored row still matches
	// every mutable column of expected (id + title/goal/owner/status/
	// acceptance_round/priority/track/waiting_on_issue_id/frame/updated_at/
	// closed_at/archived_at). It returns false, without writing, when another
	// writer changed the row since expected was read.
	UpdateIssueCAS(ctx context.Context, expected, next shared.Issue) (bool, error)
	SetIssueStatus(ctx context.Context, id, status, closedAt, updatedAt string) error
	// SetIssueOwner changes only owner_agent_id + updated_at (ownership
	// lifecycle: claim/transfer/release/override); tasks/evidence are preserved.
	SetIssueOwner(ctx context.Context, id, ownerAgentID, updatedAt string) error
	CreateTask(ctx context.Context, t shared.Task) error
	GetTask(ctx context.Context, id string) (shared.Task, bool, error)
	ListTasks(ctx context.Context, issueID string) ([]shared.Task, error)
	// ListAllTasks returns every task row across all issues (cross-issue
	// read model for task_search and the dashboard series; read-only).
	ListAllTasks(ctx context.Context) ([]shared.Task, error)
	ListTasksByOwner(ctx context.Context, agentID string) ([]shared.Task, error)
	UpdateTask(ctx context.Context, t shared.Task) error
	InsertTaskNote(ctx context.Context, note shared.TaskNote) error
	// Issue related documents (#73): (issue_id, path) is unique; Add is an
	// idempotent insert (reports whether a row was inserted) and Remove is an
	// idempotent delete (reports whether a row was removed).
	ListIssueRelatedDocs(ctx context.Context, issueID string) ([]shared.IssueRelatedDoc, error)
	AddIssueRelatedDoc(ctx context.Context, doc shared.IssueRelatedDoc) (inserted bool, err error)
	RemoveIssueRelatedDoc(ctx context.Context, issueID, path string) (removed bool, err error)
	// ListTaskNotes returns one task's notes in chronological order (oldest
	// first). Implementations may cap the history window.
	ListTaskNotes(ctx context.Context, taskID string) ([]shared.TaskNote, error)
	// ListTaskNotesByTask returns the notes of the given task ids, oldest
	// first (created_at, id). Empty input returns an empty slice.
	ListTaskNotesByTask(ctx context.Context, taskIDs []string) ([]shared.TaskNote, error)

	// ----- watchdogs (#70, schema v105) -----
	CreateWatchdog(ctx context.Context, w shared.Watchdog) error
	GetWatchdog(ctx context.Context, id string) (shared.Watchdog, bool, error)
	// ListWatchdogs returns watchdogs ordered by (created_at, id). A non-empty
	// targetAgentID filters to that target; "" returns every watchdog.
	ListWatchdogs(ctx context.Context, targetAgentID string) ([]shared.Watchdog, error)
	// ListDueWatchdogs returns active watchdogs whose next_fire_at is at or
	// before now (RFC3339 UTC), ordered by (next_fire_at, id). Used by the
	// scheduler before ClaimDueWatchdog.
	ListDueWatchdogs(ctx context.Context, now string) ([]shared.Watchdog, error)
	// UpdateWatchdog replaces the mutable fields of an existing watchdog row.
	UpdateWatchdog(ctx context.Context, w shared.Watchdog) error
	// ClaimDueWatchdog atomically claims one due firing using compare-and-set:
	// it updates a row only while it is still status=active and its
	// next_fire_at equals expectedNextFireAt, setting status=newStatus,
	// next_fire_at=nextFireAt (empty clears it), last_fired_at=now,
	// updated_at=now and incrementing fire_count. It reports whether this call
	// won; concurrent or repeated claims on the same firing return false.
	ClaimDueWatchdog(ctx context.Context, id, expectedNextFireAt, now, nextFireAt, newStatus string) (bool, error)
	// ExpireWatchdog atomically retires an active watchdog whose expiresAt has
	// passed: compare-and-set on (status=active, next_fire_at=expected) sets
	// status=expired and clears next_fire_at without firing or touching
	// fire_count. It reports whether this call won.
	ExpireWatchdog(ctx context.Context, id, expectedNextFireAt, now string) (bool, error)

	// ----- patrol (#148, schema v109) -----
	// ListPatrolStates returns every patrol dedup/cooldown row ordered by key.
	ListPatrolStates(ctx context.Context) ([]shared.PatrolState, error)
	// UpsertPatrolState inserts or replaces one patrol state row by key.
	UpsertPatrolState(ctx context.Context, s shared.PatrolState) error
	// DeletePatrolStates removes the given keys; an empty list is a no-op.
	DeletePatrolStates(ctx context.Context, keys []string) error
	// CreatePatrolRun inserts one release/verify run (id is the primary key).
	CreatePatrolRun(ctx context.Context, r shared.PatrolRun) error
	// GetPatrolRun returns one run; ok=false when the id does not exist.
	GetPatrolRun(ctx context.Context, id string) (shared.PatrolRun, bool, error)
	// UpdatePatrolRun replaces the mutable fields of an existing run row.
	UpdatePatrolRun(ctx context.Context, r shared.PatrolRun) error
	// ListPatrolRuns returns runs ordered by (started_at DESC, id). A non-empty
	// status filters to that status; "" returns every run.
	ListPatrolRuns(ctx context.Context, status string) ([]shared.PatrolRun, error)

	// ----- audit -----
	InsertAudit(ctx context.Context, actorID, action, target, detail, createdAt string) error
	InsertAuditEntry(ctx context.Context, e shared.AuditEntry) error
	// ListAuditEntriesByTargets returns audit_log rows targeting any of the
	// given ids, newest first (id DESC).
	ListAuditEntriesByTargets(ctx context.Context, targets []string, limit int) ([]shared.AuditEntry, error)
	// ListAuditEntriesByActions returns audit_log rows whose action is in
	// actions, optionally bounded to created_at in [since, until) when the
	// argument is non-empty, oldest first (id ASC). Read-only aggregate helper
	// (e.g. issue lead-time stages).
	ListAuditEntriesByActions(ctx context.Context, actions []string, since, until string, limit int) ([]shared.AuditEntry, error)
	// CountAuditEntries counts system audit rows for action+target since a
	// timestamp (durable quota state, e.g. agent error reconciliation).
	CountAuditEntries(ctx context.Context, action, target, since string) (int, error)
	// ListIssueOwnerAudits returns ownership audit rows for one
	// issue (target = issue id), newest first.
	ListIssueOwnerAudits(ctx context.Context, target string, actions []string, limit int) ([]shared.IssueOwnerAudit, error)

	// ----- image pool (schema v11) -----
	InsertImage(ctx context.Context, img shared.Image) error
	GetImage(ctx context.Context, id string) (shared.Image, bool, error)
	GetImageBySHA(ctx context.Context, sha256 string) (shared.Image, bool, error)
	// SetImageReference binds a not-yet-referenced image to the first message
	// that references it (room + message id); later references leave it as is.
	SetImageReference(ctx context.Context, id, roomID, messageID string) error
	// ImagePoolBytes is the sum of stored image sizes (quota accounting).
	ImagePoolBytes(ctx context.Context) (int64, error)
	// ReplaceImageDocRefs replaces every document→image reference recorded for
	// one knowledge document (write/rewrite) in a single transaction; an empty
	// imageIDs clears the document's references.
	ReplaceImageDocRefs(ctx context.Context, root, projectID, agentID, docPath string, imageIDs []string) error
	// DeleteImageDocRefs removes every document→image reference for one deleted
	// knowledge document.
	DeleteImageDocRefs(ctx context.Context, root, projectID, agentID, docPath string) error
	// ListImageDocRefs returns the knowledge documents that reference imageID.
	ListImageDocRefs(ctx context.Context, imageID string) ([]shared.ImageDocRef, error)

	// ----- skills repository (v4) -----
	ListSkills(ctx context.Context, q string, includeDisabled bool) ([]shared.Skill, error)
	GetSkill(ctx context.Context, id string) (shared.Skill, bool, error)
	SkillsByIDs(ctx context.Context, ids []string) ([]shared.Skill, error)
	CreateSkill(ctx context.Context, s shared.Skill) error
	UpdateSkill(ctx context.Context, id, name, description, body string, defaultSelected, enabled, platformOverridden bool, updatedAt string) error
	RenameSkill(ctx context.Context, oldID, newID, updatedAt string) error
	DeleteSkill(ctx context.Context, id string) error

	// ----- persona templates (M9, schema v9) -----
	// ListPersonaTemplates lists templates ordered by sort_order,id; role=""
	// returns every role and includeDisabled=false returns enabled rows only.
	ListPersonaTemplates(ctx context.Context, role string, includeDisabled bool) ([]shared.PersonaTemplate, error)
	GetPersonaTemplate(ctx context.Context, id string) (shared.PersonaTemplate, bool, error)
	CreatePersonaTemplate(ctx context.Context, t shared.PersonaTemplate) error
	// UpdatePersonaTemplate replaces all mutable fields; false = not found.
	// Builtin read-only enforcement is the app layer's job.
	UpdatePersonaTemplate(ctx context.Context, t shared.PersonaTemplate) (bool, error)
	DeletePersonaTemplate(ctx context.Context, id string) (bool, error)

	// ----- knowledge / memory (M4) -----
	KBIndexReplace(ctx context.Context, projectID string, docs []shared.KBDoc) error
	KBIndexUpsert(ctx context.Context, projectID, path, text string) error
	KBIndexDelete(ctx context.Context, projectID, path string) error
	KBSearch(ctx context.Context, projectID, query string, limit int) ([]shared.KBSearchHit, error)

	// SchemaVersion returns PRAGMA user_version (D3 /api/v1/meta).
	SchemaVersion(ctx context.Context) (int, error)
	// ClaimMeta atomically inserts a meta key if absent; true means this
	// caller claimed it (durable idempotency marker, e.g. onboarding kickoff).
	ClaimMeta(ctx context.Context, key, value string) (bool, error)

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

// BoardStore persists whiteboard markdown files below
// <data>/projects/<projectId>/issues/<issueId>/board/<pageId>.md
// (M7 D4 §9.1: content truth is markdown, same page/block/^id semantics).
type BoardStore interface {
	ListPages(ctx context.Context, projectID, issueID string) ([]shared.BoardPage, error)
	ReadPage(ctx context.Context, projectID, issueID, pageID string) (shared.BoardPage, bool, error)
	WritePage(ctx context.Context, projectID, issueID string, page shared.BoardPage) error
	DeletePage(ctx context.Context, projectID, issueID, pageID string) error
}

// Knowledge stores markdown knowledge files below
// <data>/projects/<projectId>/knowledge (D4 §1/§4).
type Knowledge interface {
	WriteKnowledge(ctx context.Context, projectID, relPath, content string) (absPath string, err error)
	UpdateKnowledge(ctx context.Context, projectID, relPath string, fn func(existing []byte) ([]byte, error)) (absPath string, err error)
	ReadKnowledge(ctx context.Context, projectID, relPath string) ([]byte, error)
	DeleteKnowledge(ctx context.Context, projectID, relPath string) error
	KnowledgeTree(ctx context.Context, projectID string) ([]shared.KnowledgeFile, error)
}
