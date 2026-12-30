package architecture

import (
	"os"
	"path/filepath"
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
			"scripts/test-dev-watch.sh",
			"scripts/test-dev-task-scripts.sh",
			"test/trials/run-tests.sh",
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
