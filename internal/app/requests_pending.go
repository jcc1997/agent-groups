package app

import (
	"context"
	"reflect"
	"sort"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// maxPendingRequestScan bounds the messages read per Leader room while
// deriving pending request projections. The projection is always computed
// from existing tables (no persisted copy to drift from request_decisions).
const maxPendingRequestScan = 1000000

type pendingRequestCandidate struct {
	pending shared.IssuePendingRequest
	seq     int64
}

type pendingRequestEntry struct {
	kind       string
	messageID  string
	roomID     string
	authorID   string
	authorName string
	body       string
	title      string
	url        string
	issueIDs   []string
	projectID  string
	seq        int64
	createdAt  string
}

// pendingHandbackEntry is one undecided Handback request projected from an
// office room. It carries the target task/issue summary so work_overview and
// task reads can group pending handbacks without extra lookups.
type pendingHandbackEntry struct {
	messageID   string
	roomID      string
	authorID    string
	authorName  string
	body        string
	url         string
	createdAt   string
	seq         int64
	taskID      string
	issueID     string
	taskStatus  string
	taskNumber  int
	taskTitle   string
	issueNumber int
	issueTitle  string
	projectID   string
}

type pendingRequestSnapshot struct {
	byIssue  map[string]pendingRequestCandidate
	entries  []pendingRequestEntry
	handback []pendingHandbackEntry
	byTask   map[string]pendingHandbackEntry
}

// pendingHandbackNewer reports whether a should win over b for the per-task
// pendingHandback projection (newest request wins, like pendingCandidateNewer).
func pendingHandbackNewer(a, b pendingHandbackEntry) bool {
	if a.createdAt != b.createdAt {
		return a.createdAt > b.createdAt
	}
	if a.roomID == b.roomID {
		return a.seq > b.seq
	}
	if a.roomID != b.roomID {
		return a.roomID > b.roomID
	}
	return a.messageID > b.messageID
}

// pendingHandbackSortLess groups pending handbacks by issue, then task, then
// oldest first so the attention list stays stable and grouped.
func pendingHandbackSortLess(a, b pendingHandbackEntry) bool {
	if a.issueID != b.issueID {
		return a.issueID < b.issueID
	}
	if a.taskID != b.taskID {
		return a.taskID < b.taskID
	}
	if a.createdAt != b.createdAt {
		return a.createdAt < b.createdAt
	}
	if a.roomID != b.roomID {
		return a.roomID < b.roomID
	}
	if a.seq != b.seq {
		return a.seq < b.seq
	}
	return a.messageID < b.messageID
}

func pendingCandidateNewer(candidate, current pendingRequestCandidate) bool {
	if candidate.pending.CreatedAt != current.pending.CreatedAt {
		return candidate.pending.CreatedAt > current.pending.CreatedAt
	}
	if candidate.pending.RoomID == current.pending.RoomID {
		return candidate.seq > current.seq
	}
	if candidate.pending.RoomID != current.pending.RoomID {
		return candidate.pending.RoomID > current.pending.RoomID
	}
	return candidate.pending.MessageID > current.pending.MessageID
}

func pendingEntrySortLess(a, b pendingRequestEntry) bool {
	if a.createdAt != b.createdAt {
		return a.createdAt < b.createdAt
	}
	if a.roomID != b.roomID {
		return a.roomID < b.roomID
	}
	if a.seq != b.seq {
		return a.seq < b.seq
	}
	if a.messageID != b.messageID {
		return a.messageID < b.messageID
	}
	return a.kind < b.kind
}

// requestDataVersioner is implemented by the SQLite store (Store.DataVersion)
// and exposes SQLite's committed-write token. Any committed write by another
// connection — through the store, the raw pool in tests, or another process —
// advances it. Stores without it simply run without the projection cache.
type requestDataVersioner interface {
	DataVersion(ctx context.Context) (int64, error)
}

// sameQueries reports whether q is exactly the app's base store. Transactional
// handles and test wrappers (e.g. fault injection) are different dynamic
// values and always bypass the cache so uncommitted or intercepted reads keep
// their existing semantics.
func sameQueries(q, store ports.Queries) bool {
	if q == nil || store == nil {
		return false
	}
	tq, ts := reflect.TypeOf(q), reflect.TypeOf(store)
	if tq != ts || !tq.Comparable() {
		return false
	}
	return q == store
}

// PendingSnapshot returns the pending-request projection from the Leader-room
// request messages. When called with the app's base SQLite store it reuses a
// process-local cache of the last snapshot until the store's committed-data
// version changes; any committed write (new message, decision, withdraw,
// issue/task/agent/room/project change, membership change, or a direct SQL
// write) advances that token, so the next read recomputes. Nothing is
// persisted and there is at most one cached snapshot. Transactional or wrapped
// queries bypass the cache entirely.
func (r *Requests) PendingSnapshot(ctx context.Context, q ports.Queries) (pendingRequestSnapshot, error) {
	if !sameQueries(q, r.app.store) {
		return r.computePendingSnapshot(ctx, q)
	}
	versioner, ok := r.app.store.(requestDataVersioner)
	if !ok {
		return r.computePendingSnapshot(ctx, q)
	}
	before, err := versioner.DataVersion(ctx)
	if err != nil {
		// The cache must never change read behavior: fall back to a direct
		// computation if the change token cannot be read.
		return r.computePendingSnapshot(ctx, q)
	}
	r.pendingMu.Lock()
	if r.pendingValid && r.pendingVersion == before {
		snap := r.pendingCache
		r.pendingMu.Unlock()
		return snap, nil
	}
	r.pendingMu.Unlock()

	snap, err := r.computePendingSnapshot(ctx, q)
	if err != nil {
		return snap, err
	}
	after, verr := versioner.DataVersion(ctx)
	if verr == nil && after == before {
		r.pendingMu.Lock()
		if !r.pendingValid || before >= r.pendingVersion {
			r.pendingCache = snap
			r.pendingVersion = before
			r.pendingValid = true
		}
		r.pendingMu.Unlock()
	}
	return snap, nil
}

// computePendingSnapshot scans Leader rooms for undecided Final Rollup and
// Proposal requests. It returns both the per-issue pending Final Rollup
// projection (newest request wins) and the global awaiting-CoS request list.
// A request message is projected only if the full decision pre-validation
// passes (author role/membership, body, recipient/CoS placement) and every
// request part passes its approval-time target/field validation against
// current data; otherwise the whole message is skipped.
func (r *Requests) computePendingSnapshot(ctx context.Context, q ports.Queries) (pendingRequestSnapshot, error) {
	r.pendingMu.Lock()
	r.pendingBuilds++
	r.pendingMu.Unlock()
	snap := pendingRequestSnapshot{
		byIssue: map[string]pendingRequestCandidate{},
		byTask:  map[string]pendingHandbackEntry{},
	}
	rooms, err := q.ListRooms(ctx)
	if err != nil {
		return snap, err
	}
	scanRooms := make([]shared.Room, 0, len(rooms))
	for _, room := range rooms {
		if room.Status == shared.RoomClosed {
			continue
		}
		if room.Kind == shared.RoomLeader || room.Kind == shared.RoomOffice {
			scanRooms = append(scanRooms, room)
		}
	}
	if len(scanRooms) == 0 {
		return snap, nil
	}
	agents, err := q.ListAgents(ctx)
	if err != nil {
		return snap, err
	}
	names := make(map[string]string, len(agents))
	for _, ag := range agents {
		if strings.TrimSpace(ag.ID) == "" {
			continue
		}
		name := strings.TrimSpace(ag.Name)
		if name == "" {
			name = ag.ID
		}
		names[ag.ID] = name
	}
	for _, room := range scanRooms {
		wantLeaderRequests := room.Kind == shared.RoomLeader
		wantHandbacks := room.Kind == shared.RoomOffice
		msgs, err := q.RoomMessagesAfter(ctx, room.ID, 0, maxPendingRequestScan)
		if err != nil {
			return snap, err
		}
		for _, msg := range msgs {
			relevant := false
			for _, part := range msg.Content {
				if part.Type != shared.ContentTypeRequest || part.Request == nil {
					continue
				}
				switch part.Request.Kind {
				case shared.RequestKindFinalRollup, shared.RequestKindProposal:
					relevant = wantLeaderRequests
				case shared.RequestKindHandback:
					relevant = wantHandbacks
				}
				if relevant {
					break
				}
			}
			if !relevant {
				continue
			}
			if _, found, derr := q.GetRequestDecision(ctx, msg.ID); derr != nil {
				return snap, derr
			} else if found {
				continue
			}
			if wantHandbacks {
				// Undecided Handback requests are projected straight from the
				// stored message + current task/issue state (never filtered
				// by approvability, so legacy pending cards on a done task stay
				// visible with stale/taskStatus instead of being silently
				// rewritten).
				authorName := names[msg.AuthorID]
				if authorName == "" {
					authorName = msg.AuthorID
				}
				for _, hb := range handbackRequestParts(msg.Content) {
					entry := pendingHandbackEntry{
						messageID:  msg.ID,
						roomID:     msg.RoomID,
						authorID:   msg.AuthorID,
						authorName: authorName,
						body:       hb.body,
						url:        hb.url,
						createdAt:  msg.CreatedAt,
						seq:        msg.Seq,
						taskID:     hb.taskID,
					}
					task, found, terr := q.GetTask(ctx, hb.taskID)
					if terr != nil {
						return snap, terr
					}
					if found {
						entry.issueID = task.IssueID
						entry.taskStatus = task.Status
						entry.taskNumber = task.Number
						entry.taskTitle = task.Title
						issue, issueFound, ierr := q.GetIssue(ctx, task.IssueID)
						if ierr != nil {
							return snap, ierr
						}
						if issueFound {
							entry.issueNumber = issue.Number
							entry.issueTitle = issue.Title
							entry.projectID = issue.ProjectID
						}
					}
					snap.handback = append(snap.handback, entry)
					if current, ok := snap.byTask[hb.taskID]; !ok || pendingHandbackNewer(entry, current) {
						snap.byTask[hb.taskID] = entry
					}
				}
				continue
			}
			// Whole-message validation shared with reject event targeting:
			// decision preconditions + every part's approval-time target/field
			// validation + no overlapping final_rollup targets.
			validated, verr := r.validateRequestMessageForDecision(ctx, q, room.ID, msg)
			if verr != nil {
				if workDecisionValidationInternal(verr) {
					return snap, verr
				}
				continue
			}
			authorName := names[msg.AuthorID]
			if authorName == "" {
				authorName = msg.AuthorID
			}
			for _, v := range validated {
				req := v.req
				entry := pendingRequestEntry{
					kind:       req.Kind,
					messageID:  msg.ID,
					roomID:     msg.RoomID,
					authorID:   msg.AuthorID,
					authorName: authorName,
					body:       req.Body,
					url:        req.URL,
					seq:        msg.Seq,
					createdAt:  msg.CreatedAt,
				}
				switch req.Kind {
				case shared.RequestKindFinalRollup:
					entry.issueIDs = make([]string, 0, len(v.issues))
					for _, issue := range v.issues {
						entry.issueIDs = append(entry.issueIDs, issue.ID)
					}
					if len(v.issues) > 0 {
						entry.projectID = v.issues[0].ProjectID
					}
					snap.entries = append(snap.entries, entry)
					pending := shared.IssuePendingRequest{
						MessageID:  msg.ID,
						RoomID:     msg.RoomID,
						AuthorID:   msg.AuthorID,
						AuthorName: authorName,
						Kind:       req.Kind,
						Body:       req.Body,
						URL:        req.URL,
						CreatedAt:  msg.CreatedAt,
					}
					for _, issueID := range entry.issueIDs {
						candidate := pendingRequestCandidate{pending: pending, seq: msg.Seq}
						if current, ok := snap.byIssue[issueID]; !ok || pendingCandidateNewer(candidate, current) {
							snap.byIssue[issueID] = candidate
						}
					}
				case shared.RequestKindProposal:
					entry.title = v.title
					entry.projectID = v.projectID
					snap.entries = append(snap.entries, entry)
				}
			}
		}
	}
	sort.SliceStable(snap.entries, func(i, j int) bool {
		return pendingEntrySortLess(snap.entries[i], snap.entries[j])
	})
	sort.SliceStable(snap.handback, func(i, j int) bool {
		return pendingHandbackSortLess(snap.handback[i], snap.handback[j])
	})
	return snap, nil
}

// handbackRequestTarget is one handback request part projected for the
// pending-handback read model.
type handbackRequestTarget struct {
	taskID string
	body   string
	url    string
}

// handbackRequestParts returns the deduped handback targets in content order.
func handbackRequestParts(c shared.Content) []handbackRequestTarget {
	seen := map[string]bool{}
	out := make([]handbackRequestTarget, 0, 1)
	for _, part := range c {
		if part.Type != shared.ContentTypeRequest || part.Request == nil ||
			part.Request.Kind != shared.RequestKindHandback {
			continue
		}
		taskID := strings.TrimSpace(part.Request.TaskID)
		if taskID == "" || seen[taskID] {
			continue
		}
		seen[taskID] = true
		out = append(out, handbackRequestTarget{taskID: taskID, body: part.Request.Body, url: part.Request.URL})
	}
	return out
}

func applyPendingRequest(req *shared.Issue, snap pendingRequestSnapshot) {
	req.PendingRequest = nil
	if strings.TrimSpace(req.ArchivedAt) != "" || req.Status == shared.IssueCancelled {
		return
	}
	candidate, ok := snap.byIssue[req.ID]
	if !ok {
		return
	}
	pending := candidate.pending
	req.PendingRequest = &pending
}

// applyPendingHandback fills Task.PendingHandback with the newest undecided
// Handback request for the task. It is skipped when the task can no longer be
// approved (done/cancelled, or its issue cancelled/archived) so a done task
// never advertises "待审批"; legacy pending cards remain visible through
// work_overview.PendingHandbacks (stale/taskStatus).
func applyPendingHandback(task *shared.Task, snap pendingRequestSnapshot, issueStatus, issueArchivedAt string) {
	task.PendingHandback = nil
	if task.Status != shared.TaskInProgress && task.Status != shared.TaskBlocked {
		return
	}
	if issueStatus == shared.IssueCancelled || strings.TrimSpace(issueArchivedAt) != "" {
		return
	}
	entry, ok := snap.byTask[task.ID]
	if !ok {
		return
	}
	pending := pendingHandbackView(entry, pendingHandbackNow())
	task.PendingHandback = &pending
}
