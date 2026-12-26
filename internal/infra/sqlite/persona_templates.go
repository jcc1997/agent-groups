package sqlite

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"agent-groups/internal/domain/agents"
	"agent-groups/internal/domain/shared"
)

// persona_templates storage (M9, schema v9): reusable role/persona prompt
// templates. Builtin templates seed from agents.PersonaSeeds() during
// migration/Open; custom ones are ordinary rows managed through the CRUD
// methods below (builtin read-only enforcement belongs to the app layer).

const personaTemplateColumns = `id, name, description, body, role, builtin, enabled, sort_order, created_by, created_by_kind, created_at, updated_at`

func scanPersonaTemplate(scanner interface{ Scan(...any) error }) (shared.PersonaTemplate, error) {
	var t shared.PersonaTemplate
	var builtin, enabled int
	if err := scanner.Scan(&t.ID, &t.Name, &t.Description, &t.Body, &t.Role, &builtin, &enabled,
		&t.SortOrder, &t.CreatedBy, &t.CreatedByKind, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return shared.PersonaTemplate{}, err
	}
	t.Builtin = builtin != 0
	t.Enabled = enabled != 0
	return t, nil
}

// ListPersonaTemplates lists templates ordered by sort_order,id. role="" means
// all roles; includeDisabled=false returns enabled rows only.
func (c *conn) ListPersonaTemplates(ctx context.Context, role string, includeDisabled bool) ([]shared.PersonaTemplate, error) {
	query := `SELECT ` + personaTemplateColumns + ` FROM persona_templates`
	where := []string{}
	args := []any{}
	if role != "" {
		where = append(where, `role = ?`)
		args = append(args, role)
	}
	if !includeDisabled {
		where = append(where, `enabled = 1`)
	}
	if len(where) > 0 {
		query += ` WHERE ` + strings.Join(where, ` AND `)
	}
	query += ` ORDER BY sort_order, id`
	rows, err := c.query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []shared.PersonaTemplate{}
	for rows.Next() {
		t, err := scanPersonaTemplate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetPersonaTemplate returns one template; ok=false when the id does not exist.
func (c *conn) GetPersonaTemplate(ctx context.Context, id string) (shared.PersonaTemplate, bool, error) {
	t, err := scanPersonaTemplate(c.queryRow(ctx, `SELECT `+personaTemplateColumns+` FROM persona_templates WHERE id = ?`, id))
	if err != nil {
		if isNoRows(err) {
			return shared.PersonaTemplate{}, false, nil
		}
		return shared.PersonaTemplate{}, false, err
	}
	return t, true, nil
}

// CreatePersonaTemplate inserts one template (id is the primary key; a
// duplicate id is a UNIQUE violation, see IsUniqueViolation).
func (c *conn) CreatePersonaTemplate(ctx context.Context, t shared.PersonaTemplate) error {
	_, err := c.exec(ctx,
		`INSERT INTO persona_templates (`+personaTemplateColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Name, t.Description, t.Body, t.Role, boolInt(t.Builtin), boolInt(t.Enabled),
		t.SortOrder, t.CreatedBy, t.CreatedByKind, t.CreatedAt, t.UpdatedAt)
	return err
}

// UpdatePersonaTemplate replaces every field of the stored row with the passed
// template. false = no row with that id (not found). Builtin read-only checks
// are the app layer's responsibility.
func (c *conn) UpdatePersonaTemplate(ctx context.Context, t shared.PersonaTemplate) (bool, error) {
	res, err := c.exec(ctx,
		`UPDATE persona_templates SET name = ?, description = ?, body = ?, role = ?, builtin = ?, enabled = ?, sort_order = ?, created_by = ?, created_by_kind = ?, created_at = ?, updated_at = ? WHERE id = ?`,
		t.Name, t.Description, t.Body, t.Role, boolInt(t.Builtin), boolInt(t.Enabled), t.SortOrder,
		t.CreatedBy, t.CreatedByKind, t.CreatedAt, t.UpdatedAt, t.ID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// DeletePersonaTemplate removes one template. false = no row with that id.
func (c *conn) DeletePersonaTemplate(ctx context.Context, id string) (bool, error) {
	res, err := c.exec(ctx, `DELETE FROM persona_templates WHERE id = ?`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

const (
	platformPersonasSeedKey     = "platform_personas_seed_version"
	platformPersonasSeedVersion = "prompt-v10"
)

// seedPlatformPersonas seeds the builtin persona templates from the embedded
// agents.PersonaSeeds() content (3 leader + cos-default + niuma-default). A
// pre-prompt-v10 database (no marker) upgrades its existing platform-owned
// builtin rows to the new seeds once; rows with the same id owned by anyone
// else are never touched. Missing builtins are always re-added with INSERT OR
// IGNORE; once the marker is recorded, reopening never overwrites an existing
// row again (local edits survive). Builtin read-only protection is enforced by
// the app layer (the store itself has ordinary CRUD methods).
func (db *DB) seedPlatformPersonas() error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var marker string
	markerErr := tx.QueryRow(`SELECT value FROM meta WHERE key = ?`, platformPersonasSeedKey).Scan(&marker)
	if markerErr != nil && markerErr != sql.ErrNoRows {
		return markerErr
	}
	now := time.Now().UTC().Format(time.RFC3339)
	seeds := agents.PersonaSeeds()
	if marker != platformPersonasSeedVersion {
		// One-time prompt-v10 upgrade of legacy platform builtin rows.
		for _, s := range seeds {
			if _, err := tx.Exec(
				`UPDATE persona_templates
				 SET name = ?, description = ?, body = ?, role = ?, builtin = ?, enabled = 1, sort_order = ?, updated_at = ?
				 WHERE id = ? AND created_by_kind = 'platform'`,
				s.Name, s.Description, s.Body, s.Role, boolInt(s.Builtin), s.SortOrder, now, s.ID); err != nil {
				return err
			}
		}
	}
	for _, s := range seeds {
		if _, err := tx.Exec(
			`INSERT OR IGNORE INTO persona_templates
			 (id, name, description, body, role, builtin, enabled, sort_order, created_by, created_by_kind, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, 1, 1, ?, 'platform', 'platform', ?, ?)`,
			s.ID, s.Name, s.Description, s.Body, s.Role, s.SortOrder, now, now); err != nil {
			return err
		}
	}
	if marker != platformPersonasSeedVersion {
		if _, err := tx.Exec(
			`INSERT INTO meta (key, value) VALUES (?, ?)
			 ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			platformPersonasSeedKey, platformPersonasSeedVersion); err != nil {
			return err
		}
	}
	return tx.Commit()
}
