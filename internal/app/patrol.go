package app

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/config"
	"agent-groups/internal/platform/id"
)

// Patrol constants (#148).
const (
	// noticeKindPatrolReminder is the Notice kind written when the automatic
	// patrol has findings for a target agent.
	noticeKindPatrolReminder = "patrol.reminder"
	// patrolAuditAction is the audit action recorded once per reminded finding.
	patrolAuditAction = "patrol.remind"
	// patrolReminderMaxListed bounds how many finding messages the reminder
	// headline spells out (the count still covers every finding).
	patrolReminderMaxListed = 3
	// patrolRunListLimit bounds patrol_status.runs.
	patrolRunListLimit = 20
	// patrolWatchdogRecent bounds patrol_status.watchdogs.recent.
	patrolWatchdogRecent = 5
	// patrolTitleMaxRunes keeps finding messages one line long.
	patrolTitleMaxRunes = 60
)

// PatrolFinding is one detected patrol condition before dedupe/grouping. The
// zero TargetAgentID means "no one to remind" (dropped by
// collectPatrolFindings).
type PatrolFinding struct {
	Key              string
	Rule             string
	SubjectID        string
	TargetAgentID    string
	IssueID          string
	TaskID           string
	AgentID          string
	RequestMessageID string
	RunID            string
	ProjectID        string
	At               string
	Message          string
	// RunFailed marks a release_stalled finding about a failed run (notified
	// at most once).
	RunFailed bool
}

// patrolPayloadItem is one finding carried in the patrol.reminder Notice
// payload.
type patrolPayloadItem struct {
	Rule             string `json:"rule"`
	Key              string `json:"key"`
	SubjectID        string `json:"subjectId,omitempty"`
	IssueID          string `json:"issueId,omitempty"`
	TaskID           string `json:"taskId,omitempty"`
	AgentID          string `json:"agentId,omitempty"`
	RequestMessageID string `json:"requestMessageId,omitempty"`
	RunID            string `json:"runId,omitempty"`
	Message          string `json:"message"`
}

// patrolThresholds maps [patrol] config seconds onto the domain thresholds
// and the reminder cooldown. Zero config values fall back to the domain
// defaults via WithDefaults.
func patrolThresholds(cfg config.Config) (work.PatrolThresholds, time.Duration) {
	sec := func(n int) time.Duration { return time.Duration(n) * time.Second }
	th := work.PatrolThresholds{
		ReadyAfter:         sec(cfg.Patrol.ReadyAfterSeconds),
		TaskIdleAfter:      sec(cfg.Patrol.TaskIdleAfterSeconds),
		TaskStaleAfter:     sec(cfg.Patrol.TaskStaleAfterSeconds),
		PendingAfter:       sec(cfg.Patrol.PendingAfterSeconds),
		AgentAfter:         sec(cfg.Patrol.AgentAfterSeconds),
		NoticeBacklogAfter: sec(cfg.Patrol.NoticeBacklogAfterSeconds),
		NoticeBacklogCount: cfg.Patrol.NoticeBacklogCount,
		ReleaseAfter:       sec(cfg.Patrol.ReleaseAfterSeconds),
	}.WithDefaults()
	return th, sec(cfg.Patrol.CooldownSeconds)
}

// setPatrolLastTick records the last patrol tick time (RFC3339) for
// patrol_status.
func (a *App) setPatrolLastTick(at string) {
	a.patrolMu.Lock()
	a.patrolLastTickAt = at
	a.patrolMu.Unlock()
}

// patrolLastTick returns the last patrol tick time (RFC3339, "" when none).
func (a *App) patrolLastTick() string {
	a.patrolMu.Lock()
	defer a.patrolMu.Unlock()
	return a.patrolLastTickAt
}

// runPatrolTick is one deterministic patrol pass (#148). It only reads work
// state and, for findings that are not cooling down, writes one
// patrol.reminder Notice per target agent, one patrol.remind audit per finding
// and the patrol_state dedupe rows. It never continues, retries, reassigns or
// edits anything. Tests call it directly with a fixed now.
//
// now is expected in the caller's own Location (the loop passes time.Now()):
// the quiet window is local time and is evaluated in that Location before now
// is converted to UTC for all timestamp comparisons and writes.
func (a *App) runPatrolTick(ctx context.Context, now time.Time) error {
	localNow := now
	now = now.UTC()
	nowStr := now.Format(time.RFC3339)

	cfg, err := a.Settings()
	if err != nil {
		return err
	}
	if !cfg.Patrol.Enabled {
		return nil
	}
	th, cooldown := patrolThresholds(cfg)
	// The quiet window is local time, evaluated in the caller's Location.
	if work.PatrolInQuietWindow(localNow, cfg.Patrol.QuietWindow) {
		a.setPatrolLastTick(nowStr)
		return nil
	}

	findings, err := a.collectPatrolFindings(ctx, now, th)
	if err != nil {
		return err
	}
	states, err := a.store.ListPatrolStates(ctx)
	if err != nil {
		return err
	}
	stateByKey := make(map[string]shared.PatrolState, len(states))
	for _, s := range states {
		stateByKey[s.Key] = s
	}
	present := make(map[string]bool, len(findings))
	for _, f := range findings {
		present[f.Key] = true
	}
	// A finding that no longer exists is resolved: drop its state so a
	// recurrence can remind again.
	var resolved []string
	for _, s := range states {
		if !present[s.Key] {
			resolved = append(resolved, s.Key)
			delete(stateByKey, s.Key)
		}
	}
	if err := a.store.DeletePatrolStates(ctx, resolved); err != nil {
		return err
	}

	var due []PatrolFinding
	for _, f := range findings {
		st, seen := stateByKey[f.Key]
		if seen {
			if work.PatrolCooldownActive(st.LastNotifiedAt, now, cooldown) {
				continue
			}
			// A failed release run is reminded at most once.
			if f.Rule == work.PatrolRuleReleaseStalled && f.RunFailed && st.NotifyCount >= 1 {
				continue
			}
		}
		due = append(due, f)
	}

	byTarget := map[string][]PatrolFinding{}
	for _, f := range due {
		if f.TargetAgentID == "" {
			continue
		}
		byTarget[f.TargetAgentID] = append(byTarget[f.TargetAgentID], f)
	}
	targets := make([]string, 0, len(byTarget))
	for target := range byTarget {
		targets = append(targets, target)
	}
	sort.Strings(targets)

	for _, target := range targets {
		a.emitPatrolReminder(ctx, target, byTarget[target], stateByKey, nowStr)
	}
	a.setPatrolLastTick(nowStr)
	return nil
}

// emitPatrolReminder writes one patrol.reminder Notice for target covering
// the whole group, wakes the target, then writes one patrol.remind audit and
// one patrol_state row per finding. It reports whether the Notice was stored.
func (a *App) emitPatrolReminder(ctx context.Context, target string, group []PatrolFinding, stateByKey map[string]shared.PatrolState, nowStr string) bool {
	items := make([]patrolPayloadItem, 0, len(group))
	messages := make([]string, 0, len(group))
	for _, f := range group {
		items = append(items, patrolPayloadItem{
			Rule:             f.Rule,
			Key:              f.Key,
			SubjectID:        f.SubjectID,
			IssueID:          f.IssueID,
			TaskID:           f.TaskID,
			AgentID:          f.AgentID,
			RequestMessageID: f.RequestMessageID,
			RunID:            f.RunID,
			Message:          f.Message,
		})
		messages = append(messages, f.Message)
	}
	payload := map[string]any{
		"message": patrolReminderHeadline(messages),
		"hint":    "巡检自动提醒（不会自动 continue/retry/改派）；按管理链处理。",
		"count":   len(group),
		"at":      nowStr,
		"items":   items,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		a.log.Warn("patrol reminder payload marshal failed", "targetAgentId", target, "error", err)
		return false
	}
	notice := shared.Notice{
		ID:        id.New("not"),
		AgentID:   target,
		Kind:      noticeKindPatrolReminder,
		Payload:   raw,
		Priority:  1,
		Status:    shared.NoticePending,
		CreatedAt: nowStr,
	}
	if err := a.store.InsertNotice(ctx, notice); err != nil {
		a.log.Warn("patrol.reminder notice insert failed", "targetAgentId", target, "error", err)
		return false
	}
	if a.dispatcher != nil {
		a.dispatcher.enqueueNotices(target)
	}
	for _, f := range group {
		prev := stateByKey[f.Key]
		notifyCount := prev.NotifyCount + 1
		firstSeenAt := prev.FirstSeenAt
		if firstSeenAt == "" {
			firstSeenAt = nowStr
		}
		a.audit(ctx, a.store, "system", patrolAuditAction, f.Key, map[string]any{
			"rule":          f.Rule,
			"targetAgentId": target,
			"notifyCount":   notifyCount,
			"message":       f.Message,
		})
		if outErr := a.store.UpsertPatrolState(ctx, shared.PatrolState{
			Key:            f.Key,
			Rule:           f.Rule,
			SubjectID:      f.SubjectID,
			TargetAgentID:  target,
			FirstSeenAt:    firstSeenAt,
			LastNotifiedAt: nowStr,
			NotifyCount:    notifyCount,
			UpdatedAt:      nowStr,
		}); outErr != nil {
			a.log.Warn("patrol state upsert failed", "key", f.Key, "error", outErr)
		}
		stateByKey[f.Key] = shared.PatrolState{
			Key:            f.Key,
			Rule:           f.Rule,
			SubjectID:      f.SubjectID,
			TargetAgentID:  target,
			FirstSeenAt:    firstSeenAt,
			LastNotifiedAt: nowStr,
			NotifyCount:    notifyCount,
			UpdatedAt:      nowStr,
		}
	}
	return true
}

// patrolReminderHeadline renders the one-line Notice message:
// "巡检：N 条需要你处理：① msg ② msg ③ msg（共 N 条）" (at most 3 listed).
func patrolReminderHeadline(messages []string) string {
	marks := []string{"①", "②", "③"}
	listed := messages
	if len(listed) > patrolReminderMaxListed {
		listed = listed[:patrolReminderMaxListed]
	}
	parts := make([]string, 0, len(listed))
	for i, m := range listed {
		parts = append(parts, marks[i]+m)
	}
	return fmt.Sprintf("巡检：%d 条需要你处理：%s（共 %d 条）", len(messages), strings.Join(parts, " "), len(messages))
}

// patrolShort trims a display name for a one-line finding message.
func patrolShort(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" {
		return "未命名"
	}
	return truncateRunes(s, patrolTitleMaxRunes)
}

// patrolDuration renders a threshold duration compactly (30m, 2h, 45s).
func patrolDuration(d time.Duration) string {
	if d%time.Hour == 0 && d >= time.Hour {
		return fmt.Sprintf("%dh", d/time.Hour)
	}
	if d%time.Minute == 0 && d >= time.Minute {
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return d.Round(time.Second).String()
}

// patrolArchived reports whether an agent is archived (flag or status).
func patrolArchived(ag shared.Agent) bool {
	return ag.ArchivedAt != "" || ag.Status == shared.AgentArchived
}

// collectPatrolFindings evaluates every patrol rule against the current read
// model. It is read-only. Findings without a target agent are dropped.
func (a *App) collectPatrolFindings(ctx context.Context, now time.Time, th work.PatrolThresholds) ([]PatrolFinding, error) {
	agents, err := a.store.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]shared.Agent, len(agents))
	cosID := ""
	for _, ag := range agents {
		byID[ag.ID] = ag
		if cosID == "" && ag.Role == shared.RoleCoS && !patrolArchived(ag) {
			cosID = ag.ID
		}
	}
	issues, err := a.store.ListAllIssues(ctx)
	if err != nil {
		return nil, err
	}
	issueByID := make(map[string]shared.Issue, len(issues))
	for _, is := range issues {
		issueByID[is.ID] = is
	}
	tasks, err := a.store.ListAllTasks(ctx)
	if err != nil {
		return nil, err
	}
	taskCountByIssue := make(map[string]int, len(issues))
	for _, t := range tasks {
		taskCountByIssue[t.IssueID]++
	}
	pending, err := a.PendingRequests(ctx, shared.PendingRequestFilter{Limit: pendingRequestsMaxLimit})
	if err != nil {
		return nil, err
	}
	runs, err := a.store.ListPatrolRuns(ctx, "")
	if err != nil {
		return nil, err
	}

	findings := []PatrolFinding{}
	add := func(f PatrolFinding) {
		if f.TargetAgentID != "" {
			findings = append(findings, f)
		}
	}

	// ready_unclaimed: a ready issue with no tasks at all.
	for _, is := range issues {
		if is.ArchivedAt != "" || work.DisplayIssueStatus(is.Status) != shared.IssueReady {
			continue
		}
		if taskCountByIssue[is.ID] > 0 {
			continue
		}
		at := is.UpdatedAt
		if at == "" {
			at = is.CreatedAt
		}
		if !work.PatrolOverdue(at, now, th.ReadyAfter) {
			continue
		}
		add(PatrolFinding{
			Key:           work.PatrolKey(work.PatrolRuleReadyUnclaimed, is.ID),
			Rule:          work.PatrolRuleReadyUnclaimed,
			SubjectID:     is.ID,
			TargetAgentID: work.PatrolIssueOwnerTarget(is, byID, cosID),
			IssueID:       is.ID,
			ProjectID:     is.ProjectID,
			At:            at,
			Message: fmt.Sprintf("issue #%d「%s」已 ready 超过 %s 仍未拆 task",
				is.Number, patrolShort(is.Title), patrolDuration(th.ReadyAfter)),
		})
	}

	// task_idle / task_stale: one finding at most per task (idle wins).
	for _, t := range tasks {
		if t.Status != shared.TaskInProgress && t.Status != shared.TaskBlocked {
			continue
		}
		is, hasIssue := issueByID[t.IssueID]
		if hasIssue && is.ArchivedAt != "" {
			continue
		}
		issueLabel := ""
		if hasIssue {
			issueLabel = fmt.Sprintf("（issue #%d）", is.Number)
		}
		owner := byID[t.OwnerAgentID]
		if t.Status == shared.TaskInProgress {
			if t.OwnerAgentID != "" && owner.ID != "" && owner.Status == shared.AgentIdle &&
				work.PatrolOverdue(t.UpdatedAt, now, th.TaskIdleAfter) {
				add(PatrolFinding{
					Key:           work.PatrolKey(work.PatrolRuleTaskIdle, t.ID),
					Rule:          work.PatrolRuleTaskIdle,
					SubjectID:     t.ID,
					TargetAgentID: work.PatrolTaskTarget(t, byID, cosID),
					IssueID:       t.IssueID,
					TaskID:        t.ID,
					At:            t.UpdatedAt,
					Message: fmt.Sprintf("task「%s」%s owner「%s」idle 已超过 %s",
						patrolShort(t.Title), issueLabel, patrolShort(owner.Name), patrolDuration(th.TaskIdleAfter)),
				})
				continue
			}
		}
		if work.PatrolOverdue(t.UpdatedAt, now, th.TaskStaleAfter) {
			add(PatrolFinding{
				Key:           work.PatrolKey(work.PatrolRuleTaskStale, t.ID),
				Rule:          work.PatrolRuleTaskStale,
				SubjectID:     t.ID,
				TargetAgentID: work.PatrolTaskTarget(t, byID, cosID),
				IssueID:       t.IssueID,
				TaskID:        t.ID,
				At:            t.UpdatedAt,
				Message: fmt.Sprintf("task「%s」%s 状态 %s，已超过 %s 未更新",
					patrolShort(t.Title), issueLabel, t.Status, patrolDuration(th.TaskStaleAfter)),
			})
		}
	}

	// pending_overdue: undecided handback/final_rollup/proposal requests.
	for _, p := range pending.Items {
		if !work.PatrolOverdue(p.CreatedAt, now, th.PendingAfter) {
			continue
		}
		target := cosID
		if p.Kind == shared.RequestKindHandback {
			if is, ok := issueByID[p.IssueID]; ok {
				target = work.PatrolIssueOwnerTarget(is, byID, cosID)
			}
		}
		subject := ""
		switch {
		case p.IssueNumber > 0:
			subject = fmt.Sprintf("（issue #%d「%s」）", p.IssueNumber, patrolShort(p.IssueTitle))
		case strings.TrimSpace(p.Title) != "":
			subject = fmt.Sprintf("「%s」", patrolShort(p.Title))
		}
		add(PatrolFinding{
			Key:              work.PatrolKey(work.PatrolRulePendingOverdue, p.RequestMessageID),
			Rule:             work.PatrolRulePendingOverdue,
			SubjectID:        p.RequestMessageID,
			TargetAgentID:    target,
			IssueID:          p.IssueID,
			TaskID:           p.TaskID,
			RequestMessageID: p.RequestMessageID,
			ProjectID:        p.ProjectID,
			At:               p.CreatedAt,
			Message: fmt.Sprintf("%s 请求%s等待裁决已超过 %s",
				p.Kind, subject, patrolDuration(th.PendingAfter)),
		})
	}

	// agent_unrecovered: non-archived agents left in error/stalled.
	for _, ag := range agents {
		if patrolArchived(ag) {
			continue
		}
		if ag.Status != shared.AgentError && ag.Status != shared.AgentStalled {
			continue
		}
		at := ag.LastErrorAt
		if at == "" {
			at = ag.UpdatedAt
		}
		if !work.PatrolOverdue(at, now, th.AgentAfter) {
			continue
		}
		add(PatrolFinding{
			Key:           work.PatrolKey(work.PatrolRuleAgentUnrecovered, ag.ID),
			Rule:          work.PatrolRuleAgentUnrecovered,
			SubjectID:     ag.ID,
			TargetAgentID: work.PatrolEscalate(ag, byID, cosID),
			AgentID:       ag.ID,
			At:            at,
			Message: fmt.Sprintf("agent「%s」(%s) 处于 %s 已超过 %s 未恢复",
				patrolShort(ag.Name), ag.Role, ag.Status, patrolDuration(th.AgentAfter)),
		})
	}

	// notice_backlog: an agent's own pending notices (patrol reminders are
	// excluded so the patrol never feeds itself).
	if th.NoticeBacklogCount > 0 {
		for _, ag := range agents {
			if patrolArchived(ag) {
				continue
			}
			notices, nerr := a.store.PendingNotices(ctx, ag.ID)
			if nerr != nil {
				return nil, nerr
			}
			count := 0
			oldest := ""
			for _, n := range notices {
				if n.Kind == noticeKindPatrolReminder {
					continue
				}
				count++
				if oldest == "" || n.CreatedAt < oldest {
					oldest = n.CreatedAt
				}
			}
			if count < th.NoticeBacklogCount || !work.PatrolOverdue(oldest, now, th.NoticeBacklogAfter) {
				continue
			}
			add(PatrolFinding{
				Key:           work.PatrolKey(work.PatrolRuleNoticeBacklog, ag.ID),
				Rule:          work.PatrolRuleNoticeBacklog,
				SubjectID:     ag.ID,
				TargetAgentID: ag.ID,
				AgentID:       ag.ID,
				At:            oldest,
				Message: fmt.Sprintf("agent「%s」有 %d 条待读 notice，最旧一条已等待超过 %s",
					patrolShort(ag.Name), count, patrolDuration(th.NoticeBacklogAfter)),
			})
		}
	}

	// release_stalled: a running release/verify run past its window, or a
	// failed run that was never wrapped up.
	for _, r := range runs {
		var at, msg string
		failed := false
		switch r.Status {
		case shared.PatrolRunFailed:
			failed = true
			at = firstNonEmpty(r.FinishedAt, r.UpdatedAt, r.StartedAt)
			msg = fmt.Sprintf("release run「%s」(%s) 状态 failed，需要人确认", patrolShort(r.Name), r.Kind)
		case shared.PatrolRunRunning:
			at = r.StartedAt
			if !work.PatrolOverdue(at, now, th.ReleaseAfter) {
				continue
			}
			msg = fmt.Sprintf("release run「%s」(%s) 已 running 超过 %s 未结束",
				patrolShort(r.Name), r.Kind, patrolDuration(th.ReleaseAfter))
		default:
			continue
		}
		add(PatrolFinding{
			Key:           work.PatrolKey(work.PatrolRuleReleaseStalled, r.ID),
			Rule:          work.PatrolRuleReleaseStalled,
			SubjectID:     r.ID,
			TargetAgentID: cosID,
			RunID:         r.ID,
			At:            at,
			Message:       msg,
			RunFailed:     failed,
		})
	}

	return findings, nil
}

// ----- patrol_status read model (patrol_status tool + Boss HTTP) -----

// PatrolStatusView is the read model returned by the patrol_status tool and
// GET /api/v1/patrol/status.
type PatrolStatusView struct {
	Enabled         bool                     `json:"enabled"`
	IntervalSeconds int                      `json:"intervalSeconds"`
	CooldownSeconds int                      `json:"cooldownSeconds"`
	QuietWindow     string                   `json:"quietWindow"`
	InQuietWindow   bool                     `json:"inQuietWindow"`
	Thresholds      PatrolStatusThresholds   `json:"thresholds"`
	LastTickAt      string                   `json:"lastTickAt"`
	NextTickAt      string                   `json:"nextTickAt"`
	Findings        []PatrolStatusFinding    `json:"findings"`
	Runs            []PatrolStatusRun        `json:"runs"`
	Watchdogs       PatrolStatusWatchdogList `json:"watchdogs"`
}

// PatrolStatusThresholds mirrors the resolved patrol thresholds in seconds.
type PatrolStatusThresholds struct {
	ReadyAfterSeconds         int `json:"readyAfterSeconds"`
	TaskIdleAfterSeconds      int `json:"taskIdleAfterSeconds"`
	TaskStaleAfterSeconds     int `json:"taskStaleAfterSeconds"`
	PendingAfterSeconds       int `json:"pendingAfterSeconds"`
	AgentAfterSeconds         int `json:"agentAfterSeconds"`
	NoticeBacklogCount        int `json:"noticeBacklogCount"`
	NoticeBacklogAfterSeconds int `json:"noticeBacklogAfterSeconds"`
	ReleaseAfterSeconds       int `json:"releaseAfterSeconds"`
}

// PatrolStatusFinding is one patrol_state row plus its cooldown projection.
type PatrolStatusFinding struct {
	Key            string `json:"key"`
	Rule           string `json:"rule"`
	SubjectID      string `json:"subjectId,omitempty"`
	TargetAgentID  string `json:"targetAgentId,omitempty"`
	FirstSeenAt    string `json:"firstSeenAt,omitempty"`
	LastNotifiedAt string `json:"lastNotifiedAt,omitempty"`
	NotifyCount    int    `json:"notifyCount"`
	CooldownUntil  string `json:"cooldownUntil,omitempty"`
}

// PatrolStatusRun is one release/verify run row.
type PatrolStatusRun struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Note       string `json:"note,omitempty"`
	URL        string `json:"url,omitempty"`
	StartedAt  string `json:"startedAt,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
	FinishedAt string `json:"finishedAt,omitempty"`
}

// PatrolStatusWatchdog is a watchdog projection without secret/hash/callback
// fields.
type PatrolStatusWatchdog struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	TargetAgentID string `json:"targetAgentId,omitempty"`
	Trigger       string `json:"trigger"`
	Status        string `json:"status"`
	NextFireAt    string `json:"nextFireAt,omitempty"`
	LastFiredAt   string `json:"lastFiredAt,omitempty"`
	FireCount     int    `json:"fireCount"`
}

// PatrolStatusWatchdogList summarizes watchdogs for patrol_status.
type PatrolStatusWatchdogList struct {
	Total  int                    `json:"total"`
	Active int                    `json:"active"`
	Paused int                    `json:"paused"`
	Recent []PatrolStatusWatchdog `json:"recent"`
}

// PatrolStatus builds the patrol_status read model: current config, in-memory
// last tick, patrol_state findings with cooldown, recent runs and a watchdog
// summary.
func (a *App) PatrolStatus(ctx context.Context) (PatrolStatusView, error) {
	cfg, err := a.Settings()
	if err != nil {
		return PatrolStatusView{}, err
	}
	th, cooldown := patrolThresholds(cfg)
	localNow := time.Now()
	now := localNow.UTC()

	out := PatrolStatusView{
		Enabled:         cfg.Patrol.Enabled,
		IntervalSeconds: cfg.Patrol.IntervalSeconds,
		CooldownSeconds: cfg.Patrol.CooldownSeconds,
		QuietWindow:     cfg.Patrol.QuietWindow,
		InQuietWindow:   work.PatrolInQuietWindow(localNow, cfg.Patrol.QuietWindow),
		Thresholds: PatrolStatusThresholds{
			ReadyAfterSeconds:         int(th.ReadyAfter / time.Second),
			TaskIdleAfterSeconds:      int(th.TaskIdleAfter / time.Second),
			TaskStaleAfterSeconds:     int(th.TaskStaleAfter / time.Second),
			PendingAfterSeconds:       int(th.PendingAfter / time.Second),
			AgentAfterSeconds:         int(th.AgentAfter / time.Second),
			NoticeBacklogCount:        th.NoticeBacklogCount,
			NoticeBacklogAfterSeconds: int(th.NoticeBacklogAfter / time.Second),
			ReleaseAfterSeconds:       int(th.ReleaseAfter / time.Second),
		},
		LastTickAt: a.patrolLastTick(),
		Findings:   []PatrolStatusFinding{},
		Runs:       []PatrolStatusRun{},
	}
	if out.Enabled && out.LastTickAt != "" {
		if last, perr := time.Parse(time.RFC3339, out.LastTickAt); perr == nil {
			out.NextTickAt = last.Add(time.Duration(cfg.Patrol.IntervalSeconds) * time.Second).UTC().Format(time.RFC3339)
		}
	}

	states, err := a.store.ListPatrolStates(ctx)
	if err != nil {
		return PatrolStatusView{}, err
	}
	for _, s := range states {
		item := PatrolStatusFinding{
			Key:            s.Key,
			Rule:           s.Rule,
			SubjectID:      s.SubjectID,
			TargetAgentID:  s.TargetAgentID,
			FirstSeenAt:    s.FirstSeenAt,
			LastNotifiedAt: s.LastNotifiedAt,
			NotifyCount:    s.NotifyCount,
		}
		if work.PatrolCooldownActive(s.LastNotifiedAt, now, cooldown) {
			if last, perr := time.Parse(time.RFC3339, s.LastNotifiedAt); perr == nil {
				item.CooldownUntil = last.Add(cooldown).UTC().Format(time.RFC3339)
			}
		}
		out.Findings = append(out.Findings, item)
	}

	runs, err := a.store.ListPatrolRuns(ctx, "")
	if err != nil {
		return PatrolStatusView{}, err
	}
	if len(runs) > patrolRunListLimit {
		runs = runs[:patrolRunListLimit]
	}
	for _, r := range runs {
		out.Runs = append(out.Runs, PatrolStatusRun{
			ID:         r.ID,
			Kind:       r.Kind,
			Name:       r.Name,
			Status:     r.Status,
			Note:       r.Note,
			URL:        r.URL,
			StartedAt:  r.StartedAt,
			UpdatedAt:  r.UpdatedAt,
			FinishedAt: r.FinishedAt,
		})
	}

	watchdogs, err := a.store.ListWatchdogs(ctx, "")
	if err != nil {
		return PatrolStatusView{}, err
	}
	out.Watchdogs = PatrolStatusWatchdogList{
		Total:  len(watchdogs),
		Recent: []PatrolStatusWatchdog{},
	}
	for _, w := range watchdogs {
		switch w.Status {
		case shared.WatchdogActive:
			out.Watchdogs.Active++
		case shared.WatchdogPaused:
			out.Watchdogs.Paused++
		}
	}
	// The store lists watchdogs oldest first; recent = newest first.
	for i := len(watchdogs) - 1; i >= 0 && len(out.Watchdogs.Recent) < patrolWatchdogRecent; i-- {
		w := watchdogs[i]
		out.Watchdogs.Recent = append(out.Watchdogs.Recent, PatrolStatusWatchdog{
			ID:            w.ID,
			Name:          w.Name,
			TargetAgentID: w.TargetAgentID,
			Trigger:       w.Trigger,
			Status:        w.Status,
			NextFireAt:    w.NextFireAt,
			LastFiredAt:   w.LastFiredAt,
			FireCount:     w.FireCount,
		})
	}
	return out, nil
}

// PatrolRunStartInput is the decoded patrol_run_start payload.
type PatrolRunStartInput struct {
	Kind string
	Name string
	URL  string
	Note string
}

// PatrolRunEndInput is the decoded patrol_run_end payload.
type PatrolRunEndInput struct {
	RunID  string
	Status string
	Note   *string
	URL    *string
}

// StartPatrolRun registers a running release/verify run (CoS only at the tool
// layer; Boss HTTP is not offered for runs).
func (a *App) StartPatrolRun(ctx context.Context, in PatrolRunStartInput) (shared.PatrolRun, error) {
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = "release"
	}
	if len([]rune(kind)) > 40 {
		return shared.PatrolRun{}, shared.BadArg("kind is too long (max 40 runes)")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return shared.PatrolRun{}, shared.BadArg("name is required")
	}
	if len([]rune(name)) > 200 {
		return shared.PatrolRun{}, shared.BadArg("name is too long (max 200 runes)")
	}
	url := strings.TrimSpace(in.URL)
	if len([]rune(url)) > 500 {
		return shared.PatrolRun{}, shared.BadArg("url is too long (max 500 runes)")
	}
	note := strings.TrimSpace(in.Note)
	if len([]rune(note)) > 500 {
		return shared.PatrolRun{}, shared.BadArg("note is too long (max 500 runes)")
	}
	nowStr := nowString()
	run := shared.PatrolRun{
		ID:        id.New("prun"),
		Kind:      kind,
		Name:      name,
		Status:    shared.PatrolRunRunning,
		Note:      note,
		URL:       url,
		StartedAt: nowStr,
		UpdatedAt: nowStr,
	}
	if err := a.store.CreatePatrolRun(ctx, run); err != nil {
		return shared.PatrolRun{}, internal(err)
	}
	return run, nil
}

// EndPatrolRun closes a run as passed or failed and stamps finishedAt.
func (a *App) EndPatrolRun(ctx context.Context, in PatrolRunEndInput) (shared.PatrolRun, error) {
	runID := strings.TrimSpace(in.RunID)
	if runID == "" {
		return shared.PatrolRun{}, shared.BadArg("runId is required")
	}
	status := strings.TrimSpace(in.Status)
	if status != shared.PatrolRunPassed && status != shared.PatrolRunFailed {
		return shared.PatrolRun{}, shared.BadArg("status must be passed or failed")
	}
	if in.Note != nil && len([]rune(*in.Note)) > 500 {
		return shared.PatrolRun{}, shared.BadArg("note is too long (max 500 runes)")
	}
	if in.URL != nil && len([]rune(*in.URL)) > 500 {
		return shared.PatrolRun{}, shared.BadArg("url is too long (max 500 runes)")
	}
	run, found, err := a.store.GetPatrolRun(ctx, runID)
	if err != nil {
		return shared.PatrolRun{}, internal(err)
	}
	if !found {
		return shared.PatrolRun{}, shared.NotFound("patrol run not found")
	}
	nowStr := nowString()
	run.Status = status
	run.FinishedAt = nowStr
	run.UpdatedAt = nowStr
	if in.Note != nil {
		if v := strings.TrimSpace(*in.Note); v != "" {
			run.Note = v
		}
	}
	if in.URL != nil {
		if v := strings.TrimSpace(*in.URL); v != "" {
			run.URL = v
		}
	}
	if err := a.store.UpdatePatrolRun(ctx, run); err != nil {
		return shared.PatrolRun{}, internal(err)
	}
	return run, nil
}
