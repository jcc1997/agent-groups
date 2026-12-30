package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
)

// V2 (#83): Snapshot()/HealthDigest() report only agents this Node locally owns
// (started this run / in the backend / with local activity). A state.json entry
// that was never started in this Node process is not reported until revived.
func TestExecutorSnapshotAndDigestOnlyReportLocallyPresentAgents(t *testing.T) {
	dataDir := t.TempDir()
	root := t.TempDir()

	// Seed a detached state.json entry (previous Node run) that is never started.
	ghostDir := filepath.Join(dataDir, "agents", "ghost-only")
	if err := os.MkdirAll(ghostDir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(persistedAgentState{
		Version: stateFileVersion, AgentID: "ghost-only",
		SessionID: "sess-ghost-only", ProcessState: nodewire.ProcessStateSleeping, LastAppliedSeq: 4,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ghostDir, "state.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	stub := newStubBackend()
	var spawnedSessions []string
	stub.spawnHook = func(_ context.Context, spec runtime.AgentSpec) error {
		spawnedSessions = append(spawnedSessions, spec.SessionID)
		return nil
	}
	exec := newExecutor(stub, root, dataDir, "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })

	// A state.json-only entry is not reported in either view.
	if snaps := exec.Snapshot(); len(snaps) != 0 {
		t.Fatalf("detached state.json entry appeared in Snapshot: %+v", snaps)
	}
	if dig := exec.HealthDigest(); len(dig) != 0 {
		t.Fatalf("detached state.json entry appeared in HealthDigest: %+v", dig)
	}

	// Start a real agent: it appears in both views.
	if ack := dispatchAck(t, exec, startFrame("cmd_lp_start", "present-agent", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{AgentID: "present-agent", Runtime: "fake"},
	})); ack.ErrorCode != "" {
		t.Fatalf("start present-agent: %+v", ack)
	}
	snaps := exec.Snapshot()
	if len(snaps) != 1 || snaps[0].AgentID != "present-agent" {
		t.Fatalf("Snapshot after start = %+v, want only present-agent", snaps)
	}
	dig := exec.HealthDigest()
	if len(dig) != 1 || dig[0].AgentID != "present-agent" {
		t.Fatalf("HealthDigest after start = %+v, want only present-agent", dig)
	}

	// hub.agent.start revives the persisted entry (with the hub-supplied
	// session) and its state.json checkpoint; it then becomes locally present.
	if ack := dispatchAck(t, exec, startFrame("cmd_lp_ghost", "ghost-only", nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "ghost-only", Runtime: "fake", SessionID: "sess-ghost-only",
		},
	})); ack.ErrorCode != "" {
		t.Fatalf("start ghost-only: %+v", ack)
	}
	if len(spawnedSessions) != 2 || spawnedSessions[1] != "sess-ghost-only" {
		t.Fatalf("Spawn sessions = %v, want persisted session for ghost-only", spawnedSessions)
	}
	if snap, ok := snapshotFor(exec, "ghost-only"); !ok ||
		snap.SessionID != "sess-ghost-only" || snap.LastAppliedSeq != 4 {
		t.Fatalf("revived ghost-only snapshot = %+v (ok=%v)", snap, ok)
	}

	// A started-then-stopped agent stays reported as stopped in both views.
	if ack := dispatchAck(t, exec, stopFrame("cmd_lp_stop", "present-agent")); ack.ErrorCode != "" {
		t.Fatalf("stop present-agent: %+v", ack)
	}
	snap, ok := snapshotFor(exec, "present-agent")
	if !ok || snap.ProcessState != nodewire.ProcessStateStopped || snap.Status != "stopped" {
		t.Fatalf("stopped present-agent snapshot = %+v (ok=%v), want stopped", snap, ok)
	}
	foundStopped := false
	for _, d := range exec.HealthDigest() {
		if d.AgentID == "present-agent" {
			foundStopped = true
			if d.ProcessState != nodewire.ProcessStateStopped {
				t.Fatalf("stopped present-agent digest = %+v, want stopped", d)
			}
		}
	}
	if !foundStopped {
		t.Fatalf("started-then-stopped agent missing from HealthDigest")
	}

	// Empty views stay non-nil and sorted.
	empty := newExecutor(newStubBackend(), t.TempDir(), t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = empty.Close() })
	if s := empty.Snapshot(); s == nil || len(s) != 0 {
		t.Fatalf("empty Snapshot = %#v, want non-nil empty", s)
	}
	if d := empty.HealthDigest(); d == nil || len(d) != 0 {
		t.Fatalf("empty HealthDigest = %#v, want non-nil empty", d)
	}
}
