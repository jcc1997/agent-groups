package obs

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"agent-groups/internal/platform/config"
)

// RotationFor maps [obs] config (retention_days / max_total_mb) onto the
// standard obs-shape rotation bounds.
func RotationFor(o config.Obs) LogRotation {
	retention := time.Duration(o.RetentionDays) * 24 * time.Hour
	return LogRotation{
		MaxFileBytes: DefaultMaxFileBytes,
		MaxBackups:   DefaultMaxBackups,
		Retention:    retention,
		MaxTotalMB:   o.MaxTotalMB,
	}.Normalize()
}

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
	writer, err := NewRotatingWriterWithRotation(path, RotationFor(cfg.Obs))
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
