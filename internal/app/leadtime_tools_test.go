package app

import (
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

func TestLeadTimeToolPermissionAndArgs(t *testing.T) {
	f := newWorkDecisionEnv(t)
	ltPinNow(t, time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC))

	// Niuma and Leader are forbidden.
	for _, actor := range []string{f.niuma, f.leader} {
		if _, terr := workCallToolFull(t, f.e, actor, "lead_time", map[string]any{}); terr == nil || terr.Code != shared.CodeForbidden {
			t.Fatalf("lead_time as %s error = %v, want FORBIDDEN", actor, terr)
		}
	}

	// CoS can call it; a 30d accepted issue gives one lead-time sample.
	f.seedIssue(f.p1, f.leader, "Lead Time Issue", func(i *shared.Issue) {
		i.Status = shared.IssueAccepted
		i.CreatedAt = "2026-12-10T00:00:00Z"
		i.UpdatedAt = "2026-12-10T01:00:00Z"
		i.ClosedAt = "2026-12-10T01:00:00Z"
	})
	out, terr := workCallToolFull(t, f.e, f.cosID, "lead_time", map[string]any{})
	if terr != nil {
		t.Fatalf("lead_time as CoS: %v", terr)
	}
	if out["range"] != "30d" || out["bucket"] != "day" {
		t.Fatalf("lead_time meta = %v, want range=30d bucket=day", out)
	}
	for _, key := range []string{"leadTime", "stages", "approvals", "taskCycle", "slowest", "basis"} {
		if _, ok := out[key]; !ok {
			t.Fatalf("lead_time result missing %q: %v", key, out)
		}
	}
	leadTime, _ := out["leadTime"].(map[string]any)
	if leadTime["count"] != float64(1) || leadTime["p50Seconds"] != float64(3600) {
		t.Fatalf("leadTime = %v, want count=1 p50Seconds=3600", leadTime)
	}

	// Range narrows the window: the 12-10 close is outside 7d (now-7d = 12-24).
	weekOut, terr := workCallToolFull(t, f.e, f.cosID, "lead_time", map[string]any{"range": "7d", "bucket": "week", "top": 1})
	if terr != nil {
		t.Fatalf("lead_time 7d: %v", terr)
	}
	if weekOut["range"] != "7d" || weekOut["bucket"] != "week" {
		t.Fatalf("lead_time 7d meta = %v", weekOut)
	}
	if weekLead, _ := weekOut["leadTime"].(map[string]any); weekLead["count"] != float64(0) {
		t.Fatalf("lead_time 7d count = %v, want 0", weekOut["leadTime"])
	}

	// Project filter with an unknown project yields an empty aggregate.
	noneOut, terr := workCallToolFull(t, f.e, f.cosID, "lead_time", map[string]any{"projectId": "proj_missing"})
	if terr != nil {
		t.Fatalf("lead_time unknown project: %v", terr)
	}
	if noneLead, _ := noneOut["leadTime"].(map[string]any); noneLead["count"] != float64(0) {
		t.Fatalf("unknown project leadTime = %v, want count 0", noneOut["leadTime"])
	}

	// Invalid range / bucket rejected with BAD_ARG.
	if _, terr := workCallToolFull(t, f.e, f.cosID, "lead_time", map[string]any{"range": "2d"}); terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("bogus range error = %v, want BAD_ARG", terr)
	}
	if _, terr := workCallToolFull(t, f.e, f.cosID, "lead_time", map[string]any{"bucket": "month"}); terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("bogus bucket error = %v, want BAD_ARG", terr)
	}
}
