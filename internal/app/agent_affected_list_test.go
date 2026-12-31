package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
)

// pinAgentAffectedNow pins the affected-list clock for errorForSec.
func pinAgentAffectedNow(t *testing.T, now time.Time) {
	t.Helper()
	prev := agentAffectedNow
	agentAffectedNow = func() time.Time { return now }
	t.Cleanup(func() { agentAffectedNow = prev })
}

// cosAgentList calls agent_list as the CoS and indexes the items by agent id.
// Large results spill to a tmp file past the 1KB inline cap; read it back.
func cosAgentList(t *testing.T, f *managerFixture, args map[string]any) map[string]map[string]any {
	t.Helper()
	out, serr := f.env.callTool(f.cosID, "agent_list", args)
	if serr != nil {
		t.Fatalf("agent_list %v: %v", args, serr)
	}
	m, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("agent_list result is not an object: %T", out)
	}
	if truncated, _ := m["truncated"].(bool); truncated {
		dir, _ := m["tmpDir"].(string)
		file, _ := m["file"].(string)
		if dir == "" || file == "" {
			t.Fatalf("agent_list truncated without tmp file: %v", m)
		}
		raw, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatalf("read spilled agent_list result: %v", err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("decode spilled agent_list result: %v", err)
		}
		m = decoded
	}
	raw, ok := m["agents"].([]any)
	if !ok {
		t.Fatalf("agent_list result missing agents array: %v", m)
	}
	items := make(map[string]map[string]any, len(raw))
	for _, it := range raw {
		item, ok := it.(map[string]any)
		if !ok {
			t.Fatalf("agent_list item is not an object: %v", it)
		}
		id, _ := item["id"].(string)
		items[id] = item
	}
	return items
}

func TestErrorForSeconds(t *testing.T) {
	now := time.Date(2026, 12, 31, 8, 0, 0, 0, time.UTC)
	if _, ok := errorForSeconds("", now); ok {
		t.Fatalf("empty timestamp should yield ok=false")
	}
	if _, ok := errorForSeconds("not-a-time", now); ok {
		t.Fatalf("unparseable timestamp should yield ok=false")
	}
	if sec, ok := errorForSeconds(now.Add(-95*time.Second).Format(time.RFC3339), now); !ok || sec != 95 {
		t.Fatalf("errorForSeconds = %d, %v; want 95, true", sec, ok)
	}
	if sec, ok := errorForSeconds(now.Add(30*time.Second).Format(time.RFC3339), now); !ok || sec != 0 {
		t.Fatalf("future errorForSeconds = %d, %v; want 0, true", sec, ok)
	}
}

// TestAgentListAffectedNiumaAndLeaderError pins the Niuma + Leader common-cause
// case: waitingOn=cos, sameCause=true with a note, provider/leader/age fields.
func TestAgentListAffectedNiumaAndLeaderError(t *testing.T) {
	f := newManagerFixture(t)
	managerInjectError(t, f.env, f.leaderA)
	managerInjectError(t, f.env, f.niumaA)

	items := cosAgentList(t, f, map[string]any{"status": "error"})
	n := items[f.niumaA]
	if n == nil {
		t.Fatalf("agent_list(status=error) missing niuma %s: %v", f.niumaA, items)
	}
	if got, _ := n["waitingOn"].(string); got != "cos" {
		t.Fatalf("niuma waitingOn = %q, want cos", got)
	}
	if got, ok := n["sameCause"].(bool); !ok || !got {
		t.Fatalf("niuma sameCause = %v (present=%v), want true", n["sameCause"], ok)
	}
	note, _ := n["sameCauseNote"].(string)
	if !strings.Contains(note, "同因") ||
		!strings.Contains(note, "同 provider test-provider") ||
		!strings.Contains(note, "同错误类别 model_unavailable") {
		t.Fatalf("niuma sameCauseNote = %q, want shared provider/kind cause", note)
	}
	if got, _ := n["leaderName"].(string); got != "Leader A" {
		t.Fatalf("niuma leaderName = %q, want Leader A", got)
	}
	if got, _ := n["leaderStatus"].(string); got != shared.AgentError {
		t.Fatalf("niuma leaderStatus = %q, want error", got)
	}
	if got, _ := n["effectiveProvider"].(string); got != "test-provider" {
		t.Fatalf("niuma effectiveProvider = %q, want inherited test-provider", got)
	}
	if _, ok := n["errorForSec"]; !ok {
		t.Fatalf("niuma missing errorForSec: %v", n)
	}
	// Existing lastError fields remain present alongside the additive context.
	for _, key := range []string{"lastErrorKind", "lastErrorCode", "lastErrorAt"} {
		if _, ok := n[key]; !ok {
			t.Fatalf("niuma missing existing field %q: %v", key, n)
		}
	}

	// The errored Leader itself is waiting on the CoS and carries no sameCause.
	l := items[f.leaderA]
	if l == nil {
		t.Fatalf("agent_list(status=error) missing leader %s: %v", f.leaderA, items)
	}
	if got, _ := l["waitingOn"].(string); got != "cos" {
		t.Fatalf("leader waitingOn = %q, want cos", got)
	}
	if got, _ := l["effectiveProvider"].(string); got != "test-provider" {
		t.Fatalf("leader effectiveProvider = %q, want test-provider", got)
	}
	if _, ok := l["sameCause"]; ok {
		t.Fatalf("errored leader should not carry sameCause: %v", l)
	}
	if _, ok := l["leaderName"]; ok {
		t.Fatalf("errored leader should not carry leaderName: %v", l)
	}
}

// TestAgentListAffectedNiumaLeaderHealthy pins waitingOn=leader:<id> and
// sameCause=false when the Leader is healthy.
func TestAgentListAffectedNiumaLeaderHealthy(t *testing.T) {
	f := newManagerFixture(t)
	managerInjectError(t, f.env, f.niumaA)

	items := cosAgentList(t, f, map[string]any{"status": "error"})
	n := items[f.niumaA]
	if n == nil {
		t.Fatalf("agent_list(status=error) missing niuma %s: %v", f.niumaA, items)
	}
	if got, _ := n["waitingOn"].(string); got != "leader:"+f.leaderA {
		t.Fatalf("niuma waitingOn = %q, want leader:%s", got, f.leaderA)
	}
	if got, ok := n["sameCause"].(bool); !ok || got {
		t.Fatalf("niuma sameCause = %v (present=%v), want false", n["sameCause"], ok)
	}
	if _, ok := n["sameCauseNote"]; ok {
		t.Fatalf("healthy leader should not set sameCauseNote: %v", n)
	}
	if got, _ := n["leaderStatus"].(string); got != shared.AgentIdle {
		t.Fatalf("niuma leaderStatus = %q, want idle", got)
	}
}

// TestAgentListAffectedLeaderError pins waitingOn=cos for an errored Leader.
func TestAgentListAffectedLeaderError(t *testing.T) {
	f := newManagerFixture(t)
	managerInjectError(t, f.env, f.leaderA)

	items := cosAgentList(t, f, map[string]any{"status": "error"})
	l := items[f.leaderA]
	if l == nil {
		t.Fatalf("agent_list(status=error) missing leader %s: %v", f.leaderA, items)
	}
	if got, _ := l["waitingOn"].(string); got != "cos" {
		t.Fatalf("leader waitingOn = %q, want cos", got)
	}
	if got, _ := l["effectiveProvider"].(string); got != "test-provider" {
		t.Fatalf("leader effectiveProvider = %q, want test-provider", got)
	}
}

// TestAgentListAffectedNonErrorNoMarkers pins that healthy agents carry no
// waiting marker or recovery context.
func TestAgentListAffectedNonErrorNoMarkers(t *testing.T) {
	f := newManagerFixture(t)
	items := cosAgentList(t, f, map[string]any{})
	if len(items) < 4 {
		t.Fatalf("agent_list returned %d items, want leaders + niumas", len(items))
	}
	for id, item := range items {
		for _, key := range []string{"waitingOn", "sameCause", "sameCauseNote", "errorForSec", "effectiveProvider"} {
			if _, ok := item[key]; ok {
				t.Fatalf("non-error agent %s carries %q: %v", id, key, item)
			}
		}
	}
}

// TestAgentListAffectedErrorForSecPinned pins errorForSec against a fixed clock.
func TestAgentListAffectedErrorForSecPinned(t *testing.T) {
	f := newManagerFixture(t)
	managerInjectError(t, f.env, f.niumaA)

	errAt := f.env.agent(f.niumaA).LastErrorAt
	parsed, err := time.Parse(time.RFC3339, errAt)
	if err != nil {
		t.Fatalf("parse lastErrorAt %q: %v", errAt, err)
	}
	pinAgentAffectedNow(t, parsed.Add(125*time.Second))

	items := cosAgentList(t, f, map[string]any{"status": "error"})
	n := items[f.niumaA]
	if n == nil {
		t.Fatalf("agent_list(status=error) missing niuma %s", f.niumaA)
	}
	sec, ok := n["errorForSec"].(float64)
	if !ok {
		t.Fatalf("errorForSec = %v (%T), want number", n["errorForSec"], n["errorForSec"])
	}
	if int64(sec) != 125 {
		t.Fatalf("errorForSec = %d, want 125", int64(sec))
	}
}
