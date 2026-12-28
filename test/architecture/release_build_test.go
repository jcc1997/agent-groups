package architecture

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Static guards for ENG-07: reproducible release builds, toolchain/action
// pinning and the portable sha256 helper shared by the deploy/preview tools.

func readRepoText(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot(t), rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

type workflowUses struct {
	file string
	line int
	uses string
}

func collectWorkflowUses(file string, n *yaml.Node, out *[]workflowUses) {
	if n == nil {
		return
	}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Kind == yaml.ScalarNode && k.Value == "uses" && v.Kind == yaml.ScalarNode {
				*out = append(*out, workflowUses{file: file, line: v.Line, uses: v.Value})
			}
			collectWorkflowUses(file, v, out)
		}
		return
	}
	for _, c := range n.Content {
		collectWorkflowUses(file, c, out)
	}
}

func TestWorkflowActionsPinnedToCommitSHA(t *testing.T) {
	root := repoRoot(t)
	dir := filepath.Join(root, ".github", "workflows")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	pinned := regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+@[0-9a-f]{40}$`)
	var found []workflowUses
	for _, e := range entries {
		if e.IsDir() || (filepath.Ext(e.Name()) != ".yml" && filepath.Ext(e.Name()) != ".yaml") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var doc yaml.Node
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		collectWorkflowUses(e.Name(), &doc, &found)
	}
	if len(found) == 0 {
		t.Fatal("no workflow uses: entries found; the pin guard would be vacuous")
	}
	for _, u := range found {
		if !pinned.MatchString(u.uses) {
			rel := filepath.ToSlash(filepath.Join(".github", "workflows", u.file))
			t.Errorf("%s:%d: action %q must be pinned to a full 40-hex commit SHA (ENG-07)", rel, u.line, u.uses)
		}
	}
}

func TestWorkflowToolchainMatchesRepoPins(t *testing.T) {
	nvmrc := strings.TrimSpace(readRepoText(t, ".nvmrc"))
	if !regexp.MustCompile(`^v?[0-9]+(\.[0-9]+)*$`).MatchString(nvmrc) {
		t.Errorf(".nvmrc = %q, want a Node version spec read by node-version-file", nvmrc)
	}

	var pkg struct {
		PackageManager string `json:"packageManager"`
	}
	if err := json.Unmarshal([]byte(readRepoText(t, "web/package.json")), &pkg); err != nil {
		t.Fatalf("parse web/package.json: %v", err)
	}
	if !regexp.MustCompile(`^pnpm@[0-9]+\.[0-9]+\.[0-9]+$`).MatchString(pkg.PackageManager) {
		t.Errorf("web/package.json packageManager = %q, want pnpm@<x.y.z> read by pnpm/action-setup", pkg.PackageManager)
	}
}

func TestSingleReproducibleReleaseBuildEntry(t *testing.T) {
	root := repoRoot(t)
	targets := parseMakefileTargets(t, root)

	gobuild := readRepoText(t, "scripts/lib/gobuild.sh")
	for _, want := range []string{"CGO_ENABLED=0", "-trimpath", "-buildvcs=false", "-ldflags", "main.version=", "ag_go_build()"} {
		if !strings.Contains(gobuild, want) {
			t.Errorf("scripts/lib/gobuild.sh must contain %q (shared reproducible flags)", want)
		}
	}

	for _, name := range []string{"build", "build-linux"} {
		target, ok := targets[name]
		if !ok {
			t.Fatalf("Makefile has no %q target", name)
		}
		if !strings.Contains(target.recipe, "scripts/build-binary.sh") {
			t.Errorf("Makefile %s recipe = %q, want scripts/build-binary.sh (single build helper)", name, target.recipe)
		}
		if strings.Contains(target.recipe, "go build") {
			t.Errorf("Makefile %s recipe = %q, must not call go build directly (flags live in scripts/lib/gobuild.sh)", name, target.recipe)
		}
	}
	if releaseTarget, ok := targets["release"]; !ok {
		t.Fatalf("Makefile has no %q target", "release")
	} else if strings.Contains(releaseTarget.recipe, "go build") {
		t.Errorf("Makefile release recipe = %q, must not call go build directly (flags live in scripts/lib/gobuild.sh)", releaseTarget.recipe)
	}

	buildLinux := targets["build-linux"]
	if !strings.Contains(buildLinux.recipe, "GOOS=linux") || !strings.Contains(buildLinux.recipe, "GOARCH=amd64") {
		t.Errorf("Makefile build-linux recipe = %q, want explicit GOOS=linux GOARCH=amd64", buildLinux.recipe)
	}

	release := targets["release"]
	if !hasDep(release, "web") {
		t.Errorf("Makefile release deps = %v, want web (embedded assets built first)", release.deps)
	}
	if !strings.Contains(release.recipe, "scripts/build-release.sh") {
		t.Errorf("Makefile release recipe = %q, want scripts/build-release.sh", release.recipe)
	}

	if nd := targets["node-dist"]; nd == nil || !strings.Contains(nd.recipe, "scripts/build-node-dist.sh") {
		t.Errorf("Makefile node-dist target must call scripts/build-node-dist.sh")
	}

	binScript := readRepoText(t, "scripts/build-binary.sh")
	for _, want := range []string{"lib/gobuild.sh", "ag_go_build"} {
		if !strings.Contains(binScript, want) {
			t.Errorf("scripts/build-binary.sh must use shared %q", want)
		}
	}
	if strings.Contains(binScript, "go build") {
		t.Errorf("scripts/build-binary.sh must not duplicate go build flags; call ag_go_build")
	}

	nodeDist := readRepoText(t, "scripts/build-node-dist.sh")
	for _, want := range []string{"lib/gobuild.sh", "ag_go_build"} {
		if !strings.Contains(nodeDist, want) {
			t.Errorf("scripts/build-node-dist.sh must use shared %q (same flags as the Hub binary)", want)
		}
	}
	if strings.Contains(nodeDist, "go build") {
		t.Errorf("scripts/build-node-dist.sh must not call go build directly; call ag_go_build")
	}

	releaseScript := readRepoText(t, "scripts/build-release.sh")
	for _, want := range []string{
		"scripts/build-binary.sh",
		"scripts/build-node-dist.sh",
		"sha256_file",
		"build-info.json",
		"GOOS=linux",
		"GOARCH=amd64",
	} {
		if !strings.Contains(releaseScript, want) {
			t.Errorf("scripts/build-release.sh must contain %q", want)
		}
	}
	if strings.Contains(releaseScript, "go build") {
		t.Errorf("scripts/build-release.sh must not call go build directly; reuse scripts/build-binary.sh")
	}

	doc, _ := loadWorkflowYAML(t, ".github/workflows/release.yml")
	jobs := workflowJobs(t, doc)
	buildJob, ok := jobs["build"]
	if !ok {
		t.Fatal("release.yml: missing build job")
	}
	buildScript := jobRunScripts(buildJob)
	if !strings.Contains(buildScript, "make release") {
		t.Errorf("release.yml build job must invoke the single release entry `make release`; scripts:\n%s", buildScript)
	}
	for _, bad := range []string{"make build", "scripts/build-node-dist.sh", "sha256sum"} {
		if strings.Contains(buildScript, bad) {
			t.Errorf("release.yml build job must not contain %q; it belongs in make release", bad)
		}
	}
	buildSteps := decodeSteps(buildJob)
	upload, ok := findStep(buildSteps, func(s workflowStep) bool { return usesAction(s, "actions/upload-artifact") })
	if !ok {
		t.Fatal("release.yml build job: missing upload-artifact step")
	}
	paths := scalarString(mapGet(upload.with, "path"))
	for _, want := range []string{
		"bin/agent-groups",
		"bin/agent-groups.sha256",
		"dist/build-info.json",
		"dist/node/",
	} {
		if !strings.Contains(paths, want) {
			t.Errorf("release.yml build upload path = %q, want %q", paths, want)
		}
	}
}

func TestDeployAndPreviewUsePortableSHA256(t *testing.T) {
	deploy := readRepoText(t, "scripts/deploy.sh")
	for _, want := range []string{"lib/sha256.sh", "sha256_file"} {
		if !strings.Contains(deploy, want) {
			t.Errorf("scripts/deploy.sh must use the portable sha256 helper (%q)", want)
		}
	}
	for _, bad := range []string{"sha256sum", "shasum", "openssl"} {
		if strings.Contains(deploy, bad) {
			t.Errorf("scripts/deploy.sh must not invoke %q directly; source scripts/lib/sha256.sh", bad)
		}
	}

	preview := readRepoText(t, "deploy/preview/preview.sh")
	for _, bad := range []string{"sha256sum", "shasum -a 256", "sha256_hex"} {
		if strings.Contains(preview, bad) {
			t.Errorf("deploy/preview/preview.sh must not carry its own sha256 implementation (%q); reuse scripts/lib/sha256.sh", bad)
		}
	}
}
