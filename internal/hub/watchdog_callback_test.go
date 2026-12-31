package hub

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/shared"
)

func newWatchdogCallbackEnv(t *testing.T) *testEnv {
	t.Helper()
	return newTestEnvOpts(t, func(d *app.Deps) {
		// Keep the background scheduler from firing anything during the test.
		d.WatchdogTickInterval = time.Hour
	})
}

func (e *testEnv) createCallbackWatchdog(target string) (id, secret string) {
	e.t.Helper()
	res, err := e.app.CreateWatchdog(context.Background(), app.WatchdogCreateInput{
		Name: "ci result", CreatedBy: "cos", TargetAgentID: target,
		Trigger: shared.WatchdogTriggerCallback, Message: "ci finished",
	})
	if err != nil {
		e.t.Fatalf("CreateWatchdog: %v", err)
	}
	return res.Watchdog.ID, res.Secret
}

func (e *testEnv) doWatchdogCallback(watchdogID, secret, idemKey, body string) (status int, resp map[string]any, retryAfter string) {
	e.t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.server.URL+"/api/v1/watchdogs/"+watchdogID+"/callback", strings.NewReader(body))
	if err != nil {
		e.t.Fatalf("new callback request: %v", err)
	}
	if secret != "" {
		req.Header.Set("X-Watchdog-Secret", secret)
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	return e.sendCallback(req)
}

func (e *testEnv) sendCallback(req *http.Request) (status int, resp map[string]any, retryAfter string) {
	e.t.Helper()
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("do callback request: %v", err)
	}
	defer func() { _ = r.Body.Close() }()
	raw, _ := io.ReadAll(r.Body)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &resp)
	}
	return r.StatusCode, resp, r.Header.Get("Retry-After")
}

func watchdogNoticesFor(t *testing.T, e *testEnv, agentID string) []shared.Notice {
	t.Helper()
	list, err := e.store.ListNotices(context.Background(), agentID, "", 100)
	if err != nil {
		t.Fatalf("ListNotices(%s): %v", agentID, err)
	}
	out := []shared.Notice{}
	for _, n := range list {
		if n.Kind == shared.NoticeKindWatchdogFired {
			out = append(out, n)
		}
	}
	return out
}

func firedData(t *testing.T, resp map[string]any) (watchdogID string, fired bool) {
	t.Helper()
	data, _ := resp["data"].(map[string]any)
	if data == nil {
		t.Fatalf("response has no data: %v", resp)
	}
	id, _ := data["watchdogId"].(string)
	f, _ := data["fired"].(bool)
	return id, f
}

func TestWatchdogCallbackFiresAndRecordsNotice(t *testing.T) {
	e := newWatchdogCallbackEnv(t)
	id, secret := e.createCallbackWatchdog("leader-a")

	status, resp, _ := e.doWatchdogCallback(id, secret, "", "build 42 succeeded")
	if status != http.StatusOK {
		t.Fatalf("status = %d body=%v, want 200", status, resp)
	}
	gotID, fired := firedData(t, resp)
	if gotID != id || !fired {
		t.Fatalf("callback result = id:%q fired:%v, want %q true", gotID, fired, id)
	}

	notices := watchdogNoticesFor(t, e, "leader-a")
	if len(notices) != 1 {
		t.Fatalf("watchdog notices = %d, want 1", len(notices))
	}
	var payload map[string]any
	if err := json.Unmarshal(notices[0].Payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload["trigger"] != "callback" || payload["fireCount"] != float64(1) {
		t.Fatalf("payload = %v", payload)
	}
	if summary, _ := payload["summary"].(string); !strings.Contains(summary, "build 42") {
		t.Fatalf("callback summary = %q, want it carried in the payload", summary)
	}

	// The watchdog stays active after a callback fire and increments fireCount.
	wd, ok, err := e.store.GetWatchdog(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("GetWatchdog ok=%v err=%v", ok, err)
	}
	if wd.Status != shared.WatchdogActive || wd.FireCount != 1 {
		t.Fatalf("after callback fire: %+v", wd)
	}

	// Second callback with a new event fires again.
	status, resp, _ = e.doWatchdogCallback(id, secret, "", "build 43 succeeded")
	if status != http.StatusOK {
		t.Fatalf("second status = %d body=%v, want 200", status, resp)
	}
	if _, fired := firedData(t, resp); !fired {
		t.Fatalf("second callback fired = false, want true")
	}
}

func TestWatchdogCallbackSecretViaQuery(t *testing.T) {
	e := newWatchdogCallbackEnv(t)
	id, secret := e.createCallbackWatchdog("leader-a")
	req, err := http.NewRequest(http.MethodPost, e.server.URL+"/api/v1/watchdogs/"+id+"/callback?secret="+secret, strings.NewReader("ok"))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	status, resp, _ := e.sendCallback(req)
	if status != http.StatusOK {
		t.Fatalf("status = %d body=%v, want 200", status, resp)
	}
	if _, fired := firedData(t, resp); !fired {
		t.Fatalf("query-secret callback fired = false, want true")
	}
}

func TestWatchdogCallbackUnknownAndWrongSecret(t *testing.T) {
	e := newWatchdogCallbackEnv(t)
	id, secret := e.createCallbackWatchdog("leader-a")

	// Unknown id -> 404.
	if status, resp, _ := e.doWatchdogCallback("wd-missing", secret, "", ""); status != http.StatusNotFound {
		t.Fatalf("unknown id status = %d body=%v, want 404", status, resp)
	}
	// Wrong secret -> 401.
	if status, resp, _ := e.doWatchdogCallback(id, "agw_wrong", "", ""); status != http.StatusUnauthorized {
		t.Fatalf("wrong secret status = %d body=%v, want 401", status, resp)
	}
	// Missing secret -> 401.
	if status, resp, _ := e.doWatchdogCallback(id, "", "", ""); status != http.StatusUnauthorized {
		t.Fatalf("missing secret status = %d body=%v, want 401", status, resp)
	}
	// A non-callback watchdog has no callback endpoint -> 404.
	sched, err := e.app.CreateWatchdog(context.Background(), app.WatchdogCreateInput{
		Name: "sched", CreatedBy: "cos", TargetAgentID: "leader-a",
		Trigger: shared.WatchdogTriggerSchedule, Schedule: "0 9 * * *", Message: "m",
	})
	if err != nil {
		t.Fatalf("create schedule watchdog: %v", err)
	}
	if status, resp, _ := e.doWatchdogCallback(sched.Watchdog.ID, secret, "", ""); status != http.StatusNotFound {
		t.Fatalf("non-callback watchdog status = %d body=%v, want 404", status, resp)
	}
}

func TestWatchdogCallbackBodyTooLarge(t *testing.T) {
	e := newWatchdogCallbackEnv(t)
	id, secret := e.createCallbackWatchdog("leader-a")
	big := strings.Repeat("x", 4<<10+16)
	status, resp, _ := e.doWatchdogCallback(id, secret, "", big)
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status = %d body=%v, want 413", status, resp)
	}
	if notices := watchdogNoticesFor(t, e, "leader-a"); len(notices) != 0 {
		t.Fatalf("oversized callback must not fire")
	}
}

func TestWatchdogCallbackNotActive(t *testing.T) {
	e := newWatchdogCallbackEnv(t)
	id, secret := e.createCallbackWatchdog("leader-a")
	paused := shared.WatchdogPaused
	if _, err := e.app.UpdateWatchdog(context.Background(), app.WatchdogUpdateInput{ID: id, Status: &paused}); err != nil {
		t.Fatalf("pause watchdog: %v", err)
	}
	status, resp, _ := e.doWatchdogCallback(id, secret, "", "")
	if status != http.StatusConflict {
		t.Fatalf("paused watchdog status = %d body=%v, want 409", status, resp)
	}
	if notices := watchdogNoticesFor(t, e, "leader-a"); len(notices) != 0 {
		t.Fatalf("paused callback must not fire")
	}
}

func TestWatchdogCallbackIdempotency(t *testing.T) {
	e := newWatchdogCallbackEnv(t)
	id, secret := e.createCallbackWatchdog("leader-a")

	status, resp, _ := e.doWatchdogCallback(id, secret, "idem-1", "first")
	if status != http.StatusOK {
		t.Fatalf("first status = %d body=%v", status, resp)
	}
	if _, fired := firedData(t, resp); !fired {
		t.Fatalf("first fired = false, want true")
	}
	// Same Idempotency-Key replays without firing again.
	status, resp, _ = e.doWatchdogCallback(id, secret, "idem-1", "first")
	if status != http.StatusOK {
		t.Fatalf("replay status = %d body=%v", status, resp)
	}
	if _, fired := firedData(t, resp); fired {
		t.Fatalf("replay fired = true, want false")
	}
	if notices := watchdogNoticesFor(t, e, "leader-a"); len(notices) != 1 {
		t.Fatalf("notices after replay = %d, want 1", len(notices))
	}
	wd, _, _ := e.store.GetWatchdog(context.Background(), id)
	if wd.FireCount != 1 {
		t.Fatalf("fireCount after replay = %d, want 1", wd.FireCount)
	}

	// A different key fires again.
	status, resp, _ = e.doWatchdogCallback(id, secret, "idem-2", "second")
	if status != http.StatusOK {
		t.Fatalf("second key status = %d body=%v", status, resp)
	}
	if _, fired := firedData(t, resp); !fired {
		t.Fatalf("different key fired = false, want true")
	}
}

func TestWatchdogCallbackRateLimit(t *testing.T) {
	e := newWatchdogCallbackEnv(t)
	id, secret := e.createCallbackWatchdog("leader-a")
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e.hub.wdCbNow = func() time.Time { return base }
	e.hub.wdCbRateLimit = 2
	e.hub.wdCbRateWindow = time.Minute

	for i := 0; i < 2; i++ {
		if status, resp, _ := e.doWatchdogCallback(id, secret, "", ""); status != http.StatusOK {
			t.Fatalf("call %d status = %d body=%v, want 200", i, status, resp)
		}
	}
	status, resp, retryAfter := e.doWatchdogCallback(id, secret, "", "")
	if status != http.StatusTooManyRequests {
		t.Fatalf("over-limit status = %d body=%v, want 429", status, resp)
	}
	if retryAfter == "" {
		t.Fatalf("429 must include Retry-After header")
	}

	// Advancing past the window allows requests again.
	e.hub.wdCbNow = func() time.Time { return base.Add(2 * time.Minute) }
	if status, resp, _ := e.doWatchdogCallback(id, secret, "", ""); status != http.StatusOK {
		t.Fatalf("after window status = %d body=%v, want 200", status, resp)
	}
}
