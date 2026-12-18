package runtime

// Shared support for the R1 Manager-visible runtime conformance suite:
// evidence manifest types/validation, contract validators (turn ordering,
// second-turn process reuse, steer outcome) and small evidence readers for the
// fake CLI / fake DSH fixtures.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const conformanceMatrixSchema = "runtime-conformance/v1"

// conformanceStageOrder is the shared contract sequence from
// docs/engineering/improvement-plan.md R1. The manifest must list exactly these
// stages in this order.
var conformanceStageOrder = []string{
	"start_ready",
	"prompt_mcp_credential_isolation",
	"two_consecutive_turns",
	"followup",
	"steer_or_explicit_degrade",
	"cancel_then_send",
	"timeout_and_recovery",
	"stop_cleanup",
}

const (
	conformanceSteerNative   = "native"
	conformanceSteerDegraded = "explicit_degraded"
)

// conformanceMatrix is internal/runtime/testdata/conformance/matrix.json.
type conformanceMatrix struct {
	Schema               string                 `json:"schema"`
	Description          string                 `json:"description"`
	ProvenanceVocabulary map[string]string      `json:"provenanceVocabulary"`
	Stages               []string               `json:"stages"`
	Runtimes             []conformanceMatrixRow `json:"runtimes"`
	KnownGaps            []string               `json:"knownGaps"`
}

// conformanceMatrixRow is one runtime × contract evidence row.
type conformanceMatrixRow struct {
	Runtime         string `json:"runtime"`
	Fixture         string `json:"fixture"`
	Provenance      string `json:"provenance"`
	Evidence        string `json:"evidence"`
	TimeoutEvidence string `json:"timeoutEvidence"`
	Steer           string `json:"steer"`
}

func loadConformanceMatrix(t *testing.T) *conformanceMatrix {
	t.Helper()
	path := filepath.Join("testdata", "conformance", "matrix.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read conformance matrix %s: %v", path, err)
	}
	var m conformanceMatrix
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("decode conformance matrix %s: %v", path, err)
	}
	return &m
}

// validateConformanceMatrix is the structural gate for the matrix: it must
// cover every production runtime exactly once, never include fake, carry
// evidence provenance for every row and list the shared stage sequence.
func validateConformanceMatrix(m *conformanceMatrix, production []string) error {
	if m == nil {
		return fmt.Errorf("conformance matrix is nil")
	}
	var problems []string
	add := func(format string, args ...any) {
		problems = append(problems, fmt.Sprintf(format, args...))
	}

	if m.Schema != conformanceMatrixSchema {
		add("schema = %q, want %q", m.Schema, conformanceMatrixSchema)
	}
	if got, want := strings.Join(m.Stages, ","), strings.Join(conformanceStageOrder, ","); got != want {
		add("stages = %v, want %v", m.Stages, conformanceStageOrder)
	}

	productionSet := make(map[string]bool, len(production))
	for _, rt := range production {
		if rt == "" || rt != strings.TrimSpace(rt) {
			add("production capability list has an empty or padded runtime id %q", rt)
		}
		if rt == "fake" {
			add("production capability list must exclude fake")
		}
		if productionSet[rt] {
			add("production capability list repeats runtime %q", rt)
		}
		productionSet[rt] = true
	}
	if len(production) == 0 {
		add("production capability list is empty")
	}

	seen := make(map[string]bool, len(m.Runtimes))
	for i, row := range m.Runtimes {
		where := fmt.Sprintf("runtimes[%d]", i)
		if row.Runtime == "" {
			add("%s has no runtime id", where)
			continue
		}
		where = fmt.Sprintf("runtimes[%d](%s)", i, row.Runtime)
		if row.Runtime == "fake" {
			add("%s: the conformance matrix is production-only and must exclude fake", where)
		}
		if seen[row.Runtime] {
			add("%s: duplicate runtime row", where)
		}
		seen[row.Runtime] = true
		if !productionSet[row.Runtime] {
			add("%s: runtime is not in the production capability list", where)
		}
		if strings.TrimSpace(row.Fixture) == "" {
			add("%s: fixture path is required", where)
		} else if !strings.HasPrefix(filepath.ToSlash(row.Fixture), "internal/runtime/") {
			add("%s: fixture %q must live under internal/runtime/", where, row.Fixture)
		}
		if row.Provenance == "real_cli" {
			add("%s: real_cli provenance is forbidden in this simulated suite", where)
		}
		if _, ok := m.ProvenanceVocabulary[row.Provenance]; !ok || row.Provenance == "" {
			add("%s: provenance %q is not declared in provenanceVocabulary", where, row.Provenance)
		}
		if strings.TrimSpace(row.Evidence) == "" {
			add("%s: evidence provenance is required", where)
		}
		if strings.TrimSpace(row.TimeoutEvidence) == "" {
			add("%s: timeout evidence provenance is required", where)
		}
		if row.Steer != conformanceSteerNative && row.Steer != conformanceSteerDegraded {
			add("%s: steer expectation %q must be %q or %q", where, row.Steer, conformanceSteerNative, conformanceSteerDegraded)
		}
	}
	for rt := range productionSet {
		if !seen[rt] {
			add("production runtime %q has no conformance matrix row", rt)
		}
	}
	if len(m.KnownGaps) == 0 {
		add("knownGaps must record the concrete gaps observed by the suite")
	}
	if len(problems) > 0 {
		return fmt.Errorf("conformance matrix: %s", strings.Join(problems, "; "))
	}
	return nil
}

// ---------------------------------------------------------------------------
// Contract validators (also exercised by the negative controls).
// ---------------------------------------------------------------------------

// validateTurnSequence checks the single-agent single-turn invariant on one
// agent's normalized turn events: turn.started / turn.finished must alternate,
// starting with started, with no overlapping turns and no dangling start.
func validateTurnSequence(events []Event) error {
	active := false
	for i, ev := range events {
		switch ev.Type {
		case EventTurnStarted:
			if active {
				return fmt.Errorf("turn.started at index %d while a turn is already active", i)
			}
			active = true
		case EventTurnFinished:
			if !active {
				return fmt.Errorf("turn.finished at index %d without an active turn", i)
			}
			active = false
		}
	}
	if active {
		return fmt.Errorf("turn.started without a matching turn.finished")
	}
	return nil
}

// validateProcessReuse fails when two consecutive turns ran in different
// vendor processes (the simulated "second turn spawns a new process" case).
func validateProcessReuse(first, second int) error {
	if first <= 0 || second <= 0 {
		return fmt.Errorf("missing vendor process id for a consecutive turn (first=%d second=%d)", first, second)
	}
	if first != second {
		return fmt.Errorf("vendor process changed between consecutive turns: pid %d -> %d", first, second)
	}
	return nil
}

// validateSteerOutcome asserts the no-silent-downgrade contract for a steer
// request issued while a turn is active.
//
// For a "native" row the runtime must report applied=steer and must not start an
// extra turn. For an "explicit_degraded" row the applied mode must be reported
// back as followup (the caller can see applied != requested); reporting steer
// while behaving like a new followup turn is the silent-downgrade failure.
func validateSteerOutcome(expectation string, requested, applied Mode, startsBefore, startsAfter int) error {
	if requested != ModeSteer {
		return fmt.Errorf("steer expectation evaluated for non-steer request %q", requested)
	}
	if startsBefore < 0 || startsAfter < startsBefore {
		return fmt.Errorf("invalid turn.start counts before=%d after=%d", startsBefore, startsAfter)
	}
	extra := startsAfter - startsBefore
	switch expectation {
	case conformanceSteerNative:
		if applied != ModeSteer {
			return fmt.Errorf("native steer was not honored: requested %q, applied %q", requested, applied)
		}
		if extra != 0 {
			return fmt.Errorf("steer started %d extra turn(s) instead of joining the active turn (silent downgrade to followup)", extra)
		}
	case conformanceSteerDegraded:
		if applied == ModeSteer && extra != 0 {
			return fmt.Errorf("steer reported applied %q but started %d extra turn(s) (silent downgrade)", applied, extra)
		}
		if applied == ModeSteer {
			return fmt.Errorf("row declares explicit degradation but native steer was applied")
		}
		if applied != ModeFollowup {
			return fmt.Errorf("explicit degradation must report applied %q, got %q", ModeFollowup, applied)
		}
	default:
		return fmt.Errorf("unknown steer expectation %q", expectation)
	}
	return nil
}

func conformanceTurnEvents(events []Event) []Event {
	out := make([]Event, 0, len(events))
	for _, ev := range events {
		if ev.Type == EventTurnStarted || ev.Type == EventTurnFinished {
			out = append(out, ev)
		}
	}
	return out
}

func conformanceCountEvents(events []Event, typ EventType) int {
	n := 0
	for _, ev := range events {
		if ev.Type == typ {
			n++
		}
	}
	return n
}

// ---------------------------------------------------------------------------
// Evidence helpers (fake CLI / fake DSH fixtures).
// ---------------------------------------------------------------------------

type conformanceEvidence struct {
	holdFile   string
	argsFile   string // claude, pi: JSON argv dump
	paramsFile string // codex: JSONL recorded RPC params
	envFile    string // claude, codex, pi, dsh: allowlisted env dump
	recordFile string // opencode: JSONL fake server record
}

// setupConformanceEvidence points the fake harnesses at per-run evidence files
// in an isolated temp dir (never under the agent data dir, so credential leak
// scans stay meaningful). It also installs the per-turn hold file knob.
func setupConformanceEvidence(t *testing.T, rt string) *conformanceEvidence {
	t.Helper()
	dir := t.TempDir()
	ev := &conformanceEvidence{holdFile: filepath.Join(dir, "hold-ms")}
	set := func(name, value string) { t.Setenv(name, value) }
	switch rt {
	case "claude":
		ev.argsFile = filepath.Join(dir, "claude-args.json")
		ev.envFile = filepath.Join(dir, "claude-env.json")
		set("FAKE_CLAUDE_TURN_FILE", ev.holdFile)
		set("FAKE_CLAUDE_DUMP_ARGS", ev.argsFile)
		set("FAKE_CLAUDE_DUMP_ENV", ev.envFile)
	case "codex":
		ev.paramsFile = filepath.Join(dir, "codex-params.jsonl")
		ev.envFile = filepath.Join(dir, "codex-env.json")
		set("FAKE_CODEX_HOLD_FILE", ev.holdFile)
		set("FAKE_CODEX_RECORD_PARAMS", ev.paramsFile)
		set("FAKE_CODEX_DUMP_ENV", ev.envFile)
	case "pi":
		ev.argsFile = filepath.Join(dir, "pi-args.json")
		ev.envFile = filepath.Join(dir, "pi-env.json")
		set("FAKE_PI_HOLD_FILE", ev.holdFile)
		set("FAKE_PI_DUMP_ARGS", ev.argsFile)
		set("FAKE_PI_DUMP_ENV", ev.envFile)
	case "opencode":
		ev.recordFile = filepath.Join(dir, "opencode-record.jsonl")
		set("FAKE_OPENCODE_SLEEP_FILE", ev.holdFile)
		set("FAKE_OPENCODE_RECORD", ev.recordFile)
	case "dsh":
		ev.envFile = filepath.Join(dir, "dsh-env.json")
		set("FAKE_DSH_HOLD_FILE", ev.holdFile)
		set("FAKE_DSH_DUMP_ENV", ev.envFile)
	default:
		t.Fatalf("no conformance evidence setup for runtime %q", rt)
	}
	writeConformanceHold(t, ev.holdFile, 0)
	return ev
}

func writeConformanceHold(t *testing.T, path string, ms int) {
	t.Helper()
	if err := os.WriteFile(path, []byte(strconv.Itoa(ms)), 0o600); err != nil {
		t.Fatalf("write turn hold %s: %v", path, err)
	}
}

func conformancePIDFileName(rt string) string {
	if rt == "dsh" {
		return "host.pid"
	}
	return "agent.pid"
}

// conformanceReadPID reads the vendor process id recorded by the real driver
// (agent.pid) or by the DSH Host supervisor (host.pid).
func conformanceReadPID(agentDir, rt string) int {
	data, err := os.ReadFile(filepath.Join(agentDir, conformancePIDFileName(rt)))
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil {
		return 0
	}
	return n
}

func conformanceReadEnvDump(t *testing.T, path string) map[string]string {
	t.Helper()
	var out map[string]string
	readJSONFile(t, path, &out)
	return out
}

func conformanceReadArgs(t *testing.T, path string) []string {
	t.Helper()
	var args []string
	readJSONFile(t, path, &args)
	return args
}

// conformanceArgValue returns the value following flag in an argv dump.
func conformanceArgValue(args []string, flag string) (string, bool) {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag {
			return args[i+1], true
		}
	}
	return "", false
}

// conformanceReadJSONL reads a JSON-per-line fake record file.
func conformanceReadJSONL(t *testing.T, path string) []map[string]any {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer func() { _ = file.Close() }()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 8<<20)
	var out []map[string]any
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("decode %s line %q: %v", path, line, err)
		}
		out = append(out, rec)
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan %s: %v", path, err)
	}
	return out
}

// conformanceCodexParams returns the recorded codex RPC params by method.
func conformanceCodexParams(t *testing.T, path string) map[string][]map[string]any {
	t.Helper()
	out := make(map[string][]map[string]any)
	for _, rec := range conformanceReadJSONL(t, path) {
		method, _ := rec["method"].(string)
		params, _ := rec["params"].(map[string]any)
		if method == "" || params == nil {
			continue
		}
		out[method] = append(out[method], params)
	}
	return out
}

// conformanceOpenCodeServerEnv returns the child env snapshot recorded by
// fakeopencode's server_start record.
func conformanceOpenCodeServerEnv(t *testing.T, path string) map[string]string {
	t.Helper()
	recs := conformanceReadJSONL(t, path)
	for _, rec := range recs {
		if rec["type"] != "server_start" {
			continue
		}
		env := map[string]string{}
		raw, _ := rec["env"].(map[string]any)
		for key, value := range raw {
			if text, ok := value.(string); ok {
				env[key] = text
			}
		}
		return env
	}
	t.Fatalf("no server_start record in %s", path)
	return nil
}

// conformanceWaitEvent scans sink events for one runtime agent starting at
// from and returns the first match plus the index just past it.
func conformanceWaitEvent(t *testing.T, sink *eventSink, agentID string, from int, timeout time.Duration, what string, pred func(Event) bool) (Event, int) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		all := sink.all()
		for i := from; i < len(all); i++ {
			if all[i].AgentID == agentID && pred(all[i]) {
				return all[i], i + 1
			}
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("conformance: %s for agent %s not observed within %s (from event %d); events: %s",
				what, agentID, timeout, from, describeEvents(all[from:]))
		}
		time.Sleep(5 * time.Millisecond)
	}
}
