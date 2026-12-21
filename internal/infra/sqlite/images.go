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
