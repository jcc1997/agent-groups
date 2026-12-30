package runtime

// Fake runtime script playback (AG_FAKE_SCRIPT, E2E / development only).
//
// A script is a YAML map of agent name -> ordered segments. Each wake (one
// Manager.Send / delivery) plays the next segment for that agent: turn.started
// is emitted right away, the steps run in the background in order with the
// scripted waits, and turn.finished ends the turn. The script never inspects
// what was delivered and never branches: the only decisions are step order and
// script text.
//
// Position and saved values live in <node data dir>/fake-script-state.json
// (written atomically). The position advances when a segment STARTS, before
// its first step, so a restart in the middle of a segment never replays the
// tool calls that already happened: the next wake plays the following segment.
// One JSONL line per wake and step (and per failure) is appended to
// <node data dir>/fake-script.log.jsonl; tokens are redacted from both files.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const (
	fakeScriptEnvFlag  = "AG_E2E_FAKE_RUNTIME"
	fakeScriptEnvPath  = "AG_FAKE_SCRIPT"
	fakeScriptEnvSpeed = "AG_FAKE_SCRIPT_SPEED"

	fakeScriptStateFile = "fake-script-state.json"
	fakeScriptLogFile   = "fake-script.log.jsonl"

	fakeScriptMaxLogText  = 120
	fakeScriptToolTimeout = 30 * time.Second
	// fakeScriptMaxResultBytes caps a truncated MCP result loaded from the
	// node-local temp file the Hub points at.
	fakeScriptMaxResultBytes = 8 << 20

	// fakeScriptCoSRole is today's role code for the chief-of-staff
	// agent; the script key for it is fakeScriptChiefKey. Rename in one place
	// when the role is renamed to CoS.
	fakeScriptCoSRole  = "cos"
	fakeScriptChiefKey = "CoS"
)

// fakeScriptAgentKey is the single mapping from an agent identity to the
// script key: the chief-of-staff role is always spoken of as "CoS", everyone
// else uses their display name.
func fakeScriptAgentKey(role, displayName string) string {
	if strings.TrimSpace(role) == fakeScriptCoSRole {
		return fakeScriptChiefKey
	}
	return strings.TrimSpace(displayName)
}

var (
	fakeScriptToolNameRe = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	fakeScriptRefRe      = regexp.MustCompile(`\$([\p{L}\p{N}_-]+)((?:\.[\p{L}\p{N}_-]+)*)`)
	fakeScriptTokenRe    = regexp.MustCompile(`aga_[A-Za-z0-9_-]+`)
)

var fakeScriptReservedWords = map[string]bool{
	"if": true, "when": true, "unless": true, "else": true, "elif": true,
	"while": true, "until": true, "match": true, "switch": true, "case": true,
	"loop": true, "foreach": true, "repeat": true, "on": true, "expect": true,
	"condition": true, "branch": true, "then": true, "ignore_errors": true,
	"continue_on_error": true,
}

// ----- parsed script -----

type fakeScript struct {
	agents map[string][]fakeScriptSegment
}

type fakeScriptSegment struct {
	number int
	steps  []fakeScriptStep
}

const (
	fakeScriptRoomShortScalar = 1
	fakeScriptRoomShortList   = 2
)

type fakeScriptStep struct {
	number    int
	line      int
	tool      string
	wait      time.Duration
	roomShort int
	args      any
	save      string
}

func fakeScriptLineErr(path string, line int, format string, args ...any) error {
	return fmt.Errorf("%s:%d: %s", path, line, fmt.Sprintf(format, args...))
}

func loadFakeScript(path string) (*fakeScript, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read fake script %s: %w", path, err)
	}
	return parseFakeScript(path, raw)
}

func parseFakeScript(path string, raw []byte) (*fakeScript, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse fake script %s: %w", path, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil, fmt.Errorf("%s: empty fake script", path)
	}
	root := yamlDeref(doc.Content[0])
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return nil, fmt.Errorf("%s: empty fake script", path)
	}
	if root.Kind != yaml.MappingNode {
		return nil, fakeScriptLineErr(path, root.Line, "top level must be a map of agent name to segments")
	}
	out := &fakeScript{agents: map[string][]fakeScriptSegment{}}
	seen := map[string]int{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := yamlDeref(root.Content[i]), root.Content[i+1]
		if k.Kind != yaml.ScalarNode || (k.Tag != "!!str" && k.Tag != "") {
			return nil, fakeScriptLineErr(path, k.Line, "agent name must be a string")
		}
		name := strings.TrimSpace(k.Value)
		if name == "" {
			return nil, fakeScriptLineErr(path, k.Line, "agent name must not be empty")
		}
		if first, dup := seen[name]; dup {
			return nil, fakeScriptLineErr(path, k.Line, "duplicate agent %q (first at line %d)", name, first)
		}
		seen[name] = k.Line
		segs, err := parseFakeScriptSegments(path, name, v)
		if err != nil {
			return nil, err
		}
		out.agents[name] = segs
	}
	return out, nil
}

func parseFakeScriptSegments(path, agent string, n *yaml.Node) ([]fakeScriptSegment, error) {
	n = yamlDeref(n)
	if n.Kind == yaml.ScalarNode && n.Tag == "!!null" {
		return nil, nil
	}
	if n.Kind != yaml.SequenceNode {
		return nil, fakeScriptLineErr(path, n.Line, "agent %s: value must be a list of segments", agent)
	}
	segs := make([]fakeScriptSegment, 0, len(n.Content))
	for si, sn := range n.Content {
		sn = yamlDeref(sn)
		if sn.Kind != yaml.SequenceNode {
			return nil, fakeScriptLineErr(path, sn.Line, "agent %s 第 %d 段 must be a list of steps", agent, si+1)
		}
		if len(sn.Content) == 0 {
			return nil, fakeScriptLineErr(path, sn.Line, "agent %s 第 %d 段 has no steps", agent, si+1)
		}
		steps := make([]fakeScriptStep, 0, len(sn.Content))
		for sti, stn := range sn.Content {
			step, err := parseFakeScriptStep(path, agent, si+1, sti+1, stn)
			if err != nil {
				return nil, err
			}
			steps = append(steps, step)
		}
		segs = append(segs, fakeScriptSegment{number: si + 1, steps: steps})
	}
	return segs, nil
}

func parseFakeScriptStep(path, agent string, segNo, stepNo int, n *yaml.Node) (fakeScriptStep, error) {
	n = yamlDeref(n)
	if n.Kind != yaml.MappingNode {
		return fakeScriptStep{}, fakeScriptLineErr(path, n.Line, "agent %s 第 %d 段第 %d 步 must be a map", agent, segNo, stepNo)
	}
	step := fakeScriptStep{number: stepNo, line: n.Line}
	seen := map[string]bool{}
	var (
		primaryKey  string
		primaryNode *yaml.Node
		primaryLine int
		saveLine    int
		hasSave     bool
	)
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := yamlDeref(n.Content[i]), n.Content[i+1]
		if k.Kind != yaml.ScalarNode || (k.Tag != "!!str" && k.Tag != "") {
			return fakeScriptStep{}, fakeScriptLineErr(path, k.Line, "step key must be a string")
		}
		key := k.Value
		if seen[key] {
			return fakeScriptStep{}, fakeScriptLineErr(path, k.Line, "duplicate key %q in step", key)
		}
		seen[key] = true
		if key == "save" {
			vn := yamlDeref(v)
			if vn.Kind != yaml.ScalarNode || (vn.Tag != "!!str" && vn.Tag != "") {
				return fakeScriptStep{}, fakeScriptLineErr(path, vn.Line, "save must be a name string")
			}
			name := strings.TrimSpace(vn.Value)
			if name == "" {
				return fakeScriptStep{}, fakeScriptLineErr(path, vn.Line, "save name must not be empty")
			}
			step.save = name
			saveLine = k.Line
			hasSave = true
			continue
		}
		if fakeScriptReservedWords[key] {
			return fakeScriptStep{}, fakeScriptLineErr(path, k.Line, "unknown step key %q: scripts never branch or decide", key)
		}
		if primaryNode != nil {
			return fakeScriptStep{}, fakeScriptLineErr(path, k.Line, "step has more than one action key (%q and %q)", primaryKey, key)
		}
		primaryKey, primaryNode, primaryLine = key, v, k.Line
	}
	if primaryNode == nil {
		if hasSave {
			return fakeScriptStep{}, fakeScriptLineErr(path, saveLine, "save has no step to store a result")
		}
		return fakeScriptStep{}, fakeScriptLineErr(path, n.Line, "empty step")
	}
	switch primaryKey {
	case "wait":
		if hasSave {
			return fakeScriptStep{}, fakeScriptLineErr(path, saveLine, "wait cannot save a value")
		}
		vn := yamlDeref(primaryNode)
		if vn.Kind != yaml.ScalarNode || (vn.Tag != "!!str" && vn.Tag != "") {
			return fakeScriptStep{}, fakeScriptLineErr(path, vn.Line, "wait must be a duration like 2s")
		}
		d, err := time.ParseDuration(strings.TrimSpace(vn.Value))
		if err != nil {
			return fakeScriptStep{}, fakeScriptLineErr(path, vn.Line, "invalid wait %q: %v", vn.Value, err)
		}
		if d < 0 {
			return fakeScriptStep{}, fakeScriptLineErr(path, vn.Line, "wait must not be negative")
		}
		step.tool = "wait"
		step.wait = d
		return step, nil
	case "room_say":
		step.tool = "room_say"
		vn := yamlDeref(primaryNode)
		switch vn.Kind {
		case yaml.ScalarNode:
			if vn.Tag == "!!null" || (vn.Tag != "!!str" && vn.Tag != "") {
				return fakeScriptStep{}, fakeScriptLineErr(path, vn.Line, "room_say text must be a string")
			}
			if strings.TrimSpace(vn.Value) == "" {
				return fakeScriptStep{}, fakeScriptLineErr(path, vn.Line, "room_say text must not be empty")
			}
			step.roomShort = fakeScriptRoomShortScalar
			step.args = vn.Value
			return step, nil
		case yaml.SequenceNode:
			if len(vn.Content) == 0 {
				return fakeScriptStep{}, fakeScriptLineErr(path, vn.Line, "room_say list must not be empty")
			}
			v, err := yamlTemplate(path, vn)
			if err != nil {
				return fakeScriptStep{}, err
			}
			step.roomShort = fakeScriptRoomShortList
			step.args = v
			return step, nil
		case yaml.MappingNode:
			v, err := yamlTemplate(path, vn)
			if err != nil {
				return fakeScriptStep{}, err
			}
			step.args = v
			return step, nil
		default:
			return fakeScriptStep{}, fakeScriptLineErr(path, vn.Line, "room_say takes a string, a list of messages, or an argument map")
		}
	}
	if !fakeScriptToolNameRe.MatchString(primaryKey) {
		return fakeScriptStep{}, fakeScriptLineErr(path, primaryLine,
			"unknown step key %q (use wait, room_say, save, or a lowercase tool name)", primaryKey)
	}
	step.tool = primaryKey
	vn := yamlDeref(primaryNode)
	if vn.Kind == yaml.ScalarNode && vn.Tag == "!!null" {
		step.args = map[string]any{}
		return step, nil
	}
	if vn.Kind != yaml.MappingNode {
		return fakeScriptStep{}, fakeScriptLineErr(path, vn.Line, "tool %s arguments must be a map", primaryKey)
	}
	v, err := yamlTemplate(path, vn)
	if err != nil {
		return fakeScriptStep{}, err
	}
	step.args = v
	return step, nil
}

func yamlDeref(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode && n.Alias != nil {
		n = n.Alias
	}
	return n
}

func yamlTemplate(path string, n *yaml.Node) (any, error) {
	n = yamlDeref(n)
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return yamlTemplate(path, n.Content[0])
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!null":
			return nil, nil
		case "!!str", "":
			return n.Value, nil
		default:
			var v any
			if err := n.Decode(&v); err != nil {
				return nil, fakeScriptLineErr(path, n.Line, "invalid value: %v", err)
			}
			if _, isTime := v.(time.Time); isTime {
				return n.Value, nil
			}
			return v, nil
		}
	case yaml.SequenceNode:
		out := make([]any, 0, len(n.Content))
		for _, c := range n.Content {
			v, err := yamlTemplate(path, c)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case yaml.MappingNode:
		out := make(map[string]any, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := yamlDeref(n.Content[i])
			if k.Kind != yaml.ScalarNode || (k.Tag != "!!str" && k.Tag != "") {
				return nil, fakeScriptLineErr(path, k.Line, "map keys must be strings")
			}
			if _, dup := out[k.Value]; dup {
				return nil, fakeScriptLineErr(path, k.Line, "duplicate key %q", k.Value)
			}
			v, err := yamlTemplate(path, n.Content[i+1])
			if err != nil {
				return nil, err
			}
			out[k.Value] = v
		}
		return out, nil
	default:
		return nil, fakeScriptLineErr(path, n.Line, "unsupported YAML value")
	}
}

// ----- engine (one per runtime Manager) -----

type fakeScriptState struct {
	Positions map[string]int `json:"positions"`
	Saved     map[string]any `json:"saved"`
}

type fakeScriptEngine struct {
	m         *Manager
	path      string
	statePath string
	logPath   string

	loadOnce sync.Once
	loadErr  error
	script   *fakeScript

	// stepMu gates step argument resolution against in-flight save steps: a
	// step with save: holds the write lock from argument resolution through
	// persisting the result, so an agent woken by its tool call cannot resolve
	// $references until the saved value exists. Other steps take the read lock
	// only while resolving arguments (never across wait steps or tool calls).
	// Lock order: stepMu before mu.
	stepMu sync.RWMutex

	mu        sync.Mutex
	positions map[string]int
	saved     map[string]any
	keys      map[string]string // agentID -> script key

	logMu sync.Mutex
}

func newFakeScriptEngine(m *Manager, path string) *fakeScriptEngine {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return &fakeScriptEngine{
		m:         m,
		path:      path,
		statePath: filepath.Join(m.dataDir, fakeScriptStateFile),
		logPath:   filepath.Join(m.dataDir, fakeScriptLogFile),
		positions: map[string]int{},
		saved:     map[string]any{},
		keys:      map[string]string{},
	}
}

// fakeScriptEngine returns the manager's script engine, or nil when script
// playback is off (flag unset or AG_FAKE_SCRIPT empty). Without a script the
// old deterministic "收到: …" fake runtime path is unchanged.
func (m *Manager) fakeScriptEngine() *fakeScriptEngine {
	m.fakeScriptOnce.Do(func() {
		if strings.TrimSpace(os.Getenv(fakeScriptEnvFlag)) != "1" {
			return
		}
		path := strings.TrimSpace(os.Getenv(fakeScriptEnvPath))
		if path == "" {
			return
		}
		m.fakeScript = newFakeScriptEngine(m, path)
	})
	return m.fakeScript
}

func (e *fakeScriptEngine) ensureLoaded() {
	e.loadOnce.Do(func() {
		script, err := loadFakeScript(e.path)
		if err != nil {
			e.loadErr = err
			return
		}
		if raw, rerr := os.ReadFile(e.statePath); rerr == nil {
			if len(strings.TrimSpace(string(raw))) > 0 {
				var state fakeScriptState
				if jerr := json.Unmarshal(raw, &state); jerr != nil {
					e.loadErr = fmt.Errorf("decode fake script state %s: %w", e.statePath, jerr)
					return
				}
				if state.Positions != nil {
					e.positions = state.Positions
				}
				if state.Saved != nil {
					e.saved = state.Saved
				}
			}
		} else if !errors.Is(rerr, os.ErrNotExist) {
			e.loadErr = fmt.Errorf("read fake script state %s: %w", e.statePath, rerr)
			return
		}
		e.script = script
	})
}

func (e *fakeScriptEngine) persistLocked() error {
	raw, err := json.MarshalIndent(fakeScriptState{Positions: e.positions, Saved: e.saved}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return writeFileAtomic(e.statePath, raw, 0o600)
}

func (e *fakeScriptEngine) peekSegment(key string) ([]fakeScriptSegment, bool, int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	segs, ok := e.script.agents[key]
	if !ok {
		return nil, false, 0
	}
	return segs, true, e.positions[key]
}

// reserveSegment advances the agent's position before the segment runs and
// persists it (see the file comment for why the position advances first).
func (e *fakeScriptEngine) reserveSegment(key string) (fakeScriptSegment, bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	segs, ok := e.script.agents[key]
	if !ok {
		return fakeScriptSegment{}, false, nil
	}
	idx := e.positions[key]
	if idx < 0 {
		idx = 0
	}
	if idx >= len(segs) {
		return fakeScriptSegment{}, false, nil
	}
	e.positions[key] = idx + 1
	if err := e.persistLocked(); err != nil {
		e.positions[key] = idx
		return fakeScriptSegment{}, false, fmt.Errorf("persist script state: %w", err)
	}
	return segs[idx], true, nil
}

func (e *fakeScriptEngine) saveValue(name string, result map[string]any) error {
	redacted := fakeScriptRedactValue(map[string]any(result))
	e.mu.Lock()
	defer e.mu.Unlock()
	e.saved[name] = redacted
	if err := e.persistLocked(); err != nil {
		return fmt.Errorf("save %s: %w", name, err)
	}
	return nil
}

// runFakeScriptStep resolves one step's arguments, calls its tool, and saves
// its result. A save step holds stepMu exclusively from argument resolution
// until the result is persisted, so a wake triggered by its tool call cannot
// resolve references before the save is visible. Steps without save only take
// the read lock while resolving arguments and hold no lock during the call.
func (e *fakeScriptEngine) runFakeScriptStep(ctx context.Context, caller *fakeScriptCaller, step fakeScriptStep) (args map[string]any, aerr, cerr, serr error) {
	if step.save == "" {
		e.stepMu.RLock()
		args, aerr = e.resolveStepArgs(step)
		e.stepMu.RUnlock()
		if aerr != nil {
			return args, aerr, nil, nil
		}
		_, cerr = caller.call(ctx, step.tool, args)
		return args, nil, cerr, nil
	}
	e.stepMu.Lock()
	defer e.stepMu.Unlock()
	args, aerr = e.resolveStepArgs(step)
	if aerr != nil {
		return args, aerr, nil, nil
	}
	result, cerr := caller.call(ctx, step.tool, args)
	if cerr != nil {
		return args, nil, cerr, nil
	}
	return args, nil, nil, e.saveValue(step.save, result)
}

func (e *fakeScriptEngine) scriptKeyFor(ctx context.Context, s *agentSupervisor) (string, error) {
	id := s.spec.AgentID
	e.mu.Lock()
	if key := e.keys[id]; key != "" {
		e.mu.Unlock()
		return key, nil
	}
	e.mu.Unlock()

	caller := newFakeScriptCaller(s)
	result, err := caller.call(ctx, "whoami", map[string]any{})
	if err != nil {
		return "", fmt.Errorf("whoami: %w", err)
	}
	data := unwrapFakeScriptResult(result)
	m, ok := data.(map[string]any)
	if !ok {
		return "", errors.New("whoami returned an unexpected shape")
	}
	if truncated, _ := m["truncated"].(bool); truncated {
		return "", errors.New("whoami result was truncated; cannot read the agent name")
	}
	displayName, _ := m["displayName"].(string)
	role, _ := m["role"].(string)
	key := fakeScriptAgentKey(role, displayName)
	if key == "" {
		return "", errors.New("whoami returned no agent name")
	}
	e.mu.Lock()
	if existing := e.keys[id]; existing != "" {
		key = existing
	} else {
		e.keys[id] = key
	}
	e.mu.Unlock()
	return key, nil
}

func (e *fakeScriptEngine) resolveStepArgs(step fakeScriptStep) (map[string]any, error) {
	if step.tool == "room_say" {
		switch step.roomShort {
		case fakeScriptRoomShortScalar:
			v, err := e.resolveTemplate(step.args)
			if err != nil {
				return nil, err
			}
			text, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("room_say text must resolve to a string, got %T", v)
			}
			return map[string]any{"messages": []any{map[string]any{"content": []any{text}}}}, nil
		case fakeScriptRoomShortList:
			v, err := e.resolveTemplate(step.args)
			if err != nil {
				return nil, err
			}
			items, ok := v.([]any)
			if !ok {
				return nil, errors.New("room_say list must stay a list")
			}
			msgs := make([]any, 0, len(items))
			for i, item := range items {
				switch it := item.(type) {
				case string:
					msgs = append(msgs, map[string]any{"content": []any{it}})
				case map[string]any:
					msgs = append(msgs, it)
				default:
					return nil, fmt.Errorf("room_say item %d must be text or a message map", i+1)
				}
			}
			if len(msgs) == 0 {
				return nil, errors.New("room_say list must not be empty")
			}
			return map[string]any{"messages": msgs}, nil
		}
	}
	v, err := e.resolveTemplate(step.args)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return map[string]any{}, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("arguments must resolve to a map")
	}
	return m, nil
}

func (e *fakeScriptEngine) resolveTemplate(v any) (any, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return resolveFakeScriptValue(v, e.saved)
}

// ----- $name.a.b references -----

func resolveFakeScriptValue(v any, saved map[string]any) (any, error) {
	switch t := v.(type) {
	case string:
		return resolveFakeScriptString(t, saved)
	case []any:
		out := make([]any, 0, len(t))
		for _, item := range t {
			resolved, err := resolveFakeScriptValue(item, saved)
			if err != nil {
				return nil, err
			}
			out = append(out, resolved)
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			resolved, err := resolveFakeScriptValue(item, saved)
			if err != nil {
				return nil, err
			}
			out[k] = resolved
		}
		return out, nil
	default:
		return v, nil
	}
}

func resolveFakeScriptString(s string, saved map[string]any) (any, error) {
	if strings.HasPrefix(s, "$") {
		locs := fakeScriptRefRe.FindAllStringSubmatchIndex(s, -1)
		if len(locs) == 1 && locs[0][0] == 0 && locs[0][1] == len(s) {
			return lookupFakeScriptRef(saved, s[1:])
		}
	}
	if !strings.Contains(s, "$") {
		return s, nil
	}
	var b strings.Builder
	last := 0
	for _, loc := range fakeScriptRefRe.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(s[last:loc[0]])
		val, err := lookupFakeScriptRef(saved, s[loc[0]+1:loc[1]])
		if err != nil {
			return nil, err
		}
		b.WriteString(fakeScriptInlineValue(val))
		last = loc[1]
	}
	b.WriteString(s[last:])
	return b.String(), nil
}

func lookupFakeScriptRef(saved map[string]any, ref string) (any, error) {
	parts := strings.Split(ref, ".")
	root, ok := saved[parts[0]]
	if !ok {
		return nil, fmt.Errorf("unknown reference $%s", ref)
	}
	cur := unwrapFakeScriptResult(root)
	for _, seg := range parts[1:] {
		switch node := cur.(type) {
		case map[string]any:
			next, exists := node[seg]
			if !exists {
				return nil, fmt.Errorf("unknown reference $%s (missing %q)", ref, seg)
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(seg)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, fmt.Errorf("unknown reference $%s (bad index %q)", ref, seg)
			}
			cur = node[idx]
		default:
			return nil, fmt.Errorf("unknown reference $%s (no %q)", ref, seg)
		}
	}
	return cur, nil
}

func unwrapFakeScriptResult(v any) any {
	for {
		m, ok := v.(map[string]any)
		if !ok {
			return v
		}
		_, hasOK := m["ok"]
		data, hasData := m["data"]
		if hasOK && hasData {
			v = data
			continue
		}
		return v
	}
}

func fakeScriptInlineValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case bool, int, int64, float64, json.Number:
		return fmt.Sprint(t)
	case fmt.Stringer:
		return t.String()
	default:
		raw, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprint(t)
		}
		return string(raw)
	}
}

// ----- MCP caller -----

type fakeScriptCaller struct {
	s      *agentSupervisor
	client *fakeMCPClient
	inited bool
}

func newFakeScriptCaller(s *agentSupervisor) *fakeScriptCaller {
	return &fakeScriptCaller{s: s}
}

func (c *fakeScriptCaller) call(ctx context.Context, tool string, args map[string]any) (map[string]any, error) {
	if c.client == nil {
		if strings.TrimSpace(c.s.spec.MCPURL) == "" {
			return nil, errors.New("MCP URL is not configured")
		}
		if strings.TrimSpace(c.s.token) == "" {
			return nil, errors.New("agent token is not configured")
		}
		c.client = &fakeMCPClient{url: c.s.spec.MCPURL, token: c.s.token, http: &http.Client{Timeout: 35 * time.Second}}
	}
	if args == nil {
		args = map[string]any{}
	}
	callCtx, cancel := context.WithTimeout(ctx, fakeScriptToolTimeout)
	defer cancel()
	if !c.inited {
		if _, err := c.client.call(callCtx, "initialize", map[string]any{
			"protocolVersion": "2025-06-18",
			"capabilities":    map[string]any{},
			"clientInfo":      map[string]any{"name": "agent-groups-fake-runtime-script", "version": c.s.m.deps.Version},
		}); err != nil {
			return nil, fmt.Errorf("mcp initialize: %w", err)
		}
		c.inited = true
	}
	for attempt := 0; ; attempt++ {
		retry := false
		result, err := c.client.callTool(callCtx, tool, args)
		if err != nil {
			cleaned := cleanFakeScriptToolError(err)
			if strings.Contains(cleaned.Error(), "RATE_LIMITED") && attempt < 10 && ctx.Err() == nil {
				retry = true
				err = cleaned
			} else {
				return nil, cleaned
			}
		} else if okVal, has := result["ok"].(bool); has && !okVal {
			msg := fakeScriptResultError(result)
			if msg == "" {
				msg = "tool returned ok=false"
			}
			if strings.HasPrefix(msg, "RATE_LIMITED") && attempt < 10 && ctx.Err() == nil {
				retry = true
			}
			if !retry {
				return nil, errors.New(msg)
			}
		} else {
			full, xerr := expandFakeScriptTruncated(result)
			if xerr != nil {
				return nil, xerr
			}
			return full, nil
		}
		if !retry {
			return nil, err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 150 * time.Millisecond)
		select {
		case <-timer.C:
		case <-callCtx.Done():
			timer.Stop()
			return nil, callCtx.Err()
		}
	}
}

// expandFakeScriptTruncated replaces the Hub's inline-cap envelope
// ({truncated:true, tmpDir, file, ...}) with the full JSON the Hub wrote to
// the node-local temp file, so script references can read nested fields of
// large tool results (e.g. agent_create returns a full config).
func expandFakeScriptTruncated(result map[string]any) (map[string]any, error) {
	data, ok := result["data"].(map[string]any)
	if !ok {
		return result, nil
	}
	truncated, _ := data["truncated"].(bool)
	if !truncated {
		return result, nil
	}
	tmpDir, _ := data["tmpDir"].(string)
	file, _ := data["file"].(string)
	if strings.TrimSpace(tmpDir) == "" || strings.TrimSpace(file) == "" {
		return nil, errors.New("tool result was truncated but has no tmpDir/file to load")
	}
	if filepath.Base(file) != file {
		return nil, fmt.Errorf("tool result temp file %q is not a plain name", file)
	}
	fullPath := filepath.Join(tmpDir, file)
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, fmt.Errorf("load truncated tool result: %w", err)
	}
	if len(raw) > fakeScriptMaxResultBytes {
		return nil, fmt.Errorf("truncated tool result %s is %d bytes (limit %d)", file, len(raw), fakeScriptMaxResultBytes)
	}
	var full any
	if err := json.Unmarshal(raw, &full); err != nil {
		return nil, fmt.Errorf("decode truncated tool result %s: %w", file, err)
	}
	result["data"] = full
	return result, nil
}

func cleanFakeScriptToolError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	const marker = " returned an error: "
	idx := strings.Index(msg, marker)
	if idx < 0 {
		return err
	}
	payload := strings.TrimSpace(msg[idx+len(marker):])
	var decoded map[string]any
	if json.Unmarshal([]byte(payload), &decoded) != nil {
		return err
	}
	if text := fakeScriptResultError(decoded); text != "" {
		return errors.New(text)
	}
	return err
}

func fakeScriptResultError(result map[string]any) string {
	if result == nil {
		return ""
	}
	raw, ok := result["error"]
	if !ok || raw == nil {
		return ""
	}
	switch v := raw.(type) {
	case map[string]any:
		code, _ := v["code"].(string)
		message, _ := v["message"].(string)
		hint, _ := v["hint"].(string)
		text := strings.TrimSpace(message)
		if code != "" {
			if text != "" {
				text = code + ": " + text
			} else {
				text = code
			}
		}
		if hint != "" {
			if text != "" {
				text += "（" + hint + "）"
			} else {
				text = hint
			}
		}
		return text
	case string:
		return v
	default:
		return fmt.Sprint(v)
	}
}

// ----- redaction / log helpers -----

func fakeScriptRedactString(s string) string {
	return fakeScriptTokenRe.ReplaceAllString(s, "[redacted]")
}

func fakeScriptRedactValue(v any) any {
	switch t := v.(type) {
	case string:
		return fakeScriptRedactString(t)
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = fakeScriptRedactValue(item)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, item := range t {
			lower := strings.ToLower(k)
			if strings.Contains(lower, "token") || strings.Contains(lower, "password") ||
				strings.Contains(lower, "secret") || lower == "authorization" || lower == "cookie" {
				out[k] = "[redacted]"
				continue
			}
			out[k] = fakeScriptRedactValue(item)
		}
		return out
	default:
		return v
	}
}

func fakeScriptShortText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= fakeScriptMaxLogText {
		return s
	}
	runes := []rune(s)
	return string(runes[:fakeScriptMaxLogText]) + "…"
}

func fakeScriptSpeed() float64 {
	raw := strings.TrimSpace(os.Getenv(fakeScriptEnvSpeed))
	if raw == "" {
		return 1
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 1
	}
	return v
}

func scaleFakeScriptWait(d time.Duration, speed float64) time.Duration {
	if d <= 0 || speed == 0 {
		return 0
	}
	if speed < 0 || math.IsNaN(speed) || math.IsInf(speed, 0) {
		speed = 1
	}
	return time.Duration(float64(d) / speed)
}

func (e *fakeScriptEngine) logEvent(row map[string]any) {
	row["time"] = time.Now().UTC().Format(time.RFC3339Nano)
	raw, err := json.Marshal(row)
	if err != nil {
		e.m.log.Warn("fake script log encode failed", "error", err)
		return
	}
	e.logMu.Lock()
	defer e.logMu.Unlock()
	f, err := os.OpenFile(e.logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		e.m.log.Warn("fake script log open failed", "path", e.logPath, "error", err)
		return
	}
	_, _ = f.Write(append(raw, '\n'))
	_ = f.Close()
}

func (e *fakeScriptEngine) logStep(agent, agentID string, segNo int, step fakeScriptStep, args any, rawErr string) {
	e.logEvent(map[string]any{
		"type":    "step",
		"agent":   agent,
		"agentId": agentID,
		"segment": segNo,
		"step":    step.number,
		"tool":    step.tool,
		"args":    fakeScriptRedactValue(args),
		"ok":      rawErr == "",
		"error":   fakeScriptRedactString(rawErr),
	})
}

func fakeScriptStepMessage(agent string, segNo int, step fakeScriptStep, rawErr string) string {
	return fmt.Sprintf("%s 第 %d 段第 %d 步 %s：%s", agent, segNo, step.number, step.tool, fakeScriptRedactString(rawErr))
}

// ----- supervisor playback -----

type fakeScriptWake struct {
	turn        int
	text        string
	traceparent string
	started     bool
}

// sendFakeScript accepts one wake without blocking delivery: turn.started is
// emitted immediately (when no segment is currently playing) and the segment
// runs on the per-agent worker goroutine.
func (s *agentSupervisor) sendFakeScript(ctx context.Context, text string, mode Mode) (Mode, error) {
	state := s.currentState()
	if state != StateIdle && state != StateRunning && state != StateReady {
		return "", newError(CodeNotReady, true, "agent %s fake runtime is %s", s.spec.AgentID, state)
	}
	turn := s.nextFakeTurn()
	traceparent := traceparentFromContextValue(ctx)
	s.setLastTraceparent(traceparent)
	w := &fakeScriptWake{turn: turn, text: text, traceparent: traceparent}

	s.fakeMu.Lock()
	if s.fakeWakeCh == nil {
		s.fakeWakeCh = make(chan struct{}, 1)
	}
	startWorker := !s.fakeWorkerStarted
	s.fakeWorkerStarted = true
	startNow := !s.fakeBusy
	if startNow {
		s.fakeBusy = true
		w.started = true
	}
	s.fakeQueue = append(s.fakeQueue, w)
	s.fakeMu.Unlock()

	if startWorker {
		go s.runFakeScriptWorker()
	}
	if startNow {
		s.handleRuntimeEvent("turn.started", map[string]any{"turn": turn}, nil, traceparent)
		select {
		case s.fakeWakeCh <- struct{}{}:
		default:
		}
	}
	// A steer interrupts the active turn like real adapters do: cancel the
	// currently playing segment so the worker moves on to the queued wakes
	// (this one included) instead of waiting for the segment's wait to end.
	if mode == ModeSteer && !startNow {
		_ = s.cancelFake(ctx)
	}
	return mode, nil
}

func (s *agentSupervisor) runFakeScriptWorker() {
	for {
		select {
		case <-s.stopCh:
			s.fakeMarkIdle()
			return
		case <-s.m.rootCtx.Done():
			s.fakeMarkIdle()
			return
		case <-s.fakeWakeCh:
		}
		for {
			if s.fakeStopping() {
				s.fakeMarkIdle()
				return
			}
			s.fakeMu.Lock()
			if len(s.fakeQueue) == 0 {
				s.fakeBusy = false
				s.fakeMu.Unlock()
				break
			}
			w := s.fakeQueue[0]
			s.fakeQueue = s.fakeQueue[1:]
			s.fakeBusy = true
			s.fakeMu.Unlock()

			if !w.started {
				w.started = true
				s.handleRuntimeEvent("turn.started", map[string]any{"turn": w.turn}, nil, w.traceparent)
			}
			reason := "completed"
			if eng := s.m.fakeScriptEngine(); eng != nil {
				reason = s.playFakeScriptWake(eng, w)
			}
			if reason == "stopped" {
				s.fakeMarkIdle()
				return
			}
			s.handleRuntimeEvent("turn.finished", map[string]any{"turn": w.turn, "reason": reason}, nil, w.traceparent)
		}
	}
}

func (s *agentSupervisor) fakeMarkIdle() {
	s.fakeMu.Lock()
	s.fakeBusy = false
	s.fakeMu.Unlock()
}

func (s *agentSupervisor) fakeStopping() bool {
	if s.m.isClosed() {
		return true
	}
	select {
	case <-s.stopCh:
		return true
	case <-s.m.rootCtx.Done():
		return true
	default:
		return false
	}
}

// cancelFake aborts the currently playing segment promptly. The worker emits
// turn.finished reason=cancelled; queued wakes still play their own turns.
func (s *agentSupervisor) cancelFake(context.Context) error {
	s.fakeMu.Lock()
	cancel := s.fakeCancel
	s.fakeMu.Unlock()
	if cancel != nil {
		cancel()
	}
	return nil
}

func (s *agentSupervisor) emitFakeScriptError(w *fakeScriptWake, message string) {
	s.handleRuntimeEvent("error", map[string]any{
		"code":      "FAKE_SCRIPT_FAILED",
		"message":   fakeScriptRedactString(message),
		"retryable": false,
	}, nil, w.traceparent)
}

func (s *agentSupervisor) playFakeScriptWake(eng *fakeScriptEngine, w *fakeScriptWake) string {
	ctx, cancel := context.WithCancel(context.Background())
	stopDone := make(chan struct{})
	go func() {
		select {
		case <-s.stopCh:
			cancel()
		case <-s.m.rootCtx.Done():
			cancel()
		case <-stopDone:
		}
	}()
	defer func() {
		close(stopDone)
		cancel()
	}()
	s.fakeMu.Lock()
	s.fakeCancel = cancel
	s.fakeMu.Unlock()
	defer func() {
		s.fakeMu.Lock()
		s.fakeCancel = nil
		s.fakeMu.Unlock()
	}()

	eng.ensureLoaded()
	if eng.loadErr != nil {
		msg := "fake script load: " + eng.loadErr.Error()
		eng.logEvent(map[string]any{"type": "load", "agent": s.spec.AgentID, "agentId": s.spec.AgentID, "ok": false, "error": msg})
		s.emitFakeScriptError(w, msg)
		return "error"
	}

	key, err := eng.scriptKeyFor(ctx, s)
	if err != nil {
		if s.fakeStopping() {
			return "stopped"
		}
		if ctx.Err() != nil {
			eng.logEvent(map[string]any{"type": "cancel", "agent": s.spec.AgentID, "agentId": s.spec.AgentID, "ok": true})
			return "cancelled"
		}
		msg := "fake script: agent " + s.spec.AgentID + " cannot resolve script name: " + err.Error()
		eng.logEvent(map[string]any{"type": "wake", "agent": s.spec.AgentID, "agentId": s.spec.AgentID, "ok": false, "error": msg})
		s.emitFakeScriptError(w, msg)
		return "error"
	}

	segs, exists, nextIdx := eng.peekSegment(key)
	wakeRow := map[string]any{
		"type": "wake", "agent": key, "agentId": s.spec.AgentID, "ok": true,
		"text": fakeScriptShortText(fakeScriptRedactString(w.text)),
	}
	if !exists {
		wakeRow["note"] = "agent_not_in_script"
		eng.logEvent(wakeRow)
		return "completed"
	}
	if nextIdx >= len(segs) {
		wakeRow["note"] = "no_segment"
		eng.logEvent(wakeRow)
		return "completed"
	}
	segNo := nextIdx + 1
	wakeRow["segment"] = segNo
	eng.logEvent(wakeRow)

	seg, ok, rerr := eng.reserveSegment(key)
	if rerr != nil {
		msg := fmt.Sprintf("%s 第 %d 段：%v", key, segNo, rerr)
		eng.logEvent(map[string]any{"type": "wake", "agent": key, "agentId": s.spec.AgentID, "segment": segNo, "ok": false, "error": msg})
		s.emitFakeScriptError(w, msg)
		return "error"
	}
	if !ok {
		return "completed"
	}

	caller := newFakeScriptCaller(s)
	for _, step := range seg.steps {
		if s.fakeStopping() {
			return "stopped"
		}
		if ctx.Err() != nil {
			eng.logEvent(map[string]any{
				"type": "cancel", "agent": key, "agentId": s.spec.AgentID,
				"segment": seg.number, "step": step.number, "tool": step.tool, "ok": true,
			})
			return "cancelled"
		}
		if step.tool == "wait" {
			d := scaleFakeScriptWait(step.wait, fakeScriptSpeed())
			eng.logStep(key, s.spec.AgentID, seg.number, step, map[string]any{"duration": step.wait.String()}, "")
			if d > 0 {
				timer := time.NewTimer(d)
				select {
				case <-timer.C:
				case <-ctx.Done():
					timer.Stop()
					if s.fakeStopping() {
						return "stopped"
					}
					eng.logEvent(map[string]any{
						"type": "cancel", "agent": key, "agentId": s.spec.AgentID,
						"segment": seg.number, "step": step.number, "tool": "wait", "ok": true,
					})
					return "cancelled"
				}
			}
			continue
		}
		args, aerr, cerr, serr := eng.runFakeScriptStep(ctx, caller, step)
		if aerr != nil {
			raw := aerr.Error()
			eng.logStep(key, s.spec.AgentID, seg.number, step, step.args, raw)
			s.emitFakeScriptError(w, fakeScriptStepMessage(key, seg.number, step, raw))
			return "error"
		}
		if cerr != nil {
			if s.fakeStopping() {
				return "stopped"
			}
			if ctx.Err() != nil {
				eng.logEvent(map[string]any{
					"type": "cancel", "agent": key, "agentId": s.spec.AgentID,
					"segment": seg.number, "step": step.number, "tool": step.tool, "ok": true,
				})
				return "cancelled"
			}
			raw := cerr.Error()
			eng.logStep(key, s.spec.AgentID, seg.number, step, args, raw)
			s.emitFakeScriptError(w, fakeScriptStepMessage(key, seg.number, step, raw))
			return "error"
		}
		if serr != nil {
			raw := serr.Error()
			eng.logStep(key, s.spec.AgentID, seg.number, step, args, raw)
			s.emitFakeScriptError(w, fakeScriptStepMessage(key, seg.number, step, raw))
			return "error"
		}
		eng.logStep(key, s.spec.AgentID, seg.number, step, args, "")
	}
	return "completed"
}
