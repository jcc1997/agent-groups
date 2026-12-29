// Package nodedist reads and generates the hub-hosted node distribution:
//
//	<dataDir>/node-dist/<version>/manifest.json
//	<dataDir>/node-dist/<version>/agent-groups-<platform>
//
// manifest.json is
//
//	{"version":"...","compat":{"min":"0.2.0","max":"0.3.0"},
//	 "platforms":{"linux-amd64":{"file":"agent-groups-linux-amd64","sha256":"...","size":123}}}
//
// Reading is best-effort: a missing node-dist directory means "no node builds
// available" and never errors. Paths coming from HTTP requests are matched
// against the scanned manifests; only files explicitly listed in a manifest
// can ever be served, and all names are validated as single path segments.
package nodedist

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"agent-groups/internal/version"
)

const (
	// ManifestFile is the per-version manifest name inside <versionDir>.
	ManifestFile = "manifest.json"
	// BinaryPrefix names the per-platform binaries: agent-groups-<platform>.
	BinaryPrefix = "agent-groups-"
	// URLPrefix is the hub-relative URL prefix for downloading an artifact:
	// /api/v1/node-dist/<version>/<platform>.
	URLPrefix = "/api/v1/node-dist/"
	// maxManifestBytes bounds manifest.json reads.
	maxManifestBytes = 1 << 20
)

// Compat is the node compatibility range declared by a build (for docs and
// future nodes; the running hub's own range comes from internal/version).
type Compat struct {
	Min string `json:"min"`
	Max string `json:"max"`
}

// Platform is one listed artifact: a single file inside the version directory.
type Platform struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Manifest is one node-dist/<version>/manifest.json.
type Manifest struct {
	Version   string              `json:"version"`
	Compat    Compat              `json:"compat"`
	Platforms map[string]Platform `json:"platforms"`
}

// Build is one scanned, valid version directory.
type Build struct {
	Version  string
	Dir      string
	Manifest Manifest
}

// Dir returns the root node-dist directory under dataDir.
func Dir(dataDir string) string {
	return filepath.Join(dataDir, "node-dist")
}

// URLPath returns the hub-relative download path for a version/platform.
func URLPath(versionLabel, platform string) string {
	return URLPrefix + versionLabel + "/" + platform
}

// Scan reads every valid <dataDir>/node-dist/<version>/manifest.json. It is
// best-effort: a missing directory or malformed/unsafe entries are skipped, and
// the result is deterministically ordered by version directory name.
func Scan(dataDir string) []Build {
	root := Dir(dataDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	builds := make([]Build, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() || !validName(entry.Name()) {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		manifestPath := filepath.Join(dir, ManifestFile)
		info, err := os.Lstat(manifestPath)
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxManifestBytes {
			continue
		}
		raw, err := os.ReadFile(manifestPath)
		if err != nil || len(raw) == 0 || len(raw) > maxManifestBytes {
			continue
		}
		var m Manifest
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		// The directory name is the canonical version label; a manifest whose
		// version disagrees is skipped instead of trusted.
		if m.Version != entry.Name() || !validName(m.Version) {
			continue
		}
		if _, ok := version.Parse(m.Version); !ok {
			continue
		}
		platforms := make(map[string]Platform, len(m.Platforms))
		for platform, p := range m.Platforms {
			if !validName(platform) || !validName(p.File) || p.File == ManifestFile {
				continue
			}
			if p.Size <= 0 || !validSHA256(p.SHA256) {
				continue
			}
			p.SHA256 = strings.ToLower(p.SHA256)
			platforms[platform] = p
		}
		if len(platforms) == 0 {
			continue
		}
		m.Platforms = platforms
		builds = append(builds, Build{Version: m.Version, Dir: dir, Manifest: m})
	}
	sort.Slice(builds, func(i, j int) bool { return builds[i].Version < builds[j].Version })
	return builds
}

// LatestCompatible returns the highest available build for platform that is
// compatible with this hub, regardless of the node's current version. A
// missing directory or no compatible build yields false (no error).
func LatestCompatible(dataDir, platform, hubVersion string) (Build, bool) {
	if !validName(platform) {
		return Build{}, false
	}
	var best Build
	found := false
	for _, b := range Scan(dataDir) {
		if _, ok := b.Manifest.Platforms[platform]; !ok {
			continue
		}
		if !version.CompatibleWithHub(hubVersion, b.Version) {
			continue
		}
		if !found || version.CompareLabels(b.Version, best.Version) > 0 {
			best, found = b, true
		}
	}
	return best, found
}

// PickUpdate returns the highest available build that is compatible with this
// hub and strictly newer than currentVersion, with an artifact for platform.
// A missing directory or no newer build yields false (no error).
func PickUpdate(dataDir, currentVersion, platform, hubVersion string) (Build, bool) {
	best, found := LatestCompatible(dataDir, platform, hubVersion)
	if !found || !version.Newer(best.Version, currentVersion) {
		return Build{}, false
	}
	return best, true
}

// Resolve returns the manifest-listed artifact path for a version/platform.
// versionLabel and platform are matched only against valid scanned manifests;
// anything unlisted, malformed or a symlink is rejected.
func Resolve(dataDir, versionLabel, platform string) (Build, Platform, string, bool) {
	if !validName(versionLabel) || !validName(platform) {
		return Build{}, Platform{}, "", false
	}
	for _, b := range Scan(dataDir) {
		if b.Version != versionLabel {
			continue
		}
		p, ok := b.Manifest.Platforms[platform]
		if !ok {
			continue
		}
		path := filepath.Join(b.Dir, p.File)
		if filepath.Dir(path) != b.Dir {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		return b, p, path, true
	}
	return Build{}, Platform{}, "", false
}

// WriteManifest hashes every agent-groups-<platform> regular file in dir and
// writes dir/manifest.json atomically. It is the single generator used by the
// release build script, so the compat range always comes from internal/version.
func WriteManifest(dir, versionLabel string) (Manifest, error) {
	if strings.TrimSpace(versionLabel) == "" || !validName(versionLabel) {
		return Manifest{}, fmt.Errorf("invalid version label %q", versionLabel)
	}
	if _, ok := version.Parse(versionLabel); !ok {
		return Manifest{}, fmt.Errorf("version label %q is not a parseable build label", versionLabel)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return Manifest{}, err
	}
	platforms := map[string]Platform{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, BinaryPrefix) {
			continue
		}
		platform := strings.TrimPrefix(name, BinaryPrefix)
		if !validName(platform) {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
			continue
		}
		path := filepath.Join(dir, name)
		sha, err := fileSHA256(path)
		if err != nil {
			return Manifest{}, fmt.Errorf("hash %s: %w", name, err)
		}
		platforms[platform] = Platform{File: name, SHA256: sha, Size: info.Size()}
	}
	if len(platforms) == 0 {
		return Manifest{}, fmt.Errorf("no %s<platform> binaries found in %s", BinaryPrefix, dir)
	}
	m := Manifest{
		Version: versionLabel,
		Compat: Compat{
			Min: version.NodeCompatMin,
			Max: version.NodeCompatMax,
		},
		Platforms: platforms,
	}
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return Manifest{}, err
	}
	raw = append(raw, '\n')
	tmp := filepath.Join(dir, ManifestFile+".tmp")
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return Manifest{}, err
	}
	if err := os.Rename(tmp, filepath.Join(dir, ManifestFile)); err != nil {
		_ = os.Remove(tmp)
		return Manifest{}, err
	}
	return m, nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func validName(s string) bool {
	if s == "" || strings.HasPrefix(s, ".") || filepath.Base(s) != s || strings.ContainsAny(s, `/\`) {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			continue
		default:
			return false
		}
	}
	return true
}

func validSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
