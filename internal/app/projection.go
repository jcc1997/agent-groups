package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// Audience is the reader class a projection is rendered for. It encodes the
// glossary boundary between Boss-side and team-side content:
//   - AudienceBoss: Boss REST/SSE views; sees every stored field.
//   - AudienceCoS: the CoS agent; sees BossAuthored markers and Boss decidedBy,
//     but never the Boss page context (viewId/viewUrl).
//   - AudienceTeam: Leader/Niuma; sees zero Boss trace (no marker, page
//     context, or Boss author/decider identity).
type Audience int

const (
	AudienceBoss Audience = iota
	AudienceCoS
	AudienceTeam
)

// audienceForRole maps a stored role string to its projection audience.
func audienceForRole(role string) Audience {
	switch role {
	case shared.RoleBoss:
		return AudienceBoss
	case shared.RoleCoS:
		return AudienceCoS
	default:
		return AudienceTeam
	}
}

func audienceForAgent(agent shared.Agent) Audience {
	return audienceForRole(agent.Role)
}

// isBossAuthoredMessage reports whether Boss spoke through the CoS identity.
func isBossAuthoredMessage(m shared.Message) bool { return m.BossAuthored }

// isLegacyBossAuthor reports whether m carries the pre-T6 raw Boss author.
func isLegacyBossAuthor(m shared.Message) bool {
	return m.AuthorID == shared.BossMemberID || m.AuthorKind == shared.AuthorBoss
}

// isBossMessage reports whether m is Boss-authored in either stored form.
func isBossMessage(m shared.Message) bool {
	return isBossAuthoredMessage(m) || isLegacyBossAuthor(m)
}

// isBossActor reports whether a request/decision actor is Boss.
func isBossActor(actor *shared.RequestActor) bool {
	return actor != nil && (actor.IsBoss || actor.ID == shared.BossMemberID || actor.Role == shared.RoleBoss)
}

// ViewerProjection is the single owner of audience-specific read projection.
// It owns:
//   - message field stripping (viewId/viewUrl; BossAuthored for Team);
//   - Boss decidedBy rewriting on request/decision projections;
//   - author label/identity resolution (notice labels and message metadata);
//   - the searchable-text field whitelist;
//   - reserved Boss marker sanitization on inbound message data.
//
// Outlets decorate content first (cards/request views) and then call
// ProjectMessage, or call the author/text methods directly instead of hand
// stripping/mapping fields.
type ViewerProjection struct {
	audience    Audience
	cosActor    func(ctx context.Context) shared.RequestActor
	lookupAgent func(ctx context.Context, id string) (shared.Agent, bool)
}

// viewerProjection binds a projection to the current store (or q inside a
// transaction) so CoS fallback identities and author names resolve in one
// place. q may be nil to use a.store.
func (a *App) viewerProjection(audience Audience, q ports.Queries) ViewerProjection {
	if q == nil {
		q = a.store
	}
	return ViewerProjection{
		audience: audience,
		cosActor: func(ctx context.Context) shared.RequestActor {
			return coSDecisionActor(ctx, q)
		},
		lookupAgent: func(ctx context.Context, id string) (shared.Agent, bool) {
			if id == "" {
				return shared.Agent{}, false
			}
			ag, found, err := q.GetAgent(ctx, id)
			if err != nil || !found {
				return shared.Agent{}, false
			}
			return ag, true
		},
	}
}

// coSDecisionActor returns the identity Leader/Niuma see for a decision
// actually made by Boss: the actual CoS agent's id/name/role, without the
// Boss marker. When CoS has not been created yet, fall back to the generic CoS
// identity (still no Boss marker).
func coSDecisionActor(ctx context.Context, q ports.Queries) shared.RequestActor {
	if ag, found, err := q.GetAgentByRole(ctx, shared.RoleCoS); err == nil && found {
		name := strings.TrimSpace(ag.Name)
		if name == "" {
			name = "CoS"
		}
		return shared.RequestActor{ID: ag.ID, Name: name, Role: shared.RoleCoS}
	}
	return shared.RequestActor{ID: shared.RoleCoS, Name: "CoS", Role: shared.RoleCoS}
}

// ProjectedAuthor is the audience-projected author identity carried by
// message metadata outlets (room summaries, hub_search hits, room_say gate
// details). Team viewers never receive Boss id/name/role/kind.
type ProjectedAuthor struct {
	ID   string `json:"authorId"`
	Name string `json:"authorName"`
	Role string `json:"authorRole"`
	Kind string `json:"authorKind"`
}

// ProjectMessage applies the audience projection to one decorated message:
//   - Boss: unchanged (Boss page context and marker retained);
//   - CoS: strips viewId/viewUrl, keeps BossAuthored and Boss decidedBy;
//   - Team: strips viewId/viewUrl, clears BossAuthored, rewrites a legacy
//     raw-Boss author to the CoS identity (id/kind), and rewrites Boss
//     request/decision decidedBy actors to the CoS identity.
//
// Request/decision slices are copied before rewriting so the caller's stored
// message is never mutated.
func (p ViewerProjection) ProjectMessage(ctx context.Context, m shared.Message) shared.Message {
	switch p.audience {
	case AudienceBoss:
		return m
	case AudienceCoS:
		m.ViewID = ""
		m.ViewURL = ""
		return m
	}
	m.ViewID = ""
	m.ViewURL = ""
	m.BossAuthored = false
	if isLegacyBossAuthor(m) {
		author := p.AuthorIdentity(ctx, m)
		m.AuthorID = author.ID
		m.AuthorKind = author.Kind
	}
	if len(m.Requests) > 0 {
		requests := append([]shared.MessageRequestState(nil), m.Requests...)
		for i := range requests {
			requests[i].DecidedBy = p.ProjectRequestActor(ctx, requests[i].DecidedBy)
		}
		m.Requests = requests
	}
	if len(m.Decisions) > 0 {
		decisions := append([]shared.MessageDecisionSummary(nil), m.Decisions...)
		for i := range decisions {
			decisions[i].DecidedBy = p.ProjectRequestActor(ctx, decisions[i].DecidedBy)
		}
		m.Decisions = decisions
	}
	return m
}

// ProjectRequestActor rewrites a Boss request/decision actor to the CoS
// identity for Team viewers. Boss and CoS viewers keep the real Boss actor;
// non-Boss actors pass through unchanged.
func (p ViewerProjection) ProjectRequestActor(ctx context.Context, actor *shared.RequestActor) *shared.RequestActor {
	if p.audience != AudienceTeam || !isBossActor(actor) {
		return actor
	}
	masked := p.cosActor(ctx)
	return &masked
}

// AuthorIdentity resolves the audience-projected author identity carried by
// message metadata projections (room summaries, hub_search, room_say gate).
// Boss and CoS viewers keep the legacy raw-Boss label; Team viewers see a
// legacy raw-Boss author as the CoS identity (real CoS agent when created,
// generic CoS fallback otherwise) so no Boss id/name/role/kind leaks.
// BossAuthored messages are stored CoS-authored so their author stays CoS.
func (p ViewerProjection) AuthorIdentity(ctx context.Context, msg shared.Message) ProjectedAuthor {
	if isLegacyBossAuthor(msg) {
		if p.audience == AudienceTeam {
			return p.coSAuthor(ctx)
		}
		kind := msg.AuthorKind
		if kind == "" {
			kind = shared.AuthorBoss
		}
		return ProjectedAuthor{ID: msg.AuthorID, Name: "Boss", Role: shared.RoleBoss, Kind: kind}
	}
	author := ProjectedAuthor{ID: msg.AuthorID, Name: msg.AuthorID, Role: msg.AuthorKind, Kind: msg.AuthorKind}
	if msg.AuthorKind == shared.AuthorSystem || msg.AuthorID == shared.AuthorSystem {
		author.Name = "System"
		author.Role = shared.AuthorSystem
		return author
	}
	if ag, ok := p.lookup(ctx, msg.AuthorID); ok {
		author.Name = ag.Name
		author.Role = ag.Role
	}
	return author
}

// coSAuthor is the Team-side identity for any Boss author: the real CoS agent
// when created, otherwise the generic CoS fallback (same source as
// coSDecisionActor).
func (p ViewerProjection) coSAuthor(ctx context.Context) ProjectedAuthor {
	cos := p.cosActor(ctx)
	return ProjectedAuthor{ID: cos.ID, Name: cos.Name, Role: cos.Role, Kind: shared.AuthorCoS}
}

// baseNoticeAuthor resolves the audience-neutral notice author label: legacy
// raw Boss → "Boss", a known agent → its name, otherwise the raw author id.
func (p ViewerProjection) baseNoticeAuthor(ctx context.Context, m shared.Message) string {
	if isLegacyBossAuthor(m) {
		return "Boss"
	}
	if m.AuthorID != "" {
		if ag, ok := p.lookup(ctx, m.AuthorID); ok && strings.TrimSpace(ag.Name) != "" {
			return ag.Name
		}
	}
	return m.AuthorID
}

// ProjectNoticeAuthor renders the author label for one notice viewer:
//   - CoS: the stored author, with "（Boss 说的）" appended for BossAuthored;
//   - Team: any Boss author (BossAuthored or legacy raw Boss) is shown as the
//     CoS identity; ordinary authors keep their name;
//   - Boss: the base label (notices are not sent to Boss).
func (p ViewerProjection) ProjectNoticeAuthor(ctx context.Context, m shared.Message) string {
	name := p.baseNoticeAuthor(ctx, m)
	switch p.audience {
	case AudienceCoS:
		if isBossAuthoredMessage(m) {
			return name + "（Boss 说的）"
		}
		return name
	case AudienceTeam:
		if isBossMessage(m) {
			return p.coSAuthor(ctx).Name
		}
		return name
	default:
		return name
	}
}

func (p ViewerProjection) lookup(ctx context.Context, id string) (shared.Agent, bool) {
	if p.lookupAgent == nil {
		return shared.Agent{}, false
	}
	return p.lookupAgent(ctx, id)
}

// SearchableText is the hub_search field whitelist for message text: plain
// text parts plus request-card text (body/title/background/desiredResult).
// Image/link URLs, viewId/viewUrl, bossAuthored and raw JSON are deliberately
// excluded.
func (ViewerProjection) SearchableText(msg shared.Message) string {
	var b strings.Builder
	b.WriteString(msg.Content.PlainText())
	for _, part := range msg.Content {
		if part.Type != shared.ContentTypeRequest || part.Request == nil {
			continue
		}
		for _, s := range []string{part.Request.Body, part.Request.Title, part.Request.Background, part.Request.DesiredResult} {
			if strings.TrimSpace(s) == "" {
				continue
			}
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(s)
		}
	}
	return b.String()
}

// stripReservedBossMarkerData removes reserved Boss-delegation marker keys
// from client-supplied data. The durable marker lives in the top-level
// messages.boss_authored column; no client (including Leader/Niuma) can forge
// it through data, and Boss-as-CoS rows never carry a duplicate marker key.
func stripReservedBossMarkerData(data json.RawMessage) json.RawMessage {
	if len(data) == 0 {
		return data
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return data
	}
	changed := false
	for _, key := range []string{"bossAuthored", "boss_authored", "delegatedByBoss", "spokenByBoss"} {
		if _, ok := fields[key]; ok {
			delete(fields, key)
			changed = true
		}
	}
	if !changed {
		return data
	}
	if len(fields) == 0 {
		return json.RawMessage("{}")
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return data
	}
	return out
}

// decisionAuditActor attributes the business effect of a decision: a Boss
// decision speaks through CoS but is recorded as Boss, while agent decisions
// are recorded as the deciding agent.
func decisionAuditActor(decMsg shared.Message) string {
	if isBossAuthoredMessage(decMsg) {
		return shared.BossMemberID
	}
	return strings.TrimSpace(decMsg.AuthorID)
}
