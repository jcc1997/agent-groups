package obs

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"agent-groups/internal/platform/config"
)

// Runtime is one configured obs logger instance (hub.log + stderr).
type Runtime struct {
	Logger *slog.Logger
	Writer *RotatingWriter
	LogDir string
	Path   string
}

// Setup builds the hub.log rotating writer + slog handler (D5/obs-shape §1/§2).
// When cfg.Obs.Enabled is false only stderr is used.
func Setup(cfg config.Config, dataDir string) (*Runtime, error) {
	logDir := filepath.Join(dataDir, "logs")
	level := parseLevel(cfg.Obs.LogLevel)
	if !cfg.Obs.Enabled {
		handler := NewHandler(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: level}), "hub")
		return &Runtime{Logger: slog.New(handler), LogDir: logDir}, nil
	}
	path := filepath.Join(logDir, "hub.log")
	writer, err := NewRotatingWriter(path, DefaultMaxFileBytes, DefaultMaxBackups, DefaultRetention, cfg.Obs.MaxTotalMB)
	if err != nil {
		return nil, err
	}
	multi := io.MultiWriter(writer, os.Stderr)
	handler := NewHandler(slog.NewJSONHandler(multi, &slog.HandlerOptions{Level: level}), "hub")
	return &Runtime{Logger: slog.New(handler), Writer: writer, LogDir: logDir, Path: path}, nil
}

// Close flushes/closes the file writer.
func (r *Runtime) Close() error {
	if r == nil || r.Writer == nil {
		return nil
	}
	return r.Writer.Close()
}

func parseLevel(level string) slog.Level {
	switch level {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

var _ = time.Now
