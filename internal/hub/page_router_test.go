package hub

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/shared"
)

type hubSSEFrame struct {
	ID    string
	HasID bool
	Event string
	Data  string
	Lines []string
}

// hubReadRawFrame reads one complete SSE frame, keeping id:/event:/data: lines
// so tests can assert directed ui.navigate frames have no id line.
func hubReadRawFrame(br *bufio.Reader, timeout time.Duration) (*hubSSEFrame, error) {
	type readResult struct {
		frame *hubSSEFrame
		err   error
	}
	ch := make(chan readResult, 1)
	go func() {
		for {
			var lines []string
			for {
				line, err := br.ReadString('\n')
				if err != nil {
					ch <- readResult{err: err}
					return
				}
				line = strings.TrimRight(line, "\r\n")
				if line == "" {
					break
				}
				lines = append(lines, line)
			}
			if len(lines) == 0 {
				continue
			}
			f := &hubSSEFrame{Lines: lines}
			for _, line := range lines {
				switch {
				case strings.HasPrefix(line, "id:"):
					f.HasID = true
					f.ID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
				case strings.HasPrefix(line, "event:"):
					f.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
				case strings.HasPrefix(line, "data:"):
					v := strings.TrimPrefix(line, "data:")
					v = strings.TrimPrefix(v, " ")
					if f.Data == "" {
						f.Data = v
					} else {
						f.Data += "\n" + v
					}
				}
			}
			// Skip comments/heartbeats (: ping) that carry no frame fields.
			if f.Data == "" && f.Event == "" && !f.HasID {
				continue
			}
			ch <- readResult{frame: f}
			return
		}
	}()
	select {
	case r := <-ch:
		return r.frame, r.err
	case <-time.After(timeout):
		return nil, fmt.Errorf("timed out reading SSE frame")
	}
}

func hubMustReadRawFrame(t *testing.T, br *bufio.Reader, timeout time.Duration) *hubSSEFrame {
	t.Helper()
	f, err := hubReadRawFrame(br, timeout)
	if err != nil {
		t.Fatalf("read SSE frame: %v", err)
	}
	return f
}

func hubFrameDataMap(t *testing.T, f *hubSSEFrame) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(f.Data), &m); err != nil {
		t.Fatalf("decode SSE frame data %q: %v", f.Data, err)
	}
	return m
}

type hubNavigateFrame struct {
	CommandID string
	Action    string
	To        string
}

func hubParseNavigateFrame(f *hubSSEFrame) (hubNavigateFrame, error) {
	if f.Event != "message" {
		return hubNavigateFrame{}, fmt.Errorf("event = %q, want message", f.Event)
	}
	if f.HasID {
		return hubNavigateFrame{}, fmt.Errorf("ui.navigate frame must not carry id: line (lines=%q)", f.Lines)
	}
	var payload struct {
		Type string `json:"type"`
		Data struct {
			CommandID string `json:"commandId"`
			Action    string `json:"action"`
			To        string `json:"to"`
		} `json:"data"`
	}
	if err := json.Unmarshal([]byte(f.Data), &payload); err != nil {
		return hubNavigateFrame{}, fmt.Errorf("decode ui.navigate data: %w", err)
	}
	if payload.Type != "ui.navigate" {
		return hubNavigateFrame{}, fmt.Errorf("type = %q, want ui.navigate", payload.Type)
	}
	if payload.Data.CommandID == "" || payload.Data.To == "" {
		return hubNavigateFrame{}, fmt.Errorf("empty commandId/to: %+v", payload.Data)
	}
	if payload.Data.Action != app.PageActionPush && payload.Data.Action != app.PageActionReplace {
		return hubNavigateFrame{}, fmt.Errorf("action = %q", payload.Data.Action)
	}
	return hubNavigateFrame{CommandID: payload.Data.CommandID, Action: payload.Data.Action, To: payload.Data.To}, nil
}

func hubPostPageResultRaw(env *testEnv, commandID string, body map[string]any) (int, map[string]any, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequest(http.MethodPost, env.server.URL+"/api/v1/ui/commands/"+url.PathEscape(commandID)+"/result", bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+env.boss)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	respRaw, _ := io.ReadAll(resp.Body)
	var decoded map[string]any
	if len(respRaw) > 0 {
		if err := json.Unmarshal(respRaw, &decoded); err != nil {
			return resp.StatusCode, nil, fmt.Errorf("decode result response %q: %w", respRaw, err)
		}
	}
	return resp.StatusCode, decoded, nil
}

type hubResponderOut struct {
	frame  *hubSSEFrame
	nav    hubNavigateFrame
	status int
	body   map[string]any
	err    error
}

func hubRespondToNavigate(env *testEnv, br *bufio.Reader, viewID, resultStatus, resultURL string) <-chan hubResponderOut {
	out := make(chan hubResponderOut, 1)
	go func() {
		frame, err := hubReadRawFrame(br, 3*time.Second)
		if err != nil {
			out <- hubResponderOut{err: err}
			return
		}
		nav, err := hubParseNavigateFrame(frame)
		if err != nil {
			out <- hubResponderOut{frame: frame, err: err}
			return
		}
		status, body, err := hubPostPageResultRaw(env, nav.CommandID, map[string]any{
			"viewId": viewID, "status": resultStatus, "url": resultURL,
		})
		out <- hubResponderOut{frame: frame, nav: nav, status: status, body: body, err: err}
	}()
	return out
}

func hubCreateCoS(t *testing.T, env *testEnv) (id, token string) {
	t.Helper()
	status, body := env.do(http.MethodPost, "/api/v1/cos", env.boss, map[string]any{"runtime": "fake"})
	if status != http.StatusOK {
		t.Fatalf("POST /api/v1/cos = %d %v", status, body)
	}
	data := body["data"].(map[string]any)
	id = data["agent"].(map[string]any)["id"].(string)
	token = data["token"].(string)
	if id == "" || token == "" {
		t.Fatalf("create cos incomplete: %v", data)
	}
	return id, token
}

func TestPageRouterEventsViewValidationRegistrationAndReconnect(t *testing.T) {
	env := newTestEnv(t)

	// Invalid viewId fails before any SSE stream is established.
	badQueries := []string{
		"/api/v1/events?viewId=",
		"/api/v1/events?viewId=" + url.QueryEscape("bad/id"),
		"/api/v1/events?viewId=" + url.QueryEscape("bad id"),
		"/api/v1/events?viewId=" + strings.Repeat("a", 129),
		"/api/v1/events?viewId=v1&viewId=v2",
	}
	for _, path := range badQueries {
		status, body := env.do(http.MethodGet, path, env.boss, nil)
		if status != http.StatusBadRequest {
			t.Fatalf("GET %s status = %d body=%v, want 400", path, status, body)
		}
		errPayload, _ := body["error"].(map[string]any)
		if errPayload["code"] != shared.CodeBadArg {
			t.Fatalf("GET %s error = %v, want BAD_ARG", path, body)
		}
	}

	// Old SSE connections without viewId still receive bus events and do not
	// register a target window.
	noViewResp, noViewBR, noViewCancel := t7OpenSSE(t, env, "/api/v1/events", nil)
	if got := env.app.PageRouterCurrent(); got.Status != app.PageStatusNoWindow {
		t.Fatalf("current with only legacy SSE = %+v, want no_window", got)
	}
	env.app.Bus().Publish("system.notice", map[string]any{"marker": "legacy-sse"})
	f := hubMustReadRawFrame(t, noViewBR, 2*time.Second)
	if !f.HasID || f.Event != "message" || f.ID == "" {
		t.Fatalf("legacy bus frame = %+v, want id+event+data", f)
	}
	if got := hubFrameDataMap(t, f); got["type"] != "system.notice" {
		t.Fatalf("legacy bus frame data = %v", got)
	}
	_ = noViewResp.Body.Close()
	noViewCancel()

	// A viewId registers the connection; it still gets normal bus events.
	viewResp, viewBR, viewCancel := t7OpenSSE(t, env, "/api/v1/events?viewId=v1", nil)
	if got := env.app.PageRouterCurrent(); got.Status != app.PageStatusOK {
		t.Fatalf("current after view register = %+v, want ok", got)
	}
	env.app.Bus().Publish("system.notice", map[string]any{"marker": "registered-bus"})
	f = hubMustReadRawFrame(t, viewBR, 2*time.Second)
	if !f.HasID {
		t.Fatalf("registered view bus frame missing id: %+v", f)
	}
	if got := hubFrameDataMap(t, f); got["type"] != "system.notice" || got["data"].(map[string]any)["marker"] != "registered-bus" {
		t.Fatalf("registered view bus frame data = %v", got)
	}

	// Reconnect with the same viewId replaces the old connection; closing the
	// old connection's cleanup must not remove the new registration.
	nextResp, nextBR, nextCancel := t7OpenSSE(t, env, "/api/v1/events?viewId=v1", nil)
	// The old connection is superseded immediately; its handler ends (EOF) and
	// its deferred cleanup must not delete the new registration.
	if _, err := hubReadRawFrame(viewBR, 2*time.Second); err == nil {
		t.Fatalf("replaced SSE connection did not close")
	}
	_ = viewResp.Body.Close()
	viewCancel()
	time.Sleep(20 * time.Millisecond)
	if got := env.app.PageRouterCurrent(); got.Status != app.PageStatusOK {
		t.Fatalf("current after reconnect = %+v, want ok on new connection", got)
	}

	// Direct navigate delivers exactly one id-less ui.navigate frame to the
	// replacement connection; the old connection got no such frame (it was
	// closed), and the result POST wakes the waiter and records URL.
	navCh := make(chan app.PageRouterResult, 1)
	go func() {
		navCh <- env.app.PageRouterNavigate(context.Background(), app.PageActionPush, "/agents/xiaozhou#model")
	}()
	frame := hubMustReadRawFrame(t, nextBR, 2*time.Second)
	if strings.Contains(strings.Join(frame.Lines, "\n"), "id:") {
		t.Fatalf("ui.navigate frame has an id line: %q", frame.Lines)
	}
	nav, err := hubParseNavigateFrame(frame)
	if err != nil {
		t.Fatalf("parse ui.navigate frame: %v", err)
	}
	if nav.Action != app.PageActionPush || nav.To != "/agents/xiaozhou#model" {
		t.Fatalf("ui.navigate = %+v", nav)
	}
	status, body := env.do(http.MethodPost, "/api/v1/ui/commands/"+url.PathEscape(nav.CommandID)+"/result", env.boss, map[string]any{
		"viewId": "v1", "status": app.PageStatusOK, "url": "/agents/xiaozhou#model",
	})
	if status != http.StatusOK || dataOf(t, body)["accepted"] != true {
		t.Fatalf("result POST = %d %v, want 200 accepted true", status, body)
	}
	select {
	case got := <-navCh:
		if got.Status != app.PageStatusOK || got.URL != "/agents/xiaozhou#model" {
			t.Fatalf("navigate result = %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("navigate did not return")
	}

	// Closing the replacement SSE connection clears the registration.
	_ = nextResp.Body.Close()
	nextCancel()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := env.app.PageRouterCurrent(); got.Status == app.PageStatusNoWindow {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := env.app.PageRouterCurrent(); got.Status != app.PageStatusNoWindow {
		t.Fatalf("current after SSE disconnect = %+v, want no_window", got)
	}
}

func TestPageRouterMCPToolPermissionsStrictArgsAndCurrent(t *testing.T) {
	env := newTestEnv(t)
	_, cosToken := hubCreateCoS(t, env)
	_, leaderToken, _ := env.createLeader("Leader", "fake", "")

	if _, errPayload := env.toolData(leaderToken, "page_router", map[string]any{"action": "current"}); errPayload == nil || errPayload["code"] != shared.CodeToolForbidden {
		t.Fatalf("leader page_router = %v, want TOOL_FORBIDDEN", errPayload)
	}

	badArgs := []map[string]any{
		{"to": "", "action": "push"},
		{"action": "push"},
		{"action": "navigate", "to": "/x"},
		{"action": "current", "to": "/x"},
		{"to": "/x", "viewId": "v1"},
		{"to": "/x", "url": "/y"},
		{"to": "https://example.com/x"},
		{"to": "//evil.example/x"},
		{"to": "/a\\b"},
		{"to": "/a b"},
		{"to": "/a\nb"},
		{"to": "relative/path"},
		{"to": "/" + strings.Repeat("a", 2048)},
	}
	for _, args := range badArgs {
		_, errPayload := env.toolData(cosToken, "page_router", args)
		if errPayload == nil || errPayload["code"] != shared.CodeBadArg {
			t.Fatalf("page_router %v = %v, want BAD_ARG", args, errPayload)
		}
	}

	data, errPayload := env.toolData(cosToken, "page_router", map[string]any{"action": "current"})
	if errPayload != nil {
		t.Fatalf("cos current no window: %v", errPayload)
	}
	out := data.(map[string]any)
	if out["status"] != app.PageStatusNoWindow || out["url"] != "" {
		t.Fatalf("cos current no window = %v", out)
	}

	// current returns the target window's known URL and sends no SSE command.
	resp, br, cancel := t7OpenSSE(t, env, "/api/v1/events?viewId=view-current", nil)
	env.app.RecordSpoken("view-current")
	env.app.RecordViewURL("view-current", "/projects/p1/issues/i1")
	data, errPayload = env.toolData(cosToken, "page_router", map[string]any{"action": "current"})
	if errPayload != nil {
		t.Fatalf("cos current: %v", errPayload)
	}
	out = data.(map[string]any)
	if out["status"] != app.PageStatusOK || out["url"] != "/projects/p1/issues/i1" {
		t.Fatalf("cos current = %v, want ok /projects/p1/issues/i1", out)
	}
	// The next frame on the window is the bus event published after current,
	// proving current did not enqueue a ui.navigate frame.
	env.app.Bus().Publish("system.notice", map[string]any{"marker": "after-current"})
	f := hubMustReadRawFrame(t, br, 2*time.Second)
	got := hubFrameDataMap(t, f)
	if got["type"] != "system.notice" || got["data"].(map[string]any)["marker"] != "after-current" {
		t.Fatalf("current emitted an unexpected SSE frame: %+v data=%v", f, got)
	}
	_ = resp.Body.Close()
	cancel()
}

func TestPageRouterNavigationSSEFramesBusIsolationAndTargets(t *testing.T) {
	env := newTestEnv(t)
	_, cosToken := hubCreateCoS(t, env)

	v1Resp, v1BR, v1Cancel := t7OpenSSE(t, env, "/api/v1/events?viewId=v1", nil)
	defer func() { _ = v1Resp.Body.Close(); v1Cancel() }()
	v2Resp, v2BR, v2Cancel := t7OpenSSE(t, env, "/api/v1/events?viewId=v2", nil)
	defer func() { _ = v2Resp.Body.Close(); v2Cancel() }()

	env.app.RecordSpoken("v1")
	env.app.RecordViewURL("v1", "/known/v1")

	// Bus must not gain a ui.navigate event; non-target v2 gets no command.
	busBefore := env.app.Bus().LastID()
	responder := hubRespondToNavigate(env, v1BR, "v1", app.PageStatusOK, "/projects/p1/issues/i1#task-1")
	data, errPayload := env.toolData(cosToken, "page_router", map[string]any{
		"to": "/projects/p1/issues/i1#task-1",
	})
	if errPayload != nil {
		t.Fatalf("page_router push: %v", errPayload)
	}
	out := data.(map[string]any)
	if out["status"] != app.PageStatusOK || out["url"] != "/projects/p1/issues/i1#task-1" {
		t.Fatalf("page_router push result = %v", out)
	}
	respOut := <-responder
	if respOut.err != nil {
		t.Fatalf("page responder: %v", respOut.err)
	}
	if nav := respOut.nav; nav.Action != app.PageActionPush || nav.To != "/projects/p1/issues/i1#task-1" {
		t.Fatalf("page parser saw nav = %+v", nav)
	}
	if strings.Contains(strings.Join(respOut.frame.Lines, "\n"), "id:") || respOut.frame.HasID {
		t.Fatalf("ui.navigate frame unexpectedly has id line: %q", respOut.frame.Lines)
	}
	if respOut.status != http.StatusOK || respOut.body["data"].(map[string]any)["accepted"] != true {
		t.Fatalf("page result response = %d %v", respOut.status, respOut.body)
	}
	if after := env.app.Bus().LastID(); after != busBefore {
		t.Fatalf("ui.navigate entered the event bus: LastID %d -> %d", busBefore, after)
	}

	// v2 received no command: publish a bus marker and read it as the next
	// frame on both connections (an erroneous directed frame would arrive
	// instead of the marker on the non-target).
	env.app.Bus().Publish("system.notice", map[string]any{"marker": "v2-only-bus"})
	f2 := hubMustReadRawFrame(t, v2BR, 2*time.Second)
	d2 := hubFrameDataMap(t, f2)
	if d2["type"] != "system.notice" || d2["data"].(map[string]any)["marker"] != "v2-only-bus" {
		t.Fatalf("v2 received unrelated frame: %+v data=%v", f2, d2)
	}
	f1 := hubMustReadRawFrame(t, v1BR, 2*time.Second)
	d1 := hubFrameDataMap(t, f1)
	if d1["type"] != "system.notice" || d1["data"].(map[string]any)["marker"] != "v2-only-bus" {
		t.Fatalf("v1 received unrelated frame: %+v data=%v", f1, d1)
	}

	// RecordSpoken switches target to v2 with explicit replace action; v1 gets
	// only the next bus marker.
	env.app.RecordSpoken("v2")
	env.app.RecordViewURL("v2", "/known/v2")
	resp2 := hubRespondToNavigate(env, v2BR, "v2", app.PageStatusUnsaved, "/filters?status=blocked")
	data, errPayload = env.toolData(cosToken, "page_router", map[string]any{
		"action": "replace", "to": "/filters?status=blocked",
	})
	if errPayload != nil {
		t.Fatalf("page_router replace: %v", errPayload)
	}
	out = data.(map[string]any)
	if out["status"] != app.PageStatusUnsaved || out["url"] != "/filters?status=blocked" {
		t.Fatalf("page_router replace result = %v", out)
	}
	respOut2 := <-resp2
	if respOut2.err != nil {
		t.Fatalf("v2 page responder: %v", respOut2.err)
	}
	if respOut2.nav.Action != app.PageActionReplace || respOut2.nav.To != "/filters?status=blocked" {
		t.Fatalf("v2 nav = %+v", respOut2.nav)
	}
	env.app.Bus().Publish("system.notice", map[string]any{"marker": "v1-only-bus"})
	f1 = hubMustReadRawFrame(t, v1BR, 2*time.Second)
	d1 = hubFrameDataMap(t, f1)
	if d1["type"] != "system.notice" || d1["data"].(map[string]any)["marker"] != "v1-only-bus" {
		t.Fatalf("v1 received unrelated frame: %+v data=%v", f1, d1)
	}
	f2 = hubMustReadRawFrame(t, v2BR, 2*time.Second)
	d2 = hubFrameDataMap(t, f2)
	if d2["type"] != "system.notice" || d2["data"].(map[string]any)["marker"] != "v1-only-bus" {
		t.Fatalf("v2 received unrelated frame after replace: %+v data=%v", f2, d2)
	}

	// Same-window commands both arrive in order; responding in reverse order
	// still wakes each caller with its own commandId result.
	resA := hubRespondToNavigate(env, v2BR, "v2", app.PageStatusOK, "/a-done")
	// The responder above reads the frame, so drive the tool in a goroutine
	// and wait until A's frame has been consumed before starting B.
	toolA := make(chan any, 1)
	go func() {
		data, _ := env.toolData(cosToken, "page_router", map[string]any{"to": "/a"})
		toolA <- data
	}()
	outA := <-resA
	if outA.err != nil || outA.nav.To != "/a" {
		t.Fatalf("A frame/result = %+v err=%v", outA, outA.err)
	}
	resB := hubRespondToNavigate(env, v2BR, "v2", app.PageStatusUnsaved, "/b-done")
	data, errPayload = env.toolData(cosToken, "page_router", map[string]any{"to": "/b"})
	if errPayload != nil {
		t.Fatalf("B tool: %v", errPayload)
	}
	outB := <-resB
	if outB.err != nil || outB.nav.To != "/b" || outB.nav.CommandID == outA.nav.CommandID {
		t.Fatalf("B frame/result = %+v err=%v", outB, outB.err)
	}
	// A's response was already delivered by its responder before B started.
	select {
	case got := <-toolA:
		if m, ok := got.(map[string]any); !ok || m["status"] != app.PageStatusOK || m["url"] != "/a-done" {
			t.Fatalf("tool A = %#v, want ok /a-done", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("tool A did not return")
	}
	if outB.body["data"].(map[string]any)["accepted"] != true {
		t.Fatalf("B result response = %v", outB.body)
	}
	if out := data.(map[string]any); out["status"] != app.PageStatusUnsaved || out["url"] != "/b-done" {
		t.Fatalf("tool B = %v", out)
	}
	_ = outB
}

func TestPageRouterMCPTimeoutDisconnectAndResultRoute(t *testing.T) {
	t.Run("result route auth validation and ignored responses", func(t *testing.T) {
		env := newTestEnv(t)
		_, cosToken := hubCreateCoS(t, env)
		_, leaderToken, _ := env.createLeader("Leader", "fake", "")
		if _, errPayload := env.toolData(cosToken, "page_router", map[string]any{"to": "/x"}); errPayload != nil {
			// no window is a valid result for push, but ensure no error shape leak
			t.Fatalf("unexpected tool error with no window: %v", errPayload)
		}
		if status, body := env.do(http.MethodPost, "/api/v1/ui/commands/cmd_unknown/result", "", map[string]any{
			"viewId": "v1", "status": "ok", "url": "/x",
		}); status != http.StatusUnauthorized || body["error"].(map[string]any)["code"] != shared.CodeUnauthorized {
			t.Fatalf("result without token = %d %v, want 401 UNAUTHORIZED", status, body)
		}
		if status, body := env.do(http.MethodPost, "/api/v1/ui/commands/cmd_unknown/result", leaderToken, map[string]any{
			"viewId": "v1", "status": "ok", "url": "/x",
		}); status != http.StatusForbidden || body["error"].(map[string]any)["code"] != shared.CodeForbidden {
			t.Fatalf("result with agent token = %d %v, want 403 FORBIDDEN", status, body)
		}
		badBodies := []map[string]any{
			{},
			{"viewId": "v1", "status": "ok"},
			{"viewId": "v1", "status": "ok", "url": nil},
			{"viewId": "", "status": "ok", "url": "/x"},
			{"viewId": "v1", "status": "done", "url": "/x"},
			{"viewId": "v1", "status": "ok", "url": "https://example.com"},
			{"viewId": "v1", "status": "ok", "url": "//evil/x"},
			{"viewId": "v1", "status": "ok", "url": "/a b"},
		}
		for _, in := range badBodies {
			status, body := env.do(http.MethodPost, "/api/v1/ui/commands/cmd_unknown/result", env.boss, in)
			if status != http.StatusBadRequest || body["error"].(map[string]any)["code"] != shared.CodeBadArg {
				t.Fatalf("result body %v = %d %v, want 400 BAD_ARG", in, status, body)
			}
		}
		// Unknown command with valid fields is ignored, not an error.
		status, body := env.do(http.MethodPost, "/api/v1/ui/commands/cmd_unknown/result", env.boss, map[string]any{
			"viewId": "v1", "status": "ok", "url": "/x",
		})
		if status != http.StatusOK || dataOf(t, body)["accepted"] != false {
			t.Fatalf("unknown command result = %d %v, want 200 accepted false", status, body)
		}
	})

	t.Run("mcp push times out to no_response and late result is ignored", func(t *testing.T) {
		env := newTestEnvOpts(t, func(d *app.Deps) { d.PageRouterTimeout = 100 * time.Millisecond })
		_, cosToken := hubCreateCoS(t, env)
		resp, br, cancel := t7OpenSSE(t, env, "/api/v1/events?viewId=slow-view", nil)
		defer func() { _ = resp.Body.Close(); cancel() }()
		env.app.RecordSpoken("slow-view")
		env.app.RecordViewURL("slow-view", "/known/slow")
		data, errPayload := env.toolData(cosToken, "page_router", map[string]any{"to": "/slow-target"})
		if errPayload != nil {
			t.Fatalf("page_router slow: %v", errPayload)
		}
		out := data.(map[string]any)
		if out["status"] != app.PageStatusNoResponse || out["url"] != "/known/slow" {
			t.Fatalf("timeout result = %v, want no_response /known/slow", out)
		}
		// Command frame was still delivered; late result for it is ignored.
		frame := hubMustReadRawFrame(t, br, 2*time.Second)
		nav, err := hubParseNavigateFrame(frame)
		if err != nil {
			t.Fatalf("parse timed-out command frame: %v", err)
		}
		status, body, perr := hubPostPageResultRaw(env, nav.CommandID, map[string]any{
			"viewId": "slow-view", "status": "ok", "url": "/late",
		})
		if perr != nil || status != http.StatusOK || body["data"].(map[string]any)["accepted"] != false {
			t.Fatalf("late result = %d %v err=%v, want 200 accepted false", status, body, perr)
		}
		// Next command works normally.
		responder := hubRespondToNavigate(env, br, "slow-view", app.PageStatusOK, "/next-done")
		data, errPayload = env.toolData(cosToken, "page_router", map[string]any{"to": "/next"})
		if errPayload != nil {
			t.Fatalf("page_router next: %v", errPayload)
		}
		out = data.(map[string]any)
		if out["status"] != app.PageStatusOK || out["url"] != "/next-done" {
			t.Fatalf("next result = %v", out)
		}
		if got := <-responder; got.err != nil || got.nav.To != "/next" {
			t.Fatalf("next responder = %+v err=%v", got, got.err)
		}
	})

	t.Run("sse connection disconnect during wait returns no_response", func(t *testing.T) {
		env := newTestEnv(t)
		resp, br, cancel := t7OpenSSE(t, env, "/api/v1/events?viewId=closing", nil)
		env.app.RecordSpoken("closing")
		env.app.RecordViewURL("closing", "/known/closing")
		resCh := make(chan app.PageRouterResult, 1)
		go func() {
			resCh <- env.app.PageRouterNavigate(context.Background(), app.PageActionPush, "/will-close")
		}()
		frame := hubMustReadRawFrame(t, br, 2*time.Second)
		nav, err := hubParseNavigateFrame(frame)
		if err != nil || nav.To != "/will-close" {
			t.Fatalf("command frame = %+v err=%v", frame, err)
		}
		_ = resp.Body.Close()
		cancel()
		select {
		case got := <-resCh:
			if got.Status != app.PageStatusNoResponse || got.URL != "/known/closing" {
				t.Fatalf("disconnect result = %+v, want no_response /known/closing", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("navigate did not return after SSE disconnect")
		}
		status, body, perr := hubPostPageResultRaw(env, nav.CommandID, map[string]any{
			"viewId": "closing", "status": "ok", "url": "/late",
		})
		if perr != nil || status != http.StatusOK || body["data"].(map[string]any)["accepted"] != false {
			t.Fatalf("late result after disconnect = %d %v err=%v", status, body, perr)
		}
	})
}

func TestPageRouterSSEReplaceOldConnectionWritesNoFrameAfterReplacement(t *testing.T) {
	env := newTestEnv(t)
	oldResp, oldBR, oldCancel := t7OpenSSE(t, env, "/api/v1/events?viewId=replace-write", nil)
	defer func() { _ = oldResp.Body.Close(); oldCancel() }()
	// Wait until the old view is actually registered before replacing it.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if env.app.PageRouterCurrent().Status == app.PageStatusOK {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	newResp, newBR, newCancel := t7OpenSSE(t, env, "/api/v1/events?viewId=replace-write", nil)
	defer func() { _ = newResp.Body.Close(); newCancel() }()
	if got := env.app.PageRouterCurrent(); got.Status != app.PageStatusOK {
		t.Fatalf("current after replacement = %+v, want ok", got)
	}

	// Any bus/heartbeat frame written after replacement returns would violate
	// the old connection's close guarantee.
	env.app.Bus().Publish("system.notice", map[string]any{"marker": "after-replace-write"})
	f := hubMustReadRawFrame(t, newBR, 2*time.Second)
	data := hubFrameDataMap(t, f)
	if data["type"] != "system.notice" || data["data"].(map[string]any)["marker"] != "after-replace-write" {
		t.Fatalf("replacement bus frame = %v", data)
	}
	frame, err := hubReadRawFrame(oldBR, 2*time.Second)
	if err == nil {
		t.Fatalf("old SSE connection wrote a frame after replacement: %+v", frame)
	}
}
