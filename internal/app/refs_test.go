package app

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/platform/id"
)

// seedRefProjectRequirement creates a project + requirement owned by leaderID
// directly in the store (test fixture only; no permission bypass in production
// code paths).
func seedRefProjectRequirement(t *testing.T, e *appEnv, leaderID, projectID, requirementID string) {
	t.Helper()
	ctx := context.Background()
	now := nowString()
	if _, found, _ := e.store.GetProject(ctx, projectID); !found {
		if err := e.store.CreateProject(ctx, shared.Project{
			ID: projectID, Name: "Project " + projectID, Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("create project: %v", err)
		}
	}
	if err := e.store.CreateRequirement(ctx, shared.Requirement{
		ID: requirementID, ProjectID: projectID, Title: "Requirement " + requirementID,
		OwnerAgentID: leaderID, Status: shared.RequirementOpen, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create requirement: %v", err)
	}
}

func roomMessages(t *testing.T, e *appEnv, roomID string) []shared.Message {
	t.Helper()
	msgs, err := e.store.MessagesAfter(context.Background(), roomID, "", 0, 1000)
	if err != nil {
		t.Fatalf("list room messages: %v", err)
	}
	return msgs
}

// messageDataRef decodes a stored message's data and data.ref.
func messageDataRef(t *testing.T, m shared.Message) (map[string]any, map[string]any) {
	t.Helper()
	var data map[string]any
	if err := json.Unmarshal(m.Data, &data); err != nil {
		t.Fatalf("message data is not a JSON object: %v (%s)", err, m.Data)
	}
	ref, _ := data[shared.RefKey].(map[string]any)
	return data, ref
}

func refSay(roomID string, ref map[string]any) map[string]any {
	return map[string]any{
		"roomId":   roomID,
		"messages": []map[string]any{{"kind": "text", "text": "", "data": map[string]any{"ref": ref}}},
	}
}

// TestReferenceCardsNormalizeThreeTypes covers the happy path for board,
// knowledge and file references in one room_say batch: the server resolves each
// target, drops forged/derived fields and stores only the reference.
func TestReferenceCardsNormalizeThreeTypes(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader A")
	const (
		projectID     = "proj-ref"
		requirementID = "req-ref"
	)
	seedRefProjectRequirement(t, env, leaderID, projectID, requirementID)
	if err := env.app.boards.WritePage(ctx, projectID, requirementID, shared.BoardPage{
		ID: "main", Title: "Main board",
		Blocks: []shared.BoardBlock{{ID: "b_one", Text: "BOARD SECRET CONTENT", Index: 0}},
	}); err != nil {
		t.Fatalf("write board page: %v", err)
	}
	if _, err := env.app.docsStore().Write(ctx, files.DocRoot{Kind: "project", ProjectID: projectID}, "refs/card.md", "KNOWLEDGE SECRET CONTENT"); err != nil {
		t.Fatalf("write knowledge file: %v", err)
	}
	img, err := env.app.UploadImage(ctx, leaderID, pngBytes(40, 'r'))
	if err != nil {
		t.Fatalf("upload attachment: %v", err)
	}

	before := len(roomMessages(t, env, roomID))
	longLabel := strings.Repeat("界", maxReferenceLabelRunes+10)
	_, serr := env.callTool(leaderID, "room_say", map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{
			{"kind": "text", "text": "", "data": map[string]any{"ref": map[string]any{
				"type": "board", "requirementId": requirementID, "pageId": "main", "blockId": "b_one",
				"label": "  看板  ", "url": "http://evil.example/board", "text": "forged board text",
			}}},
			{"kind": "text", "text": "", "data": map[string]any{"ref": map[string]any{
				"type": "knowledge", "root": "project", "projectId": projectID, "path": "./refs//card.md",
				"sha256": "forged", "label": longLabel,
			}}},
			{"kind": "text", "text": "", "data": map[string]any{"ref": map[string]any{
				"type": "file", "id": img.ID, "url": "http://evil.example/file", "size": 999999,
			}}},
		},
	})
	if serr != nil {
		t.Fatalf("room_say reference cards: %v", serr)
	}
	msgs := roomMessages(t, env, roomID)
	if len(msgs) != before+3 {
		t.Fatalf("messages after send = %d, want %d", len(msgs), before+3)
	}
	sent := msgs[len(msgs)-3:]

	_, ref := messageDataRef(t, sent[0])
	if want := map[string]any{"type": "board", "requirementId": requirementID, "pageId": "main", "blockId": "b_one", "label": "看板"}; !reflect.DeepEqual(ref, want) {
		t.Fatalf("board ref = %#v, want %#v", ref, want)
	}
	if raw := string(sent[0].Data); strings.Contains(raw, "BOARD SECRET CONTENT") || strings.Contains(raw, "evil.example") || strings.Contains(raw, "forged") {
		t.Fatalf("board card copied content/forged fields: %s", raw)
	}
	for _, forged := range []string{"text", "url"} {
		if _, ok := ref[forged]; ok {
			t.Fatalf("forged ref field %q survived normalization: %s", forged, sent[0].Data)
		}
	}

	_, ref = messageDataRef(t, sent[1])
	if want := map[string]any{"type": "knowledge", "root": "project", "projectId": projectID, "path": "refs/card.md", "label": string([]rune(longLabel)[:maxReferenceLabelRunes])}; !reflect.DeepEqual(ref, want) {
		t.Fatalf("knowledge ref = %#v, want %#v", ref, want)
	}
	if raw := string(sent[1].Data); strings.Contains(raw, "KNOWLEDGE SECRET CONTENT") || strings.Contains(raw, "forged") {
		t.Fatalf("knowledge card copied content/forged fields: %s", raw)
	}

	_, ref = messageDataRef(t, sent[2])
	if want := map[string]any{"type": "file", "id": img.ID}; !reflect.DeepEqual(ref, want) {
		t.Fatalf("file ref = %#v, want %#v", ref, want)
	}
	if raw := string(sent[2].Data); strings.Contains(raw, "evil.example") || strings.Contains(raw, "999999") {
		t.Fatalf("file card kept forged fields: %s", raw)
	}
	// The referenced attachment is now bound to this room/message (first
	// reference wins), so room members can open it with the existing rule.
	stored, found, err := env.store.GetImage(ctx, img.ID)
	if err != nil || !found || stored.RoomID != roomID {
		t.Fatalf("attachment binding = %+v found=%v err=%v, want room %s", stored, found, err, roomID)
	}
}

// TestReferenceCardRejectionsLeaveNoResidue covers permission and existence
// failures for all three types: the call fails with a diagnostic code and the
// message is rolled back (no partial row, no seq bump).
func TestReferenceCardRejectionsLeaveNoResidue(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader A")
	otherLeaderID, _, _ := env.createLeader("Leader B")
	seedRefProjectRequirement(t, env, leaderID, "proj-a", "req-a")
	seedRefProjectRequirement(t, env, otherLeaderID, "proj-b", "req-b")
	if err := env.app.boards.WritePage(ctx, "proj-b", "req-b", shared.BoardPage{
		ID: "main", Title: "Other board", Blocks: []shared.BoardBlock{{ID: "b_b", Text: "other", Index: 0}},
	}); err != nil {
		t.Fatalf("write other board: %v", err)
	}
	if _, err := env.app.docsStore().Write(ctx, files.DocRoot{Kind: "boss"}, "secret.md", "BOSS SECRET"); err != nil {
		t.Fatalf("write boss knowledge: %v", err)
	}
	otherImg, err := env.app.UploadImage(ctx, otherLeaderID, pngBytes(32, 'o'))
	if err != nil {
		t.Fatalf("upload other attachment: %v", err)
	}
	created, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{
		Name: "Niuma One", Runtime: shared.RuntimeDSH, Prompt: "do the work",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	niumaID, niumaRoom := created.Agent.ID, created.RoomID

	cases := []struct {
		name     string
		agentID  string
		roomID   string
		ref      map[string]any
		wantCode string
	}{
		{"board of another leader", leaderID, roomID, map[string]any{"type": "board", "requirementId": "req-b", "pageId": "main"}, shared.CodeForbidden},
		{"board missing requirement", leaderID, roomID, map[string]any{"type": "board", "requirementId": "req-nope"}, shared.CodeNotFound},
		{"board missing page", leaderID, roomID, map[string]any{"type": "board", "requirementId": "req-a", "pageId": "nope"}, shared.CodeNotFound},
		{"board missing block", leaderID, roomID, map[string]any{"type": "board", "requirementId": "req-a", "pageId": "main", "blockId": "b_nope"}, shared.CodeNotFound},
		{"niuma cannot reference boss knowledge", niumaID, niumaRoom, map[string]any{"type": "knowledge", "root": "boss", "path": "secret.md"}, shared.CodeKnowledgeRootForbidden},
		{"knowledge missing file", leaderID, roomID, map[string]any{"type": "knowledge", "root": "project", "projectId": "proj-a", "path": "missing.md"}, shared.CodeNotFound},
		{"knowledge path escape", leaderID, roomID, map[string]any{"type": "knowledge", "root": "project", "projectId": "proj-a", "path": "../secret.md"}, shared.CodeKnowledgePathInvalid},
		{"file missing", leaderID, roomID, map[string]any{"type": "file", "id": "img_missing"}, shared.CodeNotFound},
		{"file not readable", leaderID, roomID, map[string]any{"type": "file", "id": otherImg.ID}, shared.CodeForbidden},
		{"unknown type", leaderID, roomID, map[string]any{"type": "hologram"}, shared.CodeBadArg},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(roomMessages(t, env, tc.roomID))
			_, serr := env.callTool(tc.agentID, "room_say", refSay(tc.roomID, tc.ref))
			if serr == nil {
				t.Fatalf("room_say succeeded, want %s", tc.wantCode)
			}
			if serr.Code != tc.wantCode {
				t.Fatalf("error code = %s (%s), want %s", serr.Code, serr.Message, tc.wantCode)
			}
			if after := len(roomMessages(t, env, tc.roomID)); after != before {
				t.Fatalf("rejected card left residue: before=%d after=%d", before, after)
			}
		})
	}
}

// TestBossReferenceCardNormalized covers the Boss HTTP path (POST
// /rooms/{id}/messages): same normalization, boss can reference any board.
func TestBossReferenceCardNormalized(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader A")
	seedRefProjectRequirement(t, env, leaderID, "proj-boss", "req-boss")
	if err := env.app.boards.WritePage(ctx, "proj-boss", "req-boss", shared.BoardPage{
		ID: "main", Title: "Boss board", Blocks: []shared.BoardBlock{{ID: "b_boss", Text: "BOSS BOARD SECRET", Index: 0}},
	}); err != nil {
		t.Fatalf("write board: %v", err)
	}
	msg, err := env.app.BossSendMessage(ctx, roomID, shared.BossMessageInput{
		Kind: shared.MessageText, Text: "",
		Data: json.RawMessage(`{"ref":{"type":"board","requirementId":"req-boss","pageId":"main","blockId":"b_boss","url":"http://evil.example"}}`),
	})
	if err != nil {
		t.Fatalf("boss reference card: %v", err)
	}
	if msg.Kind != shared.MessageText {
		t.Fatalf("message kind = %s, want text", msg.Kind)
	}
	_, ref := messageDataRef(t, msg)
	if want := map[string]any{"type": "board", "requirementId": "req-boss", "pageId": "main", "blockId": "b_boss"}; !reflect.DeepEqual(ref, want) {
		t.Fatalf("boss board ref = %#v, want %#v", ref, want)
	}
	if raw := string(msg.Data); strings.Contains(raw, "BOSS BOARD SECRET") || strings.Contains(raw, "evil.example") {
		t.Fatalf("boss card copied content/forged fields: %s", raw)
	}
}

// TestLegacyMessagesReadableWithReferenceSupport ensures reference support is
// additive: old messages keep their data byte-for-byte and unknown kinds/ref
// types never break reads.
func TestLegacyMessagesReadableWithReferenceSupport(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader A")
	now := nowString()
	legacy := shared.Message{
		ID: id.New("msg"), RoomID: roomID, Seq: 1,
		AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss,
		Text: "legacy message", Kind: shared.MessageText,
		Data:      json.RawMessage(`{"legacy":{"nested":[1,2,3]},"images":["data:image/png;base64,AAAA"]}`),
		CreatedAt: now,
	}
	if err := env.store.InsertMessage(ctx, legacy); err != nil {
		t.Fatalf("insert legacy message: %v", err)
	}
	future := shared.Message{
		ID: id.New("msg"), RoomID: roomID, Seq: 2,
		AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss,
		Text: "future card", Kind: "future_card",
		Data:      json.RawMessage(`{"ref":{"type":"hologram","id":"x"}}`),
		CreatedAt: now,
	}
	if err := env.store.InsertMessage(ctx, future); err != nil {
		t.Fatalf("insert future message: %v", err)
	}

	page, err := env.app.ListMessages(ctx, roomID, "", 0)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	got := map[string]shared.Message{}
	for _, m := range page.Messages {
		got[m.ID] = m
	}
	if string(got[legacy.ID].Data) != string(legacy.Data) {
		t.Fatalf("legacy data rewritten: %s", got[legacy.ID].Data)
	}
	if string(got[future.ID].Data) != string(future.Data) {
		t.Fatalf("future data rewritten: %s", got[future.ID].Data)
	}
	if _, serr := env.callTool(leaderID, "room_read", map[string]any{"roomId": roomID}); serr != nil {
		t.Fatalf("room_read with legacy/future messages: %v", serr)
	}
}
