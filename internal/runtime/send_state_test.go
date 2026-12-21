package runtime

// Regression for the R1 timing flake (req_20261220T030241_06e87e06) on both
// delivery transports:
//
//   - dsh: the fake DSH Host answers `deliver` with `deliver_result` and then
//     runs the turn to completion immediately;
//   - pi: the in-process driver + fake pi CLI also finish the turn immediately.
//
// The Hub reader goroutine can therefore process turn.finished (state → idle)
// before the Send caller resumes from the delivery ack. Marking the agent
// running after the ack then overwrote idle, so the conformance suite saw
// `state after followup = "running"; want idle`.
//
// The test keeps the product assertion (want idle) and never sleeps to mask
// the race: after every observed turn.finished, Manager.State must be idle.

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestSendKeepsIdleStateAfterFastTurn(t *testing.T) {
	for _, rt := range []string{"dsh", "pi"} {
		rt := rt
		t.Run(rt, func(t *testing.T) {
			if rt == "pi" {
				installFakeCLI(t, fakePiBin, "pi")
			}
			m := newTestManager(t, func(deps *ManagerDeps) {
				deps.ReadyTimeout = 20 * time.Second
				deps.RequestTimeout = 10 * time.Second
			})
			sink := newEventSink(m)
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()

			id := "ag-fast-state-" + rt
			if err := m.Spawn(ctx, specFor(rt, id)); err != nil {
				t.Fatalf("Spawn: %v", err)
			}
			sink.waitFor(t, 15*time.Second, func(ev Event) bool { return ev.AgentID == id && ev.Type == EventReady })

			// A fast turn can finish before Send returns; repeat enough times
			// that the ack-vs-turn.finished ordering is exercised both ways.
			for i := 0; i < 20; i++ {
				from := len(sink.all())
				if _, err := m.Send(ctx, id, fmt.Sprintf("fast turn %d", i), ModeFollowup); err != nil {
					t.Fatalf("turn %d: Send: %v", i, err)
				}
				deadline := time.Now().Add(15 * time.Second)
				finished := false
				for !finished && time.Now().Before(deadline) {
					for _, ev := range sink.all()[from:] {
						if ev.AgentID == id && ev.Type == EventTurnFinished {
							finished = true
							break
						}
					}
					if !finished {
						time.Sleep(2 * time.Millisecond)
					}
				}
				if !finished {
					t.Fatalf("turn %d: turn.finished not observed", i)
				}
				if st, err := m.State(id); err != nil || st != StateIdle {
					t.Fatalf("turn %d: state after a finished turn = %q, %v; want idle", i, st, err)
				}
			}
			if err := m.Stop(ctx, id); err != nil {
				t.Errorf("Stop: %v", err)
			}
		})
	}
}
