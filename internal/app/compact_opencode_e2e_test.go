package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

// newOpencodeCompactEnv builds the fake opencode CLI (on PATH as "opencode")
// and wires a real runtime.Manager into the app test env, so the compact intent
// runs through the production Manager -> opencode adapter -> fake v2 server.
func newOpencodeCompactEnv(t *testing.T) (*appEnv, string) {
	t.Helper()
	binDir := t.TempDir()
	bin := filepath.Join(binDir, "opencode")
	build := exec.Command("go", "build", "-o", bin, "../runtime/adapters/opencode/testdata/fakeopencode")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fakeopencode: %v\n%s", err, out)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	recordPath := filepath.Join(t.TempDir(), "records.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)

	mgr := runtime.NewManager(runtime.ManagerDeps{
		DataDir: t.TempDir(),
		Version: "test",
		Logger:  slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError})),
	})
	t.Cleanup(func() { _ = mgr.Close() })

	env := newAppEnvOpts(t, func(d *Deps) { d.Runtime = mgr })
	return env, recordPath
}

func startOpencodeLeader(t *testing.T, env *appEnv) (agentID, roomID string) {
	t.Helper()
	ctx := context.Background()
	res, cerr := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name:    "OpenCode Compact",
		Runtime: shared.RuntimeOpencode,
		Model:   "opencode-go/deepseek-v4.1-flash",
	})
	if cerr != nil {
		t.Fatalf("CreateLeader(opencode): %v", cerr)
	}
	agentID = res.Agent.ID
	if _, err := env.app.StartAgent(ctx, agentID); err != nil {
		t.Fatalf("StartAgent(opencode): %v", err)
	}
	waitStatus(t, env, agentID, shared.AgentIdle)
	return agentID, res.RoomID
}

func waitCompactAuditDone(t *testing.T, env *appEnv, what string) {
	t.Helper()
	waitUntil(t, what, func() bool {
		for _, action := range []string{
			"agent.compact_requested", "agent.compact_queued",
			"agent.compact_running", "agent.compact_done",
		} {
			if managerAuditCount(t, env, action) != 1 {
				return false
			}
		}
		return true
	})
}

// #146 W3: the hub compact intent driven end to end through the real
// runtime.Manager + opencode adapter (testdata/fakeopencode stands in for the
// opencode v2 server). An idle opencode agent calls agent_request_compact: the
// tool answers running, the Manager compact POSTs /api/session/{id}/compact and
// returns after session.compaction.ended, and the intent lands in done with its
// audit rows, the agent.compact notice and the session kept.
func TestCompactOpencodeIntentThroughManager(t *testing.T) {
	env, recordPath := newOpencodeCompactEnv(t)
	agentID, _ := startOpencodeLeader(t, env)

	toolRes, serr := env.callTool(agentID, "agent_request_compact", map[string]any{})
	if serr != nil {
		t.Fatalf("agent_request_compact: %v", serr)
	}
	if st := toolRes.(map[string]any)["state"]; st != compactStateRunning {
		t.Fatalf("tool state = %v, want running (idle opencode target starts immediately)", st)
	}

	intent := waitCompactState(t, env, agentID, compactStateDone)
	if intent.RequestedBy != agentID {
		t.Fatalf("done intent requestedBy = %q, want %q", intent.RequestedBy, agentID)
	}
	waitCompactAuditDone(t, env, "compact audit rows (opencode idle)")
	notices := waitCompactNotices(t, env, agentID)
	payload := compactNoticePayload(t, notices[0])
	if payload["state"] != compactStateDone || payload["result"] != compactStateDone {
		t.Fatalf("notice payload state/result = %v/%v, want done/done", payload["state"], payload["result"])
	}

	// The compaction went through the opencode adapter: POST /api/session/{id}/compact
	// hit the (fake) server, and the same session was kept (no create/reset).
	records := readOpencodeRecords(t, recordPath)
	sawCompact, sessionCreates := false, 0
	for _, r := range records {
		switch r["type"] {
		case "session_compact":
			sawCompact = true
		case "session_create":
			sessionCreates++
		}
	}
	if !sawCompact {
		t.Fatalf("opencode /api/session/{id}/compact was not called; records = %v", records)
	}
	if sessionCreates != 1 {
		t.Fatalf("session_create records = %d, want 1 (compact must keep the session)", sessionCreates)
	}
	if ag := env.agent(agentID); ag.Status != shared.AgentIdle {
		t.Fatalf("agent status after compact = %q, want idle", ag.Status)
	}
}

// #146 W3: while an opencode agent is mid-turn, agent_request_compact only
// queues; the intent runs at the next idle boundary (turn.finished -> idle)
// through the same real Manager + opencode adapter path.
func TestCompactOpencodeQueuedUntilIdleThroughManager(t *testing.T) {
	env, _ := newOpencodeCompactEnv(t)
	// Keep the (fake) opencode turn running long enough to observe queued.
	t.Setenv("FAKE_OPENCODE_SLEEP_MS", "2000")
	agentID, roomID := startOpencodeLeader(t, env)

	if _, err := env.bossText(roomID, "hello opencode", "c-turn-1"); err != nil {
		t.Fatalf("bossText: %v", err)
	}
	waitUntil(t, "opencode agent running", func() bool {
		return env.agent(agentID).Status == shared.AgentRunning
	})

	toolRes, serr := env.callTool(agentID, "agent_request_compact", map[string]any{})
	if serr != nil {
		t.Fatalf("agent_request_compact (busy): %v", serr)
	}
	if st := toolRes.(map[string]any)["state"]; st != compactStateQueued {
		t.Fatalf("busy tool state = %v, want queued", st)
	}

	waitCompactState(t, env, agentID, compactStateDone)
	waitCompactAuditDone(t, env, "compact audit rows (opencode queued)")
	notices := waitCompactNotices(t, env, agentID)
	if payload := compactNoticePayload(t, notices[0]); payload["state"] != compactStateDone {
		t.Fatalf("notice payload state = %v, want done", payload["state"])
	}
	if ag := env.agent(agentID); ag.Status != shared.AgentIdle {
		t.Fatalf("agent status after compact = %q, want idle", ag.Status)
	}
}

func readOpencodeRecords(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fake opencode records: %v", err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("decode record %q: %v", line, err)
		}
		out = append(out, rec)
	}
	return out
}
