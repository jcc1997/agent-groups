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

func TestSkillsPlatformOverrideMarkerPersists(t *testing.T) {
	store := openSkillsTestStore(t)
	ctx := context.Background()
	sk, found, err := store.GetSkill(ctx, "chat-requirements")
	if err != nil || !found {
		t.Fatalf("seeded chat-requirements missing: found=%v err=%v", found, err)
	}
	if sk.PlatformOverridden {
		t.Fatalf("seeded builtin starts overridden: %+v", sk)
	}
	if err := store.UpdateSkill(ctx, sk.ID, "新名字", "新描述", "# 新\n", sk.DefaultSelected, sk.Enabled, true, "2026-01-01T00:00:00Z"); err != nil {
		t.Fatalf("UpdateSkill with override marker: %v", err)
	}
	got, _, err := store.GetSkill(ctx, "chat-requirements")
	if err != nil || !got.PlatformOverridden || got.Name != "新名字" || got.Body != "# 新\n" {
		t.Fatalf("GetSkill after override = %+v err=%v", got, err)
	}
	// Non-platform rows keep the marker value passed on create.
	if err := store.CreateSkill(ctx, shared.Skill{
		ID: "custom-marker", Name: "c", Body: "b", CreatedBy: "x", CreatedByKind: "cos",
		Enabled: true, PlatformOverridden: true, CreatedAt: "2020-01-01T00:00:00Z", UpdatedAt: "2020-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("CreateSkill with override marker: %v", err)
	}
	custom, found, err := store.GetSkill(ctx, "custom-marker")
	if err != nil || !found || !custom.PlatformOverridden {
		t.Fatalf("custom marker = %+v found=%v err=%v", custom, found, err)
	}
	// Embedded canonical defaults are independent of the stored override.
	name, desc, body, ok := PlatformSkillDefaults("chat-requirements")
	if !ok || name == "" || desc == "" || body == "" {
		t.Fatalf("PlatformSkillDefaults(chat-requirements) = %q/%q/%d bytes ok=%v", name, desc, len(body), ok)
	}
	if _, _, _, ok := PlatformSkillDefaults("custom-marker"); ok {
		t.Fatalf("PlatformSkillDefaults(custom-marker) ok=true, want false")
	}
}

// TestSeededPlatformSkillsComeFromEmbeddedMetadata pins seed + PlatformSkillDefaults
// to the agents single source (skills/*.md frontmatter + body): deleting the old
// sqlite name/description maps must not change any seeded value.
func TestSeededPlatformSkillsComeFromEmbeddedMetadata(t *testing.T) {
	store := openSkillsTestStore(t)
	ctx := context.Background()
	manifest := agents.BuiltinSkillManifest()
	if len(manifest) == 0 {
		t.Fatalf("empty agents.BuiltinSkillManifest()")
	}
	leaderDefault := map[string]bool{}
	for _, id := range agents.DefaultLeaderSkillIDs {
		leaderDefault[id] = true
	}
	for _, meta := range manifest {
		row, found, err := store.GetSkill(ctx, meta.ID)
		if err != nil || !found {
			t.Fatalf("seeded skill %s missing: found=%v err=%v", meta.ID, found, err)
		}
		_, body := agents.SkillContent(meta.ID)
		if row.Name != meta.Title || row.Description != meta.Description || row.Body != body {
			t.Fatalf("seeded %s = name %q / desc %q / body %d bytes; want frontmatter %q / %q / body %d bytes",
				meta.ID, row.Name, row.Description, len(row.Body), meta.Title, meta.Description, len(body))
		}
		if row.DefaultSelected != leaderDefault[meta.ID] {
			t.Fatalf("seeded %s defaultSelected = %v, want %v", meta.ID, row.DefaultSelected, leaderDefault[meta.ID])
		}
		name, desc, defBody, ok := PlatformSkillDefaults(meta.ID)
		if !ok || name != meta.Title || desc != meta.Description || defBody != body {
			t.Fatalf("PlatformSkillDefaults(%s) = (%q,%q,%d bytes,ok=%v), want frontmatter+body", meta.ID, name, desc, len(defBody), ok)
		}
	}
}

func TestSkillsPlatformOverrideColumnMigratesExistingV100DB(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	old, err := openWithMigrations(path, nil)
	if err != nil {
		t.Fatalf("create v100 DB: %v", err)
	}
	if _, err := old.Exec(`UPDATE skills SET body = 'old-body' WHERE id = 'chat-requirements'`); err != nil {
		t.Fatalf("update v100 row: %v", err)
	}
	_ = old.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open v100 DB with v102 migration: %v", err)
	}
	defer func() { _ = db.Close() }()
	var marker int
	if err := db.QueryRow(`SELECT platform_overridden FROM skills WHERE id = 'chat-requirements'`).Scan(&marker); err != nil {
		t.Fatalf("platform_overridden column missing after migration: %v", err)
	}
	if marker != 0 {
		t.Fatalf("migrated platform_overridden = %d, want 0", marker)
	}
	// Existing row content survives the migration.
	var body string
	if err := db.QueryRow(`SELECT body FROM skills WHERE id = 'chat-requirements'`).Scan(&body); err != nil || body != "old-body" {
		t.Fatalf("existing row body = %q err=%v, want old-body", body, err)
	}
}
