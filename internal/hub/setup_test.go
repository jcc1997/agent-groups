package hub

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/platform/names"
)

func TestSetupNameSuggestion(t *testing.T) {
	env := newTestEnv(t)
	// Existing agent ids must never be suggested.
	leaderID, _, _ := env.createLeader("周", "fake", "")

	status, body := env.do("GET", "/api/v1/agents/name-suggestion", env.boss, nil)
	if status != 200 {
		t.Fatalf("name-suggestion = %d %v", status, body)
	}
	data := body["data"].(map[string]any)
	slug, _ := data["slug"].(string)
	name, _ := data["name"].(string)
	if !names.ValidSlug(slug) {
		t.Fatalf("suggested slug %q is not a slug", slug)
	}
	if name != names.DisplayName(slug) {
		t.Fatalf("suggested name %q, want %q", name, names.DisplayName(slug))
	}
	if slug == leaderID {
		t.Fatalf("suggestion reuses existing agent id %q", slug)
	}
	// The suggestion is read-only: no agent row is created.
	agents, err := env.app.ListAgentsFiltered(t.Context(), "", "")
	if err != nil || len(agents) != 1 {
		t.Fatalf("agent count after suggestion = %d err=%v", len(agents), err)
	}
	// Repeated suggestions are fresh (different from the existing id and valid).
	for i := 0; i < 5; i++ {
		status, body = env.do("GET", "/api/v1/agents/name-suggestion", env.boss, nil)
		if status != 200 {
			t.Fatalf("suggestion %d = %d", i, status)
		}
		next := body["data"].(map[string]any)["slug"].(string)
		if !names.ValidSlug(next) || next == leaderID {
			t.Fatalf("suggestion %d = %q", i, next)
		}
	}
	// Boss auth required.
	if status, _ := env.do("GET", "/api/v1/agents/name-suggestion", "", nil); status != 401 {
		t.Fatalf("unauthorized suggestion = %d, want 401", status)
	}
}

func TestSetupCreateFirstProject(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed; skipping repo assertion")
	}
	env := newTestEnv(t)

	status, body := env.do("POST", "/api/v1/projects", env.boss, map[string]any{
		"name": "  我的第一个项目  ", "description": "引导创建",
	})
	if status != 200 {
		t.Fatalf("create project = %d %v", status, body)
	}
	project := body["data"].(map[string]any)["project"].(map[string]any)
	projectID := project["id"].(string)
	if !strings.HasPrefix(projectID, "proj_") {
		t.Fatalf("project id = %q", projectID)
	}
	if project["name"] != "我的第一个项目" || project["description"] != "引导创建" || project["status"] != "active" {
		t.Fatalf("project = %v", project)
	}
	// Row exists via the boss API.
	if status, _ := env.do("GET", "/api/v1/projects/"+projectID, env.boss, nil); status != 200 {
		t.Fatalf("get created project = %d", status)
	}
	// Repo initialized under the project workspace.
	repo := filepath.Join(env.dir, "workspaces", projectID, "repo")
	if info, err := os.Stat(filepath.Join(repo, ".git")); err != nil || !info.IsDir() {
		t.Fatalf("project repo missing at %s: %v", repo, err)
	}
	// Boss audit row.
	var actor, action string
	if err := env.db.QueryRow(`SELECT actor_id, action FROM audit_log WHERE target = ?`, projectID).Scan(&actor, &action); err != nil {
		t.Fatalf("audit row: %v", err)
	}
	if actor != "boss" || action != "project.create" {
		t.Fatalf("audit = %s/%s", actor, action)
	}
	// Empty name rejected; auth required.
	if status, resp := env.do("POST", "/api/v1/projects", env.boss, map[string]any{"name": "   "}); status != 400 {
		t.Fatalf("empty project name = %d %v, want 400", status, resp)
	}
	if status, _ := env.do("POST", "/api/v1/projects", "", map[string]any{"name": "x"}); status != 401 {
		t.Fatalf("unauthorized project create = %d, want 401", status)
	}
}

func TestSetupOnboardingMetaAndSettings(t *testing.T) {
	env := newTestEnv(t)

	status, body := env.do("GET", "/api/v1/meta", env.boss, nil)
	if status != 200 {
		t.Fatalf("meta = %d", status)
	}
	if body["data"].(map[string]any)["onboardingCompleted"] != false {
		t.Fatalf("onboardingCompleted default = %v", body["data"].(map[string]any)["onboardingCompleted"])
	}

	// M7 onboarding gate: onboarding cannot be completed before the secretary
	// exists (step 06); the rejected patch must not persist anything.
	status, body = env.do("PATCH", "/api/v1/settings", env.boss, map[string]any{
		"onboarding": map[string]any{"completed": true},
	})
	if status != 409 {
		t.Fatalf("complete onboarding without secretary = %d %v, want 409", status, body)
	}
	if code := body["error"].(map[string]any)["code"]; code != "SECRETARY_REQUIRED" {
		t.Fatalf("onboarding gate error = %v, want SECRETARY_REQUIRED", code)
	}
	status, body = env.do("GET", "/api/v1/settings", env.boss, nil)
	if status != 200 || body["data"].(map[string]any)["onboarding"].(map[string]any)["completed"] != false {
		t.Fatalf("rejected patch must not persist onboarding: %d %v", status, body)
	}

	// GET /secretary before creation: 404 SECRETARY_NOT_CREATED.
	status, body = env.do("GET", "/api/v1/secretary", env.boss, nil)
	if status != 404 || body["error"].(map[string]any)["code"] != "SECRETARY_NOT_CREATED" {
		t.Fatalf("GET /secretary before create = %d %v", status, body)
	}

	// Onboarding step 06: create the secretary once (does not auto-start).
	status, body = env.do("POST", "/api/v1/secretary", env.boss, map[string]any{"runtime": "fake"})
	if status != 200 {
		t.Fatalf("POST /secretary = %d %v", status, body)
	}
	sec := body["data"].(map[string]any)
	secAgent := sec["agent"].(map[string]any)
	if secAgent["role"] != "secretary" || sec["token"] == nil || sec["token"] == "" || sec["roomId"] == "" || sec["currentRoomId"] == "" {
		t.Fatalf("secretary create result = %v", sec)
	}
	if secAgent["status"] != "created" {
		t.Fatalf("secretary must not auto-start: %v", secAgent["status"])
	}
	// The singleton cannot be created twice.
	status, body = env.do("POST", "/api/v1/secretary", env.boss, map[string]any{"runtime": "fake"})
	if status != 409 || body["error"].(map[string]any)["code"] != "SECRETARY_EXISTS" {
		t.Fatalf("second POST /secretary = %d %v, want 409 SECRETARY_EXISTS", status, body)
	}

	// Settings PATCH now persists onboarding + autogit (deep merge) and reloads.
	status, body = env.do("PATCH", "/api/v1/settings", env.boss, map[string]any{
		"onboarding": map[string]any{"completed": true},
		"autogit":    map[string]any{"enabled": false},
	})
	if status != 200 {
		t.Fatalf("patch settings = %d %v", status, body)
	}
	settings := body["data"].(map[string]any)["settings"].(map[string]any)
	if settings["onboarding"].(map[string]any)["completed"] != true || settings["autogit"].(map[string]any)["enabled"] != false {
		t.Fatalf("patched settings = %v", settings)
	}
	status, body = env.do("GET", "/api/v1/settings", env.boss, nil)
	if status != 200 || body["data"].(map[string]any)["onboarding"].(map[string]any)["completed"] != true {
		t.Fatalf("reloaded settings = %d %v", status, body)
	}
	status, body = env.do("GET", "/api/v1/meta", env.boss, nil)
	if status != 200 || body["data"].(map[string]any)["onboardingCompleted"] != true {
		t.Fatalf("meta onboardingCompleted = %d %v", status, body)
	}
	raw, err := os.ReadFile(filepath.Join(env.dir, "config.toml"))
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, "[onboarding]") || !strings.Contains(text, "completed = true") || !strings.Contains(text, "enabled = false") {
		t.Fatalf("config.toml did not persist onboarding/autogit:\n%s", text)
	}
	// Completing the flow can be re-run (settings toggled back for re-view).
	status, _ = env.do("PATCH", "/api/v1/settings", env.boss, map[string]any{"onboarding": map[string]any{"completed": false}})
	if status != 200 {
		t.Fatalf("unset onboarding = %d", status)
	}
	_, body = env.do("GET", "/api/v1/meta", env.boss, nil)
	if body["data"].(map[string]any)["onboardingCompleted"] != false {
		t.Fatalf("onboardingCompleted after unset = %v", body["data"].(map[string]any)["onboardingCompleted"])
	}
}
