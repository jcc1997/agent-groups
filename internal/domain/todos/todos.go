// Package todos holds todo rules: at most one pending todo per leader and the
// one-line title requirement (D3 §2.5 todo rules). Todo state is projected from
// card messages; storage lives in the application/infra layers.
package todos

import (
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
)

// TitleMaxLen is the maximum todo title length.
const TitleMaxLen = 300

// ValidateNew validates a todo projected from a card message.
func ValidateNew(kind, title string) *shared.Error {
	switch kind {
	case shared.TodoMeeting, shared.TodoApproval, shared.TodoAcceptance:
	default:
		return shared.Errorf(shared.CodeBadArg, "unsupported todo kind %q", kind)
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return shared.BadArg("todo title is required")
	}
	if len(title) > TitleMaxLen {
		return shared.BadArg("todo title is too long")
	}
	return nil
}

// CardContext is the JSON payload stored in todos.context for card todos.
type CardContext struct {
	RoomID        string   `json:"roomId"`
	RoomKind      string   `json:"roomKind"`
	CardID        string   `json:"cardMessageId"`
	Kind          string   `json:"kind"`
	Summary       string   `json:"summary,omitempty"`
	Action        string   `json:"action,omitempty"`
	Branch        string   `json:"branch,omitempty"`
	RequirementID string   `json:"requirementId,omitempty"`
	Options       []string `json:"options,omitempty"`
}

// BuildContext serializes a todo context payload.
func BuildContext(c CardContext) json.RawMessage {
	raw, err := json.Marshal(c)
	if err != nil {
		return json.RawMessage("{}")
	}
	return raw
}

// TitleForCard derives the one-line todo title from a card message.
func TitleForCard(summary, action, roomTitle string) string {
	for _, candidate := range []string{action, summary, roomTitle} {
		if t := strings.TrimSpace(candidate); t != "" {
			return truncate(t, TitleMaxLen)
		}
	}
	return "审批待处理"
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}
