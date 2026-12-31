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

// codexStubFiles returns the files wired into the codex stub written by
// setupModelPath, so tests can drive its output and count probe invocations.
func codexStubFiles(dir string) (modelsJSON, failFlag, callsFile string) {
	return filepath.Join(dir, "codex-models.json"),
		filepath.Join(dir, "codex-fail"),
		filepath.Join(dir, "codex-calls")
}

func readCodexCalls(t *testing.T, callsFile string) int {
	t.Helper()
	b, err := os.ReadFile(callsFile)
	if err != nil {
		if os.IsNotExist(err) {
			return 0
		}
		t.Fatalf("read codex calls: %v", err)
	}
	return strings.Count(string(b), "call")
}

func TestCapabilitiesCodexProbeSuccessAndFailure(t *testing.T) {
	dir, _, _, _ := setupModelPath(t)
	codexModels, codexFail, _ := codexStubFiles(dir)
	ctx := context.Background()

	// Explicit refresh -> ok, probe source, models + fetchedAt populated.
	if err := handleModelsRefresh(ctx, "codex"); err != nil {
		t.Fatalf("refresh codex: %v", err)
	}
	caps := decodeModelsCaps(t, Capabilities(ctx))
	idx, ok := findModelsRuntime(caps, "codex")
	if !ok {
		t.Fatalf("codex missing from capabilities: %+v", caps)
	}
	rt := caps.Runtimes[idx]
	if rt.ModelsStatus != "ok" || rt.ModelsSource != "probe" {
		t.Fatalf("codex model fields = %+v, want status=ok source=probe", rt)
	}
	if len(rt.Models) != 2 || rt.Models[0] != "codex-a" || rt.Models[1] != "codex-b" {
		t.Fatalf("codex models = %v, want [codex-a codex-b]", rt.Models)
	}
	if rt.ModelsError != "" {
		t.Fatalf("codex modelsError = %q on success, want empty", rt.ModelsError)
	}
	if _, err := time.Parse(time.RFC3339, rt.ModelsFetchedAt); err != nil {
		t.Fatalf("codex modelsFetchedAt = %q, want RFC3339", rt.ModelsFetchedAt)
	}
	// Other runtimes unchanged: claude keeps its catalog, opencode stays unprobed.
	cidx, ok := findModelsRuntime(caps, "claude")
	if !ok || caps.Runtimes[cidx].ModelsStatus != "ok" || caps.Runtimes[cidx].ModelsSource != "catalog" {
		t.Fatalf("claude fields changed: %+v", caps.Runtimes[cidx])
	}
	if oidx, ok := findModelsRuntime(caps, "opencode"); ok && caps.Runtimes[oidx].ModelsStatus != "" {
		t.Fatalf("opencode status = %q, want still unprobed", caps.Runtimes[oidx].ModelsStatus)
	}

	// Failure (nonzero exit): sanitized error, previous good list preserved.
	if err := os.WriteFile(codexFail, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handleModelsRefresh(ctx, "codex"); err != nil {
		t.Fatalf("failed refresh still returns nil: %v", err)
	}
	caps = decodeModelsCaps(t, Capabilities(ctx))
	idx, ok = findModelsRuntime(caps, "codex")
	if !ok {
		t.Fatalf("codex missing after failed refresh: %+v", caps)
	}
	rt = caps.Runtimes[idx]
	if rt.ModelsStatus != "error" {
		t.Fatalf("failure status = %q, want error", rt.ModelsStatus)
	}
	if rt.ModelsError == "" || strings.ContainsAny(rt.ModelsError, "\r\n") || len(rt.ModelsError) > modelsMaxErrorLen {
		t.Fatalf("codex modelsError = %q, want non-empty single-line <=%d", rt.ModelsError, modelsMaxErrorLen)
	}
	for _, leak := range []string{"secret-token", "/Users", "boom"} {
		if strings.Contains(rt.ModelsError, leak) {
			t.Fatalf("codex modelsError leaked %q: %q", leak, rt.ModelsError)
		}
	}
	if len(rt.Models) != 2 || rt.Models[0] != "codex-a" {
		t.Fatalf("previous good codex models not preserved on failure: %v", rt.Models)
	}

	// Failure (bad JSON): also error, still preserving the last good list.
	if err := os.Remove(codexFail); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexModels, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := handleModelsRefresh(ctx, "codex"); err != nil {
		t.Fatalf("bad-json refresh: %v", err)
	}
	caps = decodeModelsCaps(t, Capabilities(ctx))
	idx, _ = findModelsRuntime(caps, "codex")
	rt = caps.Runtimes[idx]
	if rt.ModelsStatus != "error" || !strings.Contains(rt.ModelsError, "no models") {
		t.Fatalf("bad-json caps = %+v, want error mentioning no models", rt)
	}
	if len(rt.Models) != 2 || rt.Models[0] != "codex-a" {
		t.Fatalf("previous good codex models not preserved on bad json: %v", rt.Models)
	}
}

func TestCodexModelsTTLAndExplicitRefresh(t *testing.T) {
	dir, _, _, _ := setupModelPath(t)
	_, _, codexCalls := codexStubFiles(dir)
	ctx := context.Background()

	// First forced refresh probes once.
	if err := handleModelsRefresh(ctx, "codex"); err != nil {
		t.Fatalf("refresh codex: %v", err)
	}
	if got := readCodexCalls(t, codexCalls); got != 1 {
		t.Fatalf("codex probe calls after first refresh = %d, want 1", got)
	}

	// Non-forced refresh within TTL returns cached, no new probe.
	if _, err := refreshRuntimeModels(ctx, "codex", false); err != nil {
		t.Fatalf("refreshRuntimeModels(codex,false): %v", err)
	}
	if got := readCodexCalls(t, codexCalls); got != 1 {
		t.Fatalf("codex probe calls after TTL hit = %d, want 1", got)
	}

	// Forced refresh for "codex" re-probes even within TTL.
	if err := handleModelsRefresh(ctx, "codex"); err != nil {
		t.Fatalf("forced refresh codex: %v", err)
	}
	if got := readCodexCalls(t, codexCalls); got != 2 {
		t.Fatalf("codex probe calls after forced refresh = %d, want 2", got)
	}

	// Empty-runtime refresh forces codex too (opencode + claude + codex).
	if err := handleModelsRefresh(ctx, ""); err != nil {
		t.Fatalf("empty-runtime refresh: %v", err)
	}
	if got := readCodexCalls(t, codexCalls); got != 3 {
		t.Fatalf("codex probe calls after empty-runtime refresh = %d, want 3", got)
	}

	// A stale cache entry (past TTL) re-probes on non-forced refresh.
	defaultModelCache.store("codex", cachedRuntimeModels{
		Models:    []string{"old"},
		Source:    modelsSourceProbe,
		Status:    modelsStatusOK,
		FetchedAt: time.Now().Add(-modelsCacheTTL - time.Minute),
	})
	if _, err := refreshRuntimeModels(ctx, "codex", false); err != nil {
		t.Fatalf("refreshRuntimeModels stale: %v", err)
	}
	if got := readCodexCalls(t, codexCalls); got != 4 {
		t.Fatalf("codex probe calls after stale refresh = %d, want 4", got)
	}
}

// TestRunWSCodexModelsBackgroundEnsure pins that the background ensure wired
// into node.hello / heartbeat schedules a codex probe, so a later heartbeat
// carries the codex model capability without the handshake waiting on it.
func TestRunWSCodexModelsBackgroundEnsure(t *testing.T) {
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
	hub.waitHello(t)

	hbFrame := hub.waitFrame(t, 10*time.Second, "heartbeat carrying background codex models", func(f nodewire.Frame) bool {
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
		idx, ok := findModelsRuntime(caps, "codex")
		return ok && caps.Runtimes[idx].ModelsStatus == "ok" && len(caps.Runtimes[idx].Models) > 0 &&
			caps.Runtimes[idx].Models[0] == "codex-a"
	})
	var hb nodewire.Heartbeat
	if err := json.Unmarshal(hbFrame.Payload, &hb); err != nil {
		t.Fatalf("decode heartbeat: %v", err)
	}

	cancel()
	select {
	case <-runErr:
	case <-time.After(5 * time.Second):
		t.Fatal("RunWS did not return after cancel")
	}
}
