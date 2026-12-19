package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readRepoFileForPromptTest(t *testing.T, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(raw)
}

// TestPromptV8RollupConsistentAcrossL0GlossaryPlaybook pins that the fixed L0
// Rollup definition, docs/glossary.md and the canonical Playbook all agree:
// default Rollup = task-by-task status; an acceptance Rollup for a frozen
// snapshot is a separate artifact. The old conclusion/options-first L0 wording
// must stay gone.
func TestPromptV8RollupConsistentAcrossL0GlossaryPlaybook(t *testing.T) {
	wf := CollaborationWorkflow()
	if !strings.Contains(wf, "task-by-task status") || !strings.Contains(wf, "acceptance Rollup") {
		t.Fatalf("fixed L0 Rollup must name task-by-task status and the separate acceptance Rollup")
	}
	if strings.Contains(wf, "each Rollup gives the conclusion") || strings.Contains(wf, "conclusion, options and trade-off") {
		t.Fatalf("fixed L0 still carries the old conclusion/options-first Rollup definition")
	}

	glossary := readRepoFileForPromptTest(t, "docs/glossary.md")
	playbook := readRepoFileForPromptTest(t, "docs/engineering/playbook.md")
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
