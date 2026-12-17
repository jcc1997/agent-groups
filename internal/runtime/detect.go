package runtime

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// RuntimeInfo is the runtime detection result used by GET /api/v1/meta
// (M0 note: runtime detection lands in M1).
type RuntimeInfo struct {
	Name      string `json:"name"`
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
	Path      string `json:"path,omitempty"`
	Error     string `json:"error,omitempty"`
}

// runtimeNames is the fixed runtime set of D2 plus the Stage 5 OpenCode runtime
// (fake is the in-process E2E one).
var runtimeNames = []string{"fake", "dsh", "codex", "claude", "pi", "opencode"}

// RuntimeNames returns the runtime ids the hub knows about, in display order.
func RuntimeNames() []string {
	out := make([]string, len(runtimeNames))
	copy(out, runtimeNames)
	return out
}

// Detect probes every known runtime binary and its version. It is safe to call
// from the hub's /meta handler: each probe is bounded and runs in parallel.
func Detect(ctx context.Context) []RuntimeInfo {
	results := make([]RuntimeInfo, len(runtimeNames))
	var wg sync.WaitGroup
	for i, name := range runtimeNames {
		wg.Add(1)
		go func(i int, name string) {
			defer wg.Done()
			results[i] = detectOne(ctx, name)
		}(i, name)
	}
	wg.Wait()
	return results
}

// DetectOne probes one runtime by name.
func DetectOne(ctx context.Context, name string) RuntimeInfo {
	return detectOne(ctx, name)
}

func detectOne(ctx context.Context, name string) RuntimeInfo {
	if name == "fake" {
		return RuntimeInfo{Name: name, Available: true, Version: "in-process"}
	}
	path, err := findRuntimeBinary(name)
	if err != nil {
		return RuntimeInfo{Name: name, Available: false, Error: err.Error()}
	}
	info := RuntimeInfo{Name: name, Available: true, Path: path}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, path, "--version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		info.Error = strings.TrimSpace(err.Error())
		return info
	}
	b := out
	if idx := indexByte(b, '\n'); idx >= 0 {
		b = b[:idx]
	}
	version := strings.TrimSpace(string(b))
	if len(version) > 120 {
		version = version[:120]
	}
	info.Version = version
	return info
}

// findRuntimeBinary looks the CLI up on PATH first, then in common install
// locations. Some runtimes (pi in particular) are installed per-project or
// under a local bin dir instead of PATH.
func findRuntimeBinary(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	for _, candidate := range runtimeBinaryCandidates(name) {
		if candidate == "" {
			continue
		}
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			continue
		}
		return candidate, nil
	}
	return "", fmt.Errorf("%s not found in PATH or common install locations", name)
}

func runtimeBinaryCandidates(name string) []string {
	home, _ := os.UserHomeDir()
	candidates := []string{
		filepath.Join("/tmp", name+"-install", name),
		filepath.Join("/tmp", name+"-install", "node_modules", ".bin", name),
		filepath.Join("/opt/homebrew/bin", name),
		filepath.Join("/usr/local/bin", name),
	}
	if home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".local", "bin", name),
			filepath.Join(home, ".npm-global", "bin", name),
			filepath.Join(home, "node_modules", ".bin", name),
			filepath.Join(home, ".agent-groups", "bin", name),
		)
	}
	if name == "pi" {
		if wd, err := os.Getwd(); err == nil {
			candidates = append(candidates,
				filepath.Join(wd, "docs", "stage2", "spike", "s2", "adapters", "pi", "node_modules", ".bin", "pi"),
				filepath.Join(wd, "plugins", "pi", "node_modules", ".bin", "pi"),
			)
		}
	}
	return candidates
}

func indexByte(b []byte, c byte) int {
	for i, value := range b {
		if value == c {
			return i
		}
	}
	return -1
}
