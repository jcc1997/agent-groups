package agents

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

// TestPromptV10HardRulesFromEmbeddedTemplate pins the L1 hard rules as an
// embedded markdown template: PromptVersion/ComposePrompt ordering are
// unchanged and the returned text is byte-identical to the pre-extraction
// string.
func TestPromptV10HardRulesFromEmbeddedTemplate(t *testing.T) {
	if PromptVersion != "prompt-v10" {
		t.Fatalf("PromptVersion = %q, want prompt-v10", PromptVersion)
	}
	raw, err := promptFS.ReadFile("prompts/hard_rules.md")
	if err != nil {
		t.Fatalf("embedded prompts/hard_rules.md missing: %v", err)
	}
	rules := HardRules()
	if rules != strings.TrimSpace(string(raw)) {
		t.Fatalf("HardRules() does not come from prompts/hard_rules.md:\n%q\nvs\n%q", rules, strings.TrimSpace(string(raw)))
	}
	const wantSHA256 = "07c5d351aaac21b8ba90d536ea4934bac617de2f4a259d8586862d389681c1e5"
	const wantLen = 167
	sum := sha256.Sum256([]byte(rules))
	if got := hex.EncodeToString(sum[:]); got != wantSHA256 {
		t.Fatalf("HardRules sha256 = %s, want %s", got, wantSHA256)
	}
	if len(rules) != wantLen {
		t.Fatalf("HardRules length = %d bytes, want %d", len(rules), wantLen)
	}
	if !strings.Contains(rules, "room_say") || !strings.Contains(rules, "no_reply(reason)") {
		t.Fatalf("HardRules lost its safety wording: %q", rules)
	}
	// The composed prompt keeps the fixed order ending in the hard rules.
	eff := Effective{Role: shared.RoleLeader}
	if got := ComposePrompt(eff, SkillModePrompt).Text; !strings.HasSuffix(got, HardRules()) {
		t.Fatalf("composed prompt no longer ends with HardRules()")
	}
}

func readRepoFileForPromptTest(t *testing.T, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(raw)
}

// assertRepoPlaybookIsPointerPage pins that docs/project/playbook.md is only a
// short pointer page: the Hub project Playbook is the single authoritative
// source (see docs/information-architecture.md §3), so the repo page must not
// carry the full Playbook body again.
func assertRepoPlaybookIsPointerPage(t *testing.T, playbook string) {
	t.Helper()
	for _, want := range []string{"Hub 项目 Playbook", "唯一权威源"} {
		if !strings.Contains(playbook, want) {
			t.Fatalf("docs/project/playbook.md pointer page missing %q", want)
		}
	}
	for _, heading := range []string{"## Track\n", "## Frame\n", "## Brief\n", "## Handback\n", "## Rollup\n", "## Proposal\n"} {
		if strings.Contains(playbook, heading) {
			t.Fatalf("docs/project/playbook.md must be a pointer page, but still carries Playbook body heading %q", strings.TrimSpace(heading))
		}
	}
}

// TestPromptV10RollupConsistentAcrossCommonGlossaryPlaybook pins that the
// fixed CommonPrompt and docs/glossary.md agree on the Rollup vocabulary:
// default Rollup = task-by-task status; an acceptance Rollup for a frozen
// snapshot is a separate artifact. The old conclusion/options-first wording
// must stay gone. docs/project/playbook.md is now only a pointer to the Hub
// project Playbook (the single authoritative source), so it is asserted to be
// a pointer page instead of carrying the Rollup anchors itself.
func TestPromptV10RollupConsistentAcrossCommonGlossaryPlaybook(t *testing.T) {
	common := CommonPrompt()
	if !strings.Contains(common, "task-by-task status") || !strings.Contains(common, "acceptance Rollup") {
		t.Fatalf("CommonPrompt must name task-by-task status and the separate acceptance Rollup")
	}
	if strings.Contains(common, "each Rollup gives the conclusion") || strings.Contains(common, "conclusion, options and trade-off") {
		t.Fatalf("CommonPrompt still carries the old conclusion/options-first Rollup definition")
	}

	glossary := readRepoFileForPromptTest(t, "docs/glossary.md")
	for _, want := range []string{"task-by-task status", "验收 Rollup", "acceptance Rollup"} {
		if !strings.Contains(glossary, want) {
			t.Fatalf("glossary missing Rollup anchor %q", want)
		}
	}
	if strings.Contains(glossary, "结论式汇报") {
		t.Fatalf("glossary still carries the old conclusion-style Rollup wording")
	}
	if !strings.Contains(glossary, "默认是任务逐项状态") {
		t.Fatalf("glossary does not define the task-by-task default Rollup")
	}

	playbook := readRepoFileForPromptTest(t, "docs/project/playbook.md")
	assertRepoPlaybookIsPointerPage(t, playbook)
	if strings.Contains(playbook, "结论式汇报") {
		t.Fatalf("docs/project/playbook.md pointer page still carries the old conclusion-style Rollup wording")
	}
}

// TestRepoPlaybookSixSectionsAndRepoPractices pins that docs/project/playbook.md
// is a short pointer page to the Hub project Playbook (single authoritative
// source), and that the repository's actual practices still live on repository
// authoritative pages (AGENTS.md, docs/README.md, docs/engineering/*,
// docs/information-architecture.md). The six-section Playbook body and the
// Handback/Rollup wording now live in the Hub project Playbook, not here.
func TestRepoPlaybookSixSectionsAndRepoPractices(t *testing.T) {
	playbook := readRepoFileForPromptTest(t, "docs/project/playbook.md")
	assertRepoPlaybookIsPointerPage(t, playbook)
	if !strings.Contains(playbook, "information-architecture.md") {
		t.Fatalf("docs/project/playbook.md pointer page should point to docs/information-architecture.md")
	}
	if strings.Contains(playbook, "列出项目的工作轨道") || strings.Contains(playbook, "接任务时如何框定") {
		t.Fatalf("docs/project/playbook.md still has generic starter placeholder text")
	}

	var repoDocs strings.Builder
	for _, rel := range []string{
		"AGENTS.md",
		"docs/README.md",
		"docs/engineering/ci.md",
		"docs/engineering/release.md",
		"docs/information-architecture.md",
	} {
		repoDocs.WriteString(readRepoFileForPromptTest(t, rel))
		repoDocs.WriteString("\n")
	}
	corpus := repoDocs.String()
	for _, want := range []string{
		"ship-change", "scripts/dev/task-new.sh", "make check", "make e2e", "make verify",
		"合并", "发布", "release.md", "机械改动", "不派复核人",
	} {
		if !strings.Contains(corpus, want) {
			t.Fatalf("repository authoritative pages missing repo practice %q", want)
		}
	}
}
