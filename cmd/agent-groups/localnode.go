package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/shared"
	node "agent-groups/internal/node"
	"agent-groups/internal/platform/obs"
)

// localNodeDataDir keeps the auto-started node's identity/token beside, but not
// inside, the hub data directory (the hub data dir is auto-git versioned).
func localNodeDataDir(hubDataDir string) string {
	return strings.TrimRight(hubDataDir, string(filepath.Separator)) + "-node"
}

func localNodeWorkspaceRoot(hubDataDir string) string {
	if v := strings.TrimSpace(os.Getenv("AG_NODE_WORKSPACE_ROOT")); v != "" {
		return v
	}
	return node.DefaultWorkspaceRoot()
}

// startLocalNode makes the default single-machine install self-contained:
// the hub starts a node process on the same machine, using the same binary.
// The hub remains a control plane; agent execution still belongs to the node.
func startLocalNode(ctx context.Context, application *app.App, hubDataDir, hubURL string, logger *slog.Logger, rotation obs.LogRotation) (func(), error) {
	dataDir := localNodeDataDir(hubDataDir)
	cfg, err := node.LoadConfig(dataDir)
	if err != nil || !localNodeTokenValid(ctx, application, cfg) {
		cfg, err = registerLocalNode(ctx, application, dataDir, hubURL, logger)
		if err != nil {
			return nil, err
		}
	}
	// Record the default placement target immediately (even before the socket
	// connects): agents created with no explicit nodeId land on this node.
	application.SetLocalNodeID(cfg.NodeID)
	if err := os.MkdirAll(cfg.WorkspaceRoot, 0o700); err != nil {
		return nil, fmt.Errorf("create local node workspace: %w", err)
	}
	logWriter, logPath, err := openLocalNodeLog(hubDataDir, rotation)
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		_ = logWriter.Close()
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, "node", "run", "--data-dir", dataDir)
	cmd.Stdout = logWriter
	cmd.Stderr = logWriter
	if err := cmd.Start(); err != nil {
		_ = logWriter.Close()
		return nil, fmt.Errorf("start local node: %w", err)
	}
	logger.Info("local execution node started", "nodeId", cfg.NodeID, "pid", cmd.Process.Pid, "log", logPath)
	// Wait briefly for the node's WebSocket so an immediately following API
	// call (setup, E2E after hub restart) does not race the connection. A
	// timeout only warns: manual join-token fallback still works.
	deadline := time.Now().Add(5 * time.Second)
waitLoop:
	for !application.IsNodeConnected(cfg.NodeID) && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			break waitLoop
		case <-time.After(50 * time.Millisecond):
		}
	}
	if !application.IsNodeConnected(cfg.NodeID) {
		logger.Warn("local execution node websocket not ready yet", "nodeId", cfg.NodeID)
	}
	go func() {
		err := cmd.Wait()
		_ = logWriter.Close()
		if err != nil && !errors.Is(err, context.Canceled) && ctx.Err() == nil {
			logger.Warn("local execution node exited", "nodeId", cfg.NodeID, "error", err)
		}
	}()
	return func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}, nil
}

// openLocalNodeLog opens the local node's stdout/stderr log through a
// size-rotating writer so <data>/logs/node.log stays bounded.
func openLocalNodeLog(hubDataDir string, rotation obs.LogRotation) (*obs.RotatingWriter, string, error) {
	logPath := filepath.Join(hubDataDir, "logs", "node.log")
	writer, err := obs.NewRotatingWriterWithRotation(logPath, rotation)
	if err != nil {
		return nil, "", fmt.Errorf("open local node log: %w", err)
	}
	return writer, logPath, nil
}

func localNodeTokenValid(ctx context.Context, application *app.App, cfg node.Config) bool {
	if strings.TrimSpace(cfg.Token) == "" || cfg.NodeID == "" || cfg.HubURL == "" {
		return false
	}
	_, err := application.NodeFromToken(ctx, cfg.Token)
	return err == nil
}

func registerLocalNode(ctx context.Context, application *app.App, dataDir, hubURL string, logger *slog.Logger) (node.Config, error) {
	rawJoin, _, err := application.IssueNodeJoinToken(ctx)
	if err != nil {
		return node.Config{}, fmt.Errorf("issue local node join token: %w", err)
	}
	name := node.DeviceName()
	result, err := application.JoinNode(ctx, shared.NodeJoinInput{
		Token: rawJoin, Name: name, Version: version, Platform: runtime.GOOS, Arch: runtime.GOARCH,
	})
	if err != nil {
		return node.Config{}, fmt.Errorf("register local node: %w", err)
	}
	cfg := node.Config{
		HubURL: hubURL, NodeID: result.Node.ID, Token: result.Token,
		Name: result.Node.Name, WorkspaceRoot: localNodeWorkspaceRoot(filepath.Dir(dataDir)),
	}
	if err := node.SaveConfig(dataDir, cfg); err != nil {
		return node.Config{}, err
	}
	logger.Info("local execution node registered", "nodeId", cfg.NodeID, "name", cfg.Name)
	return cfg, nil
}
