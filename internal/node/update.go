package node

// M14 node self-update (hub-hosted artifacts).
//
// The hub serves per-platform node binaries from its own data directory
// (<dataDir>/node-dist/<version>/manifest.json). When the boss requests an
// update, the hub sends a node.update frame with the target version, platform,
// hub-relative download path, sha256 and size. The node:
//
//  1. checks the target platform matches runtime.GOOS+"-"+runtime.GOARCH and the
//     target version differs from the running build;
//  2. GETs the hub-relative path with its own node bearer token (never a boss
//     token), streaming into a temp file in the SAME directory as the resolved
//     executable (atomic rename on the same filesystem);
//  3. verifies the downloaded byte count and sha256 against the frame, chmods
//     0755 and fsyncs; ANY failure removes the temp file and leaves the running
//     binary untouched, reporting UPDATE_FAILED via node.ack;
//  4. atomically renames over the executable and syscall.Exec's the new image
//     in place. The PID stays the same, so systemd/launchd need no change; the
//     node reconnects and sends node.hello with the new version.
//
// Old nodes that predate the node.update handler ignore the unknown frame
// type and must be upgraded manually once before hub-driven updates can work.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodedist"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/version"
)

const (
	// updateDownloadTimeout bounds one artifact download (large multi-platform
	// release binaries over a slow uplink).
	updateDownloadTimeout = 10 * time.Minute
	// updateTempPattern keeps in-progress downloads hidden and recognizable next
	// to the executable; they are removed on failure and overwritten on success.
	updateTempPattern = ".agent-groups-update-*"
)

// execSelf replaces the current process image. It only returns on error; tests
// can override it to observe a successful update without replacing the test
// binary.
var execSelf = syscall.Exec

// beginNodeUpdate reserves the single update slot; false when one is running.
func (c *Client) beginNodeUpdate() bool {
	c.updateMu.Lock()
	defer c.updateMu.Unlock()
	if c.updateBusy {
		return false
	}
	c.updateBusy = true
	return true
}

func (c *Client) endNodeUpdate() {
	c.updateMu.Lock()
	c.updateBusy = false
	c.updateMu.Unlock()
}

// handleNodeUpdate processes one node.update frame. On failure it reports
// UPDATE_FAILED via node.ack and keeps serving on the existing connection; on
// success it never returns (the process image is replaced).
func (c *Client) handleNodeUpdate(ctx context.Context, cfg Config, frame nodewire.Frame, writer *wsWriter) {
	ackFailure := func(reason string) {
		slog.Warn("node update failed", "commandId", frame.ID, "error", reason)
		ackCtx, cancel := context.WithTimeout(context.Background(), wsWriteTimeout)
		defer cancel()
		payload, _ := json.Marshal(nodewire.Ack{
			CommandID: frame.ID,
			ErrorCode: shared.CodeUpdateFailed,
			Error:     reason,
		})
		_ = writer.write(ackCtx, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
	}
	var target nodewire.NodeUpdate
	if err := json.Unmarshal(frame.Payload, &target); err != nil {
		ackFailure("invalid node.update payload: " + err.Error())
		return
	}
	if target.CommandID == "" {
		target.CommandID = frame.ID
	}
	if _, ok := version.Parse(target.Version); !ok {
		ackFailure(fmt.Sprintf("invalid update target version %q", target.Version))
		return
	}
	if version.SameLabel(target.Version, Version) {
		ackFailure(fmt.Sprintf("node is already running version %s", Version))
		return
	}
	exe, err := executablePath()
	if err != nil {
		ackFailure("resolve executable: " + err.Error())
		return
	}
	httpClient := &http.Client{Timeout: updateDownloadTimeout}
	if err := installNodeUpdate(ctx, httpClient, cfg.HubURL, cfg.Token, target, exe); err != nil {
		ackFailure(err.Error())
		return
	}
	slog.Info("node update installed; re-executing", "version", target.Version,
		"platform", target.Platform, "executable", exe)
	if err := execSelf(exe, os.Args, os.Environ()); err != nil {
		ackFailure("re-exec updated binary: " + err.Error())
		return
	}
}

// executablePath resolves os.Executable() through symlinks so an update
// replaces the real binary (symlinks pointing at it keep working).
func executablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return resolveExecutable(exe)
}

// resolveExecutable resolves symlinks and makes the executable path absolute.
func resolveExecutable(exe string) (string, error) {
	if strings.TrimSpace(exe) == "" {
		return "", errors.New("empty executable path")
	}
	resolved, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return "", err
	}
	return filepath.Abs(resolved)
}

// installNodeUpdate downloads the target artifact from the hub, verifies it
// and atomically renames it over exePath. On any error exePath is untouched
// and no temp file is left behind.
func installNodeUpdate(ctx context.Context, httpClient *http.Client, hubURL, token string, target nodewire.NodeUpdate, exePath string) error {
	if err := validateUpdateTarget(target, exePath); err != nil {
		return err
	}
	tmp, err := downloadVerifiedUpdate(ctx, httpClient, hubURL, token, target, filepath.Dir(exePath))
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, exePath); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("install node update: %w", err)
	}
	return nil
}

// validateUpdateTarget enforces the frame contract before any network or disk
// work: matching platform, well-formed version, hub-relative node-dist path,
// positive size and a 64-hex sha256.
func validateUpdateTarget(target nodewire.NodeUpdate, exePath string) error {
	if strings.TrimSpace(exePath) == "" {
		return errors.New("update executable path is required")
	}
	if _, ok := version.Parse(target.Version); !ok {
		return fmt.Errorf("invalid update target version %q", target.Version)
	}
	wantPlatform := platformName() + "-" + archName()
	if target.Platform != wantPlatform {
		return fmt.Errorf("update platform %q does not match this node (%s)", target.Platform, wantPlatform)
	}
	if !strings.HasPrefix(target.Path, nodedist.URLPrefix) || strings.HasPrefix(target.Path, "//") {
		return fmt.Errorf("update path %q is not a hub node-dist path", target.Path)
	}
	if u, err := url.Parse(target.Path); err != nil || u.IsAbs() || u.Host != "" {
		return fmt.Errorf("invalid update path %q", target.Path)
	}
	if target.Size <= 0 {
		return fmt.Errorf("invalid update size %d", target.Size)
	}
	if len(target.SHA256) != sha256.Size*2 {
		return errors.New("invalid update sha256")
	}
	if _, err := hex.DecodeString(target.SHA256); err != nil {
		return errors.New("invalid update sha256")
	}
	return nil
}

// downloadVerifiedUpdate streams target.Path from the hub into a temp file in
// destDir (same directory as the executable) while hashing it. It returns the
// temp path only after the byte count matches target.Size, the sha256 matches
// target.SHA256, mode 0755 is set and the file is synced/closed. Any failure
// removes the temp file.
func downloadVerifiedUpdate(ctx context.Context, httpClient *http.Client, hubURL, token string, target nodewire.NodeUpdate, destDir string) (string, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: updateDownloadTimeout}
	}
	if strings.TrimSpace(token) == "" {
		return "", errors.New("download node update: node token is required")
	}
	base := strings.TrimSpace(hubURL)
	if base == "" {
		return "", errors.New("download node update: hub URL is required")
	}
	reqURL := strings.TrimRight(base, "/") + target.Path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return "", fmt.Errorf("download node update: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download node update: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		// Drain a small bounded snippet so keep-alive connections are reusable
		// without surfacing server bodies in errors.
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
		return "", fmt.Errorf("download node update: HTTP %d", resp.StatusCode)
	}

	tmp, err := os.CreateTemp(destDir, updateTempPattern)
	if err != nil {
		return "", fmt.Errorf("create update temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()

	h := sha256.New()
	written, err := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, target.Size+1))
	if err != nil {
		return "", fmt.Errorf("download node update: %w", err)
	}
	if written != target.Size {
		return "", fmt.Errorf("update size mismatch: got %d bytes, want %d", written, target.Size)
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, target.SHA256) {
		return "", fmt.Errorf("update sha256 mismatch: got %s, want %s", got, strings.ToLower(target.SHA256))
	}
	if err := tmp.Chmod(0o755); err != nil {
		return "", fmt.Errorf("chmod update: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		return "", fmt.Errorf("sync update: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close update: %w", err)
	}
	cleanup = false
	return tmpName, nil
}
