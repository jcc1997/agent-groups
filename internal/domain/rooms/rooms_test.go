package rooms

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func leaderRoom() shared.Room {
	return shared.Room{ID: "room_1", Kind: shared.RoomLeader, Status: shared.RoomOpen}
}

func TestValidateSayBatchKindsAndLimits(t *testing.T) {
	room := leaderRoom()

	// text is allowed for any role.
	if err := ValidateSayBatch(room, shared.RoleNiuma, SayBatch{Messages: []SayInput{{Kind: shared.MessageText, Content: shared.TextContent("hi")}}}); err != nil {
		t.Fatalf("text niuma: %v", err)
	}
	// Approval cards are leader + leader room only.
	if err := ValidateSayBatch(room, shared.RoleNiuma, SayBatch{Messages: []SayInput{{Kind: shared.MessageApprovalRequest, Content: shared.TextContent("x"), Data: json.RawMessage(`{"action":"a"}`)}}}); err == nil || err.Code != shared.CodeForbidden {
		t.Fatalf("approval niuma: want FORBIDDEN, got %v", err)
	}
	meeting := shared.Room{ID: "room_2", Kind: shared.RoomMeeting, Status: shared.RoomOpen}
	if err := ValidateSayBatch(meeting, shared.RoleLeader, SayBatch{Messages: []SayInput{{Kind: shared.MessageApprovalRequest, Content: shared.TextContent("x"), Data: json.RawMessage(`{"action":"a"}`)}}}); err == nil || err.Code != shared.CodeForbidden {
		t.Fatalf("approval outside leader room: want FORBIDDEN, got %v", err)
	}
	// leader/niuma cannot send decision or acceptance cards.
	for _, role := range []string{shared.RoleLeader, shared.RoleNiuma} {
		for _, kind := range []string{shared.MessageDecision, shared.MessageAcceptance} {
			if err := ValidateSayBatch(room, role, SayBatch{Messages: []SayInput{{Kind: kind, Content: shared.TextContent("x")}}}); err == nil || err.Code != shared.CodeForbidden {
				t.Fatalf("%s %s: want FORBIDDEN, got %v", role, kind, err)
			}
		}
	}
	// cos may send a decision card (authorKind=cos); approval cards stay leader-only.
	validDecision := SayBatch{Messages: []SayInput{{Kind: shared.MessageDecision, Content: shared.TextContent("ok"), Data: json.RawMessage(`{"refMessageId":"msg_1","decision":"approved"}`)}}}
	if err := ValidateSayBatch(room, shared.RoleCoS, validDecision); err != nil {
		t.Fatalf("cos decision: %v", err)
	}
	if err := ValidateSayBatch(room, shared.RoleCoS, SayBatch{Messages: []SayInput{{Kind: shared.MessageDecision, Content: shared.TextContent("x"), Data: json.RawMessage(`{"refMessageId":"m","decision":"maybe"}`)}}}); err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("cos bad decision data: want BAD_ARG, got %v", err)
	}
	if err := ValidateSayBatch(room, shared.RoleCoS, SayBatch{Messages: []SayInput{{Kind: shared.MessageApprovalRequest, Content: shared.TextContent("x"), Data: json.RawMessage(`{"action":"a"}`)}}}); err == nil || err.Code != shared.CodeForbidden {
		t.Fatalf("cos approval card: want FORBIDDEN, got %v", err)
	}
	// meeting_request cards only come from the meeting_request tool.
	if err := ValidateSayBatch(room, shared.RoleLeader, SayBatch{Messages: []SayInput{{Kind: shared.MessageMeetingRequest, Content: shared.TextContent("x")}}}); err == nil || err.Code != shared.CodeForbidden {
		t.Fatalf("meeting_request via room_say: want FORBIDDEN, got %v", err)
	}
	// Batch limit.
	batch := SayBatch{}
	for i := 0; i < SayBatchLimit+1; i++ {
		batch.Messages = append(batch.Messages, SayInput{Kind: shared.MessageText, Content: shared.TextContent("x")})
	}
	if err := ValidateSayBatch(room, shared.RoleLeader, batch); err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("too many messages: want BAD_ARG, got %v", err)
	}
	// Empty text.
	if err := ValidateSayBatch(room, shared.RoleLeader, SayBatch{Messages: []SayInput{{Kind: shared.MessageText, Content: shared.TextContent("  ")}}}); err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("empty text: want BAD_ARG, got %v", err)
	}
	// Closed room.
	closed := leaderRoom()
	closed.Status = shared.RoomClosed
	if err := ValidateSayBatch(closed, shared.RoleLeader, SayBatch{Messages: []SayInput{{Kind: shared.MessageText, Content: shared.TextContent("x")}}}); err == nil || err.Code != shared.CodeRoomClosed {
		t.Fatalf("closed room: want ROOM_CLOSED, got %v", err)
	}
}

// A boss text message may carry only image references: the web composer sends
// an empty text with data.images. Text and images both empty stays rejected.
func TestValidateBossMessageTextOrImages(t *testing.T) {
	images := json.RawMessage(`{"images":[{"id":"img_1","url":"/api/v1/images/img_1"}]}`)

	for name, in := range map[string]shared.BossMessageInput{
		"text only":        {Content: shared.TextContent("hi")},
		"text with images": {Content: shared.TextContent("hi"), Data: images},
		"images only":      {Data: images},
	} {
		if kind, err := ValidateBossMessage(in); err != nil || kind != shared.MessageText {
			t.Fatalf("%s: kind=%q err=%v", name, kind, err)
		}
	}

	for name, in := range map[string]shared.BossMessageInput{
		"no text no data":         {},
		"blank text":              {Content: shared.TextContent("   ")},
		"blank text empty images": {Content: shared.TextContent(" "), Data: json.RawMessage(`{"images":[]}`)},
		"empty images array":      {Data: json.RawMessage(`{"images":[]}`)},
		"null images":             {Data: json.RawMessage(`{"images":null}`)},
		"images not array":        {Data: json.RawMessage(`{"images":"img_1"}`)},
		"data without images":     {Data: json.RawMessage(`{"note":"x"}`)},
	} {
		if _, err := ValidateBossMessage(in); err == nil || err.Code != shared.CodeBadArg {
			t.Fatalf("%s: want BAD_ARG, got %v", name, err)
		}
	}

	// The text limit is unchanged, with or without images.
	long := strings.Repeat("x", MaxTextBytes+1)
	for name, in := range map[string]shared.BossMessageInput{
		"long text":        {Content: shared.TextContent(long)},
		"long text images": {Content: shared.TextContent(long), Data: images},
	} {
		if _, err := ValidateBossMessage(in); err == nil || err.Code != shared.CodeBadArg {
			t.Fatalf("%s: want BAD_ARG, got %v", name, err)
		}
	}
}

// A text message may be card-only when it carries data.ref; the target shape,
// existence and permissions are resolved by the application layer.
func TestReferenceDataAllowsEmptyText(t *testing.T) {
	room := leaderRoom()
	ref := json.RawMessage(`{"ref":{"type":"board","issueId":"iss_1","pageId":"main"}}`)
	if err := ValidateSayBatch(room, shared.RoleLeader, SayBatch{Messages: []SayInput{{Kind: shared.MessageText, Data: ref}}}); err != nil {
		t.Fatalf("ref-only text: %v", err)
	}
	if _, err := ValidateBossMessage(shared.BossMessageInput{Data: ref}); err != nil {
		t.Fatalf("boss ref-only text: %v", err)
	}
	for name, data := range map[string]json.RawMessage{
		"empty ref":     json.RawMessage(`{"ref":{}}`),
		"null ref":      json.RawMessage(`{"ref":null}`),
		"empty string":  json.RawMessage(`{"ref":""}`),
		"no ref at all": json.RawMessage(`{"note":"x"}`),
	} {
		if err := ValidateSayBatch(room, shared.RoleLeader, SayBatch{Messages: []SayInput{{Kind: shared.MessageText, Data: data}}}); err == nil || err.Code != shared.CodeBadArg {
			t.Fatalf("%s: want BAD_ARG, got %v", name, err)
		}
		if _, err := ValidateBossMessage(shared.BossMessageInput{Data: data}); err == nil || err.Code != shared.CodeBadArg {
			t.Fatalf("boss %s: want BAD_ARG, got %v", name, err)
		}
	}
	// Text stays required when there is no reference payload.
	if err := ValidateSayBatch(room, shared.RoleNiuma, SayBatch{Messages: []SayInput{{Kind: shared.MessageText, Content: shared.TextContent("  ")}}}); err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("empty text without ref: want BAD_ARG, got %v", err)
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

func TestDecisionable(t *testing.T) {
	if Decisionable(shared.MessageText) || !Decisionable(shared.MessageApprovalRequest) || !Decisionable(shared.MessageAcceptance) {
		t.Fatalf("Decisionable mapping wrong")
	}
	if Decisionable(shared.MessageMeetingRequest) {
		t.Fatalf("meeting_request is not decisionable via decision message")
	}
}

// A text message's content array is valid when it carries at least one
// non-blank text segment or one card object; total text length stays bounded
// by MaxTextBytes.
func TestValidateSayBatchContentArray(t *testing.T) {
	room := leaderRoom()

	if err := ValidateSayBatch(room, shared.RoleNiuma, SayBatch{Messages: []SayInput{{
		Kind: shared.MessageText, Content: shared.Content{shared.LinkPart("https://example.com")},
	}}}); err != nil {
		t.Fatalf("object-only content: %v", err)
	}
	if err := ValidateSayBatch(room, shared.RoleNiuma, SayBatch{Messages: []SayInput{{
		Kind: shared.MessageText,
		Content: shared.Content{
			shared.TextPart("看图"),
			shared.LinkPart("https://example.com"),
		},
	}}}); err != nil {
		t.Fatalf("text+object content: %v", err)
	}

	for name, content := range map[string]shared.Content{
		"blank text": {shared.TextPart("  "), shared.TextPart("")},
		"empty":      nil,
	} {
		if err := ValidateSayBatch(room, shared.RoleNiuma, SayBatch{Messages: []SayInput{{Kind: shared.MessageText, Content: content}}}); err == nil || err.Code != shared.CodeBadArg {
			t.Fatalf("%s: want BAD_ARG, got %v", name, err)
		}
	}

	half := strings.Repeat("x", MaxTextBytes/2)
	if err := ValidateSayBatch(room, shared.RoleNiuma, SayBatch{Messages: []SayInput{{
		Kind: shared.MessageText, Content: shared.Content{shared.TextPart(half), shared.TextPart(half)},
	}}}); err != nil {
		t.Fatalf("text exactly at MaxTextBytes: %v", err)
	}
	if err := ValidateSayBatch(room, shared.RoleNiuma, SayBatch{Messages: []SayInput{{
		Kind: shared.MessageText, Content: shared.Content{shared.TextPart(half), shared.TextPart(half), shared.TextPart("x")},
	}}}); err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("text over MaxTextBytes across segments: want BAD_ARG, got %v", err)
	}

	// Boss content follows the same text-or-object rule.
	if _, err := ValidateBossMessage(shared.BossMessageInput{Content: shared.Content{shared.LinkPart("https://example.com")}}); err != nil {
		t.Fatalf("boss object-only content: %v", err)
	}
	if _, err := ValidateBossMessage(shared.BossMessageInput{Content: shared.Content{shared.TextPart("   ")}}); err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("boss blank content: want BAD_ARG, got %v", err)
	}

	// A content array with an unsupported object type fails JSON decoding.
	var batch SayBatch
	if err := json.Unmarshal([]byte(`{"messages":[{"kind":"text","content":["ok",{"type":"bogus"}]}]}`), &batch); err == nil {
		t.Fatalf("unsupported content object type decoded: %+v", batch)
	}
}

// TestValidateSayBatchContentPartDetails covers the remaining early content
// validation error branches carrying structured details.
func TestValidateSayBatchContentPartDetails(t *testing.T) {
	room := leaderRoom()
	assertDetails := func(label string, err *shared.Error, wantCode string, msgIdx, partIdx int, wantRequestID, wantReason string) {
		t.Helper()
		if err == nil || err.Code != wantCode {
			t.Fatalf("%s: error = %v, want %s", label, err, wantCode)
		}
		details, ok := err.Details.(map[string]any)
		if !ok {
			t.Fatalf("%s: details = %#v, want object", label, err.Details)
		}
		if details["messageIndex"] != msgIdx || details["partIndex"] != partIdx ||
			details["requestId"] != wantRequestID || details["reason"] != wantReason {
			t.Fatalf("%s: details = %v, want messageIndex=%d partIndex=%d requestId=%q reason=%q",
				label, details, msgIdx, partIdx, wantRequestID, wantReason)
		}
	}

	err := ValidateSayBatch(room, shared.RoleLeader, SayBatch{Messages: []SayInput{{
		Kind: shared.MessageText, Content: shared.Content{{Type: shared.ContentTypeRequest}},
	}}})
	assertDetails("nil request part", err, shared.CodeBadArg, 0, 0, "", "request_required")

	err = ValidateSayBatch(room, shared.RoleLeader, SayBatch{Messages: []SayInput{{
		Kind: shared.MessageText, Content: shared.Content{{Type: shared.ContentTypeDecision}},
	}}})
	assertDetails("nil decision part", err, shared.CodeBadArg, 0, 0, "", "decision_required")

	err = ValidateSayBatch(room, shared.RoleLeader, SayBatch{Messages: []SayInput{{
		Kind: shared.MessageNotice,
		Content: shared.Content{
			shared.TextPart("通知"),
			shared.RequestPart(shared.RequestContent{Kind: shared.RequestKindFinalRollup, Body: "b"}),
		},
	}}})
	assertDetails("request kind not text", err, shared.CodeBadArg, 0, 1, "", "content_requires_text_kind")

	err = ValidateSayBatch(room, shared.RoleLeader, SayBatch{Messages: []SayInput{{
		Kind:    shared.MessageNotice,
		Content: shared.Content{shared.DecisionPart(shared.DecisionContent{Request: "msg_notice_decision", Approve: true})},
	}}})
	assertDetails("decision kind not text", err, shared.CodeBadArg, 0, 0, "msg_notice_decision", "content_requires_text_kind")

	err = ValidateSayBatch(room, shared.RoleCoS, SayBatch{
		Interrupt: true,
		Messages: []SayInput{{
			Kind:    shared.MessageText,
			Content: shared.Content{shared.DecisionPart(shared.DecisionContent{Request: "msg_interrupt_decision", Approve: true})},
		}},
	})
	assertDetails("decision interrupt", err, shared.CodeBadArg, 0, 0, "msg_interrupt_decision", "decision_interrupt_forbidden")
}
