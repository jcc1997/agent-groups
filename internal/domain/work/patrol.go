package work

import (
	"strings"
	"time"

	"agent-groups/internal/domain/shared"
)

// Patrol rule names (#148): the stable identifiers carried on patrol.reminder
// notices and audit detail.
const (
	PatrolRuleReadyUnclaimed   = "ready_unclaimed"
	PatrolRuleTaskIdle         = "task_idle"
	PatrolRuleTaskStale        = "task_stale"
	PatrolRulePendingOverdue   = "pending_overdue"
	PatrolRuleAgentUnrecovered = "agent_unrecovered"
	PatrolRuleNoticeBacklog    = "notice_backlog"
	PatrolRuleReleaseStalled   = "release_stalled"
)

// PatrolThresholds holds the per-rule thresholds that decide whether a
// subject is overdue. A zero value means "use the default"; use WithDefaults
// to resolve that.
type PatrolThresholds struct {
	ReadyAfter         time.Duration // default 30m
	TaskIdleAfter      time.Duration // default 15m
	TaskStaleAfter     time.Duration // default 2h
	PendingAfter       time.Duration // default 30m
	AgentAfter         time.Duration // default 10m
	NoticeBacklogAfter time.Duration // default 30m
	NoticeBacklogCount int           // default 5
	ReleaseAfter       time.Duration // default 30m
}

// DefaultPatrolThresholds returns the built-in patrol thresholds.
func DefaultPatrolThresholds() PatrolThresholds {
	return PatrolThresholds{
		ReadyAfter:         30 * time.Minute,
		TaskIdleAfter:      15 * time.Minute,
		TaskStaleAfter:     2 * time.Hour,
		PendingAfter:       30 * time.Minute,
		AgentAfter:         10 * time.Minute,
		NoticeBacklogAfter: 30 * time.Minute,
		NoticeBacklogCount: 5,
		ReleaseAfter:       30 * time.Minute,
	}
}

// WithDefaults returns t with every unset (zero or negative) field replaced
// by its built-in default.
func (t PatrolThresholds) WithDefaults() PatrolThresholds {
	d := DefaultPatrolThresholds()
	if t.ReadyAfter <= 0 {
		t.ReadyAfter = d.ReadyAfter
	}
	if t.TaskIdleAfter <= 0 {
		t.TaskIdleAfter = d.TaskIdleAfter
	}
	if t.TaskStaleAfter <= 0 {
		t.TaskStaleAfter = d.TaskStaleAfter
	}
	if t.PendingAfter <= 0 {
		t.PendingAfter = d.PendingAfter
	}
	if t.AgentAfter <= 0 {
		t.AgentAfter = d.AgentAfter
	}
	if t.NoticeBacklogAfter <= 0 {
		t.NoticeBacklogAfter = d.NoticeBacklogAfter
	}
	if t.NoticeBacklogCount <= 0 {
		t.NoticeBacklogCount = d.NoticeBacklogCount
	}
	if t.ReleaseAfter <= 0 {
		t.ReleaseAfter = d.ReleaseAfter
	}
	return t
}

// PatrolOverdue reports whether the RFC3339 timestamp `at` is at least
// `after` older than `now`. An empty or unparseable `at` is never overdue.
// Exactly `after` counts as overdue.
func PatrolOverdue(at string, now time.Time, after time.Duration) bool {
	t, ok := parsePatrolTime(at)
	if !ok {
		return false
	}
	return now.Sub(t) >= after
}

// PatrolInQuietWindow reports whether `now` falls inside the local-time quiet
// window `window`, formatted "HH:MM-HH:MM". The start minute is included and
// the end minute is excluded. Windows may cross midnight (e.g. 23:00-08:00).
// An empty, malformed window, or one whose start equals its end, is never
// quiet. The window is evaluated in now's own Location.
func PatrolInQuietWindow(now time.Time, window string) bool {
	window = strings.TrimSpace(window)
	if window == "" {
		return false
	}
	parts := strings.Split(window, "-")
	if len(parts) != 2 {
		return false
	}
	start, ok := parseClockMinute(parts[0])
	if !ok {
		return false
	}
	end, ok := parseClockMinute(parts[1])
	if !ok {
		return false
	}
	if start == end {
		return false
	}
	cur := now.Hour()*60 + now.Minute()
	if start < end {
		return cur >= start && cur < end
	}
	// Cross-midnight window: [start, 24:00) union [00:00, end).
	return cur >= start || cur < end
}

// parseClockMinute parses a strict "HH:MM" clock time into minutes since
// midnight (0..1439).
func parseClockMinute(s string) (int, bool) {
	if len(s) != 5 || s[2] != ':' {
		return 0, false
	}
	for _, i := range []int{0, 1, 3, 4} {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	hour := int(s[0]-'0')*10 + int(s[1]-'0')
	minute := int(s[3]-'0')*10 + int(s[4]-'0')
	if hour > 23 || minute > 59 {
		return 0, false
	}
	return hour*60 + minute, true
}

// PatrolManagerUsable reports whether an agent can be reminded: it must not be
// archived and its runtime status must be starting, idle, or running.
func PatrolManagerUsable(a shared.Agent) bool {
	if a.ArchivedAt != "" {
		return false
	}
	switch a.Status {
	case shared.AgentStarting, shared.AgentIdle, shared.AgentRunning:
		return true
	default:
		return false
	}
}

// PatrolEscalate routes a patrol reminder for `agent` up its management
// chain: a Niuma escalates to its Leader when that Leader exists and is
// usable, otherwise to the CoS; a Leader escalates to the CoS; the CoS is
// never reminded (empty string). It returns "" when no target applies.
func PatrolEscalate(agent shared.Agent, byID map[string]shared.Agent, cosID string) string {
	switch agent.Role {
	case shared.RoleNiuma:
		if agent.LeaderID != "" {
			if leader, ok := byID[agent.LeaderID]; ok && PatrolManagerUsable(leader) {
				return leader.ID
			}
		}
		return cosID
	case shared.RoleLeader:
		return cosID
	case shared.RoleCoS:
		return ""
	default:
		return ""
	}
}

// PatrolTaskTarget resolves who to remind about an overdue task: the task
// owner's escalation target when the owner exists, otherwise the CoS.
func PatrolTaskTarget(task shared.Task, byID map[string]shared.Agent, cosID string) string {
	if task.OwnerAgentID != "" {
		if owner, ok := byID[task.OwnerAgentID]; ok {
			return PatrolEscalate(owner, byID, cosID)
		}
	}
	return cosID
}

// PatrolIssueOwnerTarget resolves who to remind about an overdue issue: the
// issue owner when it exists and is usable, otherwise the CoS.
func PatrolIssueOwnerTarget(issue shared.Issue, byID map[string]shared.Agent, cosID string) string {
	if issue.OwnerAgentID != "" {
		if owner, ok := byID[issue.OwnerAgentID]; ok && PatrolManagerUsable(owner) {
			return owner.ID
		}
	}
	return cosID
}

// PatrolCooldownActive reports whether a reminder sent at `lastNotifiedAt`
// (RFC3339) is still inside its cooldown window at `now`. An empty or
// unparseable timestamp is never cooling down.
func PatrolCooldownActive(lastNotifiedAt string, now time.Time, cooldown time.Duration) bool {
	t, ok := parsePatrolTime(lastNotifiedAt)
	if !ok {
		return false
	}
	return now.Sub(t) < cooldown
}

// PatrolKey builds the dedupe/cooldown key for a rule and its subject (a
// task/issue/agent id).
func PatrolKey(rule, subjectID string) string {
	return rule + ":" + subjectID
}

func parsePatrolTime(s string) (time.Time, bool) {
	if strings.TrimSpace(s) == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
