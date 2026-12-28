package hub

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
)

// MCP session and request-limit defaults (SEC-5). The MCP session id is a
// protocol-compatibility binding only: every request is still authenticated by
// its bearer token, and the id->agent binding prevents an agent from presenting
// another agent's known session.
const (
	defaultMCPSessionMax     = 1024
	defaultMCPSessionIdleTTL = 30 * time.Minute
	defaultMCPRatePerSecond  = 60
	defaultMCPMaxInFlight    = 64
	mcpSessionIDMaxLen       = 128
)

type mcpSession struct {
	agentID  string
	lastUsed time.Time
}

func (s *Server) mcpNowTime() time.Time {
	if s.mcpNow != nil {
		return s.mcpNow()
	}
	return time.Now()
}

// newMCPTokenValue returns an unpredictable 128-bit session id.
func newMCPTokenValue() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return "sess_" + hex.EncodeToString(buf), nil
}

func validMCPSessionID(sid string) bool {
	if len(sid) == 0 || len(sid) > mcpSessionIDMaxLen {
		return false
	}
	for i := 0; i < len(sid); i++ {
		c := sid[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-', c == '.':
		default:
			return false
		}
	}
	return true
}

func (s *Server) purgeMCPSessionsLocked(now time.Time) {
	ttl := s.mcpSessionTTL
	if ttl <= 0 {
		ttl = defaultMCPSessionIdleTTL
	}
	for sid, sess := range s.mcpSessions {
		if now.Sub(sess.lastUsed) > ttl {
			delete(s.mcpSessions, sid)
			if s.mcpAgentSession[sess.agentID] == sid {
				delete(s.mcpAgentSession, sess.agentID)
			}
		}
	}
}

// evictMCPSessionsLocked frees room for need new entries by evicting the least
// recently used sessions.
func (s *Server) evictMCPSessionsLocked(need int) {
	limit := s.mcpSessionMax
	if limit <= 0 {
		limit = defaultMCPSessionMax
	}
	for len(s.mcpSessions)+need > limit {
		var oldestID string
		var oldest mcpSession
		first := true
		for sid, sess := range s.mcpSessions {
			if first || sess.lastUsed.Before(oldest.lastUsed) {
				oldestID, oldest, first = sid, sess, false
			}
		}
		if oldestID == "" {
			break
		}
		delete(s.mcpSessions, oldestID)
		if s.mcpAgentSession[oldest.agentID] == oldestID {
			delete(s.mcpAgentSession, oldest.agentID)
		}
	}
}

// newMCPSession returns the agent's active MCP session id, reusing the existing
// binding when present so repeated initialize calls do not grow the table.
func (s *Server) newMCPSession(agentID string) (string, error) {
	now := s.mcpNowTime()
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	s.purgeMCPSessionsLocked(now)
	if sid := s.mcpAgentSession[agentID]; sid != "" {
		if sess, ok := s.mcpSessions[sid]; ok && sess.agentID == agentID {
			sess.lastUsed = now
			s.mcpSessions[sid] = sess
			return sid, nil
		}
		delete(s.mcpAgentSession, agentID)
	}
	sid, err := newMCPTokenValue()
	if err != nil {
		return "", err
	}
	for {
		if _, exists := s.mcpSessions[sid]; !exists {
			break
		}
		sid, err = newMCPTokenValue()
		if err != nil {
			return "", err
		}
	}
	s.evictMCPSessionsLocked(1)
	s.mcpSessions[sid] = mcpSession{agentID: agentID, lastUsed: now}
	s.mcpAgentSession[agentID] = sid
	return sid, nil
}

// checkMCPSession validates the Mcp-Session-Id header when the client sends one
// (D3 §1.2/§1.5 session binds agentId). A missing header is tolerated for
// legacy clients that only use the bearer token; the token remains the identity
// boundary. An expired or evicted session id is re-adopted when the agent has
// no active binding, so a persistent runtime idling past the TTL resumes
// without breaking; a known session bound to another agent, or any unknown id
// while the agent already has an active session, is rejected.
func (s *Server) checkMCPSession(r *http.Request, agentID string) error {
	now := s.mcpNowTime()
	sessionID := strings.TrimSpace(r.Header.Get("Mcp-Session-Id"))
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	s.purgeMCPSessionsLocked(now)
	if sessionID == "" {
		if sid := s.mcpAgentSession[agentID]; sid != "" {
			if sess, ok := s.mcpSessions[sid]; ok && sess.agentID == agentID {
				sess.lastUsed = now
				s.mcpSessions[sid] = sess
			}
		}
		return nil
	}
	if !validMCPSessionID(sessionID) {
		return shared.NewError(shared.CodeUnauthorized, "invalid or mismatched MCP session")
	}
	if sess, ok := s.mcpSessions[sessionID]; ok {
		if sess.agentID != agentID {
			return shared.NewError(shared.CodeUnauthorized, "invalid or mismatched MCP session")
		}
		sess.lastUsed = now
		s.mcpSessions[sessionID] = sess
		s.mcpAgentSession[agentID] = sessionID
		return nil
	}
	if sid := s.mcpAgentSession[agentID]; sid != "" {
		if _, ok := s.mcpSessions[sid]; ok {
			return shared.NewError(shared.CodeUnauthorized, "invalid or mismatched MCP session")
		}
		delete(s.mcpAgentSession, agentID)
	}
	s.evictMCPSessionsLocked(1)
	s.mcpSessions[sessionID] = mcpSession{agentID: agentID, lastUsed: now}
	s.mcpAgentSession[agentID] = sessionID
	return nil
}

// mcpSessionCount reports the number of live MCP session bindings (tests).
func (s *Server) mcpSessionCount() int {
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	return len(s.mcpSessions)
}

// acquireMCPInFlight reserves one global MCP concurrency slot.
func (s *Server) acquireMCPInFlight() bool {
	limit := s.mcpMaxInFlight
	if limit <= 0 {
		limit = defaultMCPMaxInFlight
	}
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	if s.mcpInFlight >= limit {
		return false
	}
	s.mcpInFlight++
	return true
}

func (s *Server) releaseMCPInFlight() {
	s.mcpMu.Lock()
	if s.mcpInFlight > 0 {
		s.mcpInFlight--
	}
	s.mcpMu.Unlock()
}

// allowMCPRate applies the per-agent sliding-window limit to /mcp requests.
// tools/call keeps its own stricter per-agent 10 QPS limit in app.CallTool.
func (s *Server) allowMCPRate(agentID string) bool {
	limit := s.mcpRatePerSecond
	if limit <= 0 {
		limit = defaultMCPRatePerSecond
	}
	now := s.mcpNowTime()
	cut := now.Add(-time.Second)
	s.mcpMu.Lock()
	defer s.mcpMu.Unlock()
	window := s.mcpRateWindows[agentID]
	kept := window[:0]
	for _, ts := range window {
		if ts.After(cut) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= limit {
		s.mcpRateWindows[agentID] = kept
		return false
	}
	if len(kept) == 0 {
		delete(s.mcpRateWindows, agentID)
	} else {
		s.mcpRateWindows[agentID] = kept
	}
	s.mcpRateWindows[agentID] = append(s.mcpRateWindows[agentID], now)
	return true
}
