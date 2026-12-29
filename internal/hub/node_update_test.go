package hub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodedist"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/version"
)

const testNodeCapsJSON = `{"runtimes":[{"id":"fake","version":"in-process"}]}`

// joinTestNode performs the real join-token + join HTTP flow and returns the
// node id and its node bearer token (no WebSocket yet).
func joinTestNode(t *testing.T, env *nodeFlowEnv, name, versionLabel, platform, arch string) (nodeID, token string) {
	t.Helper()
	status, body := env.do(http.MethodPost, "/api/v1/nodes/join-token", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("join-token = %d %v", status, body)
	}
	joinToken := body["data"].(map[string]any)["token"].(string)
	status, body = env.do(http.MethodPost, "/api/v1/nodes/join", "", map[string]any{
		"token": joinToken, "name": name, "version": versionLabel,
		"platform": platform, "arch": arch,
		"capabilities": map[string]any{"runtimes": []any{map[string]any{"id": "fake", "version": "in-process"}}},
	})
	if status != http.StatusOK {
		t.Fatalf("join node = %d %v", status, body)
	}
	data := body["data"].(map[string]any)
	node := data["node"].(map[string]any)
	return node["id"].(string), data["token"].(string)
}

// connectFlowTestNode completes node.hello over the real node WebSocket,
// records hub→node frames and returns the welcome payload.
func connectFlowTestNode(t *testing.T, env *nodeFlowEnv, nodeID, token, versionLabel, platform, arch string) (*websocket.Conn, *wsFrameRecorder, nodewire.Welcome) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	wsURL := "ws" + strings.TrimPrefix(env.server.URL, "http") + "/api/v1/nodes/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
	})
	if err != nil {
		t.Fatalf("dial node ws: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	hello, _ := json.Marshal(nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: versionLabel, Platform: platform, Arch: arch,
		Capabilities: json.RawMessage(testNodeCapsJSON),
	})
	helloFrame, _ := json.Marshal(nodewire.Frame{Type: nodewire.TypeNodeHello, Payload: hello})
	if err := conn.Write(ctx, websocket.MessageText, helloFrame); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	typ, data, err := conn.Read(ctx)
	if err != nil || typ != websocket.MessageText {
		t.Fatalf("read welcome: typ=%v err=%v", typ, err)
	}
	var wf nodewire.Frame
	if err := json.Unmarshal(data, &wf); err != nil || wf.Type != nodewire.TypeNodeWelcome {
		t.Fatalf("welcome frame = %s err=%v", data, err)
	}
	var welcome nodewire.Welcome
	if err := json.Unmarshal(wf.Payload, &welcome); err != nil {
		t.Fatalf("decode welcome: %v", err)
	}
	rec := &wsFrameRecorder{}
	go func() {
		for {
			typ, data, rerr := conn.Read(ctx)
			if rerr != nil {
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var frame nodewire.Frame
			if json.Unmarshal(data, &frame) != nil {
				continue
			}
			rec.add(frame)
		}
	}()
	return conn, rec, welcome
}

// writeHubDistBuild writes agent-groups-<platform> files and a manifest under
// <dataDir>/node-dist/<version>/; returns per-platform sha256 and sizes.
func writeHubDistBuild(t *testing.T, dataDir, versionLabel string, files map[string]string) (map[string]string, map[string]int64) {
	t.Helper()
	dir := filepath.Join(nodedist.Dir(dataDir), versionLabel)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir dist: %v", err)
	}
	hashes := map[string]string{}
	sizes := map[string]int64{}
	for platform, body := range files {
		name := nodedist.BinaryPrefix + platform
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatalf("write dist artifact %s: %v", name, err)
		}
		sum := sha256.Sum256([]byte(body))
		hashes[platform] = hex.EncodeToString(sum[:])
		sizes[platform] = int64(len(body))
	}
	if _, err := nodedist.WriteManifest(dir, versionLabel); err != nil {
		t.Fatalf("WriteManifest(%s): %v", versionLabel, err)
	}
	return hashes, sizes
}

func rawGet(t *testing.T, url, bearer string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, body
}

// TestNodeWelcomeCarriesBuildCompatAndOldNodesStillConnect: an incompatible
// node must still complete the handshake (so it can be updated); welcome
// carries the hub version + declared range and the nodes API projects
// compatible/compatRange.
func TestNodeWelcomeCarriesBuildCompatAndOldNodesStillConnect(t *testing.T) {
	env := newNodeFlowEnv(t)

	oldID, oldToken := joinTestNode(t, env, "old-node", "v0.1.0", "linux", "amd64")
	_, _, welcome := connectFlowTestNode(t, env, oldID, oldToken, "v0.1.0", "linux", "amd64")
	if welcome.Protocol != nodewire.ProtocolVersion || welcome.Error != "" || welcome.NodeID != oldID {
		t.Fatalf("incompatible node welcome = %+v, want accepted protocol=%d", welcome, nodewire.ProtocolVersion)
	}
	if welcome.HubVersion != "test" {
		t.Fatalf("welcome hubVersion = %q, want %q", welcome.HubVersion, "test")
	}
	if welcome.NodeCompatMin != version.NodeCompatMin || welcome.NodeCompatMax != version.NodeCompatMax {
		t.Fatalf("welcome compat range = %q..%q, want %q..%q", welcome.NodeCompatMin, welcome.NodeCompatMax, version.NodeCompatMin, version.NodeCompatMax)
	}

	status, body := env.do(http.MethodGet, "/api/v1/nodes/"+oldID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("get old node = %d %v", status, body)
	}
	node := body["data"].(map[string]any)["node"].(map[string]any)
	if compatible, ok := node["compatible"].(bool); !ok || compatible {
		t.Fatalf("old node compatible = %v (present=%v), want false", node["compatible"], ok)
	}
	if node["compatRange"] != version.CompatRangeString() {
		t.Fatalf("old node compatRange = %v, want %q", node["compatRange"], version.CompatRangeString())
	}
	if node["status"] != "online" {
		t.Fatalf("old node status = %v, want online", node["status"])
	}

	// A compatible node on the same hub projects compatible=true.
	okID, okToken := joinTestNode(t, env, "ok-node", "v0.2.0-alpha.2", "linux", "amd64")
	_, _, okWelcome := connectFlowTestNode(t, env, okID, okToken, "v0.2.0-alpha.2", "linux", "amd64")
	if okWelcome.Error != "" {
		t.Fatalf("compatible node welcome error = %q", okWelcome.Error)
	}
	status, body = env.do(http.MethodGet, "/api/v1/nodes", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("list nodes = %d %v", status, body)
	}
	byID := map[string]map[string]any{}
	for _, item := range body["data"].(map[string]any)["nodes"].([]any) {
		n := item.(map[string]any)
		byID[n["id"].(string)] = n
	}
	if byID[oldID]["compatible"] != false {
		t.Fatalf("list old node compatible = %v, want false", byID[oldID]["compatible"])
	}
	if byID[okID]["compatible"] != true {
		t.Fatalf("list compatible node compatible = %v, want true", byID[okID]["compatible"])
	}
}

// TestNodeUpdateEndpointSendsHubHostedFrame: POST /nodes/{id}/update picks the
// newer compatible manifest build, sends node.update with the download path +
// sha256/size, and returns the target version; the nodes API also projects
// updateAvailable/latestVersion.
func TestNodeUpdateEndpointSendsHubHostedFrame(t *testing.T) {
	env := newNodeFlowEnv(t)
	nodeID, nodeToken := joinTestNode(t, env, "update-node", "v0.2.0-alpha.2", "linux", "amd64")
	conn, rec, _ := connectFlowTestNode(t, env, nodeID, nodeToken, "v0.2.0-alpha.2", "linux", "amd64")
	_ = conn

	hashes, sizes := writeHubDistBuild(t, env.dir, "v0.2.0-alpha.3", map[string]string{
		"linux-amd64":  "new-node-binary-linux-amd64",
		"darwin-arm64": "new-node-binary-darwin-arm64",
	})

	// Before update: node projects updateAvailable=true with latestVersion.
	status, body := env.do(http.MethodGet, "/api/v1/nodes/"+nodeID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("get node = %d %v", status, body)
	}
	projected := body["data"].(map[string]any)["node"].(map[string]any)
	if projected["updateAvailable"] != true || projected["latestVersion"] != "v0.2.0-alpha.3" {
		t.Fatalf("node update projection = updateAvailable:%v latestVersion:%v", projected["updateAvailable"], projected["latestVersion"])
	}

	status, body = env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/update", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("request update = %d %v", status, body)
	}
	ticket := body["data"].(map[string]any)
	wantPath := "/api/v1/node-dist/v0.2.0-alpha.3/linux-amd64"
	if ticket["version"] != "v0.2.0-alpha.3" || ticket["platform"] != "linux-amd64" || ticket["path"] != wantPath {
		t.Fatalf("update ticket = %v, want version/platform/path v0.2.0-alpha.3/linux-amd64/%s", ticket, wantPath)
	}
	if ticket["nodeId"] != nodeID || ticket["sha256"] != hashes["linux-amd64"] || ticket["size"] != float64(sizes["linux-amd64"]) {
		t.Fatalf("update ticket identity/hash/size = %v", ticket)
	}
	commandID, _ := ticket["commandId"].(string)
	if commandID == "" {
		t.Fatalf("update ticket missing commandId: %v", ticket)
	}

	frame := rec.wait(t, nodewire.TypeNodeUpdate, 1)
	if frame.ID != commandID {
		t.Fatalf("node.update frame id = %q, want commandId %q", frame.ID, commandID)
	}
	var payload nodewire.NodeUpdate
	if err := json.Unmarshal(frame.Payload, &payload); err != nil {
		t.Fatalf("decode node.update payload: %v", err)
	}
	if payload.CommandID != commandID || payload.Version != "v0.2.0-alpha.3" || payload.Platform != "linux-amd64" ||
		payload.Path != wantPath || payload.SHA256 != hashes["linux-amd64"] || payload.Size != sizes["linux-amd64"] {
		t.Fatalf("node.update payload = %+v", payload)
	}
}

// TestNodeUpdateOfferedToIncompatibleNode: an incompatible node (v0.1.0) can
// still be updated to a newer compatible hub-hosted build.
func TestNodeUpdateOfferedToIncompatibleNode(t *testing.T) {
	env := newNodeFlowEnv(t)
	nodeID, nodeToken := joinTestNode(t, env, "old-update-node", "v0.1.0", "linux", "amd64")
	_, rec, _ := connectFlowTestNode(t, env, nodeID, nodeToken, "v0.1.0", "linux", "amd64")
	writeHubDistBuild(t, env.dir, "v0.2.0-alpha.3", map[string]string{"linux-amd64": "fresh-binary"})

	status, body := env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/update", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("update request for incompatible node = %d %v", status, body)
	}
	if body["data"].(map[string]any)["version"] != "v0.2.0-alpha.3" {
		t.Fatalf("update target = %v", body["data"])
	}
	frame := rec.wait(t, nodewire.TypeNodeUpdate, 1)
	var payload nodewire.NodeUpdate
	if err := json.Unmarshal(frame.Payload, &payload); err != nil || payload.Version != "v0.2.0-alpha.3" {
		t.Fatalf("node.update payload = %+v err=%v", payload, err)
	}
}

// TestNodeUpdateEndpointErrors: missing dist / no newer build / unsupported
// platform / offline / missing auth all produce clear 4xx/5xx errors.
func TestNodeUpdateEndpointErrors(t *testing.T) {
	env := newNodeFlowEnv(t)
	nodeID, nodeToken := joinTestNode(t, env, "current-node", "v0.2.0-alpha.3", "linux", "amd64")
	_, rec, _ := connectFlowTestNode(t, env, nodeID, nodeToken, "v0.2.0-alpha.3", "linux", "amd64")
	_ = rec

	postUpdate := func(bearer, id string) (int, map[string]any) {
		return env.do(http.MethodPost, "/api/v1/nodes/"+id+"/update", bearer, nil)
	}

	// No node-dist published at all.
	status, body := postUpdate(env.boss, nodeID)
	if status != http.StatusConflict {
		t.Fatalf("update without node-dist = %d %v, want 409", status, body)
	}
	errObj := body["error"].(map[string]any)
	if errObj["code"] != "NODE_UPDATE_UNAVAILABLE" || errObj["hint"] == "" {
		t.Fatalf("missing dist error = %v", errObj)
	}

	// Only the node's own build exists: already on the latest compatible build.
	writeHubDistBuild(t, env.dir, "v0.2.0-alpha.3", map[string]string{"linux-amd64": "same-version"})
	status, body = postUpdate(env.boss, nodeID)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "NODE_UPDATE_UNAVAILABLE" {
		t.Fatalf("update with no newer build = %d %v, want 409 NODE_UPDATE_UNAVAILABLE", status, body)
	}
	if msg := body["error"].(map[string]any)["message"].(string); !strings.Contains(msg, "already on the latest compatible build") {
		t.Fatalf("already-latest error message = %q, want explicit latest-build wording", msg)
	}

	// Newer build exists but not for this node's platform.
	darwinID, darwinToken := joinTestNode(t, env, "darwin-node", "v0.2.0-alpha.2", "darwin", "arm64")
	_, _, _ = connectFlowTestNode(t, env, darwinID, darwinToken, "v0.2.0-alpha.2", "darwin", "arm64")
	writeHubDistBuild(t, env.dir, "v0.2.1", map[string]string{"linux-amd64": "linux-only"})
	status, body = postUpdate(env.boss, darwinID)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "NODE_UPDATE_UNAVAILABLE" {
		t.Fatalf("update for unsupported platform = %d %v, want 409 NODE_UPDATE_UNAVAILABLE", status, body)
	}

	// Node that never reported platform/arch.
	noPlatID, _ := joinTestNode(t, env, "unknown-platform", "v0.1.0", "", "")
	status, body = postUpdate(env.boss, noPlatID)
	if status != http.StatusConflict || body["error"].(map[string]any)["code"] != "NODE_UPDATE_UNAVAILABLE" {
		t.Fatalf("update without platform = %d %v, want 409 NODE_UPDATE_UNAVAILABLE", status, body)
	}

	// Newer build exists for the platform, but node is offline (joined only).
	offlineID, _ := joinTestNode(t, env, "offline-node", "v0.2.0-alpha.2", "linux", "amd64")
	status, body = postUpdate(env.boss, offlineID)
	if status != http.StatusServiceUnavailable || body["error"].(map[string]any)["code"] != "NODE_OFFLINE" {
		t.Fatalf("update offline node = %d %v, want 503 NODE_OFFLINE", status, body)
	}

	// Boss auth is required for the update trigger.
	if status, body = env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/update", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("update without boss token = %d %v, want 401", status, body)
	}

	// Revoked node cannot be updated.
	revokedID, revokedToken := joinTestNode(t, env, "revoked-node", "v0.2.0-alpha.2", "linux", "amd64")
	_, _, _ = connectFlowTestNode(t, env, revokedID, revokedToken, "v0.2.0-alpha.2", "linux", "amd64")
	if status, body := env.do(http.MethodDelete, "/api/v1/nodes/"+revokedID, env.boss, nil); status != http.StatusOK {
		t.Fatalf("revoke node = %d %v", status, body)
	}
	if status, body := postUpdate(env.boss, revokedID); status != http.StatusConflict {
		t.Fatalf("update revoked node = %d %v, want 409", status, body)
	}
	// Unknown node id is 404.
	if status, body := postUpdate(env.boss, "node_missing"); status != http.StatusNotFound {
		t.Fatalf("update unknown node = %d %v, want 404", status, body)
	}
}

// TestNodeDistDownloadEndpoint: only manifest-listed artifacts are served, and
// only to a valid non-revoked node token (boss/agent/random tokens are 401).
func TestNodeDistDownloadEndpoint(t *testing.T) {
	env := newNodeFlowEnv(t)
	nodeID, nodeToken := joinTestNode(t, env, "download-node", "v0.2.0-alpha.2", "linux", "amd64")
	const body = "linux-node-artifact-bytes"
	hashes, sizes := writeHubDistBuild(t, env.dir, "v0.2.0-alpha.3", map[string]string{"linux-amd64": body})
	_ = hashes
	// A real file present in the version dir but NOT listed in the manifest.
	unlisted := filepath.Join(nodedist.Dir(env.dir), "v0.2.0-alpha.3", "agent-groups-darwin-arm64")
	if err := os.WriteFile(unlisted, []byte("must-not-be-served"), 0o755); err != nil {
		t.Fatalf("write unlisted artifact: %v", err)
	}

	url := env.server.URL + "/api/v1/node-dist/v0.2.0-alpha.3/linux-amd64"
	// Missing token => 401.
	if status, _, _ := rawGet(t, url, ""); status != http.StatusUnauthorized {
		t.Fatalf("download without token = %d, want 401", status)
	}
	// Boss token is not a node token => 401.
	if status, _, _ := rawGet(t, url, env.boss); status != http.StatusUnauthorized {
		t.Fatalf("download with boss token = %d, want 401", status)
	}
	// Unknown node token => 401.
	if status, _, _ := rawGet(t, url, "agb_not-a-real-node-token"); status != http.StatusUnauthorized {
		t.Fatalf("download with invalid node token = %d, want 401", status)
	}
	// Valid node token => 200 with exact manifest-listed bytes.
	status, headers, got := rawGet(t, url, nodeToken)
	if status != http.StatusOK {
		t.Fatalf("download with node token = %d body=%s", status, got)
	}
	if string(got) != body {
		t.Fatalf("downloaded body = %q, want %q", got, body)
	}
	if headers.Get("Content-Length") != strconv.FormatInt(sizes["linux-amd64"], 10) {
		t.Fatalf("Content-Length = %q, want %d", headers.Get("Content-Length"), sizes["linux-amd64"])
	}
	if ct := headers.Get("Content-Type"); ct != "application/octet-stream" {
		t.Fatalf("Content-Type = %q", ct)
	}

	// Unlisted platform: the file exists on disk but is not in the manifest.
	if status, _, _ := rawGet(t, env.server.URL+"/api/v1/node-dist/v0.2.0-alpha.3/darwin-arm64", nodeToken); status != http.StatusNotFound {
		t.Fatalf("download unlisted platform = %d, want 404", status)
	}
	// Unknown version/platform.
	if status, _, _ := rawGet(t, env.server.URL+"/api/v1/node-dist/v9.9.9/linux-amd64", nodeToken); status != http.StatusNotFound {
		t.Fatalf("download unknown version = %d, want 404", status)
	}
	if status, _, _ := rawGet(t, env.server.URL+"/api/v1/node-dist/v0.2.0-alpha.3/linux-arm64", nodeToken); status != http.StatusNotFound {
		t.Fatalf("download unknown platform = %d, want 404", status)
	}

	// Revoked node token => 401.
	if status, resp := env.do(http.MethodDelete, "/api/v1/nodes/"+nodeID, env.boss, nil); status != http.StatusOK {
		t.Fatalf("revoke node = %d %v", status, resp)
	}
	if status, _, _ := rawGet(t, url, nodeToken); status != http.StatusUnauthorized {
		t.Fatalf("download with revoked node token = %d, want 401", status)
	}
}

// TestNodeRollbackActionAndFailureAck: POST /nodes/{id}/update with
// {"action":"rollback"} sends a node.update frame with Action=rollback (REL-4)
// and an UPDATE_FAILED ack from the node is audited; unknown actions are
// rejected with BAD_ARG.
func TestNodeRollbackActionAndFailureAck(t *testing.T) {
	env := newNodeFlowEnv(t)
	nodeID, nodeToken := joinTestNode(t, env, "rollback-node", "v0.2.0-alpha.3", "linux", "amd64")
	conn, rec, _ := connectFlowTestNode(t, env, nodeID, nodeToken, "v0.2.0-alpha.3", "linux", "amd64")

	status, body := env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/update", env.boss, map[string]any{"action": "rollback"})
	if status != http.StatusOK {
		t.Fatalf("request rollback = %d %v", status, body)
	}
	ticket := body["data"].(map[string]any)
	wantAction := nodewire.NodeUpdateActionRollback
	if ticket["action"] != wantAction || ticket["nodeId"] != nodeID {
		t.Fatalf("rollback ticket = %v, want action=%s nodeId=%s", ticket, wantAction, nodeID)
	}
	commandID, _ := ticket["commandId"].(string)
	if commandID == "" {
		t.Fatalf("rollback ticket missing commandId: %v", ticket)
	}
	frame := rec.wait(t, nodewire.TypeNodeUpdate, 1)
	if frame.ID != commandID {
		t.Fatalf("rollback frame id = %q, want %q", frame.ID, commandID)
	}
	var payload nodewire.NodeUpdate
	if err := json.Unmarshal(frame.Payload, &payload); err != nil {
		t.Fatalf("decode rollback payload: %v", err)
	}
	if payload.Action != wantAction || payload.CommandID != commandID || payload.Version != "" {
		t.Fatalf("rollback payload = %+v, want action=%s commandId=%s no version", payload, wantAction, commandID)
	}
	// The node acks UPDATE_FAILED when it has no .prev build; the hub must
	// record it in the audit log (and not mismatch it as an agent command).
	ackPayload, _ := json.Marshal(nodewire.Ack{
		CommandID: commandID,
		ErrorCode: shared.CodeUpdateFailed,
		Error:     "no previous node version to roll back to (agent-groups.prev not found)",
	})
	writeWSFrame(t, conn, nodewire.Frame{ID: commandID, Type: nodewire.TypeNodeAck, Payload: ackPayload})
	waitHubEvidence(t, "node rollback failure audit", func() bool {
		var n int
		err := env.db.QueryRow(
			`SELECT COUNT(*) FROM audit_log WHERE action = 'node.rollback' AND target = ? AND detail LIKE '%"result":"failed"%'`, nodeID,
		).Scan(&n)
		return err == nil && n > 0
	})

	// An unknown action is rejected before sending any frame.
	status, body = env.do(http.MethodPost, "/api/v1/nodes/"+nodeID+"/update", env.boss, map[string]any{"action": "explode"})
	if status != http.StatusBadRequest || errCodeOf(body) != "BAD_ARG" {
		t.Fatalf("unknown action = %d %v, want 400 BAD_ARG", status, body)
	}
	// Rollback of an offline node reports NODE_OFFLINE.
	offlineID, _ := joinTestNode(t, env, "rollback-offline", "v0.2.0-alpha.3", "linux", "amd64")
	status, body = env.do(http.MethodPost, "/api/v1/nodes/"+offlineID+"/update", env.boss, map[string]any{"action": "rollback"})
	if status != http.StatusServiceUnavailable || errCodeOf(body) != "NODE_OFFLINE" {
		t.Fatalf("rollback offline node = %d %v, want 503 NODE_OFFLINE", status, body)
	}
}
