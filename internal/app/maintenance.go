package app

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"agent-groups/internal/platform/obs"
)

// maintenanceLoop periodically cleans tool-output tmp dirs and bounds obs/log
// files (D3 §2.2/D4 §5.4; B4 H7). The rotating writers handle active files;
// maintenance enforces retention, backup count, per-file and total caps even
// for fresh-mtime files that keep being appended to.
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
	tmpRoot := filepath.Join(a.dataDir, "tmp")
	entries, err := os.ReadDir(tmpRoot)
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			agentID := entry.Name()
			tmpDir := filepath.Join(tmpRoot, agentID, ".agent-groups", "tmp")
			cleanDirByAge(tmpDir, cutoff)
			cleanDirBySize(tmpDir, int64(maxPerAgentMB)*1024*1024)
		}
	}
	// obs traces/metrics and logs (hub.log/node.log/runtime logs + turns) are
	// bounded by obs.retention_days / obs.max_total_mb, plus per-file rotation.
	rotation := a.obsRotation.Normalize()
	logsDir := filepath.Join(a.dataDir, "logs")
	pruneFlatLogs(filepath.Join(a.dataDir, "obs"), rotation)
	pruneFlatLogs(logsDir, rotation)
	if a.turnRecorder != nil {
		a.turnRecorder.CloseInactive(time.Now())
	}
	pruneTurnLogs(filepath.Join(logsDir, "turns"), rotation)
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

// splitRotation decodes "<base>" / "<base>.<N>" rotation file names.
func splitRotation(name string) (base string, index int, rotated bool) {
	dot := strings.LastIndexByte(name, '.')
	if dot <= 0 || dot == len(name)-1 {
		return name, 0, false
	}
	n, err := strconv.Atoi(name[dot+1:])
	if err != nil || n <= 0 {
		return name, 0, false
	}
	return name[:dot], n, true
}

func eligibleLogName(name string) bool {
	base, _, _ := splitRotation(name)
	return strings.HasSuffix(base, ".log") || strings.HasSuffix(base, ".jsonl") || strings.HasSuffix(base, ".json")
}

type logEntry struct {
	path    string
	rotated bool
	index   int
	size    int64
	mod     time.Time
}

func readLogDir(dir string) []logEntry {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := make([]logEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !eligibleLogName(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		_, idx, rotated := splitRotation(entry.Name())
		out = append(out, logEntry{
			path:    filepath.Join(dir, entry.Name()),
			rotated: rotated,
			index:   idx,
			size:    info.Size(),
			mod:     info.ModTime(),
		})
	}
	return out
}

func truncateFile(path string) {
	_ = os.Truncate(path, 0)
}

// enforceTotalCap removes oldest rotated files and truncates oldest active
// files (never leaving an open writer pointing at a deleted path) until the
// directory fits maxBytes.
func enforceTotalCap(dir string, maxBytes int64) {
	files := readLogDir(dir)
	var total int64
	for _, f := range files {
		total += f.size
	}
	if total <= maxBytes {
		return
	}
	sort.Slice(files, func(i, j int) bool { return files[i].mod.Before(files[j].mod) })
	for _, f := range files {
		if total <= maxBytes {
			return
		}
		if f.rotated {
			if err := os.Remove(f.path); err == nil {
				total -= f.size
			}
			continue
		}
		size := f.size
		if info, err := os.Stat(f.path); err == nil {
			size = info.Size()
		}
		if size == 0 {
			continue
		}
		truncateFile(f.path)
		total -= size
	}
}

// pruneFlatLogs bounds one flat directory of log/JSONL files (obs/ or logs/):
// rotated files older than retention or beyond maxBackups are removed, active
// files older than retention or over maxFileBytes are truncated, and the
// directory total is capped. Truncating (instead of deleting) active files
// keeps any open writer's path valid.
func pruneFlatLogs(dir string, rot obs.LogRotation) {
	rot = rot.Normalize()
	now := time.Now()
	cutoff := now.Add(-rot.Retention)
	for _, f := range readLogDir(dir) {
		switch {
		case f.rotated:
			if f.mod.Before(cutoff) || f.index > rot.MaxBackups || f.size > rot.MaxFileBytes {
				_ = os.Remove(f.path)
			}
		default:
			if f.mod.Before(cutoff) || f.size > rot.MaxFileBytes {
				truncateFile(f.path)
			}
		}
	}
	enforceTotalCap(dir, int64(rot.MaxTotalMB)*1024*1024)
}

// pruneTurnLogs bounds logs/turns/<agent>/<YYYY-MM-DD>.jsonl[.N] by day,
// backup count, per-file size, and total size. Old day files are removed by
// parsed date (not mtime, so an actively touched stale file cannot survive);
// the current day's active file is truncated under pressure instead of removed.
func pruneTurnLogs(turnsDir string, rot obs.LogRotation) {
	rot = rot.Normalize()
	now := time.Now().UTC()
	cutoffDay := now.Add(-rot.Retention).Truncate(24 * time.Hour)
	cutoff := time.Now().Add(-rot.Retention)
	today := now.Format("2006-01-02")
	agents, err := os.ReadDir(turnsDir)
	if err != nil {
		return
	}
	var retained []logEntry
	for _, agent := range agents {
		if !agent.IsDir() {
			continue
		}
		agentDir := filepath.Join(turnsDir, agent.Name())
		files, err := os.ReadDir(agentDir)
		if err != nil {
			continue
		}
		for _, entry := range files {
			if entry.IsDir() || !eligibleLogName(entry.Name()) {
				continue
			}
			info, err := entry.Info()
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			path := filepath.Join(agentDir, entry.Name())
			base, idx, rotated := splitRotation(entry.Name())
			fileDate, hasDate := turnFileDate(base)
			switch {
			case hasDate && fileDate.Before(cutoffDay):
				_ = os.Remove(path)
				continue
			case rotated && (info.ModTime().Before(cutoff) || idx > rot.MaxBackups):
				_ = os.Remove(path)
				continue
			case rotated && info.Size() > rot.MaxFileBytes:
				_ = os.Remove(path)
				continue
			case !rotated && info.Size() > rot.MaxFileBytes:
				truncateFile(path)
				continue
			}
			retained = append(retained, logEntry{
				path:    path,
				rotated: rotated,
				index:   idx,
				size:    info.Size(),
				mod:     info.ModTime(),
			})
		}
	}
	// Total cap across all agents/days: drop oldest days first; only today's
	// active file may be truncated (a writer can still hold it open).
	var total int64
	for _, f := range retained {
		total += f.size
	}
	maxBytes := int64(rot.MaxTotalMB) * 1024 * 1024
	if total <= maxBytes {
		return
	}
	sort.Slice(retained, func(i, j int) bool {
		if !retained[i].mod.Equal(retained[j].mod) {
			return retained[i].mod.Before(retained[j].mod)
		}
		return retained[i].path < retained[j].path
	})
	for _, f := range retained {
		if total <= maxBytes {
			break
		}
		base, _, rotated := splitRotation(filepath.Base(f.path))
		date, ok := turnFileDate(base)
		activeToday := ok && !rotated && date.Format("2006-01-02") == today
		if activeToday {
			size := f.size
			if info, err := os.Stat(f.path); err == nil {
				size = info.Size()
			}
			if size > 0 {
				truncateFile(f.path)
				total -= size
			}
			continue
		}
		if err := os.Remove(f.path); err == nil {
			total -= f.size
		}
	}
}

func turnFileDate(base string) (time.Time, bool) {
	day := strings.TrimSuffix(base, ".jsonl")
	if day == base {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", day)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}
