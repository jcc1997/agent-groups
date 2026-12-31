package sqlite

import (
	"context"

	"agent-groups/internal/domain/shared"
)

// Image pool storage (schema v11): metadata rows for content-addressed files.
// The bytes live under the Hub data directory; this table only carries the
// SHA-256 (dedupe key), size/type, uploader and the first message reference
// that grants room-scoped read access.

const imageColumns = `id, sha256, size, content_type, created_by, room_id, message_id, created_at`

func scanImage(scanner interface{ Scan(...any) error }) (shared.Image, error) {
	var img shared.Image
	err := scanner.Scan(&img.ID, &img.SHA256, &img.Size, &img.ContentType, &img.CreatedBy,
		&img.RoomID, &img.MessageID, &img.CreatedAt)
	return img, err
}

// InsertImage stores one pool row; a duplicate sha256 is a UNIQUE violation.
func (c *conn) InsertImage(ctx context.Context, img shared.Image) error {
	_, err := c.exec(ctx,
		`INSERT INTO image_pool (`+imageColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		img.ID, img.SHA256, img.Size, img.ContentType, img.CreatedBy, img.RoomID, img.MessageID, img.CreatedAt)
	return err
}

// GetImage returns one image row by id; ok=false when it does not exist.
func (c *conn) GetImage(ctx context.Context, id string) (shared.Image, bool, error) {
	img, err := scanImage(c.queryRow(ctx, `SELECT `+imageColumns+` FROM image_pool WHERE id = ?`, id))
	if err != nil {
		if isNoRows(err) {
			return shared.Image{}, false, nil
		}
		return shared.Image{}, false, err
	}
	return img, true, nil
}

// GetImageBySHA returns one image row by content hash (dedupe lookup).
func (c *conn) GetImageBySHA(ctx context.Context, sha256 string) (shared.Image, bool, error) {
	img, err := scanImage(c.queryRow(ctx, `SELECT `+imageColumns+` FROM image_pool WHERE sha256 = ?`, sha256))
	if err != nil {
		if isNoRows(err) {
			return shared.Image{}, false, nil
		}
		return shared.Image{}, false, err
	}
	return img, true, nil
}

// SetImageReference binds an unreferenced image to its first message. A row
// that already has a room keeps it (first reference wins).
func (c *conn) SetImageReference(ctx context.Context, id, roomID, messageID string) error {
	_, err := c.exec(ctx,
		`UPDATE image_pool SET room_id = ?, message_id = ? WHERE id = ? AND room_id = ''`,
		roomID, messageID, id)
	return err
}

// ImagePoolBytes sums stored image sizes for quota accounting.
func (c *conn) ImagePoolBytes(ctx context.Context) (int64, error) {
	var total int64
	if err := c.queryRow(ctx, `SELECT COALESCE(SUM(size), 0) FROM image_pool`).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

// ReplaceImageDocRefs replaces all image references recorded for one knowledge
// document (write/rewrite). An empty imageIDs clears them. Callers that need
// atomicity wrap this in WithTx.
func (c *conn) ReplaceImageDocRefs(ctx context.Context, root, projectID, agentID, docPath string, imageIDs []string) error {
	if _, err := c.exec(ctx,
		`DELETE FROM knowledge_doc_images WHERE root = ? AND project_id = ? AND agent_id = ? AND doc_path = ?`,
		root, projectID, agentID, docPath); err != nil {
		return err
	}
	for _, imageID := range imageIDs {
		if _, err := c.exec(ctx,
			`INSERT OR IGNORE INTO knowledge_doc_images (root, project_id, agent_id, doc_path, image_id) VALUES (?, ?, ?, ?, ?)`,
			root, projectID, agentID, docPath, imageID); err != nil {
			return err
		}
	}
	return nil
}

// DeleteImageDocRefs removes every image reference recorded for one deleted
// knowledge document.
func (c *conn) DeleteImageDocRefs(ctx context.Context, root, projectID, agentID, docPath string) error {
	_, err := c.exec(ctx,
		`DELETE FROM knowledge_doc_images WHERE root = ? AND project_id = ? AND agent_id = ? AND doc_path = ?`,
		root, projectID, agentID, docPath)
	return err
}

// ListImageDocRefs returns every knowledge document that references imageID.
func (c *conn) ListImageDocRefs(ctx context.Context, imageID string) ([]shared.ImageDocRef, error) {
	rows, err := c.query(ctx,
		`SELECT root, project_id, agent_id, doc_path, image_id FROM knowledge_doc_images WHERE image_id = ?`, imageID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []shared.ImageDocRef
	for rows.Next() {
		var ref shared.ImageDocRef
		if err := rows.Scan(&ref.Root, &ref.ProjectID, &ref.AgentID, &ref.DocPath, &ref.ImageID); err != nil {
			return nil, err
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}
