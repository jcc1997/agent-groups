package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteDefaultThenLoad(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := WriteDefault(path); err != nil {
		t.Fatalf("WriteDefault: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("config perms = %o, want 600", perm)
	}
	cfg, unknown, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(unknown) != 0 {
		t.Fatalf("unexpected unknown keys: %v", unknown)
	}
	want := Default()
	if cfg != want {
		t.Fatalf("loaded cfg = %+v, want %+v", cfg, want)
	}
}

func TestDeliveryDefaultsAndValidation(t *testing.T) {
	cfg := Default()
	if cfg.Delivery.WindowMs != 1000 || cfg.Delivery.BatchLimit != 20 || cfg.Delivery.RetryMax != 3 || cfg.Delivery.RetryBackoffMs != 200 {
		t.Fatalf("delivery defaults = %+v", cfg.Delivery)
	}
	bad := Default()
	bad.Delivery.BatchLimit = 0
	if err := bad.Validate(); err == nil {
		t.Fatalf("batch_limit 0 must be rejected")
	}
}

func TestLoadReportsUnknownKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := WriteDefault(path); err != nil {
		t.Fatalf("WriteDefault: %v", err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_, _ = f.WriteString("\n[future]\nflag = true\n")
	_ = f.Close()

	_, unknown, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	found := false
	for _, key := range unknown {
		if key == "future.flag" {
			found = true
		}
	}
	if !found {
		t.Fatalf("unknown = %v, want it to contain future.flag", unknown)
	}
}

func TestValidateRejectsBadValues(t *testing.T) {
	cases := map[string]func(*Config){
		"empty host":   func(c *Config) { c.Server.Host = "" },
		"bad port":     func(c *Config) { c.Server.Port = 70000 },
		"bad loglevel": func(c *Config) { c.Obs.LogLevel = "loud" },
		"bad retention": func(c *Config) {
			c.Obs.RetentionDays = 0
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := Default()
			mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatalf("Validate() = nil, want error")
			}
		})
	}
}

func TestOnboardingDefaultsAndPersistence(t *testing.T) {
	if Default().Onboarding.Completed {
		t.Fatalf("onboarding must default to false")
	}
	if !strings.Contains(DefaultTOML, "[onboarding]") || !strings.Contains(DefaultTOML, "completed = false") {
		t.Fatalf("DefaultTOML missing [onboarding] block")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := WriteDefault(path); err != nil {
		t.Fatalf("WriteDefault: %v", err)
	}
	loaded, _, err := Load(path)
	if err != nil || loaded.Onboarding.Completed {
		t.Fatalf("loaded default onboarding = %+v err=%v", loaded.Onboarding, err)
	}
	// Save + reload persists onboarding completion and the auto-git switch.
	loaded.Onboarding.Completed = true
	loaded.Autogit.Enabled = false
	if err := Save(path, loaded); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, unknown, err := Load(path)
	if err != nil || len(unknown) != 0 {
		t.Fatalf("reload: err=%v unknown=%v", err, unknown)
	}
	if !reloaded.Onboarding.Completed || reloaded.Autogit.Enabled {
		t.Fatalf("reloaded config = onboarding:%+v autogit:%+v", reloaded.Onboarding, reloaded.Autogit)
	}
}

func TestHealthAgentSilentAutoCancelDefaultsAndPersistence(t *testing.T) {
	if Default().Health.AgentSilentAutoCancel {
		t.Fatalf("health.agent_silent_auto_cancel must default to false")
	}
	if !strings.Contains(DefaultTOML, "[health]") || !strings.Contains(DefaultTOML, "agent_silent_auto_cancel = false") {
		t.Fatalf("DefaultTOML missing [health] agent_silent_auto_cancel = false block")
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := WriteDefault(path); err != nil {
		t.Fatalf("WriteDefault: %v", err)
	}
	loaded, unknown, err := Load(path)
	if err != nil || len(unknown) != 0 {
		t.Fatalf("Load default: err=%v unknown=%v", err, unknown)
	}
	if loaded.Health.AgentSilentAutoCancel {
		t.Fatalf("loaded default health.agent_silent_auto_cancel = true, want false")
	}
	loaded.Health.AgentSilentAutoCancel = true
	if err := Save(path, loaded); err != nil {
		t.Fatalf("Save: %v", err)
	}
	reloaded, unknown, err := Load(path)
	if err != nil || len(unknown) != 0 {
		t.Fatalf("reload true: err=%v unknown=%v", err, unknown)
	}
	if !reloaded.Health.AgentSilentAutoCancel {
		t.Fatalf("reloaded health.agent_silent_auto_cancel = false, want true")
	}
	reloaded.Health.AgentSilentAutoCancel = false
	if err := Save(path, reloaded); err != nil {
		t.Fatalf("Save false: %v", err)
	}
	again, _, err := Load(path)
	if err != nil {
		t.Fatalf("reload false: %v", err)
	}
	if again.Health.AgentSilentAutoCancel {
		t.Fatalf("reloaded health.agent_silent_auto_cancel = true, want false")
	}
}

func TestPromptsDefaultsAndSave(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	cfg := Default()
	if cfg.Prompts.RoleLeader != "" || cfg.Prompts.RoleNiuma != "" {
		t.Fatalf("prompt overrides should default empty: %+v", cfg.Prompts)
	}
	cfg.Prompts = Prompts{RoleLeader: "LEADER", RoleNiuma: "NIUMA"}
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, unknown, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(unknown) != 0 || loaded.Prompts != cfg.Prompts {
		t.Fatalf("loaded prompts = %+v unknown=%v", loaded.Prompts, unknown)
	}
}
