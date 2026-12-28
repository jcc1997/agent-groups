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
	issueIDs   []string
	seq        int64
	createdAt  string
}

type pendingRequestSnapshot struct {
	byIssue map[string]pendingRequestCandidate
	entries []pendingRequestEntry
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
	snap := pendingRequestSnapshot{byIssue: map[string]pendingRequestCandidate{}}
	rooms, err := q.ListRooms(ctx)
	if err != nil {
		return snap, err
	}
	leaderRooms := make([]shared.Room, 0, len(rooms))
	for _, room := range rooms {
		if room.Kind == shared.RoomLeader && room.Status != shared.RoomClosed {
			leaderRooms = append(leaderRooms, room)
		}
	}
	if len(leaderRooms) == 0 {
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
	for _, room := range leaderRooms {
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
					relevant = true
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
					seq:        msg.Seq,
					createdAt:  msg.CreatedAt,
				}
				switch req.Kind {
				case shared.RequestKindFinalRollup:
					entry.issueIDs = make([]string, 0, len(v.issues))
					for _, issue := range v.issues {
						entry.issueIDs = append(entry.issueIDs, issue.ID)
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
					snap.entries = append(snap.entries, entry)
				}
			}
		}
	}
	sort.SliceStable(snap.entries, func(i, j int) bool {
		return pendingEntrySortLess(snap.entries[i], snap.entries[j])
	})
	return snap, nil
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
