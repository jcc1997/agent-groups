package adapterutil

import "testing"

func TestNormalizeModelUnavailableError(t *testing.T) {
	cases := []struct {
		name      string
		code      string
		message   string
		retryable bool
		wantCode  string
		wantRetry bool
	}{
		{"codex model_not_found", "RUNTIME_ERROR", "model_not_found: gpt-x", true, "MODEL_UNAVAILABLE", false},
		{"claude unavailable", "RUNTIME_ERROR", "API Error: model is not available for this key", false, "MODEL_UNAVAILABLE", false},
		{"pi invalid model", "RUNTIME_ERROR", "invalid model: nope", true, "MODEL_UNAVAILABLE", false},
		{"dsh unavailable", "", "unknown model requested", false, "MODEL_UNAVAILABLE", false},
		{"already unified", "MODEL_UNAVAILABLE", "whatever", true, "MODEL_UNAVAILABLE", false},
		{"auth precedence", "AUTH_REQUIRED", "API key invalid for model", false, "AUTH_REQUIRED", false},
		{"generic timeout untouched", "TURN_TIMEOUT", "turn did not finish", true, "TURN_TIMEOUT", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, retryable := NormalizeError(tc.code, tc.message, tc.retryable)
			if code != tc.wantCode || retryable != tc.wantRetry {
				t.Fatalf("NormalizeError(%q,%q,%v) = (%q,%v), want (%q,%v)",
					tc.code, tc.message, tc.retryable, code, retryable, tc.wantCode, tc.wantRetry)
			}
		})
	}
}
