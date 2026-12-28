package codex

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

type failingStdoutReader struct{ err error }

func (r failingStdoutReader) Read([]byte) (int, error) { return 0, r.err }

// TestReadCodexStdoutReportsReadError verifies the codex stdout reader surfaces
// a stream failure to the adapter event loop instead of exiting silently.
func TestReadCodexStdoutReportsReadError(t *testing.T) {
	a := &Adapter{
		stdout: io.NopCloser(failingStdoutReader{err: errors.New("codex stdout boom")}),
		events: make(chan any, 4),
		done:   make(chan struct{}),
	}
	finished := make(chan struct{})
	go func() {
		a.readCodexStdout()
		close(finished)
	}()
	select {
	case ev := <-a.events:
		failed, ok := ev.(stdoutReadFailed)
		if !ok {
			t.Fatalf("event = %T, want stdoutReadFailed", ev)
		}
		if !strings.Contains(failed.err.Error(), "codex stdout boom") {
			t.Fatalf("reported error = %v", failed.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("codex stdout read error was not reported to the adapter loop")
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("readCodexStdout did not return after the read error")
	}
}
