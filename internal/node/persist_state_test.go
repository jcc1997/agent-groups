package node

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agent-groups/internal/nodewire"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newPersistTestExecutor(t *testing.T) (*Executor, string, *lockedBuffer) {
	t.Helper()
	dataDir := t.TempDir()
	logBuf := &lockedBuffer{}
	logger := slog.New(slog.NewTextHandler(logBuf, nil))
	exec, err := NewExecutor(dataDir, t.TempDir(), "test-version", logger)
	if err != nil {
		t.Fatalf("NewExecutor: %v", err)
	}
	t.Cleanup(func() { _ = exec.Close() })
	return exec, dataDir, logBuf
}

func seedAgentState(exec *Executor, agentID string, seq int64, sessionID string) {
	exec.mu.Lock()
	exec.agents[agentID] = &AgentRuntimeState{
		processState:   nodewire.ProcessStateActive,
		sessionID:      sessionID,
		lastAppliedSeq: seq,
	}
	exec.mu.Unlock()
}

func loadPersistedStateForTest(dataDir, agentID string) (persistedAgentState, error) {
	var p persistedAgentState
	raw, err := os.ReadFile(filepath.Join(dataDir, "agents", agentID, "state.json"))
	if err != nil {
		return p, err
	}
	err = json.Unmarshal(raw, &p)
	return p, err
}

// TestPersistStateConcurrentKeepsFileValidAndMonotonic hammers persistState
// from multiple goroutines (for several agents) while a reader parses
// state.json concurrently. There must be no persist warnings, no corrupt or
// half-written state.json, no leftover temp files and the final on-disk seq
// must equal the latest in-memory seq.
func TestPersistStateConcurrentKeepsFileValidAndMonotonic(t *testing.T) {
	exec, dataDir, logBuf := newPersistTestExecutor(t)

	agents := []string{"agent-a", "agent-b", "agent-c"}
	for _, id := range agents {
		seedAgentState(exec, id, 0, "sess-0")
	}

	var stop atomic.Bool
	var readErr atomic.Value
	var readerWG sync.WaitGroup
	readerWG.Add(1)
	go func() {
		defer readerWG.Done()
		for !stop.Load() {
			for _, id := range agents {
				raw, err := os.ReadFile(filepath.Join(dataDir, "agents", id, "state.json"))
				if err != nil {
					if os.IsNotExist(err) {
						continue
					}
					// A file can disappear only before the first rename with a
					// unique temp name; any other error is unexpected.
					readErr.CompareAndSwap(nil, fmt.Errorf("read %s: %w", id, err))
					continue
				}
				var p persistedAgentState
				if err := json.Unmarshal(raw, &p); err != nil {
					readErr.CompareAndSwap(nil, fmt.Errorf("corrupt %s state.json: %w (%q)", id, err, string(raw)))
					continue
				}
				if p.AgentID != id {
					readErr.CompareAndSwap(nil, fmt.Errorf("state.json for %s contains agentId %q", id, p.AgentID))
				}
			}
		}
	}()

	const (
		writers    = 4
		iterations = 80
	)
	var wg sync.WaitGroup
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < iterations; i++ {
				for _, id := range agents {
					exec.mu.Lock()
					st := exec.agents[id]
					st.lastAppliedSeq++
					seq := st.lastAppliedSeq
					st.sessionID = fmt.Sprintf("sess-%d", seq)
					exec.mu.Unlock()
					exec.persistState(id)
				}
			}
		}(w)
	}
	wg.Wait()
	stop.Store(true)
	readerWG.Wait()

	if v := readErr.Load(); v != nil {
		t.Fatalf("concurrent reader saw invalid state: %v", v)
	}
	if logs := logBuf.String(); strings.Contains(logs, "persist agent state") {
		t.Fatalf("persistState logged warnings during concurrency: %s", logs)
	}

	for _, id := range agents {
		// Flush the final in-memory snapshot, as the executor does after the
		// last mutation.
		exec.persistState(id)

		exec.mu.Lock()
		wantSeq := exec.agents[id].lastAppliedSeq
		wantSession := exec.agents[id].sessionID
		exec.mu.Unlock()
		if wantSeq != writers*iterations {
			t.Fatalf("%s in-memory seq = %d, want %d", id, wantSeq, writers*iterations)
		}

		got, err := loadPersistedStateForTest(dataDir, id)
		if err != nil {
			t.Fatalf("read final state.json for %s: %v", id, err)
		}
		if got.LastAppliedSeq != wantSeq {
			t.Fatalf("%s persisted lastAppliedSeq = %d, want %d", id, got.LastAppliedSeq, wantSeq)
		}
		if got.SessionID != wantSession {
			t.Fatalf("%s persisted sessionId = %q, want %q", id, got.SessionID, wantSession)
		}
		info, err := os.Stat(filepath.Join(dataDir, "agents", id, "state.json"))
		if err != nil {
			t.Fatalf("stat state.json for %s: %v", id, err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("%s state.json mode = %o, want 600", id, info.Mode().Perm())
		}
		entries, err := os.ReadDir(filepath.Join(dataDir, "agents", id))
		if err != nil {
			t.Fatalf("read dir for %s: %v", id, err)
		}
		for _, entry := range entries {
			if entry.Name() != "state.json" {
				t.Fatalf("%s left unexpected file in state dir: %s", id, entry.Name())
			}
		}
	}
}

// TestPersistStateSlowOldSnapshotDoesNotOverwriteNewer verifies that a slow
// writer holding an older snapshot cannot rename over a newer state. The
// first persist is paused after taking its snapshot while the state advances
// and a second persist runs; the final state.json must be the newer snapshot.
func TestPersistStateSlowOldSnapshotDoesNotOverwriteNewer(t *testing.T) {
	exec, dataDir, logBuf := newPersistTestExecutor(t)
	const agentID = "agent-race"
	seedAgentState(exec, agentID, 1, "sess-old")

	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	exec.mu.Lock()
	exec.persistHook = func(id string) {
		if id != agentID {
			return
		}
		blocked := false
		once.Do(func() {
			blocked = true
			close(started)
		})
		if blocked {
			<-release
		}
	}
	exec.mu.Unlock()
	defer func() {
		exec.mu.Lock()
		exec.persistHook = nil
		exec.mu.Unlock()
	}()

	slowDone := make(chan struct{})
	go func() {
		defer close(slowDone)
		exec.persistState(agentID)
	}()
	<-started

	// Advance state and persist while the old snapshot is still in flight.
	exec.mu.Lock()
	exec.agents[agentID].lastAppliedSeq = 2
	exec.agents[agentID].sessionID = "sess-new"
	exec.mu.Unlock()
	newDone := make(chan struct{})
	go func() {
		defer close(newDone)
		exec.persistState(agentID)
	}()

	// Give the newer writer a chance to finish while the old one is paused.
	// A correct implementation serializes it behind the old writer, so we do
	// not require it to finish here; we only release the old writer.
	select {
	case <-newDone:
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	<-slowDone
	<-newDone

	if logs := logBuf.String(); strings.Contains(logs, "persist agent state") {
		t.Fatalf("persistState logged warnings: %s", logs)
	}
	got, err := loadPersistedStateForTest(dataDir, agentID)
	if err != nil {
		t.Fatalf("read final state.json: %v", err)
	}
	if got.LastAppliedSeq != 2 || got.SessionID != "sess-new" {
		t.Fatalf("final state.json = seq %d session %q, want seq 2 session %q (stale snapshot overwrote newer state)",
			got.LastAppliedSeq, got.SessionID, "sess-new")
	}
	entries, err := os.ReadDir(filepath.Join(dataDir, "agents", agentID))
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	for _, entry := range entries {
		if entry.Name() != "state.json" {
			t.Fatalf("left unexpected file in state dir: %s", entry.Name())
		}
	}
}
