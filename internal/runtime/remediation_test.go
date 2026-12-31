package runtime

// Stage 4 remediation B1/B2 tests: AgentSpec prompt/skills/guidance injection,
// per-agent worktree binding, niuma sessions, DSH version pin, requestId
// idempotency (lead rulings Q1/Q2/Q3/Q5/Q8).

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/runtime/adapterproto"
)

// fixtureFileTimeout is how long test helpers wait for a fake CLI's sidecar
// file to land. It is deliberately generous: these tests run on shared,
// heavily loaded machines where the vendor/fake child may take seconds to
// write its dump (load 20-40 flakes were seen with a 5s budget).
const fixtureFileTimeout = 10 * time.Second

// waitJSONWithin polls path until ReadFile+Unmarshal for target succeeds.
// A fake CLI creates the file just before its content lands (and may write it
// in pieces), so a single read right after the file appears can hit an empty
// or partial file (the same race as the claude adapter's waitFile). It returns
// the last read/decode error on timeout so callers can report it accurately.
func waitJSONWithin(path string, target any, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var last error
	for {
		data, err := os.ReadFile(path)
		if err == nil {
			if err = json.Unmarshal(data, target); err == nil {
				return nil
			}
			last = fmt.Errorf("decode %s: %w", path, err)
		} else {
			last = fmt.Errorf("read %s: %w", path, err)
		}
		if time.Now().After(deadline) {
			return last
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// eventuallyJSON waits until path holds parseable JSON for target. It replaces
// "wait for the file to exist, then read it once" pairs that raced with the
// writer; the final assertion failure is unchanged (just the last read/decode
// error after the timeout).
func eventuallyJSON(t *testing.T, path string, target any) {
	t.Helper()
	if err := waitJSONWithin(path, target, fixtureFileTimeout); err != nil {
		t.Fatalf("%v", err)
	}
}

// readJSONFile decodes a JSON file produced by a fake CLI/host. It retries
// until the content parses (see eventuallyJSON) so every direct caller is
// covered, not only the ones that wait with eventuallyFile first.
func readJSONFile(t *testing.T, path string, target any) {
	t.Helper()
	eventuallyJSON(t, path, target)
}

// waitFileReadyWithin waits until a fixture sidecar file is non-empty and its
// size has settled (two consecutive polls agree). A bare os.Stat is not enough:
// it succeeds in the create-before-write window.
func waitFileReadyWithin(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	var lastSize int64
	for {
		info, err := os.Stat(path)
		if err == nil && info.Size() > 0 && info.Size() == lastSize {
			return nil
		}
		if err != nil {
			lastSize = 0
		} else {
			lastSize = info.Size()
		}
		if time.Now().After(deadline) {
			if err != nil {
				return fmt.Errorf("stat %s: %w (not ready within %s)", path, err, timeout)
			}
			return fmt.Errorf("file %s not non-empty/stable within %s (size %d)", path, timeout, info.Size())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// eventuallyFile waits until a fake CLI's sidecar file exists with non-empty,
// settled content. Callers that decode JSON should prefer eventuallyJSON.
func eventuallyFile(t *testing.T, path string) {
	t.Helper()
	if err := waitFileReadyWithin(path, fixtureFileTimeout); err != nil {
		t.Fatalf("%v", err)
	}
}

// TestPromptInjectionWorktreeDSH verifies the DSH path: composed SystemPrompt is
// written to <dshHome>/AGENTS.md (agent-instructions chain) and prompt artifacts,
// identity/workspace env is injected, and the runtime cwd is the worktree.
func TestPromptInjectionWorktreeDSH(t *testing.T) {
	worktree := t.TempDir()
	envDump := filepath.Join(t.TempDir(), "dsh-env.json")
	t.Setenv("FAKE_DSH_DUMP_ENV", envDump)

	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	spec := specFor("dsh", "ag-niuma1")
	spec.Role = "niuma"
	spec.LeaderID = "ag-leader1"
	spec.RoleTemplate = "dev-niuma"
	spec.ProjectID = "proj_1"
	spec.MaxNiuma = 5
	spec.WorktreePath = worktree
	spec.Branch = "agent/ag-niuma1"
	spec.SystemPrompt = "SYS-PROMPT-UNIQUE\n## 团队\n只向 leader 汇报。"
	spec.Skills = []Skill{{ID: "lead-niuma", Title: "团队协作"}, {ID: "advance-issue", Title: "推进 issue", Content: "提交前自评并保留证据。"}}

	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-niuma1" })

	agentDir := filepath.Join(m.deps.DataDir, "agents", "ag-niuma1")
	// 1) prompt artifacts
	systemPath := filepath.Join(agentDir, "prompt", "system.md")
	eventuallyFile(t, systemPath)
	systemRaw, err := os.ReadFile(systemPath)
	if err != nil {
		t.Fatalf("read system.md: %v", err)
	}
	if !strings.Contains(string(systemRaw), "SYS-PROMPT-UNIQUE") || !strings.Contains(string(systemRaw), promptMarker) {
		t.Fatalf("prompt/system.md missing injected prompt/marker:\n%s", systemRaw)
	}
	var meta PromptMeta
	readJSONFile(t, filepath.Join(agentDir, "prompt", "meta.json"), &meta)
	if meta.Role != "niuma" || meta.LeaderID != "ag-leader1" || meta.ProjectID != "proj_1" ||
		meta.WorktreePath != worktree || meta.Branch != "agent/ag-niuma1" || meta.MaxNiuma != 5 || !meta.Injected {
		t.Fatalf("prompt meta = %+v", meta)
	}
	var skills []Skill
	readJSONFile(t, filepath.Join(agentDir, "prompt", "skills.json"), &skills)
	if len(skills) != 2 || skills[0].ID != "lead-niuma" {
		t.Fatalf("skills.json = %+v", skills)
	}
	// 2) DSH AGENTS.md injection
	agentsMD, err := os.ReadFile(filepath.Join(agentDir, "dsh-home", "AGENTS.md"))
	if err != nil {
		t.Fatalf("read dsh AGENTS.md: %v", err)
	}
	if !strings.Contains(string(agentsMD), "SYS-PROMPT-UNIQUE") || !strings.HasPrefix(string(agentsMD), promptMarker) {
		t.Fatalf("dsh AGENTS.md missing injected prompt:\n%s", agentsMD)
	}
	// 3) runtime cwd + identity env
	var env map[string]string
	eventuallyJSON(t, envDump, &env)
	checks := map[string]string{
		"AG_CWD":                 worktree,
		"AG_AGENT_ROLE":          "niuma",
		"AG_AGENT_LEADER_ID":     "ag-leader1",
		"AG_AGENT_ROLE_TEMPLATE": "dev-niuma",
		"AG_AGENT_PROJECT_ID":    "proj_1",
		"AG_AGENT_WORKTREE":      worktree,
		"AG_AGENT_BRANCH":        "agent/ag-niuma1",
		"AG_AGENT_MAX_NIUMA":     "5",
		"AG_PROMPT_DIR":          filepath.Join(agentDir, "prompt"),
	}
	for key, want := range checks {
		if got := env[key]; got != want {
			t.Fatalf("%s = %q, want %q (env dump %v)", key, got, want, env)
		}
	}

	// 4) resume is idempotent: same agent + session respawn keeps the same
	// AGENTS.md content (no duplicated blocks).
	first := m.SessionID("ag-niuma1")
	if err := m.Stop(ctx, "ag-niuma1"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	resumed := spec
	resumed.SessionID = first
	if err := m.Spawn(ctx, resumed); err != nil {
		t.Fatalf("respawn with session: %v", err)
	}
	second, err := os.ReadFile(filepath.Join(agentDir, "dsh-home", "AGENTS.md"))
	if err != nil {
		t.Fatalf("read AGENTS.md after resume: %v", err)
	}
	if string(second) != string(agentsMD) {
		t.Fatalf("AGENTS.md not idempotent on resume:\nfirst=%q\nsecond=%q", agentsMD, second)
	}
}

// TestPromptInjectionDrivers covers Claude/Pi (--append-system-prompt) and Codex
// (developerInstructions) — all via the in-process driver + fake vendor CLIs.
func TestPromptInjectionDrivers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	t.Run("codex", func(t *testing.T) {
		installFakeCLI(t, fakeCodexBin, "codex")
		paramsPath := filepath.Join(t.TempDir(), "codex-params.jsonl")
		t.Setenv("FAKE_CODEX_RECORD_PARAMS", paramsPath)
		worktree := t.TempDir()
		m := newTestManager(t, nil)
		spec := specFor("codex", "ag-codex-prompt")
		spec.WorktreePath = worktree
		spec.SystemPrompt = "SYS-CODEX-UNIQUE"
		spec.Role = "leader"
		spec.ProjectID = "proj_2"
		if err := m.Spawn(ctx, spec); err != nil {
			t.Fatalf("Spawn: %v", err)
		}
		if got := m.RuntimeVersion("ag-codex-prompt"); got == "" {
			t.Fatalf("RuntimeVersion empty for codex")
		}
		eventuallyFile(t, paramsPath)
		raw, err := os.ReadFile(paramsPath)
		if err != nil {
			t.Fatalf("read params: %v", err)
		}
		var wanted bool
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var entry struct {
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if json.Unmarshal([]byte(line), &entry) != nil {
				continue
			}
			if entry.Method != "thread/start" {
				continue
			}
			if got, _ := entry.Params["developerInstructions"].(string); strings.Contains(got, "SYS-CODEX-UNIQUE") {
				wanted = true
			}
			if got, _ := entry.Params["cwd"].(string); got != worktree {
				t.Fatalf("codex cwd = %q, want worktree %q", got, worktree)
			}
		}
		if !wanted {
			t.Fatalf("thread/start developerInstructions missing prompt:\n%s", raw)
		}
	})

	t.Run("claude", func(t *testing.T) {
		installFakeCLI(t, fakeClaudeBin, "claude")
		argsPath := filepath.Join(t.TempDir(), "claude-args.json")
		t.Setenv("FAKE_CLAUDE_DUMP_ARGS", argsPath)
		m := newTestManager(t, nil)
		spec := specFor("claude", "ag-claude-prompt")
		spec.SystemPrompt = "SYS-CLAUDE-UNIQUE"
		if err := m.Spawn(ctx, spec); err != nil {
			t.Fatalf("Spawn: %v", err)
		}
		var args []string
		eventuallyJSON(t, argsPath, &args)
		if !argPairContains(args, "--append-system-prompt", "SYS-CLAUDE-UNIQUE") {
			t.Fatalf("claude args missing --append-system-prompt: %v", args)
		}
	})

	t.Run("pi", func(t *testing.T) {
		installFakeCLI(t, fakePiBin, "pi")
		argsPath := filepath.Join(t.TempDir(), "pi-args.json")
		t.Setenv("FAKE_PI_DUMP_ARGS", argsPath)
		m := newTestManager(t, nil)
		spec := specFor("pi", "ag-pi-prompt")
		spec.SystemPrompt = "SYS-PI-UNIQUE"
		if err := m.Spawn(ctx, spec); err != nil {
			t.Fatalf("Spawn: %v", err)
		}
		var args []string
		eventuallyJSON(t, argsPath, &args)
		if !argPairContains(args, "--append-system-prompt", "SYS-PI-UNIQUE") {
			t.Fatalf("pi args missing --append-system-prompt: %v", args)
		}
	})
}

func argPairContains(args []string, flag, want string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && strings.Contains(args[i+1], want) {
			return true
		}
	}
	return false
}

// TestWorktreeMissingRejected: the runtime must never create/clone a worktree;
// a missing WorktreePath is a caller error (INVALID_ARGUMENT).
func TestWorktreeMissingRejected(t *testing.T) {
	m := newTestManager(t, nil)
	ctx := context.Background()
	spec := specFor("dsh", "ag-missing-wt")
	spec.WorktreePath = filepath.Join(t.TempDir(), "does-not-exist")
	err := m.Spawn(ctx, spec)
	if !IsCode(err, CodeInvalidSpec) {
		t.Fatalf("Spawn error = %v, want INVALID_ARGUMENT", err)
	}
}

// TestEnvFallbackAgentSpec: hub can wire the contract through AgentSpec.Env
// without changing its in-process call sites; consumed keys must not leak.
func TestEnvFallbackAgentSpec(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	paramsPath := filepath.Join(t.TempDir(), "codex-fallback.jsonl")
	t.Setenv("FAKE_CODEX_RECORD_PARAMS", paramsPath)
	worktree := t.TempDir()
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	spec := specFor("codex", "ag-env-fallback")
	spec.WorktreePath = ""
	spec.Env["AG_AGENT_WORKTREE"] = worktree
	spec.Env["AG_AGENT_ROLE"] = "niuma"
	spec.Env["AG_AGENT_LEADER_ID"] = "ag-leader-env"
	spec.Env["AG_AGENT_SYSTEM_PROMPT"] = "SYS-ENV-UNIQUE"
	spec.Env["AG_AGENT_SKILLS"] = `["lead-niuma", {"id":"custom","title":"自定义","content":"正文"}]`
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	agentDir := filepath.Join(m.deps.DataDir, "agents", "ag-env-fallback")
	var meta PromptMeta
	readJSONFile(t, filepath.Join(agentDir, "prompt", "meta.json"), &meta)
	if meta.Role != "niuma" || meta.LeaderID != "ag-leader-env" || meta.WorktreePath != worktree {
		t.Fatalf("env-fallback meta = %+v", meta)
	}
	var skills []Skill
	readJSONFile(t, filepath.Join(agentDir, "prompt", "skills.json"), &skills)
	if len(skills) != 2 || skills[1].ID != "custom" || skills[1].Content != "正文" {
		t.Fatalf("env-fallback skills = %+v", skills)
	}
	eventuallyFile(t, paramsPath)
	raw, _ := os.ReadFile(paramsPath)
	if !strings.Contains(string(raw), "SYS-ENV-UNIQUE") || !strings.Contains(string(raw), worktree) {
		t.Fatalf("env fallback prompt/worktree not injected:\n%s", raw)
	}
}

// TestRequestIDDedupe: a repeated requestId returns the cached result and does
// not start a second turn (lead ruling Q8).
func TestRequestIDDedupe(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	recordPath := filepath.Join(t.TempDir(), "codex-turns")
	t.Setenv("FAKE_CODEX_RECORD", recordPath)
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	if err := m.Spawn(ctx, specFor("codex", "ag-dedupe")); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	first, err := m.SendWithRequestID(ctx, "ag-dedupe", "hello", ModeFollowup, "req-1")
	if err != nil || first != ModeFollowup {
		t.Fatalf("first send = %q, %v", first, err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventTurnFinished && ev.AgentID == "ag-dedupe" })
	second, err := m.SendWithRequestID(ctx, "ag-dedupe", "hello", ModeFollowup, "req-1")
	if err != nil || second != ModeFollowup {
		t.Fatalf("duplicate send = %q, %v", second, err)
	}
	// Give a buggy implementation the chance to start a second turn.
	time.Sleep(150 * time.Millisecond)
	raw, err := os.ReadFile(recordPath)
	if err != nil {
		t.Fatalf("read turn record: %v", err)
	}
	if got := strings.Count(string(raw), "turn:"); got != 1 {
		t.Fatalf("turns started = %d, want 1 (duplicate requestId must be deduped):\n%s", got, raw)
	}
	if _, err := m.SendWithRequestID(ctx, "ag-dedupe", "hello2", ModeFollowup, "req-2"); err != nil {
		t.Fatalf("new requestId send: %v", err)
	}
	eventually(t, 5*time.Second, func() bool {
		data, err := os.ReadFile(recordPath)
		return err == nil && strings.Count(string(data), "turn:") == 2
	})
}

// TestDSHVersionPin: compatible dsh version is recorded; incompatible minor is
// rejected with RUNTIME_VERSION_UNSUPPORTED (fail fast, no restart burn).
func TestDSHVersionPin(t *testing.T) {
	t.Run("compatible", func(t *testing.T) {
		m := newTestManager(t, nil)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := m.Spawn(ctx, specFor("dsh", "ag-ver-ok")); err != nil {
			t.Fatalf("Spawn: %v", err)
		}
		if got := m.RuntimeVersion("ag-ver-ok"); got != "0.2.2-rc.5" {
			t.Fatalf("RuntimeVersion = %q, want 0.2.2-rc.5", got)
		}
	})
	t.Run("incompatible", func(t *testing.T) {
		t.Setenv("FAKE_DSH_VERSION", "0.3.0")
		m := newTestManager(t, func(deps *ManagerDeps) {
			deps.RestartMax = 3
			deps.ReadyTimeout = 2 * time.Second
		})
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		err := m.Spawn(ctx, specFor("dsh", "ag-ver-bad"))
		if !IsCode(err, CodeRuntimeVersionUnsupported) {
			t.Fatalf("Spawn error = %v, want RUNTIME_VERSION_UNSUPPORTED", err)
		}
		state, _ := m.State("ag-ver-bad")
		if state != StateCrashed && state != StateStopped {
			t.Fatalf("state after version mismatch = %q", state)
		}
	})
}

// TestPromptArtifactsJSONShape guards the adapterproto config contract for a
// driver (prompt fields are in-memory only and must not leak to disk).
func TestPromptArtifactsDoNotLeakToConfigFile(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	spec := specFor("codex", "ag-config-leak")
	spec.SystemPrompt = "SECRETISH-PROMPT-TEXT"
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(m.deps.DataDir, "agents", "ag-config-leak", "adapter-config.json"))
	if err != nil {
		t.Fatalf("read adapter config: %v", err)
	}
	if strings.Contains(string(raw), "SECRETISH-PROMPT-TEXT") || strings.Contains(string(raw), "systemPrompt") {
		t.Fatalf("adapter-config.json must not contain prompt text:\n%s", raw)
	}
	var cfg adapterproto.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("decode adapter config: %v", err)
	}
	if cfg.Cwd == "" {
		t.Fatalf("adapter config cwd missing")
	}
}

// TestNiumaSessionResumeAndStop covers the niuma session path end-to-end for the
// runtime layer: a niuma agent (role/leader/guidance) is spawned, stopped, then
// resumed with the persisted session id (lead ruling Q3; task-13 consumes this).
func TestNiumaSessionResumeAndStop(t *testing.T) {
	m := newTestManager(t, nil)
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	spec := specFor("dsh", "ag-niuma-resume")
	spec.Role = "niuma"
	spec.LeaderID = "ag-leader9"
	spec.SystemPrompt = "NIUMA-ROLE-GUIDANCE"
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	sink.waitFor(t, 5*time.Second, func(ev Event) bool { return ev.Type == EventReady && ev.AgentID == "ag-niuma-resume" })
	first := m.SessionID("ag-niuma-resume")
	if first == "" {
		t.Fatalf("niuma session id empty")
	}
	if err := m.Stop(ctx, "ag-niuma-resume"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	eventually(t, 5*time.Second, func() bool {
		state, _ := m.State("ag-niuma-resume")
		return state == StateStopped
	})

	resumed := spec
	resumed.SessionID = first
	if err := m.Spawn(ctx, resumed); err != nil {
		t.Fatalf("resume Spawn: %v", err)
	}
	if got := m.SessionID("ag-niuma-resume"); got != first {
		t.Fatalf("session after niuma resume = %q, want %q", got, first)
	}
	agentDir := filepath.Join(m.deps.DataDir, "agents", "ag-niuma-resume")
	agentsMD, err := os.ReadFile(filepath.Join(agentDir, "dsh-home", "AGENTS.md"))
	if err != nil || !strings.Contains(string(agentsMD), "NIUMA-ROLE-GUIDANCE") {
		t.Fatalf("niuma prompt not injected after resume: %v", err)
	}
	if err := m.Stop(ctx, "ag-niuma-resume"); err != nil {
		t.Fatalf("final Stop: %v", err)
	}
}

// TestFollowupQueueLimit verifies D2 §4 limits.followupQueueMax is wired into
// the drivers: a full adapter-side queue returns QUEUE_FULL instead of growing
// unbounded.
func TestFollowupQueueLimit(t *testing.T) {
	installFakeCLI(t, fakeCodexBin, "codex")
	t.Setenv("FAKE_CODEX_HOLD_MS", "900")
	m := newTestManager(t, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	spec := specFor("codex", "ag-queue-limit")
	spec.FollowupQueueMax = 1
	if err := m.Spawn(ctx, spec); err != nil {
		t.Fatalf("Spawn: %v", err)
	}
	// First send starts a (held) turn; the next is queued; the third exceeds the
	// configured limit of 1.
	if _, err := m.Send(ctx, "ag-queue-limit", "turn one", ModeFollowup); err != nil {
		t.Fatalf("first send: %v", err)
	}
	if _, err := m.Send(ctx, "ag-queue-limit", "queued two", ModeFollowup); err != nil {
		t.Fatalf("second send (queued) rejected: %v", err)
	}
	_, err := m.Send(ctx, "ag-queue-limit", "overflow three", ModeFollowup)
	if err == nil {
		t.Fatalf("third send should be rejected with QUEUE_FULL")
	}
	if code := CodeOf(err); code != "QUEUE_FULL" {
		t.Fatalf("queue limit error code = %q (%v), want QUEUE_FULL", code, err)
	}
	if err := m.Stop(ctx, "ag-queue-limit"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
}
