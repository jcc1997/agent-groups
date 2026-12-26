package sqlite

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"agent-groups/internal/domain/agents"
)

func TestOpenFreshIsVersion100(t *testing.T) {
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
	if BaseVersion != 100 || LatestVersion != 100 {
		t.Fatalf("BaseVersion=%d LatestVersion=%d, want 100/100", BaseVersion, LatestVersion)
	}

	// 29 regular tables + kb_fts (virtual); exclude FTS shadow tables.
	var count int
	err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'kb_fts_%'`).Scan(&count)
	if err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if count != 31 {
		t.Fatalf("table count = %d, want 31 (30 regular + kb_fts)", count)
	}

	for _, name := range []string{"meta", "access_tokens", "projects", "issues", "tasks", "task_notes", "rooms", "room_members", "messages", "request_decisions", "threads", "thread_followers", "cursors", "deliveries", "notices", "acceptances", "agents", "agent_configs", "agent_config_audits", "agent_error_events", "kb_fts", "audit_log", "outbox", "skills", "nodes", "node_join_tokens", "agent_sites", "meeting_participants", "meetings", "persona_templates", "image_pool"} {
		var found string
		if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE name = ?`, name).Scan(&found); err != nil {
			t.Fatalf("table %q missing: %v", name, err)
		}
	}
	for _, dropped := range []string{"todos", "boss_memories", "subscriptions", "containers", "images", "container_execs"} {
		var name string
		err := db.QueryRow(`SELECT name FROM sqlite_master WHERE name = ?`, dropped).Scan(&name)
		if err == nil {
			t.Fatalf("legacy table %q should be gone", dropped)
		}
		if err != sql.ErrNoRows {
			t.Fatalf("lookup dropped table %q: %v", dropped, err)
		}
	}
}

func TestSchemaColumnsAndIndexes(t *testing.T) {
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
	for _, c := range []string{"id", "room_id", "title", "agenda", "created_by", "project_id", "issue_id", "status", "created_at", "confirmed_at", "confirmed_by", "closed_at", "closed_by", "minutes", "decisions", "unresolved"} {
		if !meetings[c] {
			t.Fatalf("meetings missing column %q", c)
		}
	}
	if meetings["leader_id"] {
		t.Fatalf("meetings.leader_id should not exist")
	}
	audit := columns("audit_log")
	for _, c := range []string{"delegated_by", "source_room_id", "source_message_id"} {
		if !audit[c] {
			t.Fatalf("audit_log missing column %q", c)
		}
	}
	issues := columns("issues")
	for _, c := range []string{"number", "priority", "track", "waiting_on_issue_id", "frame", "archived_at"} {
		if !issues[c] {
			t.Fatalf("issues missing column %q", c)
		}
	}
	projects := columns("projects")
	for _, c := range []string{"repo_url", "default_branch", "node_id", "directory", "playbook"} {
		if !projects[c] {
			t.Fatalf("projects missing column %q", c)
		}
	}
	if projects["container_config"] {
		t.Fatalf("projects.container_config should be gone")
	}
	agentsCols := columns("agents")
	for _, c := range []string{"node_id", "model", "session_id"} {
		if !agentsCols[c] {
			t.Fatalf("agents missing column %q", c)
		}
	}
	// deliveries.seq; failure_class and requeued_at (manual requeue budget epoch).
	deliveries := columns("deliveries")
	for _, c := range []string{"seq", "failure_class", "requeued_at"} {
		if !deliveries[c] {
			t.Fatalf("deliveries missing column %q", c)
		}
	}
	acceptances := columns("acceptances")
	if !acceptances["issue_ids"] {
		t.Fatalf("acceptances missing column issue_ids")
	}
	// persona_templates.
	personas := columns("persona_templates")
	for _, c := range []string{"id", "name", "description", "body", "role", "builtin", "enabled", "sort_order", "created_by", "created_by_kind", "created_at", "updated_at"} {
		if !personas[c] {
			t.Fatalf("persona_templates missing column %q", c)
		}
	}
	pool := columns("image_pool")
	for _, c := range []string{"id", "sha256", "size", "content_type", "created_by", "room_id", "message_id", "created_at"} {
		if !pool[c] {
			t.Fatalf("image_pool missing column %q", c)
		}
	}

	for _, idx := range []string{"idx_agent_sites_room", "idx_rooms_boss_singleton", "idx_agents_singleton_cos", "idx_meetings_status", "idx_messages_decision_ref", "idx_deliveries_agent_seq", "idx_persona_templates_role", "idx_image_pool_room"} {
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
	var skills, personas int
	_ = second.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&skills)
	_ = second.QueryRow(`SELECT count(*) FROM persona_templates`).Scan(&personas)
	if skills != len(agents.BuiltinSkills) || personas != 5 {
		t.Fatalf("after reopen skills=%d personas=%d, want %d/5", skills, personas, len(agents.BuiltinSkills))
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
func TestSchemaCommentsHaveNoSemicolons(t *testing.T) {
	check := func(label, script string) {
		for i, line := range strings.Split(script, "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "--") && strings.Contains(trimmed, ";") {
				t.Fatalf("%s line %d: ';' inside SQL comment breaks splitStatements: %q", label, i+1, trimmed)
			}
		}
	}
	check("schema.sql", schemaSQL)
	for _, m := range migrations {
		check("migration v"+strconv.Itoa(m.version), m.sql)
	}
}

// TestAfterReleaseMigrations covers the append-only mechanism reserved for
// releases after v100: pending migrations apply in order, a failing one rolls
// back completely, and earlier data survives.
func TestAfterReleaseMigrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	m101 := migration{version: 101, name: "add extra table", sql: "CREATE TABLE extra (id TEXT PRIMARY KEY);"}
	m102 := migration{version: 102, name: "add extra flag", sql: "ALTER TABLE extra ADD COLUMN flag INTEGER NOT NULL DEFAULT 0;"}
	broken := migration{version: 103, name: "broken", sql: "CREATE TABLE partial_ok (id TEXT); THIS IS NOT SQL"}

	db, err := openWithMigrations(path, []migration{m101})
	if err != nil {
		t.Fatalf("fresh open with v101: %v", err)
	}
	if v, _ := db.SchemaVersion(); v != 101 {
		t.Fatalf("user_version = %d, want 101", v)
	}
	var projects int
	if err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='projects'`).Scan(&projects); err != nil || projects != 1 {
		t.Fatalf("base schema missing after fresh open with migration: count=%d err=%v", projects, err)
	}
	if _, err := db.Exec(`INSERT INTO extra (id) VALUES ('x')`); err != nil {
		t.Fatalf("extra table insert: %v", err)
	}
	_ = db.Close()

	db, err = openWithMigrations(path, []migration{m101, m102})
	if err != nil {
		t.Fatalf("upgrade to v102: %v", err)
	}
	if v, _ := db.SchemaVersion(); v != 102 {
		t.Fatalf("user_version = %d, want 102", v)
	}
	var flag int
	if err := db.QueryRow(`SELECT flag FROM extra WHERE id = 'x'`).Scan(&flag); err != nil || flag != 0 {
		t.Fatalf("extra row after v102 = flag:%d err=%v", flag, err)
	}
	_ = db.Close()

	if _, err := openWithMigrations(path, []migration{m101, m102, broken}); err == nil {
		t.Fatalf("expected broken v103 migration to fail")
	}
	db, err = openWithMigrations(path, []migration{m101, m102})
	if err != nil {
		t.Fatalf("reopen after failed v103: %v", err)
	}
	defer func() { _ = db.Close() }()
	if v, _ := db.SchemaVersion(); v != 102 {
		t.Fatalf("user_version after failed v103 = %d, want 102", v)
	}
	var partial string
	if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='partial_ok'`).Scan(&partial); err == nil {
		t.Fatalf("partial table from failed migration was not rolled back")
	}
	var gotFlag int
	if err := db.QueryRow(`SELECT flag FROM extra WHERE id = 'x'`).Scan(&gotFlag); err != nil || gotFlag != 0 {
		t.Fatalf("v102 data lost after failed v103: flag=%d err=%v", gotFlag, err)
	}
}

func TestSkillsSeedFresh(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&count); err != nil {
		t.Fatalf("count skills: %v", err)
	}
	if count != len(agents.BuiltinSkills) || count != 9 {
		t.Fatalf("platform skills = %d, want 9 prompt-v10 builtins", count)
	}
	var total int
	if err := db.QueryRow(`SELECT count(*) FROM skills`).Scan(&total); err != nil {
		t.Fatalf("count all skills: %v", err)
	}
	if total != 9 {
		t.Fatalf("fresh DB skills = %d, want only the 9 platform builtins", total)
	}
	var defaults int
	if err := db.QueryRow(`SELECT count(*) FROM skills WHERE default_selected = 1 AND enabled = 1`).Scan(&defaults); err != nil {
		t.Fatalf("count defaults: %v", err)
	}
	if defaults != len(agents.DefaultLeaderSkillIDs) || defaults != 3 {
		t.Fatalf("default selected skills = %d, want 3 (leader defaults)", defaults)
	}
	leaderDefault := map[string]bool{}
	for _, id := range agents.DefaultLeaderSkillIDs {
		leaderDefault[id] = true
		var found string
		if err := db.QueryRow(`SELECT id FROM skills WHERE id = ? AND default_selected = 1 AND enabled = 1`, id).Scan(&found); err != nil {
			t.Fatalf("default leader skill %q missing: %v", id, err)
		}
	}
	for _, id := range agents.BuiltinSkills {
		if leaderDefault[id] {
			continue
		}
		var def, enabled int
		if err := db.QueryRow(`SELECT default_selected, enabled FROM skills WHERE id = ?`, id).Scan(&def, &enabled); err != nil {
			t.Fatalf("skill %q missing: %v", id, err)
		}
		if def != 0 || enabled != 1 {
			t.Fatalf("skill %q = default:%d enabled:%d, want 0/1", id, def, enabled)
		}
	}
	// All old builtins (including run-a-track) and earlier retired ids stay absent.
	retired := []string{
		"platform-model", "managing-up", "team-delivery", "task-execution", "task-framing",
		"project-playbook", "review-practice", "run-a-track",
		"boss-alignment", "team-roles", "cos-duty", "git-workflow", "issue-design", "boss-communication",
	}
	for _, id := range retired {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM skills WHERE id = ?`, id).Scan(&n); err != nil || n != 0 {
			t.Fatalf("retired skill %q seeded (n=%d err=%v)", id, n, err)
		}
	}
	wantNames := map[string]string{
		"chat-requirements": "聊需求",
		"kickoff-project":   "立项开工",
		"talk-to-leaders":   "和 Leader 沟通",
		"review-frame":      "看 Frame 和验收",
		"show-boss-page":    "带 Boss 看页面",
		"write-frame":       "写 Frame",
		"advance-issue":     "推进 issue",
		"lead-niuma":        "带 Niuma",
		"do-task":           "做 task",
	}
	for id, wantName := range wantNames {
		var name, desc, body string
		if err := db.QueryRow(`SELECT name, description, body FROM skills WHERE id = ?`, id).Scan(&name, &desc, &body); err != nil {
			t.Fatalf("skill %q missing: %v", id, err)
		}
		if name != wantName {
			t.Fatalf("skill %q name = %q, want %q", id, name, wantName)
		}
		if desc == "" || strings.HasPrefix(desc, "**") || strings.Contains(desc, "**目标") || strings.Contains(desc, "**Goal") {
			t.Fatalf("skill %q description = %q", id, desc)
		}
		if body == "" || strings.HasPrefix(body, "# ") {
			t.Fatalf("skill %q body missing or kept H1: %q", id, body)
		}
	}
	for _, id := range agents.BuiltinSkills {
		var body string
		if err := db.QueryRow(`SELECT body FROM skills WHERE id = ?`, id).Scan(&body); err != nil {
			t.Fatalf("seeded body %q missing: %v", id, err)
		}
		_, canonical := agents.SkillContent(id)
		if body != canonical {
			t.Fatalf("seeded body %q differs from embedded canonical", id)
		}
	}
}

// Skills are seeded once (marker recorded): reopening never deletes, repairs
// or re-adds rows, including rows the boss removed.
func TestSkillsSeedDoesNotTouchExistingRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	first, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := first.Exec(`UPDATE skills SET name = 'WRITE-FRAME-RENAMED' WHERE id = 'write-frame'`); err != nil {
		t.Fatalf("simulate boss rename: %v", err)
	}
	if _, err := first.Exec(`DELETE FROM skills WHERE id = 'do-task'`); err != nil {
		t.Fatalf("delete builtin: %v", err)
	}
	if _, err := first.Exec(`INSERT INTO skills (id, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)
		VALUES ('managing-up', 'Leader 自建旧名', 'leader 自建', 'leader body', 'leader-a', 'leader', 0, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert user skill: %v", err)
	}
	_ = first.Close()

	second, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer func() { _ = second.Close() }()
	var total int
	if err := second.QueryRow(`SELECT count(*) FROM skills`).Scan(&total); err != nil {
		t.Fatalf("count skills: %v", err)
	}
	if total != 9 {
		t.Fatalf("skills after reopen = %d, want 9 (8 remaining builtins + 1 user skill)", total)
	}
	var name string
	if err := second.QueryRow(`SELECT name FROM skills WHERE id = 'write-frame'`).Scan(&name); err != nil || name != "WRITE-FRAME-RENAMED" {
		t.Fatalf("write-frame name = %q err=%v, want untouched renamed value", name, err)
	}
	var deleted int
	if err := second.QueryRow(`SELECT count(*) FROM skills WHERE id = 'do-task'`).Scan(&deleted); err != nil || deleted != 0 {
		t.Fatalf("deleted builtin do-task came back: %d err=%v", deleted, err)
	}
	var kind string
	if err := second.QueryRow(`SELECT created_by_kind FROM skills WHERE id = 'managing-up'`).Scan(&kind); err != nil || kind != "leader" {
		t.Fatalf("user skill managing-up = %q err=%v, want leader", kind, err)
	}
}

// TestSkillsSeedMarkerPreventsResurrectionAfterDeletingAll protects the seed
// marker contract: once recorded, deleting every skill (including all nine
// builtins) must not resurrect them on reopen; user-created rows stay intact;
// a legacy database with no marker and count==0 still seeds the nine builtins.
func TestSkillsSeedMarkerPreventsResurrectionAfterDeletingAll(t *testing.T) {
	t.Run("all deleted stays empty after reopen", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "hub.db")
		first, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, err := first.Exec(`DELETE FROM skills`); err != nil {
			t.Fatalf("delete all skills: %v", err)
		}
		var marker string
		if err := first.QueryRow(`SELECT value FROM meta WHERE key = ?`, platformSkillsSeedKey).Scan(&marker); err != nil || marker != platformSkillsSeedVersion {
			t.Fatalf("seed marker after fresh open = %q err=%v, want %q", marker, err, platformSkillsSeedVersion)
		}
		_ = first.Close()

		second, err := Open(path)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		defer func() { _ = second.Close() }()
		var total int
		if err := second.QueryRow(`SELECT count(*) FROM skills`).Scan(&total); err != nil {
			t.Fatalf("count skills: %v", err)
		}
		if total != 0 {
			t.Fatalf("skills after deleting all and reopening = %d, want 0 (marker must block resurrection)", total)
		}
	})

	t.Run("user skill preserved with builtins deleted", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "hub.db")
		first, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, err := first.Exec(`DELETE FROM skills`); err != nil {
			t.Fatalf("delete all skills: %v", err)
		}
		if _, err := first.Exec(`INSERT INTO skills (id, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)
			VALUES ('user-only', '用户自建', 'user', 'user body', 'leader-a', 'leader', 0, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
			t.Fatalf("insert user skill: %v", err)
		}
		_ = first.Close()

		second, err := Open(path)
		if err != nil {
			t.Fatalf("reopen: %v", err)
		}
		defer func() { _ = second.Close() }()
		var total, platform int
		if err := second.QueryRow(`SELECT count(*) FROM skills`).Scan(&total); err != nil {
			t.Fatalf("count skills: %v", err)
		}
		if err := second.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&platform); err != nil {
			t.Fatalf("count platform skills: %v", err)
		}
		if total != 1 || platform != 0 {
			t.Fatalf("after reopen total=%d platform=%d, want 1/0 (user skill only)", total, platform)
		}
		var kind string
		if err := second.QueryRow(`SELECT created_by_kind FROM skills WHERE id = 'user-only'`).Scan(&kind); err != nil || kind != "leader" {
			t.Fatalf("user skill user-only = kind:%q err=%v, want leader", kind, err)
		}
	})

	t.Run("legacy no-marker empty table still seeds", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "hub.db")
		first, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if _, err := first.Exec(`DELETE FROM skills`); err != nil {
			t.Fatalf("delete all skills: %v", err)
		}
		if _, err := first.Exec(`DELETE FROM meta WHERE key = ?`, platformSkillsSeedKey); err != nil {
			t.Fatalf("clear seed marker: %v", err)
		}
		_ = first.Close()

		second, err := Open(path)
		if err != nil {
			t.Fatalf("reopen legacy empty: %v", err)
		}
		defer func() { _ = second.Close() }()
		var total, platform int
		if err := second.QueryRow(`SELECT count(*) FROM skills`).Scan(&total); err != nil {
			t.Fatalf("count skills: %v", err)
		}
		if err := second.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&platform); err != nil {
			t.Fatalf("count platform skills: %v", err)
		}
		if total != 9 || platform != 9 {
			t.Fatalf("legacy no-marker empty table after reopen total=%d platform=%d, want 9/9", total, platform)
		}
	})
}

// TestSkillsSeedUpgradesLegacyPlatformRows simulates a pre-prompt-v10 database:
// the legacy platform-owned rows are retired, user-created rows are kept, the
// nine new builtins are seeded once, and old rows never resurrect on reopen.
func TestSkillsSeedUpgradesLegacyPlatformRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub.db")
	first, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := first.Exec(`DELETE FROM skills`); err != nil {
		t.Fatalf("clear skills: %v", err)
	}
	oldPlatform := []string{"platform-model", "managing-up", "team-delivery", "task-execution", "task-framing", "project-playbook", "review-practice", "run-a-track"}
	for i, id := range oldPlatform {
		if _, err := first.Exec(`INSERT INTO skills (id, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)
			VALUES (?, ?, 'legacy', 'legacy body', 'platform', 'platform', ?, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
			id, "旧技能 "+id, boolIntLegacy(i == 0)); err != nil {
			t.Fatalf("insert legacy platform skill %q: %v", id, err)
		}
	}
	// A user-created row with a legacy id and a custom row must both survive.
	if _, err := first.Exec(`INSERT INTO skills (id, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)
		VALUES ('git-workflow', 'Leader 自建 Git', 'leader 自建', 'leader body', 'leader-a', 'leader', 0, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert user legacy-id skill: %v", err)
	}
	if _, err := first.Exec(`INSERT INTO skills (id, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)
		VALUES ('my-skill', 'CoS 自建', 'cos 自建', 'cos body', 'cos', 'cos', 0, 1, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatalf("insert user custom skill: %v", err)
	}
	if _, err := first.Exec(`DELETE FROM meta WHERE key = ?`, platformSkillsSeedKey); err != nil {
		t.Fatalf("clear seed marker: %v", err)
	}
	_ = first.Close()

	second, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade open: %v", err)
	}
	var total, platform int
	if err := second.QueryRow(`SELECT count(*) FROM skills`).Scan(&total); err != nil {
		t.Fatalf("count skills: %v", err)
	}
	if err := second.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&platform); err != nil {
		t.Fatalf("count platform skills: %v", err)
	}
	if total != 11 || platform != 9 {
		t.Fatalf("after upgrade total=%d platform=%d, want 11/9 (9 new + 2 user)", total, platform)
	}
	for _, id := range oldPlatform {
		var n int
		if err := second.QueryRow(`SELECT count(*) FROM skills WHERE id = ? AND created_by_kind = 'platform'`, id).Scan(&n); err != nil || n != 0 {
			t.Fatalf("legacy platform skill %q survived upgrade (n=%d err=%v)", id, n, err)
		}
	}
	for _, id := range agents.BuiltinSkills {
		var kind string
		if err := second.QueryRow(`SELECT created_by_kind FROM skills WHERE id = ?`, id).Scan(&kind); err != nil || kind != "platform" {
			t.Fatalf("new builtin %q after upgrade = kind:%q err=%v, want platform", id, kind, err)
		}
	}
	for _, tc := range []struct{ id, kind string }{{"git-workflow", "leader"}, {"my-skill", "cos"}} {
		var got string
		if err := second.QueryRow(`SELECT created_by_kind FROM skills WHERE id = ?`, tc.id).Scan(&got); err != nil || got != tc.kind {
			t.Fatalf("user skill %q after upgrade = %q err=%v, want %q", tc.id, got, err, tc.kind)
		}
	}
	_ = second.Close()

	// Reopen: old platform rows never resurrect and the upgrade is idempotent.
	third, err := Open(path)
	if err != nil {
		t.Fatalf("reopen after upgrade: %v", err)
	}
	defer func() { _ = third.Close() }()
	var totalAgain, oldCount int
	if err := third.QueryRow(`SELECT count(*) FROM skills`).Scan(&totalAgain); err != nil {
		t.Fatalf("count skills after reopen: %v", err)
	}
	if err := third.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform' AND id IN ('platform-model','managing-up','team-delivery','task-execution','task-framing','project-playbook','review-practice','run-a-track')`).Scan(&oldCount); err != nil {
		t.Fatalf("count legacy platform rows after reopen: %v", err)
	}
	if totalAgain != 11 || oldCount != 0 {
		t.Fatalf("after reopen total=%d legacyPlatform=%d, want 11/0", totalAgain, oldCount)
	}
}

func boolIntLegacy(v bool) int {
	if v {
		return 1
	}
	return 0
}

// TestSeedPlatformPersonasIdempotentAndNonDestructive verifies re-seeding is
// idempotent, never overwrites an existing (boss-touched) builtin row, and
// re-adds a missing builtin.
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

	// Missing builtins are re-seeded.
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

func TestMigrationListValidation(t *testing.T) {
	cases := []struct {
		name string
		migs []migration
		want string
	}{
		{
			name: "base version entry",
			migs: []migration{{version: BaseVersion, name: "base", sql: "CREATE TABLE x (id TEXT);"}},
			want: "after base v100",
		},
		{
			name: "below base",
			migs: []migration{{version: 99, name: "old", sql: "CREATE TABLE x (id TEXT);"}},
			want: "after base v100",
		},
		{
			name: "descending",
			migs: []migration{
				{version: 102, name: "v102", sql: "CREATE TABLE y (id TEXT);"},
				{version: 101, name: "v101", sql: "CREATE TABLE x (id TEXT);"},
			},
			want: "strictly ascending",
		},
		{
			name: "duplicate",
			migs: []migration{
				{version: 101, name: "v101", sql: "CREATE TABLE x (id TEXT);"},
				{version: 101, name: "v101 again", sql: "CREATE TABLE y (id TEXT);"},
			},
			want: "strictly ascending",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "hub.db")
			if _, err := openWithMigrations(path, tc.migs); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("openWithMigrations error = %v, want containing %q", err, tc.want)
			}
			if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("invalid migration list touched the database path: err=%v", err)
			}
		})
	}
}
