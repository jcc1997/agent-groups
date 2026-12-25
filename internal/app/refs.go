package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/platform/token"
)

// maxReferenceLabelRunes bounds the optional display label of a reference
// card. Longer labels are truncated (normalization, not an error).
const maxReferenceLabelRunes = 200

// referenceTarget is the client-supplied data.ref shape. Decoding into this
// struct drops every unknown field (url, sha256, size, text, ...), so forged
// derived values can never reach storage.
type referenceTarget struct {
	Type      string `json:"type"`
	IssueID   string `json:"issueId"`
	PageID    string `json:"pageId"`
	BlockID   string `json:"blockId"`
	Root      string `json:"root"`
	ProjectID string `json:"projectId"`
	AgentID   string `json:"agentId"`
	Path      string `json:"path"`
	ID        string `json:"id"`
	Label     string `json:"label"`
}

func truncateReferenceLabel(s string) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) > maxReferenceLabelRunes {
		runes = runes[:maxReferenceLabelRunes]
	}
	return string(runes)
}

// normalizeMessageData validates the reference card (data.ref) and image
// references of one new message and returns the canonical data plus the image
// ids to bind to the message. Both are reference-only: no referenced content is
// copied into the message row.
func (a *App) normalizeMessageData(ctx context.Context, q ports.Queries, actor actorInfo, agent *shared.Agent, data json.RawMessage) (json.RawMessage, []string, error) {
	data = stripReservedBossMarkerData(data)
	normalized, imageIDs, err := a.normalizeMessageImages(ctx, q, data)
	if err != nil {
		return nil, nil, err
	}
	normalized, refIDs, err := a.normalizeMessageReferences(ctx, q, actor, agent, normalized)
	if err != nil {
		return nil, nil, err
	}
	return normalized, append(imageIDs, refIDs...), nil
}

// stripReservedBossMarkerData removes reserved Boss-delegation marker keys from
// client-supplied data. The durable marker lives in the top-level
// messages.boss_authored column; no client (including Leader/Niuma) can forge
// it through data, and Boss-as-CoS rows never carry a duplicate marker key.
func stripReservedBossMarkerData(data json.RawMessage) json.RawMessage {
	if len(data) == 0 {
		return data
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return data
	}
	changed := false
	for _, key := range []string{"bossAuthored", "boss_authored", "delegatedByBoss", "spokenByBoss"} {
		if _, ok := fields[key]; ok {
			delete(fields, key)
			changed = true
		}
	}
	if !changed {
		return data
	}
	if len(fields) == 0 {
		return json.RawMessage("{}")
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return data
	}
	return out
}

// normalizeMessageReferences rewrites data.ref (when present) with the
// authoritative server-owned shape. Unknown/forged fields are dropped.
func (a *App) normalizeMessageReferences(ctx context.Context, q ports.Queries, actor actorInfo, agent *shared.Agent, data json.RawMessage) (json.RawMessage, []string, error) {
	if len(data) == 0 {
		return data, nil, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, nil, shared.BadArg("message data must be a JSON object")
	}
	rawRef, ok := fields[shared.RefKey]
	if !ok {
		return data, nil, nil
	}
	ref, fileID, rerr := a.resolveReference(ctx, q, actor, agent, rawRef)
	if rerr != nil {
		return nil, nil, rerr
	}
	encoded, err := json.Marshal(ref)
	if err != nil {
		return nil, nil, internal(err)
	}
	fields[shared.RefKey] = encoded
	out, err := json.Marshal(fields)
	if err != nil {
		return nil, nil, internal(err)
	}
	var ids []string
	if fileID != "" {
		ids = append(ids, fileID)
	}
	return out, ids, nil
}

// resolveReference validates one data.ref: shape, target existence and the
// caller's read permission (existing board/knowledge/image rules). It returns
// the canonical reference and, for type=file, the attachment id to bind.
func (a *App) resolveReference(ctx context.Context, q ports.Queries, actor actorInfo, agent *shared.Agent, raw json.RawMessage) (shared.Reference, string, *shared.Error) {
	if len(raw) == 0 || string(raw) == "null" {
		return shared.Reference{}, "", shared.BadArg("data.ref must be an object")
	}
	var in referenceTarget
	if err := json.Unmarshal(raw, &in); err != nil {
		return shared.Reference{}, "", shared.BadArg("data.ref must be a JSON object")
	}
	ref := shared.Reference{Type: strings.ToLower(strings.TrimSpace(in.Type)), Label: truncateReferenceLabel(in.Label)}
	switch ref.Type {
	case shared.RefTypeBoard:
		ref, rerr := a.resolveBoardReference(ctx, q, agent, in, ref)
		return ref, "", rerr
	case shared.RefTypeKnowledge:
		ref, rerr := a.resolveKnowledgeReference(ctx, q, agent, in, ref)
		return ref, "", rerr
	case shared.RefTypeFile:
		ref, rerr := a.resolveFileReference(ctx, q, actor, in, ref)
		return ref, ref.ID, rerr
	default:
		return shared.Reference{}, "", shared.BadArg("data.ref.type must be board|knowledge|file")
	}
}

func (a *App) resolveBoardReference(ctx context.Context, q ports.Queries, agent *shared.Agent, in referenceTarget, ref shared.Reference) (shared.Reference, *shared.Error) {
	issueID := strings.TrimSpace(in.IssueID)
	if issueID == "" {
		return shared.Reference{}, shared.BadArg("data.ref.issueId is required for type=board")
	}
	pageID := strings.TrimSpace(in.PageID)
	if pageID == "" {
		pageID = defaultPageID
	}
	if perr := validatePageID(pageID); perr != nil {
		return shared.Reference{}, perr
	}
	req, found, err := q.GetIssue(ctx, issueID)
	if err != nil {
		return shared.Reference{}, internal(err)
	}
	if !found {
		return shared.Reference{}, shared.NotFound("issue not found: " + issueID)
	}
	if agent != nil {
		if aerr := boardAccessAllowed(*agent, req); aerr != nil {
			return shared.Reference{}, aerr
		}
	}
	if a.boards == nil {
		return shared.Reference{}, shared.InternalErr("whiteboard store is not configured")
	}
	page, found, err := a.boards.ReadPage(ctx, req.ProjectID, req.ID, pageID)
	if err != nil {
		return shared.Reference{}, internal(err)
	}
	if !found {
		return shared.Reference{}, shared.NotFound("board page not found: " + pageID)
	}
	blockID := strings.TrimSpace(in.BlockID)
	if blockID != "" && blockIndex(page, blockID) < 0 {
		return shared.Reference{}, shared.NotFound("board block not found: " + blockID)
	}
	ref.IssueID = req.ID
	ref.PageID = pageID
	ref.BlockID = blockID
	return ref, nil
}

func (a *App) resolveKnowledgeReference(ctx context.Context, q ports.Queries, agent *shared.Agent, in referenceTarget, ref shared.Reference) (shared.Reference, *shared.Error) {
	rootName := strings.ToLower(strings.TrimSpace(in.Root))
	switch rootName {
	case "agent", "boss", "project":
	default:
		return shared.Reference{}, shared.BadArg("data.ref.root must be agent|boss|project")
	}
	path := strings.TrimSpace(in.Path)
	if path == "" {
		return shared.Reference{}, shared.BadArg("data.ref.path is required for type=knowledge")
	}
	clean, perr := files.ValidateRelPath(path)
	if perr != nil {
		return shared.Reference{}, knowledgePathError(perr, path)
	}
	path = filepath.ToSlash(clean)

	root := files.DocRoot{Kind: rootName}
	switch rootName {
	case "agent":
		agentID := strings.TrimSpace(in.AgentID)
		if agent != nil {
			// No cross-agent access exists: an agent always references its own root.
			agentID = agent.ID
		}
		if agentID == "" {
			return shared.Reference{}, shared.BadArg("data.ref.agentId is required for root=agent")
		}
		root.AgentID = agentID
		ref.AgentID = agentID
	case "project":
		projectID := strings.TrimSpace(in.ProjectID)
		if projectID == "" {
			return shared.Reference{}, shared.BadArg("data.ref.projectId is required for root=project")
		}
		project, found, err := q.GetProject(ctx, projectID)
		if err != nil {
			return shared.Reference{}, internal(err)
		}
		if !found {
			return shared.Reference{}, shared.NotFound("project not found: " + projectID)
		}
		root.ProjectID = project.ID
		ref.ProjectID = project.ID
	}
	if agent != nil {
		if kerr := knowledgeRootAllowed(*agent, root.Kind, false); kerr != nil {
			return shared.Reference{}, kerr
		}
	}
	if _, err := a.docsStore().Read(ctx, root, path); err != nil {
		return shared.Reference{}, knowledgePathError(err, path)
	}
	ref.Root = root.Kind
	ref.Path = path
	return ref, nil
}

func (a *App) resolveFileReference(ctx context.Context, q ports.Queries, actor actorInfo, in referenceTarget, ref shared.Reference) (shared.Reference, *shared.Error) {
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return shared.Reference{}, shared.BadArg("data.ref.id is required for type=file")
	}
	img, found, err := q.GetImage(ctx, id)
	if err != nil {
		return shared.Reference{}, internal(err)
	}
	if !found {
		return shared.Reference{}, shared.NotFound("file not found: " + id)
	}
	principalKind, principalID := token.KindAgent, actor.ID
	if actor.Role == shared.RoleBoss {
		principalKind = token.KindBoss
	}
	if perr := imageAccessAllowed(ctx, q, img, principalKind, principalID); perr != nil {
		return shared.Reference{}, perr
	}
	ref.ID = img.ID
	return ref, nil
}
