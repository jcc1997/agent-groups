package node

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Hub image materialization for agent deliveries: the Hub envelope carries
// image URLs; the node downloads each one and writes it under the agent's
// workspace so the agent can open it with the read tool, regardless of whether
// the runtime is multimodal.

// maxDeliveryImageBytes bounds one downloaded image (the Hub pool limit plus
// slack for headers); a larger body is rejected instead of filling the disk.
const maxDeliveryImageBytes = 8 << 20

// defaultImageDownloadTimeout bounds one image download (connect + headers +
// body), independent of the delivery context, so a stalled Hub connection
// cannot hang the per-agent delivery worker forever. imageDownloadTimeout is a
// variable so tests can shorten it.
const defaultImageDownloadTimeout = 20 * time.Second

var imageDownloadTimeout = defaultImageDownloadTimeout

// Bounded Node-local cached-image retention defaults. They mirror the tool
// tmp policy (7 days / 200 MiB / 512 entries) and are enforced per agent under
// its .agent-groups/images directory on each successful image write.
const (
	defaultImageRetention = 7 * 24 * time.Hour
	defaultImageMaxBytes  = 200 << 20
	defaultImageMaxFiles  = 512
)

// imageRetentionFromEnv parses AG_NODE_IMAGE_RETENTION_DAYS (default 7; 0
// disables age-based pruning while size/count bounds remain active).
func imageRetentionFromEnv() time.Duration {
	raw := strings.TrimSpace(os.Getenv("AG_NODE_IMAGE_RETENTION_DAYS"))
	if raw == "" {
		return defaultImageRetention
	}
	days, err := strconv.Atoi(raw)
	if err != nil || days < 0 {
		return defaultImageRetention
	}
	return time.Duration(days) * 24 * time.Hour
}

// imageMaxBytesFromEnv parses AG_NODE_IMAGE_MAX_MB (default 200 MiB per agent;
// invalid/non-positive values keep the bounded default).
func imageMaxBytesFromEnv() int64 {
	raw := strings.TrimSpace(os.Getenv("AG_NODE_IMAGE_MAX_MB"))
	if raw == "" {
		return defaultImageMaxBytes
	}
	mb, err := strconv.Atoi(raw)
	if err != nil || mb <= 0 {
		return defaultImageMaxBytes
	}
	return int64(mb) << 20
}

// imageMaxFilesFromEnv parses AG_NODE_IMAGE_MAX_FILES (default 512 cached
// image files per agent; invalid/non-positive values keep the default).
func imageMaxFilesFromEnv() int {
	raw := strings.TrimSpace(os.Getenv("AG_NODE_IMAGE_MAX_FILES"))
	if raw == "" {
		return defaultImageMaxFiles
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return defaultImageMaxFiles
	}
	return n
}

// ImageFetcher downloads one Hub-pool image for a delivery. rawURL may be
// relative to the Hub base URL. It returns the bytes and the response content
// type.
type ImageFetcher interface {
	FetchImage(ctx context.Context, rawURL string) ([]byte, string, error)
}

// hubImageURLPattern matches the Hub image path inside a rendered envelope
// (absolute when server.public_url is configured, relative otherwise).
var hubImageURLPattern = regexp.MustCompile(`/api/v1/images/(img_[A-Za-z0-9_]+)`)

// deliveryImageIDPattern restricts image ids to one safe path segment before
// they become file names under the agent's images directory.
var deliveryImageIDPattern = regexp.MustCompile(`^img_[A-Za-z0-9_]+$`)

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
	written := make([]string, 0, len(matches))
	for _, match := range matches {
		imageID := match[1]
		if seen[imageID] {
			continue
		}
		seen[imageID] = true
		fetchCtx, cancel := context.WithTimeout(ctx, imageDownloadTimeout)
		data, contentType, err := e.images.FetchImage(fetchCtx, match[0])
		cancel()
		if err != nil {
			lines = append(lines, fmt.Sprintf("- %s: download failed: %s", imageID, e.sanitizeError(err.Error(), "")))
			continue
		}
		path, err := e.writeAgentImage(agentID, imageID, contentType, data)
		if err != nil {
			lines = append(lines, fmt.Sprintf("- %s: write failed: %s", imageID, e.sanitizeError(err.Error(), "")))
			continue
		}
		written = append(written, filepath.Base(path))
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		lines = append(lines, fmt.Sprintf("- %s: %s (%s, %d bytes)", imageID, path, contentType, len(data)))
	}
	if len(written) > 0 {
		keep := make(map[string]bool, len(written))
		for _, name := range written {
			keep[name] = true
		}
		if perr := e.pruneAgentImages(agentID, keep); perr != nil {
			e.log.Warn("agent images prune failed", "agentId", agentID,
				"error", e.sanitizeError(perr.Error(), ""))
		}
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
// Every path operation goes through os.Root rooted at the workspace root and
// then at the agent's .agent-groups/images directory: a symlinked agent
// workspace, .agent-groups, or images component is rejected, and a symlink
// swapped in concurrently cannot redirect the temp write, chmod, or rename
// outside that images root.
func (e *Executor) writeAgentImage(agentID, imageID, contentType string, data []byte) (string, error) {
	dir, err := e.agentDir(agentID)
	if err != nil {
		return "", err
	}
	if !deliveryImageIDPattern.MatchString(imageID) {
		return "", fmt.Errorf("invalid image id %q", imageID)
	}
	ext, ok := deliveryImageExt[contentType]
	if !ok {
		ext = ".bin"
	}
	fileName := imageID + ext
	if err := withAgentImagesRoot(e.workspaceRoot, agentID, true, func(imagesRoot *os.Root) error {
		return writeImagesFileAtomic(imagesRoot, fileName, data, 0o600)
	}); err != nil {
		return "", err
	}
	return filepath.Join(dir, ".agent-groups", "images", fileName), nil
}

// withAgentImagesRoot opens <workspaceRoot>/<agentID>/.agent-groups/images
// through nested os.Roots and runs fn with the images root. With create=true
// it creates the agent workspace (safe under the workspace root) and requires
// .agent-groups and images to be real 0700 directories, never symlinks.
func withAgentImagesRoot(workspaceRoot, agentID string, create bool, fn func(imagesRoot *os.Root) error) error {
	wsRoot, err := os.OpenRoot(workspaceRoot)
	if err != nil {
		return fmt.Errorf("open workspace root: %w", err)
	}
	defer wsRoot.Close()
	if create {
		if err := wsRoot.Mkdir(agentID, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("create agent workspace: %w", err)
		}
	}
	info, err := wsRoot.Lstat(agentID)
	if err != nil {
		return fmt.Errorf("stat agent workspace: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("agent workspace is not a directory")
	}
	agentRoot, err := wsRoot.OpenRoot(agentID)
	if err != nil {
		return fmt.Errorf("open agent workspace: %w", err)
	}
	defer agentRoot.Close()
	imagesRel := filepath.Join(".agent-groups", "images")
	for _, rel := range []string{".agent-groups", imagesRel} {
		if create {
			if err := ensurePrivateRootDir(agentRoot, rel); err != nil {
				return err
			}
			continue
		}
		if err := requirePrivateRootDir(agentRoot, rel); err != nil {
			return err
		}
	}
	imagesRoot, err := agentRoot.OpenRoot(imagesRel)
	if err != nil {
		return fmt.Errorf("open agent images dir: %w", err)
	}
	defer imagesRoot.Close()
	return fn(imagesRoot)
}

// requirePrivateRootDir rejects a missing/symlinked/non-directory component
// without creating or modifying anything (used by read/prune paths).
func requirePrivateRootDir(root *os.Root, name string) error {
	info, err := root.Lstat(name)
	if err != nil {
		return fmt.Errorf("stat %s: %w", name, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s must not be a symlink", name)
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", name)
	}
	return nil
}

// writeImagesFileAtomic writes a fresh random temp file inside the images root
// (O_EXCL, 0600), fsyncs, then renames it into place. Both names are confined
// to the already-open images directory fd, so a symlink cannot redirect either
// step; an existing symlink at the final name is replaced as a link (never
// followed).
func writeImagesFileAtomic(imagesRoot *os.Root, name string, data []byte, mode fs.FileMode) error {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Errorf("generate image temp name: %w", err)
	}
	tmpName := ".image-" + hex.EncodeToString(buf[:]) + ".tmp"
	f, err := imagesRoot.OpenFile(tmpName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("create image temp file: %w", err)
	}
	written, werr := f.Write(data)
	if werr == nil && written != len(data) {
		werr = errors.New("short write")
	}
	if werr == nil {
		werr = f.Sync()
	}
	cerr := f.Close()
	if werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = imagesRoot.Remove(tmpName)
		return fmt.Errorf("write image: %w", werr)
	}
	if err := imagesRoot.Chmod(tmpName, mode); err != nil {
		_ = imagesRoot.Remove(tmpName)
		return fmt.Errorf("secure image: %w", err)
	}
	if err := imagesRoot.Rename(tmpName, name); err != nil {
		_ = imagesRoot.Remove(tmpName)
		return fmt.Errorf("commit image: %w", err)
	}
	return nil
}

// pruneAgentImages enforces the per-agent cached-image retention policy inside
// <workspace>/<agentID>/.agent-groups/images. All reads/removes go through the
// images os.Root; keep names (written by the current delivery) are never
// evicted in the same pass, and symlinks are skipped (never followed).
func (e *Executor) pruneAgentImages(agentID string, keep map[string]bool) error {
	retention := e.imageRetention
	maxBytes := e.imageMaxBytes
	maxFiles := e.imageMaxFiles
	if maxBytes <= 0 {
		maxBytes = defaultImageMaxBytes
	}
	if maxFiles <= 0 {
		maxFiles = defaultImageMaxFiles
	}
	return withAgentImagesRoot(e.workspaceRoot, agentID, false, func(imagesRoot *os.Root) error {
		return pruneImagesDir(imagesRoot, keep, retention, maxBytes, maxFiles)
	})
}

// pruneImagesDir removes expired images and then the oldest remaining images
// until the file-count and byte caps hold, matching pruneToolTmp semantics.
func pruneImagesDir(imagesRoot *os.Root, keep map[string]bool, retention time.Duration, maxBytes int64, maxFiles int) error {
	dir, err := imagesRoot.Open(".")
	if err != nil {
		return fmt.Errorf("open images dir: %w", err)
	}
	entries, derr := dir.ReadDir(-1)
	_ = dir.Close()
	if derr != nil {
		return fmt.Errorf("read images dir: %w", derr)
	}
	type imageEntry struct {
		name    string
		size    int64
		modTime time.Time
	}
	var cutoff time.Time
	if retention > 0 {
		cutoff = time.Now().Add(-retention)
	}
	var total int64
	count := 0
	candidates := make([]imageEntry, 0, len(entries))
	for _, ent := range entries {
		name := ent.Name()
		if name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			continue
		}
		info, err := imagesRoot.Lstat(name)
		if err != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			continue
		}
		if keep[name] {
			total += info.Size()
			count++
			continue
		}
		if retention > 0 && info.ModTime().Before(cutoff) {
			_ = imagesRoot.Remove(name)
			continue
		}
		candidates = append(candidates, imageEntry{name: name, size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
		count++
	}
	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].modTime.Equal(candidates[j].modTime) {
			return candidates[i].modTime.Before(candidates[j].modTime)
		}
		return candidates[i].name < candidates[j].name
	})
	for i := 0; i < len(candidates) && (count > maxFiles || total > maxBytes); i++ {
		c := candidates[i]
		if err := imagesRoot.Remove(c.name); err == nil {
			count--
			total -= c.size
		}
	}
	return nil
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
