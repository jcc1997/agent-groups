// Package sqlite opens the local database and applies schema migrations.
package sqlite

import (
	"database/sql"
	_ "embed"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"agent-groups/internal/domain/agents"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// DB wraps *sql.DB with the app's migration rules.
type DB struct {
	*sql.DB
}

// Open opens (creating if needed) the database at path and migrates it to the
// latest schema version. Old-format data and newer data are refused untouched.
func Open(path string) (*DB, error) {
	return openWithMigrations(path, migrations)
}

// openWithMigrations is the test seam for after-release migrations.
func openWithMigrations(path string, migs []migration) (*DB, error) {
	if err := validateMigrations(migs); err != nil {
		return nil, err
	}
	if err := checkDatabaseFile(path, path, latestVersion(migs)); err != nil {
		return nil, err
	}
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
	if err := db.migrateWith(migs); err != nil {
		_ = raw.Close()
		return nil, err
	}
	if err := db.seedPlatformSkills(); err != nil {
		slog.Warn("seed platform skills failed", "error", err)
	}
	if err := db.seedPlatformPersonas(); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("seed platform personas: %w", err)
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

type migration struct {
	version int
	name    string
	sql     string
}

// BaseVersion is the version of schema.sql. Versions 1–99 are the retired
// incremental format and are refused when found on disk.
const BaseVersion = 100

// migrations is append-only for versions after BaseVersion: never edit or
// remove a released entry; the first entry after release is v101.
var migrations = []migration{}

func latestVersion(migs []migration) int {
	v := BaseVersion
	for _, m := range migs {
		if m.version > v {
			v = m.version
		}
	}
	return v
}

// validateMigrations enforces strictly ascending versions after BaseVersion so
// a misordered or duplicated list is rejected instead of silently skipped.
func validateMigrations(migs []migration) error {
	prev := BaseVersion
	for _, m := range migs {
		if m.version <= BaseVersion {
			return fmt.Errorf("migration v%d must be after base v%d", m.version, BaseVersion)
		}
		if m.version <= prev {
			return fmt.Errorf("migrations must be strictly ascending: v%d after v%d", m.version, prev)
		}
		prev = m.version
	}
	return nil
}

// LatestVersion is the schema version this binary expects.
var LatestVersion = latestVersion(migrations)

// Migrate applies pending migrations. Each migration runs in a transaction and
// only advances user_version on success.
func (db *DB) Migrate() error {
	return db.migrateWith(migrations)
}

func (db *DB) migrateWith(migs []migration) error {
	if err := validateMigrations(migs); err != nil {
		return err
	}
	current, err := db.SchemaVersion()
	if err != nil {
		return err
	}
	if current == 0 {
		if err := db.apply(migration{version: BaseVersion, name: "initial schema", sql: schemaSQL}); err != nil {
			return err
		}
		current = BaseVersion
	}
	if current < BaseVersion {
		return fmt.Errorf("database schema v%d is older than supported v%d", current, BaseVersion)
	}
	supported := latestVersion(migs)
	if current > supported {
		return fmt.Errorf("database schema v%d is newer than supported v%d: upgrade the binary", current, supported)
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

// seedPlatformSkills seeds the platform skills from the embedded markdown
// bodies into a fresh database (empty skills table). Existing rows are never
// changed or removed.
func (db *DB) seedPlatformSkills() error {
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM skills`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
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
		sel := 0
		if defaultSelected[id] {
			sel = 1
		}
		if _, err := db.Exec(
			`INSERT INTO skills (id, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)
			 VALUES (?, ?, ?, ?, 'platform', 'platform', ?, 1, ?, ?)`,
			id, name, description, body, sel, now, now); err != nil {
			return err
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
