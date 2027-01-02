// Package sqlite opens the local database and applies schema migrations.
package sqlite

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

// DB wraps *sql.DB with the app's migration rules.
type DB struct {
	*sql.DB

	// dataVersionConn is a dedicated read-only connection used to observe
	// PRAGMA data_version. SQLite advances data_version on a connection
	// whenever any other connection commits a write; keeping this connection
	// free of writes gives the app a cheap process-local change token for
	// caches that derive read models from committed rows (no schema/table
	// change, nothing persisted).
	dataVersionMu   sync.Mutex
	dataVersionConn *sql.Conn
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

// DataVersion returns the current SQLite PRAGMA data_version seen by a
// dedicated read-only connection. Any committed write by another connection
// (store methods, raw pool writes or another process) changes it; reads never
// do. The connection is opened lazily and closed by Close.
func (db *DB) DataVersion(ctx context.Context) (int64, error) {
	db.dataVersionMu.Lock()
	defer db.dataVersionMu.Unlock()
	if db.dataVersionConn == nil {
		conn, err := db.DB.Conn(ctx)
		if err != nil {
			return 0, fmt.Errorf("open data_version connection: %w", err)
		}
		db.dataVersionConn = conn
	}
	var v int64
	if err := db.dataVersionConn.QueryRowContext(ctx, "PRAGMA data_version").Scan(&v); err != nil {
		_ = db.dataVersionConn.Close()
		db.dataVersionConn = nil
		return 0, fmt.Errorf("read data_version: %w", err)
	}
	return v, nil
}

// Close closes the dedicated data_version connection (if opened) and the
// underlying pool.
func (db *DB) Close() error {
	db.dataVersionMu.Lock()
	if db.dataVersionConn != nil {
		_ = db.dataVersionConn.Close()
		db.dataVersionConn = nil
	}
	db.dataVersionMu.Unlock()
	return db.DB.Close()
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
// remove a released entry. v101 is the knowledge-doc-images migration (#60);
// v102 is the platform-skill override marker (#58); v103 is the task dispatch
// anchors migration (#85); v104 is the issue related docs migration (#73);
// v105 is the watchdogs migration (#70).
// v106 is the agent token usage events (#99); v107 adds the authoritative task
// done_at (#99); v108 adds the agent runtime start time (#99); v109 is the
// patrol migration (#148): patrol_state + patrol_runs.
var migrations = []migration{
	{
		version: 101,
		name:    "knowledge doc image references",
		sql: `
-- Document -> image references parsed from knowledge documents (issue 60).
CREATE TABLE knowledge_doc_images (
  root       TEXT NOT NULL,
  project_id TEXT NOT NULL DEFAULT '',
  agent_id   TEXT NOT NULL DEFAULT '',
  doc_path   TEXT NOT NULL,
  image_id   TEXT NOT NULL,
  PRIMARY KEY (root, project_id, agent_id, doc_path, image_id)
);
CREATE INDEX idx_knowledge_doc_images_image ON knowledge_doc_images(image_id);
`,
	},
	{version: 102, name: "skills platform override marker", sql: "ALTER TABLE skills ADD COLUMN platform_overridden INTEGER NOT NULL DEFAULT 0;"},
	{
		version: 103,
		name:    "task dispatch anchors",
		sql: `ALTER TABLE tasks ADD COLUMN thread_root_id TEXT;
ALTER TABLE tasks ADD COLUMN dispatch_message_id TEXT;
ALTER TABLE tasks ADD COLUMN dispatch_room_id TEXT;`,
	},
	{
		version: 104,
		name:    "issue related docs",
		sql: `CREATE TABLE issue_related_docs (
  issue_id   TEXT NOT NULL REFERENCES issues(id),
  path       TEXT NOT NULL,
  title      TEXT NOT NULL DEFAULT '',
  added_by   TEXT NOT NULL DEFAULT '',
  added_at   TEXT NOT NULL,
  sort_order INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (issue_id, path)
);
CREATE INDEX idx_issue_related_docs_issue ON issue_related_docs(issue_id, sort_order, added_at);`,
	},
	{
		version: 105,
		name:    "watchdogs",
		sql: `CREATE TABLE watchdogs (
  id                   TEXT PRIMARY KEY,
  name                 TEXT NOT NULL DEFAULT '',
  created_by           TEXT NOT NULL DEFAULT '',
  target_agent_id      TEXT NOT NULL DEFAULT '',
  trigger_kind         TEXT NOT NULL DEFAULT '',
  schedule             TEXT NOT NULL DEFAULT '',
  at_time              TEXT NOT NULL DEFAULT '',
  after_seconds        INTEGER,
  message              TEXT NOT NULL DEFAULT '',
  status               TEXT NOT NULL DEFAULT '',
  expires_at           TEXT NOT NULL DEFAULT '',
  next_fire_at         TEXT,
  last_fired_at        TEXT NOT NULL DEFAULT '',
  fire_count           INTEGER NOT NULL DEFAULT 0,
  callback_secret_hash TEXT NOT NULL DEFAULT '',
  created_at           TEXT NOT NULL,
  updated_at           TEXT NOT NULL
);
CREATE INDEX idx_watchdogs_status_next_fire ON watchdogs(status, next_fire_at);
CREATE INDEX idx_watchdogs_target ON watchdogs(target_agent_id);`,
	},
	{
		version: 106,
		name:    "agent token usage events",
		sql: `
-- Append-only per-write token usage events behind the dashboard token time
-- series (issue 99). Historical usage before v106 has no events: the series
-- starts from the first recorded event (existing cumulative totals stay in
-- agent_token_usage and are not backfilled).
CREATE TABLE agent_token_usage_events (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  agent_id    TEXT NOT NULL,
  at          TEXT NOT NULL,
  input       INTEGER NOT NULL DEFAULT 0,
  output      INTEGER NOT NULL DEFAULT 0,
  reasoning   INTEGER NOT NULL DEFAULT 0,
  cache_read  INTEGER NOT NULL DEFAULT 0,
  cache_write INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_agent_token_usage_events_at ON agent_token_usage_events(at);
CREATE INDEX idx_agent_token_usage_events_agent_at ON agent_token_usage_events(agent_id, at);
`,
	},
	{
		version: 107,
		name:    "task done_at",
		// Authoritative completion time for the dashboard task throughput. It is
		// the latest real transition into done, matching the live rule in
		// UpdateTask: a task reopened and completed again takes the later time.
		// A transition is proven by its audit row: task.complete; task.status with
		// status done and a fromStatus that is not done; task.update whose
		// changes.status goes from a non-done value to done. Edits made while the
		// task is already done do not count. Detail that is not valid JSON is
		// skipped instead of failing the migration. A task with no proof keeps
		// done_at NULL; updated_at is never used.
		sql: `ALTER TABLE tasks ADD COLUMN done_at TEXT;
ALTER TABLE tasks ADD COLUMN done_source TEXT;
UPDATE tasks SET done_at = (SELECT MAX(a.created_at) FROM audit_log a
  WHERE a.target = tasks.id
    AND (
      a.action = 'task.complete'
      OR (a.action = 'task.status'
          AND (CASE WHEN json_valid(a.detail) THEN json_extract(a.detail, '$.status') END) = 'done'
          AND (CASE WHEN json_valid(a.detail) THEN json_extract(a.detail, '$.fromStatus') END) <> 'done')
      OR (a.action = 'task.update'
          AND (CASE WHEN json_valid(a.detail) THEN json_extract(a.detail, '$.changes.status.to') END) = 'done'
          AND (CASE WHEN json_valid(a.detail) THEN json_extract(a.detail, '$.changes.status.from') END) <> 'done')
    )) WHERE status = 'done' AND done_at IS NULL;
UPDATE tasks SET done_source = 'audit' WHERE done_at IS NOT NULL AND done_source IS NULL;`,
	},
	{
		version: 108,
		name:    "agent runtime started_at",
		// When the agent's runtime last came up (starting -> idle/running). Set
		// by the status writers; no backfill, so pre-existing agents stay NULL
		// (unknown) rather than borrowing updated_at.
		sql: `ALTER TABLE agents ADD COLUMN runtime_started_at TEXT;`,
	},
	{
		version: 109,
		name:    "patrol state and runs",
		// Automatic patrol loop (#148): per-finding dedup/cooldown state and
		// release/verify runs registered by patrol_run_start/end.
		sql: `CREATE TABLE patrol_state (
  key TEXT PRIMARY KEY,
  rule TEXT NOT NULL DEFAULT '',
  subject_id TEXT NOT NULL DEFAULT '',
  target_agent_id TEXT NOT NULL DEFAULT '',
  first_seen_at TEXT NOT NULL DEFAULT '',
  last_notified_at TEXT NOT NULL DEFAULT '',
  notify_count INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_patrol_state_target ON patrol_state(target_agent_id);
CREATE TABLE patrol_runs (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL DEFAULT '',
  name TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'running',
  note TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL DEFAULT '',
  started_at TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT '',
  finished_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_patrol_runs_status ON patrol_runs(status, started_at);`,
	},
}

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

// seedPlatformSkills seeds the prompt-v10 platform skills from the embedded
// markdown bodies. A fresh (empty) database gets the nine builtins; an
// existing pre-prompt-v10 database is upgraded once (legacy platform-owned
// builtin rows are retired, missing new builtins are inserted, user-created
// rows are kept). After the seed marker is present, reopening never deletes,
// repairs or re-adds rows the boss removed.
func (db *DB) seedPlatformSkills() error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var marker string
	markerErr := tx.QueryRow(`SELECT value FROM meta WHERE key = ?`, platformSkillsSeedKey).Scan(&marker)
	if markerErr != nil && markerErr != sql.ErrNoRows {
		return markerErr
	}
	// The marker gates the one-time migration entirely: a fresh database has
	// no marker (so it seeds), an existing pre-prompt-v10 database has no
	// marker (so it retires legacy platform rows and fills missing new
	// builtins once), and once the marker matches we never touch skills again
	// — including when the boss deleted every builtin.
	if marker != platformSkillsSeedVersion {
		// Remove legacy platform-owned builtins. Rows with the same ids created
		// by a user/agent are left untouched.
		for _, id := range retiredPlatformSkillIDs {
			if _, err := tx.Exec(`DELETE FROM skills WHERE id = ? AND created_by_kind = 'platform'`, id); err != nil {
				return err
			}
		}
		now := time.Now().UTC().Format(time.RFC3339)
		// defaultSelected keeps its meaning as the new-Leader default set,
		// seeded from agents.DefaultLeaderSkillIDs (3). CoS and Niuma defaults
		// come from their own role lists.
		defaultSelected := make(map[string]bool, len(agents.DefaultLeaderSkillIDs))
		for _, id := range agents.DefaultLeaderSkillIDs {
			defaultSelected[id] = true
		}
		// Single source: embedded skills/*.md frontmatter (+ body) via agents.
		for _, meta := range agents.BuiltinSkillManifest() {
			id := meta.ID
			var exists int
			if err := tx.QueryRow(`SELECT count(*) FROM skills WHERE id = ?`, id).Scan(&exists); err != nil {
				return err
			}
			if exists > 0 {
				continue
			}
			_, body := agents.SkillContent(id)
			if strings.TrimSpace(body) == "" {
				return fmt.Errorf("embedded builtin skill %q body is empty", id)
			}
			if strings.TrimSpace(meta.Title) == "" || strings.TrimSpace(meta.Description) == "" {
				return fmt.Errorf("embedded builtin skill %q metadata missing title/description", id)
			}
			sel := 0
			if defaultSelected[id] {
				sel = 1
			}
			if _, err := tx.Exec(
				`INSERT INTO skills (id, name, description, body, created_by, created_by_kind, default_selected, enabled, created_at, updated_at)
				 VALUES (?, ?, ?, ?, 'platform', 'platform', ?, 1, ?, ?)`,
				id, meta.Title, meta.Description, body, sel, now, now); err != nil {
				return err
			}
		}
		// Still in the same one-time upgrade transaction: agent configs that
		// still point at retired platform skill ids move to the new defaults
		// so CoS/Leader/Niuma do not end up with empty effective skills.
		if err := migrateLegacyAgentConfigSkills(tx, now); err != nil {
			return err
		}
		if _, err := tx.Exec(
			`INSERT INTO meta (key, value) VALUES (?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			platformSkillsSeedKey, platformSkillsSeedVersion); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const (
	platformSkillsSeedKey     = "platform_skills_seed_version"
	platformSkillsSeedVersion = "prompt-v10"
)

// retiredPlatformSkillIDs are the pre-prompt-v10 builtin skill ids (including
// run-a-track, which was embedded but not listed in the old BuiltinSkills)
// and the earlier retired ids. Only platform-owned rows with these ids are
// cleaned up; user-created rows are preserved.
var retiredPlatformSkillIDs = []string{
	"platform-model", "managing-up", "team-delivery", "task-execution",
	"task-framing", "project-playbook", "review-practice", "run-a-track",
	"boss-alignment", "team-roles", "cos-duty", "git-workflow",
	"issue-design", "boss-communication",
}

// PlatformSkillDefaults returns the embedded canonical name, description and
// body for a builtin platform skill id, read from the single source
// (agents.BuiltinSkillMetaByID + agents.SkillContent). ok is false when id has
// no embedded builtin metadata/body.
func PlatformSkillDefaults(id string) (name, description, body string, ok bool) {
	meta, found := agents.BuiltinSkillMetaByID(id)
	if !found {
		return "", "", "", false
	}
	_, body = agents.SkillContent(id)
	if strings.TrimSpace(body) == "" {
		return "", "", "", false
	}
	return meta.Title, meta.Description, body, true
}

// migrateLegacyAgentConfigSkills rewrites the skills array of every existing
// agent_configs row during the one-time prompt-v10 platform skills upgrade.
// Only rows whose skills array references a retired platform skill id change:
// an array consisting solely of retired ids moves to the role default set
// (cos/leader/niuma; missing or unknown role defaults to leader), while a
// mixed array drops the retired ids, dedupes and keeps the remaining order
// (falling back to the role default set if nothing remains). Other config
// fields are preserved. Changed rows bump version and updated_at.
func migrateLegacyAgentConfigSkills(tx *sql.Tx, now string) error {
	rows, err := tx.Query(`SELECT agent_id, config FROM agent_configs`)
	if err != nil {
		return fmt.Errorf("query agent_configs: %w", err)
	}
	type configRow struct{ agentID, config string }
	var items []configRow
	for rows.Next() {
		var it configRow
		if err := rows.Scan(&it.agentID, &it.config); err != nil {
			_ = rows.Close()
			return fmt.Errorf("scan agent_configs: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return fmt.Errorf("iterate agent_configs: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close agent_configs: %w", err)
	}

	retired := make(map[string]bool, len(retiredPlatformSkillIDs))
	for _, id := range retiredPlatformSkillIDs {
		retired[id] = true
	}
	for _, it := range items {
		migrated, changed := migrateAgentConfigSkillsJSON(it.config, retired)
		if !changed {
			continue
		}
		if _, err := tx.Exec(
			`UPDATE agent_configs SET config = ?, updated_at = ?, version = version + 1 WHERE agent_id = ?`,
			migrated, now, it.agentID); err != nil {
			return fmt.Errorf("migrate agent_configs %q: %w", it.agentID, err)
		}
	}
	return nil
}

// migrateAgentConfigSkillsJSON returns the migrated config JSON and whether it
// changed. Configs that are not JSON objects, have no skills array, have an
// empty/nil/non-array skills value, or reference no retired id are untouched.
func migrateAgentConfigSkillsJSON(config string, retired map[string]bool) (string, bool) {
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal([]byte(config), &cfg); err != nil || cfg == nil {
		return config, false
	}
	rawSkills, ok := cfg["skills"]
	if !ok {
		return config, false
	}
	var skills []string
	if err := json.Unmarshal(rawSkills, &skills); err != nil || len(skills) == 0 {
		return config, false
	}
	hasRetired := false
	for _, id := range skills {
		if retired[id] {
			hasRetired = true
			break
		}
	}
	if !hasRetired {
		return config, false
	}

	allRetired := true
	kept := make([]string, 0, len(skills))
	seen := make(map[string]bool, len(skills))
	for _, id := range skills {
		if retired[id] {
			continue
		}
		allRetired = false
		if seen[id] {
			continue
		}
		seen[id] = true
		kept = append(kept, id)
	}
	next := kept
	if allRetired || len(kept) == 0 {
		next = defaultSkillsForConfigRole(cfg)
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		return config, false
	}
	cfg["skills"] = encoded
	out, err := json.Marshal(cfg)
	if err != nil {
		return config, false
	}
	return string(out), true
}

// defaultSkillsForConfigRole resolves the prompt-v10 default skill set for the
// role stored in the config JSON (missing or unknown role defaults to leader).
func defaultSkillsForConfigRole(cfg map[string]json.RawMessage) []string {
	role := shared.RoleLeader
	if rawRole, ok := cfg["role"]; ok {
		var r string
		if err := json.Unmarshal(rawRole, &r); err == nil && r != "" {
			role = r
		}
	}
	switch role {
	case shared.RoleCoS:
		return agents.CopyDefaultSkillIDs(agents.DefaultCoSSkillIDs)
	case shared.RoleNiuma:
		return agents.CopyDefaultSkillIDs(agents.DefaultNiumaSkillIDs)
	default:
		return agents.CopyDefaultSkillIDs(agents.DefaultLeaderSkillIDs)
	}
}
