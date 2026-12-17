package sqlite

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"agent-groups/internal/domain/shared"
)

// M9 (schema v9) persona_templates CRUD tests. Seeds are covered in
// migrations_test.go; these tests exercise the store contract directly.

func ptNewStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db.NewStore(), context.Background()
}

func ptAssertSorted(t *testing.T, rows []shared.PersonaTemplate) {
	t.Helper()
	for i := 1; i < len(rows); i++ {
		prev, cur := rows[i-1], rows[i]
		if prev.SortOrder > cur.SortOrder || (prev.SortOrder == cur.SortOrder && prev.ID > cur.ID) {
			t.Fatalf("persona templates not ordered by sort_order,id: %q(%d) before %q(%d)", prev.ID, prev.SortOrder, cur.ID, cur.SortOrder)
		}
	}
}

func ptIDs(rows []shared.PersonaTemplate) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.ID
	}
	return out
}

func TestPersonaTemplateCRUD(t *testing.T) {
	s, ctx := ptNewStore(t)
	now := "2026-12-17T00:00:00Z"

	// Fresh DB starts with the 5 builtin platform seeds.
	seedRows, err := s.ListPersonaTemplates(ctx, "", false)
	if err != nil {
		t.Fatalf("list seeds: %v", err)
	}
	if len(seedRows) != 5 {
		t.Fatalf("seeded persona templates = %d (%v), want 5", len(seedRows), ptIDs(seedRows))
	}
	for _, row := range seedRows {
		if !row.Builtin || !row.Enabled || row.CreatedBy != "platform" || row.CreatedByKind != "platform" {
			t.Fatalf("seed %q = builtin:%v enabled:%v by:%q/%q", row.ID, row.Builtin, row.Enabled, row.CreatedBy, row.CreatedByKind)
		}
	}
	seedLeaders, err := s.ListPersonaTemplates(ctx, "leader", false)
	if err != nil || len(seedLeaders) != 3 {
		t.Fatalf("seeded leader templates = %d err=%v, want 3", len(seedLeaders), err)
	}
	ptAssertSorted(t, seedRows)

	// Create: full field round-trip, builtin=false custom row.
	customA := shared.PersonaTemplate{
		ID: "custom-leader-a", Name: "Custom A", Description: "desc A", Body: "BODY A",
		Role: "leader", Builtin: false, Enabled: true, SortOrder: 5,
		CreatedBy: "boss", CreatedByKind: "boss", CreatedAt: now, UpdatedAt: now,
	}
	if err := s.CreatePersonaTemplate(ctx, customA); err != nil {
		t.Fatalf("CreatePersonaTemplate custom-leader-a: %v", err)
	}
	got, ok, err := s.GetPersonaTemplate(ctx, "custom-leader-a")
	if err != nil || !ok {
		t.Fatalf("GetPersonaTemplate custom-leader-a = ok:%v err=%v", ok, err)
	}
	if !reflect.DeepEqual(got, customA) {
		t.Fatalf("created template round-trip mismatch:\n got: %+v\nwant: %+v", got, customA)
	}

	// Duplicate primary key is a UNIQUE violation.
	if err := s.CreatePersonaTemplate(ctx, customA); err == nil || !IsUniqueViolation(err) {
		t.Fatalf("duplicate create should violate UNIQUE, err=%v", err)
	}

	// Get a missing id is (zero, false, nil).
	if zero, found, err := s.GetPersonaTemplate(ctx, "no-such-template"); err != nil || found || !reflect.DeepEqual(zero, shared.PersonaTemplate{}) {
		t.Fatalf("GetPersonaTemplate(missing) = %+v found:%v err=%v", zero, found, err)
	}

	customDisabled := shared.PersonaTemplate{
		ID: "custom-leader-disabled", Name: "Custom Disabled", Body: "BODY DISABLED",
		Role: "leader", Enabled: false, SortOrder: 50,
		CreatedBy: "boss", CreatedByKind: "boss", CreatedAt: now, UpdatedAt: now,
	}
	customSecretary := shared.PersonaTemplate{
		ID: "custom-secretary", Name: "Custom Secretary", Body: "BODY SECRETARY",
		Role: "secretary", Enabled: true, SortOrder: 25,
		CreatedBy: "boss", CreatedByKind: "boss", CreatedAt: now, UpdatedAt: now,
	}
	for _, tmpl := range []shared.PersonaTemplate{customDisabled, customSecretary} {
		if err := s.CreatePersonaTemplate(ctx, tmpl); err != nil {
			t.Fatalf("CreatePersonaTemplate %s: %v", tmpl.ID, err)
		}
	}

	// List role / includeDisabled / ordering.
	allIncl, err := s.ListPersonaTemplates(ctx, "", true)
	if err != nil || len(allIncl) != 8 {
		t.Fatalf("list all includeDisabled = %d err=%v, want 8", len(allIncl), err)
	}
	ptAssertSorted(t, allIncl)
	if allIncl[0].ID != "custom-leader-a" {
		t.Fatalf("sort_order=5 custom template should sort first, got %q", allIncl[0].ID)
	}
	leaderAll, err := s.ListPersonaTemplates(ctx, "leader", true)
	if err != nil || len(leaderAll) != 5 {
		t.Fatalf("leader includeDisabled = %d err=%v, want 3 builtin + 2 custom", len(leaderAll), err)
	}
	leaderEnabled, err := s.ListPersonaTemplates(ctx, "leader", false)
	if err != nil || len(leaderEnabled) != 4 {
		t.Fatalf("leader enabled = %d err=%v, want 3 builtin + 1 custom", len(leaderEnabled), err)
	}
	for _, row := range leaderEnabled {
		if row.Role != "leader" || !row.Enabled {
			t.Fatalf("leader enabled list includes wrong row: %+v", row)
		}
		if row.ID == "custom-leader-disabled" {
			t.Fatalf("disabled template leaked into enabled list")
		}
	}
	secretaryEnabled, err := s.ListPersonaTemplates(ctx, "secretary", false)
	if err != nil || len(secretaryEnabled) != 2 {
		t.Fatalf("secretary enabled = %d err=%v, want 1 builtin + 1 custom", len(secretaryEnabled), err)
	}
	niumaEnabled, err := s.ListPersonaTemplates(ctx, "niuma", false)
	if err != nil || len(niumaEnabled) != 1 {
		t.Fatalf("niuma enabled = %d err=%v, want 1 builtin", len(niumaEnabled), err)
	}
	none, err := s.ListPersonaTemplates(ctx, "no-such-role", true)
	if err != nil || none == nil || len(none) != 0 {
		t.Fatalf("unknown role list = %#v err=%v, want empty non-nil", none, err)
	}

	// Update replaces all fields as passed and reports found=true.
	upd := got
	upd.Name = "Custom A2"
	upd.Description = "desc A2"
	upd.Body = "BODY A2"
	upd.Role = "secretary"
	upd.Builtin = false
	upd.Enabled = false
	upd.SortOrder = 99
	upd.CreatedBy = "boss2"
	upd.CreatedByKind = "boss"
	upd.CreatedAt = "2026-12-18T00:00:00Z"
	upd.UpdatedAt = "2026-12-18T00:00:00Z"
	found, err := s.UpdatePersonaTemplate(ctx, upd)
	if err != nil || !found {
		t.Fatalf("UpdatePersonaTemplate = found:%v err=%v, want true nil", found, err)
	}
	got, ok, err = s.GetPersonaTemplate(ctx, upd.ID)
	if err != nil || !ok {
		t.Fatalf("get after update = ok:%v err=%v", ok, err)
	}
	if !reflect.DeepEqual(got, upd) {
		t.Fatalf("updated template mismatch:\n got: %+v\nwant: %+v", got, upd)
	}
	// It moved out of the enabled leader list and into the disabled set.
	leaderEnabledAfter, _ := s.ListPersonaTemplates(ctx, "leader", false)
	for _, row := range leaderEnabledAfter {
		if row.ID == upd.ID {
			t.Fatalf("updated disabled template still in enabled leader list")
		}
	}
	secretaryDisabled, _ := s.ListPersonaTemplates(ctx, "secretary", true)
	sawDisabled := false
	for _, row := range secretaryDisabled {
		if row.ID == upd.ID {
			sawDisabled = !row.Enabled
		}
	}
	if !sawDisabled {
		t.Fatalf("updated template not listed as disabled secretary template")
	}

	// Update nonexistent id → (false, nil).
	missing := upd
	missing.ID = "no-such-template"
	if found, err := s.UpdatePersonaTemplate(ctx, missing); err != nil || found {
		t.Fatalf("UpdatePersonaTemplate(missing) = found:%v err=%v, want false nil", found, err)
	}

	// Delete: true once, false afterwards; missing id → false; row gone.
	last := customSecretary
	if found, err := s.DeletePersonaTemplate(ctx, last.ID); err != nil || !found {
		t.Fatalf("DeletePersonaTemplate(%s) = found:%v err=%v, want true nil", last.ID, found, err)
	}
	if found, err := s.DeletePersonaTemplate(ctx, last.ID); err != nil || found {
		t.Fatalf("second DeletePersonaTemplate(%s) = found:%v err=%v, want false nil", last.ID, found, err)
	}
	if found, err := s.DeletePersonaTemplate(ctx, "no-such-template"); err != nil || found {
		t.Fatalf("DeletePersonaTemplate(missing) = found:%v err=%v, want false nil", found, err)
	}
	if _, ok, err := s.GetPersonaTemplate(ctx, last.ID); err != nil || ok {
		t.Fatalf("deleted template still visible: ok=%v err=%v", ok, err)
	}
	// Remaining: 5 builtin + custom-leader-disabled + custom-leader-a (now
	// disabled secretary) = 7.
	remaining, err := s.ListPersonaTemplates(ctx, "", true)
	if err != nil || len(remaining) != 7 {
		t.Fatalf("remaining templates = %d err=%v, want 7", len(remaining), err)
	}
}

func TestPersonaTemplateEmptyList(t *testing.T) {
	s, ctx := ptNewStore(t)
	all, err := s.ListPersonaTemplates(ctx, "", true)
	if err != nil || len(all) != 5 {
		t.Fatalf("precondition seeded templates = %d err=%v, want 5", len(all), err)
	}
	for _, row := range all {
		if found, err := s.DeletePersonaTemplate(ctx, row.ID); err != nil || !found {
			t.Fatalf("delete seed %q = found:%v err=%v", row.ID, found, err)
		}
	}
	for _, role := range []string{"", "leader", "secretary", "niuma"} {
		got, err := s.ListPersonaTemplates(ctx, role, true)
		if err != nil {
			t.Fatalf("empty list role=%q: %v", role, err)
		}
		if got == nil || len(got) != 0 {
			t.Fatalf("empty list role=%q = %#v, want empty non-nil slice", role, got)
		}
	}
}

// TestPersonaTemplateStoreDoesNotEnforceBuiltinReadOnly documents that the
// store is a plain CRUD layer: builtin read-only checks belong to the app.
func TestPersonaTemplateStoreDoesNotEnforceBuiltinReadOnly(t *testing.T) {
	s, ctx := ptNewStore(t)
	leaders, err := s.ListPersonaTemplates(ctx, "leader", false)
	if err != nil || len(leaders) == 0 {
		t.Fatalf("list seeded leaders = %d err=%v", len(leaders), err)
	}
	builtin := leaders[0]
	if !builtin.Builtin {
		t.Fatalf("expected a builtin leader seed, got %+v", builtin)
	}
	updated := builtin
	updated.Name = "app-layer-must-block-this"
	if found, err := s.UpdatePersonaTemplate(ctx, updated); err != nil || !found {
		t.Fatalf("store UpdatePersonaTemplate(builtin) = found:%v err=%v, want true nil (app enforces read-only)", found, err)
	}
	if found, err := s.DeletePersonaTemplate(ctx, builtin.ID); err != nil || !found {
		t.Fatalf("store DeletePersonaTemplate(builtin) = found:%v err=%v, want true nil (app enforces read-only)", found, err)
	}
}
