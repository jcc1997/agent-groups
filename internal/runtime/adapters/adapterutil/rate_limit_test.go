package adapterutil

import "testing"

func TestIsRateLimitError(t *testing.T) {
	cases := []struct {
		name   string
		status int
		typ    string
		msg    string
		want   bool
	}{
		{"http 429", 429, "", "", true},
		{"429 with generic body", 429, "", "Too Many Requests", true},
		{"type rate_limit_error", 0, "rate_limit_error", "", true},
		{"message rate limited", 0, "", "Rate limit exceeded", true},
		{"concurrency limit", 0, "", "workspace concurrency limit (current limit: 20)", true},
		{"usage limit", 0, "", "usage limit reached", true},
		{"quota exceeded", 0, "", "quota exceeded", true},
		{"case insensitive", 0, "RATE_LIMIT_ERROR", "USAGE LIMIT", true},
		{"turn timeout", 0, "TURN_TIMEOUT", "turn did not finish", false},
		{"internal server error 500", 500, "", "internal server error", false},
		{"plain 500", 500, "RUNTIME_ERROR", "", false},
		{"model not found", 0, "", "model not found", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsRateLimitError(tc.status, tc.typ, tc.msg); got != tc.want {
				t.Fatalf("IsRateLimitError(%d,%q,%q) = %v, want %v",
					tc.status, tc.typ, tc.msg, got, tc.want)
			}
		})
	}
}

func TestNormalizeRateLimitedError(t *testing.T) {
	cases := []struct {
		name      string
		code      string
		message   string
		retryable bool
		wantCode  string
		wantRetry bool
	}{
		{"rate limit message forces non-retryable", "TURN_FAILED", "Rate limit exceeded", true, "RATE_LIMITED", false},
		{"rate_limit_error code", "rate_limit_error", "", true, "RATE_LIMITED", false},
		{"concurrency limit message", "RUNTIME_ERROR", "workspace concurrency limit (current limit: 20)", true, "RATE_LIMITED", false},
		{"usage limit message", "RUNTIME_ERROR", "usage limit reached", true, "RATE_LIMITED", false},
		{"quota message", "RUNTIME_ERROR", "quota exceeded", false, "RATE_LIMITED", false},
		{"already unified", "RATE_LIMITED", "whatever", true, "RATE_LIMITED", false},
		{"auth precedence", "AUTH_REQUIRED", "rate limit exceeded", true, "AUTH_REQUIRED", false},
		{"auth message precedence", "RUNTIME_ERROR", "auth failed: rate limit", true, "AUTH_REQUIRED", false},
		{"model precedence", "RUNTIME_ERROR", "model not found while rate limited", true, "MODEL_UNAVAILABLE", false},
		{"unrelated timeout untouched", "TURN_TIMEOUT", "turn did not finish", true, "TURN_TIMEOUT", true},
		{"internal server error untouched", "RUNTIME_ERROR", "internal server error", true, "RUNTIME_ERROR", true},
		{"model not found still model unavailable", "RUNTIME_ERROR", "model not found", true, "MODEL_UNAVAILABLE", false},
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
