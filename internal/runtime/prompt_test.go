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
		{ID: "team-delivery", Title: "团队交付", Description: "团队交付与协作", Content: "## 做法\n\n- 先对齐交付"},
		{ID: "review-practice", Title: "评审实践", Content: "提交前自评与证据"},
	}
	if err := syncNativeSkills(home, skills); err != nil {
		t.Fatalf("syncNativeSkills: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(home, "skills", "team-delivery", "SKILL.md"))
	if err != nil {
		t.Fatalf("read native skill: %v", err)
	}
	text := string(data)
	for _, want := range []string{"name: team-delivery", `description: "团队交付与协作"`, "先对齐交付"} {
		if !strings.Contains(text, want) {
			t.Fatalf("native skill missing %q:\n%s", want, text)
		}
	}
	// A later sync must remove skills that are no longer selected.
	if err := syncNativeSkills(home, []Skill{{ID: "review-practice", Title: "评审实践"}}); err != nil {
		t.Fatalf("resync: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "skills", "team-delivery")); !os.IsNotExist(err) {
		t.Fatalf("stale native skill dir still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "skills", "review-practice", "SKILL.md")); err != nil {
		t.Fatalf("new native skill missing: %v", err)
	}
}

func TestSyncNativeSkillsRejectsUnsafeID(t *testing.T) {
	if err := syncNativeSkills(t.TempDir(), []Skill{{ID: "../escape", Title: "x"}}); err == nil {
		t.Fatalf("unsafe skill id must be rejected")
	}
}
