package node

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func codexModelsJSON(slugs ...string) string {
	var b strings.Builder
	b.WriteString(`{"models":[`)
	for i, s := range slugs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`{"slug":` + strconv.Quote(s) + `}`)
	}
	b.WriteString(`]}`)
	return b.String()
}

// setupCodexStub writes a fake `codex` executable into a temp dir and makes it
// the only PATH entry so LookPath resolves the stub (or nothing, for the
// not-found case).
func setupCodexStub(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	body := "#!/bin/sh\n" + script
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(body), 0o755); err != nil {
		t.Fatalf("write codex stub: %v", err)
	}
	t.Setenv("PATH", dir)
	return dir
}

func TestParseCodexModels(t *testing.T) {
	var many []string
	for i := 0; i < modelsMaxModels+7; i++ {
		many = append(many, fmt.Sprintf("model-%d", i))
	}

	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{
			name: "multiple slugs",
			raw:  `{"models":[{"slug":"gpt-5"},{"slug":"gpt-5-codex"}]}`,
			want: []string{"gpt-5", "gpt-5-codex"},
		},
		{
			name: "duplicates dedupe preserving order",
			raw:  `{"models":[{"slug":"b"},{"slug":"a"},{"slug":"b"},{"slug":"c"},{"slug":"a"}]}`,
			want: []string{"b", "a", "c"},
		},
		{
			name: "empty and invalid items ignored",
			raw:  `{"models":[{"slug":""},{"slug":"   "},{},{"slug":123},{"slug":"ok"},"not-an-object",null]}`,
			want: []string{"ok"},
		},
		{
			name: "slugs trimmed",
			raw:  `{"models":[{"slug":"  model-a  "}]}`,
			want: []string{"model-a"},
		},
		{
			name: "non json",
			raw:  `not json at all`,
			want: nil,
		},
		{
			name: "empty input",
			raw:  ``,
			want: nil,
		},
		{
			name: "top level array",
			raw:  `[]`,
			want: nil,
		},
		{
			name: "missing models field",
			raw:  `{}`,
			want: nil,
		},
		{
			name: "truncates to max",
			raw:  codexModelsJSON(many...),
			want: many[:modelsMaxModels],
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseCodexModels(tc.raw)
			if len(got) != len(tc.want) {
				t.Fatalf("parseCodexModels len = %d (%v), want %d (%v)", len(got), got, len(tc.want), tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("parsed[%d] = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestProbeCodexModelsSuccess(t *testing.T) {
	argsFile := filepath.Join(t.TempDir(), "args.txt")
	setupCodexStub(t, "printf '%s\\n' \"$@\" > "+argsFile+"\n"+
		`echo '{"models":[{"slug":"a"},{"slug":"b"}]}'`+"\n")

	res := probeCodexModels(context.Background())
	if res.Status != modelsStatusOK {
		t.Fatalf("status = %q, want ok (error %q)", res.Status, res.Error)
	}
	if res.Error != "" {
		t.Fatalf("error = %q on success, want empty", res.Error)
	}
	if len(res.Models) != 2 || res.Models[0] != "a" || res.Models[1] != "b" {
		t.Fatalf("models = %v, want [a b]", res.Models)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatalf("read args file: %v", err)
	}
	if got := strings.TrimSpace(string(args)); got != "debug\nmodels" {
		t.Fatalf("codex args = %q, want debug models", got)
	}
}

func TestProbeCodexModelsFailures(t *testing.T) {
	leaks := []string{"secret-token", "leaked-output", "/Users", "/root"}
	cases := []struct {
		name    string
		script  string
		notPut  string // substring expected in Error
		noCodex bool
	}{
		{
			name: "nonzero exit is sanitized",
			script: `echo '{"models":[{"slug":"leaked-output"}]}'` + "\n" +
				"echo 'secret-token=/Users/me/.codex/config.toml boom' >&2\n" +
				"exit 3\n",
			notPut: "failed",
		},
		{
			name:   "non json output",
			script: `echo 'this is not json'` + "\n",
			notPut: "no models",
		},
		{
			name:   "empty models",
			script: `echo '{"models":[]}'` + "\n",
			notPut: "no models",
		},
		{
			name:    "codex not found",
			noCodex: true,
			notPut:  "not found",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.noCodex {
				t.Setenv("PATH", t.TempDir())
			} else {
				setupCodexStub(t, tc.script)
			}
			res := probeCodexModels(context.Background())
			if res.Status != modelsStatusError {
				t.Fatalf("status = %q, want error", res.Status)
			}
			if res.Error == "" {
				t.Fatal("error is empty, want non-empty")
			}
			if strings.ContainsAny(res.Error, "\r\n") {
				t.Fatalf("error is not single-line: %q", res.Error)
			}
			if len(res.Error) > modelsMaxErrorLen {
				t.Fatalf("error len = %d, want <= %d: %q", len(res.Error), modelsMaxErrorLen, res.Error)
			}
			if !strings.Contains(res.Error, tc.notPut) {
				t.Fatalf("error = %q, want substring %q", res.Error, tc.notPut)
			}
			for _, leak := range leaks {
				if strings.Contains(res.Error, leak) {
					t.Fatalf("error leaked %q: %q", leak, res.Error)
				}
			}
			if len(res.Models) != 0 {
				t.Fatalf("models = %v on failure, want empty", res.Models)
			}
		})
	}
}
