package app

import (
	"context"
	"testing"

	"agent-groups/internal/domain/shared"
)

func TestBuildAgentSpecIncludesPerAgentGitIdentity(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leader1, _, _ := env.createLeader("周")
	leader2, _, _ := env.createLeader("李")

	spec1, err := env.app.buildAgentSpec(ctx, env.agent(leader1))
	if err != nil {
		t.Fatalf("buildAgentSpec leader1: %v", err)
	}
	spec2, err := env.app.buildAgentSpec(ctx, env.agent(leader2))
	if err != nil {
		t.Fatalf("buildAgentSpec leader2: %v", err)
	}
	wantEmail1 := leader1 + "@agents.local"
	wantEmail2 := leader2 + "@agents.local"
	for key, want := range map[string]string{
		"GIT_AUTHOR_NAME":     "周",
		"GIT_COMMITTER_NAME":  "周",
		"GIT_AUTHOR_EMAIL":    wantEmail1,
		"GIT_COMMITTER_EMAIL": wantEmail1,
	} {
		if got := spec1.Env[key]; got != want {
			t.Fatalf("spec1.Env[%s] = %q, want %q", key, got, want)
		}
	}
	if spec2.Env["GIT_AUTHOR_EMAIL"] != wantEmail2 || spec1.Env["GIT_AUTHOR_EMAIL"] == spec2.Env["GIT_AUTHOR_EMAIL"] {
		t.Fatalf("git emails not unique: %q vs %q", spec1.Env["GIT_AUTHOR_EMAIL"], spec2.Env["GIT_AUTHOR_EMAIL"])
	}
	if !isASCII(wantEmail1) {
		t.Fatalf("git email %q is not ASCII", wantEmail1)
	}

	wire, err := specToWire(spec1)
	if err != nil {
		t.Fatalf("specToWire: %v", err)
	}
	if wire.GitAuthorName != "周" || wire.GitAuthorEmail != wantEmail1 ||
		wire.GitCommitterName != "周" || wire.GitCommitterEmail != wantEmail1 {
		t.Fatalf("wire git identity = %q/%q/%q/%q", wire.GitAuthorName, wire.GitAuthorEmail, wire.GitCommitterName, wire.GitCommitterEmail)
	}
}

func TestAgentGitIdentityFallsBackToID(t *testing.T) {
	name, email := agentGitIdentity(shared.Agent{ID: "agent-empty-name"})
	if name != "agent-empty-name" || email != "agent-empty-name@agents.local" {
		t.Fatalf("fallback identity = %q <%s>", name, email)
	}
	name2, email2 := agentGitIdentity(shared.Agent{ID: "agent-2", Name: " 小周 "})
	if name2 != "小周" || email2 != "agent-2@agents.local" {
		t.Fatalf("named identity = %q <%s>", name2, email2)
	}
	for _, tc := range []struct {
		name      string
		agent     shared.Agent
		wantName  string
		wantEmail string
	}{
		{name: "blank id and name", agent: shared.Agent{ID: "  ", Name: "  "}, wantName: "agent", wantEmail: "agent@agents.local"},
		{name: "missing id", agent: shared.Agent{}, wantName: "agent", wantEmail: "agent@agents.local"},
		{name: "named row without id", agent: shared.Agent{Name: " 小周 "}, wantName: "小周", wantEmail: "agent@agents.local"},
	} {
		gotName, gotEmail := agentGitIdentity(tc.agent)
		if gotName != tc.wantName || gotEmail != tc.wantEmail {
			t.Fatalf("%s: identity = %q <%s>, want %q <%s>", tc.name, gotName, gotEmail, tc.wantName, tc.wantEmail)
		}
	}
}

func TestRenameTakesEffectOnRestartSpec(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()
	leaderID, _, _ := env.createLeader("旧名字")

	if _, err := env.app.StartAgent(ctx, leaderID); err != nil {
		t.Fatalf("StartAgent: %v", err)
	}
	before, ok := env.rt.spawnSpecFor(leaderID)
	if !ok {
		t.Fatalf("no initial spawn spec")
	}
	if got := before.Env["GIT_AUTHOR_NAME"]; got != "旧名字" {
		t.Fatalf("initial GIT_AUTHOR_NAME = %q, want 旧名字", got)
	}

	detail, err := env.app.UpdateAgentConfig(ctx, leaderID, []byte(`{"name":"新名字"}`))
	if err != nil {
		t.Fatalf("UpdateAgentConfig rename: %v", err)
	}
	if detail.Agent.Name != "新名字" {
		t.Fatalf("renamed agent name = %q, want 新名字", detail.Agent.Name)
	}
	// Saving the display name updates the row only; the running process keeps
	// its old env until the restart prompted by the UI.
	if got := env.rt.spawnCountFor(leaderID); got != 1 {
		t.Fatalf("rename should not respawn running agent; spawn count = %d", got)
	}

	if _, err := env.app.RestartAgent(ctx, shared.BossMemberID, leaderID); err != nil {
		t.Fatalf("RestartAgent: %v", err)
	}
	after, ok := env.rt.spawnSpecFor(leaderID)
	if !ok {
		t.Fatalf("no spawn spec after restart")
	}
	wantEmail := leaderID + "@agents.local"
	for key, want := range map[string]string{
		"GIT_AUTHOR_NAME":     "新名字",
		"GIT_COMMITTER_NAME":  "新名字",
		"GIT_AUTHOR_EMAIL":    wantEmail,
		"GIT_COMMITTER_EMAIL": wantEmail,
	} {
		if got := after.Env[key]; got != want {
			t.Fatalf("restarted spec Env[%s] = %q, want %q", key, got, want)
		}
	}
}

func isASCII(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}
