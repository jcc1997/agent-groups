package node

import (
	"context"
	"encoding/json"
	"os/exec"
	"testing"
	"time"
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
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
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
