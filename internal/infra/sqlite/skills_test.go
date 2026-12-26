package sqlite

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

func openSkillsTestStore(t *testing.T) *Store {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "skills.db"))
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db.NewStore()
}

func skillIDsForTest(rows []shared.Skill) []string {
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.ID)
	}
	return out
}

func TestSkillsListBuiltinOrderThenCustomOrder(t *testing.T) {
	store := openSkillsTestStore(t)
	ctx := context.Background()
	rows := []shared.Skill{
		{ID: "zz-custom", Name: "zz custom", Body: "b", CreatedBy: "boss", CreatedByKind: "leader", Enabled: true, CreatedAt: "2020-01-01T00:00:00Z", UpdatedAt: "2020-01-01T00:00:00Z"},
		{ID: "aa-custom", Name: "aa custom", Body: "b", CreatedBy: "boss", CreatedByKind: "leader", Enabled: true, CreatedAt: "2020-01-01T00:00:00Z", UpdatedAt: "2020-01-01T00:00:00Z"},
		{ID: "mm-custom", Name: "mm custom", Body: "b", CreatedBy: "boss", CreatedByKind: "leader", Enabled: true, CreatedAt: "2020-06-01T00:00:00Z", UpdatedAt: "2020-06-01T00:00:00Z"},
		{ID: "ab-disabled", Name: "disabled custom", Body: "b", CreatedBy: "boss", CreatedByKind: "leader", Enabled: false, CreatedAt: "2019-01-01T00:00:00Z", UpdatedAt: "2019-01-01T00:00:00Z"},
	}
	for _, row := range rows {
		if err := store.CreateSkill(ctx, row); err != nil {
			t.Fatalf("create custom skill %s: %v", row.ID, err)
		}
	}

	// Built-ins first in agents.BuiltinSkills order, custom rows after in
	// created_at,id order even when their timestamps are older.
	got, err := store.ListSkills(ctx, "", true)
	if err != nil {
		t.Fatalf("ListSkills(include disabled): %v", err)
	}
	want := append(append([]string{}, agents.BuiltinSkills...), "ab-disabled", "aa-custom", "zz-custom", "mm-custom")
	if strings.Join(skillIDsForTest(got), ",") != strings.Join(want, ",") {
		t.Fatalf("ListSkills order = %v, want %v", skillIDsForTest(got), want)
	}

	// Enabled-only filtering excludes disabled rows without disturbing order.
	gotEnabled, err := store.ListSkills(ctx, "", false)
	if err != nil {
		t.Fatalf("ListSkills(enabled only): %v", err)
	}
	wantEnabled := append(append([]string{}, agents.BuiltinSkills...), "aa-custom", "zz-custom", "mm-custom")
	if strings.Join(skillIDsForTest(gotEnabled), ",") != strings.Join(wantEnabled, ",") {
		t.Fatalf("ListSkills enabled order = %v, want %v", skillIDsForTest(gotEnabled), wantEnabled)
	}

	// q filter keeps the same relative order: matching builtins in fixed order,
	// then matching custom rows in created_at,id order.
	if err := store.CreateSkill(ctx, shared.Skill{
		ID: "zz-frame", Name: "custom frame", Body: "b", CreatedBy: "boss", CreatedByKind: "leader",
		Enabled: true, CreatedAt: "2018-01-01T00:00:00Z", UpdatedAt: "2018-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("create q custom skill: %v", err)
	}
	gotQ, err := store.ListSkills(ctx, "-frame", true)
	if err != nil {
		t.Fatalf("ListSkills(q): %v", err)
	}
	wantQ := []string{"review-frame", "write-frame", "zz-frame"}
	if strings.Join(skillIDsForTest(gotQ), ",") != strings.Join(wantQ, ",") {
		t.Fatalf("ListSkills(q=-frame) order = %v, want %v", skillIDsForTest(gotQ), wantQ)
	}
}
