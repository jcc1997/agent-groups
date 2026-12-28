package app

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/whiteboard"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/platform/id"
)

// seedRefProjectIssue creates a project + issue owned by leaderID
// directly in the store (test fixture only; no permission bypass in production
// code paths).
func seedRefProjectIssue(t *testing.T, e *appEnv, leaderID, projectID, issueID string) {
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
	if err := e.store.CreateIssue(ctx, shared.Issue{
		ID: issueID, ProjectID: projectID, Title: "Issue " + issueID,
		OwnerAgentID: leaderID, Status: shared.IssueOpen, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create issue: %v", err)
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
		"messages": []map[string]any{{"kind": "text", "content": []any{""}, "data": map[string]any{"ref": ref}}},
	}
}

func seedRefProjectBoard(t *testing.T, e *appEnv, leaderID, projectID, relPath, text string) {
	t.Helper()
	if _, err := e.app.EditBoardDocument(context.Background(), leaderID, projectID, relPath, []whiteboard.Op{
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: text},
	}); err != nil {
		t.Fatalf("seed board %s: %v", relPath, err)
	}
}

// TestReferenceCardsNormalizeBoardAndKnowledge covers project documents as
// reference cards: a .board.jsonl file and a normal Markdown file use the
// normalized knowledge/project shape, and a file attachment keeps its identity.
// Forged/derived fields and referenced content never survive normalization.
func TestReferenceCardsNormalizeBoardAndKnowledge(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader A")
	const (
		projectID = "proj-ref"
		issueID   = "req-ref"
	)
	seedRefProjectIssue(t, env, leaderID, projectID, issueID)
	seedRefProjectBoard(t, env, leaderID, projectID, "docs/prd.board.jsonl", "BOARD SECRET CONTENT")
	seedRefProjectBoard(t, env, leaderID, projectID, "docs/new.board.jsonl", "NEW BOARD CONTENT")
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
			{"kind": "text", "content": []any{""}, "data": map[string]any{"ref": map[string]any{
				"type": "knowledge", "root": "project", "projectId": projectID, "path": "docs/prd.board.jsonl",
				"label": "  白板  ", "url": "http://evil.example/board", "text": "forged board text",
				"issueId": "req_old", "pageId": "main", "blockId": "b_old",
			}}},
			{"kind": "text", "content": []any{""}, "data": map[string]any{"ref": map[string]any{
				"type": "knowledge", "root": "project", "projectId": projectID, "path": "./refs//card.md",
				"sha256": "forged", "label": longLabel,
			}}},
			{"kind": "text", "content": []any{""}, "data": map[string]any{"ref": map[string]any{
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
	if want := map[string]any{"type": "knowledge", "root": "project", "projectId": projectID, "path": "docs/prd.board.jsonl", "label": "白板"}; !reflect.DeepEqual(ref, want) {
		t.Fatalf("board document ref = %#v, want %#v", ref, want)
	}
	if raw := string(sent[0].Data); strings.Contains(raw, "BOARD SECRET CONTENT") || strings.Contains(raw, "evil.example") || strings.Contains(raw, "forged") || strings.Contains(raw, "issueId") {
		t.Fatalf("board document card copied content/forged fields: %s", raw)
	}
	for _, forged := range []string{"text", "url", "issueId", "pageId", "blockId"} {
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
	stored, found, err := env.store.GetImage(ctx, img.ID)
	if err != nil || !found || stored.RoomID != roomID {
		t.Fatalf("attachment binding = %+v found=%v err=%v, want room %s", stored, found, err, roomID)
	}
}

// TestReferenceCardRejectionsLeaveNoResidue covers permission/existence/path
// failures for project documents including .board.jsonl and legacy board type.
func TestReferenceCardRejectionsLeaveNoResidue(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader A")
	otherLeaderID, _, _ := env.createLeader("Leader B")
	seedRefProjectIssue(t, env, leaderID, "proj-a", "req-a")
	seedRefProjectIssue(t, env, otherLeaderID, "proj-b", "req-b")
	seedRefProjectBoard(t, env, otherLeaderID, "proj-b", "docs/other.board.jsonl", "other board")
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
		{"legacy issue board type removed", leaderID, roomID, map[string]any{"type": "board", "issueId": "req-a", "pageId": "main"}, shared.CodeBadArg},
		{"niuma cannot reference boss knowledge", niumaID, niumaRoom, map[string]any{"type": "knowledge", "root": "boss", "path": "secret.md"}, shared.CodeKnowledgeRootForbidden},
		{"knowledge missing file", leaderID, roomID, map[string]any{"type": "knowledge", "root": "project", "projectId": "proj-a", "path": "missing.md"}, shared.CodeNotFound},
		{"board missing file", leaderID, roomID, map[string]any{"type": "knowledge", "root": "project", "projectId": "proj-a", "path": "docs/missing.board.jsonl"}, shared.CodeNotFound},
		{"knowledge missing project", leaderID, roomID, map[string]any{"type": "knowledge", "root": "project", "projectId": "proj-nope", "path": "docs/other.board.jsonl"}, shared.CodeNotFound},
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

// TestBossReferenceCardNormalized covers Boss messages referencing a project
// .board.jsonl document: normalized knowledge/project ref, no copied content.
func TestBossReferenceCardNormalized(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, roomID := env.createLeader("Leader A")
	seedRefProjectIssue(t, env, leaderID, "proj-boss", "req-boss")
	seedRefProjectBoard(t, env, leaderID, "proj-boss", "docs/prd.board.jsonl", "BOSS BOARD SECRET")
	data := json.RawMessage(`{"ref":{"type":"knowledge","root":"project","projectId":"proj-boss","path":"docs/prd.board.jsonl","url":"http://evil.example","text":"forged"}}`)
	msg, err := env.app.BossSendMessage(context.Background(), roomID, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.Content{}, Data: data,
	})
	if err != nil {
		t.Fatalf("boss reference card: %v", err)
	}
	if msg.Kind != shared.MessageText {
		t.Fatalf("message kind = %s, want text", msg.Kind)
	}
	_, ref := messageDataRef(t, msg)
	if want := map[string]any{"type": "knowledge", "root": "project", "projectId": "proj-boss", "path": "docs/prd.board.jsonl"}; !reflect.DeepEqual(ref, want) {
		t.Fatalf("boss board document ref = %#v, want %#v", ref, want)
	}
	if raw := string(msg.Data); strings.Contains(raw, "BOSS BOARD SECRET") || strings.Contains(raw, "evil.example") || strings.Contains(raw, "forged") {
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
		Content: shared.TextContent("legacy message"), Kind: shared.MessageText,
		Data:      json.RawMessage(`{"legacy":{"nested":[1,2,3]},"images":["data:image/png;base64,AAAA"]}`),
		CreatedAt: now,
	}
	if err := env.store.InsertMessage(ctx, legacy); err != nil {
		t.Fatalf("insert legacy message: %v", err)
	}
	future := shared.Message{
		ID: id.New("msg"), RoomID: roomID, Seq: 2,
		AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss,
		Content: shared.TextContent("future card"), Kind: "future_card",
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

// TestReferenceCardKnowledgeNodeID covers quote cards from a whiteboard node:
// the optional nodeId anchor survives normalization only when it names an
// existing node of a .board.jsonl document.
func TestReferenceCardKnowledgeNodeID(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, roomID := env.createLeader("Leader A")
	const projectID = "proj-anchor"
	seedRefProjectIssue(t, env, leaderID, projectID, "req-anchor")
	seeded, err := env.app.EditBoardDocument(ctx, leaderID, projectID, "docs/prd.board.jsonl", []whiteboard.Op{
		{Op: "insert", Type: whiteboard.TypeMarkdown, Text: "## 待定\n- 冲突以哪边为准？"},
	})
	if err != nil {
		t.Fatalf("seed board: %v", err)
	}
	nodeID := seeded.Changed[0].ID
	if _, err := env.app.docsStore().Write(ctx, files.DocRoot{Kind: "project", ProjectID: projectID}, "notes.md", "# notes"); err != nil {
		t.Fatalf("write markdown: %v", err)
	}
	before := len(roomMessages(t, env, roomID))
	if _, serr := env.callTool(leaderID, "room_say", refSay(roomID, map[string]any{
		"type": "knowledge", "root": "project", "projectId": projectID,
		"path": "docs/prd.board.jsonl", "nodeId": nodeID, "label": "prd · 待定",
	})); serr != nil {
		t.Fatalf("room_say node ref: %v", serr)
	}
	msgs := roomMessages(t, env, roomID)
	if len(msgs) != before+1 {
		t.Fatalf("messages = %d, want %d", len(msgs), before+1)
	}
	_, ref := messageDataRef(t, msgs[len(msgs)-1])
	if want := map[string]any{
		"type": "knowledge", "root": "project", "projectId": projectID,
		"path": "docs/prd.board.jsonl", "nodeId": nodeID, "label": "prd · 待定",
	}; !reflect.DeepEqual(ref, want) {
		t.Fatalf("node ref = %#v, want %#v", ref, want)
	}

	// Non-board knowledge documents keep accepting links with an ignored anchor.
	before = len(roomMessages(t, env, roomID))
	if _, serr := env.callTool(leaderID, "room_say", refSay(roomID, map[string]any{
		"type": "knowledge", "root": "project", "projectId": projectID,
		"path": "notes.md", "nodeId": nodeID,
	})); serr != nil {
		t.Fatalf("room_say markdown anchor ref: %v", serr)
	}
	msgs = roomMessages(t, env, roomID)
	if len(msgs) != before+1 {
		t.Fatalf("messages after markdown anchor = %d, want %d", len(msgs), before+1)
	}
	if _, ref := messageDataRef(t, msgs[len(msgs)-1]); ref["nodeId"] != nil {
		t.Fatalf("markdown ref kept nodeId: %#v", ref)
	}

	cases := []struct {
		name     string
		ref      map[string]any
		wantCode string
	}{
		{"missing node", map[string]any{"type": "knowledge", "root": "project", "projectId": projectID, "path": "docs/prd.board.jsonl", "nodeId": "nffff"}, shared.CodeNotFound},
		{"invalid node id", map[string]any{"type": "knowledge", "root": "project", "projectId": projectID, "path": "docs/prd.board.jsonl", "nodeId": "bad"}, shared.CodeBadArg},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := len(roomMessages(t, env, roomID))
			_, serr := env.callTool(leaderID, "room_say", refSay(roomID, tc.ref))
			if serr == nil || serr.Code != tc.wantCode {
				t.Fatalf("room_say error = %v, want %s", serr, tc.wantCode)
			}
			if after := len(roomMessages(t, env, roomID)); after != before {
				t.Fatalf("rejected node ref left residue: before=%d after=%d", before, after)
			}
		})
	}
}
