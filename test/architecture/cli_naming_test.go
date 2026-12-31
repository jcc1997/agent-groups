package architecture

import (
	"regexp"
	"strings"
	"testing"
)

// Static guards for #107: the CLI is installed under two equivalent names
// (`ag` and `agent-groups`, same binary; `ag` is a symlink), and every
// user-facing instruction — Hub UI command text, the Hub-generated join
// command, README and the runbook/runtime docs — uses `ag` so a copy-pasted
// command actually resolves.
func TestCLICommandNameIsAg(t *testing.T) {
	// 1) Hub UI command text and the Hub-generated join command use `ag node`.
	for _, rel := range []string{
		"web/src/components/Onboarding.vue",
		"web/src/components/settings/NodesSection.vue",
	} {
		text := readRepoText(t, rel)
		if !strings.Contains(text, "ag node join") {
			t.Errorf("%s must show the `ag node join ...` command", rel)
		}
		if strings.Contains(text, "agent-groups node") {
			t.Errorf("%s must not name the CLI `agent-groups node` in command text", rel)
		}
	}
	if text := readRepoText(t, "web/src/components/Onboarding.vue"); !strings.Contains(text, "ag node run") {
		t.Errorf("Onboarding.vue must show the `ag node run` step")
	}
	if hub := readRepoText(t, "internal/hub/nodes.go"); !strings.Contains(hub, "ag node join") {
		t.Errorf("internal/hub/nodes.go join command must use `ag node join`")
	}

	// 2) Docs: user-facing command text uses `ag node <subcommand>`; a bare
	// `agent-groups node <subcommand>` (or CLI invocation) would contradict the
	// UI. An absolute binary path such as /opt/agent-groups/bin/agent-groups
	// node run (systemd ExecStart) is a path, not command text, and is allowed.
	bare := regexp.MustCompile(`(^|[^/\w.-])agent-groups node (join|run|status|update)`)
	for _, rel := range []string{
		"docs/engineering/runbook.md",
		"docs/runtime.md",
		"docs/architecture.md",
		"SECURITY.md",
		"README.md",
	} {
		text := readRepoText(t, rel)
		if loc := bare.FindStringIndex(text); loc != nil {
			t.Errorf("%s still uses `%s`; user-facing command text must be `ag node ...` (same binary as `agent-groups`)",
				rel, text[loc[0]:loc[1]])
		}
	}
	runbook := readRepoText(t, "docs/engineering/runbook.md")
	for _, want := range []string{"ag node join", "ag node run", "ag node status"} {
		if !strings.Contains(runbook, want) {
			t.Errorf("docs/engineering/runbook.md should document %q", want)
		}
	}

	// 3) `make build` provides `bin/ag` as a relative symlink to the built
	// `bin/agent-groups`; cmd/agent-groups dispatches on os.Args[1:] only, so
	// argv[0] (`ag` vs `agent-groups`) does not change CLI behaviour.
	build := parseMakefileTargets(t, repoRoot(t))["build"]
	if build == nil {
		t.Fatal("Makefile has no build target")
	}
	if !strings.Contains(build.recipe, "ln -sfn agent-groups bin/ag") {
		t.Errorf("Makefile build recipe must create the bin/ag -> agent-groups symlink:\n%s", build.recipe)
	}
	if mainGo := readRepoText(t, "cmd/agent-groups/main.go"); strings.Contains(mainGo, "os.Args[0]") {
		t.Errorf("cmd/agent-groups/main.go must not depend on argv[0]: `ag` and `agent-groups` must behave identically")
	}
}
