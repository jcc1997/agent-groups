package obs

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// TurnRecorder appends turn records to
// <data>/logs/turns/<agentId>/<YYYY-MM-DD>.jsonl (one JSON object per line,
// obs-shape §4). Message bodies are never written: only room/seq/kind.
type TurnRecorder struct {
	dir string
	mu  sync.Mutex
}

// NewTurnRecorder builds a recorder rooted at <data>/logs/turns.
func NewTurnRecorder(logsDir string) *TurnRecorder {
	return &TurnRecorder{dir: filepath.Join(logsDir, "turns")}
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
	t.mu.Lock()
	defer t.mu.Unlock()
	agentDir := filepath.Join(t.dir, safeSegment(agentID))
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(agentDir, time.Now().UTC().Format("2006-01-02")+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = f.Write(append(raw, '\n'))
	return err
}

// MetricsWriter appends periodic snapshots to <data>/obs/metrics.jsonl
// (obs-shape §5; 0600, directory 0700).
type MetricsWriter struct {
	path string
	mu   sync.Mutex
}

// NewMetricsWriter builds a writer for <data>/obs/metrics.jsonl.
func NewMetricsWriter(dataDir string) *MetricsWriter {
	return &MetricsWriter{path: filepath.Join(dataDir, "obs", "metrics.jsonl")}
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
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(m.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = f.Write(append(raw, '\n'))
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
