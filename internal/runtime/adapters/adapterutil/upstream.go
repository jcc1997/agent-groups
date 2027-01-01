package adapterutil

import (
	"regexp"
	"strings"
)

// CodeUpstreamUnavailable is the unified error code emitted when the model
// provider's upstream is unavailable (HTTP 503, no healthy upstream, or a
// failed connection to the upstream). Like RATE_LIMITED it is non-retryable so
// the platform never auto-loops on a sustained upstream outage.
const CodeUpstreamUnavailable = "UPSTREAM_UNAVAILABLE"

// upstreamStatusRe matches an explicit upstream 5xx marker such as
// "upstream_status=503", "upstream_status: 502" or "upstream status 504".
var upstreamStatusRe = regexp.MustCompile(`upstream[_ ]status[^0-9]{0,8}(5\d\d)\b`)

// IsUpstreamUnavailableMessage reports whether s carries an explicit upstream
// outage marker (case-insensitive): "no healthy upstream", the codex
// httpConnectionFailed error code, or an upstream (5xx) status.
func IsUpstreamUnavailableMessage(s string) bool {
	lower := strings.ToLower(s)
	if strings.Contains(lower, "no healthy upstream") || strings.Contains(lower, "httpconnectionfailed") {
		return true
	}
	return upstreamStatusRe.MatchString(lower)
}
