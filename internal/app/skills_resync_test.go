package app

import (
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/sqlite"
)

// Platform skills resync regressions (req_20261219T103151_7a7e3538).

func resyncAuditCounts(t *testing.T, e *m7Env) map[string]int {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(e.dir, "hub.db"))
	if err != nil {
		t.Fatalf("open audit db: %v", err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.Query(`SELECT action, count(*) FROM audit_log GROUP BY action`)
	if err != nil {
		t.Fatalf("audit counts: %v", err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]int{}
	for rows.Next() {
		var action string
		var n int
		if err := rows.Scan(&action, &n); err != nil {
			t.Fatalf("scan audit count: %v", err)
		}
		out[action] = n
	}
	return out
}

func resyncIDs(t *testing.T, out map[string]any, field string) []string {
	t.Helper()
	raw, ok := out[field].([]any)
	if !ok {
		t.Fatalf("result field %q = %#v, want a list", field, out[field])
	}
	ids := make([]string, 0, len(raw))
	for _, v := range raw {
		ids = append(ids, v.(string))
	}
	return ids
}

func hasID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

// driftPlatformSkill changes one live platform skill body without publishing.
func driftPlatformSkill(t *testing.T, e *m7Env, id, body string) {
	t.Helper()
	sk, found, err := e.store.GetSkill(e.ctx, id)
	if err != nil || !found {
		t.Fatalf("get skill %s: found=%v err=%v", id, found, err)
	}
	if err := e.store.UpdateSkill(e.ctx, id, sk.Name, sk.Description, body, sk.DefaultSelected, sk.Enabled, sk.PlatformOverridden, nowString()); err != nil {
		t.Fatalf("drift skill %s: %v", id, err)
	}
}

func TestPlatformSkillsResyncUpdatesDriftAndAudits(t *testing.T) {
	e := newM7Env(t)
	secID, _ := e.seedCoS()
	driftPlatformSkill(t, e, "talk-to-leaders", "drifted body")

	out, toolErr := e.callTool(secID, "platform_skills_resync", map[string]any{})
	if toolErr != nil {
		t.Fatalf("platform_skills_resync: %v", toolErr)
	}
	if got := out["checked"].(float64); got != float64(len(agents.BuiltinSkills)) {
		t.Fatalf("checked = %v, want %d", got, len(agents.BuiltinSkills))
	}
	if updated := resyncIDs(t, out, "updated"); len(updated) != 1 || updated[0] != "talk-to-leaders" {
		t.Fatalf("updated = %v, want [talk-to-leaders]", updated)
	}
	if unchanged := resyncIDs(t, out, "unchanged"); len(unchanged) != len(agents.BuiltinSkills)-1 {
		t.Fatalf("unchanged = %v, want the other %d skills", unchanged, len(agents.BuiltinSkills)-1)
	}

	_, canonical := agents.SkillContent("talk-to-leaders")
	live, _, _ := e.store.GetSkill(e.ctx, "talk-to-leaders")
	if live.Body != canonical {
		t.Fatalf("live body not resynced: %d bytes, want canonical %d", len(live.Body), len(canonical))
	}
	counts := resyncAuditCounts(t, e)
	if counts["skill.update"] != 1 || counts["skill.publish"] != 1 || counts["skill.resync"] != 1 {
		t.Fatalf("audit counts = %v, want one skill.update/publish/resync", counts)
	}

	// Idempotent: a second run finds no drift and writes nothing.
	out2, toolErr := e.callTool(secID, "platform_skills_resync", map[string]any{})
	if toolErr != nil {
		t.Fatalf("second platform_skills_resync: %v", toolErr)
	}
	if updated := resyncIDs(t, out2, "updated"); len(updated) != 0 {
		t.Fatalf("second run updated = %v, want none", updated)
	}
	if again := resyncAuditCounts(t, e); again["skill.publish"] != 1 || again["skill.resync"] != 1 {
		t.Fatalf("idempotent rerun wrote audits: %v", again)
	}
}

func TestPlatformSkillsResyncNoDriftWritesNothing(t *testing.T) {
	e := newM7Env(t)
	secID, _ := e.seedCoS()
	before, err := e.store.ListSkills(e.ctx, "", true)
	if err != nil {
		t.Fatalf("list skills: %v", err)
	}
	auditBefore := resyncAuditCounts(t, e)

	out, toolErr := e.callTool(secID, "platform_skills_resync", map[string]any{})
	if toolErr != nil {
		t.Fatalf("platform_skills_resync: %v", toolErr)
	}
	if updated := resyncIDs(t, out, "updated"); len(updated) != 0 {
		t.Fatalf("updated = %v, want none", updated)
	}
	after, _ := e.store.ListSkills(e.ctx, "", true)
	if len(after) != len(before) {
		t.Fatalf("skill count changed: %d -> %d", len(before), len(after))
	}
	for i := range before {
		if before[i].UpdatedAt != after[i].UpdatedAt {
			t.Fatalf("skill %s rewritten on a no-drift run", before[i].ID)
		}
	}
	auditAfter := resyncAuditCounts(t, e)
	if len(auditAfter) != len(auditBefore) {
		t.Fatalf("no-drift run wrote audit: before=%v after=%v", auditBefore, auditAfter)
	}
}

func TestPlatformSkillsResyncDryRunWritesNothing(t *testing.T) {
	e := newM7Env(t)
	secID, _ := e.seedCoS()
	driftPlatformSkill(t, e, "lead-niuma", "dry-run drift")
	auditBefore := resyncAuditCounts(t, e)

	out, toolErr := e.callTool(secID, "platform_skills_resync", map[string]any{"dryRun": true})
	if toolErr != nil {
		t.Fatalf("dry-run resync: %v", toolErr)
	}
	if updated := resyncIDs(t, out, "updated"); len(updated) != 1 || updated[0] != "lead-niuma" {
		t.Fatalf("dry-run updated = %v, want [lead-niuma]", updated)
	}
	live, _, _ := e.store.GetSkill(e.ctx, "lead-niuma")
	if live.Body != "dry-run drift" {
		t.Fatalf("dry run wrote the body: %q", live.Body)
	}
	if after := resyncAuditCounts(t, e); len(after) != len(auditBefore) {
		t.Fatalf("dry run wrote audit: before=%v after=%v", auditBefore, after)
	}
}

func TestPlatformSkillsResyncPermission(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Resync Leader")
	driftPlatformSkill(t, e, "chat-requirements", "leader must not resync")
	auditBefore := resyncAuditCounts(t, e)

	_, toolErr := e.callTool(leaderID, "platform_skills_resync", map[string]any{})
	if toolErr == nil || toolErr.Code != shared.CodeToolForbidden {
		t.Fatalf("leader resync = %v, want TOOL_FORBIDDEN", toolErr)
	}
	if live, _, _ := e.store.GetSkill(e.ctx, "chat-requirements"); live.Body != "leader must not resync" {
		t.Fatalf("forbidden call changed the skill body")
	}
	if after := resyncAuditCounts(t, e); len(after) != len(auditBefore) {
		t.Fatalf("forbidden call wrote audit: before=%v after=%v", auditBefore, after)
	}
}

func TestPlatformSkillsResyncMarksRunningAgentForNextTurnRefresh(t *testing.T) {
	e := newM7Env(t)
	secID, _ := e.seedCoS()
	leaderID, _ := e.createLeader("Busy Leader")
	if err := e.store.UpdateAgentStatus(e.ctx, leaderID, shared.AgentRunning, "", nowString()); err != nil {
		t.Fatalf("set running: %v", err)
	}
	driftPlatformSkill(t, e, "write-frame", "drift while running")

	out, toolErr := e.callTool(secID, "platform_skills_resync", map[string]any{})
	if toolErr != nil {
		t.Fatalf("resync: %v", toolErr)
	}
	// 8-T3: no Stop/Start/deferred-restart wait; live selected agents are
	// listed for next-turn delivery refresh. Compatibility keys stay present.
	if deferred := resyncIDs(t, out, "deferred"); len(deferred) != 0 {
		t.Fatalf("deferred = %v, want [] (no restart wait)", deferred)
	}
	refresh := resyncIDs(t, out, "nextTurnRefresh")
	if !hasID(refresh, leaderID) {
		t.Fatalf("nextTurnRefresh = %v, want running leader %s", refresh, leaderID)
	}
	if _, ok := out["checked"]; !ok {
		t.Fatalf("resync result missing checked: %v", out)
	}
	if _, ok := out["updated"]; !ok {
		t.Fatalf("resync result missing updated: %v", out)
	}
	if _, ok := out["unchanged"]; !ok {
		t.Fatalf("resync result missing unchanged: %v", out)
	}
	if _, ok := out["failed"]; !ok {
		t.Fatalf("resync result missing failed: %v", out)
	}
	if _, ok := out["warnings"]; !ok {
		t.Fatalf("resync result missing warnings: %v", out)
	}
	if ag, _, _ := e.store.GetAgent(e.ctx, leaderID); ag.Status != shared.AgentRunning {
		t.Fatalf("running agent status changed to %q", ag.Status)
	}
}

func TestPlatformSkillsResyncReportsMissingEmbeddedSkill(t *testing.T) {
	e := newM7Env(t)
	secID, _ := e.seedCoS()
	if err := e.store.DeleteSkill(e.ctx, "advance-issue"); err != nil {
		t.Fatalf("delete builtin: %v", err)
	}
	out, toolErr := e.callTool(secID, "platform_skills_resync", map[string]any{})
	if toolErr != nil {
		t.Fatalf("resync: %v", toolErr)
	}
	if failed := resyncIDs(t, out, "failed"); !hasID(failed, "advance-issue") {
		t.Fatalf("failed = %v, want advance-issue", failed)
	}
}

// TestPlatformSkillsResyncSkipsOverridden proves resync never clobbers a
// platform skill edited by the CoS: the overridden row is skipped and reported
// (skippedOverridden + warnings) in both dryRun and real runs, while an
// unmodified drifted builtin still resyncs.
func TestPlatformSkillsResyncSkipsOverridden(t *testing.T) {
	e := newM7Env(t)
	secID, _ := e.seedCoS()
	overrideBody := "# 聊需求\n\nCOS-OVERRIDE-BODY\n"
	if _, toolErr := e.callTool(secID, "skill_update", map[string]any{
		"id": "chat-requirements", "body": overrideBody,
	}); toolErr != nil {
		t.Fatalf("cos override chat-requirements: %v", toolErr)
	}
	driftPlatformSkill(t, e, "talk-to-leaders", "un-overridden drift")

	// dryRun: overridden skipped, drift planned, nothing written.
	dry, toolErr := e.callTool(secID, "platform_skills_resync", map[string]any{"dryRun": true})
	if toolErr != nil {
		t.Fatalf("dry-run resync: %v", toolErr)
	}
	if skipped := resyncIDs(t, dry, "skippedOverridden"); !hasID(skipped, "chat-requirements") {
		t.Fatalf("dry-run skippedOverridden = %v, want chat-requirements", skipped)
	}
	if updated := resyncIDs(t, dry, "updated"); !hasID(updated, "talk-to-leaders") || hasID(updated, "chat-requirements") {
		t.Fatalf("dry-run updated = %v, want talk-to-leaders only", updated)
	}
	dryWarnings := resyncWarnings(t, dry)
	if !strings.Contains(strings.Join(dryWarnings, "\n"), "chat-requirements") {
		t.Fatalf("dry-run warnings = %v, want a chat-requirements override warning", dryWarnings)
	}
	if live, _, _ := e.store.GetSkill(e.ctx, "chat-requirements"); live.Body != overrideBody {
		t.Fatalf("dry run overwrote the overridden body")
	}
	if live, _, _ := e.store.GetSkill(e.ctx, "talk-to-leaders"); live.Body != "un-overridden drift" {
		t.Fatalf("dry run wrote the drifted body")
	}
	auditBefore := resyncAuditCounts(t, e)

	// Real run: overridden stays, drift syncs, audit reports the skip.
	out, toolErr := e.callTool(secID, "platform_skills_resync", map[string]any{})
	if toolErr != nil {
		t.Fatalf("resync: %v", toolErr)
	}
	if skipped := resyncIDs(t, out, "skippedOverridden"); !hasID(skipped, "chat-requirements") {
		t.Fatalf("skippedOverridden = %v, want chat-requirements", skipped)
	}
	if updated := resyncIDs(t, out, "updated"); len(updated) != 1 || updated[0] != "talk-to-leaders" {
		t.Fatalf("updated = %v, want [talk-to-leaders]", updated)
	}
	live, _, _ := e.store.GetSkill(e.ctx, "chat-requirements")
	if live.Body != overrideBody || !live.PlatformOverridden {
		t.Fatalf("overridden skill after resync = %+v, want body untouched and overridden", live)
	}
	_, canonicalTalk := agents.SkillContent("talk-to-leaders")
	if drift, _, _ := e.store.GetSkill(e.ctx, "talk-to-leaders"); drift.Body != canonicalTalk {
		t.Fatalf("un-overridden drift not resynced")
	}
	after := resyncAuditCounts(t, e)
	if after["skill.resync"] != auditBefore["skill.resync"]+1 {
		t.Fatalf("resync audit count = %v, want one more than %v", after, auditBefore)
	}
	var detail string
	if err := e.db.QueryRow(`SELECT detail FROM audit_log WHERE action = 'skill.resync' ORDER BY id DESC LIMIT 1`).Scan(&detail); err != nil {
		t.Fatalf("skill.resync detail: %v", err)
	}
	if !strings.Contains(detail, `"skippedOverridden":["chat-requirements"]`) {
		t.Fatalf("skill.resync detail = %s, want skippedOverridden", detail)
	}

	// Explicit reset restores the canonical body and clears the override, so a
	// later resync sees it as unchanged rather than skipped.
	if _, toolErr := e.callTool(secID, "skill_reset", map[string]any{"id": "chat-requirements"}); toolErr != nil {
		t.Fatalf("skill_reset chat-requirements: %v", toolErr)
	}
	out3, toolErr := e.callTool(secID, "platform_skills_resync", map[string]any{})
	if toolErr != nil {
		t.Fatalf("resync after reset: %v", toolErr)
	}
	if skipped := resyncIDs(t, out3, "skippedOverridden"); len(skipped) != 0 {
		t.Fatalf("skippedOverridden after reset = %v, want none", skipped)
	}
	if unchanged := resyncIDs(t, out3, "unchanged"); !hasID(unchanged, "chat-requirements") {
		t.Fatalf("unchanged after reset = %v, want chat-requirements", unchanged)
	}
}

func resyncWarnings(t *testing.T, out map[string]any) []string {
	t.Helper()
	raw, ok := out["warnings"].([]any)
	if !ok {
		t.Fatalf("warnings = %#v, want a list", out["warnings"])
	}
	outWarnings := make([]string, 0, len(raw))
	for _, v := range raw {
		outWarnings = append(outWarnings, v.(string))
	}
	return outWarnings
}
