package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/nodewire"
)

type modelsCapsPayload struct {
	Runtimes []struct {
		ID              string   `json:"id"`
		Version         string   `json:"version"`
		Models          []string `json:"models"`
		ModelsSource    string   `json:"modelsSource"`
		ModelsStatus    string   `json:"modelsStatus"`
		ModelsError     string   `json:"modelsError"`
		ModelsFetchedAt string   `json:"modelsFetchedAt"`
	} `json:"runtimes"`
	ModelsRefresh bool `json:"modelsRefresh"`
}

func decodeModelsCaps(t *testing.T, raw json.RawMessage) modelsCapsPayload {
	t.Helper()
	var caps modelsCapsPayload
	if err := json.Unmarshal(raw, &caps); err != nil {
		t.Fatalf("decode capabilities: %v (%s)", err, raw)
	}
	return caps
}

func findModelsRuntime(caps modelsCapsPayload, id string) (int, bool) {
	for i, rt := range caps.Runtimes {
		if rt.ID == id {
			return i, true
		}
	}
	return -1, false
}

// stubRuntime writes an executable CLI stub for one runtime into dir and puts
// dir first on PATH. The returned script supports `--version` and records the
// opencode `models --standalone` invocation.
func stubRuntime(t *testing.T, dir, name, version, script string) {
	t.Helper()
	path := filepath.Join(dir, name)
	body := "#!/bin/sh\n" +
		"if [ \"$1\" = \"--version\" ]; then echo '" + version + "'; exit 0; fi\n" +
		script
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatalf("write %s stub: %v", name, err)
	}
}

func setupModelPath(t *testing.T) (dir string, modelsFile string, failFile string, argsFile string) {
	t.Helper()
	resetModelCacheForTest()
	t.Cleanup(resetModelCacheForTest)
	resetCapabilitiesCacheForTest()
	t.Cleanup(resetCapabilitiesCacheForTest)
	dir = t.TempDir()
	modelsFile = filepath.Join(dir, "models.txt")
	failFile = filepath.Join(dir, "fail")
	argsFile = filepath.Join(dir, "args.txt")
	if err := os.WriteFile(modelsFile, []byte("opencode-go/hy4-flash\nopencode-go/deepseek-v4.1-flash\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	opencodeScript := "if [ -f " + failFile + " ]; then\n" +
		"  echo 'secret-token=/root/.config/creds.json boom' >&2\n" +
		"  exit 3\n" +
		"fi\n" +
		"printf '%s\\n' \"$@\" > " + argsFile + "\n" +
		"cat " + modelsFile + "\n"
	stubRuntime(t, dir, "opencode", "opencode v-stub", opencodeScript)
	stubRuntime(t, dir, "claude", "claude v-stub", "exit 0\n")
	// Stub codex too so an empty-runtime refresh never shells out to a real
	// codex binary on the host. Tests can rewrite these files to drive the
	// codex probe (see models_codex_c2_test.go).
	codexModelsFile := filepath.Join(dir, "codex-models.json")
	if err := os.WriteFile(codexModelsFile, []byte(`{"models":[{"slug":"codex-a"},{"slug":"codex-b"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	codexFailFile := filepath.Join(dir, "codex-fail")
	codexCallsFile := filepath.Join(dir, "codex-calls")
	codexScript := "echo call >> " + codexCallsFile + "\n" +
		"if [ -f " + codexFailFile + " ]; then\n" +
		"  echo 'secret-token=/Users/me/.codex boom' >&2\n" +
		"  exit 3\n" +
		"fi\n" +
		"cat " + codexModelsFile + "\n"
	stubRuntime(t, dir, "codex", "codex-cli 0.180.0", codexScript)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir, modelsFile, failFile, argsFile
}

func TestParseOpenCodeModels(t *testing.T) {
	raw := strings.Join([]string{
		"opencode-go/hy4-flash",
		"",
		"  opencode-go/deepseek-v4.1-flash  ",
		"not-a-model",
		"provider/model with spaces",
		"opencode-go/hy4-flash",
		"opencode-go/claude-haiku-5-5",
		"provider/vendor:model@1",
	}, "\n")
	got := parseOpenCodeModels(raw)
	want := []string{
		"opencode-go/hy4-flash",
		"opencode-go/deepseek-v4.1-flash",
		"opencode-go/claude-haiku-5-5",
		"provider/vendor:model@1",
	}
	if len(got) != len(want) {
		t.Fatalf("parseOpenCodeModels = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("parsed[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestCapabilitiesOpenCodeProbeSuccessFailureAndRecovery(t *testing.T) {
	_, modelsFile, failFile, argsFile := setupModelPath(t)
	ctx := context.Background()

	if err := handleModelsRefresh(ctx, "opencode"); err != nil {
		t.Fatalf("refresh opencode: %v", err)
	}
	caps := decodeModelsCaps(t, Capabilities(ctx))
	if !caps.ModelsRefresh {
		t.Fatalf("capabilities.modelsRefresh = false, want true")
	}
	idx, ok := findModelsRuntime(caps, "opencode")
	if !ok {
		t.Fatalf("opencode missing from capabilities: %+v", caps)
	}
	rt := caps.Runtimes[idx]
	if rt.ModelsStatus != "ok" || rt.ModelsSource != "probe" {
		t.Fatalf("opencode model fields = %+v, want status=ok source=probe", rt)
	}
	if len(rt.Models) != 2 || rt.Models[0] != "opencode-go/hy4-flash" {
		t.Fatalf("opencode models = %v, want hy4-flash first", rt.Models)
	}
	if rt.ModelsError != "" {
		t.Fatalf("modelsError = %q on success", rt.ModelsError)
	}
	if _, err := time.Parse(time.RFC3339, rt.ModelsFetchedAt); err != nil {
		t.Fatalf("modelsFetchedAt = %q, want RFC3339", rt.ModelsFetchedAt)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	if got := strings.TrimSpace(string(args)); got != "models\n--standalone" {
		t.Fatalf("opencode args = %q, want models --standalone", got)
	}

	// Failure: sanitized single-line error, no secret/path/newline, stale list preserved.
	if err := os.WriteFile(failFile, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handleModelsRefresh(ctx, "opencode"); err != nil {
		t.Fatalf("refresh opencode (failure path still returns nil): %v", err)
	}
	caps = decodeModelsCaps(t, Capabilities(ctx))
	idx, ok = findModelsRuntime(caps, "opencode")
	if !ok {
		t.Fatalf("opencode missing after failed refresh: %+v", caps)
	}
	rt = caps.Runtimes[idx]
	if rt.ModelsStatus != "error" {
		t.Fatalf("failure status = %q, want error", rt.ModelsStatus)
	}
	if rt.ModelsError == "" || strings.ContainsAny(rt.ModelsError, "\r\n") || len(rt.ModelsError) > 200 {
		t.Fatalf("modelsError = %q, want non-empty single-line <=200", rt.ModelsError)
	}
	for _, leak := range []string{"secret-token", "creds.json", "/root", "opencode-go/hy4-flash"} {
		if strings.Contains(rt.ModelsError, leak) {
			t.Fatalf("modelsError leaked %q: %q", leak, rt.ModelsError)
		}
	}
	if len(rt.Models) != 2 || rt.Models[0] != "opencode-go/hy4-flash" {
		t.Fatalf("previous good models not preserved on failure: %v", rt.Models)
	}

	// Recovery retry: clears error and picks up the new list.
	if err := os.WriteFile(modelsFile, []byte("opencode-go/hy4-flash\nopencode-go/new-model\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(failFile); err != nil {
		t.Fatal(err)
	}
	if err := handleModelsRefresh(ctx, "opencode"); err != nil {
		t.Fatalf("retry refresh opencode: %v", err)
	}
	caps = decodeModelsCaps(t, Capabilities(ctx))
	idx, ok = findModelsRuntime(caps, "opencode")
	if !ok {
		t.Fatalf("opencode missing after recovery: %+v", caps)
	}
	rt = caps.Runtimes[idx]
	if rt.ModelsStatus != "ok" || rt.ModelsError != "" {
		t.Fatalf("recovered fields = %+v, want ok with empty error", rt)
	}
	if len(rt.Models) != 2 || rt.Models[1] != "opencode-go/new-model" {
		t.Fatalf("recovered models = %v", rt.Models)
	}
}

func TestCapabilitiesClaudeCatalogAndUnsupported(t *testing.T) {
	setupModelPath(t)
	t.Setenv("AG_E2E_FAKE_RUNTIME", "1")
	ctx := context.Background()
	caps := decodeModelsCaps(t, Capabilities(ctx))

	idx, ok := findModelsRuntime(caps, "claude")
	if !ok {
		t.Fatalf("claude missing from capabilities: %+v", caps)
	}
	rt := caps.Runtimes[idx]
	if rt.ModelsStatus != "ok" || rt.ModelsSource != "catalog" {
		t.Fatalf("claude model fields = %+v, want ok/catalog", rt)
	}
	want := []string{"sonnet", "opus", "haiku"}
	if len(rt.Models) != len(want) {
		t.Fatalf("claude models = %v, want %v", rt.Models, want)
	}
	for i := range want {
		if rt.Models[i] != want[i] {
			t.Fatalf("claude models = %v, want %v", rt.Models, want)
		}
	}
	idx, ok = findModelsRuntime(caps, "fake")
	if !ok {
		t.Fatalf("fake runtime missing: %+v", caps)
	}
	rt = caps.Runtimes[idx]
	if rt.ModelsStatus != "unsupported" || rt.ModelsSource != "none" || len(rt.Models) != 0 {
		t.Fatalf("fake runtime model fields = %+v, want unsupported/none", rt)
	}
}

func TestCapabilitiesOpenCodeTTLAndUnknownRuntime(t *testing.T) {
	_, modelsFile, _, _ := setupModelPath(t)
	ctx := context.Background()
	// Unknown runtime refresh fails arg validation; valid-but-unsupported is a no-op.
	if err := handleModelsRefresh(ctx, "nope"); err == nil {
		t.Fatal("handleModelsRefresh(nope) = nil error, want BAD_ARG")
	}
	if err := handleModelsRefresh(ctx, "fake"); err != nil {
		t.Fatalf("handleModelsRefresh(fake) = %v, want nil", err)
	}
	// No probe yet: opencode exposes no model fields rather than an error.
	caps := decodeModelsCaps(t, Capabilities(ctx))
	if idx, ok := findModelsRuntime(caps, "opencode"); ok {
		if caps.Runtimes[idx].ModelsStatus != "" {
			t.Fatalf("unprobed opencode status = %q, want omitted", caps.Runtimes[idx].ModelsStatus)
		}
	}
	now := time.Now()
	defaultModelCache.store("opencode", cachedRuntimeModels{FetchedAt: now})
	if defaultModelCache.isStale("opencode", now.Add(4*time.Minute+59*time.Second)) {
		t.Fatal("openCode cache reported stale before 5m TTL")
	}
	if !defaultModelCache.isStale("opencode", now.Add(5*time.Minute)) {
		t.Fatal("openCode cache not stale at 5m TTL")
	}
	// Empty model list is a probe error (not silently ok).
	if err := os.WriteFile(modelsFile, []byte("\n\nnot-a-model\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handleModelsRefresh(ctx, "opencode"); err != nil {
		t.Fatalf("refresh with empty list: %v", err)
	}
	caps = decodeModelsCaps(t, Capabilities(ctx))
	idx, ok := findModelsRuntime(caps, "opencode")
	if !ok {
		t.Fatalf("opencode missing: %+v", caps)
	}
	if caps.Runtimes[idx].ModelsStatus != "error" || !strings.Contains(caps.Runtimes[idx].ModelsError, "no models") {
		t.Fatalf("empty list caps = %+v, want error no models", caps.Runtimes[idx])
	}
}

// TestRealOpenCodeModelsProbe is an opt-in read-only check against the real
// `opencode models --standalone` binary on this host (no Hub, no production
// data). Run with AG_MODELS_REAL_PROBE=1.
func TestRealOpenCodeModelsProbe(t *testing.T) {
	if os.Getenv("AG_MODELS_REAL_PROBE") != "1" {
		t.Skip("set AG_MODELS_REAL_PROBE=1 to probe the real opencode binary")
	}
	resetModelCacheForTest()
	t.Cleanup(resetModelCacheForTest)
	ctx := context.Background()
	if err := handleModelsRefresh(ctx, "opencode"); err != nil {
		t.Fatalf("refresh opencode: %v", err)
	}
	caps := decodeModelsCaps(t, Capabilities(ctx))
	idx, ok := findModelsRuntime(caps, "opencode")
	if !ok {
		t.Fatalf("opencode missing from real capabilities: %+v", caps)
	}
	rt := caps.Runtimes[idx]
	if rt.ModelsStatus != "ok" || rt.ModelsSource != "probe" {
		t.Fatalf("real opencode probe = status %q source %q error %q, want ok/probe", rt.ModelsStatus, rt.ModelsSource, rt.ModelsError)
	}
	found := false
	for _, m := range rt.Models {
		if m == "opencode-go/hy4-flash" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("real opencode probe lists %d models without opencode-go/hy4-flash: %v", len(rt.Models), rt.Models)
	}
	t.Logf("real opencode probe ok: %d models, source=%s fetchedAt=%s, includes opencode-go/hy4-flash",
		len(rt.Models), rt.ModelsSource, rt.ModelsFetchedAt)
}

func TestRunWSModelsRefreshCommand(t *testing.T) {
	_, _, failFile, _ := setupModelPath(t)
	exec, _ := newExecutorForTest(t)
	hub := newFakeHub(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() {
		runErr <- NewClient(hub.srv.URL).RunWS(ctx,
			Config{HubURL: hub.srv.URL, NodeID: "n", Token: "tok", Name: "node"}, exec)
	}()
	hub.waitHello(t)

	// Explicit refresh command -> ack carries refreshed capabilities.
	payload, _ := json.Marshal(nodewire.ModelsRefresh{CommandID: "cmd-models", Runtime: "opencode"})
	hub.send(t, nodewire.Frame{ID: "cmd-models", Type: nodewire.TypeNodeModelsRefresh, Payload: payload})
	ack := hub.waitAck(t, "cmd-models")
	if ack.ErrorCode != "" || ack.Error != "" {
		t.Fatalf("models refresh ack error = %+v", ack)
	}
	caps := decodeModelsCaps(t, ack.Capabilities)
	idx, ok := findModelsRuntime(caps, "opencode")
	if !ok || caps.Runtimes[idx].ModelsStatus != "ok" || len(caps.Runtimes[idx].Models) == 0 ||
		caps.Runtimes[idx].Models[0] != "opencode-go/hy4-flash" {
		t.Fatalf("ack capabilities missing hy4-flash: %+v", caps)
	}

	// Probe failure still acks success, with per-runtime error in capabilities.
	if err := os.WriteFile(failFile, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	payload2, _ := json.Marshal(nodewire.ModelsRefresh{CommandID: "cmd-models-2"})
	hub.send(t, nodewire.Frame{ID: "cmd-models-2", Type: nodewire.TypeNodeModelsRefresh, Payload: payload2})
	ack2 := hub.waitAck(t, "cmd-models-2")
	if ack2.ErrorCode != "" || ack2.Error != "" {
		t.Fatalf("failed probe ack should still be ok, got %+v", ack2)
	}
	caps2 := decodeModelsCaps(t, ack2.Capabilities)
	idx, _ = findModelsRuntime(caps2, "opencode")
	if caps2.Runtimes[idx].ModelsStatus != "error" || caps2.Runtimes[idx].ModelsError == "" {
		t.Fatalf("failed probe capabilities = %+v", caps2.Runtimes[idx])
	}

	// Unknown runtime id is BAD_ARG on the node side too.
	payload3, _ := json.Marshal(nodewire.ModelsRefresh{CommandID: "cmd-models-3", Runtime: "bogus"})
	hub.send(t, nodewire.Frame{ID: "cmd-models-3", Type: nodewire.TypeNodeModelsRefresh, Payload: payload3})
	ack3 := hub.waitAck(t, "cmd-models-3")
	if ack3.ErrorCode != "BAD_ARG" {
		t.Fatalf("unknown runtime ack = %+v, want BAD_ARG", ack3)
	}

	cancel()
	select {
	case <-runErr:
	case <-time.After(5 * time.Second):
		t.Fatal("RunWS did not return after cancel")
	}
}

// TestCapabilitiesOpenCodeProbeTimeoutPreservesModels pins the timeout
// behavior: a hung probe is bounded, records a sanitized one-line error, and
// keeps the last good model list.
func TestCapabilitiesOpenCodeProbeTimeoutPreservesModels(t *testing.T) {
	dir, _, _, _ := setupModelPath(t)
	ctx := context.Background()
	if err := handleModelsRefresh(ctx, "opencode"); err != nil {
		t.Fatalf("initial refresh opencode: %v", err)
	}

	// Replace the stub with a slow one (keeps --version working, hangs on the
	// models probe) and shrink the probe timeout so the test stays fast.
	stubRuntime(t, dir, "opencode", "opencode v-stub", "exec sleep 5\necho 'opencode-go/hy4-flash'\n")
	oldTimeout := modelsProbeTimeout
	modelsProbeTimeout = 50 * time.Millisecond
	t.Cleanup(func() { modelsProbeTimeout = oldTimeout })

	start := time.Now()
	if err := handleModelsRefresh(ctx, "opencode"); err != nil {
		t.Fatalf("timed-out refresh opencode returned error: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("timeout probe took %v, want bounded by %v", elapsed, modelsProbeTimeout)
	}
	caps := decodeModelsCaps(t, Capabilities(ctx))
	idx, ok := findModelsRuntime(caps, "opencode")
	if !ok {
		t.Fatalf("opencode missing after timeout: %+v", caps)
	}
	rt := caps.Runtimes[idx]
	if rt.ModelsStatus != "error" {
		t.Fatalf("timeout status = %q, want error", rt.ModelsStatus)
	}
	if !strings.Contains(rt.ModelsError, "timed out") || strings.ContainsAny(rt.ModelsError, "\r\n") || len(rt.ModelsError) > 200 {
		t.Fatalf("timeout modelsError = %q, want single-line <=200 mentioning timed out", rt.ModelsError)
	}
	if len(rt.Models) != 2 || rt.Models[0] != "opencode-go/hy4-flash" {
		t.Fatalf("previous models not preserved after timeout: %v", rt.Models)
	}
}

// TestRunWSHelloAndHeartbeatCarryModelCapabilities pins that capabilities ride
// both node.hello and node.heartbeat, and that the background probe result
// shows up on a later heartbeat without delaying the handshake.
func TestRunWSHelloAndHeartbeatCarryModelCapabilities(t *testing.T) {
	setupModelPath(t)
	oldInterval := wsHeartbeatInterval
	wsHeartbeatInterval = 25 * time.Millisecond
	t.Cleanup(func() { wsHeartbeatInterval = oldInterval })

	exec, _ := newExecutorForTest(t)
	hub := newFakeHub(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() {
		runErr <- NewClient(hub.srv.URL).RunWS(ctx,
			Config{HubURL: hub.srv.URL, NodeID: "n", Token: "tok", Name: "node"}, exec)
	}()
	hello := hub.waitHello(t)
	helloCaps := decodeModelsCaps(t, hello.Capabilities)
	if !helloCaps.ModelsRefresh {
		t.Fatalf("hello capabilities.modelsRefresh = false, want true")
	}
	if _, ok := findModelsRuntime(helloCaps, "claude"); !ok {
		t.Fatalf("hello capabilities missing claude runtime: %+v", helloCaps)
	}

	hbFrame := hub.waitFrame(t, 10*time.Second, "heartbeat carrying refreshed opencode models", func(f nodewire.Frame) bool {
		if f.Type != nodewire.TypeNodeHeartbeat {
			return false
		}
		var hb nodewire.Heartbeat
		if json.Unmarshal(f.Payload, &hb) != nil || len(hb.Capabilities) == 0 {
			return false
		}
		var caps modelsCapsPayload
		if json.Unmarshal(hb.Capabilities, &caps) != nil || !caps.ModelsRefresh {
			return false
		}
		idx, ok := findModelsRuntime(caps, "opencode")
		return ok && caps.Runtimes[idx].ModelsStatus == "ok" && len(caps.Runtimes[idx].Models) > 0 &&
			caps.Runtimes[idx].Models[0] == "opencode-go/hy4-flash"
	})
	var hb nodewire.Heartbeat
	if err := json.Unmarshal(hbFrame.Payload, &hb); err != nil {
		t.Fatalf("decode heartbeat: %v", err)
	}
	if hb.Epoch == "" || hb.SentAt == "" {
		t.Fatalf("heartbeat metadata = %+v", hb)
	}

	cancel()
	select {
	case <-runErr:
	case <-time.After(5 * time.Second):
		t.Fatal("RunWS did not return after cancel")
	}
}
