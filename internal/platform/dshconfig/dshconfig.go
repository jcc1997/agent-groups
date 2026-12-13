// Package dshconfig reads the local DSH CLI's default model/provider and
// credential file so the hub can inherit them while still running every agent
// with an isolated per-agent DSH_HOME.
package dshconfig

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Defaults is the local DSH CLI configuration relevant to a platform agent.
// It never contains secret material.
type Defaults struct {
	Model                string `json:"model,omitempty"`
	Provider             string `json:"provider,omitempty"`
	Profile              string `json:"profile,omitempty"`
	Source               string `json:"source,omitempty"`
	CredentialsAvailable bool   `json:"credentialsAvailable"`
}

// HostHome returns the local DSH CLI home (the directory containing profiles/
// and .credentials.yaml).
func HostHome() string {
	if value := strings.TrimSpace(os.Getenv("AG_DSH_HOST_HOME")); value != "" {
		return value
	}
	if value := strings.TrimSpace(os.Getenv("DSH_HOME")); value != "" {
		return value
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".dsh")
}

// Read returns the default model/provider from the host DSH profile, preferring
// AG_DSH_PROFILE (default "web"), then any profile with agent-default-model.
func Read() Defaults {
	home := HostHome()
	if home == "" {
		return Defaults{}
	}
	defaults := Defaults{
		CredentialsAvailable: fileExists(filepath.Join(home, ".credentials.yaml")),
	}
	profilesDir := filepath.Join(home, "profiles")
	profiles := profileNames(profilesDir)
	if preferred := strings.TrimSpace(os.Getenv("AG_DSH_PROFILE")); preferred != "" {
		profiles = moveFront(profiles, preferred)
	}
	for _, profile := range profiles {
		path := filepath.Join(profilesDir, profile, "cordis.patch.yml")
		model, provider, ok := parseAgentDefaultModel(path)
		if !ok {
			continue
		}
		defaults.Model = model
		defaults.Provider = provider
		defaults.Profile = profile
		defaults.Source = path
		return defaults
	}
	return defaults
}

// CopyCredentials copies <host-home>/.credentials.yaml into dst (per-agent
// DSH_HOME) with 0600. A missing host file is not an error.
func CopyCredentials(dst string) error {
	if dst == "" {
		return nil
	}
	src := filepath.Join(HostHome(), ".credentials.yaml")
	if !fileExists(src) {
		return nil
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dst, ".credentials.yaml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func profileNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names
}

func moveFront(names []string, target string) []string {
	out := []string{target}
	for _, name := range names {
		if name != target {
			out = append(out, name)
		}
	}
	return out
}

// parseAgentDefaultModel extracts provider/model from a DSH profile patch's
// `- id: agent-default-model` block. The patch format is a small YAML list; a
// line parser avoids adding a YAML dependency for this read-only lookup.
func parseAgentDefaultModel(path string) (model, provider string, ok bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", "", false
	}
	inBlock := false
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if strings.HasPrefix(line, "- id:") {
			if inBlock {
				break
			}
			inBlock = strings.TrimSpace(strings.TrimPrefix(line, "- id:")) == "agent-default-model"
			continue
		}
		if !inBlock {
			continue
		}
		if strings.HasPrefix(line, "model:") {
			model = yamlValue(line)
			ok = true
		}
		if strings.HasPrefix(line, "provider:") {
			provider = yamlValue(line)
			ok = true
		}
	}
	return model, provider, ok && (model != "" || provider != "")
}

func yamlValue(line string) string {
	_, value, _ := strings.Cut(line, ":")
	value = strings.TrimSpace(value)
	value = strings.Trim(value, `"'`)
	if index := strings.Index(value, " #"); index >= 0 {
		value = strings.TrimSpace(value[:index])
	}
	return value
}
