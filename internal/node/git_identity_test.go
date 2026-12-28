package node

import (
	"encoding/json"
	"testing"

	"agent-groups/internal/nodewire"
	"agent-groups/internal/protocol"
)

func TestNodeRuntimeSpecCarriesGitIdentityEnv(t *testing.T) {
	exec, _ := newExecutorForTest(t)
	payload, err := json.Marshal(nodewire.AgentStart{
		CommandID: "cmd-git-id", AgentID: "agent-git-id",
		Spec: nodewire.AgentSpec{
			AgentSpec: protocol.AgentSpec{
				AgentID: "agent-git-id",
				Runtime: "fake",
			},
			Token:             "tok-git-id",
			GitAuthorName:     "小周",
			GitAuthorEmail:    "agent-git-id@agents.local",
			GitCommitterName:  "小周",
			GitCommitterEmail: "agent-git-id@agents.local",
		},
	})
	if err != nil {
		t.Fatalf("marshal AgentStart: %v", err)
	}
	var decoded nodewire.AgentStart
	if err := json.Unmarshal(payload, &decoded); err != nil {
		t.Fatalf("unmarshal AgentStart: %v", err)
	}
	rspec, code, err := exec.runtimeSpec(decoded.Spec)
	if err != nil || code != "" {
		t.Fatalf("runtimeSpec: code=%q err=%v", code, err)
	}
	for key, want := range map[string]string{
		"GIT_AUTHOR_NAME":     "小周",
		"GIT_AUTHOR_EMAIL":    "agent-git-id@agents.local",
		"GIT_COMMITTER_NAME":  "小周",
		"GIT_COMMITTER_EMAIL": "agent-git-id@agents.local",
		"AG_AGENT_TOKEN":      "tok-git-id",
	} {
		if got := rspec.Env[key]; got != want {
			t.Fatalf("runtime spec Env[%s] = %q, want %q", key, got, want)
		}
	}
}

func TestNodeRuntimeSpecCommitterFallsBackToAuthor(t *testing.T) {
	exec, _ := newExecutorForTest(t)
	rspec, code, err := exec.runtimeSpec(nodewire.AgentSpec{
		AgentSpec: protocol.AgentSpec{
			AgentID: "agent-git-fallback",
			Runtime: "fake",
		},
		Token:          "tok-git-fallback",
		GitAuthorName:  "小周",
		GitAuthorEmail: "agent-git-fallback@agents.local",
	})
	if err != nil || code != "" {
		t.Fatalf("runtimeSpec: code=%q err=%v", code, err)
	}
	for key, want := range map[string]string{
		"GIT_AUTHOR_NAME":     "小周",
		"GIT_AUTHOR_EMAIL":    "agent-git-fallback@agents.local",
		"GIT_COMMITTER_NAME":  "小周",
		"GIT_COMMITTER_EMAIL": "agent-git-fallback@agents.local",
	} {
		if got := rspec.Env[key]; got != want {
			t.Fatalf("runtime spec Env[%s] = %q, want %q", key, got, want)
		}
	}
}
