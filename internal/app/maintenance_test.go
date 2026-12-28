package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/platform/obs"
)

func TestMaintenanceCleansTmpAndOldLogs(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) { d.TmpRetentionDays = 7; d.TmpMaxPerAgentMB = 200 })
	leaderID, _, _ := env.createLeader("周")
	agentWork := filepath.Join(env.dir, "tmp", leaderID)
	tmpOld := filepath.Join(agentWork, ".agent-groups", "tmp", "room_read-old")
	tmpNew := filepath.Join(agentWork, ".agent-groups", "tmp", "room_read-new")
	for _, dir := range []string{tmpOld, tmpNew} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "output.txt"), []byte("x"), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	old := time.Now().Add(-10 * 24 * time.Hour)
	if err := os.Chtimes(tmpOld, old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}

	env.app.RunMaintenance(context.Background())

	if _, err := os.Stat(tmpOld); !os.IsNotExist(err) {
		t.Fatalf("old tmp dir not cleaned: %v", err)
	}
	if _, err := os.Stat(tmpNew); err != nil {
		t.Fatalf("fresh tmp dir removed: %v", err)
	}
}

func TestMaintenanceEnforcesPerAgentTmpBudget(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) { d.TmpRetentionDays = 7; d.TmpMaxPerAgentMB = 1 })
	leaderID, _, _ := env.createLeader("周")
	tmpDir := filepath.Join(env.dir, "tmp", leaderID, ".agent-groups", "tmp")
	// Two dirs × ~0.8MB each exceed the 1MB per-agent cap; the oldest goes first.
	for i, name := range []string{"d1", "d2"} {
		dir := filepath.Join(tmpDir, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		blob := make([]byte, 800*1024)
		if err := os.WriteFile(filepath.Join(dir, "output.txt"), blob, 0o600); err != nil {
			t.Fatalf("write blob: %v", err)
		}
		ts := time.Now().Add(-time.Duration(i+1) * time.Minute)
		if err := os.Chtimes(dir, ts, ts); err != nil {
			t.Fatalf("chtimes: %v", err)
		}
	}
	env.app.RunMaintenance(context.Background())
	// d2 has the older mtime (i=1 → -2min), so it is evicted first.
	if _, err := os.Stat(filepath.Join(tmpDir, "d2")); !os.IsNotExist(err) {
		t.Fatalf("oldest tmp dir not cleaned by size cap: %v", err)
	}
}

func TestMaintenanceBoundsFreshActiveLogs(t *testing.T) {
	rot := obs.LogRotation{MaxFileBytes: 1024, MaxBackups: 2, Retention: 24 * time.Hour, MaxTotalMB: 1}
	env := newAppEnvOpts(t, func(d *Deps) {
		d.ObsRotation = rot
		d.Metrics = false
		d.TurnRecords = false
	})
	now := time.Now()
	obsDir := filepath.Join(env.dir, "obs")
	logsDir := filepath.Join(env.dir, "logs")
	turnsDir := filepath.Join(logsDir, "turns", "ag_1")
	for _, dir := range []string{obsDir, logsDir, turnsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	blob := make([]byte, 4096)
	for _, p := range []string{
		filepath.Join(obsDir, "traces.jsonl"),
		filepath.Join(obsDir, "metrics.jsonl"),
		filepath.Join(logsDir, "node.log"),
	} {
		if err := os.WriteFile(p, blob, 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	// Fresh rotated files beyond maxBackups or past retention are removed.
	freshRotated := filepath.Join(logsDir, "node.log.3")
	oldRotated := filepath.Join(logsDir, "node.log.1")
	hubLog := filepath.Join(logsDir, "hub.log")
	for _, p := range []string{freshRotated, oldRotated, hubLog} {
		if err := os.WriteFile(p, []byte("line\n"), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}
	old := now.Add(-48 * time.Hour)
	if err := os.Chtimes(oldRotated, old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	// Turn records: stale date with fresh mtime is deleted by date; today kept.
	todayFile := filepath.Join(turnsDir, time.Now().UTC().Format("2006-01-02")+".jsonl")
	oldDateFile := filepath.Join(turnsDir, "2020-01-01.jsonl")
	todayRotatedBump := todayFile + ".3"
	for _, p := range []string{todayFile, oldDateFile, todayRotatedBump} {
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatalf("write %s: %v", p, err)
		}
	}

	env.app.RunMaintenance(context.Background())

	for _, p := range []string{
		filepath.Join(obsDir, "traces.jsonl"),
		filepath.Join(obsDir, "metrics.jsonl"),
		filepath.Join(logsDir, "node.log"),
	} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("active %s missing: %v", p, err)
		}
		if info.Size() != 0 {
			t.Fatalf("fresh active %s size = %d, want truncated to 0", filepath.Base(p), info.Size())
		}
	}
	for _, p := range []string{freshRotated, oldRotated, oldDateFile, todayRotatedBump} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s should be removed: %v", filepath.Base(p), err)
		}
	}
	if _, err := os.Stat(hubLog); err != nil {
		t.Fatalf("small fresh hub.log removed: %v", err)
	}
	if _, err := os.Stat(todayFile); err != nil {
		t.Fatalf("today turn file removed: %v", err)
	}
}

func TestMaintenanceTotalCapTruncatesFreshActiveFiles(t *testing.T) {
	rot := obs.LogRotation{MaxFileBytes: 2 << 20, MaxBackups: 2, Retention: 24 * time.Hour, MaxTotalMB: 1}
	env := newAppEnvOpts(t, func(d *Deps) {
		d.ObsRotation = rot
		d.Metrics = false
		d.TurnRecords = false
	})
	obsDir := filepath.Join(env.dir, "obs")
	turnsDir := filepath.Join(env.dir, "logs", "turns", "ag_1")
	for _, dir := range []string{obsDir, turnsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}
	blob := make([]byte, 700*1024)
	older := filepath.Join(obsDir, "traces.jsonl")
	newer := filepath.Join(obsDir, "metrics.jsonl")
	// Pin the older file's mtime before creating the newer one: the app's
	// startup maintenance loop runs concurrently with the test, and if it saw
	// both fresh files with the same mtime it could tie-break by name
	// (metrics.jsonl first) and leave traces.jsonl over the total cap.
	if err := os.WriteFile(older, blob, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	t1 := time.Now().Add(-10 * time.Second)
	if err := os.Chtimes(older, t1, t1); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	if err := os.WriteFile(newer, blob, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	yesterday := time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02") + ".jsonl"
	today := time.Now().UTC().Format("2006-01-02") + ".jsonl"
	for i, name := range []string{yesterday, today} {
		p := filepath.Join(turnsDir, name)
		if err := os.WriteFile(p, blob, 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		ts := time.Now().Add(-time.Duration(i+1) * time.Minute)
		if err := os.Chtimes(p, ts, ts); err != nil {
			t.Fatalf("chtimes: %v", err)
		}
	}

	env.app.RunMaintenance(context.Background())

	total := dirSize(obsDir)
	if total > int64(rot.MaxTotalMB)*1024*1024 {
		t.Fatalf("obs total = %d, want <= %d", total, rot.MaxTotalMB*1024*1024)
	}
	if info, err := os.Stat(older); err == nil && info.Size() != 0 {
		t.Fatalf("oldest fresh active obs file not truncated: %d", info.Size())
	}
	turnsTotal := dirSize(filepath.Join(env.dir, "logs", "turns"))
	if turnsTotal > int64(rot.MaxTotalMB)*1024*1024 {
		t.Fatalf("turns total = %d, want <= %d", turnsTotal, rot.MaxTotalMB*1024*1024)
	}
}

func TestMaintenanceConcurrentWithActiveWriter(t *testing.T) {
	rot := obs.LogRotation{MaxFileBytes: 2048, MaxBackups: 2, Retention: time.Hour, MaxTotalMB: 1}
	env := newAppEnvOpts(t, func(d *Deps) {
		d.ObsRotation = rot
		d.Metrics = false
		d.TurnRecords = false
	})
	path := filepath.Join(env.dir, "obs", "traces.jsonl")
	w, err := obs.NewRotatingWriterWithRotation(path, rot)
	if err != nil {
		t.Fatalf("writer: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		pad := strings.Repeat("x", 120)
		for i := 0; i < 150; i++ {
			line := []byte(`{"trace_id":"abc","pad":"` + pad + `"}` + "\n")
			if _, err := w.Write(line); err != nil {
				t.Errorf("write: %v", err)
				return
			}
		}
	}()
	for i := 0; i < 8; i++ {
		env.app.RunMaintenance(context.Background())
		time.Sleep(time.Millisecond)
	}
	<-done
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(env.dir, "obs"))
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "traces.jsonl") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(env.dir, "obs", e.Name()))
		if err != nil {
			t.Fatalf("read %s: %v", e.Name(), err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			if line == "" {
				continue
			}
			var rec map[string]any
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				t.Fatalf("invalid line after concurrent maintenance in %s: %v (%q)", e.Name(), err, line)
			}
		}
	}
}
