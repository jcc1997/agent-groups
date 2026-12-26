package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestNodeLocalProjection(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	now := nowString()
	localNode := shared.Node{ID: "node_local", Name: "本机", TokenHash: "hash_local", CreatedAt: now, LastSeenAt: now}
	remoteNode := shared.Node{ID: "node_remote", Name: "远端", TokenHash: "hash_remote", CreatedAt: now, LastSeenAt: now}
	for _, n := range []shared.Node{localNode, remoteNode} {
		if err := env.store.CreateNode(ctx, n); err != nil {
			t.Fatalf("CreateNode %s: %v", n.ID, err)
		}
	}
	env.app.SetLocalNodeID(localNode.ID)

	list, err := env.app.ListNodes(ctx)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListNodes = %+v err=%v", list, err)
	}
	byID := map[string]shared.Node{}
	for _, n := range list {
		byID[n.ID] = n
	}
	if !byID[localNode.ID].Local || byID[remoteNode.ID].Local {
		t.Fatalf("ListNodes local flags: local=%v remote=%v", byID[localNode.ID].Local, byID[remoteNode.ID].Local)
	}
	got, err := env.app.GetNode(ctx, localNode.ID)
	if err != nil || !got.Local {
		t.Fatalf("GetNode local = %+v err=%v", got, err)
	}
	remote, err := env.app.GetNode(ctx, remoteNode.ID)
	if err != nil || remote.Local {
		t.Fatalf("GetNode remote = %+v err=%v", remote, err)
	}
	localJSON, _ := json.Marshal(got)
	if !strings.Contains(string(localJSON), `"local":true`) {
		t.Fatalf("local node JSON missing local:true: %s", localJSON)
	}
	remoteJSON, _ := json.Marshal(remote)
	if strings.Contains(string(remoteJSON), `"local"`) {
		t.Fatalf("non-local node JSON must omit local: %s", remoteJSON)
	}

	// Offline and revoked local rows keep local:true (id still points local).
	if _, err := env.db.Exec(`UPDATE nodes SET last_seen_at = '2000-01-01T00:00:00Z' WHERE id = ?`, localNode.ID); err != nil {
		t.Fatalf("age local node: %v", err)
	}
	offline, err := env.app.GetNode(ctx, localNode.ID)
	if err != nil || !offline.Local || offline.Status != shared.NodeOffline {
		t.Fatalf("offline local node = %+v err=%v", offline, err)
	}
	if err := env.app.RevokeNode(ctx, localNode.ID); err != nil {
		t.Fatalf("revoke local node: %v", err)
	}
	revoked, err := env.app.GetNode(ctx, localNode.ID)
	if err != nil || !revoked.Local || revoked.Status != shared.NodeRevoked {
		t.Fatalf("revoked local node = %+v err=%v", revoked, err)
	}

	// Empty or stale local id never marks a real node.
	env.app.SetLocalNodeID("node_missing")
	list, _ = env.app.ListNodes(ctx)
	for _, n := range list {
		if n.Local {
			t.Fatalf("stale local id marked %s local", n.ID)
		}
	}
	env.app.SetLocalNodeID("")
	if remote, _ = env.app.GetNode(ctx, remoteNode.ID); remote.Local {
		t.Fatalf("empty local id marked remote local")
	}
}
