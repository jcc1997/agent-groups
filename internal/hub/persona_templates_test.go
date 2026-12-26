package hub

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
)

// TestM9PersonaTemplatesAPI covers the boss HTTP contract for M9 persona
// templates (list/create/patch/delete, builtin read-only 403, validation) and
// that no auth/read leaks appear on the new routes.
func TestM9PersonaTemplatesAPI(t *testing.T) {
	env := newTestEnv(t)

	// Boss auth required.
	if status, _ := env.do(http.MethodGet, "/api/v1/persona-templates", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list status=%d, want 401", status)
	}

	// Builtin seeds: 5 total, 3 leader templates in sort order.
	status, body := env.do(http.MethodGet, "/api/v1/persona-templates", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("list templates status=%d body=%v", status, body)
	}
	all := body["data"].(map[string]any)["templates"].([]any)
	if len(all) != 5 {
		t.Fatalf("templates len=%d, want 5", len(all))
	}
	first := all[0].(map[string]any)
	for _, key := range []string{"id", "name", "body", "role", "builtin", "enabled", "sortOrder", "createdBy", "createdByKind", "createdAt", "updatedAt"} {
		if _, ok := first[key]; !ok {
			t.Fatalf("template JSON missing camelCase field %q: %v", key, first)
		}
	}
	if first["id"] != "leader-design-veteran" || first["builtin"] != true || first["createdByKind"] != "platform" || first["role"] != "leader" {
		t.Fatalf("first template = %v", first)
	}
	status, body = env.do(http.MethodGet, "/api/v1/persona-templates?role=leader", env.boss, nil)
	leaders := body["data"].(map[string]any)["templates"].([]any)
	if status != http.StatusOK || len(leaders) != 3 {
		t.Fatalf("leader templates status=%d len=%d", status, len(leaders))
	}

	// POST custom.
	status, body = env.do(http.MethodPost, "/api/v1/persona-templates", env.boss, map[string]any{
		"name": "HTTP Custom Lead", "description": "api test", "body": "HTTP-CUSTOM-BODY",
	})
	if status != http.StatusOK {
		t.Fatalf("create template status=%d body=%v", status, body)
	}
	created := body["data"].(map[string]any)["template"].(map[string]any)
	customID, _ := created["id"].(string)
	if !strings.HasPrefix(customID, "pt_") || created["builtin"] != false || created["enabled"] != true ||
		created["role"] != "leader" || created["createdBy"] != "boss" || created["createdByKind"] != "boss" || created["body"] != "HTTP-CUSTOM-BODY" {
		t.Fatalf("created template = %v", created)
	}
	// Invalid body / role → 400 BAD_ARG.
	if status, body = env.do(http.MethodPost, "/api/v1/persona-templates", env.boss, map[string]any{"name": "x", "body": " "}); status != http.StatusBadRequest || body["error"].(map[string]any)["code"] != "BAD_ARG" {
		t.Fatalf("invalid create status=%d body=%v", status, body)
	}

	// PATCH custom fields; enabled=false hides it unless includeDisabled.
	status, body = env.do(http.MethodPatch, "/api/v1/persona-templates/"+customID, env.boss, map[string]any{
		"name": "HTTP Custom Lead v2", "body": "HTTP-CUSTOM-BODY-V2", "enabled": false, "sortOrder": 5,
	})
	if status != http.StatusOK {
		t.Fatalf("patch template status=%d body=%v", status, body)
	}
	patched := body["data"].(map[string]any)["template"].(map[string]any)
	if patched["name"] != "HTTP Custom Lead v2" || patched["body"] != "HTTP-CUSTOM-BODY-V2" || patched["enabled"] != false || patched["sortOrder"] != float64(5) {
		t.Fatalf("patched template = %v", patched)
	}
	_, body = env.do(http.MethodGet, "/api/v1/persona-templates?role=leader", env.boss, nil)
	if got := len(body["data"].(map[string]any)["templates"].([]any)); got != 3 {
		t.Fatalf("disabled custom still listed by default: %d", got)
	}
	_, body = env.do(http.MethodGet, "/api/v1/persona-templates?role=leader&includeDisabled=1", env.boss, nil)
	rows := body["data"].(map[string]any)["templates"].([]any)
	if len(rows) != 4 || rows[0].(map[string]any)["id"] != customID {
		t.Fatalf("includeDisabled list = %v", rows)
	}

	// Builtin read-only: PATCH + DELETE → 403 FORBIDDEN.
	status, body = env.do(http.MethodPatch, "/api/v1/persona-templates/leader-design-veteran", env.boss, map[string]any{"body": "HACK"})
	if status != http.StatusForbidden || body["error"].(map[string]any)["code"] != "FORBIDDEN" {
		t.Fatalf("builtin PATCH status=%d body=%v, want 403 FORBIDDEN", status, body)
	}
	status, body = env.do(http.MethodDelete, "/api/v1/persona-templates/leader-design-veteran", env.boss, nil)
	if status != http.StatusForbidden || body["error"].(map[string]any)["code"] != "FORBIDDEN" {
		t.Fatalf("builtin DELETE status=%d body=%v, want 403 FORBIDDEN", status, body)
	}
	// Missing custom → 404 NOT_FOUND.
	status, body = env.do(http.MethodPatch, "/api/v1/persona-templates/pt_missing", env.boss, map[string]any{"name": "x"})
	if status != http.StatusNotFound || body["error"].(map[string]any)["code"] != "NOT_FOUND" {
		t.Fatalf("missing PATCH status=%d body=%v", status, body)
	}

	// DELETE custom → ok; second delete → 404.
	status, body = env.do(http.MethodDelete, "/api/v1/persona-templates/"+customID, env.boss, nil)
	if status != http.StatusOK || body["data"].(map[string]any)["ok"] != true {
		t.Fatalf("delete custom status=%d body=%v", status, body)
	}
	status, body = env.do(http.MethodDelete, "/api/v1/persona-templates/"+customID, env.boss, nil)
	if status != http.StatusNotFound || body["error"].(map[string]any)["code"] != "NOT_FOUND" {
		t.Fatalf("second delete status=%d body=%v", status, body)
	}
}

// TestM9CreateAgentWithPersonaTemplateAndPreview covers POST /agents with
// personaTemplateId (copy-on-create + provenance), GET /agents/{id}/prompt-preview,
// the "none" baseline, and /meta.promptDefaults over HTTP.
func TestM9CreateAgentWithPersonaTemplateAndPreview(t *testing.T) {
	env := newTestEnv(t)

	var engBody string
	for _, s := range agents.PersonaSeeds() {
		if s.ID == "leader-eng-pragmatic" {
			engBody = s.Body
		}
	}
	if engBody == "" {
		t.Fatalf("leader-eng-pragmatic seed missing")
	}

	// Create leader selecting an explicit persona template.
	status, body := env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"name": "HTTP Template Leader", "runtime": "dsh", "model": "m", "provider": "p",
		"personaTemplateId": "leader-eng-pragmatic",
	})
	if status != http.StatusOK {
		t.Fatalf("create leader status=%d body=%v", status, body)
	}
	agentID := body["data"].(map[string]any)["agent"].(map[string]any)["id"].(string)

	// Detail config carries the copied body + provenance.
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+agentID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("get agent status=%d body=%v", status, body)
	}
	detail := body["data"].(map[string]any)
	cfgRaw, _ := json.Marshal(detail["config"])
	var cfg agents.Config
	if err := json.Unmarshal(cfgRaw, &cfg); err != nil {
		t.Fatalf("decode detail config: %v", err)
	}
	if cfg.Prompt != engBody || cfg.PersonaTemplateID != "leader-eng-pragmatic" {
		t.Fatalf("stored config prompt/provenance mismatch (len %d/%d, provenance=%q)", len(cfg.Prompt), len(engBody), cfg.PersonaTemplateID)
	}

	// Prompt preview: layered view + exact assembled text.
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+agentID+"/prompt-preview", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("preview status=%d body=%v", status, body)
	}
	preview := body["data"].(map[string]any)
	if preview["agentId"] != agentID || preview["role"] != "leader" || preview["promptVersion"] != agents.PromptVersion ||
		preview["personaSource"] != "custom" || preview["personaTemplateId"] != "leader-eng-pragmatic" || preview["skillMode"] != "native" {
		t.Fatalf("preview header = %v", preview)
	}
	layers := preview["layers"].([]any)
	if len(layers) != 5 {
		t.Fatalf("preview layers = %d, want 5", len(layers))
	}
	keys := []string{"commonPrompt", "rolePrompt", "persona", "skills", "hardRules"}
	for i, k := range keys {
		if layers[i].(map[string]any)["key"] != k {
			t.Fatalf("layer[%d] key = %v, want %s", i, layers[i].(map[string]any)["key"], k)
		}
	}
	personaLayer := layers[2].(map[string]any)
	if personaLayer["text"] != engBody || personaLayer["source"] != "custom" || personaLayer["templateId"] != "leader-eng-pragmatic" {
		t.Fatalf("persona preview layer = %v", personaLayer)
	}
	text := preview["text"].(string)
	for _, want := range []string{agents.CommonPrompt(), agents.LeaderPrompt(), engBody, agents.HardRules()} {
		if !strings.Contains(text, want) {
			t.Fatalf("preview text missing layer content %q", want[:min(len(want), 40)])
		}
	}
	// Missing agent preview → 404.
	if status, body = env.do(http.MethodGet, "/api/v1/agents/no-such-agent/prompt-preview", env.boss, nil); status != http.StatusNotFound {
		t.Fatalf("preview missing agent status=%d body=%v", status, body)
	}

	// "none" baseline over HTTP: no persona block, fixed layers only.
	status, body = env.do(http.MethodPost, "/api/v1/agents", env.boss, map[string]any{
		"name": "HTTP No Persona", "runtime": "dsh", "model": "m", "provider": "p", "personaTemplateId": "none",
	})
	if status != http.StatusOK {
		t.Fatalf("create none leader status=%d body=%v", status, body)
	}
	noneID := body["data"].(map[string]any)["agent"].(map[string]any)["id"].(string)
	status, body = env.do(http.MethodGet, "/api/v1/agents/"+noneID+"/prompt-preview", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("preview none status=%d body=%v", status, body)
	}
	np := body["data"].(map[string]any)
	if np["personaSource"] != "none" || np["personaTemplateId"] != "none" {
		t.Fatalf("none preview header = %v", np)
	}
	nl := np["layers"].([]any)[2].(map[string]any)
	if nl["included"] != false || nl["text"] != "" {
		t.Fatalf("none preview persona layer = %v", nl)
	}
	if ntext := np["text"].(string); strings.Contains(ntext, "角色人格（") {
		t.Fatalf("none preview text contains persona block:\n%s", ntext)
	}

	// /meta promptDefaults exposes the M9 fields (and not the retired role_*).
	status, body = env.do(http.MethodGet, "/api/v1/meta", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("meta status=%d body=%v", status, body)
	}
	pd := body["data"].(map[string]any)["promptDefaults"].(map[string]any)
	for _, key := range []string{"commonPrompt", "cosPrompt", "leaderPrompt", "niumaPrompt", "platformIntro", "collaborationWorkflow", "hardRules", "defaultCoSPersona", "defaultNiumaPersona", "defaultLeaderTemplateId", "promptVersion"} {
		if s, ok := pd[key].(string); !ok || s == "" {
			t.Fatalf("promptDefaults[%q] missing/empty: %v", key, pd[key])
		}
	}
	for _, old := range []string{"roleLeader", "roleNiuma", "roleCoS"} {
		if _, has := pd[old]; has {
			t.Fatalf("promptDefaults still has retired field %q", old)
		}
	}
}
