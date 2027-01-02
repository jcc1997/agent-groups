// Package hub exposes the boss HTTP API, the SSE event stream and the shared
// MCP endpoint (D1 §4.1 inbound adapters).
package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/obs"
	"agent-groups/internal/platform/token"
)

// Deps are the hub inbound-layer dependencies.
type Deps struct {
	Config  config.Config
	App     *app.App
	DataDir string
	// WebDir, when set, serves the SPA from this directory on every request
	// instead of the embedded build. Development only (`--web-dir`): it lets a
	// hub started with `go run` serve `web/dist` without re-embedding, or stay
	// unused entirely while Vite serves the UI with HMR.
	WebDir  string
	Version string
	Logger  *slog.Logger
	Tracer  *obs.Tracer
}

// Server serves the boss API (/api/v1), SSE (/api/v1/events) and MCP (/mcp).
type Server struct {
	cfg       config.Config
	app       *app.App
	dataDir   string
	webDir    string
	version   string
	startedAt time.Time
	log       *slog.Logger
	tracer    *obs.Tracer

	// MCP session bindings + request limits (SEC-5). mcpMu guards all fields
	// below; the limit/time fields are overridable in tests (zero = default).
	mcpMu            sync.Mutex
	mcpSessions      map[string]mcpSession // session id -> agent binding
	mcpAgentSession  map[string]string     // agent id -> active session id
	mcpRateWindows   map[string][]time.Time
	mcpInFlight      int
	mcpSessionMax    int
	mcpSessionTTL    time.Duration
	mcpRatePerSecond int
	mcpMaxInFlight   int
	mcpNow           func() time.Time

	// Request timeouts (SEC-7; zero = default) and the /nodes/join limiter
	// state. Set before serving; tests override the timeout fields directly.
	bodyReadTimeout       time.Duration
	uploadBodyReadTimeout time.Duration
	requestTimeout        time.Duration
	joinMu                sync.Mutex
	joinWindows           map[string][]time.Time
	joinRateLimit         int
	joinRateWindow        time.Duration
	joinNow               func() time.Time

	// #70 per-watchdog callback limiter + idempotency state (in-memory; tests
	// override the limit/window and clock).
	wdCbMu         sync.Mutex
	wdCbWindows    map[string][]time.Time
	wdCbIdem       map[string]time.Time
	wdCbRateLimit  int
	wdCbRateWindow time.Duration
	wdCbNow        func() time.Time

	// sseDone is closed by BeginShutdown so active SSE handlers return
	// promptly instead of keeping http.Server.Shutdown waiting for its full
	// timeout (SSE handlers otherwise only watch r.Context()).
	sseDone     chan struct{}
	sseDoneOnce sync.Once
}

// New builds a hub server.
func New(d Deps) *Server {
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		cfg:              d.Config,
		app:              d.App,
		dataDir:          d.DataDir,
		webDir:           d.WebDir,
		version:          d.Version,
		startedAt:        time.Now().UTC(),
		log:              logger,
		tracer:           d.Tracer,
		mcpSessions:      map[string]mcpSession{},
		mcpAgentSession:  map[string]string{},
		mcpRateWindows:   map[string][]time.Time{},
		mcpSessionMax:    defaultMCPSessionMax,
		mcpSessionTTL:    defaultMCPSessionIdleTTL,
		mcpRatePerSecond: defaultMCPRatePerSecond,
		mcpMaxInFlight:   defaultMCPMaxInFlight,
		mcpNow:           time.Now,
		joinWindows:      map[string][]time.Time{},
		joinRateLimit:    defaultNodeJoinRateLimit,
		joinRateWindow:   defaultNodeJoinRateWindow,
		joinNow:          time.Now,
		wdCbWindows:      map[string][]time.Time{},
		wdCbIdem:         map[string]time.Time{},
		wdCbRateLimit:    watchdogCallbackRateLimit,
		wdCbRateWindow:   watchdogCallbackRateWindow,
		wdCbNow:          time.Now,
		sseDone:          make(chan struct{}),
	}
}

// BeginShutdown ends the server's active SSE streams so a subsequent
// http.Server.Shutdown can finish promptly with live Boss pages connected.
// It is idempotent and only closes the event streams; normal client
// disconnect/Last-Event-ID reconnect semantics are unchanged.
func (s *Server) BeginShutdown() {
	s.sseDoneOnce.Do(func() { close(s.sseDone) })
}

// Handler returns the HTTP handler tree.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Public liveness probe (D3 §3.2).
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)

	// Boss API (boss token).
	mux.Handle("GET /api/v1/meta", s.requireBoss(http.HandlerFunc(s.handleMeta)))
	mux.Handle("POST /api/v1/nodes/join-token", s.requireBoss(http.HandlerFunc(s.handleIssueNodeJoinToken)))
	mux.Handle("POST /api/v1/nodes/join", s.rateLimitNodeJoin(http.HandlerFunc(s.handleJoinNode)))
	mux.Handle("GET /api/v1/nodes/ws", http.HandlerFunc(s.handleNodeWS))
	mux.Handle("GET /api/v1/nodes", s.requireBoss(http.HandlerFunc(s.handleListNodes)))
	mux.Handle("GET /api/v1/nodes/join-command", s.requireBoss(http.HandlerFunc(s.handleNodeJoinCommandHint)))
	mux.Handle("GET /api/v1/nodes/{id}", s.requireBoss(http.HandlerFunc(s.handleGetNode)))
	mux.Handle("PATCH /api/v1/nodes/{id}", s.requireBoss(http.HandlerFunc(s.handleRenameNode)))
	mux.Handle("DELETE /api/v1/nodes/{id}", s.requireBoss(http.HandlerFunc(s.handleRevokeNode)))
	mux.Handle("POST /api/v1/nodes/{id}/heartbeat", http.HandlerFunc(s.handleNodeHeartbeat))
	mux.Handle("GET /api/v1/nodes/{id}/capabilities", s.requireBoss(http.HandlerFunc(s.handleNodeCapabilities)))
	mux.Handle("POST /api/v1/nodes/{id}/models/refresh", s.requireBoss(http.HandlerFunc(s.handleNodeModelsRefresh)))
	mux.Handle("POST /api/v1/nodes/{id}/update", s.requireBoss(http.HandlerFunc(s.handleRequestNodeUpdate)))
	// Hub-hosted node artifacts: authenticated with the requesting node's own
	// bearer token (not a boss token); only manifest-listed files are served.
	mux.Handle("GET /api/v1/node-dist/{version}/{platform}", http.HandlerFunc(s.handleNodeDistDownload))
	mux.Handle("GET /api/v1/agents/name-suggestion", s.requireBoss(http.HandlerFunc(s.handleNameSuggestion)))
	mux.Handle("GET /api/v1/agents", s.requireBoss(http.HandlerFunc(s.handleListAgents)))
	mux.Handle("POST /api/v1/agents", s.requireBoss(http.HandlerFunc(s.handleCreateAgent)))
	mux.Handle("GET /api/v1/agents/{id}", s.requireBoss(http.HandlerFunc(s.handleGetAgent)))
	mux.Handle("GET /api/v1/leaders/{id}/workers", s.requireBoss(http.HandlerFunc(s.handleListWorkers)))
	mux.Handle("POST /api/v1/leaders/{id}/workers", s.requireBoss(http.HandlerFunc(s.handleCreateWorker)))
	mux.Handle("POST /api/v1/agents/{id}/start", s.requireBoss(http.HandlerFunc(s.handleStartAgent)))
	mux.Handle("POST /api/v1/agents/{id}/stop", s.requireBoss(http.HandlerFunc(s.handleStopAgent)))
	mux.Handle("PATCH /api/v1/agents/{id}/config", s.requireBoss(http.HandlerFunc(s.handleUpdateAgentConfig)))
	mux.Handle("GET /api/v1/agents/{id}/prompt-preview", s.requireBoss(http.HandlerFunc(s.handleGetAgentPromptPreview)))
	mux.Handle("GET /api/v1/agents/{id}/config/audits", s.requireBoss(http.HandlerFunc(s.handleListConfigAudits)))
	mux.Handle("POST /api/v1/agents/{id}/config/rollback", s.requireBoss(http.HandlerFunc(s.handleRollbackConfig)))
	mux.Handle("GET /api/v1/rooms", s.requireBoss(http.HandlerFunc(s.handleListRooms)))
	mux.Handle("GET /api/v1/pending-requests", s.requireBoss(http.HandlerFunc(s.handlePendingRequests)))
	mux.Handle("GET /api/v1/attention", s.requireBoss(http.HandlerFunc(s.handleAttention)))
	mux.Handle("GET /api/v1/rooms/{id}", s.requireBoss(http.HandlerFunc(s.handleGetRoom)))
	mux.Handle("GET /api/v1/rooms/{id}/messages", s.requireBoss(http.HandlerFunc(s.handleListMessages)))
	mux.Handle("POST /api/v1/rooms/{id}/messages", s.requireBoss(http.HandlerFunc(s.handlePostMessage)))
	mux.Handle("POST /api/v1/rooms/{id}/close", s.requireBoss(http.HandlerFunc(s.handleCloseRoom)))
	// Image pool: upload is boss-only; download also accepts agent/node tokens
	// (node delivers images to agents) and authorises by room membership.
	mux.Handle("POST /api/v1/images", s.requireBoss(http.HandlerFunc(s.handleUploadImage)))
	mux.Handle("GET /api/v1/images/{id}", http.HandlerFunc(s.handleGetImage))
	// #70 watchdog callback: external callers authenticate with the
	// per-watchdog secret (not the boss token), so this bypasses requireBoss.
	mux.Handle("POST /api/v1/watchdogs/{id}/callback", http.HandlerFunc(s.handleWatchdogCallback))
	// #70 Boss watchdog management (requireBoss; same semantics as the tools).
	mux.Handle("GET /api/v1/watchdogs", s.requireBoss(http.HandlerFunc(s.handleListWatchdogs)))
	mux.Handle("POST /api/v1/watchdogs", s.requireBoss(http.HandlerFunc(s.handleCreateWatchdog)))
	mux.Handle("PATCH /api/v1/watchdogs/{id}", s.requireBoss(http.HandlerFunc(s.handlePatchWatchdog)))
	mux.Handle("DELETE /api/v1/watchdogs/{id}", s.requireBoss(http.HandlerFunc(s.handleDeleteWatchdog)))
	// #148 automatic patrol status (requireBoss; same read model as the
	// CoS-only patrol_status MCP tool).
	mux.Handle("GET /api/v1/patrol/status", s.requireBoss(http.HandlerFunc(s.handlePatrolStatus)))
	mux.Handle("GET /api/v1/events", s.requireBoss(http.HandlerFunc(s.handleEvents)))
	mux.Handle("POST /api/v1/ui/commands/{commandId}/result", s.requireBoss(http.HandlerFunc(s.handlePageCommandResult)))

	// M7 (B2) cos + sites + agent lifecycle control plane (boss token only).
	// Handlers live in cos_handlers.go / m7_agent_handlers.go.
	mux.Handle("GET /api/v1/cos", s.requireBoss(http.HandlerFunc(s.handleGetCoS)))
	mux.Handle("POST /api/v1/cos", s.requireBoss(http.HandlerFunc(s.handleCreateCoS)))
	mux.Handle("GET /api/v1/sites", s.requireBoss(http.HandlerFunc(s.handleListSites)))
	mux.Handle("POST /api/v1/agents/{id}/restart", s.requireBoss(http.HandlerFunc(s.handleRestartAgent)))
	mux.Handle("POST /api/v1/agents/{id}/retry", s.requireBoss(http.HandlerFunc(s.handleRetryAgent)))
	mux.Handle("GET /api/v1/agents/{id}/error-events", s.requireBoss(http.HandlerFunc(s.handleAgentErrorEvents)))
	mux.Handle("POST /api/v1/agents/{id}/reset-session", s.requireBoss(http.HandlerFunc(s.handleResetAgentSession)))
	mux.Handle("DELETE /api/v1/agents/{id}", s.requireBoss(http.HandlerFunc(s.handleDeleteAgent)))

	// Boss read APIs + settings/token (M4).
	mux.Handle("POST /api/v1/projects", s.requireBoss(http.HandlerFunc(s.handleCreateProject)))
	mux.Handle("GET /api/v1/projects", s.requireBoss(http.HandlerFunc(s.handleListProjects)))
	mux.Handle("GET /api/v1/projects/{id}", s.requireBoss(http.HandlerFunc(s.handleGetProject)))
	mux.Handle("PATCH /api/v1/projects/{id}", s.requireBoss(http.HandlerFunc(s.handleUpdateProject)))
	mux.Handle("GET /api/v1/projects/{id}/playbook", s.requireBoss(http.HandlerFunc(s.handleGetProjectPlaybook)))
	mux.Handle("PUT /api/v1/projects/{id}/playbook", s.requireBoss(http.HandlerFunc(s.handleUpdateProjectPlaybook)))
	mux.Handle("GET /api/v1/projects/{id}/knowledge/tree", s.requireBoss(http.HandlerFunc(s.handleKnowledgeTree)))
	mux.Handle("GET /api/v1/projects/{id}/knowledge/file", s.requireBoss(http.HandlerFunc(s.handleKnowledgeFile)))
	mux.Handle("PUT /api/v1/projects/{id}/knowledge/file", s.requireBoss(http.HandlerFunc(s.handleWriteKnowledgeFile)))
	// Boss read-only view of one agent's private knowledge root (issue 59).
	mux.Handle("GET /api/v1/agents/{id}/knowledge/tree", s.requireBoss(http.HandlerFunc(s.handleAgentKnowledgeTree)))
	mux.Handle("GET /api/v1/agents/{id}/knowledge/file", s.requireBoss(http.HandlerFunc(s.handleAgentKnowledgeFile)))
	mux.Handle("GET /api/v1/agents/{id}/knowledge/search", s.requireBoss(http.HandlerFunc(s.handleAgentKnowledgeSearch)))
	mux.Handle("POST /api/v1/projects/{id}/issues", s.requireBoss(http.HandlerFunc(s.handleCreateIssue)))
	mux.Handle("GET /api/v1/issues", s.requireBoss(http.HandlerFunc(s.handleListIssues)))
	mux.Handle("GET /api/v1/issues/{id}", s.requireBoss(http.HandlerFunc(s.handleGetIssue)))
	mux.Handle("PATCH /api/v1/issues/{id}", s.requireBoss(http.HandlerFunc(s.handlePatchIssue)))
	mux.Handle("GET /api/v1/issues/{id}/changes", s.requireBoss(http.HandlerFunc(s.handleIssueChanges)))
	// Issue related documents (#73): list/add/remove project-knowledge links.
	mux.Handle("GET /api/v1/issues/{id}/docs", s.requireBoss(http.HandlerFunc(s.handleGetIssueDocs)))
	mux.Handle("POST /api/v1/issues/{id}/docs", s.requireBoss(http.HandlerFunc(s.handleAddIssueDoc)))
	mux.Handle("DELETE /api/v1/issues/{id}/docs", s.requireBoss(http.HandlerFunc(s.handleRemoveIssueDoc)))
	// Ownership lifecycle: claim/transfer/release happen through the
	// CoS-only MCP tool issue_owner (leaders/Niuma are TOOL_FORBIDDEN; the
	// CoS is not blocked by in-flight work). The Boss-only owner endpoint is
	// the override that wins regardless of in-flight state and requires an
	// explicit reason + scope (audited); the audits endpoint exposes the
	// ownership trail. Neither issues a bypass token.
	mux.Handle("POST /api/v1/issues/{id}/owner", s.requireBoss(http.HandlerFunc(s.handleOverrideIssueOwner)))
	mux.Handle("GET /api/v1/issues/{id}/owner/audits", s.requireBoss(http.HandlerFunc(s.handleIssueOwnerAudits)))
	mux.Handle("GET /api/v1/tasks", s.requireBoss(http.HandlerFunc(s.handleListTasks)))
	// H2 task truth: Boss query for flagged stale/unowned/awaiting-acceptance
	// tasks + explicit audited reconciliation of linked tasks.
	mux.Handle("GET /api/v1/tasks/stale", s.requireBoss(http.HandlerFunc(s.handleListStaleTasks)))
	mux.Handle("GET /api/v1/tasks/{id}", s.requireBoss(http.HandlerFunc(s.handleGetTask)))
	mux.Handle("POST /api/v1/issues/{id}/tasks/reconcile", s.requireBoss(http.HandlerFunc(s.handleReconcileIssueTasks)))
	mux.Handle("POST /api/v1/issues/{id}/cancel", s.requireBoss(http.HandlerFunc(s.handleCancelIssue)))
	mux.Handle("POST /api/v1/issues/{id}/reopen", s.requireBoss(http.HandlerFunc(s.handleReopenIssue)))
	mux.Handle("GET /api/v1/projects/{id}/board", s.requireBoss(http.HandlerFunc(s.handleReadProjectBoard)))
	mux.Handle("POST /api/v1/projects/{id}/board/ops", s.requireBoss(http.HandlerFunc(s.handleEditProjectBoard)))
	mux.Handle("GET /api/v1/skills", s.requireBoss(http.HandlerFunc(s.handleListSkills)))
	mux.Handle("POST /api/v1/skills", s.requireBoss(http.HandlerFunc(s.handleCreateSkill)))
	mux.Handle("GET /api/v1/skills/manifest", s.requireBoss(http.HandlerFunc(s.handleSkillManifest)))
	mux.Handle("GET /api/v1/skills/{id}", s.requireBoss(http.HandlerFunc(s.handleGetSkill)))
	mux.Handle("PATCH /api/v1/skills/{id}", s.requireBoss(http.HandlerFunc(s.handlePatchSkill)))
	mux.Handle("DELETE /api/v1/skills/{id}", s.requireBoss(http.HandlerFunc(s.handleDeleteSkill)))

	// M9 persona templates (reusable role persona prompts; builtin read-only).
	mux.Handle("GET /api/v1/persona-templates", s.requireBoss(http.HandlerFunc(s.handleListPersonaTemplates)))
	mux.Handle("POST /api/v1/persona-templates", s.requireBoss(http.HandlerFunc(s.handleCreatePersonaTemplate)))
	mux.Handle("PATCH /api/v1/persona-templates/{id}", s.requireBoss(http.HandlerFunc(s.handlePatchPersonaTemplate)))
	mux.Handle("DELETE /api/v1/persona-templates/{id}", s.requireBoss(http.HandlerFunc(s.handleDeletePersonaTemplate)))
	mux.Handle("GET /api/v1/settings", s.requireBoss(http.HandlerFunc(s.handleGetSettings)))
	mux.Handle("PATCH /api/v1/settings", s.requireBoss(http.HandlerFunc(s.handlePatchSettings)))
	mux.Handle("POST /api/v1/token/rotate", s.requireBoss(http.HandlerFunc(s.handleRotateToken)))
	mux.Handle("GET /api/v1/autogit/status", s.requireBoss(http.HandlerFunc(s.handleGitStatus)))

	// Dashboard read APIs (issue 99): Boss token only.
	mux.Handle("GET /api/v1/dashboard/summary", s.requireBoss(http.HandlerFunc(s.handleDashboardSummary)))
	mux.Handle("GET /api/v1/dashboard/leaders", s.requireBoss(http.HandlerFunc(s.handleDashboardLeaders)))
	mux.Handle("GET /api/v1/dashboard/series", s.requireBoss(http.HandlerFunc(s.handleDashboardSeries)))
	mux.Handle("GET /api/v1/dashboard/pending", s.requireBoss(http.HandlerFunc(s.handleDashboardPending)))
	// Lead time metrics read API (issue #128 T2): Boss token only.
	mux.Handle("GET /api/v1/metrics/lead-time", s.requireBoss(http.HandlerFunc(s.handleLeadTimeMetrics)))

	// Shared MCP endpoint for all runtimes (agent token, D3 §1).
	mux.Handle("POST /mcp", s.requireAgent(http.HandlerFunc(s.handleMCP)))

	s.attachStatic(mux)

	// securityHeaders stays outer and wrapper-free (SEC-4); traceHTTP records
	// the effective status; requestTimeouts bounds non-streaming API/MCP
	// requests while letting SSE, the node WebSocket and downloads pass through.
	return securityHeaders(s.traceHTTP(s.requestTimeouts(s.guardLocalHost(mux))))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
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
	out, err := s.app.Meta(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeOK(w, out)
}

// ----- auth -----

type identity struct {
	Kind    string
	AgentID string
}

type identityKey struct{}

func identityFrom(ctx context.Context) (identity, bool) {
	id, ok := ctx.Value(identityKey{}).(identity)
	return id, ok
}

func (s *Server) requireBoss(next http.Handler) http.Handler {
	return s.requireKind(token.KindBoss, next)
}

func (s *Server) requireAgent(next http.Handler) http.Handler {
	return s.requireKind(token.KindAgent, next)
}

func (s *Server) requireKind(kind string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := bearerToken(r)
		if raw == "" {
			writeError(w, shared.NewError(shared.CodeUnauthorized, "missing bearer token"))
			return
		}
		hash := token.Hash(raw)
		info, revoked, found, err := s.app.Store().LookupTokenAny(r.Context(), hash)
		if err != nil {
			writeError(w, shared.InternalErr("token lookup failed"))
			return
		}
		if !found {
			writeError(w, shared.NewError(shared.CodeUnauthorized, "invalid token"))
			return
		}
		if revoked {
			writeError(w, shared.NewError(shared.CodeTokenRevoked, "token has been revoked").
				WithHint("use the latest boss token (POST /api/v1/token/rotate returns it once)"))
			return
		}
		if info.Kind != kind {
			writeError(w, shared.Forbidden("token kind not allowed here"))
			return
		}
		if kind == token.KindAgent && info.AgentID == "" {
			writeError(w, shared.NewError(shared.CodeUnauthorized, "agent token is not bound to an agent"))
			return
		}
		ctx := context.WithValue(r.Context(), identityKey{}, identity{Kind: info.Kind, AgentID: info.AgentID})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// bearerToken reads the token from the Authorization header only (D3 §3.1).
// Long-lived boss/agent/node tokens are never accepted from the URL query
// string: URLs end up in proxy/access logs, history and screenshots. Browser
// callers that cannot set headers on a native resource (EventSource, <img>)
// use fetch with the header instead (see web/src/api/sse.ts and client.ts).
func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if strings.HasPrefix(h, prefix) {
		return strings.TrimSpace(strings.TrimPrefix(h, prefix))
	}
	return ""
}

// guardLocalHost blocks DNS-rebinding style requests when the hub binds to
// loopback (D3 §3.2 "所有写操作校验 token + Origin/Host").
func (s *Server) guardLocalHost(next http.Handler) http.Handler {
	if !isLoopbackHost(s.cfg.Server.Host) {
		return next // server mode: the reverse proxy owns host validation
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.hostAllowed(r.Host) {
			writeError(w, shared.Forbidden("host is not allowed"))
			return
		}
		if !s.originAllowed(r) {
			writeError(w, shared.Forbidden("origin is not allowed (anti DNS-rebinding)"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// publicOrigin parses and validates the configured externally reachable origin.
// It is only used for the loopback-host guard: deployments behind a reverse
// proxy bind to 127.0.0.1, but browsers and remote nodes arrive with the public
// Host header / Origin.
func (s *Server) publicOrigin() *url.URL {
	raw := strings.TrimSpace(s.cfg.Server.PublicURL)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	if !strings.EqualFold(u.Scheme, "http") && !strings.EqualFold(u.Scheme, "https") {
		return nil
	}
	return u
}

func hostnameOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}

// hostAllowed accepts loopback Host headers (local UI/CLI/tests) and the exact
// hostname from server.public_url (reverse-proxied public deployment). Any
// other Host is rejected to prevent DNS-rebinding.
func (s *Server) hostAllowed(host string) bool {
	hostname := hostnameOnly(host)
	if hostname == "" || isLoopbackHost(hostname) {
		return true
	}
	if u := s.publicOrigin(); u != nil && strings.EqualFold(hostname, u.Hostname()) {
		return true
	}
	return false
}

// originAllowed validates the browser Origin header (D3 §3.2 "校验 Origin/Host"):
// loopback origins, the configured server host, or the configured public origin;
// clients without Origin (curl, agent MCP clients) are allowed.
func (s *Server) originAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := strings.Trim(u.Hostname(), "[]")
	if host == "" {
		return false
	}
	if isLoopbackHost(host) {
		return true
	}
	if s.cfg.Server.Host != "" && strings.EqualFold(host, strings.Trim(s.cfg.Server.Host, "[]")) {
		return true
	}
	if pu := s.publicOrigin(); pu != nil &&
		strings.EqualFold(u.Scheme, pu.Scheme) &&
		strings.EqualFold(host, pu.Hostname()) {
		return true
	}
	return false
}

func isLoopbackHost(host string) bool {
	if host == "" {
		return false
	}
	if host == "localhost" {
		return true
	}
	if ip := net.ParseIP(strings.Trim(host, "[]")); ip != nil {
		return ip.IsLoopback()
	}
	return false
}

// ----- transport helpers -----

func writeOK(w http.ResponseWriter, data any) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "data": data})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError renders the unified error envelope (D3 §3.1/§4).
func writeError(w http.ResponseWriter, err error) {
	if e, ok := shared.AsError(err); ok {
		writeJSON(w, shared.HTTPStatus(e.Code), map[string]any{"ok": false, "error": e})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]any{
		"ok":    false,
		"error": shared.InternalErr("internal error"),
	})
}

// decodeJSON decodes an optional JSON request body into dst.
func decodeJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return shared.BadArg("request body is required")
	}
	defer func() { _ = r.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		if isTimeoutError(err) {
			return shared.NewError(shared.CodeRequestTimeout, "request body read timed out").WithRetryable()
		}
		return shared.BadArg("read request body failed")
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return shared.BadArg("request body is required")
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return shared.BadArg("invalid JSON body: " + err.Error())
	}
	return nil
}

func queryInt64(r *http.Request, key string, def int64) int64 {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return def
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return def
	}
	return v
}

func queryInt(r *http.Request, key string, def int) int {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}

var errMethod = errors.New("method not allowed")

func errNotFound() error { return shared.NotFound("not found") }

// traceHTTP records one http.request span per inbound HTTP call (obs-shape §3).
func (s *Server) traceHTTP(next http.Handler) http.Handler {
	if s.tracer == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ctx := s.tracer.Extract(r.Context(), r)
		ctx, span := s.tracer.Start(ctx, "http.request", map[string]any{
			"method": r.Method, "path": r.URL.Path,
		})
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(ctx))
		span.End(map[string]any{
			"status":      rec.status,
			"duration_ms": time.Since(start).Milliseconds(),
		})
	})
}

// statusRecorder captures the HTTP response status for spans.
type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if !r.wroteHeader {
		r.status = status
		r.wroteHeader = true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if !r.wroteHeader {
		r.wroteHeader = true
	}
	return r.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the underlying writer (WebSocket).
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Hijack is required by WebSocket upgrades; forward to the real writer.
func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("underlying ResponseWriter is not a Hijacker")
	}
	return h.Hijack()
}

// Flush keeps SSE streaming working through the wrapper.
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
