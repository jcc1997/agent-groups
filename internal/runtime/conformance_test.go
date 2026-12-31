package runtime

// R1 — shared Manager-visible runtime conformance suite.
//
// It drives every production runtime (claude, codex, pi, dsh, opencode) through
// one shared contract, using only the public runtime.Manager surface and the
// existing simulated harnesses (fake vendor CLIs + fake DSH control plane):
//
//	start_ready → prompt/MCP/credential isolation → two consecutive turns →
//	followup → steer (native) → cancel then send again → timeout + recovery →
//	stop cleanup
//
// Evidence provenance is recorded in testdata/conformance/matrix.json and
// printed per runtime ("CONFORMANCE ROW") and per stage ("CONFORMANCE STAGE").
// No real CLI, model call, network route or production credential is used.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/codex"
	"agent-groups/internal/runtime/adapters/pi"
)

const (
	// conformanceTurnTimeoutMs is the short per-turn timeout used by the
	// timeout/recovery stage. The production floor is 30s; the test-only seams
	// below lower it for this suite.
	conformanceTurnTimeoutMs = 2000
	conformanceMinTimeoutMs  = 100
	// conformanceSteerHoldMs keeps a turn open long enough for a mid-turn steer
	// to land in every fake runtime process.
	conformanceSteerHoldMs = 1500
	// conformanceCancelHoldMs keeps a turn open until Cancel arrives.
	conformanceCancelHoldMs = 5000
	// conformanceTimeoutHoldMs holds the turn past TurnTimeoutMs (or is ignored
	// by the DSH timeout fixture, which reproduces a Host timeout event).
	conformanceTimeoutHoldMs = 7000
)

// conformanceRun drives one runtime row: one long-lived main agent plus a second
// short-timeout agent for the timeout/recovery stage (TurnTimeoutMs is fixed at
// spawn time, so the contract's two phases cannot share one spec).
type conformanceRun struct {
	t      *testing.T
	row    conformanceMatrixRow
	ev     *conformanceEvidence
	m      *Manager
	sink   *eventSink
	ctx    context.Context
	cancel context.CancelFunc
	probe  *mcpProbe
	mcpURL string

	agentID         string
	agentDir        string
	timeoutAgentID  string
	timeoutAgentDir string

	marker       string
	token        string
	timeoutToken string
	providerKey  string

	session        string
	pid            int
	timeoutSession string
	timeoutPID     int

	cursor int
}

func conformanceMarker(rt string) string {
	return "CONFORMANCE-PROMPT-" + rt + "-UNIQUE"
}

func conformanceToken(rt, agentID string) string {
	return "aga_conformance_" + rt + "_" + agentID + "_TOKEN"
}

func conformanceProviderKey(rt string) string {
	return "sk-conformance-" + rt + "-PROVIDER-SECRET"
}

func conformanceSpecFor(rt, agentID, marker, mcpURL string) AgentSpec {
	spec := specFor(rt, agentID)
	spec.SystemPrompt = marker
	spec.MCPURL = mcpURL
	spec.Env["AG_AGENT_TOKEN"] = conformanceToken(rt, agentID)
	spec.Env["CONFORMANCE_PROVIDER_KEY"] = conformanceProviderKey(rt)
	return spec
}

func conformanceNormalFinish(status string) bool {
	return status == "completed" || status == "end_turn"
}

func conformanceCancelFinish(status string) bool {
	return status == "cancelled" || status == "interrupted" || status == "aborted"
}

func conformanceTimeoutFinish(status string) bool {
	return status == "timeout" || status == "interrupted"
}

func isTurnStartedEvent(ev Event) bool  { return ev.Type == EventTurnStarted }
func isTurnFinishedEvent(ev Event) bool { return ev.Type == EventTurnFinished }

// installConformanceCLI installs the existing fake vendor CLI on PATH for the
// in-process driver. DSH uses the manager's fakeDSHBin (newTestManager default).
func installConformanceCLI(t *testing.T, rt string) {
	t.Helper()
	switch rt {
	case "claude":
		installFakeCLI(t, fakeClaudeBin, "claude")
	case "codex":
		installFakeCLI(t, fakeCodexBin, "codex")
	case "pi":
		installFakeCLI(t, fakePiBin, "pi")
	case "opencode":
		installFakeCLI(t, fakeOpencodeBin, "opencode")
	case "dsh":
		// newTestManager wires ManagerDeps.DSHBin = fakeDSHBin.
	default:
		t.Fatalf("no conformance fake CLI for runtime %q", rt)
	}
}

// TestRuntimeConformance is the R1 shared contract matrix. It runs all five
// production runtimes and prints one CONFORMANCE ROW per runtime.
func TestRuntimeConformance(t *testing.T) {
	matrix := loadConformanceMatrix(t)
	production := shared.Runtimes()
	if err := validateConformanceMatrix(matrix, production); err != nil {
		t.Fatalf("conformance matrix invalid: %v", err)
	}
	root := repoRoot(t)
	for _, row := range matrix.Runtimes {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(row.Fixture)))
		if err != nil || !info.IsDir() {
			t.Errorf("conformance fixture for %s missing: %s (%v)", row.Runtime, row.Fixture, err)
		}
	}

	for _, row := range matrix.Runtimes {
		row := row
		t.Run(row.Runtime, func(t *testing.T) {
			runConformanceRow(t, row)
		})
	}
}

func runConformanceRow(t *testing.T, row conformanceMatrixRow) []string {
	t.Helper()
	rt := row.Runtime

	// Test-only seams: let the short timeout stage run in milliseconds while
	// leaving every production default (30s floors) untouched.
	oldManagerMin := turnTimeoutMinMs
	turnTimeoutMinMs = conformanceMinTimeoutMs
	t.Cleanup(func() { turnTimeoutMinMs = oldManagerMin })
	oldCodexMin := codex.SetMinTurnLimitForTest(time.Duration(conformanceMinTimeoutMs) * time.Millisecond)
	t.Cleanup(func() { codex.SetMinTurnLimitForTest(oldCodexMin) })
	oldPiMin := pi.SetMinTurnTimeoutForTest(time.Duration(conformanceMinTimeoutMs) * time.Millisecond)
	t.Cleanup(func() { pi.SetMinTurnTimeoutForTest(oldPiMin) })

	installConformanceCLI(t, rt)
	ev := setupConformanceEvidence(t, rt)

	probe := &mcpProbe{}
	srv := newMCPProbeServer(t, probe)
	t.Cleanup(srv.Close)

	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.ReadyTimeout = 20 * time.Second
		deps.RequestTimeout = 10 * time.Second
		deps.StopTimeout = 5 * time.Second
		deps.RestartBackoff = 20 * time.Millisecond
	})
	sink := newEventSink(m)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	t.Cleanup(cancel)

	agentID := "ag-conf-" + rt
	timeoutAgentID := agentID + "-timeout"
	run := &conformanceRun{
		t:               t,
		row:             row,
		ev:              ev,
		m:               m,
		sink:            sink,
		ctx:             ctx,
		cancel:          cancel,
		probe:           probe,
		mcpURL:          srv.URL + "/mcp",
		agentID:         agentID,
		agentDir:        filepath.Join(m.deps.DataDir, "agents", agentID),
		timeoutAgentID:  timeoutAgentID,
		timeoutAgentDir: filepath.Join(m.deps.DataDir, "agents", timeoutAgentID),
		marker:          conformanceMarker(rt),
		token:           conformanceToken(rt, agentID),
		timeoutToken:    conformanceToken(rt, timeoutAgentID),
		providerKey:     conformanceProviderKey(rt),
	}

	stages := []struct {
		name string
		fn   func(*testing.T)
	}{
		{"start_ready", run.stageStartReady},
		{"prompt_mcp_credential_isolation", run.stagePromptMCPCredentials},
		{"two_consecutive_turns", run.stageTwoConsecutiveTurns},
		{"followup", run.stageFollowup},
		{"steer_or_explicit_degrade", run.stageSteer},
		{"cancel_then_send", run.stageCancelThenSend},
		{"timeout_and_recovery", run.stageTimeoutAndRecovery},
		{"stop_cleanup", run.stageStopCleanup},
	}

	var passed []string
	for _, stage := range stages {
		stage := stage
		if !t.Run(stage.name, func(t *testing.T) { stage.fn(t) }) {
			break
		}
		passed = append(passed, stage.name)
	}
	if len(passed) == len(stages) {
		t.Logf("CONFORMANCE ROW runtime=%s result=PASS stages=%d/%d provenance=%s fixture=%s",
			rt, len(passed), len(stages), row.Provenance, row.Fixture)
	} else {
		t.Logf("CONFORMANCE ROW runtime=%s result=FAIL stages=%d/%d provenance=%s fixture=%s",
			rt, len(passed), len(stages), row.Provenance, row.Fixture)
	}
	return passed
}

func (r *conformanceRun) passed(t *testing.T, stage, evidence string) {
	t.Helper()
	if evidence == "" {
		evidence = r.row.Provenance
	}
	t.Logf("CONFORMANCE STAGE runtime=%s stage=%s result=PASS evidence=%s", r.row.Runtime, stage, evidence)
}

func (r *conformanceRun) wait(t *testing.T, agentID string, from int, timeout time.Duration, what string, pred func(Event) bool) (Event, int) {
	t.Helper()
	return conformanceWaitEvent(t, r.sink, agentID, from, timeout, what, pred)
}

// sendTurnAt sends one followup/steer message starting at event index from,
// waits for exactly one started→finished turn pair and returns the window.
func (r *conformanceRun) sendTurnAt(t *testing.T, agentID, text string, mode Mode, from int, timeout time.Duration) (applied Mode, start, finish Event, window []Event, end int) {
	t.Helper()
	applied, err := r.m.Send(r.ctx, agentID, text, mode)
	if err != nil {
		t.Fatalf("Send(%s, %q, %s): %v", agentID, text, mode, err)
	}
	start, next := r.wait(t, agentID, from, timeout, "turn.started for "+text, isTurnStartedEvent)
	finish, end = r.wait(t, agentID, next, timeout, "turn.finished for "+text, isTurnFinishedEvent)
	window = r.sink.all()[from:end]
	if err := validateTurnSequence(conformanceTurnEvents(window)); err != nil {
		t.Errorf("turn event ordering for %q: %v; window: %s", text, err, describeEvents(window))
	}
	if got := conformanceCountEvents(window, EventTurnStarted); got != 1 {
		t.Errorf("turn.started count for %q = %d, want 1; window: %s", text, got, describeEvents(window))
	}
	if got := conformanceCountEvents(window, EventTurnFinished); got != 1 {
		t.Errorf("turn.finished count for %q = %d, want 1; window: %s", text, got, describeEvents(window))
	}
	return applied, start, finish, window, end
}

// sendTurn is sendTurnAt using/advancing the main agent's event cursor.
func (r *conformanceRun) sendTurn(t *testing.T, text string, mode Mode, timeout time.Duration) (applied Mode, finish Event, window []Event) {
	t.Helper()
	applied, _, finish, window, end := r.sendTurnAt(t, r.agentID, text, mode, r.cursor, timeout)
	r.cursor = end
	return applied, finish, window
}

// ---------------------------------------------------------------------------
// Stage: start_ready
// ---------------------------------------------------------------------------

func (r *conformanceRun) stageStartReady(t *testing.T) {
	t.Helper()
	spec := conformanceSpecFor(r.row.Runtime, r.agentID, r.marker, r.mcpURL)
	if err := r.m.Spawn(r.ctx, spec); err != nil {
		t.Fatalf("Spawn(%s): %v", r.row.Runtime, err)
	}
	_, next := r.wait(t, r.agentID, 0, 15*time.Second, "ready event", func(ev Event) bool { return ev.Type == EventReady })
	r.cursor = next
	if got := r.m.SessionID(r.agentID); got == "" {
		t.Fatalf("SessionID(%s) is empty after ready", r.agentID)
	} else {
		r.session = got
	}
	if st, err := r.m.State(r.agentID); err != nil || st != StateIdle {
		t.Fatalf("State after ready = %q, %v; want idle", st, err)
	}
	pid := conformanceReadPID(r.agentDir, r.row.Runtime)
	if pid <= 0 || !processAlive(pid) {
		t.Fatalf("vendor process not recorded/alive after ready: pid=%d file=%s", pid, conformancePIDFileName(r.row.Runtime))
	}
	r.pid = pid
	t.Logf("ready runtime=%s session=%q pid=%d runtimeVersion=%q provenance=%s",
		r.row.Runtime, r.session, pid, r.m.RuntimeVersion(r.agentID), r.row.Provenance)
	r.passed(t, "start_ready", r.row.Provenance)
}

// ---------------------------------------------------------------------------
// Stage: prompt injection, MCP mount and credential isolation
// ---------------------------------------------------------------------------

func conformanceReadFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

func conformanceRequireFileMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Errorf("stat %s: %v", path, err)
		return
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("mode of %s = %o, want %o", path, got, want)
	}
}

// conformanceScanSecrets walks dir and returns every file containing one of
// the secret literals.
func conformanceScanSecrets(t *testing.T, dir string, secrets []string) []string {
	t.Helper()
	var leaks []string
	_ = filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() {
			return nil
		}
		if info.Size() > 16<<20 {
			return nil
		}
		data, rerr := os.ReadFile(path)
		if rerr != nil {
			return nil
		}
		for _, secret := range secrets {
			if secret != "" && strings.Contains(string(data), secret) {
				leaks = append(leaks, path)
				break
			}
		}
		return nil
	})
	return leaks
}

func (r *conformanceRun) stagePromptMCPCredentials(t *testing.T) {
	t.Helper()
	rt := r.row.Runtime

	// Some fixtures write their evidence file when the vendor process starts,
	// which can trail the adapter's ready frame. Wait for the evidence instead
	// of sleeping.
	switch rt {
	case "claude":
		eventuallyFile(t, r.ev.argsFile)
		eventuallyFile(t, r.ev.envFile)
	case "codex":
		eventuallyFile(t, r.ev.paramsFile)
		eventuallyFile(t, r.ev.envFile)
	case "pi":
		eventuallyFile(t, r.ev.argsFile)
		eventuallyFile(t, r.ev.envFile)
	case "opencode":
		eventually(t, 5*time.Second, func() bool {
			data, err := os.ReadFile(r.ev.recordFile)
			return err == nil && strings.Contains(string(data), "server_start")
		})
	case "dsh":
		eventuallyFile(t, r.ev.envFile)
	}

	// --- prompt artifact (Manager-owned; same shape for every runtime) ---
	promptPath := filepath.Join(r.agentDir, "prompt", "system.md")
	if !strings.Contains(conformanceReadFile(t, promptPath), r.marker) {
		t.Errorf("prompt/system.md does not contain the injected SystemPrompt marker")
	}
	conformanceRequireFileMode(t, promptPath, 0o600)
	conformanceRequireFileMode(t, filepath.Join(r.agentDir, "prompt"), 0o700)
	conformanceRequireFileMode(t, r.agentDir, 0o700)
	var meta PromptMeta
	readJSONFile(t, filepath.Join(r.agentDir, "prompt", "meta.json"), &meta)
	if !meta.Injected || meta.Runtime != rt || meta.Bytes != len(r.marker) {
		t.Errorf("prompt/meta.json = %+v, want injected runtime=%s bytes=%d", meta, rt, len(r.marker))
	}

	// --- runtime-specific prompt + MCP evidence ---
	switch rt {
	case "claude":
		args := conformanceReadArgs(t, r.ev.argsFile)
		if got, ok := conformanceArgValue(args, "--append-system-prompt"); !ok || !strings.Contains(got, r.marker) {
			t.Errorf("claude argv missing --append-system-prompt marker (args=%v)", args)
		}
		mcpPath := filepath.Join(r.agentDir, "mcp.json")
		if got, ok := conformanceArgValue(args, "--mcp-config"); !ok || got != mcpPath {
			t.Errorf("claude argv --mcp-config = %q/%v, want %s", got, ok, mcpPath)
		}
		conformanceRequireFileMode(t, mcpPath, 0o600)
		var doc struct {
			MCPServers map[string]struct {
				Type    string            `json:"type"`
				URL     string            `json:"url"`
				Headers map[string]string `json:"headers"`
			} `json:"mcpServers"`
		}
		readJSONFile(t, mcpPath, &doc)
		srv, ok := doc.MCPServers["platform"]
		if !ok || srv.Type != "http" || srv.URL != r.mcpURL || srv.Headers["Authorization"] != "Bearer ${AG_AGENT_TOKEN}" {
			t.Errorf("claude mcp.json platform entry = %+v (want url=%s, Bearer ${AG_AGENT_TOKEN})", srv, r.mcpURL)
		}

	case "codex":
		params := conformanceCodexParams(t, r.ev.paramsFile)
		starts := params["thread/start"]
		if len(starts) == 0 {
			t.Errorf("codex fake recorded no thread/start params (%v)", params)
		}
		foundPrompt, foundCWD := false, false
		for _, p := range starts {
			if dev, _ := p["developerInstructions"].(string); strings.Contains(dev, r.marker) {
				foundPrompt = true
			}
			if cwd, _ := p["cwd"].(string); cwd == filepath.Join(r.agentDir, "work") {
				foundCWD = true
			}
		}
		if !foundPrompt {
			t.Errorf("codex thread/start developerInstructions missing prompt marker")
		}
		if !foundCWD {
			t.Errorf("codex thread/start cwd does not point at the per-agent work dir")
		}
		cfgPath := filepath.Join(r.agentDir, "codex-home", "config.toml")
		conformanceRequireFileMode(t, cfgPath, 0o600)
		cfg := conformanceReadFile(t, cfgPath)
		if !strings.Contains(cfg, fmt.Sprintf("url = %q", r.mcpURL)) || !strings.Contains(cfg, `bearer_token_env_var = "AG_AGENT_TOKEN"`) {
			t.Errorf("codex config.toml missing managed platform MCP mount (url=%s)", r.mcpURL)
		}

	case "pi":
		args := conformanceReadArgs(t, r.ev.argsFile)
		if got, ok := conformanceArgValue(args, "--append-system-prompt"); !ok || !strings.Contains(got, r.marker) {
			t.Errorf("pi argv missing --append-system-prompt marker (args=%v)", args)
		}
		mcpPath := filepath.Join(r.agentDir, "pi-agent", "mcp.json")
		conformanceRequireFileMode(t, mcpPath, 0o600)
		var doc struct {
			MCPServers map[string]struct {
				Type     string `json:"type"`
				URL      string `json:"url"`
				TokenEnv string `json:"bearerTokenEnvVar"`
			} `json:"mcpServers"`
		}
		readJSONFile(t, mcpPath, &doc)
		srv, ok := doc.MCPServers["platform"]
		if !ok || srv.Type != "http" || srv.URL != r.mcpURL || srv.TokenEnv != "AG_AGENT_TOKEN" {
			t.Errorf("pi mcp.json platform entry = %+v (want url=%s, bearerTokenEnvVar=AG_AGENT_TOKEN)", srv, r.mcpURL)
		}

	case "opencode":
		instrPath := filepath.Join(r.agentDir, "opencode", "instructions.md")
		if !strings.Contains(conformanceReadFile(t, instrPath), r.marker) {
			t.Errorf("opencode instructions.md missing prompt marker")
		}
		conformanceRequireFileMode(t, instrPath, 0o600)
		cfgPath := filepath.Join(r.agentDir, "opencode", "opencode.json")
		conformanceRequireFileMode(t, cfgPath, 0o600)
		var doc struct {
			Model        string   `json:"model"`
			Instructions []string `json:"instructions"`
			MCP          struct {
				Servers map[string]struct {
					Type    string            `json:"type"`
					URL     string            `json:"url"`
					Headers map[string]string `json:"headers"`
				} `json:"servers"`
			} `json:"mcp"`
		}
		readJSONFile(t, cfgPath, &doc)
		if doc.Model != "opencode-go/test-model" {
			t.Errorf("opencode model = %q, want opencode-go/test-model", doc.Model)
		}
		if len(doc.Instructions) != 1 || doc.Instructions[0] != instrPath {
			t.Errorf("opencode instructions = %v, want [%s]", doc.Instructions, instrPath)
		}
		srv, ok := doc.MCP.Servers["platform"]
		if !ok || srv.Type != "remote" || srv.URL != r.mcpURL || srv.Headers["Authorization"] != "Bearer {env:AG_AGENT_TOKEN}" {
			t.Errorf("opencode MCP platform config = %+v (want url=%s, Bearer {env:AG_AGENT_TOKEN})", srv, r.mcpURL)
		}

	case "dsh":
		agentsMD := filepath.Join(r.agentDir, "dsh-home", "AGENTS.md")
		if !strings.Contains(conformanceReadFile(t, agentsMD), r.marker) {
			t.Errorf("dsh AGENTS.md missing prompt marker")
		}
		conformanceRequireFileMode(t, agentsMD, 0o600)
		patchPath := filepath.Join(r.agentDir, "dsh-home", "profiles", "ag", "cordis.patch.yml")
		conformanceRequireFileMode(t, patchPath, 0o600)
		patch := conformanceReadFile(t, patchPath)
		if !strings.Contains(patch, fmt.Sprintf("url: %q", r.mcpURL)) || !strings.Contains(patch, "process.env.AG_AGENT_TOKEN") {
			t.Errorf("dsh cordis.patch.yml missing platform MCP mount or env-referenced token")
		}
	}

	// --- credential isolation ---
	// The manager-owned adapter-config (in-process drivers) records where the
	// credential is (tokenEnv), never its value.
	cfgPath := filepath.Join(r.agentDir, "adapter-config.json")
	if rt != "dsh" {
		raw := conformanceReadFile(t, cfgPath)
		var cfg adapterproto.Config
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			t.Errorf("decode adapter-config.json: %v", err)
		}
		if cfg.MCP.URL != r.mcpURL || cfg.MCP.TokenEnv != "AG_AGENT_TOKEN" || cfg.TokenEnv != "AG_AGENT_TOKEN" {
			t.Errorf("adapter-config MCP/token env = %+v/%q, want url=%s tokenEnv=AG_AGENT_TOKEN", cfg.MCP, cfg.TokenEnv, r.mcpURL)
		}
		if cfg.PermissionMode != "workspace-write" {
			t.Errorf("adapter-config permissionMode = %q, want explicit workspace-write from conformance spec", cfg.PermissionMode)
		}
		if cfg.Cwd != filepath.Join(r.agentDir, "work") {
			t.Errorf("adapter-config cwd = %q, want per-agent work dir", cfg.Cwd)
		}
		if cfg.Env["AG_AGENT_TOKEN"] != "" || strings.Contains(raw, r.token) || strings.Contains(raw, r.providerKey) {
			t.Errorf("adapter-config.json leaked credential material or serialized Env")
		}
	}

	// The child process must actually receive credentials through its environment
	// (never through a file), and the agent token env must point at the token.
	switch rt {
	case "claude", "codex", "pi":
		env := conformanceReadEnvDump(t, r.ev.envFile)
		if env["AG_AGENT_TOKEN"] != r.token {
			t.Errorf("%s child env AG_AGENT_TOKEN = %q, want the per-agent token", rt, env["AG_AGENT_TOKEN"])
		}
		if env["CONFORMANCE_PROVIDER_KEY"] != r.providerKey {
			t.Errorf("%s child env CONFORMANCE_PROVIDER_KEY was not delivered", rt)
		}
		if env["AG_AGENT_DIR"] != r.agentDir {
			t.Errorf("%s child env AG_AGENT_DIR = %q, want %s", rt, env["AG_AGENT_DIR"], r.agentDir)
		}
	case "opencode":
		env := conformanceOpenCodeServerEnv(t, r.ev.recordFile)
		if env["AG_AGENT_TOKEN"] != r.token {
			t.Errorf("opencode child env AG_AGENT_TOKEN = %q, want the per-agent token", env["AG_AGENT_TOKEN"])
		}
		if env["AG_AGENT_DIR"] != r.agentDir {
			t.Errorf("opencode child env AG_AGENT_DIR = %q, want %s", env["AG_AGENT_DIR"], r.agentDir)
		}
		if !strings.HasPrefix(env["XDG_DATA_HOME"], r.agentDir) {
			t.Errorf("opencode XDG_DATA_HOME = %q, want an isolated home under %s", env["XDG_DATA_HOME"], r.agentDir)
		}
	case "dsh":
		env := conformanceReadEnvDump(t, r.ev.envFile)
		if env["AG_AGENT_TOKEN"] != r.token {
			t.Errorf("dsh child env AG_AGENT_TOKEN = %q, want the per-agent token", env["AG_AGENT_TOKEN"])
		}
		if env["CONFORMANCE_PROVIDER_KEY"] != r.providerKey {
			t.Errorf("dsh child env CONFORMANCE_PROVIDER_KEY was not delivered")
		}
		if env["AG_PROMPT_DIR"] != filepath.Join(r.agentDir, "prompt") {
			t.Errorf("dsh AG_PROMPT_DIR = %q, want the per-agent prompt dir", env["AG_PROMPT_DIR"])
		}
		if env["DSH_PERMISSION_MODE"] != "workspace-write" {
			t.Errorf("dsh DSH_PERMISSION_MODE = %q, want workspace-write", env["DSH_PERMISSION_MODE"])
		}
	}

	// No credential literal may land on disk anywhere under the manager data dir.
	leaks := conformanceScanSecrets(t, r.m.deps.DataDir, []string{r.token, r.providerKey})
	if len(leaks) > 0 {
		t.Errorf("credential literals leaked into data-dir files: %v", leaks)
	}
	t.Logf("evidence: %s", r.row.Evidence)
	t.Logf("mcp probe requests after spawn: %v", r.probe.snapshot())
	r.passed(t, "prompt_mcp_credential_isolation", r.row.Provenance)
}

// ---------------------------------------------------------------------------
// Stage: two consecutive turns (same process, same session)
// ---------------------------------------------------------------------------

func (r *conformanceRun) stageTwoConsecutiveTurns(t *testing.T) {
	t.Helper()
	writeConformanceHold(t, r.ev.holdFile, 0)

	applied1, finish1, window1 := r.sendTurn(t, "conformance consecutive turn 1", ModeFollowup, 15*time.Second)
	_ = window1
	if applied1 != ModeFollowup {
		t.Errorf("turn 1 applied mode = %q, want followup", applied1)
	}
	if !conformanceNormalFinish(finish1.Status) {
		t.Errorf("turn 1 finish status = %q, want a normal completion", finish1.Status)
	}
	pid1 := conformanceReadPID(r.agentDir, r.row.Runtime)
	if pid1 <= 0 {
		t.Fatalf("no vendor pid after turn 1")
	}
	if got := r.m.SessionID(r.agentID); got != r.session {
		t.Errorf("session changed after turn 1: %q -> %q", r.session, got)
	}

	applied2, finish2, window2 := r.sendTurn(t, "conformance consecutive turn 2", ModeFollowup, 15*time.Second)
	_ = window2
	if applied2 != ModeFollowup {
		t.Errorf("turn 2 applied mode = %q, want followup", applied2)
	}
	if !conformanceNormalFinish(finish2.Status) {
		t.Errorf("turn 2 finish status = %q, want a normal completion", finish2.Status)
	}
	pid2 := conformanceReadPID(r.agentDir, r.row.Runtime)
	if err := validateProcessReuse(pid1, pid2); err != nil {
		t.Errorf("two consecutive turns must reuse one vendor process: %v", err)
	}
	if pid2 != r.pid {
		t.Errorf("vendor pid after two turns = %d, want the ready pid %d", pid2, r.pid)
	}
	if got := r.m.SessionID(r.agentID); got != r.session {
		t.Errorf("session changed after turn 2: %q -> %q", r.session, got)
	}
	if st, err := r.m.State(r.agentID); err != nil || st != StateIdle {
		t.Errorf("state after two turns = %q, %v; want idle", st, err)
	}
	t.Logf("two consecutive turns: same session=%q, same vendor pid=%d, applied=%q/%q", r.session, pid2, applied1, applied2)
	r.passed(t, "two_consecutive_turns", r.row.Provenance)
}

// ---------------------------------------------------------------------------
// Stage: followup
// ---------------------------------------------------------------------------

func (r *conformanceRun) stageFollowup(t *testing.T) {
	t.Helper()
	applied, finish, _ := r.sendTurn(t, "conformance followup turn", ModeFollowup, 15*time.Second)
	if applied != ModeFollowup {
		t.Errorf("followup applied mode = %q, want followup", applied)
	}
	if !conformanceNormalFinish(finish.Status) {
		t.Errorf("followup finish status = %q, want a normal completion", finish.Status)
	}
	if got := r.m.SessionID(r.agentID); got != r.session {
		t.Errorf("session changed after followup: %q -> %q", r.session, got)
	}
	if st, err := r.m.State(r.agentID); err != nil || st != StateIdle {
		t.Errorf("state after followup = %q, %v; want idle", st, err)
	}
	r.passed(t, "followup", r.row.Provenance)
}

// ---------------------------------------------------------------------------
// Stage: steer (native) — no silent downgrade to a new turn
// ---------------------------------------------------------------------------

func (r *conformanceRun) stageSteer(t *testing.T) {
	t.Helper()
	writeConformanceHold(t, r.ev.holdFile, conformanceSteerHoldMs)
	from := r.cursor

	baseApplied, err := r.m.Send(r.ctx, r.agentID, "conformance steer base", ModeFollowup)
	if err != nil || baseApplied != ModeFollowup {
		t.Fatalf("steer base Send = %q, %v; want followup", baseApplied, err)
	}
	_, afterStart := r.wait(t, r.agentID, from, 15*time.Second, "steer base turn.started", isTurnStartedEvent)

	applied, err := r.m.Send(r.ctx, r.agentID, "conformance steer target", ModeSteer)
	if err != nil {
		t.Fatalf("steer Send: %v", err)
	}
	finish, end := r.wait(t, r.agentID, afterStart, 15*time.Second, "steered turn.finished", isTurnFinishedEvent)

	window := r.sink.all()[from:end]
	if err := validateTurnSequence(conformanceTurnEvents(window)); err != nil {
		t.Errorf("turn event ordering across steer: %v; window: %s", err, describeEvents(window))
	}
	startsBefore := conformanceCountEvents(r.sink.all()[from:afterStart], EventTurnStarted)
	startsAfter := conformanceCountEvents(window, EventTurnStarted)
	if err := validateSteerOutcome(r.row.Steer, ModeSteer, applied, startsBefore, startsAfter); err != nil {
		t.Errorf("steer contract for %s: %v", r.row.Runtime, err)
	}
	if got := conformanceCountEvents(window, EventTurnFinished); got != 1 {
		t.Errorf("steer window has %d turn.finished, want 1 (steer must join the active turn)", got)
	}
	if !conformanceNormalFinish(finish.Status) {
		t.Errorf("steered turn finish status = %q, want a normal completion", finish.Status)
	}
	r.cursor = end
	writeConformanceHold(t, r.ev.holdFile, 0)
	t.Logf("steer requested=steer applied=%q; turn.started count before/after steer=%d/%d", applied, startsBefore, startsAfter)
	r.passed(t, "steer_or_explicit_degrade", r.row.Provenance)
}

// ---------------------------------------------------------------------------
// Stage: cancel then send again
// ---------------------------------------------------------------------------

func (r *conformanceRun) stageCancelThenSend(t *testing.T) {
	t.Helper()
	writeConformanceHold(t, r.ev.holdFile, conformanceCancelHoldMs)
	from := r.cursor

	applied, err := r.m.Send(r.ctx, r.agentID, "conformance cancel base", ModeFollowup)
	if err != nil || applied != ModeFollowup {
		t.Fatalf("cancel base Send = %q, %v; want followup", applied, err)
	}
	_, afterStart := r.wait(t, r.agentID, from, 15*time.Second, "cancel base turn.started", isTurnStartedEvent)
	if err := r.m.Cancel(r.ctx, r.agentID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	finish, end := r.wait(t, r.agentID, afterStart, 15*time.Second, "cancelled turn.finished", isTurnFinishedEvent)
	window := r.sink.all()[from:end]
	if err := validateTurnSequence(conformanceTurnEvents(window)); err != nil {
		t.Errorf("turn event ordering across cancel: %v; window: %s", err, describeEvents(window))
	}
	if got := conformanceCountEvents(window, EventTurnStarted); got != 1 {
		t.Errorf("cancel window turn.started = %d, want 1", got)
	}
	if got := conformanceCountEvents(window, EventTurnFinished); got != 1 {
		t.Errorf("cancel window turn.finished = %d, want 1", got)
	}
	if !conformanceCancelFinish(finish.Status) {
		t.Errorf("cancelled turn finish status = %q, want cancelled/interrupted/aborted", finish.Status)
	}
	r.cursor = end

	writeConformanceHold(t, r.ev.holdFile, 0)
	applied2, finish2, _ := r.sendTurn(t, "conformance after cancel", ModeFollowup, 15*time.Second)
	if applied2 != ModeFollowup {
		t.Errorf("send after cancel applied mode = %q, want followup", applied2)
	}
	if !conformanceNormalFinish(finish2.Status) {
		t.Errorf("turn after cancel finish status = %q, want a normal completion", finish2.Status)
	}
	if got := r.m.SessionID(r.agentID); got != r.session {
		t.Errorf("session changed across cancel: %q -> %q", r.session, got)
	}
	if st, err := r.m.State(r.agentID); err != nil || st != StateIdle {
		t.Errorf("state after cancel+send = %q, %v; want idle", st, err)
	}
	all := r.sink.all()
	if err := validateTurnSequence(conformanceTurnEvents(all[from:r.cursor])); err != nil {
		t.Errorf("combined cancel + send turn ordering: %v", err)
	}
	t.Logf("cancel finish status=%q; send-after-cancel applied=%q session=%q", finish.Status, applied2, r.session)
	r.passed(t, "cancel_then_send", r.row.Provenance)
}

// ---------------------------------------------------------------------------
// Stage: timeout and recovery
// ---------------------------------------------------------------------------

func (r *conformanceRun) stageTimeoutAndRecovery(t *testing.T) {
	t.Helper()
	rt := r.row.Runtime

	// A separate short-timeout agent: TurnTimeoutMs is fixed when the agent is
	// spawned, so the normal-lifecycle agent keeps its default (claude/codex/pi
	// have no turn timeout unless explicitly configured; OpenCode keeps its 10m
	// idle budget). This stage explicitly opts in to a short timeout.
	writeConformanceHold(t, r.ev.holdFile, conformanceTimeoutHoldMs)
	if rt == "dsh" {
		// The Manager has no DSH turn timer; let the fake DSH Host report a
		// timeout notification (protocol fixture) on the first turn.
		t.Setenv("FAKE_DSH_TIMEOUT_FIRST", "1")
	}
	timeoutSpec := conformanceSpecFor(rt, r.timeoutAgentID, r.marker+"-TIMEOUT", r.mcpURL)
	timeoutSpec.TurnTimeoutMs = conformanceTurnTimeoutMs
	if err := r.m.Spawn(r.ctx, timeoutSpec); err != nil {
		t.Fatalf("Spawn timeout agent: %v", err)
	}
	r.wait(t, r.timeoutAgentID, 0, 15*time.Second, "timeout agent ready", func(ev Event) bool { return ev.Type == EventReady })
	r.timeoutSession = r.m.SessionID(r.timeoutAgentID)
	if r.timeoutSession == "" {
		t.Fatalf("timeout agent reported no session id")
	}
	r.timeoutPID = conformanceReadPID(r.timeoutAgentDir, rt)
	if r.timeoutPID <= 0 || !processAlive(r.timeoutPID) {
		t.Fatalf("timeout agent vendor process not recorded/alive: pid=%d", r.timeoutPID)
	}

	from := len(r.sink.all())
	applied, err := r.m.Send(r.ctx, r.timeoutAgentID, "conformance timeout turn", ModeFollowup)
	if err != nil || applied != ModeFollowup {
		t.Fatalf("timeout turn Send = %q, %v; want followup", applied, err)
	}
	_, afterStart := r.wait(t, r.timeoutAgentID, from, 15*time.Second, "timeout turn.started", isTurnStartedEvent)
	finish, end := r.wait(t, r.timeoutAgentID, afterStart, 15*time.Second, "timeout turn.finished", isTurnFinishedEvent)
	window := r.sink.all()[from:end]
	if err := validateTurnSequence(conformanceTurnEvents(window)); err != nil {
		t.Errorf("turn event ordering across timeout: %v; window: %s", err, describeEvents(window))
	}
	timeoutEvents, timeoutErrors := 0, 0
	for _, ev := range window {
		if ev.Type != EventStatus || !strings.Contains(ev.Error, "TURN_TIMEOUT") {
			continue
		}
		timeoutEvents++
		// C 方案（req_20261220T034101_2ece041d）：可重试的回合超时在 supervisor
		// 源头归类为可恢复的 stalled，只有连续超阈值或不可重试时才升级为 error。
		switch ev.Status {
		case "error":
			timeoutErrors++
		case "stalled":
		default:
			t.Errorf("TURN_TIMEOUT status = %q, want error or stalled", ev.Status)
		}
	}
	if timeoutEvents == 0 {
		t.Errorf("timeout turn produced no TURN_TIMEOUT event; window: %s", describeEvents(window))
	}
	if !conformanceTimeoutFinish(finish.Status) {
		t.Errorf("timeout turn finish status = %q, want timeout or interrupted", finish.Status)
	}
	if timeoutErrors > 1 {
		// matrix.json knownGaps: codex schedules timerTurnLimit twice and emits
		// the TURN_TIMEOUT error event twice; terminal turn.finished is single.
		t.Logf("known deviation: %s emitted %d TURN_TIMEOUT error events on one timed-out turn (see matrix.json knownGaps)", rt, timeoutErrors)
	}

	// Recovery: release the hold and send again on the same agent.
	writeConformanceHold(t, r.ev.holdFile, 0)
	applied2, _, finish2, window2, end2 := r.sendTurnAt(t, r.timeoutAgentID, "conformance after timeout", ModeFollowup, end, 15*time.Second)
	if applied2 != ModeFollowup {
		t.Errorf("send after timeout applied mode = %q, want followup", applied2)
	}
	if !conformanceNormalFinish(finish2.Status) {
		t.Errorf("recovery turn finish status = %q, want a normal completion; window: %s", finish2.Status, describeEvents(window2))
	}
	if got := r.m.SessionID(r.timeoutAgentID); got != r.timeoutSession {
		t.Errorf("session changed across timeout: %q -> %q", r.timeoutSession, got)
	}
	if st, err := r.m.State(r.timeoutAgentID); err != nil || st != StateIdle {
		t.Errorf("state after timeout recovery = %q, %v; want idle", st, err)
	}
	if err := validateTurnSequence(conformanceTurnEvents(r.sink.all()[from:end2])); err != nil {
		t.Errorf("combined timeout + recovery turn ordering: %v", err)
	}
	t.Logf("timeout: turn.finished status=%q TURN_TIMEOUT events=%d errors=%d timeout=%dms; recovery applied=%q session=%q",
		finish.Status, timeoutEvents, timeoutErrors, conformanceTurnTimeoutMs, applied2, r.timeoutSession)
	t.Logf("timeout evidence: %s", r.row.TimeoutEvidence)
	r.passed(t, "timeout_and_recovery", r.row.Provenance)
}

// ---------------------------------------------------------------------------
// Stage: stop cleanup
// ---------------------------------------------------------------------------

func (r *conformanceRun) stageStopCleanup(t *testing.T) {
	t.Helper()
	rt := r.row.Runtime

	// Final whole-stream validation: each agent's turn events must alternate
	// started/finished across every stage (single-agent single-turn invariant).
	for _, id := range []string{r.agentID, r.timeoutAgentID} {
		var events []Event
		for _, ev := range r.sink.all() {
			if ev.AgentID == id {
				events = append(events, ev)
			}
		}
		if err := validateTurnSequence(conformanceTurnEvents(events)); err != nil {
			t.Errorf("agent %s turn stream: %v", id, err)
		}
	}
	if leaks := conformanceScanSecrets(t, r.m.deps.DataDir, []string{r.token, r.timeoutToken, r.providerKey}); len(leaks) > 0 {
		t.Errorf("credential literals leaked into data-dir files after all stages: %v", leaks)
	}

	agents := []struct {
		id  string
		dir string
		pid int
	}{
		{r.agentID, r.agentDir, r.pid},
		{r.timeoutAgentID, r.timeoutAgentDir, r.timeoutPID},
	}
	for _, a := range agents {
		if err := r.m.Stop(r.ctx, a.id); err != nil {
			t.Errorf("Stop(%s): %v", a.id, err)
		}
	}
	for _, a := range agents {
		eventually(t, 5*time.Second, func() bool {
			st, err := r.m.State(a.id)
			return err == nil && st == StateStopped
		})
		pidFile := filepath.Join(a.dir, conformancePIDFileName(rt))
		eventually(t, 5*time.Second, func() bool {
			_, err := os.Stat(pidFile)
			return os.IsNotExist(err)
		})
		eventually(t, 5*time.Second, func() bool { return !processAlive(a.pid) })
	}
	// Stop is idempotent on already-stopped agents.
	if err := r.m.Stop(r.ctx, r.agentID); err != nil {
		t.Errorf("second Stop(%s): %v", r.agentID, err)
	}
	if err := r.m.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if sock := r.m.SocketPath(); sock != "" {
		if _, err := os.Stat(sock); !os.IsNotExist(err) {
			t.Errorf("hub socket still present after Manager.Close: %s (%v)", sock, err)
		}
	}
	t.Logf("stop cleanup: both agents stopped, pid files removed, processes dead, socket removed")
	r.passed(t, "stop_cleanup", r.row.Provenance)
}
