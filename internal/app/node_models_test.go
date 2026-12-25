package app

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

const modelsRefreshEnabledCaps = `{"runtimes":[{"id":"opencode","version":"v2.6.1"}],"modelsRefresh":true}`
const modelsRefreshLegacyCaps = `{"runtimes":[{"id":"opencode","version":"v2.6.1"}]}`

type modelsAckControl struct {
	mu      sync.Mutex
	calls   []nodewire.ModelsRefresh
	replies []nodewire.Ack
	ignore  bool
	delay   time.Duration
}

func (c *modelsAckControl) record(call nodewire.ModelsRefresh) {
	c.mu.Lock()
	c.calls = append(c.calls, call)
	c.mu.Unlock()
}

func (c *modelsAckControl) nextReply() (nodewire.Ack, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ignore || len(c.replies) == 0 {
		return nodewire.Ack{}, false
	}
	reply := c.replies[0]
	c.replies = c.replies[1:]
	return reply, true
}

func (c *modelsAckControl) callList() []nodewire.ModelsRefresh {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]nodewire.ModelsRefresh(nil), c.calls...)
}

func modelsCapsJSON(t *testing.T, runtimeID, status string, models []string, errMsg string) json.RawMessage {
	t.Helper()
	rt := map[string]any{
		"id":              runtimeID,
		"version":         "v2.6.1",
		"modelsSource":    "probe",
		"modelsStatus":    status,
		"models":          models,
		"modelsFetchedAt": "2026-12-24T09:30:00Z",
	}
	if errMsg != "" {
		rt["modelsError"] = errMsg
	}
	raw, err := json.Marshal(map[string]any{
		"runtimes":      []any{rt},
		"toolOutput":    true,
		"modelsRefresh": true,
	})
	if err != nil {
		t.Fatalf("marshal caps: %v", err)
	}
	return raw
}

func newModelsNodeHarness(t *testing.T, caps string) (*appEnv, shared.Node, *fakeNodeConn, *modelsAckControl) {
	t.Helper()
	env := newNodeModeEnv(t)
	conn := &fakeNodeConn{}
	node := addTestNode(t, env, "node-models", caps, conn)
	control := &modelsAckControl{}
	conn.onSend = func(frame nodewire.Frame) {
		if frame.Type != nodewire.TypeNodeModelsRefresh {
			return
		}
		var call nodewire.ModelsRefresh
		if err := json.Unmarshal(frame.Payload, &call); err != nil {
			return
		}
		control.record(call)
		reply, ok := control.nextReply()
		if !ok {
			return
		}
		if reply.CommandID == "" {
			reply.CommandID = frame.ID
		}
		send := func() {
			payload, _ := json.Marshal(reply)
			env.app.HandleNodeFrame(node.ID, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
		}
		if control.delay > 0 {
			go func() {
				time.Sleep(control.delay)
				send()
			}()
			return
		}
		send()
	}
	return env, node, conn, control
}

func decodeNodeModels(t *testing.T, caps json.RawMessage) (status, errMsg string, models []string) {
	t.Helper()
	var parsed struct {
		Runtimes []struct {
			ID           string   `json:"id"`
			Models       []string `json:"models"`
			ModelsStatus string   `json:"modelsStatus"`
			ModelsError  string   `json:"modelsError"`
		} `json:"runtimes"`
	}
	if err := json.Unmarshal(caps, &parsed); err != nil {
		t.Fatalf("decode capabilities: %v", err)
	}
	for _, rt := range parsed.Runtimes {
		if rt.ID == shared.RuntimeOpencode {
			return rt.ModelsStatus, rt.ModelsError, rt.Models
		}
	}
	return "", "", nil
}

func TestRefreshNodeModelsPersistsAndRecoversAfterError(t *testing.T) {
	env, node, _, control := newModelsNodeHarness(t, modelsRefreshEnabledCaps)
	ctx := context.Background()
	control.replies = []nodewire.Ack{
		{Capabilities: modelsCapsJSON(t, "opencode", "error", []string{"opencode-go/hy4-flash"}, "opencode models failed (exit 1)")},
		{Capabilities: modelsCapsJSON(t, "opencode", "ok", []string{"opencode-go/hy4-flash", "opencode-go/deepseek-v4.1-flash"}, "")},
	}

	// First refresh: probe failed, but the HTTP flow completed (no Go error);
	// per-runtime error is in capabilities and persisted.
	got, err := env.app.RefreshNodeModels(ctx, node.ID, "opencode")
	if err != nil {
		t.Fatalf("first refresh: %v", err)
	}
	status, errMsg, models := decodeNodeModels(t, got.Capabilities)
	if status != "error" || errMsg != "opencode models failed (exit 1)" || len(models) != 1 {
		t.Fatalf("first refresh caps = status %q err %q models %v", status, errMsg, models)
	}
	stored, found, err := env.store.GetNode(ctx, node.ID)
	if err != nil || !found {
		t.Fatalf("store.GetNode: found=%v err=%v", found, err)
	}
	if s, e, _ := decodeNodeModels(t, stored.Capabilities); s != "error" || e == "" {
		t.Fatalf("stored caps after failure = status %q err %q", s, e)
	}

	// Retry: succeeds and updates the persisted capability atomically with 200.
	got, err = env.app.RefreshNodeModels(ctx, node.ID, "opencode")
	if err != nil {
		t.Fatalf("retry refresh: %v", err)
	}
	status, errMsg, models = decodeNodeModels(t, got.Capabilities)
	if status != "ok" || errMsg != "" || len(models) != 2 || models[0] != "opencode-go/hy4-flash" {
		t.Fatalf("retry caps = status %q err %q models %v", status, errMsg, models)
	}
	nodes, err := env.app.ListNodes(ctx)
	if err != nil || len(nodes) != 1 {
		t.Fatalf("ListNodes = %d err=%v", len(nodes), err)
	}
	status, _, models = decodeNodeModels(t, nodes[0].Capabilities)
	if status != "ok" || len(models) != 2 || models[0] != "opencode-go/hy4-flash" {
		t.Fatalf("ListNodes caps = status %q models %v", status, models)
	}

	calls := control.callList()
	if len(calls) != 2 {
		t.Fatalf("refresh calls = %d, want 2", len(calls))
	}
	for i, c := range calls {
		if c.Runtime != "opencode" || c.CommandID == "" {
			t.Fatalf("call[%d] = %+v, want runtime=opencode with commandId", i, c)
		}
	}
}

func TestRefreshNodeModelsValidationUnsupportedAndAllRuntimes(t *testing.T) {
	env, node, _, control := newModelsNodeHarness(t, modelsRefreshEnabledCaps)
	ctx := context.Background()
	control.replies = []nodewire.Ack{{Capabilities: modelsCapsJSON(t, "opencode", "ok", []string{"opencode-go/hy4-flash"}, "")}}

	if _, err := env.app.RefreshNodeModels(ctx, node.ID, "bogus"); err == nil {
		t.Fatal("bad runtime = nil error, want BAD_ARG")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeBadArg || shared.HTTPStatus(se.Code) != 400 {
		t.Fatalf("bad runtime error = %v, want BAD_ARG/400", err)
	}
	if got := len(control.callList()); got != 0 {
		t.Fatalf("invalid runtime sent %d node frames, want 0", got)
	}

	// Empty runtime refreshes all supported runtimes and forwards empty runtime.
	if _, err := env.app.RefreshNodeModels(ctx, node.ID, ""); err != nil {
		t.Fatalf("refresh all: %v", err)
	}
	calls := control.callList()
	if len(calls) != 1 || calls[0].Runtime != "" {
		t.Fatalf("refresh-all calls = %+v, want one with empty runtime", calls)
	}

	if _, err := env.app.RefreshNodeModels(ctx, "node_missing", ""); err == nil {
		t.Fatal("missing node = nil error")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNotFound {
		t.Fatalf("missing node error = %v, want NOT_FOUND", err)
	}

	legacy, legacyNode, _, _ := newModelsNodeHarness(t, modelsRefreshLegacyCaps)
	if _, err := legacy.app.RefreshNodeModels(ctx, legacyNode.ID, ""); err == nil {
		t.Fatal("legacy node = nil error, want MODELS_REFRESH_UNSUPPORTED")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeModelsRefreshUnsupported ||
		shared.HTTPStatus(se.Code) != 409 {
		t.Fatalf("legacy node error = %v, want MODELS_REFRESH_UNSUPPORTED/409", err)
	}
}

func TestRefreshNodeModelsOfflineTimeoutAndRevoked(t *testing.T) {
	ctx := context.Background()

	// Offline: registered node dropped its connection.
	offlineEnv, offlineNode, offlineConn, _ := newModelsNodeHarness(t, modelsRefreshEnabledCaps)
	offlineEnv.app.UnregisterNodeConnection(offlineNode.ID, offlineConn)
	if _, err := offlineEnv.app.RefreshNodeModels(ctx, offlineNode.ID, ""); err == nil {
		t.Fatal("offline refresh = nil error")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNodeOffline || !se.Retryable ||
		shared.HTTPStatus(se.Code) != 503 {
		t.Fatalf("offline error = %v, want NODE_OFFLINE/503 retryable", err)
	}

	// Silent node: bounded ack timeout -> retryable NODE_ACK_TIMEOUT/504.
	env, node, _, control := newModelsNodeHarness(t, modelsRefreshEnabledCaps)
	control.ignore = true
	env.app.broker.modelsRefreshAckTimeout = 60 * time.Millisecond
	start := time.Now()
	if _, err := env.app.RefreshNodeModels(ctx, node.ID, ""); err == nil {
		t.Fatal("timeout refresh = nil error")
	} else {
		var se *shared.Error
		if !errors.As(err, &se) || se.Code != shared.CodeNodeAckTimeout || !se.Retryable ||
			shared.HTTPStatus(se.Code) != 504 {
			t.Fatalf("timeout error = %v, want NODE_ACK_TIMEOUT/504 retryable", err)
		}
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout took %s, seam not honored", elapsed)
	}

	// Revoked node: CONFLICT/409.
	if err := env.app.RevokeNode(ctx, node.ID); err != nil {
		t.Fatalf("revoke node: %v", err)
	}
	if _, err := env.app.RefreshNodeModels(ctx, node.ID, ""); err == nil {
		t.Fatal("revoked refresh = nil error")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeConflict || shared.HTTPStatus(se.Code) != 409 {
		t.Fatalf("revoked error = %v, want CONFLICT/409", err)
	}
}

// TestRefreshNodeModelsRejectsInvalidAckCapabilities drives real frames
// through the broker: valid JSON that is not an object (string/null/array/
// number) must be rejected before it can overwrite the persisted snapshot.
func TestRefreshNodeModelsRejectsInvalidAckCapabilities(t *testing.T) {
	env, node, _, control := newModelsNodeHarness(t, modelsRefreshEnabledCaps)
	ctx := context.Background()
	for _, rawCaps := range []string{`"garbage"`, `null`, `[]`, `42`} {
		control.replies = append(control.replies, nodewire.Ack{Capabilities: json.RawMessage(rawCaps)})
		if _, err := env.app.RefreshNodeModels(ctx, node.ID, ""); err == nil {
			t.Fatalf("non-object ack capabilities %s = nil error, want error", rawCaps)
		} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeInternal {
			t.Fatalf("non-object ack capabilities %s error = %v, want INTERNAL", rawCaps, err)
		}
		stored, found, err := env.store.GetNode(ctx, node.ID)
		if err != nil || !found {
			t.Fatalf("GetNode after %s: found=%v err=%v", rawCaps, found, err)
		}
		if string(stored.Capabilities) != modelsRefreshEnabledCaps {
			t.Fatalf("non-object ack capabilities %s were persisted: %s", rawCaps, stored.Capabilities)
		}
	}
}

// modelsWriteFailConn fails every outbound send, simulating a connection that
// breaks while the Hub writes the refresh command.
type modelsWriteFailConn struct{ err error }

func (c modelsWriteFailConn) Send(context.Context, nodewire.Frame) error { return c.err }
func (c modelsWriteFailConn) Close()                                     {}

func TestRefreshNodeModelsWriteFailureIsRetryableOffline(t *testing.T) {
	env, node, _, _ := newModelsNodeHarness(t, modelsRefreshEnabledCaps)
	failConn := modelsWriteFailConn{err: errors.New("write: broken pipe")}
	env.app.RegisterNodeConnection(node.ID, failConn)
	t.Cleanup(func() { env.app.UnregisterNodeConnection(node.ID, failConn) })

	_, err := env.app.RefreshNodeModels(context.Background(), node.ID, "")
	if err == nil {
		t.Fatal("write failure refresh = nil error, want NODE_OFFLINE")
	}
	se, ok := shared.AsError(err)
	if !ok || se.Code != shared.CodeNodeOffline || !se.Retryable || shared.HTTPStatus(se.Code) != 503 {
		t.Fatalf("write failure error = %v, want NODE_OFFLINE/503 retryable", err)
	}
}
