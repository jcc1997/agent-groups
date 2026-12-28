package hub

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"
)

// TestHTTPShutdownEndsActiveSSEQuickly: with a Boss SSE stream open,
// BeginShutdown ends the stream and http.Server.Shutdown returns promptly
// instead of waiting for the HTTP budget to expire. The stream itself closes
// on the wire so the browser reconnects with its Last-Event-ID as usual.
func TestHTTPShutdownEndsActiveSSEQuickly(t *testing.T) {
	env := newTestEnv(t)
	resp, br, cancel := t7OpenSSE(t, env, "/api/v1/events?after=0", nil)
	defer cancel()
	defer resp.Body.Close()

	// The SSE handler is inside its select loop once the headers arrived.
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancelShutdown()
	start := time.Now()
	shutdownErr := make(chan error, 1)
	go func() {
		env.hub.BeginShutdown()
		env.hub.BeginShutdown() // idempotent
		shutdownErr <- env.server.Config.Shutdown(shutdownCtx)
	}()

	select {
	case err := <-shutdownErr:
		if err != nil {
			t.Fatalf("http shutdown failed after %s with active SSE: %v", time.Since(start), err)
		}
		if elapsed := time.Since(start); elapsed > 300*time.Millisecond {
			t.Fatalf("http shutdown took %s with active SSE; want prompt close", elapsed)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("http shutdown blocked on active SSE")
	}

	// The client sees the stream end (EOF/closed), not a timeout.
	readErr := make(chan error, 1)
	go func() {
		_, err := br.ReadString('\n')
		readErr <- err
	}()
	select {
	case err := <-readErr:
		if err == nil {
			t.Fatalf("SSE stream produced data after shutdown, want EOF/closed")
		}
		if errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("SSE read hit deadline, want connection closed: %v", err)
		}
	case <-time.After(300 * time.Millisecond):
		t.Fatalf("SSE stream did not close after BeginShutdown")
	}
}

// TestSSEReplayContractUnchanged verifies the normal replay/reconnect contract
// is untouched: a connection carrying Last-Event-ID still replays events
// after that id, and BeginShutdown only ends the stream.
func TestSSEReplayContractUnchanged(t *testing.T) {
	env := newTestEnv(t)
	firstID := env.app.Bus().Publish("system.notice", map[string]any{"marker": "one"})
	env.app.Bus().Publish("system.notice", map[string]any{"marker": "two"})

	resp, br, cancel := t7OpenSSE(t, env, "/api/v1/events", map[string]string{"Last-Event-ID": strconv.FormatInt(firstID, 10)})
	defer cancel()
	defer resp.Body.Close()
	ev, ok := readSSEFrame(t, br, 2*time.Second)
	if !ok {
		t.Fatalf("no replayed SSE frame after Last-Event-ID")
	}
	data, _ := ev["data"].(map[string]any)
	if data["marker"] != "two" {
		t.Fatalf("replayed frame = %v, want marker=two after id %d", data, firstID)
	}
	env.hub.BeginShutdown()
}
