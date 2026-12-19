package hub

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestMcpRoomMembersWhoamiAndPromptV8 covers room_members over the real MCP
// HTTP endpoint / tools/list, whoami.currentRoomMembers equality, membership
// authorization, unknown rooms, read-only behavior, and prompt-v8 previews for
// leader + secretary.
func TestMcpRoomMembersWhoamiAndPromptV8(t *testing.T) {
	env := newTestEnv(t)
	leaderID, token, roomID := env.createLeader("HTTP Room Leader", "fake", "")
	_, _, otherRoom := env.createLeader("HTTP Other Leader", "fake", "")

	// tools/list exposes room_members with an optional roomId string schema.
	list := env.mcpCall(token, "tools/list", nil)
	tools := list["result"].(map[string]any)["tools"].([]any)
	if len(tools) != wantToolCount {
		t.Fatalf("tools/list count = %d, want %d", len(tools), wantToolCount)
	}
	var roomTool map[string]any
	for _, raw := range tools {
		tool := raw.(map[string]any)
		if tool["name"] == "room_members" {
			roomTool = tool
			break
		}
	}
	if roomTool == nil {
		t.Fatalf("tools/list missing room_members")
	}
	if desc, _ := roomTool["description"].(string); !strings.Contains(desc, "仅房间成员可查") || !strings.Contains(desc, "不写审计") {
		t.Fatalf("room_members description = %q", roomTool["description"])
	}
	schema := roomTool["inputSchema"].(map[string]any)
	props := schema["properties"].(map[string]any)
	if props["roomId"] == nil {
		t.Fatalf("room_members schema properties = %v", props)
	}
	if req, ok := schema["required"]; ok {
		if arr, _ := req.([]any); len(arr) > 0 {
			t.Fatalf("room_members roomId must be optional: required=%v", req)
		}
	}

	// whoami keeps all old keys and adds currentRoomMembers (same compact
	// shape/order as room_members) for the current room.
	whoData, errPayload := env.toolData(token, "whoami", map[string]any{})
	if errPayload != nil {
		t.Fatalf("whoami error: %v", errPayload)
	}
	who := whoData.(map[string]any)
	for _, key := range []string{"agentId", "role", "displayName", "leaderId", "currentRoomId", "currentRoom", "homeRoomId", "roomId", "rooms", "runtime", "model", "status", "currentRoomMembers"} {
		if _, ok := who[key]; !ok {
			t.Fatalf("whoami missing key %q: %v", key, who)
		}
	}
	if who["agentId"] != leaderID || who["roomId"] != roomID || who["currentRoomId"] != roomID || who["homeRoomId"] != roomID {
		t.Fatalf("whoami identity/site = %v", who)
	}
	whoMembers, ok := who["currentRoomMembers"].([]any)
	if !ok || len(whoMembers) != 2 {
		t.Fatalf("whoami currentRoomMembers = %v, want boss + leader", who["currentRoomMembers"])
	}
	boss := whoMembers[0].(map[string]any)
	if boss["role"] != shared.RoleBoss || boss["displayName"] != "Boss" || boss["joinedAt"] == "" {
		t.Fatalf("whoami boss member = %v", boss)
	}
	if _, has := boss["agentId"]; has {
		t.Fatalf("boss member exposed agentId: %v", boss)
	}
	if _, has := boss["status"]; has {
		t.Fatalf("boss member exposed status: %v", boss)
	}
	leaderM := whoMembers[1].(map[string]any)
	if leaderM["role"] != shared.RoleLeader || leaderM["agentId"] != leaderID || leaderM["displayName"] != "HTTP Room Leader" || leaderM["joinedAt"] == "" {
		t.Fatalf("whoami leader member = %v", leaderM)
	}
	if status, _ := leaderM["status"].(string); status == "" {
		t.Fatalf("whoami leader member missing status: %v", leaderM)
	}

	// room_members default current room matches whoami exactly.
	rmData, errPayload := env.toolData(token, "room_members", map[string]any{})
	if errPayload != nil {
		t.Fatalf("room_members default error: %v", errPayload)
	}
	rm := rmData.(map[string]any)
	if rm["roomId"] != roomID {
		t.Fatalf("room_members default roomId = %v, want %s", rm["roomId"], roomID)
	}
	rmMembers, ok := rm["members"].([]any)
	if !ok || !reflect.DeepEqual(rmMembers, whoMembers) {
		t.Fatalf("room_members default = %v, want whoami members %v", rm["members"], whoMembers)
	}
	if raw, _ := json.Marshal(rm); strings.Contains(string(raw), token) || strings.Contains(string(raw), "sessionId") || strings.Contains(string(raw), "config") {
		t.Fatalf("room_members leaked private data: %s", raw)
	}

	// Explicit current roomId works; another leader's room is FORBIDDEN;
	// unknown rooms are NOT_FOUND even for non-members.
	explicitData, errPayload := env.toolData(token, "room_members", map[string]any{"roomId": roomID})
	if errPayload != nil {
		t.Fatalf("room_members explicit error: %v", errPayload)
	}
	if got := explicitData.(map[string]any)["members"]; !reflect.DeepEqual(got, whoMembers) {
		t.Fatalf("room_members explicit = %v, want %v", got, whoMembers)
	}
	if _, errPayload := env.toolData(token, "room_members", map[string]any{"roomId": otherRoom}); errPayload == nil || errPayload["code"] != shared.CodeForbidden {
		t.Fatalf("room_members non-member error = %v, want FORBIDDEN", errPayload)
	}
	if _, errPayload := env.toolData(token, "room_members", map[string]any{"roomId": "room_missing"}); errPayload == nil || errPayload["code"] != shared.CodeNotFound {
		t.Fatalf("room_members unknown room error = %v, want NOT_FOUND", errPayload)
	}

	// Read-only: successful and rejected calls add no audit rows or member rows.
	var auditsBefore, membersBefore int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&auditsBefore); err != nil {
		t.Fatalf("audit count: %v", err)
	}
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM room_members`).Scan(&membersBefore); err != nil {
		t.Fatalf("member count: %v", err)
	}
	_, _ = env.toolData(token, "room_members", map[string]any{})
	_, _ = env.toolData(token, "whoami", map[string]any{})
	_, _ = env.toolData(token, "room_members", map[string]any{"roomId": otherRoom})
	_, _ = env.toolData(token, "room_members", map[string]any{"roomId": "room_missing"})
	var auditsAfter, membersAfter int
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&auditsAfter); err != nil {
		t.Fatalf("audit count after: %v", err)
	}
	if err := env.db.QueryRow(`SELECT COUNT(*) FROM room_members`).Scan(&membersAfter); err != nil {
		t.Fatalf("member count after: %v", err)
	}
	if auditsAfter != auditsBefore || membersAfter != membersBefore {
		t.Fatalf("read calls mutated state: audits %d→%d members %d→%d", auditsBefore, auditsAfter, membersBefore, membersAfter)
	}

	// Prompt preview v7: fixed workflow + prompt-mode folded skills.
	status, body := env.do(http.MethodGet, "/api/v1/agents/"+leaderID+"/prompt-preview", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("leader prompt-preview status=%d body=%v", status, body)
	}
	pd := body["data"].(map[string]any)
	if pd["promptVersion"] != "prompt-v8" {
		t.Fatalf("leader promptVersion = %v, want prompt-v8", pd["promptVersion"])
	}
	previewText, _ := pd["text"].(string)
	for _, want := range []string{
		"Reply first, then work — for leaders and niuma alike.",
		"working/thinking indicator",
		"task-by-task status",
		"`room_members`",
		"`currentRoomMembers`",
		"`requirement_owner`",
		"`requirement_update` cannot change the owner",
		"When you can infer a reasonable answer, decide, state assumptions, proceed, and let the user veto; ask only when truly blocked.",
		"Restate in your own words what you think the user's goals are and what problem they're trying to solve.",
	} {
		if !strings.Contains(previewText, want) {
			t.Fatalf("leader prompt-preview missing %q", want)
		}
	}

	// Meanwhile the secretary gets the same fixed workflow + managing-up.
	status, body = env.do(http.MethodPost, "/api/v1/secretary", env.boss, map[string]any{
		"runtime": "fake", "name": "Old Humpy V7",
	})
	if status != http.StatusOK {
		t.Fatalf("POST /secretary status=%d body=%v", status, body)
	}
	secData := body["data"].(map[string]any)
	secToken, _ := secData["token"].(string)
	if secToken == "" {
		t.Fatalf("secretary create missing token")
	}
	secWhoData, errPayload := env.toolData(secToken, "whoami", map[string]any{})
	if errPayload != nil {
		t.Fatalf("secretary whoami error: %v", errPayload)
	}
	secWho := secWhoData.(map[string]any)
	secMembers, ok := secWho["currentRoomMembers"].([]any)
	if !ok || len(secMembers) != 2 {
		t.Fatalf("secretary currentRoomMembers = %v, want boss + secretary", secWho["currentRoomMembers"])
	}
	if got := secMembers[1].(map[string]any); got["role"] != shared.RoleSecretary || got["agentId"] != "secretary" {
		t.Fatalf("secretary member = %v", got)
	}
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+shared.RoleSecretary+"/prompt-preview", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("secretary prompt-preview status=%d body=%v", status, body)
	}
	spd := body["data"].(map[string]any)
	if spd["promptVersion"] != "prompt-v8" || spd["role"] != shared.RoleSecretary {
		t.Fatalf("secretary preview header = %v/%v", spd["promptVersion"], spd["role"])
	}
	secText, _ := spd["text"].(string)
	for _, want := range []string{
		"Reply first, then work — for leaders and niuma alike.",
		"working/thinking indicator",
		"task-by-task status",
		"`room_members`",
		"`requirement_owner`",
		"When you can infer a reasonable answer, decide, state assumptions, proceed, and let the user veto; ask only when truly blocked.",
		"Restate in your own words what you think the user's goals are and what problem they're trying to solve.",
	} {
		if !strings.Contains(secText, want) {
			t.Fatalf("secretary prompt-preview missing %q", want)
		}
	}
}
