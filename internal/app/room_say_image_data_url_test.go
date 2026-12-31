package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
)

const testPNGDataURL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

// #122 T122b: room_say image content that embeds a base64 data: URL is sent
// with an advisory IMAGE_DATA_URL warning instead of a hard rejection.
func TestRoomSayImageDataURLWarning(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("图床 leader")
	_, _, officeID := env.spawnWorker(leaderID, map[string]any{"name": "阿牛"})

	out, terr := env.callToolFull(leaderID, "room_say", map[string]any{
		"roomId": officeID,
		"messages": []map[string]any{{
			"kind": "text",
			"content": []any{
				"看这张图",
				map[string]any{"type": "image", "url": testPNGDataURL},
			},
		}},
	})
	if terr != nil {
		t.Fatalf("room_say with a data URL image = %v, want advisory-only success", terr)
	}
	res := out.(map[string]any)
	warning, _ := res["warning"].(string)
	if !strings.Contains(warning, "messages[0].content[1]") {
		t.Fatalf("warning = %q, want the content part path", warning)
	}
	if !strings.Contains(warning, "data:") || !strings.Contains(warning, "image_upload") ||
		!strings.Contains(warning, "/api/v1/images/<id>") {
		t.Fatalf("warning = %q, want the data URL advisory with the image_upload hint", warning)
	}
	warnings, ok := res["warnings"].([]any)
	if !ok || len(warnings) != 1 {
		t.Fatalf("warnings = %#v, want one %s entry", res["warnings"], ImageDataURLWarningCode)
	}
	w0, _ := warnings[0].(map[string]any)
	if w0["code"] != ImageDataURLWarningCode || !strings.Contains(w0["message"].(string), "data:") {
		t.Fatalf("warning entry = %#v, want code %s", w0, ImageDataURLWarningCode)
	}

	// The message was still stored, and its content image keeps the data URL
	// (legacy data URL rendering relies on it).
	msgs, err := env.store.RoomMessagesAfter(ctx, officeID, 0, 10)
	if err != nil || len(msgs) != 1 {
		t.Fatalf("stored messages = %d err=%v, want 1", len(msgs), err)
	}
	var storedURL string
	for _, part := range msgs[0].Content {
		if part.Type == shared.ContentTypeImage && part.Image != nil {
			storedURL = part.Image.URL
		}
	}
	if storedURL != testPNGDataURL {
		t.Fatalf("stored image url = %q, want the data URL kept verbatim", storedURL)
	}

	// Multiple offending parts are all listed.
	multi, terr := env.callToolFull(leaderID, "room_say", map[string]any{
		"roomId": officeID,
		"messages": []map[string]any{{
			"kind": "text",
			"content": []any{
				map[string]any{"type": "image", "url": testPNGDataURL},
				map[string]any{"type": "image", "url": "DATA:image/png;base64,AAAA"},
			},
		}},
	})
	if terr != nil {
		t.Fatalf("room_say with two data URL images = %v", terr)
	}
	multiWarnings, _ := multi.(map[string]any)["warnings"].([]any)
	if len(multiWarnings) != 1 {
		t.Fatalf("multi warnings = %#v, want one entry", multi.(map[string]any)["warnings"])
	}
	multiW0, _ := multiWarnings[0].(map[string]any)
	if msg := multiW0["message"].(string); !strings.Contains(msg, "messages[0].content[0]") ||
		!strings.Contains(msg, "messages[0].content[1]") {
		t.Fatalf("multi warning = %q, want both content part paths", msg)
	}
}

// A Hub image pool reference (the image_upload result) and ordinary https
// image URLs are the supported shapes: no warning, and the image reference is
// stored unchanged.
func TestRoomSayImagePoolReferenceHasNoDataURLWarning(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("图床引用 leader")
	_, _, officeID := env.spawnWorker(leaderID, map[string]any{"name": "阿牛"})

	up, err := env.app.UploadImage(ctx, leaderID, pngBytes(32, 'p'))
	if err != nil {
		t.Fatalf("UploadImage: %v", err)
	}
	for name, content := range map[string][]any{
		"pool ref": {"图床图", map[string]any{"type": "image", "id": up.ID, "url": up.URL, "contentType": up.ContentType}},
		"https":    {"外链图", map[string]any{"type": "image", "url": "https://example.com/shot.png"}},
		"empty":    {"只有文字", map[string]any{"type": "image"}},
	} {
		out, terr := env.callToolFull(leaderID, "room_say", map[string]any{
			"roomId":   officeID,
			"messages": []map[string]any{{"kind": "text", "content": content}},
		})
		if terr != nil {
			t.Fatalf("%s room_say = %v", name, terr)
		}
		res := out.(map[string]any)
		if warning, _ := res["warning"].(string); warning != "" {
			t.Fatalf("%s room_say warning = %q, want none", name, warning)
		}
		if _, ok := res["warnings"]; ok {
			t.Fatalf("%s room_say warnings = %#v, want none", name, res["warnings"])
		}
	}
	// The pool reference stored on the message keeps the authoritative url.
	msgs, err := env.store.RoomMessagesAfter(ctx, officeID, 0, 10)
	if err != nil || len(msgs) == 0 {
		t.Fatalf("stored messages = %d err=%v", len(msgs), err)
	}
	var found bool
	for _, m := range msgs {
		for _, part := range m.Content {
			if part.Type == shared.ContentTypeImage && part.Image != nil && part.Image.ID == up.ID {
				found = true
				if part.Image.URL != up.URL {
					t.Fatalf("stored pool image url = %q, want %q", part.Image.URL, up.URL)
				}
			}
		}
	}
	if !found {
		t.Fatalf("image pool reference not stored on any message")
	}
}

// Legacy messages that already carry a data URL image stay readable, and the
// data.images legacy-string write path still returns its actionable BAD_ARG
// (unchanged by the advisory).
func TestLegacyDataURLImageMessageStillReadable(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("历史图 leader")
	_, _, officeID := env.spawnWorker(leaderID, map[string]any{"name": "阿牛"})

	// New writes of legacy data.images strings were already rejected (image pool).
	if _, terr := env.callToolFull(leaderID, "room_say", map[string]any{
		"roomId":   officeID,
		"messages": []map[string]any{{"kind": "text", "content": []any{"旧格式"}, "data": map[string]any{"images": []string{testPNGDataURL}}}},
	}); terr == nil || terr.Code != shared.CodeBadArg {
		t.Fatalf("data.images legacy string error = %v, want BAD_ARG", terr)
	}

	legacy := shared.Message{
		ID: "msg_legacy_data_url", RoomID: officeID, Seq: 900,
		AuthorID: shared.BossMemberID, AuthorKind: shared.AuthorBoss, Kind: shared.MessageText,
		Content:   shared.Content{shared.TextPart("旧图"), shared.ImagePart(shared.ImageContent{URL: testPNGDataURL})},
		Data:      json.RawMessage(`{"images":["data:image/png;base64,iVBORw0KGgo="]}`),
		CreatedAt: nowString(),
	}
	if err := env.store.InsertMessage(ctx, legacy); err != nil {
		t.Fatalf("insert legacy message: %v", err)
	}
	page, err := env.app.ListMessagesPage(ctx, officeID, "", 0, 100)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	var found bool
	for _, m := range page.Messages {
		if m.ID != legacy.ID {
			continue
		}
		found = true
		if string(m.Data) != string(legacy.Data) {
			t.Fatalf("legacy data rewritten: %s", m.Data)
		}
		if len(m.Content) != 2 || m.Content[1].Image == nil || m.Content[1].Image.URL != testPNGDataURL {
			t.Fatalf("legacy content image changed: %#v", m.Content)
		}
	}
	if !found {
		t.Fatalf("legacy data URL message not readable")
	}
}

// Broadcast room_say keeps the per-room IMAGE_DATA_URL advisory visible in the
// per-room result (a broadcast response otherwise only carries messageIds).
func TestBroadcastRoomSayImageDataURLWarning(t *testing.T) {
	e := newM7Env(t)
	_, roomA := e.createLeader("Leader A")
	secID, _ := e.seedCoS()

	out, terr := broadcastCall(t, e, secID, map[string]any{
		"roomIds": []string{roomA},
		"messages": []map[string]any{{
			"content": []any{"看图", map[string]any{"type": "image", "url": testPNGDataURL}},
		}},
	})
	if terr != nil {
		t.Fatalf("broadcast room_say = %v, want advisory-only success", terr)
	}
	results := broadcastResults(t, out)
	if len(results) != 1 || results[0]["ok"] != true {
		t.Fatalf("broadcast results = %#v, want one ok room", results)
	}
	warning, _ := results[0]["warning"].(string)
	if !strings.Contains(warning, "data:") {
		t.Fatalf("broadcast per-room warning = %q, want the data URL advisory", warning)
	}
	warnings, _ := results[0]["warnings"].([]any)
	if len(warnings) != 1 {
		t.Fatalf("broadcast per-room warnings = %#v, want one entry", results[0]["warnings"])
	}
	if w0, _ := warnings[0].(map[string]any); w0["code"] != ImageDataURLWarningCode {
		t.Fatalf("broadcast warning entry = %#v, want code %s", warnings[0], ImageDataURLWarningCode)
	}
}
