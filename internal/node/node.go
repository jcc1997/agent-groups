// Package node implements the machine-side ag-node control plane (M6.2) and
// the M6.3 execution plane: RunWS receives hub.agent.* commands, the Executor
// runs them through a runtime.Manager and acks/events flow back over the
// authenticated WebSocket. This package deliberately does not own agent
// identity or config; it only materializes node-local workspaces.
package node

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/detect"
)

// Config is the node-local daemon state (0600).
type Config struct {
	HubURL        string `json:"hubUrl"`
	NodeID        string `json:"nodeId"`
	Token         string `json:"token"`
	Name          string `json:"name"`
	WorkspaceRoot string `json:"workspaceRoot"`
}

// DataDir returns the default node data directory.
func DataDir() string {
	if v := strings.TrimSpace(os.Getenv("AG_NODE_HOME")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".agent-groups-node"
	}
	return filepath.Join(home, ".agent-groups-node")
}

// DefaultWorkspaceRoot returns the default root for agent working directories.
func DefaultWorkspaceRoot() string {
	if v := strings.TrimSpace(os.Getenv("AG_NODE_WORKSPACE_ROOT")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ".agent-groups-workspace"
	}
	return filepath.Join(home, ".agent-groups-workspace")
}

func configPath(dataDir string) string { return filepath.Join(dataDir, "node.json") }

// LoadConfig reads node.json.
func LoadConfig(dataDir string) (Config, error) {
	raw, err := os.ReadFile(configPath(dataDir))
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("decode node config: %w", err)
	}
	return cfg, nil
}

// SaveConfig writes node.json atomically with 0600.
func SaveConfig(dataDir string, cfg Config) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := configPath(dataDir) + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, configPath(dataDir))
}

// Client talks to the hub node API over HTTPS/HTTP.
type Client struct {
	BaseURL string
	HTTP    *http.Client

	// OnConnected, when set, is called after a node.welcome handshake is
	// accepted. cmd sets it to confirm a freshly updated binary is healthy.
	OnConnected func()

	// Node self-update serialization: at most one update install runs at a
	// time. Guarded by updateMu.
	updateMu   sync.Mutex
	updateBusy bool
}

func NewClient(baseURL string) *Client {
	return &Client{BaseURL: strings.TrimRight(baseURL, "/"), HTTP: &http.Client{Timeout: 20 * time.Second}}
}

func (c *Client) do(ctx context.Context, method, path, bearer string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var envelope struct {
		OK    bool            `json:"ok"`
		Data  json.RawMessage `json:"data"`
		Error json.RawMessage `json:"error"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &envelope)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("hub %s %s: HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	if out != nil && len(envelope.Data) > 0 {
		return json.Unmarshal(envelope.Data, out)
	}
	return nil
}

// runtimeCapability is one runtime entry in the capabilities JSON. Model
// discovery fields are additive/omitempty so old Hub builds keep working.
type runtimeCapability struct {
	ID              string   `json:"id"`
	Version         string   `json:"version,omitempty"`
	Models          []string `json:"models,omitempty"`
	ModelsSource    string   `json:"modelsSource,omitempty"`
	ModelsStatus    string   `json:"modelsStatus,omitempty"`
	ModelsError     string   `json:"modelsError,omitempty"`
	ModelsFetchedAt string   `json:"modelsFetchedAt,omitempty"`
}

// capabilitiesCacheTTL is how long a runtime CLI detection is reused across
// Capabilities calls. It matches detect.New()'s 30s cache window; tests may
// shorten it.
var capabilitiesCacheTTL = 30 * time.Second

// capabilitiesDetector probes runtime CLIs with detect's default 2s per-CLI
// timeout.
var capabilitiesDetector = detect.New()

// capabilitiesProbe performs one runtime CLI detection. Tests may replace it
// to simulate slow probes without shelling out.
var capabilitiesProbe = func(ctx context.Context) shared.RuntimeDetection {
	return capabilitiesDetector.Detect(ctx)
}

var (
	capabilitiesMu       sync.Mutex
	capabilitiesCached   shared.RuntimeDetection
	capabilitiesCachedAt time.Time
	capabilitiesInflight chan struct{}
)

// detectRuntimes returns cached runtime detection and collapses concurrent
// probes into one (singleflight). The probe is detached from the caller's
// cancellation so one canceled caller cannot poison the shared cache; detect's
// own per-CLI timeout still bounds every probe.
func detectRuntimes(ctx context.Context) shared.RuntimeDetection {
	capabilitiesMu.Lock()
	if capabilitiesCached != nil && time.Since(capabilitiesCachedAt) < capabilitiesCacheTTL {
		out := capabilitiesCached
		capabilitiesMu.Unlock()
		return out
	}
	if wait := capabilitiesInflight; wait != nil {
		capabilitiesMu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
		}
		capabilitiesMu.Lock()
		out := capabilitiesCached
		capabilitiesMu.Unlock()
		if out == nil {
			return shared.RuntimeDetection{}
		}
		return out
	}
	wait := make(chan struct{})
	capabilitiesInflight = wait
	capabilitiesMu.Unlock()

	out := capabilitiesProbe(context.WithoutCancel(ctx))

	capabilitiesMu.Lock()
	capabilitiesCached = out
	capabilitiesCachedAt = time.Now()
	capabilitiesInflight = nil
	close(wait)
	capabilitiesMu.Unlock()
	return out
}

// CapabilitiesSnapshot returns the most recent capabilities snapshot without
// blocking on CLI probes, and kicks off a single asynchronous refresh when the
// cached detection is missing or stale. Heartbeats use this so a slow runtime
// probe can never stall the heartbeat loop.
func CapabilitiesSnapshot() json.RawMessage {
	capabilitiesMu.Lock()
	det := capabilitiesCached
	fresh := det != nil && time.Since(capabilitiesCachedAt) < capabilitiesCacheTTL
	if !fresh && capabilitiesInflight == nil {
		wait := make(chan struct{})
		capabilitiesInflight = wait
		go func() {
			out := capabilitiesProbe(context.Background())
			capabilitiesMu.Lock()
			capabilitiesCached = out
			capabilitiesCachedAt = time.Now()
			capabilitiesInflight = nil
			close(wait)
			capabilitiesMu.Unlock()
		}()
	}
	capabilitiesMu.Unlock()
	if det == nil {
		det = shared.RuntimeDetection{}
	}
	return encodeCapabilities(det)
}

// resetCapabilitiesCacheForTest clears the shared detection cache (and waits
// briefly for an in-flight probe) so tests that change PATH or stub runtimes
// start from a clean slate.
func resetCapabilitiesCacheForTest() {
	deadline := time.Now().Add(15 * time.Second)
	for {
		capabilitiesMu.Lock()
		wait := capabilitiesInflight
		capabilitiesMu.Unlock()
		if wait == nil || time.Now().After(deadline) {
			break
		}
		select {
		case <-wait:
		case <-time.After(5 * time.Millisecond):
		}
	}
	capabilitiesMu.Lock()
	capabilitiesCached = nil
	capabilitiesCachedAt = time.Time{}
	capabilitiesInflight = nil
	capabilitiesMu.Unlock()
	capabilitiesDetector.Invalidate()
}

// Capabilities detects local runtime CLIs and packages them for node.hello and
// HTTP heartbeat. Detection is cached, and concurrent callers share one probe.
// The in-process fake runtime is advertised only when AG_E2E_FAKE_RUNTIME=1
// (local E2E / dev); real runtimes are always detected.
func Capabilities(ctx context.Context) json.RawMessage {
	return encodeCapabilities(detectRuntimes(ctx))
}

func encodeCapabilities(detection shared.RuntimeDetection) json.RawMessage {
	out := struct {
		Runtimes []runtimeCapability `json:"runtimes"`
		// ToolOutput advertises support for hub.tool.output.write: the node
		// can persist oversized tool/knowledge results under the owning
		// agent's node-local tmp directory. Additive capability: old nodes
		// omit it and the Hub fails those relays cleanly.
		ToolOutput bool `json:"toolOutput,omitempty"`
		// ModelsRefresh advertises hub.node.models.refresh support. Additive:
		// old nodes omit it and the Hub refuses refresh cleanly.
		ModelsRefresh bool `json:"modelsRefresh,omitempty"`
		// Compact advertises hub.agent.compact support (#54 C1b). Additive:
		// old nodes omit it and the Hub refuses compact fast with
		// runtime.ErrUnsupported instead of sending an unknown frame.
		Compact bool `json:"compact,omitempty"`
	}{ToolOutput: true, ModelsRefresh: true, Compact: true}
	for _, name := range shared.Runtimes() {
		info := detection[name]
		if !info.Available {
			continue
		}
		rt := runtimeCapability{ID: name, Version: info.Version}
		applyRuntimeModels(&rt, name)
		out.Runtimes = append(out.Runtimes, rt)
	}
	if os.Getenv("AG_E2E_FAKE_RUNTIME") == "1" {
		out.Runtimes = append(out.Runtimes, runtimeCapability{
			ID: shared.RuntimeFake, Version: "in-process",
			ModelsSource: modelsSourceNone, ModelsStatus: modelsStatusUnsupported,
		})
	}
	raw, _ := json.Marshal(out)
	return raw
}

// applyRuntimeModels fills the additive model-discovery fields on one runtime
// capability. OpenCode and Codex report their cached probe snapshot (absent
// until the first probe finishes); Claude reports its static alias catalog;
// all other runtimes report unsupported/none.
func applyRuntimeModels(rt *runtimeCapability, name string) {
	switch name {
	case shared.RuntimeOpencode, shared.RuntimeCodex:
		res, ok := defaultModelCache.snapshot(name)
		if !ok {
			return
		}
		rt.Models = res.Models
		rt.ModelsSource = res.Source
		rt.ModelsStatus = res.Status
		rt.ModelsError = res.Error
		if !res.FetchedAt.IsZero() {
			rt.ModelsFetchedAt = res.FetchedAt.UTC().Format(time.RFC3339)
		}
	case shared.RuntimeClaude:
		rt.Models = append([]string(nil), claudeModelCatalog...)
		rt.ModelsSource = modelsSourceCatalog
		rt.ModelsStatus = modelsStatusOK
		rt.ModelsFetchedAt = modelsNow().UTC().Format(time.RFC3339)
	default:
		rt.ModelsSource = modelsSourceNone
		rt.ModelsStatus = modelsStatusUnsupported
	}
}

// Join requests a node token using a one-time join token.
func (c *Client) Join(ctx context.Context, joinToken, name string) (shared.NodeJoinResult, error) {
	caps := Capabilities(ctx)
	var out shared.NodeJoinResult
	err := c.do(ctx, http.MethodPost, "/api/v1/nodes/join", "", shared.NodeJoinInput{
		Token: joinToken, Name: name, Version: Version,
		Platform: runtime.GOOS, Arch: runtime.GOARCH, Capabilities: caps,
	}, &out)
	return out, err
}

// Heartbeat refreshes node liveness/capabilities.
func (c *Client) Heartbeat(ctx context.Context, cfg Config) (shared.Node, error) {
	ensureModelsAsync()
	var out struct {
		Node shared.Node `json:"node"`
	}
	err := c.do(ctx, http.MethodPost, "/api/v1/nodes/"+cfg.NodeID+"/heartbeat", cfg.Token, shared.NodeJoinInput{
		Version: Version, Platform: runtime.GOOS, Arch: runtime.GOARCH, Capabilities: Capabilities(ctx),
	}, &out)
	return out.Node, err
}

// Version is overridden by cmd at build time.
var Version = "0.1.0-dev"
