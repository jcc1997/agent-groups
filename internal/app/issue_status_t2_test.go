package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestIssueStatusT2TransitionsAndFilter pins the #71 app-layer wiring:
// issue_create defaults to draft, issue_update accepts the lifecycle statuses
// and their allowed moves, rejects accepted/legacy targets, and issue_list
// filters on the new enum.
func TestIssueStatusT2TransitionsAndFilter(t *testing.T) {
	f := newIssueT2Fixture(t)
	env := f.env

	created := f.create(t, map[string]any{"projectId": f.p1, "title": "状态流转"})
	if created["status"] != shared.IssueDraft {
		t.Fatalf("issue_create default status = %v, want draft", created["status"])
	}
	id := created["id"].(string)

	for _, status := range []string{
		shared.IssueDiscussing, shared.IssueReady, shared.IssueInProgress,
		shared.IssueCancelled, shared.IssueInProgress,
	} {
		out, toolErr := env.callToolFull(f.cosID, "issue_update", map[string]any{"issueId": id, "status": status})
		if toolErr != nil {
			t.Fatalf("issue_update -> %s: %v", status, toolErr)
		}
		if got := out.(map[string]any)["status"]; got != status {
			t.Fatalf("issue_update -> %s returned status %v", status, got)
		}
	}

	// accepted cannot be set directly; legacy targets are rejected.
	if _, toolErr := env.callTool(f.cosID, "issue_update", map[string]any{"issueId": id, "status": shared.IssueAccepted}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("issue_update -> accepted: want CONFLICT, got %v", toolErr)
	}
	for _, legacy := range []string{shared.IssueOpen, shared.IssueAccepting, shared.IssueRejected} {
		if _, toolErr := env.callTool(f.cosID, "issue_update", map[string]any{"issueId": id, "status": legacy}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
			t.Fatalf("issue_update -> legacy %s: want BAD_ARG, got %v", legacy, toolErr)
		}
	}
	if _, toolErr := env.callTool(f.cosID, "issue_update", map[string]any{"issueId": id, "status": shared.IssueClosed}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("issue_update -> closed: want CONFLICT, got %v", toolErr)
	}
	if stored := f.stored(t, id); stored.Status != shared.IssueInProgress {
		t.Fatalf("rejected status updates changed stored status: %q", stored.Status)
	}

	// issue_list accepts the lifecycle filter enum and rejects legacy values.
	for _, status := range []string{
		shared.IssueDraft, shared.IssueDiscussing, shared.IssueReady,
		shared.IssueInProgress, shared.IssueAccepted, shared.IssueCancelled,
	} {
		if _, toolErr := env.callToolFull(f.worker, "issue_list", map[string]any{"projectId": f.p1, "status": status}); toolErr != nil {
			t.Fatalf("issue_list status=%s: %v", status, toolErr)
		}
	}
	for _, legacy := range []string{shared.IssueOpen, shared.IssueAccepting} {
		if _, toolErr := env.callTool(f.worker, "issue_list", map[string]any{"projectId": f.p1, "status": legacy}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
			t.Fatalf("issue_list status=%s: want BAD_ARG, got %v", legacy, toolErr)
		}
	}

	// MCP issue_create always creates draft and rejects other statuses.
	if _, toolErr := env.callTool(f.cosID, "issue_create", map[string]any{"projectId": f.p1, "title": "带状态", "status": shared.IssueDiscussing}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("issue_create with discussing: want BAD_ARG, got %v", toolErr)
	}
	if _, toolErr := env.callTool(f.cosID, "issue_create", map[string]any{"projectId": f.p1, "title": "带 accepted", "status": shared.IssueAccepted}); toolErr == nil || toolErr.Code != shared.CodeConflict {
		t.Fatalf("issue_create with accepted: want CONFLICT, got %v", toolErr)
	}
}

// TestIssueStatusT2WorkOverviewCounts pins the #71 work_overview counting:
// draft/discussing/ready -> Todo, in_progress -> InProgress.
func TestIssueStatusT2WorkOverviewCounts(t *testing.T) {
	f := newWorkDecisionEnv(t)
	for _, tc := range []struct{ title, status string }{
		{"draft", shared.IssueDraft},
		{"discussing", shared.IssueDiscussing},
		{"ready", shared.IssueReady},
		{"in_progress", shared.IssueInProgress},
		{"accepted", shared.IssueAccepted},
		{"cancelled", shared.IssueCancelled},
	} {
		status := tc.status
		f.seedIssue(f.p1, f.leader, tc.title, func(i *shared.Issue) { i.Status = status })
	}
	ov, err := f.e.app.WorkOverview(f.ctx)
	if err != nil {
		t.Fatalf("WorkOverview: %v", err)
	}
	if len(ov.Projects) != 1 {
		t.Fatalf("projects = %+v, want 1", ov.Projects)
	}
	p := ov.Projects[0]
	if p.Todo != 3 || p.InProgress != 1 || p.Done != 1 || p.Cancelled != 1 {
		t.Fatalf("counts = todo %d inProgress %d done %d cancelled %d, want 3/1/1/1",
			p.Todo, p.InProgress, p.Done, p.Cancelled)
	}
	if len(p.Issues) != 4 {
		t.Fatalf("issue summaries = %+v, want 4 live summaries", p.Issues)
	}
	wantStatus := map[string]string{
		"draft":       shared.IssueDraft,
		"discussing":  shared.IssueDiscussing,
		"ready":       shared.IssueReady,
		"in_progress": shared.IssueInProgress,
	}
	for _, summary := range p.Issues {
		if wantStatus[summary.Title] != summary.Status {
			t.Errorf("summary %q status = %q, want %q", summary.Title, summary.Status, wantStatus[summary.Title])
		}
	}
}

// TestIssueStatusT2MigrationWiringAuditsOnce pins the #71 startup migration
// wiring: legacy rows migrate once, the report is audited (actor=system), and
// a second run is a no-op with no duplicate audit.
func TestIssueStatusT2MigrationWiringAuditsOnce(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	proj, perr := env.createProjectAsBoss(t, map[string]any{"name": "迁移项目"})
	if perr != nil {
		t.Fatalf("create project: %v", perr)
	}
	pid := proj.(map[string]any)["id"].(string)
	now := "2026-01-01T00:00:00Z"
	for _, tc := range []struct{ id, status string }{
		{"iss_mig_draft", shared.IssueDraft},
		{"iss_mig_open", shared.IssueOpen},
		{"iss_mig_closed", shared.IssueClosed},
	} {
		if err := env.store.CreateIssue(ctx, shared.Issue{
			ID: tc.id, ProjectID: pid, Title: tc.id, Status: tc.status,
			Priority: shared.IssuePriorityMedium, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("seed issue %s: %v", tc.id, err)
		}
	}

	report, err := env.app.MigrateIssueStatuses(ctx)
	if err != nil {
		t.Fatalf("MigrateIssueStatuses: %v", err)
	}
	if report.Total != 3 || report.Changed != 2 || report.Unchanged != 1 {
		t.Fatalf("report = total %d changed %d unchanged %d, want 3/2/1",
			report.Total, report.Changed, report.Unchanged)
	}
	if got, _, _ := env.store.GetIssue(ctx, "iss_mig_open"); got.Status != shared.IssueDiscussing {
		t.Fatalf("open migrated to %q, want discussing", got.Status)
	}
	if got, _, _ := env.store.GetIssue(ctx, "iss_mig_closed"); got.Status != shared.IssueAccepted {
		t.Fatalf("closed migrated to %q, want accepted", got.Status)
	}

	auditCount := func() int {
		n := 0
		for _, a := range issueT2Audits(t, env, "issues") {
			if a.Action != "issue.status.migrate" {
				continue
			}
			n++
			if a.Actor != "system" {
				t.Errorf("migration audit actor = %q, want system", a.Actor)
			}
			if !strings.Contains(a.Detail, `"changed":2`) {
				t.Errorf("migration audit detail missing changed count: %s", a.Detail)
			}
		}
		return n
	}
	if n := auditCount(); n != 1 {
		t.Fatalf("migration audits = %d, want 1", n)
	}

	// Idempotent: a second run changes nothing and writes no new audit.
	again, err := env.app.MigrateIssueStatuses(ctx)
	if err != nil {
		t.Fatalf("second MigrateIssueStatuses: %v", err)
	}
	if again.Total != 3 || again.Changed != 0 || again.Unchanged != 3 {
		t.Fatalf("second report = %+v, want total 3 changed 0 unchanged 3", again)
	}
	if n := auditCount(); n != 1 {
		t.Fatalf("migration audits after second run = %d, want 1", n)
	}
}

// TestIssueStatusT2ToolSchemaEnum pins the MCP status enums (#71).
func TestIssueStatusT2ToolSchemaEnum(t *testing.T) {
	for _, tc := range []struct {
		tool string
		want []string
	}{
		{"issue_update", []string{shared.IssueDraft, shared.IssueDiscussing, shared.IssueReady, shared.IssueInProgress, shared.IssueCancelled}},
		{"issue_list", []string{shared.IssueDraft, shared.IssueDiscussing, shared.IssueReady, shared.IssueInProgress, shared.IssueAccepted, shared.IssueCancelled}},
	} {
		def, ok := toolRegistry[tc.tool]
		if !ok {
			t.Fatalf("tool %s not registered", tc.tool)
		}
		var schema struct {
			Properties map[string]struct {
				Enum []string `json:"enum"`
			} `json:"properties"`
		}
		if err := json.Unmarshal(def.spec.InputSchema, &schema); err != nil {
			t.Fatalf("%s schema: %v", tc.tool, err)
		}
		got := schema.Properties["status"].Enum
		if len(got) != len(tc.want) {
			t.Fatalf("%s status enum = %v, want %v", tc.tool, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("%s status enum = %v, want %v", tc.tool, got, tc.want)
			}
		}
	}
}
