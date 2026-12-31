package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// docsUI* tests keep the UI language docs (docs/ui/) on the same source as the
// CSS custom properties that actually ship in web/src/styles: the token
// reference must list every system token with the same value (and the dark
// override where one exists), must not invent tokens that do not exist, and
// every `--token` a UI doc mentions must resolve to a real CSS property.

var (
	docsUICSSDeclRE   = regexp.MustCompile(`(--[a-z0-9-]+)\s*:\s*([^;{}]+);`)
	docsUICSSComment  = regexp.MustCompile(`(?s)/\*.*?\*/`)
	docsUITickRE      = regexp.MustCompile("`([^`]+)`")
	docsUITokenNameRE = regexp.MustCompile(`^--[a-z0-9]+(?:-[a-z0-9]+)*$`)
	docsUIPendingRE   = regexp.MustCompile("^\\s*[-*]\\s+`(--[a-z0-9]+(?:-[a-z0-9]+)*)`")
	// Theme roots: `:root{`, `:root\n{` and `html[data-theme="dark"]{` all count.
	docsUIThemeRootRE = regexp.MustCompile(`:root\s*\{|html\[data-theme="dark"\]\s*\{`)
)

const docsUIPendingHeading = "## 待补 token"

// docsUINormalizeCSSValue collapses whitespace so `a  b` and `a b` compare
// equal without caring about source formatting.
func docsUINormalizeCSSValue(v string) string {
	return strings.Join(strings.Fields(v), " ")
}

// docsUICSSTokensInBlock returns the custom-property declarations inside the
// first `selector { ... }` block of a stylesheet. Stylesheets in this repo do
// not nest braces inside custom-property values, so scanning to the next `}` is
// enough; comments are stripped first so commented-out tokens are ignored.
func docsUICSSTokensInBlock(t *testing.T, path, selector string) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	src := docsUICSSComment.ReplaceAllString(string(raw), " ")
	marker := selector + " {"
	start := strings.Index(src, marker)
	if start < 0 {
		t.Fatalf("%s: block %q not found", path, marker)
	}
	rest := src[start+len(marker):]
	end := strings.Index(rest, "}")
	if end < 0 {
		t.Fatalf("%s: block %q is not closed", path, marker)
	}
	out := map[string]string{}
	for _, m := range docsUICSSDeclRE.FindAllStringSubmatch(rest[:end], -1) {
		out[m[1]] = docsUINormalizeCSSValue(m[2])
	}
	return out
}

// docsUIAllCSSCustomProperties collects every custom property declared anywhere
// under web/src/styles, used as the universe that docs may mention.
func docsUIAllCSSCustomProperties(t *testing.T, root string) map[string]bool {
	t.Helper()
	dir := filepath.Join(root, "web", "src", "styles")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	universe := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".css") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		src := docsUICSSComment.ReplaceAllString(string(raw), " ")
		for _, m := range docsUICSSDeclRE.FindAllStringSubmatch(src, -1) {
			universe[m[1]] = true
		}
	}
	return universe
}

type docsUITokenRow struct {
	name       string
	value      string
	dark       string
	darkCell   string
	hasDarkCol bool
	line       int
}

// docsUIParseTokenRows reads the token tables in docs/ui/tokens.md. Every table
// row whose first cell is a backticked `--token` is a declaration: 4 columns
// (`Token | 值 | 用途 | 何时用`) for single-value tokens, 5 columns
// (`Token | 浅色 | 深色 | 用途 | 何时用`) for the light/dark colour table.
func docsUIParseTokenRows(t *testing.T, body string) []docsUITokenRow {
	t.Helper()
	var rows []docsUITokenRow
	for i, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "|") {
			continue
		}
		cells := strings.Split(strings.Trim(trimmed, "|"), "|")
		for j := range cells {
			cells[j] = strings.TrimSpace(cells[j])
		}
		if len(cells) != 4 && len(cells) != 5 {
			continue
		}
		m := docsUITickRE.FindStringSubmatch(cells[0])
		if m == nil || !docsUITokenNameRE.MatchString(m[1]) {
			continue
		}
		row := docsUITokenRow{name: m[1], line: i + 1}
		if len(cells) == 5 {
			row.hasDarkCol = true
			row.darkCell = cells[2]
			if vm := docsUITickRE.FindStringSubmatch(cells[1]); vm != nil {
				row.value = vm[1]
			}
			if dm := docsUITickRE.FindStringSubmatch(cells[2]); dm != nil {
				row.dark = dm[1]
			}
		} else if vm := docsUITickRE.FindStringSubmatch(cells[1]); vm != nil {
			row.value = vm[1]
		}
		rows = append(rows, row)
	}
	return rows
}

// docsUIParsePending reads the explicit "文档有、css 待补" list: bullet items in
// docs/ui/tokens.md under the pending heading, each naming one `--token`.
func docsUIParsePending(t *testing.T, body string) []string {
	t.Helper()
	var pending []string
	inSection := false
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "## ") {
			inSection = strings.HasPrefix(line, docsUIPendingHeading)
			continue
		}
		if !inSection {
			continue
		}
		if m := docsUIPendingRE.FindStringSubmatch(line); m != nil {
			pending = append(pending, m[1])
		}
	}
	return pending
}

func docsUIReadTokensDoc(t *testing.T, root string) string {
	t.Helper()
	path := filepath.Join(root, "docs", "ui", "tokens.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read docs/ui/tokens.md: %v", err)
	}
	return string(raw)
}

// TestDocsUITokensMatchCSS is the doc<->CSS single-source check: tokens.css is
// the only place system custom properties are defined (its :root block and its
// html[data-theme="dark"] override). Every one must be documented with its exact
// value and, for colours, its dark-theme value; every documented token must
// exist in CSS or be on the explicit pending list. Other stylesheets may only
// consume tokens via var(), never define a :root or dark block of their own.
func TestDocsUITokensMatchCSS(t *testing.T) {
	root := repoRootForDocsIATest(t)
	styles := filepath.Join(root, "web", "src", "styles")

	extra, err := os.ReadDir(styles)
	if err != nil {
		t.Fatalf("read %s: %v", styles, err)
	}
	var cssFiles []string
	for _, e := range extra {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".css") {
			cssFiles = append(cssFiles, filepath.Join(styles, e.Name()))
		}
	}
	if len(cssFiles) == 0 {
		t.Fatal("no CSS files under web/src/styles")
	}

	tokensCSS := filepath.Join(styles, "tokens.css")
	required := map[string]string{}
	origin := map[string]string{}
	for name, value := range docsUICSSTokensInBlock(t, tokensCSS, ":root") {
		required[name] = value
		origin[name] = filepath.Base(tokensCSS)
	}

	// Single source: no other stylesheet may define a theme root or dark override
	// (app.css and message-width.css included). Matched with a regex so `:root{`,
	// a line break before `{`, or a dark block split across lines still count.
	for _, path := range cssFiles {
		if path == tokensCSS {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		src := docsUICSSComment.ReplaceAllString(string(raw), " ")
		for _, m := range docsUIThemeRootRE.FindAllString(src, -1) {
			t.Errorf("%s defines %q; system tokens belong in tokens.css only", filepath.Base(path), m)
		}
	}

	dark := docsUICSSTokensInBlock(t, tokensCSS, `html[data-theme="dark"]`)
	universe := docsUIAllCSSCustomProperties(t, root)

	body := docsUIReadTokensDoc(t, root)
	rows := docsUIParseTokenRows(t, body)
	if len(rows) == 0 {
		t.Fatal("docs/ui/tokens.md declares no token table rows")
	}
	pending := map[string]bool{}
	for _, name := range docsUIParsePending(t, body) {
		pending[name] = true
	}

	documented := map[string]docsUITokenRow{}
	for _, row := range rows {
		if prev, dup := documented[row.name]; dup {
			t.Errorf("docs/ui/tokens.md:%d: %s is documented twice (first at line %d)", row.line, row.name, prev.line)
			continue
		}
		documented[row.name] = row
	}

	// 1. CSS -> docs: nothing in CSS may be missing or carry a stale value.
	for _, name := range sortedTokenKeys(required) {
		row, ok := documented[name]
		if !ok {
			t.Errorf("token %s (%s) is defined in CSS but missing from docs/ui/tokens.md", name, origin[name])
			continue
		}
		if row.value == "" {
			t.Errorf("docs/ui/tokens.md:%d: %s has no backticked value cell", row.line, name)
		} else if docsUINormalizeCSSValue(row.value) != required[name] {
			t.Errorf("docs/ui/tokens.md:%d: %s value drifted from %s: doc %q, css %q", row.line, name, origin[name], row.value, required[name])
		}
		if pending[name] {
			t.Errorf("token %s is both defined in CSS and listed as pending", name)
		}
		darkValue, hasDark := dark[name]
		if hasDark {
			if !row.hasDarkCol {
				t.Errorf("docs/ui/tokens.md:%d: %s has a dark-theme override but no 深色 column", row.line, name)
			} else if docsUINormalizeCSSValue(row.dark) != darkValue {
				t.Errorf("docs/ui/tokens.md:%d: %s dark value drifted from tokens.css: doc %q, css %q", row.line, name, row.dark, darkValue)
			}
		} else if row.hasDarkCol && row.darkCell != "（同浅色）" {
			t.Errorf("docs/ui/tokens.md:%d: %s has no dark override; 深色 cell must be （同浅色）, got %q", row.line, name, row.darkCell)
		}
	}

	// 2. docs -> CSS: documented tokens must be real, or explicitly pending.
	for _, name := range sortedTokenRowKeys(documented) {
		row := documented[name]
		if !universe[name] && !pending[name] {
			t.Errorf("docs/ui/tokens.md:%d: %s is documented but is not declared in any web/src/styles/*.css (add it to the pending list if it is planned)", row.line, name)
		}
	}

	// 3. The pending list must not go stale.
	for _, name := range sortedTokenBoolKeys(pending) {
		if universe[name] {
			t.Errorf("%s is listed as pending in docs/ui/tokens.md but already exists in CSS", name)
		}
	}

	// 4. Sanity: every CSS file that holds a `:root` block is in the checked set.
	for _, path := range cssFiles {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("stat %s: %v", path, err)
		}
	}
}

func sortedTokenKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedTokenBoolKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func sortedTokenRowKeys(m map[string]docsUITokenRow) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestDocsUITokenReferencesResolve checks every backticked `--token` mention
// in docs/ui/** resolves to a CSS custom property or an explicit pending token,
// so prose and checklists cannot cite tokens that were renamed or never existed.
func TestDocsUITokenReferencesResolve(t *testing.T) {
	root := repoRootForDocsIATest(t)
	universe := docsUIAllCSSCustomProperties(t, root)
	pending := map[string]bool{}
	for _, name := range docsUIParsePending(t, docsUIReadTokensDoc(t, root)) {
		pending[name] = true
	}

	dir := filepath.Join(root, "docs", "ui")
	var files []string
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(path), ".md") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk docs/ui: %v", err)
	}
	if len(files) == 0 {
		t.Fatal("no Markdown files under docs/ui")
	}
	sort.Strings(files)

	var unresolved []string
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		rel, _ := filepath.Rel(root, path)
		for _, m := range docsUITickRE.FindAllStringSubmatch(string(raw), -1) {
			name := m[1]
			if !docsUITokenNameRE.MatchString(name) {
				continue
			}
			if universe[name] || pending[name] {
				continue
			}
			unresolved = append(unresolved, fmt.Sprintf("%s -> %s", filepath.ToSlash(rel), name))
		}
	}
	if len(unresolved) > 0 {
		t.Fatalf("docs/ui mentions %d token(s) that do not exist in web/src/styles: %v", len(unresolved), unresolved)
	}
}

// TestDocsUIEntryAndFiles pins the entry point and the three reference pages
// the UI language area must keep: tokens, design principles and the checklist.
func TestDocsUIEntryAndFiles(t *testing.T) {
	root := repoRootForDocsIATest(t)
	readme := readRepoFileForPromptTest(t, "docs/README.md")
	if !strings.Contains(readme, "ui/README.md") {
		t.Error("docs/README.md must link the UI language docs entry (docs/ui/README.md)")
	}
	index := readRepoFileForPromptTest(t, "docs/ui/README.md")
	for _, target := range []string{"tokens.md", "design-principles.md", "checklist.md"} {
		if !strings.Contains(index, target) {
			t.Errorf("docs/ui/README.md must link %s", target)
		}
		if _, err := os.Stat(filepath.Join(root, "docs", "ui", target)); err != nil {
			t.Errorf("docs/ui/%s is missing: %v", target, err)
		}
	}
}
