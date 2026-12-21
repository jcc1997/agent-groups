// Package sqlite opens the local database and applies append-only migrations.
package sqlite

import (
	"database/sql"
	_ "embed"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"agent-groups/internal/domain/agents"

	_ "modernc.org/sqlite"
)

//go:embed schema_v1.sql
var schemaV1 string

//go:embed schema_v2.sql
var schemaV2 string

//go:embed schema_v3.sql
var schemaV3 string

//go:embed schema_v4.sql
var schemaV4 string

//go:embed schema_v5.sql
var schemaV5 string

//go:embed schema_v6.sql
var schemaV6 string

//go:embed schema_v7.sql
var schemaV7 string

//go:embed schema_v8.sql
var schemaV8 string

//go:embed schema_v9.sql
var schemaV9 string

//go:embed schema_v10.sql
var schemaV10 string

//go:embed schema_v11.sql
var schemaV11 string

//go:embed schema_v12.sql
var schemaV12 string

// DB wraps *sql.DB with the app's migration rules.
type DB struct {
	*sql.DB
}

// Open opens (creating if needed) the database at path and migrates it to the
// latest schema version.
func Open(path string) (*DB, error) {
	return openWithMigrations(path, migrations)
}

// openWithMigrations is the test seam for upgrade/rollback scenarios (applies
// an explicit migration prefix).
func openWithMigrations(path string, migs []migration) (*DB, error) {
	dsn := "file:" + path +
		"?_txlock=immediate&_pragma=busy_timeout(5000)" +
		"&_pragma=journal_mode(WAL)" +
		"&_pragma=synchronous(NORMAL)" +
		"&_pragma=foreign_keys(ON)"
	raw, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	raw.SetMaxOpenConns(4)
	if err := raw.Ping(); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	db := &DB{DB: raw}
	// H9/D4 §2.3: snapshot the DB file (.bak, not git) before applying pending
	// migrations so a failed upgrade has a local rollback file.
	if current, err := db.SchemaVersion(); err == nil && current > 0 && current < LatestVersion {
		if err := db.snapshotBeforeMigration(path); err != nil {
			slog.Warn("pre-migration DB snapshot failed", "path", path, "error", err)
		}
	}
	if err := db.migrateWith(migs); err != nil {
		_ = raw.Close()
		return nil, err
	}
	if version, err := db.SchemaVersion(); err == nil && version >= 4 {
		if err := db.seedPlatformSkills(); err != nil {
			slog.Warn("seed platform skills failed", "error", err)
		}
	}
	if version, err := db.SchemaVersion(); err == nil && version >= 9 {
		if err := db.seedPlatformPersonas(); err != nil {
			_ = raw.Close()
			return nil, fmt.Errorf("seed platform personas: %w", err)
		}
	}
	return db, nil
}

// SchemaVersion returns PRAGMA user_version.
func (db *DB) SchemaVersion() (int, error) {
	var v int
	if err := db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return 0, fmt.Errorf("read user_version: %w", err)
	}
	return v, nil
}

// snapshotBeforeMigration checkpoints WAL and copies hub.db to hub.db.bak.
func (db *DB) snapshotBeforeMigration(path string) error {
	if _, err := db.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return fmt.Errorf("wal checkpoint: %w", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read db for snapshot: %w", err)
	}
	if err := os.WriteFile(path+".bak", raw, 0o600); err != nil {
		return fmt.Errorf("write db snapshot: %w", err)
	}
	return nil
}

type migration struct {
	version int
	name    string
	sql     string
}

// append-only: never edit or remove past migrations.
var migrations = []migration{
	{version: 1, name: "init schema", sql: schemaV1},
	{version: 2, name: "containers docker id", sql: schemaV2},
	{version: 3, name: "project repo binding", sql: schemaV3},
	{version: 4, name: "skills repository", sql: schemaV4},
	{version: 5, name: "execution nodes", sql: schemaV5},
	{version: 6, name: "remove container capability", sql: schemaV6},
	{version: 7, name: "secretary sites cards-as-messages", sql: schemaV7},
	{version: 8, name: "delivery seq", sql: schemaV8},
	{version: 9, name: "persona templates", sql: schemaV9},
	{version: 10, name: "multi-requirement acceptances", sql: schemaV10},
	{version: 11, name: "image pool", sql: schemaV11},
	{version: 12, name: "delivery failure class and requeue epoch", sql: schemaV12},
}

// LatestVersion is the schema version this binary expects.
var LatestVersion = migrations[len(migrations)-1].version

// Migrate applies pending migrations. Each migration runs in a transaction and
// only advances user_version on success (D4 §2.3).
func (db *DB) Migrate() error {
	return db.migrateWith(migrations)
}

func (db *DB) migrateWith(migs []migration) error {
	current, err := db.SchemaVersion()
	if err != nil {
		return err
	}
	if current > LatestVersion {
		return fmt.Errorf("database schema v%d is newer than supported v%d: upgrade the binary", current, LatestVersion)
	}
	for _, m := range migs {
		if m.version <= current {
			continue
		}
		if err := db.apply(m); err != nil {
			return err
		}
	}
	return nil
}

func (db *DB) apply(m migration) error {
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("begin migration v%d: %w", m.version, err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, stmt := range splitStatements(m.sql) {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("migration v%d (%s): %w", m.version, m.name, err)
		}
	}
	if _, err := tx.Exec("PRAGMA user_version = " + strconv.Itoa(m.version)); err != nil {
		return fmt.Errorf("migration v%d: set user_version: %w", m.version, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration v%d: %w", m.version, err)
	}
	return nil
}

// splitStatements splits a DDL script on ';', dropping comment-only fragments.
// The DDL contains no semicolons inside string literals (enforced by tests).
func splitStatements(script string) []string {
	var out []string
	for _, chunk := range strings.Split(script, ";") {
		var b strings.Builder
		for _, line := range strings.Split(chunk, "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "--") {
				continue
			}
			b.WriteString(line)
			b.WriteString("\n")
		}
		stmt := strings.TrimSpace(b.String())
		if stmt == "" {
			continue
		}
		out = append(out, stmt)
	}
	return out
}

// retiredPlatformSkills are former builtin ids removed by the boss-confirmed M9
// skill list. `boss-communication` is the pre-rename id of `managing-up`: any
// legacy platform row under that old id is cleaned up as well. Only
// platform-created rows are cleaned up: a boss/leader/secretary row that happens
// to use one of these ids is user data and must survive.
var retiredPlatformSkills = []string{"boss-alignment", "team-roles", "secretary-duty", "git-workflow", "requirement-design", "boss-communication"}

// seedPlatformSkills seeds the platform skills from the embedded markdown
// bodies. A fresh DB (empty skills table) gets the seven M10 builtins with six
// default-selected entries. Opening an existing DB:
//   - removes platform-created rows of the six retired builtins (never
//     boss/leader/secretary-created rows);
//   - appends `managing-up`, `task-framing` and `project-playbook` once on
//     schema >= 9 (INSERT OR IGNORE) and sets their default_selected flags;
//   - repairs legacy id-as-name rows, but never overwrites bodies or renames a
//     boss-touched row.
func (db *DB) seedPlatformSkills() error {
	schemaVersion, _ := db.SchemaVersion()
	now := time.Now().UTC().Format(time.RFC3339)

	// Retire the old builtins: platform rows only.
	retired := make([]any, 0, len(retiredPlatformSkills))
	for _, id := range retiredPlatformSkills {
		retired = append(retired, id)
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(retired)), ",")
	if res, err := db.Exec(`DELETE FROM skills WHERE created_by_kind = 'platform' AND id IN (`+placeholders+`)`, retired...); err != nil {
		return err
	} else if n, _ := res.RowsAffected(); n > 0 {
		slog.Info("retired platform skills removed", "count", n)
	}

	var count int
	if err := db.QueryRow(`SELECT count(*) FROM skills`).Scan(&count); err != nil {
		return err
	}
	// Boss-confirmed M10 defaults: 6 (the leader default set = every builtin
	// except `review-practice`, which stays selectable but is not default-selected).
	defaultSelected := map[string]bool{
		"platform-model": true, "managing-up": true, "team-delivery": true,
		"task-execution": true, "task-framing": true, "project-playbook": true,
	}
	for _, id := range agents.BuiltinSkills {
		title, body := agents.SkillContent(id)
		name := platformSkillNames[id]
		if name == "" {
			name = title
		}
		if name == "" {
			name = id
		}
		description := platformSkillDescriptions[id]
		if description == "" {
			description = seedSkillDescription(body)
		}
		insert := count == 0 || (schemaVersion >= 9 && (id == "managing-up" || id == "task-framing" || id == "project-playbook"))
		if insert {
			sel := 0
			if defaultSelected[id] {
				sel = 1
			}
			if _, err := db.Exec(
				`INSERT OR IGNORE INTO skills (id, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)
				 VALUES (?, ?, ?, ?, 'platform', 'platform', ?, 1, ?, ?)`,
				id, name, description, body, sel, now, now); err != nil {
				return err
			}
		}
		// Repair rows seeded before the Chinese title mapping existed (only when
		// the boss has not renamed them: name still equals the id). E2E 16-skills
		// asserts Chinese titles in prompt/system.md.
		if name != id {
			if _, err := db.Exec(
				`UPDATE skills SET name = ? WHERE id = ? AND created_by_kind = 'platform' AND name = ?`,
				name, id, id); err != nil {
				return err
			}
		}
	}
	return nil
}

// platformSkillNames are the human-readable (Chinese) titles for the embedded
// platform skills; prompt artifacts render `### <name>`.
var platformSkillNames = map[string]string{
	"platform-model":   "平台模型",
	"managing-up":      "与 boss 沟通",
	"team-delivery":    "团队交付",
	"task-execution":   "任务执行",
	"task-framing":     "接任务先定框",
	"project-playbook": "项目 playbook 的生长",
	"review-practice":  "评审实践",
}

// platformSkillDescriptions holds explicit short descriptions where deriving
// one from the body's first line would be wrong (managing-up opens with
// its Goal line + a long first paragraph). Others keep the first-line fallback,
// which skips the leading Goal line.
var platformSkillDescriptions = map[string]string{
	"managing-up":      "Before writing anything the boss will read, read the boss's knowledge profile and preferences, then translate internal details into the boss's language.",
	"task-framing":     "Help the leader turn a raw request into a clear, agreed frame before planning or delegating.",
	"project-playbook": "Guide a team to build and keep its own project playbook — how this project runs — from real work, instead of adopting a preset process.",
}

// isGoalLine reports whether line is a skill's leading Goal sentence
// (`**Goal:** …` or `**目标：** …`). Skill descriptions skip it so the UI shows
// the skill's own summary instead of its Goal.
func isGoalLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	lower := strings.ToLower(trimmed)
	return strings.HasPrefix(lower, "**goal:**") ||
		strings.HasPrefix(lower, "**goal**:") ||
		strings.HasPrefix(trimmed, "**目标：**") ||
		strings.HasPrefix(trimmed, "**目标:**") ||
		strings.HasPrefix(trimmed, "**目标**：")
}

// seedSkillDescription derives a short description from the skill markdown
// (first non-empty, non-heading line; 200 rune cap).
func seedSkillDescription(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		if line == "" || strings.HasPrefix(line, "#") || isGoalLine(line) {
			continue
		}
		runes := []rune(line)
		if len(runes) > 200 {
			line = string(runes[:200])
		}
		return line
	}
	return ""
}
