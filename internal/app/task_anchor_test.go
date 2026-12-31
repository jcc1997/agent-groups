package app

import (
	"strings"
	"testing"
)

// TestTaskReadAndListReturnDispatchAnchors covers #85 T1 read-back: task_read
// and task_list return the nullable dispatch anchors plus a ready-to-use
// handback reply hint, and legacy tasks without anchors stay readable (empty
// anchor fields, explicit note, never blocking).
func TestTaskReadAndListReturnDispatchAnchors(t *testing.T) {
	f := newT3TaskFixture(t)
	env := f.env

	anchoredID := f.createTask(f.leaderA, f.issueA, "anchored task", nil)["id"].(string)
	legacyID := f.createTask(f.leaderA, f.issueA, "legacy task", nil)["id"].(string)

	// Dispatch anchoring (#85 T2) writes the anchors onto the task; here we
	// seed them through the storage layer to exercise the read projection.
	task, found, err := env.store.GetTask(f.ctx, anchoredID)
	if err != nil || !found {
		t.Fatalf("get anchored task: found=%v err=%v", found, err)
	}
	task.ThreadRootID = "msg_root_1"
	task.DispatchMessageID = "msg_dispatch_1"
	task.DispatchRoomID = "room_office_1"
	if err := env.store.UpdateTask(f.ctx, task); err != nil {
		t.Fatalf("store anchors: %v", err)
	}

	// task_read returns the anchors plus the ready-to-use reply entry.
	readOut, serr := env.callToolFull(f.workerA, "task_read", map[string]any{"taskId": anchoredID})
	if serr != nil {
		t.Fatalf("task_read anchored: %v", serr)
	}
	read := readOut.(map[string]any)
	if read["threadRootId"] != "msg_root_1" || read["dispatchMessageId"] != "msg_dispatch_1" ||
		read["dispatchRoomId"] != "room_office_1" {
		t.Fatalf("task_read anchors = %v/%v/%v", read["threadRootId"], read["dispatchMessageId"], read["dispatchRoomId"])
	}
	if read["handbackReplyHint"] != "room_say reply_to=msg_root_1" {
		t.Fatalf("task_read handbackReplyHint = %v", read["handbackReplyHint"])
	}
	if note, _ := read["anchorNote"].(string); !strings.Contains(note, "msg_root_1") || !strings.Contains(note, "reply_to") {
		t.Fatalf("task_read anchorNote = %q, want reply entry note", note)
	}

	// task_list returns the same anchors/hint per task.
	listOut, serr := env.callToolFull(f.workerA, "task_list", map[string]any{"issueId": f.issueA})
	if serr != nil {
		t.Fatalf("task_list: %v", serr)
	}
	tasks := listOut.(map[string]any)["tasks"].([]any)
	byID := map[string]map[string]any{}
	for _, raw := range tasks {
		m, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("task_list entry not an object: %#v", raw)
		}
		byID[m["id"].(string)] = m
	}
	anchoredListed, ok := byID[anchoredID]
	if !ok {
		t.Fatalf("task_list missing anchored task %s: %v", anchoredID, byID)
	}
	if anchoredListed["threadRootId"] != "msg_root_1" || anchoredListed["dispatchMessageId"] != "msg_dispatch_1" ||
		anchoredListed["dispatchRoomId"] != "room_office_1" ||
		anchoredListed["handbackReplyHint"] != "room_say reply_to=msg_root_1" {
		t.Fatalf("task_list anchors = %v", anchoredListed)
	}

	// Legacy task without anchors: readable, empty anchor fields/hint,
	// anchorNote says so explicitly and it never blocks.
	legacyReadOut, serr := env.callToolFull(f.workerA, "task_read", map[string]any{"taskId": legacyID})
	if serr != nil {
		t.Fatalf("task_read legacy: %v", serr)
	}
	legacyRead := legacyReadOut.(map[string]any)
	for _, key := range []string{"threadRootId", "dispatchMessageId", "dispatchRoomId", "handbackReplyHint"} {
		if value, has := legacyRead[key]; has {
			t.Fatalf("legacy task_read unexpectedly has %s=%v", key, value)
		}
	}
	legacyNote, _ := legacyRead["anchorNote"].(string)
	if !strings.Contains(legacyNote, "无派工锚点") || !strings.Contains(legacyNote, "不阻塞") {
		t.Fatalf("legacy task_read anchorNote = %q, want explicit no-anchor note", legacyNote)
	}
	legacyListed, ok := byID[legacyID]
	if !ok {
		t.Fatalf("task_list missing legacy task %s: %v", legacyID, byID)
	}
	for _, key := range []string{"threadRootId", "dispatchMessageId", "dispatchRoomId", "handbackReplyHint"} {
		if value, has := legacyListed[key]; has {
			t.Fatalf("legacy task_list unexpectedly has %s=%v", key, value)
		}
	}

	// Tool descriptions document the anchor fields and the reply entry.
	readDesc := toolRegistry["task_read"].spec.Description
	for _, want := range []string{
		"threadRootId", "dispatchMessageId", "dispatchRoomId", "handbackReplyHint",
		"room_say reply_to=<threadRootId>", "无派工锚点",
	} {
		if !strings.Contains(readDesc, want) {
			t.Fatalf("task_read description missing %q: %s", want, readDesc)
		}
	}
	listDesc := toolRegistry["task_list"].spec.Description
	for _, want := range []string{"threadRootId", "dispatchMessageId", "dispatchRoomId", "handbackReplyHint", "无锚点"} {
		if !strings.Contains(listDesc, want) {
			t.Fatalf("task_list description missing %q: %s", want, listDesc)
		}
	}
}
