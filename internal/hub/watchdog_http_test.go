package hub

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestWatchdogHTTPAuthAndValidation(t *testing.T) {
	e := newWatchdogCallbackEnv(t)
	leaderID, leaderToken, _ := e.createLeader("Leader H", "fake", "")

	// No boss token -> 401.
	if status, _ := e.do(http.MethodGet, "/api/v1/watchdogs", "", nil); status != http.StatusUnauthorized {
		t.Fatalf("no-token GET status = %d, want 401", status)
	}
	if status, _ := e.do(http.MethodPost, "/api/v1/watchdogs", "", map[string]any{}); status != http.StatusUnauthorized {
		t.Fatalf("no-token POST status = %d, want 401", status)
	}
	// Agent token (not boss) -> 403.
	if status, _ := e.do(http.MethodGet, "/api/v1/watchdogs", leaderToken, nil); status != http.StatusForbidden {
		t.Fatalf("agent-token GET status = %d, want 403", status)
	}

	// Invalid create bodies -> 400.
	if status, _ := e.do(http.MethodPost, "/api/v1/watchdogs", e.boss, map[string]any{
		"message": "m", "cron": "0 9 * * *", // missing targetAgentId
	}); status != http.StatusBadRequest {
		t.Fatalf("missing target status = %d, want 400", status)
	}
	if status, _ := e.do(http.MethodPost, "/api/v1/watchdogs", e.boss, map[string]any{
		"targetAgentId": leaderID, "message": "m", "cron": "not a cron",
	}); status != http.StatusBadRequest {
		t.Fatalf("invalid cron status = %d, want 400", status)
	}

	// Unknown id on PATCH/DELETE -> 404.
	if status, _ := e.do(http.MethodPatch, "/api/v1/watchdogs/wd-missing", e.boss, map[string]any{"message": "x"}); status != http.StatusNotFound {
		t.Fatalf("PATCH unknown status = %d, want 404", status)
	}
	if status, _ := e.do(http.MethodDelete, "/api/v1/watchdogs/wd-missing", e.boss, nil); status != http.StatusNotFound {
		t.Fatalf("DELETE unknown status = %d, want 404", status)
	}
}

func TestWatchdogHTTPCreateListUpdateDelete(t *testing.T) {
	e := newWatchdogCallbackEnv(t)
	leaderID, _, _ := e.createLeader("Leader HTTP", "fake", "")

	// Create a schedule watchdog.
	status, resp := e.do(http.MethodPost, "/api/v1/watchdogs", e.boss, map[string]any{
		"targetAgentId": leaderID, "message": "daily check", "cron": "0 9 * * *",
	})
	if status != http.StatusOK {
		t.Fatalf("create schedule status = %d resp=%v", status, resp)
	}
	data := resp["data"].(map[string]any)
	sched := data["watchdog"].(map[string]any)
	schedID := sched["id"].(string)
	if sched["trigger"] != shared.WatchdogTriggerSchedule {
		t.Fatalf("schedule trigger = %v", sched["trigger"])
	}
	if _, hasSecret := data["secret"]; hasSecret {
		t.Fatalf("schedule watchdog must not return a secret")
	}

	// Create a callback watchdog (returns secret + callbackUrl once).
	status, resp = e.do(http.MethodPost, "/api/v1/watchdogs", e.boss, map[string]any{
		"targetAgentId": leaderID, "message": "ci done",
	})
	if status != http.StatusOK {
		t.Fatalf("create callback status = %d resp=%v", status, resp)
	}
	data = resp["data"].(map[string]any)
	secret, _ := data["secret"].(string)
	if !strings.HasPrefix(secret, "agw_") {
		t.Fatalf("callback secret = %q, want agw_ prefix", secret)
	}
	if cbURL, _ := data["callbackUrl"].(string); cbURL == "" {
		t.Fatalf("callbackUrl missing from create response")
	}
	cbID := data["watchdog"].(map[string]any)["id"].(string)

	// List returns both; no secret/hash leaks.
	status, resp = e.do(http.MethodGet, "/api/v1/watchdogs", e.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("list status = %d", status)
	}
	list := resp["data"].(map[string]any)["watchdogs"].([]any)
	if len(list) != 2 {
		t.Fatalf("list count = %d, want 2", len(list))
	}
	if strings.Contains(mustJSON(t, resp), "secret") || strings.Contains(mustJSON(t, resp), "callbackSecretHash") {
		t.Fatalf("list response leaked a secret/hash: %s", mustJSON(t, resp))
	}
	// Filter by target.
	status, resp = e.do(http.MethodGet, "/api/v1/watchdogs?targetAgentId="+leaderID, e.boss, nil)
	if status != http.StatusOK || len(resp["data"].(map[string]any)["watchdogs"].([]any)) != 2 {
		t.Fatalf("filtered list status=%d resp=%v", status, resp)
	}
	status, resp = e.do(http.MethodGet, "/api/v1/watchdogs?targetAgentId=someone-else", e.boss, nil)
	if status != http.StatusOK || len(resp["data"].(map[string]any)["watchdogs"].([]any)) != 0 {
		t.Fatalf("filter-miss list status=%d resp=%v", status, resp)
	}

	// PATCH: pause, then change cron + message.
	status, resp = e.do(http.MethodPatch, "/api/v1/watchdogs/"+schedID, e.boss, map[string]any{"paused": true})
	if status != http.StatusOK {
		t.Fatalf("PATCH pause status = %d resp=%v", status, resp)
	}
	wd := resp["data"].(map[string]any)["watchdog"].(map[string]any)
	if wd["status"] != shared.WatchdogPaused {
		t.Fatalf("paused status = %v", wd["status"])
	}
	status, resp = e.do(http.MethodPatch, "/api/v1/watchdogs/"+schedID, e.boss, map[string]any{
		"paused": false, "cron": "15 8 * * *", "message": "morning",
	})
	if status != http.StatusOK {
		t.Fatalf("PATCH resume status = %d resp=%v", status, resp)
	}
	wd = resp["data"].(map[string]any)["watchdog"].(map[string]any)
	if wd["status"] != shared.WatchdogActive || wd["schedule"] != "15 8 * * *" || wd["message"] != "morning" {
		t.Fatalf("updated watchdog = %v", wd)
	}

	// DELETE is idempotent.
	for i := 0; i < 2; i++ {
		status, resp = e.do(http.MethodDelete, "/api/v1/watchdogs/"+schedID, e.boss, nil)
		if status != http.StatusOK {
			t.Fatalf("DELETE #%d status = %d resp=%v", i, status, resp)
		}
		d := resp["data"].(map[string]any)
		if d["watchdogId"] != schedID || d["cancelled"] != true {
			t.Fatalf("DELETE #%d result = %v", i, d)
		}
	}

	// Audits: create/update/cancel for the schedule watchdog, all actor boss.
	entries, err := e.store.ListAuditEntriesByTargets(context.Background(), []string{schedID}, 100)
	if err != nil {
		t.Fatalf("list audits: %v", err)
	}
	actions := map[string]int{}
	for _, entry := range entries {
		actions[entry.Action]++
		if entry.ActorID != shared.BossMemberID {
			t.Errorf("audit %s actor = %q, want boss", entry.Action, entry.ActorID)
		}
	}
	// One create, two PATCH updates (pause, then resume+schedule), one cancel
	// (the second DELETE is an idempotent no-op that writes no audit).
	for want, n := range map[string]int{"watchdog.create": 1, "watchdog.update": 2, "watchdog.cancel": 1} {
		if actions[want] != n {
			t.Errorf("audit %s count = %d, want %d", want, actions[want], n)
		}
	}

	// The callback watchdog is still usable through the callback endpoint.
	if status, resp, _ := e.doWatchdogCallback(cbID, secret, "", "ok"); status != http.StatusOK {
		t.Fatalf("callback after HTTP create status = %d resp=%v", status, resp)
	}
}
