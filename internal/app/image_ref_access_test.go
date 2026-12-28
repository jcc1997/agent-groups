package app

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"agent-groups/internal/domain/shared"
)

func roomImagesSay(roomID string, imageIDs ...string) map[string]any {
	entries := make([]map[string]any, 0, len(imageIDs))
	for _, id := range imageIDs {
		entries = append(entries, map[string]any{"id": id, "url": "/forged"})
	}
	return map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{{
			"kind":    "text",
			"content": []any{"看图"},
			"data":    map[string]any{"images": entries},
		}},
	}
}

func roomFileRefSay(roomID, imageID string) map[string]any {
	return map[string]any{
		"roomId": roomID,
		"messages": []map[string]any{{
			"kind":    "text",
			"content": []any{"附件"},
			"data":    map[string]any{"ref": map[string]any{"type": "file", "id": imageID}},
		}},
	}
}

func decodeImageRefs(t *testing.T, m shared.Message) []shared.ImageRef {
	t.Helper()
	var data struct {
		Images []shared.ImageRef `json:"images"`
	}
	if err := json.Unmarshal(m.Data, &data); err != nil {
		t.Fatalf("decode message images: %v (%s)", err, m.Data)
	}
	return data.Images
}

// TestImageMessageReferenceAccessControl covers CODE-09: referencing an image
// in data.images must pass the same access rule as image downloads and file
// reference cards, so an agent cannot hijack another uploader's unbound image,
// cannot reference an image bound to another room, and stays inside the room
// scope for valid references.
func TestImageMessageReferenceAccessControl(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	uploaderID, _, uploaderRoom := env.createLeader("图片上传者")
	otherID, _, otherRoom := env.createLeader("图片其他 agent")

	upload, err := env.app.UploadImage(ctx, uploaderID, pngBytes(48, 'v'))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	// A non-uploader cannot reference (or thereby bind) an unbound image. The
	// error is FORBIDDEN (same as file reference validation) and leaks no room,
	// uploader or content metadata.
	beforeOther := len(roomMessages(t, env, otherRoom))
	_, serr := env.callTool(otherID, "room_say", roomImagesSay(otherRoom, upload.ID))
	if serr == nil {
		t.Fatalf("non-uploader referenced unbound image")
	}
	if serr.Code != shared.CodeForbidden {
		t.Fatalf("non-uploader error code = %s (%s), want FORBIDDEN", serr.Code, serr.Message)
	}
	for _, secret := range []string{uploaderRoom, uploaderID, upload.SHA256} {
		if strings.Contains(serr.Message+" "+serr.Hint, secret) {
			t.Fatalf("forbidden error leaks %q: %v", secret, serr)
		}
	}
	if after := len(roomMessages(t, env, otherRoom)); after != beforeOther {
		t.Fatalf("rejected image message left residue: before=%d after=%d", beforeOther, after)
	}
	img, found, err := env.store.GetImage(ctx, upload.ID)
	if err != nil || !found {
		t.Fatalf("get image: found=%v err=%v", found, err)
	}
	if img.RoomID != "" || img.MessageID != "" {
		t.Fatalf("non-uploader bound unbound image: %+v", img)
	}

	// The uploader can reference its unbound image; the message is stored with
	// authoritative metadata and the image binds to that room and message.
	beforeUploader := len(roomMessages(t, env, uploaderRoom))
	if _, serr := env.callTool(uploaderID, "room_say", roomImagesSay(uploaderRoom, upload.ID)); serr != nil {
		t.Fatalf("uploader reference unbound image: %v", serr)
	}
	msgs := roomMessages(t, env, uploaderRoom)
	if len(msgs) != beforeUploader+1 {
		t.Fatalf("messages after uploader send = %d, want %d", len(msgs), beforeUploader+1)
	}
	firstMsg := msgs[len(msgs)-1]
	refs := decodeImageRefs(t, firstMsg)
	if len(refs) != 1 || refs[0].ID != upload.ID || refs[0].SHA256 != upload.SHA256 ||
		refs[0].Size != upload.Size || refs[0].ContentType != upload.ContentType ||
		refs[0].URL != env.app.imageURL(upload.ID) {
		t.Fatalf("stored image refs = %+v, upload = %+v", refs, upload)
	}
	img, _, _ = env.store.GetImage(ctx, upload.ID)
	if img.RoomID != uploaderRoom || img.MessageID != firstMsg.ID {
		t.Fatalf("image binding = %+v, want room %s msg %s", img, uploaderRoom, firstMsg.ID)
	}

	// A second reference in the same room is allowed (room scope already
	// granted) and keeps the first reference binding.
	if _, serr := env.callTool(uploaderID, "room_say", roomImagesSay(uploaderRoom, upload.ID)); serr != nil {
		t.Fatalf("same-room reference: %v", serr)
	}
	img, _, _ = env.store.GetImage(ctx, upload.ID)
	if img.RoomID != uploaderRoom || img.MessageID != firstMsg.ID {
		t.Fatalf("same-room reference changed binding: %+v", img)
	}

	// Another room (even for the uploader, who is a member of the bound room)
	// rejects a reference to an image bound to a different room, on both the
	// data.images and data.ref file paths. Binding and messages stay unchanged.
	office, hasOffice, err := env.store.OfficeRoomForLeader(ctx, uploaderID)
	if err != nil || !hasOffice {
		t.Fatalf("office room: ok=%v err=%v", hasOffice, err)
	}
	beforeOffice := len(roomMessages(t, env, office.ID))
	for _, payload := range []map[string]any{
		roomImagesSay(office.ID, upload.ID),
		roomFileRefSay(office.ID, upload.ID),
	} {
		if _, serr := env.callTool(uploaderID, "room_say", payload); serr == nil {
			t.Fatalf("cross-room reference succeeded: %v", payload)
		} else if serr.Code != shared.CodeForbidden {
			t.Fatalf("cross-room error = %s (%s), want FORBIDDEN", serr.Code, serr.Message)
		}
	}
	if after := len(roomMessages(t, env, office.ID)); after != beforeOffice {
		t.Fatalf("rejected cross-room reference left residue: before=%d after=%d", beforeOffice, after)
	}
	img, _, _ = env.store.GetImage(ctx, upload.ID)
	if img.RoomID != uploaderRoom || img.MessageID != firstMsg.ID {
		t.Fatalf("cross-room rejection changed binding: %+v", img)
	}
	beforeOther = len(roomMessages(t, env, otherRoom))
	if _, serr := env.callTool(otherID, "room_say", roomImagesSay(otherRoom, upload.ID)); serr == nil || serr.Code != shared.CodeForbidden {
		t.Fatalf("unauthorized bound-image reference = %v, want FORBIDDEN", serr)
	}
	if after := len(roomMessages(t, env, otherRoom)); after != beforeOther {
		t.Fatalf("rejected unauthorized reference left residue: before=%d after=%d", beforeOther, after)
	}

	// A room member other than the uploader may reference an image bound to
	// that same room (room-scoped read already grants access).
	created, err := env.app.CreateNiuma(ctx, uploaderID, shared.WorkerCreateInput{
		Name: "Niuma Image", Runtime: shared.RuntimeDSH, Prompt: "test",
	}, shared.BossMemberID)
	if err != nil {
		t.Fatalf("create niuma: %v", err)
	}
	niumaID, officeRoomID := created.Agent.ID, created.RoomID
	officeUpload, err := env.app.UploadImage(ctx, uploaderID, pngBytes(40, 'o'))
	if err != nil {
		t.Fatalf("upload office image: %v", err)
	}
	if _, serr := env.callTool(uploaderID, "room_say", roomImagesSay(officeRoomID, officeUpload.ID)); serr != nil {
		t.Fatalf("uploader bind office image: %v", serr)
	}
	if _, serr := env.callTool(niumaID, "room_read", map[string]any{"roomId": officeRoomID}); serr != nil {
		t.Fatalf("niuma room_read: %v", serr)
	}
	if _, serr := env.callTool(niumaID, "room_say", roomImagesSay(officeRoomID, officeUpload.ID)); serr != nil {
		t.Fatalf("same-room member reference: %v", serr)
	}
	niumaMsgs := roomMessages(t, env, officeRoomID)
	if len(niumaMsgs) != beforeOffice+2 {
		t.Fatalf("office messages = %d, want %d", len(niumaMsgs), beforeOffice+2)
	}
	bound, _, _ := env.store.GetImage(ctx, officeUpload.ID)
	if bound.RoomID != officeRoomID {
		t.Fatalf("office image binding = %+v", bound)
	}
}

// TestImageMessageReferenceConcurrentRooms checks that an uploader sending two
// messages with the same unbound image in different rooms at once cannot bind
// the image to both: exactly one room wins and the other message is rejected.
func TestImageMessageReferenceConcurrentRooms(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	uploaderID, _, uploaderRoom := env.createLeader("图片并发上传者")
	office, hasOffice, err := env.store.OfficeRoomForLeader(ctx, uploaderID)
	if err != nil || !hasOffice {
		t.Fatalf("office room: ok=%v err=%v", hasOffice, err)
	}
	upload, err := env.app.UploadImage(ctx, uploaderID, pngBytes(40, 'c'))
	if err != nil {
		t.Fatalf("upload: %v", err)
	}

	rooms := []string{uploaderRoom, office.ID}
	results := make([]*shared.Error, len(rooms))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, roomID := range rooms {
		wg.Add(1)
		go func(i int, roomID string) {
			defer wg.Done()
			<-start
			_, results[i] = env.callTool(uploaderID, "room_say", roomImagesSay(roomID, upload.ID))
		}(i, roomID)
	}
	close(start)
	wg.Wait()

	successRoom := ""
	for i, roomID := range rooms {
		if results[i] == nil {
			if successRoom != "" {
				t.Fatalf("image referenced in two rooms: %s and %s", successRoom, roomID)
			}
			successRoom = roomID
		} else if results[i].Code != shared.CodeForbidden {
			t.Fatalf("concurrent room %s error = %s (%s), want FORBIDDEN", roomID, results[i].Code, results[i].Message)
		}
	}
	if successRoom == "" {
		t.Fatalf("no concurrent reference succeeded: %+v %+v", results[0], results[1])
	}
	img, _, _ := env.store.GetImage(ctx, upload.ID)
	if img.RoomID != successRoom {
		t.Fatalf("image bound to room %s, successful message room %s", img.RoomID, successRoom)
	}
	for i, roomID := range rooms {
		msgs := roomMessages(t, env, roomID)
		if roomID == successRoom && len(msgs) != 1 {
			t.Fatalf("successful room %s messages = %d, want 1", roomID, len(msgs))
		}
		if roomID != successRoom && len(msgs) != 0 {
			t.Fatalf("rejected room %s has %d message(s), err=%v", roomID, len(msgs), results[i])
		}
	}
}
