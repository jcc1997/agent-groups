package runtime

// Hot reload (skills v2 contract §6): the app reloads a running niuma as
// Stop + Spawn with a new AgentSpec (same agent id, preserved session id). The
// runtime must render prompt artifacts + DSH AGENTS.md from the NEW spec only —
// never leave the previous spec's prompt visible. These tests cover the fake
// runtime, the DSH path and an in-process driver.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type promptArtifacts struct {
	system   string
	systemOK bool
	skills   []Skill
	meta     PromptMeta
	agentsMD string
	agentsOK bool
}

func readPromptArtifacts(t *testing.T, dataDir, agentID string) promptArtifacts {
	t.Helper()
	agentDir := filepath.Join(dataDir, "agents", agentID)
	out := promptArtifacts{}
	if data, err := os.ReadFile(filepath.Join(agentDir, "prompt", "system.md")); err == nil {
		out.system = string(data)
		out.systemOK = true
	}
	readJSONFile(t, filepath.Join(agentDir, "prompt", "skills.json"), &out.skills)
	readJSONFile(t, filepath.Join(agentDir, "prompt", "meta.json"), &out.meta)
	if data, err := os.ReadFile(filepath.Join(agentDir, "dsh-home", "AGENTS.md")); err == nil {
		out.agentsMD = string(data)
		out.agentsOK = true
	}
	return out
}

func skillIDs(skills []Skill) []string {
	ids := make([]string, 0, len(skills))
	for _, skill := range skills {
		ids = append(ids, skill.ID)
	}
	return ids
}

func containsAll(value string, needles ...string) bool {
	for _, needle := range needles {
		if !strings.Contains(value, needle) {
			return false
		}
	}
	return true
}

func containsNone(value string, needles ...string) bool {
	for _, needle := range needles {
		if strings.Contains(value, needle) {
			return false
		}
	}
	return true
}

// TestHotReloadPromptArtifactsFakeRuntime covers the hot-reload contract for the
// in-process fake runtime (E2E path): artifacts are rendered at spawn, rewritten
// from the new spec after Stop+Spawn, and cleared when the new spec has no
// prompt material.
func TestHotReloadPromptArtifactsFakeRuntime(t *testing.T) {
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	wtA := t.TempDir()
	wtB := t.TempDir()
	specA := specFor("fake", "ag-hot-fake")
	specA.Role = "niuma"
	specA.LeaderID = "ag-leader-hot"
	specA.ProjectID = "proj-hot"
	specA.WorktreePath = wtA
	specA.Branch = "agent/ag-hot-fake-a"
	specA.SystemPrompt = "PROMPT-A\n使用旧技能。"
	specA.Skills = []Skill{{ID: "skill-a", Title: "Skill A", Content: "SKILL-A-BODY"}}
	if err := m.Spawn(ctx, specA); err != nil {
		t.Fatalf("Spawn A: %v", err)
	}
	session := m.SessionID("ag-hot-fake")
	first := readPromptArtifacts(t, m.deps.DataDir, "ag-hot-fake")
	if !first.systemOK || !containsAll(first.system, "PROMPT-A") {
		t.Fatalf("spawn A system.md = %q", first.system)
	}
	if got := skillIDs(first.skills); len(got) != 1 || got[0] != "skill-a" {
		t.Fatalf("spawn A skills = %v", first.skills)
	}
	if first.meta.Role != "niuma" || first.meta.WorktreePath != wtA || !first.meta.Injected {
		t.Fatalf("spawn A meta = %+v", first.meta)
	}

	// Hot reload: stop then spawn (same agent id, preserved session id) with new
	// prompt/skills/worktree.
	if err := m.Stop(ctx, "ag-hot-fake"); err != nil {
		t.Fatalf("Stop A: %v", err)
	}
	specB := specA
	specB.SessionID = session
	specB.WorktreePath = wtB
	specB.Branch = "agent/ag-hot-fake-b"
	specB.SystemPrompt = "PROMPT-B\n使用新技能。"
	specB.Skills = []Skill{{ID: "skill-b", Title: "Skill B", Content: "SKILL-B-BODY"}}
	if err := m.Spawn(ctx, specB); err != nil {
		t.Fatalf("Spawn B: %v", err)
	}
	if got := m.SessionID("ag-hot-fake"); got != session {
		t.Fatalf("session changed by hot reload: %q -> %q", session, got)
	}
	second := readPromptArtifacts(t, m.deps.DataDir, "ag-hot-fake")
	if !containsAll(second.system, "PROMPT-B") || !containsNone(second.system, "PROMPT-A", "SKILL-A-BODY") {
		t.Fatalf("hot reload system.md stale:\n%s", second.system)
	}
	if got := skillIDs(second.skills); len(got) != 1 || got[0] != "skill-b" {
		t.Fatalf("hot reload skills = %v", second.skills)
	}
	if !containsAll(string(mustJSON(t, second.skills)), "SKILL-B-BODY") {
		t.Fatalf("hot reload skills content stale: %+v", second.skills)
	}
	if second.meta.WorktreePath != wtB || second.meta.Branch != "agent/ag-hot-fake-b" || second.meta.Bytes == 0 {
		t.Fatalf("hot reload meta not refreshed: %+v (first %+v)", second.meta, first.meta)
	}

	// A later hot reload that removes prompt/skills must clear the artifacts.
	if err := m.Stop(ctx, "ag-hot-fake"); err != nil {
		t.Fatalf("Stop B: %v", err)
	}
	specC := specB
	specC.SystemPrompt = ""
	specC.Guidance = ""
	specC.Skills = nil
	if err := m.Spawn(ctx, specC); err != nil {
		t.Fatalf("Spawn C: %v", err)
	}
	third := readPromptArtifacts(t, m.deps.DataDir, "ag-hot-fake")
	if third.systemOK {
		t.Fatalf("cleared spec must remove prompt/system.md, got %q", third.system)
	}
	if len(third.skills) != 0 {
		t.Fatalf("cleared spec must empty skills.json, got %v", third.skills)
	}
	if third.meta.Injected {
		t.Fatalf("cleared spec meta.Injected should be false: %+v", third.meta)
	}
}

// TestHotReloadPromptArtifactsDSH covers the DSH path: AGENTS.md and prompt
// artifacts are rewritten from the new spec, the manager marker is not
// duplicated, and the resumed session id is preserved.
func TestHotReloadPromptArtifactsDSH(t *testing.T) {
	envDump := filepath.Join(t.TempDir(), "dsh-env.json")
	t.Setenv("FAKE_DSH_DUMP_ENV", envDump)
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	wtA := t.TempDir()
	wtB := t.TempDir()
	specA := specFor("dsh", "ag-hot-dsh")
	specA.Role = "niuma"
	specA.LeaderID = "ag-leader-hot"
	specA.WorktreePath = wtA
	specA.Branch = "agent/ag-hot-dsh-a"
	specA.SystemPrompt = "DSH-PROMPT-A"
	specA.Skills = []Skill{{ID: "skill-a", Title: "Skill A", Content: "DSH-SKILL-A"}}
	if err := m.Spawn(ctx, specA); err != nil {
		t.Fatalf("Spawn A: %v", err)
	}
	session := m.SessionID("ag-hot-dsh")
	first := readPromptArtifacts(t, m.deps.DataDir, "ag-hot-dsh")
	if !first.agentsOK || !containsAll(first.agentsMD, "DSH-PROMPT-A") {
		t.Fatalf("spawn A AGENTS.md = %q", first.agentsMD)
	}
	if strings.Count(first.agentsMD, promptMarker) != 1 {
		t.Fatalf("spawn A AGENTS.md marker count != 1")
	}

	if err := m.Stop(ctx, "ag-hot-dsh"); err != nil {
		t.Fatalf("Stop A: %v", err)
	}
	specB := specA
	specB.SessionID = session
	specB.WorktreePath = wtB
	specB.Branch = "agent/ag-hot-dsh-b"
	specB.SystemPrompt = "DSH-PROMPT-B"
	specB.Skills = []Skill{{ID: "skill-b", Title: "Skill B", Content: "DSH-SKILL-B"}}
	if err := m.Spawn(ctx, specB); err != nil {
		t.Fatalf("Spawn B: %v", err)
	}
	if got := m.SessionID("ag-hot-dsh"); got != session {
		t.Fatalf("session changed by hot reload: %q -> %q", session, got)
	}
	second := readPromptArtifacts(t, m.deps.DataDir, "ag-hot-dsh")
	if !containsAll(second.agentsMD, "DSH-PROMPT-B") || !containsNone(second.agentsMD, "DSH-PROMPT-A") {
		t.Fatalf("hot reload AGENTS.md stale:\n%s", second.agentsMD)
	}
	if strings.Count(second.agentsMD, promptMarker) != 1 {
		t.Fatalf("hot reload duplicated AGENTS.md marker: %q", second.agentsMD)
	}
	if !containsAll(second.system, "DSH-PROMPT-B") || !containsNone(second.system, "DSH-PROMPT-A") {
		t.Fatalf("hot reload system.md stale:\n%s", second.system)
	}
	if got := skillIDs(second.skills); len(got) != 1 || got[0] != "skill-b" {
		t.Fatalf("hot reload skills = %v", second.skills)
	}
	var envA map[string]string
	readJSONFile(t, envDump, &envA)
	if envA["AG_CWD"] != wtB || envA["AG_AGENT_WORKTREE"] != wtB || envA["AG_SESSION_ID"] != session {
		t.Fatalf("hot reload env not from new spec: %v", envA)
	}

	// Clearing prompt material must remove the managed AGENTS.md as well.
	if err := m.Stop(ctx, "ag-hot-dsh"); err != nil {
		t.Fatalf("Stop B: %v", err)
	}
	specC := specB
	specC.SystemPrompt = ""
	specC.Guidance = ""
	specC.Skills = nil
	if err := m.Spawn(ctx, specC); err != nil {
		t.Fatalf("Spawn C: %v", err)
	}
	third := readPromptArtifacts(t, m.deps.DataDir, "ag-hot-dsh")
	if third.agentsOK {
		t.Fatalf("cleared spec must remove managed AGENTS.md, got %q", third.agentsMD)
	}
	if third.systemOK {
		t.Fatalf("cleared spec must remove system.md")
	}
}

// TestHotReloadPromptArtifactsDriver covers an in-process driver (Codex): the
// new prompt is injected into the new thread/resume request and the artifacts
// are rewritten from the new spec.
func TestHotReloadPromptArtifactsDriver(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	paramsPath := filepath.Join(t.TempDir(), "codex-hot.jsonl")
	t.Setenv("FAKE_CODEX_RECORD_PARAMS", paramsPath)
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	specA := specFor("codex", "ag-hot-codex")
	specA.SystemPrompt = "CODEX-PROMPT-A"
	specA.Skills = []Skill{{ID: "skill-a", Title: "Skill A", Content: "CODEX-SKILL-A"}}
	if err := m.Spawn(ctx, specA); err != nil {
		t.Fatalf("Spawn A: %v", err)
	}
	session := m.SessionID("ag-hot-codex")
	eventuallyFile(t, paramsPath)
	first := readPromptArtifacts(t, m.deps.DataDir, "ag-hot-codex")
	if !containsAll(first.system, "CODEX-PROMPT-A") {
		t.Fatalf("spawn A system.md = %q", first.system)
	}

	if err := m.Stop(ctx, "ag-hot-codex"); err != nil {
		t.Fatalf("Stop A: %v", err)
	}
	specB := specA
	specB.SessionID = session
	specB.SystemPrompt = "CODEX-PROMPT-B"
	specB.Skills = []Skill{{ID: "skill-b", Title: "Skill B", Content: "CODEX-SKILL-B"}}
	if err := m.Spawn(ctx, specB); err != nil {
		t.Fatalf("Spawn B: %v", err)
	}
	if got := m.SessionID("ag-hot-codex"); got != session {
		t.Fatalf("session changed by hot reload: %q -> %q", session, got)
	}
	eventually(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(paramsPath)
		return err == nil && strings.Count(string(data), `"developerInstructions"`) >= 2
	})
	paramsRaw, _ := os.ReadFile(paramsPath)
	if !strings.Contains(string(paramsRaw), "CODEX-PROMPT-B") {
		t.Fatalf("new prompt not sent in thread/resume params:\n%s", paramsRaw)
	}
	second := readPromptArtifacts(t, m.deps.DataDir, "ag-hot-codex")
	if !containsAll(second.system, "CODEX-PROMPT-B") || !containsNone(second.system, "CODEX-PROMPT-A") {
		t.Fatalf("hot reload system.md stale:\n%s", second.system)
	}
	if got := skillIDs(second.skills); len(got) != 1 || got[0] != "skill-b" {
		t.Fatalf("hot reload skills = %v", second.skills)
	}
}

func mustJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return data
}

// TestHotReloadRuntimeChangeClearsManagedDSHInstructions: when an agent is
// reloaded with a non-DSH runtime, a previously manager-owned AGENTS.md in the
// old DSH home must not linger as stale prompt material.
func TestHotReloadRuntimeChangeClearsManagedDSHInstructions(t *testing.T) {
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	spec := specFor("dsh", "ag-hot-runtime-change")
	spec.SystemPrompt = "DSH-ONLY-PROMPT"
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn dsh: %v", err)
	}
	agentDir := filepath.Join(m.deps.DataDir, "agents", "ag-hot-runtime-change")
	agentsPath := filepath.Join(agentDir, "dsh-home", "AGENTS.md")
	if _, err := os.Stat(agentsPath); err != nil {
		t.Fatalf("expected managed AGENTS.md after dsh spawn: %v", err)
	}
	if err := m.Stop(ctx, "ag-hot-runtime-change"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	different := spec
	different.Runtime = "fake"
	different.SystemPrompt = ""
	different.Guidance = ""
	different.Skills = nil
	if err := m.Spawn(ctx, different); err != nil {
		t.Fatalf("Spawn fake (runtime change): %v", err)
	}
	if _, err := os.Stat(agentsPath); !os.IsNotExist(err) {
		t.Fatalf("stale managed AGENTS.md must be removed on runtime change (err=%v)", err)
	}
}
