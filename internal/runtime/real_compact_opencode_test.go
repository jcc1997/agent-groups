package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/protocol"
)

// TestRealCompactOpencodeManager is an opt-in integration test against a real
// installed opencode v2.6.x binary, on the Manager path (#146 W3):
//
//	OPENCODE_REAL_TEST=1 go test ./internal/runtime -run TestRealCompactOpencodeManager -count=1 -v
//
// It spawns a real opencode agent through the production Manager, runs one
// real turn, calls Manager.Compact (which only returns after the server's
// session.compaction.ended), then asks the real server's context-usage endpoint
// to prove the compaction happened (compacted=true, compactionCount>=1) and the
// session was kept. Unlike the adapter-level v26 test (W1), this goes through
// Manager.Spawn/Send/Compact exactly like the hub's compact intent does. Needs
// network access for the free model.
func TestRealCompactOpencodeManager(t *testing.T) {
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

	m := newTestManager(t, func(d *ManagerDeps) {
		d.ReadyTimeout = 60 * time.Second
		d.PrepareTimeout = 30 * time.Second
		d.RequestTimeout = 30 * time.Second
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()

	const id = "ag-real-compact-opencode"
	spec := AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID:        id,
			Runtime:        "opencode",
			Model:          "opencode/deepseek-v4.1-flash-free",
			PermissionMode: "workspace-write",
		},
		Env: map[string]string{"AG_AGENT_TOKEN": "aga_realcompact"},
	}
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn(opencode): %v", err)
	}
	waitRealEvent(t, sink, 0, 60*time.Second, "opencode ready", func(ev Event) bool {
		return ev.Type == EventReady && ev.AgentID == id
	})
	sid := m.SessionID(id)
	if !strings.HasPrefix(sid, "ses_") {
		t.Fatalf("SessionID = %q, want ses_*", sid)
	}

	from := len(sink.all())
	if _, err := m.Send(ctx, id, "Say hello in three words.", ModeFollowup); err != nil {
		t.Fatalf("Send(turn 1): %v", err)
	}
	fin, _ := waitRealTurnFinished(t, sink, id, from, 120*time.Second)
	if !realTurnCompleted(fin.Status) {
		t.Fatalf("turn 1 status = %q, want completed; events: %s", fin.Status, describeEvents(sink.all()[from:]))
	}

	if err := m.Compact(ctx, id); err != nil {
		t.Fatalf("Manager.Compact(opencode): %v", err)
	}
	if got := m.SessionID(id); got != sid {
		t.Fatalf("compaction changed the session: %q -> %q", sid, got)
	}

	usage := realOpencodeManagerContextUsage(t, m, id, sid)
	if !usage.Compacted || usage.CompactionCount < 1 {
		t.Fatalf("real context usage after Manager.Compact: compacted=%v compactionCount=%d, want compacted=true count>=1",
			usage.Compacted, usage.CompactionCount)
	}
	t.Logf("real %s via Manager.Compact: compacted=%v compactionCount=%d estimatedTotal=%d (session %s kept)",
		version, usage.Compacted, usage.CompactionCount, usage.EstimatedTotal, sid)

	// The same session keeps working after the compaction.
	from2 := len(sink.all())
	if _, err := m.Send(ctx, id, "Reply with the single word ok.", ModeFollowup); err != nil {
		t.Fatalf("Send(turn 2 after compact): %v", err)
	}
	fin2, _ := waitRealTurnFinished(t, sink, id, from2, 120*time.Second)
	if !realTurnCompleted(fin2.Status) {
		t.Fatalf("turn 2 status = %q, want completed; events: %s", fin2.Status, describeEvents(sink.all()[from2:]))
	}
}

type opencodeContextUsage struct {
	Compacted       bool `json:"compacted"`
	CompactionCount int  `json:"compactionCount"`
	EstimatedTotal  int  `json:"estimatedTotal"`
}

// realOpencodeManagerContextUsage asks the real opencode server the adapter
// spawned for GET /api/experimental/session/{id}/context/usage. The adapter
// records the server pid next to its agent dir; the password is in the server
// process environment and the port is its listening TCP socket.
func realOpencodeManagerContextUsage(t *testing.T, m *Manager, agentID, sid string) opencodeContextUsage {
	t.Helper()
	pidPath := filepath.Join(m.dataDir, "agents", agentID, "agent.pid")
	pidData, err := os.ReadFile(pidPath)
	if err != nil {
		t.Skipf("cannot read %s (server pid discovery unavailable): %v", pidPath, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidData)))
	if err != nil {
		t.Fatalf("parse %s (%q): %v", pidPath, string(pidData), err)
	}
	pw := opencodeServerPassword(t, pid)
	port := opencodeServerPort(t, pid)
	url := fmt.Sprintf("http://127.0.0.1:%d/api/experimental/session/%s/context/usage", port, sid)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("build GET %s: %v", url, err)
	}
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("opencode:"+pw)))
	req.Header.Set("Accept", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		t.Fatalf("read GET %s: %v", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: HTTP %d: %s", url, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		Data opencodeContextUsage `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode GET %s: %v", url, err)
	}
	return out.Data
}

func opencodeServerPassword(t *testing.T, pid int) string {
	t.Helper()
	out, err := exec.Command("ps", "eww", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		t.Skipf("ps eww -p %d failed (server env unavailable): %v", pid, err)
	}
	for _, field := range strings.Fields(string(out)) {
		if pw, ok := strings.CutPrefix(field, "OPENCODE_PASSWORD="); ok && pw != "" {
			return pw
		}
	}
	t.Fatalf("OPENCODE_PASSWORD not found in the env of opencode server pid %d", pid)
	return ""
}

func opencodeServerPort(t *testing.T, pid int) int {
	t.Helper()
	out, err := exec.Command("lsof", "-a", "-p", strconv.Itoa(pid), "-iTCP", "-sTCP:LISTEN", "-P", "-n", "-Fn").Output()
	if err != nil {
		t.Skipf("lsof for pid %d failed (listening port unavailable): %v", pid, err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		addr, ok := strings.CutPrefix(strings.TrimSpace(line), "n")
		if !ok {
			continue
		}
		if i := strings.LastIndex(addr, ":"); i >= 0 {
			if port, perr := strconv.Atoi(addr[i+1:]); perr == nil {
				return port
			}
		}
	}
	t.Fatalf("no listening TCP port found for opencode server pid %d (lsof: %s)", pid, strings.TrimSpace(string(out)))
	return 0
}
