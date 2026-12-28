package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

// TestConcurrentWorkerSpawnRespectsMaxNiuma covers CODE-11: max_niuma
// admission must be atomic with the start transition, so concurrent spawns
// can never exceed the cap and rejected attempts leave no orphan created
// agents, token files or audit successes behind.
func TestConcurrentWorkerSpawnRespectsMaxNiuma(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"permissions":{"maxNiuma":2}}`)); err != nil {
		t.Fatalf("patch leader: %v", err)
	}

	const workers = 8
	start := make(chan struct{})
	type spawnResult struct {
		id  string
		err error
	}
	results := make(chan spawnResult, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			raw, _ := json.Marshal(map[string]any{"name": fmt.Sprintf("并发 %d", i)})
			out, err := env.app.CallTool(ctx, leaderID, "worker_spawn", raw)
			id := ""
			if err == nil {
				if m, ok := out.(map[string]any); ok {
					if ag, ok := m["agent"].(map[string]any); ok {
						id, _ = ag["id"].(string)
					}
				}
			}
			results <- spawnResult{id: id, err: err}
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)

	var okIDs []string
	conflicts := 0
	for r := range results {
		if r.err == nil {
			if r.id == "" {
				t.Errorf("successful worker_spawn returned no agent id")
			}
			okIDs = append(okIDs, r.id)
			continue
		}
		se, ok := shared.AsError(r.err)
		if !ok || se.Code != shared.CodeConflict {
			t.Errorf("over-limit worker_spawn error = %v, want CONFLICT max_niuma", r.err)
			continue
		}
		if !strings.Contains(se.Message, "max_niuma") {
			t.Errorf("over-limit worker_spawn message = %q, want max_niuma", se.Message)
		}
		conflicts++
	}
	if len(okIDs) != 2 {
		t.Fatalf("successful concurrent spawns = %d (%v), want max_niuma=2", len(okIDs), okIDs)
	}
	if conflicts != workers-2 {
		t.Fatalf("rejected concurrent spawns = %d, want %d", conflicts, workers-2)
	}

	children, err := env.store.AgentsByLeader(ctx, leaderID)
	if err != nil {
		t.Fatalf("AgentsByLeader: %v", err)
	}
	ids := map[string]bool{}
	active := 0
	niumaCount := 0
	for _, ch := range children {
		if ch.Role != shared.RoleNiuma {
			continue
		}
		niumaCount++
		ids[ch.ID] = true
		if ch.Status == shared.AgentCreated {
			t.Errorf("orphan created niuma left behind: %s", ch.ID)
		}
		if niumaHoldsSlot(ch.Status) {
			active++
		}
	}
	if niumaCount != 2 || active != 2 {
		t.Fatalf("after concurrent spawn niuma rows=%d active=%d, want 2/2", niumaCount, active)
	}
	for _, id := range okIDs {
		if !ids[id] {
			t.Errorf("successful spawn id %s missing from leader's niuma", id)
		}
	}

	entries, err := os.ReadDir(filepath.Join(env.dir, "agents"))
	if err != nil {
		t.Fatalf("read agents dir: %v", err)
	}
	if len(entries) != 3 {
		t.Fatalf("agent token files = %d, want leader + 2 niuma (no rolled-back files)", len(entries))
	}
}

// Running niuma that were never started (created) do not hold a max_niuma
// running slot, so a leftover created row cannot permanently consume quota.
func TestCreatedNiumaDoesNotHoldMaxNiumaSlot(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"permissions":{"maxNiuma":1}}`)); err != nil {
		t.Fatalf("patch leader: %v", err)
	}
	w1, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "w1"})
	if err := env.store.UpdateAgentStatus(ctx, w1, shared.AgentCreated, "", nowString()); err != nil {
		t.Fatalf("set created: %v", err)
	}
	// max_niuma=1 and w1 is created (not running): a new spawn must still fit.
	w2, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "w2"})
	if w2 == "" || w2 == w1 {
		t.Fatalf("second spawn id = %q, want new agent distinct from %q", w2, w1)
	}
	if got := env.agent(w2).Status; got != shared.AgentIdle {
		t.Fatalf("new niuma status = %q, want idle", got)
	}
	// With w2 holding the only slot, restarting the created w1 is rejected.
	if _, err := env.app.StartAgent(ctx, w1); err == nil {
		t.Fatalf("StartAgent(created w1) over max_niuma succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeConflict {
		t.Fatalf("StartAgent(created w1) = %v, want CONFLICT", err)
	}
}

// TestConcurrentStartAgentRespectsMaxNiuma verifies the same atomic slot
// check on explicit starts (worker_start/agent_start/restart) of several
// stopped niuma.
func TestConcurrentStartAgentRespectsMaxNiuma(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	var ids []string
	for i := 0; i < 4; i++ {
		id, _, _ := env.spawnWorker(leaderID, map[string]any{"name": fmt.Sprintf("s%d", i)})
		if _, err := env.app.StopAgent(ctx, id); err != nil {
			t.Fatalf("stop %s: %v", id, err)
		}
		ids = append(ids, id)
	}
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"permissions":{"maxNiuma":1}}`)); err != nil {
		t.Fatalf("patch leader: %v", err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, len(ids))
	for i, id := range ids {
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			<-start
			_, errs[i] = env.app.StartAgent(ctx, id)
		}(i, id)
	}
	close(start)
	wg.Wait()
	succeeded := 0
	for i, err := range errs {
		if err == nil {
			succeeded++
			continue
		}
		if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeConflict {
			t.Errorf("StartAgent(%s) = %v, want CONFLICT", ids[i], err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("concurrent StartAgent successes = %d, want 1", succeeded)
	}
	active := 0
	for _, id := range ids {
		st := env.agent(id).Status
		if st == shared.AgentCreated || st == shared.AgentStarting {
			t.Errorf("niuma %s left in %s after concurrent start", id, st)
		}
		if niumaHoldsSlot(st) {
			active++
		}
	}
	if active != 1 {
		t.Fatalf("active niuma after concurrent starts = %d, want 1", active)
	}
}

// TestWorkerSpawnRollsBackWhenAgentFileWriteFails ensures a failure after the
// create transaction (writeAgentFile) rolls back the agent/config/token/site/
// membership rows and leaves no success audit or token file behind.
func TestWorkerSpawnRollsBackWhenAgentFileWriteFails(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	agentsDir := filepath.Join(env.dir, "agents")
	backup := filepath.Join(env.dir, "agents.bak")
	if err := os.Rename(agentsDir, backup); err != nil {
		t.Fatalf("move agents dir: %v", err)
	}
	t.Cleanup(func() {
		_ = os.Remove(agentsDir)
		_ = os.Rename(backup, agentsDir)
	})
	// A regular file at the agents directory path makes writeAgentFile fail.
	if err := os.WriteFile(agentsDir, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("place file at agents path: %v", err)
	}
	raw, _ := json.Marshal(map[string]any{"name": "file fail"})
	if _, err := env.app.CallTool(ctx, leaderID, "worker_spawn", raw); err == nil {
		t.Fatalf("worker_spawn succeeded despite agent file write failure")
	}
	if err := os.Remove(agentsDir); err != nil {
		t.Fatalf("remove blocker: %v", err)
	}
	if err := os.Rename(backup, agentsDir); err != nil {
		t.Fatalf("restore agents dir: %v", err)
	}

	children, err := env.store.AgentsByLeader(ctx, leaderID)
	if err != nil {
		t.Fatalf("AgentsByLeader: %v", err)
	}
	for _, ch := range children {
		if ch.Role == shared.RoleNiuma {
			t.Errorf("orphan niuma row after file failure: %s status=%s", ch.ID, ch.Status)
		}
	}
	for _, q := range []string{
		`SELECT count(*) FROM agent_configs WHERE agent_id NOT IN (SELECT id FROM agents)`,
		`SELECT count(*) FROM access_tokens WHERE agent_id IS NOT NULL AND agent_id NOT IN (SELECT id FROM agents)`,
		`SELECT count(*) FROM agent_sites WHERE agent_id NOT IN (SELECT id FROM agents)`,
		`SELECT count(*) FROM room_members WHERE agent_id IS NOT NULL AND agent_id NOT IN (SELECT id FROM agents)`,
	} {
		var n int
		if err := env.db.QueryRow(q).Scan(&n); err != nil {
			t.Fatalf("orphan query %q: %v", q, err)
		}
		if n != 0 {
			t.Errorf("orphan rows after failed spawn (%s) = %d", q, n)
		}
	}
	var successes, failures int
	if err := env.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'worker.spawn' AND COALESCE(detail, '') NOT LIKE '%"result":"failed"%'`).Scan(&successes); err != nil {
		t.Fatalf("count worker.spawn success audits: %v", err)
	}
	if err := env.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'worker.spawn' AND COALESCE(detail, '') LIKE '%"result":"failed"%'`).Scan(&failures); err != nil {
		t.Fatalf("count worker.spawn failed audits: %v", err)
	}
	if successes != 0 {
		t.Errorf("rolled-back spawn left %d success worker.spawn audits, want 0", successes)
	}
	if failures != 1 {
		t.Errorf("rolled-back spawn failed audits = %d, want 1", failures)
	}
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		t.Fatalf("read agents dir: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != leaderID+".json" {
		t.Fatalf("agents dir after failed spawn = %v, want only %s.json", entries, leaderID)
	}
}

// A runtime Spawn failure after the create transaction keeps the visible
// status=error row (existing retry/stop behavior), returns its agent id in
// the error details, records a failed audit, and does not consume a max_niuma
// slot so a later spawn can succeed.
func TestWorkerSpawnRuntimeFailureKeepsErrorRowWithoutHoldingSlot(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")
	ctx := context.Background()
	if _, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"permissions":{"maxNiuma":1}}`)); err != nil {
		t.Fatalf("patch leader: %v", err)
	}
	env.rt.setSpawnHook(func(spec runtime.AgentSpec) error {
		if spec.Role == shared.RoleNiuma {
			return errors.New("spawn boom")
		}
		return nil
	})
	raw, _ := json.Marshal(map[string]any{"name": "boom"})
	_, err := env.app.CallTool(ctx, leaderID, "worker_spawn", raw)
	if err == nil {
		t.Fatalf("worker_spawn succeeded despite runtime spawn failure")
	}
	se, ok := shared.AsError(err)
	if !ok {
		t.Fatalf("worker_spawn error = %v, want domain error", err)
	}
	details, _ := se.Details.(map[string]any)
	failedID, _ := details["agentId"].(string)
	if failedID == "" {
		t.Fatalf("spawn failure error details = %#v, want agentId", se.Details)
	}
	ag, found, gerr := env.store.GetAgent(ctx, failedID)
	if gerr != nil || !found || ag.Status != shared.AgentError {
		t.Fatalf("spawn-failed niuma = %+v found=%v err=%v, want visible error row", ag, found, gerr)
	}
	if niumaHoldsSlot(ag.Status) {
		t.Fatalf("error niuma must not hold a max_niuma slot")
	}
	var successes, failures int
	if err := env.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'worker.spawn' AND COALESCE(detail, '') NOT LIKE '%"result":"failed"%'`).Scan(&successes); err != nil {
		t.Fatalf("count worker.spawn success audits: %v", err)
	}
	if err := env.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action = 'worker.spawn' AND COALESCE(detail, '') LIKE '%"result":"failed"%'`).Scan(&failures); err != nil {
		t.Fatalf("count worker.spawn failed audits: %v", err)
	}
	if successes != 0 || failures != 1 {
		t.Fatalf("worker.spawn audits after spawn failure = %d ok / %d failed, want 0/1", successes, failures)
	}
	// The error row releases the slot: with the hook cleared, a new spawn fits.
	env.rt.setSpawnHook(nil)
	w2, _, _ := env.spawnWorker(leaderID, map[string]any{"name": "after boom"})
	if w2 == failedID || env.agent(w2).Status != shared.AgentIdle {
		t.Fatalf("spawn after error row = %s status=%q, want new idle niuma", w2, env.agent(w2).Status)
	}
}
