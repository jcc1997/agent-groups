package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

type overviewAwaitingSortItem struct {
	item    shared.WorkOverviewAwaiting
	tieRoom string
	tieSeq  int64
	tieID   string
}

func overviewAwaitingLess(a, b overviewAwaitingSortItem) bool {
	if a.item.CreatedAt != b.item.CreatedAt {
		return a.item.CreatedAt < b.item.CreatedAt
	}
	if a.item.Kind != b.item.Kind {
		return a.item.Kind < b.item.Kind
	}
	if a.tieRoom != b.tieRoom {
		return a.tieRoom < b.tieRoom
	}
	if a.tieSeq != b.tieSeq {
		return a.tieSeq < b.tieSeq
	}
	if a.tieID != b.tieID {
		return a.tieID < b.tieID
	}
	return a.item.Title < b.item.Title
}

// WorkOverview computes the CoS-only global read model from existing tables:
// active project issue counts + current draft/open issue summaries, and all
// items waiting on the CoS (undecided Leader-room Final Rollup/Proposal
// requests plus unassigned draft issues). It is read-only and deterministic.
func (a *App) WorkOverview(ctx context.Context) (shared.WorkOverview, error) {
	out := shared.WorkOverview{
		Projects:    []shared.WorkOverviewProject{},
		AwaitingCoS: []shared.WorkOverviewAwaiting{},
	}
	pending, err := a.requests.PendingSnapshot(ctx, a.store)
	if err != nil {
		return out, internal(err)
	}
	projects, err := a.store.ListProjects(ctx)
	if err != nil {
		return out, internal(err)
	}
	// Explicit stable project ordering: created_at, then id for same-second
	// creation ties (ListProjects preserves the same primary order).
	sort.SliceStable(projects, func(i, j int) bool {
		if projects[i].CreatedAt != projects[j].CreatedAt {
			return projects[i].CreatedAt < projects[j].CreatedAt
		}
		return projects[i].ID < projects[j].ID
	})
	type projectBucket struct {
		project shared.Project
		raw     []shared.Issue
	}
	buckets := make([]projectBucket, 0, len(projects))
	var activeRaw []shared.Issue
	for _, project := range projects {
		if project.Status != shared.ProjectActive {
			continue
		}
		issues, lerr := a.store.ListIssues(ctx, project.ID)
		if lerr != nil {
			return out, internal(lerr)
		}
		bucket := projectBucket{project: project}
		for _, issue := range issues {
			if strings.TrimSpace(issue.ArchivedAt) != "" {
				continue
			}
			displayStatus := work.DisplayIssueStatus(issue.Status)
			if displayStatus == shared.IssueDraft || displayStatus == shared.IssueOpen {
				bucket.raw = append(bucket.raw, issue)
				activeRaw = append(activeRaw, issue)
			}
		}
		buckets = append(buckets, bucket)
	}

	decorated, err := a.decorateIssuesWithPending(ctx, a.store, activeRaw, pending)
	if err != nil {
		return out, internal(err)
	}
	byIssueID := make(map[string]shared.Issue, len(decorated))
	for _, issue := range decorated {
		byIssueID[issue.ID] = issue
	}

	// Re-read issue counts per active project (all statuses, archived counted
	// separately) and build summaries in fixed project creation order.
	for _, bucket := range buckets {
		projectOut := shared.WorkOverviewProject{
			ProjectID: bucket.project.ID,
			Name:      bucket.project.Name,
			Status:    bucket.project.Status,
			Issues:    []shared.WorkOverviewIssue{},
		}
		issues, lerr := a.store.ListIssues(ctx, bucket.project.ID)
		if lerr != nil {
			return out, internal(lerr)
		}
		sorted := append([]shared.Issue(nil), issues...)
		sort.SliceStable(sorted, func(i, j int) bool {
			if sorted[i].Number != sorted[j].Number {
				return sorted[i].Number < sorted[j].Number
			}
			if sorted[i].CreatedAt != sorted[j].CreatedAt {
				return sorted[i].CreatedAt < sorted[j].CreatedAt
			}
			return sorted[i].ID < sorted[j].ID
		})
		for _, issue := range sorted {
			if strings.TrimSpace(issue.ArchivedAt) != "" {
				projectOut.ArchivedIssues++
				continue
			}
			displayStatus := work.DisplayIssueStatus(issue.Status)
			switch displayStatus {
			case shared.IssueDraft:
				projectOut.Todo++
			case shared.IssueOpen:
				projectOut.InProgress++
			case shared.IssueAccepted:
				projectOut.Done++
			case shared.IssueCancelled:
				projectOut.Cancelled++
				continue
			default:
				continue
			}
			if displayStatus != shared.IssueDraft && displayStatus != shared.IssueOpen {
				continue
			}
			decoratedIssue, ok := byIssueID[issue.ID]
			if !ok {
				decoratedIssue = issue
			}
			summary := shared.WorkOverviewIssue{
				ID:               decoratedIssue.ID,
				Number:           decoratedIssue.Number,
				Title:            decoratedIssue.Title,
				Status:           displayStatus,
				Priority:         decoratedIssue.Priority,
				OwnerAgentID:     decoratedIssue.OwnerAgentID,
				OwnerName:        decoratedIssue.OwnerName,
				WaitingOnIssueID: decoratedIssue.WaitingOnIssueID,
				TaskDone:         decoratedIssue.TaskDone,
				TaskTotal:        decoratedIssue.TaskTotal,
				PendingRequest:   decoratedIssue.PendingRequest,
			}
			projectOut.Issues = append(projectOut.Issues, summary)
			unassignedDraft := strings.TrimSpace(issue.OwnerAgentID) == ""
			if ok {
				unassignedDraft = decoratedIssue.OwnerStatus != work.OwnerStatusActive
			}
			if displayStatus == shared.IssueDraft && unassignedDraft {
				out.AwaitingCoS = append(out.AwaitingCoS, shared.WorkOverviewAwaiting{
					Kind:      "issue_unassigned",
					ProjectID: projectOut.ProjectID,
					IssueID:   issue.ID,
					Number:    issue.Number,
					Title:     issue.Title,
					Status:    shared.IssueDraft,
					CreatedAt: issue.CreatedAt,
				})
			}
		}
		out.Projects = append(out.Projects, projectOut)
	}

	awaitItems := make([]overviewAwaitingSortItem, 0, len(pending.entries)+len(out.AwaitingCoS))
	for _, entry := range pending.entries {
		item := shared.WorkOverviewAwaiting{
			Kind:             entry.kind,
			RequestMessageID: entry.messageID,
			RoomID:           entry.roomID,
			AuthorID:         entry.authorID,
			AuthorName:       entry.authorName,
			Body:             entry.body,
			IssueIDs:         append([]string(nil), entry.issueIDs...),
			Title:            entry.title,
			CreatedAt:        entry.createdAt,
		}
		awaitItems = append(awaitItems, overviewAwaitingSortItem{
			item: item, tieRoom: entry.roomID, tieSeq: entry.seq, tieID: entry.messageID,
		})
	}
	for _, item := range out.AwaitingCoS {
		tie := fmt.Sprintf("%s|%020d|%s", item.ProjectID, int64(item.Number), item.IssueID)
		awaitItems = append(awaitItems, overviewAwaitingSortItem{
			item: item, tieRoom: item.ProjectID, tieID: tie,
		})
	}
	sort.SliceStable(awaitItems, func(i, j int) bool {
		return overviewAwaitingLess(awaitItems[i], awaitItems[j])
	})
	out.AwaitingCoS = make([]shared.WorkOverviewAwaiting, 0, len(awaitItems))
	for _, item := range awaitItems {
		out.AwaitingCoS = append(out.AwaitingCoS, item.item)
	}
	return out, nil
}

func toolWorkOverview(ctx context.Context, a *App, agentID string, raw json.RawMessage) (any, error) {
	if derr := decodeArgsStrict(raw, &struct{}{}); derr != nil {
		return nil, derr
	}
	agent, err := loadAgent(ctx, a, agentID)
	if err != nil {
		return nil, err
	}
	if agent.Role != shared.RoleCoS {
		return nil, shared.ForbiddenTool("work_overview is only allowed for the cos")
	}
	overview, err := a.WorkOverview(ctx)
	if err != nil {
		return nil, err
	}
	return overview, nil
}
