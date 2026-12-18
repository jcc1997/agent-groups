// Package rooms holds room/message rules: message kinds, card payload
// validation, batch limits and the posting gate (D3 §2.5, D4 messages).
//
// Storage and delivery are orchestrated by the application layer.
package rooms

import (
	"encoding/json"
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

// SayInput is one message in a room_say batch.
type SayInput struct {
	Kind         string          `json:"kind"`
	Text         string          `json:"text"`
	Data         json.RawMessage `json:"data,omitempty"`
	ThreadRootID string          `json:"threadRootId,omitempty"`
}

// SayBatch is the room_say tool argument set after parsing.
type SayBatch struct {
	RoomID          string     `json:"roomId"`
	ThreadRootID    string     `json:"threadRootId,omitempty"`
	Messages        []SayInput `json:"messages"`
	Mentions        []string   `json:"mentions,omitempty"`
	ClientRequestID string     `json:"clientRequestId,omitempty"`
}

// NormalizeData returns the card payload as a valid JSON object, defaulting to
// "{}" for nil/empty/invalid input.
func NormalizeData(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || !json.Valid(raw) {
		return json.RawMessage("{}")
	}
	return raw
}

// ValidateSayBatch validates an agent room_say call against the room and the
// author's role (D3 §2.5 batch semantics + §2.7 role restrictions).
func ValidateSayBatch(room shared.Room, authorRole string, batch SayBatch) *shared.Error {
	if room.Status == shared.RoomClosed {
		return shared.NewError(shared.CodeRoomClosed, "room is closed").WithHint("closed rooms are read-only")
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
			if strings.TrimSpace(m.Text) == "" {
				return shared.Errorf(shared.CodeBadArg, "messages[%d].text is required", i)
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
			if authorRole != shared.RoleSecretary {
				return shared.Forbidden("decision messages can only be sent by boss or secretary")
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
		if len(m.Text) > MaxTextBytes {
			return shared.Errorf(shared.CodeBadArg, "messages[%d].text exceeds %d bytes", i, MaxTextBytes)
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

// imageCount returns the number of chat image attachments in message data.
// Images ride inside `data` as data URLs (no separate upload storage).
func imageCount(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var data struct {
		Images []json.RawMessage `json:"images"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return 0
	}
	return len(data.Images)
}

// ValidateBossMessage validates a boss POST /api/v1/rooms/{id}/messages body.
// It returns the normalized kind.
func ValidateBossMessage(in shared.BossMessageInput) (string, *shared.Error) {
	kind := in.Kind
	if kind == "" {
		kind = shared.MessageText
	}
	switch kind {
	case shared.MessageText:
		// An image-only message is allowed: the text may be empty when the
		// data carries image attachments. Everything else still needs text.
		if strings.TrimSpace(in.Text) == "" && imageCount(in.Data) == 0 {
			return "", shared.BadArg("text is required")
		}
		if len(in.Text) > MaxTextBytes {
			return "", shared.BadArg("text is too long")
		}
	case shared.MessageDecision:
		if _, err := ParseDecision(in.Data); err != nil {
			return "", err
		}
	default:
		return "", shared.BadArg("boss messages must be kind=text or kind=decision")
	}
	return kind, nil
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

// ThreadScope returns the cursors.scope value for a thread.
func ThreadScope(threadRootID string) string { return "thread:" + threadRootID }
