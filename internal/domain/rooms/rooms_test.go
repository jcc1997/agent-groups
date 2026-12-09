package rooms

import (
	"encoding/json"
	"testing"

	"agent-groups/internal/domain/shared"
)

func directRoom() shared.Room {
	return shared.Room{ID: "room_1", Kind: shared.RoomDirect, Status: shared.RoomOpen}
}

func TestValidateSayBatchKindsAndLimits(t *testing.T) {
	room := directRoom()

	// text is allowed for any role.
	if err := ValidateSayBatch(room, shared.RoleNiuma, SayBatch{Messages: []SayInput{{Kind: shared.MessageText, Text: "hi"}}}); err != nil {
		t.Fatalf("text niuma: %v", err)
	}
	// Approval cards are leader + direct room only.
	if err := ValidateSayBatch(room, shared.RoleNiuma, SayBatch{Messages: []SayInput{{Kind: shared.MessageApprovalRequest, Text: "x", Data: json.RawMessage(`{"action":"a"}`)}}}); err == nil || err.Code != shared.CodeForbidden {
		t.Fatalf("approval niuma: want FORBIDDEN, got %v", err)
	}
	meeting := shared.Room{ID: "room_2", Kind: shared.RoomMeeting, Status: shared.RoomOpen}
	if err := ValidateSayBatch(meeting, shared.RoleLeader, SayBatch{Messages: []SayInput{{Kind: shared.MessageApprovalRequest, Text: "x", Data: json.RawMessage(`{"action":"a"}`)}}}); err == nil || err.Code != shared.CodeForbidden {
		t.Fatalf("approval outside direct: want FORBIDDEN, got %v", err)
	}
	// decision/acceptance are never agent-sendable.
	for _, kind := range []string{shared.MessageDecision, shared.MessageAcceptance} {
		if err := ValidateSayBatch(room, shared.RoleLeader, SayBatch{Messages: []SayInput{{Kind: kind, Text: "x"}}}); err == nil || err.Code != shared.CodeForbidden {
			t.Fatalf("%s: want FORBIDDEN, got %v", kind, err)
		}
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
	closed := directRoom()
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

func TestCardTodoKindAndDecisionable(t *testing.T) {
	if kind, ok := CardTodoKind(shared.MessageApprovalRequest); !ok || kind != shared.TodoApproval {
		t.Fatalf("approval todo kind = %v %v", kind, ok)
	}
	if kind, ok := CardTodoKind(shared.MessageAcceptance); !ok || kind != shared.TodoAcceptance {
		t.Fatalf("acceptance todo kind = %v %v", kind, ok)
	}
	if _, ok := CardTodoKind(shared.MessageText); ok {
		t.Fatalf("text must not produce a todo")
	}
	if Decisionable(shared.MessageText) || !Decisionable(shared.MessageApprovalRequest) || !Decisionable(shared.MessageAcceptance) {
		t.Fatalf("Decisionable mapping wrong")
	}
}
