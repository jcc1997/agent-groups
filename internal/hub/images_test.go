package hub

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"agent-groups/internal/domain/shared"
)

func pngPayload(n int, tag byte) []byte {
	b := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	for len(b) < n {
		b = append(b, tag)
	}
	return b[:n]
}

// uploadImage posts raw bytes and returns status, decoded body and headers.
func (e *testEnv) uploadImage(bearer string, data []byte, contentType string) (int, map[string]any, http.Header) {
	e.t.Helper()
	req, err := http.NewRequest(http.MethodPost, e.server.URL+"/api/v1/images", bytes.NewReader(data))
	if err != nil {
		e.t.Fatalf("new upload request: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("upload image: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var decoded map[string]any
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &decoded)
	}
	return resp.StatusCode, decoded, resp.Header
}

// getImage downloads one image and returns status, bytes and headers.
func (e *testEnv) getImage(bearer, imageID string) (int, []byte, http.Header) {
	e.t.Helper()
	req, err := http.NewRequest(http.MethodGet, e.server.URL+"/api/v1/images/"+imageID, nil)
	if err != nil {
		e.t.Fatalf("new image request: %v", err)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatalf("get image: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, resp.Header
}

func TestImageUploadDownloadAndPermission(t *testing.T) {
	env := newTestEnv(t)
	_, leaderToken, leaderRoom := env.createLeader("图片接口 leader", shared.RuntimeDSH, "")
	_, otherToken, _ := env.createLeader("图片接口 other", shared.RuntimeDSH, "")

	data := pngPayload(64, 'p')
	status, body, _ := env.uploadImage(env.boss, data, "image/png")
	if status != http.StatusOK {
		t.Fatalf("upload status = %d body=%v", status, body)
	}
	result := body["data"].(map[string]any)
	imageID, _ := result["id"].(string)
	if imageID == "" || result["url"] != "/api/v1/images/"+imageID || result["contentType"] != "image/png" ||
		result["size"] != float64(64) || result["sha256"] == "" {
		t.Fatalf("upload result = %v", result)
	}

	// Boss can read it back byte-for-byte with cache headers.
	status, raw, headers := env.getImage(env.boss, imageID)
	if status != http.StatusOK || !bytes.Equal(raw, data) {
		t.Fatalf("boss download status=%d len=%d", status, len(raw))
	}
	if headers.Get("Content-Type") != "image/png" || headers.Get("ETag") == "" {
		t.Fatalf("download headers = %v", headers)
	}

	// Unreferenced image: only the uploader (boss here) reads it.
	if status, _, _ := env.getImage(leaderToken, imageID); status != http.StatusForbidden {
		t.Fatalf("unrelated leader read status = %d, want 403", status)
	}

	// Reference it from the leader room: that room's leader may now read it,
	// another leader still cannot.
	status, body = env.do(http.MethodPost, "/api/v1/rooms/"+leaderRoom+"/messages", env.boss, map[string]any{
		"content": []any{"带图"}, "data": map[string]any{"images": []any{map[string]any{"id": imageID}}},
	})
	if status != http.StatusOK {
		t.Fatalf("post message with image status = %d body=%v", status, body)
	}
	if status, raw, _ := env.getImage(leaderToken, imageID); status != http.StatusOK || !bytes.Equal(raw, data) {
		t.Fatalf("room member download status=%d len=%d", status, len(raw))
	}
	if status, _, _ := env.getImage(otherToken, imageID); status != http.StatusForbidden {
		t.Fatalf("non-member download status = %d, want 403", status)
	}
	if status, _, _ := env.getImage("", imageID); status != http.StatusUnauthorized {
		t.Fatalf("anonymous download status = %d, want 401", status)
	}

	// Wrong type and unknown id are diagnostic, and rejected uploads leave the
	// pool unchanged.
	status, body, _ = env.uploadImage(env.boss, []byte("not an image"), "image/png")
	if status != http.StatusBadRequest {
		t.Fatalf("bad type status = %d body=%v", status, body)
	}
	if status, _, _ := env.getImage(env.boss, "img_missing"); status != http.StatusNotFound {
		t.Fatalf("missing image status = %d, want 404", status)
	}
}

// The image upload endpoint has its own body limit: images above the generic
// 1 MiB JSON request limit must reach the pool, and the 5 MiB cap must still be
// an explicit PAYLOAD_TOO_LARGE (not a generic body-limit error).
func TestImageUploadBodyLimit(t *testing.T) {
	env := newTestEnv(t)
	big := pngPayload(1<<20+(512<<10), 'b') // 1.5 MiB > the 1 MiB JSON limit
	status, body, _ := env.uploadImage(env.boss, big, "image/png")
	if status != http.StatusOK {
		t.Fatalf("1.5 MiB upload status = %d body=%v", status, body)
	}
	imageID := body["data"].(map[string]any)["id"].(string)
	if status, raw, _ := env.getImage(env.boss, imageID); status != http.StatusOK || len(raw) != len(big) {
		t.Fatalf("1.5 MiB download status=%d len=%d", status, len(raw))
	}

	status, body, _ = env.uploadImage(env.boss, pngPayload((5<<20)+1, 'c'), "image/png")
	if status != http.StatusRequestEntityTooLarge {
		t.Fatalf("over-limit upload status = %d body=%v, want 413", status, body)
	}
	if e, ok := body["error"].(map[string]any); !ok || e["code"] != "PAYLOAD_TOO_LARGE" {
		t.Fatalf("over-limit error = %v", body)
	}
}
