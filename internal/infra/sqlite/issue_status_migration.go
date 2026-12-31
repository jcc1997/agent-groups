package sqlite

import (
	"context"
	"fmt"

	"agent-groups/internal/domain/work"
)

// MigrateIssueStatuses applies the #71 issue-status data migration (CoS
// 2026-12-29) to the stored issue rows and returns the migration report: how
// many issues moved to which status and the deciding field for each row.
//
// Rule (data-based, see work.PlanIssueStatusMigration):
//
//	draft                        -> draft
//	open + in_progress/done task -> in_progress
//	open + task branch/mrUrl     -> in_progress (started-work evidence)
//	open + Frame, not started    -> ready
//	open without Frame           -> discussing
//	accepting / rejected         -> in_progress
//	closed                       -> accepted
//	lifecycle statuses           -> unchanged
//
// Only issues.status is rewritten (updated_at/closed_at/archived_at stay
// as-is) and all rewrites run in one transaction. It is idempotent: a second
// run reports changed=0 and writes nothing.
func (s *Store) MigrateIssueStatuses(ctx context.Context) (work.IssueStatusMigrationReport, error) {
	rows, err := s.query(ctx, `
		SELECT i.id,
		       i.status,
		       CASE WHEN TRIM(i.frame) <> '' THEN 1 ELSE 0 END,
		       EXISTS (SELECT 1 FROM tasks t WHERE t.issue_id = i.id AND t.status IN ('in_progress', 'done')),
		       EXISTS (SELECT 1 FROM tasks t WHERE t.issue_id = i.id AND (TRIM(t.branch) <> '' OR TRIM(t.mr_url) <> ''))
		  FROM issues i
		 ORDER BY i.id`)
	if err != nil {
		return work.IssueStatusMigrationReport{}, fmt.Errorf("list issues for status migration: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var inputs []work.IssueStatusMigrationInput
	for rows.Next() {
		var (
			in       work.IssueStatusMigrationInput
			hasFrame int
			started  int
			evidence int
		)
		if err := rows.Scan(&in.IssueID, &in.Status, &hasFrame, &started, &evidence); err != nil {
			return work.IssueStatusMigrationReport{}, fmt.Errorf("scan issue for status migration: %w", err)
		}
		in.HasFrame = hasFrame != 0
		in.HasStartedTask = started != 0
		in.HasWorkEvidence = evidence != 0
		inputs = append(inputs, in)
	}
	if err := rows.Err(); err != nil {
		return work.IssueStatusMigrationReport{}, fmt.Errorf("iterate issues for status migration: %w", err)
	}

	report := work.BuildIssueStatusMigrationReport(inputs)
	if report.Changed == 0 {
		return report, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return work.IssueStatusMigrationReport{}, fmt.Errorf("begin issue status migration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, entry := range report.Entries {
		if !entry.Changed() {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE issues SET status = ? WHERE id = ?`, entry.To, entry.IssueID); err != nil {
			return work.IssueStatusMigrationReport{}, fmt.Errorf("migrate issue %s status: %w", entry.IssueID, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return work.IssueStatusMigrationReport{}, fmt.Errorf("commit issue status migration: %w", err)
	}
	return report, nil
}
