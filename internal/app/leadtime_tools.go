package app

import (
	"context"
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
)

// registerLeadTimeTool registers the CoS-only read-only lead time metrics tool
// (#128 T2). It wraps App.LeadTimeMetrics; nothing is written or mutated.
func registerLeadTimeTool() {
	registerTool("lead_time",
		"只读查询 issue 端到端 lead time 与等待分解（仅 CoS 可用；Leader/Niuma FORBIDDEN）。lead time = accepted issue 的 closed_at−created_at（排除 cancelled；acceptance_round>0 用最近一次 accepted），给出 count/p50/p90/mean/max 与 UTC day|week 分桶趋势。stages：queue=created→首次 in_progress、deliver=首次 in_progress→accepted（来自 audit_log，缺 audit 计 missing）；approvals：handback/final_rollup/proposal 的 created_at→decided_at 等待分位 + 当前未裁决 pending 最久 top N；taskCycle：tasks.done_at−created_at；slowest：最久项 top N；basis：样本/缺失/覆盖说明。分位用 nearest-rank；range=7d|30d|all（默认 30d），bucket=day|week（默认 day），top 默认 5。只读，不写审计。",
		`{
		"type":"object",
		"properties":{
			"projectId":{"type":"string","description":"可选：只看某个 project"},
			"range":{"type":"string","enum":["7d","30d","all"],"description":"时间范围，默认 30d"},
			"bucket":{"type":"string","enum":["day","week"],"description":"分桶粒度（UTC），默认 day"},
			"top":{"type":"integer","minimum":1,"description":"slowest 与 pendingTop 的条数，默认 5"}
		},
		"additionalProperties":false}`,
		toolLeadTime)
}

func toolLeadTime(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		ProjectID string `json:"projectId"`
		Range     string `json:"range"`
		Bucket    string `json:"bucket"`
		Top       int    `json:"top"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	caller, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if caller.Role != shared.RoleCoS {
		return nil, shared.Forbidden("lead_time is only available to the CoS")
	}
	return a.LeadTimeMetrics(ctx, shared.LeadTimeFilter{
		ProjectID: strings.TrimSpace(args.ProjectID),
		Range:     args.Range,
		Bucket:    args.Bucket,
		Top:       args.Top,
	})
}
