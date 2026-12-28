package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/shared"
	node "agent-groups/internal/node"
	"agent-groups/internal/platform/obs"
)

// localNodeStopTimeout bounds the graceful SIGTERM wait for the auto-started
// local Node before the Hub escalates to SIGKILL. Together with
// hubHTTPShutdownTimeout (3s) and hubAppShutdownTimeout (5s) the worst-case
// Hub shutdown is 16s, under deploy/agent-groups-hub.service TimeoutStopSec=20.
const localNodeStopTimeout = 8 * time.Second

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
	// Deliberately exec.Command (not CommandContext with the signal ctx): Go
	// kills a CommandContext child with SIGKILL as soon as the ctx is
	// cancelled, which would bypass the Node's SIGTERM handler and orphan its
	// agent processes. The returned stop function sends SIGTERM and waits.
	cmd := exec.Command(exe, "node", "run", "--data-dir", dataDir)
	proc, err := startLocalNodeProcess(cmd, logWriter, cfg.NodeID, logPath, logger, localNodeStopTimeout)
	if err != nil {
		return nil, err
	}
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
	return proc.stop, nil
}

// localNodeProcess owns the started local Node child and its graceful stop.
type localNodeProcess struct {
	cmd     *exec.Cmd
	logFile io.WriteCloser
	nodeID  string
	log     *slog.Logger
	grace   time.Duration
	done    chan struct{}

	stopping atomic.Bool
	stopOnce sync.Once
}

// startLocalNodeProcess starts cmd as a managed child: it becomes its own
// process group leader (and on Linux gets Pdeathsig=SIGTERM), stdout/stderr
// go to logFile, and a waiter closes logFile and done when the child exits.
// Errors before Start close logFile and never signal the child.
func startLocalNodeProcess(cmd *exec.Cmd, logFile io.WriteCloser, nodeID, logPath string, logger *slog.Logger, grace time.Duration) (*localNodeProcess, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if grace <= 0 {
		grace = localNodeStopTimeout
	}
	cmd.SysProcAttr = localNodeSysProcAttr()
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		if logFile != nil {
			_ = logFile.Close()
		}
		return nil, fmt.Errorf("start local node: %w", err)
	}
	p := &localNodeProcess{
		cmd:     cmd,
		logFile: logFile,
		nodeID:  nodeID,
		log:     logger,
		grace:   grace,
		done:    make(chan struct{}),
	}
	logger.Info("local execution node started", "nodeId", nodeID, "pid", cmd.Process.Pid, "log", logPath)
	go p.wait()
	return p, nil
}

func (p *localNodeProcess) wait() {
	err := p.cmd.Wait()
	if p.logFile != nil {
		_ = p.logFile.Close()
	}
	close(p.done)
	if err != nil && !p.stopping.Load() {
		p.log.Warn("local execution node exited", "nodeId", p.nodeID, "error", err)
	}
}

// stop asks the Node to shut down with SIGTERM (its own signal handler cancels
// RunWS and runs Executor.Close, stopping agent runtimes) and waits up to the
// grace budget before escalating to SIGKILL. Idempotent.
func (p *localNodeProcess) stop() {
	p.stopOnce.Do(func() {
		p.stopping.Store(true)
		if p.cmd == nil || p.cmd.Process == nil {
			return
		}
		_ = signalLocalNode(p.cmd.Process)
		timer := time.NewTimer(p.grace)
		defer timer.Stop()
		select {
		case <-p.done:
			return
		case <-timer.C:
		}
		p.log.Warn("local execution node did not stop in time; forcing kill",
			"nodeId", p.nodeID, "pid", p.cmd.Process.Pid, "grace", p.grace)
		killLocalNode(p.cmd.Process)
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
			p.log.Warn("local execution node reap timed out after kill", "nodeId", p.nodeID, "pid", p.cmd.Process.Pid)
		}
	})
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
