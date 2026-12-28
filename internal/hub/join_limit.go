package hub

import (
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
)

// /nodes/join is the only unauthenticated write route (it exchanges a
// one-time join token for a node token) and reads the request body before the
// token is checked. A light per-client sliding-window limit (SEC-7) bounds
// rapid join/retry floods without affecting the normal one-join-per-node flow.
const (
	defaultNodeJoinRateLimit  = 20
	defaultNodeJoinRateWindow = time.Minute
	maxNodeJoinRateKeys       = 1024
)

// rateLimitNodeJoin rejects join attempts over the limit with 429 +
// Retry-After before any body decoding happens.
func (s *Server) rateLimitNodeJoin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if retry, ok := s.allowNodeJoin(nodeJoinClientKey(r)); !ok {
			w.Header().Set("Retry-After", strconv.Itoa(retry))
			writeError(w, shared.NewError(shared.CodeRateLimited, "too many node join attempts").
				WithHint("wait before retrying the join").WithRetryable())
			return
		}
		next.ServeHTTP(w, r)
	})
}

// nodeJoinClientKey uses the transport peer address. Forwarding headers are
// not trusted (they are spoofable when the hub is bound directly); behind the
// official loopback reverse proxy every request shares the proxy address, so
// the limit still bounds the total join rate globally.
func nodeJoinClientKey(r *http.Request) string {
	addr := strings.TrimSpace(r.RemoteAddr)
	if host, _, err := net.SplitHostPort(addr); err == nil && host != "" {
		return host
	}
	if addr != "" {
		return addr
	}
	return "unknown"
}

// allowNodeJoin records one attempt for key, returning retryAfter seconds when
// the sliding window is full. Tests override joinRateLimit/joinRateWindow/joinNow.
func (s *Server) allowNodeJoin(key string) (retryAfter int, ok bool) {
	limit := s.joinRateLimit
	if limit <= 0 {
		limit = defaultNodeJoinRateLimit
	}
	window := s.joinRateWindow
	if window <= 0 {
		window = defaultNodeJoinRateWindow
	}
	now := s.joinNowTime()
	cut := now.Add(-window)

	s.joinMu.Lock()
	defer s.joinMu.Unlock()
	if s.joinWindows == nil {
		s.joinWindows = map[string][]time.Time{}
	}
	windowTimes := s.joinWindows[key]
	kept := windowTimes[:0]
	for _, ts := range windowTimes {
		if ts.After(cut) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= limit {
		s.joinWindows[key] = kept
		wait := kept[0].Add(window).Sub(now)
		retry := int(math.Ceil(wait.Seconds()))
		if retry < 1 {
			retry = 1
		}
		return retry, false
	}
	kept = append(kept, now)
	s.joinWindows[key] = kept
	if len(s.joinWindows) > maxNodeJoinRateKeys {
		s.evictJoinWindowLocked(cut)
	}
	return 0, true
}

// evictJoinWindowLocked keeps the per-IP table bounded: first drop expired
// entries, then the key with the oldest last attempt if still over the cap.
func (s *Server) evictJoinWindowLocked(cut time.Time) {
	for key, ts := range s.joinWindows {
		if len(ts) == 0 || !ts[len(ts)-1].After(cut) {
			delete(s.joinWindows, key)
		}
	}
	for len(s.joinWindows) > maxNodeJoinRateKeys {
		oldestKey := ""
		var oldest time.Time
		for key, ts := range s.joinWindows {
			last := ts[len(ts)-1]
			if oldestKey == "" || last.Before(oldest) {
				oldestKey, oldest = key, last
			}
		}
		if oldestKey == "" {
			return
		}
		delete(s.joinWindows, oldestKey)
	}
}

func (s *Server) joinNowTime() time.Time {
	if s.joinNow != nil {
		return s.joinNow()
	}
	return time.Now()
}
