package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/version"
)

// nodeVersionScript is an executable shell stand-in for a node binary; the
// update preflight runs it with `version` and expects the target build label.
func nodeVersionScript(label string) string {
	return "#!/bin/sh\nif [ \"$1\" = \"version\" ]; then echo " + label + "; exit 0; fi\nexit 0\n"
}

// installUpdateFromHub serves nodeVersionScript(newLabel) from an httptest hub
// and installs it over exePath, recording currentVersion as the previous build.
func installUpdateFromHub(t *testing.T, exePath, newLabel, currentVersion string) error {
	t.Helper()
	wantPlatform := platformName() + "-" + archName()
	body := nodeVersionScript(newLabel)
	path := "/api/v1/node-dist/" + newLabel + "/" + wantPlatform
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	target := nodewire.NodeUpdate{
		CommandID: "cmd-update-1",
		Version:   newLabel,
		Platform:  wantPlatform,
		Path:      path,
		SHA256:    sha256Hex(body),
		Size:      int64(len(body)),
	}
	return installNodeUpdate(context.Background(), srv.Client(), srv.URL, "node-token", target, exePath, currentVersion)
}

// installTestUpdate installs newVersion over an existing oldVersion script in
// dir and returns the executable path (with .prev and pending state present).
func installTestUpdate(t *testing.T, dir, oldLabel, newLabel string) string {
	t.Helper()
	exe := filepath.Join(dir, "agent-groups")
	if err := os.WriteFile(exe, []byte(nodeVersionScript(oldLabel)), 0o755); err != nil {
		t.Fatalf("write old exe: %v", err)
	}
	if err := installUpdateFromHub(t, exe, newLabel, oldLabel); err != nil {
		t.Fatalf("installNodeUpdate: %v", err)
	}
	return exe
}

type execRecord struct {
	argv0 string
	argv  []string
}

// captureExecSelf overrides execSelf so rollback/re-exec is observable without
// replacing the test process. Cleanup is registered on t.
func captureExecSelf(t *testing.T) <-chan execRecord {
	t.Helper()
	prev := execSelf
	ch := make(chan execRecord, 4)
	execSelf = func(argv0 string, argv []string, envv []string) error {
		ch <- execRecord{argv0: argv0, argv: append([]string(nil), argv...)}
		return nil
	}
	t.Cleanup(func() { execSelf = prev })
	return ch
}

func waitExec(t *testing.T, ch <-chan execRecord) execRecord {
	t.Helper()
	select {
	case rec := <-ch:
		return rec
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for re-exec")
		return execRecord{}
	}
}

func assertNoExec(t *testing.T, ch <-chan execRecord, wait time.Duration) {
	t.Helper()
	select {
	case rec := <-ch:
		t.Fatalf("unexpected re-exec: %+v", rec)
	case <-time.After(wait):
	}
}

func assertFileContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(got) != want {
		t.Fatalf("%s content = %q, want %q", path, got, want)
	}
}

func assertNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s exists or stat failed unexpectedly: %v", path, err)
	}
}

// TestBeginUpdateHealthCheckHealthyKeepsPrev: the new build connects within
// the timeout -> health state is recorded, the timer is stopped (no rollback)
// and .prev stays available for explicit rollback.
func TestBeginUpdateHealthCheckHealthyKeepsPrev(t *testing.T) {
	dir := t.TempDir()
	exe := installTestUpdate(t, dir, "v1.0.1-m14fix2", "v1.0.1-m14fix3")
	execCh := captureExecSelf(t)

	guard, err := beginUpdateHealthCheck(exe, "v1.0.1-m14fix3", 40*time.Millisecond)
	if err != nil {
		t.Fatalf("beginUpdateHealthCheck: %v", err)
	}
	if guard == nil {
		t.Fatal("beginUpdateHealthCheck returned nil guard for pending update")
	}
	st, ok, err := loadUpdateState(exe)
	if err != nil || !ok || st.Attempts != 1 || st.Healthy {
		t.Fatalf("state after begin = %+v ok=%v err=%v, want attempts=1 pending", st, ok, err)
	}
	guard.Healthy()
	st, ok, err = loadUpdateState(exe)
	if err != nil || !ok || !st.Healthy || st.Attempts != 0 {
		t.Fatalf("state after Healthy = %+v ok=%v err=%v, want healthy attempts=0", st, ok, err)
	}
	assertNoExec(t, execCh, 120*time.Millisecond)
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix3"))
	if _, err := os.Stat(prevExecutablePath(exe)); err != nil {
		t.Fatalf("healthy update removed .prev: %v", err)
	}
	// A later startup sees the healthy state and does not start a new timer.
	guard2, err := beginUpdateHealthCheck(exe, "v1.0.1-m14fix3", 20*time.Millisecond)
	if err != nil || guard2 != nil {
		t.Fatalf("healthy restart guard=%v err=%v, want no-op", guard2, err)
	}
}

// TestUpdateHealthTimeoutRollsBackAndReexecs: the new build never completes the
// hub handshake -> after the timeout it rolls back to .prev, queues an
// UPDATE_FAILED report and re-execs the previous binary (no loop).
func TestUpdateHealthTimeoutRollsBackAndReexecs(t *testing.T) {
	dir := t.TempDir()
	exe := installTestUpdate(t, dir, "v1.0.1-m14fix2", "v1.0.1-m14fix3")
	execCh := captureExecSelf(t)

	guard, err := beginUpdateHealthCheck(exe, "v1.0.1-m14fix3", 40*time.Millisecond)
	if err != nil {
		t.Fatalf("beginUpdateHealthCheck: %v", err)
	}
	if guard == nil {
		t.Fatal("beginUpdateHealthCheck returned nil guard")
	}
	rec := waitExec(t, execCh)
	if rec.argv0 != exe {
		t.Fatalf("re-exec argv0 = %q, want %q", rec.argv0, exe)
	}
	if !reflect.DeepEqual(rec.argv, os.Args) {
		t.Fatalf("re-exec args = %v, want %v", rec.argv, os.Args)
	}
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix2"))
	assertNotExist(t, prevExecutablePath(exe))
	assertNotExist(t, updateStatePath(exe))
	out, runErr := exec.Command(exe, "version").CombinedOutput()
	if runErr != nil || strings.TrimSpace(string(out)) != "v1.0.1-m14fix2" {
		t.Fatalf("restored binary not runnable: out=%q err=%v", out, runErr)
	}
	report, ok, err := loadUpdateFailureReport(exe)
	if err != nil || !ok {
		t.Fatalf("failure report ok=%v err=%v, want queued", ok, err)
	}
	if report.CommandID != "cmd-update-1" || report.TargetVersion != "v1.0.1-m14fix3" ||
		report.PreviousVersion != "v1.0.1-m14fix2" || !strings.Contains(report.Error, "did not connect to the hub") {
		t.Fatalf("failure report = %+v", report)
	}
	// After rollback, restarting the restored previous version is a no-op.
	next, err := beginUpdateHealthCheck(exe, "v1.0.1-m14fix2", time.Hour)
	if err != nil || next != nil {
		t.Fatalf("post-rollback begin guard=%v err=%v, want nil", next, err)
	}
	guard.Healthy()
	assertNoExec(t, execCh, 60*time.Millisecond)
}

// TestUpdateStartupFailureRollsBack: node startup returns an error before the
// handshake (e.g. config/init failure) -> immediate rollback + re-exec.
func TestUpdateStartupFailureRollsBack(t *testing.T) {
	dir := t.TempDir()
	exe := installTestUpdate(t, dir, "v1.0.1-m14fix2", "v1.0.1-m14fix3")
	execCh := captureExecSelf(t)

	guard, err := beginUpdateHealthCheck(exe, "v1.0.1-m14fix3", time.Hour)
	if err != nil || guard == nil {
		t.Fatalf("beginUpdateHealthCheck guard=%v err=%v", guard, err)
	}
	guard.Failed("node startup failed: config broken")
	rec := waitExec(t, execCh)
	if rec.argv0 != exe {
		t.Fatalf("re-exec argv0 = %q, want %q", rec.argv0, exe)
	}
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix2"))
	assertNotExist(t, prevExecutablePath(exe))
	assertNotExist(t, updateStatePath(exe))
	report, ok, err := loadUpdateFailureReport(exe)
	if err != nil || !ok || !strings.Contains(report.Error, "config broken") {
		t.Fatalf("failure report = %+v ok=%v err=%v", report, ok, err)
	}
	// Idempotent: a second Failed call (or the timer) must not re-exec again.
	guard.Failed("again")
	assertNoExec(t, execCh, 80*time.Millisecond)
}

// TestUpdateCrashRetryRollsBackOnNextStart: a previous start of the new build
// persisted attempts=1 then crashed before becoming healthy (supervisor
// restarted it). The next startup rolls back immediately instead of looping on
// the bad version.
func TestUpdateCrashRetryRollsBackOnNextStart(t *testing.T) {
	dir := t.TempDir()
	exe := installTestUpdate(t, dir, "v1.0.1-m14fix2", "v1.0.1-m14fix3")
	st, ok, err := loadUpdateState(exe)
	if err != nil || !ok {
		t.Fatalf("load pending state: ok=%v err=%v", ok, err)
	}
	st.Attempts = updateHealthMaxAttempts
	if err := saveUpdateState(exe, st); err != nil {
		t.Fatalf("seed crashed attempt: %v", err)
	}
	execCh := captureExecSelf(t)

	if _, err := beginUpdateHealthCheck(exe, "v1.0.1-m14fix3", time.Hour); err != nil {
		t.Fatalf("beginUpdateHealthCheck: %v", err)
	}
	rec := waitExec(t, execCh)
	if rec.argv0 != exe {
		t.Fatalf("re-exec argv0 = %q, want %q", rec.argv0, exe)
	}
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix2"))
	assertNotExist(t, prevExecutablePath(exe))
	assertNotExist(t, updateStatePath(exe))
	report, ok, err := loadUpdateFailureReport(exe)
	if err != nil || !ok || !strings.Contains(report.Error, "did not become healthy") {
		t.Fatalf("failure report = %+v ok=%v err=%v", report, ok, err)
	}
	assertNoExec(t, execCh, 80*time.Millisecond)
}

// TestBeginUpdateHealthCheckStaleStateCleared: pending state whose target does
// not match the running binary is a no-op and is discarded.
func TestBeginUpdateHealthCheckStaleStateCleared(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "agent-groups")
	if err := os.WriteFile(exe, []byte(nodeVersionScript("v1.0.1-m14fix2")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := saveUpdateState(exe, updateState{
		TargetVersion: "v1.0.1-m14fix3", PreviousVersion: "v1.0.1-m14fix2", CommandID: "cmd-old",
	}); err != nil {
		t.Fatal(err)
	}
	execCh := captureExecSelf(t)
	guard, err := beginUpdateHealthCheck(exe, "v1.0.1-m14fix2", time.Hour)
	if err != nil || guard != nil {
		t.Fatalf("stale state guard=%v err=%v, want nil", guard, err)
	}
	assertNotExist(t, updateStatePath(exe))
	assertNoExec(t, execCh, 50*time.Millisecond)
}

// TestRollbackInstalledUpdateManual: manual rollback restores .prev, clears
// state and reports versions; a second rollback (or missing .prev) errors
// clearly without touching the executable.
func TestRollbackInstalledUpdateManual(t *testing.T) {
	dir := t.TempDir()
	exe := installTestUpdate(t, dir, "v1.0.1-m14fix2", "v1.0.1-m14fix3")
	res, err := rollbackInstalledUpdate(exe)
	if err != nil {
		t.Fatalf("rollbackInstalledUpdate: %v", err)
	}
	if res.Executable != exe || res.RestoredVersion != "v1.0.1-m14fix2" || res.ReplacedVersion != "v1.0.1-m14fix3" {
		t.Fatalf("rollback result = %+v", res)
	}
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix2"))
	assertNotExist(t, prevExecutablePath(exe))
	assertNotExist(t, updateStatePath(exe))

	if _, err := rollbackInstalledUpdate(exe); err == nil || !strings.Contains(err.Error(), "no previous node version") {
		t.Fatalf("second rollback error = %v, want no previous node version", err)
	}
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix2"))

	// A rollback target that is not a regular executable file is rejected
	// without touching the current binary.
	if err := os.Mkdir(prevExecutablePath(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := rollbackInstalledUpdate(exe); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("rollback over directory error = %v, want not a regular file", err)
	}
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix2"))
	if err := os.Remove(prevExecutablePath(exe)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prevExecutablePath(exe), []byte("not executable"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := rollbackInstalledUpdate(exe); err == nil || !strings.Contains(err.Error(), "not executable") {
		t.Fatalf("non-executable .prev rollback error = %v", err)
	}
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix2"))
}

// TestRollbackNodeUpdateWrapper: the exported CLI entry point resolves the
// current executable and restores .prev (after a healthy update too).
func TestRollbackNodeUpdateWrapper(t *testing.T) {
	dir := t.TempDir()
	exe := installTestUpdate(t, dir, "v1.0.1-m14fix2", "v1.0.1-m14fix3")
	execCh := captureExecSelf(t)
	guard, err := beginUpdateHealthCheck(exe, "v1.0.1-m14fix3", time.Hour)
	if err != nil || guard == nil {
		t.Fatalf("beginUpdateHealthCheck guard=%v err=%v", guard, err)
	}
	guard.Healthy()
	prev := nodeExecutable
	nodeExecutable = func() (string, error) { return exe, nil }
	t.Cleanup(func() { nodeExecutable = prev })

	res, err := RollbackNodeUpdate()
	if err != nil {
		t.Fatalf("RollbackNodeUpdate: %v", err)
	}
	if res.RestoredVersion != "v1.0.1-m14fix2" || res.ReplacedVersion != "v1.0.1-m14fix3" {
		t.Fatalf("RollbackNodeUpdate result = %+v", res)
	}
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix2"))
	assertNoExec(t, execCh, 50*time.Millisecond)
}

// TestUpdateAfterRollbackCreatesFreshPrev: after rolling back to v1 the next
// update backs up the then-current v1 again and can roll back once more.
func TestUpdateAfterRollbackCreatesFreshPrev(t *testing.T) {
	dir := t.TempDir()
	exe := installTestUpdate(t, dir, "v1.0.1-m14fix2", "v1.0.1-m14fix3")
	if _, err := rollbackInstalledUpdate(exe); err != nil {
		t.Fatalf("first rollback: %v", err)
	}
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix2"))
	assertNotExist(t, prevExecutablePath(exe))
	if err := installUpdateFromHub(t, exe, "v1.0.1-m14fix4", "v1.0.1-m14fix2"); err != nil {
		t.Fatalf("re-install after rollback: %v", err)
	}
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix4"))
	assertFileContent(t, prevExecutablePath(exe), nodeVersionScript("v1.0.1-m14fix2"))
	st, ok, err := loadUpdateState(exe)
	if err != nil || !ok || st.TargetVersion != "v1.0.1-m14fix4" || st.PreviousVersion != "v1.0.1-m14fix2" || st.Attempts != 0 || st.Healthy {
		t.Fatalf("state after re-install = %+v ok=%v err=%v", st, ok, err)
	}
	if _, err := rollbackInstalledUpdate(exe); err != nil {
		t.Fatalf("second rollback: %v", err)
	}
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix2"))
	assertNotExist(t, prevExecutablePath(exe))
}

// TestInstallUpdateBackupFailureKeepsOldBinary: if the .prev path cannot be
// replaced (e.g. a directory occupies it), the update aborts without modifying
// the executable or leaving temp/state files.
func TestInstallUpdateBackupFailureKeepsOldBinary(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "agent-groups")
	oldBody := nodeVersionScript("v1.0.1-m14fix2")
	newBody := nodeVersionScript("v1.0.1-m14fix3")
	if err := os.WriteFile(exe, []byte(oldBody), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(prevExecutablePath(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	wantPlatform := platformName() + "-" + archName()
	path := "/api/v1/node-dist/v1.0.1-m14fix3/" + wantPlatform
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, newBody)
	}))
	defer srv.Close()
	target := nodewire.NodeUpdate{
		CommandID: "cmd-backup-fail",
		Version:   "v1.0.1-m14fix3",
		Platform:  wantPlatform,
		Path:      path,
		SHA256:    sha256Hex(newBody),
		Size:      int64(len(newBody)),
	}
	err := installNodeUpdate(context.Background(), srv.Client(), srv.URL, "node-token", target, exe, "v1.0.1-m14fix2")
	if err == nil || !strings.Contains(err.Error(), "save previous executable") {
		t.Fatalf("install with blocked .prev error = %v, want save previous executable", err)
	}
	assertFileContent(t, exe, oldBody)
	assertNotExist(t, updateStatePath(exe))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("entries after failed backup = %v, want only exe and .prev dir", names)
	}
}

// TestNodeUpdateFrameRollbackAndInvalidAction drives rollback via the wire
// frame: missing .prev reports UPDATE_FAILED with a clear error; a present
// .prev is restored and re-exec'd; unknown actions are rejected.
func TestNodeUpdateFrameRollbackAndInvalidAction(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "agent-groups")
	if err := os.WriteFile(exe, []byte(nodeVersionScript("v1.0.1-m14fix3")), 0o755); err != nil {
		t.Fatal(err)
	}
	prevExe := nodeExecutable
	nodeExecutable = func() (string, error) { return exe, nil }
	t.Cleanup(func() { nodeExecutable = prevExe })
	execCh := captureExecSelf(t)

	hub := newFakeHub(t, &nodewire.Welcome{
		NodeID:        "node-test",
		Protocol:      nodewire.ProtocolVersion,
		HubVersion:    "v1.0.1-m14fix3",
		NodeCompatMin: version.NodeCompatMin,
		NodeCompatMax: version.NodeCompatMax,
	})
	client := NewClient(hub.srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- client.RunWS(ctx, Config{
			HubURL: hub.srv.URL, NodeID: "node-test", Token: "node-token", Name: "node-test",
		}, nil)
	}()
	hub.waitHello(t)

	// 1) No .prev yet: rollback fails clearly via node.ack.
	payload, _ := json.Marshal(nodewire.NodeUpdate{CommandID: "rb-missing", Action: nodewire.NodeUpdateActionRollback})
	hub.send(t, nodewire.Frame{ID: "rb-missing", Type: nodewire.TypeNodeUpdate, Payload: payload})
	ack := hub.waitAck(t, "rb-missing")
	if ack.ErrorCode != shared.CodeUpdateFailed || !strings.Contains(ack.Error, "no previous node version") {
		t.Fatalf("missing .prev rollback ack = %+v", ack)
	}

	// 2) Unknown action rejected before touching the executable.
	payloadBad, _ := json.Marshal(nodewire.NodeUpdate{CommandID: "rb-bad", Action: "explode"})
	hub.send(t, nodewire.Frame{ID: "rb-bad", Type: nodewire.TypeNodeUpdate, Payload: payloadBad})
	ackBad := hub.waitAck(t, "rb-bad")
	if ackBad.ErrorCode != shared.CodeUpdateFailed || !strings.Contains(ackBad.Error, "unsupported node.update action") {
		t.Fatalf("invalid action ack = %+v", ackBad)
	}

	// 3) With a retained .prev, rollback succeeds and re-execs the old binary.
	if err := os.WriteFile(prevExecutablePath(exe), []byte(nodeVersionScript("v1.0.1-m14fix2")), 0o755); err != nil {
		t.Fatal(err)
	}
	payloadOK, _ := json.Marshal(nodewire.NodeUpdate{CommandID: "rb-ok", Action: nodewire.NodeUpdateActionRollback})
	hub.send(t, nodewire.Frame{ID: "rb-ok", Type: nodewire.TypeNodeUpdate, Payload: payloadOK})
	rec := waitExec(t, execCh)
	if rec.argv0 != exe {
		t.Fatalf("rollback re-exec argv0 = %q, want %q", rec.argv0, exe)
	}
	assertFileContent(t, exe, nodeVersionScript("v1.0.1-m14fix2"))
	assertNotExist(t, prevExecutablePath(exe))

	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("RunWS returned %v, want context.Canceled/nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RunWS to stop")
	}
}

// fakeUpdateAckWriter captures the node.update ack write so a test can inspect
// the update slot state at the exact moment the ack is written.
type fakeUpdateAckWriter struct {
	writeFn func(ctx context.Context, frame nodewire.Frame) error
}

func (w *fakeUpdateAckWriter) write(ctx context.Context, frame nodewire.Frame) error {
	if w.writeFn != nil {
		return w.writeFn(ctx, frame)
	}
	return nil
}

// TestNodeUpdateReleasesBusyBeforeFailureAck pins the #131 ordering: the
// single-update slot must already be free when the UPDATE_FAILED ack is
// written, not after handleNodeUpdate returns. The fake writer observes the
// slot from inside the ack write, so the assertion does not depend on
// goroutine scheduling (unlike a black-box ack->next-frame round trip).
func TestNodeUpdateReleasesBusyBeforeFailureAck(t *testing.T) {
	var c Client
	if !c.beginNodeUpdate() {
		t.Fatal("beginNodeUpdate() = false, want true")
	}
	payload, _ := json.Marshal(nodewire.NodeUpdate{CommandID: "rb-bad", Action: "explode"})
	ackSeen := false
	writer := &fakeUpdateAckWriter{writeFn: func(_ context.Context, frame nodewire.Frame) error {
		ackSeen = true
		if frame.Type != nodewire.TypeNodeAck {
			t.Errorf("frame type = %q, want %q", frame.Type, nodewire.TypeNodeAck)
		}
		var ack nodewire.Ack
		if err := json.Unmarshal(frame.Payload, &ack); err != nil {
			t.Errorf("decode ack: %v", err)
			return nil
		}
		if ack.ErrorCode != shared.CodeUpdateFailed || !strings.Contains(ack.Error, "unsupported node.update action") {
			t.Errorf("ack = %+v, want the unsupported action error", ack)
		}
		// A Hub that reacts to this ack immediately must be accepted: the slot
		// has to be free now, not only after handleNodeUpdate returns.
		if !c.beginNodeUpdate() {
			t.Errorf("update slot still busy when the failure ack was written; a follow-up update would be rejected as already in progress")
			return nil
		}
		c.endNodeUpdate()
		return nil
	}}
	c.handleNodeUpdate(context.Background(), Config{}, nodewire.Frame{ID: "rb-bad", Type: nodewire.TypeNodeUpdate, Payload: payload}, writer)
	if !ackSeen {
		t.Fatal("handleNodeUpdate wrote no node.ack")
	}
	if !c.beginNodeUpdate() {
		t.Fatal("update slot still busy after handleNodeUpdate returned")
	}
	c.endNodeUpdate()
}

// TestNodeUpdateFailureAckReleasesBusySlot pins the #131 contract: once the
// node answers an update with UPDATE_FAILED, the single-update slot is already
// free, so a frame sent immediately after that ack is accepted instead of
// racing the update goroutine's cleanup and failing with "another node update
// is already in progress". Repeating the failed-ack -> next-frame sequence
// makes the order deterministic without relying on scheduling luck.
func TestNodeUpdateFailureAckReleasesBusySlot(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "agent-groups")
	if err := os.WriteFile(exe, []byte(nodeVersionScript("v1.0.1-m14fix3")), 0o755); err != nil {
		t.Fatal(err)
	}
	prevExe := nodeExecutable
	nodeExecutable = func() (string, error) { return exe, nil }
	t.Cleanup(func() { nodeExecutable = prevExe })

	hub := newFakeHub(t, &nodewire.Welcome{
		NodeID:        "node-test",
		Protocol:      nodewire.ProtocolVersion,
		HubVersion:    "v1.0.1-m14fix3",
		NodeCompatMin: version.NodeCompatMin,
		NodeCompatMax: version.NodeCompatMax,
	})
	client := NewClient(hub.srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- client.RunWS(ctx, Config{
			HubURL: hub.srv.URL, NodeID: "node-test", Token: "node-token", Name: "node-test",
		}, nil)
	}()
	hub.waitHello(t)

	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("bad-%d", i)
		payload, _ := json.Marshal(nodewire.NodeUpdate{CommandID: id, Action: "explode"})
		hub.send(t, nodewire.Frame{ID: id, Type: nodewire.TypeNodeUpdate, Payload: payload})
		ack := hub.waitAck(t, id)
		if ack.ErrorCode != shared.CodeUpdateFailed || !strings.Contains(ack.Error, "unsupported node.update action") {
			t.Fatalf("iteration %d: invalid action ack = %+v, want the action error (busy slot not released before the ack)", i, ack)
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("RunWS returned %v, want context.Canceled/nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RunWS to stop")
	}
}

// TestRunWSFlushesUpdateFailureReport: after an automatic rollback the old
// binary reports UPDATE_FAILED for the original update command on reconnect and
// removes the queued report.
func TestRunWSFlushesUpdateFailureReport(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "agent-groups")
	if err := os.WriteFile(exe, []byte(nodeVersionScript("v1.0.1-m14fix2")), 0o755); err != nil {
		t.Fatal(err)
	}
	prevExe := nodeExecutable
	nodeExecutable = func() (string, error) { return exe, nil }
	t.Cleanup(func() { nodeExecutable = prevExe })
	queueUpdateFailureReport(exe, updateFailureReport{
		CommandID:       "cmd-update-1",
		TargetVersion:   "v1.0.1-m14fix3",
		PreviousVersion: "v1.0.1-m14fix2",
		Error:           "node update to v1.0.1-m14fix3 did not become healthy",
	})

	hub := newFakeHub(t, &nodewire.Welcome{
		NodeID:        "node-test",
		Protocol:      nodewire.ProtocolVersion,
		HubVersion:    "v1.0.1-m14fix3",
		NodeCompatMin: version.NodeCompatMin,
		NodeCompatMax: version.NodeCompatMax,
	})
	client := NewClient(hub.srv.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- client.RunWS(ctx, Config{
			HubURL: hub.srv.URL, NodeID: "node-test", Token: "node-token", Name: "node-test",
		}, nil)
	}()
	hub.waitHello(t)
	ack := hub.waitAck(t, "cmd-update-1")
	if ack.ErrorCode != shared.CodeUpdateFailed || !strings.Contains(ack.Error, "did not become healthy") {
		t.Fatalf("reported failure ack = %+v", ack)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(updateReportPath(exe)); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failure report file was not removed after flush")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatalf("RunWS returned %v, want context.Canceled/nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for RunWS to stop")
	}
}
