package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/boards"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/obs"
	"agent-groups/internal/runtime"
)

// wantToolCount is the production MCP tool surface per B1's contract:
// 52 - 4 (memory removed) + 6 (knowledge_*) + 2 (meeting tools)
// + 7 agent_* + 2 settings_* management tools = 65, plus issue_owner
// (ownership lifecycle: claim/transfer/release) + room_members
// + delivery_requeue (F2 dead-letter recovery) + platform_skills_resync (embedded platform-skill resync)
// + node_list (machine/runtime model discovery) = 71 (notice_read deleted);
// 6-T2 replaced the 9 legacy issue-board tools (board_read + block_* + page_*)
// with board_read + board_edit (-7) = 64; issue 5 adds playbook_read,
// playbook_update, issue_list and work_overview (+4) = 68;
// issue 7 adds page_router (+1) = 69; issue 9 removes 7 legacy meeting/acceptance tools (-7) = 62;
// hub_search adds read-only chat/doc search (+1) = 63;
// token_usage adds cumulative token usage query (+1) = 64;
// manager runtime controls add agent_restart/continue/reset_session (+3) and
// worker_start/restart/continue/reset_session/archive (+5) = 72;
// skill_reset restores an overridden builtin platform skill (+1) = 73;
// issue 60 adds image_upload (+1) = 74;
// #92 P2 adds request_withdraw (submitter withdraws a pending handback, +1) = 75.
// issue 73 adds issue_docs_list/add/remove (+3) = 78;
// task_search adds cross-issue task query (+1) = 79.
// #92 P2b adds pending_requests (CoS unified pending-requests query, +1) = 80.
// #92 P2c adds attention (unified attention query, +1) = 81.
// #99 adds metrics_query (CoS-only dashboard metrics tool, +1) = 82.
// #70 T3 adds watchdog_create/list/update/cancel (+4) = 84.
// issue 54 compact adds agent_compact/worker_compact/agent_request_compact (+3) = 89.
// #128 T2 adds lead_time (CoS-only read-only lead time metrics tool, +1) = 90.
// #148 T3 adds patrol_status/patrol_run_start/patrol_run_end (+3) = 93.
const wantToolCount = 93

// fakeRuntime implements runtime.Port for application-layer tests.
type fakeRuntime struct {
	mu             sync.Mutex
	spawns         map[string]runtime.AgentSpec
	sends          []fakeSend
	sendCalls      []fakeSend
	cancels        []string
	stops          []string
	events         chan runtime.Event
	attempts       map[string]int
	spawnCounts    map[string]int
	spawnErrs      map[string]error
	spawnHook      func(spec runtime.AgentSpec) error
	sendErr        error
	cancelErr      error
	stopErr        error
	stopHook       func(agentID string) error
	sendHook       func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.Mode, error, bool)
	sendResultHook func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error, bool)
	cancelHook     func(agentID string) error
	activeTurns    map[string]bool
	turnKnown      map[string]bool
	turnTokens     map[string]string
	turnCounter    int
}

type fakeSend struct {
	agentID   string
	text      string
	mode      runtime.Mode
	requestID string
	seq       int64
}

func newFakeRuntime() *fakeRuntime {
	return &fakeRuntime{spawns: map[string]runtime.AgentSpec{}, events: make(chan runtime.Event, 64), attempts: map[string]int{}, spawnCounts: map[string]int{}, spawnErrs: map[string]error{}, activeTurns: map[string]bool{}, turnKnown: map[string]bool{}, turnTokens: map[string]string{}}
}

func (f *fakeRuntime) setSendErr(err error) {
	f.mu.Lock()
	f.sendErr = err
	f.mu.Unlock()
}

func (f *fakeRuntime) setCancelErr(err error) {
	f.mu.Lock()
	f.cancelErr = err
	f.mu.Unlock()
}

// setStopErr makes Stop return err (nil clears it) so tests can exercise
// stop-failure semantics.
func (f *fakeRuntime) setStopErr(err error) {
	f.mu.Lock()
	f.stopErr = err
	f.mu.Unlock()
}

// setStopHook installs an optional hook invoked by Stop outside the fake lock.
func (f *fakeRuntime) setStopHook(hook func(agentID string) error) {
	f.mu.Lock()
	f.stopHook = hook
	f.mu.Unlock()
}

// setSendHook installs a test hook invoked before the default send behavior.
// A handled=true result is returned as-is (errors included); handled=false
// falls through to the default sendErr/recording behavior.
func (f *fakeRuntime) setSendHook(hook func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.Mode, error, bool)) {
	f.mu.Lock()
	f.sendHook = hook
	f.mu.Unlock()
}

func (f *fakeRuntime) setSendResultHook(hook func(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error, bool)) {
	f.mu.Lock()
	f.sendResultHook = hook
	f.mu.Unlock()
}

// setActiveTurn controls the fake runtime's additive active-turn report. known
// false removes the entry (unknown), preserving the DB-status fallback used by
// existing app tests.
func (f *fakeRuntime) setActiveTurn(agentID string, active, known bool) {
	f.mu.Lock()
	if known {
		if active && (!f.activeTurns[agentID] || f.turnTokens[agentID] == "") {
			f.turnCounter++
			f.turnTokens[agentID] = fmt.Sprintf("fake-turn-%d", f.turnCounter)
		}
		if !active {
			delete(f.turnTokens, agentID)
		}
		f.activeTurns[agentID] = active
		f.turnKnown[agentID] = true
	} else {
		delete(f.activeTurns, agentID)
		delete(f.turnKnown, agentID)
		delete(f.turnTokens, agentID)
	}
	f.mu.Unlock()
}

func (f *fakeRuntime) ActiveTurn(agentID string) (bool, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.turnKnown[agentID] {
		return false, false
	}
	return f.activeTurns[agentID], true
}

func (f *fakeRuntime) ActiveTurnInfo(agentID string) (bool, string, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.turnKnown[agentID] {
		return false, "", false
	}
	return f.activeTurns[agentID], f.turnTokens[agentID], true
}

// CancelTurn conditionally cancels only if expectedTurnID matches the fake
// runtime's current active turn token.
func (f *fakeRuntime) CancelTurn(ctx context.Context, agentID, expectedTurnID string) (bool, error) {
	f.mu.Lock()
	current := f.turnTokens[agentID]
	active := f.activeTurns[agentID]
	f.mu.Unlock()
	if !active || current == "" || current != expectedTurnID {
		return false, nil
	}
	if err := f.Cancel(ctx, agentID); err != nil {
		return false, err
	}
	f.mu.Lock()
	if f.turnTokens[agentID] == expectedTurnID {
		delete(f.turnTokens, agentID)
	}
	f.mu.Unlock()
	return true, nil
}

func (f *fakeRuntime) setCancelHook(hook func(agentID string) error) {
	f.mu.Lock()
	f.cancelHook = hook
	f.mu.Unlock()
}

func (f *fakeRuntime) cancelCountFor(agentID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, id := range f.cancels {
		if id == agentID {
			n++
		}
	}
	return n
}

func (f *fakeRuntime) spawnCountFor(agentID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.spawnCounts[agentID]
}

// setSpawnErr makes the next Spawn calls for agentID fail until cleared
// (nil clears). Used to exercise hot-reload failure handling.
func (f *fakeRuntime) setSpawnErr(agentID string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err == nil {
		delete(f.spawnErrs, agentID)
		return
	}
	f.spawnErrs[agentID] = err
}

// setSpawnHook installs an optional hook invoked at the start of every Spawn
// (outside the fake's lock) so tests can block or mutate state mid-spawn.
func (f *fakeRuntime) setSpawnHook(hook func(spec runtime.AgentSpec) error) {
	f.mu.Lock()
	f.spawnHook = hook
	f.mu.Unlock()
}

// spawnSpecFor returns the most recent AgentSpec recorded for agentID.
func (f *fakeRuntime) spawnSpecFor(agentID string) (runtime.AgentSpec, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	spec, ok := f.spawns[agentID]
	return spec, ok
}

func (f *fakeRuntime) attemptsFor(agentID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.attempts[agentID]
}

func (f *fakeRuntime) Spawn(_ context.Context, spec runtime.AgentSpec) error {
	f.mu.Lock()
	hook := f.spawnHook
	f.mu.Unlock()
	if hook != nil {
		if err := hook(spec); err != nil {
			return err
		}
	}
	f.mu.Lock()
	if err := f.spawnErrs[spec.AgentID]; err != nil {
		f.mu.Unlock()
		return err
	}
	f.spawns[spec.AgentID] = spec
	f.spawnCounts[spec.AgentID]++
	f.mu.Unlock()
	f.events <- runtime.Event{Type: runtime.EventReady, AgentID: spec.AgentID, Status: shared.AgentIdle}
	return nil
}

func (f *fakeRuntime) Send(ctx context.Context, agentID, text string, mode runtime.Mode) (runtime.Mode, error) {
	return f.sendWithMeta(agentID, text, mode, "", 0)
}

// SendWithRequestID and SendWithSeq let tests observe the delivery requestId
// (and seq) just like the real runtime.Manager / nodeBroker path does.
func (f *fakeRuntime) SendWithRequestID(_ context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error) {
	return f.sendWithMeta(agentID, text, mode, requestID, 0)
}

func (f *fakeRuntime) SendWithSeq(_ context.Context, agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.Mode, error) {
	return f.sendWithMeta(agentID, text, mode, requestID, seq)
}

func (f *fakeRuntime) SendWithRequestIDResult(_ context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.DeliveryResult, error) {
	return f.sendWithMetaResult(agentID, text, mode, requestID, 0)
}

func (f *fakeRuntime) SendWithSeqResult(_ context.Context, agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error) {
	return f.sendWithMetaResult(agentID, text, mode, requestID, seq)
}

func (f *fakeRuntime) sendWithMeta(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.Mode, error) {
	res, err := f.sendWithMetaResult(agentID, text, mode, requestID, seq)
	return res.Applied, err
}

func (f *fakeRuntime) sendWithMetaResult(agentID, text string, mode runtime.Mode, requestID string, seq int64) (runtime.DeliveryResult, error) {
	f.mu.Lock()
	f.attempts[agentID]++
	resultHook := f.sendResultHook
	hook := f.sendHook
	err := f.sendErr
	f.mu.Unlock()
	if resultHook != nil {
		if res, herr, handled := resultHook(agentID, text, mode, requestID, seq); handled {
			f.mu.Lock()
			f.sendCalls = append(f.sendCalls, fakeSend{agentID: agentID, text: text, mode: mode, requestID: requestID, seq: seq})
			f.mu.Unlock()
			if herr == nil && res.Applied == "" {
				res.Applied = mode
			}
			return res, herr
		}
	}
	if hook != nil {
		if applied, herr, handled := hook(agentID, text, mode, requestID, seq); handled {
			f.mu.Lock()
			f.sendCalls = append(f.sendCalls, fakeSend{agentID: agentID, text: text, mode: mode, requestID: requestID, seq: seq})
			f.mu.Unlock()
			if herr == nil && applied == "" {
				applied = mode
			}
			return runtime.DeliveryResult{Applied: applied}, herr
		}
	}
	f.mu.Lock()
	f.sendCalls = append(f.sendCalls, fakeSend{agentID: agentID, text: text, mode: mode, requestID: requestID, seq: seq})
	if err == nil {
		f.sends = append(f.sends, fakeSend{agentID: agentID, text: text, mode: mode, requestID: requestID, seq: seq})
	}
	f.mu.Unlock()
	if err != nil {
		return runtime.DeliveryResult{}, err
	}
	return runtime.DeliveryResult{Applied: mode}, nil
}

func (f *fakeRuntime) sendCallsFor(agentID string) []fakeSend {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]fakeSend, 0, len(f.sendCalls))
	for _, s := range f.sendCalls {
		if s.agentID == agentID {
			out = append(out, s)
		}
	}
	return out
}

func (f *fakeRuntime) Cancel(_ context.Context, agentID string) error {
	f.mu.Lock()
	f.cancels = append(f.cancels, agentID)
	hook := f.cancelHook
	err := f.cancelErr
	f.mu.Unlock()
	if hook != nil {
		return hook(agentID)
	}
	return err
}

func (f *fakeRuntime) Stop(_ context.Context, agentID string) error {
	f.mu.Lock()
	f.stops = append(f.stops, agentID)
	hook := f.stopHook
	err := f.stopErr
	f.mu.Unlock()
	if hook != nil {
		return hook(agentID)
	}
	return err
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
	t     *testing.T
	app   *App
	store *sqlite.Store
	db    *sqlite.DB
	rt    *fakeRuntime
	dir   string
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
	deps := Deps{
		Store:          store,
		Runtime:        rt,
		DataDir:        dir,
		Version:        "test",
		MCPURL:         "http://127.0.0.1:4517/mcp",
		DeliveryWindow: 80 * time.Millisecond,
		Knowledge:      files.NewKnowledgeWriter(dir),
		Boards:         boards.New(dir),
		MCPQPS:         10000, // keep unit tests above the production 10 QPS limit
		ObsEnabled:     true,
		TurnRecords:    true,
		Metrics:        true,
	}
	if mutate != nil {
		mutate(&deps)
	}
	if deps.Tracer == nil && deps.ObsEnabled {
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
	return &appEnv{t: t, app: a, store: store, db: db, rt: rt, dir: dir}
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

// callToolFull is callTool for callers that need the complete tool payload even
// when it exceeds the 1KB inline cap (the result is materialized to tmp and
// its JSON is loaded back here). Use callTool when asserting overflow metadata.
func (e *appEnv) callToolFull(agentID, tool string, args any) (any, *shared.Error) {
	e.t.Helper()
	data, toolErr := e.callTool(agentID, tool, args)
	if toolErr != nil {
		return nil, toolErr
	}
	if m, ok := data.(map[string]any); ok && m["truncated"] == true {
		if dir, _ := m["tmpDir"].(string); dir != "" {
			if raw, err := os.ReadFile(filepath.Join(dir, "output.txt")); err == nil {
				var full any
				if json.Unmarshal(raw, &full) == nil {
					return full, nil
				}
			}
		}
	}
	return data, nil
}

// projectCreateAsBoss executes the Boss HTTP project path shared with the app
// layer; tests that need a project but are not exercising the CoS tool use it.
func projectCreateAsBoss(t testing.TB, a *App, args map[string]any) (any, *shared.Error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal project_create args: %v", err)
	}
	var in ProjectCreateInput
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatalf("decode project_create args: %v", err)
	}
	p, perr := a.CreateProjectBy(context.Background(), shared.BossMemberID, in)
	if perr != nil {
		se, ok := shared.AsError(perr)
		if !ok {
			t.Fatalf("project_create returned non-domain error: %v", perr)
		}
		return nil, se
	}
	encoded, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("encode project: %v", err)
	}
	var out any
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("decode project: %v", err)
	}
	return out, nil
}

func projectUpdateAsBoss(t testing.TB, a *App, args map[string]any) (any, *shared.Error) {
	t.Helper()
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatalf("marshal project_update args: %v", err)
	}
	var in ProjectPatchInput
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatalf("decode project_update args: %v", err)
	}
	projectID, _ := args["projectId"].(string)
	p, perr := a.UpdateProjectBy(context.Background(), shared.BossMemberID, projectID, in)
	if perr != nil {
		se, ok := shared.AsError(perr)
		if !ok {
			t.Fatalf("project_update returned non-domain error: %v", perr)
		}
		return nil, se
	}
	encoded, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("encode project: %v", err)
	}
	var out any
	if err := json.Unmarshal(encoded, &out); err != nil {
		t.Fatalf("decode project: %v", err)
	}
	return out, nil
}

func (e *appEnv) createProjectAsBoss(t testing.TB, args map[string]any) (any, *shared.Error) {
	e.t.Helper()
	return projectCreateAsBoss(t, e.app, args)
}

func (e *appEnv) updateProjectAsBoss(t testing.TB, args map[string]any) (any, *shared.Error) {
	e.t.Helper()
	return projectUpdateAsBoss(t, e.app, args)
}

func (e *appEnv) bossText(roomID, text, clientRequestID string) (shared.Message, error) {
	return e.app.BossSendMessage(context.Background(), roomID, shared.BossMessageInput{
		Kind: shared.MessageText, Content: shared.TextContent(text), ClientRequestID: clientRequestID,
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

// seedCoS inserts the singleton cos agent + boss room, adds the
// cos to existing leader/meeting rooms and points the cos
// site at the boss room (Boss has no site). It mirrors what POST /api/v1/cos
// does (B2) so legacy app tests can exercise cos-aware behavior.
// issueCreateLegacy creates an issue for pre-T2 fixtures: leader calls used to
// create issues with themselves as owner, which T2 moved to CoS/Boss-only.
// Leader fixtures route through the shared Boss create path (owner defaults to
// that leader); CoS and Niuma calls keep using the real tool.
func (e *appEnv) issueCreateLegacy(actorID string, args map[string]any) (any, *shared.Error) {
	e.t.Helper()
	ag, found, err := e.store.GetAgent(context.Background(), actorID)
	if err != nil {
		e.t.Fatalf("get issue_create actor: %v", err)
	}
	if found && ag.Role == shared.RoleLeader {
		copied := make(map[string]any, len(args)+1)
		for k, v := range args {
			copied[k] = v
		}
		if _, ok := copied["ownerAgentId"]; !ok {
			copied["ownerAgentId"] = actorID
		}
		in, _ := json.Marshal(copied)
		var input IssueCreateInput
		if jerr := json.Unmarshal(in, &input); jerr != nil {
			e.t.Fatalf("marshal issue_create args: %v", jerr)
		}
		issue, cerr := e.app.CreateIssueBy(context.Background(), shared.BossMemberID, input)
		if cerr != nil {
			if se, ok := shared.AsError(cerr); ok {
				return nil, se
			}
			e.t.Fatalf("issue_create returned non-domain error: %v", cerr)
		}
		encoded, merr := json.Marshal(issue)
		if merr != nil {
			e.t.Fatalf("encode issue: %v", merr)
		}
		var out any
		if jerr := json.Unmarshal(encoded, &out); jerr != nil {
			e.t.Fatalf("decode issue: %v", jerr)
		}
		return out, nil
	}
	return e.callTool(actorID, "issue_create", args)
}

func (e *appEnv) seedCoS() (agentID, bossRoomID string) {
	e.t.Helper()
	ctx := context.Background()
	now := nowString()
	secID := "sec-" + id.New("a")[2:]
	sec := shared.Agent{ID: secID, Role: shared.RoleCoS, Name: "Old Humpy", Status: shared.AgentCreated, Runtime: shared.RuntimeDSH, CreatedAt: now, UpdatedAt: now}
	if err := e.store.CreateAgent(ctx, sec, `{"role":"cos","skills":["talk-to-leaders"]}`); err != nil {
		e.t.Fatalf("seed cos agent: %v", err)
	}
	bossRoomID = id.New("room")
	room := shared.Room{ID: bossRoomID, Kind: shared.RoomBoss, Title: "Old Humpy", Status: shared.RoomOpen, CreatedAt: now}
	members := []shared.RoomMember{
		{ID: id.New("mbr"), RoomID: bossRoomID, Role: shared.RoleBoss, DisplayName: "Boss", JoinedAt: now},
		{ID: id.New("mbr"), RoomID: bossRoomID, AgentID: secID, Role: shared.RoleCoS, DisplayName: sec.Name, JoinedAt: now},
	}
	if err := e.store.CreateRoom(ctx, room, members); err != nil {
		e.t.Fatalf("seed boss room: %v", err)
	}
	allRooms, err := e.store.ListRooms(ctx)
	if err != nil {
		e.t.Fatalf("list rooms: %v", err)
	}
	for _, r := range allRooms {
		if r.ID == bossRoomID {
			continue
		}
		if r.Kind == shared.RoomLeader {
			if _, found, err := e.store.GetRoomMemberByAgent(ctx, r.ID, secID); err == nil && !found {
				_ = e.store.AddRoomMember(ctx, shared.RoomMember{
					ID: id.New("mbr"), RoomID: r.ID, AgentID: secID, Role: shared.RoleCoS, DisplayName: sec.Name, JoinedAt: now,
				})
			}
		}
	}
	_ = e.store.SetSite(ctx, secID, bossRoomID, now)
	return secID, bossRoomID
}

func (e *appEnv) agent(agentID string) shared.Agent {
	e.t.Helper()
	agent, found, err := e.store.GetAgent(context.Background(), agentID)
	if err != nil || !found {
		e.t.Fatalf("get agent %s: found=%v err=%v", agentID, found, err)
	}
	return agent
}
