package hub

import (
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
)

// #70 watchdog callback endpoint limits.
const (
	// watchdogCallbackMaxBody bounds the callback request body (4KB).
	watchdogCallbackMaxBody = 4 << 10
	// watchdogCallbackRateLimit / watchdogCallbackRateWindow bound callback
	// requests per watchdog (60/minute).
	watchdogCallbackRateLimit  = 60
	watchdogCallbackRateWindow = time.Minute
	// watchdogCallbackIdemWindow is how long an Idempotency-Key dedupes repeat
	// callbacks (10 minutes).
	watchdogCallbackIdemWindow = 10 * time.Minute
	// watchdogCallbackMaxKeys bounds the in-memory limiter/idempotency tables.
	watchdogCallbackMaxKeys = 1024
)

// handleWatchdogCallback serves POST /api/v1/watchdogs/{id}/callback. It does
// not use the boss token: an external caller authenticates with the
// per-watchdog secret (X-Watchdog-Secret header or ?secret= query). The Hub is
// generic: it knows nothing about GitHub/git, and any external system uses the
// same hook. Statuses: 404 unknown/non-callback id, 401 bad secret, 413 body
// >4KB, 409 watchdog not active, 429 rate limited (60/min per watchdog),
// 200 fired (or fired:false on an Idempotency-Key replay within 10 minutes).
func (s *Server) handleWatchdogCallback(w http.ResponseWriter, r *http.Request) {
	watchdogID := r.PathValue("id")
	if watchdogID == "" {
		writeError(w, shared.NotFound("watchdog not found"))
		return
	}

	// Rate limit per watchdog first (before reading the body or the secret) so
	// secret guessing and body floods are both bounded.
	if retry, ok := s.allowWatchdogCallback(watchdogID); !ok {
		w.Header().Set("Retry-After", strconv.Itoa(retry))
		writeError(w, shared.NewError(shared.CodeRateLimited, "too many watchdog callback requests").
			WithHint("wait before retrying").WithRetryable())
		return
	}

	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, watchdogCallbackMaxBody))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, shared.NewError(shared.CodePayloadTooLarge, "callback body too large").
				WithHint("callback body must be at most 4KB"))
			return
		}
		if isTimeoutError(err) {
			writeError(w, shared.NewError(shared.CodeRequestTimeout, "request body read timed out").WithRetryable())
			return
		}
		writeError(w, shared.BadArg("read request body failed"))
		return
	}

	secret := strings.TrimSpace(r.Header.Get("X-Watchdog-Secret"))
	if secret == "" {
		secret = strings.TrimSpace(r.URL.Query().Get("secret"))
	}

	wd, err := s.app.AuthorizeWatchdogCallback(r.Context(), watchdogID, secret)
	if err != nil {
		writeError(w, err)
		return
	}

	if idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key")); idemKey != "" {
		if s.watchdogCallbackReplay(watchdogID, idemKey) {
			writeOK(w, map[string]any{"watchdogId": watchdogID, "fired": false})
			return
		}
	}

	fired, err := s.app.FireWatchdogCallback(r.Context(), wd, s.wdCbNowTime().UTC(), string(body))
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, map[string]any{"watchdogId": watchdogID, "fired": fired})
}

func (s *Server) wdCbNowTime() time.Time {
	if s.wdCbNow != nil {
		return s.wdCbNow()
	}
	return time.Now()
}

// allowWatchdogCallback records one attempt for watchdogID in a sliding
// window, returning retryAfter seconds when the window is full.
func (s *Server) allowWatchdogCallback(watchdogID string) (retryAfter int, ok bool) {
	limit := s.wdCbRateLimit
	if limit <= 0 {
		limit = watchdogCallbackRateLimit
	}
	window := s.wdCbRateWindow
	if window <= 0 {
		window = watchdogCallbackRateWindow
	}
	now := s.wdCbNowTime()
	cut := now.Add(-window)

	s.wdCbMu.Lock()
	defer s.wdCbMu.Unlock()
	if s.wdCbWindows == nil {
		s.wdCbWindows = map[string][]time.Time{}
	}
	times := s.wdCbWindows[watchdogID]
	kept := times[:0]
	for _, ts := range times {
		if ts.After(cut) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= limit {
		s.wdCbWindows[watchdogID] = kept
		wait := kept[0].Add(window).Sub(now)
		retry := int(math.Ceil(wait.Seconds()))
		if retry < 1 {
			retry = 1
		}
		return retry, false
	}
	kept = append(kept, now)
	s.wdCbWindows[watchdogID] = kept
	if len(s.wdCbWindows) > watchdogCallbackMaxKeys {
		s.evictWatchdogCallbackLocked(cut)
	}
	return 0, true
}

// evictWatchdogCallbackLocked keeps the limiter table bounded: drop expired
// entries, then evict the oldest if still over the cap.
func (s *Server) evictWatchdogCallbackLocked(cut time.Time) {
	for key, ts := range s.wdCbWindows {
		if len(ts) == 0 || !ts[len(ts)-1].After(cut) {
			delete(s.wdCbWindows, key)
		}
	}
	for len(s.wdCbWindows) > watchdogCallbackMaxKeys {
		oldestKey := ""
		var oldest time.Time
		for key, ts := range s.wdCbWindows {
			last := ts[len(ts)-1]
			if oldestKey == "" || last.Before(oldest) {
				oldestKey, oldest = key, last
			}
		}
		if oldestKey == "" {
			return
		}
		delete(s.wdCbWindows, oldestKey)
	}
}

// watchdogCallbackReplay reports whether (watchdogID, key) was already claimed
// within the dedupe window (a replay → do not fire). Otherwise it records the
// key and returns false.
func (s *Server) watchdogCallbackReplay(watchdogID, key string) bool {
	now := s.wdCbNowTime()
	cut := now.Add(-watchdogCallbackIdemWindow)
	full := watchdogID + "\x00" + key

	s.wdCbMu.Lock()
	defer s.wdCbMu.Unlock()
	if s.wdCbIdem == nil {
		s.wdCbIdem = map[string]time.Time{}
	}
	if ts, exists := s.wdCbIdem[full]; exists && ts.After(cut) {
		return true
	}
	s.wdCbIdem[full] = now
	if len(s.wdCbIdem) > watchdogCallbackMaxKeys {
		for k, ts := range s.wdCbIdem {
			if !ts.After(cut) {
				delete(s.wdCbIdem, k)
			}
		}
	}
	return false
}
