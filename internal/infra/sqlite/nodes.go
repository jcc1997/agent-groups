package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"agent-groups/internal/domain/shared"
)

func (c *conn) CreateNodeJoinToken(ctx context.Context, tokenHash, expiresAt, createdAt string) error {
	_, err := c.exec(ctx,
		`INSERT INTO node_join_tokens (token_hash, expires_at, created_at) VALUES (?, ?, ?)`,
		tokenHash, expiresAt, createdAt)
	return err
}

// ConsumeNodeJoinToken marks an unexpired, unused token as used exactly once.
func (c *conn) ConsumeNodeJoinToken(ctx context.Context, tokenHash, now string) (bool, error) {
	res, err := c.exec(ctx,
		`UPDATE node_join_tokens SET used_at = ? WHERE token_hash = ? AND used_at IS NULL AND expires_at > ?`,
		now, tokenHash, now)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (c *conn) CreateNode(ctx context.Context, node shared.Node) error {
	caps := "{}"
	if len(node.Capabilities) > 0 {
		caps = string(node.Capabilities)
	}
	_, err := c.exec(ctx,
		`INSERT INTO nodes (id, name, token_hash, version, platform, arch, capabilities, last_seen_at, created_at, revoked_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		node.ID, node.Name, node.TokenHash, node.Version, node.Platform, node.Arch,
		caps, nullable(node.LastSeenAt), node.CreatedAt, nullable(node.RevokedAt))
	return err
}

func scanNode(row scanner) (shared.Node, error) {
	var node shared.Node
	var version, platform, arch, caps, lastSeen, revoked sql.NullString
	err := row.Scan(&node.ID, &node.Name, &version, &platform, &arch, &caps, &lastSeen, &node.CreatedAt, &revoked)
	if err != nil {
		return node, err
	}
	node.Version = nullString(version)
	node.Platform = nullString(platform)
	node.Arch = nullString(arch)
	node.LastSeenAt = nullString(lastSeen)
	node.RevokedAt = nullString(revoked)
	if c := nullString(caps); c != "" && json.Valid([]byte(c)) {
		node.Capabilities = json.RawMessage(c)
	}
	return node, nil
}

const nodeColumns = `id, name, version, platform, arch, capabilities, last_seen_at, created_at, revoked_at`

func (c *conn) GetNode(ctx context.Context, id string) (shared.Node, bool, error) {
	node, err := scanNode(c.queryRow(ctx, `SELECT `+nodeColumns+` FROM nodes WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Node{}, false, nil
	}
	if err != nil {
		return shared.Node{}, false, err
	}
	return node, true, nil
}

func (c *conn) GetNodeByTokenHash(ctx context.Context, tokenHash string) (shared.Node, bool, error) {
	node, err := scanNode(c.queryRow(ctx, `SELECT `+nodeColumns+` FROM nodes WHERE token_hash = ?`, tokenHash))
	if errors.Is(err, sql.ErrNoRows) {
		return shared.Node{}, false, nil
	}
	if err != nil {
		return shared.Node{}, false, err
	}
	return node, true, nil
}

func (c *conn) ListNodes(ctx context.Context) ([]shared.Node, error) {
	rows, err := c.query(ctx, `SELECT `+nodeColumns+` FROM nodes ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Node{}
	for rows.Next() {
		node, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, node)
	}
	return out, rows.Err()
}

func (c *conn) UpdateNodeHeartbeat(ctx context.Context, id, version, platform, arch, capabilities, lastSeenAt string) error {
	if capabilities == "" {
		capabilities = "{}"
	}
	_, err := c.exec(ctx,
		`UPDATE nodes SET version = ?, platform = ?, arch = ?, capabilities = ?, last_seen_at = ? WHERE id = ? AND revoked_at IS NULL`,
		version, platform, arch, capabilities, lastSeenAt, id)
	return err
}

func (c *conn) RenameNode(ctx context.Context, id, name, updatedAt string) (bool, error) {
	_ = updatedAt // nodes has no updated_at column in v1; keep signature stable.
	res, err := c.exec(ctx, `UPDATE nodes SET name = ? WHERE id = ? AND revoked_at IS NULL`, name, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (c *conn) RevokeNode(ctx context.Context, id, revokedAt string) (bool, error) {
	res, err := c.exec(ctx, `UPDATE nodes SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, revokedAt, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
