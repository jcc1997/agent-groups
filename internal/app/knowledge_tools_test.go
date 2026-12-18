package app

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestRenderToolTextLongSingleLineIsFlaggedTruncated(t *testing.T) {
	a := &App{}
	line := strings.Repeat("知", 2000) // 6000 bytes on one line
	out := a.renderToolText("ag", "kb_read", "long.md", line, 0, 0, maxInlineBytes)
	content, _ := out["content"].(string)
	if content == "" || len(content) > maxInlineBytes {
		t.Fatalf("content bytes = %d, want 1..%d", len(content), maxInlineBytes)
	}
	if !utf8.ValidString(content) || !strings.HasPrefix(line, content) {
		t.Fatalf("content is not a valid UTF-8 prefix of the line")
	}
	if out["truncated"] != true {
		t.Fatalf("a byte-cut long line must report truncated=true: %v", out)
	}
	if _, ok := out["nextOffset"]; ok {
		t.Fatalf("last (and only) line has no next line to page to: %v", out)
	}
	if note, _ := out["note"].(string); note == "" {
		t.Fatalf("byte-cut long line must explain the cut: %v", out)
	}
	raw, err := json.Marshal(out)
	if err != nil || len(raw) > maxInlineBytes {
		t.Fatalf("marshaled envelope = %d bytes err=%v, want <= %d", len(raw), err, maxInlineBytes)
	}
}

func TestRenderToolTextLongLineKeepsFollowingLinesPageable(t *testing.T) {
	a := &App{}
	content := strings.Repeat("x", 4000) + "\nsecond\nthird\n"
	out := a.renderToolText("ag", "kb_read", "doc.md", content, 0, 0, maxInlineBytes)
	if out["truncated"] != true {
		t.Fatalf("truncated = %v, want true", out["truncated"])
	}
	next, ok := out["nextOffset"].(int)
	if !ok || next != 1 {
		t.Fatalf("nextOffset = %v, want 1 (the line after the truncated long line)", out["nextOffset"])
	}
	page := a.renderToolText("ag", "kb_read", "doc.md", content, next, 0, maxInlineBytes)
	if page["content"] != "second\nthird" || page["truncated"] != false {
		t.Fatalf("page after long line = %v", page)
	}
}

func TestRenderToolTextWindowAtInlineBoundaryStaysInline(t *testing.T) {
	a := &App{}
	// This single-line window fits within the 1KB envelope, so neither tool
	// may trim it or push knowledge_read's root field over the cap.
	line := strings.Repeat("x", 880)
	kb := a.renderToolText("ag", "kb_read", "doc.md", line, 0, 0, maxInlineBytes)
	if kb["content"] != line || kb["truncated"] != false {
		t.Fatalf("kb_read boundary window: %v", kb)
	}
	kr := a.renderToolText("ag", "knowledge_read", "doc.md", line, 0, 0, maxInlineBytes-knowledgeReadRootReserve)
	kr["root"] = "project"
	if kr["content"] != line || kr["truncated"] != false {
		t.Fatalf("knowledge_read boundary window: %v", kr)
	}
	if raw, _ := json.Marshal(kr); len(raw) > maxInlineBytes {
		t.Fatalf("knowledge_read envelope = %d bytes, want <= %d", len(raw), maxInlineBytes)
	}
}

func TestRenderToolTextHugeSingleLineStaysFast(t *testing.T) {
	a := &App{}
	line := strings.Repeat("x", knowledgeMaxBytes) // largest writable knowledge doc
	start := time.Now()
	out := a.renderToolText("ag", "kb_read", "huge.md", line, 0, 0, maxInlineBytes)
	elapsed := time.Since(start)
	if elapsed > 3*time.Second {
		t.Fatalf("truncating a 256KB single line took %s (quadratic byte-by-byte trim?)", elapsed)
	}
	if out["truncated"] != true {
		t.Fatalf("256KB single line truncated = %v, want true", out["truncated"])
	}
	if content, _ := out["content"].(string); len(content) == 0 || len(content) > maxInlineBytes {
		t.Fatalf("content bytes = %d, want 1..%d", len(content), maxInlineBytes)
	}
}

func TestRenderToolTextOffsetBoundaries(t *testing.T) {
	a := &App{}
	render := func(content string, offset, max int) map[string]any {
		return a.renderToolText("ag", "kb_read", "doc.md", content, offset, max, maxInlineBytes)
	}

	empty := render("", 0, 0)
	if empty["content"] != "" || empty["lines"] != 0 || empty["truncated"] != false {
		t.Fatalf("empty doc = %v", empty)
	}
	past := render("a\nb\n", 99, 0)
	if past["content"] != "" || past["lines"] != 2 || past["offsetLines"] != 2 || past["truncated"] != false {
		t.Fatalf("offset past EOF = %v", past)
	}
	if _, ok := past["nextOffset"]; ok {
		t.Fatalf("offset past EOF must not return nextOffset: %v", past)
	}
	last := render("a\nb", 1, 0)
	if last["content"] != "b" || last["truncated"] != false {
		t.Fatalf("last line page = %v", last)
	}
	window := render("a\nb\nc", 0, 2)
	if window["content"] != "a\nb" || window["truncated"] != true || window["nextOffset"] != 2 {
		t.Fatalf("maxLines window = %v", window)
	}
}

func TestKnowledgeReadLongSingleLineStaysInline(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader")
	content := strings.Repeat("知", 800) // 4800 bytes, one line
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "agent", "path": "long.md", "content": content,
	}); serr != nil {
		t.Fatalf("knowledge_write: %v", serr)
	}
	out, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "long.md"})
	if serr != nil {
		t.Fatalf("knowledge_read: %v", serr)
	}
	if _, hasTmp := out["tmpDir"]; hasTmp {
		t.Fatalf("long line was rematerialized instead of staying inline: %v", out)
	}
	inline, _ := out["content"].(string)
	if inline == "" || !utf8.ValidString(inline) || !strings.HasPrefix(content, inline) {
		t.Fatalf("inline content is not a valid prefix: %v", out)
	}
	if out["truncated"] != true {
		t.Fatalf("truncated = %v, want true", out["truncated"])
	}
	if _, hasPreview := out["preview"]; hasPreview {
		t.Fatalf("should return content, not a rematerialized preview: %v", out)
	}
	if _, ok := out["nextOffset"]; ok {
		t.Fatalf("single-line doc must not claim a next line: %v", out)
	}
	if note, _ := out["note"].(string); note == "" {
		t.Fatalf("missing long-line note: %v", out)
	}
	if raw, err := json.Marshal(out); err != nil || len(raw) > maxInlineBytes {
		t.Fatalf("envelope = %d bytes err=%v, want <= %d", len(raw), err, maxInlineBytes)
	}
}
