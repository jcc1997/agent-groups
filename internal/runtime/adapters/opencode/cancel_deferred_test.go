package opencode

import (
	"io"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/adapterutil"
)

// A turn that ended naturally while its interrupt HTTP is in flight is
// deferred; the grace timer (onForceEnd) must finish/dispatch without killing
// the resident server (and thus without killing the next turn).
func TestDeferredInterruptForceEndDoesNotKillServer(t *testing.T) {
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start sleep: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_, _ = cmd.Process.Wait()
	})
	a := &Adapter{
		emit:        adapterutil.NewEmitter(io.Discard),
		stopCh:      make(chan struct{}),
		turnTimeout: time.Hour,
		finished:    false,
	}
	engine := attachUnitTurnEngine(a, nil)
	engine.HandleSend(adapterproto.Inbound{RequestID: "r1", Text: "unit"}, "followup")
	turn := unitTurnState()
	turn.interruptInFlight = true
	turn.interruptDeferred = true
	a.turn = turn
	a.cmd = cmd
	a.onForceEnd("r1")
	if engine.ActiveTurn() != nil || a.turn != nil {
		t.Fatalf("deferred forceEnd left turn active: %+v", a.turn)
	}
	time.Sleep(50 * time.Millisecond)
	if err := cmd.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("deferred forceEnd killed server process: %v", err)
	}
}
