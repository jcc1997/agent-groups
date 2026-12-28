package architecture

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// runInterpolation is one ${{ ... }} expression found inside a workflow's
// run: script. GitHub substitutes expressions before the shell sees the script,
// so untrusted contexts (github.*, inputs.*, steps.*, env.*, ...) can inject
// arbitrary shell syntax. Step values must be passed through env: instead
// (ENG-01).
type runInterpolation struct {
	File    string
	Step    string
	Line    int
	Expr    string
	Snippet string
}

// findRunInterpolations parses one workflow YAML document and reports every
// expression inside a run: scalar. It is deliberately independent of the
// specific workflow so any new workflow is covered by the same rule.
func findRunInterpolations(file string, data []byte) ([]runInterpolation, int, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, 0, fmt.Errorf("parse %s: %w", file, err)
	}
	var findings []runInterpolation
	runScripts := 0
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n == nil {
			return
		}
		if n.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(n.Content); i += 2 {
				key, val := n.Content[i], n.Content[i+1]
				if key.Kind == yaml.ScalarNode && key.Value == "run" && val.Kind == yaml.ScalarNode {
					runScripts++
					for _, expr := range extractExpressions(val.Value) {
						findings = append(findings, runInterpolation{
							File:    file,
							Step:    stepName(n),
							Line:    val.Line,
							Expr:    expr,
							Snippet: val.Value,
						})
					}
				}
				walk(val)
			}
			return
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(&root)
	return findings, runScripts, nil
}

func stepName(mapping *yaml.Node) string {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key, val := mapping.Content[i], mapping.Content[i+1]
		if key.Kind == yaml.ScalarNode && key.Value == "name" && val.Kind == yaml.ScalarNode {
			return val.Value
		}
	}
	return "(unnamed step)"
}

// extractExpressions returns every ${{ ... }} body found in s, including
// malformed/unclosed openers so a truncated expression cannot slip through.
func extractExpressions(s string) []string {
	var out []string
	for {
		start := strings.Index(s, "${{")
		if start < 0 {
			return out
		}
		rest := s[start+3:]
		end := strings.Index(rest, "}}")
		if end < 0 {
			out = append(out, strings.TrimSpace(rest))
			return out
		}
		out = append(out, strings.TrimSpace(rest[:end]))
		s = rest[end+2:]
	}
}

func TestWorkflowsDoNotInterpolateExpressionsIntoRun(t *testing.T) {
	root := repoRoot(t)
	workflowDir := filepath.Join(root, ".github", "workflows")
	entries, err := os.ReadDir(workflowDir)
	if err != nil {
		t.Fatalf("read %s: %v", workflowDir, err)
	}
	var files []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := filepath.Ext(e.Name())
		if ext == ".yml" || ext == ".yaml" {
			files = append(files, filepath.Join(workflowDir, e.Name()))
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		t.Fatalf("no workflow files found under %s; the guard would be vacuous", workflowDir)
	}

	totalRunScripts := 0
	var violations []runInterpolation
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		findings, runScripts, err := findRunInterpolations(file, data)
		if err != nil {
			t.Fatalf("%v", err)
		}
		totalRunScripts += runScripts
		violations = append(violations, findings...)
	}
	if totalRunScripts == 0 {
		t.Fatalf("scanned %d workflow file(s) but found no run: scripts; the guard would be vacuous", len(files))
	}
	if len(violations) != 0 {
		var b strings.Builder
		for _, v := range violations {
			rel, err := filepath.Rel(root, v.File)
			if err != nil {
				rel = v.File
			}
			fmt.Fprintf(&b, "\n  %s:%d step %q interpolates ${{ %s }} in run:; pass it via env: and quote/validate it in shell",
				filepath.ToSlash(rel), v.Line, v.Step, v.Expr)
		}
		t.Fatalf("workflow run: scripts must not contain ${{ }} expressions (ENG-01):%s", b.String())
	}
	t.Logf("checked %d workflow file(s), %d run: script(s): no ${{ }} interpolation", len(files), totalRunScripts)
}

func TestFindRunInterpolationsDetectsBadWorkflow(t *testing.T) {
	bad := []byte(`name: sample
on: workflow_dispatch
jobs:
  release:
    runs-on: ubuntu-latest
    steps:
      - name: Unsafe
        run: |
          V="${{ inputs.version }}"
      - name: Also unsafe
        run: echo "${{ github.ref_name }}"
      - name: Safe
        env:
          VERSION: ${{ inputs.version }}
        run: echo "$VERSION"
`)
	findings, runScripts, err := findRunInterpolations("bad.yml", bad)
	if err != nil {
		t.Fatalf("findRunInterpolations: %v", err)
	}
	if runScripts != 3 {
		t.Fatalf("runScripts = %d, want 3", runScripts)
	}
	if len(findings) != 2 {
		t.Fatalf("findings = %d, want 2: %+v", len(findings), findings)
	}
	if findings[0].Step != "Unsafe" || findings[0].Expr != "inputs.version" {
		t.Errorf("first finding = %+v, want step Unsafe expr inputs.version", findings[0])
	}
	if findings[1].Step != "Also unsafe" || findings[1].Expr != "github.ref_name" {
		t.Errorf("second finding = %+v, want step Also unsafe expr github.ref_name", findings[1])
	}
	for _, f := range findings {
		if f.Line <= 0 {
			t.Errorf("finding has no source line: %+v", f)
		}
	}
}
