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
		{"auth message precedence", "RUNTIME_ERROR", "API key invalid for model X", false, "AUTH_REQUIRED", false},
		{"auth word precedence", "RUNTIME_ERROR", "auth model unavailable", false, "AUTH_REQUIRED", false},
		{"author is not auth", "RUNTIME_ERROR", "author model not found", false, "MODEL_UNAVAILABLE", false},
		{"generic timeout untouched", "TURN_TIMEOUT", "turn did not finish", true, "TURN_TIMEOUT", true},
		{"invalid model response not unavailable", "RUNTIME_ERROR", "invalid model response", false, "RUNTIME_ERROR", false},
		{"reasoning unsupported not unavailable", "RUNTIME_ERROR", "reasoning_effort is not supported with this model", true, "RUNTIME_ERROR", true},
		{"tool model unsupported not unavailable", "RUNTIME_ERROR", "tool call not supported by this model", true, "RUNTIME_ERROR", true},
		{"invalid model parameter not unavailable", "RUNTIME_ERROR", "invalid model parameter: temperature", true, "RUNTIME_ERROR", true},
		{"invalid model settings not unavailable", "RUNTIME_ERROR", "invalid model settings", true, "RUNTIME_ERROR", true},
		{"model colon tool not found not unavailable", "RUNTIME_ERROR", "model gpt-4: tool not found", true, "RUNTIME_ERROR", true},
		{"model is invalid unavailable", "RUNTIME_ERROR", "model is invalid", true, "MODEL_UNAVAILABLE", false},
		{"model named not found unavailable", "RUNTIME_ERROR", "model gpt-4 not found", false, "MODEL_UNAVAILABLE", false},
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
