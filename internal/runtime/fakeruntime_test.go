package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

// ----- pure echo-detection tests -----

const fakeTestEnvelope = "[agent-groups delivery]\nroom: room-1 latest_seq=1 unread=1\n#1 [text] leader-a: 请开始任务\nnote: 回复必须用 room_say；知会/审批卡也用 room_say；无需回复调用 no_reply。\n"

func TestFakeReplyEchoDetectionDefaultTemplate(t *testing.T) {
	t.Setenv("AG_FAKE_REPLY_TEMPLATE", "")
	template := fakeReplyTemplate()

	// First delivery (boss or leader → agent) is never an echo: it has one marker.
	if fakeReplyIsEcho(fakeTestEnvelope, template) {
		t.Fatalf("initial delivery misclassified as echo; F3 leader→niuma message must still trigger a reply")
	}
	reply := fakeReplyTextFor(template, fakeTestEnvelope)
	if !strings.HasPrefix(reply, "收到: [agent-groups delivery]") {
		t.Fatalf("default reply = %q", reply[:min(len(reply), 80)])
	}
	// Second-level delivery embeds the fake reply → two markers → echo.
	nested := "[agent-groups delivery]\nroom: room-1 latest_seq=2 unread=1\n#2 [text] cos-x: " + reply + "\nnote: 回复必须用 room_say；知会/审批卡也用 room_say；无需回复调用 no_reply。\n"
	if !fakeReplyIsEcho(nested, template) {
		t.Fatalf("delivery containing a fake reply was not detected as echo")
	}
	// An ordinary boss message (only the outer envelope header carries the
	// marker) is not an echo.
	ordinary := "[agent-groups delivery]\nroom: room-1 latest_seq=3 unread=1\n#3 [text] boss: 请把 delivery 格式写进文档\nnote: 回复必须用 room_say；无需回复调用 no_reply。\n"
	if fakeReplyIsEcho(ordinary, template) {
		t.Fatalf("ordinary single-marker text misclassified as echo")
	}
	// Mixed coalesced delivery: a NEW boss message plus another agent's fake
	// reply in the same batch still contains a genuine message → NOT echo
	// (M7-04 cold recall: boss mentions cos from the boss room while a
	// leader reply is coalesced into the same delivery).
	mixed := "[agent-groups delivery]\nroom: room-1 latest_seq=2 unread=2\n#1 [text] boss: 请 CoS 处理一下\n#2 [text] leader-a: " + reply + "\nnote: 回复必须用 room_say；无需回复调用 no_reply。\n"
	if fakeReplyIsEcho(mixed, template) {
		t.Fatalf("mixed batch (new boss message + old fake reply) misclassified as echo")
	}
	// Deep chain: the only top-level message is itself a nested fake reply → echo.
	deep := "[agent-groups delivery]\nroom: room-1 latest_seq=3 unread=1\n#3 [text] leader-b: 收到: " + nested
	if !fakeReplyIsEcho(deep, template) {
		t.Fatalf("deep nested reply chain not detected as echo")
	}
	// Two agent-authored replies only (no boss/system message) are all echo.
	twoReplies := "[agent-groups delivery]\nroom: room-1 latest_seq=3 unread=2\n#2 [text] leader-a: " + reply + "\n#3 [text] cos-x: " + reply
	if !fakeReplyIsEcho(twoReplies, template) {
		t.Fatalf("agent-only reply-only batch not detected as echo")
	}
}

func TestFakeReplyEchoDetectionCustomTemplates(t *testing.T) {
	// Custom template that includes {text}: nested-envelope count detects echoes
	// independently of the wording.
	withText := "ACK {text}"
	if fakeReplyIsEcho(fakeTestEnvelope, withText) {
		t.Fatalf("initial delivery misclassified with {text} template")
	}
	reply := fakeReplyTextFor(withText, fakeTestEnvelope)
	nested := "[agent-groups delivery]\nroom: room-1 latest_seq=2 unread=1\n#2 [text] leader-b: " + reply + "\n"
	if !fakeReplyIsEcho(nested, withText) {
		t.Fatalf("nested envelope not detected with custom {text} template")
	}
	if fakeReplyIsEcho("[agent-groups delivery]\n#1 [text] boss: ACK please do this\n", withText) {
		t.Fatalf("ordinary text misclassified with custom {text} template")
	}
	mixedText := "[agent-groups delivery]\nroom: room-1 latest_seq=2 unread=2\n#1 [text] boss: 新任务\n#2 [text] leader-b: " + reply + "\n"
	if fakeReplyIsEcho(mixedText, withText) {
		t.Fatalf("mixed batch misclassified as echo with custom {text} template")
	}

	// Constant template (no {text}): reply is a fixed string. An agent-authored
	// message equal to it is an echo; the same text from boss/system is not.
	constant := "已读"
	if fakeReplyIsEcho(fakeTestEnvelope, constant) {
		t.Fatalf("initial delivery misclassified with constant template")
	}
	agentEcho := "[agent-groups delivery]\nroom: room-1 latest_seq=2 unread=1\n#2 [text] cos-x: 已读\n"
	if !fakeReplyIsEcho(agentEcho, constant) {
		t.Fatalf("agent constant-template reply not detected as echo")
	}
	// Constant template + mixed batch: new boss message alongside an old agent
	// reply equal to the template → not echo.
	mixedConstant := "[agent-groups delivery]\nroom: room-1 latest_seq=2 unread=2\n#1 [text] boss: 请处理\n#2 [text] cos-x: 已读\n"
	if fakeReplyIsEcho(mixedConstant, constant) {
		t.Fatalf("mixed batch misclassified as echo with constant template")
	}
	bossText := "[agent-groups delivery]\nroom: room-1 latest_seq=2 unread=1\n#2 [text] boss: 已读\n"
	if fakeReplyIsEcho(bossText, constant) {
		t.Fatalf("boss message equal to constant template misclassified as echo")
	}
	systemText := "[agent-groups delivery]\nroom: room-1 latest_seq=2 unread=1\n#2 [text] system: 已读\n"
	if fakeReplyIsEcho(systemText, constant) {
		t.Fatalf("system message equal to constant template misclassified as echo")
	}
	// A longer agent message that merely starts with the constant is not an echo
	// (exact body comparison only).
	longAgent := "[agent-groups delivery]\nroom: room-1 latest_seq=2 unread=1\n#2 [text] leader-a: 已读，请继续\n"
	if fakeReplyIsEcho(longAgent, constant) {
		t.Fatalf("long normal agent message misclassified as echo with constant template")
	}
}

func TestFakeReplyTemplateEnvOverride(t *testing.T) {
	t.Setenv("AG_FAKE_REPLY_TEMPLATE", "")
	if got := fakeReplyTemplate(); got != defaultFakeReplyTemplate {
		t.Fatalf("default template = %q", got)
	}
	t.Setenv("AG_FAKE_REPLY_TEMPLATE", "OK: {text}")
	if got := fakeReplyTemplate(); got != "OK: {text}" {
		t.Fatalf("env template = %q", got)
	}
	if got := fakeReplyTextFor(fakeReplyTemplate(), "hello"); got != "OK: hello" {
		t.Fatalf("rendered template = %q", got)
	}
}

// ----- manager integration: one reply per delivery, no echo loop -----

type fakeMCPRecorder struct {
	mu          sync.Mutex
	says        []string
	roomSayArgs []map[string]any
	// spillWhoami makes the whoami tool return the hub's 1KB spill payload
	// ({truncated,tmpDir,file,hint,tool}) with no roomId, like a cos with
	// many rooms does in the E2E suite.
	spillWhoami bool
}

func (r *fakeMCPRecorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.says))
	copy(out, r.says)
	return out
}

// roomSays returns a copy of the room_say arguments maps (for roomId assertions).
func (r *fakeMCPRecorder) roomSays() []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]map[string]any, 0, len(r.roomSayArgs))
	for _, args := range r.roomSayArgs {
		cp := make(map[string]any, len(args))
		for k, v := range args {
			cp[k] = v
		}
		out = append(out, cp)
	}
	return out
}

func (r *fakeMCPRecorder) handler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var call struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if err := json.NewDecoder(req.Body).Decode(&call); err != nil {
			t.Errorf("decode mcp request: %v", err)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var result any = map[string]any{}
		switch call.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}}
		case "tools/call":
			text := "{}"
			switch call.Params.Name {
			case "whoami":
				if r.spillWhoami {
					text = `{"ok":true,"data":{"truncated":true,"bytes":1272,"tmpDir":"/hub/tmp/cos/.agent-groups/tmp/whoami-1","file":"output.txt","tool":"whoami","hint":"结果超过内联上限（1KB/100 行）"}}`
				} else {
					text = `{"ok":true,"data":{"currentRoomId":"room-1","currentRoom":{"id":"room-1","kind":"leader","title":"L"}}}`
				}
			case "room_say":
				r.mu.Lock()
				if content, ok := call.Params.Arguments["content"].([]any); ok && len(content) > 0 {
					if body, _ := content[0].(string); body != "" {
						r.says = append(r.says, body)
					}
				}
				argCopy := make(map[string]any, len(call.Params.Arguments))
				for k, v := range call.Params.Arguments {
					argCopy[k] = v
				}
				r.roomSayArgs = append(r.roomSayArgs, argCopy)
				r.mu.Unlock()
			}
			result = map[string]any{
				"content": []map[string]any{{"type": "text", "text": text}},
				"isError": false,
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": call.ID, "result": result})
	})
}

func fakeEnvelopeCount(events []Event, agentID string, typ EventType) int {
	n := 0
	for _, ev := range events {
		if ev.AgentID == agentID && ev.Type == typ {
			n++
		}
	}
	return n
}

// TestFakeRuntimeEchoGuardStopsAutoReplyLoop drives the fake runtime through
// the manager talking to a recording MCP endpoint: the first (leader→agent)
// delivery gets one room_say reply, while a delivery that already contains that
// fake reply produces no further room_say — yet the turn still completes with
// turn.started / turn.finished and returns the applied mode.
func TestFakeRuntimeEchoGuardStopsAutoReplyLoop(t *testing.T) {
	t.Setenv("AG_FAKE_REPLY_TEMPLATE", "")
	rec := &fakeMCPRecorder{}
	srv := httptest.NewServer(rec.handler(t))
	defer srv.Close()

	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	spec := specFor("fake", "ag-fake1")
	spec.MCPURL = srv.URL
	spec.Env["AG_FAKE_ROOM_ID"] = "room-1"
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 3*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-fake1" })

	// F3-style first message from a leader → niuma must still reply.
	applied, err := m.Send(ctx, "ag-fake1", fakeTestEnvelope, ModeFollowup)
	if err != nil {
		t.Fatalf("Send first delivery: %v", err)
	}
	if applied != ModeFollowup {
		t.Fatalf("applied = %q, want followup", applied)
	}
	says := rec.snapshot()
	if len(says) != 1 {
		t.Fatalf("first delivery room_say count = %d, want 1", len(says))
	}
	if !strings.HasPrefix(says[0], "收到: [agent-groups delivery]") {
		t.Fatalf("first reply = %q", says[0])
	}
	if args := rec.roomSays(); len(args) != 1 || args[0]["roomId"] != "room-1" {
		t.Fatalf("AG_FAKE_ROOM_ID should be forwarded as roomId: %+v", args)
	}

	// Next delivery already contains the fake reply (as another fake agent in
	// the same room would produce): must NOT produce a second room_say.
	nested := "[agent-groups delivery]\nroom: room-1 latest_seq=2 unread=1\n#2 [text] cos-x: " + says[0] + "\nnote: 回复必须用 room_say；无需回复调用 no_reply。\n"
	applied, err = m.Send(ctx, "ag-fake1", nested, ModeFollowup)
	if err != nil {
		t.Fatalf("Send echo delivery: %v", err)
	}
	if applied != ModeFollowup {
		t.Fatalf("echo delivery applied = %q, want followup", applied)
	}
	if got := rec.snapshot(); len(got) != 1 {
		t.Fatalf("echo delivery triggered another room_say (count=%d): %q", len(got), got)
	}

	// The echo turn still completed normally: two started + two finished events.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		evs := sink.all()
		if fakeEnvelopeCount(evs, "ag-fake1", EventTurnStarted) >= 2 && fakeEnvelopeCount(evs, "ag-fake1", EventTurnFinished) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	evs := sink.all()
	if got := fakeEnvelopeCount(evs, "ag-fake1", EventTurnStarted); got != 2 {
		t.Fatalf("turn.started events = %d, want 2", got)
	}
	if got := fakeEnvelopeCount(evs, "ag-fake1", EventTurnFinished); got != 2 {
		t.Fatalf("turn.finished events = %d, want 2", got)
	}
	for _, ev := range evs {
		if ev.AgentID == "ag-fake1" && ev.Type == EventTurnFinished && ev.Status != "" && ev.Status != "completed" {
			t.Fatalf("turn.finished status = %q, want completed", ev.Status)
		}
	}

	// M7-04 cold-recall edge: a new boss message arrives in the SAME coalesced
	// delivery as another agent's old fake reply. The batch is not all-echo, so
	// the agent must still reply to the new boss message.
	mixed := "[agent-groups delivery]\nroom: room-1 latest_seq=3 unread=2\n#2 [text] boss: 请 CoS 跟进一下\n#3 [text] leader-a: " + says[0] + "\nnote: 回复必须用 room_say；无需回复调用 no_reply。\n"
	if _, err := m.Send(ctx, "ag-fake1", mixed, ModeFollowup); err != nil {
		t.Fatalf("Send mixed batch: %v", err)
	}
	if got := rec.snapshot(); len(got) != 2 {
		t.Fatalf("mixed batch (new boss message + old fake reply) did not reply: count=%d", len(got))
	}

	// Another ordinary message after the echo still gets a reply (guard is
	// content-based, not a permanent mute).
	next := "[agent-groups delivery]\nroom: room-1 latest_seq=4 unread=1\n#4 [text] boss: 继续推进\n"
	if _, err := m.Send(ctx, "ag-fake1", next, ModeFollowup); err != nil {
		t.Fatalf("Send normal follow-up: %v", err)
	}
	if got := rec.snapshot(); len(got) != 3 {
		t.Fatalf("ordinary follow-up room_say count = %d, want 3", len(got))
	}
	if !strings.Contains(rec.snapshot()[1], "请 CoS 跟进一下") {
		t.Fatalf("mixed-batch reply did not answer the new boss message: %q", rec.snapshot()[1])
	}
}

// TestFakeRuntimeConstantTemplateEchoGuard: with a constant (non-{text})
// template the reply text is fixed; an agent-authored echo of it is skipped,
// while a boss-authored message carrying the same text is still answered.
func TestFakeRuntimeConstantTemplateEchoGuard(t *testing.T) {
	t.Setenv("AG_FAKE_REPLY_TEMPLATE", "已读")
	rec := &fakeMCPRecorder{}
	srv := httptest.NewServer(rec.handler(t))
	defer srv.Close()

	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	spec := specFor("fake", "ag-fake2")
	spec.MCPURL = srv.URL
	spec.Env["AG_FAKE_ROOM_ID"] = "room-1"
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink := newEventSink(m)
	sink.waitFor(t, 3*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-fake2" })

	if _, err := m.Send(ctx, "ag-fake2", fakeTestEnvelope, ModeFollowup); err != nil {
		t.Fatalf("Send first: %v", err)
	}
	if got := rec.snapshot(); len(got) != 1 || got[0] != "已读" {
		t.Fatalf("constant-template first reply = %q, want [已读]", got)
	}
	// Agent-authored echo of the constant template → no reply.
	echo := "[agent-groups delivery]\nroom: room-1 latest_seq=2 unread=1\n#2 [text] leader-a: 已读\n"
	if _, err := m.Send(ctx, "ag-fake2", echo, ModeFollowup); err != nil {
		t.Fatalf("Send agent echo: %v", err)
	}
	if got := rec.snapshot(); len(got) != 1 {
		t.Fatalf("constant-template agent echo triggered a reply: %q", got)
	}
	// Boss writing the same text is ordinary input, not an echo.
	bossText := "[agent-groups delivery]\nroom: room-1 latest_seq=3 unread=1\n#3 [text] boss: 已读\n"
	if _, err := m.Send(ctx, "ag-fake2", bossText, ModeFollowup); err != nil {
		t.Fatalf("Send boss text: %v", err)
	}
	if got := rec.snapshot(); len(got) != 2 {
		t.Fatalf("boss ordinary text equal to constant template was swallowed: %q", got)
	}
}

// ----- whoami spill (MCP 1KB inline cap) fallback -----

func TestFakeWhoamiRoomIDExtraction(t *testing.T) {
	cases := []struct {
		name string
		in   map[string]any
		want string
	}{
		{"hub-wrapped currentRoomId", map[string]any{"ok": true, "data": map[string]any{"currentRoomId": "room-9", "rooms": []any{}}}, "room-9"},
		{"currentRoom nested id", map[string]any{"ok": true, "data": map[string]any{"currentRoom": map[string]any{"id": "room-7", "kind": "leader"}}}, "room-7"},
		{"legacy top-level roomId", map[string]any{"roomId": "room-3"}, "room-3"},
		{"spilled truncated result", map[string]any{"ok": true, "data": map[string]any{
			"truncated": true, "bytes": float64(1272), "tmpDir": "/hub/tmp/whoami-1",
			"file": "output.txt", "tool": "whoami", "hint": "结果超过内联上限（1KB/100 行）",
		}}, ""},
		{"nil", nil, ""},
	}
	for _, tc := range cases {
		if got := fakeWhoamiRoomID(tc.in); got != tc.want {
			t.Fatalf("%s: fakeWhoamiRoomID = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// TestFakeRuntimeWhoamiSpilledStillReplies reproduces M7-01/02: the cos's
// whoami result exceeds the 1KB MCP inline cap and is spilled to tmp metadata
// ({truncated,tmpDir,...}, no roomId). The fake runtime must NOT give up with
// "no room id discovered": it calls room_say with roomId omitted, so the hub
// resolves the caller's current site (= the delivered room).
func TestFakeRuntimeWhoamiSpilledStillReplies(t *testing.T) {
	t.Setenv("AG_FAKE_REPLY_TEMPLATE", "")
	rec := &fakeMCPRecorder{spillWhoami: true}
	srv := httptest.NewServer(rec.handler(t))
	defer srv.Close()

	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	spec := specFor("fake", "ag-fake-spill")
	spec.MCPURL = srv.URL
	// Intentionally no AG_FAKE_ROOM_ID: the whoami path is exercised.
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 3*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-fake-spill" })

	if _, err := m.Send(ctx, "ag-fake-spill", fakeTestEnvelope, ModeFollowup); err != nil {
		t.Fatalf("Send with spilled whoami: %v", err)
	}
	says := rec.snapshot()
	if len(says) != 1 {
		t.Fatalf("spilled whoami: room_say count = %d, want 1 (fake must still reply)", len(says))
	}
	if !strings.HasPrefix(says[0], "收到: [agent-groups delivery]") {
		t.Fatalf("spilled whoami reply text = %q", says[0])
	}
	args := rec.roomSays()
	if len(args) != 1 {
		t.Fatalf("room_say args count = %d", len(args))
	}
	if _, has := args[0]["roomId"]; has {
		t.Fatalf("spilled whoami should omit roomId so hub resolves current site, got args %+v", args[0])
	}
	content, _ := args[0]["content"].([]any)
	var body string
	if len(content) > 0 {
		body, _ = content[0].(string)
	}
	if !strings.HasPrefix(body, "收到: ") {
		t.Fatalf("room_say content = %v", args[0]["content"])
	}
	// Turn still completes normally.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if fakeEnvelopeCount(sink.all(), "ag-fake-spill", EventTurnFinished) >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := fakeEnvelopeCount(sink.all(), "ag-fake-spill", EventTurnFinished); got < 1 {
		t.Fatalf("turn.finished events = %d, want >=1", got)
	}
}

// TestFakeRuntimeWhoamiRoomIDUsedWhenAvailable: when whoami is NOT spilled and
// carries the current room (currentRoomId / currentRoom.id), the fake runtime
// keeps forwarding that explicit roomId to room_say (normal path not regressed).
func TestFakeRuntimeWhoamiRoomIDUsedWhenAvailable(t *testing.T) {
	t.Setenv("AG_FAKE_REPLY_TEMPLATE", "")
	rec := &fakeMCPRecorder{}
	srv := httptest.NewServer(rec.handler(t))
	defer srv.Close()

	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	spec := specFor("fake", "ag-fake-whoami")
	spec.MCPURL = srv.URL
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 3*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-fake-whoami" })

	if _, err := m.Send(ctx, "ag-fake-whoami", fakeTestEnvelope, ModeFollowup); err != nil {
		t.Fatalf("Send: %v", err)
	}
	args := rec.roomSays()
	if len(args) != 1 {
		t.Fatalf("room_say args count = %d, want 1", len(args))
	}
	if args[0]["roomId"] != "room-1" {
		t.Fatalf("normal whoami roomId = %v, want room-1 (args=%+v)", args[0]["roomId"], args[0])
	}
}

// Threaded delivery lines (rendered as `#15 ag_x 在 #12「…」的 thread 里：…`)
// must parse alongside main lines so fake echo detection sees them as
// top-level messages and preserves their bodies.
func TestFakeEnvelopeMessagesIncludesThreadLines(t *testing.T) {
	env := "[agent-groups delivery]\n" +
		"room: room-1 latest_seq=16 unread=3\n" +
		"#12 [text] leader-a: root\n" +
		"#15 ag_niuma 在 #12「Frame 写好了…」的 thread 里：好，改完了\n" +
		"#16 [text] boss: done\n" +
		"note: 回复必须用 room_say；无需回复调用 no_reply。\n"
	msgs := fakeEnvelopeMessages(env)
	if len(msgs) != 3 {
		t.Fatalf("threaded envelope parsed %d messages, want 3: %+v", len(msgs), msgs)
	}
	if msgs[0].seq != 12 || msgs[0].author != "leader-a" || msgs[0].body != "root" {
		t.Fatalf("main message = %+v", msgs[0])
	}
	if msgs[1].seq != 15 || msgs[1].author != "ag_niuma" || msgs[1].body != "好，改完了" {
		t.Fatalf("thread message = %+v, want seq15 author ag_niuma body 好，改完了", msgs[1])
	}
	if msgs[2].seq != 16 || msgs[2].author != "boss" || !strings.HasPrefix(msgs[2].body, "done") {
		t.Fatalf("trailing main message = %+v", msgs[2])
	}

	// A thread line body may span lines until the next top-level header.
	cont := "[agent-groups delivery]\nroom: room-1 latest_seq=15 unread=1\n" +
		"#15 ag_niuma 在 #12「root」的 thread 里：first line\nsecond line\n"
	ms := fakeEnvelopeMessages(cont)
	if len(ms) != 1 || ms[0].seq != 15 || ms[0].author != "ag_niuma" || strings.TrimRight(ms[0].body, "\n") != "first line\nsecond line" {
		t.Fatalf("thread continuation parsed = %+v", ms)
	}

	// Echo detection applies to thread lines too: a nested delivery marker in
	// the body makes it an echo, while an ordinary thread reply is not.
	replyLine := "#15 ag_niuma 在 #12「root」的 thread 里：收到: [agent-groups delivery]\nroom: nested\n"
	if !fakeReplyIsEcho("[agent-groups delivery]\nroom: room-1 latest_seq=15 unread=1\n"+replyLine, "收到: {text}") {
		t.Fatalf("thread reply containing a nested delivery marker was not detected as echo")
	}
	ordinaryThread := "#15 ag_niuma 在 #12「root」的 thread 里：好，改完了\n"
	if fakeReplyIsEcho("[agent-groups delivery]\nroom: room-1 latest_seq=15 unread=1\n"+ordinaryThread, "收到: {text}") {
		t.Fatalf("ordinary thread reply misclassified as echo")
	}
}

// ----- long-delivery bounded echo reply (#131) -----

func TestTruncateFakeReplyRuneSafeAndBounded(t *testing.T) {
	// A reply far past the bound is cut on a rune boundary, keeps its front and
	// is marked as truncated.
	long := "收到: " + strings.Repeat("中", 6000)
	got := truncateFakeReply(long, fakeReplyMaxBytes)
	if len(got) > fakeReplyMaxBytes {
		t.Fatalf("len = %d, want <= %d", len(got), fakeReplyMaxBytes)
	}
	if !utf8.ValidString(got) {
		t.Fatalf("truncated reply is not valid UTF-8")
	}
	if !strings.HasPrefix(got, "收到: ") {
		t.Fatalf("truncated reply lost its prefix: %q", got[:min(len(got), 40)])
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("truncated reply missing ellipsis tail")
	}
	// A reply already within the bound is untouched.
	if got := truncateFakeReply("收到: hi", fakeReplyMaxBytes); got != "收到: hi" {
		t.Fatalf("short reply changed: %q", got)
	}
	// ASCII + multi-byte mix: the cut must still land on a rune boundary.
	mixed := "收到: " + strings.Repeat("a", 100) + strings.Repeat("中", 6000)
	got = truncateFakeReply(mixed, fakeReplyMaxBytes)
	if len(got) > fakeReplyMaxBytes || !utf8.ValidString(got) {
		t.Fatalf("mixed truncate len=%d valid=%v", len(got), utf8.ValidString(got))
	}
}

// TestFakeRuntimeLongDeliveryEchoReplyBounded guards the #131 F8 regression:
// an instruction-refresh delivery can push the envelope past the Hub's message
// text limit; the fake echo reply must be bounded so the room_say still
// succeeds and stays an echo for the loop guard.
func TestFakeRuntimeLongDeliveryEchoReplyBounded(t *testing.T) {
	t.Setenv("AG_FAKE_REPLY_TEMPLATE", "")
	rec := &fakeMCPRecorder{}
	srv := httptest.NewServer(rec.handler(t))
	defer srv.Close()

	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	spec := specFor("fake", "ag-fake1")
	spec.MCPURL = srv.URL
	spec.Env["AG_FAKE_ROOM_ID"] = "room-1"
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 3*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-fake1" })

	// Delivery with a large instruction-refresh block (like F8 after #122).
	refresh := "## instruction refresh\n" +
		strings.Repeat("instruction line — 保持精简 ", 800) +
		"\nEND-OF-REFRESH-SENTINEL\n"
	longDelivery := "[agent-groups delivery]\nroom: room-1 latest_seq=1 unread=1\n#1 [text] boss: 请继续\n" +
		refresh + "note: 回复必须用 room_say；无需回复调用 no_reply。\n"
	if len(longDelivery) <= fakeReplyMaxBytes {
		t.Fatalf("fixture delivery len = %d, want > %d", len(longDelivery), fakeReplyMaxBytes)
	}

	if _, err := m.Send(ctx, "ag-fake1", longDelivery, ModeFollowup); err != nil {
		t.Fatalf("Send long delivery: %v", err)
	}
	says := rec.snapshot()
	if len(says) != 1 {
		t.Fatalf("long delivery room_say count = %d, want 1", len(says))
	}
	reply := says[0]
	if len(reply) > fakeReplyMaxBytes || len(reply) > 16384 {
		t.Fatalf("reply len = %d, want <= %d (and <= rooms.MaxTextBytes 16384)", len(reply), fakeReplyMaxBytes)
	}
	if !utf8.ValidString(reply) {
		t.Fatalf("reply is not valid UTF-8")
	}
	if !strings.HasPrefix(reply, "收到: "+fakeDeliveryMarker) {
		t.Fatalf("reply lost the template prefix + delivery marker: %q", reply[:min(len(reply), 60)])
	}
	if !strings.HasSuffix(reply, "…") {
		t.Fatalf("reply was not marked as truncated")
	}
	if strings.Contains(reply, "END-OF-REFRESH-SENTINEL") {
		t.Fatalf("reply kept the instruction-refresh tail instead of dropping it")
	}
	// The bounded reply still reads as an echo to the loop guard.
	next := "[agent-groups delivery]\nroom: room-1 latest_seq=2 unread=1\n#2 [text] leader-a: " + reply + "\n"
	if !fakeReplyIsEcho(next, fakeReplyTemplate()) {
		t.Fatalf("bounded reply not detected as echo")
	}
}
