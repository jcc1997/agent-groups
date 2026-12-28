package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/runtime"
)

func callTokenUsage(t *testing.T, env *appEnv, actorID string, args map[string]any) (map[string]any, *shared.Error) {
	t.Helper()
	raw, terr := env.callTool(actorID, "token_usage", args)
	if terr != nil {
		return nil, terr
	}
	out, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("token_usage result = %#v, want object", raw)
	}
	return out, nil
}

func waitTurnRecordEnds(t *testing.T, dir, agentID string, want int) []map[string]any {
	t.Helper()
	var ends []map[string]any
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		ends = ends[:0]
		files, _ := filepath.Glob(filepath.Join(dir, "logs", "turns", agentID, "*.jsonl"))
		for _, path := range files {
			raw, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
				if line == "" {
					continue
				}
				var rec map[string]any
				if json.Unmarshal([]byte(line), &rec) == nil && rec["phase"] == "end" {
					ends = append(ends, rec)
				}
			}
		}
		if len(ends) >= want {
			return ends
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("turn end records for %s = %d, want %d", agentID, len(ends), want)
	return nil
}

func waitTokenUsage(t *testing.T, env *appEnv, agentID string, want shared.TokenUsage) shared.AgentTokenUsage {
	t.Helper()
	var got shared.AgentTokenUsage
	waitUntil(t, "persisted token usage for "+agentID, func() bool {
		u, ok, err := env.store.GetAgentTokenUsage(context.Background(), agentID)
		if err != nil || !ok {
			return false
		}
		got = u
		return u.TokenUsage == want
	})
	return got
}

func assertRecordUsage(t *testing.T, label string, rec map[string]any, want map[string]float64) {
	t.Helper()
	raw, ok := rec["usage"].(map[string]any)
	if !ok {
		t.Fatalf("%s: turn record missing usage: %#v", label, rec)
	}
	cache, _ := raw["cache"].(map[string]any)
	flat := map[string]float64{
		"input": numValue(raw["input"]), "output": numValue(raw["output"]),
		"reasoning":  numValue(raw["reasoning"]),
		"cache.read": numValue(cache["read"]), "cache.write": numValue(cache["write"]),
	}
	for k, v := range want {
		if flat[k] != v {
			t.Fatalf("%s: usage[%s] = %v, want %v (full=%#v)", label, k, flat[k], v, raw)
		}
	}
}

func numValue(v any) float64 {
	f, _ := v.(float64)
	return f
}

// TestTokenUsageRecordedPerTurnTurnRecordDBAndRestart covers the local
// runtime.Event path: turn.finished usage lands in the turn end record, is
// accumulated in SQLite, survives a rebuilt App over the same DB, and turns
// without usage leave everything unchanged.
func TestTokenUsageRecordedPerTurnTurnRecordDBAndRestart(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("Usage Leader")
	ctx := context.Background()

	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID}
	env.rt.events <- runtime.Event{
		Type: runtime.EventTurnFinished, AgentID: leaderID, Status: "completed",
		Usage: map[string]any{
			"input": 100, "output": 30, "reasoning": 7,
			"cache": map[string]any{"read": 9, "write": 4},
		},
	}
	waitTokenUsage(t, env, leaderID, shared.TokenUsage{Input: 100, Output: 30, Reasoning: 7, CacheRead: 9, CacheWrite: 4})
	ends := waitTurnRecordEnds(t, env.dir, leaderID, 1)
	assertRecordUsage(t, "turn1", ends[0], map[string]float64{
		"input": 100, "output": 30, "reasoning": 7, "cache.read": 9, "cache.write": 4,
	})

	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID}
	env.rt.events <- runtime.Event{
		Type: runtime.EventTurnFinished, AgentID: leaderID, Status: "completed",
		Usage: map[string]any{
			"input": 50, "output": 20, "reasoning": 3,
			"cache": map[string]any{"read": 1, "write": 1},
		},
	}
	waitTokenUsage(t, env, leaderID, shared.TokenUsage{Input: 150, Output: 50, Reasoning: 10, CacheRead: 10, CacheWrite: 5})
	ends = waitTurnRecordEnds(t, env.dir, leaderID, 2)
	assertRecordUsage(t, "turn2", ends[1], map[string]float64{
		"input": 50, "output": 20, "reasoning": 3, "cache.read": 1, "cache.write": 1,
	})

	// A turn without usage writes no usage field and does not move totals.
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID}
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID, Status: "completed"}
	ends = waitTurnRecordEnds(t, env.dir, leaderID, 3)
	if _, ok := ends[2]["usage"]; ok {
		t.Fatalf("no-usage turn end record unexpectedly has usage: %#v", ends[2])
	}
	if u, _, err := env.store.GetAgentTokenUsage(ctx, leaderID); err != nil ||
		u.TokenUsage != (shared.TokenUsage{Input: 150, Output: 50, Reasoning: 10, CacheRead: 10, CacheWrite: 5}) {
		t.Fatalf("totals after no-usage turn = %+v err=%v", u, err)
	}

	// Simulated Hub restart: a rebuilt App over the same DB still serves the
	// persisted cumulative totals through token_usage.
	rebuilt := New(Deps{
		Store: env.store, Runtime: env.rt, DataDir: env.dir,
		MCPURL: "http://127.0.0.1:4517/mcp", MCPQPS: 10000,
	})
	rebuiltEnv := &appEnv{t: t, app: rebuilt, store: env.store, db: env.db, rt: env.rt, dir: env.dir}
	out, toolErr := callTokenUsage(t, rebuiltEnv, leaderID, map[string]any{})
	if toolErr != nil {
		t.Fatalf("token_usage after rebuild: %v", toolErr)
	}
	entry := singleTokenUsageAgent(t, out)
	if entry["agentId"] != leaderID || entry["name"] != "Usage Leader" ||
		numValue(entry["input"]) != 150 || numValue(entry["output"]) != 50 ||
		numValue(entry["reasoning"]) != 10 || numValue(entry["cacheRead"]) != 10 ||
		numValue(entry["cacheWrite"]) != 5 || entry["updatedAt"] == "" {
		t.Fatalf("rebuilt token_usage entry = %#v", entry)
	}
}

func singleTokenUsageAgent(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	raw, ok := out["agents"].([]any)
	if !ok || len(raw) != 1 {
		t.Fatalf("token_usage agents = %#v, want one entry", out["agents"])
	}
	entry, ok := raw[0].(map[string]any)
	if !ok {
		t.Fatalf("token_usage agent entry = %#v", raw[0])
	}
	return entry
}

// TestTokenUsageToolPermissionsAndShape covers the token_usage MCP tool
// permission matrix (CoS/Leader/Niuma), zero-value responses, listing only
// recorded agents for CoS, and its description/schema.
func TestTokenUsageToolPermissionsAndShape(t *testing.T) {
	spec := toolRegistry["token_usage"].spec
	for _, want := range []string{
		"只统计 token", "不统计金额",
		"按 agent 汇总", "不按 turn", "OpenCode/Claude/Codex/Pi/DSH", "未上报",
		`{"agents":[`, "单查", "agents 数组", "无记录", "0 值", "updatedAt",
		"CoS", "Leader", "Niuma", "FORBIDDEN",
	} {
		if !strings.Contains(spec.Description, want) {
			t.Fatalf("token_usage description missing %q: %s", want, spec.Description)
		}
	}
	for _, banned := range []string{"仅 OpenCode", "只有 OpenCode"} {
		if strings.Contains(spec.Description, banned) {
			t.Fatalf("token_usage description still claims %q: %s", banned, spec.Description)
		}
	}
	var schema struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
		AdditionalProperties bool `json:"additionalProperties"`
	}
	if err := json.Unmarshal(spec.InputSchema, &schema); err != nil {
		t.Fatalf("token_usage schema invalid: %v", err)
	}
	agentIDProp, ok := schema.Properties["agentId"]
	if !ok || schema.AdditionalProperties {
		t.Fatalf("token_usage schema = %#v, want optional agentId and no additions", schema)
	}
	for _, want := range []string{"agents", "单查"} {
		if !strings.Contains(agentIDProp.Description, want) {
			t.Fatalf("token_usage agentId description missing %q: %s", want, agentIDProp.Description)
		}
	}
	common := agents.CommonPrompt()
	for _, want := range []string{"`token_usage`", "{agents:[", "单查同形", "无记录返回 0"} {
		if !strings.Contains(common, want) {
			t.Fatalf("CommonPrompt token_usage overview missing %q", want)
		}
	}

	env := newAppEnv(t)
	leaderA, _, _ := env.createLeader("Leader A")
	leaderB, _, _ := env.createLeader("Leader B")
	leaderC, _, _ := env.createLeader("Leader C")
	cosID, _ := env.seedCoS()
	niumaA, _, _ := env.spawnWorker(leaderA, map[string]any{"name": "Worker A"})
	niumaB, _, _ := env.spawnWorker(leaderB, map[string]any{"name": "Worker B"})
	ctx := context.Background()
	seed := func(agentID string, input, output, reasoning, cacheRead, cacheWrite int64, at string) {
		if err := env.store.AddAgentTokenUsage(ctx, agentID, shared.TokenUsage{
			Input: input, Output: output, Reasoning: reasoning, CacheRead: cacheRead, CacheWrite: cacheWrite,
		}, at); err != nil {
			t.Fatalf("seed usage for %s: %v", agentID, err)
		}
	}
	at := "2026-12-27T00:00:00Z"
	seed(leaderA, 10, 1, 0, 0, 0, at)
	seed(leaderB, 30, 3, 0, 0, 0, at)
	seed(cosID, 50, 5, 0, 0, 0, at)
	seed(niumaA, 20, 2, 0, 0, 0, at)
	seed(niumaB, 40, 4, 0, 0, 0, at)

	// CoS omitted agentId: all recorded agents, with names, ordered by id;
	// recordless Leader C is omitted.
	out, toolErr := callTokenUsage(t, env, cosID, map[string]any{})
	if toolErr != nil {
		t.Fatalf("cos token_usage all: %v", toolErr)
	}
	list := out["agents"].([]any)
	if len(list) != 5 {
		t.Fatalf("cos all agents = %d, want 5: %#v", len(list), list)
	}
	ids := make([]string, 0, len(list))
	byID := map[string]map[string]any{}
	for _, raw := range list {
		entry := raw.(map[string]any)
		id := entry["agentId"].(string)
		ids = append(ids, id)
		byID[id] = entry
		if entry["name"] == "" {
			t.Fatalf("cos all entry missing name: %#v", entry)
		}
		if _, ok := entry["updatedAt"]; !ok {
			t.Fatalf("cos all entry missing updatedAt: %#v", entry)
		}
	}
	if !sort.StringsAreSorted(ids) {
		t.Fatalf("cos all agent order = %v, want sorted by agentId", ids)
	}
	for _, id := range []string{leaderA, leaderB, cosID, niumaA, niumaB} {
		if byID[id] == nil {
			t.Fatalf("cos all missing %s: %v", id, ids)
		}
	}
	if byID[leaderC] != nil {
		t.Fatalf("cos all must omit recordless agent %s", leaderC)
	}
	if byID[cosID]["name"] != "Old Humpy" || numValue(byID[cosID]["input"]) != 50 {
		t.Fatalf("cos all cos entry = %#v", byID[cosID])
	}

	// CoS can query any specific agent; a valid recordless agent returns zeros.
	out, toolErr = callTokenUsage(t, env, cosID, map[string]any{"agentId": niumaB})
	if toolErr != nil {
		t.Fatalf("cos token_usage niumaB: %v", toolErr)
	}
	entry := singleTokenUsageAgent(t, out)
	if entry["agentId"] != niumaB || entry["name"] != "Worker B" || numValue(entry["input"]) != 40 {
		t.Fatalf("cos niumaB entry = %#v", entry)
	}
	out, toolErr = callTokenUsage(t, env, cosID, map[string]any{"agentId": leaderC})
	if toolErr != nil {
		t.Fatalf("cos token_usage recordless: %v", toolErr)
	}
	entry = singleTokenUsageAgent(t, out)
	if entry["agentId"] != leaderC || entry["name"] != "Leader C" || entry["updatedAt"] != "" ||
		numValue(entry["input"]) != 0 || numValue(entry["output"]) != 0 || numValue(entry["reasoning"]) != 0 ||
		numValue(entry["cacheRead"]) != 0 || numValue(entry["cacheWrite"]) != 0 {
		t.Fatalf("cos recordless entry = %#v, want zero values", entry)
	}
	if _, toolErr := env.callTool(cosID, "token_usage", map[string]any{"agentId": "ag_missing"}); toolErr == nil || toolErr.Code != shared.CodeNotFound {
		t.Fatalf("cos unknown agent: want NOT_FOUND, got %v", toolErr)
	}

	// Leader: omitted = self; self or own niuma allowed; others FORBIDDEN.
	out, toolErr = callTokenUsage(t, env, leaderA, map[string]any{})
	if toolErr != nil {
		t.Fatalf("leader omitted: %v", toolErr)
	}
	if entry = singleTokenUsageAgent(t, out); entry["agentId"] != leaderA || numValue(entry["input"]) != 10 {
		t.Fatalf("leader omitted entry = %#v", entry)
	}
	for _, target := range []string{leaderA, niumaA} {
		out, toolErr = callTokenUsage(t, env, leaderA, map[string]any{"agentId": target})
		if toolErr != nil {
			t.Fatalf("leader query %s: %v", target, toolErr)
		}
		if entry = singleTokenUsageAgent(t, out); entry["agentId"] != target {
			t.Fatalf("leader query %s entry = %#v", target, entry)
		}
	}
	for _, target := range []string{leaderB, niumaB, cosID} {
		if _, toolErr := callTokenUsage(t, env, leaderA, map[string]any{"agentId": target}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
			t.Fatalf("leader query %s: want FORBIDDEN, got %v", target, toolErr)
		}
	}

	// Niuma: omitted/self allowed; everyone else FORBIDDEN.
	out, toolErr = callTokenUsage(t, env, niumaA, map[string]any{})
	if toolErr != nil {
		t.Fatalf("niuma omitted: %v", toolErr)
	}
	if entry = singleTokenUsageAgent(t, out); entry["agentId"] != niumaA || entry["name"] != "Worker A" || numValue(entry["input"]) != 20 {
		t.Fatalf("niuma omitted entry = %#v", entry)
	}
	if _, toolErr := env.callTool(niumaA, "token_usage", map[string]any{"agentId": niumaA}); toolErr != nil {
		t.Fatalf("niuma self: %v", toolErr)
	}
	for _, target := range []string{leaderA, niumaB, cosID} {
		if _, toolErr := env.callTool(niumaA, "token_usage", map[string]any{"agentId": target}); toolErr == nil || toolErr.Code != shared.CodeForbidden {
			t.Fatalf("niuma query %s: want FORBIDDEN, got %v", target, toolErr)
		}
	}
}

// TestTokenUsageFromMapClampsNegativeAndCachePrecedence covers hub-side
// validation: negative counters clamp to 0, nested cache values win over
// top-level fallbacks, and fallbacks still work when nested cache is absent.
func TestTokenUsageFromMapClampsNegativeAndCachePrecedence(t *testing.T) {
	got, ok := tokenUsageFromMap(map[string]any{
		"input": float64(-5), "output": float64(3), "reasoning": float64(-1),
		"cache":      map[string]any{"read": float64(-2), "write": float64(4)},
		"cacheRead":  float64(99),
		"cache_read": float64(98),
		"cacheWrite": float64(97),
	})
	if !ok {
		t.Fatalf("tokenUsageFromMap ok = false")
	}
	want := shared.TokenUsage{Input: 0, Output: 3, Reasoning: 0, CacheRead: 0, CacheWrite: 4}
	if got != want {
		t.Fatalf("tokenUsageFromMap = %+v, want %+v", got, want)
	}

	fallback, ok := tokenUsageFromMap(map[string]any{
		"input": float64(-7), "cacheRead": float64(5), "cache_read": float64(-6),
		"cacheWrite": float64(6),
	})
	if !ok {
		t.Fatalf("fallback tokenUsageFromMap ok = false")
	}
	want = shared.TokenUsage{Input: 0, CacheRead: 5, CacheWrite: 6}
	if fallback != want {
		t.Fatalf("fallback tokenUsageFromMap = %+v, want %+v", fallback, want)
	}

	clamped := clampUsageCounters(map[string]any{
		"input": float64(-5), "output": float64(3),
		"cache": map[string]any{"read": float64(-2), "write": float64(4)},
	})
	cache := clamped["cache"].(map[string]any)
	if numValue(clamped["input"]) != 0 || numValue(clamped["output"]) != 3 ||
		numValue(cache["read"]) != 0 || numValue(cache["write"]) != 4 {
		t.Fatalf("clampUsageCounters = %#v", clamped)
	}
}

// TestTokenUsageClampsNegativeTurnFinishedCounters verifies negative counters
// from turn.finished never reach the DB or the turn end record.
func TestTokenUsageClampsNegativeTurnFinishedCounters(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("Negative Usage")
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID}
	env.rt.events <- runtime.Event{
		Type: runtime.EventTurnFinished, AgentID: leaderID, Status: "completed",
		Usage: map[string]any{
			"input": -10, "output": -5, "reasoning": -2,
			"cache": map[string]any{"read": -1, "write": -3},
		},
	}
	waitTokenUsage(t, env, leaderID, shared.TokenUsage{})
	ends := waitTurnRecordEnds(t, env.dir, leaderID, 1)
	assertRecordUsage(t, "negative turn", ends[0], map[string]float64{
		"input": 0, "output": 0, "reasoning": 0, "cache.read": 0, "cache.write": 0,
	})
}

// TestTokenUsageFromNodeEventTurnRecordAndDB covers the node WebSocket path:
// nodewire.AgentEvent.Usage -> runtime.Event.Usage -> turn end record + DB
// cumulative upsert; legacy node events without usage are tolerated.
func TestTokenUsageFromNodeEventTurnRecordAndDB(t *testing.T) {
	env := newNodeModeEnv(t)
	node := addTestNode(t, env, "usage-node", `{"runtimes":[{"id":"fake"}]}`, nil)
	env.app.SetLocalNodeID(node.ID)
	leaderID, _ := m64CreateLeader(t, env)

	sendNodeEvent(t, env, node.ID, nodewire.AgentEvent{AgentID: leaderID, Type: nodewire.EventTurnStarted})
	sendNodeEvent(t, env, node.ID, nodewire.AgentEvent{
		AgentID: leaderID, Type: nodewire.EventTurnFinished, Status: "completed",
		Usage: map[string]any{
			"input": 11.0, "output": 7.0, "reasoning": 1.0,
			"cache": map[string]any{"read": 3.0, "write": 2.0},
		},
	})
	waitTokenUsage(t, env, leaderID, shared.TokenUsage{Input: 11, Output: 7, Reasoning: 1, CacheRead: 3, CacheWrite: 2})
	ends := waitTurnRecordEnds(t, env.dir, leaderID, 1)
	assertRecordUsage(t, "node turn1", ends[0], map[string]float64{
		"input": 11, "output": 7, "reasoning": 1, "cache.read": 3, "cache.write": 2,
	})

	// Legacy node event (no usage) is accepted and changes nothing.
	sendNodeEvent(t, env, node.ID, nodewire.AgentEvent{AgentID: leaderID, Type: nodewire.EventTurnStarted})
	sendNodeEvent(t, env, node.ID, nodewire.AgentEvent{AgentID: leaderID, Type: nodewire.EventTurnFinished, Status: "completed"})
	ends = waitTurnRecordEnds(t, env.dir, leaderID, 2)
	if _, ok := ends[1]["usage"]; ok {
		t.Fatalf("legacy node turn end unexpectedly has usage: %#v", ends[1])
	}
	if u, _, err := env.store.GetAgentTokenUsage(context.Background(), leaderID); err != nil ||
		u.TokenUsage != (shared.TokenUsage{Input: 11, Output: 7, Reasoning: 1, CacheRead: 3, CacheWrite: 2}) {
		t.Fatalf("totals after legacy node event = %+v err=%v", u, err)
	}

	out, toolErr := callTokenUsage(t, env, leaderID, map[string]any{})
	if toolErr != nil {
		t.Fatalf("leader token_usage from node path: %v", toolErr)
	}
	entry := singleTokenUsageAgent(t, out)
	want := map[string]any{
		"agentId": leaderID, "name": "Leader A", "input": 11.0, "output": 7.0,
		"reasoning": 1.0, "cacheRead": 3.0, "cacheWrite": 2.0,
	}
	for k, v := range want {
		if !reflect.DeepEqual(entry[k], v) {
			t.Fatalf("node path token_usage[%s] = %#v, want %#v (entry=%#v)", k, entry[k], v, entry)
		}
	}
}
