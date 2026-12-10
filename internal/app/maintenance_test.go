package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMaintenanceCleansTmpAndOldLogs(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) { d.TmpRetentionDays = 7; d.TmpMaxPerAgentMB = 200 })
	leaderID, _, _ := env.createLeader("周")
	agentWork := filepath.Join(env.dir, "agents", leaderID, "work")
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
	logOld := filepath.Join(env.dir, "logs", "images", "img_old.log")
	if err := os.MkdirAll(filepath.Dir(logOld), 0o700); err != nil {
		t.Fatalf("mkdir logs: %v", err)
	}
	if err := os.WriteFile(logOld, []byte("old log"), 0o600); err != nil {
		t.Fatalf("write log: %v", err)
	}
	if err := os.Chtimes(logOld, old, old); err != nil {
		t.Fatalf("chtimes log: %v", err)
	}

	env.app.RunMaintenance(context.Background())

	if _, err := os.Stat(tmpOld); !os.IsNotExist(err) {
		t.Fatalf("old tmp dir not cleaned: %v", err)
	}
	if _, err := os.Stat(tmpNew); err != nil {
		t.Fatalf("fresh tmp dir removed: %v", err)
	}
	if _, err := os.Stat(logOld); !os.IsNotExist(err) {
		t.Fatalf("old async log not cleaned: %v", err)
	}
}

func TestMaintenanceEnforcesPerAgentTmpBudget(t *testing.T) {
	env := newAppEnvOpts(t, func(d *Deps) { d.TmpRetentionDays = 7; d.TmpMaxPerAgentMB = 1 })
	leaderID, _, _ := env.createLeader("周")
	tmpDir := filepath.Join(env.dir, "agents", leaderID, "work", ".agent-groups", "tmp")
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
