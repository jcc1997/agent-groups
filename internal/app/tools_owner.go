package app

import (
	"context"
	"encoding/json"
)

// toolRequirementOwner is the MCP requirement_owner tool: claim / transfer /
// release requirement ownership for leaders and the secretary. The in-flight
// guard and Boss-override hint live in work.AuthorizeOwnerChange.
func toolRequirementOwner(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RequirementID string  `json:"requirementId"`
		Action        string  `json:"action"`
		OwnerAgentID  *string `json:"ownerAgentId"`
		Reason        string  `json:"reason"`
	}
	if derr := decodeArgs(raw, &args); derr != nil {
		return nil, derr
	}
	ownerAgentID := ""
	if args.OwnerAgentID != nil {
		ownerAgentID = *args.OwnerAgentID
	}
	return a.RequirementOwnerBy(ctx, agentID, args.RequirementID, args.Action, ownerAgentID, args.Reason)
}
