package architecture

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	root := filepath.Clean(filepath.Join(wd, "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repo root %s has no go.mod: %v", root, err)
	}
	return root
}

func fixtureRoot(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(repoRoot(t), "test", "architecture", "testdata", "fixtures", name)
}

func formatViolations(vs []Violation) string {
	if len(vs) == 0 {
		return "  (none)"
	}
	lines := make([]string, 0, len(vs))
	for _, v := range vs {
		lines = append(lines, "  "+v.String())
	}
	return strings.Join(lines, "\n")
}

func TestRepositoryBoundaries(t *testing.T) {
	root := repoRoot(t)
	rep, err := Check(root)
	if err != nil {
		t.Fatalf("Check(%s): %v", root, err)
	}
	if len(rep.Violations) != 0 {
		t.Fatalf("current repository violates G2 architecture boundaries (%d):\n%s",
			len(rep.Violations), formatViolations(rep.Violations))
	}

	st := rep.Stats
	if st.AnalyzedPackages == 0 || st.DomainPackages == 0 || st.ControlPlanePackages == 0 || st.ExecutionPlanePackages == 0 {
		t.Fatalf("boundary check would be vacuous: %+v", st)
	}
	if got := st.DomainPackages + st.ControlPlanePackages + st.ExecutionPlanePackages; got != st.AnalyzedPackages {
		t.Fatalf("not every analyzed package was classified: classified=%d analyzed=%d", got, st.AnalyzedPackages)
	}
	if st.OutOfScopePackages == 0 {
		t.Error("expected at least one out-of-scope package (e.g. test/architecture) to be counted explicitly")
	}
	if st.F10FrameTypes < 8 {
		t.Errorf("F10 frame-type check observed only %d nodewire types; expected the full protocol surface (>=8)", st.F10FrameTypes)
	}
	if st.F10NodeDials != 1 {
		t.Errorf("F10 dial check observed %d internal/node websocket.Dial calls; expected exactly 1", st.F10NodeDials)
	}

	// Every reviewed allowance must still match a real edge: the allowlist is
	// narrow by construction, so a stale entry is a finding to remove/update.
	used := map[string]int{}
	for _, u := range rep.AppliedAllowances {
		used[u.ID] = u.Count
	}
	for _, a := range rep.Allowances {
		if used[a.ID] == 0 {
			t.Errorf("allowance %s is stale: no current edge matches %s %s -> %s (file %q)",
				a.ID, a.Rule, a.From, a.Import, a.File)
		}
	}
	if len(used) != len(rep.Allowances) {
		t.Errorf("applied allowance count = %d, want %d", len(used), len(rep.Allowances))
	}

	t.Logf("analyzed=%d domain=%d control-plane=%d execution-plane=%d out-of-scope=%d; F10 frames=%d dials=%d; %d allowances all applied",
		st.AnalyzedPackages, st.DomainPackages, st.ControlPlanePackages, st.ExecutionPlanePackages,
		st.OutOfScopePackages, st.F10FrameTypes, st.F10NodeDials, len(rep.Allowances))
}

func TestAllowancesAreDocumented(t *testing.T) {
	root := repoRoot(t)
	list := Allowances()
	if err := ValidateAllowances(list); err != nil {
		t.Fatalf("invalid allowlist: %v", err)
	}
	for _, a := range list {
		if strings.TrimSpace(a.Reason) == "" || strings.TrimSpace(a.Owner) == "" {
			t.Errorf("%s: every allowance needs a reason and an owner", a.ID)
		}
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(a.From))); err != nil || !info.IsDir() {
			t.Errorf("%s: importing package directory %q missing: %v", a.ID, a.From, err)
		}
		if strings.HasPrefix(a.Import, "internal/") {
			if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(a.Import))); err != nil || !info.IsDir() {
				t.Errorf("%s: imported package directory %q missing: %v", a.ID, a.Import, err)
			}
		}
		if a.File != "" {
			abs := filepath.Join(root, filepath.FromSlash(a.File))
			info, err := os.Stat(abs)
			if err != nil || info.IsDir() {
				t.Errorf("%s: allowed file %q missing: %v", a.ID, a.File, err)
			}
			if filepath.ToSlash(filepath.Dir(a.File)) != a.From {
				t.Errorf("%s: file %q is not inside the allowed importing package %q", a.ID, a.File, a.From)
			}
		}
	}
}

func TestValidateAllowancesRejectsIncompleteEntry(t *testing.T) {
	base := Allowances()[0]
	cases := []struct {
		name   string
		mutate func(*Allowance)
	}{
		{"missing-id", func(a *Allowance) { a.ID = "" }},
		{"missing-rule", func(a *Allowance) { a.Rule = "" }},
		{"unknown-rule", func(a *Allowance) { a.Rule = "not-a-rule" }},
		{"missing-from", func(a *Allowance) { a.From = "" }},
		{"missing-import", func(a *Allowance) { a.Import = "" }},
		{"missing-reason", func(a *Allowance) { a.Reason = " " }},
		{"missing-owner", func(a *Allowance) { a.Owner = "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := base
			tc.mutate(&a)
			if err := ValidateAllowances([]Allowance{a}); err == nil {
				t.Errorf("ValidateAllowances accepted an incomplete allowance: %+v", a)
			}
		})
	}
}

type wantViolation struct {
	Rule           string
	File           string
	ImportContains string
}

func TestBoundaryFixtures(t *testing.T) {
	cases := []struct {
		name            string
		legal           bool
		want            []wantViolation
		exactViolations int // -1 means no exact-count assertion
	}{
		{
			name:  "legal",
			legal: true,
		},
		{
			name: "bad-domain-import",
			want: []wantViolation{
				{RuleDomainIsolation, "internal/domain/work/bad.go", "internal/app"},
				{RuleDomainIsolation, "internal/domain/work/bad.go", "internal/hub"},
				{RuleDomainIsolation, "internal/domain/work/bad.go", "internal/infra/sqlite"},
				{RuleDomainIsolation, "internal/domain/work/bad.go", "internal/runtime/adapters/claude"},
				{RuleDomainIsolation, "internal/domain/work/bad_test.go", "internal/infra/sqlite"},
			},
			exactViolations: 5,
		},
		{
			name: "bad-control-plane-call",
			want: []wantViolation{
				{RuleControlPlaneNoExec, "internal/app/bad.go", "os/exec"},
				{RuleControlPlaneNoExecution, "internal/app/bad.go", "internal/node"},
				{RuleControlPlaneNoExecution, "internal/app/bad.go", "internal/runtime/adapters/claude"},
				{RuleControlPlanePortSymbols, "internal/app/bad_port.go", ""},
				{RuleControlPlaneNoExec, "internal/hub/bad.go", "os/exec"},
				{RuleControlPlaneNoExecution, "internal/hub/bad.go", "internal/node"},
				{RuleControlPlaneNoExec, "cmd/agent-groups/other.go", "os/exec"},
				{RuleControlPlaneNoExecution, "cmd/agent-groups/other.go", "internal/node"},
			},
			exactViolations: 8,
		},
		{
			name: "bad-f10-boundary",
			want: []wantViolation{
				{RuleF10HubOnlyProtocol, "internal/nodewire/nodewire.go", ""},
				{RuleF10HubOnlyProtocol, "internal/protocol/protocol.go", ""},
				{RuleF10HubOnlyProtocol, "internal/node/extra.go", ""},
				{RuleF10HubOnlyProtocol, "internal/node/ws.go", ""},
				{RuleExecutionPlaneIsolation, "internal/node/ws.go", "internal/hub"},
			},
			exactViolations: 6,
		},
		{
			name: "bad-f11-execution-plane",
			want: []wantViolation{
				{RuleExecutionPlaneIsolation, "internal/node/node.go", "internal/app"},
				{RuleExecutionPlaneIsolation, "internal/node/node.go", "internal/domain/work"},
				{RuleExecutionPlaneIsolation, "internal/node/node.go", "internal/hub"},
				{RuleExecutionPlaneIsolation, "internal/node/node.go", "internal/infra/sqlite"},
			},
			exactViolations: 4,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := fixtureRoot(t, tc.name)
			rep, err := Check(root)
			if err != nil {
				t.Fatalf("Check(%s): %v", root, err)
			}
			if tc.legal {
				if len(rep.Violations) != 0 {
					t.Fatalf("legal fixture must pass but got %d violation(s):\n%s",
						len(rep.Violations), formatViolations(rep.Violations))
				}
				if len(rep.AppliedAllowances) != len(rep.Allowances) {
					t.Errorf("legal fixture must exercise every documented allowance: applied=%d total=%d",
						len(rep.AppliedAllowances), len(rep.Allowances))
				}
				if rep.Stats.F10NodeDials != 1 {
					t.Errorf("legal fixture F10 node dials = %d, want 1", rep.Stats.F10NodeDials)
				}
				if rep.Stats.F10FrameTypes != 2 {
					t.Errorf("legal fixture F10 frame types = %d, want 2", rep.Stats.F10FrameTypes)
				}
				return
			}

			if len(rep.Violations) == 0 {
				t.Fatalf("illegal fixture %s produced no violations; the guard would not catch it", tc.name)
			}
			for _, v := range rep.Violations {
				if v.Rule == "" || v.File == "" {
					t.Errorf("violation must name a file and a rule: %q", v.String())
				}
				s := v.String()
				if !strings.Contains(s, "rule "+v.Rule) || !strings.Contains(s, v.File) {
					t.Errorf("violation string must locate file and rule: %q", s)
				}
			}
			for _, w := range tc.want {
				found := false
				for _, v := range rep.Violations {
					if v.Rule == w.Rule && v.File == w.File && strings.Contains(v.Import, w.ImportContains) {
						found = true
						break
					}
				}
				if !found {
					t.Errorf("missing violation rule=%s file=%s import contains %q; got:\n%s",
						w.Rule, w.File, w.ImportContains, formatViolations(rep.Violations))
				}
			}
			if tc.exactViolations >= 0 && len(rep.Violations) != tc.exactViolations {
				t.Errorf("expected exactly %d violation(s), got %d:\n%s",
					tc.exactViolations, len(rep.Violations), formatViolations(rep.Violations))
			}
		})
	}
}

func snapshotTree(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			fmt.Fprintf(&b, "D %s\n", rel)
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		fmt.Fprintf(&b, "F %s %s\n", rel, hex.EncodeToString(sum[:]))
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return b.String()
}

func TestCheckDoesNotModifyFixture(t *testing.T) {
	root := fixtureRoot(t, "legal")
	before := snapshotTree(t, root)
	if _, err := Check(root); err != nil {
		t.Fatalf("Check(%s): %v", root, err)
	}
	after := snapshotTree(t, root)
	if before != after {
		t.Errorf("Check modified fixture module %s; architecture checks must be read-only", root)
	}
}
