package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	node "agent-groups/internal/node"
)

func shortenNodeStartRetry(t *testing.T, attempts int, delay time.Duration) {
	t.Helper()
	oldAttempts, oldDelay := nodeStartRetryMaxAttempts, nodeStartRetryDelay
	nodeStartRetryMaxAttempts, nodeStartRetryDelay = attempts, delay
	t.Cleanup(func() {
		nodeStartRetryMaxAttempts, nodeStartRetryDelay = oldAttempts, oldDelay
	})
}

func TestIsRetryableNodeStartError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{
			"hub socket in use",
			errors.New("node executor: init runtime manager: SPAWN_FAILED: hub socket /tmp/x/hub.sock is already in use; occupant pid=123 startedAt=2026-12-30T04:00:00Z data-dir=/tmp/x; check for another node process using the same data-dir and stop it (kill 123), then restart this node"),
			true,
		},
		{
			"leftover instance timeout",
			errors.New("node executor: init runtime manager: SPAWN_FAILED: hub socket /tmp/x/hub.sock is still held by a leftover instance of this node after waiting 15s"),
			true,
		},
		{
			"stale socket cleanup",
			errors.New("node executor: init runtime manager: SPAWN_FAILED: remove stale hub socket /tmp/x/hub.sock: permission denied"),
			true,
		},
		{
			"listen race",
			errors.New("listen on /tmp/x/hub.sock: listen unix /tmp/x/hub.sock: bind: address already in use"),
			true,
		},
		{"missing data dir", errors.New("node executor: data dir is required"), false},
		{"not joined", errors.New("node is not joined; run `ag node join` first"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRetryableNodeStartError(tc.err); got != tc.want {
				t.Fatalf("isRetryableNodeStartError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestStartNodeExecutorWithRetryRetriesThenSucceeds(t *testing.T) {
	shortenNodeStartRetry(t, 3, time.Millisecond)
	attempts := 0
	progressCalls := 0
	exec, err := startNodeExecutorWithRetry(
		func() (*node.Executor, error) {
			attempts++
			if attempts < 3 {
				return nil, errors.New("node executor: init runtime manager: SPAWN_FAILED: hub socket /tmp/x/hub.sock is already in use; occupant pid=123 startedAt=2026-12-30T04:00:00Z data-dir=/tmp/x")
			}
			return nil, nil
		},
		func(int, error, time.Duration) { progressCalls++ },
	)
	if err != nil {
		t.Fatalf("startNodeExecutorWithRetry = %v, want nil", err)
	}
	if exec != nil {
		t.Fatalf("exec = %v, want nil from the stub", exec)
	}
	if attempts != 3 || progressCalls != 2 {
		t.Fatalf("attempts=%d progress=%d, want 3/2", attempts, progressCalls)
	}
}

func TestStartNodeExecutorWithRetryExhaustsAndReturnsActionableError(t *testing.T) {
	shortenNodeStartRetry(t, 2, time.Millisecond)
	base := errors.New("node executor: init runtime manager: SPAWN_FAILED: hub socket /tmp/x/hub.sock is still held by a leftover instance of this node after waiting 15s; occupant pid=424242 startedAt=2026-12-30T04:00:00Z data-dir=/tmp/x; check for another node process using the same data-dir and stop it (kill 424242), then restart this node")
	attempts := 0
	progressCalls := 0
	_, err := startNodeExecutorWithRetry(
		func() (*node.Executor, error) {
			attempts++
			return nil, base
		},
		func(int, error, time.Duration) { progressCalls++ },
	)
	if err == nil {
		t.Fatal("startNodeExecutorWithRetry = nil, want actionable error")
	}
	if attempts != 2 || progressCalls != 1 {
		t.Fatalf("attempts=%d progress=%d, want 2/1", attempts, progressCalls)
	}
	if !errors.Is(err, base) {
		t.Fatalf("error does not wrap the cause: %v", err)
	}
	msg := err.Error()
	for _, want := range []string{
		"node failed to start: hub socket is held by another process",
		"pid=424242",
		"data-dir=/tmp/x",
		"kill 424242",
		"restart the node",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error = %q, want substring %q", msg, want)
		}
	}
}

func TestStartNodeExecutorWithRetryNonRetryableFailsImmediately(t *testing.T) {
	shortenNodeStartRetry(t, 5, 2*time.Second) // long delay: must not sleep
	attempts := 0
	progressCalls := 0
	base := errors.New("node executor: workspace root is required")
	start := time.Now()
	_, err := startNodeExecutorWithRetry(
		func() (*node.Executor, error) {
			attempts++
			return nil, base
		},
		func(int, error, time.Duration) { progressCalls++ },
	)
	if err == nil {
		t.Fatal("startNodeExecutorWithRetry = nil, want error")
	}
	if attempts != 1 || progressCalls != 0 {
		t.Fatalf("attempts=%d progress=%d, want 1/0", attempts, progressCalls)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("non-retryable startup waited %v, want immediate failure", elapsed)
	}
	if !errors.Is(err, base) || !strings.Contains(err.Error(), "init node executor:") {
		t.Fatalf("error = %v, want init node executor wrapping the cause", err)
	}
}

func TestNodeStartActionableErrorUnknownOccupant(t *testing.T) {
	base := errors.New("node executor: init runtime manager: SPAWN_FAILED: hub socket /tmp/x/hub.sock is already in use; occupant unknown (no owner metadata at /tmp/x/hub.sock.owner); check for another node process using the same data-dir, stop it, then restart this node")
	err := nodeStartActionableError(base)
	if err == nil {
		t.Fatal("nodeStartActionableError = nil, want error")
	}
	if !errors.Is(err, base) {
		t.Fatalf("error does not wrap the cause: %v", err)
	}
	msg := err.Error()
	for _, want := range []string{
		"node failed to start: hub socket is held by another process.",
		"Stop it, then restart the node",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("error = %q, want substring %q", msg, want)
		}
	}
	if strings.Contains(msg, "(pid=") {
		t.Fatalf("unknown-occupant error should not invent a pid: %q", msg)
	}
	if nodeStartActionableError(nil) != nil {
		t.Fatal("nodeStartActionableError(nil) should be nil")
	}
}
