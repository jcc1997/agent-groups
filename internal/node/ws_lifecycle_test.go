package node

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
)

func TestCurrentNodeLifecycleWindow(t *testing.T) {
	oldWindow, oldStart := nodeLifecycleRecoveringWindow, nodeStartedAt
	t.Cleanup(func() { nodeLifecycleRecoveringWindow, nodeStartedAt = oldWindow, oldStart })

	nodeLifecycleRecoveringWindow = time.Minute
	nodeStartedAt = time.Now()
	if got := currentNodeLifecycle(); got != shared.NodeLifecycleRecovering {
		t.Fatalf("fresh process lifecycle = %q, want recovering", got)
	}
	nodeStartedAt = time.Now().Add(-2 * time.Minute)
	if got := currentNodeLifecycle(); got != shared.NodeLifecycleOnline {
		t.Fatalf("settled process lifecycle = %q, want online", got)
	}
}

func TestRunWSAdvertisesRecoveringLifecycle(t *testing.T) {
	oldWindow, oldStart := nodeLifecycleRecoveringWindow, nodeStartedAt
	nodeLifecycleRecoveringWindow = time.Hour
	nodeStartedAt = time.Now()
	t.Cleanup(func() { nodeLifecycleRecoveringWindow, nodeStartedAt = oldWindow, oldStart })

	oldInterval := wsHeartbeatInterval
	wsHeartbeatInterval = 25 * time.Millisecond
	t.Cleanup(func() { wsHeartbeatInterval = oldInterval })

	exec, _ := newExecutorForTest(t)
	hub := newFakeHub(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() {
		runErr <- NewClient(hub.srv.URL).RunWS(ctx,
			Config{HubURL: hub.srv.URL, NodeID: "n", Token: "tok", Name: "node"}, exec)
	}()

	hello := hub.waitHello(t)
	if hello.Lifecycle != shared.NodeLifecycleRecovering {
		t.Fatalf("hello lifecycle = %q, want recovering", hello.Lifecycle)
	}
	hub.waitFrame(t, 10*time.Second, "heartbeat carrying recovering lifecycle", func(f nodewire.Frame) bool {
		if f.Type != nodewire.TypeNodeHeartbeat {
			return false
		}
		var hb nodewire.Heartbeat
		return json.Unmarshal(f.Payload, &hb) == nil && hb.Lifecycle == shared.NodeLifecycleRecovering
	})

	cancel()
	select {
	case <-runErr:
	case <-time.After(5 * time.Second):
		t.Fatal("RunWS did not return after cancel")
	}
}
