package rooms

import (
	"encoding/json"
	"testing"

	"agent-groups/internal/domain/shared"
)

func leaderRoom() shared.Room {
	return shared.Room{ID: "room_1", Kind: shared.RoomLeader, Status: shared.RoomOpen}
}

func TestValidateSayBatchKindsAndLimits(t *testing.T) {
	room := leaderRoom()

	// text is allowed for any role.
	if err := ValidateSayBatch(room, shared.RoleNiuma, SayBatch{Messages: []SayInput{{Kind: shared.MessageText, Text: "hi"}}}); err != nil {
		t.Fatalf("text niuma: %v", err)
	}
	// Approval cards are leader + leader room only.
	if err := ValidateSayBatch(room, shared.RoleNiuma, SayBatch{Messages: []SayInput{{Kind: shared.MessageApprovalRequest, Text: "x", Data: json.RawMessage(`{"action":"a"}`)}}}); err == nil || err.Code != shared.CodeForbidden {
		t.Fatalf("approval niuma: want FORBIDDEN, got %v", err)
	}
	meeting := shared.Room{ID: "room_2", Kind: shared.RoomMeeting, Status: shared.RoomOpen}
	if err := ValidateSayBatch(meeting, shared.RoleLeader, SayBatch{Messages: []SayInput{{Kind: shared.MessageApprovalRequest, Text: "x", Data: json.RawMessage(`{"action":"a"}`)}}}); err == nil || err.Code != shared.CodeForbidden {
		t.Fatalf("approval outside leader room: want FORBIDDEN, got %v", err)
	}
	// leader/niuma cannot send decision or acceptance cards.
	for _, role := range []string{shared.RoleLeader, shared.RoleNiuma} {
		for _, kind := range []string{shared.MessageDecision, shared.MessageAcceptance} {
			if err := ValidateSayBatch(room, role, SayBatch{Messages: []SayInput{{Kind: kind, Text: "x"}}}); err == nil || err.Code != shared.CodeForbidden {
				t.Fatalf("%s %s: want FORBIDDEN, got %v", role, kind, err)
			}
		}
	}
	// secretary may send a decision card (authorKind=secretary); approval cards stay leader-only.
	validDecision := SayBatch{Messages: []SayInput{{Kind: shared.MessageDecision, Text: "ok", Data: json.RawMessage(`{"refMessageId":"msg_1","decision":"approved"}`)}}}
	if err := ValidateSayBatch(room, shared.RoleSecretary, validDecision); err != nil {
		t.Fatalf("secretary decision: %v", err)
	}
	if err := ValidateSayBatch(room, shared.RoleSecretary, SayBatch{Messages: []SayInput{{Kind: shared.MessageDecision, Text: "x", Data: json.RawMessage(`{"refMessageId":"m","decision":"maybe"}`)}}}); err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("secretary bad decision data: want BAD_ARG, got %v", err)
	}
	if err := ValidateSayBatch(room, shared.RoleSecretary, SayBatch{Messages: []SayInput{{Kind: shared.MessageApprovalRequest, Text: "x", Data: json.RawMessage(`{"action":"a"}`)}}}); err == nil || err.Code != shared.CodeForbidden {
		t.Fatalf("secretary approval card: want FORBIDDEN, got %v", err)
	}
	// meeting_request cards only come from the meeting_request tool.
	if err := ValidateSayBatch(room, shared.RoleLeader, SayBatch{Messages: []SayInput{{Kind: shared.MessageMeetingRequest, Text: "x"}}}); err == nil || err.Code != shared.CodeForbidden {
		t.Fatalf("meeting_request via room_say: want FORBIDDEN, got %v", err)
	}
	// Batch limit.
	batch := SayBatch{}
	for i := 0; i < SayBatchLimit+1; i++ {
		batch.Messages = append(batch.Messages, SayInput{Kind: shared.MessageText, Text: "x"})
	}
	if err := ValidateSayBatch(room, shared.RoleLeader, batch); err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("too many messages: want BAD_ARG, got %v", err)
	}
	// Empty text.
	if err := ValidateSayBatch(room, shared.RoleLeader, SayBatch{Messages: []SayInput{{Kind: shared.MessageText, Text: "  "}}}); err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("empty text: want BAD_ARG, got %v", err)
	}
	// Closed room.
	closed := leaderRoom()
	closed.Status = shared.RoomClosed
	if err := ValidateSayBatch(closed, shared.RoleLeader, SayBatch{Messages: []SayInput{{Kind: shared.MessageText, Text: "x"}}}); err == nil || err.Code != shared.CodeRoomClosed {
		t.Fatalf("closed room: want ROOM_CLOSED, got %v", err)
	}
}

func TestValidateApprovalData(t *testing.T) {
	cases := []struct {
		name string
		raw  json.RawMessage
		ok   bool
	}{
		{"valid", json.RawMessage(`{"action":"修改文件","summary":"s"}`), true},
		{"missing action", json.RawMessage(`{"summary":"s"}`), false},
		{"blank action", json.RawMessage(`{"action":"  "}`), false},
		{"not json", json.RawMessage(`not-json`), false},
		{"nil", nil, false},
	}
	for _, tc := range cases {
		err := ValidateApprovalData(tc.raw)
		if tc.ok && err != nil {
			t.Fatalf("%s: unexpected error %v", tc.name, err)
		}
		if !tc.ok && (err == nil || err.Code != shared.CodeBadArg) {
			t.Fatalf("%s: want BAD_ARG, got %v", tc.name, err)
		}
	}
}

func TestValidateSayBatchThreadsOnlyOutsideLeaderRooms(t *testing.T) {
	leader := leaderRoom()
	// Leader rooms do not support threads: batch-level and per-message roots are rejected.
	if err := ValidateSayBatch(leader, shared.RoleLeader, SayBatch{
		ThreadRootID: "msg_1",
		Messages:     []SayInput{{Kind: shared.MessageText, Text: "x"}},
	}); err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("leader room batch thread: want BAD_ARG, got %v", err)
	}
	if err := ValidateSayBatch(leader, shared.RoleLeader, SayBatch{
		Messages: []SayInput{{Kind: shared.MessageText, Text: "x", ThreadRootID: "msg_1"}},
	}); err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("leader room message thread: want BAD_ARG, got %v", err)
	}
	// Other room kinds keep the thread capability.
	meeting := shared.Room{ID: "room_2", Kind: shared.RoomMeeting, Status: shared.RoomOpen}
	if err := ValidateSayBatch(meeting, shared.RoleLeader, SayBatch{
		ThreadRootID: "msg_1",
		Messages:     []SayInput{{Kind: shared.MessageText, Text: "x"}},
	}); err != nil {
		t.Fatalf("meeting room thread: %v", err)
	}
}

func TestParseDecision(t *testing.T) {
	if _, err := ParseDecision(json.RawMessage(`{"refMessageId":"msg_1","decision":"approved"}`)); err != nil {
		t.Fatalf("valid decision: %v", err)
	}
	for _, raw := range []string{
		`{"decision":"approved"}`,
		`{"refMessageId":"m"}`,
		`{"refMessageId":"m","decision":"maybe"}`,
		`not-json`,
	} {
		if _, err := ParseDecision(json.RawMessage(raw)); err == nil || err.Code != shared.CodeBadArg {
			t.Fatalf("raw %s: want BAD_ARG, got %v", raw, err)
		}
	}
}

func TestDecisionable(t *testing.T) {
	if Decisionable(shared.MessageText) || !Decisionable(shared.MessageApprovalRequest) || !Decisionable(shared.MessageAcceptance) {
		t.Fatalf("Decisionable mapping wrong")
	}
	if Decisionable(shared.MessageMeetingRequest) {
		t.Fatalf("meeting_request is not decisionable via decision message")
	}
}
