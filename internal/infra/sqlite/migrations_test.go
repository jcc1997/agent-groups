package sqlite

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if LatestVersion != 8 {
		t.Fatalf("LatestVersion = %d, want 8", LatestVersion)
	}

	// 26 regular tables + kb_fts (virtual); exclude FTS shadow tables.
	var count int
	err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'kb_fts_%'`).Scan(&count)
	if err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if count != 27 {
		t.Fatalf("table count = %d, want 27 (26 regular + kb_fts)", count)
	}

	for _, name := range []string{"meta", "access_tokens", "projects", "requirements", "tasks", "task_notes", "rooms", "room_members", "messages", "threads", "thread_followers", "cursors", "deliveries", "notices", "acceptances", "agents", "agent_configs", "agent_config_audits", "kb_fts", "audit_log", "outbox", "skills", "nodes", "node_join_tokens", "agent_sites", "meeting_participants", "meetings"} {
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
	// M6.5 / schema v8: deliveries.seq.
	deliveries := columns("deliveries")
	if !deliveries["seq"] {
		t.Fatalf("deliveries missing column %q", "seq")
	}

	for _, idx := range []string{"idx_agent_sites_room", "idx_rooms_boss_singleton", "idx_agents_singleton_secretary", "idx_meetings_status", "idx_messages_decision_ref", "idx_deliveries_agent_seq"} {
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

func TestSkillsV7Seed(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&count); err != nil {
		t.Fatalf("count skills: %v", err)
	}
	if count != 9 {
		t.Fatalf("platform skills = %d, want 9", count)
	}
	var defaults int
	if err := db.QueryRow(`SELECT count(*) FROM skills WHERE default_selected = 1 AND enabled = 1`).Scan(&defaults); err != nil {
		t.Fatalf("count defaults: %v", err)
	}
	if defaults != 5 {
		t.Fatalf("default selected skills = %d, want 5", defaults)
	}
	for _, id := range []string{"platform-model", "boss-alignment", "team-delivery", "task-execution", "team-roles"} {
		var found string
		if err := db.QueryRow(`SELECT id FROM skills WHERE id = ? AND default_selected = 1`, id).Scan(&found); err != nil {
			t.Fatalf("default skill %q missing: %v", id, err)
		}
	}
	var dutyName string
	var dutyDefault, dutyEnabled int
	if err := db.QueryRow(`SELECT name, default_selected, enabled FROM skills WHERE id = 'secretary-duty'`).Scan(&dutyName, &dutyDefault, &dutyEnabled); err != nil {
		t.Fatalf("secretary-duty seed missing: %v", err)
	}
	if dutyName != "秘书职责" || dutyDefault != 0 || dutyEnabled != 1 {
		t.Fatalf("secretary-duty seed = name:%q default:%d enabled:%d", dutyName, dutyDefault, dutyEnabled)
	}
	var body string
	if err := db.QueryRow(`SELECT body FROM skills WHERE id = 'platform-model'`).Scan(&body); err != nil || len(body) == 0 {
		t.Fatalf("seeded body missing: %q err=%v", body, err)
	}
	for id, wantName := range map[string]string{
		"platform-model": "平台模型", "boss-alignment": "老板对齐",
		"team-delivery": "团队交付", "task-execution": "任务执行",
		"git-workflow": "Git 工作流", "requirement-design": "需求设计",
		"team-roles": "团队角色", "review-practice": "评审实践",
		"secretary-duty": "秘书职责",
	} {
		var name string
		if err := db.QueryRow(`SELECT name FROM skills WHERE id = ?`, id).Scan(&name); err != nil {
			t.Fatalf("skill %q missing: %v", id, err)
		}
		if name != wantName {
			t.Fatalf("skill %q name = %q, want %q", id, name, wantName)
		}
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

// TestMigrateV6ToV8Mechanical covers the v7 migration path (kind remap, site
// backfill, drop tables, kept rows) followed by the v8 delivery-seq migration.
func TestMigrateV6ToV8Mechanical(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hub.db")
	seedV6Fixture(t, path)

	db, err := Open(path)
	if err != nil {
		t.Fatalf("upgrade v6->v8: %v", err)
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

	// 9 platform skills / 5 defaults after upgrade (secretary-duty appended only).
	var skills, defaults int
	_ = db.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&skills)
	_ = db.QueryRow(`SELECT count(*) FROM skills WHERE default_selected = 1 AND enabled = 1`).Scan(&defaults)
	if skills != 9 || defaults != 5 {
		t.Fatalf("skills after upgrade = %d, defaults = %d; want 9/5", skills, defaults)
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

func TestMigrateV1ToV8(t *testing.T) {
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
		t.Fatalf("open v1->v8: %v", err)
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

// TestMigrateV7ToV8BackfillAndUnique seeds a v7 DB with legacy delivery rows
// (mixed queued/sent/applied/failed, out-of-order and tied created_at) and
// verifies schema v8's per-agent seq backfill, status normalization, preserved
// columns and the (agent_id, seq) unique index.
func TestMigrateV7ToV8BackfillAndUnique(t *testing.T) {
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
		t.Fatalf("upgrade v7->v8: %v", err)
	}
	defer func() { _ = db.Close() }()
	if v, _ := db.SchemaVersion(); v != 8 {
		t.Fatalf("user_version = %d, want 8", v)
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

	// v8 adds no tables and does not touch skills seeding.
	var tables, skills, defaults int
	_ = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'kb_fts_%'`).Scan(&tables)
	_ = db.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&skills)
	_ = db.QueryRow(`SELECT count(*) FROM skills WHERE default_selected = 1 AND enabled = 1`).Scan(&defaults)
	if tables != 27 || skills != 9 || defaults != 5 {
		t.Fatalf("after v8 tables=%d skills=%d defaults=%d, want 27/9/5", tables, skills, defaults)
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
