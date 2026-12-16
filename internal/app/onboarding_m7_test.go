package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/config"
)

func (e *m7Env) patchSettings(patch string) (config.Config, error) {
	cfg, _, err := e.app.UpdateSettings(json.RawMessage(patch))
	return cfg, err
}

func (e *m7Env) auditRows(action string) (actor, delegatedBy string) {
	e.t.Helper()
	db, err := sqlite.Open(filepath.Join(e.dir, "hub.db"))
	if err != nil {
		e.t.Fatalf("open audit db: %v", err)
	}
	defer func() { _ = db.Close() }()
	row := db.QueryRow(`SELECT actor_id, COALESCE(delegated_by, '') FROM audit_log WHERE action = ? ORDER BY id DESC LIMIT 1`, action)
	if err := row.Scan(&actor, &delegatedBy); err != nil {
		e.t.Fatalf("read audit row %s: %v", action, err)
	}
	return actor, delegatedBy
}

func TestM7OnboardingGateRequiresSecretary(t *testing.T) {
	e := newM7Env(t)

	// Default: onboarding not complete, no secretary.
	if meta, err := e.app.Meta(e.ctx); err != nil {
		t.Fatalf("Meta: %v", err)
	} else if meta.OnboardingCompleted {
		t.Fatalf("fresh env onboardingCompleted = true, want false")
	}
	before, err := os.ReadFile(filepath.Join(e.dir, "config.toml"))
	if err != nil {
		t.Fatalf("read config.toml: %v", err)
	}

	// PATCH onboarding.completed=true without a secretary → 409 SECRETARY_REQUIRED,
	// and config.toml is NOT written.
	_, err = e.patchSettings(`{"onboarding":{"completed":true}}`)
	if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeSecretaryRequired {
		t.Fatalf("complete onboarding without secretary: want SECRETARY_REQUIRED, got %v", err)
	} else if shared.HTTPStatus(se.Code) != 409 {
		t.Fatalf("SECRETARY_REQUIRED HTTP status = %d, want 409", shared.HTTPStatus(se.Code))
	}
	after, _ := os.ReadFile(filepath.Join(e.dir, "config.toml"))
	if string(after) != string(before) {
		t.Fatalf("rejected onboarding patch modified config.toml")
	}
	cfg, _ := e.app.Settings()
	if cfg.Onboarding.Completed {
		t.Fatalf("config onboarding.completed = true after rejected patch")
	}

	// Creating the secretary unlocks onboarding completion.
	_, _ = e.seedSecretary()
	cfg, err = e.patchSettings(`{"onboarding":{"completed":true}}`)
	if err != nil {
		t.Fatalf("complete onboarding with secretary: %v", err)
	}
	if !cfg.Onboarding.Completed {
		t.Fatalf("onboarding.completed not persisted")
	}
	meta, _ := e.app.Meta(e.ctx)
	if !meta.OnboardingCompleted {
		t.Fatalf("Meta.OnboardingCompleted = false with secretary + config completed")
	}
	// The boss HTTP write is audited as boss, not delegated.
	if actor, delegated := e.auditRows("settings.update"); actor != "boss" || delegated != "" {
		t.Fatalf("settings.update audit = actor:%q delegated:%q, want boss/''", actor, delegated)
	}
}

func TestM7MetaOnboardingDerivedFromSecretary(t *testing.T) {
	e := newM7Env(t)

	// Simulate a legacy instance: onboarding completed on disk but no secretary.
	cfg, _ := e.app.Settings()
	cfg.Onboarding.Completed = true
	if err := config.Save(e.app.SettingsPath(), cfg); err != nil {
		t.Fatalf("save legacy config: %v", err)
	}
	meta, err := e.app.Meta(e.ctx)
	if err != nil {
		t.Fatalf("Meta: %v", err)
	}
	if meta.OnboardingCompleted {
		t.Fatalf("meta.onboardingCompleted = true without secretary (want completed && secretary exists = false)")
	}
	if !meta.NeedsSecretary {
		t.Fatalf("meta.needsSecretary = false on a completed-but-no-secretary instance, want true")
	}
	// Legacy config flag is not cleared by reading /meta.
	cfg2, _ := e.app.Settings()
	if !cfg2.Onboarding.Completed {
		t.Fatalf("reading /meta must not clear config onboarding.completed")
	}
	// Unrelated settings PATCH on a legacy completed instance must still work
	// (the gate only triggers when the patch asks for completed=true).
	if _, err := e.patchSettings(`{"prompts":{"roleSecretary":"LEGACY SEC"}}`); err != nil {
		t.Fatalf("unrelated settings patch on legacy instance: %v", err)
	}
	cfg3, _ := e.app.Settings()
	if !cfg3.Onboarding.Completed || cfg3.Prompts.RoleSecretary != "LEGACY SEC" {
		t.Fatalf("legacy settings after patch = %+v", cfg3.Prompts)
	}
	if meta, _ := e.app.Meta(e.ctx); meta.OnboardingCompleted {
		t.Fatalf("meta.onboardingCompleted should remain false without secretary")
	}

	// Creating the secretary makes the derived flag true without touching config.
	_, _ = e.seedSecretary()
	meta, _ = e.app.Meta(e.ctx)
	if !meta.OnboardingCompleted {
		t.Fatalf("meta.onboardingCompleted = false after secretary exists")
	}
	if meta.NeedsSecretary {
		t.Fatalf("meta.needsSecretary = true after secretary exists")
	}
}

func TestM7MetaNeedsSecretaryFlag(t *testing.T) {
	// Fresh instance: onboarding not completed → neither flag.
	e := newM7Env(t)
	meta, err := e.app.Meta(e.ctx)
	if err != nil {
		t.Fatalf("Meta: %v", err)
	}
	if meta.OnboardingCompleted || meta.NeedsSecretary {
		t.Fatalf("fresh meta flags = completed:%v needsSecretary:%v, want false/false", meta.OnboardingCompleted, meta.NeedsSecretary)
	}
	// Existing instance: onboarding.completed=true on disk but no secretary yet →
	// onboardingCompleted=false, needsSecretary=true (C/E show the one-time create
	// entry instead of replaying /setup).
	cfg, _ := e.app.Settings()
	cfg.Onboarding.Completed = true
	if err := config.Save(e.app.SettingsPath(), cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}
	meta, _ = e.app.Meta(e.ctx)
	if meta.OnboardingCompleted || !meta.NeedsSecretary {
		t.Fatalf("legacy meta flags = completed:%v needsSecretary:%v, want false/true", meta.OnboardingCompleted, meta.NeedsSecretary)
	}
	raw, _ := json.Marshal(meta)
	if !strings.Contains(string(raw), `"needsSecretary":true`) {
		t.Fatalf("legacy meta JSON missing needsSecretary:true: %s", raw)
	}
	// Once the secretary exists: onboardingCompleted=true, needsSecretary omitted.
	_, _ = e.seedSecretary()
	meta, _ = e.app.Meta(e.ctx)
	if !meta.OnboardingCompleted || meta.NeedsSecretary {
		t.Fatalf("completed meta flags = completed:%v needsSecretary:%v, want true/false", meta.OnboardingCompleted, meta.NeedsSecretary)
	}
	raw, _ = json.Marshal(meta)
	if strings.Contains(string(raw), `"needsSecretary"`) {
		t.Fatalf("needsSecretary should be omitted when false: %s", raw)
	}
}
