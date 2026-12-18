package node

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// keepAwakeHelperPath is the macOS built-in sleep-prevention tool.
	keepAwakeHelperPath = "/usr/bin/caffeinate"
	// keepAwakeStopGrace bounds how long Stop waits for the helper to exit, so
	// a wedged helper can never block node shutdown.
	keepAwakeStopGrace = 500 * time.Millisecond
)

// keepAwakeSpec is the helper command that keeps the host awake.
type keepAwakeSpec struct {
	Path string
	Args []string
}

func (s keepAwakeSpec) String() string {
	return strings.Join(append([]string{s.Path}, s.Args...), " ")
}

// keepAwakeSpecFor reports the always-on helper command for goos and the node
// process id. Only macOS needs one: laptops otherwise enter idle/standby sleep
// and drop the node's outbound WebSocket, losing its reconnect loop until the
// host wakes up. "caffeinate -i -s -w <pid>" prevents idle sleep and system
// sleep on AC power while waiting for the node pid to exit. Linux servers have
// no such sleep behavior, so the feature is a no-op there.
//
// Spawning the stock helper is deliberately cgo-free, so CGO_ENABLED=0
// cross-builds for linux/darwin amd64/arm64 keep working. The helper holds no
// persistent state: it exits by itself when the node pid is gone, and killing
// it releases the assertion immediately.
func keepAwakeSpecFor(goos string, pid int) (keepAwakeSpec, bool) {
	if goos != "darwin" {
		return keepAwakeSpec{}, false
	}
	return keepAwakeSpec{
		Path: keepAwakeHelperPath,
		Args: []string{"-i", "-s", "-w", strconv.Itoa(pid)},
	}, true
}

// keepAwakeStarter launches the helper described by spec and returns a stop
// function that releases it. It is injectable so tests can exercise lifecycle
// without touching the real caffeinate binary.
type keepAwakeStarter func(ctx context.Context, spec keepAwakeSpec) (stop func(), err error)

// KeepAwake owns the lifetime of the platform sleep-prevention helper. Stop is
// idempotent and nil-safe.
type KeepAwake struct {
	stop func()
	once sync.Once
}

// Stop releases the helper. It is safe to call more than once and on a no-op
// KeepAwake (non-Darwin, or a helper that failed to start).
func (k *KeepAwake) Stop() {
	if k == nil {
		return
	}
	k.once.Do(func() {
		if k.stop != nil {
			k.stop()
		}
	})
}

// keepAwakeOptions carries the platform inputs and the helper launcher so
// tests can run on any OS without starting a real caffeinate process.
type keepAwakeOptions struct {
	goos    string
	pid     int
	logger  *slog.Logger
	starter keepAwakeStarter
}

func startKeepAwake(ctx context.Context, opts keepAwakeOptions) *KeepAwake {
	if ctx == nil {
		ctx = context.Background()
	}
	if opts.logger == nil {
		opts.logger = slog.Default()
	}
	spec, ok := keepAwakeSpecFor(opts.goos, opts.pid)
	if !ok {
		return &KeepAwake{}
	}
	starter := opts.starter
	if starter == nil {
		starter = startKeepAwakeProcess
	}
	stop, err := starter(ctx, spec)
	if err != nil {
		opts.logger.Warn("keep-awake helper failed to start; continuing without it", "helper", spec.String(), "error", err)
		return &KeepAwake{}
	}
	if stop == nil {
		stop = func() {}
	}
	opts.logger.Info("keep-awake enabled", "helper", spec.String())
	return &KeepAwake{stop: stop}
}

// StartKeepAwake prevents the macOS host from sleeping for the lifetime of the
// node process. It is always on (no flag, env or config switch) and a no-op on
// other platforms. A helper failure is only logged as a warning and never
// returned: keeping the node online must not depend on it. Callers must call
// Stop when the node run returns.
//
// Passing the run context lets helper cancellation follow node shutdown;
// caffeinate -w <node pid> also exits on its own if the node process dies
// abruptly.
func StartKeepAwake(ctx context.Context, logger *slog.Logger) *KeepAwake {
	if ctx == nil {
		ctx = context.Background()
	}
	if logger == nil {
		logger = slog.Default()
	}
	return startKeepAwake(ctx, keepAwakeOptions{
		goos:   runtime.GOOS,
		pid:    os.Getpid(),
		logger: logger,
	})
}

// startKeepAwakeProcess launches the helper command and returns a bounded stop
// function. caffeinate -w <pid> normally exits when the node exits; the explicit
// stop is for a graceful shutdown while the node is still alive, and the
// context cancels the helper if the node is shutting down. Killing the helper
// has no side effects to clean up.
func startKeepAwakeProcess(ctx context.Context, spec keepAwakeSpec) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cmd := exec.CommandContext(ctx, spec.Path, spec.Args...)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			select {
			case <-exited:
			case <-time.After(keepAwakeStopGrace):
			}
		})
	}
	return stop, nil
}
