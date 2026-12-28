package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"agent-groups/internal/domain/ports"
	"agent-groups/internal/domain/shared"
)

// Store is the transactional persistence root implementing ports.Store.
type Store struct {
	*conn
	db *DB
}

// DataVersion exposes the DB-level committed-write token used by in-process
// read-model caches. It is not part of ports.Store; the app checks for it as
// an optional capability so test doubles without a real DB simply bypass the
// cache.
func (s *Store) DataVersion(ctx context.Context) (int64, error) {
	return s.db.DataVersion(ctx)
}

// conn implements ports.Queries for either the pool or one transaction.
type conn struct {
	ex execer
	// inTx marks a conn that wraps a *sql.Tx; such a conn must not begin a
	// nested transaction (M6.5 delivery seq allocation reuses the open tx).
	inTx bool
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// NewStore returns the persistence root for db.
func (db *DB) NewStore() *Store {
	return &Store{conn: &conn{ex: db.DB}, db: db}
}

// SchemaVersion returns PRAGMA user_version.
func (s *Store) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return 0, fmt.Errorf("read user_version: %w", err)
	}
	return v, nil
}

// WithTx runs fn in one transaction (immediate lock: single-writer hub).
func (s *Store) WithTx(ctx context.Context, fn func(tx ports.Queries) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(&conn{ex: tx, inTx: true}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}

// Compile-time checks.
var (
	_ ports.Queries = (*Store)(nil)
	_ ports.Queries = (*conn)(nil)
	_ ports.Store   = (*Store)(nil)
)

// isNoRows reports a "not found" query error.
func isNoRows(err error) bool { return errors.Is(err, sql.ErrNoRows) }

// IsUniqueViolation reports whether err is a SQLite UNIQUE constraint failure.
func IsUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// Query helpers.

func (c *conn) query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return c.ex.QueryContext(ctx, q, args...)
}

func (c *conn) queryRow(ctx context.Context, q string, args ...any) *sql.Row {
	return c.ex.QueryRowContext(ctx, q, args...)
}

func (c *conn) exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	return c.ex.ExecContext(ctx, q, args...)
}

// SchemaVersion is part of ports.Queries so transactions see the same surface.
func (c *conn) SchemaVersion(ctx context.Context) (int, error) {
	var v int
	if err := c.queryRow(ctx, "PRAGMA user_version").Scan(&v); err != nil {
		return 0, fmt.Errorf("read user_version: %w", err)
	}
	return v, nil
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullString(v sql.NullString) string {
	if v.Valid {
		return v.String
	}
	return ""
}

func jsonOrEmpty(raw []byte) string {
	if len(raw) == 0 {
		return "{}"
	}
	return string(raw)
}

// inPlaceholders returns "?,?,?" plus the args.
func inPlaceholders(values []string) (string, []any) {
	if len(values) == 0 {
		return "", nil
	}
	args := make([]any, len(values))
	parts := make([]string, len(values))
	for i, v := range values {
		args[i] = v
		parts[i] = "?"
	}
	return strings.Join(parts, ","), args
}

// messageColumns is shared by every message SELECT for scanMessage.
const messageColumns = `id, room_id, thread_root_id, seq, author_id, author_kind, boss_authored, view_id, view_url, content, kind, data, mentions, client_msg_id, created_at`

type scanner interface {
	Scan(dest ...any) error
}

func scanMessage(row scanner) (shared.Message, error) {
	var m shared.Message
	var threadRoot, clientMsg, viewID, viewURL sql.NullString
	var content, data, mentions string
	var bossAuthored int
	err := row.Scan(&m.ID, &m.RoomID, &threadRoot, &m.Seq, &m.AuthorID, &m.AuthorKind, &bossAuthored,
		&viewID, &viewURL, &content, &m.Kind, &data, &mentions, &clientMsg, &m.CreatedAt)
	if err != nil {
		return m, err
	}
	m.BossAuthored = bossAuthored != 0
	m.ViewID = nullString(viewID)
	m.ViewURL = nullString(viewURL)
	if content != "" {
		if cerr := json.Unmarshal([]byte(content), &m.Content); cerr != nil {
			return m, fmt.Errorf("decode message content: %w", cerr)
		}
	}
	if data != "" {
		m.Data = []byte(data)
	} else {
		m.Data = []byte("{}")
	}
	if mentions != "" {
		m.Mentions = []byte(mentions)
	} else {
		m.Mentions = []byte("[]")
	}
	m.ThreadRootID = nullString(threadRoot)
	m.ClientMsgID = nullString(clientMsg)
	return m, nil
}

func scanMessages(rows *sql.Rows) ([]shared.Message, error) {
	defer func() { _ = rows.Close() }()
	out := []shared.Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

var errNotFound = errors.New("not found")

// ClaimMeta inserts one durable meta marker if key is absent. It is atomic
// (INSERT OR IGNORE) so only one caller/concurrent PATCH claims it.
func (c *conn) ClaimMeta(ctx context.Context, key, value string) (bool, error) {
	res, err := c.exec(ctx, `INSERT OR IGNORE INTO meta (key, value) VALUES (?, ?)`, key, value)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n == 1, nil
}
