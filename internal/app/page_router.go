package app

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

const (
	PageActionPush    = "push"
	PageActionReplace = "replace"
	PageActionCurrent = "current"

	PageStatusOK            = "ok"
	PageStatusAnchorMissing = "anchor_missing"
	PageStatusNotFound      = "not_found"
	PageStatusUnsaved       = "unsaved"
	PageStatusNoWindow      = "no_window"
	PageStatusNoResponse    = "no_response"

	pageViewIDMaxLen      = 128
	pageRouterURLMaxLen   = 2048
	pageCommandBuffer     = 16
	defaultPageRouterWait = 10 * time.Second
)

// PageViewCommand is one directed UI navigation command written only to the
// target window's SSE connection. It never enters the event bus.
type PageViewCommand struct {
	CommandID string
	Action    string
	To        string
}

// PageViewConnection is one registered SSE window adapter. Hub reads commands
// and writes each as an id-less ui.navigate frame; Done closes when the
// connection is replaced, unregistered, or the Hub shuts down.
type PageViewConnection struct {
	viewID    string
	commands  chan PageViewCommand
	done      chan struct{}
	closeOnce sync.Once
	// writeMu/closed serialize frame writes with close(). Once close returns,
	// no later WriteFrame can invoke its callback; an in-flight write finishes
	// before close returns.
	writeMu sync.Mutex
	closed  bool
}

// ViewID returns the registered window id.
func (c *PageViewConnection) ViewID() string { return c.viewID }

// Commands is the per-window directed command channel (buffer 16).
func (c *PageViewConnection) Commands() <-chan PageViewCommand { return c.commands }

// Done closes when this connection is no longer registered/active.
func (c *PageViewConnection) Done() <-chan struct{} { return c.done }

func (c *PageViewConnection) close() {
	c.closeOnce.Do(func() {
		c.writeMu.Lock()
		c.closed = true
		close(c.done)
		c.writeMu.Unlock()
	})
}

// WriteFrame runs fn while the connection is still active. It serializes with
// close and every other frame write: once close returns, WriteFrame reports
// active=false without invoking fn. If a write is already in flight, close
// waits for it to finish before returning.
func (c *PageViewConnection) WriteFrame(fn func() error) (bool, error) {
	if c == nil {
		return false, nil
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	if c.closed {
		return false, nil
	}
	if fn == nil {
		return true, nil
	}
	return true, fn()
}

// PageRouterResult is the result shape of the page_router MCP tool and the
// shared app use cases: status plus the target window's current/known URL.
type PageRouterResult struct {
	Status string `json:"status"`
	URL    string `json:"url"`
}

type pageRouterReply struct {
	Status string
	URL    string
}

type pendingPageCommand struct {
	viewID   string
	conn     *PageViewConnection
	result   chan pageRouterReply
	deadline time.Time
}

type pageRouterState struct {
	mu         sync.Mutex
	views      map[string]*PageViewConnection
	urls       map[string]string
	lastSpoken string
	pending    map[string]*pendingPageCommand
	timeout    time.Duration
}

func newPageRouterState(timeout time.Duration) *pageRouterState {
	if timeout <= 0 {
		timeout = defaultPageRouterWait
	}
	return &pageRouterState{
		views:   map[string]*PageViewConnection{},
		urls:    map[string]string{},
		pending: map[string]*pendingPageCommand{},
		timeout: timeout,
	}
}

// ValidatePageViewID validates an optional page view id: safe visible ASCII
// letters/digits plus '-', '_', '.', ':', length 1..128.
func ValidatePageViewID(viewID string) *shared.Error {
	if viewID == "" {
		return shared.BadArg("viewId is required")
	}
	if len(viewID) > pageViewIDMaxLen {
		return shared.BadArg("viewId is too long (max 128)")
	}
	for i := 0; i < len(viewID); i++ {
		c := viewID[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
			c == '-' || c == '_' || c == '.' || c == ':' {
			continue
		}
		return shared.BadArg("viewId contains invalid characters (allowed: letters, digits, -_.:)")
	}
	return nil
}

// ValidatePageRouterURL validates the Hub-internal path allowed for
// page_router.to and page command results. Empty is allowed only when
// allowEmpty is true (page command result url); otherwise it is required.
func ValidatePageRouterURL(raw string, allowEmpty bool) *shared.Error {
	if raw == "" {
		if allowEmpty {
			return nil
		}
		return shared.BadArg("to is required")
	}
	if len(raw) > pageRouterURLMaxLen {
		return shared.BadArg("to is too long (max 2048)")
	}
	for _, r := range raw {
		if r == '\\' {
			return shared.BadArg("to must not contain a backslash")
		}
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return shared.BadArg("to must not contain whitespace or control characters")
		}
	}
	if !strings.HasPrefix(raw, "/") {
		return shared.BadArg("to must be a Hub-internal path starting with /")
	}
	if strings.Contains(raw, "//") {
		return shared.BadArg("to must not contain //")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return shared.BadArg("to is not a valid URL path: " + err.Error())
	}
	if u.Scheme != "" || u.Host != "" || u.User != nil || u.Opaque != "" {
		return shared.BadArg("to must be a Hub-internal path, not an external URL")
	}
	if u.Path == "" || !strings.HasPrefix(u.Path, "/") {
		return shared.BadArg("to must be a Hub-internal path starting with /")
	}
	// Validate the percent-decoded path too, so encoded separators cannot
	// smuggle //, a backslash, or whitespace/control characters past the raw
	// checks. Query/fragment remain untouched.
	if strings.Contains(u.Path, "//") {
		return shared.BadArg("to must not contain //")
	}
	for _, r := range u.Path {
		if r == '\\' {
			return shared.BadArg("to must not contain a backslash")
		}
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return shared.BadArg("to must not contain whitespace or control characters")
		}
	}
	return nil
}

// RegisterPageView registers one SSE connection for viewID. A reconnect with
// the same viewID replaces the old connection; the replaced connection is
// closed and any pending command waiting on it is removed (no_response).
func (a *App) RegisterPageView(viewID string) (*PageViewConnection, *shared.Error) {
	if verr := ValidatePageViewID(viewID); verr != nil {
		return nil, verr
	}
	conn := &PageViewConnection{
		viewID:   viewID,
		commands: make(chan PageViewCommand, pageCommandBuffer),
		done:     make(chan struct{}),
	}
	st := a.pageRouter
	st.mu.Lock()
	old := st.views[viewID]
	st.views[viewID] = conn
	if old != nil {
		removePendingForConnLocked(st, old)
		// Close while still holding the lock so the replaced connection's SSE
		// loop cannot write one more already-queued command after this swap.
		old.close()
	}
	st.mu.Unlock()
	if old != nil {
		drainViewCommands(old)
	}
	return conn, nil
}

// UnregisterPageView removes conn only if it is still the registered
// connection for its viewID. An older connection finishing after a reconnect
// must never delete the replacement. URLs are dropped with the connection and
// pending commands waiting on it are removed.
func (a *App) UnregisterPageView(conn *PageViewConnection) {
	if conn == nil {
		return
	}
	st := a.pageRouter
	if st == nil {
		return
	}
	st.mu.Lock()
	if cur, ok := st.views[conn.viewID]; ok && cur == conn {
		delete(st.views, conn.viewID)
		delete(st.urls, conn.viewID)
	}
	removePendingForConnLocked(st, conn)
	conn.close()
	st.mu.Unlock()
	drainViewCommands(conn)
}

func drainViewCommands(conn *PageViewConnection) {
	for {
		select {
		case <-conn.commands:
		default:
			return
		}
	}
}

func removePendingForConnLocked(st *pageRouterState, conn *PageViewConnection) {
	for cmdID, p := range st.pending {
		if p.conn == conn {
			delete(st.pending, cmdID)
		}
	}
}

func (st *pageRouterState) targetLocked() *PageViewConnection {
	if st.lastSpoken != "" {
		if conn, ok := st.views[st.lastSpoken]; ok {
			return conn
		}
	}
	if len(st.views) == 1 {
		for _, conn := range st.views {
			return conn
		}
	}
	return nil
}

// RecordSpoken records the window where the Boss last spoke. The value is
// used by target selection only while that view still has an active SSE
// connection; otherwise the single-window fallback applies.
func (a *App) RecordSpoken(viewID string) {
	if ValidatePageViewID(viewID) != nil {
		return
	}
	st := a.pageRouter
	if st == nil {
		return
	}
	st.mu.Lock()
	st.lastSpoken = viewID
	st.mu.Unlock()
}

// RecordViewURL records the most recently known Hub URL for a registered
// window (Boss messages / page command results). Invalid ids/URLs and
// disconnected windows are ignored; unknown future values never create map
// entries.
func (a *App) RecordViewURL(viewID, rawURL string) {
	if ValidatePageViewID(viewID) != nil || ValidatePageRouterURL(rawURL, false) != nil {
		return
	}
	st := a.pageRouter
	if st == nil {
		return
	}
	st.mu.Lock()
	if _, ok := st.views[viewID]; ok {
		st.urls[viewID] = rawURL
	}
	st.mu.Unlock()
}

// PageRouterCurrent returns the current URL known for the target window
// without sending any SSE command. With no resolvable window the status is
// no_window and url is empty.
func (a *App) PageRouterCurrent() PageRouterResult {
	st := a.pageRouter
	if st == nil {
		return PageRouterResult{Status: PageStatusNoWindow, URL: ""}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	conn := st.targetLocked()
	if conn == nil {
		return PageRouterResult{Status: PageStatusNoWindow, URL: ""}
	}
	return PageRouterResult{Status: PageStatusOK, URL: st.urls[conn.viewID]}
}

// PageRouterNavigate performs push/replace: it resolves the target window,
// registers one pending command (commandId -> target view), non-blockingly
// enqueues the command on that window's channel, then waits up to the
// configured timeout (default 10s) for the result POST. It holds no DB
// transaction or global lock while waiting.
func (a *App) PageRouterNavigate(ctx context.Context, action, to string) PageRouterResult {
	if ctx == nil {
		ctx = context.Background()
	}
	st := a.pageRouter
	if st == nil {
		return PageRouterResult{Status: PageStatusNoWindow, URL: ""}
	}
	timeout := st.timeout
	if timeout <= 0 {
		timeout = defaultPageRouterWait
	}
	st.mu.Lock()
	target := st.targetLocked()
	if target == nil {
		st.mu.Unlock()
		return PageRouterResult{Status: PageStatusNoWindow, URL: ""}
	}
	fallbackURL := st.urls[target.viewID]
	cmdID := id.New("uicmd")
	deadline := time.Now().Add(timeout)
	pending := &pendingPageCommand{
		viewID:   target.viewID,
		conn:     target,
		result:   make(chan pageRouterReply, 1),
		deadline: deadline,
	}
	st.pending[cmdID] = pending
	cmd := PageViewCommand{CommandID: cmdID, Action: action, To: to}
	select {
	case target.commands <- cmd:
	default:
		delete(st.pending, cmdID)
		st.mu.Unlock()
		return PageRouterResult{Status: PageStatusNoWindow, URL: ""}
	}
	st.mu.Unlock()

	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()

	select {
	case reply := <-pending.result:
		outURL := reply.URL
		if outURL == "" {
			outURL = a.currentKnownViewURL(target.viewID, fallbackURL)
		}
		return PageRouterResult{Status: reply.Status, URL: outURL}
	case <-target.Done():
	case <-ctx.Done():
	case <-timer.C:
	}
	// Atomically decide pending ownership under the same st.mu SubmitPageResult
	// uses: if Submit accepted before us, consume its buffered reply; otherwise
	// remove the pending entry so any later Submit is rejected.
	return a.finishPageRouterWait(target, cmdID, pending, fallbackURL)
}

func (a *App) finishPageRouterWait(target *PageViewConnection, cmdID string, pending *pendingPageCommand, fallbackURL string) PageRouterResult {
	st := a.pageRouter
	if st == nil {
		return PageRouterResult{Status: PageStatusNoResponse, URL: fallbackURL}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	var reply pageRouterReply
	if cur, ok := st.pending[cmdID]; ok && cur == pending {
		delete(st.pending, cmdID)
		reply = pageRouterReply{Status: PageStatusNoResponse}
	} else {
		select {
		case reply = <-pending.result:
		default:
			reply = pageRouterReply{Status: PageStatusNoResponse}
		}
	}
	outURL := reply.URL
	if outURL == "" {
		if u := st.urls[target.viewID]; u != "" {
			outURL = u
		} else {
			outURL = fallbackURL
		}
	}
	return PageRouterResult{Status: reply.Status, URL: outURL}
}

func (a *App) currentKnownViewURL(viewID, fallback string) string {
	st := a.pageRouter
	if st == nil {
		return fallback
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if u := st.urls[viewID]; u != "" {
		return u
	}
	return fallback
}

// SubmitPageResult accepts one page result callback. Fields are validated
// (bad input returns BAD_ARG); then the command must still be waiting and
// belong to viewID. Unknown, timed-out, duplicate or wrong-window callbacks
// are ignored with accepted=false and no error. An accepted non-empty url
// updates that window's last known URL before waking the waiting tool call.
func (a *App) SubmitPageResult(commandID, viewID, status, rawURL string) (bool, *shared.Error) {
	if strings.TrimSpace(commandID) == "" {
		return false, shared.BadArg("commandId is required")
	}
	if verr := ValidatePageViewID(viewID); verr != nil {
		return false, verr
	}
	switch status {
	case PageStatusOK, PageStatusAnchorMissing, PageStatusNotFound, PageStatusUnsaved:
	default:
		return false, shared.BadArg("status must be ok, anchor_missing, not_found, or unsaved")
	}
	if verr := ValidatePageRouterURL(rawURL, true); verr != nil {
		return false, verr
	}
	st := a.pageRouter
	if st == nil {
		return false, nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	p, ok := st.pending[commandID]
	if !ok || p.viewID != viewID {
		return false, nil
	}
	if !p.deadline.IsZero() && !time.Now().Before(p.deadline) {
		delete(st.pending, commandID)
		return false, nil
	}
	if cur, ok := st.views[viewID]; !ok || cur != p.conn {
		delete(st.pending, commandID)
		return false, nil
	}
	delete(st.pending, commandID)
	if rawURL != "" {
		st.urls[viewID] = rawURL
	}
	select {
	case p.result <- pageRouterReply{Status: status, URL: rawURL}:
	default:
	}
	return true, nil
}

// closePageRouter clears all in-memory window state and wakes any pending
// waiters with no_response on Hub shutdown.
func (a *App) closePageRouter() {
	st := a.pageRouter
	if st == nil {
		return
	}
	st.mu.Lock()
	conns := make([]*PageViewConnection, 0, len(st.views))
	for _, conn := range st.views {
		conns = append(conns, conn)
	}
	st.views = map[string]*PageViewConnection{}
	st.urls = map[string]string{}
	st.pending = map[string]*pendingPageCommand{}
	st.lastSpoken = ""
	st.mu.Unlock()
	for _, conn := range conns {
		conn.close()
		drainViewCommands(conn)
	}
}

func registerPageRouterTools() {
	registerTool("page_router", "操作 Boss 当前页面（仅 CoS）：action=push（默认，打开新页）|replace|current；to 是 Hub 内部路径（单个 / 开头，禁止 //、scheme/host、反斜杠、空白/控制字符，≤2048，可带 ?query/#hash）。Boss 页面上下文不随消息送达：需要知道 Boss 当前页时先调 action=current（只读不发 SSE，返回 {status,url}），再按需 push/replace。push/replace 定向发给 Boss 最后说话窗口（否则仅唯一窗口），无 id、不入事件总线、不补发，等待页面回执最多 10 秒，返回 {status,url}（no_window/no_response 等）。", `{
		"type":"object","properties":{
			"action":{"type":"string","enum":["push","replace","current"],"description":"push（默认）| replace | current（只读查 Boss 当前页；页面上下文不随消息送达）"},
			"to":{"type":"string","description":"Hub 内部路径，如 /projects/p1/issues/i1#task-1"}
		},"additionalProperties":false}`, toolPageRouter)
}

func toolPageRouter(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Action *string `json:"action"`
		To     *string `json:"to"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleCoS {
		return nil, shared.ForbiddenTool("page_router is only allowed for the cos")
	}
	action := PageActionPush
	if args.Action != nil {
		action = *args.Action
	}
	to := ""
	hasTo := args.To != nil
	if hasTo {
		to = *args.To
	}
	switch action {
	case PageActionCurrent:
		if hasTo && to != "" {
			return nil, shared.BadArg("to must not be set for action current")
		}
		res := a.PageRouterCurrent()
		return map[string]any{"status": res.Status, "url": res.URL}, nil
	case PageActionPush, PageActionReplace:
		if !hasTo || to == "" {
			return nil, shared.BadArg("to is required for push/replace")
		}
		if verr := ValidatePageRouterURL(to, false); verr != nil {
			return nil, verr
		}
		res := a.PageRouterNavigate(ctx, action, to)
		return map[string]any{"status": res.Status, "url": res.URL}, nil
	default:
		return nil, shared.BadArg("action must be push, replace, or current")
	}
}
