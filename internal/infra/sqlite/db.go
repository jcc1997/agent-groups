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

	_ "modernc.org/sqlite"
)

//go:embed schema_v1.sql
var schemaV1 string

//go:embed schema_v2.sql
var schemaV2 string

//go:embed schema_v3.sql
var schemaV3 string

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
