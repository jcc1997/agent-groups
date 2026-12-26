package app

import (
	"context"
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

type pendingValidatedRequest struct {
	req      shared.RequestContent
	issueIDs []string
	title    string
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

// pendingRequestSnapshot scans Leader rooms for undecided Final Rollup and
// Proposal requests. It returns both the per-issue pending Final Rollup
// projection (newest request wins) and the global awaiting-CoS request list.
// A request message is projected only if the full decision pre-validation
// passes (author role/membership, body, recipient/CoS placement) and every
// request part passes its approval-time target/field validation against
// current data; otherwise the whole message is skipped.
func (a *App) pendingRequestSnapshot(ctx context.Context, q ports.Queries) (pendingRequestSnapshot, error) {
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
			// Full decision pre-validation: request body/kind/role, author
			// membership, CoS recipient existence/membership and room kind,
			// and consistent recipient across all request parts. This is the
			// same validator a decision runs before any handler.
			if _, _, _, verr := a.resolveDecisionRequest(ctx, q, room.ID, msg.ID, 0, 0); verr != nil {
				if workDecisionValidationInternal(verr) {
					return snap, verr
				}
				continue
			}
			validated := make([]pendingValidatedRequest, 0, 1)
			seenFinalIssue := map[string]bool{}
			messageValid := true
			for _, part := range msg.Content {
				if !messageValid {
					break
				}
				if part.Type != shared.ContentTypeRequest || part.Request == nil {
					continue
				}
				req := *part.Request
				switch req.Kind {
				case shared.RequestKindFinalRollup:
					issues, verr := a.validateFinalRollupRequestTargets(ctx, q, msg, req.IssueIDs)
					if verr != nil {
						if workDecisionValidationInternal(verr) {
							return snap, verr
						}
						messageValid = false
						continue
					}
					issueIDs := make([]string, 0, len(issues))
					for _, issue := range issues {
						if seenFinalIssue[issue.ID] {
							// Two final_rollup parts targeting the same issue
							// cannot both approve in one transaction (the second
							// sees the issue completed), so the whole message is
							// not a valid pending item.
							messageValid = false
							break
						}
						issueIDs = append(issueIDs, issue.ID)
					}
					if !messageValid {
						continue
					}
					for _, issueID := range issueIDs {
						seenFinalIssue[issueID] = true
					}
					validated = append(validated, pendingValidatedRequest{req: req, issueIDs: issueIDs})
				case shared.RequestKindProposal:
					target, verr := a.validateProposalRequestTargets(ctx, q, msg, req)
					if verr != nil {
						if workDecisionValidationInternal(verr) {
							return snap, verr
						}
						messageValid = false
						continue
					}
					validated = append(validated, pendingValidatedRequest{req: req, title: target.title})
				}
			}
			if !messageValid {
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
					entry.issueIDs = v.issueIDs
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
