package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
)

// ----- patrol MCP tools (#148) -----

func init() {
	registerPatrolTools()
}

// registerPatrolTools registers the three CoS-only patrol tools. Patrol is a
// read-only check that writes patrol.reminder notices along the management
// chain; it never continues, retries or reassigns anything.
func registerPatrolTools() {
	registerTool("patrol_status",
		"查看自动巡检（patrol）状态（仅 CoS 可用；Leader/Niuma TOOL_FORBIDDEN）。patrol 是只读巡检：发现 stale issue/task/agent/待审批/notice 积压/失败或超时的 release run 时，按管理链给负责角色写一条 kind=patrol.reminder 的 Notice，不自动 continue/retry/改派。返回 enabled/intervalSeconds/cooldownSeconds/quietWindow/inQuietWindow、thresholds、lastTickAt/nextTickAt、findings（patrol_state 去重与冷却状态）、最近 20 条 runs、watchdogs 汇总（总数/active/paused 与最近 5 条，不含 secret）。",
		`{"type":"object","properties":{},"additionalProperties":false}`,
		toolPatrolStatus)
	registerTool("patrol_run_start",
		"登记一次 release/verify run 开始（仅 CoS 可用）。写入 patrol_runs（status=running），巡检会在 running 超过 release_after_seconds 时提醒 CoS，failed 时提醒一次。kind 默认 release，name 必填。",
		`{
		"type":"object",
		"properties":{
			"kind":{"type":"string","description":"run 类型，默认 release（<=40 runes）"},
			"name":{"type":"string","description":"run 名称，必填（<=200 runes）"},
			"url":{"type":"string","description":"可选链接（<=500 runes）"},
			"note":{"type":"string","description":"可选备注（<=500 runes）"}
		},
		"required":["name"],
		"additionalProperties":false}`,
		toolPatrolRunStart)
	registerTool("patrol_run_end",
		"结束一次 release/verify run（仅 CoS 可用）：status=passed 或 failed，写入 finishedAt；非空 note/url 覆盖原值。failed 的 run 会被巡检提醒 CoS 一次（不会自动动作）。",
		`{
		"type":"object",
		"properties":{
			"runId":{"type":"string","description":"patrol_run_start 返回的 run id"},
			"status":{"type":"string","enum":["passed","failed"],"description":"结束状态"},
			"note":{"type":"string","description":"可选备注（<=500 runes）"},
			"url":{"type":"string","description":"可选链接（<=500 runes）"}
		},
		"required":["runId","status"],
		"additionalProperties":false}`,
		toolPatrolRunEnd)
}

// requirePatrolCoS loads the caller and enforces the CoS-only tool policy.
func requirePatrolCoS(ctx context.Context, a *App, agentID string) (shared.Agent, error) {
	caller, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return shared.Agent{}, err
	}
	if caller.Role != shared.RoleCoS {
		return shared.Agent{}, shared.ForbiddenTool("patrol_* is only allowed for the cos")
	}
	return caller, nil
}

func toolPatrolStatus(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct{}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := requirePatrolCoS(ctx, a, agentID); err != nil {
		return nil, err
	}
	status, err := a.PatrolStatus(ctx)
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	return status, nil
}

func toolPatrolRunStart(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		URL  string `json:"url"`
		Note string `json:"note"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := requirePatrolCoS(ctx, a, agentID); err != nil {
		return nil, err
	}
	run, err := a.StartPatrolRun(ctx, PatrolRunStartInput{
		Kind: args.Kind,
		Name: args.Name,
		URL:  args.URL,
		Note: args.Note,
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	return map[string]any{"run": run}, nil
}

func toolPatrolRunEnd(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		RunID  string  `json:"runId"`
		Status string  `json:"status"`
		Note   *string `json:"note"`
		URL    *string `json:"url"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	if _, err := requirePatrolCoS(ctx, a, agentID); err != nil {
		return nil, err
	}
	run, err := a.EndPatrolRun(ctx, PatrolRunEndInput{
		RunID:  strings.TrimSpace(args.RunID),
		Status: strings.TrimSpace(args.Status),
		Note:   args.Note,
		URL:    args.URL,
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return nil, e
		}
		return nil, internal(err)
	}
	return map[string]any{"run": run}, nil
}
