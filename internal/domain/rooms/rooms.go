// Package rooms holds room/message rules: message kinds, card payload
// validation, batch limits and the posting gate (D3 §2.5, D4 messages).
//
// Storage and delivery are orchestrated by the application layer.
package rooms

import (
	"encoding/json"
	"fmt"
	"strings"

	"agent-groups/internal/domain/shared"
)

// Limits from D3 §5.
const (
	SayBatchLimit  = 10
	MaxTextBytes   = 16384
	DefaultPage    = 50
	MaxPageLimit   = 200
	DecisionRefKey = "refMessageId"
)

// SayInput is one message in a room_say batch. Content is the message's
// content array (plain text strings and typed card objects, PRD 4.4).
type SayInput struct {
	Kind         string          `json:"kind"`
	Content      shared.Content  `json:"content"`
	Data         json.RawMessage `json:"data,omitempty"`
	ReplyTo      string          `json:"reply_to,omitempty"`
	ThreadRootID string          `json:"threadRootId,omitempty"` // legacy alias of reply_to
}

// SayBatch is the room_say tool argument set after parsing.
type SayBatch struct {
	RoomID          string     `json:"roomId"`
	ReplyTo         string     `json:"reply_to,omitempty"`
	ThreadRootID    string     `json:"threadRootId,omitempty"` // legacy alias of reply_to
	Interrupt       bool       `json:"interrupt,omitempty"`
	Messages        []SayInput `json:"messages"`
	Mentions        []string   `json:"mentions,omitempty"`
	ClientRequestID string     `json:"clientRequestId,omitempty"`
}

// InterruptDataKey is the durable message data flag consumed by the delivery
// layer for interrupt semantics. It must only be stamped by the server from a
// validated top-level room_say interrupt parameter, never forged by clients.
const InterruptDataKey = "interrupt"

// HasInterruptData reports whether raw data carries a top-level interrupt key.
// Callers reject untrusted client-supplied data interrupt fields; the server
// stamps data.interrupt only after validating the top-level parameter.
func HasInterruptData(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return false
	}
	_, ok := fields[InterruptDataKey]
	return ok
}

// NormalizeData returns the card payload as a valid JSON object, defaulting to
// "{}" for nil/empty/invalid input.
func NormalizeData(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || !json.Valid(raw) {
		return json.RawMessage("{}")
	}
	return raw
}

func contentPartError(base *shared.Error, message string, msgIndex, partIndex int, requestID, fallbackReason string) *shared.Error {
	reason := fallbackReason
	if d, ok := base.Details.(map[string]any); ok {
		if r, _ := d["reason"].(string); r != "" {
			reason = r
		}
	}
	out := *base
	out.Message = message
	out.Details = map[string]any{
		"messageIndex": msgIndex,
		"partIndex":    partIndex,
		"requestId":    requestID,
		"reason":       reason,
	}
	return &out
}

func requestPartFailure(reason, message string) *shared.Error {
	e := shared.NewError(shared.CodeBadArg, message)
	if reason == "request_role_forbidden" {
		e.Code = shared.CodeForbidden
	}
	e.Details = map[string]any{"reason": reason}
	return e
}

// ValidateRequestPart validates one request content part and the author role
// allowed to send its kind (PRD 4.4): Niuma sends handback to its Leader;
// Leader sends final_rollup/proposal to CoS.
func ValidateRequestPart(req shared.RequestContent, authorRole string) *shared.Error {
	switch req.Kind {
	case shared.RequestKindHandback:
		if authorRole != shared.RoleNiuma {
			return requestPartFailure("request_role_forbidden", "handback requests can only be sent by a niuma")
		}
	case shared.RequestKindFinalRollup, shared.RequestKindProposal:
		if authorRole != shared.RoleLeader {
			return requestPartFailure("request_role_forbidden", req.Kind+" requests can only be sent by a leader")
		}
	default:
		return requestPartFailure("invalid_request_kind", "request kind must be handback, final_rollup or proposal")
	}
	if strings.TrimSpace(req.Body) == "" {
		return requestPartFailure("request_body_required", "request body is required")
	}
	return nil
}

// ValidateDecisionPart validates one decision content part's shape.
func ValidateDecisionPart(dec shared.DecisionContent) *shared.Error {
	if strings.TrimSpace(dec.Request) == "" {
		e := shared.BadArg("decision request is required")
		e.Details = map[string]any{"reason": "request_required"}
		return e
	}
	return nil
}

// ValidateDecisionContent validates decision parts against the message body:
// request IDs must be present and rejections require non-empty text in the
// same message. prefix is used in error messages (for example "messages[0]").
func ValidateDecisionContent(content shared.Content, prefix string, msgIndex int) *shared.Error {
	for j, part := range content {
		if part.Type != shared.ContentTypeDecision {
			continue
		}
		if part.Decision == nil {
			base := shared.BadArg("decision part is required")
			return contentPartError(base, fmt.Sprintf("%s.content[%d].decision is required", prefix, j),
				msgIndex, j, "", "decision_required")
		}
		reqID := strings.TrimSpace(part.Decision.Request)
		if err := ValidateDecisionPart(*part.Decision); err != nil {
			return contentPartError(err, fmt.Sprintf("%s.content[%d]: %s", prefix, j, err.Message),
				msgIndex, j, reqID, "request_required")
		}
		if !part.Decision.Approve && !content.HasText() {
			return contentPartError(shared.BadArg("reject reason required"),
				fmt.Sprintf("%s.content[%d]: approve=false requires non-empty text content in the same message", prefix, j),
				msgIndex, j, reqID, "reject_reason_required")
		}
	}
	return nil
}

// ValidateSayBatch validates an agent room_say call against the room and the
// author's role (D3 §2.5 batch semantics + §2.7 role restrictions).
func ValidateSayBatch(room shared.Room, authorRole string, batch SayBatch) *shared.Error {
	if room.Status == shared.RoomClosed {
		return shared.NewError(shared.CodeRoomClosed, "room is closed").WithHint("closed rooms are read-only")
	}
	if batch.Interrupt {
		allowed := (authorRole == shared.RoleCoS && room.Kind == shared.RoomLeader) ||
			(authorRole == shared.RoleLeader && room.Kind == shared.RoomOffice)
		if !allowed {
			return shared.BadArg("interrupt is only allowed for CoS in a Leader room or a Leader in a team room")
		}
	}
	if !batch.Interrupt {
		for i, m := range batch.Messages {
			if HasInterruptData(m.Data) {
				return shared.Errorf(shared.CodeBadArg,
					"messages[%d].data.interrupt is not allowed; use the top-level interrupt parameter", i)
			}
		}
	}
	if len(batch.Messages) == 0 {
		return shared.BadArg("messages must contain at least one message")
	}
	if len(batch.Messages) > SayBatchLimit {
		return shared.BadArg("too many messages in one batch (max 10)")
	}
	for i, m := range batch.Messages {
		kind := m.Kind
		if kind == "" {
			kind = shared.MessageText
		}
		switch kind {
		case shared.MessageText:
			// A message needs at least one text segment or one card object. A
			// legacy reference card (data.ref) may still be text-free: the
			// application layer validates its shape and permissions.
			if !m.Content.HasText() && !m.Content.HasObject() && !HasReferenceData(m.Data) {
				return shared.Errorf(shared.CodeBadArg, "messages[%d].content is required", i)
			}
		case shared.MessageNotice:
			if authorRole != shared.RoleLeader {
				return shared.Forbidden("only a leader can post notice cards")
			}
			if room.Kind != shared.RoomLeader {
				return shared.Forbidden("notice cards are only allowed in the leader room")
			}
		case shared.MessageApprovalRequest:
			if authorRole != shared.RoleLeader {
				return shared.Forbidden("only a leader can post approval_request cards")
			}
			if room.Kind != shared.RoomLeader {
				return shared.Forbidden("approval_request cards are only allowed in the leader room")
			}
			if err := ValidateApprovalData(m.Data); err != nil {
				return err
			}
		case shared.MessageDecision:
			if authorRole != shared.RoleCoS {
				return shared.Forbidden("decision messages can only be sent by boss or cos")
			}
			if _, err := ParseDecision(m.Data); err != nil {
				return err
			}
		case shared.MessageAcceptance:
			return shared.Forbidden("acceptance cards can only be created by acceptance_submit")
		case shared.MessageMeetingRequest:
			return shared.Forbidden("meeting_request cards can only be created by the meeting_request tool")
		default:
			return shared.Errorf(shared.CodeBadArg, "messages[%d].kind %q is not allowed", i, kind)
		}
		if m.Content.TextBytes() > MaxTextBytes {
			return shared.Errorf(shared.CodeBadArg, "messages[%d].content text exceeds %d bytes", i, MaxTextBytes)
		}
		hasRequest := false
		hasDecision := false
		firstRequestPartIdx := -1
		firstDecisionPartIdx := -1
		firstDecisionRequestID := ""
		for j, part := range m.Content {
			switch part.Type {
			case shared.ContentTypeRequest:
				hasRequest = true
				if firstRequestPartIdx < 0 {
					firstRequestPartIdx = j
				}
				if part.Request == nil {
					return contentPartError(shared.BadArg("request part is required"),
						fmt.Sprintf("messages[%d].content[%d].request is required", i, j),
						i, j, "", "request_required")
				}
				if rerr := ValidateRequestPart(*part.Request, authorRole); rerr != nil {
					return contentPartError(rerr, fmt.Sprintf("messages[%d].content[%d]: %s", i, j, rerr.Message),
						i, j, "", "invalid_request")
				}
			case shared.ContentTypeDecision:
				hasDecision = true
				if firstDecisionPartIdx < 0 {
					firstDecisionPartIdx = j
					if part.Decision != nil {
						firstDecisionRequestID = strings.TrimSpace(part.Decision.Request)
					}
				}
			}
		}
		if (hasRequest || hasDecision) && kind != shared.MessageText {
			partIdx := firstDecisionPartIdx
			if partIdx < 0 {
				partIdx = firstRequestPartIdx
			}
			if partIdx < 0 {
				partIdx = 0
			}
			return contentPartError(shared.BadArg("request/decision content requires kind=text"),
				fmt.Sprintf("messages[%d]: request/decision content parts require kind=text", i),
				i, partIdx, firstDecisionRequestID, "content_requires_text_kind")
		}
		if hasDecision {
			if batch.Interrupt {
				return contentPartError(shared.BadArg("decision messages cannot use interrupt"),
					fmt.Sprintf("messages[%d]: decision messages cannot use interrupt", i),
					i, firstDecisionPartIdx, firstDecisionRequestID, "decision_interrupt_forbidden")
			}
			if derr := ValidateDecisionContent(m.Content, fmt.Sprintf("messages[%d]", i), i); derr != nil {
				return derr
			}
		}
	}
	return nil
}

// ValidateApprovalData validates an approval_request card payload (D3 §2.4).
func ValidateApprovalData(raw json.RawMessage) *shared.Error {
	if len(raw) == 0 {
		return shared.BadArg("approval_request requires data.action (and data.summary)")
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil || data == nil {
		return shared.BadArg("approval_request data must be a JSON object")
	}
	if s, _ := data["action"].(string); strings.TrimSpace(s) == "" {
		return shared.BadArg("approval_request data.action is required")
	}
	return nil
}

// ValidateBossMessage validates a boss POST /api/v1/rooms/{id}/messages body.
// It returns the normalized kind.
func ValidateBossMessage(in shared.BossMessageInput) (string, *shared.Error) {
	if HasInterruptData(in.Data) {
		return "", shared.BadArg("data.interrupt is not allowed on boss messages; interrupt is only a room_say parameter")
	}
	kind := in.Kind
	if kind == "" {
		kind = shared.MessageText
	}
	switch kind {
	case shared.MessageText:
		if !in.Content.HasText() && !in.Content.HasObject() && !hasImageReferences(in.Data) && !HasReferenceData(in.Data) {
			return "", shared.BadArg("content is required")
		}
		if in.Content.TextBytes() > MaxTextBytes {
			return "", shared.BadArg("content is too long")
		}
		hasDecision := false
		for j, part := range in.Content {
			switch part.Type {
			case shared.ContentTypeRequest:
				base := shared.BadArg("boss request parts forbidden")
				return "", contentPartError(base, fmt.Sprintf("content[%d]: boss messages cannot contain request parts", j),
					0, j, "", "boss_request_forbidden")
			case shared.ContentTypeDecision:
				hasDecision = true
			}
		}
		if hasDecision {
			if err := ValidateDecisionContent(in.Content, "content", 0); err != nil {
				return "", err
			}
		}
	case shared.MessageDecision:
		for j, part := range in.Content {
			if part.Type == shared.ContentTypeRequest || part.Type == shared.ContentTypeDecision {
				return "", shared.Errorf(shared.CodeBadArg,
					"content[%d]: kind=decision uses data; send content decision parts with kind=text", j)
			}
		}
		if _, err := ParseDecision(in.Data); err != nil {
			return "", err
		}
	default:
		return "", shared.BadArg("boss messages must be kind=text or kind=decision")
	}
	return kind, nil
}

// HasReferenceData reports whether message data carries a non-empty data.ref
// object (a quoted-reference card). Only the presence is checked here; the
// application layer resolves the target and validates its shape/permissions.
func HasReferenceData(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return false
	}
	ref := strings.TrimSpace(string(fields[shared.RefKey]))
	return ref != "" && ref != "null" && ref != "{}" && ref != `""`
}

// hasImageReferences reports whether message data carries at least one image
// reference. An image-only text message is valid: the web composer sends an
// empty text with data.images, and the image chain validates each reference.
func hasImageReferences(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var data struct {
		Images []json.RawMessage `json:"images"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return false
	}
	return len(data.Images) > 0
}

// ParseDecision parses and validates `decision` message data.
func ParseDecision(raw json.RawMessage) (shared.DecisionData, *shared.Error) {
	var d shared.DecisionData
	if len(raw) == 0 {
		return d, shared.BadArg("decision requires data.refMessageId and data.decision")
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return d, shared.BadArg("decision data must be a JSON object")
	}
	if d.RefMessageID == "" {
		return d, shared.BadArg("data.refMessageId is required")
	}
	if d.Decision != shared.DecisionApproved && d.Decision != shared.DecisionRejected {
		return d, shared.BadArg("data.decision must be approved or rejected")
	}
	return d, nil
}

// Decisionable reports whether a card message kind can be decided by boss.
func Decisionable(messageKind string) bool {
	return messageKind == shared.MessageApprovalRequest || messageKind == shared.MessageAcceptance
}

// PageBounds clamps message pagination inputs.
func PageBounds(limit int) (int, *shared.Error) {
	if limit <= 0 {
		return DefaultPage, nil
	}
	if limit > MaxPageLimit {
		return 0, shared.BadArg("limit exceeds 200")
	}
	return limit, nil
}

// RoomScope returns the cursors.scope value for a room.
func RoomScope(roomID string) string { return "room:" + roomID }

// MainScope returns the cursors.scope value for a room's main conversation
// (messages with ThreadRootID == ""). It is independent of thread cursors and
// the room cursor so marking a main-conversation message read (for example
// when room_say rejects an overlapping batch) never swallows unread messages
// in other threads.
func MainScope(roomID string) string { return "main:" + roomID }

// ThreadScope returns the cursors.scope value for a thread.
func ThreadScope(threadRootID string) string { return "thread:" + threadRootID }
