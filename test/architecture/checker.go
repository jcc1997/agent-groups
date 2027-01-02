// Package architecture implements the repository's G2 architecture boundary
// checks.
//
// It reads the real Go package graph of a module (go list -json ./...) plus
// non-test Go sources, and reports every forbidden dependency edge or boundary
// violation with the importing file and a stable rule ID.
//
// The boundaries come from:
//   - docs/architecture.md
//   - test/distributed/README.md, flows F10 (Hub-only collaboration, no
//     node-to-node channel) and F11 (the Hub owns metadata only; the Node owns
//     workspaces and execution)
//
// Every exception is an explicit, narrow Allowance below with a reason and an
// owner. There is no package-level skip: every production package under
// internal/ and cmd/ is classified and inspected.
package architecture

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Rule IDs reported in Violation.Rule.
const (
	// RuleDomainIsolation: internal/domain/** may only import module packages
	// under internal/domain/** (domain/shared, domain/ports).
	RuleDomainIsolation = "domain-isolation"
	// RuleControlPlaneNoExec: control-plane packages must not import os/exec or
	// directly spawn/replace processes (syscall.Exec/ForkExec/StartProcess,
	// os.StartProcess), except the explicit startup/tool allowances.
	RuleControlPlaneNoExec = "control-plane-no-exec"
	// RuleControlPlaneNoExecution: control-plane packages must not import the
	// execution plane (internal/node/**, internal/runtime/**), except the
	// documented runtime.Port edge and local Node startup entrypoint.
	RuleControlPlaneNoExecution = "control-plane-no-execution"
	// RuleControlPlanePortSymbols: the allowed internal/app -> internal/runtime
	// edge is limited to the runtime.Port / AgentRuntime contract symbols
	// declared in internal/runtime/port.go.
	RuleControlPlanePortSymbols = "control-plane-port-symbols"
	// RuleExecutionPlaneIsolation: internal/node/** and internal/runtime/**
	// must not import Hub/control-plane state or domain logic (F10/F11).
	RuleExecutionPlaneIsolation = "execution-plane-isolation"
	// RuleF10HubOnlyProtocol: nodewire frames are node.* or hub.* only, the
	// wire AgentSpec carries no peer/node address, and internal/node has exactly
	// one outbound websocket.Dial derived from nodeWSURL(cfg.HubURL) in ws.go.
	RuleF10HubOnlyProtocol = "f10-hub-only-protocol"
)

// ruleIDs is the closed set accepted in an Allowance.
var ruleIDs = map[string]bool{
	RuleDomainIsolation:         true,
	RuleControlPlaneNoExec:      true,
	RuleControlPlaneNoExecution: true,
	RuleControlPlanePortSymbols: true,
	RuleExecutionPlaneIsolation: true,
	RuleF10HubOnlyProtocol:      true,
}

// Violation is one forbidden file/import edge or structural boundary breach.
// String always includes both the file (plus line when known) and the rule ID.
type Violation struct {
	Rule    string
	File    string // module-relative, forward slashes
	Line    int    // 1-based when known
	Import  string // offending import path when this is an import edge
	Message string
}

func (v Violation) String() string {
	loc := v.File
	if v.Line > 0 {
		loc = fmt.Sprintf("%s:%d", v.File, v.Line)
	}
	if v.Import != "" {
		return fmt.Sprintf("%s: rule %s: import %q: %s", loc, v.Rule, v.Import, v.Message)
	}
	return fmt.Sprintf("%s: rule %s: %s", loc, v.Rule, v.Message)
}

// Allowance is one explicit exception or allowed boundary edge. It is matched
// against (rule, importing package, imported package, optional file). An empty
// File means the allowance applies to the whole importing package (used only
// for package-level Port/capability edges). Every entry requires a Reason and
// an Owner; Check refuses an incomplete allowlist.
type Allowance struct {
	ID     string
	Rule   string
	From   string // module-relative package directory, e.g. "internal/app"
	Import string // module-relative import directory or stdlib path, e.g. "internal/node" or "os/exec"
	File   string // optional module-relative file path; narrows a package allowance
	Reason string
	Owner  string
}

// AllowanceUse reports how many times an allowance actually suppressed an edge
// in the checked graph. The repository test requires every allowance to be used
// so allowlist entries cannot rot.
type AllowanceUse struct {
	ID    string
	Count int
}

// Stats records what the checker actually inspected (to prevent vacuous passes
// and to make whole-package skips visible).
type Stats struct {
	AnalyzedPackages       int
	DomainPackages         int
	ControlPlanePackages   int
	ExecutionPlanePackages int
	OutOfScopePackages     int // module packages outside internal/ and cmd/, e.g. test/architecture
	F10FrameTypes          int
	F10NodeDials           int
}

// Report is the result of Check.
type Report struct {
	ModulePath        string
	Violations        []Violation
	Allowances        []Allowance
	AppliedAllowances []AllowanceUse
	Stats             Stats
}

// allowances is the complete, reviewed exception/allowed-edge list. Keep it
// narrow: prefer a package-edge allowance only when the as-built boundary needs
// it, and list file paths individually for direct tool/process use.
var allowances = []Allowance{
	{
		ID:     "G2-EX-01",
		Rule:   RuleControlPlaneNoExecution,
		From:   "internal/app",
		Import: "internal/runtime",
		Reason: "runtime.Port/AgentRuntime contract (runtime/port.go): app uses only port.go contract symbols; symbol use is checked by control-plane-port-symbols",
		Owner:  "app/runtime",
	},
	{
		ID:     "G2-EX-02",
		Rule:   RuleControlPlaneNoExec,
		From:   "cmd/agent-groups",
		Import: "os/exec",
		File:   "cmd/agent-groups/localnode.go",
		Reason: "approved local Node start point: startLocalNode launches <self> node run --data-dir <hubData>-node",
		Owner:  "cmd/agent-groups",
	},
	{
		ID:     "G2-EX-03",
		Rule:   RuleControlPlaneNoExecution,
		From:   "cmd/agent-groups",
		Import: "internal/node",
		File:   "cmd/agent-groups/localnode.go",
		Reason: "approved local Node start point imports node config helpers; execution still runs in the spawned node process",
		Owner:  "cmd/agent-groups",
	},
	{
		ID:     "G2-EX-04",
		Rule:   RuleControlPlaneNoExecution,
		From:   "cmd/agent-groups",
		Import: "internal/node",
		File:   "cmd/agent-groups/node.go",
		Reason: "the agent-groups node subcommand is the Node execution-process entrypoint itself, not Hub control-plane code",
		Owner:  "cmd/agent-groups",
	},
	{
		ID:     "G2-EX-05",
		Rule:   RuleControlPlaneNoExec,
		From:   "internal/infra/autogit",
		Import: "os/exec",
		File:   "internal/infra/autogit/autogit.go",
		Reason: "invokes git only for local auto-commit of file data (ADR-0010); it does not launch agent/runtime processes",
		Owner:  "infra/autogit",
	},
	{
		ID:     "G2-EX-06",
		Rule:   RuleControlPlaneNoExec,
		From:   "internal/infra/detect",
		Import: "os/exec",
		File:   "internal/infra/detect/detect.go",
		Reason: "read-only <runtime> --version capability probe for /api/v1/meta; it does not start an agent runtime",
		Owner:  "infra/detect",
	},
	{
		ID:     "G2-EX-07",
		Rule:   RuleExecutionPlaneIsolation,
		From:   "internal/node",
		Import: "internal/infra/detect",
		Reason: "shared runtime capability probe reported by node.hello; no Hub state, persistence or workspace ownership",
		Owner:  "infra/detect (node consumer)",
	},
}

// Allowances returns a copy of the reviewed allowlist.
func Allowances() []Allowance {
	out := make([]Allowance, len(allowances))
	copy(out, allowances)
	return out
}

// ValidateAllowances checks that every entry is complete, unique and uses a
// known rule ID. It is also exercised by tests so an undocumented exception
// cannot be added silently.
func ValidateAllowances(list []Allowance) error {
	ids := map[string]bool{}
	keys := map[string]bool{}
	for i, a := range list {
		if strings.TrimSpace(a.ID) == "" || strings.TrimSpace(a.Rule) == "" ||
			strings.TrimSpace(a.From) == "" || strings.TrimSpace(a.Import) == "" ||
			strings.TrimSpace(a.Reason) == "" || strings.TrimSpace(a.Owner) == "" {
			return fmt.Errorf("allowance[%d] (%q) must have ID, Rule, From, Import, Reason and Owner", i, a.ID)
		}
		if !ruleIDs[a.Rule] {
			return fmt.Errorf("allowance %s uses unknown rule %q", a.ID, a.Rule)
		}
		if ids[a.ID] {
			return fmt.Errorf("duplicate allowance ID %q", a.ID)
		}
		ids[a.ID] = true
		key := a.Rule + "\x00" + a.From + "\x00" + a.Import + "\x00" + a.File
		if keys[key] {
			return fmt.Errorf("duplicate allowance scope for %s", a.ID)
		}
		keys[key] = true
	}
	return nil
}

// allowedRuntimePortSymbols is the closed set of internal/runtime symbols the
// control plane may reference through the G2-EX-01 runtime contract edge. They
// are the exported contract in internal/runtime/port.go (Port + AgentRuntime
// and its unknown/unsupported semantics). New runtime symbols require an
// explicit review of this list.
var allowedRuntimePortSymbols = map[string]bool{
	"AgentRuntime":                  true,
	"AgentSpec":                     true,
	"AsAgentRuntime":                true,
	"CodeAuthRequired":              true,
	"CodeModelUnavailable":          true,
	"CodeOf":                        true,
	"CodeReadyTimeout":              true,
	"CodeRuntimeInitTimeout":        true,
	"CodeRuntimeNotFound":           true,
	"CodeRuntimeVersionUnsupported": true,
	"CodeSpawnFailed":               true,
	"CodeUpstreamUnavailable":       true,
	"DeliveryResult":                true,
	"ErrUnsupported":                true,
	"Event":                         true,
	"EventFatal":                    true,
	"EventReady":                    true,
	"EventStatus":                   true,
	"EventTurnFinished":             true,
	"EventTurnStarted":              true,
	"EventTurnText":                 true,
	"EventType":                     true,
	"Mode":                          true,
	"ModeFollowup":                  true,
	"ModeSteer":                     true,
	"Port":                          true,
	"Skill":                         true,
	"State":                         true,
	"StateRunning":                  true,
	"ToolOutput":                    true,
}

var (
	frameTypePrefix     = regexp.MustCompile(`^(node|hub)\.`)
	peerLikeFrameValue  = regexp.MustCompile(`(?i)(peer|p2p|node2node|direct|relay|forward)`)
	addressFieldPattern = regexp.MustCompile(`(?i)(node(?:url|addr|host|endpoint)|peer|p2p|othernode|targetnode)`)
)

// Package is the subset of go list data the checker needs.
type Package struct {
	ImportPath   string
	RelDir       string // relative to the analyzed module root; "." for the root
	Dir          string
	GoFiles      []string // non-test Go files, base names
	Imports      []string // non-test imports as reported by go list
	TestGoFiles  []string // in-package _test.go, base names
	XTestGoFiles []string // external-package _test.go, base names
}

type goListPackage struct {
	Dir          string
	ImportPath   string
	GoFiles      []string
	Imports      []string
	TestGoFiles  []string
	XTestGoFiles []string
	Error        *struct {
		Err string
	}
	Incomplete bool
}

type fileImport struct {
	path  string
	local string
	line  int
}

type sourceFile struct {
	rel     string
	ast     *ast.File
	fset    *token.FileSet
	imports []fileImport
}

type graph struct {
	root      string
	module    string
	packages  []*Package
	byImport  map[string]*Package
	byRel     map[string]*Package
	fileCache map[string][]*sourceFile
}

func readModulePath(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("read go.mod: %w", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			mod := strings.Trim(fields[1], "\"")
			if mod == "" {
				break
			}
			return mod, nil
		}
	}
	return "", fmt.Errorf("no module directive in %s", filepath.Join(root, "go.mod"))
}

func toolEnv() []string {
	drop := map[string]bool{
		"GOWORK": true, "GOFLAGS": true, "GOTOOLCHAIN": true,
		"GOPROXY": true, "GOSUMDB": true, "GO111MODULE": true,
	}
	env := make([]string, 0, len(os.Environ())+6)
	for _, kv := range os.Environ() {
		if i := strings.IndexByte(kv, '='); i >= 0 && drop[kv[:i]] {
			continue
		}
		env = append(env, kv)
	}
	// The checker must be offline, reproducible and unable to download a
	// different toolchain or module: it only reads the package graph.
	env = append(env,
		"GOWORK=off",
		"GO111MODULE=on",
		"GOTOOLCHAIN=local",
		"GOPROXY=off",
		"GOSUMDB=off",
		"GOFLAGS=",
	)
	return env
}

func loadGraph(root string) (*graph, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	module, err := readModulePath(root)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("go", "list", "-mod=readonly", "-json", "./...")
	cmd.Dir = root
	cmd.Env = toolEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("go list ./... in %s: %w\n%s", root, err, strings.TrimSpace(string(out)))
	}
	g := &graph{
		root: root, module: module,
		byImport: map[string]*Package{}, byRel: map[string]*Package{},
		fileCache: map[string][]*sourceFile{},
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var lp goListPackage
		if err := dec.Decode(&lp); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("decode go list output: %w", err)
		}
		if lp.Error != nil && lp.Error.Err != "" {
			return nil, fmt.Errorf("go list %s: %s", lp.ImportPath, lp.Error.Err)
		}
		rel := strings.TrimPrefix(lp.ImportPath, module)
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" {
			rel = "."
		}
		pkg := &Package{
			ImportPath:   lp.ImportPath,
			RelDir:       rel,
			Dir:          lp.Dir,
			GoFiles:      append([]string(nil), lp.GoFiles...),
			Imports:      append([]string(nil), lp.Imports...),
			TestGoFiles:  append([]string(nil), lp.TestGoFiles...),
			XTestGoFiles: append([]string(nil), lp.XTestGoFiles...),
		}
		g.packages = append(g.packages, pkg)
		g.byImport[pkg.ImportPath] = pkg
		g.byRel[pkg.RelDir] = pkg
	}
	sort.Slice(g.packages, func(i, j int) bool { return g.packages[i].ImportPath < g.packages[j].ImportPath })
	return g, nil
}

func (g *graph) files(pkg *Package) ([]*sourceFile, error) {
	if fs, ok := g.fileCache[pkg.ImportPath]; ok {
		return fs, nil
	}
	out, err := g.parseNamedFiles(pkg, pkg.GoFiles)
	if err != nil {
		return nil, err
	}
	g.fileCache[pkg.ImportPath] = out
	return out, nil
}

// testFiles parses TestGoFiles and XTestGoFiles for domain packages. It is not
// used for control-plane/execution-plane rules, whose tests legitimately use
// fixtures, fakes, temp DBs and OS tools.
func (g *graph) testFiles(pkg *Package) ([]*sourceFile, error) {
	key := pkg.ImportPath + " [test]"
	if fs, ok := g.fileCache[key]; ok {
		return fs, nil
	}
	names := make([]string, 0, len(pkg.TestGoFiles)+len(pkg.XTestGoFiles))
	names = append(names, pkg.TestGoFiles...)
	names = append(names, pkg.XTestGoFiles...)
	out, err := g.parseNamedFiles(pkg, names)
	if err != nil {
		return nil, err
	}
	g.fileCache[key] = out
	return out, nil
}

func (g *graph) parseNamedFiles(pkg *Package, names []string) ([]*sourceFile, error) {
	fset := token.NewFileSet()
	out := make([]*sourceFile, 0, len(names))
	for _, name := range names {
		rel := name
		if pkg.RelDir != "." {
			rel = pkg.RelDir + "/" + name
		}
		abs := filepath.Join(g.root, filepath.FromSlash(rel))
		f, err := parser.ParseFile(fset, abs, nil, 0)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", rel, err)
		}
		sf := &sourceFile{rel: rel, ast: f, fset: fset}
		for _, spec := range f.Imports {
			p, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return nil, fmt.Errorf("parse import in %s: %w", rel, err)
			}
			local := path.Base(p)
			if spec.Name != nil {
				local = spec.Name.Name
			}
			sf.imports = append(sf.imports, fileImport{
				path: p, local: local, line: fset.Position(spec.Pos()).Line,
			})
		}
		out = append(out, sf)
	}
	return out, nil
}

type checker struct {
	g    *graph
	rep  *Report
	used map[string]int
}

// Check runs all G2 boundary rules against the Go module rooted at root.
// It only reads files and runs `go list`; it never writes to the module.
func Check(root string) (*Report, error) {
	g, err := loadGraph(root)
	if err != nil {
		return nil, err
	}
	al := Allowances()
	if err := ValidateAllowances(al); err != nil {
		return nil, err
	}
	c := &checker{
		g:    g,
		rep:  &Report{ModulePath: g.module, Allowances: al},
		used: map[string]int{},
	}
	if err := c.run(); err != nil {
		return nil, err
	}
	c.finish()
	return c.rep, nil
}

func (c *checker) finish() {
	sort.Slice(c.rep.Violations, func(i, j int) bool {
		a, b := c.rep.Violations[i], c.rep.Violations[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		return a.Import < b.Import
	})
	for id, n := range c.used {
		c.rep.AppliedAllowances = append(c.rep.AppliedAllowances, AllowanceUse{ID: id, Count: n})
	}
	sort.Slice(c.rep.AppliedAllowances, func(i, j int) bool {
		return c.rep.AppliedAllowances[i].ID < c.rep.AppliedAllowances[j].ID
	})
}

func (c *checker) violate(rule, file string, line int, imp, msg string) {
	c.rep.Violations = append(c.rep.Violations, Violation{
		Rule: rule, File: file, Line: line, Import: imp, Message: msg,
	})
}

// allow returns true when an Allowance matches the edge and records its use.
func (c *checker) allow(rule, from, importKey, file string) bool {
	for i := range allowances {
		a := &allowances[i]
		if a.Rule != rule || a.From != from || a.Import != importKey {
			continue
		}
		if a.File != "" && a.File != file {
			continue
		}
		c.used[a.ID]++
		return true
	}
	return false
}

func (c *checker) run() error {
	for _, pkg := range c.g.packages {
		rel := pkg.RelDir
		if !isAnalyzedDir(rel) {
			c.rep.Stats.OutOfScopePackages++
			continue
		}
		c.rep.Stats.AnalyzedPackages++
		files, err := c.g.files(pkg)
		if err != nil {
			return err
		}
		switch {
		case isExecutionPlaneDir(rel):
			c.rep.Stats.ExecutionPlanePackages++
			c.checkExecutionPlane(pkg, files)
		case isDomainDir(rel):
			c.rep.Stats.DomainPackages++
			c.checkDomain(pkg, files)
			testFiles, err := c.g.testFiles(pkg)
			if err != nil {
				return err
			}
			c.checkDomain(pkg, testFiles)
		default:
			c.rep.Stats.ControlPlanePackages++
			c.checkControlPlane(pkg, files)
		}
	}
	return c.checkF10()
}

func isAnalyzedDir(rel string) bool {
	return rel == "internal" || strings.HasPrefix(rel, "internal/") ||
		rel == "cmd" || strings.HasPrefix(rel, "cmd/")
}

func isDomainDir(rel string) bool {
	return rel == "internal/domain" || strings.HasPrefix(rel, "internal/domain/")
}

func isExecutionPlaneDir(rel string) bool {
	return rel == "internal/node" || strings.HasPrefix(rel, "internal/node/") ||
		rel == "internal/runtime" || strings.HasPrefix(rel, "internal/runtime/")
}

func importKey(module, importPath string) string {
	if importPath == module {
		return ""
	}
	if strings.HasPrefix(importPath, module+"/") {
		return strings.TrimPrefix(importPath, module+"/")
	}
	return importPath
}

func isExecutionPlaneImport(key string) bool {
	return key == "internal/node" || strings.HasPrefix(key, "internal/node/") ||
		key == "internal/runtime" || strings.HasPrefix(key, "internal/runtime/")
}

func isForbiddenExecutionPlaneImport(key string) bool {
	switch {
	case key == "internal/hub" || strings.HasPrefix(key, "internal/hub/"):
		return true
	case key == "internal/app" || strings.HasPrefix(key, "internal/app/"):
		return true
	case key == "internal/infra/sqlite" || strings.HasPrefix(key, "internal/infra/sqlite/"):
		return true
	case key == "internal/infra/files" || strings.HasPrefix(key, "internal/infra/files/"):
		return true
	case key == "internal/infra/boards" || strings.HasPrefix(key, "internal/infra/boards/"):
		return true
	case key == "internal/infra/autogit" || strings.HasPrefix(key, "internal/infra/autogit/"):
		return true
	case key == "internal/infra/detect" || strings.HasPrefix(key, "internal/infra/detect/"):
		// The execution plane's shared runtime capability probe is an explicit
		// package-level allowance (G2-EX-07), not a general infra import.
		return true
	case key == "internal/domain" || strings.HasPrefix(key, "internal/domain/"):
		// internal/domain/shared is the shared vocabulary used on both sides of
		// the wire; every other domain package is Hub-owned business logic or
		// persistence contracts.
		return key != "internal/domain/shared" && !strings.HasPrefix(key, "internal/domain/shared/")
	}
	return false
}

func (c *checker) checkDomain(pkg *Package, files []*sourceFile) {
	for _, f := range files {
		for _, imp := range f.imports {
			if !strings.HasPrefix(imp.path, c.g.module+"/") && imp.path != c.g.module {
				continue
			}
			key := importKey(c.g.module, imp.path)
			if key == "internal/domain" || strings.HasPrefix(key, "internal/domain/") {
				continue
			}
			c.violate(RuleDomainIsolation, f.rel, imp.line, imp.path,
				"domain packages may only import internal/domain packages (domain/shared and domain/ports); non-domain module dependency is forbidden")
		}
	}
}

func (c *checker) checkControlPlane(pkg *Package, files []*sourceFile) {
	for _, f := range files {
		runtimeLocal := ""
		for _, imp := range f.imports {
			key := importKey(c.g.module, imp.path)
			if imp.path == "os/exec" {
				if !c.allow(RuleControlPlaneNoExec, pkg.RelDir, "os/exec", f.rel) {
					c.violate(RuleControlPlaneNoExec, f.rel, imp.line, imp.path,
						"control-plane code must not import os/exec; process execution belongs to the execution plane or the approved local Node start point")
				}
				continue
			}
			if isExecutionPlaneImport(key) {
				if !c.allow(RuleControlPlaneNoExecution, pkg.RelDir, key, f.rel) {
					c.violate(RuleControlPlaneNoExecution, f.rel, imp.line, imp.path,
						"control-plane code must not depend on execution-plane packages (internal/node or internal/runtime/**); F11: the Hub owns metadata only, the Node owns workspace and execution")
				}
				if key == "internal/runtime" {
					runtimeLocal = imp.local
				}
			}
		}
		if runtimeLocal != "" {
			c.checkPortSymbols(f, runtimeLocal)
		}
		c.checkControlPlaneProcessCalls(f)
	}
}

// checkPortSymbols limits the allowed internal/app -> internal/runtime edge to
// the exported runtime.Port / AgentRuntime contract symbols from
// internal/runtime/port.go.
func (c *checker) checkPortSymbols(f *sourceFile, local string) {
	if local == "" || local == "_" || local == "." {
		c.violate(RuleControlPlanePortSymbols, f.rel, 0, c.g.module+"/internal/runtime",
			"internal/runtime may not be blank- or dot-imported by the control plane; use the named runtime.Port/AgentRuntime contract")
		return
	}
	ast.Inspect(f.ast, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || id.Name != local {
			return true
		}
		if allowedRuntimePortSymbols[sel.Sel.Name] {
			return true
		}
		c.violate(RuleControlPlanePortSymbols, f.rel, lineOf(f.fset, sel.Pos()), c.g.module+"/internal/runtime",
			fmt.Sprintf("control plane may only use runtime.Port/AgentRuntime contract symbols from internal/runtime/port.go; runtime.%s is execution implementation", sel.Sel.Name))
		return true
	})
}

// checkControlPlaneProcessCalls catches direct process creation/replacement
// that does not go through os/exec (which is caught at import time).
func (c *checker) checkControlPlaneProcessCalls(f *sourceFile) {
	syscallLocal := map[string]bool{}
	osLocal := map[string]bool{}
	for _, imp := range f.imports {
		switch imp.path {
		case "syscall":
			syscallLocal[imp.local] = true
		case "os":
			osLocal[imp.local] = true
		}
	}
	if len(syscallLocal) == 0 && len(osLocal) == 0 {
		return
	}
	ast.Inspect(f.ast, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		bad := false
		name := ""
		switch {
		case syscallLocal[id.Name] && (sel.Sel.Name == "Exec" || sel.Sel.Name == "ForkExec" || sel.Sel.Name == "StartProcess"):
			bad, name = true, "syscall."+sel.Sel.Name
		case osLocal[id.Name] && sel.Sel.Name == "StartProcess":
			bad, name = true, "os.StartProcess"
		}
		if bad {
			c.violate(RuleControlPlaneNoExec, f.rel, lineOf(f.fset, call.Pos()), "",
				fmt.Sprintf("control-plane code must not directly spawn/replace a process via %s; use the approved local Node start point or the execution plane", name))
		}
		return true
	})
}

func (c *checker) checkExecutionPlane(pkg *Package, files []*sourceFile) {
	for _, f := range files {
		for _, imp := range f.imports {
			key := importKey(c.g.module, imp.path)
			if !isForbiddenExecutionPlaneImport(key) {
				continue
			}
			if c.allow(RuleExecutionPlaneIsolation, pkg.RelDir, key, f.rel) {
				continue
			}
			c.violate(RuleExecutionPlaneIsolation, f.rel, imp.line, imp.path,
				"execution-plane packages must not import Hub control-plane/state packages; F10/F11: collaboration is Hub-only, the Hub owns metadata, the Node owns workspace and execution")
		}
	}
}

func lineOf(fset *token.FileSet, pos token.Pos) int {
	if fset == nil || !pos.IsValid() {
		return 0
	}
	return fset.Position(pos).Line
}

// checkF10 encodes the static F10 boundary from test/distributed/README.md. It
// runs whenever the module contains both the
// wire protocol and node packages (always true in this repository).
func (c *checker) checkF10() error {
	nw, hasWire := c.g.byRel["internal/nodewire"]
	node, hasNode := c.g.byRel["internal/node"]
	if !hasWire || !hasNode {
		return nil
	}
	wireFiles, err := c.g.files(nw)
	if err != nil {
		return err
	}
	nodeFiles, err := c.g.files(node)
	if err != nil {
		return err
	}
	var protocolFiles []*sourceFile
	if protoPkg, ok := c.g.byRel["internal/protocol"]; ok {
		protocolFiles, err = c.g.files(protoPkg)
		if err != nil {
			return err
		}
	}
	c.checkF10FrameTypes(wireFiles)
	c.checkF10AgentSpec(wireFiles, protocolFiles)
	c.checkF10NodeDial(nodeFiles)
	return nil
}

func stringConstValue(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return s, true
}

func (c *checker) checkF10FrameTypes(files []*sourceFile) {
	count := 0
	for _, f := range files {
		for _, decl := range f.ast.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range vs.Names {
					if !strings.HasPrefix(name.Name, "Type") {
						continue
					}
					if i >= len(vs.Values) {
						continue
					}
					val, ok := stringConstValue(vs.Values[i])
					if !ok {
						continue
					}
					count++
					line := lineOf(f.fset, name.Pos())
					if !frameTypePrefix.MatchString(val) {
						c.violate(RuleF10HubOnlyProtocol, f.rel, line, "",
							fmt.Sprintf("nodewire frame type %s=%q must be node.* (Node->Hub) or hub.* (Hub->Node)", name.Name, val))
						continue
					}
					if peerLikeFrameValue.MatchString(val) {
						c.violate(RuleF10HubOnlyProtocol, f.rel, line, "",
							fmt.Sprintf("nodewire frame type %s=%q exposes peer/node-to-node/relay semantics; F10 allows Hub-only collaboration", name.Name, val))
					}
				}
			}
		}
	}
	c.rep.Stats.F10FrameTypes = count
	if count == 0 {
		c.violate(RuleF10HubOnlyProtocol, "internal/nodewire/nodewire.go", 0, "",
			"no nodewire Type* string constants found; F10 frame-type check would be vacuous")
	}
}

// embeddedTypeRef resolves an embedded field's type reference to a package
// name and type name (unwrapping a pointer). Unqualified types belong to the
// declaring package.
func embeddedTypeRef(currentPkg string, expr ast.Expr) (pkg, name string) {
	switch e := expr.(type) {
	case *ast.StarExpr:
		return embeddedTypeRef(currentPkg, e.X)
	case *ast.Ident:
		return currentPkg, e.Name
	case *ast.SelectorExpr:
		if id, ok := e.X.(*ast.Ident); ok {
			return id.Name, e.Sel.Name
		}
	}
	return "", ""
}

type f10SpecStructDecl struct {
	file *sourceFile
	pkg  string
	st   *ast.StructType
}

func (c *checker) checkF10AgentSpec(files []*sourceFile, embeddedFiles []*sourceFile) {
	// Resolve embedded neutral DTO structs too (for example
	// internal/protocol.AgentSpec embedded by nodewire.AgentSpec), so the F10
	// "no node/peer address field" rule cannot be bypassed by embedding.
	decls := map[string]map[string]f10SpecStructDecl{}
	for _, f := range append(append([]*sourceFile{}, files...), embeddedFiles...) {
		pkg := f.ast.Name.Name
		if decls[pkg] == nil {
			decls[pkg] = map[string]f10SpecStructDecl{}
		}
		for _, d := range f.ast.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.TYPE {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok || st.Fields == nil {
					continue
				}
				decls[pkg][ts.Name.Name] = f10SpecStructDecl{file: f, pkg: pkg, st: st}
			}
		}
	}

	found := false
	visited := map[*ast.StructType]bool{}
	var inspect func(d f10SpecStructDecl)
	inspect = func(d f10SpecStructDecl) {
		if visited[d.st] {
			return
		}
		visited[d.st] = true
		for _, field := range d.st.Fields.List {
			names := make([]string, 0, len(field.Names))
			for _, name := range field.Names {
				names = append(names, name.Name)
			}
			if len(names) == 0 {
				_, embedded := embeddedTypeRef(d.pkg, field.Type)
				if embedded != "" {
					names = append(names, embedded)
				}
			}
			jsonName := ""
			if field.Tag != nil {
				if raw, err := strconv.Unquote(field.Tag.Value); err == nil {
					if tag := reflect.StructTag(raw).Get("json"); tag != "" {
						jsonName = strings.Split(tag, ",")[0]
					}
				}
			}
			bad := false
			for _, name := range names {
				if addressFieldPattern.MatchString(name) {
					bad = true
				}
			}
			if jsonName != "" && addressFieldPattern.MatchString(jsonName) {
				bad = true
			}
			if bad {
				label := strings.Join(names, ",")
				c.violate(RuleF10HubOnlyProtocol, d.file.rel, lineOf(d.file.fset, field.Pos()), "",
					fmt.Sprintf("nodewire.AgentSpec field %q (json %q) carries a node/peer address; F10 allows Hub-only routing", label, jsonName))
			}
			if len(field.Names) == 0 {
				pkg, typName := embeddedTypeRef(d.pkg, field.Type)
				if typName != "" {
					if pd, ok := decls[pkg][typName]; ok {
						inspect(pd)
					}
				}
			}
		}
	}

	for _, f := range files {
		ast.Inspect(f.ast, func(n ast.Node) bool {
			ts, ok := n.(*ast.TypeSpec)
			if !ok || ts.Name.Name != "AgentSpec" {
				return true
			}
			found = true
			st, ok := ts.Type.(*ast.StructType)
			if !ok || st.Fields == nil {
				return true
			}
			inspect(f10SpecStructDecl{file: f, pkg: f.ast.Name.Name, st: st})
			return true
		})
	}
	if !found {
		c.violate(RuleF10HubOnlyProtocol, "internal/nodewire/nodewire.go", 0, "",
			"nodewire.AgentSpec not found; F10 AgentSpec address check would be vacuous")
	}
}

type dialSite struct {
	file string
	line int
}

func (c *checker) checkF10NodeDial(files []*sourceFile) {
	var sites []dialSite
	for _, f := range files {
		wsNames := map[string]bool{"websocket": true}
		for _, imp := range f.imports {
			if imp.path == "github.com/coder/websocket" {
				wsNames[imp.local] = true
			}
		}
		ast.Inspect(f.ast, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || !wsNames[id.Name] || sel.Sel.Name != "Dial" {
				return true
			}
			sites = append(sites, dialSite{file: f.rel, line: lineOf(f.fset, call.Pos())})
			return true
		})
	}
	c.rep.Stats.F10NodeDials = len(sites)
	switch {
	case len(sites) == 0:
		c.violate(RuleF10HubOnlyProtocol, "internal/node/ws.go", 0, "",
			"internal/node must have exactly one outbound websocket.Dial derived from nodeWSURL(cfg.HubURL); found 0")
	case len(sites) > 1:
		for _, s := range sites {
			c.violate(RuleF10HubOnlyProtocol, s.file, s.line, "",
				fmt.Sprintf("internal/node has %d websocket.Dial calls; F10 allows exactly one outbound dial to the Hub's node WebSocket", len(sites)))
		}
	}

	var wsFile *sourceFile
	for _, f := range files {
		if f.rel == "internal/node/ws.go" {
			wsFile = f
			break
		}
	}
	if wsFile == nil {
		c.violate(RuleF10HubOnlyProtocol, "internal/node/ws.go", 0, "",
			"internal/node/ws.go not found; the single Hub WebSocket dial must be here")
		return
	}
	derived := false
	ast.Inspect(wsFile.ast, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		id, ok := call.Fun.(*ast.Ident)
		if !ok || id.Name != "nodeWSURL" || len(call.Args) != 1 {
			return true
		}
		sel, ok := call.Args[0].(*ast.SelectorExpr)
		if !ok {
			return true
		}
		x, ok := sel.X.(*ast.Ident)
		if ok && x.Name == "cfg" && sel.Sel.Name == "HubURL" {
			derived = true
		}
		return true
	})
	if !derived {
		c.violate(RuleF10HubOnlyProtocol, wsFile.rel, 0, "",
			"internal/node/ws.go must derive the node WebSocket URL from nodeWSURL(cfg.HubURL)")
	}
	if len(sites) == 1 && sites[0].file != wsFile.rel {
		c.violate(RuleF10HubOnlyProtocol, sites[0].file, sites[0].line, "",
			"the single internal/node websocket.Dial must be the Hub connection in internal/node/ws.go derived from nodeWSURL(cfg.HubURL)")
	}
}
