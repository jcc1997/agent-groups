package obs

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sync"
	"time"
)

// TurnRecorder appends turn records to
// <data>/logs/turns/<agentId>/<YYYY-MM-DD>.jsonl (one JSON object per line,
// obs-shape §4). Message bodies are never written: only room/seq/kind.
// Each active day file is a persistent rotating writer (bounded by LogRotation);
// old day files are removed by maintenance.
type TurnRecorder struct {
	dir      string
	rotation LogRotation
	mu       sync.Mutex
	active   map[string]turnWriter
}

type turnWriter struct {
	path string
	w    *RotatingWriter
}

// NewTurnRecorder builds a recorder rooted at <data>/logs/turns with defaults.
func NewTurnRecorder(logsDir string) *TurnRecorder {
	return NewTurnRecorderWithRotation(logsDir, LogRotation{})
}

// NewTurnRecorderWithRotation builds a recorder rooted at <data>/logs/turns
// with explicit rotation bounds.
func NewTurnRecorderWithRotation(logsDir string, rot LogRotation) *TurnRecorder {
	return &TurnRecorder{
		dir:      filepath.Join(logsDir, "turns"),
		rotation: rot.Normalize(),
		active:   map[string]turnWriter{},
	}
}

// Dir returns the turns directory path.
func (t *TurnRecorder) Dir() string { return t.dir }

// Append writes one record line for agentID.
func (t *TurnRecorder) Append(agentID string, record map[string]any) error {
	if t == nil || agentID == "" {
		return nil
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	t.mu.Lock()
	defer t.mu.Unlock()
	agentDir := filepath.Join(t.dir, safeSegment(agentID))
	path := filepath.Join(agentDir, time.Now().UTC().Format("2006-01-02")+".jsonl")
	t.closeInactiveLocked(filepath.Base(path))
	cached, ok := t.active[agentID]
	if !ok || cached.path != path || cached.w == nil {
		if ok && cached.w != nil {
			_ = cached.w.Close()
		}
		w, err := NewRotatingWriterWithRotation(path, t.rotation)
		if err != nil {
			return err
		}
		cached = turnWriter{path: path, w: w}
		t.active[agentID] = cached
	}
	_, err = cached.w.Write(raw)
	return err
}

// CloseInactive closes writer handles for days other than now's UTC date so
// maintenance can reclaim rotated/expired day files (no open fd keeps them).
func (t *TurnRecorder) CloseInactive(now time.Time) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.closeInactiveLocked(now.UTC().Format("2006-01-02") + ".jsonl")
}

func (t *TurnRecorder) closeInactiveLocked(currentFile string) {
	for id, tw := range t.active {
		if filepath.Base(tw.path) == currentFile {
			continue
		}
		if tw.w != nil {
			_ = tw.w.Close()
		}
		delete(t.active, id)
	}
}

// Close closes all active day writers (called on shutdown/tests).
func (t *TurnRecorder) Close() error {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	var first error
	for id, tw := range t.active {
		if tw.w != nil {
			if err := tw.w.Close(); err != nil && first == nil {
				first = err
			}
		}
		delete(t.active, id)
	}
	return first
}

// MetricsWriter appends periodic snapshots to <data>/obs/metrics.jsonl
// (obs-shape §5; 0600, directory 0700). It keeps one persistent rotating writer.
type MetricsWriter struct {
	path     string
	rotation LogRotation
	mu       sync.Mutex
	writer   *RotatingWriter
}

// NewMetricsWriter builds a writer for <data>/obs/metrics.jsonl with defaults.
func NewMetricsWriter(dataDir string) *MetricsWriter {
	return NewMetricsWriterWithRotation(dataDir, LogRotation{})
}

// NewMetricsWriterWithRotation builds a metrics writer with explicit bounds.
func NewMetricsWriterWithRotation(dataDir string, rot LogRotation) *MetricsWriter {
	return &MetricsWriter{
		path:     filepath.Join(dataDir, "obs", "metrics.jsonl"),
		rotation: rot.Normalize(),
	}
}

// Path returns the metrics file path.
func (m *MetricsWriter) Path() string { return m.path }

// Append writes one JSON snapshot line.
func (m *MetricsWriter) Append(snapshot map[string]any) error {
	if m == nil {
		return nil
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writer == nil {
		w, err := NewRotatingWriterWithRotation(m.path, m.rotation)
		if err != nil {
			return err
		}
		m.writer = w
	}
	_, err = m.writer.Write(raw)
	return err
}

// Close closes the persistent writer (idempotent).
func (m *MetricsWriter) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.writer == nil {
		return nil
	}
	err := m.writer.Close()
	m.writer = nil
	return err
}

func safeSegment(s string) string {
	var b []rune
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b = append(b, r)
		default:
			b = append(b, '-')
		}
	}
	if len(b) == 0 {
		return "agent"
	}
	return string(b)
}

var _ = fmt.Sprintf
