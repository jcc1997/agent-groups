package app

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/boards"
	"agent-groups/internal/infra/docker"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/infra/workspace"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/obs"
	"agent-groups/internal/runtime"
)

// fakeRuntime implements runtime.Port for application-layer tests.
type fakeRuntime struct {
	mu          sync.Mutex
	spawns      map[string]runtime.AgentSpec
	sends       []fakeSend
	stops       []string
	events      chan runtime.Event
	attempts    map[string]int
	spawnCounts map[string]int
	sendErr     error
}

type fakeSend struct {
	agentID string
	text    string
	mode    runtime.Mode
}

func newFakeRuntime() *fakeRuntime {
	return &fakeRuntime{spawns: map[string]runtime.AgentSpec{}, events: make(chan runtime.Event, 64), attempts: map[string]int{}, spawnCounts: map[string]int{}}
}

func (f *fakeRuntime) setSendErr(err error) {
	f.mu.Lock()
	f.sendErr = err
	f.mu.Unlock()
}

func (f *fakeRuntime) spawnCountFor(agentID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.spawnCounts[agentID]
}

func (f *fakeRuntime) attemptsFor(agentID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attempts[agentID]
}

func (f *fakeRuntime) Spawn(_ context.Context, spec runtime.AgentSpec) error {
	f.mu.Lock()
	f.spawns[spec.AgentID] = spec
	f.spawnCounts[spec.AgentID]++
	f.mu.Unlock()
	f.events <- runtime.Event{Type: runtime.EventReady, AgentID: spec.AgentID, Status: shared.AgentIdle}
	return nil
}

func (f *fakeRuntime) Send(_ context.Context, agentID, text string, mode runtime.Mode) (runtime.Mode, error) {
	f.mu.Lock()
	f.attempts[agentID]++
	err := f.sendErr
	if err == nil {
		f.sends = append(f.sends, fakeSend{agentID: agentID, text: text, mode: mode})
	}
	f.mu.Unlock()
	if err != nil {
		return "", err
	}
	return mode, nil
}

func (f *fakeRuntime) Cancel(context.Context, string) error { return nil }

func (f *fakeRuntime) Stop(_ context.Context, agentID string) error {
	f.mu.Lock()
	f.stops = append(f.stops, agentID)
	f.mu.Unlock()
	return nil
}

func (f *fakeRuntime) Events() <-chan runtime.Event { return f.events }

func (f *fakeRuntime) stopsFor(agentID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, id := range f.stops {
		if id == agentID {
			n++
		}
	}
	return n
}

func (f *fakeRuntime) sendsFor(agentID string) []fakeSend {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakeSend, 0, len(f.sends))
	for _, s := range f.sends {
		if s.agentID == agentID {
			out = append(out, s)
		}
	}
	return out
}

type appEnv struct {
	t      *testing.T
	app    *App
	store  *sqlite.Store
	db     *sqlite.DB
	rt     *fakeRuntime
	docker *docker.Fake
	dir    string
}

func newAppEnv(t *testing.T) *appEnv {
	t.Helper()
	return newAppEnvWindow(t, 80*time.Millisecond)
}

func newAppEnvWindow(t *testing.T, window time.Duration) *appEnv {
	t.Helper()
	return newAppEnvOpts(t, func(d *Deps) { d.DeliveryWindow = window })
}

// newAppEnvOpts builds a test env and lets the test tweak Deps (QPS/timeout...).
func newAppEnvOpts(t *testing.T, mutate func(*Deps)) *appEnv {
	t.Helper()
	dir := t.TempDir()
	if err := config.WriteDefault(filepath.Join(dir, "config.toml")); err != nil {
		t.Fatalf("write default config: %v", err)
	}
	db, err := sqlite.Open(filepath.Join(dir, "hub.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	store := db.NewStore()
	rt := newFakeRuntime()
	fakeDocker := docker.NewFake()
	deps := Deps{
		Store:          store,
		Runtime:        rt,
		DataDir:        dir,
		Version:        "test",
		MCPURL:         "http://127.0.0.1:4517/mcp",
		DeliveryWindow: 80 * time.Millisecond,
		Knowledge:      files.NewKnowledgeWriter(dir),
		Boards:         boards.New(dir),
		Docker:         fakeDocker,
		Workspace:      workspace.New(dir, nil),
		MCPQPS:         10000, // keep unit tests above the production 10 QPS limit
	}
	if mutate != nil {
		mutate(&deps)
	}
	if deps.Tracer == nil {
		if tracer, terr := obs.NewTracer(dir); terr == nil {
			deps.Tracer = tracer
		}
	}
	a := New(deps)
	ctx, cancel := context.WithCancel(context.Background())
	a.Start(ctx)
	t.Cleanup(func() {
		if deps.Tracer != nil {
			shutdown, c := context.WithTimeout(context.Background(), 2*time.Second)
			defer c()
			_ = deps.Tracer.Shutdown(shutdown)
		}
		cancel()
		shutdown, c := context.WithTimeout(context.Background(), 2*time.Second)
		defer c()
		a.Shutdown(shutdown)
	})
	return &appEnv{t: t, app: a, store: store, db: db, rt: rt, docker: fakeDocker, dir: dir}
}

func (e *appEnv) createLeader(name string) (agentID, token, roomID string) {
	e.t.Helper()
	result, err := e.app.CreateLeader(context.Background(), shared.CreateAgentInput{
		Name: name, Runtime: shared.RuntimeDSH, Model: "test-model", Provider: "test-provider",
	})
	if err != nil {
		e.t.Fatalf("create leader: %v", err)
	}
	return result.Agent.ID, result.Token, result.RoomID
}

// callTool executes an MCP tool handler directly.
func (e *appEnv) callTool(agentID, tool string, args any) (any, *shared.Error) {
	e.t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		e.t.Fatalf("marshal args: %v", err)
	}
	data, cerr := e.app.CallTool(context.Background(), agentID, tool, raw)
	if cerr != nil {
		sharedErr, ok := shared.AsError(cerr)
		if !ok {
			e.t.Fatalf("tool %s returned non-domain error: %v", tool, cerr)
		}
		return nil, sharedErr
	}
	// Normalize through JSON to assert on the wire shape, not Go values.
	encoded, err := json.Marshal(data)
	if err != nil {
		e.t.Fatalf("encode tool result: %v", err)
	}
	var normalized any
	if err := json.Unmarshal(encoded, &normalized); err != nil {
		e.t.Fatalf("decode tool result: %v", err)
	}
	return normalized, nil
}

func (e *appEnv) bossText(roomID, text, clientRequestID string) (shared.Message, error) {
	return e.app.BossSendMessage(context.Background(), roomID, shared.BossMessageInput{
		Kind: shared.MessageText, Text: text, ClientRequestID: clientRequestID,
	})
}

// waitCaughtUp waits until the agent's room cursor reached the room latest seq
// (delivery cursor advance happens after runtime.Send records the send).
func (e *appEnv) waitCaughtUp(agentID, roomID string) {
	e.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		latest, lerr := e.store.LatestSeq(context.Background(), roomID, "")
		cursor, cerr := e.store.CursorGet(context.Background(), agentID, rooms.RoomScope(roomID))
		if lerr == nil && cerr == nil && cursor >= latest {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	e.t.Fatalf("agent %s did not catch up room %s", agentID, roomID)
}

func (e *appEnv) waitSends(agentID string, n int) []fakeSend {
	e.t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if sends := e.rt.sendsFor(agentID); len(sends) >= n {
			return sends
		}
		time.Sleep(5 * time.Millisecond)
	}
	return e.rt.sendsFor(agentID)
}

func (e *appEnv) pendingTodos(leaderID string) []shared.Todo {
	e.t.Helper()
	list, err := e.app.ListTodos(context.Background(), shared.TodoPending, leaderID)
	if err != nil {
		e.t.Fatalf("list todos: %v", err)
	}
	return list
}

func (e *appEnv) agent(agentID string) shared.Agent {
	e.t.Helper()
	agent, found, err := e.store.GetAgent(context.Background(), agentID)
	if err != nil || !found {
		e.t.Fatalf("get agent %s: found=%v err=%v", agentID, found, err)
	}
	return agent
}
