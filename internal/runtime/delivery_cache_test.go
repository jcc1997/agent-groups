package runtime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDeliveryResultCacheOnlyAppliedSuccess pins the requestId dedupe policy:
// only a successfully applied send is cached. Retryable/backpressure failures
// (QUEUE_FULL, BUSY, timeouts) and terminal failures are never replayed from
// the cache, so retrying the same delivery requestId can succeed once capacity
// returns. Applied successes remain cached so a retry never starts a second
// turn.
func TestDeliveryResultCacheOnlyAppliedSuccess(t *testing.T) {
	s := &agentSupervisor{log: testLogger(), dedupe: map[string]cachedDelivery{}}
	failures := []error{
		newError("QUEUE_FULL", false, "too many queued sends; wait for the current turn to finish"),
		newError(CodeBusy, false, "runtime is busy"),
		newError(CodeDeliverTimeout, true, "agent did not acknowledge in time"),
		newError(CodeNotReady, true, "driver is not running"),
		newError(CodeUnsupportedMode, false, "unsupported delivery mode"),
		errors.New("plain transport failure"),
	}
	for i, err := range failures {
		id := "req-fail-" + string(rune('a'+i))
		s.rememberDelivery(id, "", err)
		if applied, gotErr, ok := s.lookupDelivery(id); ok || applied != "" || gotErr != nil {
			t.Fatalf("lookupDelivery(%s) = %q, %v, cached=%v; failed sends must not be cached", id, applied, gotErr, ok)
		}
	}

	// Retrying the same requestId after a QUEUE_FULL failure must re-evaluate:
	// the failed outcome is absent from the cache, then the applied success is
	// remembered and deduped.
	const queueFullID = "req-queue-full"
	s.rememberDelivery(queueFullID, "", newError("QUEUE_FULL", false, "queue full"))
	if _, _, ok := s.lookupDelivery(queueFullID); ok {
		t.Fatalf("QUEUE_FULL error was cached for %s", queueFullID)
	}
	s.rememberDelivery(queueFullID, ModeFollowup, nil)
	applied, err, ok := s.lookupDelivery(queueFullID)
	if !ok || err != nil || applied != ModeFollowup {
		t.Fatalf("applied success lookup = (%q, %v, %v), want (followup, nil, true)", applied, err, ok)
	}
	// A later error must not replace the cached applied result.
	s.rememberDelivery(queueFullID, "", newError("QUEUE_FULL", false, "queue full again"))
	if applied, err, ok := s.lookupDelivery(queueFullID); !ok || err != nil || applied != ModeFollowup {
		t.Fatalf("cached applied result overwritten: (%q, %v, %v)", applied, err, ok)
	}
}

func countSinkEvents(sink *eventSink, agentID string, typ EventType) int {
	n := 0
	for _, ev := range sink.all() {
		if ev.AgentID == agentID && ev.Type == typ {
			n++
		}
	}
	return n
}

// TestRequestIDRetryAfterQueueFullSucceeds drives the real codex driver against
// the fake codex CLI: a delivery id that hits QUEUE_FULL while the follow-up
// queue is full must be retryable with the same requestId once the held turns
// drain, and the applied success must stay deduped.
func TestRequestIDRetryAfterQueueFullSucceeds(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	t.Setenv("FAKE_CODEX_HOLD_MS", "250")
	recordPath := filepath.Join(t.TempDir(), "codex-turns")
	t.Setenv("FAKE_CODEX_RECORD", recordPath)
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	const agentID = "ag-queue-retry"
	spec := specFor("codex", agentID)
	spec.FollowupQueueMax = 1
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	// First send starts a held turn; second queues; third exceeds queue max 1.
	if applied, err := m.SendWithRequestID(ctx, agentID, "turn one", ModeFollowup, "req-1"); err != nil || applied != ModeFollowup {
		t.Fatalf("first send = %q, %v; want followup, nil", applied, err)
	}
	if applied, err := m.SendWithRequestID(ctx, agentID, "queued two", ModeFollowup, "req-2"); err != nil || applied != ModeFollowup {
		t.Fatalf("queued send = %q, %v; want followup, nil", applied, err)
	}
	if _, err := m.SendWithRequestID(ctx, agentID, "overflow three", ModeFollowup, "req-3"); !IsCode(err, "QUEUE_FULL") {
		t.Fatalf("overflow send error = %v, want QUEUE_FULL", err)
	}

	// Retry the SAME requestId until capacity returns. Before the fix the
	// supervisor replayed the cached QUEUE_FULL forever, so this loop (and the
	// turn count below) never succeeded.
	deadline := time.Now().Add(10 * time.Second)
	queueFullRetries := 0
	for {
		applied, err := m.SendWithRequestID(ctx, agentID, "overflow three", ModeFollowup, "req-3")
		if err == nil {
			if applied != ModeFollowup {
				t.Fatalf("retried applied mode = %q, want followup", applied)
			}
			break
		}
		if !IsCode(err, "QUEUE_FULL") {
			t.Fatalf("retry error = %v, want QUEUE_FULL until the queue drains", err)
		}
		queueFullRetries++
		if time.Now().After(deadline) {
			t.Fatalf("requestId req-3 stayed QUEUE_FULL after %d retries", queueFullRetries)
		}
		time.Sleep(25 * time.Millisecond)
	}

	// Three turns total: the held turn, the queued one, and the retried
	// overflow turn (exactly one).
	eventually(t, 10*time.Second, func() bool {
		return countSinkEvents(sink, agentID, EventTurnFinished) == 3
	})
	eventually(t, 5*time.Second, func() bool {
		raw, err := os.ReadFile(recordPath)
		return err == nil && strings.Count(string(raw), "turn:") == 3
	})

	// A repeated success for the same requestId is still answered from the
	// applied cache: no fourth turn.
	if applied, err := m.SendWithRequestID(ctx, agentID, "overflow three", ModeFollowup, "req-3"); err != nil || applied != ModeFollowup {
		t.Fatalf("duplicate applied requestId = %q, %v; want followup, nil", applied, err)
	}
	time.Sleep(200 * time.Millisecond)
	raw, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read turn record: %v", err)
	}
	if got := strings.Count(string(raw), "turn:"); got != 3 {
		t.Fatalf("turns recorded = %d, want 3 (applied success must stay deduped):\n%s", got, raw)
	}
	if err := m.Stop(ctx, agentID); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}

func TestManagerDetailedResultCarriesIdleDegradeReason(t *testing.T) {
	for _, rt := range []string{"claude", "pi", "dsh"} {
		rt := rt
		t.Run(rt, func(t *testing.T) {
			switch rt {
			case "claude":
				installFakeCLI(t, fakeClaudeBin, "claude")
			case "pi":
				installFakeCLI(t, fakePiBin, "pi")
			}
			m := newTestManager(t, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			id := "ag-degrade-" + rt
			if err := m.Spawn(ctx, specFor(rt, id)); err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			reqID := "req-idle-degrade-" + rt
			res, err := m.SendWithRequestIDResult(ctx, id, "idle steer", ModeSteer, reqID)
			if err != nil {
				t.Fatalf("SendWithRequestIDResult: %v", err)
			}
			if res.Applied != ModeFollowup || !res.Degraded || res.DegradeReason != "agent-idle" {
				t.Fatalf("detailed result = %+v, want followup/degraded/agent-idle", res)
			}
			again, err := m.SendWithRequestIDResult(ctx, id, "idle steer", ModeSteer, reqID)
			if err != nil || again != res {
				t.Fatalf("deduped result = %+v, %v; want %+v", again, err, res)
			}
			cached, ok := m.CachedDelivery(id, reqID)
			if !ok || cached != res {
				t.Fatalf("CachedDelivery = %+v, %v; want %+v", cached, ok, res)
			}
			if err := m.Stop(ctx, id); err != nil {
				t.Errorf("Stop: %v", err)
			}
		})
	}
}
