package app

import (
	"context"
	"strings"
	"unicode/utf8"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/id"
)

// M9 persona templates (schema v9): builtin templates are seeded from
// agents.PersonaSeeds() and read-only; custom templates are created/edited/
// deleted by the boss. Templates are copied into an agent's config.prompt at
// creation time (copy-on-create); personaTemplateId is provenance only and a
// later template edit never rewrites existing agents.

const (
	personaTemplateCustomSortOrder = 100
	personaTemplateNameMaxRunes    = 120
	personaTemplateDescMaxRunes    = 500
	personaTemplateBodyMaxBytes    = 20000
)

// PersonaTemplateCreateInput is POST /api/v1/persona-templates.
type PersonaTemplateCreateInput struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Body        string `json:"body"`
	Role        string `json:"role,omitempty"`
}

// PersonaTemplatePatchInput is PATCH /api/v1/persona-templates/{id}.
type PersonaTemplatePatchInput struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Body        *string `json:"body,omitempty"`
	Enabled     *bool   `json:"enabled,omitempty"`
	SortOrder   *int    `json:"sortOrder,omitempty"`
}

func validPersonaRole(role string) bool {
	switch role {
	case shared.RoleLeader, shared.RoleSecretary, shared.RoleNiuma:
		return true
	}
	return false
}

func validatePersonaTemplateFields(name, description, body string) (string, string, string, *shared.Error) {
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	body = strings.TrimSpace(body)
	if name == "" {
		return "", "", "", shared.BadArg("persona template name is required")
	}
	if utf8.RuneCountInString(name) > personaTemplateNameMaxRunes {
		return "", "", "", shared.BadArg("persona template name is too long")
	}
	if utf8.RuneCountInString(description) > personaTemplateDescMaxRunes {
		return "", "", "", shared.BadArg("persona template description is too long")
	}
	if body == "" {
		return "", "", "", shared.BadArg("persona template body is required")
	}
	if len(body) > personaTemplateBodyMaxBytes {
		return "", "", "", shared.BadArg("persona template body is too large")
	}
	return name, description, body, nil
}

// ListPersonaTemplates lists persona templates (boss view). role="" returns
// all roles; includeDisabled=false returns enabled rows only.
func (a *App) ListPersonaTemplates(ctx context.Context, role string, includeDisabled bool) ([]shared.PersonaTemplate, error) {
	role = strings.ToLower(strings.TrimSpace(role))
	if role != "" && !validPersonaRole(role) {
		return nil, shared.BadArg("invalid persona template role (want leader|secretary|niuma)")
	}
	rows, err := a.store.ListPersonaTemplates(ctx, role, includeDisabled)
	if err != nil {
		return nil, internal(err)
	}
	if rows == nil {
		rows = []shared.PersonaTemplate{}
	}
	return rows, nil
}

// GetPersonaTemplate returns one template or NOT_FOUND.
func (a *App) GetPersonaTemplate(ctx context.Context, id string) (shared.PersonaTemplate, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return shared.PersonaTemplate{}, shared.BadArg("persona template id is required")
	}
	t, found, err := a.store.GetPersonaTemplate(ctx, id)
	if err != nil {
		return shared.PersonaTemplate{}, internal(err)
	}
	if !found {
		return shared.PersonaTemplate{}, shared.NotFound("persona template not found: " + id)
	}
	return t, nil
}

// CreatePersonaTemplateBy creates a custom persona template (boss only).
func (a *App) CreatePersonaTemplateBy(ctx context.Context, in PersonaTemplateCreateInput) (shared.PersonaTemplate, error) {
	name, description, body, verr := validatePersonaTemplateFields(in.Name, in.Description, in.Body)
	if verr != nil {
		return shared.PersonaTemplate{}, verr
	}
	role := strings.ToLower(strings.TrimSpace(in.Role))
	if role == "" {
		role = shared.RoleLeader
	}
	if !validPersonaRole(role) {
		return shared.PersonaTemplate{}, shared.BadArg("persona template role must be leader|secretary|niuma")
	}
	now := nowString()
	t := shared.PersonaTemplate{
		ID: id.New("pt"), Name: name, Description: description, Body: body, Role: role,
		Builtin: false, Enabled: true, SortOrder: personaTemplateCustomSortOrder,
		CreatedBy: shared.BossMemberID, CreatedByKind: "boss", CreatedAt: now, UpdatedAt: now,
	}
	if err := a.store.CreatePersonaTemplate(ctx, t); err != nil {
		return shared.PersonaTemplate{}, internal(err)
	}
	_ = a.store.InsertAudit(ctx, shared.BossMemberID, "persona_template.create", t.ID,
		jsonString(map[string]any{"name": t.Name, "role": t.Role, "enabled": t.Enabled, "builtin": false}), now)
	return t, nil
}

// UpdatePersonaTemplateBy edits a custom persona template. Builtin templates
// are read-only (403 FORBIDDEN). Role is immutable.
func (a *App) UpdatePersonaTemplateBy(ctx context.Context, id string, in PersonaTemplatePatchInput) (shared.PersonaTemplate, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return shared.PersonaTemplate{}, shared.BadArg("persona template id is required")
	}
	current, found, err := a.store.GetPersonaTemplate(ctx, id)
	if err != nil {
		return shared.PersonaTemplate{}, internal(err)
	}
	if !found {
		return shared.PersonaTemplate{}, shared.NotFound("persona template not found: " + id)
	}
	if current.Builtin {
		return shared.PersonaTemplate{}, shared.Forbidden("built-in persona template is read-only")
	}
	next := current
	if in.Name != nil {
		next.Name = *in.Name
	}
	if in.Description != nil {
		next.Description = *in.Description
	}
	if in.Body != nil {
		next.Body = *in.Body
	}
	name, description, body, verr := validatePersonaTemplateFields(next.Name, next.Description, next.Body)
	if verr != nil {
		return shared.PersonaTemplate{}, verr
	}
	next.Name, next.Description, next.Body = name, description, body
	if in.Enabled != nil {
		next.Enabled = *in.Enabled
	}
	if in.SortOrder != nil {
		if *in.SortOrder < 0 {
			return shared.PersonaTemplate{}, shared.BadArg("persona template sortOrder must be >= 0")
		}
		next.SortOrder = *in.SortOrder
	}
	now := nowString()
	next.UpdatedAt = now
	updated, uerr := a.store.UpdatePersonaTemplate(ctx, next)
	if uerr != nil {
		return shared.PersonaTemplate{}, internal(uerr)
	}
	if !updated {
		return shared.PersonaTemplate{}, shared.NotFound("persona template not found: " + id)
	}
	_ = a.store.InsertAudit(ctx, shared.BossMemberID, "persona_template.update", id,
		jsonString(map[string]any{"name": next.Name, "role": next.Role, "enabled": next.Enabled, "sortOrder": next.SortOrder}), now)
	return next, nil
}

// DeletePersonaTemplateBy deletes a custom persona template; builtin
// templates are read-only (403 FORBIDDEN). Agents that copied the template
// keep their own prompt and provenance untouched.
func (a *App) DeletePersonaTemplateBy(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return shared.BadArg("persona template id is required")
	}
	current, found, err := a.store.GetPersonaTemplate(ctx, id)
	if err != nil {
		return internal(err)
	}
	if !found {
		return shared.NotFound("persona template not found: " + id)
	}
	if current.Builtin {
		return shared.Forbidden("built-in persona template is read-only")
	}
	deleted, derr := a.store.DeletePersonaTemplate(ctx, id)
	if derr != nil {
		return internal(derr)
	}
	if !deleted {
		return shared.NotFound("persona template not found: " + id)
	}
	_ = a.store.InsertAudit(ctx, shared.BossMemberID, "persona_template.delete", id,
		jsonString(map[string]any{"name": current.Name, "role": current.Role}), nowString())
	return nil
}

// ----- creation / effective persona resolution -----

// leaderPersonaTemplateForCreation loads and validates a template for a new
// leader: it must exist, be enabled and have role=leader.
func (a *App) leaderPersonaTemplateForCreation(ctx context.Context, templateID string) (shared.PersonaTemplate, *shared.Error) {
	t, found, err := a.store.GetPersonaTemplate(ctx, templateID)
	if err != nil {
		return shared.PersonaTemplate{}, internal(err)
	}
	if !found {
		return shared.PersonaTemplate{}, shared.NotFound("persona template not found: " + templateID)
	}
	if !t.Enabled || t.Role != shared.RoleLeader {
		return shared.PersonaTemplate{}, shared.BadArg("persona template " + templateID + " is not an enabled leader template")
	}
	return t, nil
}

// applyLeaderCreationPersona resolves a new leader's persona into cfg before
// persistence, following the M9 copy-on-create rules:
//
//	prompt non-empty            → prompt wins; a non-"none" personaTemplateId is
//	                              validated and kept as provenance only
//	prompt empty + "none"       → explicit no-persona baseline (prompt empty)
//	prompt empty + template id  → validate template, copy its body into prompt
//	prompt empty + no template  → copy the default leader template body
func (a *App) applyLeaderCreationPersona(ctx context.Context, in shared.CreateAgentInput, cfg *agents.Config) *shared.Error {
	prompt := strings.TrimSpace(in.Prompt)
	tid := strings.TrimSpace(in.PersonaTemplateID)
	if prompt != "" {
		cfg.Prompt = prompt
		cfg.PersonaTemplateID = ""
		if tid != "" && tid != "none" {
			if _, verr := a.leaderPersonaTemplateForCreation(ctx, tid); verr != nil {
				return verr
			}
			cfg.PersonaTemplateID = tid
		}
		return nil
	}
	if tid == "none" {
		cfg.Prompt = ""
		cfg.PersonaTemplateID = "none"
		return nil
	}
	if tid != "" {
		t, verr := a.leaderPersonaTemplateForCreation(ctx, tid)
		if verr != nil {
			return verr
		}
		cfg.Prompt = strings.TrimSpace(t.Body)
		cfg.PersonaTemplateID = tid
		return nil
	}
	// No prompt and no template chosen: copy the default builtin leader persona.
	cfg.PersonaTemplateID = agents.DefaultLeaderTemplateID
	if t, found, err := a.store.GetPersonaTemplate(ctx, agents.DefaultLeaderTemplateID); err == nil && found && t.Enabled && t.Role == shared.RoleLeader {
		cfg.Prompt = strings.TrimSpace(t.Body)
	} else {
		cfg.Prompt = agents.DefaultLeaderPersona()
	}
	return nil
}

// fillEffectivePersona fills a resolved Effective with the persona that will
// actually be injected, without writing it back to the DB:
//
//	stored prompt non-empty            → custom
//	personaTemplateId == "none"        → none (explicit no-persona baseline)
//	leader + provenance template (enabled, role leader) → template body (source template)
//	otherwise                          → built-in default persona (leader/secretary/niuma)
func (a *App) fillEffectivePersona(ctx context.Context, eff *agents.Effective) {
	prompt := strings.TrimSpace(eff.Prompt)
	if prompt != "" {
		eff.Prompt = prompt
		eff.PersonaSource = "custom"
		return
	}
	prov := strings.TrimSpace(eff.PersonaTemplateID)
	if prov == "none" {
		eff.Prompt = ""
		eff.PersonaSource = "none"
		return
	}
	role := strings.TrimSpace(eff.Role)
	switch role {
	case shared.RoleLeader:
		explicit := prov != ""
		templateID := prov
		if templateID == "" {
			templateID = agents.DefaultLeaderTemplateID
		}
		if templateID != "" {
			t, found, err := a.store.GetPersonaTemplate(ctx, templateID)
			if err != nil {
				a.log.Warn("persona template lookup failed; using default leader persona", "templateId", templateID, "error", err)
			} else if found && t.Enabled && t.Role == shared.RoleLeader {
				eff.Prompt = strings.TrimSpace(t.Body)
				if explicit {
					eff.PersonaSource = "template"
				} else {
					eff.PersonaSource = "default"
				}
				return
			}
		}
		eff.Prompt = agents.DefaultLeaderPersona()
		eff.PersonaSource = "default"
	case shared.RoleSecretary:
		eff.Prompt = agents.DefaultSecretaryPersona()
		eff.PersonaSource = "default"
	case shared.RoleNiuma:
		eff.Prompt = agents.DefaultNiumaPersona()
		eff.PersonaSource = "default"
	default:
		eff.Prompt = ""
		eff.PersonaSource = "none"
	}
}
