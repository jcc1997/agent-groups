package sqlite

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
)

func TestOpenMigratesToLatest(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	got, err := db.SchemaVersion()
	if err != nil {
		t.Fatalf("SchemaVersion: %v", err)
	}
	if got != LatestVersion {
		t.Fatalf("user_version = %d, want %d", got, LatestVersion)
	}
	if LatestVersion != 12 {
		t.Fatalf("LatestVersion = %d, want 12", LatestVersion)
	}

	// 28 regular tables + kb_fts (virtual); exclude FTS shadow tables.
	var count int
	err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'kb_fts_%'`).Scan(&count)
	if err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if count != 29 {
		t.Fatalf("table count = %d, want 29 (28 regular + kb_fts)", count)
	}

	for _, name := range []string{"meta", "access_tokens", "projects", "requirements", "tasks", "task_notes", "rooms", "room_members", "messages", "threads", "thread_followers", "cursors", "deliveries", "notices", "acceptances", "agents", "agent_configs", "agent_config_audits", "kb_fts", "audit_log", "outbox", "skills", "nodes", "node_join_tokens", "agent_sites", "meeting_participants", "meetings", "persona_templates", "image_pool"} {
		var found string
		if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE name = ?`, name).Scan(&found); err != nil {
			t.Fatalf("table %q missing: %v", name, err)
		}
	}
	for _, dropped := range []string{"todos", "boss_memories", "subscriptions", "containers", "images", "container_execs"} {
		var name string
		err := db.QueryRow(`SELECT name FROM sqlite_master WHERE name = ?`, dropped).Scan(&name)
		if err == nil {
			t.Fatalf("legacy table %q should be dropped", dropped)
		}
		if err != sql.ErrNoRows {
			t.Fatalf("lookup dropped table %q: %v", dropped, err)
		}
	}
}

func TestV7SchemaColumnsAndIndexes(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	columns := func(table string) map[string]bool {
		rows, err := db.Query(`SELECT name FROM pragma_table_info(?)`, table)
		if err != nil {
			t.Fatalf("table_info %s: %v", table, err)
		}
		defer func() { _ = rows.Close() }()
		out := map[string]bool{}
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatalf("scan column: %v", err)
			}
			out[n] = true
		}
		return out
	}

	sites := columns("agent_sites")
	for _, c := range []string{"agent_id", "current_room_id", "updated_at"} {
		if !sites[c] {
			t.Fatalf("agent_sites missing column %q", c)
		}
	}
	participants := columns("meeting_participants")
	for _, c := range []string{"meeting_id", "member_id", "role", "pre_meeting_site_id", "joined_at"} {
		if !participants[c] {
			t.Fatalf("meeting_participants missing column %q", c)
		}
	}
	meetings := columns("meetings")
	for _, c := range []string{"id", "room_id", "title", "agenda", "created_by", "project_id", "requirement_id", "status", "created_at", "confirmed_at", "confirmed_by", "closed_at", "closed_by", "minutes", "decisions", "unresolved"} {
		if !meetings[c] {
			t.Fatalf("meetings missing column %q", c)
		}
	}
	if meetings["leader_id"] {
		t.Fatalf("meetings.leader_id should be removed by v7")
	}
	audit := columns("audit_log")
	for _, c := range []string{"delegated_by", "source_room_id", "source_message_id"} {
		if !audit[c] {
			t.Fatalf("audit_log missing column %q", c)
		}
	}
	// M6.5 / schema v8: deliveries.seq; schema v10: failure_class (F2 I1) and
	// requeued_at (manual requeue budget epoch).
	deliveries := columns("deliveries")
	if !deliveries["seq"] {
		t.Fatalf("deliveries missing column %q", "seq")
	}
	if !deliveries["failure_class"] {
		t.Fatalf("deliveries missing column %q", "failure_class")
	}
	if !deliveries["requeued_at"] {
		t.Fatalf("deliveries missing column %q", "requeued_at")
	}
	// M9 / schema v9: persona_templates.
	personas := columns("persona_templates")
	for _, c := range []string{"id", "name", "description", "body", "role", "builtin", "enabled", "sort_order", "created_by", "created_by_kind", "created_at", "updated_at"} {
		if !personas[c] {
			t.Fatalf("persona_templates missing column %q", c)
		}
	}

	for _, idx := range []string{"idx_agent_sites_room", "idx_rooms_boss_singleton", "idx_agents_singleton_secretary", "idx_meetings_status", "idx_messages_decision_ref", "idx_deliveries_agent_seq", "idx_persona_templates_role"} {
		var name string
		if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = ?`, idx).Scan(&name); err != nil {
			t.Fatalf("index %q missing: %v", idx, err)
		}
	}
}

func TestFTS5Works(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.Exec(`INSERT INTO kb_fts (text, path, project_id) VALUES (?, ?, ?)`, "hello world", "a.md", "p1"); err != nil {
		t.Fatalf("insert fts: %v", err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM kb_fts WHERE kb_fts MATCH ?`, "hello").Scan(&n); err != nil {
		t.Fatalf("query fts: %v", err)
	}
	if n != 1 {
		t.Fatalf("fts matches = %d, want 1", n)
	}
}

func TestOpenIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	first, err := Open(path)
	if err != nil {
		t.Fatalf("first Open: %v", err)
	}
	_ = first.Close()
	second, err := Open(path)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer func() { _ = second.Close() }()
	if v, _ := second.SchemaVersion(); v != LatestVersion {
		t.Fatalf("user_version = %d, want %d", v, LatestVersion)
	}
}

func TestSplitStatementsDropsCommentOnlyChunks(t *testing.T) {
	stmts := splitStatements("-- header\n\nCREATE TABLE a (id TEXT);\n-- trailer\n")
	if len(stmts) != 1 {
		t.Fatalf("statements = %d, want 1 (%v)", len(stmts), stmts)
	}
}

// splitStatements splits on ';' before dropping comment lines, so a ';' inside
// a "--" comment would smuggle the comment tail into SQL as a statement.
func TestMigrationCommentsHaveNoSemicolons(t *testing.T) {
	for _, m := range migrations {
		for i, line := range strings.Split(m.sql, "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "--") && strings.Contains(trimmed, ";") {
				t.Fatalf("migration v%d line %d: ';' inside SQL comment breaks splitStatements: %q", m.version, i+1, trimmed)
			}
		}
	}
}

func TestMigrationCreatesDatabaseSnapshot(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hub.db")
	db, err := openWithMigrations(path, migrations[:2])
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	if v, _ := db.SchemaVersion(); v != 2 {
		t.Fatalf("fixture user_version = %d, want 2", v)
	}
	_ = db.Close()

	upgraded, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade open: %v", err)
	}
	if v, _ := upgraded.SchemaVersion(); v != LatestVersion {
		t.Fatalf("user_version = %d, want %d", v, LatestVersion)
	}
	_ = upgraded.Close()
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf("pre-migration .bak missing: %v", err)
	}
}

func TestSkillsM9Seed(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&count); err != nil {
		t.Fatalf("count skills: %v", err)
	}
	if count != 7 {
		t.Fatalf("platform skills = %d, want 7 (M10 builtin list)", count)
	}
	var total int
	if err := db.QueryRow(`SELECT count(*) FROM skills`).Scan(&total); err != nil {
		t.Fatalf("count all skills: %v", err)
	}
	if total != 7 {
		t.Fatalf("fresh DB skills = %d, want only the 7 platform builtins", total)
	}
	var defaults int
	if err := db.QueryRow(`SELECT count(*) FROM skills WHERE default_selected = 1 AND enabled = 1`).Scan(&defaults); err != nil {
		t.Fatalf("count defaults: %v", err)
	}
	if defaults != 6 {
		t.Fatalf("default selected skills = %d, want 6", defaults)
	}
	for _, id := range []string{"platform-model", "managing-up", "team-delivery", "task-execution", "task-framing", "project-playbook"} {
		var found string
		if err := db.QueryRow(`SELECT id FROM skills WHERE id = ? AND default_selected = 1 AND enabled = 1`, id).Scan(&found); err != nil {
			t.Fatalf("default skill %q missing: %v", id, err)
		}
	}
	// Selectable but not default: review-practice only now that task-framing
	// carries the requirement-design role rules.
	for _, id := range []string{"review-practice"} {
		var def, enabled int
		if err := db.QueryRow(`SELECT default_selected, enabled FROM skills WHERE id = ?`, id).Scan(&def, &enabled); err != nil {
			t.Fatalf("skill %q missing: %v", id, err)
		}
		if def != 0 || enabled != 1 {
			t.Fatalf("skill %q = default:%d enabled:%d, want 0/1", id, def, enabled)
		}
	}
	// Retired builtins are not seeded on a fresh DB.
	for _, id := range []string{"boss-alignment", "team-roles", "secretary-duty", "git-workflow", "requirement-design", "boss-communication"} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM skills WHERE id = ?`, id).Scan(&n); err != nil || n != 0 {
			t.Fatalf("retired skill %q seeded (n=%d err=%v)", id, n, err)
		}
	}
	for id, wantName := range map[string]string{
		"platform-model":   "平台模型",
		"managing-up":      "与 boss 沟通",
		"team-delivery":    "团队交付",
		"task-execution":   "任务执行",
		"task-framing":     "接任务先定框",
		"project-playbook": "项目 playbook 的生长",
		"review-practice":  "评审实践",
	} {
		var name string
		if err := db.QueryRow(`SELECT name FROM skills WHERE id = ?`, id).Scan(&name); err != nil {
			t.Fatalf("skill %q missing: %v", id, err)
		}
		if name != wantName {
			t.Fatalf("skill %q name = %q, want %q", id, name, wantName)
		}
	}
	// Every builtin body carries a leading Goal sentence (H1 stripped in the row).
	for _, id := range agents.BuiltinSkills {
		var body string
		if err := db.QueryRow(`SELECT body FROM skills WHERE id = ?`, id).Scan(&body); err != nil {
			t.Fatalf("seeded body %q missing: %v", id, err)
		}
		first := strings.SplitN(body, "\n", 2)[0]
		if !strings.HasPrefix(first, "**Goal:**") && !strings.HasPrefix(first, "**目标：**") {
			t.Fatalf("seeded body %q does not start with a Goal sentence: %q", id, first)
		}
	}
	// managing-up uses the approved English body + explicit description.
	var bcName, bcDesc, bcBody string
	var bcDefault, bcEnabled int
	if err := db.QueryRow(`SELECT name, description, body, default_selected, enabled FROM skills WHERE id = 'managing-up'`).
		Scan(&bcName, &bcDesc, &bcBody, &bcDefault, &bcEnabled); err != nil {
		t.Fatalf("managing-up row: %v", err)
	}
	const wantDesc = "Before writing anything the boss will read, read the boss's knowledge profile and preferences, then translate internal details into the boss's language."
	if bcName != "与 boss 沟通" || bcDesc != wantDesc || bcDefault != 1 || bcEnabled != 1 {
		t.Fatalf("managing-up = name:%q desc:%q default:%d enabled:%d", bcName, bcDesc, bcDefault, bcEnabled)
	}
	for _, want := range []string{"**Goal:** Help the boss understand and decide quickly", "knowledge/boss/", "knowledge_search"} {
		if !strings.Contains(bcBody, want) {
			t.Fatalf("managing-up body missing %q", want)
		}
	}
	// task-framing: candidate body + merged requirement-design platform rules.
	var tfName, tfDesc, tfBody string
	var tfDefault, tfEnabled int
	if err := db.QueryRow(`SELECT name, description, body, default_selected, enabled FROM skills WHERE id = 'task-framing'`).
		Scan(&tfName, &tfDesc, &tfBody, &tfDefault, &tfEnabled); err != nil {
		t.Fatalf("task-framing row: %v", err)
	}
	const wantTFDesc = "Help the leader turn a raw request into a clear, agreed frame before planning or delegating."
	if tfName != "接任务先定框" || tfDesc != wantTFDesc || tfDefault != 1 || tfEnabled != 1 {
		t.Fatalf("task-framing = name:%q desc:%q default:%d enabled:%d", tfName, tfDesc, tfDefault, tfEnabled)
	}
	for _, want := range []string{"**Goal:** Turn a raw request into a clear, agreed frame", "depends_on", "single acceptance check", "terminal state"} {
		if !strings.Contains(tfBody, want) {
			t.Fatalf("task-framing body missing %q", want)
		}
	}
	// project-playbook: M10 builtin, explicit name/description, leader default.
	var ppName, ppDesc, ppBody string
	var ppDefault, ppEnabled int
	if err := db.QueryRow(`SELECT name, description, body, default_selected, enabled FROM skills WHERE id = 'project-playbook'`).
		Scan(&ppName, &ppDesc, &ppBody, &ppDefault, &ppEnabled); err != nil {
		t.Fatalf("project-playbook row: %v", err)
	}
	const wantPPDesc = "Guide a team to build and keep its own project playbook — how this project runs — from real work, instead of adopting a preset process."
	if ppName != "项目 playbook 的生长" || ppDesc != wantPPDesc || ppDefault != 1 || ppEnabled != 1 {
		t.Fatalf("project-playbook = name:%q desc:%q default:%d enabled:%d", ppName, ppDesc, ppDefault, ppEnabled)
	}
	for _, want := range []string{"**Goal:** Build a small, living playbook", "A playbook is how this project runs: its workflow.", "The leader owns the playbook"} {
		if !strings.Contains(ppBody, want) {
			t.Fatalf("project-playbook body missing %q", want)
		}
	}
	// Auto-derived descriptions skip the Goal line (not the Goal itself).
	for _, id := range []string{"platform-model", "team-delivery", "task-execution", "review-practice"} {
		var desc string
		if err := db.QueryRow(`SELECT description FROM skills WHERE id = ?`, id).Scan(&desc); err != nil || desc == "" {
			t.Fatalf("description for %q = %q err=%v", id, desc, err)
		}
		if strings.Contains(desc, "**目标") || strings.HasPrefix(desc, "**Goal") {
			t.Fatalf("description for %q took the Goal line: %q", id, desc)
		}
	}
}

// TestM9SkillSeedUpgradeRetireAndBackfill simulates a pre-M9 database with the
// old 9 builtins plus the legacy pre-rename boss-communication platform row:
// reopening must (a) remove the retired platform rows,
// (b) backfill managing-up (default selected on schema >= 9), and
// (c) never delete/overwrite user-created skills (even with a retired id).
func TestM9SkillSeedUpgradeRetireAndBackfill(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	first, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	// Replace the fresh M9 seed with the pre-M9 9-builtin platform set.
	if _, err := first.Exec(`DELETE FROM skills WHERE created_by_kind = 'platform'`); err != nil {
		t.Fatalf("clear platform skills: %v", err)
	}
	old := []struct {
		id, name string
		def      int
	}{
		{"platform-model", "平台模型", 1}, {"boss-alignment", "老板对齐", 1},
		{"team-delivery", "团队交付", 1}, {"task-execution", "任务执行", 1},
		{"git-workflow", "Git 工作流", 0}, {"requirement-design", "需求设计", 0},
		{"team-roles", "团队角色", 1}, {"review-practice", "评审实践", 0},
		{"secretary-duty", "秘书职责", 0}, {"boss-communication", "与 boss 沟通", 1},
	}
	for _, s := range old {
		if _, err := first.Exec(
			`INSERT INTO skills (id, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)
			 VALUES (?, ?, '旧描述', '旧正文', 'platform', 'platform', ?, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
			s.id, s.name, s.def); err != nil {
			t.Fatalf("seed old skill %q: %v", s.id, err)
		}
	}
	// A user-created row that reuses a retired id (after the platform row was
	// removed) must survive the cleanup; same for ordinary custom rows.
	if _, err := first.Exec(`DELETE FROM skills WHERE id = 'git-workflow' AND created_by_kind = 'platform'`); err != nil {
		t.Fatalf("remove platform git-workflow: %v", err)
	}
	if _, err := first.Exec(
		`INSERT INTO skills (id, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)
		 VALUES ('git-workflow', 'Leader 自建 Git', 'leader 自建', 'leader body', 'leader-a', 'leader', 0, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert leader git-workflow: %v", err)
	}
	if _, err := first.Exec(
		`INSERT INTO skills (id, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)
		 VALUES ('boss-custom', '老板自建', 'boss 自建', 'boss body', 'boss', 'boss', 0, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert boss custom skill: %v", err)
	}
	_ = first.Close()

	second, err := Open(path)
	if err != nil {
		t.Fatalf("reopen (upgrade/backfill): %v", err)
	}
	var platform, defaults, total int
	_ = second.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&platform)
	_ = second.QueryRow(`SELECT count(*) FROM skills WHERE default_selected = 1 AND enabled = 1`).Scan(&defaults)
	_ = second.QueryRow(`SELECT count(*) FROM skills`).Scan(&total)
	if platform != 7 || defaults != 6 || total != 9 {
		t.Fatalf("after reopen platform=%d defaults=%d total=%d, want 7/6/9", platform, defaults, total)
	}
	// Retired platform rows (incl. requirement-design and the legacy
	// boss-communication pre-rename id) are gone.
	for _, id := range []string{"boss-alignment", "team-roles", "secretary-duty", "requirement-design", "boss-communication"} {
		var n int
		if err := second.QueryRow(`SELECT count(*) FROM skills WHERE id = ?`, id).Scan(&n); err != nil || n != 0 {
			t.Fatalf("retired platform skill %q still present (n=%d err=%v)", id, n, err)
		}
	}
	// managing-up was backfilled as default-selected.
	var bcDef, bcEnabled int
	var bcName, bcDesc string
	if err := second.QueryRow(`SELECT name, description, default_selected, enabled FROM skills WHERE id = 'managing-up'`).
		Scan(&bcName, &bcDesc, &bcDef, &bcEnabled); err != nil {
		t.Fatalf("managing-up backfill missing: %v", err)
	}
	if bcName != "与 boss 沟通" || bcDef != 1 || bcEnabled != 1 {
		t.Fatalf("managing-up backfill = name:%q default:%d enabled:%d", bcName, bcDef, bcEnabled)
	}
	if !strings.Contains(bcDesc, "Before writing anything the boss will read") {
		t.Fatalf("managing-up description = %q", bcDesc)
	}
	var tfDef, tfEnabled int
	var tfName, tfDesc string
	if err := second.QueryRow(`SELECT name, description, default_selected, enabled FROM skills WHERE id = 'task-framing'`).
		Scan(&tfName, &tfDesc, &tfDef, &tfEnabled); err != nil {
		t.Fatalf("task-framing backfill missing: %v", err)
	}
	if tfName != "接任务先定框" || tfDef != 1 || tfEnabled != 1 || tfDesc != "Help the leader turn a raw request into a clear, agreed frame before planning or delegating." {
		t.Fatalf("task-framing backfill = name:%q desc:%q default:%d enabled:%d", tfName, tfDesc, tfDef, tfEnabled)
	}
	var ppDef, ppEnabled int
	var ppName, ppDesc string
	if err := second.QueryRow(`SELECT name, description, default_selected, enabled FROM skills WHERE id = 'project-playbook'`).
		Scan(&ppName, &ppDesc, &ppDef, &ppEnabled); err != nil {
		t.Fatalf("project-playbook backfill missing: %v", err)
	}
	if ppName != "项目 playbook 的生长" || ppDef != 1 || ppEnabled != 1 || ppDesc != "Guide a team to build and keep its own project playbook — how this project runs — from real work, instead of adopting a preset process." {
		t.Fatalf("project-playbook backfill = name:%q desc:%q default:%d enabled:%d", ppName, ppDesc, ppDef, ppEnabled)
	}
	// Default set is exactly the six M10 defaults.
	var defaultIDs []string
	rows, err := second.Query(`SELECT id FROM skills WHERE default_selected = 1 AND enabled = 1 ORDER BY id`)
	if err != nil {
		t.Fatalf("list defaults: %v", err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatalf("scan default: %v", err)
		}
		defaultIDs = append(defaultIDs, id)
	}
	_ = rows.Close()
	if got := strings.Join(defaultIDs, ","); got != "managing-up,platform-model,project-playbook,task-execution,task-framing,team-delivery" {
		t.Fatalf("default ids after upgrade = %s", got)
	}
	// User-created rows (incl. leader-created git-workflow with a retired id) survive.
	for id, kind := range map[string]string{"git-workflow": "leader", "boss-custom": "boss"} {
		var gotKind, gotName string
		if err := second.QueryRow(`SELECT created_by_kind, name FROM skills WHERE id = ?`, id).Scan(&gotKind, &gotName); err != nil {
			t.Fatalf("user skill %q lost during cleanup: %v", id, err)
		}
		if gotKind != kind {
			t.Fatalf("user skill %q created_by_kind = %q, want %q", id, gotKind, kind)
		}
	}
	// Reopen again: idempotent (no duplicate managing-up / resurrected rows).
	_ = second.Close()
	third, err := Open(path)
	if err != nil {
		t.Fatalf("third open: %v", err)
	}
	defer func() { _ = third.Close() }()
	_ = third.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&platform)
	_ = third.QueryRow(`SELECT count(*) FROM skills WHERE default_selected = 1 AND enabled = 1`).Scan(&defaults)
	_ = third.QueryRow(`SELECT count(*) FROM skills`).Scan(&total)
	if platform != 7 || defaults != 6 || total != 9 {
		t.Fatalf("after second reopen platform=%d defaults=%d total=%d, want 7/6/9", platform, defaults, total)
	}
}

func TestSkillsV4SeedRepairsLegacyIDNames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	first, err := Open(path)
	if err != nil {
		t.Fatalf("first open: %v", err)
	}
	// Simulate a DB seeded before the Chinese title mapping existed.
	if _, err := first.Exec(`UPDATE skills SET name = 'platform-model' WHERE id = 'platform-model'`); err != nil {
		t.Fatalf("simulate legacy name: %v", err)
	}
	_ = first.Close()

	second, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = second.Close() }()
	var name string
	if err := second.QueryRow(`SELECT name FROM skills WHERE id = 'platform-model'`).Scan(&name); err != nil {
		t.Fatalf("read name: %v", err)
	}
	if name != "平台模型" {
		t.Fatalf("legacy name not repaired: %q", name)
	}
}

// seedV6Fixture builds a v6 database with representative rows covering every
// v7 migration path (kind remap, site backfill, drop tables, kept rows).
func seedV6Fixture(t *testing.T, path string) {
	t.Helper()
	db, err := openWithMigrations(path, migrations[:6])
	if err != nil {
		t.Fatalf("open v6 fixture: %v", err)
	}
	defer func() { _ = db.Close() }()
	if v, _ := db.SchemaVersion(); v != 6 {
		t.Fatalf("fixture version = %d, want 6", v)
	}
	stmts := []string{
		`INSERT INTO projects (id, name, status, created_at, updated_at) VALUES ('proj_1', 'P1', 'active', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO agents (id, role, name, status, runtime, created_at, updated_at) VALUES ('leader-a', 'leader', 'Leader A', 'idle', 'dsh', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO agents (id, role, name, leader_id, status, runtime, created_at, updated_at) VALUES ('niuma-a', 'niuma', 'Niuma A', 'leader-a', 'idle', 'dsh', '2026-01-01T00:00:01Z', '2026-01-01T00:00:01Z')`,
		`INSERT INTO rooms (id, kind, title, status, created_at) VALUES ('room-leader', 'direct', 'Leader A room', 'open', '2026-01-01T00:00:00Z')`,
		`INSERT INTO rooms (id, kind, title, status, created_at) VALUES ('room-work', 'work', 'Leader A office', 'open', '2026-01-01T00:00:01Z')`,
		`INSERT INTO rooms (id, kind, title, status, created_at) VALUES ('room-acc', 'acceptance', 'Acceptance', 'open', '2026-01-01T00:00:02Z')`,
		`INSERT INTO room_members (id, room_id, role, display_name, joined_at) VALUES ('m1', 'room-leader', 'boss', 'Boss', '2026-01-01T00:00:00Z')`,
		`INSERT INTO room_members (id, room_id, agent_id, role, display_name, joined_at) VALUES ('m2', 'room-leader', 'leader-a', 'leader', 'Leader A', '2026-01-01T00:00:00Z')`,
		`INSERT INTO room_members (id, room_id, agent_id, role, display_name, joined_at) VALUES ('m3', 'room-work', 'leader-a', 'leader', 'Leader A', '2026-01-01T00:00:01Z')`,
		`INSERT INTO room_members (id, room_id, agent_id, role, display_name, joined_at) VALUES ('m4', 'room-work', 'niuma-a', 'niuma', 'Niuma A', '2026-01-01T00:00:01Z')`,
		`INSERT INTO room_members (id, room_id, role, display_name, joined_at) VALUES ('m5', 'room-acc', 'boss', 'Boss', '2026-01-01T00:00:02Z')`,
		`INSERT INTO room_members (id, room_id, agent_id, role, display_name, joined_at) VALUES ('m6', 'room-acc', 'leader-a', 'leader', 'Leader A', '2026-01-01T00:00:02Z')`,
		`INSERT INTO messages (id, room_id, seq, author_id, author_kind, text, kind, created_at) VALUES ('msg_old', 'room-leader', 1, 'boss', 'boss', 'old message', 'text', '2026-01-01T00:00:00Z')`,
		`INSERT INTO acceptances (id, requirement_id, leader_id, room_id, summary, status, created_at) VALUES ('acc_old', 'req_old', 'leader-a', 'room-acc', 'old', 'submitted', '2026-01-01T00:00:02Z')`,
		`INSERT INTO todos (id, leader_id, kind, title, ref_id, status, created_at) VALUES ('todo_1', 'leader-a', 'approval', 'old todo', 'msg_old', 'pending', '2026-01-01T00:00:00Z')`,
		`INSERT INTO boss_memories (id, project_id, text, created_at, updated_at) VALUES ('mem_1', 'proj_1', 'old memory', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO subscriptions (agent_id, member_id, room_id, state, entered_at, updated_at) VALUES ('leader-a', 'm2', 'room-leader', 'idle', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		`INSERT INTO meetings (id, room_id, leader_id, title, status, created_at) VALUES ('mtg_old', 'room-leader', 'leader-a', 'old meeting', 'open', '2026-01-01T00:00:00Z')`,
		`INSERT INTO audit_log (actor_id, action, target, detail, created_at) VALUES ('boss', 'agent.create', 'leader-a', '{}', '2026-01-01T00:00:00Z')`,
	}
	for _, stmt := range stmts {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed v6 fixture %q: %v", stmt, err)
		}
	}
}

// TestMigrateV6ToV9Mechanical covers the v7 migration path (kind remap, site
// backfill, drop tables, kept rows) followed by the v8 delivery-seq and v9
// persona-templates migrations.
func TestMigrateV6ToV9Mechanical(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hub.db")
	seedV6Fixture(t, path)

	db, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade v6->v9: %v", err)
	}
	defer func() { _ = db.Close() }()

	v, _ := db.SchemaVersion()
	if v != LatestVersion {
		t.Fatalf("user_version = %d, want %d", v, LatestVersion)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf(".bak snapshot missing: %v", err)
	}

	// rooms: direct->leader, work->office, acceptance kept.
	for id, want := range map[string]string{"room-leader": "leader", "room-work": "office", "room-acc": "acceptance"} {
		var kind string
		if err := db.QueryRow(`SELECT kind FROM rooms WHERE id = ?`, id).Scan(&kind); err != nil {
			t.Fatalf("read room %s: %v", id, err)
		}
		if kind != want {
			t.Fatalf("room %s kind = %q, want %q", id, kind, want)
		}
	}

	// agent_sites backfill.
	for id, want := range map[string]string{"boss": "room-leader", "leader-a": "room-leader", "niuma-a": "room-work"} {
		var roomID string
		if err := db.QueryRow(`SELECT current_room_id FROM agent_sites WHERE agent_id = ?`, id).Scan(&roomID); err != nil {
			t.Fatalf("agent_sites %s missing: %v", id, err)
		}
		if roomID != want {
			t.Fatalf("agent_sites[%s] = %q, want %q", id, roomID, want)
		}
	}

	// legacy rows dropped, kept rows preserved.
	for _, table := range []string{"todos", "boss_memories", "subscriptions"} {
		var name string
		if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&name); err == nil {
			t.Fatalf("legacy table %q still exists", table)
		}
	}
	var meetingCount int
	if err := db.QueryRow(`SELECT count(*) FROM meetings`).Scan(&meetingCount); err != nil {
		t.Fatalf("count meetings: %v", err)
	}
	if meetingCount != 0 {
		t.Fatalf("meetings after v7 = %d, want 0 (old meetings dropped)", meetingCount)
	}
	var participantCount int
	_ = db.QueryRow(`SELECT count(*) FROM meeting_participants`).Scan(&participantCount)
	if participantCount != 0 {
		t.Fatalf("meeting_participants after v7 = %d, want 0", participantCount)
	}
	var msgCount int
	_ = db.QueryRow(`SELECT count(*) FROM messages WHERE id = 'msg_old'`).Scan(&msgCount)
	if msgCount != 1 {
		t.Fatalf("old message not preserved")
	}
	var accCount int
	_ = db.QueryRow(`SELECT count(*) FROM acceptances WHERE id = 'acc_old'`).Scan(&accCount)
	if accCount != 1 {
		t.Fatalf("old acceptance not preserved")
	}
	var auditCount int
	_ = db.QueryRow(`SELECT count(*) FROM audit_log`).Scan(&auditCount)
	if auditCount != 1 {
		t.Fatalf("audit rows not preserved: %d", auditCount)
	}

	// M10 builtin list after upgrade: 7 platform skills / 6 defaults.
	var skills, defaults int
	_ = db.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&skills)
	_ = db.QueryRow(`SELECT count(*) FROM skills WHERE default_selected = 1 AND enabled = 1`).Scan(&defaults)
	if skills != 7 || defaults != 6 {
		t.Fatalf("skills after upgrade = %d, defaults = %d; want 7/6", skills, defaults)
	}

	// singleton constraints are enforced after migration.
	if _, err := db.Exec(`INSERT INTO rooms (id, kind, title, status, created_at) VALUES ('room-boss-1', 'boss', 'Boss', 'open', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert first boss room: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO rooms (id, kind, title, status, created_at) VALUES ('room-boss-2', 'boss', 'Boss 2', 'open', '2026-01-01T00:00:00Z')`); err == nil {
		t.Fatalf("second boss room should violate idx_rooms_boss_singleton")
	}
	if _, err := db.Exec(`INSERT INTO agents (id, role, name, status, runtime, created_at, updated_at) VALUES ('sec-1', 'secretary', 'S1', 'created', 'dsh', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert first secretary: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO agents (id, role, name, status, runtime, created_at, updated_at) VALUES ('sec-2', 'secretary', 'S2', 'created', 'dsh', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err == nil {
		t.Fatalf("second secretary should violate idx_agents_singleton_secretary")
	}
}

func TestMigrateV1ToV9(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	old, err := openWithMigrations(path, migrations[:1])
	if err != nil {
		t.Fatalf("open v1: %v", err)
	}
	if _, err := old.Exec(`INSERT INTO projects (id, name, status, created_at, updated_at) VALUES ('p1', 'Legacy', 'active', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("seed v1: %v", err)
	}
	if _, err := old.Exec(`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, status, created_at) VALUES ('dlv_v1', 'agent-v1', 'room-v1', '["m1"]', 'followup', 'queued', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("seed v1 delivery: %v", err)
	}
	_ = old.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatalf("open v1->v9: %v", err)
	}
	defer func() { _ = db.Close() }()
	if v, _ := db.SchemaVersion(); v != LatestVersion {
		t.Fatalf("user_version = %d, want %d", v, LatestVersion)
	}
	var name string
	if err := db.QueryRow(`SELECT name FROM projects WHERE id = 'p1'`).Scan(&name); err != nil || name != "Legacy" {
		t.Fatalf("v1 project not preserved: %q err=%v", name, err)
	}
	var seq int64
	var status string
	if err := db.QueryRow(`SELECT seq, status FROM deliveries WHERE id = 'dlv_v1'`).Scan(&seq, &status); err != nil {
		t.Fatalf("v1 delivery lost: %v", err)
	}
	if seq != 1 || status != "pending" {
		t.Fatalf("v1 delivery after v8 = seq:%d status:%q, want seq:1 status:pending", seq, status)
	}
}

// TestMigrateV7ToV9BackfillAndUnique seeds a v7 DB with legacy delivery rows
// (mixed queued/sent/applied/failed, out-of-order and tied created_at) and
// verifies schema v8's per-agent seq backfill, status normalization, preserved
// columns and the (agent_id, seq) unique index.
func TestMigrateV7ToV9BackfillAndUnique(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	v7, err := openWithMigrations(path, migrations[:7])
	if err != nil {
		t.Fatalf("open v7 fixture: %v", err)
	}
	if v, _ := v7.SchemaVersion(); v != 7 {
		t.Fatalf("fixture version = %d, want 7", v)
	}
	seed := []string{
		// agent-a: a-d1 (created 00:02) inserted before a-d2 (00:01); a-d3 ties a-d1.
		`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, applied_mode, degraded, status, attempts, last_error, created_at) VALUES ('a-d1', 'agent-a', 'room-1', '["m1"]', 'followup', NULL, 0, 'queued', 0, NULL, '2026-01-01T00:00:02Z')`,
		`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, applied_mode, degraded, status, attempts, last_error, created_at) VALUES ('a-d2', 'agent-a', 'room-1', '["m2"]', 'followup', NULL, 0, 'sent', 1, 'retry', '2026-01-01T00:00:01Z')`,
		`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, applied_mode, degraded, status, attempts, last_error, created_at) VALUES ('a-d3', 'agent-a', 'room-1', '["m3"]', 'followup', 'followup', 1, 'applied', 0, NULL, '2026-01-01T00:00:02Z')`,
		`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, applied_mode, degraded, status, attempts, last_error, created_at) VALUES ('a-d4', 'agent-a', 'room-1', '["m4"]', 'followup', NULL, 0, 'failed', 2, 'boom', '2026-01-01T00:00:03Z')`,
		// agent-b: tied created_at resolves by rowid (insertion order).
		`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, applied_mode, degraded, status, attempts, last_error, created_at) VALUES ('b-d1', 'agent-b', 'room-2', '["m5"]', 'followup', NULL, 0, 'queued', 0, NULL, '2026-01-01T00:00:01Z')`,
		`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, applied_mode, degraded, status, attempts, last_error, created_at) VALUES ('b-d2', 'agent-b', 'room-2', '["m6"]', 'followup', NULL, 0, 'sent', 0, NULL, '2026-01-01T00:00:01Z')`,
	}
	for _, stmt := range seed {
		if _, err := v7.Exec(stmt); err != nil {
			t.Fatalf("seed v7 delivery: %v", err)
		}
	}
	_ = v7.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade v7->v9: %v", err)
	}
	defer func() { _ = db.Close() }()
	if v, _ := db.SchemaVersion(); v != LatestVersion {
		t.Fatalf("user_version = %d, want %d", v, LatestVersion)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf("pre-v8 migration .bak missing: %v", err)
	}

	want := map[string]struct {
		seq    int64
		status string
	}{
		"a-d1": {2, "pending"},
		"a-d2": {1, "dispatched"},
		"a-d3": {3, "applied"},
		"a-d4": {4, "failed"},
		"b-d1": {1, "pending"},
		"b-d2": {2, "dispatched"},
	}
	for id, w := range want {
		var seq int64
		var status string
		if err := db.QueryRow(`SELECT seq, status FROM deliveries WHERE id = ?`, id).Scan(&seq, &status); err != nil {
			t.Fatalf("delivery %s: %v", id, err)
		}
		if seq != w.seq || status != w.status {
			t.Fatalf("delivery %s after v8 = seq:%d status:%q, want seq:%d status:%q", id, seq, status, w.seq, w.status)
		}
	}

	// Non-seq columns survive the backfill.
	var applied sql.NullString
	var degraded, attempts int
	if err := db.QueryRow(`SELECT applied_mode, degraded, attempts FROM deliveries WHERE id = 'a-d3'`).Scan(&applied, &degraded, &attempts); err != nil {
		t.Fatalf("read a-d3 columns: %v", err)
	}
	if applied.String != "followup" || degraded != 1 || attempts != 0 {
		t.Fatalf("a-d3 columns = applied:%q degraded:%d attempts:%d", applied.String, degraded, attempts)
	}
	var lastErr sql.NullString
	if err := db.QueryRow(`SELECT attempts, last_error FROM deliveries WHERE id = 'a-d4'`).Scan(&attempts, &lastErr); err != nil {
		t.Fatalf("read a-d4 columns: %v", err)
	}
	if attempts != 2 || lastErr.String != "boom" {
		t.Fatalf("a-d4 columns = attempts:%d lastError:%q", attempts, lastErr.String)
	}

	// (agent_id, seq) is unique.
	if _, err := db.Exec(`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, status, created_at, seq) VALUES ('dup', 'agent-a', 'room-1', '[]', 'followup', 'pending', '2026-01-02T00:00:00Z', 2)`); err == nil || !IsUniqueViolation(err) {
		t.Fatalf("duplicate (agent-a, seq=2) should violate unique index, err=%v", err)
	}
	// The seq default (0) is also covered once per agent.
	if _, err := db.Exec(`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, status, created_at) VALUES ('c-d1', 'agent-c', 'room-3', '[]', 'followup', 'pending', '2026-01-02T00:00:00Z')`); err != nil {
		t.Fatalf("insert agent-c seq=0: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, status, created_at) VALUES ('c-d2', 'agent-c', 'room-3', '[]', 'followup', 'pending', '2026-01-02T00:00:00Z')`); err == nil || !IsUniqueViolation(err) {
		t.Fatalf("second (agent-c, seq=0) should violate unique index, err=%v", err)
	}

	// v8 adds no table; v9 adds persona_templates; v10 adds an acceptances
	// column; v11 adds image_pool.
	// Opening the migrated DB seeds the M10 builtin list: 7 platform skills /
	// 6 defaults.
	var tables, skills, defaults int
	_ = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'kb_fts_%'`).Scan(&tables)
	_ = db.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&skills)
	_ = db.QueryRow(`SELECT count(*) FROM skills WHERE default_selected = 1 AND enabled = 1`).Scan(&defaults)
	if tables != 29 || skills != 7 || defaults != 6 {
		t.Fatalf("after latest tables=%d skills=%d defaults=%d, want 29/7/6", tables, skills, defaults)
	}
}

// TestV8MigrationFailureRollsBack makes sure a failing v8 script leaves the DB
// at v7 with no partial seq column/index and the legacy rows untouched.
func TestV8MigrationFailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	v7, err := openWithMigrations(path, migrations[:7])
	if err != nil {
		t.Fatalf("open v7 fixture: %v", err)
	}
	if _, err := v7.Exec(`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, status, created_at) VALUES ('dlv_rollback', 'agent-a', 'room-1', '["m1"]', 'followup', 'queued', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("seed v7 delivery: %v", err)
	}
	_ = v7.Close()

	broken := append([]migration{}, migrations[:7]...)
	broken = append(broken, migration{version: 8, name: "broken v8", sql: "ALTER TABLE deliveries ADD COLUMN seq INTEGER NOT NULL DEFAULT 0; CREATE INDEX idx_deliveries_agent_seq ON deliveries (no_such_column);"})
	if _, err := openWithMigrations(path, broken); err == nil {
		t.Fatalf("expected broken v8 migration to fail")
	}
	db, err := openWithMigrations(path, migrations[:7])
	if err != nil {
		t.Fatalf("reopen after failed v8: %v", err)
	}
	defer func() { _ = db.Close() }()
	if v, _ := db.SchemaVersion(); v != 7 {
		t.Fatalf("user_version after failed v8 = %d, want 7", v)
	}
	rows, err := db.Query(`SELECT name FROM pragma_table_info('deliveries')`)
	if err != nil {
		t.Fatalf("deliveries table_info: %v", err)
	}
	hasSeq := false
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatalf("scan column: %v", err)
		}
		if name == "seq" {
			hasSeq = true
		}
	}
	_ = rows.Close()
	if hasSeq {
		t.Fatalf("partial v8 DDL (deliveries.seq) was not rolled back")
	}
	var idx string
	if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_deliveries_agent_seq'`).Scan(&idx); err == nil {
		t.Fatalf("partial v8 index should not exist after rollback")
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM deliveries WHERE id = 'dlv_rollback'`).Scan(&status); err != nil {
		t.Fatalf("legacy row lost after rollback: %v", err)
	}
	if status != "queued" {
		t.Fatalf("legacy row status after rollback = %q, want queued (v8 normalization rolled back)", status)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf("pre-v8 migration .bak missing: %v", err)
	}
}

// TestMigrateV8ToV9PersonaSeeds upgrades a v8 database to v9 and verifies the
// new persona_templates table, its index, the 5 builtin seeds and that v8
// delivery data survives untouched.
func TestMigrateV8ToV9PersonaSeeds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	v8, err := openWithMigrations(path, migrations[:8])
	if err != nil {
		t.Fatalf("open v8 fixture: %v", err)
	}
	if v, _ := v8.SchemaVersion(); v != 8 {
		t.Fatalf("fixture version = %d, want 8", v)
	}
	if _, err := v8.Exec(`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, status, created_at, seq) VALUES ('dlv-v8', 'agent-a', 'room-1', '[]', 'followup', 'pending', '2026-01-01T00:00:00Z', 1)`); err != nil {
		t.Fatalf("seed v8 delivery: %v", err)
	}
	_ = v8.Close()

	db, err := openWithMigrations(path, migrations[:9])
	if err != nil {
		t.Fatalf("upgrade v8->v9: %v", err)
	}
	defer func() { _ = db.Close() }()
	if v, _ := db.SchemaVersion(); v != 9 {
		t.Fatalf("user_version = %d, want 9", v)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf("pre-v9 migration .bak missing: %v", err)
	}
	// v8 data is preserved.
	var seq int64
	if err := db.QueryRow(`SELECT seq FROM deliveries WHERE id = 'dlv-v8'`).Scan(&seq); err != nil || seq != 1 {
		t.Fatalf("v8 delivery after v9 = seq:%d err=%v, want seq:1", seq, err)
	}
	// Only the new table + index were added.
	var idx string
	if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_persona_templates_role'`).Scan(&idx); err != nil {
		t.Fatalf("idx_persona_templates_role missing: %v", err)
	}
	// Exactly 5 builtin platform seeds: 3 leader + 1 secretary + 1 niuma.
	var total, builtin, enabled, platform, leaders, secretaries, niumas int
	if err := db.QueryRow(`SELECT count(*), COALESCE(SUM(builtin),0), COALESCE(SUM(enabled),0), COALESCE(SUM(CASE WHEN created_by = 'platform' AND created_by_kind = 'platform' THEN 1 ELSE 0 END),0), COALESCE(SUM(CASE WHEN role = 'leader' THEN 1 ELSE 0 END),0), COALESCE(SUM(CASE WHEN role = 'secretary' THEN 1 ELSE 0 END),0), COALESCE(SUM(CASE WHEN role = 'niuma' THEN 1 ELSE 0 END),0) FROM persona_templates`).Scan(&total, &builtin, &enabled, &platform, &leaders, &secretaries, &niumas); err != nil {
		t.Fatalf("count persona_templates: %v", err)
	}
	if total != 5 || builtin != 5 || enabled != 5 || platform != 5 || leaders != 3 || secretaries != 1 || niumas != 1 {
		t.Fatalf("persona seeds = total:%d builtin:%d enabled:%d platform:%d leader:%d secretary:%d niuma:%d, want 5/5/5/5/3/1/1", total, builtin, enabled, platform, leaders, secretaries, niumas)
	}
	// Every seed from agents.PersonaSeeds() is present, with its fields and
	// platform provenance/timestamps.
	seeds := agents.PersonaSeeds()
	if len(seeds) != 5 {
		t.Fatalf("agents.PersonaSeeds() = %d seeds, want 5", len(seeds))
	}
	for _, s := range seeds {
		var name, description, body, role, createdBy, createdByKind, createdAt, updatedAt string
		var gotBuiltin, gotEnabled, sortOrder int
		err := db.QueryRow(`SELECT name, description, body, role, builtin, enabled, sort_order, created_by, created_by_kind, created_at, updated_at FROM persona_templates WHERE id = ?`, s.ID).Scan(
			&name, &description, &body, &role, &gotBuiltin, &gotEnabled, &sortOrder, &createdBy, &createdByKind, &createdAt, &updatedAt)
		if err != nil {
			t.Fatalf("seed %q missing after v9: %v", s.ID, err)
		}
		if name != s.Name || description != s.Description || body != s.Body || role != s.Role || sortOrder != s.SortOrder {
			t.Fatalf("seed %q mismatch: got name=%q role=%q sort=%d bodyLen=%d, want name=%q role=%q sort=%d bodyLen=%d", s.ID, name, role, sortOrder, len(body), s.Name, s.Role, s.SortOrder, len(s.Body))
		}
		if gotBuiltin != 1 || gotEnabled != 1 || createdBy != "platform" || createdByKind != "platform" {
			t.Fatalf("seed %q provenance = builtin:%d enabled:%d by:%q/%q", s.ID, gotBuiltin, gotEnabled, createdBy, createdByKind)
		}
		if body == "" || name == "" || createdAt == "" || updatedAt == "" {
			t.Fatalf("seed %q has empty field: name=%q bodyLen=%d createdAt=%q updatedAt=%q", s.ID, name, len(body), createdAt, updatedAt)
		}
	}
	// Default leader template id from agents points at a builtin leader seed.
	if agents.DefaultLeaderTemplateID == "" {
		t.Fatalf("agents.DefaultLeaderTemplateID is empty")
	}
	var defRole string
	var defBuiltin int
	if err := db.QueryRow(`SELECT role, builtin FROM persona_templates WHERE id = ?`, agents.DefaultLeaderTemplateID).Scan(&defRole, &defBuiltin); err != nil {
		t.Fatalf("default leader template %q missing: %v", agents.DefaultLeaderTemplateID, err)
	}
	if defRole != "leader" || defBuiltin != 1 {
		t.Fatalf("default leader template = role:%q builtin:%d, want leader/1", defRole, defBuiltin)
	}
	// The store listing is ordered by sort_order,id and reports the same 5.
	store := db.NewStore()
	all, err := store.ListPersonaTemplates(context.Background(), "", false)
	if err != nil || len(all) != 5 {
		t.Fatalf("ListPersonaTemplates after v9 = %d err=%v, want 5", len(all), err)
	}
	for i := 1; i < len(all); i++ {
		prev, cur := all[i-1], all[i]
		if prev.SortOrder > cur.SortOrder || (prev.SortOrder == cur.SortOrder && prev.ID > cur.ID) {
			t.Fatalf("persona templates not ordered by sort_order,id: %q(%d) before %q(%d)", prev.ID, prev.SortOrder, cur.ID, cur.SortOrder)
		}
	}
}

// TestMigrateV9ToV11ImagePool upgrades a v9 database and verifies the new
// image_pool table/index, the pre-migration snapshot, and that v9 data survives.
func TestMigrateV9ToV11ImagePool(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	v9, err := openWithMigrations(path, migrations[:9])
	if err != nil {
		t.Fatalf("open v9 fixture: %v", err)
	}
	if v, _ := v9.SchemaVersion(); v != 9 {
		t.Fatalf("fixture version = %d, want 9", v)
	}
	if _, err := v9.Exec(`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, status, created_at, seq) VALUES ('dlv-v9', 'agent-a', 'room-1', '[]', 'followup', 'pending', '2026-01-01T00:00:00Z', 1)`); err != nil {
		t.Fatalf("seed v9 delivery: %v", err)
	}
	_ = v9.Close()

	db, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade v9->v11: %v", err)
	}
	defer func() { _ = db.Close() }()
	if v, _ := db.SchemaVersion(); v != LatestVersion {
		t.Fatalf("user_version = %d, want %d", v, LatestVersion)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf("pre-v11 migration .bak missing: %v", err)
	}
	var seq int64
	if err := db.QueryRow(`SELECT seq FROM deliveries WHERE id = 'dlv-v9'`).Scan(&seq); err != nil || seq != 1 {
		t.Fatalf("v9 delivery after v11 = seq:%d err=%v, want 1", seq, err)
	}
	var got string
	if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE name = 'image_pool'`).Scan(&got); err != nil {
		t.Fatalf("image_pool missing after v11: %v", err)
	}
	var idx string
	if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'index' AND name = 'idx_image_pool_room'`).Scan(&idx); err != nil {
		t.Fatalf("idx_image_pool_room missing: %v", err)
	}
}

// TestSeedPlatformPersonasIdempotentAndNonDestructive verifies re-seeding is
// idempotent, never overwrites an existing (boss-touched) builtin row, and
// re-adds a missing builtin after schema >= 9.
func TestSeedPlatformPersonasIdempotentAndNonDestructive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	seeds := agents.PersonaSeeds()
	if len(seeds) != 5 {
		t.Fatalf("agents.PersonaSeeds() = %d seeds, want 5", len(seeds))
	}
	if err := db.seedPlatformPersonas(); err != nil {
		t.Fatalf("repeat seed: %v", err)
	}

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM persona_templates`).Scan(&count); err != nil || count != 5 {
		t.Fatalf("count after repeat seed = %d err=%v, want 5", count, err)
	}

	// Existing rows are never overwritten: simulate a locally modified builtin
	// (app makes builtins read-only, but the store must still not clobber them).
	target := seeds[0]
	if _, err := db.Exec(`UPDATE persona_templates SET name = 'LOCAL NAME', body = 'LOCAL BODY', enabled = 0 WHERE id = ?`, target.ID); err != nil {
		t.Fatalf("mutate builtin: %v", err)
	}
	if err := db.seedPlatformPersonas(); err != nil {
		t.Fatalf("seed after mutate: %v", err)
	}
	var name, body string
	var enabled int
	if err := db.QueryRow(`SELECT name, body, enabled FROM persona_templates WHERE id = ?`, target.ID).Scan(&name, &body, &enabled); err != nil {
		t.Fatalf("read mutated builtin: %v", err)
	}
	if name != "LOCAL NAME" || body != "LOCAL BODY" || enabled != 0 {
		t.Fatalf("seed overwrote existing row: name=%q body=%q enabled=%d", name, body, enabled)
	}

	// Missing builtins are re-seeded (schema >= 9 补种).
	missing := seeds[len(seeds)-1]
	if _, err := db.Exec(`DELETE FROM persona_templates WHERE id = ?`, missing.ID); err != nil {
		t.Fatalf("delete builtin: %v", err)
	}
	_ = db.Close()
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	if err := reopened.QueryRow(`SELECT body FROM persona_templates WHERE id = ?`, missing.ID).Scan(&body); err != nil {
		t.Fatalf("missing builtin %q not re-seeded on Open: %v", missing.ID, err)
	}
	if body != missing.Body {
		t.Fatalf("re-seeded builtin %q body mismatch", missing.ID)
	}
	if err := reopened.QueryRow(`SELECT count(*) FROM persona_templates`).Scan(&count); err != nil || count != 5 {
		t.Fatalf("count after reopen = %d err=%v, want 5", count, err)
	}
}

// TestV9MigrationFailureRollsBack makes sure a failing v9 script leaves the DB
// at v8 with no partial persona_templates table and v8 data intact.
func TestV9MigrationFailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	v8, err := openWithMigrations(path, migrations[:8])
	if err != nil {
		t.Fatalf("open v8 fixture: %v", err)
	}
	if _, err := v8.Exec(`INSERT INTO deliveries (id, agent_id, room_id, message_ids, requested_mode, status, created_at, seq) VALUES ('dlv_rollback9', 'agent-a', 'room-1', '[]', 'followup', 'pending', '2026-01-01T00:00:00Z', 1)`); err != nil {
		t.Fatalf("seed v8 delivery: %v", err)
	}
	_ = v8.Close()

	broken := append([]migration{}, migrations[:8]...)
	broken = append(broken, migration{version: 9, name: "broken v9", sql: "CREATE TABLE persona_templates (id TEXT PRIMARY KEY); CREATE INDEX idx_persona_templates_role ON persona_templates(no_such_column);"})
	if _, err := openWithMigrations(path, broken); err == nil {
		t.Fatalf("expected broken v9 migration to fail")
	}
	db, err := openWithMigrations(path, migrations[:8])
	if err != nil {
		t.Fatalf("reopen after failed v9: %v", err)
	}
	defer func() { _ = db.Close() }()
	if v, _ := db.SchemaVersion(); v != 8 {
		t.Fatalf("user_version after failed v9 = %d, want 8", v)
	}
	var tbl string
	if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'persona_templates'`).Scan(&tbl); err == nil {
		t.Fatalf("partial v9 persona_templates table was not rolled back")
	}
	var seq int64
	if err := db.QueryRow(`SELECT seq FROM deliveries WHERE id = 'dlv_rollback9'`).Scan(&seq); err != nil || seq != 1 {
		t.Fatalf("v8 delivery lost after v9 rollback: seq=%d err=%v", seq, err)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf("pre-v9 migration .bak missing: %v", err)
	}
}

func TestMigrationFailureRollsBackAndKeepsVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	failing := append([]migration{}, migrations[:6]...)
	failing = append(failing, migration{version: 7, name: "broken", sql: "CREATE TABLE partial_ok (id TEXT); THIS IS NOT SQL"})
	if _, err := openWithMigrations(path, failing); err == nil {
		t.Fatalf("expected broken v7 migration to fail")
	}
	// Reopen at the unchanged v6 version (no v7 applied) and inspect.
	db, err := openWithMigrations(path, migrations[:6])
	if err != nil {
		t.Fatalf("reopen after failed migration: %v", err)
	}
	defer func() { _ = db.Close() }()
	if v, _ := db.SchemaVersion(); v != 6 {
		t.Fatalf("user_version after failed migration = %d, want 6", v)
	}
	if _, err := db.Exec(`SELECT count(*) FROM agent_sites`); err == nil {
		t.Fatalf("partial DDL from failed migration was not rolled back")
	}
}

func TestOpenRejectsNewerSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	db, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := db.Exec(`PRAGMA user_version = 99`); err != nil {
		t.Fatalf("bump user_version: %v", err)
	}
	_ = db.Close()
	_, err = Open(path)
	if err == nil {
		t.Fatalf("Open should reject user_version > LatestVersion")
	}
	if !strings.Contains(err.Error(), "newer than supported") {
		t.Fatalf("unexpected newer-schema error: %v", err)
	}
}

// TestRetiredBossCommunicationLegacyRowCleanup pins both sides of the
// boss-communication → managing-up rename cleanup: a legacy platform row under
// the old id is removed on open, while a user-created (leader) row that reuses
// the old id is not touched (only created_by_kind='platform' is deleted).
func TestRetiredBossCommunicationLegacyRowCleanup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	first, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	const insertSkill = `INSERT INTO skills (id, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`
	// Legacy platform row under the pre-rename id (was default-selected).
	if _, err := first.Exec(insertSkill, "boss-communication", "与 boss 沟通", "旧描述", "旧正文", "platform", "platform", 1); err != nil {
		t.Fatalf("insert legacy platform boss-communication: %v", err)
	}
	_ = first.Close()

	second, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	var n, platform, defaults int
	_ = second.QueryRow(`SELECT count(*) FROM skills WHERE id = 'boss-communication'`).Scan(&n)
	_ = second.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&platform)
	_ = second.QueryRow(`SELECT count(*) FROM skills WHERE default_selected = 1 AND enabled = 1`).Scan(&defaults)
	if n != 0 || platform != 7 || defaults != 6 {
		t.Fatalf("after cleanup boss-communication=%d platform=%d defaults=%d, want 0/7/6", n, platform, defaults)
	}
	// A leader-created skill reusing the old id is user data and must survive.
	if _, err := second.Exec(insertSkill, "boss-communication", "Leader 自建沟通", "leader 自建", "leader body", "leader-a", "leader", 0); err != nil {
		t.Fatalf("insert leader boss-communication: %v", err)
	}
	_ = second.Close()

	third, err := Open(path)
	if err != nil {
		t.Fatalf("third open: %v", err)
	}
	defer func() { _ = third.Close() }()
	var kind, name string
	if err := third.QueryRow(`SELECT created_by_kind, name FROM skills WHERE id = 'boss-communication'`).Scan(&kind, &name); err != nil {
		t.Fatalf("leader-created boss-communication lost during cleanup: %v", err)
	}
	if kind != "leader" || name != "Leader 自建沟通" {
		t.Fatalf("leader-created boss-communication = kind:%q name:%q", kind, name)
	}
	_ = third.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&platform)
	_ = third.QueryRow(`SELECT count(*) FROM skills WHERE default_selected = 1 AND enabled = 1`).Scan(&defaults)
	if platform != 7 || defaults != 6 {
		t.Fatalf("after user-row reopen platform=%d defaults=%d, want 7/6", platform, defaults)
	}
}
