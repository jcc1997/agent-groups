package app

import (
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/domain/work"
)

// AG-10: task_read must not inline the full Playbook by default, so the Brief
// and completionCriteria stay inline under the task_read budget; it advertises
// Playbook metadata (with a playbook_read hint) instead, and only returns the
// full text when the caller explicitly passes includePlaybook=true.
func TestTaskReadPlaybookDefaultAndBudget(t *testing.T) {
	f := newT3TaskFixture(t)
	starter := work.StarterPlaybook()
	// >1KB Brief: with the old 1KB generic cap plus the inlined starter
	// Playbook the whole task_read spilled to a truncated preview envelope.
	brief := "## Brief\n\n" + strings.Repeat("- 完成标准：check the exact behavior.\n", 40)
	if len(brief) <= maxInlineBytes {
		t.Fatalf("fixture brief = %d bytes, want > %d", len(brief), maxInlineBytes)
	}
	task := f.createTask(f.leaderA, f.issueA, "playbook budget task", map[string]any{
		"completionCriteria": "tests green",
		"brief":              brief,
	})
	taskID := task["id"].(string)

	// Default: inline Brief, empty playbook field, Playbook metadata + hint.
	out, serr := f.env.callTool(f.workerA, "task_read", map[string]any{"taskId": taskID})
	if serr != nil {
		t.Fatalf("task_read default: %v", serr)
	}
	read, ok := out.(map[string]any)
	if !ok || read["truncated"] == true {
		t.Fatalf("default task_read spilled to truncated envelope: %#v", out)
	}
	if read["brief"] != brief || read["completionCriteria"] != "tests green" {
		t.Fatalf("default task_read lost task content: brief=%d criteria=%v", len(read["brief"].(string)), read["completionCriteria"])
	}
	if pb, _ := read["playbook"].(string); pb != "" {
		t.Fatalf("default task_read inlined %d bytes of Playbook, want empty string", len(pb))
	}
	info, ok := read["playbookInfo"].(map[string]any)
	if !ok {
		t.Fatalf("default task_read missing playbookInfo: %#v", read)
	}
	if info["projectId"] != f.p1 || info["available"] != true || info["included"] != false {
		t.Fatalf("playbookInfo identity = %#v", info)
	}
	if b, _ := info["bytes"].(float64); int(b) != len(starter) {
		t.Fatalf("playbookInfo bytes = %v, want %d", info["bytes"], len(starter))
	}
	if l, _ := info["lines"].(float64); int(l) != countContentLines(starter) {
		t.Fatalf("playbookInfo lines = %v, want %d", info["lines"], countContentLines(starter))
	}
	if hint, _ := info["hint"].(string); !strings.Contains(hint, "playbook_read") {
		t.Fatalf("playbookInfo hint = %q, want playbook_read guidance", hint)
	}
	rawDefault, _ := json.Marshal(read)
	if len(rawDefault) <= maxInlineBytes {
		t.Fatalf("fixture default payload = %d bytes, want > %d (must exercise the larger task_read budget)", len(rawDefault), maxInlineBytes)
	}
	if lines := toolResultLines(read, rawDefault); lines > maxInlineLines {
		t.Fatalf("default task_read pretty JSON lines = %d, want <= %d", lines, maxInlineLines)
	}

	// includePlaybook=true returns the full Playbook inline (starter fallback).
	outPB, serr := f.env.callTool(f.workerA, "task_read", map[string]any{"taskId": taskID, "includePlaybook": true})
	if serr != nil {
		t.Fatalf("task_read includePlaybook=true: %v", serr)
	}
	readPB, ok := outPB.(map[string]any)
	if !ok || readPB["truncated"] == true {
		t.Fatalf("task_read includePlaybook=true spilled: %#v", outPB)
	}
	if readPB["playbook"] != starter {
		t.Fatalf("task_read includePlaybook=true playbook = %d bytes, want starter %d bytes", len(readPB["playbook"].(string)), len(starter))
	}
	if readPB["brief"] != brief {
		t.Fatalf("task_read includePlaybook=true lost brief")
	}
	infoPB, ok := readPB["playbookInfo"].(map[string]any)
	if !ok || infoPB["included"] != true {
		t.Fatalf("includePlaybook=true playbookInfo = %#v", infoPB)
	}
	if _, hasHint := infoPB["hint"]; !hasHint {
		t.Fatalf("includePlaybook=true playbookInfo missing hint: %#v", infoPB)
	}

	// Schema advertises includePlaybook as an optional boolean.
	props := guidanceToolProps(t, "task_read")
	includeProp, ok := props["includePlaybook"]
	if !ok || includeProp.Type != "boolean" {
		t.Fatalf("task_read schema missing boolean includePlaybook: %#v", props)
	}
	if !strings.Contains(includeProp.Description, "默认") || !strings.Contains(includeProp.Description, "playbook_read") {
		t.Fatalf("task_read includePlaybook description = %q", includeProp.Description)
	}

	// Strict decoding: unknown fields and wrong types remain BAD_ARG.
	if _, serr := f.env.callTool(f.workerA, "task_read", map[string]any{"taskId": taskID, "unknownField": true}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("task_read unknown field error = %v, want BAD_ARG", serr)
	}
	if _, serr := f.env.callTool(f.workerA, "task_read", map[string]any{"taskId": taskID, "includePlaybook": "yes"}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("task_read includePlaybook wrong type error = %v, want BAD_ARG", serr)
	}
}

// The dedicated task_read budget still bounds the inline envelope: a payload
// over 8KB spills to the standard node-local tmp envelope with an 8KB hint and
// the full result stays recoverable.
func TestTaskReadSpillsOverTaskReadBudget(t *testing.T) {
	if got := toolInlineByteBudget("task_read"); got != taskReadInlineBytes {
		t.Fatalf("task_read inline budget = %d, want %d", got, taskReadInlineBytes)
	}
	if taskReadInlineBytes <= maxInlineBytes {
		t.Fatalf("taskReadInlineBytes = %d, want > generic %d", taskReadInlineBytes, maxInlineBytes)
	}
	f := newT3TaskFixture(t)
	huge := "## Brief\n\n" + strings.Repeat("x", taskReadInlineBytes)
	task := f.createTask(f.leaderA, f.issueA, "oversized brief task", map[string]any{"brief": huge})
	taskID := task["id"].(string)
	out, serr := f.env.callTool(f.workerA, "task_read", map[string]any{"taskId": taskID})
	if serr != nil {
		t.Fatalf("task_read oversized: %v", serr)
	}
	inv, ok := out.(map[string]any)
	if !ok || inv["truncated"] != true || inv["tool"] != "task_read" {
		t.Fatalf("oversized task_read = %#v, want truncated envelope", out)
	}
	if hint, _ := inv["hint"].(string); !strings.Contains(hint, "8KB") {
		t.Fatalf("oversized task_read hint = %q, want 8KB budget label", hint)
	}
	full, serr := f.env.callToolFull(f.workerA, "task_read", map[string]any{"taskId": taskID})
	if serr != nil {
		t.Fatalf("task_read oversized full: %v", serr)
	}
	if full.(map[string]any)["brief"] != huge {
		t.Fatalf("oversized task_read full payload lost brief")
	}
}
