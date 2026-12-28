package runtime

// Regression tests for static review RT-12: Manager.Spawn serializes per-agent
// check-and-register (single-flight), reuses an alive supervisor only for an
// equivalent spec, stops/replaces a live supervisor when the spec changed, and
// never leaks an orphan or lets a concurrent Stop/Close be undone by a racing
// Spawn.

import (
	"context"
	"fmt"
	"io"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
)

// countingDriverFactory records every driver created by a supervisor and tracks
// which drivers are still alive. Each driver reports ready immediately with a
// deterministic session id and then waits for cancellation.
type countingDriverFactory struct {
	mu           sync.Mutex
	created      []adapterproto.Config
	activeModels map[string]string // session id -> model
	stopped      int
	seq          int
}

func newCountingDriverFactory() *countingDriverFactory {
	return &countingDriverFactory{activeModels: make(map[string]string)}
}

func (f *countingDriverFactory) newDriver(_ string, base adapterproto.Config) (adapterproto.Driver, error) {
	f.mu.Lock()
	f.created = append(f.created, base)
	f.seq++
	index := f.seq
	session := base.SessionID
	if session == "" {
		session = fmt.Sprintf("sess-%d", index)
	}
	f.mu.Unlock()
	return &countingDriver{factory: f, cfg: base, session: session}, nil
}

func (f *countingDriverFactory) markActive(cfg adapterproto.Config, session string) {
	f.mu.Lock()
	f.activeModels[session] = cfg.Model
	f.mu.Unlock()
}

func (f *countingDriverFactory) markStopped(session string) {
	f.mu.Lock()
	delete(f.activeModels, session)
	f.stopped++
	f.mu.Unlock()
}

func (f *countingDriverFactory) counts() (created, stopped, active int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.created), f.stopped, len(f.activeModels)
}

func (f *countingDriverFactory) createdModels() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.created))
	for _, cfg := range f.created {
		out = append(out, cfg.Model)
	}
	return out
}

type countingDriver struct {
	factory *countingDriverFactory
	cfg     adapterproto.Config
	session string
}

func (d *countingDriver) Run(ctx context.Context, _ io.Reader, stdout, _ io.Writer) error {
	enc := adapterproto.NewEncoder(stdout)
	d.factory.markActive(d.cfg, d.session)
	if err := enc.Encode(adapterproto.Frame{
		Type:      "ready",
		Protocol:  adapterproto.Protocol,
		Runtime:   d.cfg.Runtime,
		SessionID: d.session,
	}); err != nil {
		d.factory.markStopped(d.session)
		return err
	}
	<-ctx.Done()
	d.factory.markStopped(d.session)
	return nil
}

func TestSpawnConcurrentSameSpecSingleSupervisor(t *testing.T) {
	factory := newCountingDriverFactory()
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.DriverFactory = factory.newDriver
	})
	withSpawnCheckDelay(t, 30*time.Millisecond)

	const agentID = "ag-singleflight-same"
	spec := specFor("codex", agentID)
	const workers = 6
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			errs <- m.Spawn(ctx, spec)
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Spawn: %v", err)
		}
	}
	created, stopped, active := factory.counts()
	if created != 1 {
		t.Fatalf("concurrent same-spec Spawn created %d drivers, want 1", created)
	}
	if stopped != 0 || active != 1 {
		t.Fatalf("driver states stopped=%d active=%d, want 0/1", stopped, active)
	}
	if got := m.SessionID(agentID); got != "sess-1" {
		t.Fatalf("SessionID = %q, want sess-1", got)
	}
	if err := m.Stop(context.Background(), agentID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestSpawnConcurrentDifferentSpecsStopObsoleteSupervisors(t *testing.T) {
	factory := newCountingDriverFactory()
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.DriverFactory = factory.newDriver
	})
	withSpawnCheckDelay(t, 30*time.Millisecond)

	const agentID = "ag-singleflight-diff"
	const workers = 4
	specs := make([]AgentSpec, workers)
	for i := range specs {
		specs[i] = specFor("codex", agentID)
		specs[i].Model = fmt.Sprintf("model-%d", i)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, workers)
	for i := range specs {
		wg.Add(1)
		go func(spec AgentSpec) {
			defer wg.Done()
			<-start
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			errs <- m.Spawn(ctx, spec)
		}(specs[i])
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Spawn: %v", err)
		}
	}
	created, stopped, active := factory.counts()
	if created != workers {
		t.Fatalf("created drivers = %d, want %d (each changed spec restarts)", created, workers)
	}
	if active != 1 {
		t.Fatalf("active drivers = %d, want 1 (old supervisors must be stopped)", active)
	}
	if stopped != workers-1 {
		t.Fatalf("stopped drivers = %d, want %d", stopped, workers-1)
	}
	sup := m.agent(agentID)
	if sup == nil || !sup.alive() {
		t.Fatalf("final supervisor is missing or not alive")
	}
	factory.mu.Lock()
	finalModel := ""
	for _, model := range factory.activeModels {
		finalModel = model
	}
	factory.mu.Unlock()
	if sup.spec.Model != finalModel {
		t.Fatalf("alive supervisor model = %q, active driver model = %q", sup.spec.Model, finalModel)
	}
	// The session reported by the manager must belong to the surviving driver.
	if got := m.SessionID(agentID); got == "" {
		t.Fatalf("final SessionID is empty")
	}
	if err := m.Stop(context.Background(), agentID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestSpawnReuseSameSpecAndRestartOnSpecChange(t *testing.T) {
	factory := newCountingDriverFactory()
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.DriverFactory = factory.newDriver
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const agentID = "ag-spawn-spec"

	base := specFor("codex", agentID)
	base.SessionID = "sess-a"
	base.SystemPrompt = "prompt-1"
	base.Env["FOO"] = "bar"
	if err := m.Spawn(ctx, base); err != nil {
		t.Fatalf("initial Spawn: %v", err)
	}
	first := m.agent(agentID)
	if first == nil || !first.alive() {
		t.Fatalf("initial supervisor not alive")
	}
	if got := m.SessionID(agentID); got != "sess-a" {
		t.Fatalf("SessionID = %q, want sess-a", got)
	}

	// Same spec again: idempotent reuse, same supervisor, no new driver.
	same := base
	same.Env = map[string]string{"AG_AGENT_TOKEN": base.Env["AG_AGENT_TOKEN"], "FOO": "bar"}
	if err := m.Spawn(ctx, same); err != nil {
		t.Fatalf("idempotent Spawn: %v", err)
	}
	if got := m.agent(agentID); got != first {
		t.Fatalf("same-spec Spawn replaced the alive supervisor")
	}
	if created, stopped, active := factory.counts(); created != 1 || stopped != 0 || active != 1 {
		t.Fatalf("same-spec Spawn driver counts = %d/%d/%d, want 1/0/1", created, stopped, active)
	}

	// Model change: stop old, start new, preserve the resumed session.
	modelChanged := base
	modelChanged.Model = "model-2"
	if err := m.Spawn(ctx, modelChanged); err != nil {
		t.Fatalf("model-change Spawn: %v", err)
	}
	second := m.agent(agentID)
	if second == first {
		t.Fatalf("model change reused the old supervisor")
	}
	if first.alive() {
		t.Fatalf("old supervisor still alive after model change")
	}
	if got := m.SessionID(agentID); got != "sess-a" {
		t.Fatalf("SessionID after model change = %q, want sess-a", got)
	}
	if created, _, active := factory.counts(); created != 2 || active != 1 {
		t.Fatalf("model-change counts created=%d active=%d, want 2/1", created, active)
	}

	// Session change (e.g. hub reset/new session): restart with the new session.
	sessionChanged := modelChanged
	sessionChanged.SessionID = "sess-b"
	if err := m.Spawn(ctx, sessionChanged); err != nil {
		t.Fatalf("session-change Spawn: %v", err)
	}
	if m.agent(agentID) == second {
		t.Fatalf("session change reused the old supervisor")
	}
	if got := m.SessionID(agentID); got != "sess-b" {
		t.Fatalf("SessionID after session change = %q, want sess-b", got)
	}

	// Empty session after a non-empty one means a fresh session: restart.
	reset := sessionChanged
	reset.SessionID = ""
	if err := m.Spawn(ctx, reset); err != nil {
		t.Fatalf("reset-session Spawn: %v", err)
	}
	third := m.agent(agentID)
	if third == nil || !third.alive() {
		t.Fatalf("reset supervisor not alive")
	}
	if got := m.SessionID(agentID); got == "sess-b" || got == "" {
		t.Fatalf("SessionID after reset = %q, want a fresh session", got)
	}
	createdBefore, _, _ := factory.counts()
	if createdBefore != 4 {
		t.Fatalf("created drivers after reset = %d, want 4", createdBefore)
	}

	// Repeating the exact reset request (still empty requested session) is
	// idempotent and reuses the new supervisor.
	if err := m.Spawn(ctx, reset); err != nil {
		t.Fatalf("idempotent reset Spawn: %v", err)
	}
	if m.agent(agentID) != third {
		t.Fatalf("repeating the reset request replaced the live supervisor")
	}
	if created, _, _ := factory.counts(); created != createdBefore {
		t.Fatalf("created drivers = %d after idempotent repeat, want %d", created, createdBefore)
	}

	// Env, prompt, permission and timeout changes are all spec changes that
	// require a restarted runtime.
	changes := []struct {
		name   string
		mutate func(*AgentSpec)
	}{
		{"env", func(s *AgentSpec) { s.Env = map[string]string{"AG_AGENT_TOKEN": s.Env["AG_AGENT_TOKEN"], "FOO": "baz"} }},
		{"prompt", func(s *AgentSpec) { s.SystemPrompt = "prompt-2" }},
		{"permission", func(s *AgentSpec) { s.PermissionMode = "danger-full-access" }},
		{"timeout", func(s *AgentSpec) { s.TurnTimeoutMs = 90000 }},
	}
	cur := reset
	for _, tc := range changes {
		next := cur
		// Clone the env map before mutating so we never alter the previous spec.
		next.Env = make(map[string]string, len(cur.Env))
		for k, v := range cur.Env {
			next.Env[k] = v
		}
		tc.mutate(&next)
		before, _, _ := factory.counts()
		old := m.agent(agentID)
		if err := m.Spawn(ctx, next); err != nil {
			t.Fatalf("%s change Spawn: %v", tc.name, err)
		}
		if m.agent(agentID) == old {
			t.Fatalf("%s change reused the old supervisor", tc.name)
		}
		if old.alive() {
			t.Fatalf("%s change left the old supervisor alive", tc.name)
		}
		after, _, active := factory.counts()
		if after != before+1 || active != 1 {
			t.Fatalf("%s change counts created=%d (want %d) active=%d (want 1)", tc.name, after, before+1, active)
		}
		cur = next
	}
	if err := m.Stop(ctx, agentID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestSpawnOmittedTokenIsReusedIdempotently(t *testing.T) {
	factory := newCountingDriverFactory()
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.DriverFactory = factory.newDriver
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const agentID = "ag-spawn-auto-token"
	spec := specFor("codex", agentID)
	spec.Env = nil // validateSpec generates a fresh token per call
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("first Spawn: %v", err)
	}
	first := m.agent(agentID)
	spec2 := specFor("codex", agentID)
	spec2.Env = nil
	if err := m.Spawn(ctx, spec2); err != nil {
		t.Fatalf("second Spawn: %v", err)
	}
	if m.agent(agentID) != first {
		t.Fatalf("omitted token caused a restart instead of reusing the supervisor")
	}
	if created, _, _ := factory.counts(); created != 1 {
		t.Fatalf("created drivers = %d, want 1", created)
	}
	if err := m.Stop(ctx, agentID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestSpawnStopRaceDoesNotRevive(t *testing.T) {
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const agentID = "ag-spawn-stop-race"
	// Preinstall a dead supervisor (ended run loop) so Spawn takes the
	// replace path and stops at the test hook before registering a new one.
	old := newSupervisor(m, specFor("fake", agentID))
	old.mu.Lock()
	old.started = true
	old.state = StateStopped
	old.stopping = true
	old.mu.Unlock()
	old.markEnded()
	m.mu.Lock()
	m.agents[agentID] = old
	m.mu.Unlock()

	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	oldHook := spawnCheckHook
	spawnCheckHook = func(id string) {
		if id != agentID {
			return
		}
		once.Do(func() {
			close(entered)
			<-release
		})
	}
	t.Cleanup(func() { spawnCheckHook = oldHook })

	done := make(chan error, 1)
	go func() {
		done <- m.Spawn(ctx, specFor("fake", agentID))
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatalf("Spawn did not reach the check hook")
	}
	if err := m.Stop(ctx, agentID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	close(release)
	err := <-done
	if err == nil {
		t.Fatalf("Spawn succeeded although Stop raced with it")
	}
	if !IsCode(err, CodeStopped) {
		t.Fatalf("Spawn error = %v, want %s", err, CodeStopped)
	}
	sup := m.agent(agentID)
	if sup != old {
		if sup != nil && sup.alive() {
			t.Fatalf("Stop race revived a new alive supervisor")
		}
	}
}

func TestManagerCloseConcurrentSpawnNoLeak(t *testing.T) {
	for iter := 0; iter < 10; iter++ {
		m := newTestManager(t, nil)
		var wg sync.WaitGroup
		start := make(chan struct{})
		ids := []string{"ag-close-a", "ag-close-b"}
		for i := 0; i < 8; i++ {
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				<-start
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				err := m.Spawn(ctx, specFor("fake", id))
				if err != nil && !IsCode(err, CodeStopped) {
					t.Errorf("iteration %d Spawn(%s): %v", iter, id, err)
				}
			}(ids[i%len(ids)])
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_ = m.Close()
		}()
		close(start)
		wg.Wait()
		m.mu.Lock()
		agents := make([]*agentSupervisor, 0, len(m.agents))
		for _, sup := range m.agents {
			agents = append(agents, sup)
		}
		m.mu.Unlock()
		for _, sup := range agents {
			if sup.alive() {
				t.Fatalf("iteration %d: supervisor %s still alive after Close", iter, sup.spec.AgentID)
			}
		}
	}
}

func withSpawnCheckDelay(t *testing.T, delay time.Duration) {
	t.Helper()
	old := spawnCheckHook
	spawnCheckHook = func(string) { time.Sleep(delay) }
	t.Cleanup(func() { spawnCheckHook = old })
}
