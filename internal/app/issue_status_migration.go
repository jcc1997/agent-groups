package app

import (
	"context"

	"agent-groups/internal/domain/work"
)

// issueStatusMigrator is the optional Store capability that applies the #71
// legacy issue-status data migration (sqlite.Store.MigrateIssueStatuses).
// Stores without it (test doubles) simply skip the migration.
type issueStatusMigrator interface {
	MigrateIssueStatuses(ctx context.Context) (work.IssueStatusMigrationReport, error)
}

const issueStatusMigrationAuditEntryLimit = 100

// MigrateIssueStatuses applies the #71 legacy issue-status data migration
// (draft stays draft; open splits into discussing/ready/in_progress from tasks
// and Frame; accepting/rejected -> in_progress; closed -> accepted) and returns
// its report. It is idempotent: an already-migrated database reports changed=0
// and writes nothing. When rows move, the report is logged and recorded as one
// `issue.status.migrate` audit row (actor=system).
func (a *App) MigrateIssueStatuses(ctx context.Context) (work.IssueStatusMigrationReport, error) {
	migrator, ok := a.store.(issueStatusMigrator)
	if !ok {
		return work.IssueStatusMigrationReport{}, nil
	}
	report, err := migrator.MigrateIssueStatuses(ctx)
	if err != nil {
		return work.IssueStatusMigrationReport{}, internal(err)
	}
	if report.Changed == 0 {
		return report, nil
	}
	a.log.Info("issue status migration applied",
		"total", report.Total,
		"changed", report.Changed,
		"unchanged", report.Unchanged,
		"counts", report.Counts,
	)
	entries := report.Entries
	truncated := false
	if len(entries) > issueStatusMigrationAuditEntryLimit {
		entries = entries[:issueStatusMigrationAuditEntryLimit]
		truncated = true
	}
	detail := map[string]any{
		"total":            report.Total,
		"changed":          report.Changed,
		"unchanged":        report.Unchanged,
		"counts":           report.Counts,
		"entries":          entries,
		"entriesTruncated": truncated,
	}
	a.audit(ctx, a.store, "system", "issue.status.migrate", "issues", detail)
	return report, nil
}

// migrateIssueStatusesOnStartup runs the migration on the hub startup path and
// keeps a failure from blocking startup (legacy rows stay readable through
// DisplayIssueStatus either way).
func (a *App) migrateIssueStatusesOnStartup(ctx context.Context) {
	if _, err := a.MigrateIssueStatuses(ctx); err != nil {
		a.log.Warn("issue status migration failed", "error", err)
	}
}
