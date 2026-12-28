package pi

import (
	"errors"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
)

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// TestReadStdoutReportsReadError verifies the pi stdout reader reports a
// scanner/read failure to the adapter loop.
func TestReadStdoutReportsReadError(t *testing.T) {
	a := &Adapter{
		records:  make(chan *rpcRecord, 4),
		readErrs: make(chan error, 2),
		closed:   make(chan struct{}),
	}
	finished := make(chan struct{})
	go func() {
		a.readStdout(failingReader{err: errors.New("pi stdout boom")})
		close(finished)
	}()
	select {
	case err := <-a.readErrs:
		if err == nil || !strings.Contains(err.Error(), "pi stdout boom") || !strings.Contains(err.Error(), "pi stdout") {
			t.Fatalf("reported error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pi stdout read error was not reported to the adapter loop")
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("readStdout did not return after the read error")
	}
}

// TestReadStdinReportsReadError verifies hub stdin read failures reach the
// adapter loop instead of looking like a clean EOF.
func TestReadStdinReportsReadError(t *testing.T) {
	a := &Adapter{
		cmds:     make(chan adapterproto.Inbound, 4),
		readErrs: make(chan error, 2),
		closed:   make(chan struct{}),
	}
	finished := make(chan struct{})
	go func() {
		a.readStdin(failingReader{err: errors.New("pi stdin boom")})
		close(finished)
	}()
	select {
	case err := <-a.readErrs:
		if err == nil || !strings.Contains(err.Error(), "pi stdin boom") {
			t.Fatalf("reported error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pi stdin read error was not reported to the adapter loop")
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
