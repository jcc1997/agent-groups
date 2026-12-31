package work

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestIssueStatusValidationCoversLifecycleAndLegacy(t *testing.T) {
	for _, status := range []string{
		shared.IssueDraft, shared.IssueDiscussing, shared.IssueReady, shared.IssueInProgress,
		shared.IssueAccepted, shared.IssueCancelled,
		shared.IssueOpen, shared.IssueAccepting, shared.IssueRejected, shared.IssueClosed,
	} {
		if !ValidIssueStatus(status) {
			t.Errorf("ValidIssueStatus(%q) = false, want true", status)
		}
	}
	for _, bad := range []string{"", "doing", "in-progress", "accepted2"} {
		if ValidIssueStatus(bad) {
			t.Errorf("ValidIssueStatus(%q) = true, want false", bad)
		}
	}
}

func TestDisplayIssueStatusMapsLegacyOntoLifecycle(t *testing.T) {
	cases := map[string]string{
		shared.IssueDraft:      shared.IssueDraft,
		shared.IssueDiscussing: shared.IssueDiscussing,
		shared.IssueReady:      shared.IssueReady,
		shared.IssueInProgress: shared.IssueInProgress,
		shared.IssueAccepted:   shared.IssueAccepted,
		shared.IssueCancelled:  shared.IssueCancelled,
		// Legacy stored values map onto the new lifecycle.
		shared.IssueOpen:      shared.IssueDiscussing,
		shared.IssueAccepting: shared.IssueInProgress,
		shared.IssueRejected:  shared.IssueInProgress,
		shared.IssueClosed:    shared.IssueAccepted,
	}
	for in, want := range cases {
		if got := DisplayIssueStatus(in); got != want {
			t.Errorf("DisplayIssueStatus(%q) = %q, want %q", in, got, want)
		}
		if got := DisplayIssueStatus(DisplayIssueStatus(in)); got != want {
			t.Errorf("DisplayIssueStatus is not idempotent for %q: got %q, want %q", in, got, want)
		}
	}
	for _, legacy := range []string{shared.IssueOpen, shared.IssueAccepting, shared.IssueRejected, shared.IssueClosed} {
		if displayed := DisplayIssueStatus(legacy); displayed == legacy {
			t.Errorf("DisplayIssueStatus(%q) leaked the legacy status", legacy)
		}
	}
}

func TestIssueStatusTransitionsAllowedAndDenied(t *testing.T) {
	allowed := [][2]string{
		{shared.IssueDraft, shared.IssueDiscussing},
		{shared.IssueDiscussing, shared.IssueReady},
		{shared.IssueReady, shared.IssueInProgress},
		{shared.IssueInProgress, shared.IssueCancelled},
		{shared.IssueAccepted, shared.IssueInProgress}, // reopen
		{shared.IssueCancelled, shared.IssueDraft},     // reopen
		{shared.IssueDraft, shared.IssueReady},         // skip forward
		{shared.IssueInProgress, shared.IssueReady},    // back for rework
		{shared.IssueReady, shared.IssueDiscussing},    // back to requirements
		{shared.IssueDiscussing, shared.IssueCancelled},
		{shared.IssueDraft, shared.IssueDraft}, // no-op
	}
	for _, pair := range allowed {
		if !AllowedIssueStatusTransition(pair[0], pair[1]) {
			t.Errorf("AllowedIssueStatusTransition(%q, %q) = false, want true", pair[0], pair[1])
		}
	}

	denied := [][2]string{
		{shared.IssueDraft, shared.IssueAccepted},
		{shared.IssueInProgress, shared.IssueAccepted},
		{shared.IssueDraft, shared.IssueClosed},
		{shared.IssueDraft, shared.IssueAccepting},
		{shared.IssueDraft, shared.IssueRejected},
		{shared.IssueDraft, shared.IssueOpen},
		{shared.IssueAccepted, shared.IssueDraft},
		{shared.IssueDraft, "bogus"},
		{"bogus", shared.IssueDraft},
	}
	for _, pair := range denied {
		if AllowedIssueStatusTransition(pair[0], pair[1]) {
			t.Errorf("AllowedIssueStatusTransition(%q, %q) = true, want false", pair[0], pair[1])
		}
	}

	// accepted is never a transition target: it only comes from Final Rollup.
	for _, from := range IssueStatusLifecycle {
		for _, to := range IssueStatusTransitions(from) {
			if to == shared.IssueAccepted {
				t.Errorf("IssueStatusTransitions(%q) must not include accepted", from)
			}
		}
	}
}

func TestValidateIssueStatusTransition(t *testing.T) {
	for _, pair := range [][2]string{
		{shared.IssueDraft, shared.IssueDiscussing},
		{shared.IssueDiscussing, shared.IssueReady},
		{shared.IssueReady, shared.IssueInProgress},
		{shared.IssueInProgress, shared.IssueCancelled},
		{shared.IssueAccepted, shared.IssueReady},
	} {
		if err := ValidateIssueStatusTransition(pair[0], pair[1]); err != nil {
			t.Errorf("ValidateIssueStatusTransition(%q, %q) = %v, want nil", pair[0], pair[1], err)
		}
	}

	// accepted (and legacy closed) cannot be set directly: CONFLICT pointing at
	// the Final Rollup request card + decision.
	for _, to := range []string{shared.IssueAccepted, shared.IssueClosed} {
		err := ValidateIssueStatusTransition(shared.IssueInProgress, to)
		if err == nil || err.Code != shared.CodeConflict {
			t.Fatalf("ValidateIssueStatusTransition(in_progress, %q) = %v, want CONFLICT", to, err)
		}
		if !strings.Contains(err.Hint, "final_rollup") {
			t.Errorf("CONFLICT hint should point at final_rollup, got %q", err.Hint)
		}
	}

	// Legacy and unknown targets are BAD_ARG.
	for _, to := range []string{shared.IssueAccepting, shared.IssueRejected, shared.IssueOpen, "bogus"} {
		err := ValidateIssueStatusTransition(shared.IssueDraft, to)
		if err == nil || err.Code != shared.CodeBadArg {
			t.Fatalf("ValidateIssueStatusTransition(draft, %q) = %v, want BAD_ARG", to, err)
		}
	}

	// A disallowed lifecycle move is BAD_ARG and lists what is allowed instead.
	err := ValidateIssueStatusTransition(shared.IssueAccepted, shared.IssueDraft)
	if err == nil || err.Code != shared.CodeBadArg {
		t.Fatalf("accepted -> draft = %v, want BAD_ARG", err)
	}
	if !strings.Contains(err.Hint, shared.IssueInProgress) {
		t.Errorf("disallowed transition hint should list allowed targets, got %q", err.Hint)
	}
}

func TestIssueCreateAndUpdateStatusValidation(t *testing.T) {
	if IssueDefaultCreateStatus != shared.IssueDraft {
		t.Errorf("IssueDefaultCreateStatus = %q, want %q", IssueDefaultCreateStatus, shared.IssueDraft)
	}
	for _, status := range []string{"", shared.IssueDraft, shared.IssueDiscussing, shared.IssueReady, shared.IssueCancelled} {
		if !ValidIssueCreateStatus(status) {
			t.Errorf("ValidIssueCreateStatus(%q) = false, want true", status)
		}
		if err := ValidateIssueCreateStatus(status); err != nil {
			t.Errorf("ValidateIssueCreateStatus(%q) = %v, want nil", status, err)
		}
	}
	if err := ValidateIssueCreateStatus(shared.IssueAccepted); err == nil || err.Code != shared.CodeConflict {
		t.Errorf("create as accepted = %v, want CONFLICT", err)
	}
	if err := ValidateIssueCreateStatus(shared.IssueInProgress); err == nil || err.Code != shared.CodeBadArg {
		t.Errorf("create as in_progress = %v, want BAD_ARG", err)
	}
	if err := ValidateIssueCreateStatus(shared.IssueOpen); err == nil || err.Code != shared.CodeBadArg {
		t.Errorf("create as legacy open = %v, want BAD_ARG", err)
	}

	for _, status := range []string{shared.IssueDraft, shared.IssueDiscussing, shared.IssueReady, shared.IssueInProgress, shared.IssueCancelled} {
		if !ValidIssueUpdateStatus(status) {
			t.Errorf("ValidIssueUpdateStatus(%q) = false, want true", status)
		}
	}
	for _, status := range []string{shared.IssueAccepted, shared.IssueClosed, shared.IssueOpen, shared.IssueAccepting, shared.IssueRejected} {
		if ValidIssueUpdateStatus(status) {
			t.Errorf("ValidIssueUpdateStatus(%q) = true, want false", status)
		}
	}
}

func TestIssueStatusLabel(t *testing.T) {
	cases := map[string]string{
		shared.IssueDraft:      "草稿",
		shared.IssueDiscussing: "需求讨论 / 定稿中",
		shared.IssueReady:      "定稿待做",
		shared.IssueInProgress: "进行中",
		shared.IssueAccepted:   "已完成",
		shared.IssueCancelled:  "已取消",
		// Legacy values show through the same display mapping.
		shared.IssueOpen:      "需求讨论 / 定稿中",
		shared.IssueAccepting: "进行中",
		shared.IssueRejected:  "进行中",
		shared.IssueClosed:    "已完成",
	}
	for in, want := range cases {
		if got := IssueStatusLabel(in); got != want {
			t.Errorf("IssueStatusLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlanIssueStatusMigration(t *testing.T) {
	cases := []struct {
		name           string
		in             IssueStatusMigrationInput
		want           string
		reasonContains string
	}{
		{"draft stays", IssueStatusMigrationInput{IssueID: "i1", Status: shared.IssueDraft}, shared.IssueDraft, "draft"},
		{"open with started task", IssueStatusMigrationInput{IssueID: "i2", Status: shared.IssueOpen, HasStartedTask: true}, shared.IssueInProgress, "in_progress/done task"},
		{"open with branch evidence", IssueStatusMigrationInput{IssueID: "i3", Status: shared.IssueOpen, HasWorkEvidence: true}, shared.IssueInProgress, "work evidence"},
		{"open with frame only", IssueStatusMigrationInput{IssueID: "i4", Status: shared.IssueOpen, HasFrame: true}, shared.IssueReady, "Frame"},
		{"open planning item", IssueStatusMigrationInput{IssueID: "i5", Status: shared.IssueOpen}, shared.IssueDiscussing, "without Frame"},
		{"legacy accepting", IssueStatusMigrationInput{IssueID: "i6", Status: shared.IssueAccepting}, shared.IssueInProgress, "legacy"},
		{"legacy rejected", IssueStatusMigrationInput{IssueID: "i7", Status: shared.IssueRejected}, shared.IssueInProgress, "legacy"},
		{"legacy closed", IssueStatusMigrationInput{IssueID: "i8", Status: shared.IssueClosed}, shared.IssueAccepted, "closed"},
		{"already ready", IssueStatusMigrationInput{IssueID: "i9", Status: shared.IssueReady}, shared.IssueReady, "already"},
	}
	for _, tc := range cases {
		got := PlanIssueStatusMigration(tc.in)
		if got.From != tc.in.Status {
			t.Errorf("%s: From = %q, want %q", tc.name, got.From, tc.in.Status)
		}
		if got.To != tc.want {
			t.Errorf("%s: To = %q, want %q", tc.name, got.To, tc.want)
		}
		if !strings.Contains(got.Reason, tc.reasonContains) {
			t.Errorf("%s: Reason = %q, want substring %q", tc.name, got.Reason, tc.reasonContains)
		}
	}

	// Started work beats Frame: open with both a Frame and a started task moves
	// to in_progress, not ready.
	got := PlanIssueStatusMigration(IssueStatusMigrationInput{
		IssueID: "i10", Status: shared.IssueOpen, HasFrame: true, HasStartedTask: true,
	})
	if got.To != shared.IssueInProgress {
		t.Errorf("open with frame+started task = %q, want %q", got.To, shared.IssueInProgress)
	}
	if !got.Changed() {
		t.Error("open -> in_progress should report Changed()")
	}
	if PlanIssueStatusMigration(IssueStatusMigrationInput{IssueID: "i11", Status: shared.IssueDraft}).Changed() {
		t.Error("draft -> draft should not report Changed()")
	}
}

func TestBuildIssueStatusMigrationReport(t *testing.T) {
	report := BuildIssueStatusMigrationReport([]IssueStatusMigrationInput{
		{IssueID: "i1", Status: shared.IssueDraft},
		{IssueID: "i2", Status: shared.IssueOpen},
		{IssueID: "i3", Status: shared.IssueOpen, HasFrame: true},
		{IssueID: "i4", Status: shared.IssueOpen, HasStartedTask: true},
		{IssueID: "i5", Status: shared.IssueAccepting},
		{IssueID: "i6", Status: shared.IssueClosed},
	})
	if report.Total != 6 || report.Changed != 5 || report.Unchanged != 1 {
		t.Fatalf("report summary = total %d changed %d unchanged %d, want 6/5/1",
			report.Total, report.Changed, report.Unchanged)
	}
	wantCounts := map[string]int{
		shared.IssueDraft:      1,
		shared.IssueDiscussing: 1,
		shared.IssueReady:      1,
		shared.IssueInProgress: 2,
		shared.IssueAccepted:   1,
	}
	if len(report.Counts) != len(wantCounts) {
		t.Fatalf("report counts = %v, want %v", report.Counts, wantCounts)
	}
	for status, want := range wantCounts {
		if got := report.Counts[status]; got != want {
			t.Errorf("report count[%q] = %d, want %d", status, got, want)
		}
	}

	text := report.String()
	for _, want := range []string{
		"issue status migration: total=6 changed=5 unchanged=1",
		"discussing: 1",
		"ready: 1",
		"in_progress: 2",
		"i2: open -> discussing",
		"i4: open -> in_progress",
		"i6: closed -> accepted",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("migration report missing %q:\n%s", want, text)
		}
	}
}
