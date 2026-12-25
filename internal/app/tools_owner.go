package app

import (
	"context"
	"encoding/json"
)

// toolIssueOwner is the MCP issue_owner tool: claim / transfer /
// release issue ownership for leaders and the cos. The in-flight
// guard and Boss-override hint live in work.AuthorizeOwnerChange.
func toolIssueOwner(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		IssueID      string  `json:"issueId"`
		Action       string  `json:"action"`
		OwnerAgentID *string `json:"ownerAgentId"`
		Reason       string  `json:"reason"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	ownerAgentID := ""
	if args.OwnerAgentID != nil {
		ownerAgentID = *args.OwnerAgentID
	}
	return a.IssueOwnerBy(ctx, agentID, args.IssueID, args.Action, ownerAgentID, args.Reason)
}
