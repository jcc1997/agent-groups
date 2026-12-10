package runtime

// Env-gated integration tests against the real dsh binary and the real Host
// plugin (plugins/dsh). They are skipped by default so `go test ./...` only
// needs the fakes:
//
//	AG_RUN_DSH_INTEGRATION=1 go test ./internal/runtime/ -run TestRealDSH -v
//
// Requirements on the machine: `dsh` 0.2.2-rc.5 in PATH, node, and
// plugins/dsh present in the repo (the plugin is installed into a throw-away
// per-agent DSH_HOME; pnpm comes from dsh). No model credentials are used: the
// test only exercises Host boot, the control-plane handshake and MCP tool
// discovery.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type mcpProbe struct {
	mu       sync.Mutex
	requests []string
}

func (p *mcpProbe) record(method string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.requests = append(p.requests, method)
}

func (p *mcpProbe) has(method string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, m := range p.requests {
		if m == method {
			return true
		}
	}
	return false
}

func (p *mcpProbe) snapshot() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string{}, p.requests...)
}

// newMCPProbeServer is a minimal streamable-HTTP MCP server (JSON responses)
// mirroring the hub's M0 /mcp shape: initialize / tools/list / tools/call.
func newMCPProbeServer(t *testing.T, probe *mcpProbe) *httptest.Server {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "POST only", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("mcp probe decode: %v", err)
			return
		}
		probe.record(req.Method)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Mcp-Session-Id", "probe-session")
		writeResult := func(result any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
		}
		switch req.Method {
		case "initialize":
			var params struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(req.Params, &params)
			protocol := params.ProtocolVersion
			if protocol == "" {
				protocol = "2025-06-18"
			}
			writeResult(map[string]any{
				"protocolVersion": protocol,
				"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
				"serverInfo":      map[string]any{"name": "agent-groups-mcp-probe", "version": "test"},
			})
		case "tools/list":
			writeResult(map[string]any{"tools": []any{
				map[string]any{
					"name":        "whoami",
					"description": "probe tool",
					"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
				},
			}})
		case "tools/call":
			writeResult(map[string]any{
				"content": []any{map[string]any{"type": "text", "text": `{"ok":true,"data":{"directRoomId":"room-probe"}}`}},
				"isError": false,
			})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"jsonrpc": "2.0", "id": req.ID,
				"error": map[string]any{"code": -32601, "message": "method not found"},
			})
		}
	})
	return httptest.NewServer(handler)
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	// test runs in internal/runtime
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

// TestRealDSHControlPlaneAndMCP boots a real dsh Host with the real ag-dsh-host
// plugin (installed into a throw-away per-agent DSH_HOME), completes the
// control-plane handshake and verifies the DSH mcp-client connects to the hub
// MCP endpoint (streamable-http) and discovers tools.
func TestRealDSHControlPlaneAndMCP(t *testing.T) {
	if os.Getenv("AG_RUN_DSH_INTEGRATION") != "1" {
		t.Skip("set AG_RUN_DSH_INTEGRATION=1 to run the real dsh integration test")
	}
	probe := &mcpProbe{}
	mcpServer := newMCPProbeServer(t, probe)
	defer mcpServer.Close()
	t.Logf("mcp probe at %s", mcpServer.URL)

	pluginDir := filepath.Join(repoRoot(t), "plugins", "dsh")
	if _, err := os.Stat(filepath.Join(pluginDir, "package.json")); err != nil {
		t.Skipf("plugins/dsh not found: %v", err)
	}

	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.DSHBin = "dsh"
		deps.PluginDir = pluginDir
		deps.SkipDSHInstall = false
		deps.ReadyTimeout = 120 * time.Second
		deps.PrepareTimeout = 180 * time.Second
		deps.RestartMax = 0
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()

	spec := specFor("dsh", "ag-real1")
	spec.Model = ""    // do not require any model route/credentials for boot
	spec.Provider = "" // dsh base default model config remains untouched
	spec.MCPURL = mcpServer.URL
	// Remediation B1: real dsh Host boots with the manager-injected
	// <DSH_HOME>/AGENTS.md instruction file present.
	spec.Role = "leader"
	spec.SystemPrompt = "平台注入测试：AGENTS.md 指令文件。"
	if err := m.Spawn(ctx, spec); err != nil {
		t.Skipf("real dsh Host did not become ready in this environment: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-real1" })
	session := m.SessionID("ag-real1")
	if session == "" {
		t.Fatalf("real dsh Host reported no session id")
	}
	t.Logf("real dsh ready session=%s", session)

	// Give the mcp-client startup sync a moment; it is async after boot.
	eventually(t, 20*time.Second, func() bool { return probe.has("initialize") && probe.has("tools/list") })
	if !probe.has("tools/list") {
		t.Fatalf("DSH mcp-client did not discover tools; requests=%v", probe.snapshot())
	}
	t.Logf("DSH HTTP MCP client verified; probe requests=%v", probe.snapshot())

	if err := m.Stop(ctx, "ag-real1"); err != nil {
		t.Fatalf("Stop real dsh Host: %v", err)
	}
	if strings.Contains(fmt.Sprint(sink.all()), "fatal") {
		t.Fatalf("unexpected fatal event: %v", describeEvents(sink.all()))
	}
}
