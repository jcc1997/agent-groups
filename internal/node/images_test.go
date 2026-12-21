package node

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeImageFetcher serves Hub image bytes by URL for delivery-injection tests.
type fakeImageFetcher struct {
	data  map[string][]byte
	errs  map[string]error
	calls []string
}

func (f *fakeImageFetcher) FetchImage(_ context.Context, rawURL string) ([]byte, string, error) {
	f.calls = append(f.calls, rawURL)
	if err := f.errs[rawURL]; err != nil {
		return nil, "", err
	}
	return f.data[rawURL], "image/png", nil
}

func TestInjectDeliveryImagesWritesAgentReadableFiles(t *testing.T) {
	root := t.TempDir()
	exec := newExecutor(nil, root, t.TempDir(), "test-version", testLogger())
	agentID := "leader-img"
	image := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3}
	fetcher := &fakeImageFetcher{data: map[string][]byte{"/api/v1/images/img_a": image}}
	exec.SetImageFetcher(fetcher)

	text := "[agent-groups delivery]\nroom: room_1\n" +
		`#1 [text] boss: look data={"images":[{"id":"img_a","url":"/api/v1/images/img_a"},{"id":"img_a","url":"/api/v1/images/img_a"}]}` + "\n" +
		"note: 回复必须用 room_say；知会/审批卡也用 room_say；无需回复调用 no_reply。\n"
	out := exec.injectDeliveryImages(context.Background(), agentID, text)

	path := filepath.Join(root, agentID, ".agent-groups", "images", "img_a.png")
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read injected image: %v", err)
	}
	if string(stored) != string(image) {
		t.Fatalf("injected bytes = %v, want %v", stored, image)
	}
	if !strings.Contains(out, path) || !strings.Contains(out, "image_files") {
		t.Fatalf("delivery text lacks readable image path:\n%s", out)
	}
	if strings.Index(out, "image_files") > strings.Index(out, "note: 回复必须用 room_say") {
		t.Fatalf("image section should precede the reply note:\n%s", out)
	}
	if len(fetcher.calls) != 1 {
		t.Fatalf("fetcher calls = %v, want one per image id", fetcher.calls)
	}

	// A failed download is reported inline and never drops the delivery.
	fetcher.errs = map[string]error{"/api/v1/images/img_b": errors.New("hub down")}
	out = exec.injectDeliveryImages(context.Background(), agentID,
		`data={"images":[{"id":"img_b","url":"/api/v1/images/img_b"}]}`+"\nnote: 回复必须用 room_say")
	if !strings.Contains(out, "img_b: download failed") || !strings.Contains(out, "hub down") {
		t.Fatalf("failed image not reported:\n%s", out)
	}

	// No fetcher / no image URL: text is returned unchanged.
	exec.SetImageFetcher(nil)
	if got := exec.injectDeliveryImages(context.Background(), agentID, text); got != text {
		t.Fatalf("text changed without fetcher")
	}
}

// HubImageFetcher resolves an absolute Hub URL and sends the node token.
func TestHubImageFetcherAbsoluteURLAndToken(t *testing.T) {
	payload := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 7}
	var gotPath, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotAuth = r.URL.Path, r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	fetcher := HubImageFetcher{Client: NewClient(srv.URL), Token: "agn_test"}
	raw, contentType, err := fetcher.FetchImage(context.Background(), srv.URL+"/api/v1/images/img_a")
	if err != nil {
		t.Fatalf("fetch absolute: %v", err)
	}
	if string(raw) != string(payload) || contentType != "image/png" {
		t.Fatalf("fetch result = %v %q", raw, contentType)
	}
	if gotPath != "/api/v1/images/img_a" || gotAuth != "Bearer agn_test" {
		t.Fatalf("request path=%q auth=%q", gotPath, gotAuth)
	}

	// Relative envelope URLs resolve against the Hub base URL.
	if _, _, err := fetcher.FetchImage(context.Background(), "/api/v1/images/img_b"); err != nil || gotPath != "/api/v1/images/img_b" {
		t.Fatalf("fetch relative path=%q err=%v", gotPath, err)
	}
}
