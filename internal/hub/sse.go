package hub

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/events"
)

// handleEvents streams the global event stream (D3 §3.3) with Last-Event-ID
// replay and a 15s heartbeat.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, shared.InternalErr("streaming is not supported by this connection"))
		return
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

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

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
	if after > 0 && lastID > 0 && (after > lastID || after+1 < oldestID) {
		// Ring no longer covers the client position: ask it to resync via REST
		// before falling back to the retained tail (D3 §3.3 / H6).
		_ = writeSSEResync(w, after, oldestID, lastID)
		flusher.Flush()
	}
	replay, ch, cancel := bus.Subscribe(after, 128)
	s.app.SSEConnected()
	defer func() {
		s.app.SSEDisconnected()
		cancel()
	}()
	for _, ev := range replay {
		if !s.app.BossEventVisible(ev.Type, ev.Data) {
			continue
		}
		if err := writeSSE(w, ev); err != nil {
			return
		}
	}
	flusher.Flush()

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-ch:
			if !s.app.BossEventVisible(ev.Type, ev.Data) {
				continue
			}
			if err := writeSSE(w, ev); err != nil {
				return
			}
			flusher.Flush()
		case <-ticker.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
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
