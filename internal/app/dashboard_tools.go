package app

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
)

// registerMetricsQueryTool registers the CoS-only dashboard metrics query tool
// (issue 99). It shares the dashboard page's metric definitions and data
// sources but returns its own dimension-grouped shape.
func registerMetricsQueryTool() {
	registerTool("metrics_query",
		"查询 Dashboard 同口径的时间序列指标（仅 CoS 可用；Leader/Niuma FORBIDDEN）。按时间范围、粒度、指标、维度查询：[issue_throughput] 每 3h accepted 的 issue 数；[task_throughput] 每 3h done 的 task 数；[token] 每 3h token（input+output+reasoning）消耗（按 agent 的 effective defaultProject 归属）。dimension=owner 按负责人/agent 分组，dimension=project 按项目分组（默认 project；无归属归 unassigned）。range=24h|7d|30d|all（默认 7d），granularity 仅支持 3h（UTC 整点对齐分桶）。token 序列自 schema v104 起记录，历史未回填。",
		`{
		"type":"object",
		"properties":{
			"metric":{"type":"string","enum":["issue_throughput","task_throughput","token"],"description":"指标"},
			"range":{"type":"string","enum":["24h","7d","30d","all"],"description":"时间范围，默认 7d"},
			"granularity":{"type":"string","enum":["3h"],"description":"分桶粒度，固定 3h"},
			"dimension":{"type":"string","enum":["owner","project"],"description":"分组维度，默认 project"},
			"projectId":{"type":"string","description":"可选：只看某个 project"}
		},
		"required":["metric"],
		"additionalProperties":false}`,
		toolMetricsQuery)
}

func toolMetricsQuery(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	var args struct {
		Metric      string `json:"metric"`
		Range       string `json:"range"`
		Granularity string `json:"granularity"`
		Dimension   string `json:"dimension"`
		ProjectID   string `json:"projectId"`
	}
	if derr := decodeArgsStrict(raw, &args); derr != nil {
		return nil, derr
	}
	caller, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if caller.Role != shared.RoleCoS {
		return nil, shared.Forbidden("metrics_query is only available to the CoS")
	}
	metric := strings.ToLower(strings.TrimSpace(args.Metric))
	switch metric {
	case "issue_throughput", "task_throughput", "token":
	default:
		return nil, shared.BadArg("metric must be one of issue_throughput|task_throughput|token").
			WithHint("pass the metric to query")
	}
	granularity := strings.ToLower(strings.TrimSpace(args.Granularity))
	if granularity == "" {
		granularity = dashboardGranularity
	}
	if granularity != dashboardGranularity {
		return nil, shared.BadArg("granularity only supports 3h").
			WithHint("granularity is fixed at 3h")
	}
	dimension := strings.ToLower(strings.TrimSpace(args.Dimension))
	if dimension == "" {
		dimension = "project"
	}
	switch dimension {
	case "owner", "project":
	default:
		return nil, shared.BadArg("dimension must be owner or project").
			WithHint("pass dimension=owner or dimension=project")
	}
	rangeKey, rerr := dashboardNormalizeRange(args.Range)
	if rerr != nil {
		return nil, rerr
	}
	projectID := strings.TrimSpace(args.ProjectID)

	data, derr := a.loadDashboardSeriesData(ctx)
	if derr != nil {
		return nil, derr
	}

	var groups map[string]map[int64]int64
	var earliest int64
	switch metric {
	case "issue_throughput":
		groups, earliest = dashboardCollectIssueThroughput(data.issues, projectID, dimension)
	case "task_throughput":
		groups, earliest = dashboardCollectTaskThroughput(data.tasks, dashboardIssueProjects(data.issues), projectID, dimension)
	case "token":
		groups, earliest = dashboardCollectToken(data.events, data.agentProject, projectID, dimension)
	}

	window := dashboardWindow(rangeKey, dashboardNow(), earliest)
	labels := a.dashboardDimensionLabels(ctx, dimension, data.agentList)

	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.SliceStable(keys, func(i, j int) bool {
		return keys[i] < keys[j]
	})
	series := make([]shared.MetricsQuerySeries, 0, len(keys))
	for _, key := range keys {
		label := labels[key]
		if label == "" && key == "unassigned" {
			label = "未归属"
		}
		series = append(series, shared.MetricsQuerySeries{
			Key:    key,
			Label:  label,
			Points: dashboardWindowPoints(window, groups[key]),
		})
	}

	return shared.MetricsQueryResult{
		Metric:       metric,
		Range:        rangeKey,
		Granularity:  granularity,
		Dimension:    dimension,
		ProjectID:    projectID,
		From:         time.Unix(window.from, 0).UTC().Format(time.RFC3339),
		To:           time.Unix(window.to, 0).UTC().Format(time.RFC3339),
		Series:       series,
		BackfillNote: dashboardTokenBackfillNote,
	}, nil
}

// dashboardDimensionLabels resolves human labels for project/owner keys.
func (a *App) dashboardDimensionLabels(ctx context.Context, dimension string, agentList []shared.Agent) map[string]string {
	out := map[string]string{}
	switch dimension {
	case "project":
		if projects, err := a.store.ListProjects(ctx); err == nil {
			for _, p := range projects {
				out[p.ID] = p.Name
			}
		}
	case "owner":
		for _, ag := range agentList {
			out[ag.ID] = ag.Name
		}
	}
	return out
}
