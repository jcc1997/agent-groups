package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/events"
)

// A1 — acceptance behavior contract baseline (docs/engineering/improvement-plan.md).
//
// These tests pin the observable behavior of the existing `acceptance_submit`
// MCP tool entry point before A2 extracts the acceptance module. They drive the
// real tool entry (App.CallTool), a real temporary SQLite database, the real
// HTTP/app services for setup, and the existing fake runtime. Production code
// is deliberately untouched by this file.
//
// Contract coverage:
//   - owning leader success path: acceptance room, members, card/message,
//     acceptance row, requirement state, audit row, SSE event order/payloads,
//     unchanged sites, cursors, deliveries and all unrelated tables;
//   - no-owner requirement (secretary-created): any leader may submit; the
//     current behavior leaves owner_agent_id unclaimed (see the finding note
//     below and the PR body);
//   - other leader / secretary / niuma / closed-requirement / validation
//     rejections: exact error code+message(+hint), zero writes in every user
//     table, zero events, unchanged cursors/sites, no runtime sends;
//   - injected transaction failures at the acceptance write, requirement
//     update and audit write: full rollback, zero success events, and a clean
//     retry afterwards.
//
// FINDING (reported, not fixed here): a secretary-created requirement has no
// leader owner. When a leader submits acceptance for it, the acceptance row
// records that leader (LeaderID) and the requirement enters `accepting`, but
// requirements.owner_agent_id stays empty. The ownership guard in
// toolAcceptanceSubmit therefore does not stop another leader from submitting
// the same ownerless requirement afterwards (see
// TestAcceptanceContractNoOwnerRequirement/FindingOwnerUnclaimedSoSecondLeaderCanSubmit).
// Whether "pick up acceptance" should claim ownership is a Frame/product
// decision; this baseline pins today's behavior so A2 cannot change it silently.

// ----- fixture -----

type acceptanceContractFixture struct {
	t             *testing.T
	ctx           context.Context
	env           *appEnv
	leaderAID     string
	leaderBID     string
	leaderARoom   string
	leaderBRoom   string
	secretaryID   string
	secretaryName string
	bossRoomID    string
	projectID     string
	reqOwnedID    string // leader A-created requirement: owner=leader A, open, round 0
	reqNoOwnerID  string // secretary-created requirement: owner="", open, round 0
	siteRooms     map[string]string
}

func newAcceptanceContractFixture(t *testing.T) *acceptanceContractFixture {
	t.Helper()
	return acceptanceContractFixtureOn(t, newAppEnv(t), true)
}

// acceptanceContractFixtureOn builds the fixture on an existing env. withSecretary
// controls whether the secretary exists before acceptance_submit; both variants
// are production-reachable and pin the member/site fallback rule.
func acceptanceContractFixtureOn(t *testing.T, env *appEnv, withSecretary bool) *acceptanceContractFixture {
	t.Helper()
	f := &acceptanceContractFixture{t: t, ctx: context.Background(), env: env}
	f.leaderAID, _, f.leaderARoom = env.createLeader("Leader A")
	f.leaderBID, _, f.leaderBRoom = env.createLeader("Leader B")
	if withSecretary {
		res, err := env.app.CreateSecretary(f.ctx, CreateSecretaryInput{Runtime: shared.RuntimeDSH})
		if err != nil {
			t.Fatalf("create secretary: %v", err)
		}
		f.secretaryID = res.Agent.ID
		f.bossRoomID = res.RoomID
		f.secretaryName = env.agent(f.secretaryID).Name
	}

	// Normal fixture data goes through the real work tools (not raw inserts), so
	// the starting layout matches what the Hub actually writes.
	projData, toolErr := env.callTool(f.leaderAID, "project_create", map[string]any{
		"name": "acceptance-contract", "description": "A1 acceptance behavior baseline",
	})
	if toolErr != nil {
		t.Fatalf("fixture project_create: %v", toolErr)
	}
	f.projectID = projData.(map[string]any)["id"].(string)

	reqData, toolErr := env.callTool(f.leaderAID, "requirement_create", map[string]any{
		"projectId": f.projectID, "title": "验收契约基线", "goal": "pin acceptance_submit behavior",
		"acceptance": "contract tests pass without production changes",
	})
	if toolErr != nil {
		t.Fatalf("fixture requirement_create (owned): %v", toolErr)
	}
	f.reqOwnedID = reqData.(map[string]any)["id"].(string)
	owned, found, err := env.store.GetRequirement(f.ctx, f.reqOwnedID)
	if err != nil || !found {
		t.Fatalf("fixture owned requirement: found=%v err=%v", found, err)
	}
	if owned.OwnerAgentID != f.leaderAID || owned.Status != shared.RequirementOpen || owned.AcceptanceRound != 0 {
		t.Fatalf("fixture owned requirement = %+v, want owner=%s open round=0", owned, f.leaderAID)
	}

	if withSecretary {
		noOwnerData, toolErr := env.callTool(f.secretaryID, "requirement_create", map[string]any{
			"projectId": f.projectID, "title": "无主需求契约", "goal": "any leader can pick up acceptance",
		})
		if toolErr != nil {
			t.Fatalf("fixture requirement_create (ownerless): %v", toolErr)
		}
		f.reqNoOwnerID = noOwnerData.(map[string]any)["id"].(string)
		ownerless, found, err := env.store.GetRequirement(f.ctx, f.reqNoOwnerID)
		if err != nil || !found {
			t.Fatalf("fixture ownerless requirement: found=%v err=%v", found, err)
		}
		if ownerless.OwnerAgentID != "" || ownerless.Status != shared.RequirementOpen || ownerless.AcceptanceRound != 0 {
			t.Fatalf("fixture ownerless requirement = %+v, want owner=\"\" open round=0", ownerless)
		}
	}

	// Baseline sites: leader A/B sit in their own leader rooms; the boss (and the
	// secretary when present) sit in the boss room. Without a secretary the boss
	// site is the first leader room created (CreateLeader fallback).
	wantSites := map[string]string{
		shared.BossMemberID: f.leaderARoom,
		f.leaderAID:         f.leaderARoom,
		f.leaderBID:         f.leaderBRoom,
	}
	if withSecretary {
		wantSites[shared.BossMemberID] = f.bossRoomID
		wantSites[f.secretaryID] = f.bossRoomID
	}
	f.siteRooms = f.captureSiteRooms(t)
	if !reflect.DeepEqual(f.siteRooms, wantSites) {
		t.Fatalf("fixture sites = %v, want %v", f.siteRooms, wantSites)
	}
	return f
}

func (f *acceptanceContractFixture) principals() []string {
	ps := []string{shared.BossMemberID, f.leaderAID, f.leaderBID}
	if f.secretaryID != "" {
		ps = append(ps, f.secretaryID)
	}
	return ps
}

// captureSiteRooms reads the persisted agent_sites.current_room_id rows (raw
// store read, no fallback) for every principal in the fixture.
func (f *acceptanceContractFixture) captureSiteRooms(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, principal := range f.principals() {
		site, found, err := f.env.store.GetSite(f.ctx, principal)
		if err != nil || !found {
			t.Fatalf("get site row %s: found=%v err=%v", principal, found, err)
		}
		out[principal] = site.CurrentRoomID
	}
	return out
}

// cursorSnapshot captures the agent cursors relevant to the fixture (for every
// principal across the pre-existing leader/boss rooms).
func (f *acceptanceContractFixture) cursorSnapshot(t *testing.T) map[string]int64 {
	t.Helper()
	scopes := []string{f.leaderARoom, f.leaderBRoom}
	if f.bossRoomID != "" {
		scopes = append(scopes, f.bossRoomID)
	}
	out := map[string]int64{}
	for _, principal := range f.principals() {
		for _, roomID := range scopes {
			cur, err := f.env.store.CursorGet(f.ctx, principal, rooms.RoomScope(roomID))
			if err != nil {
				t.Fatalf("cursor get %s/%s: %v", principal, roomID, err)
			}
			out[principal+"|"+roomID] = cur
		}
	}
	return out
}

func (f *acceptanceContractFixture) assertNoRuntimeSends(t *testing.T) {
	t.Helper()
	for _, principal := range f.principals() {
		if principal == shared.BossMemberID {
			continue // boss is a principal without a runtime
		}
		if sends := f.env.rt.sendsFor(principal); len(sends) != 0 {
			t.Fatalf("acceptance_submit sent runtime deliveries to %s: %+v", principal, sends)
		}
	}
}

// ----- input / expectations -----

type acceptanceContractInput struct {
	branch      string
	summary     string
	howVerified string
	evidence    []string
	knownLimits string
}

// args builds the MCP tool arguments. Optional fields are omitted when empty so
// the tests also pin the omitted-field behavior of the card/acceptance payload.
func (in acceptanceContractInput) args(requirementID string) map[string]any {
	args := map[string]any{"requirementId": requirementID, "summary": in.summary}
	if in.branch != "" {
		args["branch"] = in.branch
	}
	if in.howVerified != "" {
		args["howVerified"] = in.howVerified
	}
	if in.evidence != nil {
		args["evidence"] = in.evidence
	}
	if in.knownLimits != "" {
		args["knownLimits"] = in.knownLimits
	}
	return args
}

// evidenceJSON is the acceptance row's evidence column for this input: "[]"
// when omitted (nil), otherwise the compact JSON array of the supplied strings.
func (in acceptanceContractInput) evidenceJSON() string {
	if in.evidence == nil {
		return "[]"
	}
	raw, err := json.Marshal(in.evidence)
	if err != nil {
		panic(err) // []string always marshals
	}
	return string(raw)
}

// messageData is the expected messages.data JSON for the acceptance card. Note
// the omitted evidence stays JSON null inside the message/card data, while the
// acceptances row stores "[]" — current behavior pinned by the success tests.
func (in acceptanceContractInput) messageData(requirementID string, round int) map[string]any {
	var evidence any
	if in.evidence != nil {
		values := make([]any, len(in.evidence))
		for i, e := range in.evidence {
			values[i] = e
		}
		evidence = values
	}
	return map[string]any{
		"requirementId": requirementID,
		"summary":       in.summary,
		"howVerified":   in.howVerified,
		"evidence":      evidence,
		"knownLimits":   in.knownLimits,
		"branch":        in.branch,
		"round":         float64(round),
	}
}

func (in acceptanceContractInput) expectedCard(cardID, requirementID, requirementTitle string, round int) shared.Card {
	return shared.Card{
		Kind:          shared.CardAcceptance,
		ID:            cardID,
		Status:        shared.CardPending,
		Title:         "验收：" + requirementTitle,
		RequirementID: requirementID,
		Summary:       in.summary,
		HowVerified:   in.howVerified,
		Evidence:      in.evidence,
		KnownLimits:   in.knownLimits,
		Branch:        in.branch,
		Round:         round,
	}
}

type acceptanceSubmitted struct {
	roomID      string
	cardID      string
	round       int
	card        shared.Card
	requirement shared.Requirement
	acceptance  shared.Acceptance
}

// ----- success verification -----

// acceptanceSubmitAndVerifySuccess drives ONE acceptance_submit call through the
// real tool entry and verifies the complete success contract:
//
//   - response shape and IDs;
//   - exact set/counts of changed SQLite tables (everything else untouched);
//   - acceptance room row, member set, card message + derived card projection,
//     acceptance row, requirement transition, audit row;
//   - exactly two SSE events in order: room.updated then message.created;
//   - sites, cursors, runtime sends unchanged; no deliveries/notices.
//
// wantOwnerID is the requirement's owner before AND after the call. Current
// acceptance_submit never changes owner_agent_id; the no-owner test documents
// that this is why another leader can still submit.
func acceptanceSubmitAndVerifySuccess(t *testing.T, f *acceptanceContractFixture, actorID, requirementID string, in acceptanceContractInput, wantRound int, wantOwnerID string) acceptanceSubmitted {
	t.Helper()
	ctx := f.ctx

	reqBefore, found, err := f.env.store.GetRequirement(ctx, requirementID)
	if err != nil || !found {
		t.Fatalf("pre-read requirement %s: found=%v err=%v", requirementID, found, err)
	}
	if reqBefore.AcceptanceRound != wantRound-1 {
		t.Fatalf("pre-round = %d, want %d before submitting round %d", reqBefore.AcceptanceRound, wantRound-1, wantRound)
	}
	if reqBefore.OwnerAgentID != wantOwnerID {
		t.Fatalf("pre-owner = %q, want %q", reqBefore.OwnerAgentID, wantOwnerID)
	}
	actor := f.env.agent(actorID)
	if actor.Role != shared.RoleLeader {
		t.Fatalf("success helper actor %s role = %q, want leader", actorID, actor.Role)
	}

	snapBefore := acceptanceSnapshotDB(t, f.env.db)
	eventsBefore := f.env.app.Bus().LastID()
	cursorsBefore := f.cursorSnapshot(t)
	sitesBefore := f.captureSiteRooms(t)
	if !reflect.DeepEqual(sitesBefore, f.siteRooms) {
		t.Fatalf("sites before submit = %v, want fixture baseline %v", sitesBefore, f.siteRooms)
	}

	outAny, toolErr := f.env.callTool(actorID, "acceptance_submit", in.args(requirementID))
	if toolErr != nil {
		t.Fatalf("acceptance_submit(actor=%s req=%s): %v", actorID, requirementID, toolErr)
	}
	out, ok := outAny.(map[string]any)
	if !ok {
		t.Fatalf("acceptance_submit response type = %T, want map", outAny)
	}
	if len(out) != 4 {
		t.Fatalf("acceptance_submit response keys = %v, want exactly acceptanceId/roomId/messageId/round", acceptanceSortedKeys(out))
	}
	roomID, _ := out["roomId"].(string)
	cardID, _ := out["acceptanceId"].(string)
	messageID, _ := out["messageId"].(string)
	roundFloat, _ := out["round"].(float64)
	if roomID == "" || cardID == "" || messageID == "" {
		t.Fatalf("acceptance_submit ids missing: %v", out)
	}
	if cardID != messageID {
		t.Fatalf("acceptanceId=%q != messageId=%q (the acceptance row id is the card message id)", cardID, messageID)
	}
	if int(roundFloat) != wantRound || roundFloat != float64(wantRound) {
		t.Fatalf("response round = %v, want %d", out["round"], wantRound)
	}

	// --- side-effect invariants: only the six acceptance tables may change ---
	// (rooms +1, room_members +2/+3, messages +1, acceptances +1,
	// requirements replaced 1:1, audit_log +1). Sites, cursors, deliveries,
	// notices, agents, tokens, tasks, etc. must be byte-for-byte unchanged.
	wantMemberRows := 2
	if f.secretaryID != "" {
		wantMemberRows = 3
	}
	wantChanges := map[string][2]int{ // table -> {added rows, removed rows}
		"rooms":        {1, 0},
		"room_members": {wantMemberRows, 0},
		"messages":     {1, 0},
		"acceptances":  {1, 0},
		"requirements": {1, 1},
		"audit_log":    {1, 0},
	}
	snapAfter := acceptanceSnapshotDB(t, f.env.db)
	acceptanceRequireDBChanges(t, snapBefore, snapAfter, wantChanges)

	// --- read back persisted state (SQLite, not in-memory response only) ---
	room, found, err := f.env.store.GetRoom(ctx, roomID)
	if err != nil || !found {
		t.Fatalf("acceptance room %s not found: found=%v err=%v", roomID, found, err)
	}
	now := room.CreatedAt
	acceptanceRequireTimestamp(t, "createdAt", now)
	wantRoom := shared.Room{
		ID:            roomID,
		Kind:          shared.RoomAcceptance,
		Title:         "验收：" + reqBefore.Title,
		RequirementID: requirementID,
		Status:        shared.RoomOpen,
		CreatedAt:     now,
	}
	if !reflect.DeepEqual(room, wantRoom) {
		t.Fatalf("acceptance room = %+v, want %+v", room, wantRoom)
	}

	messages, err := f.env.store.MessagesAfter(ctx, roomID, "", 0, 10)
	if err != nil {
		t.Fatalf("messages after: %v", err)
	}
	if len(messages) != 1 || messages[0].ID != cardID {
		t.Fatalf("acceptance room messages = %+v, want only card %s", messages, cardID)
	}
	latest, err := f.env.store.LatestSeq(ctx, roomID, "")
	if err != nil || latest != 1 {
		t.Fatalf("acceptance room latestSeq = %d err=%v, want 1", latest, err)
	}

	msg, found, err := f.env.store.GetMessage(ctx, cardID)
	if err != nil || !found {
		t.Fatalf("acceptance card message %s not found: found=%v err=%v", cardID, found, err)
	}
	wantMsg := shared.Message{
		ID:         cardID,
		RoomID:     roomID,
		Seq:        1,
		AuthorID:   actorID,
		AuthorKind: shared.RoleLeader,
		Text:       in.summary,
		Kind:       shared.MessageAcceptance,
		CreatedAt:  now,
	}
	acceptanceRequireMessageFields(t, "stored card message", msg, wantMsg, in.messageData(requirementID, wantRound))
	if msg.Card != nil {
		t.Fatalf("stored messages row must not persist card projection: %+v", msg.Card)
	}

	acc, found, err := f.env.store.GetAcceptance(ctx, cardID)
	if err != nil || !found {
		t.Fatalf("acceptance row %s not found: found=%v err=%v", cardID, found, err)
	}
	wantAcc := shared.Acceptance{
		ID:            cardID,
		RequirementID: requirementID,
		LeaderID:      actorID,
		RoomID:        roomID,
		Summary:       in.summary,
		Branch:        in.branch,
		Evidence:      in.evidenceJSON(),
		Round:         wantRound,
		Status:        shared.AcceptanceSubmitted,
		CreatedAt:     now,
	}
	if !reflect.DeepEqual(acc, wantAcc) {
		t.Fatalf("acceptance row = %+v, want %+v", acc, wantAcc)
	}

	reqAfter, found, err := f.env.store.GetRequirement(ctx, requirementID)
	if err != nil || !found {
		t.Fatalf("requirement %s after submit: found=%v err=%v", requirementID, found, err)
	}
	wantReq := reqBefore
	wantReq.Status = shared.RequirementAccepting
	wantReq.AcceptanceRound = wantRound
	wantReq.UpdatedAt = now
	wantReq.ClosedAt = ""
	if !reflect.DeepEqual(reqAfter, wantReq) {
		t.Fatalf("requirement after submit = %+v, want %+v", reqAfter, wantReq)
	}
	if reqAfter.OwnerAgentID != wantOwnerID {
		t.Fatalf("requirement owner after submit = %q, want %q (unchanged)", reqAfter.OwnerAgentID, wantOwnerID)
	}

	// --- members: boss + submitting leader + secretary (when one exists) ---
	members, err := f.env.store.RoomMembers(ctx, roomID)
	if err != nil {
		t.Fatalf("acceptance members: %v", err)
	}
	type memberKey struct{ role, agentID string }
	type memberWant struct{ role, agentID, displayName string }
	wantMemberList := []memberWant{
		{shared.RoleBoss, "", "Boss"},
		{shared.RoleLeader, actorID, actor.Name},
	}
	if f.secretaryID != "" {
		wantMemberList = append(wantMemberList, memberWant{shared.RoleSecretary, f.secretaryID, f.secretaryName})
	}
	gotMemberSet := map[memberKey]string{}
	for _, m := range members {
		if m.RoomID != roomID {
			t.Fatalf("member %+v belongs to room %q, want %q", m, m.RoomID, roomID)
		}
		if m.ID == "" {
			t.Fatalf("member %+v has empty row id", m)
		}
		if m.JoinedAt != now {
			t.Fatalf("member %+v joinedAt = %q, want %q", m, m.JoinedAt, now)
		}
		key := memberKey{m.Role, m.AgentID}
		if _, dup := gotMemberSet[key]; dup {
			t.Fatalf("duplicate member %+v", m)
		}
		gotMemberSet[key] = m.DisplayName
	}
	wantMemberSet := map[memberKey]string{}
	for _, w := range wantMemberList {
		wantMemberSet[memberKey{w.role, w.agentID}] = w.displayName
	}
	if !reflect.DeepEqual(gotMemberSet, wantMemberSet) {
		t.Fatalf("acceptance members = %+v, want %+v (boss + submitting leader + secretary if present; no other leader/niuma)", gotMemberSet, wantMemberSet)
	}

	// --- derived card projection (never persisted on the message row) ---
	wantCard := in.expectedCard(cardID, requirementID, reqBefore.Title, wantRound)
	decorated := f.env.app.DecorateMessage(ctx, msg)
	acceptanceRequireCard(t, "decorated acceptance card", decorated.Card, wantCard)
	pending, err := f.env.app.PendingCards(ctx, actorID)
	if err != nil {
		t.Fatalf("pending cards: %v", err)
	}
	var pendingCard *shared.Card
	for i := range pending {
		if pending[i].ID == cardID {
			pendingCard = &pending[i]
			break
		}
	}
	if pendingCard == nil {
		t.Fatalf("pending cards for %s missing new card %s: %+v", actorID, cardID, pending)
	}
	acceptanceRequireCard(t, "pending acceptance card", pendingCard, wantCard)

	// --- audit row ---
	var (
		auditActor, auditAction, auditTarget, auditDetail, auditCreatedAt string
		auditTrace, auditDelegatedBy, auditSourceRoom, auditSourceMessage string
		traceNull, delegatedNull, sourceRoomNull, sourceMessageNull       int
	)
	err = f.env.db.QueryRow(
		`SELECT actor_id, action, COALESCE(target, ''), detail, created_at,
		        COALESCE(trace_id, ''), COALESCE(delegated_by, ''),
		        COALESCE(source_room_id, ''), COALESCE(source_message_id, ''),
		        trace_id IS NULL, delegated_by IS NULL, source_room_id IS NULL, source_message_id IS NULL
		   FROM audit_log WHERE action = ? AND target = ?`,
		"acceptance.submit", cardID,
	).Scan(&auditActor, &auditAction, &auditTarget, &auditDetail, &auditCreatedAt,
		&auditTrace, &auditDelegatedBy, &auditSourceRoom, &auditSourceMessage,
		&traceNull, &delegatedNull, &sourceRoomNull, &sourceMessageNull)
	if err != nil {
		t.Fatalf("acceptance audit row query: %v", err)
	}
	if auditActor != actorID || auditAction != "acceptance.submit" || auditTarget != cardID {
		t.Fatalf("audit row = actor:%q action:%q target:%q, want %q/acceptance.submit/%q", auditActor, auditAction, auditTarget, actorID, cardID)
	}
	acceptanceRequireTimestamp(t, "audit.createdAt", auditCreatedAt)
	if traceNull != 1 || auditTrace != "" {
		t.Fatalf("audit trace_id = %q null=%d, want NULL", auditTrace, traceNull)
	}
	if delegatedNull != 1 || auditDelegatedBy != "" {
		t.Fatalf("audit delegated_by = %q null=%d, want NULL (leader actor)", auditDelegatedBy, delegatedNull)
	}
	if sourceRoomNull != 0 || auditSourceRoom != roomID {
		t.Fatalf("audit source_room_id = %q null=%d, want %q (non-NULL)", auditSourceRoom, sourceRoomNull, roomID)
	}
	if sourceMessageNull != 0 || auditSourceMessage != cardID {
		t.Fatalf("audit source_message_id = %q null=%d, want %q (non-NULL)", auditSourceMessage, sourceMessageNull, cardID)
	}
	var auditDetailMap map[string]any
	if err := json.Unmarshal([]byte(auditDetail), &auditDetailMap); err != nil {
		t.Fatalf("audit detail = %q: %v", auditDetail, err)
	}
	wantAuditDetail := map[string]any{
		"requirementId": requirementID,
		"roomId":        roomID,
		"round":         float64(wantRound),
	}
	if !reflect.DeepEqual(auditDetailMap, wantAuditDetail) {
		t.Fatalf("audit detail = %#v, want %#v", auditDetailMap, wantAuditDetail)
	}

	// --- SSE events: exactly room.updated, then message.created ---
	evs := acceptanceEventsSince(t, f, eventsBefore)
	if len(evs) != 2 {
		t.Fatalf("acceptance_submit published %d events, want exactly 2: %s", len(evs), acceptanceEventTypes(evs))
	}
	if evs[0].ID != eventsBefore+1 || evs[1].ID != eventsBefore+2 {
		t.Fatalf("event ids = %d,%d, want %d,%d (contiguous publish order)", evs[0].ID, evs[1].ID, eventsBefore+1, eventsBefore+2)
	}
	if evs[0].Type != "room.updated" || evs[1].Type != "message.created" {
		t.Fatalf("event order = [%s, %s], want [room.updated, message.created]", evs[0].Type, evs[1].Type)
	}
	if got := f.env.app.Bus().LastID(); got != eventsBefore+2 {
		t.Fatalf("bus LastID = %d, want %d", got, eventsBefore+2)
	}
	var roomPayload map[string]json.RawMessage
	if err := json.Unmarshal(evs[0].Data, &roomPayload); err != nil {
		t.Fatalf("decode room.updated payload: %v", err)
	}
	if len(roomPayload) != 1 || roomPayload["room"] == nil {
		t.Fatalf("room.updated payload keys = %v, want only room", acceptanceSortedRawKeys(roomPayload))
	}
	var evRoom shared.Room
	if err := json.Unmarshal(roomPayload["room"], &evRoom); err != nil {
		t.Fatalf("decode room.updated room: %v", err)
	}
	if !reflect.DeepEqual(evRoom, wantRoom) {
		t.Fatalf("room.updated room = %+v, want %+v", evRoom, wantRoom)
	}
	var msgPayload map[string]json.RawMessage
	if err := json.Unmarshal(evs[1].Data, &msgPayload); err != nil {
		t.Fatalf("decode message.created payload: %v", err)
	}
	if len(msgPayload) != 2 || msgPayload["roomId"] == nil || msgPayload["message"] == nil {
		t.Fatalf("message.created payload keys = %v, want exactly roomId+message", acceptanceSortedRawKeys(msgPayload))
	}
	var evRoomID string
	if err := json.Unmarshal(msgPayload["roomId"], &evRoomID); err != nil || evRoomID != roomID {
		t.Fatalf("message.created roomId = %q err=%v, want %q", evRoomID, err, roomID)
	}
	var evMsg shared.Message
	if err := json.Unmarshal(msgPayload["message"], &evMsg); err != nil {
		t.Fatalf("decode message.created message: %v", err)
	}
	if evMsg.RoomID != roomID || evMsg.ID != cardID {
		t.Fatalf("message.created message id/room = %q/%q, want %q/%q", evMsg.ID, evMsg.RoomID, cardID, roomID)
	}
	acceptanceRequireMessageFields(t, "message.created message", evMsg, wantMsg, in.messageData(requirementID, wantRound))
	acceptanceRequireCard(t, "message.created card", evMsg.Card, wantCard)

	// --- Site, cursors, runtime sends ---
	// acceptance_submit does not move any site (M7 D3 §13.3); the raw table is
	// also covered by the DB snapshot above.
	acceptanceRequireSiteRooms(t, f, f.siteRooms)
	f.assertCursorsUnchanged(t, cursorsBefore)
	for _, principal := range f.principals() {
		cur, err := f.env.store.CursorGet(ctx, principal, rooms.RoomScope(roomID))
		if err != nil || cur != 0 {
			t.Fatalf("cursor for %s in new acceptance room = %d err=%v, want 0", principal, cur, err)
		}
	}
	f.assertNoRuntimeSends(t)

	return acceptanceSubmitted{
		roomID:      roomID,
		cardID:      cardID,
		round:       wantRound,
		card:        wantCard,
		requirement: reqAfter,
		acceptance:  acc,
	}
}

// ----- rejection verification -----

type acceptanceRejectionSpec struct {
	actorID     string
	args        map[string]any
	wantCode    string
	wantMessage string
	wantHint    string
}

// acceptanceSubmitExpectRejection drives one rejected acceptance_submit call and
// proves it left zero residual writes (every user table), zero events, unchanged
// cursors/sites, and no runtime deliveries.
func acceptanceSubmitExpectRejection(t *testing.T, f *acceptanceContractFixture, spec acceptanceRejectionSpec) *shared.Error {
	t.Helper()
	snapBefore := acceptanceSnapshotDB(t, f.env.db)
	eventsBefore := f.env.app.Bus().LastID()
	cursorsBefore := f.cursorSnapshot(t)
	if sites := f.captureSiteRooms(t); !reflect.DeepEqual(sites, f.siteRooms) {
		t.Fatalf("sites before rejection = %v, want fixture baseline %v", sites, f.siteRooms)
	}

	_, toolErr := f.env.callTool(spec.actorID, "acceptance_submit", spec.args)
	if toolErr == nil {
		t.Fatalf("acceptance_submit(actor=%s args=%v): want error %s, got success", spec.actorID, spec.args, spec.wantCode)
	}
	if toolErr.Code != spec.wantCode {
		t.Fatalf("acceptance_submit(actor=%s): error code = %q, want %q (error: %v)", spec.actorID, toolErr.Code, spec.wantCode, toolErr)
	}
	if toolErr.Message != spec.wantMessage {
		t.Fatalf("acceptance_submit(actor=%s): error message = %q, want %q", spec.actorID, toolErr.Message, spec.wantMessage)
	}
	if toolErr.Hint != spec.wantHint {
		t.Fatalf("acceptance_submit(actor=%s): error hint = %q, want %q", spec.actorID, toolErr.Hint, spec.wantHint)
	}

	acceptanceRequireNoDBChanges(t, snapBefore, acceptanceSnapshotDB(t, f.env.db))
	if evs := acceptanceEventsSince(t, f, eventsBefore); len(evs) != 0 {
		t.Fatalf("rejected acceptance_submit published events: %s", acceptanceEventTypes(evs))
	}
	if got := f.env.app.Bus().LastID(); got != eventsBefore {
		t.Fatalf("rejected acceptance_submit advanced bus LastID %d -> %d", eventsBefore, got)
	}
	f.assertCursorsUnchanged(t, cursorsBefore)
	acceptanceRequireSiteRooms(t, f, f.siteRooms)
	f.assertNoRuntimeSends(t)
	return toolErr
}

// ----- DB snapshot / diff helpers -----

type acceptanceDBRowSet map[string][]string

type acceptanceRowDiff struct {
	Added   []string
	Removed []string
}

func acceptanceSnapshotDB(t *testing.T, db *sqlite.DB) acceptanceDBRowSet {
	t.Helper()
	rows, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatalf("list sqlite tables: %v", err)
	}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			_ = rows.Close()
			t.Fatalf("scan sqlite table name: %v", err)
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		t.Fatalf("iterate sqlite tables: %v", err)
	}
	if err := rows.Close(); err != nil {
		t.Fatalf("close sqlite table list: %v", err)
	}

	out := make(acceptanceDBRowSet, len(names))
	for _, name := range names {
		out[name] = acceptanceDumpTable(t, db, name)
	}
	return out
}

// acceptanceDumpTable serializes every row of one table with column names and
// typed values so snapshot equality covers all user tables (no per-table
// allowlist that could silently miss a new side effect). Internal sqlite_*
// tables (sqlite_sequence, sqlite_stat*) are intentionally excluded.
func acceptanceDumpTable(t *testing.T, db *sqlite.DB, table string) []string {
	t.Helper()
	quoted := `"` + strings.ReplaceAll(table, `"`, `""`) + `"`
	rows, err := db.Query(`SELECT * FROM ` + quoted)
	if err != nil {
		t.Fatalf("select all from %s: %v", table, err)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatalf("columns of %s: %v", table, err)
	}
	out := []string{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatalf("scan %s: %v", table, err)
		}
		parts := make([]string, len(cols))
		for i, col := range cols {
			parts[i] = col + "=" + acceptanceCellString(vals[i])
		}
		out = append(out, strings.Join(parts, "|"))
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate %s: %v", table, err)
	}
	sort.Strings(out)
	return out
}

func acceptanceCellString(v any) string {
	switch x := v.(type) {
	case nil:
		return "<nil>"
	case int64:
		return "int:" + strconv.FormatInt(x, 10)
	case float64:
		return "float:" + strconv.FormatFloat(x, 'g', -1, 64)
	case bool:
		return "bool:" + strconv.FormatBool(x)
	case string:
		return "str:" + strconv.Quote(x)
	case []byte:
		return "bytes:" + strconv.Quote(string(x))
	default:
		return fmt.Sprintf("%T:%v", v, v)
	}
}

func acceptanceSnapshotChanges(before, after acceptanceDBRowSet) map[string]acceptanceRowDiff {
	names := map[string]bool{}
	for name := range before {
		names[name] = true
	}
	for name := range after {
		names[name] = true
	}
	out := map[string]acceptanceRowDiff{}
	for name := range names {
		counts := map[string]int{}
		for _, row := range before[name] {
			counts[row]--
		}
		for _, row := range after[name] {
			counts[row]++
		}
		var added, removed []string
		for row, n := range counts {
			for i := 0; i < n; i++ {
				added = append(added, row)
			}
			for i := 0; i < -n; i++ {
				removed = append(removed, row)
			}
		}
		if len(added) == 0 && len(removed) == 0 {
			continue
		}
		sort.Strings(added)
		sort.Strings(removed)
		out[name] = acceptanceRowDiff{Added: added, Removed: removed}
	}
	return out
}

func acceptanceChangeSummary(changes map[string]acceptanceRowDiff) string {
	names := make([]string, 0, len(changes))
	for name := range changes {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		d := changes[name]
		parts = append(parts, fmt.Sprintf("%s(+%d -%d)", name, len(d.Added), len(d.Removed)))
	}
	return strings.Join(parts, ", ")
}

func acceptanceFormatRowDiff(d acceptanceRowDiff) string {
	var b strings.Builder
	fmt.Fprintf(&b, "added=%v removed=%v", d.Added, d.Removed)
	return b.String()
}

func acceptanceRequireNoDBChanges(t *testing.T, before, after acceptanceDBRowSet) {
	t.Helper()
	changes := acceptanceSnapshotChanges(before, after)
	if len(changes) == 0 {
		return
	}
	names := make([]string, 0, len(changes))
	for name := range changes {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		t.Errorf("unexpected residual write in table %s: %s", name, acceptanceFormatRowDiff(changes[name]))
	}
	t.Fatalf("rejected/failed acceptance_submit wrote to %d table(s): %s", len(changes), acceptanceChangeSummary(changes))
}

// acceptanceRequireDBChanges asserts that exactly the wanted tables changed,
// with exactly the wanted added/removed row counts, and that every other user
// table is unchanged.
func acceptanceRequireDBChanges(t *testing.T, before, after acceptanceDBRowSet, want map[string][2]int) {
	t.Helper()
	changes := acceptanceSnapshotChanges(before, after)
	names := make([]string, 0, len(want))
	for name := range want {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		counts := want[name]
		got, ok := changes[name]
		if !ok {
			t.Errorf("table %s did not change, want +%d -%d rows", name, counts[0], counts[1])
			continue
		}
		if len(got.Added) != counts[0] || len(got.Removed) != counts[1] {
			t.Errorf("table %s changed +%d -%d rows, want +%d -%d: %s", name, len(got.Added), len(got.Removed), counts[0], counts[1], acceptanceFormatRowDiff(got))
		}
	}
	for name, got := range changes {
		if _, ok := want[name]; !ok {
			t.Errorf("unexpected write in table %s: %s", name, acceptanceFormatRowDiff(got))
		}
	}
	if t.Failed() {
		t.Fatalf("unexpected DB change set: %s (want only %s)", acceptanceChangeSummary(changes), acceptanceWantedSummary(want))
	}
}

func acceptanceWantedSummary(want map[string][2]int) string {
	names := make([]string, 0, len(want))
	for n := range want {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, n := range names {
		parts = append(parts, fmt.Sprintf("%s(+%d -%d)", n, want[n][0], want[n][1]))
	}
	return strings.Join(parts, ", ")
}

// ----- typed assertion helpers -----

func acceptanceRequireTimestamp(t *testing.T, field, value string) {
	t.Helper()
	if value == "" {
		t.Fatalf("%s is empty, want RFC3339 timestamp", field)
	}
	if _, err := time.Parse(time.RFC3339, value); err != nil {
		t.Fatalf("%s = %q is not RFC3339: %v", field, value, err)
	}
}

func acceptanceRequireCard(t *testing.T, label string, got *shared.Card, want shared.Card) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: card is nil, want %+v", label, want)
	}
	if got.Kind != want.Kind || got.ID != want.ID || got.Status != want.Status ||
		got.Title != want.Title || got.RequirementID != want.RequirementID ||
		got.Summary != want.Summary || got.HowVerified != want.HowVerified ||
		got.KnownLimits != want.KnownLimits || got.Branch != want.Branch || got.Round != want.Round {
		t.Fatalf("%s: card = %+v, want %+v", label, *got, want)
	}
	if len(got.Evidence) != len(want.Evidence) {
		t.Fatalf("%s: card evidence = %#v, want %#v", label, got.Evidence, want.Evidence)
	}
	for i := range want.Evidence {
		if got.Evidence[i] != want.Evidence[i] {
			t.Fatalf("%s: card evidence[%d] = %q, want %q (all: %#v vs %#v)", label, i, got.Evidence[i], want.Evidence[i], got.Evidence, want.Evidence)
		}
	}
	if got.Why != "" || got.Risk != "" || len(got.Options) != 0 || got.Text != "" ||
		got.MeetingID != "" || got.Agenda != "" || len(got.ParticipantIDs) != 0 || got.ProjectID != "" {
		t.Fatalf("%s: acceptance card carries unexpected non-acceptance fields: %+v", label, *got)
	}
}

// acceptanceRequireMessageFields checks the persisted/emitted Message fields
// (excluding Card, which is checked separately). Mentions must be an empty JSON
// array; Data must be exactly the seven acceptance payload keys.
func acceptanceRequireMessageFields(t *testing.T, label string, got shared.Message, want shared.Message, wantData map[string]any) {
	t.Helper()
	if got.ID != want.ID || got.RoomID != want.RoomID || got.ThreadRootID != "" ||
		got.Seq != want.Seq || got.AuthorID != want.AuthorID || got.AuthorKind != want.AuthorKind ||
		got.Text != want.Text || got.Kind != want.Kind || got.Reference != "" ||
		got.ClientMsgID != "" || got.CreatedAt != want.CreatedAt {
		t.Fatalf("%s: message = %+v, want id=%s room=%s seq=%d author=%s/%s kind=%s text=%q createdAt=%s",
			label, got, want.ID, want.RoomID, want.Seq, want.AuthorID, want.AuthorKind, want.Kind, want.Text, want.CreatedAt)
	}
	var mentions []string
	if err := json.Unmarshal(got.Mentions, &mentions); err != nil {
		t.Fatalf("%s: mentions %q is not a JSON array: %v", label, got.Mentions, err)
	}
	if len(mentions) != 0 {
		t.Fatalf("%s: mentions = %v, want empty array", label, mentions)
	}
	var data map[string]any
	if err := json.Unmarshal(got.Data, &data); err != nil {
		t.Fatalf("%s: data %q is not a JSON object: %v", label, got.Data, err)
	}
	if !reflect.DeepEqual(data, wantData) {
		t.Fatalf("%s: data = %#v, want %#v", label, data, wantData)
	}
}

// acceptanceRequireSiteRooms checks both the raw persisted row and the public
// CurrentSite projection: every principal must stay in the expected room.
func acceptanceRequireSiteRooms(t *testing.T, f *acceptanceContractFixture, want map[string]string) {
	t.Helper()
	for principal, wantRoom := range want {
		raw, found, err := f.env.store.GetSite(f.ctx, principal)
		if err != nil || !found {
			t.Fatalf("raw site %s: found=%v err=%v", principal, found, err)
		}
		if raw.CurrentRoomID != wantRoom {
			t.Fatalf("raw site %s = %s, want %s", principal, raw.CurrentRoomID, wantRoom)
		}
		visible, err := f.env.app.CurrentSite(f.ctx, principal)
		if err != nil {
			t.Fatalf("CurrentSite %s: %v", principal, err)
		}
		if visible.CurrentRoomID != wantRoom {
			t.Fatalf("CurrentSite %s = %s, want %s", principal, visible.CurrentRoomID, wantRoom)
		}
	}
}

func (f *acceptanceContractFixture) assertCursorsUnchanged(t *testing.T, before map[string]int64) {
	t.Helper()
	after := f.cursorSnapshot(t)
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("cursors changed: before=%v after=%v", before, after)
	}
}

func acceptanceEventsSince(t *testing.T, f *acceptanceContractFixture, afterID int64) []events.Event {
	t.Helper()
	replay, _, cancel := f.env.app.Bus().Subscribe(afterID, 64)
	defer cancel()
	return replay
}

func acceptanceEventTypes(evs []events.Event) string {
	types := make([]string, len(evs))
	for i, ev := range evs {
		types[i] = ev.Type
	}
	return "[" + strings.Join(types, ", ") + "]"
}

func acceptanceSortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func acceptanceSortedRawKeys(m map[string]json.RawMessage) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ----- injected transaction failures (rollback) -----

// acceptanceFaultStore wraps the real store and, while armed, hands the
// WithTx callback a Queries wrapper that fails one chosen write method with a
// plain error after recording every write attempt. The outer sqlite WithTx then
// rolls the whole transaction back.
type acceptanceFaultStore struct {
	ports.Store

	mu     sync.Mutex
	failAt string
	trace  []string
}

func (s *acceptanceFaultStore) arm(method string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failAt = method
	s.trace = nil
}

func (s *acceptanceFaultStore) disarm() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failAt = ""
}

func (s *acceptanceFaultStore) traceCopy() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.trace...)
}

func (s *acceptanceFaultStore) WithTx(ctx context.Context, fn func(ports.Queries) error) error {
	s.mu.Lock()
	failAt := s.failAt
	s.mu.Unlock()
	if failAt == "" {
		return s.Store.WithTx(ctx, fn)
	}
	return s.Store.WithTx(ctx, func(tx ports.Queries) error {
		return fn(&acceptanceFaultQueries{Queries: tx, faults: s, failAt: failAt})
	})
}

type acceptanceFaultQueries struct {
	ports.Queries
	faults *acceptanceFaultStore
	failAt string
}

func (q *acceptanceFaultQueries) record(method string) error {
	q.faults.mu.Lock()
	q.faults.trace = append(q.faults.trace, method)
	q.faults.mu.Unlock()
	if q.failAt == method {
		return errors.New("acceptance contract injected transaction failure at " + method)
	}
	return nil
}

func (q *acceptanceFaultQueries) GetAgentByRole(ctx context.Context, role string) (shared.Agent, bool, error) {
	if err := q.record("GetAgentByRole"); err != nil {
		return shared.Agent{}, false, err
	}
	return q.Queries.GetAgentByRole(ctx, role)
}

func (q *acceptanceFaultQueries) CreateRoom(ctx context.Context, room shared.Room, members []shared.RoomMember) error {
	if err := q.record("CreateRoom"); err != nil {
		return err
	}
	return q.Queries.CreateRoom(ctx, room, members)
}

func (q *acceptanceFaultQueries) InsertMessage(ctx context.Context, m shared.Message) error {
	if err := q.record("InsertMessage"); err != nil {
		return err
	}
	return q.Queries.InsertMessage(ctx, m)
}

func (q *acceptanceFaultQueries) InsertAcceptance(ctx context.Context, a shared.Acceptance) error {
	if err := q.record("InsertAcceptance"); err != nil {
		return err
	}
	return q.Queries.InsertAcceptance(ctx, a)
}

func (q *acceptanceFaultQueries) UpdateRequirement(ctx context.Context, r shared.Requirement) error {
	if err := q.record("UpdateRequirement"); err != nil {
		return err
	}
	return q.Queries.UpdateRequirement(ctx, r)
}

func (q *acceptanceFaultQueries) InsertAuditEntry(ctx context.Context, e shared.AuditEntry) error {
	if err := q.record("InsertAuditEntry"); err != nil {
		return err
	}
	return q.Queries.InsertAuditEntry(ctx, e)
}

func newAcceptanceFaultFixture(t *testing.T) (*acceptanceContractFixture, *acceptanceFaultStore) {
	t.Helper()
	var faults *acceptanceFaultStore
	env := newAppEnvOpts(t, func(d *Deps) {
		faults = &acceptanceFaultStore{Store: d.Store}
		d.Store = faults
	})
	if faults == nil {
		t.Fatal("fault store was not installed in Deps")
	}
	return acceptanceContractFixtureOn(t, env, true), faults
}

// ----- tests -----

// TestAcceptanceContractOwnedLeaderSuccess pins the full success contract for a
// leader submitting acceptance of its own requirement.
func TestAcceptanceContractOwnedLeaderSuccess(t *testing.T) {
	f := newAcceptanceContractFixture(t)
	in := acceptanceContractInput{
		branch:      "a1-acceptance-contract",
		summary:     "新增 A1 验收行为契约基线",
		howVerified: "go test ./internal/app -run TestAcceptanceContract -count=3 -v",
		evidence: []string{
			"cmd:go test ./internal/app -run TestAcceptanceContract -count=3 -v",
			"file:internal/app/acceptance_contract_test.go",
		},
		knownLimits: "仅临时 SQLite + fake runtime，不替代 E2E 或真实模型验收",
	}

	got := acceptanceSubmitAndVerifySuccess(t, f, f.leaderAID, f.reqOwnedID, in, 1, f.leaderAID)

	// The card projection is derived per author: only the submitting leader sees
	// this pending card; other leaders, the boss and the secretary see none.
	if cards := f.env.pendingCards(f.leaderAID); len(cards) != 1 || cards[0].ID != got.cardID || cards[0].Status != shared.CardPending {
		t.Fatalf("leader A pending cards = %+v, want only new pending card %s", cards, got.cardID)
	}
	for _, other := range []string{f.leaderBID, f.secretaryID, shared.BossMemberID} {
		if cards := f.env.pendingCards(other); len(cards) != 0 {
			t.Fatalf("pending cards for %s = %+v, want none (card authored by leader A)", other, cards)
		}
	}

	// Explicit final-state check of the acceptance lifecycle entry: the
	// requirement waits for the boss decision (`accepting`), site/cursors intact.
	req, found, err := f.env.store.GetRequirement(f.ctx, f.reqOwnedID)
	if err != nil || !found {
		t.Fatalf("final requirement read: found=%v err=%v", found, err)
	}
	if req.Status != shared.RequirementAccepting || req.AcceptanceRound != 1 || req.ClosedAt != "" || req.OwnerAgentID != f.leaderAID {
		t.Fatalf("final requirement = %+v, want accepting round=1 owner=leader A closedAt=\"\"", req)
	}
	acc, found, err := f.env.store.GetAcceptance(f.ctx, got.cardID)
	if err != nil || !found || acc.Status != shared.AcceptanceSubmitted || acc.LeaderID != f.leaderAID || acc.Round != 1 {
		t.Fatalf("final acceptance = %+v found=%v err=%v", acc, found, err)
	}
}

// TestAcceptanceContractMembersWithoutSecretary pins the member fallback when
// no secretary exists yet: boss + submitting leader only, and the boss/leader
// sites created by CreateLeader remain unchanged.
func TestAcceptanceContractMembersWithoutSecretary(t *testing.T) {
	f := acceptanceContractFixtureOn(t, newAppEnv(t), false)
	if f.secretaryID != "" || f.reqNoOwnerID != "" {
		t.Fatalf("fixture without secretary has secretaryID=%q reqNoOwnerID=%q", f.secretaryID, f.reqNoOwnerID)
	}
	got := acceptanceSubmitAndVerifySuccess(t, f, f.leaderAID, f.reqOwnedID, acceptanceContractInput{
		summary: "无 secretary 时的验收成员与 Site 契约",
	}, 1, f.leaderAID)
	members, err := f.env.store.RoomMembers(f.ctx, got.roomID)
	if err != nil || len(members) != 2 {
		t.Fatalf("acceptance members without secretary = %+v err=%v, want exactly boss+leader", members, err)
	}
}

// TestAcceptanceContractNoOwnerRequirement covers secretary-created requirements
// with no leader owner: any leader may submit acceptance (subtest 1), and the
// current behavior does not claim ownership on submit (subtest 2, the finding
// documented at the top of this file).
func TestAcceptanceContractNoOwnerRequirement(t *testing.T) {
	t.Run("AnyLeaderCanSubmit", func(t *testing.T) {
		f := newAcceptanceContractFixture(t)
		// Minimal args: only the two required fields. This also pins omitted
		// optional fields: branch/howVerified/knownLimits empty, evidence stays
		// JSON null in messages.data, while acceptances.evidence stores "[]".
		in := acceptanceContractInput{summary: "无主需求由 leader B 接手提交"}
		got := acceptanceSubmitAndVerifySuccess(t, f, f.leaderBID, f.reqNoOwnerID, in, 1, "")

		// Acceptance row records the submitting leader even though the
		// requirement row itself stays ownerless.
		if got.acceptance.LeaderID != f.leaderBID {
			t.Fatalf("acceptance leader = %q, want submitting leader B %q", got.acceptance.LeaderID, f.leaderBID)
		}
		if got.requirement.OwnerAgentID != "" {
			t.Fatalf("ownerless requirement gained owner %q on submit; current contract expects owner to stay empty", got.requirement.OwnerAgentID)
		}
		if got.acceptance.Evidence != "[]" {
			t.Fatalf("omitted evidence acceptance row = %q, want \"[]\"", got.acceptance.Evidence)
		}
		if cards := f.env.pendingCards(f.leaderBID); len(cards) != 1 || cards[0].ID != got.cardID {
			t.Fatalf("leader B pending cards = %+v, want only %s", cards, got.cardID)
		}
		if cards := f.env.pendingCards(f.leaderAID); len(cards) != 0 {
			t.Fatalf("leader A pending cards = %+v, want none", cards)
		}
	})

	// FINDING: pinning today's observable behavior, not endorsing it. See the
	// package-level note at the top of this file and the PR findings section.
	t.Run("FindingOwnerUnclaimedSoSecondLeaderCanSubmit", func(t *testing.T) {
		f := newAcceptanceContractFixture(t)

		first := acceptanceSubmitAndVerifySuccess(t, f, f.leaderBID, f.reqNoOwnerID, acceptanceContractInput{
			summary: "leader B 先提交无主需求验收",
		}, 1, "")
		if first.requirement.OwnerAgentID != "" {
			t.Fatalf("after first submit, requirement owner = %q, want still empty (current behavior)", first.requirement.OwnerAgentID)
		}

		// Because owner_agent_id stayed empty, the ownership guard does not fire
		// for leader A: a second acceptance round from a different leader is
		// currently accepted, producing a second open acceptance room/card.
		second := acceptanceSubmitAndVerifySuccess(t, f, f.leaderAID, f.reqNoOwnerID, acceptanceContractInput{
			summary: "leader A 随后也提交无主需求验收",
		}, 2, "")
		if second.roomID == first.roomID || second.cardID == first.cardID {
			t.Fatalf("second submit reused first room/card: first=%s/%s second=%s/%s", first.roomID, first.cardID, second.roomID, second.cardID)
		}
		if second.requirement.Status != shared.RequirementAccepting || second.requirement.AcceptanceRound != 2 || second.requirement.OwnerAgentID != "" {
			t.Fatalf("requirement after second leader submit = %+v, want accepting round=2 owner=\"\"", second.requirement)
		}
		// Each leader now owns one unresolved acceptance card; both rooms stay open.
		if cards := f.env.pendingCards(f.leaderBID); len(cards) != 1 || cards[0].ID != first.cardID || cards[0].Status != shared.CardPending {
			t.Fatalf("leader B pending cards = %+v, want only first pending card %s", cards, first.cardID)
		}
		if cards := f.env.pendingCards(f.leaderAID); len(cards) != 1 || cards[0].ID != second.cardID || cards[0].Status != shared.CardPending {
			t.Fatalf("leader A pending cards = %+v, want only second pending card %s", cards, second.cardID)
		}
		roomsForReq := 0
		allRooms, err := f.env.store.ListRooms(f.ctx)
		if err != nil {
			t.Fatalf("list rooms: %v", err)
		}
		for _, r := range allRooms {
			if r.Kind == shared.RoomAcceptance && r.RequirementID == f.reqNoOwnerID && r.Status == shared.RoomOpen {
				roomsForReq++
			}
		}
		if roomsForReq != 2 {
			t.Fatalf("open acceptance rooms for ownerless requirement = %d, want 2 (current behavior)", roomsForReq)
		}
	})
}

// TestAcceptanceContractOtherLeaderRejected pins the ownership guard: a
// requirement owned by leader A (leader-created or secretary-created with
// ownerAgentId) rejects leader B with FORBIDDEN and zero side effects. The
// explicitly named owner can still submit successfully.
func TestAcceptanceContractOtherLeaderRejected(t *testing.T) {
	f := newAcceptanceContractFixture(t)

	namedData, toolErr := f.env.callTool(f.secretaryID, "requirement_create", map[string]any{
		"projectId": f.projectID, "title": "秘书指定负责人契约", "ownerAgentId": f.leaderAID,
	})
	if toolErr != nil {
		t.Fatalf("fixture requirement_create (named owner): %v", toolErr)
	}
	namedID := namedData.(map[string]any)["id"].(string)
	namedReq, found, err := f.env.store.GetRequirement(f.ctx, namedID)
	if err != nil || !found || namedReq.OwnerAgentID != f.leaderAID || namedReq.Status != shared.RequirementOpen {
		t.Fatalf("fixture named-owner requirement = %+v found=%v err=%v", namedReq, found, err)
	}

	for _, tc := range []struct {
		name  string
		reqID string
	}{
		{"LeaderCreatedOwnedRequirement", f.reqOwnedID},
		{"SecretaryNamedOwnerRequirement", namedID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			acceptanceSubmitExpectRejection(t, f, acceptanceRejectionSpec{
				actorID:     f.leaderBID,
				args:        map[string]any{"requirementId": tc.reqID, "summary": "other leader attempt"},
				wantCode:    shared.CodeForbidden,
				wantMessage: "requirement belongs to another leader",
			})
		})
	}

	// Control: the named owner submits the named-owner requirement successfully;
	// the earlier rejected attempts left no state behind (round still 0 -> 1).
	acceptanceSubmitAndVerifySuccess(t, f, f.leaderAID, namedID, acceptanceContractInput{
		summary: "指定负责 leader 本人提交验收",
	}, 1, f.leaderAID)
}

// TestAcceptanceContractSecretaryRejected pins the leader-only tool rule for the
// secretary (TOOL_FORBIDDEN with the actionable room_say hint), for both an
// owned and an ownerless requirement, with zero side effects.
func TestAcceptanceContractSecretaryRejected(t *testing.T) {
	f := newAcceptanceContractFixture(t)
	for _, tc := range []struct {
		name  string
		reqID string
	}{
		{"OwnedRequirement", f.reqOwnedID},
		{"OwnerlessRequirement", f.reqNoOwnerID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			acceptanceSubmitExpectRejection(t, f, acceptanceRejectionSpec{
				actorID:     f.secretaryID,
				args:        map[string]any{"requirementId": tc.reqID, "summary": "secretary attempt"},
				wantCode:    shared.CodeToolForbidden,
				wantMessage: "acceptance_submit is only allowed for leaders",
				wantHint:    "the requirement's leader submits acceptance; the secretary can relay the boss's decision via room_say kind=decision",
			})
		})
	}
}

// TestAcceptanceContractNiumaRejected pins that a niuma (team worker) gets
// TOOL_FORBIDDEN without the secretary hint and with zero side effects.
func TestAcceptanceContractNiumaRejected(t *testing.T) {
	f := newAcceptanceContractFixture(t)
	now := nowString()
	niumaID := "niuma_acceptance_contract"
	if err := f.env.store.CreateAgent(f.ctx, shared.Agent{
		ID: niumaID, Role: shared.RoleNiuma, Name: "验收契约 Niuma", LeaderID: f.leaderAID,
		Status: shared.AgentCreated, Runtime: shared.RuntimeFake, CreatedAt: now, UpdatedAt: now,
	}, "{}"); err != nil {
		t.Fatalf("fixture niuma create: %v", err)
	}

	acceptanceSubmitExpectRejection(t, f, acceptanceRejectionSpec{
		actorID:     niumaID,
		args:        map[string]any{"requirementId": f.reqOwnedID, "summary": "niuma attempt"},
		wantCode:    shared.CodeToolForbidden,
		wantMessage: "acceptance_submit is only allowed for leaders",
	})
}

// TestAcceptanceContractClosedRequirementRejected pins the terminal-state guard
// for every status treated as closed by work.RequirementClosed: accepted,
// closed and cancelled. The rejected call must not alter the closed requirement
// or any other table/event/site/cursor.
func TestAcceptanceContractClosedRequirementRejected(t *testing.T) {
	for _, status := range []string{
		shared.RequirementAccepted,
		shared.RequirementClosed,
		shared.RequirementCancelled,
	} {
		status := status
		t.Run(status, func(t *testing.T) {
			f := newAcceptanceContractFixture(t)
			// Place the requirement in the terminal state directly (fixture-only,
			// like sites_test/cards_test fixtures) so this contract test isolates
			// the acceptance_submit guard from the boss decision flow.
			now := nowString()
			if err := f.env.store.SetRequirementStatus(f.ctx, f.reqOwnedID, status, now, now); err != nil {
				t.Fatalf("fixture set requirement status %s: %v", status, err)
			}
			closedReq, found, err := f.env.store.GetRequirement(f.ctx, f.reqOwnedID)
			if err != nil || !found || closedReq.Status != status || closedReq.ClosedAt == "" || closedReq.OwnerAgentID != f.leaderAID {
				t.Fatalf("fixture closed requirement = %+v found=%v err=%v", closedReq, found, err)
			}

			acceptanceSubmitExpectRejection(t, f, acceptanceRejectionSpec{
				actorID:     f.leaderAID,
				args:        map[string]any{"requirementId": f.reqOwnedID, "summary": "closed requirement attempt"},
				wantCode:    shared.CodeConflict,
				wantMessage: "requirement is already closed or accepted",
			})

			after, found, err := f.env.store.GetRequirement(f.ctx, f.reqOwnedID)
			if err != nil || !found {
				t.Fatalf("closed requirement after rejection: found=%v err=%v", found, err)
			}
			if !reflect.DeepEqual(after, closedReq) {
				t.Fatalf("closed requirement changed after rejected submit: before=%+v after=%+v", closedReq, after)
			}
			if cards := f.env.pendingCards(f.leaderAID); len(cards) != 0 {
				t.Fatalf("rejected closed-requirement submit created pending cards: %+v", cards)
			}
		})
	}
}

// TestAcceptanceContractValidationRejected pins argument/identity validation
// errors before any transaction: exact code+message, zero writes and zero events.
func TestAcceptanceContractValidationRejected(t *testing.T) {
	f := newAcceptanceContractFixture(t)
	cases := []struct {
		name string
		spec acceptanceRejectionSpec
	}{
		{
			name: "MissingRequirementId",
			spec: acceptanceRejectionSpec{
				actorID: f.leaderAID, args: map[string]any{"summary": "x"},
				wantCode: shared.CodeBadArg, wantMessage: "requirementId is required",
			},
		},
		{
			name: "BlankRequirementId",
			spec: acceptanceRejectionSpec{
				actorID: f.leaderAID, args: map[string]any{"requirementId": " \t ", "summary": "x"},
				wantCode: shared.CodeBadArg, wantMessage: "requirementId is required",
			},
		},
		{
			name: "MissingSummary",
			spec: acceptanceRejectionSpec{
				actorID: f.leaderAID, args: map[string]any{"requirementId": f.reqOwnedID},
				wantCode: shared.CodeBadArg, wantMessage: "summary is required",
			},
		},
		{
			name: "BlankSummary",
			spec: acceptanceRejectionSpec{
				actorID: f.leaderAID, args: map[string]any{"requirementId": f.reqOwnedID, "summary": " \n\t "},
				wantCode: shared.CodeBadArg, wantMessage: "summary is required",
			},
		},
		{
			name: "UnknownRequirement",
			spec: acceptanceRejectionSpec{
				actorID: f.leaderAID, args: map[string]any{"requirementId": "req_missing_acceptance_contract", "summary": "x"},
				wantCode: shared.CodeNotFound, wantMessage: "requirement not found",
			},
		},
		{
			name: "UnknownAgent",
			spec: acceptanceRejectionSpec{
				actorID: "ag_missing_acceptance_contract", args: map[string]any{"requirementId": f.reqOwnedID, "summary": "x"},
				wantCode: shared.CodeUnauthorized, wantMessage: "agent not found for token",
			},
		},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			acceptanceSubmitExpectRejection(t, f, tc.spec)
		})
	}
}

// TestAcceptanceContractResubmissionAdvancesRound pins CR-004 / current
// multi-round behavior: while a previous acceptance is pending (requirement
// `accepting`), the owner may submit again; a new room + card are created with
// the next round, both cards stay pending, and prior acceptance/room rows remain.
func TestAcceptanceContractResubmissionAdvancesRound(t *testing.T) {
	f := newAcceptanceContractFixture(t)

	first := acceptanceSubmitAndVerifySuccess(t, f, f.leaderAID, f.reqOwnedID, acceptanceContractInput{
		branch:      "a1-acceptance-contract",
		summary:     "第一轮验收提交",
		howVerified: "go test ./internal/app -run TestAcceptanceContract",
		evidence:    []string{"cmd:first-round"},
	}, 1, f.leaderAID)
	if cards := f.env.pendingCards(f.leaderAID); len(cards) != 1 || cards[0].ID != first.cardID {
		t.Fatalf("pending cards after round 1 = %+v, want only %s", cards, first.cardID)
	}

	second := acceptanceSubmitAndVerifySuccess(t, f, f.leaderAID, f.reqOwnedID, acceptanceContractInput{
		summary:  "第二轮验收提交（补充证据）",
		evidence: []string{"cmd:second-round", "commit:def5678"},
	}, 2, f.leaderAID)
	if second.roomID == first.roomID || second.cardID == first.cardID {
		t.Fatalf("second round reused first room/card: first=%s/%s second=%s/%s", first.roomID, first.cardID, second.roomID, second.cardID)
	}

	// Both unresolved cards coexist for the submitting leader (CR-004).
	cards := f.env.pendingCards(f.leaderAID)
	if len(cards) != 2 {
		t.Fatalf("pending cards after round 2 = %+v, want 2", cards)
	}
	byID := map[string]shared.Card{}
	for _, c := range cards {
		byID[c.ID] = c
	}
	if c, ok := byID[first.cardID]; !ok || c.Status != shared.CardPending || c.Round != 1 {
		t.Fatalf("pending first card = %+v ok=%v, want pending round 1", c, ok)
	}
	if c, ok := byID[second.cardID]; !ok || c.Status != shared.CardPending || c.Round != 2 {
		t.Fatalf("pending second card = %+v ok=%v, want pending round 2", c, ok)
	}

	// Prior acceptance/room rows remain untouched (open, submitted) and the
	// requirement records round 2; DB change checks in the helper already proved
	// no other table changed and both rounds produced exactly one row each.
	firstRoom, found, err := f.env.store.GetRoom(f.ctx, first.roomID)
	if err != nil || !found || firstRoom.Status != shared.RoomOpen {
		t.Fatalf("first acceptance room after resubmission = %+v found=%v err=%v, want open", firstRoom, found, err)
	}
	firstAcc, found, err := f.env.store.GetAcceptance(f.ctx, first.cardID)
	if err != nil || !found || firstAcc.Status != shared.AcceptanceSubmitted || firstAcc.Round != 1 {
		t.Fatalf("first acceptance after resubmission = %+v found=%v err=%v, want submitted round 1", firstAcc, found, err)
	}
	secondAcc, found, err := f.env.store.GetAcceptance(f.ctx, second.cardID)
	if err != nil || !found || secondAcc.Status != shared.AcceptanceSubmitted || secondAcc.Round != 2 {
		t.Fatalf("second acceptance = %+v found=%v err=%v, want submitted round 2", secondAcc, found, err)
	}
	req, found, err := f.env.store.GetRequirement(f.ctx, f.reqOwnedID)
	if err != nil || !found || req.Status != shared.RequirementAccepting || req.AcceptanceRound != 2 {
		t.Fatalf("requirement after resubmission = %+v found=%v err=%v, want accepting round 2", req, found, err)
	}
}

// TestAcceptanceContractTransactionFailureRollsBack injects a plain write error
// at each stage of the acceptance transaction (acceptance row, requirement
// update, audit row) and proves:
//   - the error surfaces as INTERNAL through the tool entry;
//   - the write trace shows earlier writes ran inside the transaction before the
//     injected failure (so rollback, not "never wrote", is what protects data);
//   - every user table is unchanged, no success events/sends occurred, and the
//     requirement still round 0/open;
//   - a retry after rollback succeeds cleanly as round 1.
func TestAcceptanceContractTransactionFailureRollsBack(t *testing.T) {
	stages := []struct {
		name      string
		failAt    string
		wantTrace []string
	}{
		{
			name:      "InsertAcceptance",
			failAt:    "InsertAcceptance",
			wantTrace: []string{"GetAgentByRole", "CreateRoom", "InsertMessage", "InsertAcceptance"},
		},
		{
			name:      "UpdateRequirement",
			failAt:    "UpdateRequirement",
			wantTrace: []string{"GetAgentByRole", "CreateRoom", "InsertMessage", "InsertAcceptance", "UpdateRequirement"},
		},
		{
			name:      "InsertAuditEntry",
			failAt:    "InsertAuditEntry",
			wantTrace: []string{"GetAgentByRole", "CreateRoom", "InsertMessage", "InsertAcceptance", "UpdateRequirement", "InsertAuditEntry"},
		},
	}
	for _, stage := range stages {
		stage := stage
		t.Run(stage.name, func(t *testing.T) {
			f, faults := newAcceptanceFaultFixture(t)
			in := acceptanceContractInput{
				branch:      "a1-acceptance-contract",
				summary:     "事务失败回滚契约",
				howVerified: "injected failure at " + stage.failAt,
				evidence:    []string{"cmd:rollback-contract"},
			}
			reqBefore, found, err := f.env.store.GetRequirement(f.ctx, f.reqOwnedID)
			if err != nil || !found || reqBefore.Status != shared.RequirementOpen || reqBefore.AcceptanceRound != 0 {
				t.Fatalf("pre-failure requirement = %+v found=%v err=%v", reqBefore, found, err)
			}

			snapBefore := acceptanceSnapshotDB(t, f.env.db)
			eventsBefore := f.env.app.Bus().LastID()
			cursorsBefore := f.cursorSnapshot(t)

			faults.arm(stage.failAt)
			_, toolErr := f.env.callTool(f.leaderAID, "acceptance_submit", in.args(f.reqOwnedID))
			faults.disarm()

			if toolErr == nil {
				t.Fatalf("acceptance_submit with injected %s failure returned success", stage.failAt)
			}
			if toolErr.Code != shared.CodeInternal {
				t.Fatalf("injected failure error code = %q, want %q (error: %v)", toolErr.Code, shared.CodeInternal, toolErr)
			}
			if toolErr.Message == "" {
				t.Fatal("injected failure INTERNAL error has empty message")
			}
			t.Logf("injected %s -> tool error %s: %s", stage.failAt, toolErr.Code, toolErr.Message)

			// The earlier writes really executed inside the tx before the failure.
			if got := faults.traceCopy(); !reflect.DeepEqual(got, stage.wantTrace) {
				t.Fatalf("tx write trace = %v, want %v (proves earlier writes ran before the injected failure)", got, stage.wantTrace)
			}

			// No success events / no bus advance.
			if got := f.env.app.Bus().LastID(); got != eventsBefore {
				t.Fatalf("failed tx advanced bus LastID %d -> %d", eventsBefore, got)
			}
			if evs := acceptanceEventsSince(t, f, eventsBefore); len(evs) != 0 {
				t.Fatalf("failed tx published events: %s", acceptanceEventTypes(evs))
			}

			// Full rollback: no residual rows in any user table.
			acceptanceRequireNoDBChanges(t, snapBefore, acceptanceSnapshotDB(t, f.env.db))

			reqAfter, found, err := f.env.store.GetRequirement(f.ctx, f.reqOwnedID)
			if err != nil || !found || !reflect.DeepEqual(reqAfter, reqBefore) {
				t.Fatalf("requirement after rolled-back tx = %+v found=%v err=%v, want unchanged %+v", reqAfter, found, err, reqBefore)
			}
			if cards := f.env.pendingCards(f.leaderAID); len(cards) != 0 {
				t.Fatalf("rolled-back tx left pending cards: %+v", cards)
			}
			f.assertCursorsUnchanged(t, cursorsBefore)
			acceptanceRequireSiteRooms(t, f, f.siteRooms)
			f.assertNoRuntimeSends(t)

			// The env remains usable: retry after rollback succeeds as round 1,
			// so neither the requirement round nor DB/id state was poisoned.
			acceptanceSubmitAndVerifySuccess(t, f, f.leaderAID, f.reqOwnedID, in, 1, f.leaderAID)
		})
	}
}
