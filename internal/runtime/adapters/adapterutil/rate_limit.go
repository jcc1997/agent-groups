package adapterutil

import "strings"

// CodeRateLimited is the unified error code emitted when a provider throttles a
// request (HTTP 429 or an explicit rate/concurrency/usage/quota limit).
const CodeRateLimited = "RATE_LIMITED"

// IsRateLimitError reports whether a provider response describes a rate limit:
// an HTTP 429 status, or a type/message carrying an explicit limit marker.
func IsRateLimitError(status int, typ, msg string) bool {
	if status == 429 {
		return true
	}
	return IsRateLimitMessage(typ) || IsRateLimitMessage(msg)
}

// IsRateLimitMessage reports whether s carries an explicit rate-limit marker
// (case-insensitive). It is shared with NormalizeError.
func IsRateLimitMessage(s string) bool {
	lower := strings.ToLower(s)
	for _, marker := range []string{
		"rate_limit",
		"rate limit",
		"concurrency limit",
		"usage limit",
		"quota",
	} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
