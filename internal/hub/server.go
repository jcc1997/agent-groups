// Package hub exposes the boss HTTP API and the shared MCP endpoint.
package hub

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/token"
)

// Deps are the hub server dependencies.
type Deps struct {
	Config  config.Config
	DB      *sqlite.DB
	DataDir string
	Version string
}

// Server serves the boss API (/api/v1) and the MCP endpoint (/mcp).
type Server struct {
	cfg       config.Config
	db        *sqlite.DB
	dataDir   string
	version   string
	startedAt time.Time
}

// New builds a hub server.
func New(d Deps) *Server {
	return &Server{
		cfg:       d.Config,
		db:        d.DB,
		dataDir:   d.DataDir,
		version:   d.Version,
		startedAt: time.Now().UTC(),
	}
}

// Handler returns the HTTP handler tree.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/health", s.handleHealth)
	mux.Handle("/api/v1/meta", s.requireKind(token.KindBoss, http.HandlerFunc(s.handleMeta)))
	mux.Handle("/mcp", s.requireKind(token.KindAgent, http.HandlerFunc(s.handleMCP)))
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "GET only")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"data": map[string]any{
			"status":     "ok",
			"version":    s.version,
			"started_at": s.startedAt.Format(time.RFC3339),
		},
	})
}

func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "GET only")
		return
	}
	schemaVersion, err := s.db.SchemaVersion()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "INTERNAL", "read schema version")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true,
		"data": map[string]any{
			"version":           s.version,
			"db_schema_version": schemaVersion,
			"data_dir":          s.dataDir,
			"started_at":        s.startedAt.Format(time.RFC3339),
			// runtime detection lands in M1.
			"runtimes": map[string]any{},
		},
	})
}

// requireKind authenticates the bearer token and requires the given token kind.
func (s *Server) requireKind(kind string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := bearerToken(r)
		if raw == "" {
			writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "missing bearer token")
			return
		}
		var gotKind string
		var agentID sql.NullString
		err := s.db.QueryRow(
			`SELECT kind, agent_id FROM access_tokens WHERE token_hash = ? AND revoked_at IS NULL`,
			token.Hash(raw),
		).Scan(&gotKind, &agentID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			writeError(w, http.StatusUnauthorized, "UNAUTHORIZED", "invalid or revoked token")
			return
		case err != nil:
			writeError(w, http.StatusInternalServerError, "INTERNAL", "token lookup failed")
			return
		}
		if gotKind != kind {
			writeError(w, http.StatusForbidden, "FORBIDDEN", "token kind not allowed here")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if !strings.HasPrefix(h, prefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(h, prefix))
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"ok":    false,
		"error": map[string]any{"code": code, "message": message},
	})
}
