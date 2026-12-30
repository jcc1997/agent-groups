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

// TestPromptV10RollupConsistentAcrossCommonGlossaryPlaybook pins that the
// fixed CommonPrompt, docs/glossary.md and the canonical Playbook all agree:
// default Rollup = task-by-task status; an acceptance Rollup for a frozen
// snapshot is a separate artifact. The old conclusion/options-first wording
// must stay gone.
func TestPromptV10RollupConsistentAcrossCommonGlossaryPlaybook(t *testing.T) {
	common := CommonPrompt()
	if !strings.Contains(common, "task-by-task status") || !strings.Contains(common, "acceptance Rollup") {
		t.Fatalf("CommonPrompt must name task-by-task status and the separate acceptance Rollup")
	}
	if strings.Contains(common, "each Rollup gives the conclusion") || strings.Contains(common, "conclusion, options and trade-off") {
		t.Fatalf("CommonPrompt still carries the old conclusion/options-first Rollup definition")
	}

	glossary := readRepoFileForPromptTest(t, "docs/glossary.md")
	playbook := readRepoFileForPromptTest(t, "docs/project/playbook.md")
	for name, text := range map[string]string{"glossary": glossary, "playbook": playbook} {
		for _, want := range []string{"task-by-task status", "验收 Rollup", "acceptance Rollup"} {
			if !strings.Contains(text, want) {
				t.Fatalf("%s missing Rollup anchor %q", name, want)
			}
		}
		if strings.Contains(text, "结论式汇报") {
			t.Fatalf("%s still carries the old conclusion-style Rollup wording", name)
		}
	}
	if !strings.Contains(glossary, "默认是任务逐项状态") {
		t.Fatalf("glossary does not define the task-by-task default Rollup")
	}
	if !strings.Contains(playbook, "日常 Rollup 默认按任务状态") {
		t.Fatalf("playbook does not define the task-by-task default Rollup")
	}
}

// TestRepoPlaybookSixSectionsAndRepoPractices pins that our own Playbook uses
// the six-section prompt-v10 structure and keeps the repository's actual
// practices (ship-change, checks, merge/release, mechanical-change review).
func TestRepoPlaybookSixSectionsAndRepoPractices(t *testing.T) {
	playbook := readRepoFileForPromptTest(t, "docs/project/playbook.md")
	last := -1
	for _, heading := range []string{"## Track\n", "## Frame\n", "## Brief\n", "## Handback\n", "## Rollup\n", "## Proposal\n"} {
		idx := strings.Index(playbook, heading)
		if idx < 0 || idx <= last {
			t.Fatalf("docs/project/playbook.md missing or out-of-order heading %q", strings.TrimSpace(heading))
		}
		last = idx
	}
	for _, want := range []string{
		"ship-change", "scripts/dev/task-new.sh", "make check", "make e2e", "make verify",
		"合并", "发布", "release.md", "机械改动", "不派复核人",
		"先问再做：发布、删除、花钱、对外发消息",
		"没做到和没验证的写在最前",
		"对着 Brief 逐条写结果，附上别人打得开的链接",
		"有变化就说：做完了什么、卡在哪、接下来做什么",
		"对着 Frame 逐条写结果和证据",
		"背景、几个方案和代价、推荐哪个",
	} {
		if !strings.Contains(playbook, want) {
			t.Fatalf("docs/project/playbook.md missing repo practice %q", want)
		}
	}
	if strings.Contains(playbook, "列出项目的工作轨道") || strings.Contains(playbook, "接任务时如何框定") {
		t.Fatalf("docs/project/playbook.md still has generic starter placeholder text")
	}
}
