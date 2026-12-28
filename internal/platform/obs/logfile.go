// Package obs implements local observability per D5/obs-shape: rotating JSONL
// hub.log, structured slog handler (component/agent/trace fields + redaction)
// and context providers for agent/trace correlation.
package obs

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Defaults from obs-shape §1/§2.
const (
	DefaultMaxFileBytes = 20 * 1024 * 1024
	DefaultMaxBackups   = 5
	DefaultRetention    = 7 * 24 * time.Hour
	DefaultMaxTotalMB   = 500
)

// RotatingWriter is a size-rotating append-only file writer (20MB×5, 7d,
// optional directory total cap). It never fails business logic: write errors are
// returned to the slog handler which reports to stderr.
type RotatingWriter struct {
	mu          sync.Mutex
	path        string
	maxBytes    int64
	maxBackups  int
	retention   time.Duration
	maxTotal    int64
	f           *os.File
	size        int64
	lastCleanup time.Time
}

// LogRotation configures size/age/count bounds for log/JSONL files.
// Zero fields select the obs-shape defaults (20MB x 5, 7d, 500MB total).
type LogRotation struct {
	MaxFileBytes int64
	MaxBackups   int
	Retention    time.Duration
	MaxTotalMB   int
}

// Normalize fills zero values with the obs-shape defaults.
func (r LogRotation) Normalize() LogRotation {
	if r.MaxFileBytes <= 0 {
		r.MaxFileBytes = DefaultMaxFileBytes
	}
	if r.MaxBackups <= 0 {
		r.MaxBackups = DefaultMaxBackups
	}
	if r.Retention <= 0 {
		r.Retention = DefaultRetention
	}
	if r.MaxTotalMB <= 0 {
		r.MaxTotalMB = DefaultMaxTotalMB
	}
	return r
}

// NewRotatingWriter opens path for append and prepares rotation.
func NewRotatingWriter(path string, maxBytes int64, maxBackups int, retention time.Duration, maxTotalMB int) (*RotatingWriter, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxFileBytes
	}
	if maxBackups <= 0 {
		maxBackups = DefaultMaxBackups
	}
	if retention <= 0 {
		retention = DefaultRetention
	}
	return newRotatingWriter(path, maxBytes, maxBackups, retention, maxTotalMB)
}

// NewRotatingWriterWithRotation opens path for append using LogRotation
// bounds (zero fields pick defaults).
func NewRotatingWriterWithRotation(path string, rot LogRotation) (*RotatingWriter, error) {
	r := rot.Normalize()
	return newRotatingWriter(path, r.MaxFileBytes, r.MaxBackups, r.Retention, r.MaxTotalMB)
}

func newRotatingWriter(path string, maxBytes int64, maxBackups int, retention time.Duration, maxTotalMB int) (*RotatingWriter, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create log dir: %w", err)
	}
	w := &RotatingWriter{
		path:       path,
		maxBytes:   maxBytes,
		maxBackups: maxBackups,
		retention:  retention,
		maxTotal:   int64(maxTotalMB) * 1024 * 1024,
	}
	if err := w.openLocked(); err != nil {
		return nil, err
	}
	w.cleanupLocked()
	return w, nil
}

func (w *RotatingWriter) openLocked() error {
	f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fmt.Errorf("open log file %s: %w", w.path, err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	w.f = f
	w.size = info.Size()
	return nil
}

// Write appends one record, rotating first when the file would exceed maxBytes.
func (w *RotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		if err := w.openLocked(); err != nil {
			return 0, err
		}
	}
	if w.size > 0 && w.size+int64(len(p)) > w.maxBytes {
		w.rotateLocked()
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, err
}

func (w *RotatingWriter) rotateLocked() {
	if w.f != nil {
		_ = w.f.Close()
		w.f = nil
	}
	// Shift path.N -> path.N+1, dropping the oldest, then path -> path.1.
	for i := w.maxBackups - 1; i >= 1; i-- {
		from := w.path + "." + strconv.Itoa(i)
		to := w.path + "." + strconv.Itoa(i+1)
		_ = os.Remove(to)
		if _, err := os.Stat(from); err == nil {
			_ = os.Rename(from, to)
		}
	}
	_ = os.Remove(w.path + "." + strconv.Itoa(w.maxBackups+1))
	if _, err := os.Stat(w.path); err == nil {
		_ = os.Rename(w.path, w.path+".1")
	}
	if err := w.openLocked(); err != nil {
		// Best effort: keep writing to stderr via the caller's MultiWriter.
		return
	}
	w.cleanupLocked()
}

// cleanupLocked drops rotated files older than retention and enforces the
// directory total cap (oldest first).
func (w *RotatingWriter) cleanupLocked() {
	now := time.Now()
	if now.Sub(w.lastCleanup) < time.Minute {
		return
	}
	w.lastCleanup = now
	dir := filepath.Dir(w.path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	base := filepath.Base(w.path)
	type fileInfo struct {
		path    string
		size    int64
		modTime time.Time
	}
	var files []fileInfo
	var total int64
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if name != base && !strings.HasPrefix(name, base+".") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		files = append(files, fileInfo{path: filepath.Join(dir, name), size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.Before(files[j].modTime) })
	for _, fi := range files {
		if fi.path == w.path {
			continue // keep the active file
		}
		if w.retention > 0 && now.Sub(fi.modTime) > w.retention {
			_ = os.Remove(fi.path)
			total -= fi.size
			continue
		}
		if w.maxTotal > 0 && total > w.maxTotal {
			_ = os.Remove(fi.path)
			total -= fi.size
		}
	}
}

// Close closes the active file.
func (w *RotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
}

var _ interface {
	Write([]byte) (int, error)
} = (*RotatingWriter)(nil)
