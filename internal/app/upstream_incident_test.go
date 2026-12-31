package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

// pinUpstreamIncidentDebounce shrinks the lone-episode debounce for tests.
func pinUpstreamIncidentDebounce(t *testing.T, d time.Duration) {
	t.Helper()
	prev := upstreamIncidentDebounce
	upstreamIncidentDebounce = d
	t.Cleanup(func() { upstreamIncidentDebounce = prev })
}

// pinUpstreamIncidentClock pins the incident window clock.
func pinUpstreamIncidentClock(t *testing.T, now time.Time) {
	t.Helper()
	prev := upstreamIncidentNow
	upstreamIncidentNow = func() time.Time { return now }
	t.Cleanup(func() { upstreamIncidentNow = prev })
}

// newUpstreamIncidentEnv seeds a CoS, one Leader and n niumas (one per model
// entry). Agents created with the same model share node + effective provider +
// model, i.e. one upstream incident group.
func newUpstreamIncidentEnv(t *testing.T, models ...string) (env *appEnv, cosID, leaderID string, niumaIDs []string) {
	t.Helper()
	ctx := context.Background()
	env = newAppEnv(t)
	cosID, _ = env.seedCoS()
	leaderID, _, _ = env.createLeader("周")
	startIdle(t, env, leaderID)
	for i, model := range models {
		res, err := env.app.CreateNiuma(ctx, leaderID, shared.WorkerCreateInput{
			Name: "小周" + string(rune('A'+i)), Runtime: shared.RuntimeFake, Model: model,
		}, shared.BossMemberID)
		if err != nil {
			t.Fatalf("create niuma %d: %v", i, err)
		}
		niumaIDs = append(niumaIDs, res.Agent.ID)
	}
	return env, cosID, leaderID, niumaIDs
}

const upstreamEpisodeDetail = "UPSTREAM_UNAVAILABLE: 503 no healthy upstream (upstream_status=503)"

func recordUpstreamEpisode(t *testing.T, env *appEnv, agentID string) {
	t.Helper()
	if _, created := env.app.recordErrorEpisode(context.Background(), agentID, upstreamEpisodeDetail, "UPSTREAM_UNAVAILABLE"); !created {
		t.Fatalf("recordErrorEpisode(%s) did not open an episode", agentID)
	}
}

func decodeNoticePayload(t *testing.T, n shared.Notice) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal(n.Payload, &payload); err != nil {
		t.Fatalf("decode notice payload: %v", err)
	}
	return payload
}

func payloadStringList(t *testing.T, payload map[string]any, key string) []string {
	t.Helper()
	raw, ok := payload[key].([]any)
	if !ok {
		t.Fatalf("payload[%s] is not an array: %v", key, payload[key])
	}
	out := make([]string, 0, len(raw))
	for _, v := range raw {
		s, _ := v.(string)
		out = append(out, s)
	}
	return out
}

func hasString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// Two agents on the same node+provider+model failing within the window
// collapse into exactly one aggregated upstream incident notice (CoS + the
// affected Leader), listing both agents; the held per-agent notices never
// flush afterwards.
func TestUpstreamIncidentAggregatesTwoAgentsIntoOneNotice(t *testing.T) {
	pinUpstreamIncidentDebounce(t, 150*time.Millisecond)
	env, cosID, leaderID, ids := newUpstreamIncidentEnv(t, "deepseek-v4.1-flash", "deepseek-v4.1-flash")

	recordUpstreamEpisode(t, env, ids[0])
	if got := len(agentErrorNotices(t, env, cosID)); got != 0 {
		t.Fatalf("first upstream episode sent %d notice(s) immediately, want it held for the debounce", got)
	}
	recordUpstreamEpisode(t, env, ids[1])

	notices := agentErrorNotices(t, env, cosID)
	if len(notices) != 1 {
		t.Fatalf("CoS upstream incident notices = %d, want 1 aggregated notice", len(notices))
	}
	payload := decodeNoticePayload(t, notices[0])
	if payload["aggregated"] != true {
		t.Fatalf("aggregated notice payload missing aggregated=true: %v", payload)
	}
	if payload["kind"] != "upstream_unavailable" || payload["code"] != runtime.CodeUpstreamUnavailable {
		t.Fatalf("aggregated notice kind/code = %v/%v, want upstream_unavailable/%s",
			payload["kind"], payload["code"], runtime.CodeUpstreamUnavailable)
	}
	if got, want := payloadStringList(t, payload, "agentIds"), ids; len(got) != 2 || !hasString(got, want[0]) || !hasString(got, want[1]) {
		t.Fatalf("aggregated notice agentIds = %v, want both %v", got, want)
	}
	names := payloadStringList(t, payload, "agentNames")
	if len(names) != 2 || !hasString(names, "小周A") || !hasString(names, "小周B") {
		t.Fatalf("aggregated notice agentNames = %v, want 小周A and 小周B", names)
	}
	if payload["provider"] != "test-provider" || payload["model"] != "deepseek-v4.1-flash" {
		t.Fatalf("aggregated notice provider/model = %v/%v, want test-provider/deepseek-v4.1-flash",
			payload["provider"], payload["model"])
	}
	if payload["windowMinutes"] != float64(10) {
		t.Fatalf("aggregated notice windowMinutes = %v, want 10", payload["windowMinutes"])
	}
	if firstAt, _ := payload["firstAt"].(string); firstAt == "" {
		t.Fatalf("aggregated notice missing firstAt: %v", payload)
	}
	if hint, _ := payload["hint"].(string); !strings.Contains(hint, "upstreamIncidents") {
		t.Fatalf("CoS aggregated hint should point at agent_list upstreamIncidents: %s", hint)
	}

	leaderNotices := agentErrorNotices(t, env, leaderID)
	if len(leaderNotices) != 1 {
		t.Fatalf("Leader notice count = %d, want 1 aggregated notice", len(leaderNotices))
	}
	leaderPayload := decodeNoticePayload(t, leaderNotices[0])
	if leaderPayload["aggregated"] != true {
		t.Fatalf("Leader notice is not the aggregated incident notice: %v", leaderPayload)
	}
	if hint, _ := leaderPayload["hint"].(string); !strings.Contains(hint, "上游") {
		t.Fatalf("Leader aggregated hint missing upstream branch: %s", hint)
	}

	// The held per-agent notices must never flush after the debounce.
	time.Sleep(350 * time.Millisecond)
	if got := len(agentErrorNotices(t, env, cosID)); got != 1 {
		t.Fatalf("CoS notices after debounce = %d, want still 1", got)
	}
	if got := len(agentErrorNotices(t, env, leaderID)); got != 1 {
		t.Fatalf("Leader notices after debounce = %d, want still 1", got)
	}
}

// A lone upstream failure still produces the single per-agent notice once the
// debounce elapses (CoS + its Leader), with the W1 upstream hint.
func TestUpstreamIncidentSingleAgentStillGetsOneNotice(t *testing.T) {
	pinUpstreamIncidentDebounce(t, 60*time.Millisecond)
	env, cosID, leaderID, ids := newUpstreamIncidentEnv(t, "deepseek-v4.1-flash")

	recordUpstreamEpisode(t, env, ids[0])
	if got := len(agentErrorNotices(t, env, cosID)); got != 0 {
		t.Fatalf("lone upstream episode sent %d notice(s) before the debounce", got)
	}
	for name, recipient := range map[string]string{"leader": leaderID, "cos": cosID} {
		waitUntil(t, "single upstream notice for "+name, func() bool {
			return len(agentErrorNotices(t, env, recipient)) == 1
		})
		payload := decodeNoticePayload(t, agentErrorNotices(t, env, recipient)[0])
		if agg, _ := payload["aggregated"].(bool); agg {
			t.Fatalf("%s notice unexpectedly aggregated: %v", name, payload)
		}
		if payload["agentId"] != ids[0] || payload["kind"] != "upstream_unavailable" {
			t.Fatalf("%s notice agentId/kind = %v/%v, want %s/upstream_unavailable",
				name, payload["agentId"], payload["kind"], ids[0])
		}
		if hint, _ := payload["hint"].(string); !strings.Contains(hint, "上游") {
			t.Fatalf("%s notice hint missing the W1 upstream branch: %s", name, hint)
		}
	}
}

// Two upstream episodes older than the 10m window do not aggregate.
func TestUpstreamIncidentOutsideWindowDoesNotAggregate(t *testing.T) {
	pinUpstreamIncidentDebounce(t, 60*time.Millisecond)
	env, cosID, _, ids := newUpstreamIncidentEnv(t, "deepseek-v4.1-flash", "deepseek-v4.1-flash")
	// The episodes are written with the real clock; pin the window clock 30m
	// ahead so they fall outside the 10m window.
	pinUpstreamIncidentClock(t, time.Now().UTC().Add(30*time.Minute))

	recordUpstreamEpisode(t, env, ids[0])
	recordUpstreamEpisode(t, env, ids[1])
	waitUntil(t, "two single upstream notices", func() bool {
		return len(agentErrorNotices(t, env, cosID)) == 2
	})
	for _, n := range agentErrorNotices(t, env, cosID) {
		payload := decodeNoticePayload(t, n)
		if agg, _ := payload["aggregated"].(bool); agg {
			t.Fatalf("out-of-window episodes aggregated: %v", payload)
		}
	}
}

// Different models are different groups: no aggregation.
func TestUpstreamIncidentDifferentModelDoesNotAggregate(t *testing.T) {
	pinUpstreamIncidentDebounce(t, 60*time.Millisecond)
	env, cosID, _, ids := newUpstreamIncidentEnv(t, "deepseek-v4.1-flash", "qwen3-coder")

	recordUpstreamEpisode(t, env, ids[0])
	recordUpstreamEpisode(t, env, ids[1])
	waitUntil(t, "two single upstream notices", func() bool {
		return len(agentErrorNotices(t, env, cosID)) == 2
	})
	for _, n := range agentErrorNotices(t, env, cosID) {
		payload := decodeNoticePayload(t, n)
		if agg, _ := payload["aggregated"].(bool); agg {
			t.Fatalf("different-model episodes aggregated: %v", payload)
		}
	}
}

// Inside the window a recipient gets at most one aggregated incident notice;
// the read-only impact surface still reports every affected agent.
func TestUpstreamIncidentNoticeRateLimitedWithinWindow(t *testing.T) {
	pinUpstreamIncidentDebounce(t, 150*time.Millisecond)
	env, cosID, _, ids := newUpstreamIncidentEnv(t,
		"deepseek-v4.1-flash", "deepseek-v4.1-flash", "deepseek-v4.1-flash")

	for _, id := range ids {
		recordUpstreamEpisode(t, env, id)
	}
	notices := agentErrorNotices(t, env, cosID)
	if len(notices) != 1 {
		t.Fatalf("CoS notices for 3-agent incident = %d, want 1 (window rate-limited)", len(notices))
	}
	time.Sleep(350 * time.Millisecond)
	if got := len(agentErrorNotices(t, env, cosID)); got != 1 {
		t.Fatalf("CoS notices after debounce = %d, want still 1", got)
	}
	views := env.app.upstreamIncidentViews(context.Background(), upstreamIncidentNow())
	if len(views) != 1 {
		t.Fatalf("upstreamIncidentViews = %d groups, want 1", len(views))
	}
	if views[0]["agentCount"] != 3 {
		t.Fatalf("upstream incident agentCount = %v, want 3", views[0]["agentCount"])
	}
}

// Non-upstream error kinds keep the immediate per-agent notice fan-out.
func TestNonUpstreamErrorNoticesUnchanged(t *testing.T) {
	pinUpstreamIncidentDebounce(t, 500*time.Millisecond)
	ctx := context.Background()
	env, cosID, _, ids := newUpstreamIncidentEnv(t, "deepseek-v4.1-flash", "deepseek-v4.1-flash")

	for _, id := range ids {
		if _, created := env.app.recordErrorEpisode(ctx, id, "model unavailable", runtime.CodeModelUnavailable); !created {
			t.Fatalf("recordErrorEpisode(%s) did not open an episode", id)
		}
	}
	if got := len(agentErrorNotices(t, env, cosID)); got != 2 {
		t.Fatalf("CoS model_unavailable notices = %d, want 2 immediate per-agent notices", got)
	}
}

// agent_list exposes the read-only upstream incident impact surface.
func TestAgentListExposesUpstreamIncidents(t *testing.T) {
	pinUpstreamIncidentDebounce(t, 150*time.Millisecond)
	env, cosID, _, ids := newUpstreamIncidentEnv(t, "deepseek-v4.1-flash", "deepseek-v4.1-flash")
	recordUpstreamEpisode(t, env, ids[0])
	recordUpstreamEpisode(t, env, ids[1])

	out, serr := env.callToolFull(cosID, "agent_list", map[string]any{})
	if serr != nil {
		t.Fatalf("agent_list: %v", serr)
	}
	m, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("agent_list result is not an object: %T", out)
	}
	raw, ok := m["upstreamIncidents"].([]any)
	if !ok {
		t.Fatalf("agent_list result missing upstreamIncidents array: %v", m)
	}
	if len(raw) != 1 {
		t.Fatalf("upstreamIncidents = %d groups, want 1", len(raw))
	}
	inc, ok := raw[0].(map[string]any)
	if !ok {
		t.Fatalf("upstreamIncidents[0] is not an object: %T", raw[0])
	}
	if inc["provider"] != "test-provider" || inc["model"] != "deepseek-v4.1-flash" {
		t.Fatalf("incident provider/model = %v/%v, want test-provider/deepseek-v4.1-flash",
			inc["provider"], inc["model"])
	}
	if inc["windowMinutes"] != float64(10) {
		t.Fatalf("incident windowMinutes = %v, want 10", inc["windowMinutes"])
	}
	if firstAt, _ := inc["firstAt"].(string); firstAt == "" {
		t.Fatalf("incident missing firstAt: %v", inc)
	}
	gotIDs := payloadStringList(t, inc, "agentIds")
	if len(gotIDs) != 2 || !hasString(gotIDs, ids[0]) || !hasString(gotIDs, ids[1]) {
		t.Fatalf("incident agentIds = %v, want both %v", gotIDs, ids)
	}
}
