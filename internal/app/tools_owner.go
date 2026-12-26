package app

import (
	"context"
	"encoding/json"
)

// toolIssueOwner is the MCP issue_owner tool: claim / transfer /
// release issue ownership for the CoS only (Boss uses HTTP override).
// Leaders and Niuma are denied by IssueOwnerBy/work.AuthorizeOwnerChange.
func toolIssueOwner(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		IssueID      string  `json:"issueId"`
		Action       string  `json:"action"`
		OwnerAgentID *string `json:"ownerAgentId"`
		Reason       string  `json:"reason"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	ownerAgentID := ""
	if args.OwnerAgentID != nil {
		ownerAgentID = *args.OwnerAgentID
	}
	return a.IssueOwnerBy(ctx, agentID, args.IssueID, args.Action, ownerAgentID, args.Reason)
}
