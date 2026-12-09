package adapters_test

import (
	"strings"
	"testing"

	"agent-groups/internal/runtime/adapters"
)

func TestRuntimeFlagParsing(t *testing.T) {
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--runtime", "codex", "--config", "/tmp/x.json"}, "codex"},
		{[]string{"--config", "/tmp/x.json", "--runtime", "claude"}, "claude"},
		{[]string{"--runtime=pi", "--config=/tmp/x.json"}, "pi"},
		{[]string{"--config", "/tmp/x.json"}, ""},
	}
	for _, tc := range cases {
		if got := adapters.Runtime(tc.args); got != tc.want {
			t.Fatalf("Runtime(%v) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestRunRejectsDSHAndUnknownRuntimes(t *testing.T) {
	err := adapters.Run([]string{"--runtime", "dsh", "--config", "/tmp/x.json"})
	if err == nil || !strings.Contains(err.Error(), "unix socket") {
		t.Fatalf("dsh dispatch error = %v, want an explanation that DSH uses the hub socket", err)
	}
	err = adapters.Run([]string{"--runtime", "bogus", "--config", "/tmp/x.json"})
	if err == nil || !strings.Contains(err.Error(), "unsupported runtime") {
		t.Fatalf("unknown runtime error = %v", err)
	}
	err = adapters.Run([]string{"--config", "/tmp/x.json"})
	if err == nil || !strings.Contains(err.Error(), "--runtime is required") {
		t.Fatalf("missing runtime error = %v", err)
	}
}

func TestSupportedRuntimeNames(t *testing.T) {
	for _, name := range []string{adapters.RuntimeCodex, adapters.RuntimeClaude, adapters.RuntimePi} {
		if name == "" {
			t.Fatalf("empty runtime constant")
		}
	}
	if adapters.RuntimeDSH != "dsh" {
		t.Fatalf("RuntimeDSH = %q", adapters.RuntimeDSH)
	}
}
