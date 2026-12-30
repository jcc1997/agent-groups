package nodewire

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestHelloHeartbeatLifecycleJSONCompatibility pins the additive lifecycle
// field (issue #56 N3): new nodes send it, old payloads without it decode to
// the empty string, and an empty lifecycle is omitted from outbound JSON.
func TestHelloHeartbeatLifecycleJSONCompatibility(t *testing.T) {
	raw, err := json.Marshal(Hello{Protocol: ProtocolVersion, Epoch: "e1", Lifecycle: "recovering"})
	if err != nil {
		t.Fatalf("marshal hello: %v", err)
	}
	if !strings.Contains(string(raw), `"lifecycle":"recovering"`) {
		t.Fatalf("hello JSON = %s, want lifecycle=recovering", raw)
	}
	var decoded Hello
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal hello: %v", err)
	}
	if decoded.Lifecycle != "recovering" {
		t.Fatalf("hello lifecycle = %q, want recovering", decoded.Lifecycle)
	}
	var old Hello
	if err := json.Unmarshal([]byte(`{"protocol":1,"epoch":"e0"}`), &old); err != nil {
		t.Fatalf("unmarshal old hello: %v", err)
	}
	if old.Lifecycle != "" {
		t.Fatalf("old hello lifecycle = %q, want empty", old.Lifecycle)
	}

	hbRaw, err := json.Marshal(Heartbeat{Seq: 3, Lifecycle: "online"})
	if err != nil {
		t.Fatalf("marshal heartbeat: %v", err)
	}
	if !strings.Contains(string(hbRaw), `"lifecycle":"online"`) {
		t.Fatalf("heartbeat JSON = %s, want lifecycle=online", hbRaw)
	}
	var hb Heartbeat
	if err := json.Unmarshal(hbRaw, &hb); err != nil {
		t.Fatalf("unmarshal heartbeat: %v", err)
	}
	if hb.Lifecycle != "online" {
		t.Fatalf("heartbeat lifecycle = %q, want online", hb.Lifecycle)
	}
	oldHbRaw, err := json.Marshal(Heartbeat{Seq: 1})
	if err != nil {
		t.Fatalf("marshal old heartbeat: %v", err)
	}
	if strings.Contains(string(oldHbRaw), "lifecycle") {
		t.Fatalf("empty lifecycle must be omitted: %s", oldHbRaw)
	}
}
