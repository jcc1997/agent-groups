// Package detect detects installed runtime CLIs for GET /api/v1/meta (D3 §3.2,
// D2 §7). Detection is cached briefly because it shells out to every runtime.
package detect

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"

	"agent-groups/internal/domain/shared"
)

// Detector runs `<runtime> --version` for the four supported runtimes.
type Detector struct {
	timeout time.Duration
	ttl     time.Duration

	mu     sync.Mutex
	at     time.Time
	cached shared.RuntimeDetection
}

// New returns a detector with a 2s per-CLI timeout and a 30s cache TTL.
func New() *Detector {
	return &Detector{timeout: 2 * time.Second, ttl: 30 * time.Second}
}

// NewWithTimeout returns a detector with a custom per-CLI probe timeout and
// the default 30s cache TTL. It exists so tests can absorb load spikes with a
// longer probe budget; production callers should keep New's 2s default. A
// non-positive timeout falls back to the 2s default.
func NewWithTimeout(timeout time.Duration) *Detector {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	return &Detector{timeout: timeout, ttl: 30 * time.Second}
}

// Detect implements ports.RuntimeDetector.
func (d *Detector) Detect(ctx context.Context) shared.RuntimeDetection {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cached != nil && time.Since(d.at) < d.ttl {
		return d.cached
	}
	out := shared.RuntimeDetection{}
	for _, rt := range shared.Runtimes() {
		out[rt] = detectOne(ctx, rt, d.timeout)
	}
	d.cached = out
	d.at = time.Now()
	return out
}

// Invalidate drops the cached detection result.
func (d *Detector) Invalidate() {
	d.mu.Lock()
	d.cached = nil
	d.mu.Unlock()
}

func detectOne(ctx context.Context, runtimeName string, timeout time.Duration) shared.RuntimeInfo {
	path, err := exec.LookPath(runtimeName)
	if err != nil {
		return shared.RuntimeInfo{Available: false, Error: "not found in PATH"}
	}
	info := shared.RuntimeInfo{Bin: path, Available: true}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, "--version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		// The binary exists; a failing --version is not "not installed".
		info.Error = "version probe failed: " + err.Error()
		return info
	}
	line := strings.TrimSpace(string(out))
	if idx := strings.IndexByte(line, '\n'); idx >= 0 {
		line = strings.TrimSpace(line[:idx])
	}
	if len(line) > 160 {
		line = line[:160]
	}
	info.Version = line
	return info
}

// Compile-time check.
var _ interface {
	Detect(ctx context.Context) shared.RuntimeDetection
} = (*Detector)(nil)
