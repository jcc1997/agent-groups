package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"os/exec"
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

// dshSupportedMinor is the DSH minor line this build pins (D2 §7: dsh
// 0.2.2-rc.5; minor 0.2.x is the verified compatibility line).
const dshSupportedMinor = "0.2."

var dshVersionPattern = regexp.MustCompile(`([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?)`)

// dshVersion probes `dsh --version` once and enforces the pinned minor line.
// A version that cannot be parsed fails soft (log only); a parsed but
// incompatible minor fails with RUNTIME_VERSION_UNSUPPORTED (lead ruling Q5).
func (m *Manager) dshVersion() (string, error) {
	m.versionMu.Lock()
	defer m.versionMu.Unlock()
	if m.dshVersionChecked {
		return m.dshVersionValue, m.dshVersionErr
	}
	m.dshVersionChecked = true
	bin, err := m.dshBinary()
	if err != nil {
		m.dshVersionErr = err
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		// Fail soft: the host may still start; the ready/plugin handshake is the
		// real compatibility gate.
		m.log.Warn("dsh --version probe failed; continuing without version pin", "error", err, "bin", bin)
		return "", nil
	}
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	match := dshVersionPattern.FindString(line)
	if match == "" {
		m.log.Warn("dsh --version output has no parsable version; continuing without version pin", "output", truncateText(line, 160))
		return "", nil
	}
	m.dshVersionValue = match
	if !strings.HasPrefix(match, dshSupportedMinor) {
		m.dshVersionErr = newError(CodeRuntimeVersionUnsupported, false,
			"dsh %s is not supported: this build pins dsh 0.2.2-rc.5 (0.2.x line)", match)
		return match, m.dshVersionErr
	}
	m.log.Info("dsh version verified", "version", match)
	return match, nil
}

// truncateText bounds diagnostic strings.
func truncateText(text string, max int) string {
	if max <= 0 || len(text) <= max {
		return text
	}
	return text[:max] + "..."
}

// adapterLogPath is <data>/logs/adapter-<agentId>.log (D5 obs-shape §1).
func (m *Manager) adapterLogPath(agentID string) string {
	return filepath.Join(m.LogDir(), "adapter-"+agentID+".log")
}

// dshLogPath is <data>/logs/dsh-<agentId>.log (D5 obs-shape §1).
func (m *Manager) dshLogPath(agentID string) string {
	return filepath.Join(m.LogDir(), "dsh-"+agentID+".log")
}
