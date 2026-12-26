package app

import (
	"context"
	"strings"

	"agent-groups/internal/domain/agents"
)

// M9 prompt preview: read-only view of the layered system prompt an agent would
// receive on its next runtime spawn, with each layer's text and source. Text is
// produced by the exact same assembly as buildAgentSpec (AG_AGENT_SYSTEM_PROMPT).

// PromptPreviewLayer is one ordered prompt layer.
type PromptPreviewLayer struct {
	Key        string `json:"key"`
	Title      string `json:"title"`
	Source     string `json:"source"`
	TemplateID string `json:"templateId,omitempty"`
	Included   bool   `json:"included"`
	Text       string `json:"text"`
}

// PromptPreview is GET /api/v1/agents/{id}/prompt-preview.
type PromptPreview struct {
	AgentID           string               `json:"agentId"`
	Role              string               `json:"role"`
	PromptVersion     string               `json:"promptVersion"`
	CommonPrompt      string               `json:"commonPrompt"`
	RolePrompt        string               `json:"rolePrompt"`
	PersonaSource     string               `json:"personaSource"`
	PersonaTemplateID string               `json:"personaTemplateId"`
	SkillMode         string               `json:"skillMode"`
	SkillIDs          []string             `json:"skillIds"`
	Layers            []PromptPreviewLayer `json:"layers"`
	Text              string               `json:"text"`
}

// PromptPreview resolves the effective config and composes the preview layers
// for agentID. Nothing is written back to the DB.
func (a *App) PromptPreview(ctx context.Context, agentID string) (PromptPreview, error) {
	agent, found, err := a.store.GetAgent(ctx, strings.TrimSpace(agentID))
	if err != nil {
		return PromptPreview{}, internal(err)
	}
	if !found {
		return PromptPreview{}, mapNotFound("agent not found")
	}
	eff, _, _, derr := a.effectiveConfigFor(ctx, agent)
	if derr != nil {
		return PromptPreview{}, derr
	}
	mode := effectiveSkillMode(eff, agent)
	sections := agents.ComposePrompt(eff, mode)

	personaSource := eff.PersonaSource
	if personaSource == "" {
		personaSource = "none"
	}
	templateID := strings.TrimSpace(eff.PersonaTemplateID)
	skillIDs := make([]string, 0, len(eff.Skills))
	for _, sk := range eff.Skills {
		skillIDs = append(skillIDs, sk.ID)
	}

	layers := []PromptPreviewLayer{
		{Key: "commonPrompt", Title: "共同提示词", Source: "fixed", Included: true, Text: sections.CommonPrompt},
		{Key: "rolePrompt", Title: "角色提示词", Source: "fixed", Included: sections.RolePrompt != "", Text: sections.RolePrompt},
		{Key: "persona", Title: "角色人格", Source: personaSource, TemplateID: templateID, Included: sections.Persona != "", Text: sections.Persona},
		{Key: "skills", Title: "Skills", Source: string(mode), Included: sections.Skills != "", Text: sections.Skills},
		{Key: "hardRules", Title: "硬规则", Source: "fixed", Included: true, Text: sections.HardRules},
	}
	return PromptPreview{
		AgentID:           agent.ID,
		Role:              agent.Role,
		PromptVersion:     agents.PromptVersion,
		CommonPrompt:      sections.CommonPrompt,
		RolePrompt:        sections.RolePrompt,
		PersonaSource:     personaSource,
		PersonaTemplateID: templateID,
		SkillMode:         string(mode),
		SkillIDs:          skillIDs,
		Layers:            layers,
		Text:              sections.Text,
	}, nil
}
