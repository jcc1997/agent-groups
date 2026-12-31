package app

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/runtime"
)

func roomListItems(t *testing.T, e *m7Env, actor string, args map[string]any) ([]map[string]any, map[string]any) {
	t.Helper()
	out, serr := adminToolCall(t, e, actor, "room_list", args)
	if serr != nil {
		t.Fatalf("room_list %v: %v", args, serr)
	}
	raw, ok := out["rooms"].([]any)
	if !ok {
		t.Fatalf("room_list result has no rooms array: %v", out)
	}
	items := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("room_list item = %v", item)
		}
		items = append(items, m)
	}
	return items, out
}

func roomListIDSet(items []map[string]any) map[string]bool {
	out := map[string]bool{}
	for _, item := range items {
		if sid := adminStr(item, "id"); sid != "" {
			out[sid] = true
		}
	}
	return out
}

func roomListItemByID(t *testing.T, items []map[string]any, roomID string) map[string]any {
	t.Helper()
	for _, item := range items {
		if adminStr(item, "id") == roomID {
			return item
		}
	}
	t.Fatalf("room_list missing room %s: %v", roomID, roomListIDSet(items))
	return nil
}

// TestRoomListDirectory covers the room directory read model: CoS sees member
// rooms + every office room, a Leader only its own rooms, Niuma is forbidden;
// each row carries kind/title/member count/latest activity/unread and the
// latest message snippet.
func TestRoomListDirectory(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	cosID, bossRoom := e.seedCoS()
	niumaA, officeA := e.createNiuma(leaderA, "阿牛")
	officeB := e.officeFor(t, leaderB)

	// CoS: boss chat + both leader rooms + every office room.
	cosRooms, out := roomListItems(t, e, cosID, map[string]any{})
	cosIDs := roomListIDSet(cosRooms)
	for _, want := range []string{bossRoom, roomA, roomB, officeA, officeB} {
		if !cosIDs[want] {
			t.Fatalf("cos room_list missing %s: %v", want, cosIDs)
		}
	}
	if total, _ := out["total"].(float64); int(total) != len(cosRooms) {
		t.Fatalf("room_list total = %v, want %d", out["total"], len(cosRooms))
	}
	if limit, _ := out["limit"].(float64); int(limit) != roomListDefaultLimit {
		t.Fatalf("room_list limit = %v, want %d", out["limit"], roomListDefaultLimit)
	}

	// Leader A: only its own leader room + office room (not B's, not the boss chat).
	leaderRooms, _ := roomListItems(t, e, leaderA, map[string]any{})
	leaderIDs := roomListIDSet(leaderRooms)
	if len(leaderIDs) != 2 || !leaderIDs[roomA] || !leaderIDs[officeA] {
		t.Fatalf("leader A room_list = %v, want only %s and %s", leaderIDs, roomA, officeA)
	}
	if leaderIDs[roomB] || leaderIDs[bossRoom] {
		t.Fatalf("leader A room_list leaked foreign rooms: %v", leaderIDs)
	}

	// Niuma cannot list the directory.
	if _, serr := e.callTool(niumaA, "room_list", map[string]any{}); serr == nil || serr.Code != shared.CodeForbidden {
		t.Fatalf("niuma room_list = %v, want FORBIDDEN", serr)
	}

	// Row shape: office room (leader + niuma members) before any message.
	officeItem := roomListItemByID(t, cosRooms, officeA)
	if adminStr(officeItem, "kind") != shared.RoomOffice || adminStr(officeItem, "title") != "Leader A 的办公室" {
		t.Fatalf("office row = %v", officeItem)
	}
	if adminStr(officeItem, "status") != shared.RoomOpen {
		t.Fatalf("office row status = %v", officeItem["status"])
	}
	if mc, _ := officeItem["memberCount"].(float64); int(mc) != 2 {
		t.Fatalf("office memberCount = %v, want 2 (leader + niuma)", officeItem["memberCount"])
	}
	if _, hasMsg := officeItem["latestMessage"]; hasMsg {
		t.Fatalf("empty room should not have latestMessage: %v", officeItem)
	}

	// Latest activity + unread: a boss message in leader room A.
	e.bossSend(roomA, "hello room A")
	cosRooms, _ = roomListItems(t, e, cosID, map[string]any{})
	roomAItem := roomListItemByID(t, cosRooms, roomA)
	if adminStr(roomAItem, "lastActivityAt") == "" {
		t.Fatalf("room A lastActivityAt missing: %v", roomAItem)
	}
	if unread, _ := roomAItem["unreadCount"].(float64); int(unread) != 1 {
		t.Fatalf("cos unreadCount for room A = %v, want 1", roomAItem["unreadCount"])
	}
	latest, ok := roomAItem["latestMessage"].(map[string]any)
	if !ok {
		t.Fatalf("room A latestMessage = %v", roomAItem["latestMessage"])
	}
	// Boss-authored messages in a leader room project as the CoS speaker (same
	// audience projection as the room read path); only the snippet matters here.
	if adminStr(latest, "text") != "hello room A" || adminStr(latest, "authorName") == "" {
		t.Fatalf("room A latestMessage = %v", latest)
	}
	// Most recent activity first: room A now sorts ahead of the quiet rooms.
	if adminStr(cosRooms[0], "id") != roomA {
		t.Fatalf("room_list ordering = %v, want room A first (latest activity)", roomListIDSet(cosRooms))
	}

	// kind filter.
	offices, _ := roomListItems(t, e, cosID, map[string]any{"kind": "office"})
	officeIDs := roomListIDSet(offices)
	if len(offices) != 2 || !officeIDs[officeA] || !officeIDs[officeB] {
		t.Fatalf("kind=office room_list = %v", officeIDs)
	}
	// query filter (id or title, case-insensitive).
	matched, _ := roomListItems(t, e, cosID, map[string]any{"query": "leader a"})
	matchedIDs := roomListIDSet(matched)
	if len(matched) != 2 || !matchedIDs[roomA] || !matchedIDs[officeA] {
		t.Fatalf("query=leader a room_list = %v", matchedIDs)
	}
	if byID, _ := roomListItems(t, e, cosID, map[string]any{"query": strings.ToLower(officeB)}); len(byID) != 1 || adminStr(byID[0], "id") != officeB {
		t.Fatalf("query by room id = %v", roomListIDSet(byID))
	}
	// limit caps rows but keeps the total.
	limited, limitedOut := roomListItems(t, e, cosID, map[string]any{"limit": 1})
	if len(limited) != 1 {
		t.Fatalf("limit=1 room_list len = %d", len(limited))
	}
	if total, _ := limitedOut["total"].(float64); int(total) != len(cosRooms) {
		t.Fatalf("limited total = %v, want %d", limitedOut["total"], len(cosRooms))
	}
	// invalid kind → BAD_ARG.
	if _, serr := e.callTool(cosID, "room_list", map[string]any{"kind": "nope"}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("room_list invalid kind = %v, want BAD_ARG", serr)
	}
}

// TestRoomListProjectFilterAndClosed covers the projectId filter (rooms linked
// to an issue carry its project + issue summary) and includeClosed.
func TestRoomListProjectFilterAndClosed(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	cosID, _ := e.seedCoS()
	now := nowString()
	project := shared.Project{ID: id.New("prj"), Name: "Project Room", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}
	if err := e.store.CreateProject(e.ctx, project); err != nil {
		t.Fatalf("create project: %v", err)
	}
	issue := shared.Issue{
		ID: id.New("iss"), ProjectID: project.ID, Number: 7, Title: "Issue Room",
		Goal: "goal", OwnerAgentID: leaderA, Priority: shared.IssuePriorityMedium,
		Status: shared.IssueInProgress, CreatedAt: now, UpdatedAt: now,
	}
	if err := e.store.CreateIssue(e.ctx, issue); err != nil {
		t.Fatalf("create issue: %v", err)
	}
	issueRoom := id.New("room")
	if err := e.store.CreateRoom(e.ctx, shared.Room{
		ID: issueRoom, Kind: shared.RoomOffice, Title: "Issue Room 房间",
		IssueID: issue.ID, Status: shared.RoomOpen, CreatedAt: now,
	}, []shared.RoomMember{
		{ID: id.New("mbr"), RoomID: issueRoom, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
		{ID: id.New("mbr"), RoomID: issueRoom, AgentID: leaderA, Role: shared.RoleLeader, DisplayName: "Leader A", JoinedAt: now},
	}); err != nil {
		t.Fatalf("create issue room: %v", err)
	}

	filtered, _ := roomListItems(t, e, cosID, map[string]any{"projectId": project.ID})
	if len(filtered) != 1 || adminStr(filtered[0], "id") != issueRoom {
		t.Fatalf("projectId filter room_list = %v", roomListIDSet(filtered))
	}
	if adminStr(filtered[0], "projectId") != project.ID || adminStr(filtered[0], "issueId") != issue.ID ||
		adminStr(filtered[0], "issueTitle") != "Issue Room" {
		t.Fatalf("project room fields = %v", filtered[0])
	}
	if n, _ := filtered[0]["issueNumber"].(float64); int(n) != 7 {
		t.Fatalf("project room issueNumber = %v, want 7", filtered[0]["issueNumber"])
	}

	// Closed rooms are hidden by default and only shown with includeClosed.
	if err := e.store.CloseRoom(e.ctx, roomA, now); err != nil {
		t.Fatalf("close room: %v", err)
	}
	openRooms, _ := roomListItems(t, e, cosID, map[string]any{})
	if roomListIDSet(openRooms)[roomA] {
		t.Fatalf("closed room A listed by default: %v", roomListIDSet(openRooms))
	}
	allRooms, _ := roomListItems(t, e, cosID, map[string]any{"includeClosed": true})
	if !roomListIDSet(allRooms)[roomA] {
		t.Fatalf("includeClosed did not list closed room A: %v", roomListIDSet(allRooms))
	}
	closedItem := roomListItemByID(t, allRooms, roomA)
	if adminStr(closedItem, "status") != shared.RoomClosed {
		t.Fatalf("closed room status = %v", closedItem["status"])
	}
}

// TestAgentListRealtimeFields covers the live read-only agent fields on
// agent_list: working indicator, current room, current task and the last turn
// / last activity, without leaking token or config.
func TestAgentListRealtimeFields(t *testing.T) {
	e := newM7Env(t)
	leaderID, leaderRoom := startWorkingLeader(t, e, "Leader Live")
	cosID, _ := e.seedCoS()
	niumaID, _ := e.createNiuma(leaderID, "阿牛")

	// A task owned by the niuma so currentTaskId/currentTaskTitle are filled.
	now := nowString()
	project := shared.Project{ID: id.New("prj"), Name: "P Live", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}
	if err := e.store.CreateProject(e.ctx, project); err != nil {
		t.Fatalf("create project: %v", err)
	}
	issue := shared.Issue{
		ID: id.New("iss"), ProjectID: project.ID, Number: 1, Title: "Issue Live",
		Goal: "goal", OwnerAgentID: leaderID, Priority: shared.IssuePriorityMedium,
		Status: shared.IssueInProgress, CreatedAt: now, UpdatedAt: now,
	}
	if err := e.store.CreateIssue(e.ctx, issue); err != nil {
		t.Fatalf("create issue: %v", err)
	}
	task := shared.Task{
		ID: id.New("tsk"), IssueID: issue.ID, Number: 1, Title: "Task Live",
		Status: shared.TaskInProgress, OwnerAgentID: niumaID, DependsOn: "[]",
		CreatedAt: now, UpdatedAt: now,
	}
	if err := e.store.CreateTask(e.ctx, task); err != nil {
		t.Fatalf("create task: %v", err)
	}

	// Turn started → live working indicator on the leader.
	e.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID, TurnID: "live-1"}
	waitUntil(t, "agent_list working", func() bool {
		for _, item := range adminListAgents(t, e, cosID, map[string]any{"role": "leader"}) {
			if adminStr(item, "id") == leaderID && item["working"] == true {
				return true
			}
		}
		return false
	})
	items := adminListAgents(t, e, cosID, map[string]any{})
	var leaderItem, niumaItem map[string]any
	for _, item := range items {
		switch adminStr(item, "id") {
		case leaderID:
			leaderItem = item
		case niumaID:
			niumaItem = item
		}
	}
	if leaderItem == nil || niumaItem == nil {
		t.Fatalf("agent_list missing leader/niuma: %v", items)
	}
	if leaderItem["working"] != true || adminStr(leaderItem, "workingRoomId") != leaderRoom ||
		adminStr(leaderItem, "workingSince") == "" {
		t.Fatalf("leader realtime fields = %v", leaderItem)
	}
	if adminStr(leaderItem, "status") != shared.AgentRunning {
		t.Fatalf("leader status = %v", leaderItem["status"])
	}
	cur, ok := leaderItem["currentRoom"].(map[string]any)
	if !ok || adminStr(cur, "id") != leaderRoom || adminStr(cur, "kind") != shared.RoomLeader {
		t.Fatalf("leader currentRoom = %v", leaderItem["currentRoom"])
	}
	if adminStr(leaderItem, "lastActivityAt") == "" {
		t.Fatalf("leader lastActivityAt missing: %v", leaderItem)
	}
	// Niuma's realtime current task projection.
	if adminStr(niumaItem, "currentTaskId") != task.ID || adminStr(niumaItem, "currentTaskTitle") != "Task Live" {
		t.Fatalf("niuma currentTask = %v", niumaItem)
	}
	for _, item := range []map[string]any{leaderItem, niumaItem} {
		if _, leaked := item["token"]; leaked {
			t.Fatalf("agent_list leaked token: %v", item)
		}
		if _, leaked := item["config"]; leaked {
			t.Fatalf("agent_list leaked config: %v", item)
		}
	}

	// Turn finished → working clears, lastTurn carries the outcome/room/time.
	e.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID, TurnID: "live-1", Status: "completed"}
	waitUntil(t, "agent_list lastTurn", func() bool {
		for _, item := range adminListAgents(t, e, cosID, map[string]any{"role": "leader"}) {
			if adminStr(item, "id") == leaderID {
				return item["lastTurn"] != nil && item["working"] != true
			}
		}
		return false
	})
	for _, item := range adminListAgents(t, e, cosID, map[string]any{"role": "leader"}) {
		if adminStr(item, "id") != leaderID {
			continue
		}
		lastTurn, ok := item["lastTurn"].(map[string]any)
		if !ok || adminStr(lastTurn, "status") == "" || adminStr(lastTurn, "at") == "" {
			t.Fatalf("leader lastTurn = %v", item["lastTurn"])
		}
		if adminStr(item, "lastActivityAt") != adminStr(lastTurn, "at") {
			t.Fatalf("lastActivityAt = %v, want lastTurn.at %v", item["lastActivityAt"], lastTurn["at"])
		}
		if item["working"] == true {
			t.Fatalf("working did not clear after turn finished: %v", item)
		}
	}
}
