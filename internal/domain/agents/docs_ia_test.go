package agents

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// docsIA_* tests pin the drift checklist in docs/information-architecture.md
// §5.3 so that the repository docs cannot silently drift from the Hub/repo
// split: repo-relative links stay valid, docs/README.md lists the real project
// skills, migrated docs stay pointers/indexes, and the Playbook stays a pointer
// page to the Hub authoritative source.

// repoRootForDocsIATest returns the repository root relative to this package
// directory (internal/domain/agents).
func repoRootForDocsIATest(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	return root
}

// docsIAMarkdownFiles walks the repository and returns repo-relative slash
// paths of every Markdown file, skipping generated/vendored/scratch dirs.
func docsIAMarkdownFiles(t *testing.T, root string) []string {
	t.Helper()
	skipDirs := map[string]bool{
		".git":         true,
		".worktrees":   true,
		".dev":         true,
		"node_modules": true,
		"data":         true,
		"dist":         true,
		"bin":          true,
	}

	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && skipDirs[d.Name()] {
				return fs.SkipDir
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(path), ".md") {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo %s: %v", root, err)
	}
	sort.Strings(files)
	return files
}

var (
	docsIAFenceLineRE  = regexp.MustCompile("^\\s*(```|~~~)")
	docsIAInlineCodeRE = regexp.MustCompile("`[^`]*`")
	docsIALinkRE       = regexp.MustCompile(`!?\[[^\]]*\]\(([^)]*)\)`)
	docsIASkillNameRE  = regexp.MustCompile(`\.agents/skills/([A-Za-z0-9][A-Za-z0-9._-]*)`)
)

// docsIAMarkdownOutsideCode strips fenced code blocks and inline code so that
// pseudo-links shown in code examples are never treated as real links.
func docsIAMarkdownOutsideCode(src string) string {
	var b strings.Builder
	inFence := false
	for _, line := range strings.Split(src, "\n") {
		if docsIAFenceLineRE.MatchString(line) {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return docsIAInlineCodeRE.ReplaceAllString(b.String(), "")
}

// docsIANormalizeLinkTarget reduces a raw Markdown link destination to the
// repository-relative path portion: drops <angle brackets>, an optional
// title, and any #fragment.
func docsIANormalizeLinkTarget(raw string) string {
	target := strings.TrimSpace(raw)
	if target == "" {
		return ""
	}
	if strings.HasPrefix(target, "<") {
		if end := strings.Index(target, ">"); end > 0 {
			target = target[1:end]
		}
	}
	if i := strings.IndexAny(target, " \t"); i >= 0 {
		target = target[:i]
	}
	if i := strings.Index(target, "#"); i >= 0 {
		target = target[:i]
	}
	return strings.TrimSpace(target)
}

// docsIASkipLinkTarget reports destinations that are never repository files:
// external URLs, mailto:, in-page anchors and Hub runtime paths.
func docsIASkipLinkTarget(target string) bool {
	if target == "" {
		return true
	}
	if strings.HasPrefix(target, "#") {
		return true
	}
	lower := strings.ToLower(target)
	for _, prefix := range []string{"http://", "https://", "mailto:", "tel:"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return strings.HasPrefix(target, "/projects/")
}

// docsIAKnownLinkExt reports extensions that plausibly name a real repository
// file. Used to distinguish a broken file link from an extensionless/pseudo
// link shown in prose (for example `cmd.to`).
func docsIAKnownLinkExt(target string) bool {
	switch strings.ToLower(filepath.Ext(target)) {
	case ".md", ".markdown", ".json", ".jsonl", ".yml", ".yaml", ".toml",
		".go", ".ts", ".tsx", ".js", ".mjs", ".cjs", ".sh", ".sql", ".proto",
		".txt", ".html", ".css", ".svg", ".png", ".jpg", ".jpeg", ".gif",
		".webp", ".pdf", ".mod", ".sum", ".lock", ".env":
		return true
	}
	return false
}

// TestDocsIARepoRelativeLinksNotBroken pins §5.3 (1): every repo-relative
// Markdown link resolves to an existing file or directory.
func TestDocsIARepoRelativeLinksNotBroken(t *testing.T) {
	root := repoRootForDocsIATest(t)
	files := docsIAMarkdownFiles(t, root)
	if len(files) == 0 {
		t.Fatal("no Markdown files found under repo root")
	}

	var broken []string
	for _, rel := range files {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		body := docsIAMarkdownOutsideCode(string(raw))
		for _, m := range docsIALinkRE.FindAllStringSubmatch(body, -1) {
			target := docsIANormalizeLinkTarget(m[1])
			if docsIASkipLinkTarget(target) {
				continue
			}

			var resolved string
			if strings.HasPrefix(target, "/") {
				resolved = filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(target, "/")))
			} else {
				resolved = filepath.Join(root, filepath.Dir(filepath.FromSlash(rel)), filepath.FromSlash(target))
			}
			if _, err := os.Stat(resolved); err == nil {
				continue
			}
			// Links with no directory separator and no known file extension
			// (e.g. `cmd.to` from a code snippet) are not repository paths.
			if !strings.Contains(target, "/") && !docsIAKnownLinkExt(target) {
				continue
			}
			broken = append(broken, fmt.Sprintf("%s -> %s", rel, target))
		}
	}

	if len(broken) > 0 {
		t.Fatalf("found %d broken repo-relative Markdown link(s):\n%s", len(broken), strings.Join(broken, "\n"))
	}
}

// docsIAMarkdownSection returns the lines of the first level-2 section whose
// heading starts with headingPrefix.
func docsIAMarkdownSection(src, headingPrefix string) string {
	var b strings.Builder
	inSection := false
	for _, line := range strings.Split(src, "\n") {
		if strings.HasPrefix(line, "## ") {
			if inSection {
				break
			}
			if strings.HasPrefix(line, headingPrefix) {
				inSection = true
			}
		}
		if inSection {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// TestDocsIASKillListMatchesAgentsSkills pins §5.3 (2): docs/README.md lists
// exactly the project skills that exist under .agents/skills/.
func TestDocsIASKillListMatchesAgentsSkills(t *testing.T) {
	root := repoRootForDocsIATest(t)
	readme := readRepoFileForPromptTest(t, "docs/README.md")

	section := docsIAMarkdownSection(readme, "## 项目 skill")
	if section == "" {
		t.Fatal("docs/README.md is missing the `## 项目 skill` section")
	}

	listed := map[string]bool{}
	for _, m := range docsIASkillNameRE.FindAllStringSubmatch(section, -1) {
		listed[m[1]] = true
	}
	if len(listed) == 0 {
		t.Fatal("docs/README.md `## 项目 skill` section lists no .agents/skills/<name> links")
	}

	entries, err := os.ReadDir(filepath.Join(root, ".agents", "skills"))
	if err != nil {
		t.Fatalf("read .agents/skills: %v", err)
	}
	actual := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() {
			actual[e.Name()] = true
		}
	}

	var missing, extra []string
	for name := range actual {
		if !listed[name] {
			missing = append(missing, name)
		}
	}
	for name := range listed {
		if !actual[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("docs/README.md project skill list drifted from .agents/skills: not listed in README = %v; listed but missing on disk = %v", missing, extra)
	}
	if len(actual) != 8 {
		t.Fatalf(".agents/skills should contain the 8 project skills, found %d: %v", len(actual), sortedKeys(actual))
	}
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// docsIAMarkdownFilesUnder returns repo-relative slash paths of Markdown files
// below dir.
func docsIAMarkdownFilesUnder(t *testing.T, root, dir string) []string {
	t.Helper()
	var files []string
	base := filepath.Join(root, filepath.FromSlash(dir))
	err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(path), ".md") {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	sort.Strings(files)
	return files
}

// TestDocsIAMigratedDocsArePointersOrIndexes pins §5.3 (3): docs that moved to
// the Hub knowledge base remain only as short pointers or indexes in the repo.
func TestDocsIAMigratedDocsArePointersOrIndexes(t *testing.T) {
	root := repoRootForDocsIATest(t)

	// Only the README indexes may remain under static-reviews and trials.
	for _, dir := range []string{"docs/project/static-reviews", "docs/project/trials"} {
		want := dir + "/README.md"
		got := docsIAMarkdownFilesUnder(t, root, dir)
		if len(got) != 1 || got[0] != want {
			t.Fatalf("%s must contain only README.md after migration, found %v", dir, got)
		}
	}

	// #84 T3: these four pointer pages were deleted together with their
	// (expired) Hub pages; the repo must not keep pointing at them.
	for _, rel := range []string{
		"docs/concepts.md",
		"docs/project/strategy.md",
		"docs/project/agent-as-user.md",
		"docs/project/prd.md",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil {
			t.Errorf("%s must be deleted after the Hub page expired (#84 T3)", rel)
		}
	}

	// FOUNDERS-LETTER.md is still a pointer page to the Hub knowledge base.
	const foundersLetter = "FOUNDERS-LETTER.md"
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(foundersLetter)))
	if err != nil {
		t.Fatalf("stat %s: %v", foundersLetter, err)
	}
	if info.Size() >= 1500 {
		t.Errorf("%s must stay a short pointer page (< 1500 bytes), got %d bytes", foundersLetter, info.Size())
	}
	if body := readRepoFileForPromptTest(t, foundersLetter); !strings.Contains(body, "Hub 项目知识库") {
		t.Errorf("%s pointer page must point at the Hub knowledge base (missing %q)", foundersLetter, "Hub 项目知识库")
	}

	// Playbook stays a pointer page to the Hub authoritative source.
	playbook := readRepoFileForPromptTest(t, "docs/project/playbook.md")
	if !strings.Contains(playbook, "Hub 项目 Playbook") {
		t.Error("docs/project/playbook.md pointer page must name the Hub 项目 Playbook")
	}
	for _, heading := range []string{"## Track", "## Frame", "## Brief", "## Handback", "## Rollup", "## Proposal"} {
		for _, line := range strings.Split(playbook, "\n") {
			if strings.TrimSpace(line) == heading {
				t.Errorf("docs/project/playbook.md must be a pointer page, but carries Playbook body heading %q", heading)
			}
		}
	}

	// Trials evidence stays in the repo (blocked from kb_write): 14 JSON files.
	evidenceDir := filepath.Join(root, "docs", "project", "trials", "evidence")
	jsonCount := 0
	err = filepath.WalkDir(evidenceDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(path), ".json") {
			jsonCount++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", evidenceDir, err)
	}
	if jsonCount != 14 {
		t.Errorf("docs/project/trials/evidence should keep the 14 trial evidence JSON files, found %d", jsonCount)
	}
}
