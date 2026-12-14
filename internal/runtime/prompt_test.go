package runtime

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSyncNativeSkillsWritesAndCleans(t *testing.T) {
	home := t.TempDir()
	skills := []Skill{
		{ID: "boss-alignment", Title: "boss 对齐", Description: "对齐目标与判断", Content: "## 做法\n\n- 先对齐目标"},
		{ID: "git-workflow", Title: "Git 工作流", Content: "分支与提交习惯"},
	}
	if err := syncNativeSkills(home, skills); err != nil {
		t.Fatalf("syncNativeSkills: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(home, "skills", "boss-alignment", "SKILL.md"))
	if err != nil {
		t.Fatalf("read native skill: %v", err)
	}
	text := string(data)
	for _, want := range []string{"name: boss-alignment", `description: "对齐目标与判断"`, "先对齐目标"} {
		if !strings.Contains(text, want) {
			t.Fatalf("native skill missing %q:\n%s", want, text)
		}
	}
	// A later sync must remove skills that are no longer selected.
	if err := syncNativeSkills(home, []Skill{{ID: "git-workflow", Title: "Git 工作流"}}); err != nil {
		t.Fatalf("resync: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "skills", "boss-alignment")); !os.IsNotExist(err) {
		t.Fatalf("stale native skill dir still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "skills", "git-workflow", "SKILL.md")); err != nil {
		t.Fatalf("new native skill missing: %v", err)
	}
}

func TestSyncNativeSkillsRejectsUnsafeID(t *testing.T) {
	if err := syncNativeSkills(t.TempDir(), []Skill{{ID: "../escape", Title: "x"}}); err == nil {
		t.Fatalf("unsafe skill id must be rejected")
	}
}
