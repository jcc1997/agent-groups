package codex

import "testing"

func TestMapRuntimeErrorCodeModelUnavailable(t *testing.T) {
	for _, msg := range []string{"model_not_found: gpt-x", "model not found", "invalid model gpt-x", "model is unavailable"} {
		if got := mapRuntimeErrorCode(msg); got != "MODEL_UNAVAILABLE" {
			t.Fatalf("mapRuntimeErrorCode(%q) = %q, want MODEL_UNAVAILABLE", msg, got)
		}
	}
}
