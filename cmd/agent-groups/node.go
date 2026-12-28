package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	node "agent-groups/internal/node"
)

func runNode(args []string) error {
	node.Version = version
	if len(args) == 0 {
		return fmt.Errorf("usage: ag node join|run|status|update ...")
	}
	switch args[0] {
	case "join":
		return runNodeJoin(args[1:])
	case "run":
		return runNodeRun(args[1:])
	case "status":
		return runNodeStatus(args[1:])
	case "update":
		return runNodeUpdate(args[1:])
	default:
		return fmt.Errorf("unknown node subcommand %q (want join|run|status|update)", args[0])
	}
}

func runNodeJoin(args []string) error {
	fs := flag.NewFlagSet("node join", flag.ContinueOnError)
	hubURL := fs.String("hub", "", "hub URL, e.g. https://hub.example.com")
	joinToken := fs.String("token", "", "one-time join token")
	name := fs.String("name", "", "node display name (default hostname)")
	dataDirFlag := fs.String("data-dir", "", "node data directory (default $AG_NODE_HOME or ~/.agent-groups-node)")
	workspaceRoot := fs.String("workspace-root", "", "agent workspace root (default $AG_NODE_WORKSPACE_ROOT or ~/.agent-groups-workspace)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	base, err := normalizeHubURL(*hubURL)
	if err != nil {
		return err
	}
	if strings.TrimSpace(*joinToken) == "" {
		return fmt.Errorf("--token is required")
	}
	dataDir := *dataDirFlag
	if dataDir == "" {
		dataDir = node.DataDir()
	}
	root := *workspaceRoot
	if root == "" {
		root = node.DefaultWorkspaceRoot()
	}
	nodeName := strings.TrimSpace(*name)
	if nodeName == "" {
		nodeName = node.DeviceName()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	client := node.NewClient(base)
	result, err := client.Join(ctx, strings.TrimSpace(*joinToken), nodeName)
	if err != nil {
		return err
	}
	cfg := node.Config{
		HubURL: base, NodeID: result.Node.ID, Token: result.Token,
		Name: result.Node.Name, WorkspaceRoot: root,
	}
	if err := node.SaveConfig(dataDir, cfg); err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return fmt.Errorf("create workspace root: %w", err)
	}
	fmt.Printf("node joined: %s (%s)\n", result.Node.Name, result.Node.ID)
	fmt.Printf("hub: %s\n", base)
	fmt.Printf("data: %s\nworkspace: %s\n", dataDir, root)
	fmt.Println("next: ag node run")
	return nil
}

func runNodeRun(args []string) (retErr error) {
	fs := flag.NewFlagSet("node run", flag.ContinueOnError)
	dataDirFlag := fs.String("data-dir", "", "node data directory")
	once := fs.Bool("once", false, "send one heartbeat and exit (debug)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dataDir := *dataDirFlag
	if dataDir == "" {
		dataDir = node.DataDir()
	}
	// REL-4: a freshly updated binary must prove it can connect to the hub.
	// On timeout, startup error, or a restart after a crash (bounded attempts),
	// the guard rolls back to `.prev` and re-execs the previous binary.
	var updateHealth *node.UpdateHealthCheck
	if !*once {
		guard, gerr := node.BeginUpdateHealthCheck()
		if gerr != nil {
			return gerr
		}
		updateHealth = guard
		defer func() {
			if retErr != nil {
				updateHealth.Failed("node startup failed: " + retErr.Error())
			}
		}()
	}
	cfg, err := node.LoadConfig(dataDir)
	if err != nil {
		return fmt.Errorf("node is not joined; run `ag node join` first: %w", err)
	}
	if strings.TrimSpace(cfg.WorkspaceRoot) == "" {
		cfg.WorkspaceRoot = node.DefaultWorkspaceRoot()
	}
	if err := os.MkdirAll(cfg.WorkspaceRoot, 0o700); err != nil {
		return fmt.Errorf("create workspace root: %w", err)
	}

	// Always-on keep-awake, no switch: a sleeping macOS host loses the node's
	// outbound WebSocket until it wakes up. Start before the first heartbeat so
	// the initial retry loop, reconnects and idle periods are all covered. Off
	// macOS this is a no-op; a helper failure only logs a WARN. Stop covers
	// normal return and signal shutdown; caffeinate -w <pid> also exits with the
	// node process if it dies abruptly.
	keepAwake := node.StartKeepAwake(context.Background(), slog.Default())
	defer keepAwake.Stop()

	client := node.NewClient(cfg.HubURL)
	if updateHealth != nil {
		client.OnConnected = updateHealth.Healthy
	}
	beat := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		n, err := client.Heartbeat(ctx, cfg)
		if err != nil {
			return err
		}
		fmt.Printf("heartbeat ok: %s status=%s\n", n.Name, n.Status)
		return nil
	}
	// The hub may still be starting; retry the first heartbeat briefly.
	var beatErr error
	for attempt := 0; attempt < 30; attempt++ {
		if beatErr = beat(); beatErr == nil {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if beatErr != nil {
		return beatErr
	}
	if *once {
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// M6.3: run agents on this node through a Node-local runtime.Manager. The
	// same Executor survives reconnects so running agents keep their state.
	exec, err := node.NewExecutor(dataDir, cfg.WorkspaceRoot, version, slog.Default())
	if err != nil {
		return fmt.Errorf("init node executor: %w", err)
	}
	// Deliveries carry Hub image URLs; materialize them under each agent's
	// workspace with the node token so agents can read the files.
	exec.SetImageFetcher(node.HubImageFetcher{Client: client, Token: cfg.Token})
	defer func() { _ = exec.Close() }()

	for {
		runErr := client.RunWS(ctx, cfg, exec)
		if ctx.Err() != nil {
			return nil
		}
		switch {
		case errors.Is(runErr, node.ErrProtocolMismatch):
			return fmt.Errorf("node protocol mismatch with hub: %w", runErr)
		case errors.Is(runErr, node.ErrAuthRejected):
			return fmt.Errorf("node token rejected by hub: %w", runErr)
		case errors.Is(runErr, node.ErrNodeRevoked):
			fmt.Println("node revoked by hub; stopped")
			return nil
		}
		fmt.Fprintf(os.Stderr, "node websocket failed: %v (retrying)\n", runErr)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(2 * time.Second):
		}
	}
}

func runNodeStatus(args []string) error {
	fs := flag.NewFlagSet("node status", flag.ContinueOnError)
	dataDirFlag := fs.String("data-dir", "", "node data directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dataDir := *dataDirFlag
	if dataDir == "" {
		dataDir = node.DataDir()
	}
	cfg, err := node.LoadConfig(dataDir)
	if err != nil {
		return fmt.Errorf("node is not joined: %w", err)
	}
	abs, _ := filepath.Abs(dataDir)
	fmt.Printf("node: %s (%s)\nhub: %s\nstate: %s\nworkspace: %s\n", cfg.Name, cfg.NodeID, cfg.HubURL, abs, cfg.WorkspaceRoot)
	return nil
}

func runNodeUpdate(args []string) error {
	fs := flag.NewFlagSet("node update", flag.ContinueOnError)
	rollback := fs.Bool("rollback", false, "restore the previous node binary (.prev) and clear pending update state")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if !*rollback {
		return fmt.Errorf("usage: ag node update --rollback (hub-driven updates are triggered from the Hub)")
	}
	res, err := node.RollbackNodeUpdate()
	if err != nil {
		return err
	}
	fmt.Printf("rolled back node binary: %s\n", res.Executable)
	if res.RestoredVersion != "" || res.ReplacedVersion != "" {
		fmt.Printf("restored version: %s (replaced %s)\n", res.RestoredVersion, res.ReplacedVersion)
	}
	fmt.Println("restart the node service to run the previous version (systemd: systemctl restart <node-service>)")
	return nil
}

func normalizeHubURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("--hub is required")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid --hub URL")
	}
	return strings.TrimRight(u.String(), "/"), nil
}
