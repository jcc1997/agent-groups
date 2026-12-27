package app

import (
	"context"
	"encoding/json"
	"sort"
	"sync/atomic"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/obs"
)

// metricsLoop writes a snapshot immediately and then every 10s; the final
// snapshot is written on shutdown (obs-shape §5).
func (a *App) metricsLoop(ctx context.Context) {
	a.WriteMetricsSnapshot(ctx)
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			a.WriteMetricsSnapshot(context.Background())
			return
		case <-ticker.C:
			a.WriteMetricsSnapshot(ctx)
		}
	}
}

// WriteMetricsSnapshot writes one line to <data>/obs/metrics.jsonl (also used by
// tests). It never fails the caller: write errors are only logged.
func (a *App) WriteMetricsSnapshot(ctx context.Context) {
	if a.metricsWriter == nil {
		return
	}
	agents := map[string]int{"idle": 0, "running": 0, "stalled": 0, "error": 0}
	if list, err := a.store.ListAgents(ctx); err == nil {
		for _, agent := range list {
			switch agent.Status {
			case "idle":
				agents["idle"]++
			case "running":
				agents["running"]++
			case "stalled":
				agents["stalled"]++
			case "error":
				agents["error"]++
			}
		}
	}
	restarts := map[string]int{}
	a.runtimeFatalMu.Lock()
	for rt, count := range a.runtimeFatal {
		restarts[rt] = int(count)
	}
	a.runtimeFatalMu.Unlock()
	for _, rt := range shared.Runtimes() {
		if _, ok := restarts[rt]; !ok {
			restarts[rt] = 0
		}
	}
	snapshot := map[string]any{
		"ts": nowString(),
		"agents": map[string]any{
			"idle": agents["idle"], "running": agents["running"],
			"stalled": agents["stalled"], "error": agents["error"],
		},
		"deliveryQueueDepth": a.dispatcher.pendingCount(),
		"errorsTotal": map[string]any{
			"hub": 0, "app": atomic.LoadInt64(&a.errorCounter), "runtime": 0,
		},
		"runtimeRestarts": restarts,
		"sseConnections":  atomic.LoadInt64(&a.sseConnections),
	}
	if err := a.metricsWriter.Append(snapshot); err != nil {
		a.log.Warn("write metrics snapshot failed", "error", err)
	}
}

// turnRecordStart writes the delivery start line (obs-shape §4).
func (a *App) turnRecordStart(deliveryID, agentID, roomID string, messages []map[string]any, traceID string) {
	if a.turnRecorder == nil || agentID == "" {
		return
	}
	record := map[string]any{
		"traceId":    traceID,
		"deliveryId": deliveryID,
		"agentId":    agentID,
		"roomId":     roomID,
		"mode":       "followup",
		"messages":   messages,
		"phase":      "start",
		"turn": map[string]any{
			"startedAt": nowString(),
		},
	}
	if err := a.turnRecorder.Append(agentID, record); err != nil {
		a.log.Warn("write turn start record failed", "agentId", agentID, "error", err)
	}
}

// turnRecordEnd writes the turn end line with toolCalls + outcome (obs-shape §4).
func (a *App) turnRecordEnd(ctx context.Context, agentID string, last *shared.LastTurn, deliveryIDs []string, duration time.Duration, usage map[string]any) {
	if a.turnRecorder == nil || last == nil {
		return
	}
	agent, _, _ := a.store.GetAgent(ctx, agentID)
	runtimeVersion := ""
	if versioner, ok := a.runtime.(interface{ RuntimeVersion(string) string }); ok {
		runtimeVersion = versioner.RuntimeVersion(agentID)
	}
	outcome := "completed"
	switch last.Status {
	case turnStatusNoReply, turnStatusDeliveredNoReply:
		outcome = "no_reply"
	}
	record := map[string]any{
		"agentId": agentID,
		"phase":   "end",
		"turn": map[string]any{
			"endedAt":        last.At,
			"outcome":        outcome,
			"durationMs":     duration.Milliseconds(),
			"deliveryIds":    deliveryIDs,
			"roomId":         last.RoomID,
			"sessionId":      agent.SessionID,
			"runtime":        agent.Runtime,
			"runtimeVersion": runtimeVersion,
		},
		"toolCalls": a.collectTurnToolCalls(agentID),
	}
	if outcome == "no_reply" {
		record["deliveredNoReply"] = last.Status == turnStatusDeliveredNoReply
	}
	if len(usage) > 0 {
		record["usage"] = usage
	}
	if err := a.turnRecorder.Append(agentID, record); err != nil {
		a.log.Warn("write turn end record failed", "agentId", agentID, "error", err)
	}
}

// toolCallSummary is one MCP tool-call summary (args summarized, no bodies).
type toolCallSummary struct {
	Name       string
	Status     string
	ErrorCode  string
	DurationMs int64
	ArgsShort  string
}

func toolArgsSummary(args json.RawMessage) string {
	if len(args) == 0 {
		return "{}"
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(args, &obj); err != nil {
		return "args"
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := ""
	for i, k := range keys {
		if i == 0 {
			out = k
		} else {
			out += "," + k
		}
		if len(out) > 200 {
			break
		}
	}
	if out == "" {
		return "{}"
	}
	return out
}

// startSpan starts an obs span when a tracer is configured (no-op otherwise).
func (a *App) startSpan(ctx context.Context, name string, attrs map[string]any) (context.Context, obs.Span) {
	if a.tracer == nil {
		return ctx, obs.Span{}
	}
	return a.tracer.Start(ctx, name, attrs)
}

// endSpan ends an obs span (no-op for the zero value).
func endSpan(span obs.Span, attrs map[string]any) {
	if span.Valid() {
		span.End(attrs)
	}
}
