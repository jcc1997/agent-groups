package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestOpenCodePromptIdempotencyKeyEndToEnd verifies the hub delivery
// requestId (SendWithRequestID) reaches the OpenCode adapter as
// Inbound.IdempotencyKey and becomes the vendor prompt `id`: retrying a failed
// delivery with the same requestId sends the identical deterministic msg_*
// idempotency id, while the first attempt's failure was not cached.
func TestOpenCodePromptIdempotencyKeyEndToEnd(t *testing.T) {
	installFakeCLI(t, fakeOpencodeBin, "opencode")
	recordPath := filepath.Join(t.TempDir(), "opencode-record.jsonl")
	t.Setenv("FAKE_OPENCODE_RECORD", recordPath)
	t.Setenv("FAKE_OPENCODE_PROMPT_FAIL_ONCE", "1")
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.RequestTimeout = 5 * time.Second
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("opencode", "ag-opencode-idem")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	if _, err := m.SendWithRequestID(ctx, "ag-opencode-idem", "retry me", ModeFollowup, "dlv-opencode-idem-1"); err == nil {
		t.Fatalf("first send unexpectedly succeeded")
	}
	if _, err := m.SendWithRequestID(ctx, "ag-opencode-idem", "retry me", ModeFollowup, "dlv-opencode-idem-1"); err != nil {
		t.Fatalf("retry with same requestId: %v", err)
	}

	raw, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read fake opencode record: %v", err)
	}
	ids := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) != nil {
			continue
		}
		typ, _ := rec["type"].(string)
		switch typ {
		case "prompt_failed", "prompt":
			id, _ := rec["id"].(string)
			ids[typ] = id
		}
	}
	failedID := ids["prompt_failed"]
	acceptedID := ids["prompt"]
	if failedID == "" || !strings.HasPrefix(failedID, "msg_") {
		t.Fatalf("prompt_failed id = %q, want msg_* idempotency id (records:\n%s)", failedID, raw)
	}
	if acceptedID != failedID {
		t.Fatalf("retry prompt id = %q, want same idempotency key as failed attempt %q", acceptedID, failedID)
	}
}
