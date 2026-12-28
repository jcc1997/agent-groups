package hub

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
)

// Request timeouts for the Hub HTTP surface (SEC-7).
//
// The connection-level http.Server also sets ReadHeaderTimeout/ReadTimeout/
// IdleTimeout (see cmd/agent-groups/main.go). These per-route limits tighten
// or extend that baseline for API requests without touching long-lived
// streaming connections:
//   - normal JSON API / MCP bodies: 30s to finish sending the request body;
//   - image upload : 2m (up to 5 MiB, slow clients still allowed);
//   - handler execution: 60s default, and MCP gets max(60s,
//     mcp.tool_timeout_ms + 30s) so a legal tool call is never cut;
//   - SSE (/api/v1/events), the node WebSocket upgrade, and file downloads
//     (/api/v1/images/{id}, /api/v1/node-dist/...) are exempt and keep their
//     own streaming semantics.
const (
	defaultBodyReadTimeout       = 30 * time.Second
	defaultUploadBodyReadTimeout = 2 * time.Minute
	defaultRequestTimeout        = 60 * time.Second
	defaultResponseWriteTimeout  = 30 * time.Second
	handlerDrainGrace            = 500 * time.Millisecond
	mcpTimeoutMargin             = 30 * time.Second
)

// timeoutPolicy describes how one request is bounded.
type timeoutPolicy struct {
	wrap     bool // false: pass straight through (streams, upgrades, downloads, static)
	bodyRead time.Duration
	handler  time.Duration
}

func (s *Server) effectiveBodyReadTimeout() time.Duration {
	if s.bodyReadTimeout > 0 {
		return s.bodyReadTimeout
	}
	return defaultBodyReadTimeout
}

func (s *Server) effectiveUploadBodyReadTimeout() time.Duration {
	if s.uploadBodyReadTimeout > 0 {
		return s.uploadBodyReadTimeout
	}
	return defaultUploadBodyReadTimeout
}

func (s *Server) effectiveRequestTimeout() time.Duration {
	if s.requestTimeout > 0 {
		return s.requestTimeout
	}
	return defaultRequestTimeout
}

// mcpHandlerTimeout keeps MCP handler limits above the configured tool
// timeout (app.CallTool bounds each tool call itself).
func (s *Server) mcpHandlerTimeout() time.Duration {
	tool := time.Duration(s.cfg.MCP.ToolTimeoutMs) * time.Millisecond
	if tool <= 0 {
		tool = 30 * time.Second
	}
	return tool + mcpTimeoutMargin
}

func (s *Server) timeoutPolicyFor(r *http.Request) timeoutPolicy {
	path := r.URL.Path
	if !strings.HasPrefix(path, "/api/") && path != "/mcp" {
		return timeoutPolicy{} // static SPA/assets
	}
	switch {
	case path == "/api/v1/events", // SSE stream
		path == "/api/v1/nodes/ws",                    // WebSocket upgrade
		strings.HasPrefix(path, "/api/v1/images/"),    // image download
		strings.HasPrefix(path, "/api/v1/node-dist/"): // node artifact download
		return timeoutPolicy{}
	}
	pol := timeoutPolicy{
		wrap:     true,
		bodyRead: s.effectiveBodyReadTimeout(),
		handler:  s.effectiveRequestTimeout(),
	}
	if r.Method == http.MethodPost && path == "/api/v1/images" {
		pol.bodyRead = s.effectiveUploadBodyReadTimeout()
	}
	if path == "/mcp" {
		if d := s.mcpHandlerTimeout(); d > pol.handler {
			pol.handler = d
		}
	}
	return pol
}

// isTimeoutError reports whether err came from a connection deadline (e.g. a
// slow request body hitting the read deadline).
func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// requestTimeouts applies the per-route timeouts from timeoutPolicy. Exempt
// routes keep the original ResponseWriter so SSE flushing, WebSocket upgrade
// (Hijack) and large downloads behave exactly as before. Wrapped handlers run
// with a context deadline and write into a buffer; if they do not finish in
// time the client gets a bounded 503 JSON error instead of hanging.
func (s *Server) requestTimeouts(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pol := s.timeoutPolicyFor(r)
		if !pol.wrap {
			next.ServeHTTP(w, r)
			return
		}

		rc := http.NewResponseController(w)
		if r.Body != nil && r.ContentLength != 0 && pol.bodyRead > 0 {
			if err := rc.SetReadDeadline(time.Now().Add(pol.bodyRead)); err != nil {
				s.log.Debug("hub request read deadline unsupported", "error", err)
			}
		}

		ctx, cancel := context.WithTimeout(r.Context(), pol.handler)
		defer cancel()

		bw := newBufferedResponse()
		done := make(chan struct{})
		var panicVal any
		go func() {
			defer func() {
				if p := recover(); p != nil {
					panicVal = p
				}
				close(done)
			}()
			next.ServeHTTP(bw, r.WithContext(ctx))
		}()

		writeTimeoutResponse := func() {
			_ = rc.SetWriteDeadline(time.Now().Add(defaultResponseWriteTimeout))
			err := shared.NewError(shared.CodeTimeout, "request timed out").WithRetryable()
			writeJSON(w, shared.HTTPStatus(shared.CodeTimeout), map[string]any{
				"ok":    false,
				"error": err,
			})
		}

		flush := func() {
			// A cooperative handler may return as soon as its context is
			// canceled without writing anything: answer with the timeout error
			// instead of an empty 200.
			if errors.Is(ctx.Err(), context.DeadlineExceeded) && r.Context().Err() == nil &&
				!bw.wroteHeader && panicVal == nil {
				writeTimeoutResponse()
				return
			}
			_ = rc.SetWriteDeadline(time.Now().Add(defaultResponseWriteTimeout))
			if panicVal != nil {
				if panicVal == http.ErrAbortHandler {
					return
				}
				s.log.Error("panic in HTTP handler", "method", r.Method, "path", r.URL.Path,
					"panic", fmt.Sprint(panicVal))
				if !bw.wroteHeader {
					writeError(w, shared.InternalErr("internal error"))
					return
				}
			}
			bw.flushTo(w)
		}

		select {
		case <-done:
			flush()
			return
		case <-ctx.Done():
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) && r.Context().Err() == nil {
			select {
			case <-done:
				flush()
				return
			default:
			}
			writeTimeoutResponse()
			return
		}
		// Parent context canceled: either the client went away or net/http
		// canceled the context because a body read hit its deadline. In the
		// latter case the handler is about to return 408; give it a short grace
		// to finish so that error still reaches the client.
		grace := time.NewTimer(handlerDrainGrace)
		defer grace.Stop()
		select {
		case <-done:
			flush()
		case <-grace.C:
		}
	})
}

// bufferedResponse captures a handler's response so a timed-out handler never
// writes a partial reply. Only the single handler goroutine writes to it; the
// middleware reads it after done is closed (or never, on timeout).
type bufferedResponse struct {
	header      http.Header
	status      int
	body        bytes.Buffer
	wroteHeader bool
}

func newBufferedResponse() *bufferedResponse {
	return &bufferedResponse{header: make(http.Header)}
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) WriteHeader(status int) {
	if !b.wroteHeader {
		b.status = status
		b.wroteHeader = true
	}
}

func (b *bufferedResponse) Write(p []byte) (int, error) {
	if !b.wroteHeader {
		b.WriteHeader(http.StatusOK)
	}
	return b.body.Write(p)
}

func (b *bufferedResponse) flushTo(w http.ResponseWriter) {
	dst := w.Header()
	for k, vv := range b.header {
		dst[k] = append([]string(nil), vv...)
	}
	status := b.status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if b.body.Len() > 0 {
		_, _ = w.Write(b.body.Bytes())
	}
}
