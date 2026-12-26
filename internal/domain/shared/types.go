// Package shared is the minimal shared kernel: cross-domain data types, error
// codes and DTOs used by the applications layer, the infrastructure adapters
// and the hub HTTP layer (D1 §3.3 item 3/6).
//
// It carries no business rules and imports nothing from other domain packages.
package shared

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// Runtime names supported by v1 (D2 §1.1).
const (
	RuntimeDSH    = "dsh"
	RuntimeCodex  = "codex"
	RuntimeClaude = "claude"
	RuntimePi     = "pi"
	// RuntimeOpencode is the OpenCode v2 CLI runtime (Stage 5, fifth runtime).
	RuntimeOpencode = "opencode"
	// RuntimeFake is the in-process deterministic runtime used for dev/E2E.
	RuntimeFake = "fake"
)

// Runtimes returns the supported runtimes in display order.
func Runtimes() []string {
	return []string{RuntimeDSH, RuntimeCodex, RuntimeClaude, RuntimePi, RuntimeOpencode}
}

// IsRuntime reports whether rt is an agent runtime accepted by the agents
// domain (the five real runtimes plus the in-process fake used for dev/E2E).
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
	RoleCoS    = "cos"  // global singleton staff chief (M7)
	RoleBoss   = "boss" // room member role only
)

// M6.4 sessionState projections (derived by the Hub, never persisted):
//   - live:      node process is active AND a session id exists;
//   - resumable: a session id exists while the process is sleeping/stopped (or
//     the process state is currently unknown);
//   - missing:   no session id is known.
const (
	SessionStateLive      = "live"
	SessionStateResumable = "resumable"
	SessionStateMissing   = "missing"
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

// Room kinds (M7 D4 §9.3: five kinds; direct→leader, work→office).
const (
	RoomBoss       = "boss"
	RoomLeader     = "leader"
	RoomOffice     = "office"
	RoomMeeting    = "meeting"
	RoomAcceptance = "acceptance"
)

// Room statuses (D4 rooms.status).
const (
	RoomOpen    = "open"
	RoomClosing = "closing"
	RoomClosed  = "closed"
)

// Message kinds (D3 §2.5 + CR-004).
const (
	MessageText            = "text"
	MessageNotice          = "notice"
	MessageApprovalRequest = "approval_request"
	MessageAcceptance      = "acceptance"
	MessageMeetingRequest  = "meeting_request"
	MessageDecision        = "decision"
)

// Reference card types carried by message data.ref (quote cards: whiteboard,
// knowledge file, attachment). A reference stores the target identity only,
// never the referenced content.
const (
	RefKey           = "ref"
	RefTypeBoard     = "board"
	RefTypeKnowledge = "knowledge"
	RefTypeFile      = "file"
)

// Reference is the normalized payload of a quoted-reference card
// (message data.ref). The server rewrites client input into exactly this
// shape; fields not belonging to the target type stay empty.
type Reference struct {
	Type string `json:"type"`
	// board target
	IssueID string `json:"issueId,omitempty"`
	PageID  string `json:"pageId,omitempty"`
	BlockID string `json:"blockId,omitempty"`
	// knowledge target
	Root      string `json:"root,omitempty"`
	ProjectID string `json:"projectId,omitempty"`
	AgentID   string `json:"agentId,omitempty"`
	Path      string `json:"path,omitempty"`
	// file/attachment target (image pool id)
	ID string `json:"id,omitempty"`
	// Label is an optional bounded display label supplied by the sender.
	Label string `json:"label,omitempty"`
}

// Author kinds (D4 messages.author_kind).
const (
	AuthorBoss   = "boss"
	AuthorLeader = "leader"
	AuthorNiuma  = "niuma"
	AuthorCoS    = "cos"
	AuthorSystem = "system"
)

// Card projection kinds / statuses (CR-004: cards are derived from messages,
// acceptances and meetings; there is no card/todo table).
const (
	CardApproval       = "approval"
	CardNotice         = "notice"
	CardAcceptance     = "acceptance"
	CardMeetingRequest = "meeting_request"

	CardPending    = "pending"
	CardApproved   = "approved"
	CardRejected   = "rejected"
	CardWithdrawn  = "withdrawn"
	CardSuperseded = "superseded"
	CardConfirmed  = "confirmed"
	CardDeclined   = "declined"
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

// Issue statuses (D4 issues.status).
const (
	IssueDraft     = "draft"
	IssueOpen      = "open"
	IssueAccepting = "accepting"
	IssueAccepted  = "accepted"
	IssueRejected  = "rejected"
	IssueClosed    = "closed"
	IssueCancelled = "cancelled"
)

// Issue priorities (D4 issues.priority).
const (
	IssuePriorityHigh   = "high"
	IssuePriorityMedium = "medium"
	IssuePriorityLow    = "low"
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
	AcceptanceSubmitted  = "submitted"
	AcceptanceAccepted   = "accepted"
	AcceptanceRejected   = "rejected"
	AcceptanceWithdrawn  = "withdrawn"
	AcceptanceSuperseded = "superseded"
)

// ValidAcceptanceStatus reports whether status is a valid acceptance state.
func ValidAcceptanceStatus(status string) bool {
	switch status {
	case AcceptanceSubmitted, AcceptanceAccepted, AcceptanceRejected,
		AcceptanceWithdrawn, AcceptanceSuperseded:
		return true
	}
	return false
}

// Acceptance list flags (GET /api/v1/acceptances). Flags are derived from
// current rows at read time; they never mutate historical acceptances.
const (
	AcceptanceFlagLeaderArchived      = "leader_archived"
	AcceptanceFlagLeaderMissing       = "leader_missing"
	AcceptanceFlagDuplicate           = "duplicate"
	AcceptanceFlagSupersededCandidate = "superseded_candidate"
	AcceptanceFlagStale               = "stale"
	AcceptanceFlagEvidenceMissing     = "evidence_missing"
	AcceptanceFlagEvidenceMismatch    = "evidence_mismatch"
)

// AcceptanceStaleAfterHours is the age threshold used by the derived stale
// flag (24h). Older submitted cards are marked stale in the Boss queue.
const AcceptanceStaleAfterHours = 24

// BossMemberID is the stable member_id used for boss cursors (the per-room
// room_members row has its own id; cursors only need a stable actor key).
const BossMemberID = "boss"

// Agent is a leader or niuma (D4 agents).
// ChannelHealth is the read-only projection of an agent's bidirectional
// channel health (P1, design §4): Hub→agent outbound and agent→Hub inbound are
// derived in memory from node heartbeat digest / pong / connection evidence
// and the agent's DB status. Never persisted.
type ChannelHealth struct {
	// Inbound/Outbound: ok | degraded | down | unknown.
	Inbound  string `json:"inbound"`
	Outbound string `json:"outbound"`
	// Overall: normal | degraded | inbound_down | outbound_down | both_down | unknown.
	Overall string `json:"overall"`
	// Reason is the dominant cause for an abnormal/degraded/unknown state.
	Reason string `json:"reason,omitempty"`
	// Since is when the current abnormal state was first observed (in-memory).
	Since string `json:"since,omitempty"`
	// LastInboundAt/LastOutboundAt are the latest positive evidence times.
	LastInboundAt  string `json:"lastInboundAt,omitempty"`
	LastOutboundAt string `json:"lastOutboundAt,omitempty"`
}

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
	// M6.4 read-only runtime projections (never persisted; filled by decorateAgent
	// in node mode): ProcessState is the node's latest snapshot/ack state
	// (active|sleeping|stopped; empty = unknown), SessionState is derived
	// (live|resumable|missing), NodeStatus is the decorateNode status of the
	// agent's node (online|recently_lost|offline|revoked) and NodeName its name.
	ProcessState string `json:"processState,omitempty"`
	SessionState string `json:"sessionState,omitempty"`
	NodeStatus   string `json:"nodeStatus,omitempty"`
	NodeName     string `json:"nodeName,omitempty"`
	// Health is the P1 read-only bidirectional channel health projection
	// (node mode only; absent for in-process runtimes and terminal agents).
	Health *ChannelHealth `json:"health,omitempty"`
	// RoomID is filled by list/detail APIs (leader: direct room; niuma: team room).
	RoomID string `json:"roomId,omitempty"`
	// CurrentRoomID/CurrentRoom are the agent's site projection (M7).
	CurrentRoomID string   `json:"currentRoomId,omitempty"`
	CurrentRoom   *RoomRef `json:"currentRoom,omitempty"`
	// Working/WorkingRoomID/WorkingSince are the H3 read-only projection of
	// the ephemeral in-room working indicator (in-memory runtime turn state;
	// never persisted). Filled by decorateAgent for a boss-visible active turn;
	// absent/false means no indicator (idle, cleared or office room).
	Working       bool   `json:"working,omitempty"`
	WorkingRoomID string `json:"workingRoomId,omitempty"`
	WorkingSince  string `json:"workingSince,omitempty"`
	// CurrentTaskID/Title are projections of the agent's latest non-terminal task.
	CurrentTaskID    string `json:"currentTaskId,omitempty"`
	CurrentTaskTitle string `json:"currentTaskTitle,omitempty"`
	// EffectiveConfig is the resolved config (projection, read APIs only).
	EffectiveConfig json.RawMessage `json:"effectiveConfig,omitempty"`
	// Inherited marks fields currently inherited from the parent layer.
	Inherited map[string]bool `json:"inherited,omitempty"`
	// LastTurn is the last runtime turn outcome (D2 §8.1; projection).
	LastTurn *LastTurn `json:"lastTurn,omitempty"`
	// LastError is the most recent runtime/spawn failure message (persisted
	// diagnostic, cleared on recovery). Lets the UI show WHY an agent is in
	// status=error instead of the opaque "agent is error".
	LastError string `json:"lastError,omitempty"`
	// LastErrorKind/lastErrorCode/lastErrorAt are the explicit classification
	// and timestamp of LastError (persisted; never inferred from message text).
	LastErrorKind string `json:"lastErrorKind,omitempty"`
	LastErrorCode string `json:"lastErrorCode,omitempty"`
	LastErrorAt   string `json:"lastErrorAt,omitempty"`
	// LastMessage is the last boss-visible message text in the agent's room.
	LastMessage string `json:"lastMessage,omitempty"`
	// LastMessageKind is the kind of the latest boss-visible message.
	LastMessageKind string `json:"lastMessageKind,omitempty"`
	// LastCard is the derived card summary when the latest message is a card.
	LastCard *Card `json:"lastCard,omitempty"`
	// UnreadCount counts boss-visible messages after the boss read cursor.
	UnreadCount int `json:"unreadCount,omitempty"`
	// Workspace is a legacy read-only shape field (B2). M6.3b F11: the hub no
	// longer manages repos/worktrees, so this is never populated (omitted).
	Workspace *WorkspaceBinding `json:"workspace,omitempty"`
	// RoleTemplate/Language are effective-config projections for list consumers.
	RoleTemplate string `json:"roleTemplate,omitempty"`
	Language     string `json:"language,omitempty"`
}

// AgentErrorEvent is one durable error episode (#75). A new row is created
// when an agent enters status=error; duplicate same-kind/code runtime errors
// update no row, and a different kind/code opens a new episode. Attempts counts
// the initial failure plus every recovery attempt in the episode (see app).
type AgentErrorEvent struct {
	ID             string `json:"id"`
	AgentID        string `json:"agentId"`
	Role           string `json:"role"`
	Runtime        string `json:"runtime"`
	Model          string `json:"model"`
	NodeID         string `json:"nodeId"`
	Kind           string `json:"kind"`
	Code           string `json:"code"`
	Message        string `json:"message"`
	At             string `json:"at"`
	Attempts       int    `json:"attempts"`
	RecoveryAction string `json:"recoveryAction"`
	RecoveryResult string `json:"recoveryResult"`
	RecoveredAt    string `json:"recoveredAt"`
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

// PersonaTemplate is a reusable role/persona prompt template (M9, schema v9
// persona_templates). Builtin platform templates are read-only; custom ones
// are created by the boss and copied into an agent's config.prompt on use
// (personaTemplateId is provenance only, never a live link).
type PersonaTemplate struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description,omitempty"`
	Body          string `json:"body"`
	Role          string `json:"role,omitempty"`
	Builtin       bool   `json:"builtin"`
	Enabled       bool   `json:"enabled"`
	SortOrder     int    `json:"sortOrder,omitempty"`
	CreatedBy     string `json:"createdBy,omitempty"`
	CreatedByKind string `json:"createdByKind,omitempty"`
	CreatedAt     string `json:"createdAt,omitempty"`
	UpdatedAt     string `json:"updatedAt,omitempty"`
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

// WorkspaceBinding is the legacy read-only worktree-binding API shape (B2).
// M6.3b F11: the hub no longer creates repo/worktree bindings; the node owns
// its local agent working directory, so this type is never populated.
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
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	IssueID   string `json:"issueId,omitempty"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt"`
	ClosedAt  string `json:"closedAt,omitempty"`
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

// Content part types (PRD 4.4 「消息：交接就是说话」). A message body is an
// ordered content array: plain text segments (bare JSON strings) plus typed
// objects with a "type" field.
const (
	ContentTypeImage    = "image"
	ContentTypeLink     = "link"
	ContentTypeRequest  = "request"
	ContentTypeDecision = "decision"
)

// Request kinds (PRD 4.4).
const (
	RequestKindHandback    = "handback"
	RequestKindFinalRollup = "final_rollup"
	RequestKindProposal    = "proposal"
)

// ImageContent is an image part referencing the Hub image pool (an
// ImageRef-shaped object stamped with type=image).
type ImageContent struct {
	ID          string `json:"id,omitempty"`
	URL         string `json:"url,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Size        int64  `json:"size,omitempty"`
	ContentType string `json:"contentType,omitempty"`
}

// LinkContent is a link card pointing at an issue, task or document.
type LinkContent struct {
	URL string `json:"url"`
}

// RequestContent asks the other side to approve something (PRD 4.4). Only the
// shape is defined here; approval rules live in the application layer.
type RequestContent struct {
	Kind string `json:"kind"` // handback|final_rollup|proposal
	URL  string `json:"url,omitempty"`
	Body string `json:"body"`

	// Targets and payload for the request kinds. They are optional on the
	// wire for backwards compatibility; approval-time handlers validate that
	// the kind-specific fields are present and valid.
	TaskID        string   `json:"taskId,omitempty"`        // handback target task id
	IssueIDs      []string `json:"issueIds,omitempty"`      // final_rollup target issue ids
	ProjectID     string   `json:"projectId,omitempty"`     // proposal target project (optional; inferred when empty)
	Title         string   `json:"title,omitempty"`         // proposal new issue title
	Background    string   `json:"background,omitempty"`    // proposal new issue background
	DesiredResult string   `json:"desiredResult,omitempty"` // proposal new issue desired result
}

// DecisionContent approves or rejects a request message (request = the
// request message id).
type DecisionContent struct {
	Request string `json:"request"`
	Approve bool   `json:"approve"`
}

// Request decision states projected onto request messages (PRD 4.4). Pending
// is derived when no decision row exists; withdrawn is reserved for modules
// that cancel an issue/task before it is decided.
const (
	RequestStatusPending   = "pending"
	RequestStatusApproved  = "approved"
	RequestStatusRejected  = "rejected"
	RequestStatusWithdrawn = "withdrawn"
)

// RequestActor identifies who a request waits on or who decided it.
type RequestActor struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Role   string `json:"role"`
	IsBoss bool   `json:"isBoss,omitempty"`
}

// RequestResult is the optional result line attached to a request decision
// (for example "task 已完成"). Modules can return it from a decision handler
// or update it after a decision.
type RequestResult struct {
	Label string `json:"label,omitempty"`
	RefID string `json:"refId,omitempty"`
	URL   string `json:"url,omitempty"`
}

// MessageRequestState is the derived read-only state of one request part in a
// message JSON (aligned with the message's request parts in content order).
type MessageRequestState struct {
	Status            string         `json:"status"` // pending|approved|rejected|withdrawn
	PendingWith       *RequestActor  `json:"pendingWith,omitempty"`
	DecidedBy         *RequestActor  `json:"decidedBy,omitempty"`
	DecidedAt         string         `json:"decidedAt,omitempty"`
	DecisionMessageID string         `json:"decisionMessageId,omitempty"`
	Reason            string         `json:"reason,omitempty"`
	Result            *RequestResult `json:"result,omitempty"`
}

// MessageDecisionSummary is the derived read-only summary of one decision part
// in a message JSON, for the small decision card rendered by the UI.
type MessageDecisionSummary struct {
	Request   string        `json:"request"`
	Kind      string        `json:"kind,omitempty"`
	Title     string        `json:"title,omitempty"`
	URL       string        `json:"url,omitempty"`
	Approve   bool          `json:"approve"`
	DecidedBy *RequestActor `json:"decidedBy,omitempty"`
}

// RequestDecisionRecord is the persisted final decision for one request
// message (request_decisions table). A request message can contain multiple
// request parts; the decision applies to the message as a whole.
type RequestDecisionRecord struct {
	RequestMessageID  string
	DecisionMessageID string
	Status            string
	Approve           bool
	DecidedBy         RequestActor
	DecidedAt         string
	Reason            string
	Result            RequestResult
	UpdatedAt         string
}

// ContentPart is one element of a Content array. Type is "" for a plain text
// segment (Text) and one of the ContentType* constants for an object part
// (the matching pointer is set).
type ContentPart struct {
	Type     string
	Text     string
	Image    *ImageContent
	Link     *LinkContent
	Request  *RequestContent
	Decision *DecisionContent
}

// TextPart builds a plain text content segment.
func TextPart(text string) ContentPart { return ContentPart{Text: text} }

// ImagePart builds an image content object.
func ImagePart(img ImageContent) ContentPart {
	return ContentPart{Type: ContentTypeImage, Image: &img}
}

// LinkPart builds a link content object.
func LinkPart(url string) ContentPart {
	return ContentPart{Type: ContentTypeLink, Link: &LinkContent{URL: url}}
}

// RequestPart builds a request content object.
func RequestPart(req RequestContent) ContentPart {
	return ContentPart{Type: ContentTypeRequest, Request: &req}
}

// DecisionPart builds a decision content object.
func DecisionPart(dec DecisionContent) ContentPart {
	return ContentPart{Type: ContentTypeDecision, Decision: &dec}
}

// TextContent wraps one text string as a Content array.
func TextContent(text string) Content { return Content{TextPart(text)} }

// MarshalJSON writes a text part as a bare JSON string and an object part as
// an object carrying its "type" field.
func (p ContentPart) MarshalJSON() ([]byte, error) {
	if p.Type == "" {
		return json.Marshal(p.Text)
	}
	var payload any
	switch p.Type {
	case ContentTypeImage:
		if p.Image != nil {
			payload = p.Image
		} else {
			payload = &ImageContent{}
		}
	case ContentTypeLink:
		if p.Link != nil {
			payload = p.Link
		} else {
			payload = &LinkContent{}
		}
	case ContentTypeRequest:
		if p.Request != nil {
			payload = p.Request
		} else {
			payload = &RequestContent{}
		}
	case ContentTypeDecision:
		if p.Decision != nil {
			payload = p.Decision
		} else {
			payload = &DecisionContent{}
		}
	default:
		return nil, fmt.Errorf("content: unknown part type %q", p.Type)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	typeJSON, err := json.Marshal(p.Type)
	if err != nil {
		return nil, err
	}
	fields["type"] = typeJSON
	return json.Marshal(fields)
}

// UnmarshalJSON accepts either a bare JSON string (text segment) or an object
// with a supported "type" field.
func (p *ContentPart) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return fmt.Errorf("content part is empty")
	}
	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			return err
		}
		*p = TextPart(text)
		return nil
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(trimmed, &head); err != nil {
		return fmt.Errorf("content part must be a string or object: %w", err)
	}
	switch head.Type {
	case ContentTypeImage:
		var img ImageContent
		if err := json.Unmarshal(trimmed, &img); err != nil {
			return err
		}
		*p = ImagePart(img)
	case ContentTypeLink:
		var link LinkContent
		if err := json.Unmarshal(trimmed, &link); err != nil {
			return err
		}
		*p = ContentPart{Type: ContentTypeLink, Link: &link}
	case ContentTypeRequest:
		var req RequestContent
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return err
		}
		*p = ContentPart{Type: ContentTypeRequest, Request: &req}
	case ContentTypeDecision:
		var dec DecisionContent
		if err := json.Unmarshal(trimmed, &dec); err != nil {
			return err
		}
		*p = ContentPart{Type: ContentTypeDecision, Decision: &dec}
	default:
		return fmt.Errorf("content part type %q is not supported", head.Type)
	}
	return nil
}

// Content is a message's ordered content array (PRD 4.4).
type Content []ContentPart

// MarshalJSON renders a nil Content as [] so message JSON always carries an
// array.
func (c Content) MarshalJSON() ([]byte, error) {
	if len(c) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal([]ContentPart(c))
}

// UnmarshalJSON decodes a content array.
func (c *Content) UnmarshalJSON(data []byte) error {
	var parts []ContentPart
	if err := json.Unmarshal(data, &parts); err != nil {
		return err
	}
	*c = parts
	return nil
}

// PlainText concatenates the text segments of the content in order.
func (c Content) PlainText() string {
	var b strings.Builder
	for _, part := range c {
		if part.Type == "" {
			b.WriteString(part.Text)
		}
	}
	return b.String()
}

// HasText reports whether any text segment is non-blank.
func (c Content) HasText() bool {
	for _, part := range c {
		if part.Type == "" && strings.TrimSpace(part.Text) != "" {
			return true
		}
	}
	return false
}

// HasObject reports whether the content carries at least one typed object
// part (image, link, request or decision).
func (c Content) HasObject() bool {
	for _, part := range c {
		if part.Type != "" {
			return true
		}
	}
	return false
}

// TextBytes is the total byte length of the text segments.
func (c Content) TextBytes() int {
	n := 0
	for _, part := range c {
		if part.Type == "" {
			n += len(part.Text)
		}
	}
	return n
}

// Message is one room message, including card payloads (D4 messages). Content
// is the ordered content array; legacy card kinds keep Kind/Data.
type Message struct {
	ID           string `json:"id"`
	RoomID       string `json:"roomId"`
	ThreadRootID string `json:"threadRootId,omitempty"`
	Seq          int64  `json:"seq"`
	AuthorID     string `json:"authorId"`
	AuthorKind   string `json:"authorKind"`
	// BossAuthored marks a message spoken by Boss through the CoS identity.
	// Visible to Boss and CoS only; stripped from Leader/Niuma views.
	BossAuthored bool `json:"bossAuthored,omitempty"`
	// ViewID is the Boss page window id that sent the message. Internal only:
	// persisted for RecordSpoken integration, never serialized to any client.
	ViewID string `json:"-"`
	// ViewURL is the Hub page Boss was viewing when the message was sent.
	// Visible to Boss and CoS only; stripped from Leader/Niuma views.
	ViewURL     string          `json:"viewUrl,omitempty"`
	Content     Content         `json:"content"`
	Kind        string          `json:"kind"`
	Data        json.RawMessage `json:"data,omitempty"`
	Mentions    json.RawMessage `json:"mentions,omitempty"`
	Reference   string          `json:"reference,omitempty"`
	ClientMsgID string          `json:"clientMsgId,omitempty"`
	CreatedAt   string          `json:"createdAt"`
	// Card is the read-only derived card projection (CR-004). Never persisted.
	Card *Card `json:"card,omitempty"`
	// Requests is the derived state of each request part in Content order.
	Requests []MessageRequestState `json:"requests,omitempty"`
	// Decisions summarizes each decision part in Content order.
	Decisions []MessageDecisionSummary `json:"decisions,omitempty"`
}

// Card is the read-only derived projection attached to card messages (CR-004).
// Storage stays in messages + decision messages + acceptances + meetings; a
// card is never persisted and messages rows are never mutated in place.
type Card struct {
	Kind   string `json:"kind"`             // approval|notice|acceptance|meeting_request
	ID     string `json:"id"`               // = card message id (decision refMessageId)
	Status string `json:"status,omitempty"` // pending|approved|rejected|confirmed|declined
	Title  string `json:"title,omitempty"`
	Why    string `json:"why,omitempty"`
	Risk   string `json:"risk,omitempty"`
	// Options are the approval options (optional).
	Options []string `json:"options,omitempty"`
	// Text is the notice card body.
	Text string `json:"text,omitempty"`

	// meeting_request fields
	MeetingID      string   `json:"meetingId,omitempty"`
	Agenda         string   `json:"agenda,omitempty"`
	ParticipantIDs []string `json:"participantIds,omitempty"`
	ProjectID      string   `json:"projectId,omitempty"`

	// acceptance fields
	IssueID     string   `json:"issueId,omitempty"`
	IssueIDs    []string `json:"issueIds,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	HowVerified string   `json:"howVerified,omitempty"`
	Evidence    []string `json:"evidence,omitempty"`
	KnownLimits string   `json:"knownLimits,omitempty"`
	Branch      string   `json:"branch,omitempty"`
	Round       int      `json:"round,omitempty"`
	// Note carries the Boss note / reject reason of an acceptance result card.
	Note string `json:"note,omitempty"`
}

// RoomRef is the compact room projection used by site / currentRoom fields.
type RoomRef struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
}

// RoomRefOf builds a RoomRef from a room.
func RoomRefOf(r Room) RoomRef {
	return RoomRef{ID: r.ID, Kind: r.Kind, Title: r.Title}
}

// Site is one agent principal's site (agent_sites row + projection). Boss
// has no site; agent rows use the agent id.
type Site struct {
	AgentID       string  `json:"agentId"`
	Role          string  `json:"role,omitempty"`
	DisplayName   string  `json:"displayName,omitempty"`
	CurrentRoomID string  `json:"currentRoomId"`
	Room          RoomRef `json:"room"`
	UpdatedAt     string  `json:"updatedAt"`
}

// AuditEntry is one audit_log row including the M7 delegation/source columns.
type AuditEntry struct {
	ID              int64
	ActorID         string
	Action          string
	Target          string
	Detail          string
	TraceID         string
	CreatedAt       string
	DelegatedBy     string
	SourceRoomID    string
	SourceMessageID string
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

// Delivery statuses (D8 §7.1, schema v8/M6.5). The legacy pre-M6.5 names
// queued/sent are normalized by the store: queued→pending, sent→dispatched.
const (
	DeliveryPending    = "pending"
	DeliveryDispatched = "dispatched"
	DeliveryApplied    = "applied"
	DeliveryFailed     = "failed"
)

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
	// FailureClass classifies a terminal failure (F2 I1): "abandoned" is an
	// explicit dead-letter, "deferred" is terminal-for-now and re-offered by
	// backlog later (site changed / agent stopped / runtime unavailable).
	// Empty for non-failed rows and legacy rows written before the split.
	FailureClass string `json:"failureClass,omitempty"`
	CreatedAt    string `json:"createdAt"`
	// RequeuedAt marks the latest manual requeue (schema v11): the age-based
	// retry budget starts from max(createdAt, requeuedAt) while the original
	// createdAt is preserved. Empty for rows never requeued.
	RequeuedAt string `json:"requeuedAt,omitempty"`
	// Seq is the per-agent monotonic delivery sequence (schema v8, M6.5).
	// The store allocates 1..N per agent; 0 means unallocated/legacy.
	Seq int64 `json:"seq,omitempty"`
	// NoticeSnapshot is the store-only unified notice snapshot carried by a
	// RoomID=="system" notice row (per-room notified_seq, included notice ids
	// and rendered text). It lets replay/settle apply the notification state
	// after an applied ack is recovered or resend the exact notice text.
	NoticeSnapshot string `json:"-"`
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
	// Local marks the node auto-registered by this Hub (additive projection;
	// false is omitted).
	Local bool `json:"local,omitempty"`
	// Compatibility projection (hub build ↔ node build, see internal/version):
	// Compatible is false when the node's reported build is outside this hub's
	// declared node range (and is not the hub's own build); such nodes still
	// connect and can be updated, but new agents cannot be placed/started on
	// them. CompatRange is the hub's declared range (">=1.0.1 <1.1.0").
	Compatible  bool   `json:"compatible"`
	CompatRange string `json:"compatRange,omitempty"`
	// UpdateAvailable/LatestVersion are read projections over the hub-hosted
	// node distribution (<dataDir>/node-dist): true when a newer compatible
	// build exists for this node's platform/arch.
	UpdateAvailable bool   `json:"updateAvailable,omitempty"`
	LatestVersion   string `json:"latestVersion,omitempty"`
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

// NodeUpdateTicket is the POST /api/v1/nodes/{id}/update response: the
// node.update frame sent to the node's WebSocket (hub-hosted artifact).
type NodeUpdateTicket struct {
	NodeID    string `json:"nodeId"`
	CommandID string `json:"commandId"`
	Version   string `json:"version"`
	Platform  string `json:"platform"`
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
}

// Project is a work project (D4 projects).
type Project struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	Status        string `json:"status"`
	RepoURL       string `json:"repoUrl,omitempty"`
	DefaultBranch string `json:"defaultBranch,omitempty"`
	NodeID        string `json:"nodeId,omitempty"`
	Directory     string `json:"directory,omitempty"`
	Playbook      string `json:"playbook,omitempty"`
	CreatedAt     string `json:"createdAt"`
	UpdatedAt     string `json:"updatedAt"`
	ArchivedAt    string `json:"archivedAt,omitempty"`
}

// Issue is a work issue (D4 issues).
type Issue struct {
	ID               string `json:"id"`
	ProjectID        string `json:"projectId"`
	Number           int    `json:"number"`
	Title            string `json:"title"`
	Goal             string `json:"goal"`
	Acceptance       string `json:"acceptance,omitempty"`
	Constraints      string `json:"constraints,omitempty"`
	OwnerAgentID     string `json:"ownerAgentId"`
	Priority         string `json:"priority"`
	Track            string `json:"track"`
	WaitingOnIssueID string `json:"waitingOnIssueId,omitempty"`
	Frame            string `json:"frame"`
	// Ownership + in-flight projection (derived on read, never persisted):
	// ownerStatus is active|left|archived|none, ownerName resolves the owner
	// agent, inFlight is true only when an in_progress task exists, and
	// inFlightTask* summarizes those tasks. ownerRunning reports whether the
	// active owner agent's runtime status is running; it is informational only
	// and never makes inFlight true. Kept additive for older clients.
	OwnerStatus       string   `json:"ownerStatus,omitempty"`
	OwnerName         string   `json:"ownerName,omitempty"`
	OwnerRunning      bool     `json:"ownerRunning"`
	InFlight          bool     `json:"inFlight"`
	InFlightTaskIDs   []string `json:"inFlightTaskIds,omitempty"`
	InFlightTaskCount int      `json:"inFlightTaskCount"`
	Status            string   `json:"status"`
	AcceptanceRound   int      `json:"acceptanceRound"`
	TaskTotal         int      `json:"taskTotal"`
	TaskDone          int      `json:"taskDone"`
	CreatedAt         string   `json:"createdAt"`
	UpdatedAt         string   `json:"updatedAt"`
	ClosedAt          string   `json:"closedAt,omitempty"`
	ArchivedAt        string   `json:"archivedAt,omitempty"`

	// PendingRequest is the derived read-only pending Final Rollup request
	// waiting on the CoS for this issue (never persisted). Absent when none is
	// pending, or when the issue is cancelled/archived.
	PendingRequest *IssuePendingRequest `json:"pendingRequest,omitempty"`
}

// IssuePendingRequest is the read-only projection of one undecided Final
// Rollup request targeting an issue (the newest when several are pending).
type IssuePendingRequest struct {
	MessageID  string `json:"messageId"`
	RoomID     string `json:"roomId"`
	AuthorID   string `json:"authorId"`
	AuthorName string `json:"authorName"`
	Kind       string `json:"kind"`
	Body       string `json:"body"`
	URL        string `json:"url,omitempty"`
	CreatedAt  string `json:"createdAt"`
}

// WorkOverview is the compact global read model returned by the CoS-only
// work_overview tool. All arrays are non-nil (empty arrays when no data).
type WorkOverview struct {
	Projects    []WorkOverviewProject  `json:"projects"`
	AwaitingCoS []WorkOverviewAwaiting `json:"awaitingCoS"`
}

// WorkOverviewProject is one active project with issue state counts and its
// current draft/open issue summaries.
type WorkOverviewProject struct {
	ProjectID      string              `json:"projectId"`
	Name           string              `json:"name"`
	Status         string              `json:"status"`
	Todo           int                 `json:"todo"`
	InProgress     int                 `json:"inProgress"`
	Done           int                 `json:"done"`
	Cancelled      int                 `json:"cancelled"`
	ArchivedIssues int                 `json:"archivedIssues"`
	Issues         []WorkOverviewIssue `json:"issues"`
}

// WorkOverviewIssue is one current (draft/open) issue summary in a project.
type WorkOverviewIssue struct {
	ID               string               `json:"id"`
	Number           int                  `json:"number"`
	Title            string               `json:"title"`
	Status           string               `json:"status"`
	Priority         string               `json:"priority"`
	OwnerAgentID     string               `json:"ownerAgentId"`
	OwnerName        string               `json:"ownerName"`
	WaitingOnIssueID string               `json:"waitingOnIssueId"`
	TaskDone         int                  `json:"taskDone"`
	TaskTotal        int                  `json:"taskTotal"`
	PendingRequest   *IssuePendingRequest `json:"pendingRequest,omitempty"`
}

// WorkOverviewAwaiting is one item waiting on CoS: an undecided Final Rollup
// or Proposal request sent from a Leader room, or an unassigned draft issue
// (kind="issue_unassigned").
type WorkOverviewAwaiting struct {
	Kind             string   `json:"kind"`
	RequestMessageID string   `json:"requestMessageId,omitempty"`
	RoomID           string   `json:"roomId,omitempty"`
	AuthorID         string   `json:"authorId,omitempty"`
	AuthorName       string   `json:"authorName,omitempty"`
	Body             string   `json:"body,omitempty"`
	IssueIDs         []string `json:"issueIds,omitempty"`
	Title            string   `json:"title,omitempty"`
	CreatedAt        string   `json:"createdAt"`
	// issue_unassigned fields
	ProjectID string `json:"projectId,omitempty"`
	IssueID   string `json:"issueId,omitempty"`
	Number    int    `json:"number,omitempty"`
	Status    string `json:"status,omitempty"`
}

// Task is a work task (D4 tasks).
type Task struct {
	ID                 string   `json:"id"`
	IssueID            string   `json:"issueId"`
	Number             int      `json:"number"`
	Title              string   `json:"title"`
	Description        string   `json:"description"`
	CompletionCriteria string   `json:"completionCriteria"`
	Brief              string   `json:"brief"`
	Status             string   `json:"status"`
	OwnerAgentID       string   `json:"ownerAgentId,omitempty"`
	Branch             string   `json:"branch"`
	MRURL              string   `json:"mrUrl"`
	DependsOn          string   `json:"dependsOn"`
	DependsOnIDs       []string `json:"dependsOnIds,omitempty"`
	CreatedAt          string   `json:"createdAt"`
	UpdatedAt          string   `json:"updatedAt"`

	// Derived task-truth projection (read model; never persisted). Filled by
	// the application layer on task reads; raw store rows carry zero values.
	//   ownerAgentStatus  owner agent runtime status (none|missing|<status>)
	//   ownerRunnable     owner exists and can receive work
	//   unowned           no owner is assigned
	//   awaitingAcceptance  backlog task under an accepting issue
	//                     (delivered work awaiting the Boss decision)
	//   stale / staleReasons  stored state no longer reflects real work; an
	//                     explicit audited reconcile or reassignment is needed.
	OwnerAgentStatus   string   `json:"ownerAgentStatus,omitempty"`
	OwnerRunnable      bool     `json:"ownerRunnable"`
	Unowned            bool     `json:"unowned"`
	AwaitingAcceptance bool     `json:"awaitingAcceptance"`
	Stale              bool     `json:"stale"`
	StaleReasons       []string `json:"staleReasons,omitempty"`
}

// Acceptance is one acceptance round (D4 acceptances; id = card message id).
type Acceptance struct {
	ID      string `json:"id"`
	IssueID string `json:"issueId"`
	// IssueIDs is the full n:1 link list (primary first); legacy rows
	// leave it empty and AllIssueIDs falls back to IssueID.
	IssueIDs   []string `json:"issueIds,omitempty"`
	LeaderID   string   `json:"leaderId"`
	RoomID     string   `json:"roomId"`
	Summary    string   `json:"summary"`
	Branch     string   `json:"branch"`
	Evidence   string   `json:"evidence"`
	Round      int      `json:"round"`
	Status     string   `json:"status"`
	CreatedAt  string   `json:"createdAt"`
	ResolvedAt string   `json:"resolvedAt,omitempty"`
}

// AllIssueIDs returns the deduped n:1 link list, falling back to the
// primary IssueID for legacy rows.
func (a Acceptance) AllIssueIDs() []string {
	out := make([]string, 0, len(a.IssueIDs)+1)
	seen := map[string]bool{}
	for _, raw := range append([]string{a.IssueID}, a.IssueIDs...) {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

// AcceptanceList is GET /api/v1/acceptances (Boss pending-acceptance queue).
// Acceptances is always a non-nil slice. Total is the filtered row count.
type AcceptanceList struct {
	Acceptances []AcceptanceListItem `json:"acceptances"`
	Total       int                  `json:"total"`
	GeneratedAt string               `json:"generatedAt"`
}

// AcceptanceListItem is one Boss-facing acceptance queue row. It joins the
// acceptance row with its issue, project, leader/room state and parsed
// evidence; Flags are derived heuristics.
type AcceptanceListItem struct {
	ID                  string   `json:"id"`
	IssueID             string   `json:"issueId"`
	IssueIDs            []string `json:"issueIds,omitempty"`
	IssueTitle          string   `json:"issueTitle"`
	IssueTitles         []string `json:"issueTitles,omitempty"`
	IssueStatus         string   `json:"issueStatus"`
	ProjectID           string   `json:"projectId"`
	ProjectName         string   `json:"projectName"`
	Round               int      `json:"round"`
	LeaderID            string   `json:"leaderId"`
	LeaderName          string   `json:"leaderName"`
	LeaderStatus        string   `json:"leaderStatus"`
	RoomID              string   `json:"roomId"`
	RoomStatus          string   `json:"roomStatus"`
	Status              string   `json:"status"`
	Summary             string   `json:"summary"`
	HowVerified         string   `json:"howVerified"`
	KnownLimits         string   `json:"knownLimits"`
	Branch              string   `json:"branch"`
	Evidence            []string `json:"evidence"`
	URLs                []string `json:"urls"`
	Images              []string `json:"images"`
	PRs                 []string `json:"prs"`
	SHAs                []string `json:"shas"`
	Checks              []string `json:"checks"`
	SubmittedAt         string   `json:"submittedAt"`
	ResolvedAt          string   `json:"resolvedAt,omitempty"`
	AgeHours            int      `json:"ageHours"`
	Flags               []string `json:"flags"`
	SupersedeCandidates []string `json:"supersedeCandidates"`
}

// AcceptanceRejectInput is POST /api/v1/acceptances/{id}/reject.
type AcceptanceRejectInput struct {
	Reason          string `json:"reason"`
	ClientRequestID string `json:"clientRequestId,omitempty"`
}

// AcceptanceSupersedeInput is POST /api/v1/acceptances/{id}/supersede.
type AcceptanceSupersedeInput struct {
	Reason          string `json:"reason"`
	SupersededBy    string `json:"supersededBy,omitempty"`
	ClientRequestID string `json:"clientRequestId,omitempty"`
}

// AcceptanceApproveInput is POST /api/v1/acceptances/{id}/approve. Note is an
// optional Boss note recorded on the decision audit and the leader notice; the
// only required precondition is a submitted acceptance.
type AcceptanceApproveInput struct {
	Note string `json:"note,omitempty"`
}

// AcceptanceOutcomeResult is returned by reject/withdraw/supersede. Changed is
// false on an idempotent replay (already in the requested state); Message is
// present when this outcome wrote a decision message (reject).
type AcceptanceOutcomeResult struct {
	Acceptance Acceptance `json:"acceptance"`
	Issue      Issue      `json:"issue"`
	Room       *Room      `json:"room,omitempty"`
	Message    *Message   `json:"message,omitempty"`
	Changed    bool       `json:"changed"`
}

// AcceptanceAudit is one audit_log row exposed for an acceptance
// (GET /api/v1/acceptances/{id}/audits): submit/decision/withdraw/supersede.
type AcceptanceAudit struct {
	ID              int64           `json:"id"`
	ActorID         string          `json:"actorId"`
	Action          string          `json:"action"`
	Target          string          `json:"target,omitempty"`
	Detail          json.RawMessage `json:"detail"`
	CreatedAt       string          `json:"createdAt"`
	DelegatedBy     string          `json:"delegatedBy,omitempty"`
	RoomID          string          `json:"roomId,omitempty"`
	SourceMessageID string          `json:"sourceMessageId,omitempty"`
}

// AcceptanceAuditList is GET /api/v1/acceptances/{id}/audits.
type AcceptanceAuditList struct {
	AcceptanceID string            `json:"acceptanceId"`
	Audits       []AcceptanceAudit `json:"audits"`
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

// DefaultMaxNiuma is the platform default cap on concurrently running niuma
// per leader (stage1 16 §6/17 §4); stopped/archived niuma do not count.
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
	// NodeID selects the execution node (M6.3 placement). Empty means the
	// default local node for a leader; niuma default to their leader's node.
	NodeID string `json:"nodeId,omitempty"`
	// Typed convenience fields merged into Config (stage1 create-leader form).
	RoleTemplate string `json:"roleTemplate,omitempty"`
	Prompt       string `json:"prompt,omitempty"`
	// PersonaTemplateID records which persona template pre-filled Prompt (M9
	// provenance only, stored in config.personaTemplateId; "none" = no persona
	// baseline). It never links the template to the agent after creation.
	PersonaTemplateID   string        `json:"personaTemplateId,omitempty"`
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
	Name         string `json:"name"`
	Runtime      string `json:"runtime,omitempty"`
	Model        string `json:"model,omitempty"`
	Provider     string `json:"provider,omitempty"`
	RoleTemplate string `json:"roleTemplate,omitempty"`
	Role         string `json:"role,omitempty"` // alias for RoleTemplate (dev|qa|general)
	ProjectID    string `json:"projectId,omitempty"`
	// NodeID selects the execution node; empty defaults to the leader's node.
	NodeID       string          `json:"nodeId,omitempty"`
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
	// EffectiveConfig/Inherited expose the resolved config + inheritance flags.
	EffectiveConfig json.RawMessage `json:"effectiveConfig,omitempty"`
	Inherited       map[string]bool `json:"inherited,omitempty"`
	// CurrentRoomID/CurrentRoom are the agent's site (M7; replaces activeRoomId).
	CurrentRoomID string   `json:"currentRoomId,omitempty"`
	CurrentRoom   *RoomRef `json:"currentRoom,omitempty"`
	// M6.4 runtime projections mirrored at the top level (same values as
	// Agent.*; read-only, never persisted).
	ProcessState string `json:"processState,omitempty"`
	SessionState string `json:"sessionState,omitempty"`
	NodeStatus   string `json:"nodeStatus,omitempty"`
	NodeName     string `json:"nodeName,omitempty"`
	// Workspace/Worktree/Branch are legacy read-only B2 shape fields. M6.3b F11:
	// the hub no longer manages repos/worktrees; these stay empty (omitted).
	Workspace *WorkspaceBinding `json:"workspace,omitempty"`
	Worktree  string            `json:"worktree,omitempty"`
	Branch    string            `json:"branch,omitempty"`
	// HotReloaded is kept for API compatibility and is no longer set: skill/
	// instruction changes are not Stop→Started/reloaded; they take effect on
	// the next real delivery refresh (8-T3). Warning is likewise retained for
	// compatibility.
	HotReloaded bool   `json:"hotReloaded,omitempty"`
	Warning     string `json:"warning,omitempty"`
}

// RoomLatestMessage is the read-only latest-message projection on GET /rooms
// summaries (T7). Text contains only plain text content; threadRootId is set
// when the latest room message is a thread reply.
type RoomLatestMessage struct {
	ID           string `json:"id"`
	Seq          int64  `json:"seq"`
	CreatedAt    string `json:"createdAt"`
	AuthorID     string `json:"authorId"`
	AuthorName   string `json:"authorName"`
	AuthorRole   string `json:"authorRole"`
	BossAuthored bool   `json:"bossAuthored,omitempty"`
	Kind         string `json:"kind"`
	Text         string `json:"text"`
	ThreadRootID string `json:"threadRootId"`
}

// RoomSummary is room-list entry; RoomDetail adds member data and latest seq.
type RoomSummary struct {
	Room      Room  `json:"room"`
	LatestSeq int64 `json:"latestSeq"`
	// UnreadCount counts messages after the boss read cursor, the same cursor
	// that feeds the agent unread projection. Room entries show it as a dot.
	UnreadCount   int                `json:"unreadCount"`
	LatestMessage *RoomLatestMessage `json:"latestMessage,omitempty"`
	Members       []RoomMember       `json:"members"`
}

// RoomDetail is GET /api/v1/rooms/{id}.
type RoomDetail struct {
	RoomSummary
	Members []RoomMember `json:"members"`
	// Meeting is set for kind=meeting rooms (M5 meeting page).
	Meeting *Meeting `json:"meeting,omitempty"`
}

// MessagePage is a page of room messages plus the current latest room seq.
// UnreadFromSeq is returned only for an unpositioned newest-page load: it is
// the first unread Boss seq computed before advancing the Boss read cursor.
type MessagePage struct {
	Messages      []Message `json:"messages"`
	LatestSeq     int64     `json:"latestSeq"`
	UnreadFromSeq int64     `json:"unreadFromSeq,omitempty"`
}

// BossMessageInput is POST /api/v1/rooms/{id}/messages (D3 §3.2). Content is
// the message content array (PRD 4.4); legacy decision messages carry Data.
type BossMessageInput struct {
	Kind            string          `json:"kind"`
	Content         Content         `json:"content,omitempty"`
	Data            json.RawMessage `json:"data,omitempty"`
	ThreadRootID    string          `json:"threadRootId,omitempty"`
	ClientRequestID string          `json:"clientRequestId,omitempty"`
	// Mentions are agent ids to force-recall into this room (must be members).
	Mentions []string `json:"mentions,omitempty"`
	// ViewID/ViewURL are the Boss page context when Boss sends the message.
	ViewID  string `json:"viewId,omitempty"`
	ViewURL string `json:"viewUrl,omitempty"`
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
	// OnboardingCompleted is the derived first-run flag: config
	// [onboarding].completed && the cos exists (M7).
	OnboardingCompleted bool `json:"onboardingCompleted"`
	// NeedsCoS marks an existing instance whose onboarding was completed
	// before M7 but has no cos yet: the frontend must NOT send it back to
	// /setup; instead C/E offer the one-time create-cos entry.
	NeedsCoS bool `json:"needsCoS,omitempty"`
	// DshDefaults is a first-run form prefill hint only (M6.3b F11): it mirrors
	// the Hub host's DSH CLI default model/provider so the UI can prefill empty
	// inputs. It is NEVER applied as an execution default — the node resolves
	// missing DSH model/provider from its own local dshconfig. Secrets are never
	// included, only whether a credentials file exists.
	DshDefaults *DshDefaults `json:"dshDefaults,omitempty"`
	// PromptDefaults are built-in text shown in Settings before an override.
	PromptDefaults *PromptDefaults `json:"promptDefaults,omitempty"`
}

// PromptDefaults is the fixed prompt layers and default-persona text exposed
// to Settings / prompt preview (prompt-v10 layered prompt model). CommonPrompt
// combines the old platform intro and collaboration workflow; RolePrompt is
// selected per agent role. PlatformIntro and CollaborationWorkflow are legacy
// aliases kept for existing clients and are both set to CommonPrompt. The old
// global role_* override fields are gone: personas are per-agent editable
// style templates.
type PromptDefaults struct {
	CommonPrompt            string `json:"commonPrompt"`
	CoSPrompt               string `json:"cosPrompt"`
	LeaderPrompt            string `json:"leaderPrompt"`
	NiumaPrompt             string `json:"niumaPrompt"`
	PlatformIntro           string `json:"platformIntro"`
	CollaborationWorkflow   string `json:"collaborationWorkflow"`
	HardRules               string `json:"hardRules"`
	DefaultCoSPersona       string `json:"defaultCoSPersona"`
	DefaultNiumaPersona     string `json:"defaultNiumaPersona"`
	DefaultLeaderTemplateID string `json:"defaultLeaderTemplateId"`
	PromptVersion           string `json:"promptVersion"`
}

// DshDefaults is the safe subset of local DSH CLI configuration exposed to the
// first-run UI as a prefill hint (M6.3b F11; never an execution default).
// Credential values never leave the host DSH home.
type DshDefaults struct {
	Model                string `json:"model,omitempty"`
	Provider             string `json:"provider,omitempty"`
	Profile              string `json:"profile,omitempty"`
	Source               string `json:"source,omitempty"`
	CredentialsAvailable bool   `json:"credentialsAvailable"`
}

// AcceptanceSubmitInput is the acceptance_submit tool arguments (D3 §2.4).
type AcceptanceSubmitInput struct {
	IssueID     string   `json:"issueId"`
	IssueIDs    []string `json:"issueIds,omitempty"`
	Branch      string   `json:"branch,omitempty"`
	Summary     string   `json:"summary"`
	HowVerified string   `json:"howVerified,omitempty"`
	Evidence    []string `json:"evidence,omitempty"`
	KnownLimits string   `json:"knownLimits,omitempty"`
}

// ProjectDetail is GET /api/v1/projects/{id}.
type ProjectDetail struct {
	Project Project `json:"project"`
	Issues  []Issue `json:"issues"`
}

// IssueDetail is GET /api/v1/issues/{id}.
type IssueDetail struct {
	Issue    Issue    `json:"issue"`
	Tasks    []Task   `json:"tasks"`
	Project  Project  `json:"project"`
	Playbook string   `json:"playbook"`
	Tracks   []string `json:"tracks"`
}

// IssueChange is one entry in GET /api/v1/issues/{id}/changes (newest first):
// an audit_log row targeting the issue or one of its tasks.
type IssueChange struct {
	ID        int64           `json:"id"`
	ActorID   string          `json:"actorId"`
	ActorName string          `json:"actorName"`
	ActorRole string          `json:"actorRole"`
	IsBoss    bool            `json:"isBoss"`
	Action    string          `json:"action"`
	Summary   string          `json:"summary"`
	Detail    json.RawMessage `json:"detail,omitempty"`
	CreatedAt string          `json:"createdAt"`
	// RoomID/MessageID anchor the change to the room message when the audit
	// row carries source columns (for example T4 issue.complete/task.complete/
	// issue.create proposal records), for /rooms/{roomId}#msg-{messageId}.
	RoomID    string `json:"roomId,omitempty"`
	MessageID string `json:"messageId,omitempty"`
}

// IssueOwnerOverrideInput is the Boss HTTP body for
// POST /api/v1/issues/{id}/owner. OwnerAgentID points at an active
// (non-archived) leader; an explicit empty string releases ownership. The
// pointer distinguishes an omitted field (bad arg) from an intentional release.
// Reason and Scope are both required and recorded in the audit entry.
type IssueOwnerOverrideInput struct {
	OwnerAgentID *string `json:"ownerAgentId"`
	Reason       string  `json:"reason"`
	Scope        string  `json:"scope"`
}

// IssueOwnerResult is the result of an ownership operation (MCP
// issue_owner or Boss POST /issues/{id}/owner). Changed=false is
// an idempotent no-op (the requested owner was already current), with no
// updated_at write and no audit row.
type IssueOwnerResult struct {
	Issue                Issue  `json:"issue"`
	PreviousOwnerAgentID string `json:"previousOwnerAgentId"`
	Changed              bool   `json:"changed"`
	Action               string `json:"action"`
}

// IssueOwnerAudit is one ownership audit_log row exposed to the Boss
// (GET /api/v1/issues/{id}/owner/audits). Detail carries
// from/to/fromOwnerStatus/reason/scope/override/in-flight context.
type IssueOwnerAudit struct {
	ID          int64           `json:"id"`
	ActorID     string          `json:"actorId"`
	Action      string          `json:"action"`
	Target      string          `json:"target,omitempty"`
	Detail      json.RawMessage `json:"detail"`
	CreatedAt   string          `json:"createdAt"`
	DelegatedBy string          `json:"delegatedBy,omitempty"`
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

// Board is GET /api/v1/boards/{issueId} and board_read.
type Board struct {
	IssueID  string         `json:"issueId"`
	ReadOnly bool           `json:"readOnly"`
	Pages    []BoardPage    `json:"pages"`
	Warnings []BoardWarning `json:"warnings"`
}

// Meeting is one global meeting lifecycle record (M7 D4 §9.4).
type Meeting struct {
	ID          string `json:"id"`
	RoomID      string `json:"roomId,omitempty"`
	Title       string `json:"title"`
	Agenda      string `json:"agenda,omitempty"`
	CreatedBy   string `json:"createdBy"`
	ProjectID   string `json:"projectId,omitempty"`
	IssueID     string `json:"issueId,omitempty"`
	Status      string `json:"status"`
	CreatedAt   string `json:"createdAt"`
	ConfirmedAt string `json:"confirmedAt,omitempty"`
	ConfirmedBy string `json:"confirmedBy,omitempty"`
	ClosedAt    string `json:"closedAt,omitempty"`
	ClosedBy    string `json:"closedBy,omitempty"`
	Minutes     string `json:"minutes,omitempty"`
	Decisions   string `json:"decisions,omitempty"`
	Unresolved  string `json:"unresolved,omitempty"`
	// Participants is a read projection (meeting_participants rows).
	Participants []MeetingParticipant `json:"participants,omitempty"`
}

// MeetingParticipant is one meeting participant row (member_id is "boss" or
// an agent id). PreMeetingSiteID is internal restore state and never exposed.
type MeetingParticipant struct {
	MeetingID        string `json:"-"`
	AgentID          string `json:"agentId"`
	Role             string `json:"role"`
	Name             string `json:"name,omitempty"`
	PreMeetingSiteID string `json:"-"`
	JoinedAt         string `json:"joinedAt,omitempty"`
}

// Meeting statuses (M7 D3 §13.4).
const (
	MeetingRequested = "requested"
	MeetingOpen      = "open"
	MeetingClosed    = "closed"
	MeetingCancelled = "cancelled"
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
	PendingCards []Card   `json:"pending_cards,omitempty"`
}
