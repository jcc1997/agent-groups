package hub

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/events"
)

// handleEvents streams the global event stream (D3 §3.3) with Last-Event-ID
// replay and a 15s heartbeat.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	// A page window may register this SSE connection by optional ?viewId=.
	// Invalid ids fail as BAD_ARG before any SSE headers/stream are written;
	// connections without viewId keep the legacy broadcast-only behavior.
	viewID := ""
	if vals, ok := r.URL.Query()["viewId"]; ok {
		if len(vals) != 1 {
			writeError(w, shared.BadArg("viewId must be provided once"))
			return
		}
		viewID = vals[0]
		if verr := app.ValidatePageViewID(viewID); verr != nil {
			writeError(w, verr)
			return
		}
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, shared.InternalErr("streaming is not supported by this connection"))
		return
	}
	var viewConn *app.PageViewConnection
	if viewID != "" {
		conn, verr := s.app.RegisterPageView(viewID)
		if verr != nil {
			writeError(w, verr)
			return
		}
		viewConn = conn
		defer s.app.UnregisterPageView(viewConn)
	}
	after := int64(0)
	hasCursor := false
	if raw := r.Header.Get("Last-Event-ID"); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			after = v
			hasCursor = true
		}
	} else if raw := r.URL.Query().Get("after"); raw != "" {
		if v, err := strconv.ParseInt(raw, 10, 64); err == nil {
			after = v
			hasCursor = true
		}
	}

	// Every write on a registered view connection goes through WriteFrame so
	// a replaced/closed connection can never start writing after close()
	// returns (and close waits for an in-flight frame to finish).
	writeFrame := func(write func() error) bool {
		if viewConn != nil {
			active, err := viewConn.WriteFrame(func() error {
				if werr := write(); werr != nil {
					return werr
				}
				flusher.Flush()
				return nil
			})
			return active && err == nil
		}
		if err := write(); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	// Subscribe before flushing the SSE response headers: once the client sees
	// the stream open, events published afterwards must already be captured by
	// this subscription instead of racing between headers and Subscribe.
	bus := s.app.Bus()
	lastID, oldestID := bus.LastID(), bus.OldestID()
	if !hasCursor || after <= 0 {
		// First connection (no Last-Event-ID and no after), or an explicit
		// after=0 (the web SSE client sends this on initial connect): do not
		// replay old in-memory Hub events. Old messages come from REST; only
		// events after this connection point are streamed. Reconnects supply
		// a positive Last-Event-ID/after and keep the replay/resync behavior.
		after = lastID
	}
	needResync := after > 0 && lastID > 0 && (after > lastID || after+1 < oldestID)
	replay, ch, cancel := bus.Subscribe(after, 128)
	s.app.SSEConnected()
	defer func() {
		s.app.SSEDisconnected()
		cancel()
	}()
	if !writeFrame(func() error {
		h := w.Header()
		h.Set("Content-Type", "text/event-stream")
		h.Set("Cache-Control", "no-cache")
		h.Set("Connection", "keep-alive")
		h.Set("X-Accel-Buffering", "no")
		w.WriteHeader(http.StatusOK)
		return nil
	}) {
		return
	}
	if needResync {
		// Ring no longer covers the client position: ask it to resync via REST
		// before falling back to the retained tail (D3 §3.3 / H6).
		if !writeFrame(func() error { return writeSSEResync(w, after, oldestID, lastID) }) {
			return
		}
	}
	select {
	case <-s.sseDone:
		return
	case <-r.Context().Done():
		return
	default:
	}
	for _, ev := range replay {
		if !s.app.BossEventVisible(ev.Type, ev.Data) {
			continue
		}
		if !writeFrame(func() error { return writeSSE(w, ev) }) {
			return
		}
	}

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	var (
		cmdCh    <-chan app.PageViewCommand
		viewDone <-chan struct{}
	)
	if viewConn != nil {
		cmdCh = viewConn.Commands()
		viewDone = viewConn.Done()
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.sseDone:
			return
		case <-viewDone:
			return
		case ev := <-ch:
			if !s.app.BossEventVisible(ev.Type, ev.Data) {
				continue
			}
			if !writeFrame(func() error { return writeSSE(w, ev) }) {
				return
			}
		case cmd := <-cmdCh:
			// A replaced/closed connection must not receive a queued frame.
			// WriteFrame re-checks closed atomically with the write, covering a
			// command dequeued just before replacement.
			select {
			case <-viewDone:
				return
			default:
			}
			if !writeFrame(func() error { return writeSSEUINavigate(w, cmd) }) {
				return
			}
		case <-ticker.C:
			if !writeFrame(func() error {
				_, err := io.WriteString(w, ": ping\n\n")
				return err
			}) {
				return
			}
		}
	}
}

// writeSSEUINavigate writes one directed page command frame. It deliberately
// has no id: line so the client's Last-Event-ID cursor is untouched and the
// command is never replayed/broadcast like bus events.
func writeSSEUINavigate(w io.Writer, cmd app.PageViewCommand) error {
	payload := struct {
		Type string `json:"type"`
		Data struct {
			CommandID string `json:"commandId"`
			Action    string `json:"action"`
			To        string `json:"to"`
		} `json:"data"`
	}{Type: "ui.navigate"}
	payload.Data.CommandID = cmd.CommandID
	payload.Data.Action = cmd.Action
	payload.Data.To = cmd.To
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: message\ndata: %s\n\n", raw)
	return err
}

// handlePageCommandResult accepts one Boss-page command result POST:
// body {viewId, status, url}. Unknown/timed-out/duplicate/wrong-window
// callbacks are ignored with 200 {accepted:false}; invalid fields are BAD_ARG.
func (s *Server) handlePageCommandResult(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ViewID *string `json:"viewId"`
		Status *string `json:"status"`
		URL    *string `json:"url"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	if in.ViewID == nil || in.Status == nil || in.URL == nil {
		writeError(w, shared.BadArg("viewId, status and url are required"))
		return
	}
	accepted, verr := s.app.SubmitPageResult(r.PathValue("commandId"), *in.ViewID, *in.Status, *in.URL)
	if verr != nil {
		writeError(w, verr)
		return
	}
	writeOK(w, map[string]any{"accepted": accepted})
}

// writeSSEResync emits a synthetic system.notice (no id, so the client's
// Last-Event-ID is preserved) asking the client to refetch via the REST APIs.
func writeSSEResync(w io.Writer, after, oldest, latest int64) error {
	payload := map[string]any{
		"type": "system.notice",
		"ts":   time.Now().UTC().Format(time.RFC3339),
		"data": map[string]any{
			"reason":       "resync",
			"after":        after,
			"oldestRingId": oldest,
			"latestId":     latest,
			"hint":         "Last-Event-ID is outside the replay window; refetch messages via REST",
		},
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "event: message\ndata: %s\n\n", raw)
	return err
}

// writeSSE writes one SSE frame: id + event + JSON data (D3 §3.3).
func writeSSE(w io.Writer, ev events.Event) error {
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "id: %d\nevent: message\ndata: %s\n\n", ev.ID, raw)
	return err
}
