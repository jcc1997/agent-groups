package node

import (
	"context"
	"encoding/json"
	"os/exec"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/detect"
	"agent-groups/internal/nodewire"
)

type capabilitiesPayload struct {
	Runtimes []struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	} `json:"runtimes"`
	Compact bool `json:"compact"`
}

func decodeCapabilities(t *testing.T, raw json.RawMessage) capabilitiesPayload {
	t.Helper()
	var caps capabilitiesPayload
	if err := json.Unmarshal(raw, &caps); err != nil {
		t.Fatalf("capabilities JSON invalid: %v (%s)", err, raw)
	}
	return caps
}

func findRuntime(caps capabilitiesPayload, id string) (string, bool) {
	for _, rt := range caps.Runtimes {
		if rt.ID == id {
			return rt.Version, true
		}
	}
	return "", false
}

func TestCapabilitiesFakeRuntimeGate(t *testing.T) {
	resetCapabilitiesCacheForTest()
	t.Cleanup(resetCapabilitiesCacheForTest)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	t.Setenv("AG_E2E_FAKE_RUNTIME", "")
	without := decodeCapabilities(t, Capabilities(ctx))
	if !without.Compact {
		t.Fatalf("node did not advertise compact capability: %+v", without)
	}
	if _, ok := findRuntime(without, "fake"); ok {
		t.Fatalf("fake runtime advertised without AG_E2E_FAKE_RUNTIME=1: %+v", without)
	}

	t.Setenv("AG_E2E_FAKE_RUNTIME", "1")
	with := decodeCapabilities(t, Capabilities(ctx))
	if !with.Compact {
		t.Fatalf("node did not advertise compact capability with fake runtime: %+v", with)
	}
	version, ok := findRuntime(with, "fake")
	if !ok {
		t.Fatalf("fake runtime missing with AG_E2E_FAKE_RUNTIME=1: %+v", with)
	}
	if version != "in-process" {
		t.Fatalf("fake runtime version = %q, want in-process", version)
	}

	// Only the exact value "1" enables the fake runtime.
	t.Setenv("AG_E2E_FAKE_RUNTIME", "true")
	other := decodeCapabilities(t, Capabilities(ctx))
	if _, ok := findRuntime(other, "fake"); ok {
		t.Fatalf("fake runtime advertised for AG_E2E_FAKE_RUNTIME=true: %+v", other)
	}
}

// TestCapabilitiesOpencodeIsDynamic pins that a Node advertises opencode only
// when the CLI is actually visible on its PATH — never as a hard-coded list
// entry (remote nodes without opencode must keep their old capability set).
func TestCapabilitiesOpencodeIsDynamic(t *testing.T) {
	// A real `opencode --version` probe can take longer than detect's 2s default
	// under heavy machine load; give this test a longer probe budget without
	// changing the production default or the detection path.
	oldDetector := capabilitiesDetector
	capabilitiesDetector = detect.NewWithTimeout(30 * time.Second)
	t.Cleanup(func() { capabilitiesDetector = oldDetector })

	resetCapabilitiesCacheForTest()
	t.Cleanup(resetCapabilitiesCacheForTest)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	t.Setenv("AG_E2E_FAKE_RUNTIME", "")
	caps := decodeCapabilities(t, Capabilities(ctx))
	_, installed := exec.LookPath("opencode")
	version, advertised := findRuntime(caps, "opencode")
	if installed != nil {
		if advertised {
			t.Fatalf("opencode advertised without an opencode binary on PATH: %+v", caps)
		}
		return
	}
	if !advertised {
		t.Fatalf("opencode binary on PATH but not advertised in capabilities: %+v", caps)
	}
	if version == "" {
		t.Fatalf("opencode capability has no probed version: %+v", caps)
	}
}

// TestCapabilitiesCacheAndSingleflight pins the capability detection cache:
// concurrent Capabilities calls share a single CLI probe, results are reused
// within the TTL, and one more probe refreshes the cache after it expires.
func TestCapabilitiesCacheAndSingleflight(t *testing.T) {
	resetCapabilitiesCacheForTest()
	t.Cleanup(resetCapabilitiesCacheForTest)

	oldTTL := capabilitiesCacheTTL
	capabilitiesCacheTTL = 40 * time.Millisecond
	t.Cleanup(func() { capabilitiesCacheTTL = oldTTL })

	var mu sync.Mutex
	calls := 0
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	released := false
	closeRelease := func() {
		if !released {
			released = true
			close(release)
		}
	}
	oldProbe := capabilitiesProbe
	capabilitiesProbe = func(ctx context.Context) shared.RuntimeDetection {
		mu.Lock()
		calls++
		mu.Unlock()
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return shared.RuntimeDetection{
			shared.RuntimeClaude: shared.RuntimeInfo{Available: true, Version: "claude v-stub"},
		}
	}
	t.Cleanup(func() {
		closeRelease()
		capabilitiesProbe = oldProbe
	})

	const callers = 8
	results := make(chan json.RawMessage, callers)
	for i := 0; i < callers; i++ {
		go func() { results <- Capabilities(context.Background()) }()
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("capabilities probe never started")
	}
	// Let the remaining callers stack up on the in-flight probe.
	time.Sleep(25 * time.Millisecond)
	closeRelease()

	for i := 0; i < callers; i++ {
		caps := decodeCapabilities(t, <-results)
		version, ok := findRuntime(caps, "claude")
		if !ok || version != "claude v-stub" {
			t.Fatalf("capabilities claude = %q (present=%v), want claude v-stub", version, ok)
		}
	}
	mu.Lock()
	got := calls
	mu.Unlock()
	if got != 1 {
		t.Fatalf("probe calls under concurrent Capabilities = %d, want 1 (singleflight)", got)
	}

	// Within TTL the cached detection is reused without another probe.
	_ = Capabilities(context.Background())
	mu.Lock()
	got = calls
	mu.Unlock()
	if got != 1 {
		t.Fatalf("probe calls within TTL = %d, want 1 (cached)", got)
	}

	// Once the TTL elapses one more probe refreshes the cache.
	time.Sleep(capabilitiesCacheTTL + 20*time.Millisecond)
	_ = Capabilities(context.Background())
	mu.Lock()
	got = calls
	mu.Unlock()
	if got != 2 {
		t.Fatalf("probe calls after TTL = %d, want 2", got)
	}
}

// TestRunWSHeartbeatNotBlockedBySlowCapabilitiesProbe pins that node.heartbeat
// keeps flowing while a stale capability refresh is blocked in a slow CLI
// probe: the heartbeat tick only reads the cached snapshot and refreshes async.
func TestRunWSHeartbeatNotBlockedBySlowCapabilitiesProbe(t *testing.T) {
	resetCapabilitiesCacheForTest()
	t.Cleanup(resetCapabilitiesCacheForTest)

	oldTTL := capabilitiesCacheTTL
	capabilitiesCacheTTL = 10 * time.Millisecond
	t.Cleanup(func() { capabilitiesCacheTTL = oldTTL })

	oldInterval := wsHeartbeatInterval
	wsHeartbeatInterval = 25 * time.Millisecond
	t.Cleanup(func() { wsHeartbeatInterval = oldInterval })

	release := make(chan struct{})
	probeStarted := make(chan struct{}, 1)
	probeDone := make(chan struct{})
	var slowStarted int32
	released := false
	closeRelease := func() {
		if !released {
			released = true
			close(release)
		}
	}
	var calls int32
	oldProbe := capabilitiesProbe
	capabilitiesProbe = func(ctx context.Context) shared.RuntimeDetection {
		if atomic.AddInt32(&calls, 1) == 1 {
			// node.hello seeds the cache quickly.
			return shared.RuntimeDetection{
				shared.RuntimeClaude:   shared.RuntimeInfo{Available: true, Version: "claude v-stub"},
				shared.RuntimeOpencode: shared.RuntimeInfo{Available: true, Version: "opencode v-stub"},
			}
		}
		atomic.StoreInt32(&slowStarted, 1)
		select {
		case probeStarted <- struct{}{}:
		default:
		}
		<-release
		close(probeDone)
		return shared.RuntimeDetection{}
	}
	t.Cleanup(func() {
		closeRelease()
		if atomic.LoadInt32(&slowStarted) == 1 {
			select {
			case <-probeDone:
			case <-time.After(5 * time.Second):
			}
		}
		capabilitiesProbe = oldProbe
	})

	exec, _ := newExecutorForTest(t)
	hub := newFakeHub(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runErr := make(chan error, 1)
	go func() {
		runErr <- NewClient(hub.srv.URL).RunWS(ctx,
			Config{HubURL: hub.srv.URL, NodeID: "n", Token: "tok", Name: "node"}, exec)
	}()

	_ = hub.waitHello(t)

	first := hub.waitFrame(t, 5*time.Second, "first heartbeat", func(f nodewire.Frame) bool {
		return f.Type == nodewire.TypeNodeHeartbeat
	})
	var firstHB nodewire.Heartbeat
	if err := json.Unmarshal(first.Payload, &firstHB); err != nil {
		t.Fatalf("decode first heartbeat: %v", err)
	}

	select {
	case <-probeStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("stale capabilities async refresh never started")
	}

	// The refresh probe is still blocked; heartbeats must keep advancing.
	next := hub.waitFrame(t, 5*time.Second, "heartbeat while slow capabilities probe is in flight", func(f nodewire.Frame) bool {
		if f.Type != nodewire.TypeNodeHeartbeat {
			return false
		}
		var hb nodewire.Heartbeat
		return json.Unmarshal(f.Payload, &hb) == nil && hb.Seq >= firstHB.Seq+2
	})
	var nextHB nodewire.Heartbeat
	if err := json.Unmarshal(next.Payload, &nextHB); err != nil {
		t.Fatalf("decode heartbeat while probe blocked: %v", err)
	}
	if nextHB.Seq <= firstHB.Seq {
		t.Fatalf("heartbeat seq did not advance while probe blocked: first=%d next=%d", firstHB.Seq, nextHB.Seq)
	}

	cancel()
	select {
	case <-runErr:
	case <-time.After(10 * time.Second):
		t.Fatal("RunWS did not return after cancel")
	}
}
