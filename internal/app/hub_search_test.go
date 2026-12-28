package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
)

// hubSearchCall invokes hub_search through the production tool path and
// unwraps the node-local tmp spill envelope when the result exceeds the inline
// cap (search results with several hits routinely do).
func hubSearchCall(t *testing.T, e *m7Env, agentID string, args map[string]any) (map[string]any, *shared.Error) {
	t.Helper()
	out, terr := e.callTool(agentID, "hub_search", args)
	if terr != nil {
		return nil, terr
	}
	if truncated, _ := out["truncated"].(bool); truncated {
		dir, _ := out["tmpDir"].(string)
		if dir == "" {
			t.Fatalf("hub_search truncated without tmpDir: %v", out)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "output.txt"))
		if err != nil {
			t.Fatalf("read spilled hub_search output: %v", err)
		}
		var full map[string]any
		if err := json.Unmarshal(raw, &full); err != nil {
			t.Fatalf("decode spilled hub_search output: %v", err)
		}
		return full, nil
	}
	return out, nil
}

func hubSearchRaw(t *testing.T, e *m7Env, agentID string, args map[string]any) map[string]any {
	t.Helper()
	out, terr := hubSearchCall(t, e, agentID, args)
	if terr != nil {
		t.Fatalf("hub_search %s %v: %v", agentID, args, terr)
	}
	return out
}

// hubCallTool invokes a non-search tool and unwraps the node-local tmp spill
// envelope when its result exceeds the inline cap (issue_list with several
// issues routinely does).
func hubCallTool(t *testing.T, e *m7Env, agentID, tool string, args map[string]any) map[string]any {
	t.Helper()
	out, terr := e.callTool(agentID, tool, args)
	if terr != nil {
		t.Fatalf("%s %s %v: %v", tool, agentID, args, terr)
	}
	if truncated, _ := out["truncated"].(bool); truncated {
		dir, _ := out["tmpDir"].(string)
		if dir == "" {
			t.Fatalf("%s truncated without tmpDir: %v", tool, out)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "output.txt"))
		if err != nil {
			t.Fatalf("read spilled %s output: %v", tool, err)
		}
		var full map[string]any
		if err := json.Unmarshal(raw, &full); err != nil {
			t.Fatalf("decode spilled %s output: %v", tool, err)
		}
		return full
	}
	return out
}

func hubMessages(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["messages"].([]any)
	if !ok {
		t.Fatalf("hub_search messages must be an array (got %#v)", out["messages"])
	}
	res := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("hub_search message entry shape = %#v", item)
		}
		res = append(res, m)
	}
	return res
}

func hubDocs(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["docs"].([]any)
	if !ok {
		t.Fatalf("hub_search docs must be an array (got %#v)", out["docs"])
	}
	res := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("hub_search doc entry shape = %#v", item)
		}
		res = append(res, m)
	}
	return res
}

func hubAssertMessageCount(t *testing.T, label string, out map[string]any, want int) []map[string]any {
	t.Helper()
	msgs := hubMessages(t, out)
	if len(msgs) != want {
		t.Fatalf("%s: messages = %d, want %d: %v", label, len(msgs), want, msgs)
	}
	return msgs
}

func hubAssertDocCount(t *testing.T, label string, out map[string]any, want int) []map[string]any {
	t.Helper()
	docs := hubDocs(t, out)
	if len(docs) != want {
		t.Fatalf("%s: docs = %d, want %d: %v", label, len(docs), want, docs)
	}
	return docs
}

func hubAssertNoLeakKeys(t *testing.T, label string, out map[string]any) {
	t.Helper()
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatalf("%s: marshal result: %v", label, err)
	}
	for _, key := range []string{`"viewId"`, `"viewUrl"`, `"bossAuthored"`} {
		if strings.Contains(string(raw), key) {
			t.Fatalf("%s: leaked %s in %s", label, key, raw)
		}
	}
}

func hubWaitDeliveriesSettled(t *testing.T, e *m7Env, agentIDs ...string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for {
		busy := false
		for _, aid := range agentIDs {
			list, err := e.store.ListDeliveriesForAgentAfterSeq(e.ctx, aid, 0, 1000)
			if err != nil {
				t.Fatalf("list deliveries %s: %v", aid, err)
			}
			for _, d := range list {
				if d.Status == shared.DeliveryPending || d.Status == shared.DeliveryDispatched {
					busy = true
					break
				}
			}
		}
		if !busy {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("deliveries did not settle for %v", agentIDs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestHubSearchToolRegistryAndArgs(t *testing.T) {
	e := newM7Env(t)
	if wantToolCount != 72 {
		t.Fatalf("wantToolCount = %d, want 72", wantToolCount)
	}
	specs := e.app.ToolSpecs()
	if len(specs) != wantToolCount {
		t.Fatalf("production tool count = %d, want %d", len(specs), wantToolCount)
	}
	var hub ToolSpec
	count := 0
	for _, spec := range specs {
		if spec.Name == "hub_search" {
			hub = spec
			count++
		}
	}
	if count != 1 {
		t.Fatalf("hub_search registered %d times, want 1", count)
	}
	if strings.TrimSpace(hub.Description) == "" {
		t.Fatalf("hub_search description is empty")
	}
	var schema map[string]any
	if err := json.Unmarshal(hub.InputSchema, &schema); err != nil {
		t.Fatalf("hub_search input schema is not JSON: %v", err)
	}
	if schema["type"] != "object" {
		t.Fatalf("hub_search schema type = %v, want object", schema["type"])
	}
	if ap, ok := schema["additionalProperties"].(bool); !ok || ap {
		t.Fatalf("hub_search additionalProperties = %v, want false", schema["additionalProperties"])
	}
	req, _ := schema["required"].([]any)
	if len(req) != 1 || req[0] != "query" {
		t.Fatalf("hub_search required = %v, want [query]", schema["required"])
	}
	props, _ := schema["properties"].(map[string]any)
	for _, name := range []string{"query", "scope", "projectId", "roomId", "limit"} {
		if _, ok := props[name]; !ok {
			t.Fatalf("hub_search schema missing property %q: %v", name, props)
		}
	}
	scopeProp, _ := props["scope"].(map[string]any)
	enumVals, _ := scopeProp["enum"].([]any)
	enums := map[string]bool{}
	for _, v := range enumVals {
		if s, ok := v.(string); ok {
			enums[s] = true
		}
	}
	for _, want := range []string{"all", "messages", "docs", "issues", "tasks"} {
		if !enums[want] {
			t.Fatalf("hub_search scope enum missing %q: %v", want, scopeProp)
		}
	}
	limitProp, _ := props["limit"].(map[string]any)
	if limitProp["minimum"] != float64(1) || limitProp["maximum"] != float64(100) {
		t.Fatalf("hub_search limit schema = %v, want minimum 1 maximum 100", limitProp)
	}

	// Every role can call hub_search (no role gate): reach argument validation.
	leader, _ := e.createLeader("Registry Leader")
	niuma, _ := e.createNiuma(leader, "Registry Niuma")
	cosID, _ := e.seedCoS()
	for _, actor := range []string{leader, niuma, cosID} {
		if _, terr := hubSearchCall(t, e, actor, map[string]any{"query": "   "}); terr == nil || terr.Code != shared.CodeBadArg {
			t.Fatalf("actor %s blank query: want BAD_ARG, got %v", actor, terr)
		}
	}
	// Strict argument decoding: unknown keys are rejected.
	if _, terr := hubSearchCall(t, e, leader, map[string]any{"query": "x", "bogus": true}); terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("unknown arg: want BAD_ARG, got %v", terr)
	}
}

func TestHubSearchInvalidArgs(t *testing.T) {
	e := newM7Env(t)
	leader, _ := e.createLeader("Args Leader")
	bad := []map[string]any{
		{},
		{"query": ""},
		{"query": "   "},
		{"query": "x", "scope": "rooms"},
		{"query": "x", "scope": "issue"},
		{"query": "x", "scope": "tasks2"},
		{"query": "x", "limit": 0},
		{"query": "x", "limit": 101},
		{"query": "x", "limit": -3},
		{"query": "x", "unknown": "y"},
	}
	for i, args := range bad {
		if _, terr := hubSearchCall(t, e, leader, args); terr == nil || terr.Code != shared.CodeBadArg {
			t.Fatalf("args %d %v: want BAD_ARG, got %v", i, args, terr)
		}
	}
	out := hubSearchRaw(t, e, leader, map[string]any{"query": "no-such-token"})
	if out["scope"] != "all" {
		t.Fatalf("default scope = %v, want all", out["scope"])
	}
	if out["query"] != "no-such-token" {
		t.Fatalf("query echo = %v", out["query"])
	}
	hubAssertMessageCount(t, "empty search messages", out, 0)
	hubAssertDocCount(t, "empty search docs", out, 0)
	hubAssertIssueCount(t, "empty search issues", out, 0)
	hubAssertTaskCount(t, "empty search tasks", out, 0)
}

func TestHubSearchMessageVisibilityAndReadOnly(t *testing.T) {
	e := newM7EnvWindow(t, 20*time.Millisecond)
	leaderA, roomA := e.createLeader("Leader A")
	_, roomB := e.createLeader("Leader B")
	niumaA1, officeA := e.createNiuma(leaderA, "Niuma A1")
	niumaA2, officeA2 := e.createNiuma(leaderA, "Niuma A2")
	if officeA2 != officeA {
		t.Fatalf("niuma office room = %s, want shared %s", officeA2, officeA)
	}
	cosID, _ := e.seedCoS()

	bossViewMsg, err := e.app.BossSendMessage(e.ctx, roomA, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("HUBLEADERALPHA project status"),
		ViewID: "view-hub-search", ViewURL: "/projects/hub-search-view",
	})
	if err != nil {
		t.Fatalf("boss leader-room message: %v", err)
	}
	e.bossSend(roomB, "HUBLEADERBPRIV private room marker")

	officeMention, err := e.app.BossSendMessage(e.ctx, officeA, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("HUBOFFICEMNT1 for niuma one"),
		Mentions: []string{niumaA1},
	})
	if err != nil {
		t.Fatalf("boss office mention message: %v", err)
	}
	officeUnrel, err := e.app.BossSendMessage(e.ctx, officeA, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent("HUBOFFICEUNREL for leader only"),
	})
	if err != nil {
		t.Fatalf("boss office leader-only message: %v", err)
	}

	// Thread: leader root mentions niumaA1 (main message addressed to it), then
	// a leader reply in that thread (niumaA1 becomes a thread follower).
	if _, terr := e.callTool(leaderA, "room_read", map[string]any{"roomId": officeA}); terr != nil {
		t.Fatalf("leader catch up office: %v", terr)
	}
	root := sayInOffice(t, e, leaderA, officeA, "", []string{niumaA1}, "HUBTHREADROOT main mention")
	rootID := messageID(t, root)
	sayInOffice(t, e, leaderA, officeA, rootID, nil, "HUBTHREADPART thread reply")

	// Niuma own message in the office.
	if _, terr := e.callTool(niumaA1, "room_read", map[string]any{"roomId": officeA}); terr != nil {
		t.Fatalf("niuma catch up office: %v", terr)
	}
	sayInOffice(t, e, niumaA1, officeA, "", nil, "HUBNIUMAOWN mine")

	// Settle deliveries, then pin cursors so any write by hub_search is caught.
	hubWaitDeliveriesSettled(t, e, leaderA, niumaA1, niumaA2, cosID)
	sentinel := int64(4242)
	type cursorCheck struct{ agentID, scope string }
	checks := []cursorCheck{
		{leaderA, rooms.RoomScope(roomA)},
		{leaderA, rooms.RoomScope(officeA)},
		{niumaA1, rooms.RoomScope(officeA)},
		{niumaA1, rooms.ThreadScope(rootID)},
	}
	for _, c := range checks {
		if err := e.store.CursorSet(e.ctx, c.agentID, c.scope, sentinel, nowString()); err != nil {
			t.Fatalf("set sentinel cursor %s %s: %v", c.agentID, c.scope, err)
		}
	}

	// Leader sees its own room and the whole office, never another leader's room.
	out := hubSearchRaw(t, e, leaderA, map[string]any{"query": "HUBLEADERALPHA"})
	msgs := hubAssertMessageCount(t, "leader own room", out, 1)
	m := msgs[0]
	roomAObj, _, _ := e.store.GetRoom(e.ctx, roomA)
	if m["roomId"] != roomA || m["roomTitle"] != roomAObj.Title || m["roomKind"] != shared.RoomLeader {
		t.Fatalf("leader room message room fields = %v", m)
	}
	if m["messageId"] != bossViewMsg.ID || int64(m["seq"].(float64)) != bossViewMsg.Seq || m["createdAt"] != bossViewMsg.CreatedAt {
		t.Fatalf("leader room message identity = %v, want id=%s seq=%d at=%s", m, bossViewMsg.ID, bossViewMsg.Seq, bossViewMsg.CreatedAt)
	}
	stored, found, err := e.store.GetMessage(e.ctx, bossViewMsg.ID)
	if err != nil || !found {
		t.Fatalf("get stored message: found=%v err=%v", found, err)
	}
	expectName, expectRole := e.app.messageAuthorNameRole(e.ctx, stored)
	if m["authorId"] != stored.AuthorID || m["authorName"] != expectName || m["authorRole"] != expectRole {
		t.Fatalf("message author fields = %v, want id=%s name=%s role=%s", m, stored.AuthorID, expectName, expectRole)
	}
	if snip, _ := m["snippet"].(string); !strings.Contains(snip, "HUBLEADERALPHA") {
		t.Fatalf("snippet = %q, want match", snip)
	}
	if _, has := m["threadRootId"]; has {
		t.Fatalf("non-thread message carries threadRootId: %v", m)
	}
	allowedMsgFields := map[string]bool{
		"roomId": true, "roomTitle": true, "roomKind": true, "messageId": true, "seq": true,
		"threadRootId": true, "authorId": true, "authorName": true, "authorRole": true,
		"createdAt": true, "snippet": true,
	}
	for k := range m {
		if !allowedMsgFields[k] {
			t.Fatalf("unexpected message result field %q: %v", k, m)
		}
	}
	hubAssertNoLeakKeys(t, "leader room search", out)
	rawOut, _ := json.Marshal(out)
	for _, leak := range []string{"view-hub-search", "/projects/hub-search-view"} {
		if strings.Contains(string(rawOut), leak) {
			t.Fatalf("leader room search leaked page context %q: %s", leak, rawOut)
		}
	}

	hubAssertMessageCount(t, "leader cannot search other leader room",
		hubSearchRaw(t, e, leaderA, map[string]any{"query": "HUBLEADERBPRIV"}), 0)
	hubAssertMessageCount(t, "niuma cannot search other leader room",
		hubSearchRaw(t, e, niumaA1, map[string]any{"query": "HUBLEADERBPRIV"}), 0)

	// Leader sees every office message; niuma only addressed/participating/own.
	hubAssertMessageCount(t, "leader sees office mention",
		hubSearchRaw(t, e, leaderA, map[string]any{"query": "HUBOFFICEMNT1"}), 1)
	hubAssertMessageCount(t, "leader sees office leader-only",
		hubSearchRaw(t, e, leaderA, map[string]any{"query": "HUBOFFICEUNREL"}), 1)
	out = hubSearchRaw(t, e, niumaA1, map[string]any{"query": "HUBOFFICEMNT1"})
	msgs = hubAssertMessageCount(t, "niumaA1 addressed main", out, 1)
	if msgs[0]["messageId"] != officeMention.ID {
		t.Fatalf("niumaA1 addressed message = %v, want %s", msgs[0], officeMention.ID)
	}
	hubAssertMessageCount(t, "niumaA2 not addressed main",
		hubSearchRaw(t, e, niumaA2, map[string]any{"query": "HUBOFFICEMNT1"}), 0)
	hubAssertMessageCount(t, "niumaA1 unrelated office main",
		hubSearchRaw(t, e, niumaA1, map[string]any{"query": "HUBOFFICEUNREL"}), 0)
	hubAssertMessageCount(t, "niumaA2 unrelated office main",
		hubSearchRaw(t, e, niumaA2, map[string]any{"query": "HUBOFFICEUNREL"}), 0)

	out = hubSearchRaw(t, e, niumaA1, map[string]any{"query": "HUBTHREADROOT"})
	msgs = hubAssertMessageCount(t, "niumaA1 thread root addressed main", out, 1)
	if msgs[0]["messageId"] != rootID {
		t.Fatalf("thread root result = %v, want %s", msgs[0], rootID)
	}
	hubAssertMessageCount(t, "niumaA2 thread root not addressed",
		hubSearchRaw(t, e, niumaA2, map[string]any{"query": "HUBTHREADROOT"}), 0)
	out = hubSearchRaw(t, e, niumaA1, map[string]any{"query": "HUBTHREADPART"})
	msgs = hubAssertMessageCount(t, "niumaA1 thread participant", out, 1)
	if msgs[0]["threadRootId"] != rootID {
		t.Fatalf("thread reply result threadRootId = %v, want %s", msgs[0]["threadRootId"], rootID)
	}
	if snip, _ := msgs[0]["snippet"].(string); !strings.Contains(snip, "HUBTHREADPART") {
		t.Fatalf("thread reply snippet = %q, want match", snip)
	}
	hubAssertMessageCount(t, "niumaA2 not thread participant",
		hubSearchRaw(t, e, niumaA2, map[string]any{"query": "HUBTHREADPART"}), 0)

	hubAssertMessageCount(t, "niumaA1 own message",
		hubSearchRaw(t, e, niumaA1, map[string]any{"query": "HUBNIUMAOWN"}), 1)
	hubAssertMessageCount(t, "niumaA2 cannot see niumaA1 own message",
		hubSearchRaw(t, e, niumaA2, map[string]any{"query": "HUBNIUMAOWN"}), 0)

	// CoS reads every office room without being a member.
	if _, found, err := e.store.GetRoomMemberByAgent(e.ctx, officeA, cosID); err != nil || found {
		t.Fatalf("precondition: cos must not be an office member: found=%v err=%v", found, err)
	}
	out = hubSearchRaw(t, e, cosID, map[string]any{"query": "HUBOFFICEMNT1"})
	msgs = hubAssertMessageCount(t, "cos office exception", out, 1)
	if msgs[0]["messageId"] != officeMention.ID {
		t.Fatalf("cos office message = %v, want %s", msgs[0], officeMention.ID)
	}
	if msgs[0]["authorRole"] == shared.RoleBoss {
		t.Fatalf("cos office result exposed Boss author: %v", msgs[0])
	}
	hubAssertNoLeakKeys(t, "cos office search", out)
	hubAssertMessageCount(t, "cos sees office leader-only",
		hubSearchRaw(t, e, cosID, map[string]any{"query": "HUBOFFICEUNREL"}), 1)
	_ = officeUnrel

	// hub_search is read-only: read cursors stayed exactly where they were set.
	for _, c := range checks {
		got, err := e.store.CursorGet(e.ctx, c.agentID, c.scope)
		if err != nil {
			t.Fatalf("get cursor %s %s: %v", c.agentID, c.scope, err)
		}
		if got != sentinel {
			t.Fatalf("hub_search changed cursor %s %s: got %d, want %d", c.agentID, c.scope, got, sentinel)
		}
	}
}

// TestHubSearchTeamLegacyBossAuthorProjectedToCoS verifies hub_search result
// metadata follows the same audience author projection as room summaries and
// gate details: Leader sees a legacy raw-Boss message as CoS-authored, while
// CoS keeps the Boss identity.
func TestHubSearchTeamLegacyBossAuthorProjectedToCoS(t *testing.T) {
	e := newM7Env(t)
	leader, room := e.createLeader("Leader")
	cosID, _ := e.seedCoS()
	legacy := t3cInsertMessage(t, e, room, 1, "", shared.BossMemberID, shared.AuthorBoss, "HUBLEGACYRAW legacy note", nil)

	out := hubSearchRaw(t, e, leader, map[string]any{"query": "HUBLEGACYRAW"})
	msgs := hubAssertMessageCount(t, "leader search legacy Boss", out, 1)
	m := msgs[0]
	if m["messageId"] != legacy.ID || m["authorId"] != cosID || m["authorName"] != "Old Humpy" || m["authorRole"] != shared.RoleCoS {
		t.Fatalf("leader legacy search hit = %v, want CoS author %s/Old Humpy/cos", m, cosID)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(strings.ToLower(string(raw)), "boss") {
		t.Fatalf("leader legacy search leaked Boss: %s", raw)
	}

	cosOut := hubSearchRaw(t, e, cosID, map[string]any{"query": "HUBLEGACYRAW"})
	cosMsgs := hubAssertMessageCount(t, "cos search legacy Boss", cosOut, 1)
	cm := cosMsgs[0]
	if cm["authorId"] != shared.BossMemberID || cm["authorName"] != "Boss" || cm["authorRole"] != shared.RoleBoss {
		t.Fatalf("CoS legacy search hit = %v, want Boss identity", cm)
	}
}

func TestHubSearchRoomScopeAndRequestCards(t *testing.T) {
	e := newM7Env(t)
	leader, leaderRoom := e.createLeader("Leader")
	niuma, office := e.createNiuma(leader, "Niuma")
	cosID, _ := e.seedCoS()
	_, otherRoom := e.createLeader("Other Leader")

	e.bossSend(leaderRoom, "HUBROOMALPHA leader room message")
	e.bossSend(office, "HUBROOMOFFICE office message", niuma)

	// Explicit roomId success returns the documented fields.
	out := hubSearchRaw(t, e, leader, map[string]any{"query": "HUBROOMALPHA", "roomId": leaderRoom})
	msgs := hubAssertMessageCount(t, "explicit room success", out, 1)
	m := msgs[0]
	if m["roomId"] != leaderRoom || m["roomKind"] != shared.RoomLeader {
		t.Fatalf("explicit room result = %v", m)
	}
	roomObj, _, _ := e.store.GetRoom(e.ctx, leaderRoom)
	if m["roomTitle"] != roomObj.Title {
		t.Fatalf("explicit room title = %v, want %s", m["roomTitle"], roomObj.Title)
	}
	if snip, _ := m["snippet"].(string); !strings.Contains(snip, "HUBROOMALPHA") {
		t.Fatalf("explicit room snippet = %q", snip)
	}
	hubAssertNoLeakKeys(t, "explicit room success", out)

	// roomId limits the search to that room only.
	hubAssertMessageCount(t, "roomId excludes other rooms",
		hubSearchRaw(t, e, leader, map[string]any{"query": "HUBROOMOFFICE", "roomId": leaderRoom}), 0)
	hubAssertMessageCount(t, "leader reads own office",
		hubSearchRaw(t, e, leader, map[string]any{"query": "HUBROOMOFFICE", "roomId": office}), 1)

	// Permission and existence errors match room_read.
	if _, terr := hubSearchCall(t, e, leader, map[string]any{"query": "HUBROOMALPHA", "roomId": otherRoom}); terr == nil || terr.Code != shared.CodeForbidden {
		t.Fatalf("leader non-member roomId: want FORBIDDEN, got %v", terr)
	}
	if _, terr := hubSearchCall(t, e, leader, map[string]any{"query": "HUBROOMALPHA", "roomId": "room-missing"}); terr == nil || terr.Code != shared.CodeNotFound {
		t.Fatalf("unknown roomId: want NOT_FOUND, got %v", terr)
	}
	if _, terr := hubSearchCall(t, e, niuma, map[string]any{"query": "HUBROOMALPHA", "roomId": leaderRoom}); terr == nil || terr.Code != shared.CodeForbidden {
		t.Fatalf("niuma non-member roomId: want FORBIDDEN, got %v", terr)
	}
	hubAssertMessageCount(t, "niuma explicit own office",
		hubSearchRaw(t, e, niuma, map[string]any{"query": "HUBROOMOFFICE", "roomId": office}), 1)
	if _, found, err := e.store.GetRoomMemberByAgent(e.ctx, office, cosID); err != nil || found {
		t.Fatalf("precondition: cos must not be an office member: found=%v err=%v", found, err)
	}
	hubAssertMessageCount(t, "cos explicit office exception",
		hubSearchRaw(t, e, cosID, map[string]any{"query": "HUBROOMOFFICE", "roomId": office}), 1)

	// projectId is only validated/search for docs; roomId only for messages.
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "HUBROOMALPHA", "scope": "docs", "roomId": "room-missing"})
	if out["scope"] != "docs" {
		t.Fatalf("scope echo = %v, want docs", out["scope"])
	}
	hubAssertMessageCount(t, "scope docs omits messages", out, 0)
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "HUBROOMALPHA", "scope": "messages", "projectId": "missing-project"})
	hubAssertMessageCount(t, "scope messages ignores projectId", out, 1)
	hubAssertDocCount(t, "scope messages omits docs", out, 0)

	// Request cards: handback body + proposal title/background/desiredResult/body
	// are searchable; image/link/request URLs are not.
	if _, terr := e.callTool(niuma, "room_read", map[string]any{"roomId": office}); terr != nil {
		t.Fatalf("niuma catch up office: %v", terr)
	}
	hb := t5SendRequest(t, e, niuma, office, shared.RequestKindHandback, "HUBHANDBACKBODY done", "https://example.com/hub-handback-url/HUBHANDBACKURL", "")
	hbID, _ := hb["id"].(string)

	if _, terr := e.callTool(leader, "room_read", map[string]any{"roomId": leaderRoom}); terr != nil {
		t.Fatalf("leader catch up leader room: %v", terr)
	}
	proposalProject := t5SeedRequestProject(t, e.ctx, e.store, "HUBPROPOSALPROJECT")
	proposalOut, terr := e.callTool(leader, "room_say", map[string]any{
		"roomId": leaderRoom,
		"messages": []map[string]any{{"kind": "text", "content": []any{
			map[string]any{
				"type": "request", "kind": shared.RequestKindProposal,
				"projectId": proposalProject.ID,
				"body":      "HUBPROPOSALBODY plan", "title": "HUBPROPOSALTITLE",
				"background": "HUBPROPOSALBG why", "desiredResult": "HUBPROPOSALRESULT goal",
				"url": "https://example.com/hub-proposal-url/HUBPROPOSALURL",
			},
		}}},
	})
	if terr != nil {
		t.Fatalf("send proposal request: %v", terr)
	}
	proposalMsg := officeSentMessages(t, proposalOut)[0]
	proposalID, _ := proposalMsg["id"].(string)

	linkOut, terr := e.callTool(leader, "room_say", map[string]any{
		"roomId": leaderRoom,
		"messages": []map[string]any{{"kind": "text", "content": []any{
			"HUBLINKTEXT visible",
			map[string]any{"type": "link", "url": "https://example.com/HUBLINKURL"},
		}}},
	})
	if terr != nil {
		t.Fatalf("send link message: %v", terr)
	}
	_ = officeSentMessages(t, linkOut)

	for _, tc := range []struct {
		label, query, wantID string
	}{
		{"handback body", "hubhandbackbody", hbID},
		{"proposal body", "HUBPROPOSALBODY", proposalID},
		{"proposal title", "HUBPROPOSALTITLE", proposalID},
		{"proposal background", "HUBPROPOSALBG", proposalID},
		{"proposal desiredResult", "HUBPROPOSALRESULT", proposalID},
		{"plain link text", "HUBLINKTEXT", ""},
	} {
		out := hubSearchRaw(t, e, leader, map[string]any{"query": tc.query})
		msgs := hubAssertMessageCount(t, tc.label, out, 1)
		if tc.wantID != "" && msgs[0]["messageId"] != tc.wantID {
			t.Fatalf("%s: messageId = %v, want %s", tc.label, msgs[0]["messageId"], tc.wantID)
		}
		if snip, _ := msgs[0]["snippet"].(string); !strings.Contains(strings.ToUpper(snip), strings.ToUpper(tc.query)) {
			t.Fatalf("%s: snippet = %q, want match", tc.label, snip)
		}
		hubAssertNoLeakKeys(t, tc.label, out)
	}
	for _, tc := range []struct{ label, query string }{
		{"handback url", "HUBHANDBACKURL"},
		{"proposal url", "HUBPROPOSALURL"},
		{"link url", "HUBLINKURL"},
	} {
		hubAssertMessageCount(t, tc.label+" excluded",
			hubSearchRaw(t, e, leader, map[string]any{"query": tc.query}), 0)
	}
}

func TestHubSearchDocsGlobalAndScoped(t *testing.T) {
	e := newM7Env(t)
	leader, _ := e.createLeader("Leader Doc")
	otherLeader, _ := e.createLeader("Other Leader Doc")
	niuma, _ := e.createNiuma(leader, "Niuma Doc")
	cosID, _ := e.seedCoS()

	p1Out, perr := e.createProjectAsBoss(t, map[string]any{"name": "Project One"})
	if perr != nil {
		t.Fatalf("create project one: %v", perr)
	}
	p1, _ := p1Out["id"].(string)
	p2Out, perr := e.createProjectAsBoss(t, map[string]any{"name": "Project Two"})
	if perr != nil {
		t.Fatalf("create project two: %v", perr)
	}
	p2, _ := p2Out["id"].(string)
	if p1 == "" || p2 == "" {
		t.Fatalf("project ids = %q / %q", p1, p2)
	}

	writeKB := func(actor, project, path, content string) {
		t.Helper()
		if _, terr := e.callTool(actor, "kb_write", map[string]any{
			"projectId": project, "path": path, "content": content,
		}); terr != nil {
			t.Fatalf("kb_write %s %s: %v", project, path, terr)
		}
	}
	writeKB(leader, p1, "docs/alpha.md", "# Alpha\n\nHUBDOCTOKEN one HUBDOCTOKENONE\n")
	writeKB(leader, p1, "docs/extra.md", "# Extra\n\nHUBDOCTOKEN extra HUBDOCTOKENONE\n")
	writeKB(leader, p2, "docs/beta.md", "# Beta\n\nHUBDOCTOKEN two HUBDOCTOKENTWO\n")

	writeDoc := func(actor, root, path, content string) {
		t.Helper()
		if _, terr := e.callTool(actor, "knowledge_write", map[string]any{
			"root": root, "path": path, "content": content,
		}); terr != nil {
			t.Fatalf("knowledge_write root=%s %s: %v", root, path, terr)
		}
	}
	writeDoc(leader, "boss", "prefs.md", "# Boss preferences\n\nHUBDOCBOSSROOT preference\n")
	writeDoc(leader, "agent", "notes/leader.md", "# Leader notes\n\nHUBDOCLEADEROWN own\n")
	writeDoc(otherLeader, "agent", "notes/other.md", "# Other notes\n\nHUBDOCOTHEROWN other\n")
	writeDoc(niuma, "agent", "notes/niuma.md", "# Niuma notes\n\nHUBDOCNIUMAOWN mine\n")

	// Global project docs: all projects in ListProjects order, no message hits.
	out := hubSearchRaw(t, e, leader, map[string]any{"query": "HUBDOCTOKEN"})
	hubAssertMessageCount(t, "docs-only query messages", out, 0)
	docs := hubAssertDocCount(t, "global project docs", out, 3)
	projects, err := e.store.ListProjects(e.ctx)
	if err != nil {
		t.Fatalf("list projects: %v", err)
	}
	expectedOrder := []string{}
	for _, p := range projects {
		hits, kerr := e.store.KBSearch(e.ctx, p.ID, "HUBDOCTOKEN", 20)
		if kerr != nil {
			t.Fatalf("kb search %s: %v", p.ID, kerr)
		}
		for range hits {
			expectedOrder = append(expectedOrder, p.ID)
		}
	}
	actualOrder := make([]string, 0, len(docs))
	for _, d := range docs {
		if d["source"] != "project" {
			t.Fatalf("global doc source = %v, want project: %v", d["source"], d)
		}
		pid, _ := d["projectId"].(string)
		actualOrder = append(actualOrder, pid)
		wantName := ""
		if pid == p1 {
			wantName = "Project One"
		} else if pid == p2 {
			wantName = "Project Two"
		}
		if d["projectName"] != wantName {
			t.Fatalf("global doc projectName = %v, want %s", d["projectName"], wantName)
		}
		if snip, ok := d["snippet"].(string); !ok || snip == "" || !strings.Contains(snip, "HUBDO") {
			t.Fatalf("global doc snippet = %q, want match context", snip)
		}
		if _, hasLine := d["line"]; hasLine {
			t.Fatalf("project doc should not carry line: %v", d)
		}
		for k := range d {
			switch k {
			case "source", "projectId", "projectName", "path", "snippet", "line":
			default:
				t.Fatalf("unexpected doc result field %q: %v", k, d)
			}
		}
	}
	if !reflect.DeepEqual(actualOrder, expectedOrder) {
		t.Fatalf("global doc project order = %v, want ListProjects order %v", actualOrder, expectedOrder)
	}

	// projectId scopes docs to that project only.
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "HUBDOCTOKEN", "projectId": p1})
	docs = hubAssertDocCount(t, "project-scoped docs", out, 2)
	for _, d := range docs {
		if d["source"] != "project" || d["projectId"] != p1 || d["projectName"] != "Project One" {
			t.Fatalf("project-scoped doc = %v", d)
		}
	}
	if _, terr := hubSearchCall(t, e, leader, map[string]any{"query": "HUBDOCTOKEN", "projectId": "missing-project"}); terr == nil || terr.Code != shared.CodeNotFound {
		t.Fatalf("unknown projectId: want NOT_FOUND, got %v", terr)
	}

	// Boss root: visible to Leader and CoS, skipped for Niuma.
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "HUBDOCBOSSROOT"})
	docs = hubAssertDocCount(t, "leader boss root", out, 1)
	if docs[0]["source"] != "boss" || docs[0]["path"] != "prefs.md" {
		t.Fatalf("boss root doc = %v", docs[0])
	}
	if snip, _ := docs[0]["snippet"].(string); !strings.Contains(snip, "HUBDOCBOSSROOT") {
		t.Fatalf("boss root snippet = %q", snip)
	}
	if _, hasProject := docs[0]["projectId"]; hasProject {
		t.Fatalf("boss root doc carries projectId: %v", docs[0])
	}
	hubAssertDocCount(t, "cos boss root",
		hubSearchRaw(t, e, cosID, map[string]any{"query": "HUBDOCBOSSROOT"}), 1)
	hubAssertDocCount(t, "niuma skips boss root",
		hubSearchRaw(t, e, niuma, map[string]any{"query": "HUBDOCBOSSROOT"}), 0)

	// Agent root: only the caller's own root; never another agent's.
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "HUBDOCLEADEROWN"})
	docs = hubAssertDocCount(t, "leader own agent root", out, 1)
	if docs[0]["source"] != "agent" || docs[0]["path"] != "notes/leader.md" {
		t.Fatalf("leader agent root doc = %v", docs[0])
	}
	hubAssertDocCount(t, "other leader cannot see leader agent root",
		hubSearchRaw(t, e, otherLeader, map[string]any{"query": "HUBDOCLEADEROWN"}), 0)
	hubAssertDocCount(t, "leader cannot see other leader agent root",
		hubSearchRaw(t, e, leader, map[string]any{"query": "HUBDOCOTHEROWN"}), 0)
	out = hubSearchRaw(t, e, otherLeader, map[string]any{"query": "HUBDOCOTHEROWN"})
	docs = hubAssertDocCount(t, "other leader own agent root", out, 1)
	if docs[0]["source"] != "agent" || docs[0]["path"] != "notes/other.md" {
		t.Fatalf("other leader agent root doc = %v", docs[0])
	}
	out = hubSearchRaw(t, e, niuma, map[string]any{"query": "HUBDOCNIUMAOWN"})
	docs = hubAssertDocCount(t, "niuma own agent root", out, 1)
	if docs[0]["source"] != "agent" || docs[0]["path"] != "notes/niuma.md" {
		t.Fatalf("niuma agent root doc = %v", docs[0])
	}
	hubAssertDocCount(t, "leader cannot see niuma agent root",
		hubSearchRaw(t, e, leader, map[string]any{"query": "HUBDOCNIUMAOWN"}), 0)
	hubAssertDocCount(t, "niuma cannot see leader agent root",
		hubSearchRaw(t, e, niuma, map[string]any{"query": "HUBDOCLEADEROWN"}), 0)

	// Scope filters: docs sees project knowledge for Niuma too; messages is [].
	out = hubSearchRaw(t, e, niuma, map[string]any{"query": "HUBDOCTOKEN", "scope": "docs"})
	hubAssertDocCount(t, "niuma project docs", out, 3)
	hubAssertMessageCount(t, "scope docs niuma messages", out, 0)
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "HUBDOCLEADEROWN", "scope": "messages"})
	hubAssertDocCount(t, "scope messages docs", out, 0)
	hubAssertMessageCount(t, "scope messages messages", out, 0)
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "HUBDOCLEADEROWN", "scope": "docs"})
	hubAssertDocCount(t, "scope docs own agent root", out, 1)
	hubAssertMessageCount(t, "scope docs messages", out, 0)

	// projectId limits docs to the project (boss root excluded).
	hubAssertDocCount(t, "projectId excludes boss root",
		hubSearchRaw(t, e, leader, map[string]any{"query": "HUBDOCBOSSROOT", "projectId": p1}), 0)
	// scope=docs ignores an invalid roomId.
	hubAssertDocCount(t, "scope docs ignores roomId",
		hubSearchRaw(t, e, leader, map[string]any{"query": "HUBDOCTOKEN", "scope": "docs", "roomId": "room-missing"}), 3)
}

func TestHubSearchSnippetRuneSafeAndBounded(t *testing.T) {
	e := newM7Env(t)
	leader, leaderRoom := e.createLeader("Leader Snippet")
	marker := "HUB中文检索词"
	e.bossSend(leaderRoom, strings.Repeat("前", 100)+marker+strings.Repeat("后", 200))

	out := hubSearchRaw(t, e, leader, map[string]any{"query": "hub中文检索词"})
	msgs := hubAssertMessageCount(t, "chinese snippet", out, 1)
	snip, _ := msgs[0]["snippet"].(string)
	if !utf8.ValidString(snip) {
		t.Fatalf("snippet is not valid UTF-8: %q", snip)
	}
	if n := utf8.RuneCountInString(snip); n > hubSearchSnippetRunes {
		t.Fatalf("snippet rune count = %d, want <= %d", n, hubSearchSnippetRunes)
	}
	if !strings.Contains(strings.ToLower(snip), strings.ToLower(marker)) {
		t.Fatalf("snippet = %q, want match %q inside", snip, marker)
	}
}

func TestHubSearchLimitAndMessageOrder(t *testing.T) {
	e := newM7Env(t)
	leader, leaderRoom := e.createLeader("Leader Limit")
	sent := make([]shared.Message, 0, 3)
	for i := 0; i < 3; i++ {
		msg, err := e.app.BossSendMessage(e.ctx, leaderRoom, shared.BossMessageInput{
			Kind: shared.MessageText, Content: shared.TextContent(fmt.Sprintf("HUBLIMITMSG%d HUBLIMITTOKEN", i+1)),
		})
		if err != nil {
			t.Fatalf("send message %d: %v", i, err)
		}
		sent = append(sent, msg)
	}
	p1Out, perr := e.createProjectAsBoss(t, map[string]any{"name": "Limit One"})
	if perr != nil {
		t.Fatalf("create project one: %v", perr)
	}
	p1, _ := p1Out["id"].(string)
	p2Out, perr := e.createProjectAsBoss(t, map[string]any{"name": "Limit Two"})
	if perr != nil {
		t.Fatalf("create project two: %v", perr)
	}
	p2, _ := p2Out["id"].(string)
	for _, d := range []struct{ project, path string }{
		{p1, "a.md"}, {p1, "b.md"}, {p2, "c.md"},
	} {
		if _, terr := e.callTool(leader, "kb_write", map[string]any{
			"projectId": d.project, "path": d.path, "content": "HUBLIMITTOKEN " + d.path + "\n",
		}); terr != nil {
			t.Fatalf("kb_write %s/%s: %v", d.project, d.path, terr)
		}
	}

	// Defaults: scope=all, limit=20; results sorted createdAt desc, seq desc.
	out := hubSearchRaw(t, e, leader, map[string]any{"query": "HUBLIMITTOKEN"})
	if out["scope"] != "all" || out["query"] != "HUBLIMITTOKEN" {
		t.Fatalf("default response envelope = %v", out)
	}
	msgs := hubAssertMessageCount(t, "default messages", out, 3)
	hubAssertDocCount(t, "default docs", out, 3)
	for i := 1; i < len(msgs); i++ {
		prevAt, curAt := msgs[i-1]["createdAt"].(string), msgs[i]["createdAt"].(string)
		prevSeq, curSeq := int64(msgs[i-1]["seq"].(float64)), int64(msgs[i]["seq"].(float64))
		if prevAt < curAt || (prevAt == curAt && prevSeq < curSeq) {
			t.Fatalf("messages not ordered createdAt desc / seq desc: %v", msgs)
		}
	}
	if int64(msgs[0]["seq"].(float64)) != sent[2].Seq || int64(msgs[2]["seq"].(float64)) != sent[0].Seq {
		t.Fatalf("message order seqs = %v, want %d..%d", msgs, sent[2].Seq, sent[0].Seq)
	}

	// limit applies to messages and docs separately.
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "HUBLIMITTOKEN", "limit": 2})
	msgs = hubAssertMessageCount(t, "limit 2 messages", out, 2)
	hubAssertDocCount(t, "limit 2 docs", out, 2)
	if int64(msgs[0]["seq"].(float64)) != sent[2].Seq || int64(msgs[1]["seq"].(float64)) != sent[1].Seq {
		t.Fatalf("limit 2 message seqs = %v, want %d,%d", msgs, sent[2].Seq, sent[1].Seq)
	}
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "HUBLIMITTOKEN", "limit": 1, "scope": "messages"})
	msgs = hubAssertMessageCount(t, "scope messages limit 1", out, 1)
	hubAssertDocCount(t, "scope messages omits docs", out, 0)
	if int64(msgs[0]["seq"].(float64)) != sent[2].Seq {
		t.Fatalf("limit 1 newest message seq = %v, want %d", msgs[0]["seq"], sent[2].Seq)
	}
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "HUBLIMITTOKEN", "limit": 1, "scope": "docs"})
	hubAssertDocCount(t, "scope docs limit 1", out, 1)
	hubAssertMessageCount(t, "scope docs omits messages", out, 0)
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "HUBLIMITTOKEN", "limit": 2, "projectId": p1})
	hubAssertDocCount(t, "project limit 2", out, 2)
}

func hubIssues(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["issues"].([]any)
	if !ok {
		t.Fatalf("hub_search issues must be an array (got %#v)", out["issues"])
	}
	res := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("hub_search issue entry shape = %#v", item)
		}
		res = append(res, m)
	}
	return res
}

func hubTasks(t *testing.T, out map[string]any) []map[string]any {
	t.Helper()
	raw, ok := out["tasks"].([]any)
	if !ok {
		t.Fatalf("hub_search tasks must be an array (got %#v)", out["tasks"])
	}
	res := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("hub_search task entry shape = %#v", item)
		}
		res = append(res, m)
	}
	return res
}

func hubAssertIssueCount(t *testing.T, label string, out map[string]any, want int) []map[string]any {
	t.Helper()
	issues := hubIssues(t, out)
	if len(issues) != want {
		t.Fatalf("%s: issues = %d, want %d: %v", label, len(issues), want, issues)
	}
	return issues
}

func hubAssertTaskCount(t *testing.T, label string, out map[string]any, want int) []map[string]any {
	t.Helper()
	tasks := hubTasks(t, out)
	if len(tasks) != want {
		t.Fatalf("%s: tasks = %d, want %d: %v", label, len(tasks), want, tasks)
	}
	return tasks
}

func hubCreateIssue(t *testing.T, e *m7Env, cosID, projectID, title, goal, frame, ownerID string) map[string]any {
	t.Helper()
	args := map[string]any{"projectId": projectID, "title": title}
	if goal != "" {
		args["goal"] = goal
	}
	if frame != "" {
		args["frame"] = frame
	}
	if ownerID != "" {
		args["ownerAgentId"] = ownerID
	}
	return hubCallTool(t, e, cosID, "issue_create", args)
}

func hubCreateTask(t *testing.T, e *m7Env, actorID, issueID, title, description, criteria, brief string) map[string]any {
	t.Helper()
	args := map[string]any{"issueId": issueID, "title": title}
	if description != "" {
		args["description"] = description
	}
	if criteria != "" {
		args["completionCriteria"] = criteria
	}
	if brief != "" {
		args["brief"] = brief
	}
	return hubCallTool(t, e, actorID, "task_create", args)
}

func hubToolIDs(t *testing.T, raw any, key string) []string {
	t.Helper()
	m, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("tool result is not an object: %#v", raw)
	}
	list, ok := m[key].([]any)
	if !ok {
		t.Fatalf("tool result %q must be an array: %#v", key, m[key])
	}
	ids := make([]string, 0, len(list))
	for _, item := range list {
		entry, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("tool result %s entry = %#v", key, item)
		}
		id, _ := entry["id"].(string)
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func hubSortedIDs(entries []map[string]any, key string) []string {
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		id, _ := entry[key].(string)
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func TestHubSearchIssuesAndTasks(t *testing.T) {
	e := newM7Env(t)
	leader, _ := e.createLeader("Leader Issue Search")
	levelNiuma, _ := e.createNiuma(leader, "Niuma Issue Search")
	cosID, _ := e.seedCoS()
	_ = levelNiuma

	p1Out, perr := e.createProjectAsBoss(t, map[string]any{"name": "Search One"})
	if perr != nil {
		t.Fatalf("create project one: %v", perr)
	}
	p1, _ := p1Out["id"].(string)
	p2Out, perr := e.createProjectAsBoss(t, map[string]any{"name": "Search Two"})
	if perr != nil {
		t.Fatalf("create project two: %v", perr)
	}
	p2, _ := p2Out["id"].(string)

	issue1 := hubCreateIssue(t, e, cosID, p1, "HubIssueAlpha rebuild", "goals HUBISSUEGOAL", "frame HUBISSUEFRAME", leader)
	issue2 := hubCreateIssue(t, e, cosID, p1, "Second issue HUBISSUENUM", "", "", "")
	issueArchived := hubCreateIssue(t, e, cosID, p1, "HubIssueArchived HUBISSUEARCHIVED", "", "", "")
	issueP2 := hubCreateIssue(t, e, cosID, p2, "HubIssueAlpha in second project", "", "", "")
	for _, issue := range []map[string]any{issueArchived} {
		id, _ := issue["id"].(string)
		hubCallTool(t, e, cosID, "issue_update", map[string]any{"issueId": id, "status": "cancelled"})
		hubCallTool(t, e, cosID, "issue_update", map[string]any{"issueId": id, "archived": true})
	}
	issue1ID, _ := issue1["id"].(string)
	issue2ID, _ := issue2["id"].(string)
	issueArchivedID, _ := issueArchived["id"].(string)
	issueP2ID, _ := issueP2["id"].(string)

	task1 := hubCreateTask(t, e, cosID, issue1ID, "Task one", "task desc HUBTASKDESC", "criteria HUBTASKCRIT", "brief HUBTASKBRIEF")
	task2 := hubCreateTask(t, e, cosID, issue1ID, "HubTaskAlpha second", "", "", "")
	taskArchived := hubCreateTask(t, e, cosID, issueArchivedID, "HubTaskArchived HUBTASKARCHIVED", "", "", "")
	taskP2 := hubCreateTask(t, e, cosID, issueP2ID, "HubTaskAlpha in second project", "", "", "")
	task1ID, _ := task1["id"].(string)
	task2ID, _ := task2["id"].(string)
	_ = taskArchived
	taskP2ID, _ := taskP2["id"].(string)

	// Case-insensitive title search, scope=issues only.
	out := hubSearchRaw(t, e, leader, map[string]any{"query": "hubissuealpha", "scope": "issues"})
	if out["scope"] != "issues" {
		t.Fatalf("scope echo = %v, want issues", out["scope"])
	}
	hubAssertMessageCount(t, "scope issues messages", out, 0)
	hubAssertDocCount(t, "scope issues docs", out, 0)
	hubAssertTaskCount(t, "scope issues tasks", out, 0)
	issues := hubAssertIssueCount(t, "scope issues hits", out, 2)
	gotIDs := hubSortedIDs(issues, "issueId")
	wantIDs := []string{issue1ID, issueP2ID}
	sort.Strings(wantIDs)
	if !reflect.DeepEqual(gotIDs, wantIDs) {
		t.Fatalf("issue hits = %v, want %v", gotIDs, wantIDs)
	}
	allowedIssueFields := map[string]bool{
		"projectId": true, "projectName": true, "issueId": true, "number": true, "title": true,
		"status": true, "priority": true, "track": true, "ownerAgentId": true, "snippet": true,
	}
	for _, hit := range issues {
		for k := range hit {
			if !allowedIssueFields[k] {
				t.Fatalf("unexpected issue result field %q: %v", k, hit)
			}
		}
		if snip, _ := hit["snippet"].(string); !strings.Contains(strings.ToLower(snip), "hubissuealpha") {
			t.Fatalf("issue snippet = %q, want match", snip)
		}
		if hit["issueId"] == issue1ID {
			if hit["projectId"] != p1 || hit["projectName"] != "Search One" {
				t.Fatalf("issue1 project fields = %v", hit)
			}
			if hit["number"] != float64(1) || hit["title"] != "HubIssueAlpha rebuild" {
				t.Fatalf("issue1 identity = %v", hit)
			}
			if hit["status"] != "draft" || hit["priority"] != "medium" || hit["ownerAgentId"] != leader {
				t.Fatalf("issue1 state fields = %v", hit)
			}
		}
	}
	for i := 1; i < len(issues); i++ {
		prevPID, curPID := issues[i-1]["projectId"].(string), issues[i]["projectId"].(string)
		prevNum, curNum := issues[i-1]["number"].(float64), issues[i]["number"].(float64)
		if prevPID > curPID || (prevPID == curPID && prevNum > curNum) {
			t.Fatalf("issues not ordered by projectId then number: %v", issues)
		}
	}

	// Goal and frame are searched too; archived issues stay hidden by default.
	for _, tc := range []struct {
		label, query, wantID string
	}{
		{"goal lower", "hubissuegoal", issue1ID},
		{"frame upper", "HUBISSUEFRAME", issue1ID},
		{"issue number token", "HUBISSUENUM", issue2ID},
	} {
		out := hubSearchRaw(t, e, leader, map[string]any{"query": tc.query, "scope": "issues"})
		hits := hubAssertIssueCount(t, tc.label, out, 1)
		if hits[0]["issueId"] != tc.wantID {
			t.Fatalf("%s: issueId = %v, want %s", tc.label, hits[0]["issueId"], tc.wantID)
		}
		if snip, _ := hits[0]["snippet"].(string); !strings.Contains(strings.ToLower(snip), strings.ToLower(tc.query)) {
			t.Fatalf("%s: snippet = %q, want match", tc.label, snip)
		}
	}
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "HUBISSUEARCHIVED", "scope": "issues"})
	hubAssertIssueCount(t, "archived issue excluded", out, 0)
	hubAssertTaskCount(t, "archived issue task excluded", hubSearchRaw(t, e, leader, map[string]any{"query": "HUBTASKARCHIVED"}), 0)

	// issue number matching: "#2" and "2" both match issue #2; unknown number matches nothing.
	for _, query := range []string{"#2", "2"} {
		out := hubSearchRaw(t, e, leader, map[string]any{"query": query, "scope": "issues", "projectId": p1})
		hits := hubAssertIssueCount(t, "issue number "+query, out, 1)
		if hits[0]["issueId"] != issue2ID {
			t.Fatalf("issue number %s = %v, want %s", query, hits[0]["issueId"], issue2ID)
		}
	}
	hubAssertIssueCount(t, "unknown issue number",
		hubSearchRaw(t, e, leader, map[string]any{"query": "#99", "scope": "issues", "projectId": p1}), 0)

	// issue_list default hides the same archived issue (and includeArchived shows it).
	listed := hubCallTool(t, e, leader, "issue_list", map[string]any{"projectId": p1})
	listedIDs := hubToolIDs(t, listed, "issues")
	if containsString(listedIDs, issueArchivedID) {
		t.Fatalf("precondition: issue_list default should exclude archived issue: %v", listedIDs)
	}
	listedArchived := hubCallTool(t, e, leader, "issue_list", map[string]any{"projectId": p1, "includeArchived": true})
	if !containsString(hubToolIDs(t, listedArchived, "issues"), issueArchivedID) {
		t.Fatalf("precondition: issue_list includeArchived should include archived issue")
	}

	// Task title search, case-insensitive, scope=tasks only.
	out = hubSearchRaw(t, e, leader, map[string]any{"query": "hubtaskalpha", "scope": "tasks"})
	hubAssertMessageCount(t, "scope tasks messages", out, 0)
	hubAssertDocCount(t, "scope tasks docs", out, 0)
	hubAssertIssueCount(t, "scope tasks issues", out, 0)
	tasks := hubAssertTaskCount(t, "scope tasks hits", out, 2)
	gotTaskIDs := hubSortedIDs(tasks, "taskId")
	wantTaskIDs := []string{task2ID, taskP2ID}
	sort.Strings(wantTaskIDs)
	if !reflect.DeepEqual(gotTaskIDs, wantTaskIDs) {
		t.Fatalf("task hits = %v, want %v", gotTaskIDs, wantTaskIDs)
	}
	allowedTaskFields := map[string]bool{
		"projectId": true, "projectName": true, "issueId": true, "issueNumber": true,
		"taskId": true, "number": true, "title": true, "status": true, "ownerAgentId": true, "snippet": true,
	}
	for _, hit := range tasks {
		for k := range hit {
			if !allowedTaskFields[k] {
				t.Fatalf("unexpected task result field %q: %v", k, hit)
			}
		}
		if snip, _ := hit["snippet"].(string); !strings.Contains(strings.ToLower(snip), "hubtaskalpha") {
			t.Fatalf("task snippet = %q, want match", snip)
		}
		if hit["taskId"] == task2ID {
			if hit["projectId"] != p1 || hit["projectName"] != "Search One" || hit["issueId"] != issue1ID {
				t.Fatalf("task2 scope fields = %v", hit)
			}
			if hit["issueNumber"] != float64(1) || hit["number"] != float64(2) || hit["status"] != "backlog" {
				t.Fatalf("task2 identity fields = %v", hit)
			}
		}
	}
	for i := 1; i < len(tasks); i++ {
		prevPID, curPID := tasks[i-1]["projectId"].(string), tasks[i]["projectId"].(string)
		prevIssueNum, curIssueNum := tasks[i-1]["issueNumber"].(float64), tasks[i]["issueNumber"].(float64)
		prevNum, curNum := tasks[i-1]["number"].(float64), tasks[i]["number"].(float64)
		ordered := prevPID < curPID ||
			(prevPID == curPID && prevIssueNum < curIssueNum) ||
			(prevPID == curPID && prevIssueNum == curIssueNum && prevNum <= curNum)
		if !ordered {
			t.Fatalf("tasks not ordered by projectId, issueNumber, number: %v", tasks)
		}
	}

	// Task description, completionCriteria and brief are searched too.
	for _, tc := range []struct {
		label, query, wantID string
	}{
		{"task description lower", "hubtaskdesc", task1ID},
		{"task criteria lower", "hubtaskcrit", task1ID},
		{"task brief lower", "hubtaskbrief", task1ID},
	} {
		out := hubSearchRaw(t, e, leader, map[string]any{"query": tc.query, "scope": "tasks"})
		hits := hubAssertTaskCount(t, tc.label, out, 1)
		if hits[0]["taskId"] != tc.wantID {
			t.Fatalf("%s: taskId = %v, want %s", tc.label, hits[0]["taskId"], tc.wantID)
		}
		if snip, _ := hits[0]["snippet"].(string); !strings.Contains(strings.ToLower(snip), tc.query) {
			t.Fatalf("%s: snippet = %q, want match", tc.label, snip)
		}
	}

	// limit caps issues and tasks separately; empty results are [] not null.
	hubAssertIssueCount(t, "issue limit 1",
		hubSearchRaw(t, e, leader, map[string]any{"query": "hubissuealpha", "scope": "issues", "limit": 1}), 1)
	hubAssertTaskCount(t, "task limit 1",
		hubSearchRaw(t, e, leader, map[string]any{"query": "hubtaskalpha", "scope": "tasks", "limit": 1}), 1)
	hubAssertIssueCount(t, "empty issue search",
		hubSearchRaw(t, e, leader, map[string]any{"query": "no-such-xyz", "scope": "issues"}), 0)
	hubAssertTaskCount(t, "empty task search",
		hubSearchRaw(t, e, leader, map[string]any{"query": "no-such-xyz", "scope": "tasks"}), 0)
}

func TestHubSearchIssuesTasksScopeAllAndFilters(t *testing.T) {
	e := newM7Env(t)
	leader, leaderRoom := e.createLeader("Leader Mix")
	_, office := e.createNiuma(leader, "Niuma Mix")
	cosID, _ := e.seedCoS()
	const token = "HUBSRCHMIXTOKEN"

	p1Out, perr := e.createProjectAsBoss(t, map[string]any{"name": "Mix One"})
	if perr != nil {
		t.Fatalf("create project one: %v", perr)
	}
	p1, _ := p1Out["id"].(string)
	p2Out, perr := e.createProjectAsBoss(t, map[string]any{"name": "Mix Two"})
	if perr != nil {
		t.Fatalf("create project two: %v", perr)
	}
	p2, _ := p2Out["id"].(string)

	e.bossSend(leaderRoom, token+" message one")
	e.bossSend(leaderRoom, token+" message two")
	for _, project := range []string{p1, p2} {
		if _, terr := e.callTool(leader, "kb_write", map[string]any{
			"projectId": project, "path": "docs/mix.md", "content": "# Mix\n\n" + token + " doc\n",
		}); terr != nil {
			t.Fatalf("kb_write %s: %v", project, terr)
		}
		issue := hubCreateIssue(t, e, cosID, project, token+" issue", "", "", "")
		issueID, _ := issue["id"].(string)
		hubCreateTask(t, e, cosID, issueID, token+" task", "", "", "")
	}

	// scope=all returns all four arrays, backwards-compatible fields included.
	out := hubSearchRaw(t, e, leader, map[string]any{"query": token})
	if out["scope"] != "all" {
		t.Fatalf("default scope = %v, want all", out["scope"])
	}
	hubAssertMessageCount(t, "all messages", out, 2)
	hubAssertDocCount(t, "all docs", out, 2)
	hubAssertIssueCount(t, "all issues", out, 2)
	hubAssertTaskCount(t, "all tasks", out, 2)

	// limit applies to each of the four arrays separately.
	out = hubSearchRaw(t, e, leader, map[string]any{"query": token, "limit": 1})
	hubAssertMessageCount(t, "limit 1 messages", out, 1)
	hubAssertDocCount(t, "limit 1 docs", out, 1)
	hubAssertIssueCount(t, "limit 1 issues", out, 1)
	hubAssertTaskCount(t, "limit 1 tasks", out, 1)

	// scope=issues / scope=tasks omit the other arrays.
	out = hubSearchRaw(t, e, leader, map[string]any{"query": token, "scope": "issues"})
	hubAssertIssueCount(t, "scope issues issues", out, 2)
	hubAssertMessageCount(t, "scope issues messages", out, 0)
	hubAssertDocCount(t, "scope issues docs", out, 0)
	hubAssertTaskCount(t, "scope issues tasks", out, 0)
	out = hubSearchRaw(t, e, leader, map[string]any{"query": token, "scope": "tasks"})
	hubAssertTaskCount(t, "scope tasks tasks", out, 2)
	hubAssertMessageCount(t, "scope tasks messages", out, 0)
	hubAssertDocCount(t, "scope tasks docs", out, 0)
	hubAssertIssueCount(t, "scope tasks issues", out, 0)

	// projectId scopes docs, issues and tasks; messages are unaffected.
	out = hubSearchRaw(t, e, leader, map[string]any{"query": token, "projectId": p1})
	hubAssertMessageCount(t, "projectId messages unaffected", out, 2)
	hubAssertDocCount(t, "projectId docs", out, 1)
	issues := hubAssertIssueCount(t, "projectId issues", out, 1)
	if issues[0]["projectId"] != p1 {
		t.Fatalf("projectId issue project = %v, want %s", issues[0]["projectId"], p1)
	}
	tasks := hubAssertTaskCount(t, "projectId tasks", out, 1)
	if tasks[0]["projectId"] != p1 {
		t.Fatalf("projectId task project = %v, want %s", tasks[0]["projectId"], p1)
	}

	// roomId scopes only messages; docs/issues/tasks are unchanged.
	out = hubSearchRaw(t, e, leader, map[string]any{"query": token, "roomId": office})
	hubAssertMessageCount(t, "roomId messages", out, 0)
	hubAssertDocCount(t, "roomId docs unaffected", out, 2)
	hubAssertIssueCount(t, "roomId issues unaffected", out, 2)
	hubAssertTaskCount(t, "roomId tasks unaffected", out, 2)

	// roomId is not validated when scope omits messages.
	hubAssertIssueCount(t, "scope issues ignores bad roomId",
		hubSearchRaw(t, e, leader, map[string]any{"query": token, "scope": "issues", "roomId": "room-missing"}), 2)
	hubAssertTaskCount(t, "scope tasks ignores bad roomId",
		hubSearchRaw(t, e, leader, map[string]any{"query": token, "scope": "tasks", "roomId": "room-missing"}), 2)

	// Unknown projectId is validated once for docs/issues/tasks, ignored for messages.
	for _, scope := range []string{"docs", "issues", "tasks", "all"} {
		if _, terr := hubSearchCall(t, e, leader, map[string]any{"query": token, "scope": scope, "projectId": "missing-project"}); terr == nil || terr.Code != shared.CodeNotFound {
			t.Fatalf("scope %s unknown projectId: want NOT_FOUND, got %v", scope, terr)
		}
	}
	hubAssertMessageCount(t, "scope messages ignores projectId",
		hubSearchRaw(t, e, leader, map[string]any{"query": token, "scope": "messages", "projectId": "missing-project"}), 2)
}

func TestHubSearchIssuesTasksMirrorListPermissions(t *testing.T) {
	e := newM7Env(t)
	leaderA, _ := e.createLeader("Leader Perm A")
	leaderB, _ := e.createLeader("Leader Perm B")
	niumaA, _ := e.createNiuma(leaderA, "Niuma Perm A")
	niumaB, _ := e.createNiuma(leaderB, "Niuma Perm B")
	cosID, _ := e.seedCoS()
	const issueToken = "HUBSRCHPERMISSUE"
	const taskToken = "HUBSRCHPERMTASK"

	createProject := func(name string) string {
		t.Helper()
		out, perr := e.createProjectAsBoss(t, map[string]any{"name": name})
		if perr != nil {
			t.Fatalf("create project %s: %v", name, perr)
		}
		id, _ := out["id"].(string)
		return id
	}
	p1 := createProject("Perm P1")
	p2 := createProject("Perm P2")
	p3 := createProject("Perm P3 Archived")

	addIssueWithTask := func(projectID, title, owner string) (issueID, taskID string) {
		t.Helper()
		issue := hubCreateIssue(t, e, cosID, projectID, issueToken+" "+title, "", "", owner)
		issueID, _ = issue["id"].(string)
		task := hubCreateTask(t, e, cosID, issueID, taskToken+" "+title, "", "", "")
		taskID, _ = task["id"].(string)
		return issueID, taskID
	}
	issueA, _ := addIssueWithTask(p1, "p1 leaderA", leaderA)
	_, _ = addIssueWithTask(p1, "p1 leaderB", leaderB)
	_, _ = addIssueWithTask(p2, "p2 leaderB", leaderB)
	archivedIssue, archivedTask := addIssueWithTask(p1, "p1 archived", leaderA)
	_, _ = addIssueWithTask(p3, "p3 archived project", leaderA)
	hubCallTool(t, e, cosID, "issue_update", map[string]any{"issueId": archivedIssue, "status": "cancelled"})
	hubCallTool(t, e, cosID, "issue_update", map[string]any{"issueId": archivedIssue, "archived": true})
	hubCallTool(t, e, cosID, "project_update", map[string]any{"projectId": p3, "status": "archived"})
	_ = issueA

	listIssueIDs := func(actor, projectID string) []string {
		t.Helper()
		args := map[string]any{}
		if projectID != "" {
			args["projectId"] = projectID
		}
		out := hubCallTool(t, e, actor, "issue_list", args)
		return hubToolIDs(t, out, "issues")
	}
	listTaskIDsForIssues := func(actor string, issueIDs []string) []string {
		t.Helper()
		ids := make([]string, 0)
		for _, issueID := range issueIDs {
			out := hubCallTool(t, e, actor, "task_list", map[string]any{"issueId": issueID})
			ids = append(ids, hubToolIDs(t, out, "tasks")...)
		}
		sort.Strings(ids)
		return ids
	}

	// issue_list / task_list are any-role and read across all projects, so
	// hub_search mirrors exactly those visible sets for every role (no role gets
	// a broader view, and archived issues plus their tasks stay hidden like the
	// default issue_list).
	for _, actor := range []string{leaderA, leaderB, niumaA, niumaB, cosID} {
		wantIssues := listIssueIDs(actor, "")
		out := hubSearchRaw(t, e, actor, map[string]any{"query": issueToken, "scope": "issues", "limit": 100})
		gotIssues := hubSortedIDs(hubAssertIssueCount(t, "mirror issues "+actor, out, len(wantIssues)), "issueId")
		if !reflect.DeepEqual(gotIssues, wantIssues) {
			t.Fatalf("actor %s hub_search issues = %v, issue_list = %v", actor, gotIssues, wantIssues)
		}
		if containsString(gotIssues, archivedIssue) {
			t.Fatalf("actor %s hub_search exposed archived issue %s", actor, archivedIssue)
		}

		wantTasks := listTaskIDsForIssues(actor, wantIssues)
		out = hubSearchRaw(t, e, actor, map[string]any{"query": taskToken, "scope": "tasks", "limit": 100})
		gotTasks := hubSortedIDs(hubAssertTaskCount(t, "mirror tasks "+actor, out, len(wantTasks)), "taskId")
		if !reflect.DeepEqual(gotTasks, wantTasks) {
			t.Fatalf("actor %s hub_search tasks = %v, task_list over visible issues = %v", actor, gotTasks, wantTasks)
		}
		if containsString(gotTasks, archivedTask) {
			t.Fatalf("actor %s hub_search exposed task %s of archived issue", actor, archivedTask)
		}

		// projectId mirrors issue_list/task_list scoped to that project.
		wantP1 := listIssueIDs(actor, p1)
		out = hubSearchRaw(t, e, actor, map[string]any{"query": issueToken, "scope": "issues", "projectId": p1, "limit": 100})
		gotP1 := hubSortedIDs(hubAssertIssueCount(t, "mirror p1 issues "+actor, out, len(wantP1)), "issueId")
		if !reflect.DeepEqual(gotP1, wantP1) {
			t.Fatalf("actor %s hub_search p1 issues = %v, issue_list = %v", actor, gotP1, wantP1)
		}
		wantP1Tasks := listTaskIDsForIssues(actor, wantP1)
		out = hubSearchRaw(t, e, actor, map[string]any{"query": taskToken, "scope": "tasks", "projectId": p1, "limit": 100})
		gotP1Tasks := hubSortedIDs(hubAssertTaskCount(t, "mirror p1 tasks "+actor, out, len(wantP1Tasks)), "taskId")
		if !reflect.DeepEqual(gotP1Tasks, wantP1Tasks) {
			t.Fatalf("actor %s hub_search p1 tasks = %v, task_list = %v", actor, gotP1Tasks, wantP1Tasks)
		}
		if _, terr := hubSearchCall(t, e, actor, map[string]any{"query": issueToken, "scope": "issues", "projectId": "missing-project"}); terr == nil || terr.Code != shared.CodeNotFound {
			t.Fatalf("actor %s issues unknown projectId: want NOT_FOUND, got %v", actor, terr)
		}
		if _, terr := hubSearchCall(t, e, actor, map[string]any{"query": taskToken, "scope": "tasks", "projectId": "missing-project"}); terr == nil || terr.Code != shared.CodeNotFound {
			t.Fatalf("actor %s tasks unknown projectId: want NOT_FOUND, got %v", actor, terr)
		}
	}
}
