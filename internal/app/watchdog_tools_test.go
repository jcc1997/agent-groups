package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func watchdogAuditActions(t *testing.T, env *appEnv, watchdogID string) map[string]int {
	t.Helper()
	entries, err := env.store.ListAuditEntriesByTargets(context.Background(), []string{watchdogID}, 100)
	if err != nil {
		t.Fatalf("ListAuditEntriesByTargets: %v", err)
	}
	out := map[string]int{}
	for _, e := range entries {
		out[e.Action]++
	}
	return out
}

func mustToolOK(t *testing.T, data any, serr *shared.Error) map[string]any {
	t.Helper()
	if serr != nil {
		t.Fatalf("unexpected tool error: %s %s", serr.Code, serr.Message)
	}
	m, ok := data.(map[string]any)
	if !ok {
		t.Fatalf("tool data is not an object: %T", data)
	}
	return m
}

func wantToolErr(t *testing.T, serr *shared.Error, code string) {
	t.Helper()
	if serr == nil {
		t.Fatalf("expected %s error, got nil", code)
	}
	if serr.Code != code {
		t.Fatalf("error code = %s (%s), want %s", serr.Code, serr.Message, code)
	}
}

func TestWatchdogToolCreatePermissions(t *testing.T) {
	f := newManagerFixture(t)
	env := f.env

	base := func(target string) map[string]any {
		return map[string]any{"targetAgentId": target, "message": "check", "cron": "0 9 * * *"}
	}

	// CoS may create for any agent, including leaders.
	data, serr := env.callTool(f.cosID, "watchdog_create", base(f.leaderA))
	mustToolOK(t, data, serr)

	// Leader may create for self and own niuma.
	if _, serr := env.callTool(f.leaderA, "watchdog_create", base(f.leaderA)); serr != nil {
		t.Fatalf("leader create for self: %v", serr)
	}
	if _, serr := env.callTool(f.leaderA, "watchdog_create", base(f.niumaA)); serr != nil {
		t.Fatalf("leader create for own niuma: %v", serr)
	}

	// Leader may NOT create for another leader or another leader's niuma.
	_, serr = env.callTool(f.leaderA, "watchdog_create", base(f.leaderB))
	wantToolErr(t, serr, shared.CodeForbidden)
	_, serr = env.callTool(f.leaderA, "watchdog_create", base(f.niumaB))
	wantToolErr(t, serr, shared.CodeForbidden)

	// Niuma may NOT create (even for itself).
	_, serr = env.callTool(f.niumaA, "watchdog_create", base(f.niumaA))
	wantToolErr(t, serr, shared.CodeForbidden)
}

func TestWatchdogToolCreateTargetValidationAndInference(t *testing.T) {
	f := newManagerFixture(t)
	env := f.env
	ctx := context.Background()

	// Missing target -> NOT_FOUND.
	_, serr := env.callTool(f.cosID, "watchdog_create", map[string]any{
		"targetAgentId": "agent-missing", "message": "m", "cron": "0 9 * * *",
	})
	wantToolErr(t, serr, shared.CodeNotFound)

	// Archived target -> BAD_ARG.
	if err := env.store.UpdateAgentStatus(ctx, f.niumaB, shared.AgentArchived, "", nowString()); err != nil {
		t.Fatalf("archive target: %v", err)
	}
	_, serr = env.callTool(f.cosID, "watchdog_create", map[string]any{
		"targetAgentId": f.niumaB, "message": "m", "cron": "0 9 * * *",
	})
	wantToolErr(t, serr, shared.CodeBadArg)

	// Strict decoding rejects unknown args.
	_, serr = env.callTool(f.cosID, "watchdog_create", map[string]any{
		"targetAgentId": f.leaderA, "message": "m", "cron": "0 9 * * *", "bogus": true,
	})
	wantToolErr(t, serr, shared.CodeBadArg)

	// Trigger inference from fields.
	cases := []struct {
		name string
		args map[string]any
		want string
	}{
		{"cron->schedule", map[string]any{"cron": "0 9 * * *"}, shared.WatchdogTriggerSchedule},
		{"at->schedule", map[string]any{"at": "2030-01-01T00:00:00Z"}, shared.WatchdogTriggerSchedule},
		{"afterSeconds->deadline", map[string]any{"afterSeconds": 30}, shared.WatchdogTriggerDeadline},
		{"none->callback", map[string]any{}, shared.WatchdogTriggerCallback},
	}
	for _, tc := range cases {
		args := map[string]any{"targetAgentId": f.leaderA, "message": "m"}
		for k, v := range tc.args {
			args[k] = v
		}
		data, serr := env.callTool(f.cosID, "watchdog_create", args)
		m := mustToolOK(t, data, serr)
		wd := m["watchdog"].(map[string]any)
		if wd["trigger"] != tc.want {
			t.Errorf("%s: trigger = %v, want %s", tc.name, wd["trigger"], tc.want)
		}
	}
}

func TestWatchdogToolCreateSecretReturnedOnce(t *testing.T) {
	f := newManagerFixture(t)
	env := f.env

	data, serr := env.callTool(f.cosID, "watchdog_create", map[string]any{
		"targetAgentId": f.leaderA, "message": "ci done",
	})
	m := mustToolOK(t, data, serr)
	secret, _ := m["secret"].(string)
	if !strings.HasPrefix(secret, "agw_") {
		t.Fatalf("secret = %q, want agw_ prefix in create response", secret)
	}
	if cbURL, _ := m["callbackUrl"].(string); cbURL == "" {
		t.Fatalf("callbackUrl missing in create response")
	}
	id := m["watchdog"].(map[string]any)["id"].(string)

	// The list response must never leak the secret or the stored hash.
	listData, serr := env.callToolFull(f.cosID, "watchdog_list", map[string]any{})
	mustToolOK(t, listData, serr)
	raw, _ := json.Marshal(listData)
	for _, banned := range []string{"secret", "callbackSecretHash", secret} {
		if strings.Contains(string(raw), banned) {
			t.Fatalf("watchdog_list leaked %q: %s", banned, raw)
		}
	}
	// The callbackUrl read projection is still present.
	if !strings.Contains(string(raw), "/api/v1/watchdogs/"+id+"/callback") {
		t.Fatalf("watchdog_list missing callbackUrl for %s: %s", id, raw)
	}
}

func TestWatchdogToolListVisibility(t *testing.T) {
	f := newManagerFixture(t)
	env := f.env

	// cos->leaderA, leaderA->self, leaderA->niumaA, cos->leaderB
	mk := func(actor, target string) string {
		data, serr := env.callTool(actor, "watchdog_create", map[string]any{
			"targetAgentId": target, "message": "m", "cron": "0 9 * * *",
		})
		m := mustToolOK(t, data, serr)
		return m["watchdog"].(map[string]any)["id"].(string)
	}
	idCosLeaderA := mk(f.cosID, f.leaderA)
	idSelf := mk(f.leaderA, f.leaderA)
	idNiumaA := mk(f.leaderA, f.niumaA)
	idCosLeaderB := mk(f.cosID, f.leaderB)

	listIDs := func(actor string, args map[string]any) map[string]bool {
		data, serr := env.callToolFull(actor, "watchdog_list", args)
		m := mustToolOK(t, data, serr)
		out := map[string]bool{}
		for _, w := range m["watchdogs"].([]any) {
			out[w.(map[string]any)["id"].(string)] = true
		}
		return out
	}

	// CoS sees all 4.
	if got := listIDs(f.cosID, map[string]any{}); len(got) != 4 {
		t.Fatalf("cos sees %d, want 4: %v", len(got), got)
	}
	// Leader A sees created-by-self + targeted-at-self: idCosLeaderA, idSelf, idNiumaA.
	gotA := listIDs(f.leaderA, map[string]any{})
	for _, id := range []string{idCosLeaderA, idSelf, idNiumaA} {
		if !gotA[id] {
			t.Errorf("leader A should see %s", id)
		}
	}
	if gotA[idCosLeaderB] {
		t.Errorf("leader A must not see another leader's watchdog")
	}
	// Niuma A sees only the watchdog targeting it.
	gotN := listIDs(f.niumaA, map[string]any{})
	if len(gotN) != 1 || !gotN[idNiumaA] {
		t.Fatalf("niuma A sees %v, want only %s", gotN, idNiumaA)
	}
	// CoS can filter by target.
	gotFiltered := listIDs(f.cosID, map[string]any{"targetAgentId": f.leaderB})
	if len(gotFiltered) != 1 || !gotFiltered[idCosLeaderB] {
		t.Fatalf("cos filter target=leaderB = %v, want only %s", gotFiltered, idCosLeaderB)
	}
}

func TestWatchdogToolUpdatePauseResumeSchedule(t *testing.T) {
	f := newManagerFixture(t)
	env := f.env
	data, serr := env.callTool(f.cosID, "watchdog_create", map[string]any{
		"targetAgentId": f.leaderA, "message": "m", "cron": "0 9 * * *",
	})
	id := mustToolOK(t, data, serr)["watchdog"].(map[string]any)["id"].(string)

	// Pause.
	data, serr = env.callTool(f.cosID, "watchdog_update", map[string]any{"watchdogId": id, "paused": true})
	wd := mustToolOK(t, data, serr)["watchdog"].(map[string]any)
	if wd["status"] != shared.WatchdogPaused || wd["nextFireAt"] != nil && wd["nextFireAt"] != "" {
		t.Fatalf("paused watchdog = %v", wd)
	}
	// Resume.
	data, serr = env.callTool(f.cosID, "watchdog_update", map[string]any{"watchdogId": id, "paused": false})
	wd = mustToolOK(t, data, serr)["watchdog"].(map[string]any)
	if wd["status"] != shared.WatchdogActive || wd["nextFireAt"] == nil || wd["nextFireAt"] == "" {
		t.Fatalf("resumed watchdog = %v", wd)
	}
	// Change schedule + message.
	data, serr = env.callTool(f.cosID, "watchdog_update", map[string]any{
		"watchdogId": id, "cron": "30 10 * * *", "message": "new message",
	})
	wd = mustToolOK(t, data, serr)["watchdog"].(map[string]any)
	if wd["schedule"] != "30 10 * * *" || wd["message"] != "new message" {
		t.Fatalf("updated watchdog = %v", wd)
	}
	if wd["nextFireAt"] == nil || wd["nextFireAt"] == "" {
		t.Fatalf("nextFireAt not recomputed after schedule change: %v", wd)
	}

	// Missing watchdog -> NOT_FOUND.
	_, serr = env.callTool(f.cosID, "watchdog_update", map[string]any{"watchdogId": "wd-missing", "message": "x"})
	wantToolErr(t, serr, shared.CodeNotFound)

	// Niuma update -> FORBIDDEN (even for a watchdog targeting it).
	_, serr = env.callTool(f.niumaA, "watchdog_update", map[string]any{"watchdogId": id, "message": "x"})
	wantToolErr(t, serr, shared.CodeForbidden)
}

func TestWatchdogToolLeaderCannotManageOthersAndCancelIdempotent(t *testing.T) {
	f := newManagerFixture(t)
	env := f.env
	// CoS creates a watchdog for leader A.
	data, serr := env.callTool(f.cosID, "watchdog_create", map[string]any{
		"targetAgentId": f.leaderA, "message": "m", "cron": "0 9 * * *",
	})
	cosWD := mustToolOK(t, data, serr)["watchdog"].(map[string]any)["id"].(string)

	// Leader A cannot update or cancel a CoS-created watchdog (not its creator).
	_, serr = env.callTool(f.leaderA, "watchdog_update", map[string]any{"watchdogId": cosWD, "message": "x"})
	wantToolErr(t, serr, shared.CodeForbidden)
	_, serr = env.callTool(f.leaderA, "watchdog_cancel", map[string]any{"watchdogId": cosWD})
	wantToolErr(t, serr, shared.CodeForbidden)

	// Leader A creates its own; can cancel it, and cancel is idempotent.
	data, serr = env.callTool(f.leaderA, "watchdog_create", map[string]any{
		"targetAgentId": f.leaderA, "message": "m", "cron": "0 9 * * *",
	})
	ownWD := mustToolOK(t, data, serr)["watchdog"].(map[string]any)["id"].(string)
	data, serr = env.callTool(f.leaderA, "watchdog_cancel", map[string]any{"watchdogId": ownWD})
	cancel := mustToolOK(t, data, serr)
	if cancel["cancelled"] != true || cancel["watchdogId"] != ownWD {
		t.Fatalf("cancel result = %v", cancel)
	}
	// Repeat cancel: still cancelled:true, no second audit row.
	before := watchdogAuditActions(t, env, ownWD)["watchdog.cancel"]
	data, serr = env.callTool(f.leaderA, "watchdog_cancel", map[string]any{"watchdogId": ownWD})
	mustToolOK(t, data, serr)
	after := watchdogAuditActions(t, env, ownWD)["watchdog.cancel"]
	if before != 1 || after != 1 {
		t.Fatalf("watchdog.cancel audits = %d -> %d, want 1 (idempotent no-op writes no audit)", before, after)
	}

	// Niuma cancel -> FORBIDDEN.
	_, serr = env.callTool(f.niumaA, "watchdog_cancel", map[string]any{"watchdogId": ownWD})
	wantToolErr(t, serr, shared.CodeForbidden)
}

func TestWatchdogToolAudits(t *testing.T) {
	f := newManagerFixture(t)
	env := f.env
	data, serr := env.callTool(f.leaderA, "watchdog_create", map[string]any{
		"targetAgentId": f.leaderA, "message": "m", "cron": "0 9 * * *",
	})
	id := mustToolOK(t, data, serr)["watchdog"].(map[string]any)["id"].(string)
	if _, serr := env.callTool(f.leaderA, "watchdog_update", map[string]any{"watchdogId": id, "message": "m2"}); serr != nil {
		t.Fatalf("update: %v", serr)
	}
	if _, serr := env.callTool(f.leaderA, "watchdog_cancel", map[string]any{"watchdogId": id}); serr != nil {
		t.Fatalf("cancel: %v", serr)
	}

	entries, err := env.store.ListAuditEntriesByTargets(context.Background(), []string{id}, 100)
	if err != nil {
		t.Fatalf("list audits: %v", err)
	}
	actions := map[string]int{}
	for _, e := range entries {
		actions[e.Action]++
		if e.ActorID != f.leaderA {
			t.Errorf("audit %s actor = %q, want %q", e.Action, e.ActorID, f.leaderA)
		}
		if strings.Contains(string(e.Detail), "agw_") {
			t.Errorf("audit %s detail leaked a secret: %s", e.Action, e.Detail)
		}
	}
	for _, want := range []string{"watchdog.create", "watchdog.update", "watchdog.cancel"} {
		if actions[want] != 1 {
			t.Errorf("audit %s count = %d, want 1", want, actions[want])
		}
	}
}
