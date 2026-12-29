package app

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/infra/autogit"
)

func newM7GitEnv(t *testing.T) *m7Env {
	t.Helper()
	return newM7EnvOpts(t, 20*time.Millisecond, func(d *Deps) {
		d.Git = autogit.New(d.DataDir, true, 15*time.Millisecond, nil)
	})
}

func m7GitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

// m7GitOutOK runs git and returns an empty string on error, so polling helpers
// retry instead of failing the test on a transient lock.
func m7GitOutOK(dir string, args ...string) string {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		return ""
	}
	return string(out)
}

// m7WaitGitState polls until cond reports the expected auto-git state. Auto-git
// commits are debounced last-trigger-wins, so a commit can absorb changes from
// a later trigger under an earlier commit message; tests assert on the
// resulting git history rather than on the commit message.
func m7WaitGitState(t *testing.T, e *m7Env, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	status, _ := exec.Command("git", "-C", e.dir, "status", "--porcelain").CombinedOutput()
	stat, _ := exec.Command("git", "-C", e.dir, "log", "--stat", "-5").CombinedOutput()
	t.Fatalf("auto-git state not reached (%s)\n--- status ---\n%s\n--- log ---\n%s", desc, status, stat)
}

func (e *m7Env) docsDir(parts ...string) string {
	return filepath.Join(append([]string{e.dir, "knowledge"}, parts...)...)
}

func TestKnowledgeDocsAgentRootLifecycleAndAutogit(t *testing.T) {
	e := newM7GitEnv(t)
	leaderID, _ := e.createLeader("Leader A")
	leaderB, _ := e.createLeader("Leader B")
	_ = leaderB

	// Write → file lives under knowledge/agents/<callerId>/ (no FTS, no DB row).
	out, serr := e.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "agent", "path": "notes/plan.md", "content": "# Plan\n\nhello knowledge doc\nline two\n",
	})
	if serr != nil {
		t.Fatalf("knowledge_write: %v", serr)
	}
	if out["path"] != "notes/plan.md" {
		t.Fatalf("knowledge_write path = %v", out["path"])
	}
	abs := e.docsDir("agents", leaderID, "notes", "plan.md")
	raw, err := os.ReadFile(abs)
	if err != nil {
		t.Fatalf("knowledge file not at expected path %s: %v", abs, err)
	}
	if string(raw) != "# Plan\n\nhello knowledge doc\nline two\n" {
		t.Fatalf("file content = %q", raw)
	}
	// Auto-git commits the knowledge/agents file (anchored /agents/ ignore).
	// Onboarding and knowledge-write triggers debounce with last-trigger-wins,
	// so the write can land under an earlier commit message; assert the file is
	// recorded in git history instead of pinning the commit message.
	planRel := "knowledge/agents/" + leaderID + "/notes/plan.md"
	m7WaitGitState(t, e, "knowledge write committed", func() bool {
		tracked := m7GitOutOK(e.dir, "ls-files")
		added := m7GitOutOK(e.dir, "log", "--diff-filter=A", "--name-only", "--format=")
		return strings.Contains(tracked, planRel) && strings.Contains(added, planRel)
	})
	files := m7GitOut(t, e.dir, "ls-files")
	if !strings.Contains(files, planRel) {
		t.Fatalf("knowledge/agents file not tracked by auto-git:\n%s", files)
	}

	// List (whole root + sub path).
	list, serr := e.callTool(leaderID, "knowledge_list", map[string]any{"root": "agent"})
	if serr != nil {
		t.Fatalf("knowledge_list: %v", serr)
	}
	filesList, _ := list["files"].([]any)
	if len(filesList) != 1 {
		t.Fatalf("knowledge_list files = %v", list["files"])
	}
	if first, _ := filesList[0].(map[string]any); first["path"] != "notes/plan.md" {
		t.Fatalf("knowledge_list entry = %v", first)
	}
	if sub, serr := e.callTool(leaderID, "knowledge_list", map[string]any{"root": "agent", "path": "notes"}); serr != nil || len(sub["files"].([]any)) != 1 {
		t.Fatalf("knowledge_list sub: out=%v err=%v", sub, serr)
	}

	// Read (inline) + append + read again.
	read, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "notes/plan.md"})
	if serr != nil {
		t.Fatalf("knowledge_read: %v", serr)
	}
	if content, _ := read["content"].(string); !strings.Contains(content, "hello knowledge doc") {
		t.Fatalf("knowledge_read content = %v", read)
	}
	if _, serr := e.callTool(leaderID, "knowledge_append", map[string]any{"root": "agent", "path": "notes/plan.md", "content": "appended line\n"}); serr != nil {
		t.Fatalf("knowledge_append: %v", serr)
	}
	raw, _ = os.ReadFile(abs)
	if !strings.HasSuffix(string(raw), "line two\nappended line\n") {
		t.Fatalf("append content = %q", raw)
	}

	// Search: case-insensitive file traversal on the agent root (no FTS table).
	search, serr := e.callTool(leaderID, "knowledge_search", map[string]any{"root": "agent", "query": "HELLO KNOWLEDGE"})
	if serr != nil {
		t.Fatalf("knowledge_search: %v", serr)
	}
	hits, _ := search["hits"].([]any)
	if len(hits) != 1 {
		t.Fatalf("knowledge_search hits = %v", search["hits"])
	}
	if hit, _ := hits[0].(map[string]any); hit["path"] != "notes/plan.md" {
		t.Fatalf("knowledge_search hit = %v", hit)
	}
	// Another agent cannot read leader A's root: root=agent maps to its own dir.
	if _, serr := e.callTool(leaderB, "knowledge_read", map[string]any{"root": "agent", "path": "notes/plan.md"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("leader B read leader A doc: want NOT_FOUND, got %v", serr)
	}
	// Traversal / absolute / backslash-smuggled .. are KNOWLEDGE_PATH_INVALID.
	for _, bad := range []string{"../" + leaderID + "/notes/plan.md", "/etc/passwd", "notes/../../x.md", "a/../b.md", "..\\x.md"} {
		_, serr := e.callTool(leaderB, "knowledge_read", map[string]any{"root": "agent", "path": bad})
		if serr == nil || serr.Code != shared.CodeKnowledgePathInvalid {
			t.Fatalf("path %q: want KNOWLEDGE_PATH_INVALID, got %v", bad, serr)
		}
		if shared.HTTPStatus(shared.CodeKnowledgePathInvalid) != 400 {
			t.Fatalf("KNOWLEDGE_PATH_INVALID status != 400")
		}
	}

	// Delete → file gone, read = NOT_FOUND; auto-git sees the delete.
	if _, serr := e.callTool(leaderID, "knowledge_delete", map[string]any{"root": "agent", "path": "notes/plan.md"}); serr != nil {
		t.Fatalf("knowledge_delete: %v", serr)
	}
	if _, err := os.Stat(abs); !os.IsNotExist(err) {
		t.Fatalf("knowledge file still exists after delete")
	}
	if _, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "notes/plan.md"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("read after delete: want NOT_FOUND, got %v", serr)
	}
	// The append and delete triggers debounce last-trigger-wins, so git add -A
	// can fold the deletion into the earlier knowledge-write commit; assert the
	// deleted path is recorded in git history rather than the commit message.
	m7WaitGitState(t, e, "knowledge delete recorded", func() bool {
		deleted := m7GitOutOK(e.dir, "log", "--diff-filter=D", "--name-only", "--format=")
		tracked := m7GitOutOK(e.dir, "ls-files")
		return strings.Contains(deleted, planRel) && !strings.Contains(tracked, planRel)
	})
	deleted := m7GitOut(t, e.dir, "log", "--diff-filter=D", "--name-only", "--format=")
	if !strings.Contains(deleted, planRel) {
		t.Fatalf("knowledge delete of %s not recorded in auto-git history:\n%s", planRel, deleted)
	}
	if tracked := m7GitOut(t, e.dir, "ls-files"); strings.Contains(tracked, planRel) {
		t.Fatalf("knowledge file %s still tracked by auto-git after delete:\n%s", planRel, tracked)
	}
	m7WaitAutoGitIdle(t, e)
}

func TestKnowledgeDocsPathSymlinkAndSizeGuards(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader A")

	// Symlink escape: a symlink inside the agent root pointing outside must not
	// be readable/writable/listed.
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.md"), []byte("outside secret"), 0o600); err != nil {
		t.Fatalf("write outside: %v", err)
	}
	agentDir := e.docsDir("agents", leaderID)
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatalf("mkdir agent dir: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(agentDir, "escape")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if _, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "escape/secret.md"}); serr == nil || serr.Code != shared.CodeKnowledgePathInvalid {
		t.Fatalf("symlink escape read: want KNOWLEDGE_PATH_INVALID, got %v", serr)
	}
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{"root": "agent", "path": "escape/pwn.md", "content": "x"}); serr == nil || serr.Code != shared.CodeKnowledgePathInvalid {
		t.Fatalf("symlink escape write: want KNOWLEDGE_PATH_INVALID, got %v", serr)
	}
	if _, err := os.Stat(filepath.Join(outside, "pwn.md")); !os.IsNotExist(err) {
		t.Fatalf("symlink escape wrote outside the root")
	}
	if lst, serr := e.callTool(leaderID, "knowledge_list", map[string]any{"root": "agent"}); serr != nil {
		t.Fatalf("list with symlink: %v", serr)
	} else if entries, _ := lst["files"].([]any); len(entries) != 0 {
		t.Fatalf("symlink target listed: %v", entries)
	}

	// Size: write >256KB rejected; append that would exceed 256KB rejected and
	// leaves the file untouched.
	over := strings.Repeat("x", 256*1024+1)
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{"root": "agent", "path": "big.md", "content": over}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("oversized write: want BAD_ARG, got %v", serr)
	}
	base := strings.Repeat("a", 200*1024)
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{"root": "agent", "path": "near.md", "content": base}); serr != nil {
		t.Fatalf("write 200KB: %v", serr)
	}
	if _, serr := e.callTool(leaderID, "knowledge_append", map[string]any{"root": "agent", "path": "near.md", "content": strings.Repeat("b", 100*1024)}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("oversized append: want BAD_ARG, got %v", serr)
	}
	raw, _ := os.ReadFile(e.docsDir("agents", leaderID, "near.md"))
	if len(raw) != len(base) {
		t.Fatalf("oversized append changed the file: %d bytes, want %d", len(raw), len(base))
	}

	// Directory paths are rejected as BAD_ARG, empty path as BAD_ARG.
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{"root": "agent", "path": "dir/a.md", "content": "a"}); serr != nil {
		t.Fatalf("write nested: %v", serr)
	}
	if _, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "dir"}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("read dir: want BAD_ARG, got %v", serr)
	}
	if _, serr := e.callTool(leaderID, "knowledge_delete", map[string]any{"root": "agent", "path": ""}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("delete empty path: want BAD_ARG, got %v", serr)
	}
}

func TestKnowledgeDocsReadDefaultSpillsAndExplicitWindowPages(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader A")
	var b strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&b, "line-%03d %s\n", i, strings.Repeat("x", 8))
	}
	content := b.String() // > 1KB inline cap
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{"root": "agent", "path": "big-read.md", "content": content}); serr != nil {
		t.Fatalf("write large: %v", serr)
	}

	// Default read (no offsetLines/maxLines): the full content is returned so
	// limitToolResult spills the complete JSON result. This in-process test
	// env has no Node broker, so the spill is the isolated unit-test
	// Hub-local fallback; node-mode/E2E tests cover the node-local relay.
	out, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "big-read.md"})
	if serr != nil {
		t.Fatalf("read large: %v", serr)
	}
	if tr, _ := out["truncated"].(bool); !tr {
		t.Fatalf("large default knowledge_read should spill/truncate: %v", out)
	}
	if out["file"] != "output.txt" {
		t.Fatalf("large default knowledge_read file = %v, want output.txt", out["file"])
	}
	tmpDir, _ := out["tmpDir"].(string)
	if !strings.HasPrefix(tmpDir, filepath.Join(e.dir, "tmp")) {
		t.Fatalf("unit-test fallback tmpDir = %q, want under %q", tmpDir, filepath.Join(e.dir, "tmp"))
	}
	if _, hasContent := out["content"]; hasContent {
		t.Fatalf("spilled knowledge_read must not include inline content: %v", out)
	}
	// Envelope lines is the effective inline-cap line count: for content
	// results it is the real content line count (also preserved in the
	// spilled JSON's "lines" field below), not the constant 1 from compact JSON.
	if got := out["lines"].(float64); got != 200 {
		t.Fatalf("envelope lines = %v, want 200 (real content lines)", got)
	}
	if _, hasNext := out["nextOffset"]; hasNext {
		t.Fatalf("default full-content spill must not claim nextOffset: %v", out)
	}
	preview, _ := out["preview"].(string)
	if preview == "" || len(preview) > maxPreviewBytes {
		t.Fatalf("preview length = %d, want 1..%d", len(preview), maxPreviewBytes)
	}
	if hint, _ := out["hint"].(string); !strings.Contains(hint, "output.txt") || !strings.Contains(hint, "read/bash") {
		t.Fatalf("hint should point at the readable tmp file: %q", hint)
	}
	raw, rerr := os.ReadFile(filepath.Join(tmpDir, "output.txt"))
	if rerr != nil {
		t.Fatalf("read spilled knowledge JSON: %v", rerr)
	}
	if int(out["bytes"].(float64)) != len(raw) {
		t.Fatalf("envelope bytes = %v, want full JSON length %d", out["bytes"], len(raw))
	}
	var full map[string]any
	if err := json.Unmarshal(raw, &full); err != nil {
		t.Fatalf("decode spilled knowledge JSON: %v", err)
	}
	if full["content"] != content || full["root"] != "agent" || full["truncated"] != false || full["lines"].(float64) != 200 {
		t.Fatalf("spilled knowledge JSON does not preserve the full read: root=%v lines=%v truncated=%v", full["root"], full["lines"], full["truncated"])
	}

	// Explicit pagination: a small window is returned inline in full even
	// though the whole file is large, with nextOffset for paging.
	page, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "big-read.md", "offsetLines": 10, "maxLines": 5})
	if serr != nil {
		t.Fatalf("read window: %v", serr)
	}
	if _, hasTmp := page["tmpDir"]; hasTmp {
		t.Fatalf("explicit knowledge_read window must stay inline: %v", page)
	}
	pageInline, _ := page["content"].(string)
	pageLines := strings.Split(pageInline, "\n")
	if len(pageLines) != 5 || !strings.HasPrefix(pageLines[0], "line-010 ") {
		t.Fatalf("window content = %q", pageInline)
	}
	if page["truncated"] != true || int(page["nextOffset"].(float64)) != 15 || page["root"] != "agent" {
		t.Fatalf("explicit window metadata = %v, want truncated nextOffset=15 root=agent", page)
	}
	if raw, _ := json.Marshal(page); len(raw) > maxInlineBytes {
		t.Fatalf("explicit knowledge_read envelope = %d bytes, want <= %d", len(raw), maxInlineBytes)
	}

	// Presence of offsetLines alone (even 0) selects explicit pagination:
	// bounded inline window + nextOffset, no spill, even for a large file.
	offsetOnly, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "big-read.md", "offsetLines": 0})
	if serr != nil {
		t.Fatalf("read offset-only: %v", serr)
	}
	if _, hasTmp := offsetOnly["tmpDir"]; hasTmp {
		t.Fatalf("offsetLines-only knowledge_read must stay inline: %v", offsetOnly)
	}
	if next, _ := offsetOnly["nextOffset"].(float64); next <= 0 || next >= 200 {
		t.Fatalf("offsetLines-only nextOffset = %v, want 0<next<200", offsetOnly["nextOffset"])
	}
	if inline, _ := offsetOnly["content"].(string); !strings.HasPrefix(inline, "line-000 ") || inline == "" {
		t.Fatalf("offsetLines-only content should start at line 0: %q", inline)
	}

	// The last page fits entirely and is not truncated.
	last, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "big-read.md", "offsetLines": 195, "maxLines": 100})
	if serr != nil {
		t.Fatalf("read last page: %v", serr)
	}
	if _, hasTmp := last["tmpDir"]; hasTmp {
		t.Fatalf("last page should stay inline: %v", last)
	}
	if tr, _ := last["truncated"].(bool); tr {
		t.Fatalf("last page should not be truncated: %v", last)
	}
	if _, hasNext := last["nextOffset"]; hasNext {
		t.Fatalf("last page must not return nextOffset: %v", last)
	}
	if got := len(strings.Split(last["content"].(string), "\n")); got != 5 {
		t.Fatalf("last page lines = %d, want 5", got)
	}

	// Small docs stay inline (no spill).
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{"root": "agent", "path": "small-read.md", "content": "# small\ninline ok\n"}); serr != nil {
		t.Fatalf("write small: %v", serr)
	}
	small, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "agent", "path": "small-read.md"})
	if serr != nil {
		t.Fatalf("read small: %v", serr)
	}
	if small["truncated"] != false || !strings.Contains(small["content"].(string), "inline ok") {
		t.Fatalf("small knowledge_read = %v, want inline full content", small)
	}
	if _, hasTmp := small["tmpDir"]; hasTmp {
		t.Fatalf("small knowledge_read must not spill: %v", small)
	}
}

func TestKnowledgeDocsBossRootPermissions(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader A")
	otherLeaderID, _ := e.createLeader("Leader B")
	niumaID, _ := e.createNiuma(leaderID, "Niuma A")
	secID, _ := e.seedCoS()

	// Niuma can never touch the boss root (list/read/search/write/append/delete).
	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{"knowledge_list", map[string]any{"root": "boss"}},
		{"knowledge_read", map[string]any{"root": "boss", "path": "prefs/tone.md"}},
		{"knowledge_search", map[string]any{"root": "boss", "query": "terse"}},
		{"knowledge_write", map[string]any{"root": "boss", "path": "x.md", "content": "x"}},
		{"knowledge_append", map[string]any{"root": "boss", "path": "x.md", "content": "x"}},
		{"knowledge_delete", map[string]any{"root": "boss", "path": "x.md"}},
	} {
		_, serr := e.callTool(niumaID, call.tool, call.args)
		if serr == nil || serr.Code != shared.CodeKnowledgeRootForbidden {
			t.Fatalf("niuma %s boss root: want KNOWLEDGE_ROOT_FORBIDDEN, got %v", call.tool, serr)
		}
	}

	// M9: a leader can write, append, read, list, search and delete the boss root.
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{"root": "boss", "path": "prefs/tone.md", "content": "boss prefers terse replies\n"}); serr != nil {
		t.Fatalf("leader write boss root: %v", serr)
	}
	abs := e.docsDir("boss", "prefs", "tone.md")
	if raw, err := os.ReadFile(abs); err != nil || !strings.Contains(string(raw), "terse") {
		t.Fatalf("boss root file missing at %s: %v %q", abs, err, raw)
	}
	if _, serr := e.callTool(leaderID, "knowledge_append", map[string]any{"root": "boss", "path": "prefs/tone.md", "content": "no fluff\n"}); serr != nil {
		t.Fatalf("leader append boss root: %v", serr)
	}
	if raw, _ := os.ReadFile(abs); !strings.Contains(string(raw), "terse") || !strings.Contains(string(raw), "no fluff") {
		t.Fatalf("leader append boss root content = %q", raw)
	}
	if out, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "boss", "path": "prefs/tone.md"}); serr != nil {
		t.Fatalf("leader read boss root: %v", serr)
	} else if c, _ := out["content"].(string); !strings.Contains(c, "terse") || !strings.Contains(c, "no fluff") {
		t.Fatalf("leader read boss content = %v", out)
	}
	if lst, serr := e.callTool(leaderID, "knowledge_list", map[string]any{"root": "boss"}); serr != nil || len(lst["files"].([]any)) != 1 {
		t.Fatalf("leader list boss root: out=%v err=%v", lst, serr)
	}
	if lst, serr := e.callTool(leaderID, "knowledge_list", map[string]any{"root": "boss", "path": "prefs"}); serr != nil || len(lst["files"].([]any)) != 1 {
		t.Fatalf("leader list boss subdir: out=%v err=%v", lst, serr)
	}
	if hit, serr := e.callTool(leaderID, "knowledge_search", map[string]any{"root": "boss", "query": "terse"}); serr != nil || len(hit["hits"].([]any)) != 1 {
		t.Fatalf("leader search boss root: out=%v err=%v", hit, serr)
	}
	if _, serr := e.callTool(leaderID, "knowledge_delete", map[string]any{"root": "boss", "path": "prefs/tone.md"}); serr != nil {
		t.Fatalf("leader delete boss root: %v", serr)
	}
	if _, err := os.Stat(abs); !os.IsNotExist(err) {
		t.Fatalf("leader-deleted boss file still exists: %v", err)
	}
	if _, serr := e.callTool(leaderID, "knowledge_read", map[string]any{"root": "boss", "path": "prefs/tone.md"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("leader read after boss delete: want NOT_FOUND, got %v", serr)
	}

	// The cos can still write, append, read/list/search and delete the boss root.
	if _, serr := e.callTool(secID, "knowledge_write", map[string]any{"root": "boss", "path": "prefs/style.md", "content": "cos notes\n"}); serr != nil {
		t.Fatalf("cos write boss root: %v", serr)
	}
	if _, serr := e.callTool(secID, "knowledge_append", map[string]any{"root": "boss", "path": "prefs/style.md", "content": "no fluff\n"}); serr != nil {
		t.Fatalf("cos append boss root: %v", serr)
	}
	secAbs := e.docsDir("boss", "prefs", "style.md")
	if raw, err := os.ReadFile(secAbs); err != nil || !strings.Contains(string(raw), "no fluff") {
		t.Fatalf("cos boss file missing at %s: %v %q", secAbs, err, raw)
	}
	if out, serr := e.callTool(secID, "knowledge_read", map[string]any{"root": "boss", "path": "prefs/style.md"}); serr != nil || !strings.Contains(out["content"].(string), "cos notes") {
		t.Fatalf("cos read boss root: out=%v err=%v", out, serr)
	}
	if lst, serr := e.callTool(secID, "knowledge_list", map[string]any{"root": "boss"}); serr != nil || len(lst["files"].([]any)) != 1 {
		t.Fatalf("cos list boss root: out=%v err=%v", lst, serr)
	}
	if hit, serr := e.callTool(secID, "knowledge_search", map[string]any{"root": "boss", "query": "cos notes"}); serr != nil || len(hit["hits"].([]any)) != 1 {
		t.Fatalf("cos search boss root: out=%v err=%v", hit, serr)
	}
	if _, serr := e.callTool(secID, "knowledge_delete", map[string]any{"root": "boss", "path": "prefs/style.md"}); serr != nil {
		t.Fatalf("cos delete boss root: %v", serr)
	}
	if _, err := os.Stat(secAbs); !os.IsNotExist(err) {
		t.Fatalf("cos-deleted boss file still exists: %v", err)
	}

	// root=agent stays confined to the caller's own directory: a leader cannot
	// write another leader's agent root via traversal or a plain relative path.
	otherAbs := e.docsDir("agents", otherLeaderID, "hijack.md")
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{"root": "agent", "path": "../" + otherLeaderID + "/hijack.md", "content": "x"}); serr == nil || serr.Code != shared.CodeKnowledgePathInvalid {
		t.Fatalf("leader cross-agent write: want KNOWLEDGE_PATH_INVALID, got %v", serr)
	}
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{"root": "agent", "path": "hijack.md", "content": "own only"}); serr != nil {
		t.Fatalf("leader own agent write: %v", serr)
	}
	if _, err := os.Stat(otherAbs); !os.IsNotExist(err) {
		t.Fatalf("leader wrote into another agent root: %v", err)
	}
	if _, serr := e.callTool(otherLeaderID, "knowledge_read", map[string]any{"root": "agent", "path": "hijack.md"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("other leader read hijacked agent doc: want NOT_FOUND, got %v", serr)
	}

	// Niuma can still use its own agent root.
	if _, serr := e.callTool(niumaID, "knowledge_write", map[string]any{"root": "agent", "path": "scratch.md", "content": "my notes"}); serr != nil {
		t.Fatalf("niuma agent root write: %v", serr)
	}
	if out, serr := e.callTool(niumaID, "knowledge_read", map[string]any{"root": "agent", "path": "scratch.md"}); serr != nil || !strings.Contains(out["content"].(string), "my notes") {
		t.Fatalf("niuma agent root read: out=%v err=%v", out, serr)
	}
}

func TestKnowledgeDocsProjectRootSharesKBTruth(t *testing.T) {
	e := newM7Env(t)
	leaderID, _ := e.createLeader("Leader A")
	niumaID, _ := e.createNiuma(leaderID, "Niuma A")
	secID, _ := e.seedCoS()

	now := nowString()
	proj := shared.Project{ID: "proj-docs", Name: "Docs", Status: shared.ProjectActive, CreatedAt: now, UpdatedAt: now}
	if err := e.store.CreateProject(e.ctx, proj); err != nil {
		t.Fatalf("create project: %v", err)
	}

	// Niuma cannot write project knowledge (read/list/search are allowed).
	if _, serr := e.callTool(niumaID, "knowledge_write", map[string]any{"root": "project", "projectId": proj.ID, "path": "a.md", "content": "x"}); serr == nil || serr.Code != shared.CodeKnowledgeRootForbidden {
		t.Fatalf("niuma project write: want KNOWLEDGE_ROOT_FORBIDDEN, got %v", serr)
	}
	// Missing projectId is BAD_ARG; unknown project is NOT_FOUND.
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{"root": "project", "path": "a.md", "content": "x"}); serr == nil || serr.Code != shared.CodeBadArg {
		t.Fatalf("project root without projectId: want BAD_ARG, got %v", serr)
	}
	if _, serr := e.callTool(leaderID, "knowledge_list", map[string]any{"root": "project", "projectId": "proj-missing"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("unknown project: want NOT_FOUND, got %v", serr)
	}

	// Leader writes through knowledge_write → same truth file as kb_*.
	if _, serr := e.callTool(leaderID, "knowledge_write", map[string]any{
		"root": "project", "projectId": proj.ID, "path": "design/api.md", "content": "# API\n\n订单接口设计文档\n",
	}); serr != nil {
		t.Fatalf("leader project knowledge_write: %v", serr)
	}
	abs := filepath.Join(e.dir, "projects", proj.ID, "knowledge", "design", "api.md")
	if raw, err := os.ReadFile(abs); err != nil || !strings.Contains(string(raw), "订单接口设计文档") {
		t.Fatalf("project knowledge file missing at %s: %v", abs, err)
	}
	// kb_read sees the same content (single truth, no second copy).
	kb, serr := e.callTool(leaderID, "kb_read", map[string]any{"projectId": proj.ID, "path": "design/api.md"})
	if serr != nil {
		t.Fatalf("kb_read project doc: %v", serr)
	}
	if c, _ := kb["content"].(string); !strings.Contains(c, "订单接口设计文档") {
		t.Fatalf("kb_read content = %v", kb)
	}
	// knowledge_list lists the project knowledge files.
	if lst, serr := e.callTool(leaderID, "knowledge_list", map[string]any{"root": "project", "projectId": proj.ID}); serr != nil || len(lst["files"].([]any)) != 1 {
		t.Fatalf("project knowledge_list: out=%v err=%v", lst, serr)
	}
	// knowledge_search root=project uses the kb FTS index (same hit as kb_search).
	if hit, serr := e.callTool(leaderID, "knowledge_search", map[string]any{"root": "project", "projectId": proj.ID, "query": "订单接口设计"}); serr != nil {
		t.Fatalf("project knowledge_search: %v", serr)
	} else if hits, _ := hit["hits"].([]any); len(hits) != 1 {
		t.Fatalf("project knowledge_search hits = %v", hit["hits"])
	}
	// Niuma can read/list/search project knowledge (kb read permission).
	if out, serr := e.callTool(niumaID, "knowledge_read", map[string]any{"root": "project", "projectId": proj.ID, "path": "design/api.md"}); serr != nil || !strings.Contains(out["content"].(string), "订单接口设计文档") {
		t.Fatalf("niuma project knowledge_read: out=%v err=%v", out, serr)
	}

	// CoS has boss-level project knowledge access: kb_write + knowledge_append.
	if _, serr := e.callTool(secID, "kb_write", map[string]any{"projectId": proj.ID, "path": "design/api.md", "content": "# API\n\n订单接口设计文档 v2\n", "mode": "overwrite"}); serr != nil {
		t.Fatalf("cos kb_write: %v", serr)
	}
	if _, serr := e.callTool(secID, "knowledge_append", map[string]any{"root": "project", "projectId": proj.ID, "path": "design/api.md", "content": "补充：幂等约定\n"}); serr != nil {
		t.Fatalf("cos project knowledge_append: %v", serr)
	}
	raw, _ := os.ReadFile(abs)
	if !strings.Contains(string(raw), "v2") || !strings.Contains(string(raw), "幂等约定") {
		t.Fatalf("cos edits not in shared truth: %q", raw)
	}
	// Delete via knowledge_delete removes the file from disk and the kb FTS index.
	if _, serr := e.callTool(secID, "knowledge_delete", map[string]any{"root": "project", "projectId": proj.ID, "path": "design/api.md"}); serr != nil {
		t.Fatalf("cos project knowledge_delete: %v", serr)
	}
	if _, err := os.Stat(abs); !os.IsNotExist(err) {
		t.Fatalf("project knowledge file still exists after delete")
	}
	if _, serr := e.callTool(leaderID, "kb_read", map[string]any{"projectId": proj.ID, "path": "design/api.md"}); serr == nil || serr.Code != shared.CodeNotFound {
		t.Fatalf("kb_read after knowledge_delete: want NOT_FOUND, got %v", serr)
	}
	if hit, serr := e.callTool(leaderID, "kb_search", map[string]any{"projectId": proj.ID, "query": "订单接口设计"}); serr != nil || len(hit["hits"].([]any)) != 0 {
		t.Fatalf("kb_search after delete: out=%v err=%v", hit, serr)
	}
	// Niuma kb_write remains forbidden (only leader/cos may write project knowledge).
	if _, serr := e.callTool(niumaID, "kb_write", map[string]any{"projectId": proj.ID, "path": "x.md", "content": "x"}); serr == nil || serr.Code != shared.CodeToolForbidden {
		t.Fatalf("niuma kb_write: want TOOL_FORBIDDEN, got %v", serr)
	}
}

// m7WaitAutoGitIdle waits until auto-git has no pending debounced commit, so
// t.TempDir cleanup cannot race an in-flight git process.
func m7WaitAutoGitIdle(t *testing.T, e *m7Env) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(80 * time.Millisecond) // > debounce window
		out, err := exec.Command("git", "-C", e.dir, "status", "--porcelain").CombinedOutput()
		if err != nil {
			return
		}
		if strings.TrimSpace(string(out)) == "" {
			return
		}
	}
}
