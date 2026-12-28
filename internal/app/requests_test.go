package app

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/boards"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

// newQuietM7Env builds the standard m7 test environment WITHOUT starting the
// app background loops, so pending-projection cache tests can observe exact
// rebuild counts without unrelated async writes advancing the store version.
func newQuietM7Env(t *testing.T) *m7Env {
	t.Helper()
	dir := t.TempDir()
	if err := config.WriteDefault(filepath.Join(dir, "config.toml")); err != nil {
		t.Fatalf("write config: %v", err)
	}
	db, err := sqlite.Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	store := db.NewStore()
	rt := &m7FakeRuntime{events: make(chan runtime.Event, 128)}
	a := New(Deps{
		Store: store, Runtime: rt, DataDir: dir, Version: "test",
		MCPURL:    "http://127.0.0.1:4517/mcp",
		Knowledge: files.NewKnowledgeWriter(dir), Boards: boards.New(dir),
		MCPQPS: 100000,
	})
	t.Cleanup(func() { _ = db.Close() })
	return &m7Env{t: t, ctx: context.Background(), app: a, store: store, db: db, rt: rt, dir: dir}
}

func newQuietWorkDecisionEnv(t *testing.T) *workDecisionEnv {
	t.Helper()
	e := newQuietM7Env(t)
	f := &workDecisionEnv{t: t, ctx: e.ctx, e: e}
	f.leader, f.leaderRoom = e.createLeader("Leader")
	f.niuma, f.office = e.createNiuma(f.leader, "阿牛")
	f.cosID, _ = e.seedCoS()
	f.p1 = f.seedProject("Project One").ID
	return f
}

func insertStoredRequestMsg(t *testing.T, e *m7Env, roomID, authorID, authorKind, msgID, createdAt string, req shared.RequestContent) shared.Message {
	t.Helper()
	if createdAt == "" {
		createdAt = "2026-01-02T00:00:00Z"
	}
	msg := shared.Message{
		ID: msgID, RoomID: roomID, Seq: t5Latest(t, e, roomID) + 1,
		AuthorID: authorID, AuthorKind: authorKind,
		Content: shared.Content{shared.RequestPart(req)},
		Kind:    shared.MessageText,
		Data:    json.RawMessage("{}"), Mentions: json.RawMessage("[]"),
		CreatedAt: createdAt,
	}
	if err := e.store.InsertMessage(e.ctx, msg); err != nil {
		t.Fatalf("insert request message %s: %v", msgID, err)
	}
	return msg
}

func pendingCacheBuilds(a *App) int {
	a.requests.pendingMu.Lock()
	defer a.requests.pendingMu.Unlock()
	return a.requests.pendingBuilds
}

func assertPendingSnapshotMatchesUncached(t *testing.T, a *App, ctx context.Context, q ports.Queries, got pendingRequestSnapshot) {
	t.Helper()
	want, err := a.requests.computePendingSnapshot(ctx, q)
	if err != nil {
		t.Fatalf("computePendingSnapshot: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cached snapshot differs from uncached computation:\n got=%+v\nwant=%+v", got, want)
	}
}

func pendingFixture(t *testing.T) (*workDecisionEnv, shared.Issue, shared.Message) {
	t.Helper()
	f := newQuietWorkDecisionEnv(t)
	issue := f.seedIssue(f.p1, f.leader, "cache issue", nil)
	msg := insertStoredRequestMsg(t, f.e, f.leaderRoom, f.leader, shared.RoleLeader, id.New("msg"), "2026-01-02T00:00:00Z",
		shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "请批", IssueIDs: []string{issue.ID}})
	return f, issue, msg
}

func TestRequestsKindRecipientRules(t *testing.T) {
	f := newQuietWorkDecisionEnv(t)
	leaderRoom, found, err := f.e.store.GetRoom(f.ctx, f.leaderRoom)
	if err != nil || !found {
		t.Fatalf("get leader room: found=%v err=%v", found, err)
	}
	officeRoom, found, err := f.e.store.GetRoom(f.ctx, f.office)
	if err != nil || !found {
		t.Fatalf("get office room: found=%v err=%v", found, err)
	}
	officeWithCos := f.e.createSharedRoomKind(t, shared.RoomOffice, "office with cos", f.leader, f.cosID)
	leaderNoCos := id.New("room")
	now := nowString()
	if err := f.e.store.CreateRoom(f.e.ctx, shared.Room{ID: leaderNoCos, Kind: shared.RoomLeader, Title: "no cos", Status: shared.RoomOpen, CreatedAt: now}, []shared.RoomMember{
		{ID: id.New("mbr"), RoomID: leaderNoCos, AgentID: f.leader, Role: shared.RoleLeader, DisplayName: "Leader", JoinedAt: now},
	}); err != nil {
		t.Fatalf("create leader room without cos: %v", err)
	}

	cases := []struct {
		name         string
		roomID       string
		roomValid    bool
		authorID     string
		kind         string
		wantOK       bool
		wantReason   string
		wantRecipID  string
		wantRecipNam string
	}{
		{name: "handback niuma in office resolves leader", roomID: f.office, authorID: f.niuma, kind: shared.RequestKindHandback, wantOK: true, wantRecipID: f.leader, wantRecipNam: "Leader"},
		{name: "handback in leader room rejected", roomID: f.leaderRoom, authorID: f.niuma, kind: shared.RequestKindHandback, wantReason: "invalid_request_room"},
		{name: "handback unknown author", roomID: f.office, authorID: "ag_missing", kind: shared.RequestKindHandback, wantReason: "recipient_not_found"},
		{name: "final_rollup leader room resolves cos", roomID: f.leaderRoom, authorID: f.leader, kind: shared.RequestKindFinalRollup, wantOK: true, wantRecipID: f.cosID, wantRecipNam: "CoS"},
		{name: "final_rollup wrong room kind", roomID: officeWithCos, authorID: f.leader, kind: shared.RequestKindFinalRollup, wantReason: "invalid_request_room"},
		{name: "final_rollup recipient not member", roomID: leaderNoCos, authorID: f.leader, kind: shared.RequestKindFinalRollup, wantReason: "recipient_not_member"},
		{name: "proposal leader room resolves cos", roomID: f.leaderRoom, authorID: f.leader, kind: shared.RequestKindProposal, wantOK: true, wantRecipID: f.cosID},
		{name: "proposal wrong room kind", roomID: f.office, authorID: f.leader, kind: shared.RequestKindProposal, wantReason: "recipient_not_member"},
		{name: "unknown kind rejected", roomID: f.leaderRoom, authorID: f.leader, kind: "bogus", wantReason: "invalid_request_kind"},
		{name: "missing room rejected", roomID: "room_missing", authorID: f.leader, kind: shared.RequestKindFinalRollup, wantReason: "invalid_request_room"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recip, ok, reason, err := f.e.app.requests.recipientForKind(f.ctx, f.e.store, tc.roomID, tc.authorID, tc.kind)
			if err != nil {
				t.Fatalf("recipientForKind: %v", err)
			}
			if ok != tc.wantOK || reason != tc.wantReason {
				t.Fatalf("ok=%v reason=%q, want ok=%v reason=%q", ok, reason, tc.wantOK, tc.wantReason)
			}
			if tc.wantOK && (recip.ID != tc.wantRecipID || (tc.wantRecipNam != "" && recip.Name != tc.wantRecipNam)) {
				t.Fatalf("recipient=%+v, want id=%s name=%s", recip, tc.wantRecipID, tc.wantRecipNam)
			}
		})
	}
	_ = leaderRoom
	_ = officeRoom

	t.Run("no cos agent resolves recipient_not_found", func(t *testing.T) {
		e := newQuietM7Env(t)
		leader, roomID := e.createLeader("Leader")
		f2 := &workDecisionEnv{t: t, ctx: e.ctx, e: e, leader: leader, leaderRoom: roomID}
		f2.p1 = f2.seedProject("No CoS").ID
		_, ok, reason, err := e.app.requests.recipientForKind(e.ctx, e.store, roomID, leader, shared.RequestKindFinalRollup)
		if err != nil || ok || reason != "recipient_not_found" {
			t.Fatalf("no-cos recipient: ok=%v reason=%q err=%v", ok, reason, err)
		}
	})
}

func TestRequestsPureHelpers(t *testing.T) {
	scope := requestTargetScope{
		issueIDs: map[string]bool{"iss_a": true, "iss_b": true},
		taskIDs:  map[string]bool{"tsk_a": true},
	}
	scopeCases := []struct {
		name string
		req  shared.RequestContent
		want bool
	}{
		{"handback matching task", shared.RequestContent{Kind: shared.RequestKindHandback, TaskID: "tsk_a"}, true},
		{"handback trimmed task", shared.RequestContent{Kind: shared.RequestKindHandback, TaskID: " tsk_a "}, true},
		{"handback other task", shared.RequestContent{Kind: shared.RequestKindHandback, TaskID: "tsk_b"}, false},
		{"final_rollup matching issue", shared.RequestContent{Kind: shared.RequestKindFinalRollup, IssueIDs: []string{"iss_x", "iss_b"}}, true},
		{"final_rollup other issue", shared.RequestContent{Kind: shared.RequestKindFinalRollup, IssueIDs: []string{"iss_x"}}, false},
		{"proposal is project-level", shared.RequestContent{Kind: shared.RequestKindProposal}, false},
		{"unknown kind never matches", shared.RequestContent{Kind: "other", TaskID: "tsk_a"}, false},
	}
	for _, tc := range scopeCases {
		t.Run("scope/"+tc.name, func(t *testing.T) {
			if got := requestMatchesTargetScope(tc.req, scope); got != tc.want {
				t.Fatalf("matches=%v want %v", got, tc.want)
			}
		})
	}

	reasonCases := []struct{ reason, want string }{
		{"recipient_not_member", "request recipient is not a member of this room"},
		{"invalid_request_room", "request kind is not allowed in this room type"},
		{"recipient_not_found", "request has no resolvable recipient in this room"},
		{"anything", "request has no resolvable recipient in this room"},
	}
	for _, tc := range reasonCases {
		if got := requestRecipientFailureMessage(tc.reason); got != tc.want {
			t.Fatalf("message(%q)=%q want %q", tc.reason, got, tc.want)
		}
	}

	clientCases := []struct{ raw, want string }{
		{"", ""},
		{"boss:abc#1", "abc"},
		{"ag-1:my key#12", "my key"},
		{"no-separator", "no-separator"},
		{"boss:abc#x", "abc#x"},
	}
	for _, tc := range clientCases {
		if got := unscopeStoredClientMsgID(tc.raw); got != tc.want {
			t.Fatalf("unscope(%q)=%q want %q", tc.raw, got, tc.want)
		}
	}

	if !requestResultEmpty(shared.RequestResult{}) || !requestResultEmpty(shared.RequestResult{Label: "  ", URL: "\t"}) {
		t.Fatalf("requestResultEmpty misclassifies blank result")
	}
	if requestResultEmpty(shared.RequestResult{RefID: "x"}) {
		t.Fatalf("requestResultEmpty misclassifies non-empty result")
	}
	clean := requestResultClean(shared.RequestResult{Label: " a ", RefID: " b ", URL: " c "})
	if clean.Label != "a" || clean.RefID != "b" || clean.URL != "c" {
		t.Fatalf("requestResultClean=%+v", clean)
	}

	content := shared.Content{shared.TextPart("x"), shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindProposal, Body: "b", URL: "u"})}
	if !contentHasRequestParts(content) || contentHasDecisionParts(content) {
		t.Fatalf("content part detection wrong")
	}
	req, ok := firstRequestPart(content)
	if !ok || req.Kind != shared.RequestKindProposal || req.Body != "b" {
		t.Fatalf("firstRequestPart=%+v ok=%v", req, ok)
	}
	if _, ok := firstRequestPart(shared.Content{shared.TextPart("only text")}); ok {
		t.Fatalf("firstRequestPart found a request in text-only content")
	}
	if !contentHasDecisionParts(shared.Content{shared.DecisionPart(shared.DecisionContent{Request: "msg"})}) {
		t.Fatalf("decision part not detected")
	}
}

func TestRequestsSendValidation(t *testing.T) {
	f := newQuietWorkDecisionEnv(t)
	otherNuma, _ := f.e.createNiuma(f.leader, "阿花")
	p2 := f.seedProject("Project Two").ID
	issue := f.seedIssue(f.p1, f.leader, "valid issue", nil)
	otherOwnerIssue := f.seedIssue(f.p1, otherNuma, "foreign issue", nil)
	otherProjectIssue := f.seedIssue(p2, f.leader, "other project", nil)
	doneIssue := f.seedIssue(f.p1, f.leader, "done issue", func(i *shared.Issue) {
		i.Status = shared.IssueAccepted
		i.ClosedAt = "2026-01-01T00:00:00Z"
	})
	task := f.seedTask(issue.ID, f.niuma, "valid task", nil)
	foreignTask := f.seedTask(issue.ID, otherNuma, "foreign task", nil)
	doneTask := f.seedTask(issue.ID, f.niuma, "done task", func(task *shared.Task) { task.Status = shared.TaskDone })

	leaderRoom, _, _ := f.e.store.GetRoom(f.ctx, f.leaderRoom)
	officeRoom, _, _ := f.e.store.GetRoom(f.ctx, f.office)

	type batchCase struct {
		name       string
		actor      actorInfo
		room       shared.Room
		parts      []shared.ContentPart
		wantCode   string
		wantReason string
		wantPart   int
	}
	cases := []batchCase{
		{
			name: "valid handback", actor: actorInfo{ID: f.niuma, Role: shared.RoleNiuma}, room: officeRoom,
			parts: []shared.ContentPart{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindHandback, Body: "b", TaskID: task.ID})},
		},
		{
			name: "handback missing taskId", actor: actorInfo{ID: f.niuma, Role: shared.RoleNiuma}, room: officeRoom,
			parts:    []shared.ContentPart{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindHandback, Body: "b"})},
			wantCode: shared.CodeBadArg,
		},
		{
			name: "handback foreign task", actor: actorInfo{ID: f.niuma, Role: shared.RoleNiuma}, room: officeRoom,
			parts:    []shared.ContentPart{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindHandback, Body: "b", TaskID: foreignTask.ID})},
			wantCode: shared.CodeBadArg,
		},
		{
			name: "handback done task", actor: actorInfo{ID: f.niuma, Role: shared.RoleNiuma}, room: officeRoom,
			parts:    []shared.ContentPart{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindHandback, Body: "b", TaskID: doneTask.ID})},
			wantCode: shared.CodeConflict,
		},
		{
			name: "valid final_rollup", actor: actorInfo{ID: f.leader, Role: shared.RoleLeader}, room: leaderRoom,
			parts: []shared.ContentPart{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "b", IssueIDs: []string{issue.ID}})},
		},
		{
			name: "final_rollup missing issueIds", actor: actorInfo{ID: f.leader, Role: shared.RoleLeader}, room: leaderRoom,
			parts:    []shared.ContentPart{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "b"})},
			wantCode: shared.CodeBadArg,
		},
		{
			name: "final_rollup foreign issue", actor: actorInfo{ID: f.leader, Role: shared.RoleLeader}, room: leaderRoom,
			parts:    []shared.ContentPart{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "b", IssueIDs: []string{otherOwnerIssue.ID}})},
			wantCode: shared.CodeBadArg,
		},
		{
			name: "final_rollup other project", actor: actorInfo{ID: f.leader, Role: shared.RoleLeader}, room: leaderRoom,
			parts:    []shared.ContentPart{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "b", IssueIDs: []string{issue.ID, otherProjectIssue.ID}})},
			wantCode: shared.CodeBadArg,
		},
		{
			name: "final_rollup completed issue", actor: actorInfo{ID: f.leader, Role: shared.RoleLeader}, room: leaderRoom,
			parts:    []shared.ContentPart{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "b", IssueIDs: []string{doneIssue.ID}})},
			wantCode: shared.CodeConflict,
		},
		{
			name: "final_rollup overlapping parts", actor: actorInfo{ID: f.leader, Role: shared.RoleLeader}, room: leaderRoom,
			parts: []shared.ContentPart{
				shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "b", IssueIDs: []string{issue.ID}}),
				shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "b2", IssueIDs: []string{issue.ID}}),
			},
			wantCode: shared.CodeBadArg,
			wantPart: 1,
		},
		{
			name: "valid proposal", actor: actorInfo{ID: f.leader, Role: shared.RoleLeader}, room: leaderRoom,
			parts: []shared.ContentPart{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindProposal, Body: "b", ProjectID: f.p1, Title: "t", Background: "bg", DesiredResult: "dr"})},
		},
		{
			name: "proposal missing title", actor: actorInfo{ID: f.leader, Role: shared.RoleLeader}, room: leaderRoom,
			parts:    []shared.ContentPart{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindProposal, Body: "b", ProjectID: f.p1, Background: "bg", DesiredResult: "dr"})},
			wantCode: shared.CodeBadArg,
		},
		{
			name: "proposal unknown project", actor: actorInfo{ID: f.leader, Role: shared.RoleLeader}, room: leaderRoom,
			parts:    []shared.ContentPart{shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindProposal, Body: "b", ProjectID: "prj_missing", Title: "t", Background: "bg", DesiredResult: "dr"})},
			wantCode: shared.CodeNotFound,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			batch := rooms.SayBatch{
				RoomID:   tc.room.ID,
				Messages: []rooms.SayInput{{Kind: shared.MessageText, Content: shared.Content{tc.parts[0]}}},
			}
			if len(tc.parts) > 1 {
				batch.Messages[0].Content = shared.Content(tc.parts)
			}
			err := f.e.app.requests.ValidateSayBatchRequestTargets(f.ctx, f.e.store, tc.room, tc.actor, batch)
			if tc.wantCode == "" {
				if err != nil {
					t.Fatalf("ValidateSayBatchRequestTargets: %v", err)
				}
				return
			}
			se, ok := shared.AsError(err)
			if !ok || se.Code != tc.wantCode {
				t.Fatalf("error=%v, want code %s", err, tc.wantCode)
			}
			details, _ := se.Details.(map[string]any)
			if details["messageIndex"] != 0 || details["requestKind"] == "" {
				t.Fatalf("details=%+v, want messageIndex=0 and requestKind", details)
			}
			if tc.wantPart == 0 && details["partIndex"] != 0 {
				t.Fatalf("details partIndex=%v, want 0", details["partIndex"])
			}
			if tc.wantPart != 0 && details["partIndex"] != tc.wantPart {
				t.Fatalf("details partIndex=%v, want %d", details["partIndex"], tc.wantPart)
			}
		})
	}
}

func TestRequestsDecisionPlanning(t *testing.T) {
	f := newQuietWorkDecisionEnv(t)
	leaderRoom, _, _ := f.e.store.GetRoom(f.ctx, f.leaderRoom)
	cosActor := actorInfo{ID: f.cosID, Role: shared.RoleCoS, AuthorKind: shared.RoleCoS}
	leaderActor := actorInfo{ID: f.leader, Role: shared.RoleLeader, AuthorKind: shared.RoleLeader}
	niumaActor := actorInfo{ID: f.niuma, Role: shared.RoleNiuma, AuthorKind: shared.RoleNiuma}

	newReq := func(t *testing.T, issueName string) shared.Message {
		t.Helper()
		issue := f.seedIssue(f.p1, f.leader, issueName, nil)
		return insertStoredRequestMsg(t, f.e, f.leaderRoom, f.leader, shared.RoleLeader, id.New("msg"), "2026-01-02T00:00:00Z",
			shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "请批", IssueIDs: []string{issue.ID}})
	}
	decisionBatch := func(reqID string, parts ...shared.ContentPart) rooms.SayBatch {
		return rooms.SayBatch{
			RoomID:   leaderRoom.ID,
			Messages: []rooms.SayInput{{Kind: shared.MessageText, Content: shared.Content(parts)}},
		}
	}
	decPart := func(req string, approve bool) shared.ContentPart {
		return shared.DecisionPart(shared.DecisionContent{Request: req, Approve: approve})
	}

	t.Run("valid decision plans auto-thread root", func(t *testing.T) {
		req := newReq(t, "valid decision issue")
		plans, err := f.e.app.requests.PrepareSayBatchDecisions(f.ctx, f.e.store, leaderRoom, cosActor, decisionBatch(req.ID, decPart(req.ID, true)))
		if err != nil {
			t.Fatalf("PrepareSayBatchDecisions: %v", err)
		}
		if len(plans) != 1 || len(plans[0].decisions) != 1 {
			t.Fatalf("plans=%+v", plans)
		}
		dp := plans[0].decisions[0]
		if dp.requestID != req.ID || !dp.dec.Approve || dp.reqPart.Kind != shared.RequestKindFinalRollup || dp.recipient.ID != f.cosID {
			t.Fatalf("decision plan=%+v", dp)
		}
		if plans[0].autoThreadRootID != req.ID {
			t.Fatalf("autoThreadRootID=%q want %q", plans[0].autoThreadRootID, req.ID)
		}
	})

	t.Run("decision validation table", func(t *testing.T) {
		baseReq := newReq(t, "decision validation issue")

		t.Run("decision part missing payload", func(t *testing.T) {
			plans, err := f.e.app.requests.PrepareSayBatchDecisions(f.ctx, f.e.store, leaderRoom, cosActor,
				decisionBatch(baseReq.ID, shared.ContentPart{Type: shared.ContentTypeDecision}))
			if err == nil || plans != nil {
				t.Fatalf("plans=%+v err=%v, want decision_required", plans, err)
			}
			se, _ := shared.AsError(err)
			details, _ := se.Details.(map[string]any)
			if se.Code != shared.CodeBadArg || details["reason"] != "decision_required" {
				t.Fatalf("error=%v details=%+v", err, details)
			}
		})

		t.Run("decision without request id", func(t *testing.T) {
			_, err := f.e.app.requests.PrepareSayBatchDecisions(f.ctx, f.e.store, leaderRoom, cosActor,
				decisionBatch(baseReq.ID, decPart("  ", true)))
			se, _ := shared.AsError(err)
			details, _ := se.Details.(map[string]any)
			if se == nil || se.Code != shared.CodeBadArg || details["reason"] != "request_required" {
				t.Fatalf("error=%v", err)
			}
		})

		t.Run("request not in room", func(t *testing.T) {
			otherRoom := f.e.createSharedRoomKind(t, shared.RoomLeader, "other room", f.leader, f.cosID)
			room, _, _ := f.e.store.GetRoom(f.ctx, otherRoom)
			batch := decisionBatch(baseReq.ID, decPart(baseReq.ID, true))
			batch.RoomID = room.ID
			_, err := f.e.app.requests.PrepareSayBatchDecisions(f.ctx, f.e.store, room, cosActor, batch)
			se, _ := shared.AsError(err)
			details, _ := se.Details.(map[string]any)
			if se == nil || se.Code != shared.CodeBadArg || details["reason"] != "request_not_in_room" {
				t.Fatalf("error=%v details=%+v", err, details)
			}
		})

		t.Run("self decision forbidden", func(t *testing.T) {
			_, err := f.e.app.requests.PrepareSayBatchDecisions(f.ctx, f.e.store, leaderRoom, leaderActor,
				decisionBatch(baseReq.ID, decPart(baseReq.ID, true)))
			se, _ := shared.AsError(err)
			details, _ := se.Details.(map[string]any)
			if se == nil || se.Code != shared.CodeForbidden || details["reason"] != "self_decision" {
				t.Fatalf("error=%v details=%+v", err, details)
			}
		})

		t.Run("non recipient forbidden", func(t *testing.T) {
			_, err := f.e.app.requests.PrepareSayBatchDecisions(f.ctx, f.e.store, leaderRoom, niumaActor,
				decisionBatch(baseReq.ID, decPart(baseReq.ID, true)))
			se, _ := shared.AsError(err)
			details, _ := se.Details.(map[string]any)
			if se == nil || se.Code != shared.CodeForbidden || details["reason"] != "not_recipient" {
				t.Fatalf("error=%v details=%+v", err, details)
			}
		})

		t.Run("duplicate request in one batch", func(t *testing.T) {
			_, err := f.e.app.requests.PrepareSayBatchDecisions(f.ctx, f.e.store, leaderRoom, cosActor,
				decisionBatch(baseReq.ID, decPart(baseReq.ID, true), decPart(baseReq.ID, false)))
			se, _ := shared.AsError(err)
			details, _ := se.Details.(map[string]any)
			if se == nil || se.Code != shared.CodeBadArg || details["reason"] != "duplicate_request" {
				t.Fatalf("error=%v details=%+v", err, details)
			}
		})

		t.Run("conflict exposes actual decided state", func(t *testing.T) {
			req := newReq(t, "conflict issue")
			decMsg := shared.Message{ID: id.New("msg"), RoomID: f.leaderRoom, AuthorID: f.cosID, AuthorKind: shared.AuthorCoS, CreatedAt: nowString()}
			if err := f.e.store.InsertRequestDecision(f.ctx, shared.RequestDecisionRecord{
				RequestMessageID: req.ID, DecisionMessageID: decMsg.ID,
				Status: shared.RequestStatusApproved, Approve: true,
				DecidedBy: shared.RequestActor{ID: f.cosID, Name: "CoS", Role: shared.RoleCoS},
				DecidedAt: "2026-01-02T00:01:00Z", Reason: "ok", UpdatedAt: "2026-01-02T00:01:00Z",
			}); err != nil {
				t.Fatalf("insert decision: %v", err)
			}
			_, err := f.e.app.requests.PrepareSayBatchDecisions(f.ctx, f.e.store, leaderRoom, cosActor,
				decisionBatch(req.ID, decPart(req.ID, false)))
			se, _ := shared.AsError(err)
			details, _ := se.Details.(map[string]any)
			if se == nil || se.Code != shared.CodeConflict || details["reason"] != "already_decided" {
				t.Fatalf("error=%v details=%+v", err, details)
			}
			actual, _ := details["actual"].(requestDecisionActual)
			if actual.Status != shared.RequestStatusApproved || !actual.Approve || actual.Reason != "ok" {
				t.Fatalf("actual=%+v", actual)
			}
		})
	})

	t.Run("recheck catches concurrent decision after planning", func(t *testing.T) {
		req := newReq(t, "recheck issue")
		plans, err := f.e.app.requests.PrepareSayBatchDecisions(f.ctx, f.e.store, leaderRoom, cosActor, decisionBatch(req.ID, decPart(req.ID, true)))
		if err != nil {
			t.Fatalf("PrepareSayBatchDecisions: %v", err)
		}
		if err := f.e.store.InsertRequestDecision(f.ctx, shared.RequestDecisionRecord{
			RequestMessageID: req.ID, DecisionMessageID: id.New("msg"),
			Status: shared.RequestStatusRejected, Approve: false,
			DecidedBy: shared.RequestActor{ID: "other", Name: "Boss", Role: shared.RoleBoss, IsBoss: true},
			DecidedAt: "2026-01-02T00:01:00Z", UpdatedAt: "2026-01-02T00:01:00Z",
		}); err != nil {
			t.Fatalf("insert concurrent decision: %v", err)
		}
		err = f.e.app.requests.RecheckSayBatchDecisionConflicts(f.ctx, f.e.store, cosActor, plans)
		se, _ := shared.AsError(err)
		if se == nil || se.Code != shared.CodeConflict {
			t.Fatalf("RecheckSayBatchDecisionConflicts error=%v, want CONFLICT", err)
		}
	})
}

func TestRequestsWithdrawRules(t *testing.T) {
	f := newQuietWorkDecisionEnv(t)
	issueA := f.seedIssue(f.p1, f.leader, "withdraw A", nil)
	issueB := f.seedIssue(f.p1, f.leader, "withdraw B", nil)
	taskA := f.seedTask(issueA.ID, f.niuma, "task A", nil)
	taskB := f.seedTask(issueB.ID, f.niuma, "task B", nil)

	reqFRA := insertStoredRequestMsg(t, f.e, f.leaderRoom, f.leader, shared.RoleLeader, id.New("msg"), "", shared.RequestContent{
		Kind: shared.RequestKindFinalRollup, Body: "A", IssueIDs: []string{issueA.ID},
	})
	reqFRB := insertStoredRequestMsg(t, f.e, f.leaderRoom, f.leader, shared.RoleLeader, id.New("msg"), "", shared.RequestContent{
		Kind: shared.RequestKindFinalRollup, Body: "B", IssueIDs: []string{issueB.ID},
	})
	reqHBA := insertStoredRequestMsg(t, f.e, f.office, f.niuma, shared.RoleNiuma, id.New("msg"), "", shared.RequestContent{
		Kind: shared.RequestKindHandback, Body: "A", TaskID: taskA.ID,
	})
	reqHBB := insertStoredRequestMsg(t, f.e, f.office, f.niuma, shared.RoleNiuma, id.New("msg"), "", shared.RequestContent{
		Kind: shared.RequestKindHandback, Body: "B", TaskID: taskB.ID,
	})
	reqProp := insertStoredRequestMsg(t, f.e, f.leaderRoom, f.leader, shared.RoleLeader, id.New("msg"), "", shared.RequestContent{
		Kind: shared.RequestKindProposal, Body: "prop", ProjectID: f.p1, Title: "t", Background: "bg", DesiredResult: "dr",
	})
	reqDecided := insertStoredRequestMsg(t, f.e, f.leaderRoom, f.leader, shared.RoleLeader, id.New("msg"), "", shared.RequestContent{
		Kind: shared.RequestKindFinalRollup, Body: "decided", IssueIDs: []string{issueA.ID},
	})
	if err := f.e.store.InsertRequestDecision(f.ctx, shared.RequestDecisionRecord{
		RequestMessageID: reqDecided.ID, DecisionMessageID: id.New("msg"),
		Status: shared.RequestStatusApproved, Approve: true,
		DecidedBy: shared.RequestActor{ID: f.cosID, Name: "CoS", Role: shared.RoleCoS},
		DecidedAt: "2026-01-02T00:01:00Z", UpdatedAt: "2026-01-02T00:01:00Z",
	}); err != nil {
		t.Fatalf("seed decided request: %v", err)
	}

	var withdrawn []string
	if err := f.e.store.WithTx(f.ctx, func(q ports.Queries) error {
		ids, err := f.e.app.requests.WithdrawForScopeTx(f.ctx, q, []string{issueA.ID}, nil, nowString())
		if err != nil {
			return err
		}
		withdrawn = ids
		return nil
	}); err != nil {
		t.Fatalf("WithdrawForScopeTx issue: %v", err)
	}
	got := map[string]bool{}
	for _, id := range withdrawn {
		got[id] = true
	}
	if len(withdrawn) != 2 || !got[reqFRA.ID] || !got[reqHBA.ID] {
		t.Fatalf("withdrawn by issue scope = %v, want [%s %s]", withdrawn, reqFRA.ID, reqHBA.ID)
	}
	assertStatus := func(reqID, want string) {
		t.Helper()
		rec, found, err := f.e.store.GetRequestDecision(f.ctx, reqID)
		if err != nil || !found || rec.Status != want {
			t.Fatalf("request %s decision found=%v rec=%+v err=%v, want status %s", reqID, found, rec, err, want)
		}
	}
	assertStatus(reqFRA.ID, shared.RequestStatusWithdrawn)
	assertStatus(reqHBA.ID, shared.RequestStatusWithdrawn)
	assertStatus(reqDecided.ID, shared.RequestStatusApproved)
	for _, pending := range []string{reqFRB.ID, reqHBB.ID, reqProp.ID} {
		if _, found, err := f.e.store.GetRequestDecision(f.ctx, pending); err != nil || found {
			t.Fatalf("unrelated request %s got decision found=%v err=%v", pending, found, err)
		}
	}

	var taskWithdrawn []string
	if err := f.e.store.WithTx(f.ctx, func(q ports.Queries) error {
		ids, err := f.e.app.requests.WithdrawForScopeTx(f.ctx, q, nil, []string{taskB.ID}, nowString())
		if err != nil {
			return err
		}
		taskWithdrawn = ids
		return nil
	}); err != nil {
		t.Fatalf("WithdrawForScopeTx task: %v", err)
	}
	if len(taskWithdrawn) != 1 || taskWithdrawn[0] != reqHBB.ID {
		t.Fatalf("withdrawn by task scope = %v, want [%s]", taskWithdrawn, reqHBB.ID)
	}
	assertStatus(reqHBB.ID, shared.RequestStatusWithdrawn)
	assertStatus(reqFRA.ID, shared.RequestStatusWithdrawn)

	t.Run("no scope is a no-op", func(t *testing.T) {
		var ids []string
		if err := f.e.store.WithTx(f.ctx, func(q ports.Queries) error {
			var err error
			ids, err = f.e.app.requests.WithdrawForScopeTx(f.ctx, q, []string{" "}, nil, nowString())
			return err
		}); err != nil || len(ids) != 0 {
			t.Fatalf("empty scope withdrew %v err=%v", ids, err)
		}
	})

	t.Run("Withdraw no-ops and does not overwrite decided", func(t *testing.T) {
		if err := f.e.app.WithdrawRequest(f.ctx, "msg_missing", ""); err != nil {
			t.Fatalf("missing withdraw: %v", err)
		}
		plain := shared.Message{
			ID: id.New("msg"), RoomID: f.leaderRoom, Seq: t5Latest(t, f.e, f.leaderRoom) + 1,
			AuthorID: f.leader, AuthorKind: shared.AuthorLeader,
			Content: shared.TextContent("plain"), Kind: shared.MessageText,
			Data: json.RawMessage("{}"), Mentions: json.RawMessage("[]"), CreatedAt: nowString(),
		}
		if err := f.e.store.InsertMessage(f.ctx, plain); err != nil {
			t.Fatalf("insert plain: %v", err)
		}
		if err := f.e.app.WithdrawRequest(f.ctx, plain.ID, ""); err != nil {
			t.Fatalf("plain withdraw: %v", err)
		}
		if _, found, err := f.e.store.GetRequestDecision(f.ctx, plain.ID); err != nil || found {
			t.Fatalf("plain message got decision found=%v err=%v", found, err)
		}
		if err := f.e.app.WithdrawRequest(f.ctx, reqDecided.ID, ""); err != nil {
			t.Fatalf("decided withdraw: %v", err)
		}
		assertStatus(reqDecided.ID, shared.RequestStatusApproved)
	})

	t.Run("UpdateDecisionResult trims and ignores missing", func(t *testing.T) {
		req := insertStoredRequestMsg(t, f.e, f.leaderRoom, f.leader, shared.RoleLeader, id.New("msg"), "", shared.RequestContent{
			Kind: shared.RequestKindFinalRollup, Body: "result", IssueIDs: []string{issueA.ID},
		})
		if err := f.e.store.InsertRequestDecision(f.ctx, shared.RequestDecisionRecord{
			RequestMessageID: req.ID, DecisionMessageID: id.New("msg"),
			Status: shared.RequestStatusApproved, Approve: true,
			DecidedBy: shared.RequestActor{ID: f.cosID, Name: "CoS", Role: shared.RoleCoS},
			DecidedAt: "2026-01-02T00:01:00Z", UpdatedAt: "2026-01-02T00:01:00Z",
		}); err != nil {
			t.Fatalf("seed result decision: %v", err)
		}
		if err := f.e.app.UpdateRequestDecisionResult(f.ctx, req.ID, shared.RequestResult{
			Label: " done ", RefID: " ref ", URL: " url ",
		}, ""); err != nil {
			t.Fatalf("UpdateRequestDecisionResult: %v", err)
		}
		rec, found, err := f.e.store.GetRequestDecision(f.ctx, req.ID)
		if err != nil || !found || rec.Result.Label != "done" || rec.Result.RefID != "ref" || rec.Result.URL != "url" {
			t.Fatalf("result record found=%v rec=%+v err=%v", found, rec, err)
		}
		if err := f.e.app.UpdateRequestDecisionResult(f.ctx, "msg_missing_result", shared.RequestResult{Label: "x"}, ""); err != nil {
			t.Fatalf("missing result update: %v", err)
		}
	})
}

func TestRequestsPendingCache(t *testing.T) {
	assertIssuePending := func(t *testing.T, a *App, ctx context.Context, issueID, wantMsgID string) {
		t.Helper()
		read, err := a.ReadIssue(ctx, issueID)
		if err != nil {
			t.Fatalf("ReadIssue: %v", err)
		}
		if wantMsgID == "" {
			if read.Issue.PendingRequest != nil {
				t.Fatalf("pendingRequest=%+v, want nil", read.Issue.PendingRequest)
			}
			return
		}
		if read.Issue.PendingRequest == nil || read.Issue.PendingRequest.MessageID != wantMsgID {
			t.Fatalf("pendingRequest=%+v, want message %s", read.Issue.PendingRequest, wantMsgID)
		}
	}

	t.Run("cache hit and stable read surfaces", func(t *testing.T) {
		f, issue, reqMsg := pendingFixture(t)
		warm, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
		if err != nil {
			t.Fatalf("PendingSnapshot: %v", err)
		}
		builds := pendingCacheBuilds(f.e.app)
		if builds != 1 {
			t.Fatalf("pendingBuilds=%d after first snapshot, want 1", builds)
		}
		cand, ok := warm.byIssue[issue.ID]
		if !ok || cand.pending.MessageID != reqMsg.ID || cand.pending.AuthorName != "Leader" {
			t.Fatalf("snapshot byIssue[%s]=%+v ok=%v", issue.ID, cand, ok)
		}
		if len(warm.entries) != 1 || warm.entries[0].kind != shared.RequestKindFinalRollup || warm.entries[0].messageID != reqMsg.ID || len(warm.entries[0].issueIDs) != 1 || warm.entries[0].issueIDs[0] != issue.ID {
			t.Fatalf("entries=%+v", warm.entries)
		}

		again, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
		if err != nil {
			t.Fatalf("second PendingSnapshot: %v", err)
		}
		if !reflect.DeepEqual(warm, again) {
			t.Fatalf("cached snapshot changed:\n first=%+v\nsecond=%+v", warm, again)
		}
		assertIssuePending(t, f.e.app, f.ctx, issue.ID, reqMsg.ID)
		list, err := f.e.app.ListIssues(f.ctx, IssueListFilter{ProjectID: f.p1})
		if err != nil {
			t.Fatalf("ListIssues: %v", err)
		}
		foundIssue := false
		for _, it := range list {
			if it.ID == issue.ID {
				foundIssue = true
				if it.PendingRequest == nil || it.PendingRequest.MessageID != reqMsg.ID {
					t.Fatalf("ListIssues pendingRequest=%+v", it.PendingRequest)
				}
			}
		}
		if !foundIssue {
			t.Fatalf("issue %s missing from ListIssues", issue.ID)
		}
		ov, err := f.e.app.WorkOverview(f.ctx)
		if err != nil {
			t.Fatalf("WorkOverview: %v", err)
		}
		if len(workT5AwaitingByRequestID(ov, reqMsg.ID)) != 1 {
			t.Fatalf("WorkOverview awaitingCoS missing request %s: %+v", reqMsg.ID, ov.AwaitingCoS)
		}
		if got := pendingCacheBuilds(f.e.app); got != builds {
			t.Fatalf("cache rebuilt on reads: builds %d -> %d", builds, got)
		}
		assertPendingSnapshotMatchesUncached(t, f.e.app, f.ctx, f.e.store, again)

		// A wrapped/transactional query bypasses the cache and still computes.
		wrapped := workT5FaultQueries{Queries: f.e.store}
		if bypass, err := f.e.app.requests.PendingSnapshot(f.ctx, wrapped); err != nil {
			t.Fatalf("wrapped PendingSnapshot: %v", err)
		} else if !reflect.DeepEqual(bypass, warm) {
			t.Fatalf("wrapped snapshot differs: %+v want %+v", bypass, warm)
		}
	})

	t.Run("new request and cross-room request invalidate", func(t *testing.T) {
		f, issue, first := pendingFixture(t)
		if _, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store); err != nil {
			t.Fatalf("warm: %v", err)
		}
		builds := pendingCacheBuilds(f.e.app)

		second := insertStoredRequestMsg(t, f.e, f.leaderRoom, f.leader, shared.RoleLeader, id.New("msg"), "2026-01-02T00:01:00Z",
			shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "新请求", IssueIDs: []string{issue.ID}})
		snap, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
		if err != nil {
			t.Fatalf("PendingSnapshot after new request: %v", err)
		}
		if got := pendingCacheBuilds(f.e.app); got != builds+1 {
			t.Fatalf("pendingBuilds=%d after new request, want %d", got, builds+1)
		}
		if cand := snap.byIssue[issue.ID]; cand.pending.MessageID != second.ID {
			t.Fatalf("newest pending=%s, want second request %s (first %s)", cand.pending.MessageID, second.ID, first.ID)
		}
		assertPendingSnapshotMatchesUncached(t, f.e.app, f.ctx, f.e.store, snap)

		// A request from another leader room joins the global awaiting list and
		// invalidates the cache across rooms.
		otherLeader, otherRoom := f.e.createLeader("Leader B")
		otherCos, _, cosErr := f.e.store.GetAgentByRole(f.ctx, shared.RoleCoS)
		if cosErr != nil {
			t.Fatalf("get cos: %v", cosErr)
		}
		if _, found, err := f.e.store.GetRoomMemberByAgent(f.ctx, otherRoom, otherCos.ID); err != nil {
			t.Fatalf("coS membership lookup: %v", err)
		} else if !found {
			if err := f.e.store.AddRoomMember(f.ctx, shared.RoomMember{
				ID: id.New("mbr"), RoomID: otherRoom, AgentID: otherCos.ID, Role: shared.RoleCoS, DisplayName: otherCos.Name, JoinedAt: nowString(),
			}); err != nil {
				t.Fatalf("add cos to room: %v", err)
			}
		}
		otherIssue := f.seedIssue(f.p1, otherLeader, "other leader issue", nil)
		cross := insertStoredRequestMsg(t, f.e, otherRoom, otherLeader, shared.RoleLeader, id.New("msg"), "2026-01-02T00:02:00Z",
			shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "跨房间", IssueIDs: []string{otherIssue.ID}})
		builds = pendingCacheBuilds(f.e.app)
		snap, err = f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
		if err != nil {
			t.Fatalf("PendingSnapshot after cross-room request: %v", err)
		}
		if got := pendingCacheBuilds(f.e.app); got != builds+1 {
			t.Fatalf("pendingBuilds=%d after cross-room request, want %d", got, builds+1)
		}
		if len(snap.entries) != 3 {
			t.Fatalf("entries=%d want 3: %+v", len(snap.entries), snap.entries)
		}
		foundCross := false
		for _, entry := range snap.entries {
			if entry.messageID == cross.ID && entry.roomID == otherRoom && entry.authorID == otherLeader {
				foundCross = true
			}
		}
		if !foundCross {
			t.Fatalf("cross-room request %s missing from entries: %+v", cross.ID, snap.entries)
		}
		if snap.byIssue[otherIssue.ID].pending.MessageID != cross.ID {
			t.Fatalf("cross-room issue pending=%+v", snap.byIssue[otherIssue.ID])
		}
		assertPendingSnapshotMatchesUncached(t, f.e.app, f.ctx, f.e.store, snap)
	})

	for _, status := range []string{shared.RequestStatusApproved, shared.RequestStatusRejected} {
		t.Run("decision "+status+" invalidates", func(t *testing.T) {
			f, issue, reqMsg := pendingFixture(t)
			if _, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store); err != nil {
				t.Fatalf("warm: %v", err)
			}
			builds := pendingCacheBuilds(f.e.app)
			if err := f.e.store.InsertRequestDecision(f.ctx, shared.RequestDecisionRecord{
				RequestMessageID: reqMsg.ID, DecisionMessageID: id.New("msg"),
				Status: status, Approve: status == shared.RequestStatusApproved,
				DecidedBy: shared.RequestActor{ID: f.cosID, Name: "CoS", Role: shared.RoleCoS},
				DecidedAt: "2026-01-02T00:01:00Z", UpdatedAt: "2026-01-02T00:01:00Z",
			}); err != nil {
				t.Fatalf("insert decision: %v", err)
			}
			snap, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
			if err != nil {
				t.Fatalf("PendingSnapshot: %v", err)
			}
			if got := pendingCacheBuilds(f.e.app); got != builds+1 {
				t.Fatalf("pendingBuilds=%d after decision, want %d", got, builds+1)
			}
			if len(snap.entries) != 0 || len(snap.byIssue) != 0 {
				t.Fatalf("snapshot after decision = %+v", snap)
			}
			assertIssuePending(t, f.e.app, f.ctx, issue.ID, "")
			assertPendingSnapshotMatchesUncached(t, f.e.app, f.ctx, f.e.store, snap)
		})
	}

	t.Run("withdraw invalidates", func(t *testing.T) {
		f, issue, reqMsg := pendingFixture(t)
		if _, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store); err != nil {
			t.Fatalf("warm: %v", err)
		}
		builds := pendingCacheBuilds(f.e.app)
		if err := f.e.app.WithdrawRequest(f.ctx, reqMsg.ID, ""); err != nil {
			t.Fatalf("WithdrawRequest: %v", err)
		}
		snap, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
		if err != nil {
			t.Fatalf("PendingSnapshot: %v", err)
		}
		if got := pendingCacheBuilds(f.e.app); got != builds+1 {
			t.Fatalf("pendingBuilds=%d after withdraw, want %d", got, builds+1)
		}
		if len(snap.entries) != 0 || len(snap.byIssue) != 0 {
			t.Fatalf("snapshot after withdraw = %+v", snap)
		}
		assertIssuePending(t, f.e.app, f.ctx, issue.ID, "")
		assertPendingSnapshotMatchesUncached(t, f.e.app, f.ctx, f.e.store, snap)
	})

	for _, variant := range []struct {
		name    string
		mutate  func(*shared.Issue)
		wantMsg string
	}{
		{name: "accepted issue", mutate: func(i *shared.Issue) { i.Status = shared.IssueAccepted; i.ClosedAt = "2026-01-03T00:00:00Z" }},
		{name: "cancelled issue", mutate: func(i *shared.Issue) { i.Status = shared.IssueCancelled; i.ClosedAt = "2026-01-03T00:00:00Z" }},
		{name: "archived issue", mutate: func(i *shared.Issue) { i.ArchivedAt = "2026-01-03T00:00:00Z" }},
	} {
		t.Run("issue change "+variant.name+" invalidates", func(t *testing.T) {
			f, issue, reqMsg := pendingFixture(t)
			if _, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store); err != nil {
				t.Fatalf("warm: %v", err)
			}
			builds := pendingCacheBuilds(f.e.app)
			stored := workStoredIssue(t, f.e, issue.ID)
			variant.mutate(&stored)
			stored.UpdatedAt = "2026-01-03T00:00:00Z"
			if err := f.e.store.UpdateIssue(f.ctx, stored); err != nil {
				t.Fatalf("UpdateIssue: %v", err)
			}
			snap, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
			if err != nil {
				t.Fatalf("PendingSnapshot: %v", err)
			}
			if got := pendingCacheBuilds(f.e.app); got != builds+1 {
				t.Fatalf("pendingBuilds=%d after issue change, want %d", got, builds+1)
			}
			if len(snap.byIssue) != 0 {
				t.Fatalf("byIssue after issue change = %+v (request %s)", snap.byIssue, reqMsg.ID)
			}
			assertIssuePending(t, f.e.app, f.ctx, issue.ID, "")
			assertPendingSnapshotMatchesUncached(t, f.e.app, f.ctx, f.e.store, snap)
		})
	}

	t.Run("agent status and role changes invalidate", func(t *testing.T) {
		f, issue, reqMsg := pendingFixture(t)
		if _, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store); err != nil {
			t.Fatalf("warm: %v", err)
		}
		builds := pendingCacheBuilds(f.e.app)
		if err := f.e.store.UpdateAgentStatus(f.ctx, f.leader, shared.AgentArchived, "", nowString()); err != nil {
			t.Fatalf("UpdateAgentStatus: %v", err)
		}
		snap, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
		if err != nil {
			t.Fatalf("PendingSnapshot after archive: %v", err)
		}
		if got := pendingCacheBuilds(f.e.app); got != builds+1 {
			t.Fatalf("pendingBuilds=%d after agent status, want %d", got, builds+1)
		}
		if len(snap.byIssue) != 0 {
			t.Fatalf("byIssue after archive = %+v (request %s)", snap.byIssue, reqMsg.ID)
		}
		assertIssuePending(t, f.e.app, f.ctx, issue.ID, "")
		assertPendingSnapshotMatchesUncached(t, f.e.app, f.ctx, f.e.store, snap)

		// Direct SQL (bypassing Store methods) still advances SQLite's
		// data_version via another connection, so the cache invalidates.
		g, issue2, reqMsg2 := pendingFixture(t)
		if _, err := g.e.app.requests.PendingSnapshot(g.ctx, g.e.store); err != nil {
			t.Fatalf("warm direct-sql: %v", err)
		}
		builds2 := pendingCacheBuilds(g.e.app)
		if _, err := g.e.db.Exec(`UPDATE agents SET role = ? WHERE id = ?`, shared.RoleNiuma, g.leader); err != nil {
			t.Fatalf("direct role update: %v", err)
		}
		snap2, err := g.e.app.requests.PendingSnapshot(g.ctx, g.e.store)
		if err != nil {
			t.Fatalf("PendingSnapshot after direct SQL: %v", err)
		}
		if got := pendingCacheBuilds(g.e.app); got != builds2+1 {
			t.Fatalf("pendingBuilds=%d after direct SQL, want %d", got, builds2+1)
		}
		if len(snap2.byIssue) != 0 {
			t.Fatalf("byIssue after direct SQL=%+v (request %s)", snap2.byIssue, reqMsg2.ID)
		}
		assertIssuePending(t, g.e.app, g.ctx, issue2.ID, "")
	})

	t.Run("room close and task change invalidate", func(t *testing.T) {
		f, issue, reqMsg := pendingFixture(t)
		task := f.seedTask(issue.ID, f.niuma, "cache task", nil)
		if _, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store); err != nil {
			t.Fatalf("warm: %v", err)
		}
		builds := pendingCacheBuilds(f.e.app)
		task.Title = "renamed task"
		task.UpdatedAt = nowString()
		if err := f.e.store.UpdateTask(f.ctx, task); err != nil {
			t.Fatalf("UpdateTask: %v", err)
		}
		snap, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
		if err != nil {
			t.Fatalf("PendingSnapshot after task update: %v", err)
		}
		if got := pendingCacheBuilds(f.e.app); got != builds+1 {
			t.Fatalf("pendingBuilds=%d after task update, want %d", got, builds+1)
		}
		if cand := snap.byIssue[issue.ID]; cand.pending.MessageID != reqMsg.ID {
			t.Fatalf("pending after unrelated task update=%+v", cand.pending)
		}
		assertPendingSnapshotMatchesUncached(t, f.e.app, f.ctx, f.e.store, snap)

		builds = pendingCacheBuilds(f.e.app)
		if err := f.e.store.CloseRoom(f.ctx, f.leaderRoom, nowString()); err != nil {
			t.Fatalf("CloseRoom: %v", err)
		}
		snap, err = f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
		if err != nil {
			t.Fatalf("PendingSnapshot after room close: %v", err)
		}
		if got := pendingCacheBuilds(f.e.app); got != builds+1 {
			t.Fatalf("pendingBuilds=%d after room close, want %d", got, builds+1)
		}
		if len(snap.entries) != 0 || len(snap.byIssue) != 0 {
			t.Fatalf("snapshot after room close=%+v", snap)
		}
		assertIssuePending(t, f.e.app, f.ctx, issue.ID, "")
	})

	t.Run("cold cache after restart matches warm result", func(t *testing.T) {
		f, issue, reqMsg := pendingFixture(t)
		warm, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
		if err != nil {
			t.Fatalf("warm: %v", err)
		}
		if warm.byIssue[issue.ID].pending.MessageID != reqMsg.ID {
			t.Fatalf("warm snapshot missing request: %+v", warm)
		}
		db2, err := sqlite.Open(filepath.Join(f.e.dir, "hub.db"))
		if err != nil {
			t.Fatalf("reopen db: %v", err)
		}
		t.Cleanup(func() { _ = db2.Close() })
		store2 := db2.NewStore()
		a2 := New(Deps{
			Store: store2, Runtime: &m7FakeRuntime{events: make(chan runtime.Event, 8)},
			DataDir: f.e.dir, Version: "test",
			Knowledge: files.NewKnowledgeWriter(f.e.dir), Boards: boards.New(f.e.dir), MCPQPS: 100000,
		})
		if a2.requests.pendingValid || pendingCacheBuilds(a2) != 0 {
			t.Fatalf("new app did not start with a cold cache")
		}
		cold, err := a2.requests.PendingSnapshot(f.ctx, store2)
		if err != nil {
			t.Fatalf("cold PendingSnapshot: %v", err)
		}
		if got := pendingCacheBuilds(a2); got != 1 {
			t.Fatalf("cold cache builds=%d, want 1", got)
		}
		if !reflect.DeepEqual(cold, warm) {
			t.Fatalf("cold snapshot differs from warm:\n cold=%+v\n warm=%+v", cold, warm)
		}
		read, err := a2.ReadIssue(f.ctx, issue.ID)
		if err != nil {
			t.Fatalf("cold ReadIssue: %v", err)
		}
		if read.Issue.PendingRequest == nil || read.Issue.PendingRequest.MessageID != reqMsg.ID {
			t.Fatalf("cold ReadIssue pendingRequest=%+v", read.Issue.PendingRequest)
		}
	})
}

func TestRequestsPendingCacheConcurrent(t *testing.T) {
	f, issue, reqMsg := pendingFixture(t)
	task := f.seedTask(issue.ID, f.niuma, "concurrent task", nil)
	if _, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store); err != nil {
		t.Fatalf("warm: %v", err)
	}

	const (
		readers    = 8
		iterations = 15
	)
	errCh := make(chan error, readers+1)
	var wg sync.WaitGroup
	for r := 0; r < readers; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				snap, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
				if err != nil {
					errCh <- fmt.Errorf("PendingSnapshot: %w", err)
					return
				}
				if cand, ok := snap.byIssue[issue.ID]; !ok || cand.pending.MessageID != reqMsg.ID {
					errCh <- fmt.Errorf("snapshot byIssue=%+v ok=%v", cand, ok)
					return
				}
				read, err := f.e.app.ReadIssue(f.ctx, issue.ID)
				if err != nil {
					errCh <- fmt.Errorf("ReadIssue: %w", err)
					return
				}
				if read.Issue.PendingRequest == nil || read.Issue.PendingRequest.MessageID != reqMsg.ID {
					errCh <- fmt.Errorf("ReadIssue pendingRequest=%+v", read.Issue.PendingRequest)
					return
				}
				ov, err := f.e.app.WorkOverview(f.ctx)
				if err != nil {
					errCh <- fmt.Errorf("WorkOverview: %w", err)
					return
				}
				if len(workT5AwaitingByRequestID(ov, reqMsg.ID)) != 1 {
					errCh <- fmt.Errorf("WorkOverview awaitingCoS missing %s", reqMsg.ID)
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < iterations; i++ {
			task.Title = fmt.Sprintf("concurrent task %d", i)
			task.UpdatedAt = nowString()
			if err := f.e.store.UpdateTask(f.ctx, task); err != nil {
				errCh <- fmt.Errorf("UpdateTask: %w", err)
				return
			}
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent cache access: %v", err)
	}
	final, err := f.e.app.requests.PendingSnapshot(f.ctx, f.e.store)
	if err != nil {
		t.Fatalf("final PendingSnapshot: %v", err)
	}
	assertPendingSnapshotMatchesUncached(t, f.e.app, f.ctx, f.e.store, final)
	if builds := pendingCacheBuilds(f.e.app); builds < 1 {
		t.Fatalf("pendingBuilds=%d", builds)
	}
}
