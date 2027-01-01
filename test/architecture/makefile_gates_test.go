package architecture

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Static guards for the local verification gates (ENG-12). These keep the
// merge gate from silently losing coverage that reviewers rely on:
//   - `make check` runs the G2 architecture contract and the repository
//     helper self-tests (bootstrap-watch, check-job, deploy backup/restore,
//     release-record, dev-watch change detection, dev task scripts, and the
//     ENG-10 trial harness, with a Node version preflight matching .nvmrc);
//   - `fmt-check` inspects every tracked Go file in the repository, not just
//     cmd/ and internal/;
//   - `make test-race` covers the control-plane packages carrying delivery,
//     concurrency and persistence logic (app, hub, sqlite) as well as node and
//     all runtime adapters.

type makeTarget struct {
	deps   []string
	recipe string
}

func parseMakefileTargets(t *testing.T, root string) map[string]*makeTarget {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	targets := map[string]*makeTarget{}
	var cur *makeTarget
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "\t") {
			if cur != nil {
				cur.recipe += strings.TrimPrefix(line, "\t") + "\n"
			}
			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			cur = nil
			continue
		}
		idx := strings.Index(trimmed, ":")
		if idx <= 0 || strings.ContainsAny(trimmed[:idx], "=$") {
			cur = nil
			continue
		}
		name := strings.TrimSpace(trimmed[:idx])
		if name == "" || strings.HasPrefix(name, ".") {
			cur = nil
			continue
		}
		rest := strings.Fields(trimmed[idx+1:])
		cur = &makeTarget{deps: rest}
		targets[name] = cur
	}
	return targets
}

func hasDep(target *makeTarget, dep string) bool {
	for _, d := range target.deps {
		if d == dep {
			return true
		}
	}
	return false
}

func TestMakefileGatesCoverContractsHelpersFormattingAndRace(t *testing.T) {
	root := repoRoot(t)
	targets := parseMakefileTargets(t, root)

	check, ok := targets["check"]
	if !ok {
		t.Fatalf("Makefile has no %q target", "check")
	}
	for _, dep := range []string{"lint", "test", "test-architecture", "test-helpers", "web-check", "test-web", "test-preview"} {
		if !hasDep(check, dep) {
			t.Errorf("Makefile check deps = %v, want %q (ENG-12 gate coverage)", check.deps, dep)
		}
	}

	if arch := targets["test-architecture"]; arch == nil {
		t.Errorf("Makefile has no %q target", "test-architecture")
	} else {
		if !strings.Contains(arch.recipe, "go test ./test/architecture") {
			t.Errorf("Makefile test-architecture recipe = %q, want `go test ./test/architecture`", arch.recipe)
		}
		if !strings.Contains(arch.recipe, "-count=1") {
			t.Errorf("Makefile test-architecture recipe = %q, want non-cached -count=1", arch.recipe)
		}
	}

	if helpers := targets["test-helpers"]; helpers == nil {
		t.Errorf("Makefile has no %q target", "test-helpers")
	} else {
		for _, script := range []string{
			"scripts/test-bootstrap-watch.sh",
			"scripts/test-check-job.py",
			"scripts/test-heavy-gate.sh",
			"scripts/test-e2e-shards.mjs",
			"scripts/test-verify-parallel.sh",
			"scripts/test-dev-watch.sh",
			"scripts/test-dev-task-scripts.sh",
			"test/trials/run-tests.sh",
			"scripts/test-install-node.sh",
			"scripts/test-uninstall-node.sh",
			"scripts/test-deploy-backup.sh",
			"scripts/test-release-record.sh",
		} {
			if !strings.Contains(helpers.recipe, script) {
				t.Errorf("Makefile test-helpers recipe missing %s:\n%s", script, helpers.recipe)
			}
		}
		if !strings.Contains(helpers.recipe, ".nvmrc") || !strings.Contains(helpers.recipe, "command -v node") {
			t.Errorf("Makefile test-helpers recipe missing Node version preflight for test/trials/run-tests.sh (reads .nvmrc, checks node):\n%s", helpers.recipe)
		}
	}

	if fmtCheck := targets["fmt-check"]; fmtCheck == nil {
		t.Errorf("Makefile has no %q target", "fmt-check")
	} else {
		if !strings.Contains(fmtCheck.recipe, "gofmt -l") || !strings.Contains(fmtCheck.recipe, "git ls-files") {
			t.Errorf("Makefile fmt-check recipe = %q, want gofmt over all tracked Go files via `git ls-files`", fmtCheck.recipe)
		}
		if !strings.Contains(fmtCheck.recipe, "*.go") {
			t.Errorf("Makefile fmt-check recipe = %q, want a `*.go` file selector", fmtCheck.recipe)
		}
	}

	if race := targets["test-race"]; race == nil {
		t.Errorf("Makefile has no %q target", "test-race")
	} else {
		if !strings.Contains(race.recipe, " -race ") {
			t.Errorf("Makefile test-race recipe = %q, want the -race detector", race.recipe)
		}
		if !strings.Contains(race.recipe, "-timeout=20m") {
			t.Errorf("Makefile test-race recipe = %q, want -timeout=20m (the default 10m panic fired under verify load, #131)", race.recipe)
		}
		for _, pkg := range []string{
			"./internal/node",
			"./internal/runtime/...",
			"./internal/app",
			"./internal/hub",
			"./internal/infra/sqlite",
		} {
			if !strings.Contains(race.recipe, pkg) {
				t.Errorf("Makefile test-race recipe missing %s (ENG-12 race coverage):\n%s", pkg, race.recipe)
			}
		}
	}
}

// TestMakefileGatesVerifyParallelOrchestration keeps `make verify` wired to the
// parallel orchestrator without silently dropping any of the five gate segments
// (check, test-contract, test-race, test-distributed, e2e) or rebuilding the
// binary more than once.
func TestMakefileGatesVerifyParallelOrchestration(t *testing.T) {
	root := repoRoot(t)
	targets := parseMakefileTargets(t, root)

	verify, ok := targets["verify"]
	if !ok {
		t.Fatalf("Makefile has no %q target", "verify")
	}
	if !strings.Contains(verify.recipe, "scripts/verify-parallel.sh") {
		t.Errorf("Makefile verify recipe = %q, want it to call scripts/verify-parallel.sh", verify.recipe)
	}
	for _, forbidden := range []string{
		"$(MAKE) check",
		"$(MAKE) test-contract",
		"$(MAKE) test-race",
		"$(MAKE) test-distributed",
		"$(MAKE) e2e",
	} {
		if strings.Contains(verify.recipe, forbidden) {
			t.Errorf("Makefile verify recipe still invokes %q directly; it should go through scripts/verify-parallel.sh", forbidden)
		}
	}

	script, err := os.ReadFile(filepath.Join(root, "scripts", "verify-parallel.sh"))
	if err != nil {
		t.Fatalf("read scripts/verify-parallel.sh: %v", err)
	}
	s := string(script)

	// Stage 1 must still cover every independent check stage.
	for _, want := range []string{
		"lint",
		"test",
		"test-architecture",
		"test-helpers",
		"web-check",
		"test-web",
		"test-preview",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("scripts/verify-parallel.sh missing check stage %q", want)
		}
	}

	// Conformance and race coverage must not shrink.
	for _, want := range []string{
		"TestRuntimeConformance",
		"-count=3",
		"-race",
		"./internal/node",
		"./internal/runtime/...",
		"./internal/app",
		"./internal/hub",
		"./internal/infra/sqlite",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("scripts/verify-parallel.sh missing %q (verify gate coverage)", want)
		}
	}
	// The orchestrator inlines the test-race command instead of calling the
	// Makefile target, so its timeout must match: go test's default 10m panic
	// killed internal/app under verify load (alpha.17, #131).
	raceLine := ""
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, "go test -race") {
			raceLine = strings.TrimSpace(line)
			break
		}
	}
	if raceLine == "" {
		t.Errorf("scripts/verify-parallel.sh has no inlined `go test -race` command")
	} else if !strings.Contains(raceLine, "-timeout=20m") {
		t.Errorf("scripts/verify-parallel.sh test-race CMD = %q, want -timeout=20m (Makefile test-race parity, #131)", raceLine)
	}

	// Stage 2 builds once, then runs distributed through its -only target and
	// E2E through the unified #68 entry (SKIP_BUILD=1 ONLY=e2e), so both reuse
	// the single build without rebuilding.
	for _, want := range []string{"make build", "test-distributed-only", "test-frontend", "SKIP_BUILD=1", "ONLY=e2e"} {
		if !strings.Contains(s, want) {
			t.Errorf("scripts/verify-parallel.sh missing %q", want)
		}
	}
	// The unified #68 frontend entry and the #67 gate entry must stay on main.
	if _, ok := targets["test-frontend"]; !ok {
		t.Errorf("Makefile has no %q target (issue #68 unified frontend entry)", "test-frontend")
	}
	if _, ok := targets["gate"]; !ok {
		t.Errorf("Makefile has no %q target (issue #67 gate entry)", "gate")
	}
	for _, re := range []*regexp.Regexp{
		regexp.MustCompile(`make\s+test-distributed(\s|$)`),
		regexp.MustCompile(`make\s+e2e(\s|$)`),
	} {
		if re.MatchString(s) {
			t.Errorf("scripts/verify-parallel.sh matches %q; orchestrator must use the *-only targets to build once", re.String())
		}
	}

	// Standalone targets keep their build dependency; only variants carry the
	// real commands and must not depend on build.
	for _, name := range []string{"test-distributed", "e2e"} {
		target, ok := targets[name]
		if !ok {
			t.Fatalf("Makefile has no %q target", name)
		}
		if !hasDep(target, "build") {
			t.Errorf("Makefile %s deps = %v, want it to depend on build for standalone use", name, target.deps)
		}
	}

	distOnly := targets["test-distributed-only"]
	if distOnly == nil {
		t.Fatalf("Makefile has no %q target", "test-distributed-only")
	}
	if hasDep(distOnly, "build") {
		t.Errorf("Makefile test-distributed-only deps = %v, must not depend on build", distOnly.deps)
	}
	if !strings.Contains(distOnly.recipe, "node test/distributed/run.mjs --strict --bin ./bin/agent-groups") {
		t.Errorf("Makefile test-distributed-only recipe = %q, want the strict distributed runner", distOnly.recipe)
	}

	e2eOnly := targets["e2e-only"]
	if e2eOnly == nil {
		t.Fatalf("Makefile has no %q target", "e2e-only")
	}
	if hasDep(e2eOnly, "build") {
		t.Errorf("Makefile e2e-only deps = %v, must not depend on build", e2eOnly.deps)
	}
	if !strings.Contains(e2eOnly.recipe, "node test/e2e/run-shards.mjs") {
		t.Errorf("Makefile e2e-only recipe = %q, want the E2E shard runner", e2eOnly.recipe)
	}
	for _, want := range []string{"--shards", "--base-port"} {
		if !strings.Contains(e2eOnly.recipe, want) {
			t.Errorf("Makefile e2e-only recipe = %q, want %q", e2eOnly.recipe, want)
		}
	}
}
