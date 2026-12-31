package app

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
	"agent-groups/internal/platform/id"
	"agent-groups/internal/platform/token"
)

// Watchdog constants (#70).
const (
	// WatchdogMessageMaxLen bounds the reminder text in runes.
	WatchdogMessageMaxLen = 2000
	// watchdogCallbackSummaryMaxLen bounds the callback summary carried in the
	// watchdog.fired notice payload.
	watchdogCallbackSummaryMaxLen = 500
	// watchdogSecretPrefix marks generated per-watchdog callback secrets.
	watchdogSecretPrefix = "agw_"
)

// WatchdogCreateInput is the decoded create payload for the app watchdog
// service (consumed by the T3 MCP tools and Boss HTTP).
type WatchdogCreateInput struct {
	Name          string
	CreatedBy     string
	TargetAgentID string
	Trigger       string
	Schedule      string
	At            string
	AfterSeconds  *int
	Message       string
	ExpiresAt     string
}

// WatchdogCreateResult is returned by CreateWatchdog. Secret is the plaintext
// callback secret (callback trigger only), shown once and never persisted.
type WatchdogCreateResult struct {
	Watchdog shared.Watchdog `json:"watchdog"`
	Secret   string          `json:"secret,omitempty"`
}

// WatchdogUpdateInput is the decoded update payload. Only non-nil pointer
// fields are applied. AfterSeconds nil means "unchanged" (use CancelWatchdog
// for terminal transitions; status may only move between active and paused).
type WatchdogUpdateInput struct {
	ID           string
	Name         *string
	Message      *string
	Schedule     *string
	At           *string
	AfterSeconds *int
	ExpiresAt    *string
	Status       *string
}

// CreateWatchdog validates and stores a new active watchdog. Callback
// watchdogs get a one-time plaintext secret (returned once) plus a stored
// SHA-256 hash and a read-path callbackUrl. Schedule/deadline watchdogs get a
// computed nextFireAt; a trigger that would never fire is rejected.
func (a *App) CreateWatchdog(ctx context.Context, in WatchdogCreateInput) (WatchdogCreateResult, error) {
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	w := shared.Watchdog{
		ID:            id.New("wd"),
		Name:          strings.TrimSpace(in.Name),
		CreatedBy:     strings.TrimSpace(in.CreatedBy),
		TargetAgentID: strings.TrimSpace(in.TargetAgentID),
		Trigger:       strings.TrimSpace(in.Trigger),
		Schedule:      strings.TrimSpace(in.Schedule),
		At:            strings.TrimSpace(in.At),
		AfterSeconds:  in.AfterSeconds,
		Message:       strings.TrimSpace(in.Message),
		Status:        shared.WatchdogActive,
		ExpiresAt:     strings.TrimSpace(in.ExpiresAt),
		CreatedAt:     nowStr,
		UpdatedAt:     nowStr,
	}
	if err := validateWatchdog(w); err != nil {
		return WatchdogCreateResult{}, err
	}

	var secret string
	if w.Trigger == shared.WatchdogTriggerCallback {
		raw, hash, err := generateWatchdogSecret()
		if err != nil {
			return WatchdogCreateResult{}, shared.InternalErr("generate watchdog secret")
		}
		secret = raw
		w.CallbackSecretHash = hash
	}

	if w.Trigger == shared.WatchdogTriggerSchedule || w.Trigger == shared.WatchdogTriggerDeadline {
		next, ok := work.NextFireAt(w, now)
		if !ok {
			return WatchdogCreateResult{}, shared.BadArg("watchdog would never fire (check at/afterSeconds/schedule)")
		}
		w.NextFireAt = next.UTC().Format(time.RFC3339)
	}

	if err := a.store.CreateWatchdog(ctx, w); err != nil {
		return WatchdogCreateResult{}, err
	}
	return WatchdogCreateResult{Watchdog: decorateWatchdog(w), Secret: secret}, nil
}

// ListWatchdogs lists watchdogs ordered by (created_at, id). targetAgentID
// filters by target (empty = all); createdBy further filters by creator
// (empty = all). Read-path callbackUrl is derived per row.
func (a *App) ListWatchdogs(ctx context.Context, targetAgentID, createdBy string) ([]shared.Watchdog, error) {
	all, err := a.store.ListWatchdogs(ctx, targetAgentID)
	if err != nil {
		return nil, err
	}
	out := make([]shared.Watchdog, 0, len(all))
	for _, w := range all {
		if createdBy != "" && w.CreatedBy != createdBy {
			continue
		}
		out = append(out, decorateWatchdog(w))
	}
	return out, nil
}

// UpdateWatchdog applies a partial update to an existing watchdog and
// recomputes nextFireAt from now. Terminal watchdogs (expired/cancelled) cannot
// be updated; paused watchdogs have no nextFireAt until resumed.
func (a *App) UpdateWatchdog(ctx context.Context, in WatchdogUpdateInput) (shared.Watchdog, error) {
	if strings.TrimSpace(in.ID) == "" {
		return shared.Watchdog{}, shared.BadArg("id is required")
	}
	w, found, err := a.store.GetWatchdog(ctx, in.ID)
	if err != nil {
		return shared.Watchdog{}, err
	}
	if !found {
		return shared.Watchdog{}, shared.NotFound("watchdog not found")
	}
	if w.Status == shared.WatchdogExpired || w.Status == shared.WatchdogCancelled {
		return shared.Watchdog{}, shared.Conflict("cannot update an expired or cancelled watchdog")
	}

	wasActive := w.Status == shared.WatchdogActive
	if in.Name != nil {
		w.Name = strings.TrimSpace(*in.Name)
	}
	if in.Message != nil {
		w.Message = strings.TrimSpace(*in.Message)
	}
	if in.Schedule != nil {
		w.Schedule = strings.TrimSpace(*in.Schedule)
	}
	if in.At != nil {
		w.At = strings.TrimSpace(*in.At)
	}
	if in.AfterSeconds != nil {
		w.AfterSeconds = in.AfterSeconds
	}
	if in.ExpiresAt != nil {
		w.ExpiresAt = strings.TrimSpace(*in.ExpiresAt)
	}
	if in.Status != nil {
		status := strings.TrimSpace(*in.Status)
		if status != shared.WatchdogActive && status != shared.WatchdogPaused {
			return shared.Watchdog{}, shared.BadArg("status must be active or paused")
		}
		w.Status = status
	}
	if err := validateWatchdog(w); err != nil {
		return shared.Watchdog{}, err
	}

	now := time.Now().UTC()
	w.UpdatedAt = now.Format(time.RFC3339)
	resumed := w.Status == shared.WatchdogActive && !wasActive
	triggerChanged := in.Schedule != nil || in.At != nil || in.AfterSeconds != nil
	if w.Status == shared.WatchdogActive {
		if next, ok := work.NextFireAt(w, now); ok {
			w.NextFireAt = next.UTC().Format(time.RFC3339)
		} else {
			if resumed || triggerChanged {
				return shared.Watchdog{}, shared.BadArg("watchdog would never fire (check at/afterSeconds/schedule)")
			}
			w.NextFireAt = ""
		}
	} else {
		w.NextFireAt = ""
	}

	if err := a.store.UpdateWatchdog(ctx, w); err != nil {
		return shared.Watchdog{}, err
	}
	return decorateWatchdog(w), nil
}

// CancelWatchdog cancels a watchdog. It is idempotent: an already-cancelled
// watchdog is returned unchanged, and a missing id is NotFound.
func (a *App) CancelWatchdog(ctx context.Context, watchdogID string) (shared.Watchdog, error) {
	if strings.TrimSpace(watchdogID) == "" {
		return shared.Watchdog{}, shared.BadArg("id is required")
	}
	w, found, err := a.store.GetWatchdog(ctx, watchdogID)
	if err != nil {
		return shared.Watchdog{}, err
	}
	if !found {
		return shared.Watchdog{}, shared.NotFound("watchdog not found")
	}
	if w.Status == shared.WatchdogCancelled {
		return decorateWatchdog(w), nil
	}
	w.Status = shared.WatchdogCancelled
	w.NextFireAt = ""
	w.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := a.store.UpdateWatchdog(ctx, w); err != nil {
		return shared.Watchdog{}, err
	}
	return decorateWatchdog(w), nil
}

// runWatchdogTick is one deterministic scheduler pass: first retire active
// watchdogs whose expiresAt has passed (no fire), then claim and fire every
// due active watchdog. Tests call it directly with a fixed now.
func (a *App) runWatchdogTick(ctx context.Context, now time.Time) error {
	now = now.UTC()
	nowStr := now.Format(time.RFC3339)

	all, err := a.store.ListWatchdogs(ctx, "")
	if err != nil {
		return err
	}
	for _, w := range all {
		if w.Status != shared.WatchdogActive || w.ExpiresAt == "" {
			continue
		}
		exp, perr := time.Parse(time.RFC3339, w.ExpiresAt)
		if perr != nil {
			exp = time.Time{} // defensive: unparseable expiresAt never fires
		}
		if !now.Before(exp.UTC()) {
			if _, eerr := a.store.ExpireWatchdog(ctx, w.ID, w.NextFireAt, nowStr); eerr != nil {
				a.log.Warn("watchdog expire failed", "watchdogId", w.ID, "error", eerr)
			}
		}
	}

	due, err := a.store.ListDueWatchdogs(ctx, nowStr)
	if err != nil {
		return err
	}
	for _, w := range due {
		a.fireDueWatchdog(ctx, w, now, nowStr)
	}
	return nil
}

// fireDueWatchdog claims one due firing via the CAS store method and, only if
// it wins, writes the watchdog.fired notice + audit. Recurring cron watchdogs
// advance to the next slot and stay active; one-shot watchdogs (schedule at /
// deadline) become expired.
func (a *App) fireDueWatchdog(ctx context.Context, w shared.Watchdog, now time.Time, nowStr string) {
	nextStr := ""
	newStatus := shared.WatchdogExpired
	if next, ok := work.NextFireAt(w, now); ok {
		nextStr = next.UTC().Format(time.RFC3339)
		newStatus = shared.WatchdogActive
	}
	won, err := a.store.ClaimDueWatchdog(ctx, w.ID, w.NextFireAt, nowStr, nextStr, newStatus)
	if err != nil {
		a.log.Warn("watchdog claim failed", "watchdogId", w.ID, "error", err)
		return
	}
	if !won {
		return // another ticker/process already claimed this firing
	}
	a.emitWatchdogFired(ctx, w, nowStr, w.FireCount+1, "")
}

// emitWatchdogFired writes the watchdog.fired Notice, wakes the target through
// the delivery pipeline, and records the watchdog.fire audit. It never
// continues, retries or reassigns the target agent.
func (a *App) emitWatchdogFired(ctx context.Context, w shared.Watchdog, at string, fireCount int, callbackSummary string) {
	payload := map[string]any{
		"watchdogId": w.ID,
		"name":       w.Name,
		"trigger":    w.Trigger,
		"message":    w.Message,
		"fireCount":  fireCount,
		"targetId":   w.TargetAgentID,
		"at":         at,
	}
	if w.Trigger == shared.WatchdogTriggerCallback {
		if s := truncateRunes(strings.TrimSpace(callbackSummary), watchdogCallbackSummaryMaxLen); s != "" {
			payload["summary"] = s
		}
	}
	raw, _ := json.Marshal(payload)
	notice := shared.Notice{
		ID:        id.New("not"),
		AgentID:   w.TargetAgentID,
		Kind:      shared.NoticeKindWatchdogFired,
		Payload:   raw,
		Priority:  1,
		Status:    shared.NoticePending,
		CreatedAt: at,
	}
	if err := a.store.InsertNotice(ctx, notice); err != nil {
		a.log.Warn("watchdog.fired notice insert failed", "watchdogId", w.ID, "error", err)
		return
	}
	if a.dispatcher != nil {
		a.dispatcher.enqueueNotices(w.TargetAgentID)
	}
	a.audit(ctx, a.store, "system", "watchdog.fire", w.ID, map[string]any{
		"trigger":       w.Trigger,
		"fireCount":     fireCount,
		"targetAgentId": w.TargetAgentID,
	})
}

// decorateWatchdog fills the read-only callbackUrl projection for callback
// watchdogs (never persisted).
func decorateWatchdog(w shared.Watchdog) shared.Watchdog {
	if w.Trigger == shared.WatchdogTriggerCallback {
		w.CallbackURL = "/api/v1/watchdogs/" + w.ID + "/callback"
	}
	return w
}

// validateWatchdog checks the trigger-specific shape and field bounds.
func validateWatchdog(w shared.Watchdog) error {
	if strings.TrimSpace(w.Name) == "" {
		return shared.BadArg("name is required")
	}
	if utf8.RuneCountInString(w.Name) > 300 {
		return shared.BadArg("name is too long (max 300 runes)")
	}
	if strings.TrimSpace(w.TargetAgentID) == "" {
		return shared.BadArg("targetAgentId is required")
	}
	if strings.TrimSpace(w.Message) == "" {
		return shared.BadArg("message is required")
	}
	if utf8.RuneCountInString(w.Message) > WatchdogMessageMaxLen {
		return shared.BadArg(fmt.Sprintf("message is too long (max %d runes)", WatchdogMessageMaxLen))
	}
	switch w.Trigger {
	case shared.WatchdogTriggerSchedule:
		hasCron := strings.TrimSpace(w.Schedule) != ""
		hasAt := strings.TrimSpace(w.At) != ""
		if hasCron == hasAt {
			return shared.BadArg("schedule trigger needs exactly one of schedule (cron) or at")
		}
		if hasCron {
			if _, err := work.ParseCron(w.Schedule); err != nil {
				return shared.BadArg("invalid schedule: " + err.Error())
			}
		}
		if hasAt {
			if err := validateRFC3339(w.At, "at"); err != nil {
				return err
			}
		}
		if w.AfterSeconds != nil {
			return shared.BadArg("afterSeconds is only valid for the deadline trigger")
		}
	case shared.WatchdogTriggerDeadline:
		if strings.TrimSpace(w.Schedule) != "" {
			return shared.BadArg("schedule is only valid for the schedule trigger")
		}
		hasAt := strings.TrimSpace(w.At) != ""
		hasAfter := w.AfterSeconds != nil
		if !hasAt && !hasAfter {
			return shared.BadArg("deadline trigger needs at or afterSeconds")
		}
		if hasAt {
			if err := validateRFC3339(w.At, "at"); err != nil {
				return err
			}
		}
		if hasAfter && *w.AfterSeconds <= 0 {
			return shared.BadArg("afterSeconds must be positive")
		}
	case shared.WatchdogTriggerCallback:
		if strings.TrimSpace(w.Schedule) != "" || strings.TrimSpace(w.At) != "" || w.AfterSeconds != nil {
			return shared.BadArg("callback trigger does not take schedule, at or afterSeconds")
		}
	default:
		return shared.BadArg("trigger must be schedule, deadline or callback")
	}
	if w.ExpiresAt != "" {
		if err := validateRFC3339(w.ExpiresAt, "expiresAt"); err != nil {
			return err
		}
	}
	return nil
}

func validateRFC3339(v, field string) error {
	if _, err := time.Parse(time.RFC3339, v); err != nil {
		return shared.BadArg(field + " must be an RFC3339 timestamp")
	}
	return nil
}

// generateWatchdogSecret mints a per-watchdog callback secret and its stored
// SHA-256 hash (plaintext is returned once and never persisted).
func generateWatchdogSecret() (raw, hash string, err error) {
	buf := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, buf); err != nil {
		return "", "", fmt.Errorf("generate watchdog secret: %w", err)
	}
	raw = watchdogSecretPrefix + base64.RawURLEncoding.EncodeToString(buf)
	return raw, token.Hash(raw), nil
}

// watchdogSecretMatches compares a presented secret against the stored hash in
// constant time. An empty secret or hash never matches.
func watchdogSecretMatches(provided, storedHash string) bool {
	if provided == "" || storedHash == "" {
		return false
	}
	got := token.Hash(provided)
	return subtle.ConstantTimeCompare([]byte(got), []byte(storedHash)) == 1
}
