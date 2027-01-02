// Command fakeopencode is a test double for OpenCode v2's persistent server
// (`opencode serve --stdio`). It implements the subset of the v2 HTTP+SSE API
// the persistent driver uses, so adapter tests can assert process lifecycle,
// session continuity, event mapping, steering, interrupts, permissions and
// config isolation without touching the real CLI or the network.
//
// Env knobs:
//
//	FAKE_OPENCODE_RECORD=<path>     append one JSON record per API interaction
//	FAKE_OPENCODE_SLEEP_MS=<n>      delay before a turn produces its reply
//	FAKE_OPENCODE_SLEEP_FILE=<path> per-turn delay ms, re-read for each turn
//	                               (overrides FAKE_OPENCODE_SLEEP_MS while readable)
//	FAKE_OPENCODE_PROGRESS_MS=<n>   with SLEEP_MS: emit a meaningful progress event every n ms while the turn runs
//	FAKE_OPENCODE_PROGRESS_KIND=<k> progress event kind: text|tool|usage|permission (default text)
//	FAKE_OPENCODE_FOREIGN_PROGRESS_MS=<n> while a hung turn is silent, emit text deltas for an unrelated session every n ms
//	FAKE_OPENCODE_HANG_FIRST=1      first prompt hangs until interrupted
//	FAKE_OPENCODE_CRASH_ON_PROMPT=1 exit the server when a prompt starts
//	FAKE_OPENCODE_ERROR=<kind>      free-limit|quota|auth|model (structured failure)
//	FAKE_OPENCODE_ERROR_ONCE=1      only the first turn returns the error
//	FAKE_OPENCODE_TOOL=1            emit tool events (also: prompt contains USE_TOOL)
//	FAKE_OPENCODE_TOOL_FAIL=1       emit session.tool.failed instead of success
//	FAKE_OPENCODE_USAGE_TURNS=<json> per-turn session-cumulative tokens JSON object array (index turnNo-1;
//	                               null skips usage for that turn)
//	FAKE_OPENCODE_NO_USAGE=1        emit no session.usage.updated events
//	FAKE_OPENCODE_ASK_PERMISSION=1  emit permission.asked and wait for the reply
//	FAKE_OPENCODE_PERM_ACTION=<a>   action for the asked permission
//	FAKE_OPENCODE_PERM_RESOURCE=<r> resource for the asked permission
//	FAKE_OPENCODE_PROMPT_DELAY_MS=<n>  hold POST /prompt before accepting it (a cancelled request is abandoned)
//	FAKE_OPENCODE_PROMPT_DELAY_FILE=<path> per-request delay ms, re-read for each prompt
//	FAKE_OPENCODE_PROMPT_FAIL_ONCE=1   first POST /prompt returns HTTP 500 without accepting it
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type record map[string]any

type persisted struct {
	Sessions map[string]*fakeSession `json:"sessions"`
	Counters map[string]int          `json:"counters"`
}

type fakeSession struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Turns int    `json:"turns"`
}

type fakePromptItem struct {
	sessionID string
	response  []byte
}

type fakeServer struct {
	mu         sync.Mutex
	state      persisted
	statePath  string
	recordPath string
	clients    map[chan []byte]bool
	running    map[string]*runningTurn
	pending    map[string]chan string
	// prompts maps a prompt idempotency id to the original accepted item so a
	// retried POST /prompt with the same id returns it instead of adding a
	// second message/turn (mirrors OpenCode v2 session.prompt `id` semantics).
	prompts  map[string]fakePromptItem
	eventSeq int
}

type runningTurn struct {
	interrupt chan struct{}
	once      sync.Once
}

func main() {
	if len(os.Args) >= 2 && (os.Args[1] == "--version" || os.Args[1] == "-v") {
		fmt.Println("opencode v2.6.0 (fake)")
		return
	}
	if len(os.Args) < 2 || os.Args[1] != "serve" {
		fmt.Fprintln(os.Stderr, "fakeopencode: only `serve --stdio` is implemented")
		os.Exit(2)
	}
	args := os.Args[1:]
	if !hasFlag(args, "--stdio") {
		fmt.Fprintln(os.Stderr, "fakeopencode: serve requires --stdio")
		os.Exit(2)
	}
	srv := newFakeServer()
	srv.record(record{
		"type": "server_start", "pid": os.Getpid(), "args": args,
		"cwd": cwd(), "env": selectedEnv(),
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, "fakeopencode: listen:", err)
		os.Exit(1)
	}
	url := "http://" + ln.Addr().String()
	fmt.Println(`{"url":"` + url + `"}`)

	httpSrv := &http.Server{Handler: srv}
	go func() { _ = httpSrv.Serve(ln) }()

	// stdio lifecycle: the real v2 server exits when its stdin closes.
	_, _ = bufio.NewReader(os.Stdin).ReadBytes(0)
	_ = httpSrv.Close()
	_ = ln.Close()
	os.Exit(0)
}

func hasFlag(args []string, flag string) bool {
	for _, a := range args {
		if a == flag {
			return true
		}
	}
	return false
}

func cwd() string {
	dir, _ := os.Getwd()
	return dir
}

func selectedEnv() map[string]string {
	out := map[string]string{}
	for _, key := range []string{
		"HOME", "PWD", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME",
		"OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_DISABLE_PROJECT_CONFIG",
		"OPENCODE_DISABLE_AUTOUPDATE", "AG_AGENT_TOKEN", "AG_AGENT_DIR", "OPENCODE_API_KEY",
		"OPENCODE_PASSWORD",
	} {
		value := os.Getenv(key)
		if key == "OPENCODE_PASSWORD" {
			// Never write the password literal into records: tests only assert it is set.
			out["OPENCODE_PASSWORD_SET"] = strconv.FormatBool(value != "")
			continue
		}
		if key == "OPENCODE_API_KEY" {
			out["OPENCODE_API_KEY_SET"] = strconv.FormatBool(value != "")
			continue
		}
		out[key] = value
	}
	return out
}

func newFakeServer() *fakeServer {
	home := os.Getenv("HOME")
	s := &fakeServer{
		statePath:  filepath.Join(home, "fake-opencode-state.json"),
		recordPath: os.Getenv("FAKE_OPENCODE_RECORD"),
		clients:    map[chan []byte]bool{},
		running:    map[string]*runningTurn{},
		pending:    map[string]chan string{},
		prompts:    map[string]fakePromptItem{},
		state:      persisted{Sessions: map[string]*fakeSession{}, Counters: map[string]int{}},
	}
	if data, err := os.ReadFile(s.statePath); err == nil {
		_ = json.Unmarshal(data, &s.state)
	}
	if s.state.Sessions == nil {
		s.state.Sessions = map[string]*fakeSession{}
	}
	if s.state.Counters == nil {
		s.state.Counters = map[string]int{}
	}
	return s
}

func (s *fakeServer) record(rec record) {
	if s.recordPath == "" {
		return
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return
	}
	f, err := os.OpenFile(s.recordPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(data, '\n'))
	_ = f.Close()
}

func (s *fakeServer) saveLocked() {
	data, err := json.Marshal(s.state)
	if err == nil {
		_ = os.WriteFile(s.statePath, data, 0o600)
	}
}

func (s *fakeServer) bumpCounter(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Counters[key]++
	s.saveLocked()
	return s.state.Counters[key]
}

// ---------------------------------------------------------------------------
// SSE fanout
// ---------------------------------------------------------------------------

func (s *fakeServer) emit(sessionID, typ string, data map[string]any) {
	s.mu.Lock()
	s.eventSeq++
	ev := map[string]any{"id": fmt.Sprintf("evt_fake_%d", s.eventSeq), "type": typ, "data": data}
	payload, _ := json.Marshal(ev)
	// Real v2 encodes the event as a JSON string inside the SSE data field.
	encoded, _ := json.Marshal(string(payload))
	frame := append(append([]byte("data: "), encoded...), '\n', '\n')
	for ch := range s.clients {
		select {
		case ch <- frame:
		default:
		}
	}
	s.mu.Unlock()
}

func (s *fakeServer) serveEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no flusher", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	ch := make(chan []byte, 256)
	s.mu.Lock()
	s.clients[ch] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, ch)
		s.mu.Unlock()
	}()
	_, _ = w.Write([]byte(": connected\n\n"))
	flusher.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case frame := <-ch:
			if _, err := w.Write(frame); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// ---------------------------------------------------------------------------
// HTTP API
// ---------------------------------------------------------------------------

func (s *fakeServer) authOK(r *http.Request) bool {
	user, pass, ok := r.BasicAuth()
	return ok && user == "opencode" && pass == os.Getenv("OPENCODE_PASSWORD")
}

func (s *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if !s.authOK(r) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"_tag":"UnauthorizedError","message":"Authentication required"}`))
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/")
	parts := strings.Split(path, "/")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/api/event":
		s.serveEvents(w, r)
	case r.Method == http.MethodPost && path == "session":
		s.handleCreateSession(w, r)
	case len(parts) == 2 && parts[0] == "session" && r.Method == http.MethodGet:
		s.handleGetSession(w, r, parts[1])
	case len(parts) == 3 && parts[0] == "session" && parts[2] == "model" && r.Method == http.MethodPost:
		s.handleSessionModel(w, r, parts[1])
	case len(parts) == 3 && parts[0] == "session" && parts[2] == "prompt" && r.Method == http.MethodPost:
		s.handlePrompt(w, r, parts[1])
	case len(parts) == 3 && parts[0] == "session" && parts[2] == "interrupt" && r.Method == http.MethodPost:
		s.handleInterrupt(w, r, parts[1])
	case len(parts) == 3 && parts[0] == "session" && parts[2] == "compact" && r.Method == http.MethodPost:
		s.handleCompact(w, r, parts[1])
	case len(parts) == 5 && parts[0] == "session" && parts[2] == "permission" && parts[4] == "reply" && r.Method == http.MethodPost:
		s.handlePermissionReply(w, r, parts[1], parts[3])
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"_tag":"NotFoundError","message":"not found"}`))
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// handleSessionModel mirrors POST /api/session/{id}/model (session.switchModel):
// 204 on success. The fake records the switch so tests can assert it.
func (s *fakeServer) handleSessionModel(w http.ResponseWriter, r *http.Request, sid string) {
	var req struct {
		Model struct {
			ID         string `json:"id"`
			ProviderID string `json:"providerID"`
		} `json:"model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Model.ID == "" || req.Model.ProviderID == "" {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"_tag":"InvalidRequestError","message":"model is required"}`))
		return
	}
	s.record(record{"type": "session_model_switch", "sessionID": sid, "id": req.Model.ID, "providerID": req.Model.ProviderID})
	w.WriteHeader(http.StatusNoContent)
}

func (s *fakeServer) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID          string           `json:"id"`
		Title       string           `json:"title"`
		Model       map[string]any   `json:"model"`
		Location    map[string]any   `json:"location"`
		Permissions []map[string]any `json:"permissions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.record(record{"type": "session_create", "id": req.ID, "title": req.Title,
		"model": req.Model, "location": req.Location, "permissions": req.Permissions})
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.state.Sessions[req.ID]
	if !ok || req.ID == "" {
		id := req.ID
		if id == "" {
			s.state.Counters["session"]++
			id = fmt.Sprintf("ses_fake_%d_%d", os.Getpid(), s.state.Counters["session"])
		}
		sess = &fakeSession{ID: id, Title: req.Title}
		s.state.Sessions[id] = sess
		s.saveLocked()
	} else if req.Title != "" {
		sess.Title = req.Title
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"id": sess.ID, "title": sess.Title, "model": req.Model, "permissions": req.Permissions,
		"location": req.Location, "cost": 0,
	}})
}

func (s *fakeServer) handleGetSession(w http.ResponseWriter, r *http.Request, sid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.state.Sessions[sid]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"id": sess.ID, "title": sess.Title}})
}

func (s *fakeServer) handlePrompt(w http.ResponseWriter, r *http.Request, sid string) {
	var req struct {
		ID       string `json:"id"`
		Text     string `json:"text"`
		Delivery string `json:"delivery"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if req.Delivery == "" {
		req.Delivery = "steer"
	}
	s.mu.Lock()
	_, sessionOK := s.state.Sessions[sid]
	s.mu.Unlock()
	if !sessionOK {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"_tag":"SessionNotFoundError","message":"session not found"}`))
		return
	}
	s.record(record{"type": "prompt_received", "sessionID": sid, "id": req.ID, "text": req.Text, "delivery": req.Delivery})
	if ms := promptDelayMs(); ms > 0 {
		timer := time.NewTimer(time.Duration(ms) * time.Millisecond)
		select {
		case <-timer.C:
		case <-r.Context().Done():
			timer.Stop()
			s.record(record{"type": "prompt_abandoned", "sessionID": sid, "id": req.ID, "text": req.Text})
			return
		}
	}
	if os.Getenv("FAKE_OPENCODE_PROMPT_FAIL_ONCE") == "1" && s.bumpCounter("prompt_fail") == 1 {
		s.record(record{"type": "prompt_failed", "sessionID": sid, "id": req.ID, "text": req.Text, "delivery": req.Delivery})
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"_tag":"InternalError","message":"prompt failed once"}`))
		return
	}
	if req.ID != "" {
		s.mu.Lock()
		item, exists := s.prompts[req.ID]
		s.mu.Unlock()
		if exists {
			if item.sessionID != sid {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"_tag":"ConflictError","message":"prompt id already used in another session"}`))
				return
			}
			s.record(record{"type": "prompt_dedupe", "sessionID": sid, "id": req.ID, "text": req.Text, "delivery": req.Delivery})
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(item.response)
			return
		}
	}
	s.mu.Lock()
	sess, ok := s.state.Sessions[sid]
	if !ok {
		s.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"_tag":"SessionNotFoundError","message":"session not found"}`))
		return
	}
	rt := s.running[sid]
	steer := req.Delivery == "steer" && rt != nil
	s.record(record{"type": "prompt", "sessionID": sid, "id": req.ID, "text": req.Text, "delivery": req.Delivery, "steered": steer})
	msgID := fmt.Sprintf("msg_fake_%d", time.Now().UnixNano())
	body, _ := json.Marshal(map[string]any{"data": map[string]any{
		"id": msgID, "sessionID": sid, "type": "user",
		"payload": map[string]any{"text": req.Text}, "delivery": req.Delivery,
	}})
	body = append(body, '\n')
	if req.ID != "" {
		s.prompts[req.ID] = fakePromptItem{sessionID: sid, response: body}
	}
	if steer {
		s.mu.Unlock()
		s.emit(sid, "session.inbox.enqueued", map[string]any{"sessionID": sid, "inboxID": msgID, "item": map[string]any{"type": "user", "payload": map[string]any{"text": req.Text}, "delivery": "steer"}})
		s.emit(sid, "session.inbox.delivered", map[string]any{"sessionID": sid, "inboxID": msgID})
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
		return
	}
	sess.Turns++
	turnNo := sess.Turns
	s.state.Sessions[sid] = sess
	s.saveLocked()
	rt = &runningTurn{interrupt: make(chan struct{})}
	s.running[sid] = rt
	s.mu.Unlock()
	go s.runTurn(sid, req.Text, turnNo, rt)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// promptDelayMs returns the artificial delay before accepting a prompt: the
// value in FAKE_OPENCODE_PROMPT_DELAY_FILE (re-read per request) else
// FAKE_OPENCODE_PROMPT_DELAY_MS.
func promptDelayMs() int {
	if path := os.Getenv("FAKE_OPENCODE_PROMPT_DELAY_FILE"); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			if ms, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				return ms
			}
		}
	}
	return envInt("FAKE_OPENCODE_PROMPT_DELAY_MS")
}

func (s *fakeServer) handleInterrupt(w http.ResponseWriter, r *http.Request, sid string) {
	s.record(record{"type": "interrupt", "sessionID": sid})
	s.mu.Lock()
	rt := s.running[sid]
	s.mu.Unlock()
	if rt != nil {
		rt.once.Do(func() { close(rt.interrupt) })
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"sessionID": sid}})
}

// handleCompact mirrors POST /api/session/{id}/compact (session.compact): it
// accepts a Session.Inbox.Compaction item (200) and then reports the
// summarisation over SSE as session.compaction.started / .delta / .ended, or
// session.compaction.failed.
//
// Env knobs:
//
//	FAKE_OPENCODE_COMPACT_ERROR=1      reject the request with HTTP 500
//	FAKE_OPENCODE_COMPACT_FAIL=1       emit session.compaction.failed
//	FAKE_OPENCODE_COMPACT_HANG=1       accept but never emit ended/failed
//	FAKE_OPENCODE_COMPACT_HOLD_MS=<n>  delay before emitting the compaction events
func (s *fakeServer) handleCompact(w http.ResponseWriter, r *http.Request, sid string) {
	s.record(record{"type": "session_compact", "sessionID": sid})
	s.mu.Lock()
	_, sessionOK := s.state.Sessions[sid]
	s.mu.Unlock()
	if !sessionOK {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"_tag":"SessionNotFoundError","message":"session not found"}`))
		return
	}
	if os.Getenv("FAKE_OPENCODE_COMPACT_ERROR") == "1" {
		s.record(record{"type": "session_compact_rejected", "sessionID": sid})
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"_tag":"InternalError","message":"compact rejected"}`))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{
		"id": "msg_compact_fake", "sessionID": sid, "type": "compaction",
		"payload": map[string]any{}, "delivery": "steer",
	}})
	go func() {
		if ms := envInt("FAKE_OPENCODE_COMPACT_HOLD_MS"); ms > 0 {
			time.Sleep(time.Duration(ms) * time.Millisecond)
		}
		s.emit(sid, "session.compaction.started", map[string]any{
			"sessionID": sid, "reason": "manual", "inputID": "msg_compact_fake",
		})
		if os.Getenv("FAKE_OPENCODE_COMPACT_HANG") == "1" {
			return
		}
		if os.Getenv("FAKE_OPENCODE_COMPACT_FAIL") == "1" {
			s.emit(sid, "session.compaction.failed", map[string]any{
				"sessionID": sid, "reason": "manual",
				"error": map[string]any{"type": "compaction.failed", "message": "summarisation failed"},
			})
			return
		}
		s.emit(sid, "session.compaction.delta", map[string]any{"sessionID": sid, "text": "## summary"})
		s.emit(sid, "session.compaction.ended", map[string]any{
			"sessionID": sid, "reason": "manual", "model": map[string]any{"providerID": "opencode", "id": "fake"},
			"text": "## summary",
		})
	}()
}

func (s *fakeServer) handlePermissionReply(w http.ResponseWriter, r *http.Request, sid, requestID string) {
	var req struct {
		Decision string `json:"decision"`
		Message  string `json:"message"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.record(record{"type": "permission_reply", "sessionID": sid, "requestID": requestID, "decision": req.Decision})
	s.mu.Lock()
	ch := s.pending[requestID]
	delete(s.pending, requestID)
	s.mu.Unlock()
	if ch != nil {
		select {
		case ch <- req.Decision:
		default:
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------------------------------------------------------------------------
// turn execution
// ---------------------------------------------------------------------------

func envInt(key string) int {
	n, _ := strconv.Atoi(os.Getenv(key))
	return n
}

// sleepDurationMs returns the reply delay for the next turn: the value in
// FAKE_OPENCODE_SLEEP_FILE (re-read per turn, so tests can hold one turn and
// release the next) else FAKE_OPENCODE_SLEEP_MS.
func sleepDurationMs() int {
	if path := os.Getenv("FAKE_OPENCODE_SLEEP_FILE"); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			if ms, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil {
				return ms
			}
		}
	}
	return envInt("FAKE_OPENCODE_SLEEP_MS")
}

func (s *fakeServer) runTurn(sid, text string, turnNo int, rt *runningTurn) {
	defer func() {
		s.mu.Lock()
		if s.running[sid] == rt {
			delete(s.running, sid)
		}
		s.mu.Unlock()
	}()
	s.emit(sid, "session.execution.started", map[string]any{"sessionID": sid})
	s.emit(sid, "session.step.started", map[string]any{"sessionID": sid})

	if kind := os.Getenv("FAKE_OPENCODE_ERROR"); kind != "" {
		once := os.Getenv("FAKE_OPENCODE_ERROR_ONCE") == "1"
		if !once || s.bumpCounter("error_"+kind) == 1 {
			typ, status, msg := "provider.quota", 429, "quota exhausted"
			switch kind {
			case "free-limit":
				typ, status, msg = "provider.free-limit", 429, "Free usage limit reached"
			case "auth":
				typ, status, msg = "provider.auth", 401, "invalid API key"
			case "model":
				typ, status, msg = "provider.model-not-found", 404, "model not found"
			}
			er := map[string]any{"type": typ, "status": status, "message": msg}
			s.emit(sid, "session.step.failed", map[string]any{"sessionID": sid, "error": er})
			s.emit(sid, "session.execution.failed", map[string]any{"sessionID": sid, "error": er})
			return
		}
	}
	if os.Getenv("FAKE_OPENCODE_CRASH_ON_PROMPT") == "1" {
		// Give the prompt HTTP response a moment to reach the driver before the
		// server dies. Otherwise the driver may legitimately see the request
		// fail with EOF (before an active turn exists) instead of observing an
		// active turn that dies with RUNTIME_EXIT; the latter is what this
		// fixture is meant to exercise.
		time.Sleep(200 * time.Millisecond)
		os.Exit(2)
	}
	if os.Getenv("FAKE_OPENCODE_HANG_FIRST") == "1" && s.bumpCounter("hang") == 1 {
		s.hangTurn(sid, rt)
		return
	}
	if ms := sleepDurationMs(); ms > 0 {
		if s.sleepWithProgress(sid, time.Duration(ms)*time.Millisecond, rt) {
			return
		}
	}
	prefix := ""
	if os.Getenv("FAKE_OPENCODE_ASK_PERMISSION") == "1" || strings.Contains(text, "ASK_PERMISSION") {
		action := os.Getenv("FAKE_OPENCODE_PERM_ACTION")
		if action == "" {
			action = "platform_room_say"
		}
		resource := os.Getenv("FAKE_OPENCODE_PERM_RESOURCE")
		if resource == "" {
			resource = "room_say"
		}
		requestID := fmt.Sprintf("per_%d", time.Now().UnixNano())
		ch := make(chan string, 1)
		s.mu.Lock()
		s.pending[requestID] = ch
		s.mu.Unlock()
		s.emit(sid, "permission.asked", map[string]any{
			"id": requestID, "sessionID": sid, "action": action, "resources": []string{resource},
			"metadata": map[string]any{}, "source": map[string]any{"type": "tool", "messageID": "msg_fake", "id": "call-perm"},
		})
		decision := "reject"
		select {
		case decision = <-ch:
		case <-time.After(10 * time.Second):
		case <-rt.interrupt:
			s.emit(sid, "session.execution.interrupted", map[string]any{"sessionID": sid, "reason": "user"})
			return
		}
		s.emit(sid, "permission.replied", map[string]any{"sessionID": sid, "requestID": requestID, "reply": decision})
		prefix += "permission=" + decision + "; "
	}
	if os.Getenv("FAKE_OPENCODE_TOOL") == "1" || strings.Contains(text, "USE_TOOL") {
		s.emit(sid, "session.tool.input.started", map[string]any{"sessionID": sid, "assistantMessageID": "msg_fake_asst", "id": "call-1", "name": "platform_room_say"})
		s.emit(sid, "session.tool.called", map[string]any{"sessionID": sid, "assistantMessageID": "msg_fake_asst", "id": "call-1", "input": map[string]any{"text": "hi"}, "executed": true})
		if os.Getenv("FAKE_OPENCODE_TOOL_FAIL") == "1" {
			s.emit(sid, "session.tool.failed", map[string]any{"sessionID": sid, "assistantMessageID": "msg_fake_asst", "id": "call-1", "error": map[string]any{"type": "tool.error", "message": "boom"}, "executed": false})
			prefix += "tool=failed; "
		} else {
			s.emit(sid, "session.tool.success", map[string]any{"sessionID": sid, "assistantMessageID": "msg_fake_asst", "id": "call-1", "content": []any{"ok"}, "executed": true})
			prefix += "tool=platform_room_say; "
		}
	}
	reply := fmt.Sprintf("%sturn=%d; session=%s; echo=%s", prefix, turnNo, sid, text)
	cut := len(reply) / 2
	if cut == 0 {
		cut = len(reply)
	}
	s.emit(sid, "session.text.delta", map[string]any{"sessionID": sid, "assistantMessageID": "msg_fake_asst", "ordinal": 0, "delta": reply[:cut]})
	s.emit(sid, "session.text.delta", map[string]any{"sessionID": sid, "assistantMessageID": "msg_fake_asst", "ordinal": 1, "delta": reply[cut:]})
	if tokens, ok := usageTokens(sid, turnNo); ok {
		s.emit(sid, "session.usage.updated", map[string]any{"sessionID": sid, "cost": 0, "tokens": tokens})
	}
	s.emit(sid, "session.execution.succeeded", map[string]any{"sessionID": sid})
}

// usageTokens returns the session-cumulative tokens reported at the end of
// turnNo, matching OpenCode v2.6.0 (tokens are cumulative per session).
func usageTokens(sid string, turnNo int) (map[string]any, bool) {
	if os.Getenv("FAKE_OPENCODE_NO_USAGE") == "1" {
		return nil, false
	}
	if raw := os.Getenv("FAKE_OPENCODE_USAGE_TURNS"); raw != "" {
		var turns []json.RawMessage
		if json.Unmarshal([]byte(raw), &turns) == nil && turnNo >= 1 && turnNo <= len(turns) {
			if string(turns[turnNo-1]) == "null" {
				return nil, false
			}
			var tokens map[string]any
			if json.Unmarshal(turns[turnNo-1], &tokens) == nil && tokens != nil {
				return tokens, true
			}
		}
	}
	return map[string]any{
		"input": 12 * turnNo, "output": 6 * turnNo, "reasoning": 0,
		"cache": map[string]any{"read": 0, "write": 0},
	}, true
}

// hangTurn simulates a stalled turn that never completes on its own and
// returns after emitting session.execution.interrupted when interrupted. With
// FAKE_OPENCODE_FOREIGN_PROGRESS_MS set it periodically emits text deltas for
// an unrelated session to prove foreign-session events cannot keep the turn
// alive.
func (s *fakeServer) hangTurn(sid string, rt *runningTurn) {
	foreign := envInt("FAKE_OPENCODE_FOREIGN_PROGRESS_MS")
	var tick <-chan time.Time
	if foreign > 0 {
		ticker := time.NewTicker(time.Duration(foreign) * time.Millisecond)
		defer ticker.Stop()
		tick = ticker.C
	}
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	seq := 0
	for {
		select {
		case <-rt.interrupt:
			s.emit(sid, "session.execution.interrupted", map[string]any{"sessionID": sid, "reason": "user"})
			return
		case <-tick:
			seq++
			s.emit("ses_foreign_progress", "session.text.delta", map[string]any{
				"sessionID": "ses_foreign_progress", "assistantMessageID": "msg_foreign",
				"ordinal": seq, "delta": fmt.Sprintf("foreign-%d ", seq),
			})
		case <-deadline.C:
			s.emit(sid, "session.execution.interrupted", map[string]any{"sessionID": sid, "reason": "inactivity"})
			return
		}
	}
}

// sleepWithProgress waits for total while emitting progress events at
// FAKE_OPENCODE_PROGRESS_MS intervals (when set), then returns so runTurn can
// emit the final reply. Tests use it to make a turn run longer than the
// configured timeout while still reporting continuous activity. Like the real
// server, a held turn honours the interrupt: it returns true after emitting
// session.execution.interrupted so runTurn does not emit a reply.
func (s *fakeServer) sleepWithProgress(sid string, total time.Duration, rt *runningTurn) bool {
	var interrupt <-chan struct{}
	if rt != nil {
		interrupt = rt.interrupt
	}
	interval := time.Duration(envInt("FAKE_OPENCODE_PROGRESS_MS")) * time.Millisecond
	if interval <= 0 {
		select {
		case <-time.After(total):
			return false
		case <-interrupt:
			s.emit(sid, "session.execution.interrupted", map[string]any{"sessionID": sid, "reason": "user"})
			return true
		}
	}
	kind := os.Getenv("FAKE_OPENCODE_PROGRESS_KIND")
	if kind == "" {
		kind = "text"
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	deadline := time.NewTimer(total)
	defer deadline.Stop()
	seq := 0
	for {
		select {
		case <-deadline.C:
			return false
		case <-ticker.C:
			seq++
			s.emitProgress(sid, kind, seq)
		case <-interrupt:
			s.emit(sid, "session.execution.interrupted", map[string]any{"sessionID": sid, "reason": "user"})
			return true
		}
	}
}

// emitProgress emits one meaningful progress event for an active turn, of a
// kind the driver treats as progress: output text, tool lifecycle, usage, or
// a permission request.
func (s *fakeServer) emitProgress(sid, kind string, seq int) {
	switch kind {
	case "tool":
		id := fmt.Sprintf("call-progress-%d", seq)
		s.emit(sid, "session.tool.input.started", map[string]any{
			"sessionID": sid, "assistantMessageID": "msg_progress", "id": id, "name": "platform_room_say",
		})
		s.emit(sid, "session.tool.called", map[string]any{
			"sessionID": sid, "assistantMessageID": "msg_progress", "id": id,
			"input": map[string]any{"text": "progress"}, "executed": true,
		})
		s.emit(sid, "session.tool.success", map[string]any{
			"sessionID": sid, "assistantMessageID": "msg_progress", "id": id,
			"content": []any{"ok"}, "executed": true,
		})
	case "usage":
		s.emit(sid, "session.usage.updated", map[string]any{
			"sessionID": sid, "cost": 0,
			"tokens": map[string]any{"input": 12, "output": 6, "reasoning": 0, "cache": map[string]any{"read": 0, "write": 0}},
		})
	case "permission":
		requestID := fmt.Sprintf("per_progress_%d", seq)
		s.emit(sid, "permission.asked", map[string]any{
			"id": requestID, "sessionID": sid, "action": "platform_room_say", "resources": []string{"room_say"},
			"metadata": map[string]any{}, "source": map[string]any{"type": "tool", "messageID": "msg_progress", "id": "call-perm-progress"},
		})
	default:
		s.emit(sid, "session.text.delta", map[string]any{
			"sessionID": sid, "assistantMessageID": "msg_progress", "ordinal": seq,
			"delta": fmt.Sprintf("progress-%d ", seq),
		})
	}
}
