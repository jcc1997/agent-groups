package node

// M14 node self-update (hub-hosted artifacts) + REL-4 backup/health/rollback.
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
//  4. runs a bounded preflight (`<artifact> version`) to prove the new build
//     executes and reports the expected version;
//  5. atomically preserves the current executable as `<exe>.prev` and writes a
//     pending health-check state file (`<exe>.update.json`), then atomically
//     renames the new artifact over the executable and syscall.Exec's it in
//     place (same PID, so systemd/launchd need no change; the node reconnects
//     and sends node.hello with the new version).
//
// Startup health (REL-4): the freshly updated binary must complete the hub
// handshake (`node.welcome`) within the health timeout. If startup returns an
// error, the timeout elapses, or the binary crashes and is restarted (the
// attempt counter catches it), the node atomically restores `<exe>.prev`,
// clears the pending state, queues an UPDATE_FAILED ack for the original
// update command, and re-execs the previous binary. A successful handshake
// marks the update healthy while keeping `.prev` for explicit rollback.
//
// Explicit rollback: `ag node update --rollback` (local CLI) or a hub
// node.update frame with `action:"rollback"` restores `.prev` atomically.
//
// Old nodes that predate the node.update handler ignore the unknown frame
// type and must be upgraded manually once before hub-driven updates can work.
// Once a node runs this implementation, every later update is backed up and
// health-checked.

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
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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
	// to the executable; they are removed on failure and renamed on success.
	updateTempPattern = ".agent-groups-update-*"
	// updatePrevSuffix holds the last installed executable before an update.
	// It is kept after a healthy update for explicit/manual rollback.
	updatePrevSuffix = ".prev"
	// updateStateSuffix stores pending/healthy update metadata next to the exe.
	updateStateSuffix = ".update.json"
	// updateReportSuffix holds an UPDATE_FAILED ack to send after a rollback
	// reconnects to the hub.
	updateReportSuffix = ".update-report.json"

	updatePrevTempPattern   = ".agent-groups-prev-*"
	updateStateTempPattern  = ".agent-groups-state-*"
	updateReportTempPattern = ".agent-groups-report-*"

	// updateHealthMaxAttempts is the number of starts granted to a freshly
	// installed build before its pending health state forces a rollback. One
	// attempt means a crash on first start rolls back on the supervisor's next
	// restart instead of looping forever on a bad version.
	updateHealthMaxAttempts = 1
	// defaultUpdateHealthTimeout bounds how long a freshly updated binary may
	// take to start and complete node.hello/node.welcome before rollback.
	defaultUpdateHealthTimeout = 30 * time.Second
)

var (
	// updatePreflightTimeout bounds the `<artifact> version` probe run before
	// the executable is replaced.
	updatePreflightTimeout = 10 * time.Second
	// execSelf replaces the current process image. It only returns on error;
	// tests can override it to observe a successful update/rollback without
	// replacing the test binary.
	execSelf = syscall.Exec
	// nodeExecutable resolves the real executable path. Tests override it to
	// point update/rollback state at a temp directory instead of the test
	// binary.
	nodeExecutable = executablePath
)

// updateState is persisted next to the executable across the re-exec and any
// supervisor restarts so a bad build can be recognized and rolled back.
type updateState struct {
	TargetVersion   string `json:"targetVersion"`
	PreviousVersion string `json:"previousVersion,omitempty"`
	CommandID       string `json:"commandId,omitempty"`
	Attempts        int    `json:"attempts,omitempty"`
	Healthy         bool   `json:"healthy,omitempty"`
	UpdatedAt       string `json:"updatedAt,omitempty"`
}

// updateFailureReport is queued before an automatic rollback and flushed as a
// node.ack (UPDATE_FAILED) on the next successful hub handshake.
type updateFailureReport struct {
	CommandID       string `json:"commandId"`
	TargetVersion   string `json:"targetVersion,omitempty"`
	PreviousVersion string `json:"previousVersion,omitempty"`
	Error           string `json:"error"`
	At              string `json:"at,omitempty"`
}

// RollbackResult reports a completed local rollback of the node executable.
type RollbackResult struct {
	Executable      string
	RestoredVersion string
	ReplacedVersion string
}

func prevExecutablePath(exePath string) string { return exePath + updatePrevSuffix }
func updateStatePath(exePath string) string    { return exePath + updateStateSuffix }
func updateReportPath(exePath string) string   { return exePath + updateReportSuffix }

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

// nodeUpdateAckWriter is the single-frame writer handleNodeUpdate needs
// (*wsWriter in production). Tests pass a fake to pin the ack/slot ordering.
type nodeUpdateAckWriter interface {
	write(ctx context.Context, frame nodewire.Frame) error
}

// handleNodeUpdate processes one node.update frame (update or rollback). The
// caller has reserved the single update slot with beginNodeUpdate; this
// function always releases it. On failure it releases the slot BEFORE writing
// the UPDATE_FAILED ack — the Hub may send the next update as soon as it sees
// that ack, so it must find the slot free (#131). On success it never returns
// (the process image is replaced).
func (c *Client) handleNodeUpdate(ctx context.Context, cfg Config, frame nodewire.Frame, writer nodeUpdateAckWriter) {
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		c.endNodeUpdate()
	}
	// Safety net for unexpected exits: the slot can never stay stuck busy.
	defer release()
	ackFailure := func(reason string) {
		release()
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
	switch strings.TrimSpace(target.Action) {
	case "", nodewire.NodeUpdateActionUpdate:
		if _, ok := version.Parse(target.Version); !ok {
			ackFailure(fmt.Sprintf("invalid update target version %q", target.Version))
			return
		}
		if version.SameLabel(target.Version, Version) {
			ackFailure(fmt.Sprintf("node is already running version %s", Version))
			return
		}
		exe, err := nodeExecutable()
		if err != nil {
			ackFailure("resolve executable: " + err.Error())
			return
		}
		httpClient := &http.Client{Timeout: updateDownloadTimeout}
		if err := installNodeUpdate(ctx, httpClient, cfg.HubURL, cfg.Token, target, exe, Version); err != nil {
			ackFailure(err.Error())
			return
		}
		slog.Info("node update installed; re-executing", "version", target.Version,
			"platform", target.Platform, "executable", exe, "previous", Version)
		if err := execSelf(exe, os.Args, os.Environ()); err != nil {
			// The replacement never started; restore the previous binary so a
			// later service restart does not keep launching the new image.
			if _, rbErr := rollbackInstalledUpdate(exe); rbErr != nil {
				slog.Error("node update rollback after failed re-exec failed", "error", rbErr)
			}
			ackFailure("re-exec updated binary: " + err.Error())
			return
		}
	case nodewire.NodeUpdateActionRollback:
		exe, err := nodeExecutable()
		if err != nil {
			ackFailure("resolve executable: " + err.Error())
			return
		}
		res, err := rollbackInstalledUpdate(exe)
		if err != nil {
			ackFailure(err.Error())
			return
		}
		slog.Info("node rollback installed; re-executing", "from", res.ReplacedVersion,
			"to", res.RestoredVersion, "executable", exe, "commandId", target.CommandID)
		if err := execSelf(exe, os.Args, os.Environ()); err != nil {
			ackFailure("re-exec rolled back binary: " + err.Error())
			return
		}
	default:
		ackFailure(fmt.Sprintf("unsupported node.update action %q", target.Action))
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

// installNodeUpdate downloads the target artifact from the hub, verifies it,
// preflights it, preserves the current executable as `.prev`, persists pending
// health state, and atomically renames the new artifact over exePath. On any
// error exePath is untouched and no temp file is left behind.
func installNodeUpdate(ctx context.Context, httpClient *http.Client, hubURL, token string, target nodewire.NodeUpdate, exePath, currentVersion string) error {
	if err := validateUpdateTarget(target, exePath); err != nil {
		return err
	}
	tmp, err := downloadVerifiedUpdate(ctx, httpClient, hubURL, token, target, filepath.Dir(exePath))
	if err != nil {
		return err
	}
	tmpCommitted := false
	defer func() {
		if !tmpCommitted {
			_ = os.Remove(tmp)
		}
	}()
	if err := preflightUpdateBinary(ctx, tmp, target.Version); err != nil {
		return fmt.Errorf("update preflight: %w", err)
	}
	prevTmp, err := stagePreviousExecutable(exePath)
	if err != nil {
		return fmt.Errorf("backup current executable: %w", err)
	}
	prevCommitted := false
	defer func() {
		if !prevCommitted {
			_ = os.Remove(prevTmp)
		}
	}()
	state := updateState{
		TargetVersion:   target.Version,
		PreviousVersion: currentVersion,
		CommandID:       target.CommandID,
		UpdatedAt:       time.Now().UTC().Format(time.RFC3339),
	}
	stateTmp, err := writeUpdateStateTemp(exePath, state)
	if err != nil {
		return fmt.Errorf("write update state: %w", err)
	}
	stateCommitted := false
	defer func() {
		if !stateCommitted {
			_ = os.Remove(stateTmp)
		}
	}()
	if err := os.Rename(prevTmp, prevExecutablePath(exePath)); err != nil {
		return fmt.Errorf("save previous executable: %w", err)
	}
	prevCommitted = true
	if err := os.Rename(stateTmp, updateStatePath(exePath)); err != nil {
		return fmt.Errorf("commit update state: %w", err)
	}
	stateCommitted = true
	if err := os.Rename(tmp, exePath); err != nil {
		_ = clearUpdateState(exePath)
		return fmt.Errorf("install node update: %w", err)
	}
	tmpCommitted = true
	return nil
}

// preflightUpdateBinary runs the downloaded artifact's local `version`
// subcommand with a bounded timeout. It proves the new build can execute and
// reports the version promised by the hub manifest before replacing the
// currently working executable.
func preflightUpdateBinary(ctx context.Context, path, wantVersion string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	pctx, cancel := context.WithTimeout(ctx, updatePreflightTimeout)
	defer cancel()
	out, err := exec.CommandContext(pctx, path, "version").Output()
	if err != nil {
		if errors.Is(pctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("version probe timed out after %s", updatePreflightTimeout)
		}
		return fmt.Errorf("version probe failed: %w", err)
	}
	got := strings.TrimSpace(string(out))
	if !version.SameLabel(got, wantVersion) {
		return fmt.Errorf("version probe reported %q, want %s", got, wantVersion)
	}
	return nil
}

// stagePreviousExecutable writes a private copy (hardlink when possible, copy
// fallback) of the current executable to a temp file in the same directory. It
// is renamed to `.prev` only once the update is ready to commit.
func stagePreviousExecutable(exePath string) (string, error) {
	info, err := os.Lstat(exePath)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", exePath)
	}
	if info.Size() == 0 {
		return "", fmt.Errorf("%s is empty", exePath)
	}
	dir := filepath.Dir(exePath)
	f, err := os.CreateTemp(dir, updatePrevTempPattern)
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", err
	}
	if err := os.Remove(tmp); err != nil {
		return "", err
	}
	if err := os.Link(exePath, tmp); err == nil {
		return tmp, nil
	}
	// Fallback (filesystems without hardlinks): copy the bytes and mode.
	src, err := os.Open(exePath)
	if err != nil {
		return "", err
	}
	defer func() { _ = src.Close() }()
	dst, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = dst.Close()
			_ = os.Remove(tmp)
		}
	}()
	if _, err := io.Copy(dst, src); err != nil {
		return "", err
	}
	if err := dst.Chmod(info.Mode().Perm()); err != nil {
		return "", err
	}
	if err := dst.Sync(); err != nil {
		return "", err
	}
	if err := dst.Close(); err != nil {
		return "", err
	}
	cleanup = false
	return tmp, nil
}

// rollbackInstalledUpdate atomically restores `<exe>.prev` over exePath and
// clears pending/healthy update state. The previous binary is consumed (moved
// into place), so a second rollback without a new update reports no previous
// version.
func rollbackInstalledUpdate(exePath string) (RollbackResult, error) {
	if strings.TrimSpace(exePath) == "" {
		return RollbackResult{}, errors.New("rollback: executable path is required")
	}
	prevPath := prevExecutablePath(exePath)
	info, err := os.Lstat(prevPath)
	if errors.Is(err, os.ErrNotExist) {
		return RollbackResult{}, fmt.Errorf("no previous node version to roll back to (%s not found)", prevPath)
	}
	if err != nil {
		return RollbackResult{}, fmt.Errorf("inspect previous node binary: %w", err)
	}
	if !info.Mode().IsRegular() {
		return RollbackResult{}, fmt.Errorf("previous node binary %s is not a regular file", prevPath)
	}
	if info.Size() == 0 {
		return RollbackResult{}, fmt.Errorf("previous node binary %s is empty", prevPath)
	}
	if info.Mode().Perm()&0o111 == 0 {
		return RollbackResult{}, fmt.Errorf("previous node binary %s is not executable", prevPath)
	}
	res := RollbackResult{Executable: exePath}
	if st, ok, _ := loadUpdateState(exePath); ok {
		res.RestoredVersion = st.PreviousVersion
		res.ReplacedVersion = st.TargetVersion
	}
	if err := os.Rename(prevPath, exePath); err != nil {
		return RollbackResult{}, fmt.Errorf("restore previous node binary: %w", err)
	}
	if err := clearUpdateState(exePath); err != nil {
		slog.Warn("clear node update state after rollback failed", "error", err)
	}
	return res, nil
}

// RollbackNodeUpdate restores the previous node executable (`.prev`) for the
// currently running binary. It backs `ag node update --rollback`.
func RollbackNodeUpdate() (RollbackResult, error) {
	exe, err := nodeExecutable()
	if err != nil {
		return RollbackResult{}, fmt.Errorf("resolve node executable: %w", err)
	}
	return rollbackInstalledUpdate(exe)
}

// UpdateHealthCheck is active for a freshly installed build until it completes
// the hub handshake (Healthy) or fails/times out (automatic rollback).
type UpdateHealthCheck struct {
	exePath         string
	targetVersion   string
	previousVersion string
	commandID       string

	mu    sync.Mutex
	done  bool
	timer *time.Timer
}

// BeginUpdateHealthCheck is called at `node run` startup. When the running
// binary is a freshly installed update (pending state matches Version), it
// starts the health timer (or rolls back immediately if a previous attempt
// already failed). Other starts are a no-op returning (nil, nil).
func BeginUpdateHealthCheck() (*UpdateHealthCheck, error) {
	exe, err := nodeExecutable()
	if err != nil {
		slog.Warn("node update health check skipped: resolve executable", "error", err)
		return nil, nil
	}
	return beginUpdateHealthCheck(exe, Version, defaultUpdateHealthTimeout)
}

func beginUpdateHealthCheck(exePath, runningVersion string, timeout time.Duration) (*UpdateHealthCheck, error) {
	if timeout <= 0 {
		timeout = defaultUpdateHealthTimeout
	}
	st, ok, err := loadUpdateState(exePath)
	if err != nil {
		slog.Warn("node update state unreadable; discarding", "error", err)
		_ = clearUpdateState(exePath)
		return nil, nil
	}
	if !ok {
		return nil, nil
	}
	if !version.SameLabel(runningVersion, st.TargetVersion) {
		// Stale state: the update never committed (exe still old) or this is
		// already the previous/older binary.
		slog.Warn("discarding stale node update state", "runningVersion", runningVersion, "targetVersion", st.TargetVersion)
		_ = clearUpdateState(exePath)
		return nil, nil
	}
	if st.Healthy {
		return nil, nil
	}
	if st.Attempts >= updateHealthMaxAttempts {
		reason := fmt.Sprintf("node update to %s did not become healthy after %d attempt(s)", st.TargetVersion, st.Attempts)
		return rollbackAfterFailedStart(exePath, st, reason)
	}
	st.Attempts++
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := saveUpdateState(exePath, st); err != nil {
		slog.Warn("persist node update health attempt failed", "error", err)
	}
	h := &UpdateHealthCheck{
		exePath:         exePath,
		targetVersion:   st.TargetVersion,
		previousVersion: st.PreviousVersion,
		commandID:       st.CommandID,
	}
	h.mu.Lock()
	h.timer = time.AfterFunc(timeout, func() {
		h.Failed(fmt.Sprintf("node update to %s did not connect to the hub within %s", st.TargetVersion, timeout))
	})
	h.mu.Unlock()
	return h, nil
}

// Healthy marks the pending update healthy after node.welcome succeeded. It
// stops the rollback timer and persists Healthy state (keeping `.prev` available
// for explicit rollback).
func (h *UpdateHealthCheck) Healthy() {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.done {
		h.mu.Unlock()
		return
	}
	h.done = true
	if h.timer != nil {
		h.timer.Stop()
	}
	h.mu.Unlock()
	st, ok, err := loadUpdateState(h.exePath)
	if err != nil {
		slog.Warn("mark node update healthy: read state failed", "error", err)
		return
	}
	if !ok || !version.SameLabel(st.TargetVersion, h.targetVersion) {
		return
	}
	st.Healthy = true
	st.Attempts = 0
	st.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := saveUpdateState(h.exePath, st); err != nil {
		slog.Warn("mark node update healthy: save state failed", "error", err)
		return
	}
	slog.Info("node update healthy", "version", h.targetVersion, "previousVersion", h.previousVersion)
}

// Failed rolls back immediately when node startup fails before the handshake
// (including runNodeRun returning an error). Idempotent with Healthy/timer.
func (h *UpdateHealthCheck) Failed(reason string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.done {
		h.mu.Unlock()
		return
	}
	h.done = true
	if h.timer != nil {
		h.timer.Stop()
	}
	h.mu.Unlock()
	st, ok, err := loadUpdateState(h.exePath)
	if err != nil || !ok || !version.SameLabel(st.TargetVersion, h.targetVersion) {
		return
	}
	if _, err := rollbackAfterFailedStart(h.exePath, st, reason); err != nil {
		slog.Error("node update rollback/re-exec failed", "error", err)
	}
}

// rollbackAfterFailedStart queues an UPDATE_FAILED report for the hub, restores
// `.prev` and re-execs the previous binary. On rollback failure it clears
// pending state so a later restart cannot loop on the same broken update.
func rollbackAfterFailedStart(exePath string, st updateState, reason string) (*UpdateHealthCheck, error) {
	slog.Error("node update failed health check; rolling back",
		"targetVersion", st.TargetVersion, "previousVersion", st.PreviousVersion, "reason", reason)
	queueUpdateFailureReport(exePath, updateFailureReport{
		CommandID:       st.CommandID,
		TargetVersion:   st.TargetVersion,
		PreviousVersion: st.PreviousVersion,
		Error:           reason,
		At:              time.Now().UTC().Format(time.RFC3339),
	})
	res, err := rollbackInstalledUpdate(exePath)
	if err != nil {
		slog.Error("node update rollback failed",
			"targetVersion", st.TargetVersion, "previousVersion", st.PreviousVersion, "error", err)
		_ = clearUpdateState(exePath)
		return nil, fmt.Errorf("node update rollback: %w", err)
	}
	slog.Info("node update rolled back; re-executing previous binary",
		"from", res.ReplacedVersion, "to", res.RestoredVersion, "executable", exePath)
	if err := execSelf(exePath, os.Args, os.Environ()); err != nil {
		return nil, fmt.Errorf("re-exec rolled-back node binary: %w", err)
	}
	return &UpdateHealthCheck{
		exePath:         exePath,
		targetVersion:   st.TargetVersion,
		previousVersion: st.PreviousVersion,
		commandID:       st.CommandID,
		done:            true,
	}, nil
}

// flushUpdateFailureReport sends a queued UPDATE_FAILED ack for the last update
// command after a rollback reconnects to the hub. On write failure the report
// stays on disk for the next reconnect.
func (c *Client) flushUpdateFailureReport(writer *wsWriter) {
	exe, err := nodeExecutable()
	if err != nil {
		return
	}
	report, ok, err := loadUpdateFailureReport(exe)
	if err != nil || !ok {
		return
	}
	if strings.TrimSpace(report.CommandID) == "" {
		clearUpdateFailureReport(exe)
		return
	}
	if strings.TrimSpace(report.Error) == "" {
		report.Error = "node update failed"
	}
	payload, err := json.Marshal(nodewire.Ack{
		CommandID: report.CommandID,
		ErrorCode: shared.CodeUpdateFailed,
		Error:     report.Error,
	})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), wsWriteTimeout)
	defer cancel()
	if err := writer.write(ctx, nodewire.Frame{ID: report.CommandID, Type: nodewire.TypeNodeAck, Payload: payload}); err != nil {
		return
	}
	clearUpdateFailureReport(exe)
}

func loadUpdateState(exePath string) (updateState, bool, error) {
	raw, err := os.ReadFile(updateStatePath(exePath))
	if errors.Is(err, os.ErrNotExist) {
		return updateState{}, false, nil
	}
	if err != nil {
		return updateState{}, false, err
	}
	var st updateState
	if err := json.Unmarshal(raw, &st); err != nil {
		return updateState{}, false, fmt.Errorf("decode node update state: %w", err)
	}
	return st, true, nil
}

func saveUpdateState(exePath string, st updateState) error {
	tmp, err := writeUpdateStateTemp(exePath, st)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, updateStatePath(exePath)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func writeUpdateStateTemp(exePath string, st updateState) (string, error) {
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return "", err
	}
	raw = append(raw, '\n')
	f, err := os.CreateTemp(filepath.Dir(exePath), updateStateTempPattern)
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		return "", err
	}
	if _, err := f.Write(raw); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	cleanup = false
	return tmp, nil
}

func clearUpdateState(exePath string) error {
	if err := os.Remove(updateStatePath(exePath)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func queueUpdateFailureReport(exePath string, report updateFailureReport) {
	if strings.TrimSpace(report.CommandID) == "" {
		return
	}
	raw, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return
	}
	raw = append(raw, '\n')
	f, err := os.CreateTemp(filepath.Dir(exePath), updateReportTempPattern)
	if err != nil {
		slog.Warn("queue node update failure report failed", "error", err)
		return
	}
	tmp := f.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		return
	}
	if _, err := f.Write(raw); err != nil {
		return
	}
	if err := f.Sync(); err != nil {
		return
	}
	if err := f.Close(); err != nil {
		return
	}
	cleanup = false
	if err := os.Rename(tmp, updateReportPath(exePath)); err != nil {
		_ = os.Remove(tmp)
		slog.Warn("queue node update failure report failed", "error", err)
	}
}

func loadUpdateFailureReport(exePath string) (updateFailureReport, bool, error) {
	raw, err := os.ReadFile(updateReportPath(exePath))
	if errors.Is(err, os.ErrNotExist) {
		return updateFailureReport{}, false, nil
	}
	if err != nil {
		return updateFailureReport{}, false, err
	}
	var report updateFailureReport
	if err := json.Unmarshal(raw, &report); err != nil {
		return updateFailureReport{}, false, err
	}
	return report, true, nil
}

func clearUpdateFailureReport(exePath string) {
	if err := os.Remove(updateReportPath(exePath)); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("clear node update failure report failed", "error", err)
	}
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
