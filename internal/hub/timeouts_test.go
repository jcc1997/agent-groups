package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

func rawRequestHost(t *testing.T, baseURL string) string {
	t.Helper()
	u, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	return u.Host
}

// postPartialSlowBody opens a raw TCP connection, sends headers plus a partial
// JSON body and never finishes it, returning the parsed HTTP response.
func postPartialSlowBody(t *testing.T, baseURL, path, bearer string, declaredLen int, sent []byte, wait time.Duration) (*http.Response, error) {
	t.Helper()
	host := rawRequestHost(t, baseURL)
	conn, err := net.DialTimeout("tcp", host, time.Second)
	if err != nil {
		t.Fatalf("dial hub: %v", err)
	}
	defer conn.Close()
	head := fmt.Sprintf("POST %s HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\n", path, host)
	if bearer != "" {
		head += "Authorization: Bearer " + bearer + "\r\n"
	}
	head += fmt.Sprintf("Content-Length: %d\r\n\r\n", declaredLen)
	if _, err := conn.Write([]byte(head)); err != nil {
		t.Fatalf("write request head: %v", err)
	}
	if _, err := conn.Write(sent); err != nil {
		t.Fatalf("write partial body: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	br := bufio.NewReader(conn)
	return http.ReadResponse(br, &http.Request{Method: http.MethodPost})
}

// SEC-7: a slow / partially sent request body is cut by the read deadline and
// answered with 408 JSON instead of pinning the handler goroutine forever.
func TestSlowRequestBodyTimesOutWith408(t *testing.T) {
	env := newTestEnv(t)
	env.hub.bodyReadTimeout = 120 * time.Millisecond

	resp, err := postPartialSlowBody(t, env.server.URL, "/api/v1/nodes/join", "", 64, []byte(`{"token":"`), 2*time.Second)
	if err != nil {
		t.Fatalf("slow body was not answered with a timeout: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusRequestTimeout {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("slow body status = %d headers=%v body=%s, want 408", resp.StatusCode, resp.Header, raw)
	}
	raw, _ := io.ReadAll(resp.Body)
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("decode 408 body %q: %v", raw, err)
	}
	errObj, _ := decoded["error"].(map[string]any)
	if errObj["code"] != shared.CodeRequestTimeout {
		t.Fatalf("error code = %v, want %s", errObj["code"], shared.CodeRequestTimeout)
	}
}

// SEC-7: the tight default body deadline must not cut a legitimately slow
// image upload; the upload route uses its own longer body-read budget.
func TestSlowImageUploadNotCutByDefaultBodyTimeout(t *testing.T) {
	env := newTestEnv(t)
	env.hub.bodyReadTimeout = 60 * time.Millisecond
	env.hub.uploadBodyReadTimeout = 2 * time.Second

	data := pngPayload(64, 'p')
	host := rawRequestHost(t, env.server.URL)
	conn, err := net.DialTimeout("tcp", host, time.Second)
	if err != nil {
		t.Fatalf("dial hub: %v", err)
	}
	defer conn.Close()
	head := fmt.Sprintf("POST /api/v1/images HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nContent-Length: %d\r\nContent-Type: image/png\r\n\r\n",
		host, env.boss, len(data))
	if _, err := conn.Write([]byte(head)); err != nil {
		t.Fatalf("write head: %v", err)
	}
	// Pause longer than the default JSON body timeout, then finish the upload.
	if _, err := conn.Write(data[:8]); err != nil {
		t.Fatalf("write partial upload: %v", err)
	}
	time.Sleep(180 * time.Millisecond)
	if _, err := conn.Write(data[8:]); err != nil {
		t.Fatalf("write rest of upload: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodPost})
	if err != nil {
		t.Fatalf("slow upload response: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("slow upload status = %d body=%s", resp.StatusCode, raw)
	}
}

// SEC-7: a handler that exceeds its deadline gets a bounded 503 JSON TIMEOUT
// response (with security headers) whether it cooperates with ctx or not.
func TestHandlerTimeoutReturns503(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(canceled chan<- struct{}, release <-chan struct{}) http.HandlerFunc
	}{
		{
			name: "non-cooperative",
			run: func(canceled chan<- struct{}, release <-chan struct{}) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					<-release
				}
			},
		},
		{
			name: "cooperative",
			run: func(canceled chan<- struct{}, release <-chan struct{}) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					<-r.Context().Done()
					select {
					case canceled <- struct{}{}:
					default:
					}
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(Deps{})
			s.requestTimeout = 120 * time.Millisecond
			release := make(chan struct{})
			defer close(release)
			canceled := make(chan struct{}, 1)
			h := securityHeaders(s.requestTimeouts(tc.run(canceled, release)))
			ts := httptest.NewServer(h)
			defer ts.Close()

			client := &http.Client{Timeout: 2 * time.Second}
			resp, err := client.Get(ts.URL + "/api/v1/agents")
			if err != nil {
				t.Fatalf("timed-out handler did not answer: %v", err)
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503", resp.StatusCode)
			}
			if resp.Header.Get("Content-Security-Policy") == "" {
				t.Fatalf("timeout response missing security headers")
			}
			raw, _ := io.ReadAll(resp.Body)
			var decoded map[string]any
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatalf("decode timeout body %q: %v", raw, err)
			}
			errObj, _ := decoded["error"].(map[string]any)
			if errObj["code"] != shared.CodeTimeout {
				t.Fatalf("error code = %v, want %s", errObj["code"], shared.CodeTimeout)
			}
			if tc.name == "cooperative" {
				select {
				case <-canceled:
				case <-time.After(time.Second):
					t.Fatalf("handler context was not canceled on timeout")
				}
			}
		})
	}
}

// Policy table: streaming/upgrade/download routes are exempt; normal API,
// uploads and MCP get bounded read/handler budgets without cutting legal MCP
// tool calls.
func TestRequestTimeoutPolicies(t *testing.T) {
	s := New(Deps{})
	s.cfg.MCP.ToolTimeoutMs = 120000
	cases := []struct {
		name, method, path string
		wantWrap           bool
		wantBody           time.Duration
		wantHandler        time.Duration
	}{
		{"health json", http.MethodGet, "/api/v1/health", true, defaultBodyReadTimeout, defaultRequestTimeout},
		{"join json", http.MethodPost, "/api/v1/nodes/join", true, defaultBodyReadTimeout, defaultRequestTimeout},
		{"upload", http.MethodPost, "/api/v1/images", true, defaultUploadBodyReadTimeout, defaultRequestTimeout},
		{"mcp uses tool timeout margin", http.MethodPost, "/mcp", true, defaultBodyReadTimeout, 150 * time.Second},
		{"sse", http.MethodGet, "/api/v1/events", false, 0, 0},
		{"node ws", http.MethodGet, "/api/v1/nodes/ws", false, 0, 0},
		{"image download", http.MethodGet, "/api/v1/images/img_1", false, 0, 0},
		{"node dist download", http.MethodGet, "/api/v1/node-dist/v1/linux", false, 0, 0},
		{"static spa", http.MethodGet, "/", false, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			got := s.timeoutPolicyFor(req)
			if got.wrap != tc.wantWrap {
				t.Fatalf("wrap = %v, want %v", got.wrap, tc.wantWrap)
			}
			if got.bodyRead != tc.wantBody {
				t.Fatalf("bodyRead = %s, want %s", got.bodyRead, tc.wantBody)
			}
			if got.handler != tc.wantHandler {
				t.Fatalf("handler = %s, want %s", got.handler, tc.wantHandler)
			}
		})
	}
}

// SEC-7: the Boss SSE stream is exempt from the request/handler timeouts and
// keeps receiving events after the timeout windows would have expired.
func TestSSEExemptFromRequestTimeouts(t *testing.T) {
	env := newTestEnv(t)
	env.hub.bodyReadTimeout = 50 * time.Millisecond
	env.hub.requestTimeout = 80 * time.Millisecond

	resp, br, cancel := t7OpenSSE(t, env, "/api/v1/events?after=0", nil)
	defer cancel()
	defer func() { _ = resp.Body.Close() }()
	defer env.hub.BeginShutdown()

	time.Sleep(200 * time.Millisecond)
	env.app.Bus().Publish("system.notice", map[string]any{"marker": "alive"})
	ev, ok := readSSEFrame(t, br, 2*time.Second)
	if !ok {
		t.Fatalf("SSE stream stopped after request timeout window")
	}
	data, _ := ev["data"].(map[string]any)
	if data["marker"] != "alive" {
		t.Fatalf("SSE event = %v, want marker=alive", ev)
	}
}

func openSSEAt(t *testing.T, baseURL, token, path string) (*http.Response, *bufio.Reader, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+path, nil)
	if err != nil {
		cancel()
		t.Fatalf("new SSE request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatalf("open SSE %s: %v", path, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		cancel()
		t.Fatalf("SSE %s status = %d", path, resp.StatusCode)
	}
	return resp, bufio.NewReader(resp.Body), cancel
}

// SEC-7: the production http.Server ReadTimeout/IdleTimeout settings must not
// break long-lived SSE streams or node WebSocket connections.
func TestSSEAndNodeWebSocketSurviveServerTimeouts(t *testing.T) {
	env := newTestEnv(t)
	slowSrv := httptest.NewUnstartedServer(env.hub.Handler())
	slowSrv.Config.ReadHeaderTimeout = 10 * time.Second
	slowSrv.Config.ReadTimeout = 150 * time.Millisecond
	slowSrv.Config.IdleTimeout = 150 * time.Millisecond
	slowSrv.Start()
	defer slowSrv.Close()

	// SSE: wait past ReadTimeout/IdleTimeout, then an event still arrives.
	sseResp, br, sseCancel := openSSEAt(t, slowSrv.URL, env.boss, "/api/v1/events?after=0")
	time.Sleep(350 * time.Millisecond)
	env.app.Bus().Publish("system.notice", map[string]any{"marker": "after-timeouts"})
	ev, ok := readSSEFrame(t, br, 2*time.Second)
	sseCancel()
	_ = sseResp.Body.Close()
	if !ok {
		t.Fatalf("SSE stream did not survive server ReadTimeout/IdleTimeout")
	}
	if data, _ := ev["data"].(map[string]any); data["marker"] != "after-timeouts" {
		t.Fatalf("SSE event = %v, want marker=after-timeouts", ev)
	}

	// Join a node and connect its WebSocket to the same timed server.
	req, _ := http.NewRequest(http.MethodPost, slowSrv.URL+"/api/v1/nodes/join-token", nil)
	req.Header.Set("Authorization", "Bearer "+env.boss)
	jr, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("join-token: %v", err)
	}
	var jBody map[string]any
	_ = json.NewDecoder(jr.Body).Decode(&jBody)
	_ = jr.Body.Close()
	if jr.StatusCode != http.StatusOK {
		t.Fatalf("join-token status = %d body=%v", jr.StatusCode, jBody)
	}
	joinToken := jBody["data"].(map[string]any)["token"].(string)
	joinRaw, _ := json.Marshal(map[string]any{
		"token": joinToken, "name": "slow-node", "version": "test",
		"platform": "linux", "arch": "amd64",
		"capabilities": map[string]any{"runtimes": []any{}},
	})
	jreq, _ := http.NewRequest(http.MethodPost, slowSrv.URL+"/api/v1/nodes/join", strings.NewReader(string(joinRaw)))
	jreq.Header.Set("Content-Type", "application/json")
	jresp, err := http.DefaultClient.Do(jreq)
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	var joinBody map[string]any
	_ = json.NewDecoder(jresp.Body).Decode(&joinBody)
	_ = jresp.Body.Close()
	if jresp.StatusCode != http.StatusOK {
		t.Fatalf("join status = %d body=%v", jresp.StatusCode, joinBody)
	}
	joined := joinBody["data"].(map[string]any)
	nodeID := joined["node"].(map[string]any)["id"].(string)
	nodeToken := joined["token"].(string)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	wsURL := "ws" + strings.TrimPrefix(slowSrv.URL, "http") + "/api/v1/nodes/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + nodeToken}},
	})
	if err != nil {
		t.Fatalf("dial node ws: %v", err)
	}
	defer func() { _ = conn.CloseNow() }()
	hello, _ := json.Marshal(nodewire.Hello{
		Protocol: nodewire.ProtocolVersion, Version: "test", Platform: "linux", Arch: "amd64",
		Capabilities: json.RawMessage(`{"runtimes":[]}`),
	})
	helloRaw, _ := json.Marshal(nodewire.Frame{Type: nodewire.TypeNodeHello, Payload: hello})
	if err := conn.Write(ctx, websocket.MessageText, helloRaw); err != nil {
		t.Fatalf("write hello: %v", err)
	}
	if _, _, err := conn.Read(ctx); err != nil {
		t.Fatalf("read welcome: %v", err)
	}
	// Stay idle past ReadTimeout/IdleTimeout, then verify the socket still works.
	time.Sleep(350 * time.Millisecond)
	frame := nodewire.Frame{ID: "cmd-sec7", Type: nodewire.TypeAgentStop, Payload: json.RawMessage(`{"commandId":"cmd-sec7","agentId":"a1"}`)}
	if err := env.app.SendNodeFrame(ctx, nodeID, frame); err != nil {
		t.Fatalf("send frame after idle: %v", err)
	}
	readCtx, rcancel := context.WithTimeout(ctx, 2*time.Second)
	defer rcancel()
	_, got, err := conn.Read(readCtx)
	if err != nil || !strings.Contains(string(got), nodewire.TypeAgentStop) {
		t.Fatalf("node ws did not survive server timeouts: frame=%s err=%v", got, err)
	}
}
