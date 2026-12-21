package node

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Hub image materialization for agent deliveries: the Hub envelope carries
// image URLs; the node downloads each one and writes it under the agent's
// workspace so the agent can open it with the read tool, regardless of whether
// the runtime is multimodal.

// maxDeliveryImageBytes bounds one downloaded image (the Hub pool limit plus
// slack for headers); a larger body is rejected instead of filling the disk.
const maxDeliveryImageBytes = 8 << 20

// ImageFetcher downloads one Hub-pool image for a delivery. rawURL may be
// relative to the Hub base URL. It returns the bytes and the response content
// type.
type ImageFetcher interface {
	FetchImage(ctx context.Context, rawURL string) ([]byte, string, error)
}

// hubImageURLPattern matches the Hub image path inside a rendered envelope
// (absolute when server.public_url is configured, relative otherwise).
var hubImageURLPattern = regexp.MustCompile(`/api/v1/images/(img_[A-Za-z0-9_]+)`)

var deliveryImageExt = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// injectDeliveryImages rewrites one delivery text: every Hub image URL found is
// downloaded once to <agentDir>/.agent-groups/images/<id><ext> and a readable
// path section is inserted before the reply-contract note. A failed download is
// reported inline and never fails the delivery itself.
func (e *Executor) injectDeliveryImages(ctx context.Context, agentID, text string) string {
	if e.images == nil {
		return text
	}
	matches := hubImageURLPattern.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return text
	}
	seen := map[string]bool{}
	lines := make([]string, 0, len(matches))
	for _, match := range matches {
		imageID := match[1]
		if seen[imageID] {
			continue
		}
		seen[imageID] = true
		data, contentType, err := e.images.FetchImage(ctx, match[0])
		if err != nil {
			lines = append(lines, fmt.Sprintf("- %s: download failed: %s", imageID, e.sanitizeError(err.Error(), "")))
			continue
		}
		path, err := e.writeAgentImage(agentID, imageID, contentType, data)
		if err != nil {
			lines = append(lines, fmt.Sprintf("- %s: write failed: %s", imageID, e.sanitizeError(err.Error(), "")))
			continue
		}
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		lines = append(lines, fmt.Sprintf("- %s: %s (%s, %d bytes)", imageID, path, contentType, len(data)))
	}
	section := "image_files (read them with the read tool):\n" + strings.Join(lines, "\n") + "\n"
	const note = "note: 回复必须用 room_say"
	if idx := strings.Index(text, note); idx >= 0 {
		return text[:idx] + section + text[idx:]
	}
	return text + section
}

// writeAgentImage stores one image under the agent's workspace (0700 dirs,
// 0600 file, atomic rename) and returns the agent-readable absolute path.
func (e *Executor) writeAgentImage(agentID, imageID, contentType string, data []byte) (string, error) {
	dir, err := e.agentDir(agentID)
	if err != nil {
		return "", err
	}
	imagesDir := filepath.Join(dir, ".agent-groups", "images")
	if err := os.MkdirAll(imagesDir, 0o700); err != nil {
		return "", err
	}
	ext, ok := deliveryImageExt[contentType]
	if !ok {
		ext = ".bin"
	}
	path := filepath.Join(imagesDir, imageID+ext)
	tmp, err := os.CreateTemp(imagesDir, ".image-*")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		return "", err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return "", err
	}
	return path, nil
}

// HubImageFetcher downloads Hub images with the node's own bearer token.
type HubImageFetcher struct {
	Client *Client
	Token  string
}

// FetchImage resolves rawURL against the Hub base URL and downloads it.
func (f HubImageFetcher) FetchImage(ctx context.Context, rawURL string) ([]byte, string, error) {
	if f.Client == nil {
		return nil, "", fmt.Errorf("hub client is not configured")
	}
	target, err := url.Parse(rawURL)
	if err != nil {
		return nil, "", err
	}
	if !target.IsAbs() {
		base, berr := url.Parse(f.Client.BaseURL)
		if berr != nil {
			return nil, "", berr
		}
		target = base.ResolveReference(target)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+f.Token)
	resp, err := f.Client.HTTP.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("hub image %s: HTTP %d", target.Path, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxDeliveryImageBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(raw) > maxDeliveryImageBytes {
		return nil, "", fmt.Errorf("hub image %s exceeds %d bytes", target.Path, maxDeliveryImageBytes)
	}
	return raw, resp.Header.Get("Content-Type"), nil
}
