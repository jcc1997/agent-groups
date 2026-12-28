// Command agent-groups is the single binary: hub (default) and version
// subcommands (D1 §2/§5, v0.3: two-process model — hub process + agent processes;
// there is no adapter subprocess).
package main

import (
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"agent-groups/internal/app"
	"agent-groups/internal/hub"
	"agent-groups/internal/infra/autogit"
	"agent-groups/internal/infra/boards"
	"agent-groups/internal/infra/detect"
	"agent-groups/internal/infra/files"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/lock"
	"agent-groups/internal/platform/obs"
	"agent-groups/internal/platform/token"
)

var version = "0.1.0-dev"

// defaultMCPQPS is the D3 §1.6 per-agent tool-call limit (config has no key yet).
const defaultMCPQPS = 10

// Graceful shutdown budgets are independent and each starts from a fresh
// context so an exhausted HTTP budget cannot starve application shutdown.
// Worst case: 3s HTTP + 5s app + 8s local Node (localNodeStopTimeout) = 16s,
// under deploy/agent-groups-hub.service TimeoutStopSec=20 (4s margin before
// systemd SIGKILLs the unit's cgroup).
const (
	hubHTTPShutdownTimeout = 3 * time.Second
	hubAppShutdownTimeout  = 5 * time.Second
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		var refusal *sqlite.RefusalError
		if errors.As(err, &refusal) {
			fmt.Fprintln(os.Stderr, refusal.Error())
		} else {
			slog.Error("agent-groups failed", "error", err)
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "hub":
			return runHub(args[1:])
		case "node":
			return runNode(args[1:])
		case "version":
			fmt.Println(version)
			return nil
		default:
			return fmt.Errorf("unknown subcommand %q (want hub|node|version)", args[0])
		}
	}
	return runHub(args)
}

func runHub(args []string) error {
	// Data dir + DB + logs are private to the user (D5 §8).
	syscall.Umask(0o077)

	fs := flag.NewFlagSet("hub", flag.ContinueOnError)
	dataDirFlag := fs.String("data-dir", "", "data directory (default $AG_HOME or ~/.agent-groups)")
	hostFlag := fs.String("host", "", "override server.host")
	portFlag := fs.Int("port", 0, "override server.port")
	publicURLFlag := fs.String("public-url", "", "externally reachable hub URL (e.g. https://hub.example.com)")
	webDirFlag := fs.String("web-dir", "", "serve the SPA from this directory instead of the embedded build (development only)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	dataDir, err := resolveDataDir(*dataDirFlag)
	if err != nil {
		return err
	}
	// 旧数据（v1–99）、更新的数据或损坏的库在碰目录之前就停下，目录一个字节都不改。
	if err := sqlite.CheckDataDir(dataDir); err != nil {
		return err
	}
	webDir, err := resolveWebDir(*webDirFlag)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}

	// Single-instance data-dir lock (D1 §5.2): two hubs must never share one DB.
	dataLock, err := lock.Acquire(filepath.Join(dataDir, ".lock"))
	if err != nil {
		return err
	}
	defer dataLock.Release()

	cfgPath := filepath.Join(dataDir, "config.toml")
	if _, err := os.Stat(cfgPath); errors.Is(err, os.ErrNotExist) {
		if err := config.WriteDefault(cfgPath); err != nil {
			return err
		}
		fmt.Printf("created default config: %s\n", cfgPath)
	} else if err != nil {
		return fmt.Errorf("stat config: %w", err)
	}

	cfg, unknown, err := config.Load(cfgPath)
	if err != nil {
		return err
	}
	for _, key := range unknown {
		slog.Warn("unknown config key ignored", "key", key)
	}
	if *hostFlag != "" {
		cfg.Server.Host = *hostFlag
	}
	if *portFlag != 0 {
		cfg.Server.Port = *portFlag
	}
	if *publicURLFlag != "" {
		cfg.Server.PublicURL = *publicURLFlag
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	obsRuntime, err := obs.Setup(cfg, dataDir)
	if err != nil {
		return fmt.Errorf("setup logging: %w", err)
	}
	defer func() { _ = obsRuntime.Close() }()
	slog.SetDefault(obsRuntime.Logger)

	// Auto-git (ADR-0010): debounced commits of file-based data. Created before
	// the DB open so a pending migration is preceded by a checkpoint commit
	// (D4 §2.3/§3.4); a missing git binary only logs.
	committer := autogit.New(dataDir, cfg.Autogit.Enabled, time.Duration(cfg.Autogit.DebounceMs)*time.Millisecond, slog.Default())
	defer committer.Close()
	if err := committer.Checkpoint(context.Background(), "pre-migration"); err != nil {
		slog.Warn("pre-migration auto-git checkpoint failed", "error", err)
	}

	db, err := sqlite.Open(filepath.Join(dataDir, "hub.db"))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	rawBossToken, err := ensureBossToken(db)
	if err != nil {
		return err
	}

	addr := net.JoinHostPort(cfg.Server.Host, fmt.Sprintf("%d", cfg.Server.Port))
	mcpURL := mcpEndpointURL(cfg.Server.PublicURL, cfg.Server.Host, cfg.Server.Port)

	// OTel tracer with local JSONL exporter (obs-shape §3; full sampling).
	// obs.enabled=false is a quiet instance: no tracer, turn records, metrics
	// or obs files at all.
	obsRotation := obs.RotationFor(cfg.Obs)
	tracer, terr := newObsTracer(cfg, dataDir)
	if terr != nil {
		slog.Warn("tracer setup failed; traces disabled", "error", terr)
		tracer = nil
	}
	if tracer != nil {
		defer func() {
			shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = tracer.Shutdown(shutdown)
		}()
	}

	// M6.3: the hub is control-plane only. It no longer creates a runtime
	// manager; agent execution lives on ag-node (local node auto-started below,
	// remote nodes joined via node token). Leaving app.Deps.Runtime nil enables
	// the hub-side nodeBroker (runtime.Port over the node WebSocket).
	store := db.NewStore()
	application := app.New(app.Deps{
		Store:                store,
		Detector:             detect.New(),
		Knowledge:            files.NewKnowledgeWriter(dataDir),
		Boards:               boards.New(dataDir),
		Git:                  committer,
		ObsEnabled:           cfg.Obs.Enabled,
		MCPToolTimeout:       time.Duration(cfg.MCP.ToolTimeoutMs) * time.Millisecond,
		MCPQPS:               defaultMCPQPS,
		DataDir:              dataDir,
		Version:              version,
		MCPURL:               mcpURL,
		PublicURL:            cfg.Server.PublicURL,
		DeliveryWindow:       time.Duration(cfg.Delivery.WindowMs) * time.Millisecond,
		DeliveryBatchLimit:   cfg.Delivery.BatchLimit,
		DeliveryRetryMax:     cfg.Delivery.RetryMax,
		DeliveryRetryBackoff: time.Duration(cfg.Delivery.RetryBackoffMs) * time.Millisecond,
		TmpRetentionDays:     cfg.Tmp.RetentionDays,
		TmpMaxPerAgentMB:     cfg.Tmp.MaxPerAgentMB,
		ObsRotation:          obsRotation,
		TurnRecords:          cfg.Obs.Enabled,
		Metrics:              cfg.Obs.Enabled,
		Tracer:               tracer,
		Logger:               slog.Default(),
	})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	application.Start(ctx)
	stopAutoGitScheduler := committer.StartScheduler(ctx, 24*time.Hour)
	defer stopAutoGitScheduler()

	if tracer != nil {
		committer.SetTracer(autogitTracerAdapter{tracer: tracer})
	}
	srv := hub.New(hub.Deps{Config: cfg, App: application, DataDir: dataDir, WebDir: webDir, Version: version, Logger: slog.Default(), Tracer: tracer})
	httpSrv := newHTTPServer(addr, srv.Handler())

	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.ListenAndServe() }()

	localNodeURL := fmt.Sprintf("http://127.0.0.1:%d", cfg.Server.Port)
	var stopLocal func()
	if fn, lerr := startLocalNode(ctx, application, dataDir, localNodeURL, slog.Default(), obsRotation); lerr != nil {
		slog.Warn("auto local node unavailable", "error", lerr)
	} else {
		stopLocal = fn
		defer stopLocal()
	}

	fmt.Printf("agent-groups %s listening at http://%s\n", version, addr)
	fmt.Printf("MCP endpoint: %s\n", mcpURL)
	if webDir != "" {
		fmt.Printf("web UI: serving %s (dev --web-dir, compiled-in build ignored)\n", webDir)
	}
	if rawBossToken != "" {
		fmt.Printf("open: %s\n", openAccessURL(cfg.Server.PublicURL, addr, rawBossToken))
		fmt.Println("(boss token is shown only once; keep it safe)")
	}

	select {
	case <-ctx.Done():
		// 1) End active SSE streams first so http.Server.Shutdown does not sit
		// on its whole budget waiting for Boss pages to disconnect; every phase
		// below gets its own fresh budget.
		srv.BeginShutdown()
		httpCtx, cancelHTTP := context.WithTimeout(context.Background(), hubHTTPShutdownTimeout)
		if err := httpSrv.Shutdown(httpCtx); err != nil {
			slog.Warn("http shutdown incomplete", "error", err)
		}
		cancelHTTP()
		// 2) Application shutdown with a fresh budget: dispatcher.stop persists
		// unflushed delivery batches while the DB is still open, then background
		// loops are drained.
		appCtx, cancelApp := context.WithTimeout(context.Background(), hubAppShutdownTimeout)
		application.Shutdown(appCtx)
		cancelApp()
		// 3) Gracefully stop the local Node (SIGTERM + wait, SIGKILL only on
		// timeout) while the store is still open and defers have not run yet.
		if stopLocal != nil {
			stopLocal()
		}
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("http serve: %w", err)
	}
}

// Hub HTTP connection timeouts (SEC-7). No global WriteTimeout: SSE streams,
// node WebSockets and large file downloads are long-lived; per-route read/
// handler/write bounds live in internal/hub/timeouts.go instead.
const (
	hubReadHeaderTimeout = 10 * time.Second
	// hubReadTimeout is the connection-level cap for reading a whole request
	// including its body. It is generous enough for slow image uploads; hub
	// middleware tightens normal JSON API bodies to 30s.
	hubReadTimeout = 2 * time.Minute
	// hubIdleTimeout closes idle keep-alive connections between requests.
	hubIdleTimeout = 120 * time.Second
)

func newHTTPServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: hubReadHeaderTimeout,
		ReadTimeout:       hubReadTimeout,
		IdleTimeout:       hubIdleTimeout,
	}
}

// newObsTracer builds the hub tracer only when obs.enabled is true; a quiet
// instance (e.g. preview) gets nil so no traces.jsonl is created or written.
func newObsTracer(cfg config.Config, dataDir string) (*obs.Tracer, error) {
	if !cfg.Obs.Enabled {
		return nil, nil
	}
	return obs.NewTracerWithRotation(dataDir, obs.RotationFor(cfg.Obs))
}

// resolveWebDir validates the optional `--web-dir` escape hatch used in
// development to serve web/dist straight from disk (Vite HMR is the usual dev
// path; this keeps `go run` usable without `make web`). Production builds keep
// serving the embedded SPA.
func resolveWebDir(flagValue string) (string, error) {
	if flagValue == "" {
		return "", nil
	}
	abs, err := filepath.Abs(flagValue)
	if err != nil {
		return "", fmt.Errorf("resolve web dir: %w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("web dir %s: %w", abs, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("web dir %s is not a directory", abs)
	}
	if _, err := os.Stat(filepath.Join(abs, "index.html")); err != nil {
		return "", fmt.Errorf("web dir %s has no index.html (run `make web` or `pnpm build` first): %w", abs, err)
	}
	return abs, nil
}

func resolveDataDir(flagValue string) (string, error) {
	if flagValue != "" {
		return filepath.Abs(flagValue)
	}
	if env := os.Getenv("AG_HOME"); env != "" {
		return filepath.Abs(env)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home dir: %w", err)
	}
	return filepath.Join(home, ".agent-groups"), nil
}

// publicOrigin extracts the externally reachable origin from the configured
// server.public_url. It reports false when unset or malformed so callers fall
// back to loopback (local/dev deployments).
func publicOrigin(publicURL string) (string, bool) {
	raw := strings.TrimSpace(publicURL)
	if raw == "" {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	return u.Scheme + "://" + u.Host, true
}

// mcpEndpointURL is the shared MCP URL injected into every runtime (D3 §1.1).
// When a public URL is configured (hub listens on loopback behind a reverse
// proxy), remote nodes must be handed that reachable URL, not 127.0.0.1.
func mcpEndpointURL(publicURL, host string, port int) string {
	if origin, ok := publicOrigin(publicURL); ok {
		return origin + "/mcp"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, fmt.Sprintf("%d", port)) + "/mcp"
}

// openAccessURL is the one-time boss access link printed on first boot. With a
// configured public URL it must use that origin: the hub itself only listens on
// loopback behind the reverse proxy, so a 127.0.0.1 link is useless to a remote
// boss trying to re-enter.
func openAccessURL(publicURL, addr, rawToken string) string {
	origin := "http://" + addr
	if configured, ok := publicOrigin(publicURL); ok {
		origin = configured
	}
	return origin + "/?token=" + url.QueryEscape(rawToken)
}

// ensureBossToken creates the first boss token on first run and returns the raw
// token (shown once); on later runs it returns "".
func ensureBossToken(db *sqlite.DB) (string, error) {
	var existing string
	err := db.QueryRow(`SELECT id FROM access_tokens WHERE kind = ? AND revoked_at IS NULL LIMIT 1`, token.KindBoss).Scan(&existing)
	if err == nil {
		return "", nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("lookup boss token: %w", err)
	}
	raw, hash, err := token.Generate(token.KindBoss)
	if err != nil {
		return "", fmt.Errorf("generate boss token: %w", err)
	}
	_, err = db.Exec(
		`INSERT INTO access_tokens (id, token_hash, kind, created_at) VALUES (?, ?, ?, ?)`,
		id.New("tok"), hash, token.KindBoss, time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		return "", fmt.Errorf("store boss token: %w", err)
	}
	return raw, nil
}

// autogitTracerAdapter exposes obs.Tracer to the autogit Tracer port.
type autogitTracerAdapter struct{ tracer *obs.Tracer }

func (a autogitTracerAdapter) StartSpan(ctx context.Context, name string, attrs map[string]any) (context.Context, autogit.Span) {
	next, span := a.tracer.StartSpan(ctx, name, attrs)
	return next, autogitSpanAdapter{span: span}
}

type autogitSpanAdapter struct{ span obs.Span }

func (s autogitSpanAdapter) End(attrs map[string]any) { s.span.End(attrs) }
