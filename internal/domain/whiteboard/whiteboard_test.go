package whiteboard

import (
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestParseSerializeRoundTrip(t *testing.T) {
	page := shared.BoardPage{
		ID:    "main",
		Title: "登录改造",
		Blocks: []shared.BoardBlock{
			{ID: "b_one", Text: "第一块内容\n第二行"},
			{ID: "b_two", Text: "引用 ((page_two#b_x)) 跨页"},
		},
	}
	raw := Serialize(page)
	parsed, err := Parse("main", raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if parsed.Title != "登录改造" || len(parsed.Blocks) != 2 {
		t.Fatalf("parsed = %+v", parsed)
	}
	if parsed.Blocks[0].ID != "b_one" || parsed.Blocks[0].Text != "第一块内容\n第二行" {
		t.Fatalf("block0 = %+v", parsed.Blocks[0])
	}
	if parsed.Blocks[1].Index != 1 {
		t.Fatalf("index = %d", parsed.Blocks[1].Index)
	}
	reserialized := Serialize(parsed)
	if string(reserialized) != string(raw) {
		t.Fatalf("round trip mismatch:\n%s\n---\n%s", raw, reserialized)
	}
}

func TestParseEmptyAndMalformed(t *testing.T) {
	page, err := Parse("main", []byte(""))
	if err != nil || page.Title != "main" || len(page.Blocks) != 0 {
		t.Fatalf("empty page = %+v err=%v", page, err)
	}
	if _, err := Parse("bad id!", []byte("# t")); err == nil {
		t.Fatalf("invalid page id must fail")
	}
	if _, err := Parse("main", []byte("^b_1\na\n\n^b_1\nb\n")); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate block id err = %v", err)
	}
}

func TestParsePreservesMultilineBlocks(t *testing.T) {
	raw := []byte("# issue\n\n^b_frame\n# Frame\n\n## 结果\n第一段。\n\n## 范围\n第二段。\n\n^b_tail\n尾块\n")
	page, err := Parse("main", raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(page.Blocks) != 2 {
		t.Fatalf("blocks = %+v", page.Blocks)
	}
	wantFrame := "# Frame\n\n## 结果\n第一段。\n\n## 范围\n第二段。"
	if page.Blocks[0].Text != wantFrame {
		t.Fatalf("frame block text = %q, want %q", page.Blocks[0].Text, wantFrame)
	}
	if page.Blocks[1].Text != "尾块" {
		t.Fatalf("tail block text = %q", page.Blocks[1].Text)
	}
	if got := string(Serialize(page)); got != string(raw) {
		t.Fatalf("multiline round trip mismatch:\n%s\n---\n%s", raw, got)
	}
}

func TestParsePreservesInternalBlankLines(t *testing.T) {
	raw := []byte("# T\n\n^b_1\nA\n\n\nB\n\n^b_2\nC\n")
	page, err := Parse("main", raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(page.Blocks) != 2 || page.Blocks[0].Text != "A\n\n\nB" || page.Blocks[1].Text != "C" {
		t.Fatalf("blocks = %+v", page.Blocks)
	}
	if got := string(Serialize(page)); got != string(raw) {
		t.Fatalf("blank-line round trip mismatch: %q", got)
	}
}

func TestRefsIn(t *testing.T) {
	refs := RefsIn("看这里 ((page_a#b_123)) 还有 ((page_b#b_456))")
	if len(refs) != 2 || refs[0].PageID != "page_a" || refs[1].BlockID != "b_456" {
		t.Fatalf("refs = %+v", refs)
	}
	if got := RefsIn("no refs here"); len(got) != 0 {
		t.Fatalf("no refs = %+v", got)
	}
	if RenderRef("p", "b") != "((p#b))" {
		t.Fatalf("render = %s", RenderRef("p", "b"))
	}
}

func TestNewIDs(t *testing.T) {
	a, b := NewBlockID(), NewBlockID()
	if a == b || !ValidPageID(NewPageID("Hello World issue")) {
		t.Fatalf("ids = %s %s page=%s", a, b, NewPageID("Hello World issue"))
	}
	if got := NewPageID("Auth Refresh!"); got != "auth-refresh" {
		t.Fatalf("slug = %q", got)
	}
}
