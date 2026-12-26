package app

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func appRegisterPageView(t *testing.T, a *App, viewID string) *PageViewConnection {
	t.Helper()
	conn, verr := a.RegisterPageView(viewID)
	if verr != nil {
		t.Fatalf("RegisterPageView(%q): %v", viewID, verr)
	}
	t.Cleanup(func() { a.UnregisterPageView(conn) })
	return conn
}

func appNextPageCommand(t *testing.T, conn *PageViewConnection, timeout time.Duration) PageViewCommand {
	t.Helper()
	select {
	case cmd := <-conn.Commands():
		return cmd
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for command on view %s", conn.ViewID())
		return PageViewCommand{}
	}
}

func appAssertNoPageCommand(t *testing.T, conn *PageViewConnection, wait time.Duration) {
	t.Helper()
	select {
	case cmd := <-conn.Commands():
		t.Fatalf("unexpected command on view %s: %+v", conn.ViewID(), cmd)
	case <-time.After(wait):
	}
}

type appPageToolOut struct {
	data map[string]any
	err  *shared.Error
}

func appStartPageTool(env *m7Env, agentID string, args map[string]any) <-chan appPageToolOut {
	ch := make(chan appPageToolOut, 1)
	go func() {
		data, err := env.callTool(agentID, "page_router", args)
		ch <- appPageToolOut{data: data, err: err}
	}()
	return ch
}

func appWaitPageTool(t *testing.T, ch <-chan appPageToolOut, timeout time.Duration) appPageToolOut {
	t.Helper()
	select {
	case out := <-ch:
		return out
	case <-time.After(timeout):
		t.Fatalf("timed out waiting for page_router tool result")
		return appPageToolOut{}
	}
}

func TestPageRouterValidationHelpers(t *testing.T) {
	validIDs := []string{"v", "view-1", "v_1.a:b", strings.Repeat("a", 128)}
	for _, id := range validIDs {
		if verr := ValidatePageViewID(id); verr != nil {
			t.Fatalf("ValidatePageViewID(%q) = %v, want nil", id, verr)
		}
	}
	invalidIDs := []string{"", "a b", "a/b", "a\\b", "a?b", "视图", strings.Repeat("a", 129)}
	for _, id := range invalidIDs {
		if verr := ValidatePageViewID(id); verr == nil {
			t.Fatalf("ValidatePageViewID(%q) = nil, want BAD_ARG", id)
		}
	}
	validURLs := []string{
		"/", "/agents/xiaozhou#model", "/projects/p1/issues?status=blocked#task-1", "/a/b?x=1",
		// Query/fragment stay untouched by decoded-path checks.
		"/x?next=%2F%2Fevil", "/x#%5c", "/x?next=%252f%252f",
	}
	for _, raw := range validURLs {
		if verr := ValidatePageRouterURL(raw, false); verr != nil {
			t.Fatalf("ValidatePageRouterURL(%q) = %v, want nil", raw, verr)
		}
	}
	if verr := ValidatePageRouterURL("", true); verr != nil {
		t.Fatalf("ValidatePageRouterURL(empty, allowEmpty) = %v, want nil", verr)
	}
	if verr := ValidatePageRouterURL("", false); verr == nil {
		t.Fatalf("ValidatePageRouterURL(empty) = nil, want BAD_ARG")
	}
	invalidURLs := []string{
		"https://example.com/x", "//evil.example/x", "projects/p1", "/a\\b", "/a b",
		"/a\tb", "/a\nb", "/a\x00b", "/a//b", "/a?next=http://x", "/" + strings.Repeat("a", 2048),
		// Percent-encoded decoded-path smuggling (both percent-hex cases).
		"/%2f%2fevil.com", "/%2F%2Fevil.com",
		"/%5cevil.com", "/%5Cevil.com",
		"/x%20y", "/x%0ay", "/x%0Ay",
		"/x%C2%A0y",
	}
	for _, raw := range invalidURLs {
		if verr := ValidatePageRouterURL(raw, false); verr == nil {
			t.Fatalf("ValidatePageRouterURL(%q) = nil, want BAD_ARG", raw)
		}
	}
}

func TestPageRouterRecordMethodsAndTargetSelection(t *testing.T) {
	env := newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) { d.PageRouterTimeout = 500 * time.Millisecond })
	a := env.app

	// No windows: current/navigate are no_window and nothing is sent.
	if got := a.PageRouterCurrent(); got.Status != PageStatusNoWindow || got.URL != "" {
		t.Fatalf("current with no views = %+v, want no_window", got)
	}
	if got := a.PageRouterNavigate(context.Background(), PageActionPush, "/x"); got.Status != PageStatusNoWindow {
		t.Fatalf("navigate with no views = %+v, want no_window", got)
	}

	v1 := appRegisterPageView(t, a, "v1")
	v2 := appRegisterPageView(t, a, "v2")

	// Two connected windows without a last-spoken record: do not guess.
	if got := a.PageRouterCurrent(); got.Status != PageStatusNoWindow || got.URL != "" {
		t.Fatalf("current with two views/no last spoken = %+v, want no_window", got)
	}
	if got := a.PageRouterNavigate(context.Background(), PageActionPush, "/x"); got.Status != PageStatusNoWindow {
		t.Fatalf("navigate with two views/no last spoken = %+v, want no_window", got)
	}
	appAssertNoPageCommand(t, v1, 30*time.Millisecond)
	appAssertNoPageCommand(t, v2, 30*time.Millisecond)

	// Direct RecordViewURL/RecordSpoken methods: last-spoken window wins.
	a.RecordViewURL("v1", "https://evil.example/ignored")
	a.RecordViewURL("unknown", "/ignored")
	a.RecordViewURL("v2", "/known/v2")
	a.RecordSpoken("v2")
	if got := a.PageRouterCurrent(); got.Status != PageStatusOK || got.URL != "/known/v2" {
		t.Fatalf("current last spoken v2 = %+v, want ok /known/v2", got)
	}
	resCh := make(chan PageRouterResult, 1)
	go func() { resCh <- a.PageRouterNavigate(context.Background(), PageActionPush, "/target") }()
	cmd := appNextPageCommand(t, v2, time.Second)
	if cmd.Action != PageActionPush || cmd.To != "/target" || cmd.CommandID == "" {
		t.Fatalf("command = %+v", cmd)
	}
	appAssertNoPageCommand(t, v1, 30*time.Millisecond)
	accepted, verr := a.SubmitPageResult(cmd.CommandID, "v2", PageStatusOK, "/after")
	if verr != nil || !accepted {
		t.Fatalf("SubmitPageResult = %v, %v; want true,nil", accepted, verr)
	}
	if got := <-resCh; got.Status != PageStatusOK || got.URL != "/after" {
		t.Fatalf("navigate result = %+v, want ok /after", got)
	}
	if got := a.PageRouterCurrent(); got.Status != PageStatusOK || got.URL != "/after" {
		t.Fatalf("current after result = %+v, want ok /after", got)
	}

	// Disconnect the last-spoken window; the sole remaining window is used.
	a.UnregisterPageView(v2)
	if got := a.PageRouterCurrent(); got.Status != PageStatusOK || got.URL != "" {
		t.Fatalf("current after v2 disconnect = %+v, want ok with remaining v1", got)
	}
	go func() { resCh <- a.PageRouterNavigate(context.Background(), PageActionReplace, "/single") }()
	cmd = appNextPageCommand(t, v1, time.Second)
	if cmd.Action != PageActionReplace || cmd.To != "/single" {
		t.Fatalf("single fallback command = %+v", cmd)
	}
	accepted, verr = a.SubmitPageResult(cmd.CommandID, "v1", PageStatusUnsaved, "")
	if verr != nil || !accepted {
		t.Fatalf("SubmitPageResult(empty url) = %v, %v; want true,nil", accepted, verr)
	}
	if got := <-resCh; got.Status != PageStatusUnsaved || got.URL != "" {
		t.Fatalf("empty-url result fallback = %+v, want unsaved with fallback url", got)
	}

	// More than one window with a disconnected last-spoken record: no_window.
	v3 := appRegisterPageView(t, a, "v3")
	if got := a.PageRouterCurrent(); got.Status != PageStatusNoWindow {
		t.Fatalf("current with v1/v3 and last spoken v2 disconnected = %+v, want no_window", got)
	}
	if got := a.PageRouterNavigate(context.Background(), PageActionPush, "/x"); got.Status != PageStatusNoWindow {
		t.Fatalf("navigate with v1/v3 and last spoken v2 disconnected = %+v, want no_window", got)
	}
	appAssertNoPageCommand(t, v1, 30*time.Millisecond)
	appAssertNoPageCommand(t, v3, 30*time.Millisecond)

	// A fresh last-spoken record picks v3; result URL empty falls back to known URL.
	a.RecordViewURL("v3", "/known/v3")
	a.RecordSpoken("v3")
	go func() { resCh <- a.PageRouterNavigate(context.Background(), PageActionPush, "/three") }()
	cmd = appNextPageCommand(t, v3, time.Second)
	appAssertNoPageCommand(t, v1, 30*time.Millisecond)
	accepted, verr = a.SubmitPageResult(cmd.CommandID, "v3", PageStatusAnchorMissing, "")
	if verr != nil || !accepted {
		t.Fatalf("SubmitPageResult(v3 empty) = %v,%v", accepted, verr)
	}
	if got := <-resCh; got.Status != PageStatusAnchorMissing || got.URL != "/known/v3" {
		t.Fatalf("v3 empty url result = %+v, want anchor_missing /known/v3", got)
	}
}

func TestPageRouterReconnectReplacementLifecycle(t *testing.T) {
	env := newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) { d.PageRouterTimeout = 500 * time.Millisecond })
	a := env.app
	oldConn := appRegisterPageView(t, a, "v1")
	a.RecordSpoken("v1")
	a.RecordViewURL("v1", "/old")

	resCh := make(chan PageRouterResult, 1)
	go func() { resCh <- a.PageRouterNavigate(context.Background(), PageActionPush, "/queued-on-old") }()
	oldCmd := appNextPageCommand(t, oldConn, time.Second)

	// Reconnect with the same viewId replaces the old connection; its pending
	// command wakes no_response and late results do not hit the new window.
	newConn := appRegisterPageView(t, a, "v1")
	select {
	case <-oldConn.Done():
	case <-time.After(time.Second):
		t.Fatalf("replaced connection Done was not closed")
	}
	if got := <-resCh; got.Status != PageStatusNoResponse {
		t.Fatalf("old pending command = %+v, want no_response", got)
	}
	if accepted, verr := a.SubmitPageResult(oldCmd.CommandID, "v1", PageStatusOK, "/late"); verr != nil || accepted {
		t.Fatalf("late result after reconnect = %v,%v; want false,nil", accepted, verr)
	}
	// The replacement keeps the last known URL and is still registered even
	// after the old connection's cleanup runs.
	a.UnregisterPageView(oldConn)
	if got := a.PageRouterCurrent(); got.Status != PageStatusOK || got.URL != "/old" {
		t.Fatalf("current after old cleanup = %+v, want ok /old on new connection", got)
	}
	appAssertNoPageCommand(t, oldConn, 30*time.Millisecond)

	go func() { resCh <- a.PageRouterNavigate(context.Background(), PageActionPush, "/on-new") }()
	newCmd := appNextPageCommand(t, newConn, time.Second)
	if newCmd.To != "/on-new" {
		t.Fatalf("new connection command = %+v", newCmd)
	}
	accepted, verr := a.SubmitPageResult(newCmd.CommandID, "v1", PageStatusOK, "/new-ok")
	if verr != nil || !accepted {
		t.Fatalf("SubmitPageResult new = %v,%v", accepted, verr)
	}
	if got := <-resCh; got.Status != PageStatusOK || got.URL != "/new-ok" {
		t.Fatalf("new navigation = %+v", got)
	}
}

func TestPageRouterToolPermissionsAndStrictArgs(t *testing.T) {
	env := newM7Env(t)
	cosID, _ := env.seedCoS()
	leaderID, _ := env.createLeader("Leader")
	niumaID, _ := env.createNiuma(leaderID, "Niuma")

	for _, actor := range []string{leaderID, niumaID} {
		_, err := env.callTool(actor, "page_router", map[string]any{"action": "current"})
		if err == nil || err.Code != shared.CodeToolForbidden {
			t.Fatalf("actor %s page_router error = %v, want TOOL_FORBIDDEN", actor, err)
		}
	}

	out, err := env.callTool(cosID, "page_router", map[string]any{"action": "current"})
	if err != nil {
		t.Fatalf("cos current no window: %v", err)
	}
	if out["status"] != PageStatusNoWindow || out["url"] != "" {
		t.Fatalf("cos current no window = %v", out)
	}

	badArgs := []map[string]any{
		{"action": "push"},
		{"to": ""},
		{"action": "replace"},
		{"action": "push", "to": "https://example.com/x"},
		{"to": "//evil.example/x"},
		{"to": "/a\\b"},
		{"to": "/a b"},
		{"to": "/a\nb"},
		{"to": "projects/p1"},
		{"to": "/" + strings.Repeat("a", 2048)},
		{"action": "navigate", "to": "/x"},
		{"action": "", "to": "/x"},
		{"action": "current", "to": "/x"},
		{"action": "current", "viewId": "v1"},
		{"to": "/x", "url": "/y"},
		{"to": "/x", "command": "/y"},
	}
	for _, args := range badArgs {
		_, err := env.callTool(cosID, "page_router", args)
		if err == nil || err.Code != shared.CodeBadArg {
			t.Fatalf("page_router %v error = %v, want BAD_ARG", args, err)
		}
	}

	conn := appRegisterPageView(t, env.app, "v1")
	env.app.RecordSpoken("v1")
	env.app.RecordViewURL("v1", "/projects/p1/issues/i1")
	out, err = env.callTool(cosID, "page_router", map[string]any{"action": "current"})
	if err != nil || out["status"] != PageStatusOK || out["url"] != "/projects/p1/issues/i1" {
		t.Fatalf("cos current = %v err=%v, want ok /projects/p1/issues/i1", out, err)
	}
	out, err = env.callTool(cosID, "page_router", map[string]any{"action": "current", "to": ""})
	if err != nil || out["status"] != PageStatusOK {
		t.Fatalf("cos current with empty to = %v err=%v", out, err)
	}
	appAssertNoPageCommand(t, conn, 40*time.Millisecond)
}

func TestPageRouterToolPushReplaceResultStatusesAndConcurrency(t *testing.T) {
	env := newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) { d.PageRouterTimeout = 600 * time.Millisecond })
	cosID, _ := env.seedCoS()
	conn := appRegisterPageView(t, env.app, "v1")
	env.app.RecordSpoken("v1")
	env.app.RecordViewURL("v1", "/known/v1")

	for _, status := range []string{PageStatusOK, PageStatusAnchorMissing, PageStatusNotFound, PageStatusUnsaved} {
		ch := appStartPageTool(env, cosID, map[string]any{"to": "/projects/p1/issues/i1"})
		cmd := appNextPageCommand(t, conn, time.Second)
		if cmd.Action != PageActionPush || cmd.To != "/projects/p1/issues/i1" {
			t.Fatalf("command for %s = %+v", status, cmd)
		}
		// Wrong viewId is ignored and must not consume the pending command.
		if accepted, verr := env.app.SubmitPageResult(cmd.CommandID, "wrong-view", status, "/wrong"); verr != nil || accepted {
			t.Fatalf("wrong-view result (%s) = %v,%v; want false,nil", status, accepted, verr)
		}
		// Unknown commandId is ignored.
		if accepted, verr := env.app.SubmitPageResult("uicmd_unknown", "v1", status, "/unknown"); verr != nil || accepted {
			t.Fatalf("unknown command result = %v,%v", accepted, verr)
		}
		accepted, verr := env.app.SubmitPageResult(cmd.CommandID, "v1", status, "/after/"+status)
		if verr != nil || !accepted {
			t.Fatalf("SubmitPageResult(%s) = %v,%v; want true,nil", status, accepted, verr)
		}
		// Duplicate result is ignored.
		if accepted, verr := env.app.SubmitPageResult(cmd.CommandID, "v1", status, "/dup"); verr != nil || accepted {
			t.Fatalf("duplicate result for %s = %v,%v; want false,nil", status, accepted, verr)
		}
		out := appWaitPageTool(t, ch, time.Second)
		if out.err != nil || out.data["status"] != status || out.data["url"] != "/after/"+status {
			t.Fatalf("tool result for %s = %+v err=%v", status, out.data, out.err)
		}
	}

	// Optional action defaults to push; replace is explicit.
	ch := appStartPageTool(env, cosID, map[string]any{"action": "replace", "to": "/projects/p1/issues?status=blocked#f"})
	cmd := appNextPageCommand(t, conn, time.Second)
	if cmd.Action != PageActionReplace || cmd.To != "/projects/p1/issues?status=blocked#f" {
		t.Fatalf("replace command = %+v", cmd)
	}
	if accepted, verr := env.app.SubmitPageResult(cmd.CommandID, "v1", PageStatusOK, "/projects/p1/issues?status=blocked"); verr != nil || !accepted {
		t.Fatalf("replace result = %v,%v", accepted, verr)
	}
	out := appWaitPageTool(t, ch, time.Second)
	if out.err != nil || out.data["status"] != PageStatusOK {
		t.Fatalf("replace tool result = %+v err=%v", out.data, out.err)
	}

	// Two commands for the same window stay ordered on the channel; results
	// with distinct commandIds wake the correct callers even when responded in
	// reverse order.
	ch1 := appStartPageTool(env, cosID, map[string]any{"to": "/one"})
	cmd1 := appNextPageCommand(t, conn, time.Second)
	ch2 := appStartPageTool(env, cosID, map[string]any{"to": "/two"})
	cmd2 := appNextPageCommand(t, conn, time.Second)
	if cmd1.To != "/one" || cmd2.To != "/two" || cmd1.CommandID == cmd2.CommandID {
		t.Fatalf("same-window order commands = %+v, %+v", cmd1, cmd2)
	}
	if accepted, verr := env.app.SubmitPageResult(cmd2.CommandID, "v1", PageStatusOK, "/two-done"); verr != nil || !accepted {
		t.Fatalf("cmd2 result = %v,%v", accepted, verr)
	}
	if accepted, verr := env.app.SubmitPageResult(cmd1.CommandID, "v1", PageStatusAnchorMissing, "/one-done"); verr != nil || !accepted {
		t.Fatalf("cmd1 result = %v,%v", accepted, verr)
	}
	out2 := appWaitPageTool(t, ch2, time.Second)
	out1 := appWaitPageTool(t, ch1, time.Second)
	if out2.err != nil || out2.data["status"] != PageStatusOK || out2.data["url"] != "/two-done" {
		t.Fatalf("out2 = %+v err=%v", out2.data, out2.err)
	}
	if out1.err != nil || out1.data["status"] != PageStatusAnchorMissing || out1.data["url"] != "/one-done" {
		t.Fatalf("out1 = %+v err=%v", out1.data, out1.err)
	}

	// Two windows each receive their own command only.
	conn2 := appRegisterPageView(t, env.app, "v2")
	env.app.RecordSpoken("v1")
	ch = appStartPageTool(env, cosID, map[string]any{"to": "/for-v1"})
	cmd = appNextPageCommand(t, conn, time.Second)
	if cmd.To != "/for-v1" {
		t.Fatalf("v1 command = %+v", cmd)
	}
	appAssertNoPageCommand(t, conn2, 40*time.Millisecond)
	if accepted, _ := env.app.SubmitPageResult(cmd.CommandID, "v1", PageStatusOK, "/v1-ok"); !accepted {
		t.Fatalf("v1 result not accepted")
	}
	if out := appWaitPageTool(t, ch, time.Second); out.err != nil || out.data["status"] != PageStatusOK {
		t.Fatalf("v1 tool result = %+v err=%v", out.data, out.err)
	}

	env.app.RecordSpoken("v2")
	ch = appStartPageTool(env, cosID, map[string]any{"action": "replace", "to": "/for-v2"})
	cmd = appNextPageCommand(t, conn2, time.Second)
	if cmd.Action != PageActionReplace || cmd.To != "/for-v2" {
		t.Fatalf("v2 command = %+v", cmd)
	}
	appAssertNoPageCommand(t, conn, 40*time.Millisecond)
	if accepted, _ := env.app.SubmitPageResult(cmd.CommandID, "v2", PageStatusUnsaved, "/v2-unsaved"); !accepted {
		t.Fatalf("v2 result not accepted")
	}
	if out := appWaitPageTool(t, ch, time.Second); out.err != nil || out.data["status"] != PageStatusUnsaved || out.data["url"] != "/v2-unsaved" {
		t.Fatalf("v2 tool result = %+v err=%v", out.data, out.err)
	}
}

func TestPageRouterTimeoutDisconnectCancelAndCleanup(t *testing.T) {
	t.Run("timeout then late result ignored and next command works", func(t *testing.T) {
		env := newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) { d.PageRouterTimeout = 80 * time.Millisecond })
		cosID, _ := env.seedCoS()
		conn := appRegisterPageView(t, env.app, "v1")
		env.app.RecordSpoken("v1")
		env.app.RecordViewURL("v1", "/known")
		ch := appStartPageTool(env, cosID, map[string]any{"to": "/slow"})
		cmd := appNextPageCommand(t, conn, time.Second)
		out := appWaitPageTool(t, ch, time.Second)
		if out.err != nil || out.data["status"] != PageStatusNoResponse || out.data["url"] != "/known" {
			t.Fatalf("timeout result = %+v err=%v, want no_response /known", out.data, out.err)
		}
		if accepted, verr := env.app.SubmitPageResult(cmd.CommandID, "v1", PageStatusOK, "/late"); verr != nil || accepted {
			t.Fatalf("late result after timeout = %v,%v; want false,nil", accepted, verr)
		}
		ch = appStartPageTool(env, cosID, map[string]any{"to": "/next"})
		cmd = appNextPageCommand(t, conn, time.Second)
		if accepted, verr := env.app.SubmitPageResult(cmd.CommandID, "v1", PageStatusOK, "/next-done"); verr != nil || !accepted {
			t.Fatalf("next result = %v,%v", accepted, verr)
		}
		if out := appWaitPageTool(t, ch, time.Second); out.err != nil || out.data["status"] != PageStatusOK || out.data["url"] != "/next-done" {
			t.Fatalf("next result = %+v err=%v", out.data, out.err)
		}
	})

	t.Run("connection closes while waiting", func(t *testing.T) {
		env := newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) { d.PageRouterTimeout = 500 * time.Millisecond })
		cosID, _ := env.seedCoS()
		conn, verr := env.app.RegisterPageView("v1")
		if verr != nil {
			t.Fatalf("register: %v", verr)
		}
		env.app.RecordSpoken("v1")
		env.app.RecordViewURL("v1", "/known")
		ch := appStartPageTool(env, cosID, map[string]any{"to": "/closed"})
		cmd := appNextPageCommand(t, conn, time.Second)
		env.app.UnregisterPageView(conn)
		out := appWaitPageTool(t, ch, time.Second)
		if out.err != nil || out.data["status"] != PageStatusNoResponse || out.data["url"] != "/known" {
			t.Fatalf("disconnect result = %+v err=%v, want no_response /known", out.data, out.err)
		}
		if accepted, verr := env.app.SubmitPageResult(cmd.CommandID, "v1", PageStatusOK, "/late"); verr != nil || accepted {
			t.Fatalf("late result after disconnect = %v,%v", accepted, verr)
		}
		if got := env.app.PageRouterCurrent(); got.Status != PageStatusNoWindow {
			t.Fatalf("current after last disconnect = %+v, want no_window", got)
		}
	})

	t.Run("context cancellation returns no_response and clears pending", func(t *testing.T) {
		env := newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) { d.PageRouterTimeout = 5 * time.Second })
		conn := appRegisterPageView(t, env.app, "v1")
		env.app.RecordSpoken("v1")
		ctx, cancel := context.WithCancel(context.Background())
		resCh := make(chan PageRouterResult, 1)
		go func() { resCh <- env.app.PageRouterNavigate(ctx, PageActionPush, "/cancel") }()
		cmd := appNextPageCommand(t, conn, time.Second)
		cancel()
		select {
		case got := <-resCh:
			if got.Status != PageStatusNoResponse {
				t.Fatalf("cancel result = %+v, want no_response", got)
			}
		case <-time.After(time.Second):
			t.Fatalf("navigate did not return after context cancel")
		}
		if accepted, _ := env.app.SubmitPageResult(cmd.CommandID, "v1", PageStatusOK, "/late"); accepted {
			t.Fatalf("late result after context cancel was accepted")
		}
	})

	t.Run("full command channel is no_window without queueing", func(t *testing.T) {
		env := newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) { d.PageRouterTimeout = 500 * time.Millisecond })
		a := env.app
		conn := appRegisterPageView(t, a, "v1")
		a.RecordSpoken("v1")
		a.RecordViewURL("v1", "/known")
		for i := 0; i < cap(conn.commands); i++ {
			conn.commands <- PageViewCommand{CommandID: "prefill", Action: PageActionPush, To: "/x"}
		}
		if got := a.PageRouterNavigate(context.Background(), PageActionPush, "/blocked"); got.Status != PageStatusNoWindow || got.URL != "" {
			t.Fatalf("navigate on full channel = %+v, want no_window", got)
		}
		if len(conn.commands) != cap(conn.commands) {
			t.Fatalf("full channel length = %d, want %d", len(conn.commands), cap(conn.commands))
		}
		a.pageRouter.mu.Lock()
		pending := len(a.pageRouter.pending)
		a.pageRouter.mu.Unlock()
		if pending != 0 {
			t.Fatalf("pending after full-channel failure = %d, want 0", pending)
		}
	})

	t.Run("result field validation", func(t *testing.T) {
		env := newM7EnvOpts(t, 20*time.Millisecond, nil)
		a := env.app
		conn := appRegisterPageView(t, a, "v1")
		a.RecordSpoken("v1")
		resCh := make(chan PageRouterResult, 1)
		go func() { resCh <- a.PageRouterNavigate(context.Background(), PageActionPush, "/x") }()
		cmd := appNextPageCommand(t, conn, time.Second)
		bad := []struct{ cmd, view, status, url string }{
			{"", "v1", PageStatusOK, "/x"},
			{"   ", "v1", PageStatusOK, "/x"},
			{cmd.CommandID, "bad/id", PageStatusOK, "/x"},
			{cmd.CommandID, "v1", "done", "/x"},
			{cmd.CommandID, "v1", PageStatusOK, "https://example.com"},
			{cmd.CommandID, "v1", PageStatusOK, "/a b"},
		}
		for _, b := range bad {
			if accepted, verr := a.SubmitPageResult(b.cmd, b.view, b.status, b.url); accepted || verr == nil || verr.Code != shared.CodeBadArg {
				t.Fatalf("SubmitPageResult(%+v) = %v,%v; want false BAD_ARG", b, accepted, verr)
			}
		}
		// Validation failures must not consume the pending command.
		if accepted, verr := a.SubmitPageResult(cmd.CommandID, "v1", PageStatusOK, ""); verr != nil || !accepted {
			t.Fatalf("valid empty-url result = %v,%v; want true,nil", accepted, verr)
		}
		if got := <-resCh; got.Status != PageStatusOK || got.URL != "" {
			t.Fatalf("empty-url result = %+v, want ok empty", got)
		}
	})

	t.Run("closeHubClearsViewsAndWakesPending", func(t *testing.T) {
		env := newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) { d.PageRouterTimeout = 5 * time.Second })
		conn := appRegisterPageView(t, env.app, "v1")
		env.app.RecordSpoken("v1")
		resCh := make(chan PageRouterResult, 1)
		go func() { resCh <- env.app.PageRouterNavigate(context.Background(), PageActionPush, "/shutdown") }()
		_ = appNextPageCommand(t, conn, time.Second)
		env.app.closePageRouter()
		select {
		case got := <-resCh:
			if got.Status != PageStatusNoResponse {
				t.Fatalf("shutdown navigate result = %+v, want no_response", got)
			}
		case <-time.After(time.Second):
			t.Fatalf("shutdown did not wake pending navigate")
		}
		if got := env.app.PageRouterCurrent(); got.Status != PageStatusNoWindow {
			t.Fatalf("current after closePageRouter = %+v, want no_window", got)
		}
	})
}

func TestPageRouterNavigateResultFinalizationRace(t *testing.T) {
	t.Run("submit vs timeout keeps accepted result or rejects late", func(t *testing.T) {
		env := newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) { d.PageRouterTimeout = time.Millisecond })
		a := env.app
		conn := appRegisterPageView(t, a, "race-timeout")
		a.RecordSpoken("race-timeout")
		a.RecordViewURL("race-timeout", "/known/timeout")
		for i := 0; i < 80; i++ {
			navCh := make(chan PageRouterResult, 1)
			go func() { navCh <- a.PageRouterNavigate(context.Background(), PageActionPush, fmt.Sprintf("/nav/%d", i)) }()
			cmd := appNextPageCommand(t, conn, time.Second)
			wantURL := fmt.Sprintf("/res/%d", i)
			type submitOut struct {
				accepted bool
				err      *shared.Error
			}
			subCh := make(chan submitOut, 1)
			go func() {
				accepted, verr := a.SubmitPageResult(cmd.CommandID, "race-timeout", PageStatusOK, wantURL)
				subCh <- submitOut{accepted: accepted, err: verr}
			}()
			got := <-navCh
			sub := <-subCh
			if sub.err != nil {
				t.Fatalf("iteration %d SubmitPageResult error: %v", i, sub.err)
			}
			if sub.accepted {
				if got.Status != PageStatusOK || got.URL != wantURL {
					t.Fatalf("iteration %d accepted true but navigate = %+v, want ok/%s", i, got, wantURL)
				}
			} else {
				if got.Status != PageStatusNoResponse {
					t.Fatalf("iteration %d accepted false but navigate = %+v, want no_response", i, got)
				}
				if accepted, verr := a.SubmitPageResult(cmd.CommandID, "race-timeout", PageStatusOK, wantURL); accepted || verr != nil {
					t.Fatalf("iteration %d late SubmitPageResult = %v,%v; want false,nil", i, accepted, verr)
				}
				if cur := a.PageRouterCurrent(); cur.URL == wantURL {
					t.Fatalf("iteration %d rejected result updated URL to %s", i, wantURL)
				}
			}
		}
	})

	t.Run("submit vs context cancel keeps accepted result or rejects late", func(t *testing.T) {
		env := newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) { d.PageRouterTimeout = 5 * time.Second })
		a := env.app
		conn := appRegisterPageView(t, a, "race-cancel")
		a.RecordSpoken("race-cancel")
		a.RecordViewURL("race-cancel", "/known/cancel")
		for i := 0; i < 60; i++ {
			ctx, cancel := context.WithCancel(context.Background())
			navCh := make(chan PageRouterResult, 1)
			go func() { navCh <- a.PageRouterNavigate(ctx, PageActionPush, fmt.Sprintf("/nav/cancel/%d", i)) }()
			cmd := appNextPageCommand(t, conn, time.Second)
			wantURL := fmt.Sprintf("/res/cancel/%d", i)
			type submitOut struct {
				accepted bool
				err      *shared.Error
			}
			subCh := make(chan submitOut, 1)
			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				accepted, verr := a.SubmitPageResult(cmd.CommandID, "race-cancel", PageStatusOK, wantURL)
				subCh <- submitOut{accepted: accepted, err: verr}
			}()
			go func() {
				defer wg.Done()
				<-start
				cancel()
			}()
			close(start)
			got := <-navCh
			sub := <-subCh
			wg.Wait()
			cancel()
			if sub.err != nil {
				t.Fatalf("iteration %d SubmitPageResult error: %v", i, sub.err)
			}
			if sub.accepted {
				if got.Status != PageStatusOK || got.URL != wantURL {
					t.Fatalf("iteration %d accepted true but navigate after cancel = %+v, want ok/%s", i, got, wantURL)
				}
			} else {
				if got.Status != PageStatusNoResponse {
					t.Fatalf("iteration %d accepted false but navigate after cancel = %+v, want no_response", i, got)
				}
				if accepted, verr := a.SubmitPageResult(cmd.CommandID, "race-cancel", PageStatusOK, wantURL); accepted || verr != nil {
					t.Fatalf("iteration %d late SubmitPageResult after cancel = %v,%v; want false,nil", i, accepted, verr)
				}
				if cur := a.PageRouterCurrent(); cur.URL == wantURL {
					t.Fatalf("iteration %d rejected result after cancel updated URL to %s", i, wantURL)
				}
			}
		}
	})

	t.Run("submit vs connection close keeps accepted result or returns no_response", func(t *testing.T) {
		env := newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) { d.PageRouterTimeout = 5 * time.Second })
		a := env.app
		for i := 0; i < 60; i++ {
			viewID := fmt.Sprintf("race-close-%d", i)
			conn := appRegisterPageView(t, a, viewID)
			a.RecordSpoken(viewID)
			a.RecordViewURL(viewID, "/known/close")
			navCh := make(chan PageRouterResult, 1)
			go func() {
				navCh <- a.PageRouterNavigate(context.Background(), PageActionPush, fmt.Sprintf("/nav/close/%d", i))
			}()
			cmd := appNextPageCommand(t, conn, time.Second)
			wantURL := fmt.Sprintf("/res/close/%d", i)
			type submitOut struct {
				accepted bool
				err      *shared.Error
			}
			subCh := make(chan submitOut, 1)
			start := make(chan struct{})
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-start
				accepted, verr := a.SubmitPageResult(cmd.CommandID, viewID, PageStatusOK, wantURL)
				subCh <- submitOut{accepted: accepted, err: verr}
			}()
			go func() {
				defer wg.Done()
				<-start
				a.UnregisterPageView(conn)
			}()
			close(start)
			got := <-navCh
			sub := <-subCh
			wg.Wait()
			if sub.err != nil {
				t.Fatalf("iteration %d SubmitPageResult error: %v", i, sub.err)
			}
			if sub.accepted {
				if got.Status != PageStatusOK || got.URL != wantURL {
					t.Fatalf("iteration %d accepted true but navigate after close = %+v, want ok/%s", i, got, wantURL)
				}
			} else {
				if got.Status != PageStatusNoResponse {
					t.Fatalf("iteration %d accepted false but navigate after close = %+v, want no_response", i, got)
				}
				if accepted, verr := a.SubmitPageResult(cmd.CommandID, viewID, PageStatusOK, wantURL); accepted || verr != nil {
					t.Fatalf("iteration %d late SubmitPageResult after close = %v,%v; want false,nil", i, accepted, verr)
				}
				if cur := a.PageRouterCurrent(); cur.URL == wantURL {
					t.Fatalf("iteration %d rejected result after close updated URL to %s", i, wantURL)
				}
			}
		}
	})

	t.Run("duplicate concurrent submit accepts exactly once and matches return", func(t *testing.T) {
		env := newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) { d.PageRouterTimeout = 5 * time.Second })
		a := env.app
		conn := appRegisterPageView(t, a, "race-dup")
		a.RecordSpoken("race-dup")
		a.RecordViewURL("race-dup", "/known/dup")
		for i := 0; i < 30; i++ {
			navCh := make(chan PageRouterResult, 1)
			go func() {
				navCh <- a.PageRouterNavigate(context.Background(), PageActionPush, fmt.Sprintf("/nav/dup/%d", i))
			}()
			cmd := appNextPageCommand(t, conn, time.Second)
			const workers = 8
			type out struct {
				idx      int
				accepted bool
				err      *shared.Error
			}
			ch := make(chan out, workers)
			start := make(chan struct{})
			var wg sync.WaitGroup
			for j := 0; j < workers; j++ {
				wg.Add(1)
				go func(j int) {
					defer wg.Done()
					<-start
					accepted, verr := a.SubmitPageResult(cmd.CommandID, "race-dup", PageStatusOK, fmt.Sprintf("/dup/%d/%d", i, j))
					ch <- out{idx: j, accepted: accepted, err: verr}
				}(j)
			}
			close(start)
			wg.Wait()
			close(ch)
			acceptedIdx, wins := -1, 0
			for res := range ch {
				if res.err != nil {
					t.Fatalf("iteration %d worker %d error: %v", i, res.idx, res.err)
				}
				if res.accepted {
					wins++
					acceptedIdx = res.idx
				}
			}
			if wins != 1 {
				t.Fatalf("iteration %d accepted submits = %d, want 1", i, wins)
			}
			wantURL := fmt.Sprintf("/dup/%d/%d", i, acceptedIdx)
			got := <-navCh
			if got.Status != PageStatusOK || got.URL != wantURL {
				t.Fatalf("iteration %d navigate = %+v, want ok/%s (accepted worker %d)", i, got, wantURL, acceptedIdx)
			}
			if cur := a.PageRouterCurrent(); cur.URL != wantURL {
				t.Fatalf("iteration %d current URL = %q, want %q", i, cur.URL, wantURL)
			}
		}
	})
}

func TestPageRouterConnectionWriteFrameCloseSerialization(t *testing.T) {
	env := newM7EnvOpts(t, 20*time.Millisecond, nil)
	a := env.app
	conn := appRegisterPageView(t, a, "write-close")

	// Queue a directed command before replacement; it must be drained and the
	// old connection must never write another frame after close returns.
	conn.commands <- PageViewCommand{CommandID: "uicmd_queued", Action: PageActionPush, To: "/queued"}

	started := make(chan struct{})
	release := make(chan struct{})
	type writeOut struct {
		active bool
		err    error
	}
	writeDone := make(chan writeOut, 1)
	go func() {
		active, err := conn.WriteFrame(func() error {
			close(started)
			<-release
			return nil
		})
		writeDone <- writeOut{active: active, err: err}
	}()
	<-started

	replacedCh := make(chan *PageViewConnection, 1)
	replaceErr := make(chan *shared.Error, 1)
	go func() {
		next, verr := a.RegisterPageView("write-close")
		if verr != nil {
			replaceErr <- verr
			return
		}
		replacedCh <- next
	}()
	select {
	case <-replacedCh:
		t.Fatalf("RegisterPageView returned while old connection write was in flight")
	case verr := <-replaceErr:
		t.Fatalf("RegisterPageView: %v", verr)
	case <-time.After(40 * time.Millisecond):
	}
	close(release)
	out := <-writeDone
	if !out.active || out.err != nil {
		t.Fatalf("in-flight WriteFrame = active:%v err:%v, want active true nil", out.active, out.err)
	}
	var next *PageViewConnection
	select {
	case next = <-replacedCh:
	case <-time.After(time.Second):
		t.Fatalf("RegisterPageView did not return after old write finished")
	}
	select {
	case <-conn.Done():
	default:
		t.Fatalf("old connection Done not closed after replacement")
	}
	// After replacement returns, an old write attempt must not invoke its frame
	// callback; the queued command was drained from the old channel.
	invoked := false
	if active, err := conn.WriteFrame(func() error { invoked = true; return nil }); active || err != nil || invoked {
		t.Fatalf("old connection WriteFrame after close = active:%v err:%v invoked:%v, want false,nil,false", active, err, invoked)
	}
	select {
	case cmd := <-conn.Commands():
		t.Fatalf("old connection kept queued command after replacement: %+v", cmd)
	default:
	}
	if active, err := next.WriteFrame(func() error { return nil }); !active || err != nil {
		t.Fatalf("replacement WriteFrame = active:%v err:%v, want active true nil", active, err)
	}
	a.UnregisterPageView(next)
}
