package sqlite

import (
	"os"
	"path/filepath"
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

	// 30 regular tables + kb_fts (virtual); exclude FTS shadow tables.
	var count int
	err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' AND name NOT LIKE 'kb_fts_%'`).Scan(&count)
	if err != nil {
		t.Fatalf("count tables: %v", err)
	}
	if count != 31 {
		t.Fatalf("table count = %d, want 31 (30 regular + kb_fts)", count)
	}

	for _, name := range []string{"meta", "access_tokens", "projects", "requirements", "tasks", "rooms", "messages", "deliveries", "notices", "todos", "acceptances", "agents", "images", "containers", "container_execs", "kb_fts", "audit_log", "outbox", "skills", "nodes", "node_join_tokens"} {
		var found string
		if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE name = ?`, name).Scan(&found); err != nil {
			t.Fatalf("table %q missing: %v", name, err)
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

func TestSkillsV4Seed(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "hub.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM skills WHERE created_by_kind = 'platform'`).Scan(&count); err != nil {
		t.Fatalf("count skills: %v", err)
	}
	if count != 8 {
		t.Fatalf("platform skills = %d, want 8", count)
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
	var body string
	if err := db.QueryRow(`SELECT body FROM skills WHERE id = 'platform-model'`).Scan(&body); err != nil || len(body) == 0 {
		t.Fatalf("seeded body missing: %q err=%v", body, err)
	}
	for id, wantName := range map[string]string{
		"platform-model": "平台模型", "boss-alignment": "老板对齐",
		"team-delivery": "团队交付", "task-execution": "任务执行",
		"git-workflow": "Git 工作流", "requirement-design": "需求设计",
		"team-roles": "团队角色", "review-practice": "评审实践",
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
