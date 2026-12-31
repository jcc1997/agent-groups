package app

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func testTaskOfficeRoom(t *testing.T, f *t3TaskFixture, agentID string) shared.Room {
	t.Helper()
	rooms, err := f.env.store.ListRoomsByAgent(f.ctx, agentID)
	if err != nil {
		t.Fatalf("list rooms for %s: %v", agentID, err)
	}
	for _, room := range rooms {
		if room.Kind == shared.RoomOffice {
			return room
		}
	}
	t.Fatalf("no office room for %s: %+v", agentID, rooms)
	return shared.Room{}
}

func testTaskRoomMessages(t *testing.T, f *t3TaskFixture, roomID string) []shared.Message {
	t.Helper()
	msgs, err := f.env.store.RoomMessagesAfter(f.ctx, roomID, 0, 1000)
	if err != nil {
		t.Fatalf("room messages %s: %v", roomID, err)
	}
	return msgs
}

func testTaskMessageMentions(t *testing.T, msg shared.Message) []string {
	t.Helper()
	var mentions []string
	if len(msg.Mentions) > 0 {
		if err := json.Unmarshal(msg.Mentions, &mentions); err != nil {
			t.Fatalf("decode mentions %s: %v", msg.Mentions, err)
		}
	}
	return mentions
}

// TestTaskCreateWithOwnerAnchorsDispatchThread covers #85 T2: task_create with
// an explicit Niuma owner posts a dispatch message in the owner's office room
// as a new thread root and writes DispatchMessageID / ThreadRootID /
// DispatchRoomID back onto the task.
func TestTaskCreateWithOwnerAnchorsDispatchThread(t *testing.T) {
	f := newT3TaskFixture(t)
	env := f.env

	out := f.createTask(f.leaderA, f.issueA, "dispatch task", map[string]any{
		"ownerAgentId":       f.workerA,
		"brief":              "## Brief\n\nDo the thing.",
		"completionCriteria": "tests green",
	})
	taskID := out["id"].(string)
	rootID, _ := out["threadRootId"].(string)
	if rootID == "" {
		t.Fatalf("task_create with owner has no threadRootId: %+v", out)
	}
	if out["dispatchMessageId"] != rootID || out["dispatchRoomId"] == "" {
		t.Fatalf("task_create anchor fields = threadRootId:%v dispatchMessageId:%v dispatchRoomId:%v",
			out["threadRootId"], out["dispatchMessageId"], out["dispatchRoomId"])
	}
	if out["handbackReplyHint"] != "room_say reply_to="+rootID {
		t.Fatalf("task_create handbackReplyHint = %v", out["handbackReplyHint"])
	}
	if out["status"] != shared.TaskInProgress {
		t.Fatalf("task_create status = %v, want in_progress", out["status"])
	}

	stored := f.storedTask(taskID)
	if stored.ThreadRootID != rootID || stored.DispatchMessageID != rootID ||
		stored.DispatchRoomID != out["dispatchRoomId"] {
		t.Fatalf("stored anchors = %q/%q/%q, want root %s", stored.ThreadRootID, stored.DispatchMessageID, stored.DispatchRoomID, rootID)
	}
	office := testTaskOfficeRoom(t, f, f.workerA)
	if stored.DispatchRoomID != office.ID {
		t.Fatalf("dispatchRoomId = %s, want workerA office %s", stored.DispatchRoomID, office.ID)
	}

	msg, found, err := env.store.GetMessage(f.ctx, rootID)
	if err != nil || !found {
		t.Fatalf("dispatch message %s: found=%v err=%v", rootID, found, err)
	}
	if msg.RoomID != office.ID || msg.ThreadRootID != "" {
		t.Fatalf("dispatch message room/thread = %s/%q, want office %s as thread root", msg.RoomID, msg.ThreadRootID, office.ID)
	}
	if msg.AuthorID != f.leaderA || msg.AuthorKind != shared.RoleLeader {
		t.Fatalf("dispatch message author = %s/%s, want leader %s", msg.AuthorID, msg.AuthorKind, f.leaderA)
	}
	text := msg.Content.PlainText()
	for _, want := range []string{taskID, "dispatch task", "Worker A", "issue A", "task_read", "reply_to=" + rootID} {
		if !strings.Contains(text, want) {
			t.Fatalf("dispatch message text missing %q:\n%s", want, text)
		}
	}
	mentions := testTaskMessageMentions(t, msg)
	if len(mentions) != 1 || mentions[0] != f.workerA {
		t.Fatalf("dispatch message mentions = %v, want [%s]", mentions, f.workerA)
	}
	// The dispatch message fans out to the target Niuma (leader-authored main
	// message in the office room addressed by @mention).
	recipients := env.app.fanoutRecipients(f.ctx, office.ID, f.leaderA, msg)
	if len(recipients) != 1 || recipients[0] != f.workerA {
		t.Fatalf("dispatch fanout recipients = %v, want [%s]", recipients, f.workerA)
	}
}

// TestTaskCreateByCoSWithOwnerAnchorsDispatchThread proves the CoS path works
// even though the CoS is not a member of the office room.
func TestTaskCreateByCoSWithOwnerAnchorsDispatchThread(t *testing.T) {
	f := newT3TaskFixture(t)
	env := f.env
	office := testTaskOfficeRoom(t, f, f.workerA)

	outAny, serr := env.callToolFull(f.cos, "task_create", map[string]any{
		"issueId": f.issueA, "title": "cos dispatch", "ownerAgentId": f.workerA,
	})
	if serr != nil {
		t.Fatalf("task_create by cos: %v", serr)
	}
	out := outAny.(map[string]any)
	rootID, _ := out["threadRootId"].(string)
	if rootID == "" || out["dispatchRoomId"] != office.ID {
		t.Fatalf("cos dispatch anchors = %+v", out)
	}
	msg, found, err := env.store.GetMessage(f.ctx, rootID)
	if err != nil || !found {
		t.Fatalf("cos dispatch message %s: found=%v err=%v", rootID, found, err)
	}
	if msg.AuthorID != f.cos || msg.AuthorKind != shared.RoleCoS || msg.RoomID != office.ID || msg.ThreadRootID != "" {
		t.Fatalf("cos dispatch message = room:%s author:%s/%s thread:%q", msg.RoomID, msg.AuthorID, msg.AuthorKind, msg.ThreadRootID)
	}
}

// TestTaskAssignAnchorsAndReassign covers task_assign: adding an anchor for an
// unanchored task, idempotent re-assign to the same owner, and a reassign to
// another Niuma (new owner office room + "改派" message).
func TestTaskAssignAnchorsAndReassign(t *testing.T) {
	f := newT3TaskFixture(t)
	env := f.env
	officeA := testTaskOfficeRoom(t, f, f.workerA)
	officeB := testTaskOfficeRoom(t, f, f.workerB)

	// Backlog task created without an explicit owner: no dispatch, no anchor.
	created := f.createTask(f.leaderA, f.issueA, "backlog task", nil)
	taskID := created["id"].(string)
	if _, has := created["threadRootId"]; has {
		t.Fatalf("no-owner task_create unexpectedly anchored: %+v", created)
	}
	if stored := f.storedTask(taskID); stored.ThreadRootID != "" || stored.DispatchMessageID != "" || stored.DispatchRoomID != "" {
		t.Fatalf("no-owner stored anchors = %+v, want empty", stored)
	}
	beforeA := len(testTaskRoomMessages(t, f, officeA.ID))

	// task_assign to a Niuma posts the dispatch message and writes anchors.
	assignAny, serr := env.callToolFull(f.leaderA, "task_assign", map[string]any{
		"taskId": taskID, "ownerAgentId": f.workerA,
	})
	if serr != nil {
		t.Fatalf("task_assign to workerA: %v", serr)
	}
	assigned := assignAny.(map[string]any)
	rootA, _ := assigned["threadRootId"].(string)
	if rootA == "" || assigned["dispatchMessageId"] != rootA || assigned["dispatchRoomId"] != officeA.ID {
		t.Fatalf("task_assign anchors = %+v", assigned)
	}
	msgsA := testTaskRoomMessages(t, f, officeA.ID)
	if len(msgsA) != beforeA+1 {
		t.Fatalf("office A message count = %d, want %d", len(msgsA), beforeA+1)
	}
	dispatchA := msgsA[len(msgsA)-1]
	if dispatchA.ID != rootA || dispatchA.ThreadRootID != "" || dispatchA.AuthorID != f.leaderA {
		t.Fatalf("assign dispatch message = %+v", dispatchA)
	}
	if text := dispatchA.Content.PlainText(); !strings.Contains(text, "【派工】") || !strings.Contains(text, "backlog task") {
		t.Fatalf("assign dispatch text = %q", text)
	}

	// Idempotent: assigning the same owner again does not post another message
	// and keeps the anchor.
	againAny, serr := env.callToolFull(f.leaderA, "task_assign", map[string]any{
		"taskId": taskID, "ownerAgentId": f.workerA,
	})
	if serr != nil {
		t.Fatalf("idempotent task_assign: %v", serr)
	}
	again := againAny.(map[string]any)
	if again["threadRootId"] != rootA || again["dispatchMessageId"] != rootA || again["dispatchRoomId"] != officeA.ID {
		t.Fatalf("idempotent assign anchors changed: %+v", again)
	}
	if len(testTaskRoomMessages(t, f, officeA.ID)) != beforeA+1 {
		t.Fatalf("idempotent assign posted a duplicate message")
	}

	// Re-assign by the CoS to another leader's Niuma: new "改派" message in the
	// new owner's office room, anchor updated.
	beforeB := len(testTaskRoomMessages(t, f, officeB.ID))
	reassignAny, serr := env.callToolFull(f.cos, "task_assign", map[string]any{
		"taskId": taskID, "ownerAgentId": f.workerB,
	})
	if serr != nil {
		t.Fatalf("reassign to workerB: %v", serr)
	}
	reassigned := reassignAny.(map[string]any)
	rootB, _ := reassigned["threadRootId"].(string)
	if rootB == "" || rootB == rootA || reassigned["dispatchMessageId"] != rootB || reassigned["dispatchRoomId"] != officeB.ID {
		t.Fatalf("reassign anchors = %+v (old root %s)", reassigned, rootA)
	}
	msgsB := testTaskRoomMessages(t, f, officeB.ID)
	if len(msgsB) != beforeB+1 {
		t.Fatalf("office B message count = %d, want %d", len(msgsB), beforeB+1)
	}
	dispatchB := msgsB[len(msgsB)-1]
	if dispatchB.ID != rootB || dispatchB.ThreadRootID != "" || dispatchB.AuthorID != f.cos || dispatchB.AuthorKind != shared.RoleCoS {
		t.Fatalf("reassign dispatch message = %+v", dispatchB)
	}
	textB := dispatchB.Content.PlainText()
	for _, want := range []string{"【改派】", "Worker B", "原负责人：" + f.workerA, "reply_to=" + rootB} {
		if !strings.Contains(textB, want) {
			t.Fatalf("reassign text missing %q:\n%s", want, textB)
		}
	}
	stored := f.storedTask(taskID)
	if stored.ThreadRootID != rootB || stored.DispatchMessageID != rootB || stored.DispatchRoomID != officeB.ID {
		t.Fatalf("stored reassign anchors = %s/%s/%s, want root %s", stored.ThreadRootID, stored.DispatchMessageID, stored.DispatchRoomID, rootB)
	}
	if stored.OwnerAgentID != f.workerB {
		t.Fatalf("reassigned owner = %s, want %s", stored.OwnerAgentID, f.workerB)
	}
}

// TestTaskAssignWithoutOwnerDoesNotAnchor covers release/no-owner assignment:
// no dispatch message is posted and existing anchors stay untouched.
func TestTaskAssignWithoutOwnerDoesNotAnchor(t *testing.T) {
	f := newT3TaskFixture(t)
	env := f.env
	officeA := testTaskOfficeRoom(t, f, f.workerA)

	// Anchored task.
	created := f.createTask(f.leaderA, f.issueA, "anchored task", map[string]any{"ownerAgentId": f.workerA})
	taskID := created["id"].(string)
	rootID := created["threadRootId"].(string)
	before := len(testTaskRoomMessages(t, f, officeA.ID))

	// Release the owner (ownerAgentId="") -> no dispatch message; anchors kept.
	releasedAny, serr := env.callToolFull(f.leaderA, "task_assign", map[string]any{
		"taskId": taskID, "ownerAgentId": "",
	})
	if serr != nil {
		t.Fatalf("release owner: %v", serr)
	}
	released := releasedAny.(map[string]any)
	if released["threadRootId"] != rootID || released["dispatchRoomId"] != officeA.ID {
		t.Fatalf("release changed anchors: %+v", released)
	}
	if len(testTaskRoomMessages(t, f, officeA.ID)) != before {
		t.Fatalf("release posted a dispatch message")
	}
	stored := f.storedTask(taskID)
	if stored.OwnerAgentID != "" || stored.Status != shared.TaskBacklog {
		t.Fatalf("released task = owner:%q status:%q, want empty/backlog", stored.OwnerAgentID, stored.Status)
	}
	if stored.ThreadRootID != rootID || stored.DispatchRoomID != officeA.ID {
		t.Fatalf("release lost anchors: %+v", stored)
	}
}
