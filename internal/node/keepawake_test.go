package node

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestKeepAwakeSpecForDarwin(t *testing.T) {
	spec, ok := keepAwakeSpecFor("darwin", 4321)
	if !ok {
		t.Fatal("keepAwakeSpecFor(darwin) = false, want true")
	}
	if spec.Path != "/usr/bin/caffeinate" {
		t.Fatalf("helper path = %q, want %q", spec.Path, "/usr/bin/caffeinate")
	}
	wantArgs := []string{"-i", "-s", "-w", "4321"}
	if !slices.Equal(spec.Args, wantArgs) {
		t.Fatalf("helper args = %v, want %v", spec.Args, wantArgs)
	}
	if got, want := spec.String(), "/usr/bin/caffeinate -i -s -w 4321"; got != want {
		t.Fatalf("spec.String() = %q, want %q", got, want)
	}
}

func TestKeepAwakeSpecForNonDarwin(t *testing.T) {
	for _, goos := range []string{"linux", "windows", "freebsd", ""} {
		if spec, ok := keepAwakeSpecFor(goos, 4321); ok {
			t.Errorf("keepAwakeSpecFor(%q) = %+v, want no-op", goos, spec)
		}
	}
}

func TestStartKeepAwakeDarwinStartsOnceAndStopsOnce(t *testing.T) {
	var mu sync.Mutex
	var starts []keepAwakeSpec
	var stops atomic.Int32
	starter := func(ctx context.Context, spec keepAwakeSpec) (func(), error) {
		mu.Lock()
		starts = append(starts, spec)
		mu.Unlock()
		return func() { stops.Add(1) }, nil
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	k := startKeepAwake(context.Background(), keepAwakeOptions{
		goos: "darwin", pid: 4321, logger: logger, starter: starter,
	})
	if k == nil {
		t.Fatal("startKeepAwake returned nil KeepAwake")
	}
	if len(starts) != 1 {
		t.Fatalf("helper starts = %d, want 1", len(starts))
	}
	if got, want := starts[0].String(), "/usr/bin/caffeinate -i -s -w 4321"; got != want {
		t.Fatalf("started helper = %q, want %q", got, want)
	}
	if got := stops.Load(); got != 0 {
		t.Fatalf("helper stops before Stop() = %d, want 0", got)
	}
	k.Stop()
	k.Stop()
	if got := stops.Load(); got != 1 {
		t.Fatalf("helper stops after Stop() twice = %d, want 1", got)
	}
	if !strings.Contains(logs.String(), "keep-awake enabled") {
		t.Fatalf("expected keep-awake enabled log, got %q", logs.String())
	}
}

func TestStartKeepAwakeNonDarwinIsNoop(t *testing.T) {
	starter := func(ctx context.Context, spec keepAwakeSpec) (func(), error) {
		t.Fatalf("helper must not start on %s: %+v", runtime.GOOS, spec)
		return nil, nil
	}
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	for _, goos := range []string{"linux", "windows", "freebsd"} {
		t.Run(goos, func(t *testing.T) {
			k := startKeepAwake(context.Background(), keepAwakeOptions{
				goos: goos, pid: 4321, logger: logger, starter: starter,
			})
			if k == nil {
				t.Fatal("startKeepAwake returned nil KeepAwake")
			}
			k.Stop()
			k.Stop()
		})
	}
}

func TestStartKeepAwakeFailureWarnsAndContinues(t *testing.T) {
	boom := errors.New("caffeinate binary missing")
	calls := 0
	starter := func(ctx context.Context, spec keepAwakeSpec) (func(), error) {
		calls++
		return nil, boom
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	k := startKeepAwake(context.Background(), keepAwakeOptions{
		goos: "darwin", pid: 77, logger: logger, starter: starter,
	})
	if k == nil {
		t.Fatal("startKeepAwake returned nil KeepAwake after start failure")
	}
	if calls != 1 {
		t.Fatalf("helper starts = %d, want 1", calls)
	}
	out := logs.String()
	for _, want := range []string{"level=WARN", "keep-awake helper failed to start", "caffeinate binary missing", "caffeinate -i -s -w 77"} {
		if !strings.Contains(out, want) {
			t.Errorf("warning log missing %q: %s", want, out)
		}
	}
	// The caller must still be able to defer Stop on a failed start.
	k.Stop()
	k.Stop()
}

func TestKeepAwakeStopNilSafe(t *testing.T) {
	var k *KeepAwake
	k.Stop()
	zero := &KeepAwake{}
	zero.Stop()
	zero.Stop()
}

// StartKeepAwake selects the real platform; on non-Darwin hosts this verifies
// it returns a safe no-op without any helper. The Darwin helper path is covered
// through the injected starter above so tests do not start caffeinate.
func TestStartKeepAwakeHostNonDarwinNoop(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("would launch the real caffeinate on macOS")
	}
	k := StartKeepAwake(context.Background(), slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	if k == nil {
		t.Fatal("StartKeepAwake returned nil KeepAwake")
	}
	k.Stop()
	k.Stop()
}
