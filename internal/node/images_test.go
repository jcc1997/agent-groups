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
	"time"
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
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat injected image: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("injected image mode = %o, want 600", got)
	}
	for _, dir := range []string{
		filepath.Join(root, agentID, ".agent-groups"),
		filepath.Join(root, agentID, ".agent-groups", "images"),
	} {
		dirInfo, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("stat %s: %v", dir, err)
		}
		if !dirInfo.IsDir() || dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("%s mode=%v want directory 700", dir, dirInfo.Mode())
		}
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

func TestInjectDeliveryImagesRejectsSymlinkEscape(t *testing.T) {
	image := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1}
	text := `data={"images":[{"id":"img_a","url":"/api/v1/images/img_a"}]}` + "\nnote: 回复必须用 room_say"
	newImageExec := func(t *testing.T, root string) *Executor {
		t.Helper()
		exec := newExecutor(nil, root, t.TempDir(), "test-version", testLogger())
		t.Cleanup(func() { _ = exec.Close() })
		exec.SetImageFetcher(&fakeImageFetcher{data: map[string][]byte{"/api/v1/images/img_a": image}})
		return exec
	}

	t.Run("agent workspace symlink", func(t *testing.T) {
		root := t.TempDir()
		exec := newImageExec(t, root)
		agentID := "agent-ws-link"
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(root, agentID)); err != nil {
			t.Fatalf("symlink agent workspace: %v", err)
		}
		out := exec.injectDeliveryImages(context.Background(), agentID, text)
		if !strings.Contains(out, "img_a: write failed") {
			t.Fatalf("symlinked workspace was not rejected:\n%s", out)
		}
		assertEmptyDir(t, outside)
	})

	t.Run(".agent-groups symlink", func(t *testing.T) {
		root := t.TempDir()
		exec := newImageExec(t, root)
		agentID := "agent-ag-link"
		agentDir := filepath.Join(root, agentID)
		if err := os.MkdirAll(agentDir, 0o700); err != nil {
			t.Fatalf("mkdir agent workspace: %v", err)
		}
		outside := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(agentDir, ".agent-groups")); err != nil {
			t.Fatalf("symlink .agent-groups: %v", err)
		}
		out := exec.injectDeliveryImages(context.Background(), agentID, text)
		if !strings.Contains(out, "img_a: write failed") {
			t.Fatalf("symlinked .agent-groups was not rejected:\n%s", out)
		}
		assertEmptyDir(t, outside)
	})

	t.Run("images symlink does not overwrite outside file", func(t *testing.T) {
		root := t.TempDir()
		exec := newImageExec(t, root)
		agentID := "agent-img-link"
		agDir := filepath.Join(root, agentID, ".agent-groups")
		if err := os.MkdirAll(agDir, 0o700); err != nil {
			t.Fatalf("mkdir .agent-groups: %v", err)
		}
		outside := t.TempDir()
		keep := []byte("keep-outside")
		outsideFile := filepath.Join(outside, "img_a.png")
		if err := os.WriteFile(outsideFile, keep, 0o600); err != nil {
			t.Fatalf("write outside file: %v", err)
		}
		if err := os.Symlink(outside, filepath.Join(agDir, "images")); err != nil {
			t.Fatalf("symlink images: %v", err)
		}
		out := exec.injectDeliveryImages(context.Background(), agentID, text)
		if !strings.Contains(out, "img_a: write failed") {
			t.Fatalf("symlinked images dir was not rejected:\n%s", out)
		}
		got, err := os.ReadFile(outsideFile)
		if err != nil || string(got) != string(keep) {
			t.Fatalf("outside file modified through images symlink: body=%q err=%v", got, err)
		}
		entries, err := os.ReadDir(outside)
		if err != nil {
			t.Fatalf("readdir outside: %v", err)
		}
		if len(entries) != 1 || entries[0].Name() != "img_a.png" {
			t.Fatalf("symlink escape created extra files outside: %v", entries)
		}
	})

	t.Run("symlinked image target is replaced not followed", func(t *testing.T) {
		root := t.TempDir()
		exec := newImageExec(t, root)
		agentID := "agent-target-link"
		imagesDir := filepath.Join(root, agentID, ".agent-groups", "images")
		if err := os.MkdirAll(imagesDir, 0o700); err != nil {
			t.Fatalf("mkdir images: %v", err)
		}
		outside := t.TempDir()
		secret := filepath.Join(outside, "secret.txt")
		keep := []byte("keep-outside")
		if err := os.WriteFile(secret, keep, 0o600); err != nil {
			t.Fatalf("write outside secret: %v", err)
		}
		target := filepath.Join(imagesDir, "img_a.png")
		if err := os.Symlink(secret, target); err != nil {
			t.Fatalf("symlink image target: %v", err)
		}
		out := exec.injectDeliveryImages(context.Background(), agentID, text)
		if strings.Contains(out, "img_a: write failed") {
			t.Fatalf("valid write failed with pre-existing target symlink:\n%s", out)
		}
		if got, err := os.ReadFile(secret); err != nil || string(got) != string(keep) {
			t.Fatalf("outside symlink target modified: body=%q err=%v", got, err)
		}
		info, err := os.Lstat(target)
		if err != nil {
			t.Fatalf("lstat image target: %v", err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			t.Fatalf("image target was not replaced by a regular file: mode=%v", info.Mode())
		}
		stored, err := os.ReadFile(target)
		if err != nil || string(stored) != string(image) {
			t.Fatalf("image bytes = %v err=%v, want %v", stored, err, image)
		}
	})
}

// blockingImageFetcher waits until the per-image download context expires.
type blockingImageFetcher struct{}

func (blockingImageFetcher) FetchImage(ctx context.Context, _ string) ([]byte, string, error) {
	<-ctx.Done()
	return nil, "", ctx.Err()
}

func TestInjectDeliveryImagesDownloadTimeout(t *testing.T) {
	exec, _ := newImageTestExecutor(t, t.TempDir(), nil)
	exec.SetImageFetcher(blockingImageFetcher{})
	prev := imageDownloadTimeout
	imageDownloadTimeout = 50 * time.Millisecond
	t.Cleanup(func() { imageDownloadTimeout = prev })

	start := time.Now()
	out := exec.injectDeliveryImages(context.Background(), "agent-timeout",
		`data={"images":[{"id":"img_slow","url":"/api/v1/images/img_slow"}]}`)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("image download did not respect timeout: elapsed %s", elapsed)
	}
	if !strings.Contains(out, "img_slow: download failed") || !strings.Contains(out, "context deadline exceeded") {
		t.Fatalf("timeout not reported inline:\n%s", out)
	}
}

func newImageTestExecutor(t *testing.T, root string, data map[string][]byte) (*Executor, string) {
	t.Helper()
	exec := newExecutor(nil, root, t.TempDir(), "test-version", testLogger())
	t.Cleanup(func() { _ = exec.Close() })
	if data != nil {
		exec.SetImageFetcher(&fakeImageFetcher{data: data})
	}
	return exec, root
}

func writeCachedImage(t *testing.T, agentDir, name, content string, age time.Duration) string {
	t.Helper()
	imagesDir := filepath.Join(agentDir, ".agent-groups", "images")
	if err := os.MkdirAll(imagesDir, 0o700); err != nil {
		t.Fatalf("mkdir images: %v", err)
	}
	path := filepath.Join(imagesDir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write cached image %s: %v", name, err)
	}
	ts := time.Now().Add(-age)
	if err := os.Chtimes(path, ts, ts); err != nil {
		t.Fatalf("chtimes cached image %s: %v", name, err)
	}
	return path
}

func TestImageRetentionAgeSizeCount(t *testing.T) {
	newImage := []byte{0x89, 'P', 'N', 'G', 1}

	t.Run("age", func(t *testing.T) {
		root := t.TempDir()
		exec, _ := newImageTestExecutor(t, root, map[string][]byte{"/api/v1/images/img_new": newImage})
		agentID := "agent-img-age"
		agentDir := filepath.Join(root, agentID)
		old := writeCachedImage(t, agentDir, "img_old.png", "old", 8*24*time.Hour)
		recent := writeCachedImage(t, agentDir, "img_recent.png", "recent", time.Hour)
		exec.imageRetention = 7 * 24 * time.Hour
		exec.imageMaxBytes = defaultImageMaxBytes
		exec.imageMaxFiles = defaultImageMaxFiles

		out := exec.injectDeliveryImages(context.Background(), agentID,
			`data={"images":[{"id":"img_new","url":"/api/v1/images/img_new"}]}`)
		if strings.Contains(out, "write failed") {
			t.Fatalf("write failed:\n%s", out)
		}
		if _, err := os.Stat(old); !os.IsNotExist(err) {
			t.Fatalf("expired image was not pruned: err=%v", err)
		}
		if _, err := os.Stat(recent); err != nil {
			t.Fatalf("recent image was pruned: %v", err)
		}
		if _, err := os.Stat(filepath.Join(agentDir, ".agent-groups", "images", "img_new.png")); err != nil {
			t.Fatalf("current image missing after prune: %v", err)
		}
	})

	t.Run("size cap evicts oldest", func(t *testing.T) {
		root := t.TempDir()
		exec, _ := newImageTestExecutor(t, root, map[string][]byte{"/api/v1/images/img_new": newImage})
		agentID := "agent-img-size"
		agentDir := filepath.Join(root, agentID)
		oldA := writeCachedImage(t, agentDir, "img_a.png", strings.Repeat("a", 80), 3*time.Hour)
		oldB := writeCachedImage(t, agentDir, "img_b.png", strings.Repeat("b", 80), 2*time.Hour)
		exec.imageRetention = 30 * 24 * time.Hour
		exec.imageMaxBytes = int64(len(newImage) + 80 + 50) // new 5 + oldB 80 <= 135; oldA pushes to 165
		exec.imageMaxFiles = defaultImageMaxFiles

		out := exec.injectDeliveryImages(context.Background(), agentID,
			`data={"images":[{"id":"img_new","url":"/api/v1/images/img_new"}]}`)
		if strings.Contains(out, "write failed") {
			t.Fatalf("write failed:\n%s", out)
		}
		if _, err := os.Stat(oldA); !os.IsNotExist(err) {
			t.Fatalf("oldest image not evicted by size cap: err=%v", err)
		}
		if _, err := os.Stat(oldB); err != nil {
			t.Fatalf("newer image was evicted: %v", err)
		}
		if _, err := os.Stat(filepath.Join(agentDir, ".agent-groups", "images", "img_new.png")); err != nil {
			t.Fatalf("current image missing after size prune: %v", err)
		}
	})

	t.Run("file count cap evicts oldest", func(t *testing.T) {
		root := t.TempDir()
		exec, _ := newImageTestExecutor(t, root, map[string][]byte{"/api/v1/images/img_new": newImage})
		agentID := "agent-img-count"
		agentDir := filepath.Join(root, agentID)
		oldA := writeCachedImage(t, agentDir, "img_a.png", "a", 3*time.Hour)
		oldB := writeCachedImage(t, agentDir, "img_b.png", "b", 2*time.Hour)
		oldC := writeCachedImage(t, agentDir, "img_c.png", "c", time.Hour)
		exec.imageRetention = 30 * 24 * time.Hour
		exec.imageMaxBytes = defaultImageMaxBytes
		exec.imageMaxFiles = 2

		out := exec.injectDeliveryImages(context.Background(), agentID,
			`data={"images":[{"id":"img_new","url":"/api/v1/images/img_new"}]}`)
		if strings.Contains(out, "write failed") {
			t.Fatalf("write failed:\n%s", out)
		}
		for _, gone := range []string{oldA, oldB} {
			if _, err := os.Stat(gone); !os.IsNotExist(err) {
				t.Fatalf("old image %s not evicted by count cap: err=%v", gone, err)
			}
		}
		for _, kept := range []string{oldC, filepath.Join(agentDir, ".agent-groups", "images", "img_new.png")} {
			if _, err := os.Stat(kept); err != nil {
				t.Fatalf("retained image %s missing: %v", kept, err)
			}
		}
	})

	t.Run("current delivery images are kept", func(t *testing.T) {
		root := t.TempDir()
		fetcher := &fakeImageFetcher{data: map[string][]byte{
			"/api/v1/images/img_a": []byte("aaaa"),
			"/api/v1/images/img_b": []byte("bbbb"),
		}}
		exec, _ := newImageTestExecutor(t, root, nil)
		exec.SetImageFetcher(fetcher)
		agentID := "agent-img-batch"
		agentDir := filepath.Join(root, agentID)
		old := writeCachedImage(t, agentDir, "img_old.png", "old", 2*time.Hour)
		exec.imageRetention = 30 * 24 * time.Hour
		exec.imageMaxBytes = defaultImageMaxBytes
		exec.imageMaxFiles = 1

		out := exec.injectDeliveryImages(context.Background(), agentID,
			`data={"images":[{"id":"img_a","url":"/api/v1/images/img_a"},{"id":"img_b","url":"/api/v1/images/img_b"}]}`)
		if strings.Contains(out, "write failed") {
			t.Fatalf("write failed:\n%s", out)
		}
		if _, err := os.Stat(old); !os.IsNotExist(err) {
			t.Fatalf("old image not evicted: err=%v", err)
		}
		for _, kept := range []string{"img_a.png", "img_b.png"} {
			if _, err := os.Stat(filepath.Join(agentDir, ".agent-groups", "images", kept)); err != nil {
				t.Fatalf("image %s from current delivery missing: %v", kept, err)
			}
		}
	})
}

func TestImageRetentionScopedAndSymlinkSafe(t *testing.T) {
	root := t.TempDir()
	exec, _ := newImageTestExecutor(t, root, map[string][]byte{"/api/v1/images/img_new": []byte("new")})
	agentID := "agent-img-scope"
	agentDir := filepath.Join(root, agentID)
	otherDir := filepath.Join(root, "agent-other")
	old := writeCachedImage(t, agentDir, "img_old.png", "old", 2*time.Hour)
	otherOld := writeCachedImage(t, otherDir, "img_old.png", "other", 2*time.Hour)

	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.png")
	if err := os.WriteFile(secret, []byte("keep-outside"), 0o600); err != nil {
		t.Fatalf("write outside secret: %v", err)
	}
	imagesDir := filepath.Join(agentDir, ".agent-groups", "images")
	link := filepath.Join(imagesDir, "img_link.png")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatalf("symlink outside file: %v", err)
	}
	readme := filepath.Join(agentDir, "README.md")
	if err := os.WriteFile(readme, []byte("keep"), 0o600); err != nil {
		t.Fatalf("write README: %v", err)
	}
	oldTime := time.Now().Add(-20 * 24 * time.Hour)
	_ = os.Chtimes(readme, oldTime, oldTime)

	exec.imageRetention = 7 * 24 * time.Hour
	exec.imageMaxBytes = defaultImageMaxBytes
	exec.imageMaxFiles = 1 // current image only; every other regular image is evicted

	out := exec.injectDeliveryImages(context.Background(), agentID,
		`data={"images":[{"id":"img_new","url":"/api/v1/images/img_new"}]}`)
	if strings.Contains(out, "write failed") {
		t.Fatalf("write failed:\n%s", out)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("own old image not pruned: err=%v", err)
	}
	if _, err := os.Stat(otherOld); err != nil {
		t.Fatalf("other agent's image was touched by this agent's prune: %v", err)
	}
	if body, err := os.ReadFile(secret); err != nil || string(body) != "keep-outside" {
		t.Fatalf("symlink target outside workspace was followed/modified: body=%q err=%v", body, err)
	}
	if body, err := os.ReadFile(readme); err != nil || string(body) != "keep" {
		t.Fatalf("non-images workspace file was touched: body=%q err=%v", body, err)
	}
	entries, err := os.ReadDir(imagesDir)
	if err != nil {
		t.Fatalf("readdir images: %v", err)
	}
	names := map[string]bool{}
	for _, ent := range entries {
		names[ent.Name()] = true
	}
	if len(names) != 2 || !names["img_new.png"] || !names["img_link.png"] {
		t.Fatalf("remaining images = %v, want current image + untouched symlink", names)
	}
}

func TestImageRetentionEnvParsing(t *testing.T) {
	t.Setenv("AG_NODE_IMAGE_RETENTION_DAYS", "")
	t.Setenv("AG_NODE_IMAGE_MAX_MB", "")
	t.Setenv("AG_NODE_IMAGE_MAX_FILES", "")
	if imageRetentionFromEnv() != defaultImageRetention ||
		imageMaxBytesFromEnv() != defaultImageMaxBytes ||
		imageMaxFilesFromEnv() != defaultImageMaxFiles {
		t.Fatalf("empty env should keep bounded defaults")
	}
	t.Setenv("AG_NODE_IMAGE_RETENTION_DAYS", "3")
	t.Setenv("AG_NODE_IMAGE_MAX_MB", "64")
	t.Setenv("AG_NODE_IMAGE_MAX_FILES", "32")
	if got := imageRetentionFromEnv(); got != 3*24*time.Hour {
		t.Fatalf("retention = %s, want 72h", got)
	}
	if got := imageMaxBytesFromEnv(); got != 64<<20 {
		t.Fatalf("max bytes = %d, want %d", got, 64<<20)
	}
	if got := imageMaxFilesFromEnv(); got != 32 {
		t.Fatalf("max files = %d, want 32", got)
	}
	t.Setenv("AG_NODE_IMAGE_RETENTION_DAYS", "0")
	t.Setenv("AG_NODE_IMAGE_MAX_MB", "-1")
	t.Setenv("AG_NODE_IMAGE_MAX_FILES", "bad")
	if imageRetentionFromEnv() != 0 || imageMaxBytesFromEnv() != defaultImageMaxBytes ||
		imageMaxFilesFromEnv() != defaultImageMaxFiles {
		t.Fatalf("zero/invalid env should disable age only and keep bounded defaults")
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
