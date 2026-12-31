package sqlite

import (
	"context"
	"sort"
	"strings"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

const skillColumns = `id, name, description, body, created_by, created_by_kind, default_selected, enabled, platform_overridden, created_at, updated_at`

// scanSkill scans one skills row.
func scanSkill(scanner interface{ Scan(...any) error }) (shared.Skill, error) {
	var sk shared.Skill
	var defaultSelected, enabled, platformOverridden int
	if err := scanner.Scan(&sk.ID, &sk.Name, &sk.Description, &sk.Body, &sk.CreatedBy, &sk.CreatedByKind,
		&defaultSelected, &enabled, &platformOverridden, &sk.CreatedAt, &sk.UpdatedAt); err != nil {
		return shared.Skill{}, err
	}
	sk.DefaultSelected = defaultSelected != 0
	sk.Enabled = enabled != 0
	sk.PlatformOverridden = platformOverridden != 0
	return sk, nil
}

// ListSkills lists the shared repository (q matches id/name/description).
// Prompt-v10 built-in rows come first in agents.BuiltinSkills order (CoS 5 ->
// Leader 3 -> Niuma 1); every other row (custom/user-created) follows in the
// original created_at,id order. q filtering keeps that relative order.
func (c *conn) ListSkills(ctx context.Context, q string, includeDisabled bool) ([]shared.Skill, error) {
	q = strings.TrimSpace(q)
	args := []any{}
	query := `SELECT ` + skillColumns + ` FROM skills`
	where := []string{}
	if q != "" {
		like := "%" + escapeLike(q) + "%"
		where = append(where, `(id LIKE ? ESCAPE '\' OR name LIKE ? ESCAPE '\' OR description LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like)
	}
	if !includeDisabled {
		where = append(where, `enabled = 1`)
	}
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, ` AND `)
	}
	query += ` ORDER BY created_at, id`
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Skill{}
	for rows.Next() {
		sk, err := scanSkill(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sk)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		return builtinSkillRank(out[i]) < builtinSkillRank(out[j])
	})
	return out, nil
}

// builtinSkillRank returns the fixed agents.BuiltinSkills position for a
// platform built-in row; custom/user-created rows (and platform rows outside
// that list) sort after all built-ins.
func builtinSkillRank(sk shared.Skill) int {
	if sk.CreatedByKind != "platform" {
		return len(agents.BuiltinSkills)
	}
	for i, id := range agents.BuiltinSkills {
		if sk.ID == id {
			return i
		}
	}
	return len(agents.BuiltinSkills)
}

// GetSkill returns one repository entry.
func (c *conn) GetSkill(ctx context.Context, id string) (shared.Skill, bool, error) {
	sk, err := scanSkill(c.queryRow(ctx, `SELECT `+skillColumns+` FROM skills WHERE id = ?`, id))
	if err != nil {
		if isNoRows(err) {
			return shared.Skill{}, false, nil
		}
		return shared.Skill{}, false, err
	}
	return sk, true, nil
}

// SkillsByIDs loads the requested entries (order is the caller's responsibility).
func (c *conn) SkillsByIDs(ctx context.Context, ids []string) ([]shared.Skill, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ph, args := inPlaceholders(ids)
	rows, err := c.query(ctx, `SELECT `+skillColumns+` FROM skills WHERE id IN (`+ph+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.Skill{}
	for rows.Next() {
		sk, err := scanSkill(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sk)
	}
	return out, rows.Err()
}

// CreateSkill inserts one repository entry.
func (c *conn) CreateSkill(ctx context.Context, s shared.Skill) error {
	_, err := c.exec(ctx,
		`INSERT INTO skills (`+skillColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.Name, s.Description, s.Body, s.CreatedBy, s.CreatedByKind,
		boolInt(s.DefaultSelected), boolInt(s.Enabled), boolInt(s.PlatformOverridden), s.CreatedAt, s.UpdatedAt)
	return err
}

// UpdateSkill replaces the mutable fields of one entry.
func (c *conn) UpdateSkill(ctx context.Context, id, name, description, body string, defaultSelected, enabled, platformOverridden bool, updatedAt string) error {
	_, err := c.exec(ctx,
		`UPDATE skills SET name = ?, description = ?, body = ?, default_selected = ?, enabled = ?, platform_overridden = ?, updated_at = ? WHERE id = ?`,
		name, description, body, boolInt(defaultSelected), boolInt(enabled), boolInt(platformOverridden), updatedAt, id)
	return err
}

// RenameSkill changes the primary key (slug) of one entry; callers rewrite
// agent_configs references in the same transaction.
func (c *conn) RenameSkill(ctx context.Context, oldID, newID, updatedAt string) error {
	_, err := c.exec(ctx, `UPDATE skills SET id = ?, updated_at = ? WHERE id = ?`, newID, updatedAt, oldID)
	return err
}

// DeleteSkill removes one entry (agents referencing it skip it on resolution).
func (c *conn) DeleteSkill(ctx context.Context, id string) error {
	_, err := c.exec(ctx, `DELETE FROM skills WHERE id = ?`, id)
	return err
}

// escapeLike escapes LIKE wildcards for literal substring matching.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
