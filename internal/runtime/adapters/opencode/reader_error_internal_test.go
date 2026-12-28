package opencode

import (
	"errors"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
)

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// TestReadStdinReportsReadError verifies a hub stdin read failure is sent to
// the adapter loop (RUNTIME_READ_FAILED) instead of acting like a clean EOF.
func TestReadStdinReportsReadError(t *testing.T) {
	a := &Adapter{
		cmds:     make(chan adapterproto.Inbound, 4),
		readErrs: make(chan error, 1),
		stopCh:   make(chan struct{}),
	}
	finished := make(chan struct{})
	go func() {
		a.readStdin(failingReader{err: errors.New("opencode stdin boom")})
		close(finished)
	}()
	select {
	case err := <-a.readErrs:
		if err == nil || !strings.Contains(err.Error(), "opencode stdin boom") {
			t.Fatalf("reported error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("opencode stdin read error was not reported to the adapter loop")
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("readStdin did not return after the read error")
	}
	select {
	case in := <-a.cmds:
		t.Fatalf("unexpected stdin command after read error: %+v", in)
	default:
	}
}
