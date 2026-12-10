package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// maintenanceLoop periodically cleans tool-output tmp dirs and old async logs
// (D3 §2.2/D4 §5.4; B4 H7). The rotating hub.log handles its own retention.
func (a *App) maintenanceLoop(ctx context.Context) {
	a.RunMaintenance(ctx)
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.RunMaintenance(ctx)
		}
	}
}

// RunMaintenance runs one cleanup pass (also used by tests).
func (a *App) RunMaintenance(ctx context.Context) {
	retentionDays := a.tmpRetentionDays
	if retentionDays <= 0 {
		retentionDays = 7
	}
	maxPerAgentMB := a.tmpMaxPerAgentMB
	if maxPerAgentMB <= 0 {
		maxPerAgentMB = 200
	}
	cutoff := time.Now().Add(-time.Duration(retentionDays) * 24 * time.Hour)
	agentsDir := filepath.Join(a.dataDir, "agents")
	entries, err := os.ReadDir(agentsDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		agentID := entry.Name()
		tmpDir := filepath.Join(agentsDir, agentID, "work", ".agent-groups", "tmp")
		cleanDirByAge(tmpDir, cutoff)
		cleanDirBySize(tmpDir, int64(maxPerAgentMB)*1024*1024)
	}
	// Async container/image logs follow the same retention window.
	logsDir := filepath.Join(a.dataDir, "logs")
	cleanFilesByAge(filepath.Join(logsDir, "images"), cutoff)
	cleanFilesByAge(filepath.Join(logsDir, "execs"), cutoff)
	// obs traces/metrics are also retention-bound (D5/obs-shape).
	obsDir := filepath.Join(a.dataDir, "obs")
	cleanFilesByAge(obsDir, cutoff)
}

// cleanDirByAge removes a whole tool-output dir when older than cutoff.
func cleanDirByAge(dir string, cutoff time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.RemoveAll(path)
	}
}

// cleanDirBySize removes oldest entries until the dir fits maxBytes.
func cleanDirBySize(dir string, maxBytes int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	type item struct {
		path    string
		size    int64
		modTime time.Time
	}
	var items []item
	var total int64
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil {
			continue
		}
		size := info.Size()
		if entry.IsDir() {
			size = dirSize(filepath.Join(dir, entry.Name()))
		}
		items = append(items, item{path: filepath.Join(dir, entry.Name()), size: size, modTime: info.ModTime()})
		total += size
	}
	if total <= maxBytes {
		return
	}
	// Oldest first.
	for i := 0; i < len(items); i++ {
		for j := i + 1; j < len(items); j++ {
			if items[j].modTime.Before(items[i].modTime) {
				items[i], items[j] = items[j], items[i]
			}
		}
	}
	for _, it := range items {
		if total <= maxBytes {
			return
		}
		_ = os.RemoveAll(it.path)
		total -= it.size
	}
}

func dirSize(dir string) int64 {
	var total int64
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && info != nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func cleanFilesByAge(dir string, cutoff time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		if strings.HasSuffix(entry.Name(), ".log") || strings.HasSuffix(entry.Name(), ".jsonl") || strings.HasSuffix(entry.Name(), ".json") {
			_ = os.Remove(path)
		}
	}
}
