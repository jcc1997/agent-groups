package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

// ----- M9: persona templates / layered prompt / preview / meta -----

func m9Seed(t *testing.T, id string) agents.PersonaSeed {
	t.Helper()
	for _, s := range agents.PersonaSeeds() {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("embedded persona seed %q not found", id)
	return agents.PersonaSeed{}
}

func m9AgentConfig(t *testing.T, env *appEnv, agentID string) agents.Config {
	t.Helper()
	detail, err := env.app.GetAgentDetail(context.Background(), agentID)
	if err != nil {
		t.Fatalf("GetAgentDetail(%s): %v", agentID, err)
	}
	cfg, derr := agents.Decode(detail.Config)
	if derr != nil {
		t.Fatalf("decode config(%s): %v", agentID, derr)
	}
	return cfg
}

func TestM9PersonaTemplatesCRUDAndBuiltinProtection(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()

	// Builtin seeds are seeded on Open (schema v9): 5 total, 3 leader.
	all, err := env.app.ListPersonaTemplates(ctx, "", false)
	if err != nil {
		t.Fatalf("list all: %v", err)
	}
	if len(all) != 5 {
		t.Fatalf("builtin templates = %d, want 5", len(all))
	}
	leaders, err := env.app.ListPersonaTemplates(ctx, "leader", false)
	if err != nil || len(leaders) != 3 {
		t.Fatalf("leader templates = %d err=%v, want 3", len(leaders), err)
	}
	wantOrder := []string{"leader-design-veteran", "leader-eng-pragmatic", "leader-product-delivery"}
	for i, w := range wantOrder {
		if leaders[i].ID != w || !leaders[i].Builtin || leaders[i].CreatedBy != "platform" || leaders[i].CreatedByKind != "platform" || !leaders[i].Enabled {
			t.Fatalf("leader template[%d] = %+v, want builtin %s", i, leaders[i], w)
		}
	}
	for _, role := range []string{"cos", "niuma"} {
		rows, lerr := env.app.ListPersonaTemplates(ctx, role, false)
		if lerr != nil || len(rows) != 1 || rows[0].Builtin != true {
			t.Fatalf("%s templates = %+v err=%v", role, rows, lerr)
		}
	}
	if _, err := env.app.ListPersonaTemplates(ctx, "boss", false); err == nil {
		t.Fatalf("invalid role accepted")
	}

	// Create custom template.
	created, err := env.app.CreatePersonaTemplateBy(ctx, PersonaTemplateCreateInput{
		Name: "  我的设计 Lead  ", Description: " 自定义人物 ", Body: "  CUSTOM-BODY-V1  ",
	})
	if err != nil {
		t.Fatalf("create template: %v", err)
	}
	if !strings.HasPrefix(created.ID, "pt_") || created.Name != "我的设计 Lead" || created.Description != "自定义人物" ||
		created.Body != "CUSTOM-BODY-V1" || created.Role != shared.RoleLeader || created.Builtin || !created.Enabled ||
		created.CreatedBy != shared.BossMemberID || created.CreatedByKind != "boss" || created.SortOrder != 100 ||
		created.CreatedAt == "" || created.UpdatedAt == "" {
		t.Fatalf("created template = %+v", created)
	}
	got, err := env.app.GetPersonaTemplate(ctx, created.ID)
	if err != nil || got.Body != "CUSTOM-BODY-V1" {
		t.Fatalf("get template = %+v err=%v", got, err)
	}
	// Custom sorts after builtins (sort 100).
	rows, _ := env.app.ListPersonaTemplates(ctx, "leader", false)
	if len(rows) != 4 || rows[3].ID != created.ID {
		t.Fatalf("leader list after custom = %+v", rows)
	}

	// PATCH custom: partial fields, enabled/sortOrder.
	name := " 改名后的 Lead "
	body := "CUSTOM-BODY-V2"
	enabled := false
	sortOrder := 5
	updated, err := env.app.UpdatePersonaTemplateBy(ctx, created.ID, PersonaTemplatePatchInput{
		Name: &name, Body: &body, Enabled: &enabled, SortOrder: &sortOrder,
	})
	if err != nil {
		t.Fatalf("patch custom: %v", err)
	}
	if updated.Name != "改名后的 Lead" || updated.Body != "CUSTOM-BODY-V2" || updated.Enabled || updated.SortOrder != 5 || updated.Description != "自定义人物" {
		t.Fatalf("patched template = %+v", updated)
	}
	if rows, _ := env.app.ListPersonaTemplates(ctx, "leader", false); len(rows) != 3 {
		t.Fatalf("disabled template still in default list: %d", len(rows))
	}
	if rows, _ := env.app.ListPersonaTemplates(ctx, "leader", true); len(rows) != 4 || rows[0].ID != created.ID {
		t.Fatalf("includeDisabled list = %+v", rows)
	}

	// Builtin read-only: PATCH/DELETE → 403 FORBIDDEN.
	if _, err := env.app.UpdatePersonaTemplateBy(ctx, "leader-design-veteran", PersonaTemplatePatchInput{Body: &body}); err == nil {
		t.Fatalf("builtin template PATCH succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeForbidden || shared.HTTPStatus(se.Code) != 403 {
		t.Fatalf("builtin PATCH error = %v, want FORBIDDEN/403", err)
	}
	if err := env.app.DeletePersonaTemplateBy(ctx, "leader-design-veteran"); err == nil {
		t.Fatalf("builtin template DELETE succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeForbidden || shared.HTTPStatus(se.Code) != 403 {
		t.Fatalf("builtin DELETE error = %v, want FORBIDDEN/403", err)
	}

	// Validation + not found.
	for _, in := range []PersonaTemplateCreateInput{
		{Name: "", Body: "b"}, {Name: "n", Body: "  "}, {Name: "n", Body: "b", Role: "boss"},
		{Name: strings.Repeat("x", 121), Body: "b"},
	} {
		if _, err := env.app.CreatePersonaTemplateBy(ctx, in); err == nil {
			t.Fatalf("invalid create %+v accepted", in)
		}
	}
	badPatch := "   "
	if _, err := env.app.UpdatePersonaTemplateBy(ctx, created.ID, PersonaTemplatePatchInput{Name: &badPatch}); err == nil {
		t.Fatalf("empty name patch accepted")
	}
	if _, err := env.app.UpdatePersonaTemplateBy(ctx, "pt_missing", PersonaTemplatePatchInput{Name: &name}); err == nil {
		t.Fatalf("missing template PATCH succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNotFound {
		t.Fatalf("missing PATCH error = %v", err)
	}

	// DELETE custom → gone; second delete → NOT_FOUND.
	if err := env.app.DeletePersonaTemplateBy(ctx, created.ID); err != nil {
		t.Fatalf("delete custom: %v", err)
	}
	if _, err := env.app.GetPersonaTemplate(ctx, created.ID); err == nil {
		t.Fatalf("deleted template still readable")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNotFound {
		t.Fatalf("deleted template get error = %v", err)
	}
	if err := env.app.DeletePersonaTemplateBy(ctx, created.ID); err == nil {
		t.Fatalf("second delete succeeded")
	}

	// Audit rows: actor=boss.
	for _, action := range []string{"persona_template.create", "persona_template.update", "persona_template.delete"} {
		var cnt int
		if err := env.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = ? AND target = ? AND actor_id = ?`, action, created.ID, shared.BossMemberID).Scan(&cnt); err != nil || cnt != 1 {
			t.Fatalf("audit %s count=%d err=%v", action, cnt, err)
		}
	}
}

func TestM9LeaderCreationPersonaCopyAndProvenance(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	engBody := m9Seed(t, "leader-eng-pragmatic").Body
	prodBody := m9Seed(t, "leader-product-delivery").Body

	t.Run("template selected copies body", func(t *testing.T) {
		res, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
			Name: "Tpl Eng Leader", Runtime: shared.RuntimeDSH, PersonaTemplateID: "leader-eng-pragmatic",
		})
		if err != nil {
			t.Fatalf("create leader from template: %v", err)
		}
		cfg := m9AgentConfig(t, env, res.Agent.ID)
		if cfg.Prompt != engBody || cfg.PersonaTemplateID != "leader-eng-pragmatic" {
			t.Fatalf("config prompt/provenance mismatch: promptLen=%d provenance=%q", len(cfg.Prompt), cfg.PersonaTemplateID)
		}
		ag, _, _ := env.store.GetAgent(ctx, res.Agent.ID)
		eff, _, _, serr := env.app.effectiveConfigFor(ctx, ag)
		if serr != nil {
			t.Fatalf("effectiveConfigFor: %v", serr)
		}
		if eff.Prompt != engBody || eff.PersonaSource != "custom" || eff.PersonaTemplateID != "leader-eng-pragmatic" {
			t.Fatalf("effective persona = source:%q provenance:%q promptLen=%d", eff.PersonaSource, eff.PersonaTemplateID, len(eff.Prompt))
		}
		spec, err := env.app.buildAgentSpec(ctx, ag)
		if err != nil {
			t.Fatalf("buildAgentSpec: %v", err)
		}
		if !strings.Contains(spec.SystemPrompt, engBody) || !strings.Contains(spec.SystemPrompt, agents.CommonPrompt()) || !strings.Contains(spec.SystemPrompt, agents.LeaderPrompt()) || !strings.HasSuffix(spec.SystemPrompt, agents.HardRules()) {
			t.Fatalf("SystemPrompt missing copied persona/role/fixed layers")
		}
		if strings.Contains(spec.SystemPrompt, m9Seed(t, "leader-design-veteran").Body) {
			t.Fatalf("non-selected default persona leaked into SystemPrompt")
		}
	})

	t.Run("explicit prompt wins over template; provenance kept", func(t *testing.T) {
		res, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
			Name: "Custom Prompt Leader", Runtime: shared.RuntimeDSH, Prompt: "HANDWRITTEN-PERSONA", PersonaTemplateID: "leader-product-delivery",
		})
		if err != nil {
			t.Fatalf("create leader prompt wins: %v", err)
		}
		cfg := m9AgentConfig(t, env, res.Agent.ID)
		if cfg.Prompt != "HANDWRITTEN-PERSONA" || cfg.PersonaTemplateID != "leader-product-delivery" {
			t.Fatalf("prompt-wins config = prompt:%q provenance:%q", cfg.Prompt, cfg.PersonaTemplateID)
		}
		if strings.Contains(cfg.Prompt, strings.Split(prodBody, "\n")[0]) {
			t.Fatalf("template body overwrote explicit prompt")
		}
	})

	t.Run("none = explicit no-persona baseline", func(t *testing.T) {
		res, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
			Name: "No Persona Leader", Runtime: shared.RuntimeDSH, PersonaTemplateID: "none",
		})
		if err != nil {
			t.Fatalf("create none leader: %v", err)
		}
		cfg := m9AgentConfig(t, env, res.Agent.ID)
		if cfg.Prompt != "" || cfg.PersonaTemplateID != "none" {
			t.Fatalf("none baseline config = prompt:%q provenance:%q", cfg.Prompt, cfg.PersonaTemplateID)
		}
		ag, _, _ := env.store.GetAgent(ctx, res.Agent.ID)
		eff, _, _, serr := env.app.effectiveConfigFor(ctx, ag)
		if serr != nil {
			t.Fatalf("effectiveConfigFor(none): %v", serr)
		}
		if eff.Prompt != "" || eff.PersonaSource != "none" {
			t.Fatalf("none effective = prompt:%q source:%q", eff.Prompt, eff.PersonaSource)
		}
		spec, err := env.app.buildAgentSpec(ctx, ag)
		if err != nil {
			t.Fatalf("buildAgentSpec(none): %v", err)
		}
		if strings.Contains(spec.SystemPrompt, "角色人格（") {
			t.Fatalf("none baseline must not inject a persona block:\n%s", spec.SystemPrompt)
		}
		if !strings.Contains(spec.SystemPrompt, agents.CommonPrompt()) || !strings.Contains(spec.SystemPrompt, agents.LeaderPrompt()) || !strings.HasSuffix(spec.SystemPrompt, agents.HardRules()) {
			t.Fatalf("none baseline missing fixed layers")
		}
		preview, perr := env.app.PromptPreview(ctx, res.Agent.ID)
		if perr != nil {
			t.Fatalf("preview(none): %v", perr)
		}
		if preview.PersonaSource != "none" || preview.PersonaTemplateID != "none" || preview.Layers[2].Included || preview.Layers[2].Text != "" {
			t.Fatalf("none preview persona = %+v", preview.Layers[2])
		}
	})

	t.Run("default template when neither prompt nor template", func(t *testing.T) {
		res, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Default Persona Leader", Runtime: shared.RuntimeDSH})
		if err != nil {
			t.Fatalf("create default leader: %v", err)
		}
		cfg := m9AgentConfig(t, env, res.Agent.ID)
		if cfg.Prompt != agents.DefaultLeaderPersona() || cfg.PersonaTemplateID != agents.DefaultLeaderTemplateID {
			t.Fatalf("default creation = provenance:%q promptIsDefault:%v", cfg.PersonaTemplateID, cfg.Prompt == agents.DefaultLeaderPersona())
		}
	})

	t.Run("invalid, disabled and wrong-role templates rejected", func(t *testing.T) {
		if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Bad Tpl", Runtime: shared.RuntimeDSH, PersonaTemplateID: "no-such-template"}); err == nil {
			t.Fatalf("unknown template accepted")
		} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNotFound {
			t.Fatalf("unknown template error = %v, want NOT_FOUND", err)
		}
		disabled, err := env.app.CreatePersonaTemplateBy(ctx, PersonaTemplateCreateInput{Name: "Disabled Tpl", Body: "DISABLED-BODY"})
		if err != nil {
			t.Fatalf("create disabled tpl: %v", err)
		}
		off := false
		if _, err := env.app.UpdatePersonaTemplateBy(ctx, disabled.ID, PersonaTemplatePatchInput{Enabled: &off}); err != nil {
			t.Fatalf("disable tpl: %v", err)
		}
		if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Disabled Tpl Leader", Runtime: shared.RuntimeDSH, PersonaTemplateID: disabled.ID}); err == nil {
			t.Fatalf("disabled template accepted")
		} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeBadArg {
			t.Fatalf("disabled template error = %v, want BAD_ARG", err)
		}
		secTpl, err := env.app.CreatePersonaTemplateBy(ctx, PersonaTemplateCreateInput{Name: "CoS Tpl", Body: "SEC-TPL", Role: shared.RoleCoS})
		if err != nil {
			t.Fatalf("create cos tpl: %v", err)
		}
		if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Wrong Role Leader", Runtime: shared.RuntimeDSH, PersonaTemplateID: secTpl.ID}); err == nil {
			t.Fatalf("cos-role template accepted for leader")
		} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeBadArg {
			t.Fatalf("wrong-role template error = %v, want BAD_ARG", err)
		}
	})
}

func TestM9TemplateUpdateDoesNotLinkExistingAgents(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	tpl, err := env.app.CreatePersonaTemplateBy(ctx, PersonaTemplateCreateInput{Name: "Living Template", Body: "TEMPLATE-V1"})
	if err != nil {
		t.Fatalf("create template: %v", err)
	}
	first, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "First Tpl Leader", Runtime: shared.RuntimeDSH, PersonaTemplateID: tpl.ID})
	if err != nil {
		t.Fatalf("create first leader: %v", err)
	}
	// Template edit (copy-on-create: existing agents keep their copied prompt).
	v2 := "TEMPLATE-V2"
	if _, err := env.app.UpdatePersonaTemplateBy(ctx, tpl.ID, PersonaTemplatePatchInput{Body: &v2}); err != nil {
		t.Fatalf("update template: %v", err)
	}
	cfg := m9AgentConfig(t, env, first.Agent.ID)
	if cfg.Prompt != "TEMPLATE-V1" {
		t.Fatalf("existing agent prompt changed by template update: %q", cfg.Prompt)
	}
	ag, _, _ := env.store.GetAgent(ctx, first.Agent.ID)
	eff, _, _, serr := env.app.effectiveConfigFor(ctx, ag)
	if serr != nil || eff.Prompt != "TEMPLATE-V1" {
		t.Fatalf("existing agent effective prompt changed: %q err=%v", eff.Prompt, serr)
	}
	second, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Second Tpl Leader", Runtime: shared.RuntimeDSH, PersonaTemplateID: tpl.ID})
	if err != nil {
		t.Fatalf("create second leader: %v", err)
	}
	if cfg2 := m9AgentConfig(t, env, second.Agent.ID); cfg2.Prompt != "TEMPLATE-V2" {
		t.Fatalf("new leader prompt = %q, want TEMPLATE-V2", cfg2.Prompt)
	}
	// Deleting the template keeps existing agents' prompts intact.
	if err := env.app.DeletePersonaTemplateBy(ctx, tpl.ID); err != nil {
		t.Fatalf("delete template: %v", err)
	}
	if cfg := m9AgentConfig(t, env, first.Agent.ID); cfg.Prompt != "TEMPLATE-V1" {
		t.Fatalf("deleting template changed existing agent prompt: %q", cfg.Prompt)
	}
	preview, perr := env.app.PromptPreview(ctx, first.Agent.ID)
	if perr != nil || preview.PersonaSource != "custom" || !strings.Contains(preview.Text, "TEMPLATE-V1") {
		t.Fatalf("existing agent preview after template delete = source:%q err=%v", preview.PersonaSource, perr)
	}
}

func TestM9EffectivePersonaFallbackAndNoneBaseline(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	res, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Fallback Leader", Runtime: shared.RuntimeDSH})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	id := res.Agent.ID
	patch := func(p string) {
		t.Helper()
		if _, err := env.app.UpdateAgentConfig(ctx, id, []byte(p)); err != nil {
			t.Fatalf("patch config %s: %v", p, err)
		}
	}
	effective := func() agents.Effective {
		t.Helper()
		ag, _, _ := env.store.GetAgent(ctx, id)
		eff, _, _, serr := env.app.effectiveConfigFor(ctx, ag)
		if serr != nil {
			t.Fatalf("effectiveConfigFor: %v", serr)
		}
		return eff
	}

	// Clear the stored prompt but keep provenance: falls back to that template.
	patch(`{"prompt":""}`)
	eff := effective()
	if eff.PersonaSource != "template" || eff.Prompt != agents.DefaultLeaderPersona() || eff.PersonaTemplateID != agents.DefaultLeaderTemplateID {
		t.Fatalf("provenance fallback = source:%q templateId:%q", eff.PersonaSource, eff.PersonaTemplateID)
	}
	// Clear prompt and provenance: falls back to the built-in default persona.
	patch(`{"prompt":"","personaTemplateId":""}`)
	eff = effective()
	if eff.PersonaSource != "default" || eff.Prompt != agents.DefaultLeaderPersona() {
		t.Fatalf("default leader fallback = source:%q", eff.PersonaSource)
	}
	// Explicit none: no persona even though fixed layers stay.
	patch(`{"prompt":"","personaTemplateId":"none"}`)
	eff = effective()
	if eff.PersonaSource != "none" || eff.Prompt != "" {
		t.Fatalf("none baseline = source:%q promptLen:%d", eff.PersonaSource, len(eff.Prompt))
	}
	ag, _, _ := env.store.GetAgent(ctx, id)
	spec, err := env.app.buildAgentSpec(ctx, ag)
	if err != nil {
		t.Fatalf("buildAgentSpec(none): %v", err)
	}
	if strings.Contains(spec.SystemPrompt, "角色人格（") || !strings.Contains(spec.SystemPrompt, agents.CommonPrompt()) || !strings.Contains(spec.SystemPrompt, agents.LeaderPrompt()) {
		t.Fatalf("none SystemPrompt wrong:\n%s", spec.SystemPrompt)
	}
	// A custom prompt wins again even when provenance is "none".
	patch(`{"prompt":"BACK-TO-CUSTOM"}`)
	eff = effective()
	if eff.PersonaSource != "custom" || eff.Prompt != "BACK-TO-CUSTOM" {
		t.Fatalf("custom after none = source:%q prompt:%q", eff.PersonaSource, eff.Prompt)
	}
	// Unknown provenance with empty prompt falls back to the default persona.
	patch(`{"prompt":"","personaTemplateId":"ghost-template"}`)
	eff = effective()
	if eff.PersonaSource != "default" || eff.Prompt != agents.DefaultLeaderPersona() {
		t.Fatalf("ghost provenance fallback = source:%q", eff.PersonaSource)
	}

	// Disabled custom template with empty prompt falls back to default too.
	tpl, err := env.app.CreatePersonaTemplateBy(ctx, PersonaTemplateCreateInput{Name: "Soon Disabled", Body: "SOON-DISABLED"})
	if err != nil {
		t.Fatalf("create tpl: %v", err)
	}
	res2, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Disabled Fallback Leader", Runtime: shared.RuntimeDSH, PersonaTemplateID: tpl.ID})
	if err != nil {
		t.Fatalf("create leader from tpl: %v", err)
	}
	off := false
	if _, err := env.app.UpdatePersonaTemplateBy(ctx, tpl.ID, PersonaTemplatePatchInput{Enabled: &off}); err != nil {
		t.Fatalf("disable tpl: %v", err)
	}
	if _, err := env.app.UpdateAgentConfig(ctx, res2.Agent.ID, []byte(`{"prompt":""}`)); err != nil {
		t.Fatalf("clear prompt for disabled fallback: %v", err)
	}
	ag2, _, _ := env.store.GetAgent(ctx, res2.Agent.ID)
	eff2, _, _, serr := env.app.effectiveConfigFor(ctx, ag2)
	if serr != nil || eff2.PersonaSource != "default" || eff2.Prompt != agents.DefaultLeaderPersona() {
		t.Fatalf("disabled template fallback = source:%q promptIsDefault:%v err=%v", eff2.PersonaSource, eff2.Prompt == agents.DefaultLeaderPersona(), serr)
	}
}

func TestM9CoSAndNiumaDefaults(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()

	// New cos with no prompt stores the default cos persona.
	sec, err := env.app.CreateCoS(ctx, CreateCoSInput{Runtime: shared.RuntimeDSH})
	if err != nil {
		t.Fatalf("create cos: %v", err)
	}
	cfg := m9AgentConfig(t, env, sec.Agent.ID)
	if cfg.Prompt != agents.DefaultCoSPersona() {
		t.Fatalf("cos default prompt not stored (len %d vs %d)", len(cfg.Prompt), len(agents.DefaultCoSPersona()))
	}
	// Clearing the stored prompt falls back to the default cos persona.
	if _, err := env.app.UpdateAgentConfig(ctx, sec.Agent.ID, []byte(`{"prompt":""}`)); err != nil {
		t.Fatalf("clear cos prompt: %v", err)
	}
	ag, _, _ := env.store.GetAgent(ctx, sec.Agent.ID)
	eff, _, _, serr := env.app.effectiveConfigFor(ctx, ag)
	if serr != nil || eff.Role != shared.RoleCoS || eff.Prompt != agents.DefaultCoSPersona() || eff.PersonaSource != "default" {
		t.Fatalf("cos fallback = role:%q source:%q err=%v", eff.Role, eff.PersonaSource, serr)
	}
	spec, err := env.app.buildAgentSpec(ctx, ag)
	if err != nil {
		t.Fatalf("buildAgentSpec(cos): %v", err)
	}
	if !strings.Contains(spec.SystemPrompt, agents.DefaultCoSPersona()) || !strings.Contains(spec.SystemPrompt, agents.CommonPrompt()) || !strings.Contains(spec.SystemPrompt, agents.CoSPrompt()) {
		t.Fatalf("cos SystemPrompt missing default persona/common/role prompt")
	}
	if strings.Contains(spec.SystemPrompt, agents.DefaultLeaderPersona()) || strings.Contains(spec.SystemPrompt, agents.DefaultNiumaPersona()) {
		t.Fatalf("cos SystemPrompt contains leader/niuma persona")
	}
	// Explicit none baseline for cos.
	if _, err := env.app.UpdateAgentConfig(ctx, sec.Agent.ID, []byte(`{"prompt":"","personaTemplateId":"none"}`)); err != nil {
		t.Fatalf("cos none patch: %v", err)
	}
	ag, _, _ = env.store.GetAgent(ctx, sec.Agent.ID)
	eff, _, _, serr = env.app.effectiveConfigFor(ctx, ag)
	if serr != nil || eff.PersonaSource != "none" || eff.Prompt != "" {
		t.Fatalf("cos none = source:%q prompt:%q err=%v", eff.PersonaSource, eff.Prompt, serr)
	}

	// Niuma: empty prompt → default niuma persona (not leader prompt).
	leaderRes, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{Name: "Niuma Default Leader", Runtime: shared.RuntimeDSH, Prompt: "LEADER-ONLY-PERSONA"})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	niumaID, _, _ := env.spawnWorker(leaderRes.Agent.ID, map[string]any{"name": "Niuma Default"})
	ncfg := m9AgentConfig(t, env, niumaID)
	if ncfg.Prompt != "" {
		t.Fatalf("niuma empty prompt should stay stored empty, got %q", ncfg.Prompt)
	}
	nag, _, _ := env.store.GetAgent(ctx, niumaID)
	neff, _, _, nserr := env.app.effectiveConfigFor(ctx, nag)
	if nserr != nil || neff.Prompt != agents.DefaultNiumaPersona() || neff.PersonaSource != "default" {
		t.Fatalf("niuma default fallback = source:%q promptIsDefault:%v err=%v", neff.PersonaSource, neff.Prompt == agents.DefaultNiumaPersona(), nserr)
	}
	nspec, err := env.app.buildAgentSpec(ctx, nag)
	if err != nil {
		t.Fatalf("buildAgentSpec(niuma): %v", err)
	}
	if strings.Contains(nspec.SystemPrompt, "LEADER-ONLY-PERSONA") || strings.Contains(nspec.SystemPrompt, agents.DefaultLeaderPersona()) {
		t.Fatalf("niuma prompt leaked leader persona")
	}
	if !strings.Contains(nspec.SystemPrompt, agents.DefaultNiumaPersona()) || !strings.Contains(nspec.SystemPrompt, agents.CommonPrompt()) || !strings.Contains(nspec.SystemPrompt, agents.NiumaPrompt()) {
		t.Fatalf("niuma SystemPrompt missing default persona/common/role prompt")
	}
	// Explicit none for niuma.
	if _, err := env.app.UpdateAgentConfig(ctx, niumaID, []byte(`{"prompt":"","personaTemplateId":"none"}`)); err != nil {
		t.Fatalf("niuma none patch: %v", err)
	}
	nag, _, _ = env.store.GetAgent(ctx, niumaID)
	neff, _, _, nserr = env.app.effectiveConfigFor(ctx, nag)
	if nserr != nil || neff.PersonaSource != "none" || neff.Prompt != "" {
		t.Fatalf("niuma none = source:%q prompt:%q err=%v", neff.PersonaSource, neff.Prompt, nserr)
	}
}

func TestM9PromptPreviewLayersAndMeta(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()

	// Prompt-mode runtime (non-DSH): skills are folded after persona.
	leader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "Preview Prompt Leader", Runtime: shared.RuntimeFake, Prompt: "PREVIEW-PERSONA", Skills: []string{"chat-requirements"},
	})
	if err != nil {
		t.Fatalf("create leader: %v", err)
	}
	preview, err := env.app.PromptPreview(ctx, leader.Agent.ID)
	if err != nil {
		t.Fatalf("PromptPreview: %v", err)
	}
	ag, _, _ := env.store.GetAgent(ctx, leader.Agent.ID)
	spec, err := env.app.buildAgentSpec(ctx, ag)
	if err != nil {
		t.Fatalf("buildAgentSpec: %v", err)
	}
	if preview.Text != spec.SystemPrompt {
		t.Fatalf("preview.Text differs from buildAgentSpec.SystemPrompt")
	}
	if preview.AgentID != leader.Agent.ID || preview.Role != shared.RoleLeader || preview.PromptVersion != agents.PromptVersion ||
		preview.PersonaSource != "custom" || preview.PersonaTemplateID != "" || preview.SkillMode != "prompt" {
		t.Fatalf("preview header = %+v", preview)
	}
	if len(preview.SkillIDs) != 1 || preview.SkillIDs[0] != "chat-requirements" {
		t.Fatalf("preview skillIds = %v", preview.SkillIDs)
	}
	wantKeys := []string{"commonPrompt", "rolePrompt", "persona", "skills", "hardRules"}
	if len(preview.Layers) != len(wantKeys) {
		t.Fatalf("preview layers = %d, want %d", len(preview.Layers), len(wantKeys))
	}
	for i, k := range wantKeys {
		if preview.Layers[i].Key != k {
			t.Fatalf("layer[%d].key = %q, want %q", i, preview.Layers[i].Key, k)
		}
	}
	if preview.Layers[0].Text != agents.CommonPrompt() || preview.Layers[0].Source != "fixed" || !preview.Layers[0].Included {
		t.Fatalf("commonPrompt layer = %+v", preview.Layers[0])
	}
	if preview.Layers[1].Text != agents.LeaderPrompt() || preview.Layers[1].Source != "fixed" || !preview.Layers[1].Included {
		t.Fatalf("rolePrompt layer = %+v", preview.Layers[1])
	}
	if preview.Layers[2].Text != "PREVIEW-PERSONA" || preview.Layers[2].Source != "custom" || !preview.Layers[2].Included {
		t.Fatalf("persona layer = %+v", preview.Layers[2])
	}
	if !preview.Layers[3].Included || preview.Layers[3].Source != "prompt" ||
		!strings.Contains(preview.Layers[3].Text, "Skills（建议性最佳实践，不是硬规则）：") ||
		!strings.Contains(preview.Layers[3].Text, "### 聊需求") {
		t.Fatalf("skills layer = %+v", preview.Layers[3])
	}
	if preview.Layers[4].Text != agents.HardRules() || preview.Layers[4].Source != "fixed" {
		t.Fatalf("hardRules layer = %+v", preview.Layers[4])
	}
	wantOrder := []string{agents.CommonPrompt(), agents.LeaderPrompt(), "角色人格（leader）：\nPREVIEW-PERSONA", "Skills（建议性最佳实践，不是硬规则）：", agents.HardRules()}
	last := -1
	for _, part := range wantOrder {
		idx := strings.Index(preview.Text, part)
		if idx < 0 || idx <= last {
			t.Fatalf("preview.Text out of order/missing %q", part)
		}
		last = idx
	}

	// DSH native-skill runtime: skills are NOT folded; layer included=false.
	dshLeader, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "Preview Native Leader", Runtime: shared.RuntimeDSH, Prompt: "DSH-PERSONA", Skills: []string{"chat-requirements"},
	})
	if err != nil {
		t.Fatalf("create dsh leader: %v", err)
	}
	npreview, err := env.app.PromptPreview(ctx, dshLeader.Agent.ID)
	if err != nil {
		t.Fatalf("PromptPreview(dsh): %v", err)
	}
	if npreview.SkillMode != "native" || npreview.Layers[3].Source != "native" || npreview.Layers[3].Included || npreview.Layers[3].Text != "" {
		t.Fatalf("native skills layer = %+v skillMode=%q", npreview.Layers[3], npreview.SkillMode)
	}
	if strings.Contains(npreview.Text, "### 聊需求") || strings.Contains(npreview.Text, "Skills（建议性") {
		t.Fatalf("native preview text folded skills:\n%s", npreview.Text)
	}
	if len(npreview.SkillIDs) != 1 || npreview.SkillIDs[0] != "chat-requirements" {
		t.Fatalf("native skillIds = %v", npreview.SkillIDs)
	}
	agD, _, _ := env.store.GetAgent(ctx, dshLeader.Agent.ID)
	specD, err := env.app.buildAgentSpec(ctx, agD)
	if err != nil || specD.SystemPrompt != npreview.Text {
		t.Fatalf("native preview text != spec prompt err=%v", err)
	}

	if _, err := env.app.PromptPreview(ctx, "no-such-agent"); err == nil {
		t.Fatalf("preview missing agent succeeded")
	} else if se, ok := shared.AsError(err); !ok || se.Code != shared.CodeNotFound {
		t.Fatalf("preview missing agent error = %v", err)
	}

	// /meta promptDefaults exposes the new 7 fields and none of the retired role keys.
	meta, err := env.app.Meta(ctx)
	if err != nil {
		t.Fatalf("Meta: %v", err)
	}
	if meta.PromptDefaults == nil {
		t.Fatalf("Meta.PromptDefaults nil")
	}
	pd := meta.PromptDefaults
	if pd.CommonPrompt != agents.CommonPrompt() || pd.CoSPrompt != agents.CoSPrompt() || pd.LeaderPrompt != agents.LeaderPrompt() || pd.NiumaPrompt != agents.NiumaPrompt() ||
		pd.PlatformIntro != agents.CommonPrompt() || pd.CollaborationWorkflow != agents.CommonPrompt() ||
		pd.HardRules != agents.HardRules() || pd.DefaultCoSPersona != agents.DefaultCoSPersona() ||
		pd.DefaultNiumaPersona != agents.DefaultNiumaPersona() || pd.DefaultLeaderTemplateID != agents.DefaultLeaderTemplateID ||
		pd.PromptVersion != agents.PromptVersion || pd.PromptVersion == "" {
		t.Fatalf("Meta.PromptDefaults mismatch: %+v", pd)
	}
	raw, _ := json.Marshal(pd)
	var obj map[string]any
	_ = json.Unmarshal(raw, &obj)
	for _, old := range []string{"roleLeader", "roleNiuma", "roleCoS"} {
		if _, has := obj[old]; has {
			t.Fatalf("PromptDefaults still exposes retired %q: %s", old, raw)
		}
	}
	for _, key := range []string{"commonPrompt", "cosPrompt", "leaderPrompt", "niumaPrompt", "platformIntro", "collaborationWorkflow", "hardRules", "defaultCoSPersona", "defaultNiumaPersona", "defaultLeaderTemplateId", "promptVersion"} {
		if _, has := obj[key]; !has {
			t.Fatalf("PromptDefaults missing %q: %s", key, raw)
		}
	}
}
