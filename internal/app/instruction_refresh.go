package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

// Next-turn instruction refresh (8-T3): effective instructions/skills are not
// hot reloaded by Stop→Start. Instead every real delivery carries the latest
// effective instructions once when the agent's delivered version is stale; a
// successful send records the version. The text is the full prompt-mode
// instruction composition (fixed common/role prompts + persona + all resolved
// skills' full bodies + hard rules) plus a stable skill metadata list so name
// and description changes are visible even in native skill mode. The digest is
// the sha256 fingerprint of that text (everything that affects effective
// instructions; pure runtime/model changes are deliberately not part of it).
type instructionRefresh struct {
	Text   string
	Digest string
}

// The markers distinguish the appended refresh block so persisted notice
// snapshots can strip a stale block before recomputing the current version.
const instructionRefreshMarker = "===== 平台指令刷新（version="
const instructionRefreshStart = "\n\n" + instructionRefreshMarker

// instructionRefreshTextFor builds the exact effective instruction text
// injected by a refresh for eff. It always uses prompt-mode skill folding so
// native skill runtimes also receive full skill bodies, then appends stable
// skill metadata (id/name/description) so description/name-only changes alter
// both text and digest.
func instructionRefreshTextFor(eff agents.Effective) string {
	base := agents.FinalInstructionsFor(eff, agents.SkillModePrompt)
	if len(eff.Skills) == 0 {
		return base
	}
	var b strings.Builder
	b.WriteString(base)
	b.WriteString("\n\n技能元数据（最新有效 skill）：")
	for _, sk := range eff.Skills {
		b.WriteString("\n- id: ")
		b.WriteString(sk.ID)
		b.WriteString("\n  name: ")
		b.WriteString(sk.Title)
		b.WriteString("\n  description: ")
		b.WriteString(sk.Description)
	}
	return b.String()
}

// instructionRefreshOf computes the refresh text and its sha256 digest for one
// resolved effective config. Stable across calls for identical inputs.
func instructionRefreshOf(eff agents.Effective) instructionRefresh {
	text := instructionRefreshTextFor(eff)
	sum := sha256.Sum256([]byte(text))
	return instructionRefresh{Text: text, Digest: hex.EncodeToString(sum[:])}
}

// renderInstructionRefreshBlock renders the refresh block appended to a
// delivery. It is role-neutral and must never contain Boss markers (the
// Leader/Niuma refresh text comes from their role-scoped effective config).
func renderInstructionRefreshBlock(r instructionRefresh) string {
	if r.Digest == "" || strings.TrimSpace(r.Text) == "" {
		return ""
	}
	return instructionRefreshMarker + r.Digest + "）=====\n" +
		"以下是本轮最新的有效指令与 skills（含完整正文与说明）。从本轮起以此为准；如与之前的 system prompt 或 skill 内容冲突，以本段为准。本段仅用于更新你的工作依据，不要因为本段单独回复，也不要因此额外发送消息或调用 room_say。\n\n" +
		r.Text
}

// appendInstructionRefresh appends the refresh block to base after stripping
// any previous refresh block (so persisted notice snapshots recompute cleanly).
func appendInstructionRefresh(base string, r instructionRefresh) string {
	block := renderInstructionRefreshBlock(r)
	if block == "" {
		return base
	}
	base = stripInstructionRefresh(base)
	if strings.TrimSpace(base) == "" {
		return block
	}
	return base + "\n\n" + block
}

// stripInstructionRefresh removes a previously appended refresh block and its
// separator, returning the original delivery text.
func stripInstructionRefresh(text string) string {
	if i := strings.LastIndex(text, instructionRefreshStart); i >= 0 {
		return text[:i]
	}
	if strings.HasPrefix(text, instructionRefreshMarker) {
		return ""
	}
	return text
}

// ----- App-side delivered instruction version table (in-memory) -----

// deliveredInstructionVersion returns the version last recorded as sent to
// agentID in this process ("" = none / after Hub restart).
func (a *App) deliveredInstructionVersion(agentID string) string {
	a.instructionVersionMu.Lock()
	defer a.instructionVersionMu.Unlock()
	if a.instructionVersions == nil {
		return ""
	}
	return a.instructionVersions[agentID]
}

// instructionVersionRecorded reports whether digest is already the recorded
// delivered version for agentID.
func (a *App) instructionVersionRecorded(agentID, digest string) bool {
	if agentID == "" || digest == "" {
		return false
	}
	return a.deliveredInstructionVersion(agentID) == digest
}

// recordDeliveredInstructionVersion records digest as sent to agentID after a
// successful runtime send (or a successful Start whose Spawn injected the
// matching instructions). Empty digests/failures never record.
func (a *App) recordDeliveredInstructionVersion(agentID, digest string) {
	if agentID == "" || digest == "" {
		return
	}
	a.instructionVersionMu.Lock()
	if a.instructionVersions == nil {
		a.instructionVersions = map[string]string{}
	}
	a.instructionVersions[agentID] = digest
	a.instructionVersionMu.Unlock()
}

// instructionRefreshForAgent resolves the current refresh text/digest for one
// agent (role defaults, inheritance, persona and hydrated enabled skills).
func (a *App) instructionRefreshForAgent(ctx context.Context, agent shared.Agent) (instructionRefresh, error) {
	eff, _, _, derr := a.effectiveConfigFor(ctx, agent)
	if derr != nil {
		return instructionRefresh{}, derr
	}
	return instructionRefreshOf(eff), nil
}

// prepareInstructionDelivery decides the text actually sent for one delivery
// and returns the version to record after send success ("" when unknown).
// stripExisting removes a previously persisted refresh block from base (used
// for replay of snapshot-backed system/notice rows).
func (a *App) prepareInstructionDelivery(ctx context.Context, agentID, base string, stripExisting bool) (string, string) {
	if stripExisting {
		base = stripInstructionRefresh(base)
	}
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil || !found {
		if err != nil {
			a.log.Warn("instruction refresh: read agent failed", "agentId", agentID, "error", err)
		}
		return base, ""
	}
	refresh, rerr := a.instructionRefreshForAgent(ctx, agent)
	if rerr != nil {
		a.log.Warn("instruction refresh: resolve effective config failed", "agentId", agentID, "error", rerr)
		return base, ""
	}
	if refresh.Digest == "" {
		return base, ""
	}
	if a.instructionVersionRecorded(agentID, refresh.Digest) {
		return base, refresh.Digest
	}
	return appendInstructionRefresh(base, refresh), refresh.Digest
}
