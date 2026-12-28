package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
)

// registerTokenUsageTool registers the token_usage read-only query tool.
func registerTokenUsageTool() {
	registerTool("token_usage", "查询 agent 的累计 token 用量（只统计 token，不统计金额/cost）。按 agent 汇总所有回合，不按 turn 或时间拆分；统计 input/output/reasoning/cacheRead/cacheWrite。内置 runtime（OpenCode/Claude/Codex/Pi/DSH）在回合上报 usage 时累计，未上报 usage 的回合不计入。返回 {\"agents\":[{\"agentId\",\"name\",\"input\",\"output\",\"reasoning\",\"cacheRead\",\"cacheWrite\",\"updatedAt\"}]}；单查与全量同形，都是 agents 数组。agentId 省略：CoS 返回所有有记录 agent（含名称），Leader/Niuma 返回自己。权限：CoS 可查任意 agent；Leader 可查自己或自己名下的 Niuma；Niuma 只能查自己；其他人 FORBIDDEN。无记录返回 0 值且 updatedAt 为空（零值只表示尚未记录到用量，不代表没有运行过）；updatedAt 是最近一次累计写入时间。", `{
		"type":"object","properties":{
			"agentId":{"type":"string","description":"可选：要查询的 agentId；省略时 CoS 返回所有有记录 agent，Leader/Niuma 返回自己；结果始终是 agents 数组（单查为长度 1 的 {\"agents\":[...]}）"}
		},"additionalProperties":false}`, toolTokenUsage)
}

func tokenUsageView(u shared.AgentTokenUsage, name string) map[string]any {
	return map[string]any{
		"agentId":    u.AgentID,
		"name":       name,
		"input":      u.Input,
		"output":     u.Output,
		"reasoning":  u.Reasoning,
		"cacheRead":  u.CacheRead,
		"cacheWrite": u.CacheWrite,
		"updatedAt":  u.UpdatedAt,
	}
}

func tokenUsageInt(v any) (int64, bool) {
	switch n := v.(type) {
	case float64:
		return int64(n), true
	case float32:
		return int64(n), true
	case int:
		return int64(n), true
	case int64:
		return n, true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	default:
		return 0, false
	}
}

// tokenUsageFromMap decodes a runtime usage object (OpenCode tokens shape:
// input/output/reasoning + nested cache.read/cache.write, with top-level
// cacheRead/cacheWrite accepted when the nested value is absent). Negative
// counters are clamped to 0. ok is false when no recognized counter is present.
func tokenUsageFromMap(m map[string]any) (shared.TokenUsage, bool) {
	if len(m) == 0 {
		return shared.TokenUsage{}, false
	}
	var out shared.TokenUsage
	found := false
	take := func(dst *int64, v any) bool {
		if n, ok := tokenUsageInt(v); ok {
			*dst = n
			found = true
			return true
		}
		return false
	}
	take(&out.Input, m["input"])
	take(&out.Output, m["output"])
	take(&out.Reasoning, m["reasoning"])
	readParsed, writeParsed := false, false
	if cache, ok := m["cache"].(map[string]any); ok {
		readParsed = take(&out.CacheRead, cache["read"])
		writeParsed = take(&out.CacheWrite, cache["write"])
	}
	takeFallback := func(dst *int64, parsed bool, keys ...string) {
		if parsed {
			return
		}
		for _, key := range keys {
			if n, ok := tokenUsageInt(m[key]); ok {
				*dst = n
				found = true
				return
			}
		}
	}
	takeFallback(&out.CacheRead, readParsed, "cacheRead", "cache_read", "cache.read")
	takeFallback(&out.CacheWrite, writeParsed, "cacheWrite", "cache_write", "cache.write")
	clamp := func(v int64) int64 {
		if v < 0 {
			return 0
		}
		return v
	}
	out.Input = clamp(out.Input)
	out.Output = clamp(out.Output)
	out.Reasoning = clamp(out.Reasoning)
	out.CacheRead = clamp(out.CacheRead)
	out.CacheWrite = clamp(out.CacheWrite)
	return out, found
}

// clampUsageCounters returns a copy of a runtime usage object with negative
// recognized token counters clamped to 0 (used for turn records and DB
// accumulation).
func clampUsageCounters(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	clampedKey := func(k string) bool {
		switch k {
		case "input", "output", "reasoning", "cacheRead", "cache_read", "cacheWrite", "cache_write", "cache.read", "cache.write":
			return true
		}
		return false
	}
	for k, v := range m {
		if k == "cache" {
			if cache, ok := v.(map[string]any); ok {
				cc := make(map[string]any, len(cache))
				for ck, cv := range cache {
					if n, ok := tokenUsageInt(cv); ok && n < 0 && (ck == "read" || ck == "write") {
						cc[ck] = int64(0)
						continue
					}
					cc[ck] = cv
				}
				out[k] = cc
				continue
			}
		}
		if clampedKey(k) {
			if n, ok := tokenUsageInt(v); ok && n < 0 {
				out[k] = int64(0)
				continue
			}
		}
		out[k] = v
	}
	return out
}

func toolTokenUsage(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		AgentID string `json:"agentId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	caller, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	targetID := strings.TrimSpace(args.AgentID)

	// CoS without agentId lists every agent that has a cumulative record.
	if caller.Role == shared.RoleCoS && targetID == "" {
		rows, err := a.store.ListAgentTokenUsage(ctx)
		if err != nil {
			return nil, internal(err)
		}
		agents := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			name := ""
			if ag, found, gerr := a.store.GetAgent(ctx, row.AgentID); gerr == nil && found {
				name = ag.Name
			}
			agents = append(agents, tokenUsageView(row, name))
		}
		return map[string]any{"agents": agents}, nil
	}
	if targetID == "" {
		targetID = caller.ID
	}
	switch caller.Role {
	case shared.RoleCoS:
		// CoS may query any existing agent.
	case shared.RoleLeader:
		if targetID != caller.ID {
			target, found, gerr := a.store.GetAgent(ctx, targetID)
			if gerr != nil {
				return nil, internal(gerr)
			}
			if !found || target.Role != shared.RoleNiuma || target.LeaderID != caller.ID {
				return nil, shared.Forbidden("leaders can only query token usage for themselves or their own niuma")
			}
		}
	case shared.RoleNiuma:
		if targetID != caller.ID {
			return nil, shared.Forbidden("niuma can only query their own token usage")
		}
	default:
		return nil, shared.Forbidden("token_usage is not available for this role")
	}
	target, found, err := a.store.GetAgent(ctx, targetID)
	if err != nil {
		return nil, internal(err)
	}
	if !found {
		return nil, shared.NotFound("agent not found")
	}
	usage, ok, err := a.store.GetAgentTokenUsage(ctx, targetID)
	if err != nil {
		return nil, internal(err)
	}
	if !ok {
		usage = shared.AgentTokenUsage{AgentID: targetID}
	}
	return map[string]any{"agents": []map[string]any{tokenUsageView(usage, target.Name)}}, nil
}
