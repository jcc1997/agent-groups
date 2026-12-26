package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/token"
)

// pngBytes builds a deterministic byte slice carrying the PNG magic so the
// pool's magic sniffing accepts it; the pool stores bytes opaquely.
func pngBytes(n int, tag byte) []byte {
	b := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	for len(b) < n {
		b = append(b, tag)
	}
	return b[:n]
}

func TestImagePoolUploadDedupeAndLimits(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) {
		d.ImageMaxBytes = 64
		d.ImagePoolMaxBytes = 100
		d.PublicURL = "https://hub.example.com"
	})
	ctx := context.Background()

	first, err := env.app.UploadImage(ctx, shared.BossMemberID, pngBytes(40, 'a'))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if first.ID == "" || first.SHA256 == "" || first.Size != 40 || first.ContentType != "image/png" {
		t.Fatalf("upload result = %+v", first)
	}
	if want := "https://hub.example.com/api/v1/images/" + first.ID; first.URL != want {
		t.Fatalf("upload url = %q, want %q", first.URL, want)
	}
	stored, err := os.ReadFile(env.app.imageFilePath(first.SHA256))
	if err != nil || !bytes.Equal(stored, pngBytes(40, 'a')) {
		t.Fatalf("stored image bytes: err=%v len=%d", err, len(stored))
	}

	// Same content dedupes to the same id and does not consume quota twice.
	dup, err := env.app.UploadImage(ctx, shared.BossMemberID, pngBytes(40, 'a'))
	if err != nil || dup.ID != first.ID {
		t.Fatalf("duplicate upload = %+v err=%v, want id %s", dup, err, first.ID)
	}
	if used, err := env.store.ImagePoolBytes(ctx); err != nil || used != 40 {
		t.Fatalf("pool bytes after dedupe = %d err=%v, want 40", used, err)
	}

	// Wrong type is rejected before writing anything.
	if _, err := env.app.UploadImage(ctx, shared.BossMemberID, []byte("plain text")); err == nil {
		t.Fatalf("non-image upload succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeBadArg {
		t.Fatalf("non-image error = %v", err)
	}
	// Oversized file is rejected.
	if _, err := env.app.UploadImage(ctx, shared.BossMemberID, pngBytes(65, 'b')); err == nil {
		t.Fatalf("oversized upload succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodePayloadTooLarge {
		t.Fatalf("oversized error = %v", err)
	}
	// Quota: 40 used of 100; a distinct 40 fits, the next 40 does not.
	if _, err := env.app.UploadImage(ctx, shared.BossMemberID, pngBytes(40, 'c')); err != nil {
		t.Fatalf("upload within quota: %v", err)
	}
	if _, err := env.app.UploadImage(ctx, shared.BossMemberID, pngBytes(40, 'd')); err == nil {
		t.Fatalf("upload over quota succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict {
		t.Fatalf("quota error = %v", err)
	}

	// Rejected uploads left no rows/files: exactly two files, 80 bytes.
	var files int
	entries, _ := os.ReadDir(filepath.Join(env.dir, "images"))
	for _, sub := range entries {
		if sub.IsDir() {
			children, _ := os.ReadDir(filepath.Join(env.dir, "images", sub.Name()))
			files += len(children)
		}
	}
	if files != 2 {
		t.Fatalf("image files on disk = %d, want 2", files)
	}
	if used, _ := env.store.ImagePoolBytes(ctx); used != 80 {
		t.Fatalf("pool bytes = %d, want 80", used)
	}
}

func TestImagePoolMessageReferencesAndPermission(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, leaderRoom := env.createLeader("图片引用 leader")
	otherID, _, _ := env.createLeader("图片引用 other")
	if _, ioErr := env.createProjectAsBoss(t, map[string]any{"name": "图片引用项目"}); ioErr != nil {
		t.Fatalf("project_create: %v", ioErr)
	}

	upload, err := env.app.UploadImage(ctx, leaderID, pngBytes(32, 'x'))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	// Uploader can read its unreferenced image; an unrelated agent cannot.
	if _, _, err := env.app.ImageForRead(ctx, upload.ID, token.KindAgent, leaderID); err != nil {
		t.Fatalf("uploader read: %v", err)
	}
	if _, _, err := env.app.ImageForRead(ctx, upload.ID, token.KindAgent, otherID); err == nil {
		t.Fatalf("unrelated agent read succeeded")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeForbidden {
		t.Fatalf("unrelated agent read error = %v", err)
	}
	// Boss and node tokens are trusted.
	for _, kind := range []string{token.KindBoss, token.KindNode} {
		if _, _, err := env.app.ImageForRead(ctx, upload.ID, kind, "principal"); err != nil {
			t.Fatalf("%s read: %v", kind, err)
		}
	}

	// Referencing the image from a room message fills the authoritative fields
	// and binds it to that room.
	data := json.RawMessage(`{"images":[{"id":"` + upload.ID + `","url":"/forged"}],"note":"hi"}`)
	msg, err := env.app.BossSendMessage(ctx, leaderRoom, shared.BossMessageInput{Content: shared.TextContent("带图消息"), Data: data})
	if err != nil {
		t.Fatalf("send message with image: %v", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(msg.Data, &fields); err != nil {
		t.Fatalf("decode stored data: %v", err)
	}
	var refs []shared.ImageRef
	if err := json.Unmarshal(fields["images"], &refs); err != nil || len(refs) != 1 {
		t.Fatalf("stored image refs = %s err=%v", fields["images"], err)
	}
	ref := refs[0]
	if ref.ID != upload.ID || ref.URL != env.app.imageURL(upload.ID) || ref.SHA256 != upload.SHA256 ||
		ref.Size != upload.Size || ref.ContentType != upload.ContentType {
		t.Fatalf("stored image ref = %+v, upload = %+v", ref, upload)
	}
	var note string
	_ = json.Unmarshal(fields["note"], &note)
	if note != "hi" {
		t.Fatalf("other data fields lost: %s", msg.Data)
	}
	img, _, err := env.store.GetImage(ctx, upload.ID)
	if err != nil || img.RoomID != leaderRoom || img.MessageID != msg.ID {
		t.Fatalf("image reference binding = %+v err=%v", img, err)
	}
	// The room's leader is now a member of the image's room and can read it.
	if _, _, err := env.app.ImageForRead(ctx, upload.ID, token.KindAgent, leaderID); err != nil {
		t.Fatalf("room member read: %v", err)
	}

	// New writes reject base64/legacy strings with an actionable error.
	if _, err := env.app.BossSendMessage(ctx, leaderRoom, shared.BossMessageInput{
		Content: shared.TextContent("旧格式"), Data: json.RawMessage(`{"images":["data:image/png;base64,AAAA"]}`),
	}); err == nil {
		t.Fatalf("legacy string image accepted on write")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeBadArg || e.Hint == "" {
		t.Fatalf("legacy string error = %v", err)
	}
	// Unknown id is a clear NOT_FOUND, not a silent drop.
	if _, err := env.app.BossSendMessage(ctx, leaderRoom, shared.BossMessageInput{
		Content: shared.TextContent("坏引用"), Data: json.RawMessage(`{"images":[{"id":"img_missing"}]}`),
	}); err == nil {
		t.Fatalf("unknown image id accepted")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeNotFound {
		t.Fatalf("unknown image error = %v", err)
	}

	// Compatibility read: a pre-pool message keeps its base64 data verbatim.
	legacy := shared.Message{
		ID: "msg_legacy_image", RoomID: leaderRoom, Seq: 99,
		AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss, Content: shared.TextContent("旧图"), Kind: shared.MessageText,
		Data: json.RawMessage(`{"images":["data:image/png;base64,iVBORw0KGgo="]}`), CreatedAt: nowString(),
	}
	if err := env.store.InsertMessage(ctx, legacy); err != nil {
		t.Fatalf("insert legacy message: %v", err)
	}
	page, err := env.app.ListMessagesPage(ctx, leaderRoom, "", 0, 100)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	foundLegacy := false
	for _, m := range page.Messages {
		if m.ID == legacy.ID {
			foundLegacy = true
			if string(m.Data) != string(legacy.Data) {
				t.Fatalf("legacy data rewritten: %s", m.Data)
			}
		}
	}
	if !foundLegacy {
		t.Fatalf("legacy message not readable")
	}
}
