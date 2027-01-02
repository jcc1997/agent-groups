package opencode

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/testutil"
)

// TestOpenCodeV26RealCompact is an opt-in integration test against a real
// installed OpenCode v2.6.x binary:
//
//	OPENCODE_REAL_TEST=1 go test ./internal/runtime/adapters/opencode -run TestOpenCodeV26RealCompact -count=1 -v
//
// It drives the production adapter (real `opencode serve --stdio`, real free
// model) through one turn and one compaction, then asks the real server's
// context-usage endpoint to prove the compaction actually happened
// (compacted=true, compactionCount>=1) and that the session was kept, not
// reset. Needs network access for the free model.
func TestOpenCodeV26RealCompact(t *testing.T) {
	if os.Getenv("OPENCODE_REAL_TEST") != "1" {
		t.Skip("set OPENCODE_REAL_TEST=1 to run against an installed OpenCode v2.6.x binary")
	}
	bin, err := exec.LookPath("opencode")
	if err != nil {
		t.Skipf("opencode not installed: %v", err)
	}
	versionOut, err := exec.Command(bin, "--version").Output()
	if err != nil {
		t.Skipf("opencode --version failed: %v", err)
	}
	version := strings.TrimSpace(string(versionOut))
	if !strings.HasPrefix(version, "opencode v2.6.") {
		t.Skipf("real compact test targets OpenCode v2.6.x, got %q", version)
	}

	tmp := t.TempDir()
	agentDir := filepath.Join(tmp, "agent")
	workDir := filepath.Join(tmp, "work")
	cfg := Config{
		Config: adapterproto.Config{
			AgentSpec: protocol.AgentSpec{
				AgentID:        "ag-v26-real-compact",
				Runtime:        "opencode",
				PermissionMode: "workspace-write",
			},
			Cwd: workDir,
			Env: map[string]string{"AG_AGENT_DIR": agentDir},
		},
		OpencodeBin: bin,
	}
	adapter, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// Production bounds POST /prompt at 10s (well below the delivery ack
	// budget). The real free model can cold-start slower than that in a fresh
	// home, so give this opt-in integration test a generous prompt budget.
	adapter.promptTimeout = 60 * time.Second
	h := testutil.StartAdapter(t, adapter.Run)

	ready := h.WaitFrame(t, 30*time.Second, func(f *adapterproto.Frame) bool { return f.Type == "ready" })
	sid := ready.SessionID
	if !strings.HasPrefix(sid, "ses_") {
		t.Fatalf("ready.sessionId = %q, want ses_*", sid)
	}

	// One real turn so the session has context to compact.
	h.Send(t, adapterproto.Inbound{Type: "send", RequestID: "r1", Text: "Say hello in three words.", Mode: "followup"})
	h.WaitFrame(t, 120*time.Second, func(f *adapterproto.Frame) bool {
		return f.Type == "event" && f.Event == "turn.end"
	})

	// Compact through the production adapter path (#146).
	h.Send(t, adapterproto.Inbound{Type: "compact", RequestID: "c1"})
	res := h.WaitFrame(t, 120*time.Second, func(f *adapterproto.Frame) bool {
		return f.Type == "compact_result" && f.RequestID == "c1"
	})
	if !res.OKValue() {
		t.Fatalf("compact_result ok=false (%+v), want ok after real session.compaction.ended", res.Error)
	}

	// The real server must show the compaction really happened.
	usage := realContextUsage(t, adapter, sid)
	if !usage.Compacted || usage.CompactionCount < 1 {
		t.Fatalf("real context usage after compact: compacted=%v compactionCount=%d, want compacted=true count>=1",
			usage.Compacted, usage.CompactionCount)
	}
	t.Logf("real opencode %s compaction: compacted=%v compactionCount=%d estimatedTotal=%d",
		version, usage.Compacted, usage.CompactionCount, usage.EstimatedTotal)

	// Compaction must not reset or replace the session.
	if adapter.sessionID != sid {
		t.Fatalf("compaction changed the session: %q -> %q", sid, adapter.sessionID)
	}
	if !realHasCompletedCompactionMessage(t, adapter, sid) {
		t.Fatalf("session message list has no completed compaction message after compact")
	}

	h.Send(t, adapterproto.Inbound{Type: "stop"})
	if err := h.WaitExit(t, 20*time.Second); err != nil {
		t.Fatalf("adapter did not stop cleanly: %v", err)
	}
}

type realContextUsageData struct {
	Compacted       bool `json:"compacted"`
	CompactionCount int  `json:"compactionCount"`
	EstimatedTotal  int  `json:"estimatedTotal"`
}

func realGETJSON(t *testing.T, adapter *Adapter, path string, out any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, adapter.baseURL+path, nil)
	if err != nil {
		t.Fatalf("build GET %s: %v", path, err)
	}
	req.Header.Set("Authorization", adapter.authHeader())
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		t.Fatalf("read GET %s: %v", path, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if err := json.Unmarshal(raw, out); err != nil {
		t.Fatalf("decode GET %s: %v", path, err)
	}
}

func realContextUsage(t *testing.T, adapter *Adapter, sid string) realContextUsageData {
	t.Helper()
	var resp struct {
		Data realContextUsageData `json:"data"`
	}
	realGETJSON(t, adapter, "/api/experimental/session/"+url.PathEscape(sid)+"/context/usage", &resp)
	return resp.Data
}

func realHasCompletedCompactionMessage(t *testing.T, adapter *Adapter, sid string) bool {
	t.Helper()
	var resp struct {
		Data []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"data"`
	}
	realGETJSON(t, adapter, "/api/session/"+url.PathEscape(sid)+"/message", &resp)
	for _, m := range resp.Data {
		if m.Type == "compaction" && m.Status == "completed" {
			return true
		}
	}
	return false
}
