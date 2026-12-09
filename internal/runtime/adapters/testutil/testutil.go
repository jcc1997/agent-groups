// Package testutil builds fake runtime CLIs and an in-process adapter harness for
// the adapter contract tests. It is test support code (no product logic).
package testutil

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
)

// RunFunc is the adapter entry point under test.
type RunFunc func(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer) error

// RepoRoot returns the module root directory.
func RepoRoot() string {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "."
	}
	// <root>/internal/runtime/adapters/testutil/testutil.go
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", ".."))
}

// Build compiles a fake CLI program (module-relative package path) and returns
// the executable path.
func Build(t *testing.T, relPkg string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ag-fakecli-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	name := filepath.Base(relPkg)
	out := filepath.Join(dir, name)
	cmd := exec.Command("go", "build", "-o", out, "./"+strings.TrimPrefix(relPkg, "./"))
	cmd.Dir = RepoRoot()
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("build %s: %v", relPkg, err)
	}
	return out
}

// InstallFakeCLI places the given fake program under dir as name and prepends
// dir to PATH for the test.
func InstallFakeCLI(t *testing.T, binPath, name string) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ag-fakebin-")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	target := filepath.Join(dir, name)
	data, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatalf("read fake cli: %v", err)
	}
	if err := os.WriteFile(target, data, 0o700); err != nil {
		t.Fatalf("install fake cli: %v", err)
	}
	PrependPath(t, dir)
	return target
}

// PrependPath prepends dir to PATH for the duration of the test.
func PrependPath(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// Harness drives one in-process adapter over pipes.
type Harness struct {
	In     *io.PipeWriter
	frames chan *adapterproto.Frame
	errs   chan error
	cancel context.CancelFunc
	done   chan struct{}
}

// StartAdapter runs fn in a goroutine with pipe stdio and returns a harness.
func StartAdapter(t *testing.T, fn RunFunc) *Harness {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	h := &Harness{
		In:     inW,
		frames: make(chan *adapterproto.Frame, 512),
		errs:   make(chan error, 1),
		cancel: cancel,
		done:   make(chan struct{}),
	}
	go func() {
		defer close(h.frames)
		reader := adapterproto.NewReader(outR)
		for {
			frame, err := reader.Next()
			if err != nil {
				return
			}
			h.frames <- frame
		}
	}()
	go func() {
		defer close(h.done)
		h.errs <- fn(ctx, inR, outW, io.Discard)
		_ = outW.Close()
	}()
	t.Cleanup(func() {
		cancel()
		_ = inW.Close()
		select {
		case <-h.done:
		case <-time.After(5 * time.Second):
		}
	})
	return h
}

// Send writes one hub → adapter command frame.
func (h *Harness) Send(t *testing.T, in adapterproto.Inbound) {
	t.Helper()
	data, err := marshalLine(in)
	if err != nil {
		t.Fatalf("marshal hub frame: %v", err)
	}
	if _, err := h.In.Write(data); err != nil {
		t.Fatalf("write hub frame: %v", err)
	}
}

// CloseStdin closes the hub stdin (adapter should shut down cleanly).
func (h *Harness) CloseStdin() { _ = h.In.Close() }

// WaitFrame returns the next frame matching pred within timeout.
func (h *Harness) WaitFrame(t *testing.T, timeout time.Duration, pred func(*adapterproto.Frame) bool) *adapterproto.Frame {
	t.Helper()
	deadline := time.After(timeout)
	var seen []string
	for {
		select {
		case frame, ok := <-h.frames:
			if !ok {
				t.Fatalf("adapter stdout closed while waiting; seen frames: %v", seen)
			}
			seen = append(seen, describeFrame(frame))
			if pred(frame) {
				return frame
			}
		case <-deadline:
			t.Fatalf("frame not seen within %s; seen frames: %v", timeout, seen)
		}
	}
}

// WaitResult waits for the send_result/cancel_result of requestID.
func (h *Harness) WaitResult(t *testing.T, requestID string, timeout time.Duration) *adapterproto.Frame {
	t.Helper()
	return h.WaitFrame(t, timeout, func(frame *adapterproto.Frame) bool {
		return (frame.Type == "send_result" || frame.Type == "cancel_result") && frame.RequestID == requestID
	})
}

// WaitExit waits for the adapter Run to return and returns its error.
func (h *Harness) WaitExit(t *testing.T, timeout time.Duration) error {
	t.Helper()
	select {
	case err := <-h.errs:
		return err
	case <-time.After(timeout):
		t.Fatalf("adapter did not exit within %s", timeout)
		return nil
	}
}

// SendFrame writes an arbitrary JSON-serializable frame (e.g. raw protocol tests).
func (h *Harness) SendFrame(t *testing.T, value any) {
	t.Helper()
	data, err := marshalLine(value)
	if err != nil {
		t.Fatalf("marshal frame: %v", err)
	}
	if _, err := h.In.Write(data); err != nil {
		t.Fatalf("write frame: %v", err)
	}
}

func marshalLine(value any) ([]byte, error) {
	data, err := jsonMarshal(value)
	if err != nil {
		return nil, err
	}
	return append(data, '\n'), nil
}

func jsonMarshal(value any) ([]byte, error) { return json.Marshal(value) }

func describeFrame(frame *adapterproto.Frame) string {
	if frame == nil {
		return "<nil>"
	}
	detail := ""
	if frame.Error != nil {
		detail = " error=" + frame.Error.Code + ":" + frame.Error.Message
	}
	return fmt.Sprintf("%s(req=%s,ok=%v,applied=%s,event=%s%s)", frame.Type, frame.RequestID, frame.OKValue(), frame.Mode(), frame.Event, detail)
}
