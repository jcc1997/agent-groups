package adapterutil

import "testing"

func TestIsUpstreamUnavailableMessage(t *testing.T) {
	cases := []struct {
		name string
		msg  string
		want bool
	}{
		{"no healthy upstream", "503 no healthy upstream", true},
		{"no healthy upstream case-insensitive", "No Healthy Upstream", true},
		{"codex httpConnectionFailed", "provider error kind=HTTPConnectionFailed", true},
		{"upstream_status equals 503", "provider/model/upstream_status=503/cause=connect", true},
		{"upstream_status colon 502", "upstream_status: 502", true},
		{"upstream status space 504", "upstream status 504", true},
		{"upstream_status 4xx is not upstream", "upstream_status=404", false},
		{"upstream_status without code", "upstream_status internal", false},
		{"plain server error", "internal server error", false},
		{"model not found", "model not found", false},
		{"generic error", "boom", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsUpstreamUnavailableMessage(tc.msg); got != tc.want {
				t.Fatalf("IsUpstreamUnavailableMessage(%q) = %v, want %v", tc.msg, got, tc.want)
			}
		})
	}
}

func TestNormalizeUpstreamUnavailableError(t *testing.T) {
	cases := []struct {
		name      string
		code      string
		message   string
		retryable bool
		wantCode  string
		wantRetry bool
	}{
		{"codex code httpConnectionFailed", "httpConnectionFailed", "unexpected status 503: no healthy upstream", true, "UPSTREAM_UNAVAILABLE", false},
		{"code only httpConnectionFailed", "httpConnectionFailed", "", true, "UPSTREAM_UNAVAILABLE", false},
		{"message no healthy upstream", "RUNTIME_ERROR", "503 no healthy upstream", true, "UPSTREAM_UNAVAILABLE", false},
		{"message upstream_status 5xx", "RUNTIME_ERROR", "provider=aip upstream_status=503 cause=reset", true, "UPSTREAM_UNAVAILABLE", false},
		{"already unified", "UPSTREAM_UNAVAILABLE", "whatever", true, "UPSTREAM_UNAVAILABLE", false},
		{"auth precedence", "AUTH_REQUIRED", "503 no healthy upstream", true, "AUTH_REQUIRED", false},
		{"model precedence", "RUNTIME_ERROR", "model not found; 503 no healthy upstream", true, "MODEL_UNAVAILABLE", false},
		{"rate-limit precedence", "RUNTIME_ERROR", "rate limit exceeded; upstream_status=503", true, "RATE_LIMITED", false},
		{"plain internal error untouched", "RUNTIME_ERROR", "internal server error", true, "RUNTIME_ERROR", true},
		{"upstream 4xx untouched", "RUNTIME_ERROR", "upstream_status=404", true, "RUNTIME_ERROR", true},
		{"timeout untouched", "TURN_TIMEOUT", "turn did not finish", true, "TURN_TIMEOUT", true},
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
