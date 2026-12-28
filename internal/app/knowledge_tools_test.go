package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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

func TestKnowledgeReadExplicitWindowLongLineStaysInline(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader")
	content := strings.Repeat("知", 800) // 4800 bytes, one line
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "agent", "path": "long.md", "content": content,
	}); serr != nil {
		t.Fatalf("knowledge_write: %v", serr)
	}
	// An explicit window (offsetLines/maxLines present) returns a bounded
	// inline window even when the only line is longer than the inline cap.
	out, serr := e.callTool(leaderID, "knowledge_read", map[string]any{
		"root": "agent", "path": "long.md", "offsetLines": 0, "maxLines": 1,
	})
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

func TestKnowledgeReadDefaultLongLineSpillsFullResult(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader")
	content := strings.Repeat("知", 800) // 4800 bytes, one line
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "agent", "path": "long.md", "content": content,
	}); serr != nil {
		t.Fatalf("knowledge_write: %v", serr)
	}
	// Default read (no explicit window) returns the full content so
	// limitToolResult spills the complete JSON result. This in-process test
	// environment has no Node broker, so the spill is the isolated unit-test
	// Hub-local fallback; production relays to the executing Node.
	out, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "long.md"})
	if serr != nil {
		t.Fatalf("knowledge_read default: %v", serr)
	}
	if out["truncated"] != true || out["file"] != "output.txt" {
		t.Fatalf("default long-line envelope = %v, want truncated spill", out)
	}
	tmpDir, _ := out["tmpDir"].(string)
	if !strings.HasPrefix(tmpDir, filepath.Join(e.dir, "tmp")) {
		t.Fatalf("unit-test fallback tmpDir = %q, want under %q", tmpDir, filepath.Join(e.dir, "tmp"))
	}
	if _, hasContent := out["content"]; hasContent {
		t.Fatalf("spilled envelope must not include content: %v", out)
	}
	preview, _ := out["preview"].(string)
	if preview == "" || len(preview) > maxPreviewBytes || !utf8.ValidString(preview) {
		t.Fatalf("preview = %q (len=%d), want non-empty valid UTF-8 <=%d", preview, len(preview), maxPreviewBytes)
	}
	hint, _ := out["hint"].(string)
	if !strings.Contains(hint, "output.txt") || !strings.Contains(hint, "read/bash") {
		t.Fatalf("hint should point at the readable tmp file: %q", hint)
	}
	if strings.Contains(hint, "Hub 本机") || strings.Contains(hint, "不可读") {
		t.Fatalf("hint still claims the old unreadable/Hub-local contract: %q", hint)
	}
	raw, err := os.ReadFile(filepath.Join(tmpDir, "output.txt"))
	if err != nil {
		t.Fatalf("read spilled file: %v", err)
	}
	var full map[string]any
	if err := json.Unmarshal(raw, &full); err != nil {
		t.Fatalf("decode spilled JSON: %v", err)
	}
	if full["content"] != content || full["root"] != "agent" || full["truncated"] != false {
		t.Fatalf("spilled JSON does not preserve full result: root=%v len(content)=%d", full["root"], len(content))
	}
	if int(out["bytes"].(float64)) != len(raw) {
		t.Fatalf("envelope bytes = %v, want full JSON length %d", out["bytes"], len(raw))
	}
}

// TestKBAndKnowledgeReadNodeLocalSpillAndPaging exercises both knowledge read
// tools through a node-mode app + fake Node: default large reads relay the
// complete JSON to node-local tmp, explicit windows stay inline with
// nextOffset, and small docs stay inline.
func TestKBAndKnowledgeReadNodeLocalSpillAndPaging(t *testing.T) {
	h := newRelayHarness(t, relayToolOutputCaps, nil)
	leaderID, _ := m64CreateLeader(t, h.env)
	projAny, terr := h.env.createProjectAsBoss(t, map[string]any{"name": "node-local kb"})
	if terr != nil {
		t.Fatalf("project_create: %v", terr)
	}
	projectID := projAny.(map[string]any)["id"].(string)

	var b strings.Builder
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&b, "line-%03d %s\n", i, strings.Repeat("x", 12))
	}
	content := b.String() // 120 short lines, > 1KB inline cap
	if _, terr := h.env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "big.md", "content": content,
	}); terr != nil {
		t.Fatalf("kb_write: %v", terr)
	}

	readAny, terr := h.env.callTool(leaderID, "kb_read", map[string]any{"projectId": projectID, "path": "big.md"})
	if terr != nil {
		t.Fatalf("kb_read default: %v", terr)
	}
	read := readAny.(map[string]any)
	if read["truncated"] != true || read["file"] != "output.txt" {
		t.Fatalf("kb_read default envelope = %v, want spilled full result", read)
	}
	tmpDir, _ := read["tmpDir"].(string)
	wantPrefix := filepath.Join(h.workspace, leaderID, ".agent-groups", "tmp")
	if !strings.HasPrefix(tmpDir, wantPrefix+string(filepath.Separator)) {
		t.Fatalf("kb_read tmpDir = %q, want node-local under %q", tmpDir, wantPrefix)
	}
	if strings.HasPrefix(tmpDir, filepath.Join(h.env.dir, "tmp")) {
		t.Fatalf("kb_read tmpDir leaked Hub-local fallback: %q", tmpDir)
	}
	if _, hasContent := read["content"]; hasContent {
		t.Fatalf("kb_read default spill must not include inline content: %v", read)
	}
	if preview, _ := read["preview"].(string); preview == "" || len(preview) > maxPreviewBytes || !utf8.ValidString(preview) {
		t.Fatalf("kb_read preview = %q", preview)
	}
	if hint, _ := read["hint"].(string); !strings.Contains(hint, "output.txt") || !strings.Contains(hint, "read/bash") {
		t.Fatalf("kb_read hint = %q", hint)
	}
	raw, err := os.ReadFile(filepath.Join(tmpDir, "output.txt"))
	if err != nil {
		t.Fatalf("read node-local kb output: %v", err)
	}
	if int(read["bytes"].(float64)) != len(raw) || int(read["lines"].(float64)) != 120 {
		t.Fatalf("kb_read bytes/lines = %v/%v, want %d/120 (full JSON bytes / real content lines)", read["bytes"], read["lines"], len(raw))
	}
	var full map[string]any
	if err := json.Unmarshal(raw, &full); err != nil || full["content"] != content || full["path"] != "big.md" {
		t.Fatalf("kb_read spilled JSON does not preserve full content: err=%v len=%d", err, len(content))
	}
	if int(full["lines"].(float64)) != 120 || full["truncated"] != false {
		t.Fatalf("kb_read spilled JSON metadata = lines=%v truncated=%v, want 120/false", full["lines"], full["truncated"])
	}

	// Explicit window: bounded inline content + nextOffset, no tmp spill.
	pageAny, terr := h.env.callTool(leaderID, "kb_read", map[string]any{
		"projectId": projectID, "path": "big.md", "offsetLines": 10, "maxLines": 5,
	})
	if terr != nil {
		t.Fatalf("kb_read explicit window: %v", terr)
	}
	page := pageAny.(map[string]any)
	if _, hasTmp := page["tmpDir"]; hasTmp {
		t.Fatalf("explicit kb_read window spilled: %v", page)
	}
	if page["truncated"] != true || int(page["nextOffset"].(float64)) != 15 {
		t.Fatalf("explicit kb_read window metadata = %v, want truncated nextOffset=15", page)
	}
	lines := strings.Split(page["content"].(string), "\n")
	if len(lines) != 5 || !strings.HasPrefix(lines[0], "line-010 ") {
		t.Fatalf("explicit kb_read window content = %q", page["content"])
	}
	if raw, _ := json.Marshal(page); len(raw) > maxInlineBytes {
		t.Fatalf("explicit kb_read envelope = %d bytes, want <= %d", len(raw), maxInlineBytes)
	}

	// Presence of offsetLines alone (even 0) is explicit pagination: inline
	// window + nextOffset rather than a full-content spill.
	offsetOnlyAny, terr := h.env.callTool(leaderID, "kb_read", map[string]any{
		"projectId": projectID, "path": "big.md", "offsetLines": 0,
	})
	if terr != nil {
		t.Fatalf("kb_read offsetLines-only: %v", terr)
	}
	offsetOnly := offsetOnlyAny.(map[string]any)
	if _, hasTmp := offsetOnly["tmpDir"]; hasTmp {
		t.Fatalf("offsetLines-only read must stay inline: %v", offsetOnly)
	}
	if next, ok := offsetOnly["nextOffset"].(float64); !ok || next <= 0 || next >= 120 {
		t.Fatalf("offsetLines-only nextOffset = %v, want 0<next<120", offsetOnly["nextOffset"])
	}
	if inline, _ := offsetOnly["content"].(string); inline == "" || !strings.HasPrefix(inline, "line-000 ") {
		t.Fatalf("offsetLines-only content = %q", inline)
	}

	// maxLines alone is also explicit and pages from line 0.
	maxOnlyAny, terr := h.env.callTool(leaderID, "kb_read", map[string]any{
		"projectId": projectID, "path": "big.md", "maxLines": 3,
	})
	if terr != nil {
		t.Fatalf("kb_read maxLines-only: %v", terr)
	}
	maxOnly := maxOnlyAny.(map[string]any)
	if _, hasTmp := maxOnly["tmpDir"]; hasTmp || int(maxOnly["nextOffset"].(float64)) != 3 ||
		len(strings.Split(maxOnly["content"].(string), "\n")) != 3 {
		t.Fatalf("maxLines-only page = %v, want 3 inline lines + nextOffset=3", maxOnly)
	}

	// Last page fits entirely: inline, not truncated, no nextOffset.
	lastAny, terr := h.env.callTool(leaderID, "kb_read", map[string]any{
		"projectId": projectID, "path": "big.md", "offsetLines": 115, "maxLines": 100,
	})
	if terr != nil {
		t.Fatalf("kb_read last page: %v", terr)
	}
	last := lastAny.(map[string]any)
	if _, hasTmp := last["tmpDir"]; hasTmp || last["truncated"] != false {
		t.Fatalf("last kb_read page = %v, want inline not truncated", last)
	}
	if _, hasNext := last["nextOffset"]; hasNext {
		t.Fatalf("last kb_read page must not return nextOffset: %v", last)
	}
	if got := len(strings.Split(last["content"].(string), "\n")); got != 5 {
		t.Fatalf("last kb_read page lines = %d, want 5", got)
	}

	// Small project doc default read stays inline.
	if _, terr := h.env.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "small.md", "content": "# small\ninline ok\n",
	}); terr != nil {
		t.Fatalf("kb_write small: %v", terr)
	}
	smallAny, terr := h.env.callTool(leaderID, "kb_read", map[string]any{"projectId": projectID, "path": "small.md"})
	if terr != nil {
		t.Fatalf("kb_read small: %v", terr)
	}
	small := smallAny.(map[string]any)
	if small["truncated"] != false || !strings.Contains(small["content"].(string), "inline ok") {
		t.Fatalf("small kb_read = %v, want inline", small)
	}
	if _, hasTmp := small["tmpDir"]; hasTmp {
		t.Fatalf("small kb_read must not spill: %v", small)
	}

	// knowledge_read behaves consistently: default large spills node-local,
	// explicit window is inline with nextOffset, small stays inline.
	if _, terr := h.env.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "agent", "path": "big-knowledge.md", "content": content,
	}); terr != nil {
		t.Fatalf("knowledge_write big: %v", terr)
	}
	krAny, terr := h.env.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "big-knowledge.md"})
	if terr != nil {
		t.Fatalf("knowledge_read default: %v", terr)
	}
	kr := krAny.(map[string]any)
	if kr["truncated"] != true || kr["file"] != "output.txt" {
		t.Fatalf("knowledge_read default envelope = %v", kr)
	}
	krTmp, _ := kr["tmpDir"].(string)
	if !strings.HasPrefix(krTmp, wantPrefix+string(filepath.Separator)) || strings.HasPrefix(krTmp, filepath.Join(h.env.dir, "tmp")) {
		t.Fatalf("knowledge_read tmpDir = %q, want node-local under %q", krTmp, wantPrefix)
	}
	if _, hasContent := kr["content"]; hasContent {
		t.Fatalf("knowledge_read default spill must not include content: %v", kr)
	}
	krRaw, err := os.ReadFile(filepath.Join(krTmp, "output.txt"))
	if err != nil {
		t.Fatalf("read node-local knowledge output: %v", err)
	}
	var krFull map[string]any
	if err := json.Unmarshal(krRaw, &krFull); err != nil || krFull["content"] != content || krFull["root"] != "agent" {
		t.Fatalf("knowledge_read spilled JSON does not preserve full content/root: err=%v", err)
	}

	krPageAny, terr := h.env.callTool(leaderID, "knowledge_read", map[string]any{
		"root": "agent", "path": "big-knowledge.md", "offsetLines": 10, "maxLines": 5,
	})
	if terr != nil {
		t.Fatalf("knowledge_read explicit window: %v", terr)
	}
	krPage := krPageAny.(map[string]any)
	if _, hasTmp := krPage["tmpDir"]; hasTmp || krPage["truncated"] != true ||
		int(krPage["nextOffset"].(float64)) != 15 || krPage["root"] != "agent" {
		t.Fatalf("explicit knowledge_read window = %v", krPage)
	}
	if got := strings.Split(krPage["content"].(string), "\n"); len(got) != 5 || !strings.HasPrefix(got[0], "line-010 ") {
		t.Fatalf("explicit knowledge_read content = %q", krPage["content"])
	}
	if raw, _ := json.Marshal(krPage); len(raw) > maxInlineBytes {
		t.Fatalf("explicit knowledge_read envelope = %d bytes, want <= %d", len(raw), maxInlineBytes)
	}

	if _, terr := h.env.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "agent", "path": "small-knowledge.md", "content": "# small\nknowledge inline ok\n",
	}); terr != nil {
		t.Fatalf("knowledge_write small: %v", terr)
	}
	krSmallAny, terr := h.env.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "small-knowledge.md"})
	if terr != nil {
		t.Fatalf("knowledge_read small: %v", terr)
	}
	krSmall := krSmallAny.(map[string]any)
	if krSmall["truncated"] != false || !strings.Contains(krSmall["content"].(string), "knowledge inline ok") {
		t.Fatalf("small knowledge_read = %v, want inline", krSmall)
	}
	if _, hasTmp := krSmall["tmpDir"]; hasTmp {
		t.Fatalf("small knowledge_read must not spill: %v", krSmall)
	}
}

// TestToolResultLineCapIsEffective proves the 100-line half of the D3 §2.2
// inline cap is real: `lines` is no longer the constant 1 from compact JSON.
// Content results count real content lines; generic results count the
// pretty-printed JSON lines.
func TestToolResultLineCapIsEffective(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader")
	proj, serr := e.createProjectAsBoss(t, map[string]any{"name": "line-cap"})
	if serr != nil {
		t.Fatalf("project_create: %v", serr)
	}
	projectID := proj["id"].(string)

	// 100 tiny lines (~200 bytes, well under 1KB) stay inline.
	content100 := strings.Repeat("a\n", 100)
	if _, serr := e.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "hundred.md", "content": content100,
	}); serr != nil {
		t.Fatalf("write 100 lines: %v", serr)
	}
	read100, serr := e.callTool(leaderID, "kb_read", map[string]any{"projectId": projectID, "path": "hundred.md"})
	if serr != nil {
		t.Fatalf("read 100 lines: %v", serr)
	}
	if read100["truncated"] != false || read100["content"] != content100 {
		t.Fatalf("100-line kb_read = %v, want inline full content", read100)
	}
	if int(read100["lines"].(float64)) != 100 {
		t.Fatalf("100-line read lines = %v, want 100", read100["lines"])
	}
	if _, hasTmp := read100["tmpDir"]; hasTmp {
		t.Fatalf("100-line kb_read must not spill: %v", read100)
	}

	// 101 tiny lines (~202 bytes < 1KB) exceed the 100-line cap and must spill.
	content101 := strings.Repeat("a\n", 101)
	if _, serr := e.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "over100.md", "content": content101,
	}); serr != nil {
		t.Fatalf("write 101 lines: %v", serr)
	}
	read101, serr := e.callTool(leaderID, "kb_read", map[string]any{"projectId": projectID, "path": "over100.md"})
	if serr != nil {
		t.Fatalf("read 101 lines: %v", serr)
	}
	if read101["truncated"] != true || read101["tmpDir"] == nil || read101["file"] != "output.txt" {
		t.Fatalf("101-line kb_read should spill by line cap: %v", read101)
	}
	if int(read101["lines"].(float64)) != 101 {
		t.Fatalf("101-line read lines = %v, want 101", read101["lines"])
	}
	if int(read101["bytes"].(float64)) > maxInlineBytes {
		t.Fatalf("101-line spill was not line-cap driven: bytes=%v (> %d)", read101["bytes"], maxInlineBytes)
	}
	if _, hasContent := read101["content"]; hasContent {
		t.Fatalf("101-line spilled envelope must not include content: %v", read101)
	}

	// Generic results without a `content` field use pretty-printed JSON lines:
	// 120 zeroes compact to ~240 bytes (<1KB) but pretty-print to 122 lines.
	generic := make([]int, 120)
	got := e.app.limitToolResult(context.Background(), leaderID, "room_read", generic)
	env, ok := got.(map[string]any)
	if !ok {
		t.Fatalf("120-element generic result = %T, want spill envelope", got)
	}
	if env["truncated"] != true || env["lines"] != 122 {
		t.Fatalf("generic 120-element envelope = %v, want truncated lines=122", env)
	}
	if bytes, _ := env["bytes"].(int); bytes > maxInlineBytes {
		t.Fatalf("generic 120-element spill was not line-cap driven: bytes=%v", env["bytes"])
	}
	// 90 zeroes pretty-print to 92 lines (<100) and ~180 bytes: stays inline.
	smallGeneric := make([]int, 90)
	if got := e.app.limitToolResult(context.Background(), leaderID, "room_read", smallGeneric); len(got.([]int)) != 90 {
		t.Fatalf("90-element generic result should stay inline, got %T", got)
	}

	// Direct helper sanity for the effective-line metric.
	raw101, _ := json.Marshal(map[string]any{"path": "x", "content": content101, "truncated": false})
	if n := toolResultLines(map[string]any{"content": content101}, raw101); n != 101 {
		t.Fatalf("toolResultLines(content 101 lines) = %d, want 101", n)
	}
	rawZero, _ := json.Marshal(generic)
	if n := toolResultLines(generic, rawZero); n != 122 {
		t.Fatalf("toolResultLines(120 zeroes) = %d, want 122 pretty-JSON lines", n)
	}
}

// TestKBContextTruncationIsRuneSafeAndFilesConsistent covers CODE-12:
// kb_context's maxChars budget counts runes (not bytes) and cuts only at a
// rune boundary, and the returned files list matches what is actually present
// in the returned context.
func TestKBContextTruncationIsRuneSafeAndFilesConsistent(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader")
	proj, serr := e.createProjectAsBoss(t, map[string]any{"name": "kb-context-chars"})
	if serr != nil {
		t.Fatalf("project_create: %v", serr)
	}
	projectID := proj["id"].(string)
	content := "needle " + strings.Repeat("😀", 300)
	if _, serr := e.callTool(leaderID, "kb_write", map[string]any{
		"projectId": projectID, "path": "a.md", "content": content,
	}); serr != nil {
		t.Fatalf("kb_write: %v", serr)
	}

	// The section is 316 runes (> budget 151). A byte-based cut at offset 151
	// would split a 4-byte emoji and return invalid UTF-8; rune counting must
	// return exactly 151 valid runes.
	out, serr := e.callTool(leaderID, "kb_context", map[string]any{
		"projectId": projectID, "query": "needle", "maxChars": 151,
	})
	if serr != nil {
		t.Fatalf("kb_context: %v", serr)
	}
	ctxText, _ := out["context"].(string)
	if !utf8.ValidString(ctxText) {
		t.Fatalf("kb_context truncated context is invalid UTF-8: %q", ctxText)
	}
	if got := utf8.RuneCountInString(ctxText); got != 151 {
		t.Fatalf("kb_context context runes = %d, want 151", got)
	}
	if !strings.Contains(ctxText, "## a.md") {
		t.Fatalf("kb_context context lost the included file heading: %q", ctxText)
	}
	files, _ := out["files"].([]any)
	if len(files) != 1 || files[0] != "a.md" {
		t.Fatalf("kb_context files = %v, want [a.md]", out["files"])
	}

	// Budget too small for any useful partial section: nothing is written, so
	// files must not claim a.md was included.
	tiny, serr := e.callTool(leaderID, "kb_context", map[string]any{
		"projectId": projectID, "query": "needle", "maxChars": 100,
	})
	if serr != nil {
		t.Fatalf("kb_context tiny: %v", serr)
	}
	if ctxText, _ := tiny["context"].(string); ctxText != "" {
		t.Fatalf("kb_context tiny context = %q, want empty", ctxText)
	}
	if files, _ := tiny["files"].([]any); len(files) != 0 {
		t.Fatalf("kb_context tiny files = %v, want empty (matches context)", tiny["files"])
	}
}
