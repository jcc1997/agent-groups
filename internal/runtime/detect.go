package runtime

import (
	"context"
	"os/exec"
	"sort"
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

// runtimeNames is the fixed runtime set of D2 (fake is the in-process E2E one).
var runtimeNames = []string{"fake", "dsh", "codex", "claude", "pi"}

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
	path, err := exec.LookPath(name)
	if err != nil {
		return RuntimeInfo{Name: name, Available: false, Error: "not found in PATH"}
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

func indexByte(b []byte, c byte) int {
	for i, value := range b {
		if value == c {
			return i
		}
	}
	return -1
}

// sortedRuntimeInfo is a small helper for deterministic JSON rendering.
func sortedRuntimeInfo(items []RuntimeInfo) []RuntimeInfo {
	out := make([]RuntimeInfo, len(items))
	copy(out, items)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
