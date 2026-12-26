package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/sqlite"
	"agent-groups/internal/platform/token"
)

// testAudit reads the newest audit_log row for action from the test DB
// (delegated_by is derived server-side from the actor's role).
func testAudit(t *testing.T, e *m7Env, action string) (actor, delegatedBy, detail string) {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(e.dir, "hub.db"))
	if err != nil {
		t.Fatalf("open test db for audit: %v", err)
	}
	defer func() { _ = db.Close() }()
	err = db.QueryRow(
		`SELECT actor_id, COALESCE(delegated_by, ''), COALESCE(detail, '') FROM audit_log WHERE action = ? ORDER BY id DESC LIMIT 1`,
		action,
	).Scan(&actor, &delegatedBy, &detail)
	if err != nil {
		t.Fatalf("read audit %q: %v", action, err)
	}
	return actor, delegatedBy, detail
}

// ----- helpers for the B3 admin-tools tests -----

// adminToolCall executes one tool as actor and transparently reads the spilled
// tmp JSON when the result exceeds the 1KB/100-line inline cap (D3 §2.2).
func adminToolCall(t *testing.T, e *m7Env, actor, tool string, args any) (map[string]any, *shared.Error) {
	t.Helper()
	out, serr := e.callTool(actor, tool, args)
	if serr != nil {
		return nil, serr
	}
	if truncated, _ := out["truncated"].(bool); truncated {
		dir, _ := out["tmpDir"].(string)
		file, _ := out["file"].(string)
		if dir == "" || file == "" {
			t.Fatalf("%s: truncated result without tmp file: %v", tool, out)
		}
		raw, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatalf("%s: read spilled result: %v", tool, err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("%s: decode spilled result: %v", tool, err)
		}
		return decoded, nil
	}
	return out, nil
}

func adminAgent(t *testing.T, e *m7Env, agentID string) shared.Agent {
	t.Helper()
	agent, found, err := e.store.GetAgent(e.ctx, agentID)
	if err != nil || !found {
		t.Fatalf("get agent %s: found=%v err=%v", agentID, found, err)
	}
	return agent
}

func adminConfigAuditChangedBy(t *testing.T, e *m7Env, agentID string) string {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(e.dir, "hub.db"))
	if err != nil {
		t.Fatalf("open test db for config audit: %v", err)
	}
	defer func() { _ = db.Close() }()
	var changedBy string
	if err := db.QueryRow(
		`SELECT changed_by FROM agent_config_audits WHERE agent_id = ? ORDER BY rowid DESC LIMIT 1`, agentID,
	).Scan(&changedBy); err != nil {
		t.Fatalf("read config audit for %s: %v", agentID, err)
	}
	return changedBy
}

func adminAuditTarget(t *testing.T, e *m7Env, action string) string {
	t.Helper()
	db, err := sqlite.Open(filepath.Join(e.dir, "hub.db"))
	if err != nil {
		t.Fatalf("open test db for audit target: %v", err)
	}
	defer func() { _ = db.Close() }()
	var target string
	if err := db.QueryRow(
		`SELECT COALESCE(target, '') FROM audit_log WHERE action = ? ORDER BY id DESC LIMIT 1`, action,
	).Scan(&target); err != nil {
		t.Fatalf("read audit target for %s: %v", action, err)
	}
	return target
}

func adminStr(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func adminListAgents(t *testing.T, e *m7Env, actor string, args map[string]any) []map[string]any {
	t.Helper()
	out, serr := adminToolCall(t, e, actor, "agent_list", args)
	if serr != nil {
		t.Fatalf("agent_list %v: %v", args, serr)
	}
	raw, ok := out["agents"].([]any)
	if !ok {
		t.Fatalf("agent_list result has no agents array: %v", out)
	}
	items := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("agent_list item = %v", item)
		}
		items = append(items, m)
	}
	return items
}

func adminIDs(items []map[string]any) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, adminStr(item, "id"))
	}
	return out
}

func adminHasIDs(t *testing.T, items []map[string]any, want ...string) {
	t.Helper()
	got := adminIDs(items)
	if len(got) != len(want) {
		t.Fatalf("agent ids = %v, want %v", got, want)
	}
	set := map[string]bool{}
	for _, id := range got {
		set[id] = true
	}
	for _, id := range want {
		if !set[id] {
			t.Fatalf("agent ids = %v, missing %s", got, id)
		}
	}
}

// TestAdminToolsCoSOnly: all nine management tools are boss-level MCP
// surface reserved for the cos; leaders/niuma get TOOL_FORBIDDEN and no
// state is changed.
func TestAdminToolsCoSOnly(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader A")
	secID, _ := e.seedCoS()
	niumaID, _ := e.createNiuma(leaderID, "Niuma A")

	calls := []struct {
		tool string
		args map[string]any
	}{
		{"agent_list", map[string]any{}},
		{"agent_get", map[string]any{"agentId": leaderID}},
		{"agent_create", map[string]any{"role": "leader", "name": "N", "runtime": "dsh", "model": "m", "provider": "p"}},
		{"agent_update", map[string]any{"agentId": leaderID, "name": "Hacked"}},
		{"agent_start", map[string]any{"agentId": leaderID}},
		{"agent_stop", map[string]any{"agentId": leaderID}},
		{"agent_delete", map[string]any{"agentId": leaderID}},
		{"settings_get", map[string]any{}},
		{"settings_update", map[string]any{"prompts": map[string]any{"roleCoS": "hacked"}}},
	}
	for _, tc := range calls {
		for _, actor := range []string{leaderID, niumaID} {
			if _, serr := e.callTool(actor, tc.tool, tc.args); serr == nil || serr.Code != shared.CodeToolForbidden {
				t.Fatalf("%s as %s: want TOOL_FORBIDDEN, got %v", tc.tool, actor, serr)
			}
		}
	}
	// Denied calls must not have changed anything.
	if ag := adminAgent(t, e, leaderID); ag.Name != "Leader A" || ag.Status == shared.AgentArchived {
		t.Fatalf("leader changed by denied admin call: %+v", ag)
	}
	if ag := adminAgent(t, e, secID); ag.Role != shared.RoleCoS || ag.Status == shared.AgentArchived {
		t.Fatalf("cos changed by denied admin call: %+v", ag)
	}
	if cfg, err := e.app.Settings(); err != nil || cfg.Prompts.RoleCoS != "" {
		t.Fatalf("settings changed by denied settings_update: %+v err=%v", cfg.Prompts, err)
	}
}

// TestAdminToolsAgentListGet covers agent_list filters/projection (cos
// excluded by default, role/leaderId/status filters) and agent_get detail.
func TestAdminToolsAgentListGet(t *testing.T) {
	e := newM7Env(t)
	leaderA, roomA := e.createLeader("Leader A")
	leaderB, roomB := e.createLeader("Leader B")
	secID, _ := e.seedCoS()
	niumaA, _ := e.createNiuma(leaderA, "Niuma A")
	niumaB, _ := e.createNiuma(leaderB, "Niuma B")

	// Default list: leaders + niuma, cos excluded.
	all := adminListAgents(t, e, secID, map[string]any{})
	adminHasIDs(t, all, leaderA, leaderB, niumaA, niumaB)
	for _, item := range all {
		if item["id"] == secID {
			t.Fatalf("default agent_list must exclude the cos: %v", all)
		}
		for _, key := range []string{"id", "role", "name", "status", "runtime", "model"} {
			if _, ok := item[key]; !ok {
				t.Fatalf("agent_list item missing %q: %v", key, item)
			}
		}
		if _, leaked := item["token"]; leaked {
			t.Fatalf("agent_list leaked token: %v", item)
		}
		if _, leaked := item["config"]; leaked {
			t.Fatalf("agent_list unexpectedly includes config: %v", item)
		}
	}

	// role filter.
	adminHasIDs(t, adminListAgents(t, e, secID, map[string]any{"role": "leader"}), leaderA, leaderB)
	adminHasIDs(t, adminListAgents(t, e, secID, map[string]any{"role": "niuma"}), niumaA, niumaB)
	adminHasIDs(t, adminListAgents(t, e, secID, map[string]any{"role": "cos"}), secID)
	// leaderId filter: only that leader's niuma.
	adminHasIDs(t, adminListAgents(t, e, secID, map[string]any{"leaderId": leaderA}), niumaA)
	// status filter: leaders are created, niuma were auto-started (idle).
	adminHasIDs(t, adminListAgents(t, e, secID, map[string]any{"status": shared.AgentCreated}), leaderA, leaderB)
	adminHasIDs(t, adminListAgents(t, e, secID, map[string]any{"status": shared.AgentIdle}), niumaA, niumaB)
	adminHasIDs(t, adminListAgents(t, e, secID, map[string]any{"status": shared.AgentArchived}))
	// invalid role → BAD_ARG.
	if _, serr := e.callTool(secID, "agent_list", map[string]any{"role": "boss"}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("agent_list invalid role: want BAD_ARG, got %v", serr)
	}

	// agent_get: full detail projection (agent/config/effectiveConfig/site).
	out, serr := adminToolCall(t, e, secID, "agent_get", map[string]any{"agentId": leaderA})
	if serr != nil {
		t.Fatalf("agent_get: %v", serr)
	}
	agentView, _ := out["agent"].(map[string]any)
	if adminStr(agentView, "id") != leaderA || adminStr(agentView, "role") != shared.RoleLeader ||
		adminStr(agentView, "name") != "Leader A" || adminStr(agentView, "roomId") != roomA {
		t.Fatalf("agent_get agent = %v", agentView)
	}
	if adminStr(out, "roomId") != roomA || adminStr(out, "currentRoomId") != roomA {
		t.Fatalf("agent_get room fields = %v", out)
	}
	if out["config"] == nil || out["effectiveConfig"] == nil {
		t.Fatalf("agent_get config/effectiveConfig missing: %v", out)
	}
	cur, _ := out["currentRoom"].(map[string]any)
	if adminStr(cur, "id") != roomA || adminStr(cur, "kind") != shared.RoomLeader {
		t.Fatalf("agent_get currentRoom = %v", out["currentRoom"])
	}
	if _, leaked := out["token"]; leaked {
		t.Fatalf("agent_get leaked a token")
	}

	// agent_get cos is allowed (boss-level read), niuma carries leaderId.
	secOut, serr := adminToolCall(t, e, secID, "agent_get", map[string]any{"agentId": secID})
	if serr != nil {
		t.Fatalf("agent_get cos: %v", serr)
	}
	secView, _ := secOut["agent"].(map[string]any)
	if adminStr(secView, "role") != shared.RoleCoS {
		t.Fatalf("agent_get cos agent = %v", secView)
	}
	niumaOut, serr := adminToolCall(t, e, secID, "agent_get", map[string]any{"agentId": niumaA})
	if serr != nil {
		t.Fatalf("agent_get niuma: %v", serr)
	}
	niumaView, _ := niumaOut["agent"].(map[string]any)
	if adminStr(niumaView, "leaderId") != leaderA || adminStr(niumaView, "role") != shared.RoleNiuma {
		t.Fatalf("agent_get niuma = %v", niumaView)
	}
	_ = roomB

	// Missing/invalid agentId errors.
	if _, serr := e.callTool(secID, "agent_get", map[string]any{"agentId": "ag_missing"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("agent_get missing: want NOT_FOUND, got %v", serr)
	}
	if _, serr := e.callTool(secID, "agent_get", map[string]any{}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("agent_get without agentId: want BAD_ARG, got %v", serr)
	}
}

// TestAdminToolsAgentCreateUpdateLifecycle covers agent_create (leader/niuma,
// cos rejected), agent_update (config audit + audit_log), agent_start,
// agent_stop and agent_delete (soft archive, cos protection).
func TestAdminToolsAgentCreateUpdateLifecycle(t *testing.T) {
	e := newM7Env(t)
	leaderA, _ := e.createLeader("Leader A")
	secID, _ := e.seedCoS()

	// --- agent_create leader ---
	out, serr := adminToolCall(t, e, secID, "agent_create", map[string]any{
		"role": "leader", "name": "New Leader", "runtime": shared.RuntimeDSH,
		"model": "test-model", "provider": "test-provider", "prompt": "you lead",
	})
	if serr != nil {
		t.Fatalf("agent_create leader: %v", serr)
	}
	newView, _ := out["agent"].(map[string]any)
	newID := adminStr(newView, "id")
	newRoom := adminStr(out, "roomId")
	newToken := adminStr(out, "token")
	if newID == "" || adminStr(newView, "role") != shared.RoleLeader || adminStr(newView, "name") != "New Leader" ||
		adminStr(newView, "status") != shared.AgentCreated || newRoom == "" || newToken == "" {
		t.Fatalf("agent_create leader result = %v", out)
	}
	ag := adminAgent(t, e, newID)
	if ag.Role != shared.RoleLeader || ag.Status != shared.AgentCreated || ag.Runtime != shared.RuntimeDSH || ag.Model != "test-model" {
		t.Fatalf("created leader row = %+v", ag)
	}
	// The one-time token is a real agent token bound to the new agent.
	info, revoked, found, terr := e.store.LookupTokenAny(e.ctx, token.Hash(newToken))
	if terr != nil || !found || revoked || info.Kind != token.KindAgent || info.AgentID != newID {
		t.Fatalf("agent_create token lookup = %+v revoked=%v found=%v err=%v", info, revoked, found, terr)
	}
	// CreateLeaderBy adds the cos to the new leader room.
	members, _ := e.store.RoomMembers(e.ctx, newRoom)
	hasSec := false
	for _, m := range members {
		if m.AgentID == secID && m.Role == shared.RoleCoS {
			hasSec = true
		}
	}
	if !hasSec {
		t.Fatalf("new leader room members = %+v, want cos included", members)
	}
	// Audit: actor=cos, delegated_by=boss, target=new agent.
	actor, delegated, detailJSON := testAudit(t, e, "agent.create")
	if actor != secID || delegated != shared.BossMemberID || !strings.Contains(detailJSON, `"leader"`) {
		t.Fatalf("agent.create audit actor=%q delegated=%q detail=%s", actor, delegated, detailJSON)
	}
	if target := adminAuditTarget(t, e, "agent.create"); target != newID {
		t.Fatalf("agent.create audit target = %q, want %q", target, newID)
	}

	// --- agent_update ---
	upd, serr := adminToolCall(t, e, secID, "agent_update", map[string]any{
		"agentId": newID, "name": "Renamed Leader", "model": "test-model-2", "prompt": "updated prompt",
	})
	if serr != nil {
		t.Fatalf("agent_update: %v", serr)
	}
	updView, _ := upd["agent"].(map[string]any)
	if adminStr(updView, "name") != "Renamed Leader" || adminStr(updView, "model") != "test-model-2" {
		t.Fatalf("agent_update result = %v", upd)
	}
	cfgAfter, _ := e.store.GetAgentConfig(e.ctx, newID)
	if !strings.Contains(string(cfgAfter), "updated prompt") || !strings.Contains(string(cfgAfter), "test-model-2") {
		t.Fatalf("agent config after update = %s", cfgAfter)
	}
	if got := adminConfigAuditChangedBy(t, e, newID); got != secID {
		t.Fatalf("config audit changedBy = %q, want cos %q", got, secID)
	}
	actor, delegated, detailJSON = testAudit(t, e, "agent.update")
	if actor != secID || delegated != shared.BossMemberID || !strings.Contains(detailJSON, "name") || !strings.Contains(detailJSON, "prompt") {
		t.Fatalf("agent.update audit actor=%q delegated=%q detail=%s", actor, delegated, detailJSON)
	}
	// Explicit {"patch": {...}} wrapper also works (language en).
	if _, serr := adminToolCall(t, e, secID, "agent_update", map[string]any{
		"agentId": newID, "patch": map[string]any{"language": "en"},
	}); serr != nil {
		t.Fatalf("agent_update wrapped patch: %v", serr)
	}
	cfgAfter, _ = e.store.GetAgentConfig(e.ctx, newID)
	if !strings.Contains(string(cfgAfter), `"language":"en"`) {
		t.Fatalf("agent config after wrapped patch = %s", cfgAfter)
	}
	// Role changes are rejected; empty patch/invalid targets are rejected.
	if _, serr := adminToolCall(t, e, secID, "agent_update", map[string]any{"agentId": newID, "role": "cos"}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("agent_update role change: want BAD_ARG, got %v", serr)
	}
	if agNow := adminAgent(t, e, newID); agNow.Role != shared.RoleLeader {
		t.Fatalf("agent_update changed stored role to %q", agNow.Role)
	}
	if _, serr := adminToolCall(t, e, secID, "agent_update", map[string]any{"agentId": newID}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("agent_update empty patch: want BAD_ARG, got %v", serr)
	}
	if _, serr := adminToolCall(t, e, secID, "agent_update", map[string]any{"agentId": "ag_missing", "name": "x"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("agent_update missing: want NOT_FOUND, got %v", serr)
	}

	// --- agent_start (idempotent) / agent_stop ---
	started, serr := adminToolCall(t, e, secID, "agent_start", map[string]any{"agentId": newID})
	if serr != nil {
		t.Fatalf("agent_start: %v", serr)
	}
	if adminStr(started, "status") != shared.AgentIdle || adminAgent(t, e, newID).Status != shared.AgentIdle {
		t.Fatalf("agent_start status = %v, want idle", started)
	}
	actor, delegated, _ = testAudit(t, e, "agent.start")
	if actor != secID || delegated != shared.BossMemberID {
		t.Fatalf("agent.start audit actor=%q delegated=%q, want cos/boss", actor, delegated)
	}
	if _, serr := adminToolCall(t, e, secID, "agent_start", map[string]any{"agentId": newID}); serr != nil {
		t.Fatalf("idempotent agent_start: %v", serr)
	}
	stopped, serr := adminToolCall(t, e, secID, "agent_stop", map[string]any{"agentId": newID})
	if serr != nil {
		t.Fatalf("agent_stop: %v", serr)
	}
	if adminStr(stopped, "status") != shared.AgentStopped || adminAgent(t, e, newID).Status != shared.AgentStopped {
		t.Fatalf("agent_stop status = %v, want stopped", stopped)
	}
	actor, delegated, _ = testAudit(t, e, "agent.stop")
	if actor != secID || delegated != shared.BossMemberID {
		t.Fatalf("agent.stop audit actor=%q delegated=%q, want cos/boss", actor, delegated)
	}
	if _, serr := e.callTool(secID, "agent_start", map[string]any{"agentId": "ag_missing"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("agent_start missing: want NOT_FOUND, got %v", serr)
	}
	if _, serr := e.callTool(secID, "agent_stop", map[string]any{"agentId": "ag_missing"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("agent_stop missing: want NOT_FOUND, got %v", serr)
	}

	// --- agent_delete: soft archive + token revoke + audit ---
	deleted, serr := adminToolCall(t, e, secID, "agent_delete", map[string]any{"agentId": newID})
	if serr != nil {
		t.Fatalf("agent_delete: %v", serr)
	}
	if deleted["deleted"] != true {
		t.Fatalf("agent_delete result = %v", deleted)
	}
	archived := adminAgent(t, e, newID)
	if archived.Status != shared.AgentArchived {
		t.Fatalf("deleted agent status = %q, want archived", archived.Status)
	}
	if _, revoked, found, err := e.store.LookupTokenAny(e.ctx, token.Hash(newToken)); err != nil || !found || !revoked {
		t.Fatalf("deleted agent token: revoked=%v found=%v err=%v", revoked, found, err)
	}
	actor, delegated, _ = testAudit(t, e, "agent.delete")
	if actor != secID || delegated != shared.BossMemberID {
		t.Fatalf("agent.delete audit actor=%q delegated=%q, want cos/boss", actor, delegated)
	}
	// Archived agents show up under status=archived and can no longer start.
	adminHasIDs(t, adminListAgents(t, e, secID, map[string]any{"status": shared.AgentArchived}), newID)
	if _, serr := e.callTool(secID, "agent_start", map[string]any{"agentId": newID}); serr == nil || serr.Code != shared.CodeConflict {
		t.Fatalf("agent_start archived: want CONFLICT, got %v", serr)
	}
	// The cos is undeletable (403 COS_UNDELETABLE).
	if _, serr := e.callTool(secID, "agent_delete", map[string]any{"agentId": secID}); serr == nil || serr.Code != shared.CodeCoSUndeletable {
		t.Fatalf("agent_delete cos: want COS_UNDELETABLE, got %v", serr)
	} else if shared.HTTPStatus(serr.Code) != 403 {
		t.Fatalf("COS_UNDELETABLE HTTP status = %d, want 403", shared.HTTPStatus(serr.Code))
	}
	if sec := adminAgent(t, e, secID); sec.Status == shared.AgentArchived || sec.Role != shared.RoleCoS {
		t.Fatalf("cos changed by delete attempt: %+v", sec)
	}
	if _, serr := e.callTool(secID, "agent_delete", map[string]any{"agentId": "ag_missing"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("agent_delete missing: want NOT_FOUND, got %v", serr)
	}

	// --- agent_create niuma (starts immediately, inherits leader config) ---
	nOut, serr := adminToolCall(t, e, secID, "agent_create", map[string]any{
		"role": "niuma", "leaderId": leaderA, "name": "New Niuma", "prompt": "do the work",
	})
	if serr != nil {
		t.Fatalf("agent_create niuma: %v", serr)
	}
	nView, _ := nOut["agent"].(map[string]any)
	nID := adminStr(nView, "id")
	nRoom := adminStr(nOut, "roomId")
	nToken := adminStr(nOut, "token")
	if nID == "" || adminStr(nView, "role") != shared.RoleNiuma || adminStr(nView, "leaderId") != leaderA ||
		adminStr(nView, "status") != shared.AgentIdle || nRoom == "" || nToken == "" {
		t.Fatalf("agent_create niuma result = %v", nOut)
	}
	if ag := adminAgent(t, e, nID); ag.Role != shared.RoleNiuma || ag.LeaderID != leaderA || ag.Status != shared.AgentIdle {
		t.Fatalf("created niuma row = %+v", ag)
	}
	info, revoked, found, terr = e.store.LookupTokenAny(e.ctx, token.Hash(nToken))
	if terr != nil || !found || revoked || info.AgentID != nID {
		t.Fatalf("niuma token lookup = %+v revoked=%v found=%v err=%v", info, revoked, found, terr)
	}
	actor, delegated, detailJSON = testAudit(t, e, "worker.spawn")
	if actor != secID || delegated != shared.BossMemberID || !strings.Contains(detailJSON, leaderA) {
		t.Fatalf("worker.spawn audit actor=%q delegated=%q detail=%s", actor, delegated, detailJSON)
	}
	actor, delegated, detailJSON = testAudit(t, e, "agent.create")
	if actor != secID || delegated != shared.BossMemberID || !strings.Contains(detailJSON, `"niuma"`) {
		t.Fatalf("niuma agent.create audit actor=%q delegated=%q detail=%s", actor, delegated, detailJSON)
	}
	if target := adminAuditTarget(t, e, "agent.create"); target != nID {
		t.Fatalf("niuma agent.create audit target = %q, want %q", target, nID)
	}
	if target := adminAuditTarget(t, e, "worker.spawn"); target != nID {
		t.Fatalf("worker.spawn audit target = %q, want %q", target, nID)
	}

	// agent_create validation: cos singleton, bad role, missing/unknown leader, missing runtime.
	if _, serr := e.callTool(secID, "agent_create", map[string]any{"role": "cos", "name": "S2", "runtime": "dsh"}); serr == nil || serr.Code != shared.CodeCoSExists {
		t.Fatalf("agent_create cos: want COS_EXISTS, got %v", serr)
	}
	if _, serr := e.callTool(secID, "agent_create", map[string]any{"role": "boss", "name": "B", "runtime": "dsh"}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("agent_create bad role: want BAD_ARG, got %v", serr)
	}
	if _, serr := e.callTool(secID, "agent_create", map[string]any{"role": "niuma", "name": "No Leader", "prompt": "x"}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("agent_create niuma without leaderId: want BAD_ARG, got %v", serr)
	}
	if _, serr := e.callTool(secID, "agent_create", map[string]any{"role": "niuma", "leaderId": "ag_missing", "name": "No Leader", "prompt": "x"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("agent_create niuma unknown leader: want NOT_FOUND, got %v", serr)
	}
	if _, serr := e.callTool(secID, "agent_create", map[string]any{"role": "leader", "name": "No Runtime"}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("agent_create leader without runtime: want BAD_ARG, got %v", serr)
	}
}

// TestAdminToolsSettings covers settings_get/settings_update: cos-only
// audit attribution, persistence, wrapped patch and credential-field rejection.
func TestAdminToolsSettings(t *testing.T) {
	e := newM7Env(t)
	secID, _ := e.seedCoS()
	_, _ = e.createLeader("Leader A")

	// settings_get returns ordinary settings and no credential-shaped keys.
	out, serr := adminToolCall(t, e, secID, "settings_get", map[string]any{})
	if serr != nil {
		t.Fatalf("settings_get: %v", serr)
	}
	settings, ok := out["settings"].(map[string]any)
	if !ok {
		t.Fatalf("settings_get result = %v", out)
	}
	for _, section := range []string{"server", "obs", "delivery", "autogit", "prompts"} {
		if _, has := settings[section]; !has {
			t.Fatalf("settings_get missing section %q: %v", section, settings)
		}
	}
	if _, has := settings["prompts"].(map[string]any)["roleCoS"]; !has {
		t.Fatalf("settings prompts missing roleCoS: %v", settings["prompts"])
	}
	var credentialKeys []string
	var walkKeys func(prefix string, v any)
	walkKeys = func(prefix string, v any) {
		switch typed := v.(type) {
		case map[string]any:
			for k, child := range typed {
				path := k
				if prefix != "" {
					path = prefix + "." + k
				}
				if looksLikeCredentialKey(k) {
					credentialKeys = append(credentialKeys, path)
				}
				walkKeys(path, child)
			}
		case []any:
			for _, child := range typed {
				walkKeys(prefix, child)
			}
		}
	}
	walkKeys("", settings)
	if len(credentialKeys) > 0 {
		t.Fatalf("settings_get exposed credential-shaped keys: %v", credentialKeys)
	}

	// settings_update: prompts.roleCoS persists and is audited.
	updated, serr := adminToolCall(t, e, secID, "settings_update", map[string]any{
		"prompts": map[string]any{"roleCoS": "你是 CoS，按 BLUF 汇报。"},
	})
	if serr != nil {
		t.Fatalf("settings_update: %v", serr)
	}
	updSettings, _ := updated["settings"].(map[string]any)
	updPrompts, _ := updSettings["prompts"].(map[string]any)
	if adminStr(updPrompts, "roleCoS") != "你是 CoS，按 BLUF 汇报。" {
		t.Fatalf("settings_update result = %v", updated)
	}
	if updated["restartRequired"] != false {
		t.Fatalf("prompts patch restartRequired = %v, want false", updated["restartRequired"])
	}
	cfg, err := e.app.Settings()
	if err != nil || cfg.Prompts.RoleCoS != "你是 CoS，按 BLUF 汇报。" {
		t.Fatalf("persisted roleCoS = %q err=%v", cfg.Prompts.RoleCoS, err)
	}
	actor, delegated, detailJSON := testAudit(t, e, "settings.update")
	if actor != secID || delegated != shared.BossMemberID || !strings.Contains(detailJSON, "roleCoS") {
		t.Fatalf("settings.update audit actor=%q delegated=%q detail=%s", actor, delegated, detailJSON)
	}

	// Explicit {"patch": {...}} wrapper is accepted too.
	if _, serr := adminToolCall(t, e, secID, "settings_update", map[string]any{
		"patch": map[string]any{"prompts": map[string]any{"roleLeader": "leader prompt"}},
	}); serr != nil {
		t.Fatalf("settings_update wrapped patch: %v", serr)
	}
	if cfg, _ := e.app.Settings(); cfg.Prompts.RoleLeader != "leader prompt" {
		t.Fatalf("roleLeader after wrapped patch = %q", cfg.Prompts.RoleLeader)
	}

	// onboarding.completed=true is allowed here because the cos exists
	// (B4 gate): the patch succeeds and persists.
	if _, serr := adminToolCall(t, e, secID, "settings_update", map[string]any{
		"onboarding": map[string]any{"completed": true},
	}); serr != nil {
		t.Fatalf("settings_update onboarding with cos: %v", serr)
	}
	if cfg, _ := e.app.Settings(); !cfg.Onboarding.Completed {
		t.Fatalf("onboarding.completed not persisted")
	}

	// Credential/token fields are rejected before any write (nested included).
	before, _ := e.app.Settings()
	beforeJSON, _ := json.Marshal(before)
	badPatches := []map[string]any{
		{"apiKey": "sk-123"},
		{"token": "abc"},
		{"prompts": map[string]any{"roleCoS": "changed"}, "secret": "s"},
		{"server": map[string]any{"token": "nested-token"}},
		{"credentials": map[string]any{"password": "p"}},
		{"nested": []any{map[string]any{"api_key": "k"}}},
		{"patch": map[string]any{"authorization": "Bearer x"}},
		{"auth": map[string]any{"user": "u"}},
	}
	for i, patch := range badPatches {
		if _, serr := e.callTool(secID, "settings_update", patch); serr == nil || serr.Code != shared.CodeBadArg {
			t.Fatalf("bad patch %d (%v): want BAD_ARG, got %v", i, patch, serr)
		}
	}
	after, _ := e.app.Settings()
	afterJSON, _ := json.Marshal(after)
	if string(beforeJSON) != string(afterJSON) {
		t.Fatalf("rejected credential patch changed settings:\nbefore=%s\nafter=%s", beforeJSON, afterJSON)
	}
	if _, serr := e.callTool(secID, "settings_update", map[string]any{}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("empty settings_update: want BAD_ARG, got %v", serr)
	}
}

// TestAdminToolsRegistry asserts the production tool surface includes the nine
// management tools exactly once (registration comes from agent_tools_m7.go /
// settings_tools_m7.go; m7_tools_stub.go is gone).
func TestAdminToolsRegistry(t *testing.T) {
	e := newM7Env(t)
	specs := e.app.ToolSpecs()
	if len(specs) != wantToolCount {
		t.Fatalf("production tool count = %d, want %d", len(specs), wantToolCount)
	}
	names := map[string]int{}
	for _, spec := range specs {
		names[spec.Name]++
		if spec.Description == "" || len(spec.InputSchema) == 0 {
			t.Fatalf("tool %q has empty description/schema", spec.Name)
		}
		var schema map[string]any
		if err := json.Unmarshal(spec.InputSchema, &schema); err != nil {
			t.Fatalf("tool %q input schema is not JSON: %v", spec.Name, err)
		}
	}
	for _, want := range []string{
		"agent_list", "agent_get", "agent_create", "agent_update",
		"agent_start", "agent_stop", "agent_delete",
		"settings_get", "settings_update",
	} {
		if names[want] != 1 {
			t.Fatalf("management tool %q registered %d times, want 1", want, names[want])
		}
	}
	for name, n := range names {
		if n > 1 {
			t.Fatalf("tool %q registered %d times", name, n)
		}
	}
}
