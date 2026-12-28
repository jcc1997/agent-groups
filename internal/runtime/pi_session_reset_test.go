package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type piSessionHintRecord struct {
	SessionID   string `json:"sessionId"`
	SessionFile string `json:"sessionFile"`
}

func readPiHintRecord(t *testing.T, path, wantSession string) piSessionHintRecord {
	t.Helper()
	var hint piSessionHintRecord
	eventually(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		if err := json.Unmarshal(data, &hint); err != nil {
			return false
		}
		return hint.SessionID == wantSession
	})
	return hint
}

func readPiArgsRecord(t *testing.T, path string) []string {
	t.Helper()
	var args []string
	eventually(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		if err := json.Unmarshal(data, &args); err != nil {
			return false
		}
		return len(args) > 0
	})
	return args
}

func piArgsFlag(args []string, flag string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1]
		}
	}
	return ""
}

func piArgsHas(args []string, flag string) bool {
	for _, arg := range args {
		if arg == flag {
			return true
		}
	}
	return false
}

// TestPiResetSessionStartsFreshSessionWithoutOldHint covers RT-17 end to end
// through Manager.Spawn: a fresh start uses a random session id (never the
// agentId constant), a reset (empty SessionID after a non-empty one) gets a new
// session id without resuming the old session file, and resuming the new
// SessionID uses the matching persisted hint.
func TestPiResetSessionStartsFreshSessionWithoutOldHint(t *testing.T) {
	installFakeCLI(t, fakePiBin, "pi")
	argsPath := filepath.Join(t.TempDir(), "pi-args.json")
	t.Setenv("FAKE_PI_DUMP_ARGS", argsPath)
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	agentID := "ag-pi-reset"
	spec := specFor("pi", agentID)
	hintPath := filepath.Join(m.dataDir, "agents", agentID, "pi-session-hint.json")

	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	first := m.SessionID(agentID)
	if first == "" || first == agentID {
		t.Fatalf("fresh session = %q, want a random id distinct from agent id %q", first, agentID)
	}
	args := readPiArgsRecord(t, argsPath)
	if got := piArgsFlag(args, "--session-id"); got != first {
		t.Fatalf("fresh args --session-id = %q, want %q (args=%v)", got, first, args)
	}
	if piArgsHas(args, "--session") {
		t.Fatalf("fresh args must not resume with --session: %v", args)
	}
	hint := readPiHintRecord(t, hintPath, first)
	if hint.SessionFile != filepath.Join(m.dataDir, "agents", agentID, "pi-agent", "sessions", first+".jsonl") {
		t.Fatalf("fresh hint file = %q, want per-agent session file for %q", hint.SessionFile, first)
	}

	// reset-session: Stop then Spawn with the cleared (empty) SessionID.
	if err := m.Stop(ctx, agentID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := os.Remove(argsPath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("reset args dump: %v", err)
	}
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("reset Spawn: %v", err)
	}
	second := m.SessionID(agentID)
	if second == "" || second == agentID || second == first {
		t.Fatalf("reset session = %q, want a fresh id distinct from %q and %q", second, first, agentID)
	}
	args = readPiArgsRecord(t, argsPath)
	if got := piArgsFlag(args, "--session-id"); got != second {
		t.Fatalf("reset args --session-id = %q, want %q (args=%v)", got, second, args)
	}
	if piArgsHas(args, "--session") {
		t.Fatalf("reset args must not resume the old session file: %v", args)
	}
	hint = readPiHintRecord(t, hintPath, second)

	// Resuming the new session later uses the matching hint via --session.
	if err := m.Stop(ctx, agentID); err != nil {
		t.Fatalf("Stop after reset: %v", err)
	}
	if err := os.Remove(argsPath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("reset args dump: %v", err)
	}
	resumeSpec := spec
	resumeSpec.SessionID = second
	if err := m.Spawn(ctx, resumeSpec); err != nil {
		t.Fatalf("resume Spawn: %v", err)
	}
	if got := m.SessionID(agentID); got != second {
		t.Fatalf("resumed session = %q, want %q", got, second)
	}
	args = readPiArgsRecord(t, argsPath)
	if got := piArgsFlag(args, "--session"); got != hint.SessionFile {
		t.Fatalf("resume args --session = %q, want %q (args=%v)", got, hint.SessionFile, args)
	}
	if piArgsHas(args, "--session-id") {
		t.Fatalf("resume args with matching hint must not pass --session-id: %v", args)
	}
	if err := m.Stop(ctx, agentID); err != nil {
		t.Fatalf("final Stop: %v", err)
	}
}
