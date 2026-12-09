package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// dshBinary resolves the dsh launcher command: an explicit path (or name with a
// path separator) wins, otherwise PATH lookup.
func (m *Manager) dshBinary() (string, error) {
	bin := m.deps.DSHBin
	if bin == "" {
		bin = "dsh"
	}
	if strings.ContainsRune(bin, os.PathSeparator) {
		abs, err := filepath.Abs(bin)
		if err != nil {
			return "", newError(CodeRuntimeNotFound, false, "resolve dsh binary %q: %v", bin, err)
		}
		if info, err := os.Stat(abs); err != nil || info.IsDir() {
			return "", newError(CodeRuntimeNotFound, false, "dsh binary not found at %s", abs)
		}
		return abs, nil
	}
	return requireBinary(bin)
}

// resolvePlugin locates the Host-only DSH plugin bundle and records its name and
// version for profile installation / upgrade checks (S1 spike §3.2).
func (m *Manager) resolvePlugin() {
	var candidates []string
	if m.deps.PluginDir != "" {
		candidates = append(candidates, m.deps.PluginDir)
	}
	if env := os.Getenv("AG_PLUGIN_DIR"); env != "" {
		candidates = append(candidates, env)
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "plugins", "dsh"),
			filepath.Join(exeDir, "..", "plugins", "dsh"),
			filepath.Join(exeDir, "..", "..", "plugins", "dsh"),
		)
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, "plugins", "dsh"))
	}
	for _, candidate := range candidates {
		abs, err := filepath.Abs(candidate)
		if err != nil {
			continue
		}
		pkgPath := filepath.Join(abs, "package.json")
		data, err := os.ReadFile(pkgPath)
		if err != nil {
			continue
		}
		var pkg struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		}
		if err := json.Unmarshal(data, &pkg); err != nil || pkg.Name == "" {
			continue
		}
		m.pluginDir = abs
		m.pluginName = pkg.Name
		m.pluginVersion = pkg.Version
		m.log.Debug("resolved dsh plugin bundle", "dir", abs, "name", pkg.Name, "version", pkg.Version)
		return
	}
	if m.deps.PluginDir != "" {
		m.log.Warn("configured dsh plugin bundle is missing or invalid", "dir", m.deps.PluginDir)
	}
}

// PluginInfo reports the resolved DSH plugin bundle (name/version/path) for
// diagnostics and /meta rendering.
func (m *Manager) PluginInfo() (name, version, dir string) {
	return m.pluginName, m.pluginVersion, m.pluginDir
}

// DetectRuntimes is a convenience wrapper so the hub can call the manager to
// render runtime availability (falls back to PATH probing).
func (m *Manager) DetectRuntimes(ctx context.Context) []RuntimeInfo { return Detect(ctx) }
