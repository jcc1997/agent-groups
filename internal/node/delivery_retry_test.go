package node

import (
	"context"
	"fmt"
	"testing"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
	"agent-groups/internal/runtime"
)

// TestExecutorFailedAckNotServedFromDoneCache proves a delivery that failed
// with transient backpressure (QUEUE_FULL) is not remembered as a terminal ack
// by the node's command-id done cache: retrying the same delivery/command id
// runs the runtime again and can apply once capacity returns. An applied
// delivery with the same id remains deduped (cached for seq=0, persisted
// lastAppliedSeq for seq>0).
func TestExecutorFailedAckNotServedFromDoneCache(t *testing.T) {
	for _, seq := range []int64{0, 1} {
		t.Run(fmt.Sprintf("seq=%d", seq), func(t *testing.T) {
			stub := newStubBackend()
			calls := 0
			stub.sendHook = func(_ context.Context, agentID, text string, mode runtime.Mode, requestID string) (runtime.Mode, error) {
				calls++
				if calls == 1 {
					return "", &runtime.Error{Code: "QUEUE_FULL",
						Message: "too many queued sends; wait for the current turn to finish"}
				}
				return mode, nil
			}
			exec := newExecutor(stub, t.TempDir(), t.TempDir(), "test-version", testLogger())
			t.Cleanup(func() { _ = exec.Close() })

			agentID := fmt.Sprintf("agent-queue-full-%d", seq)
			start := startFrame("cmd-start-"+agentID, agentID, nodewire.AgentSpec{
				AgentSpec: protocol.AgentSpec{
					AgentID: agentID,
					Runtime: "fake",
				},
			})
			if ack := dispatchAck(t, exec, start); ack.ErrorCode != "" {
				t.Fatalf("start ack = %+v, want success", ack)
			}

			frame := deliverFrame("dlv-queue-full-"+agentID, agentID, "hello", "followup", seq)
			// First attempt overflows the runtime queue: transient error ack.
			first := dispatchAck(t, exec, frame)
			if first.ErrorCode != "QUEUE_FULL" {
				t.Fatalf("first delivery ack = %+v, want QUEUE_FULL", first)
			}
			if calls != 1 {
				t.Fatalf("backend calls after first attempt = %d, want 1", calls)
			}

			// Same delivery/command id retried after capacity returns: must be
			// re-evaluated instead of returning a cached QUEUE_FULL ack.
			retry := dispatchAck(t, exec, frame)
			if retry.ErrorCode != "" || retry.AppliedMode != "followup" || retry.Seq != seq {
				t.Fatalf("retry ack = %+v, want applied followup seq=%d", retry, seq)
			}
			if calls != 2 {
				t.Fatalf("backend calls after retry = %d, want 2 (failed ack must not be cached)", calls)
			}

			// The applied delivery remains idempotent: a duplicate of the same
			// delivery id is acknowledged without running the runtime again.
			dup := dispatchAck(t, exec, frame)
			if dup.ErrorCode != "" || dup.AppliedMode != "followup" || dup.Seq != seq {
				t.Fatalf("duplicate ack = %+v, want applied followup seq=%d", dup, seq)
			}
			if calls != 2 {
				t.Fatalf("duplicate applied delivery re-ran runtime: calls=%d, want 2", calls)
			}
		})
	}
}
