package app

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/rooms"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/id"
)

// H1 acceptance closure: the Boss pending-acceptance read model plus explicit
// reject / withdraw / supersede outcomes. Existing approval/reject decisions
// through the room card stay in place; these paths reuse the same acceptance
// card / room / requirement rows and write audit rows in the same transaction.

// ----- Boss pending-acceptance read model -----

// BossAcceptanceList implements GET /api/v1/acceptances?status=&requirementId=.
// Every flag is derived at read time from current rows; listing never mutates
// historical acceptances, requirements or rooms.
func (a *App) BossAcceptanceList(ctx context.Context, status, requirementID string) (shared.AcceptanceList, error) {
	status = strings.TrimSpace(status)
	requirementID = strings.TrimSpace(requirementID)
	if status != "" && !shared.ValidAcceptanceStatus(status) {
		return shared.AcceptanceList{}, shared.BadArg("status must be one of submitted, accepted, rejected, withdrawn, superseded")
	}
	all, err := a.store.ListAcceptances(ctx)
	if err != nil {
		return shared.AcceptanceList{}, internal(err)
	}
	agentsList, err := a.store.ListAgents(ctx)
	if err != nil {
		return shared.AcceptanceList{}, internal(err)
	}
	agentsByID := make(map[string]shared.Agent, len(agentsList))
	for _, ag := range agentsList {
		agentsByID[ag.ID] = ag
	}

	now := time.Now().UTC()
	var loadErr error
	reqCache := map[string]shared.Requirement{}
	reqMiss := map[string]bool{}
	projCache := map[string]shared.Project{}
	projMiss := map[string]bool{}
	roomCache := map[string]shared.Room{}
	roomMiss := map[string]bool{}
	reqListCache := map[string][]shared.Requirement{}

	getReq := func(id string) (shared.Requirement, bool) {
		if id == "" {
			return shared.Requirement{}, false
		}
		if r, ok := reqCache[id]; ok {
			return r, true
		}
		if reqMiss[id] {
			return shared.Requirement{}, false
		}
		r, found, gerr := a.store.GetRequirement(ctx, id)
		if gerr != nil {
			if loadErr == nil {
				loadErr = internal(gerr)
			}
			return shared.Requirement{}, false
		}
		if !found {
			reqMiss[id] = true
			return shared.Requirement{}, false
		}
		reqCache[id] = r
		return r, true
	}
	getProject := func(id string) (shared.Project, bool) {
		if id == "" {
			return shared.Project{}, false
		}
		if p, ok := projCache[id]; ok {
			return p, true
		}
		if projMiss[id] {
			return shared.Project{}, false
		}
		p, found, gerr := a.store.GetProject(ctx, id)
		if gerr != nil {
			if loadErr == nil {
				loadErr = internal(gerr)
			}
			return shared.Project{}, false
		}
		if !found {
			projMiss[id] = true
			return shared.Project{}, false
		}
		projCache[id] = p
		return p, true
	}
	getRoom := func(id string) (shared.Room, bool) {
		if id == "" {
			return shared.Room{}, false
		}
		if r, ok := roomCache[id]; ok {
			return r, true
		}
		if roomMiss[id] {
			return shared.Room{}, false
		}
		r, found, gerr := a.store.GetRoom(ctx, id)
		if gerr != nil {
			if loadErr == nil {
				loadErr = internal(gerr)
			}
			return shared.Room{}, false
		}
		if !found {
			roomMiss[id] = true
			return shared.Room{}, false
		}
		roomCache[id] = r
		return r, true
	}
	getProjectReqs := func(projectID string) []shared.Requirement {
		if projectID == "" {
			return nil
		}
		if list, ok := reqListCache[projectID]; ok {
			return list
		}
		list, gerr := a.store.ListRequirements(ctx, projectID)
		if gerr != nil {
			if loadErr == nil {
				loadErr = internal(gerr)
			}
			return nil
		}
		reqListCache[projectID] = list
		return list
	}

	records := make([]*acceptanceQueueRecord, 0, len(all))
	for _, acc := range all {
		rec := &acceptanceQueueRecord{acc: acc}
		rec.req, rec.reqFound = getReq(acc.RequirementID)

		summary := strings.TrimSpace(acc.Summary)
		branch := strings.TrimSpace(acc.Branch)
		evidence := decodeAcceptanceEvidence(acc.Evidence)
		howVerified, knownLimits := "", ""
		// Legacy/partial rows may carry the acceptance package in the card
		// message data instead of the acceptances row; fall back read-only.
		if msg, found, merr := a.store.GetMessage(ctx, acc.ID); merr != nil {
			if loadErr == nil {
				loadErr = internal(merr)
			}
		} else if found {
			data := cardDataMap(msg.Data)
			if summary == "" {
				summary = strings.TrimSpace(stringOf(data["summary"]))
			}
			if branch == "" {
				branch = strings.TrimSpace(stringOf(data["branch"]))
			}
			howVerified = strings.TrimSpace(stringOf(data["howVerified"]))
			knownLimits = strings.TrimSpace(stringOf(data["knownLimits"]))
			if len(evidence) == 0 {
				evidence = stringSliceOf(data["evidence"])
			}
		}
		if evidence == nil {
			evidence = []string{}
		}
		signals := buildAcceptanceSignals(evidence, howVerified, summary, knownLimits)
		rec.signals = signals
		rec.evidence = evidence

		requirementIDs := acc.AllRequirementIDs()
		item := shared.AcceptanceListItem{
			ID:                  acc.ID,
			RequirementID:       acc.RequirementID,
			RequirementIDs:      requirementIDs,
			RequirementStatus:   "missing",
			Round:               acc.Round,
			LeaderID:            acc.LeaderID,
			LeaderName:          acc.LeaderID,
			LeaderStatus:        "missing",
			RoomID:              acc.RoomID,
			RoomStatus:          "missing",
			Status:              acc.Status,
			Summary:             summary,
			HowVerified:         howVerified,
			KnownLimits:         knownLimits,
			Branch:              branch,
			Evidence:            evidence,
			URLs:                signals.URLs,
			Images:              signals.Images,
			PRs:                 signals.PRs,
			SHAs:                signals.SHAs,
			Checks:              signals.Checks,
			SubmittedAt:         acc.CreatedAt,
			ResolvedAt:          acc.ResolvedAt,
			Flags:               []string{},
			SupersedeCandidates: []string{},
		}
		if rec.reqFound {
			item.RequirementTitle = rec.req.Title
			item.RequirementStatus = rec.req.Status
			item.ProjectID = rec.req.ProjectID
			if proj, ok := getProject(rec.req.ProjectID); ok {
				item.ProjectName = proj.Name
			}
		}
		for _, rid := range requirementIDs {
			if req, ok := getReq(rid); ok {
				item.RequirementTitles = append(item.RequirementTitles, req.Title)
			}
		}
		if ag, ok := agentsByID[acc.LeaderID]; ok {
			item.LeaderName = ag.Name
			item.LeaderStatus = ag.Status
		}
		if room, ok := getRoom(acc.RoomID); ok {
			item.RoomStatus = room.Status
		}
		if created, perr := time.Parse(time.RFC3339, acc.CreatedAt); perr == nil {
			rec.submittedAt = created
			rec.hasSubmittedAt = true
			if age := int(now.Sub(created).Hours()); age > 0 {
				item.AgeHours = age
			}
		}
		rec.item = item
		records = append(records, rec)
	}
	if loadErr != nil {
		return shared.AcceptanceList{}, loadErr
	}

	// Queue flags are derived only for currently submitted acceptances; the
	// peer set is every submitted acceptance regardless of the request filter.
	submitted := make([]*acceptanceQueueRecord, 0)
	for _, rec := range records {
		if rec.acc.Status == shared.AcceptanceSubmitted {
			submitted = append(submitted, rec)
		}
	}
	for _, rec := range submitted {
		item := &rec.item
		if ag, ok := agentsByID[rec.acc.LeaderID]; ok {
			if ag.Status == shared.AgentArchived {
				addAcceptanceFlag(item, shared.AcceptanceFlagLeaderArchived)
			}
		} else {
			addAcceptanceFlag(item, shared.AcceptanceFlagLeaderMissing)
		}

		duplicates := 0
		for _, peer := range submitted {
			if peer == rec {
				continue
			}
			if acceptanceLinksOverlap(peer.acc, rec.acc) {
				duplicates++
			}
		}
		if duplicates > 0 {
			addAcceptanceFlag(item, shared.AcceptanceFlagDuplicate)
		}

		for _, peer := range submitted {
			if peer == rec || acceptanceLinksOverlap(peer.acc, rec.acc) {
				continue
			}
			if peer.item.ProjectID != item.ProjectID {
				continue
			}
			if acceptanceChangesOverlap(rec.signals, peer.signals) {
				addAcceptanceFlag(item, shared.AcceptanceFlagEvidenceMismatch)
				break
			}
		}

		candidates := []string{}
		seenCandidate := map[string]bool{}
		addCandidate := func(id string) {
			if id == "" || acceptanceHasRequirement(rec.acc, id) || seenCandidate[id] {
				return
			}
			seenCandidate[id] = true
			candidates = append(candidates, id)
		}
		for _, peer := range submitted {
			if peer == rec || acceptanceLinksOverlap(peer.acc, rec.acc) ||
				peer.acc.LeaderID != rec.acc.LeaderID || peer.item.ProjectID != item.ProjectID {
				continue
			}
			newer := false
			if rec.hasSubmittedAt && peer.hasSubmittedAt {
				newer = peer.submittedAt.After(rec.submittedAt)
			} else {
				newer = peer.acc.CreatedAt > rec.acc.CreatedAt
			}
			if !newer {
				continue
			}
			sameBranch := strings.TrimSpace(peer.item.Branch) != "" &&
				strings.TrimSpace(peer.item.Branch) == strings.TrimSpace(item.Branch)
			if sameBranch || acceptanceChangesOverlap(rec.signals, peer.signals) {
				addCandidate(peer.acc.RequirementID)
			}
		}
		if rec.reqFound {
			for _, cand := range getProjectReqs(rec.req.ProjectID) {
				if cand.ID == rec.req.ID || seenCandidate[cand.ID] {
					continue
				}
				if cand.Status == shared.RequirementCancelled {
					continue
				}
				if cand.CreatedAt <= rec.req.CreatedAt {
					continue
				}
				if !acceptanceTitleSimilar(rec.req.Title, cand.Title) {
					continue
				}
				addCandidate(cand.ID)
			}
		}
		if len(candidates) > 0 {
			item.SupersedeCandidates = candidates
			addAcceptanceFlag(item, shared.AcceptanceFlagSupersededCandidate)
		}

		stale := false
		for _, rid := range item.RequirementIDs {
			linked, ok := getReq(rid)
			if !ok || work.RequirementClosed(linked.Status) {
				stale = true
				break
			}
		}
		if item.RoomStatus == "missing" || item.RoomStatus == shared.RoomClosed {
			stale = true
		}
		if rec.hasSubmittedAt && now.Sub(rec.submittedAt) >= time.Duration(shared.AcceptanceStaleAfterHours)*time.Hour {
			stale = true
		}
		if stale {
			addAcceptanceFlag(item, shared.AcceptanceFlagStale)
		}
		if len(evidenceOfRecord(rec)) == 0 && len(rec.signals.URLs) == 0 && len(rec.signals.PRs) == 0 &&
			len(rec.signals.SHAs) == 0 && len(rec.signals.Checks) == 0 {
			addAcceptanceFlag(item, shared.AcceptanceFlagEvidenceMissing)
		}
	}

	out := make([]shared.AcceptanceListItem, 0)
	for _, rec := range records {
		if status != "" && rec.acc.Status != status {
			continue
		}
		if requirementID != "" && !acceptanceHasRequirement(rec.acc, requirementID) {
			continue
		}
		out = append(out, rec.item)
	}
	if loadErr != nil {
		return shared.AcceptanceList{}, loadErr
	}
	// Match the peer lookups' returned order even if a later cache read failed.
	return shared.AcceptanceList{
		Acceptances: out,
		Total:       len(out),
		GeneratedAt: now.Format(time.RFC3339),
	}, nil
}

// BossAcceptanceAudits implements GET /api/v1/acceptances/{id}/audits: the
// outcome trail (submit / decision / withdraw / supersede) for one acceptance.
func (a *App) BossAcceptanceAudits(ctx context.Context, acceptanceID string, limit int) (shared.AcceptanceAuditList, error) {
	if _, found, err := a.store.GetAcceptance(ctx, acceptanceID); err != nil {
		return shared.AcceptanceAuditList{}, internal(err)
	} else if !found {
		return shared.AcceptanceAuditList{}, mapNotFound("acceptance not found")
	}
	audits, err := a.store.ListAcceptanceAudits(ctx, acceptanceID, limit)
	if err != nil {
		return shared.AcceptanceAuditList{}, internal(err)
	}
	return shared.AcceptanceAuditList{AcceptanceID: acceptanceID, Audits: audits}, nil
}

type acceptanceQueueRecord struct {
	acc            shared.Acceptance
	item           shared.AcceptanceListItem
	req            shared.Requirement
	reqFound       bool
	submittedAt    time.Time
	hasSubmittedAt bool
	signals        acceptanceSignals
	evidence       []string
}

func evidenceOfRecord(rec *acceptanceQueueRecord) []string {
	if rec == nil {
		return nil
	}
	return rec.evidence
}

func addAcceptanceFlag(item *shared.AcceptanceListItem, flag string) {
	for _, existing := range item.Flags {
		if existing == flag {
			return
		}
	}
	item.Flags = append(item.Flags, flag)
}

type acceptanceSignals struct {
	URLs   []string
	Images []string
	PRs    []string
	SHAs   []string
	Checks []string
}

var (
	acceptanceURLPattern        = regexp.MustCompile("https?://[^\\s<>\"'`)\\]，。；、]+")
	acceptanceImageExtPattern   = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp|svg|bmp|avif)$`)
	acceptancePRLeadPattern     = regexp.MustCompile(`(?i)\b(PR|MR)s?\b`)
	acceptancePRListPattern     = regexp.MustCompile(`(?i)^\s*[:：]?\s*((?:[#!]\s*\d+|\d+)(?:\s*[/,、&]\s*[#!]?\s*\d+)*)`)
	acceptanceDigitsPattern     = regexp.MustCompile(`\d+`)
	acceptanceSHAKeywordPattern = regexp.MustCompile(`(?i)\b(?:commit|sha)\s*[:=]?\s*([0-9a-f]{7,40})\b`)
	acceptanceFullSHAPattern    = regexp.MustCompile(`\b[0-9a-fA-F]{40}\b`)
	acceptanceCommitURLPattern  = regexp.MustCompile(`(?i)/commits?/([0-9a-f]{7,40})\b`)
	acceptanceCheckPattern      = regexp.MustCompile(`(?i)(check|test|lint|build|typecheck|e2e|\bci\b|pnpm|go test|make |passed|failed|\bpass\b|\bfail\b|skip|通过|失败|跳过)`)
)

func decodeAcceptanceEvidence(raw string) []string {
	out := []string{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out
	}
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return out
	}
	for _, item := range list {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func buildAcceptanceSignals(evidence []string, howVerified, summary, knownLimits string) acceptanceSignals {
	sig := acceptanceSignals{
		URLs:   []string{},
		Images: []string{},
		PRs:    []string{},
		SHAs:   []string{},
		Checks: []string{},
	}
	urlSeen := map[string]bool{}
	imageSeen := map[string]bool{}
	prSeen := map[string]bool{}
	shaSeen := map[string]bool{}
	checkSeen := map[string]bool{}
	addURL := func(raw string) {
		u := strings.TrimRight(strings.TrimSpace(raw), ".,;:!?")
		if u == "" || urlSeen[u] {
			return
		}
		urlSeen[u] = true
		sig.URLs = append(sig.URLs, u)
		if acceptanceURLLooksLikeImage(u) && !imageSeen[u] {
			imageSeen[u] = true
			sig.Images = append(sig.Images, u)
		}
		if acceptanceURLLooksLikePR(u) && !prSeen[u] {
			prSeen[u] = true
			sig.PRs = append(sig.PRs, u)
		}
		if m := acceptanceCommitURLPattern.FindStringSubmatch(u); len(m) > 1 {
			sha := strings.ToLower(m[1])
			if !shaSeen[sha] {
				shaSeen[sha] = true
				sig.SHAs = append(sig.SHAs, sha)
			}
		}
	}
	addPR := func(prefix, num string) {
		ref := strings.ToUpper(prefix) + " #" + num
		if !prSeen[ref] {
			prSeen[ref] = true
			sig.PRs = append(sig.PRs, ref)
		}
	}
	addSHA := func(raw string) {
		sha := strings.ToLower(strings.TrimSpace(raw))
		if sha == "" || shaSeen[sha] {
			return
		}
		shaSeen[sha] = true
		sig.SHAs = append(sig.SHAs, sha)
	}

	texts := make([]string, 0, len(evidence)+3)
	texts = append(texts, evidence...)
	texts = append(texts, howVerified, summary, knownLimits)
	for _, text := range texts {
		if strings.TrimSpace(text) == "" {
			continue
		}
		for _, u := range acceptanceURLPattern.FindAllString(text, -1) {
			addURL(u)
		}
		for _, idx := range acceptancePRLeadPattern.FindAllStringSubmatchIndex(text, -1) {
			prefix := "PR"
			if strings.EqualFold(text[idx[2]:idx[3]], "MR") {
				prefix = "MR"
			}
			rest := text[idx[1]:]
			if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
				rest = rest[:nl]
			}
			if len(rest) > 160 {
				rest = rest[:160]
			}
			if m := acceptancePRListPattern.FindStringSubmatch(rest); len(m) > 1 {
				for _, num := range acceptanceDigitsPattern.FindAllString(m[1], -1) {
					addPR(prefix, num)
				}
			}
		}
		for _, m := range acceptanceSHAKeywordPattern.FindAllStringSubmatch(text, -1) {
			if len(m) > 1 {
				addSHA(m[1])
			}
		}
		for _, m := range acceptanceFullSHAPattern.FindAllString(text, -1) {
			addSHA(m)
		}
	}

	checkSources := make([]string, 0, len(evidence)+4)
	checkSources = append(checkSources, evidence...)
	checkSources = append(checkSources, strings.Split(howVerified, "\n")...)
	for _, line := range checkSources {
		line = strings.TrimSpace(line)
		if line == "" || utf8.RuneCountInString(line) > 400 || checkSeen[line] {
			continue
		}
		if acceptanceCheckPattern.MatchString(line) {
			checkSeen[line] = true
			sig.Checks = append(sig.Checks, line)
		}
	}
	return sig
}

func acceptanceURLLooksLikeImage(raw string) bool {
	path := raw
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	return acceptanceImageExtPattern.MatchString(path)
}

func acceptanceURLLooksLikePR(raw string) bool {
	lower := strings.ToLower(raw)
	return strings.Contains(lower, "/pull/") || strings.Contains(lower, "/pulls/") ||
		strings.Contains(lower, "/merge_requests/") || strings.Contains(lower, "/pull-requests/")
}

func acceptancePRKey(raw string) string {
	lower := strings.ToLower(strings.TrimSpace(raw))
	for _, marker := range []string{"/pull/", "/pulls/", "/merge_requests/", "/pull-requests/"} {
		if idx := strings.Index(lower, marker); idx >= 0 {
			if num := leadingDigits(lower[idx+len(marker):]); num != "" {
				return "pr:#" + num
			}
		}
	}
	if idx := strings.IndexAny(lower, "#!"); idx >= 0 {
		if num := leadingDigits(lower[idx+1:]); num != "" {
			return "pr:#" + num
		}
	}
	return "pr:" + lower
}

func leadingDigits(s string) string {
	start := 0
	for start < len(s) && (s[start] < '0' || s[start] > '9') {
		if s[start] == ' ' || s[start] == '\t' {
			start++
			continue
		}
		return ""
	}
	end := start
	for end < len(s) && s[end] >= '0' && s[end] <= '9' {
		end++
	}
	return s[start:end]
}

// acceptanceChangeKeys are the concrete-change keys used for evidence
// mismatch and supersede-candidate overlap: PR/MR numbers/links and commit
// SHAs only (a shared repo/home link is not evidence of a mismatch).
func acceptanceChangeKeys(sig acceptanceSignals) []string {
	keys := make([]string, 0, len(sig.PRs)+len(sig.SHAs))
	seen := map[string]bool{}
	for _, pr := range sig.PRs {
		k := acceptancePRKey(pr)
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	for _, sha := range sig.SHAs {
		k := "sha:" + strings.ToLower(sha)
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	return keys
}

func acceptanceChangesOverlap(a, b acceptanceSignals) bool {
	keysA := acceptanceChangeKeys(a)
	if len(keysA) == 0 {
		return false
	}
	set := make(map[string]bool, len(keysA))
	for _, k := range keysA {
		set[k] = true
	}
	for _, k := range acceptanceChangeKeys(b) {
		if set[k] {
			return true
		}
	}
	return false
}

func acceptanceNormalizeTitle(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// acceptanceTitleSimilar is a conservative supersede-candidate heuristic:
// after stripping punctuation/spaces, one normalized title contains the other
// (or they are equal), both at least 4 characters long.
func acceptanceTitleSimilar(a, b string) bool {
	na, nb := acceptanceNormalizeTitle(a), acceptanceNormalizeTitle(b)
	if utf8.RuneCountInString(na) < 4 || utf8.RuneCountInString(nb) < 4 {
		return false
	}
	if na == nb {
		return true
	}
	return strings.Contains(na, nb) || strings.Contains(nb, na)
}

// ----- explicit outcomes: reject / withdraw / supersede -----

// BossRejectAcceptance implements POST /api/v1/acceptances/{id}/reject.
// Reason is required. On an open room it reuses the existing decision path
// (decision message + audit + notice + room close + site rollback); when the
// room is already closed/missing it resolves the card directly without posting
// into a read-only room. Replaying an already-rejected card is a no-op
// (changed=false, no extra audit row).
func (a *App) BossRejectAcceptance(ctx context.Context, acceptanceID string, in shared.AcceptanceRejectInput) (shared.AcceptanceOutcomeResult, error) {
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		return shared.AcceptanceOutcomeResult{}, shared.BadArg("rejection reason is required")
	}
	acc, found, err := a.store.GetAcceptance(ctx, acceptanceID)
	if err != nil {
		return shared.AcceptanceOutcomeResult{}, internal(err)
	}
	if !found {
		return shared.AcceptanceOutcomeResult{}, mapNotFound("acceptance not found")
	}
	if acc.Status == shared.AcceptanceRejected {
		return a.acceptanceOutcomeResult(ctx, acc.ID, false, nil)
	}
	if acc.Status != shared.AcceptanceSubmitted {
		return shared.AcceptanceOutcomeResult{}, shared.Conflict("acceptance is already " + acc.Status)
	}
	if acc.RoomID != "" {
		if room, ok, rerr := a.store.GetRoom(ctx, acc.RoomID); rerr != nil {
			return shared.AcceptanceOutcomeResult{}, internal(rerr)
		} else if ok && room.Status != shared.RoomClosed {
			data, _ := json.Marshal(shared.DecisionData{
				RefMessageID: acc.ID, Decision: shared.DecisionRejected, Note: reason,
			})
			msg, derr := a.decideByActor(ctx, bossActor(), room.ID, shared.BossMessageInput{
				Kind: shared.MessageDecision, Data: data, ClientRequestID: in.ClientRequestID,
			})
			if derr != nil {
				return shared.AcceptanceOutcomeResult{}, derr
			}
			return a.acceptanceOutcomeResult(ctx, acc.ID, true, &msg)
		}
	}
	return a.resolveAcceptance(ctx, bossActor(), acc.ID, shared.AcceptanceRejected, reason, "")
}

// BossSupersedeAcceptance implements POST /api/v1/acceptances/{id}/supersede.
func (a *App) BossSupersedeAcceptance(ctx context.Context, acceptanceID string, in shared.AcceptanceSupersedeInput) (shared.AcceptanceOutcomeResult, error) {
	return a.SupersedeAcceptance(ctx, bossActor(), acceptanceID, in)
}

// BossApproveAcceptance implements POST /api/v1/acceptances/{id}/approve.
// It resolves a submitted acceptance directly (acceptance card -> accepted,
// requirement -> accepted + closed) without requiring an acceptance room or a
// live leader/member row: a legacy orphan card whose leader is missing or whose
// room row is gone can still be approved. The semantics mirror the existing
// card/room approval path: linked open tasks converge to done through
// convergeRequirementTasksTx, an open acceptance room (if any) closes and
// sites roll back, the leader inbox gets the same acceptance.resolved notice
// when the leader still exists, acceptance knowledge is written, and a
// `decision` audit with outcome=accepted is recorded. Replaying an already
// accepted card returns changed=false and writes no duplicate audit. Closing
// an existing acceptance room also advances the Boss read cursor to its latest
// seq (the queue is the only acceptance surface, so the room would otherwise
// stay unread and light the Leader nav dot forever).
func (a *App) BossApproveAcceptance(ctx context.Context, acceptanceID string, in shared.AcceptanceApproveInput) (shared.AcceptanceOutcomeResult, error) {
	note := strings.TrimSpace(in.Note)
	acc, found, err := a.store.GetAcceptance(ctx, acceptanceID)
	if err != nil {
		return shared.AcceptanceOutcomeResult{}, internal(err)
	}
	if !found {
		return shared.AcceptanceOutcomeResult{}, mapNotFound("acceptance not found")
	}
	if acc.Status == shared.AcceptanceAccepted {
		return a.acceptanceOutcomeResult(ctx, acc.ID, false, nil)
	}
	if acc.Status != shared.AcceptanceSubmitted {
		return shared.AcceptanceOutcomeResult{}, shared.Conflict("acceptance is already " + acc.Status)
	}

	var (
		updatedAcc  shared.Acceptance
		updatedReq  shared.Requirement
		updatedRoom *shared.Room
		project     shared.Project
		roomClosed  bool
		changed     bool
		changes     []SiteChange
		terminalErr *shared.Error
		terminalFin acceptanceFinalize
	)
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		current, ok, gerr := q.GetAcceptance(ctx, acceptanceID)
		if gerr != nil {
			return gerr
		}
		if !ok {
			return mapNotFound("acceptance not found")
		}
		if current.Status == shared.AcceptanceAccepted {
			return nil
		}
		if current.Status != shared.AcceptanceSubmitted {
			return shared.Conflict("acceptance is already " + current.Status)
		}
		reqs, rerr := a.acceptanceLinkedRequirements(ctx, q, current)
		if rerr != nil {
			return rerr
		}
		req := reqs[0]
		if proj, pok, perr := q.GetProject(ctx, req.ProjectID); perr != nil {
			return perr
		} else if pok {
			project = proj
		}

		now := nowString()
		// LEAD-08: acceptance cards are subordinate to the requirement state
		// machine. A leftover submitted card on a terminal requirement is
		// refused and closed as superseded: approving it would resurrect the
		// requirement to accepted and rewrite closedAt. n:1 cards are guarded
		// on every linked requirement.
		for _, linked := range reqs {
			if !work.RequirementClosed(linked.Status) {
				continue
			}
			card, room, rb, ferr := a.finalizeAcceptanceTx(ctx, q, current, linked, shared.BossMemberID,
				"requirement is already "+linked.Status, "acceptance.approve", now)
			if ferr != nil {
				return ferr
			}
			terminalFin.acceptances = append(terminalFin.acceptances, card)
			if room != nil {
				terminalFin.rooms = append(terminalFin.rooms, *room)
			}
			terminalFin.changes = append(terminalFin.changes, rb...)
			terminalErr = shared.Conflict("requirement is already closed or accepted").
				WithHint("the acceptance card was superseded; a terminal requirement cannot be approved")
			return nil
		}
		oldReqStatus := req.Status
		if gerr := q.SetAcceptanceStatus(ctx, current.ID, shared.AcceptanceAccepted, now); gerr != nil {
			return gerr
		}
		current.Status = shared.AcceptanceAccepted
		current.ResolvedAt = now
		// Accepting converges still-open linked tasks of every linked
		// requirement in the same transaction (H2 invariant).
		updatedReqs, uerr := a.applyAcceptanceRequirementsTx(ctx, q, current, reqs, shared.AcceptanceAccepted, shared.BossMemberID, now)
		if uerr != nil {
			return uerr
		}
		req = updatedReqs[0]

		// A room row is optional (legacy orphan accepts). Only a legacy
		// acceptance room is closed and rolled back: conversation-first cards
		// live in the leader room, which stays open.
		room, roomFound, gerr := q.GetRoom(ctx, current.RoomID)
		if gerr != nil {
			return gerr
		}
		if roomFound && room.Kind == shared.RoomAcceptance {
			if room.Status != shared.RoomClosed {
				if gerr := q.CloseRoom(ctx, room.ID, now); gerr != nil {
					return gerr
				}
				room.Status = shared.RoomClosed
				room.ClosedAt = now
				roomClosed = true
			}
			if merr := a.markAcceptanceRoomReadTx(ctx, q, room.ID, now); merr != nil {
				return merr
			}
			rb, rerr := a.rollbackAcceptanceSitesTx(ctx, q, room.ID, current.LeaderID, shared.BossMemberID, "")
			if rerr != nil {
				return rerr
			}
			changes = append(changes, rb...)
			rr := room
			updatedRoom = &rr
		}

		detail := map[string]any{
			"acceptanceId":              current.ID,
			"requirementId":             req.ID,
			"requirementIds":            current.AllRequirementIDs(),
			"roomId":                    current.RoomID,
			"round":                     current.Round,
			"reason":                    note,
			"outcome":                   shared.AcceptanceAccepted,
			"status":                    shared.AcceptanceAccepted,
			"previousStatus":            shared.AcceptanceSubmitted,
			"requirementStatus":         req.Status,
			"previousRequirementStatus": oldReqStatus,
			"decision":                  shared.DecisionApproved,
			"cardKind":                  shared.CardAcceptance,
			"refMessageId":              current.ID,
		}
		if aerr := a.auditWith(ctx, q, shared.BossMemberID, "decision", current.ID, current.RoomID, current.ID, detail); aerr != nil {
			return aerr
		}
		updatedAcc = current
		updatedReq = req
		changed = true
		return nil
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.AcceptanceOutcomeResult{}, e
		}
		return shared.AcceptanceOutcomeResult{}, internal(err)
	}
	if terminalErr != nil {
		a.publishAcceptanceFinalize(ctx, terminalFin)
		return shared.AcceptanceOutcomeResult{}, terminalErr
	}
	if changed {
		if roomClosed && updatedRoom != nil {
			a.publish("room.closed", map[string]any{"room": *updatedRoom})
		}
		a.PublishCardUpdate(ctx, updatedAcc.RoomID, updatedAcc.ID)
		a.PublishSiteChanges(ctx, changes)
		// Leader may be missing (legacy orphan): only notify when it exists.
		if _, found, lerr := a.store.GetAgent(ctx, updatedAcc.LeaderID); lerr == nil && found {
			a.notifyAcceptanceResolved(ctx, updatedAcc.LeaderID, updatedAcc, shared.DecisionApproved, note)
			a.stopNiuma(ctx, updatedAcc.LeaderID)
		}
		// The card lives in the conversation stream: record the Boss decision
		// message that carries the note (the card projection reads it).
		a.recordAcceptanceDecision(ctx, updatedAcc, shared.DecisionApproved, note)
		a.writeAcceptanceKnowledge(ctx, project, updatedReq, updatedAcc, note)
		a.gitTrigger("acceptance", updatedReq.ID+" "+shared.DecisionApproved)
	}
	return a.acceptanceOutcomeResult(ctx, acceptanceID, changed, nil)
}

// SupersedeAcceptance resolves a submitted acceptance as superseded. Allowed
// for Boss (HTTP) and the secretary (MCP); reason is required and supersededBy
// is an optional replacement requirement id in the same project. The old
// requirement is cancelled (closed) unless another submitted acceptance still
// needs it, or it was already terminal; the replacement is never mutated.
func (a *App) SupersedeAcceptance(ctx context.Context, actor actorInfo, acceptanceID string, in shared.AcceptanceSupersedeInput) (shared.AcceptanceOutcomeResult, error) {
	if actor.Role != shared.RoleBoss && actor.Role != shared.RoleSecretary {
		return shared.AcceptanceOutcomeResult{}, shared.Forbidden("only boss or secretary can supersede an acceptance")
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		return shared.AcceptanceOutcomeResult{}, shared.BadArg("supersede reason is required")
	}
	supersededBy := strings.TrimSpace(in.SupersededBy)
	acc, found, err := a.store.GetAcceptance(ctx, acceptanceID)
	if err != nil {
		return shared.AcceptanceOutcomeResult{}, internal(err)
	}
	if !found {
		return shared.AcceptanceOutcomeResult{}, mapNotFound("acceptance not found")
	}
	if acc.Status == shared.AcceptanceSuperseded {
		return a.acceptanceOutcomeResult(ctx, acc.ID, false, nil)
	}
	if acc.Status != shared.AcceptanceSubmitted {
		return shared.AcceptanceOutcomeResult{}, shared.Conflict("acceptance is already " + acc.Status)
	}
	if supersededBy != "" {
		oldReq, ok, rerr := a.store.GetRequirement(ctx, acc.RequirementID)
		if rerr != nil {
			return shared.AcceptanceOutcomeResult{}, internal(rerr)
		}
		if !ok {
			return shared.AcceptanceOutcomeResult{}, mapNotFound("requirement not found")
		}
		target, ok, rerr := a.store.GetRequirement(ctx, supersededBy)
		if rerr != nil {
			return shared.AcceptanceOutcomeResult{}, internal(rerr)
		}
		if !ok {
			return shared.AcceptanceOutcomeResult{}, mapNotFound("supersededBy requirement not found")
		}
		if target.ProjectID != oldReq.ProjectID {
			return shared.AcceptanceOutcomeResult{}, shared.BadArg("supersededBy must be a requirement in the same project")
		}
	}
	return a.resolveAcceptance(ctx, actor, acc.ID, shared.AcceptanceSuperseded, reason, supersededBy)
}

// WithdrawAcceptance lets the submitting leader withdraw their own pending
// acceptance (MCP acceptance_withdraw). The room closes, the requirement
// returns to continue (open, or accepting if another submitted card remains),
// and the card's derived status becomes withdrawn.
func (a *App) WithdrawAcceptance(ctx context.Context, agentID, acceptanceID string) (shared.AcceptanceOutcomeResult, error) {
	agent, found, err := a.store.GetAgent(ctx, agentID)
	if err != nil {
		return shared.AcceptanceOutcomeResult{}, internal(err)
	}
	if !found {
		return shared.AcceptanceOutcomeResult{}, shared.Forbidden("only the submitting leader can withdraw an acceptance")
	}
	if agent.Role != shared.RoleLeader {
		return shared.AcceptanceOutcomeResult{}, shared.Forbidden("only the submitting leader can withdraw an acceptance")
	}
	acc, found, err := a.store.GetAcceptance(ctx, acceptanceID)
	if err != nil {
		return shared.AcceptanceOutcomeResult{}, internal(err)
	}
	if !found {
		return shared.AcceptanceOutcomeResult{}, mapNotFound("acceptance not found")
	}
	if acc.LeaderID != agentID {
		return shared.AcceptanceOutcomeResult{}, shared.Forbidden("acceptance belongs to another leader")
	}
	if acc.Status == shared.AcceptanceWithdrawn {
		return a.acceptanceOutcomeResult(ctx, acc.ID, false, nil)
	}
	if acc.Status != shared.AcceptanceSubmitted {
		return shared.AcceptanceOutcomeResult{}, shared.Conflict("acceptance is already " + acc.Status)
	}
	return a.resolveAcceptance(ctx, agentActor(agent), acc.ID, shared.AcceptanceWithdrawn, "", "")
}

// acceptanceNextRequirementStatus computes the requirement status transition
// for one outcome. It returns (status, closedAt, update).
//   - reject/withdraw: a terminal requirement (accepted/closed/cancelled) is
//     preserved exactly (status + closedAt); it is never resurrected to
//     open/accepting by resolving an old card. Otherwise the requirement returns
//     to open, or stays accepting while another submitted card remains.
//   - supersede: a terminal requirement is preserved. While another submitted
//     card remains on a non-terminal requirement, it stays accepting regardless
//     of supersededBy (the replacement target does not override a pending peer
//     card); once the last pending card is resolved, a non-terminal old
//     requirement is cancelled and closed.
func acceptanceNextRequirementStatus(req shared.Requirement, outcome string, otherSubmitted int, now string) (string, string, bool) {
	switch outcome {
	case shared.AcceptanceRejected, shared.AcceptanceWithdrawn:
		if work.RequirementClosed(req.Status) {
			return req.Status, req.ClosedAt, false
		}
		next := shared.RequirementOpen
		if otherSubmitted > 0 {
			next = shared.RequirementAccepting
		}
		if req.Status == next && req.ClosedAt == "" {
			return req.Status, req.ClosedAt, false
		}
		return next, "", true
	case shared.AcceptanceSuperseded:
		if otherSubmitted > 0 && !work.RequirementClosed(req.Status) {
			if req.Status == shared.RequirementAccepting && req.ClosedAt == "" {
				return req.Status, req.ClosedAt, false
			}
			return shared.RequirementAccepting, "", true
		}
		if work.RequirementClosed(req.Status) {
			return req.Status, req.ClosedAt, false
		}
		return shared.RequirementCancelled, now, true
	}
	return req.Status, req.ClosedAt, false
}

// acceptanceFinalize is the post-commit payload of a card finalization done
// inside a transaction: which cards changed, which rooms closed and which
// sites rolled back.
type acceptanceFinalize struct {
	acceptances []shared.Acceptance
	rooms       []shared.Room
	changes     []SiteChange
}

// acceptanceHasRequirement reports whether an acceptance is linked to reqID.
func acceptanceHasRequirement(acc shared.Acceptance, reqID string) bool {
	for _, id := range acc.AllRequirementIDs() {
		if id == reqID {
			return true
		}
	}
	return false
}

// acceptanceLinksOverlap reports whether two acceptances share any requirement.
func acceptanceLinksOverlap(a, b shared.Acceptance) bool {
	for _, id := range a.AllRequirementIDs() {
		if acceptanceHasRequirement(b, id) {
			return true
		}
	}
	return false
}

// acceptanceLinkedRequirements loads every requirement linked by an n:1
// acceptance (primary first). A missing non-primary requirement is skipped; a
// missing primary keeps the legacy NOT_FOUND contract.
func (a *App) acceptanceLinkedRequirements(ctx context.Context, q ports.Queries, acc shared.Acceptance) ([]shared.Requirement, error) {
	ids := acc.AllRequirementIDs()
	out := make([]shared.Requirement, 0, len(ids))
	for _, rid := range ids {
		req, ok, err := q.GetRequirement(ctx, rid)
		if err != nil {
			return nil, err
		}
		if !ok {
			if rid == acc.RequirementID {
				return nil, mapNotFound("requirement not found")
			}
			continue
		}
		out = append(out, req)
	}
	if len(out) == 0 {
		return nil, mapNotFound("requirement not found")
	}
	return out, nil
}

// otherSubmittedAcceptances counts the other still-submitted cards linked to a
// requirement (n:1 aware through ListAcceptancesByRequirement).
func (a *App) otherSubmittedAcceptances(ctx context.Context, q ports.Queries, requirementID, acceptanceID string) (int, error) {
	peers, err := q.ListAcceptancesByRequirement(ctx, requirementID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, peer := range peers {
		if peer.ID != acceptanceID && peer.Status == shared.AcceptanceSubmitted {
			n++
		}
	}
	return n, nil
}

// applyAcceptanceRequirementsTx transitions every requirement linked to an
// acceptance for one outcome (accepted/rejected/withdrawn/superseded) and
// converges linked tasks for each requirement that becomes terminal. It is the
// n:1 counterpart of the old single-requirement update in the decision paths.
func (a *App) applyAcceptanceRequirementsTx(ctx context.Context, q ports.Queries, acc shared.Acceptance, reqs []shared.Requirement, outcome, actorID, now string) ([]shared.Requirement, error) {
	updated := make([]shared.Requirement, 0, len(reqs))
	for _, req := range reqs {
		var nextStatus, nextClosedAt string
		update := true
		if outcome == shared.AcceptanceAccepted {
			nextStatus, nextClosedAt = shared.RequirementAccepted, now
		} else {
			otherSubmitted, err := a.otherSubmittedAcceptances(ctx, q, req.ID, acc.ID)
			if err != nil {
				return nil, err
			}
			nextStatus, nextClosedAt, update = acceptanceNextRequirementStatus(req, outcome, otherSubmitted, now)
		}
		if update {
			if err := q.SetRequirementStatus(ctx, req.ID, nextStatus, nextClosedAt, now); err != nil {
				return nil, err
			}
			req.Status = nextStatus
			req.ClosedAt = nextClosedAt
			req.UpdatedAt = now
		}
		if work.RequirementClosed(req.Status) {
			if _, cerr := a.convergeRequirementTasksTx(ctx, q, req, actorID, "acceptance", now); cerr != nil {
				return nil, cerr
			}
		}
		updated = append(updated, req)
	}
	return updated, nil
}

// finalizeAcceptanceTx resolves one submitted acceptance as superseded inside
// q's transaction. Supersede is the existing outcome for a card that is no
// longer applicable: it never resurrects a terminal requirement
// (acceptanceNextRequirementStatus preserves status+closedAt), it closes and
// marks read the card's acceptance room, rolls back its sites and writes the
// same acceptance.supersede audit trail as an explicit supersede, with
// auto/source markers for an automatic resolution. It never writes the
// requirement row itself.
func (a *App) finalizeAcceptanceTx(ctx context.Context, q ports.Queries, card shared.Acceptance, req shared.Requirement, actorID, reason, source, now string) (shared.Acceptance, *shared.Room, []SiteChange, error) {
	if err := q.SetAcceptanceStatus(ctx, card.ID, shared.AcceptanceSuperseded, now); err != nil {
		return shared.Acceptance{}, nil, nil, err
	}
	card.Status = shared.AcceptanceSuperseded
	card.ResolvedAt = now
	var (
		closedRoom *shared.Room
		changes    []SiteChange
	)
	room, roomFound, err := q.GetRoom(ctx, card.RoomID)
	if err != nil {
		return shared.Acceptance{}, nil, nil, err
	}
	// Only legacy acceptance rooms close; a card in the leader room keeps it open.
	if roomFound && room.Kind == shared.RoomAcceptance {
		if room.Status != shared.RoomClosed {
			if err := q.CloseRoom(ctx, room.ID, now); err != nil {
				return shared.Acceptance{}, nil, nil, err
			}
			room.Status = shared.RoomClosed
			room.ClosedAt = now
			closed := room
			closedRoom = &closed
		}
		if err := a.markAcceptanceRoomReadTx(ctx, q, room.ID, now); err != nil {
			return shared.Acceptance{}, nil, nil, err
		}
		rb, err := a.rollbackAcceptanceSitesTx(ctx, q, room.ID, card.LeaderID, actorID, "")
		if err != nil {
			return shared.Acceptance{}, nil, nil, err
		}
		changes = append(changes, rb...)
	}
	detail := map[string]any{
		"acceptanceId":              card.ID,
		"requirementId":             req.ID,
		"roomId":                    card.RoomID,
		"round":                     card.Round,
		"reason":                    reason,
		"outcome":                   shared.AcceptanceSuperseded,
		"status":                    shared.AcceptanceSuperseded,
		"previousStatus":            shared.AcceptanceSubmitted,
		"requirementStatus":         req.Status,
		"previousRequirementStatus": req.Status,
		"auto":                      true,
		"source":                    source,
	}
	if err := a.auditWith(ctx, q, actorID, "acceptance.supersede", card.ID, card.RoomID, "", detail); err != nil {
		return shared.Acceptance{}, nil, nil, err
	}
	return card, closedRoom, changes, nil
}

// finalizeAcceptancesTx applies finalizeAcceptanceTx to every still-submitted
// card of a requirement that just became terminal.
func (a *App) finalizeAcceptancesTx(ctx context.Context, q ports.Queries, req shared.Requirement, actorID, reason, source, now string) (acceptanceFinalize, error) {
	var out acceptanceFinalize
	cards, err := q.ListAcceptancesByRequirement(ctx, req.ID)
	if err != nil {
		return out, err
	}
	for _, card := range cards {
		if card.Status != shared.AcceptanceSubmitted {
			continue
		}
		updated, room, changes, err := a.finalizeAcceptanceTx(ctx, q, card, req, actorID, reason, source, now)
		if err != nil {
			return out, err
		}
		out.acceptances = append(out.acceptances, updated)
		if room != nil {
			out.rooms = append(out.rooms, *room)
		}
		out.changes = append(out.changes, changes...)
	}
	return out, nil
}

// publishAcceptanceFinalize emits the post-commit events for cards and rooms
// finalized inside a transaction.
func (a *App) publishAcceptanceFinalize(ctx context.Context, out acceptanceFinalize) {
	for _, room := range out.rooms {
		a.publish("room.closed", map[string]any{"room": room})
	}
	for _, card := range out.acceptances {
		a.PublishCardUpdate(ctx, card.RoomID, card.ID)
	}
	a.PublishSiteChanges(ctx, out.changes)
}

// resolveAcceptance performs withdraw / supersede / closed-room reject in one
// transaction (acceptance status, requirement transition, room close, site
// rollback, audit) and publishes post-commit events.
func (a *App) resolveAcceptance(ctx context.Context, actor actorInfo, acceptanceID, outcome, reason, supersededBy string) (shared.AcceptanceOutcomeResult, error) {
	reason = strings.TrimSpace(reason)
	supersededBy = strings.TrimSpace(supersededBy)
	if (outcome == shared.AcceptanceRejected || outcome == shared.AcceptanceSuperseded) && reason == "" {
		return shared.AcceptanceOutcomeResult{}, shared.BadArg("reason is required")
	}
	if outcome != shared.AcceptanceRejected && outcome != shared.AcceptanceWithdrawn && outcome != shared.AcceptanceSuperseded {
		return shared.AcceptanceOutcomeResult{}, shared.BadArg("unsupported acceptance outcome")
	}
	acc, found, err := a.store.GetAcceptance(ctx, acceptanceID)
	if err != nil {
		return shared.AcceptanceOutcomeResult{}, internal(err)
	}
	if !found {
		return shared.AcceptanceOutcomeResult{}, mapNotFound("acceptance not found")
	}
	if acc.Status == outcome {
		return a.acceptanceOutcomeResult(ctx, acc.ID, false, nil)
	}
	if acc.Status != shared.AcceptanceSubmitted {
		return shared.AcceptanceOutcomeResult{}, shared.Conflict("acceptance is already " + acc.Status)
	}

	var (
		updatedAcc  shared.Acceptance
		updatedReq  shared.Requirement
		updatedRoom *shared.Room
		roomClosed  bool
		changed     bool
		changes     []SiteChange
	)
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		current, ok, gerr := q.GetAcceptance(ctx, acceptanceID)
		if gerr != nil {
			return gerr
		}
		if !ok {
			return mapNotFound("acceptance not found")
		}
		if current.Status == outcome {
			return nil
		}
		if current.Status != shared.AcceptanceSubmitted {
			return shared.Conflict("acceptance is already " + current.Status)
		}
		reqs, rerr := a.acceptanceLinkedRequirements(ctx, q, current)
		if rerr != nil {
			return rerr
		}
		req := reqs[0]
		now := nowString()
		oldReqStatus := req.Status
		// n:1: every linked requirement transitions; tasks converge for each
		// requirement that becomes terminal (same H2 invariant as before).
		updatedReqs, uerr := a.applyAcceptanceRequirementsTx(ctx, q, current, reqs, outcome, actor.ID, now)
		if uerr != nil {
			return uerr
		}
		req = updatedReqs[0]
		if gerr := q.SetAcceptanceStatus(ctx, current.ID, outcome, now); gerr != nil {
			return gerr
		}
		current.Status = outcome
		current.ResolvedAt = now

		room, roomFound, gerr := q.GetRoom(ctx, current.RoomID)
		if gerr != nil {
			return gerr
		}
		// Conversation-first cards live in the leader room: only a legacy
		// acceptance room is closed and has its sites rolled back.
		if roomFound && room.Kind == shared.RoomAcceptance {
			if room.Status != shared.RoomClosed {
				if gerr := q.CloseRoom(ctx, room.ID, now); gerr != nil {
					return gerr
				}
				room.Status = shared.RoomClosed
				room.ClosedAt = now
				roomClosed = true
			}
			if merr := a.markAcceptanceRoomReadTx(ctx, q, room.ID, now); merr != nil {
				return merr
			}
			rb, rerr := a.rollbackAcceptanceSitesTx(ctx, q, room.ID, current.LeaderID, actor.ID, "")
			if rerr != nil {
				return rerr
			}
			changes = append(changes, rb...)
			rr := room
			updatedRoom = &rr
		}

		action := "acceptance." + outcome
		switch outcome {
		case shared.AcceptanceRejected:
			action = "decision"
		case shared.AcceptanceWithdrawn:
			action = "acceptance.withdraw"
		case shared.AcceptanceSuperseded:
			action = "acceptance.supersede"
		}
		detail := map[string]any{
			"acceptanceId":              current.ID,
			"requirementId":             req.ID,
			"requirementIds":            current.AllRequirementIDs(),
			"roomId":                    current.RoomID,
			"round":                     current.Round,
			"reason":                    reason,
			"outcome":                   outcome,
			"status":                    outcome,
			"previousStatus":            shared.AcceptanceSubmitted,
			"requirementStatus":         req.Status,
			"previousRequirementStatus": oldReqStatus,
		}
		if outcome == shared.AcceptanceRejected {
			detail["decision"] = shared.DecisionRejected
			detail["cardKind"] = shared.CardAcceptance
			detail["refMessageId"] = current.ID
		}
		if outcome == shared.AcceptanceSuperseded {
			detail["supersededBy"] = supersededBy
		}
		if aerr := a.auditWith(ctx, q, actor.ID, action, current.ID, current.RoomID, "", detail); aerr != nil {
			return aerr
		}
		updatedAcc = current
		updatedReq = req
		changed = true
		return nil
	})
	if err != nil {
		if e, ok := shared.AsError(err); ok {
			return shared.AcceptanceOutcomeResult{}, e
		}
		return shared.AcceptanceOutcomeResult{}, internal(err)
	}
	if changed {
		if roomClosed && updatedRoom != nil {
			a.publish("room.closed", map[string]any{"room": *updatedRoom})
		}
		a.PublishCardUpdate(ctx, updatedAcc.RoomID, updatedAcc.ID)
		a.PublishSiteChanges(ctx, changes)
		if outcome == shared.AcceptanceRejected {
			a.notifyAcceptanceResolved(ctx, updatedAcc.LeaderID, updatedAcc, shared.DecisionRejected, reason)
			// Closed-room fallback: still record the Boss decision message so
			// the card projection shows the reject reason.
			a.recordAcceptanceDecision(ctx, updatedAcc, shared.DecisionRejected, reason)
		}
		a.gitTrigger("acceptance", updatedReq.ID+" "+outcome)
	}
	return a.acceptanceOutcomeResult(ctx, acceptanceID, changed, nil)
}

// acceptanceOutcomeResult loads the current acceptance, requirement and room
// for an outcome response and optionally decorates a decision message.
func (a *App) acceptanceOutcomeResult(ctx context.Context, acceptanceID string, changed bool, msg *shared.Message) (shared.AcceptanceOutcomeResult, error) {
	acc, found, err := a.store.GetAcceptance(ctx, acceptanceID)
	if err != nil {
		return shared.AcceptanceOutcomeResult{}, internal(err)
	}
	if !found {
		return shared.AcceptanceOutcomeResult{}, mapNotFound("acceptance not found")
	}
	req, ok, err := a.store.GetRequirement(ctx, acc.RequirementID)
	if err != nil {
		return shared.AcceptanceOutcomeResult{}, internal(err)
	}
	if !ok {
		return shared.AcceptanceOutcomeResult{}, mapNotFound("requirement not found")
	}
	var room *shared.Room
	if acc.RoomID != "" {
		if r, rok, rerr := a.store.GetRoom(ctx, acc.RoomID); rerr != nil {
			return shared.AcceptanceOutcomeResult{}, internal(rerr)
		} else if rok {
			room = &r
		}
	}
	result := shared.AcceptanceOutcomeResult{
		Acceptance:  acc,
		Requirement: req,
		Room:        room,
		Changed:     changed,
	}
	if msg != nil {
		decorated := a.DecorateMessage(ctx, *msg)
		result.Message = &decorated
	}
	return result, nil
}

// notifyAcceptanceResolved sends the same leader-inbox notice the room
// decision path sends (used by the closed-room reject fallback).
func (a *App) notifyAcceptanceResolved(ctx context.Context, leaderID string, acceptance shared.Acceptance, decision, note string) {
	if leaderID == "" {
		return
	}
	now := nowString()
	notice := shared.Notice{
		ID:      id.New("not"),
		AgentID: leaderID,
		Kind:    "acceptance.resolved",
		Payload: json.RawMessage(jsonString(map[string]any{
			"roomId":         acceptance.RoomID,
			"cardMessageId":  acceptance.ID,
			"decision":       decision,
			"note":           note,
			"requirementId":  acceptance.RequirementID,
			"requirementIds": acceptance.AllRequirementIDs(),
			"acceptanceId":   acceptance.ID,
		})),
		Priority:  0,
		Status:    shared.NoticePending,
		CreatedAt: now,
	}
	if err := a.store.InsertNotice(ctx, notice); err != nil {
		a.log.Warn("insert decision notice failed", "error", err)
		return
	}
	a.dispatcher.enqueueNotices(leaderID)
}

// recordAcceptanceDecision writes the Boss decision message for an acceptance
// resolved from the /acceptances queue (approve) or the closed-room reject
// fallback. The acceptance card projection reads this message for its note /
// reject reason, so both entry points leave the same state in the conversation
// stream. It runs after the acceptance transaction committed and is
// best-effort: a missing room is skipped silently, a write failure is only
// logged, and the deterministic client message id makes it idempotent.
func (a *App) recordAcceptanceDecision(ctx context.Context, acc shared.Acceptance, decision, note string) {
	if acc.ID == "" || acc.RoomID == "" {
		return
	}
	if decision != shared.DecisionApproved && decision != shared.DecisionRejected {
		return
	}
	room, ok, err := a.store.GetRoom(ctx, acc.RoomID)
	if err != nil {
		a.log.Warn("acceptance decision record: room lookup failed",
			"acceptanceId", acc.ID, "roomId", acc.RoomID, "error", err)
		return
	}
	if !ok {
		return
	}
	clientMsgID := scopedClientID(shared.BossMemberID, "acceptance-decision:"+acc.ID, 0)
	if existing, merr := a.messagesByClientIDs(ctx, []string{clientMsgID}); merr != nil {
		a.log.Warn("acceptance decision record: idempotency lookup failed", "acceptanceId", acc.ID, "error", merr)
		return
	} else if len(existing) == 1 {
		return
	}

	note = strings.TrimSpace(note)
	text := note
	if text == "" {
		text = decision
	}
	data, _ := json.Marshal(shared.DecisionData{RefMessageID: acc.ID, Decision: decision, Note: note})
	now := nowString()
	var msg shared.Message
	err = a.store.WithTx(ctx, func(q ports.Queries) error {
		seq, serr := q.LatestSeq(ctx, room.ID, "")
		if serr != nil {
			return serr
		}
		msg = shared.Message{
			ID:          id.New("msg"),
			RoomID:      room.ID,
			Seq:         seq + 1,
			AuthorID:    shared.BossMemberID,
			AuthorKind:  shared.AuthorBoss,
			Text:        text,
			Kind:        shared.MessageDecision,
			Data:        rooms.NormalizeData(data),
			Mentions:    json.RawMessage("[]"),
			Reference:   acc.ID,
			ClientMsgID: clientMsgID,
			CreatedAt:   now,
		}
		if ierr := q.InsertMessage(ctx, msg); ierr != nil {
			return ierr
		}
		return q.CursorSet(ctx, shared.BossMemberID, rooms.RoomScope(room.ID), msg.Seq, now)
	})
	if err != nil {
		if !isUniqueViolation(err) {
			a.log.Warn("acceptance decision record insert failed",
				"acceptanceId", acc.ID, "roomId", room.ID, "error", err)
		}
		return
	}
	msg = a.DecorateMessage(ctx, msg)
	a.publish("message.created", map[string]any{"roomId": room.ID, "message": msg})
	a.PublishCardUpdate(ctx, room.ID, acc.ID)
	a.fanoutRoomMessage(ctx, room.ID, "", msg)
}
