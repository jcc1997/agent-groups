package claude

import (
	"errors"
	"strings"
	"testing"
	"time"
)

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// TestPumpClaudeStdoutReportsReadError verifies a claude stdout reader failure
// is reported with the process generation so the adapter loop can classify it
// instead of hanging silently.
func TestPumpClaudeStdoutReportsReadError(t *testing.T) {
	a := &Adapter{
		claudeLines: make(chan claudeLine, 4),
		readErrs:    make(chan procReadError, 2),
		closed:      make(chan struct{}),
	}
	finished := make(chan struct{})
	go func() {
		a.pumpClaudeStdout(&procHandle{gen: 7}, failingReader{err: errors.New("claude stdout boom")})
		close(finished)
	}()
	select {
	case pe := <-a.readErrs:
		if pe.gen != 7 || pe.stream != "claude stdout" {
			t.Fatalf("read error = %+v", pe)
		}
		if !strings.Contains(pe.err.Error(), "claude stdout boom") {
			t.Fatalf("read error detail = %v", pe.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("claude stdout read error was not reported to the adapter loop")
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("pumpClaudeStdout did not return after the read error")
	}
}

// TestPumpHubReportsReadError verifies hub stdin read failures are reported
// rather than closing hubEOF as a clean shutdown.
func TestPumpHubReportsReadError(t *testing.T) {
	a := &Adapter{
		hubLines:    make(chan []byte, 4),
		hubReadErrs: make(chan error, 1),
		hubEOF:      make(chan struct{}),
		closed:      make(chan struct{}),
	}
	finished := make(chan struct{})
	go func() {
		a.pumpHub(failingReader{err: errors.New("claude stdin boom")})
		close(finished)
	}()
	select {
	case err := <-a.hubReadErrs:
		if err == nil || !strings.Contains(err.Error(), "claude stdin boom") {
			t.Fatalf("reported error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("claude hub read error was not reported to the adapter loop")
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("pumpHub did not return after the read error")
	}
	select {
	case <-a.hubEOF:
		t.Fatal("read error was reported as clean hub EOF")
	default:
	}
}
