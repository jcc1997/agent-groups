// Package config loads and validates the instance configuration (config.toml).
//
// config.toml is the single source of truth for instance settings (D4 §1);
// it lives in the data directory, is 0600, and is committed by auto-git.
package config

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// Config is the instance configuration.
type Config struct {
	Server   Server   `toml:"server" json:"server"`
	Obs      Obs      `toml:"obs" json:"obs"`
	MCP      MCP      `toml:"mcp" json:"mcp"`
	Delivery Delivery `toml:"delivery" json:"delivery"`
	Tmp      Tmp      `toml:"tmp" json:"tmp"`
	Autogit  Autogit  `toml:"autogit" json:"autogit"`
	Health   Health   `toml:"health" json:"health"`
	// Onboarding is the first-run setup completion flag (Stage 4 onboarding v2).
	Onboarding Onboarding `toml:"onboarding" json:"onboarding"`
	// Prompts holds global prompt-layer overrides; empty = built-in text.
	Prompts Prompts `toml:"prompts" json:"prompts"`
}

// Prompts holds instance-wide overrides for the platform/role prompt layers.
type Prompts struct {
	RoleLeader string `toml:"role_leader" json:"roleLeader"`
	RoleNiuma  string `toml:"role_niuma" json:"roleNiuma"`
	RoleCoS    string `toml:"role_cos" json:"roleCoS"`
}

// Onboarding holds first-run setup state; the flag is written by the UI via
// PATCH /api/v1/settings and surfaced by GET /api/v1/meta.
type Onboarding struct {
	Completed bool `toml:"completed" json:"completed"`
}

// Tmp holds tool-output tmp directory retention (D3 §5 tmp.*).
type Tmp struct {
	RetentionDays int `toml:"retention_days" json:"retentionDays"`
	MaxPerAgentMB int `toml:"max_per_agent_mb" json:"maxPerAgentMB"`
}

// Delivery holds delivery queue settings (D3 §5 delivery.windowMs/batchLimit).
type Delivery struct {
	WindowMs       int `toml:"window_ms" json:"windowMs"`
	BatchLimit     int `toml:"batch_limit" json:"batchLimit"`
	RetryMax       int `toml:"retry_max" json:"retryMax"`
	RetryBackoffMs int `toml:"retry_backoff_ms" json:"retryBackoffMs"`
}

// Server holds the HTTP listener settings.
type Server struct {
	Host string `toml:"host" json:"host"`
	Port int    `toml:"port" json:"port"`
	// PublicURL is the externally reachable origin (e.g. https://hub.example.com)
	// used for node join commands when the UI is served through a proxy.
	PublicURL string `toml:"public_url" json:"publicUrl"`
}

// Obs holds observability settings (D5: troubleshooting first, no perf metrics).
type Obs struct {
	Enabled       bool   `toml:"enabled" json:"enabled"`
	LogLevel      string `toml:"log_level" json:"logLevel"`
	RetentionDays int    `toml:"retention_days" json:"retentionDays"`
	MaxTotalMB    int    `toml:"max_total_mb" json:"maxTotalMB"`
}

// MCP holds the shared MCP endpoint settings.
type MCP struct {
	ToolTimeoutMs int `toml:"tool_timeout_ms" json:"toolTimeoutMs"`
}

// Autogit holds auto-commit settings (ADR-0010).
type Autogit struct {
	Enabled    bool `toml:"enabled" json:"enabled"`
	DebounceMs int  `toml:"debounce_ms" json:"debounceMs"`
}

// Health holds node-mode agent health safety-net settings.
// AgentSilentAutoCancel is opt-in: by default a 15m agent_silent turn only
// raises health warnings/audits; setting it true restores bound auto-cancel.
type Health struct {
	AgentSilentAutoCancel bool `toml:"agent_silent_auto_cancel" json:"agentSilentAutoCancel"`
}

// Default returns the default configuration.
func Default() Config {
	return Config{
		Server: Server{Host: "127.0.0.1", Port: 4517},
		Obs: Obs{
			Enabled:       true,
			LogLevel:      "info",
			RetentionDays: 7,
			MaxTotalMB:    500,
		},
		MCP:        MCP{ToolTimeoutMs: 30000},
		Delivery:   Delivery{WindowMs: 1000, BatchLimit: 20, RetryMax: 3, RetryBackoffMs: 200},
		Tmp:        Tmp{RetentionDays: 7, MaxPerAgentMB: 200},
		Autogit:    Autogit{Enabled: true, DebounceMs: 5000},
		Health:     Health{AgentSilentAutoCancel: false},
		Onboarding: Onboarding{Completed: false},
	}
}

// DefaultTOML is the template written on first run.
const DefaultTOML = `# agent-groups instance config
# 唯一真源：UI 修改会整文件重写；本文件会被自动 git 版本化。

[server]
host = "127.0.0.1"
port = 4517
public_url = ""

[obs]
enabled = true
log_level = "info"
retention_days = 7
max_total_mb = 500

[mcp]
tool_timeout_ms = 30000

[delivery]
window_ms = 1000
batch_limit = 20
retry_max = 3
retry_backoff_ms = 200

[tmp]
retention_days = 7
max_per_agent_mb = 200

[autogit]
enabled = true
debounce_ms = 5000

[health]
agent_silent_auto_cancel = false

[onboarding]
completed = false

[prompts]
role_leader = ""
role_niuma = ""
role_cos = ""
`

// WriteDefault writes the default config template to path (0600).
func WriteDefault(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	if err := os.WriteFile(path, []byte(DefaultTOML), 0o600); err != nil {
		return fmt.Errorf("write default config: %w", err)
	}
	return nil
}

// Save writes cfg to path atomically (tmp file in the same dir + rename, 0600).
// config.toml is the single source of truth and is auto-git versioned (D4 §5.9).
func Save(path string, cfg Config) error {
	raw, err := toml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	content := []byte("# agent-groups instance config\n# 唯一真源：UI 修改会整文件重写；本文件会被自动 git 版本化。\n\n" + string(raw))
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".config-*.toml")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp config: %w", err)
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	return nil
}

// Load reads config from path, filling missing fields with defaults.
// It returns unrecognized keys so callers can warn (forward compatibility, D6 §8).
func Load(path string) (Config, []string, error) {
	cfg := Default()
	md, err := toml.DecodeFile(path, &cfg)
	if err != nil {
		return cfg, nil, fmt.Errorf("parse %s: %w", path, err)
	}
	var unknown []string
	for _, key := range md.Undecoded() {
		unknown = append(unknown, key.String())
	}
	if err := cfg.Validate(); err != nil {
		return cfg, unknown, err
	}
	return cfg, unknown, nil
}

// Validate checks ranges and enum values.
func (c *Config) Validate() error {
	if c.Server.Host == "" {
		return fmt.Errorf("server.host must not be empty")
	}
	if c.Server.Port < 1 || c.Server.Port > 65535 {
		return fmt.Errorf("server.port out of range: %d", c.Server.Port)
	}
	switch c.Obs.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("obs.log_level must be debug|info|warn|error, got %q", c.Obs.LogLevel)
	}
	if c.Obs.RetentionDays < 1 {
		return fmt.Errorf("obs.retention_days must be >= 1")
	}
	if c.MCP.ToolTimeoutMs < 1 {
		return fmt.Errorf("mcp.tool_timeout_ms must be >= 1")
	}
	if c.Autogit.DebounceMs < 0 {
		return fmt.Errorf("autogit.debounce_ms must be >= 0")
	}
	if c.Delivery.WindowMs < 0 {
		return fmt.Errorf("delivery.window_ms must be >= 0")
	}
	if c.Delivery.BatchLimit < 1 {
		return fmt.Errorf("delivery.batch_limit must be >= 1")
	}
	if c.Delivery.RetryMax < 0 {
		return fmt.Errorf("delivery.retry_max must be >= 0")
	}
	if c.Delivery.RetryBackoffMs < 0 {
		return fmt.Errorf("delivery.retry_backoff_ms must be >= 0")
	}
	if c.Tmp.RetentionDays < 1 {
		return fmt.Errorf("tmp.retention_days must be >= 1")
	}
	if c.Tmp.MaxPerAgentMB < 1 {
		return fmt.Errorf("tmp.max_per_agent_mb must be >= 1")
	}
	return nil
}
