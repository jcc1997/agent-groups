// Command agent-groups is the single binary: hub (default) and adapter
// subcommands (D1 §2).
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
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"agent-groups/internal/hub"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/token"
)

var version = "0.1.0-dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error("agent-groups failed", "error", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "hub":
			return runHub(args[1:])
		case "adapter":
			return fmt.Errorf("adapter subcommand is not implemented yet (M1)")
		case "version":
			fmt.Println(version)
			return nil
		default:
			return fmt.Errorf("unknown subcommand %q (want hub|adapter|version)", args[0])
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
	if err := fs.Parse(args); err != nil {
		return err
	}

	dataDir, err := resolveDataDir(*dataDirFlag)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}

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
	if err := cfg.Validate(); err != nil {
		return err
	}
	setupLogging(cfg)

	db, err := sqlite.Open(filepath.Join(dataDir, "hub.db"))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	rawBossToken, err := ensureBossToken(db)
	if err != nil {
		return err
	}

	srv := hub.New(hub.Deps{Config: cfg, DB: db, DataDir: dataDir, Version: version})
	addr := net.JoinHostPort(cfg.Server.Host, fmt.Sprintf("%d", cfg.Server.Port))
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.ListenAndServe() }()

	fmt.Printf("agent-groups %s listening at http://%s\n", version, addr)
	if rawBossToken != "" {
		fmt.Printf("open: http://%s/?token=%s\n", addr, rawBossToken)
		fmt.Println("(boss token is shown only once; keep it safe)")
	}

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("http serve: %w", err)
	}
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
	raw, hash := token.Generate(token.KindBoss)
	_, err = db.Exec(
		`INSERT INTO access_tokens (id, token_hash, kind, created_at) VALUES (?, ?, ?, ?)`,
		id.New("tok"), hash, token.KindBoss, time.Now().UTC().Format(time.RFC3339),
	)
	if err != nil {
		return "", fmt.Errorf("store boss token: %w", err)
	}
	return raw, nil
}

func setupLogging(cfg config.Config) {
	level := slog.LevelInfo
	switch cfg.Obs.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level})))
}
