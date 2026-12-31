package app

import (
	"context"
	"strings"
	"testing"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/platform/names"
)

func TestCreateLeaderGeneratesSlugIDAndDisplayName(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()

	result, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Runtime: shared.RuntimeDSH, Model: "m", Provider: "p",
	})
	if err != nil {
		t.Fatalf("CreateLeader without name: %v", err)
	}
	if !names.ValidSlug(result.Agent.ID) {
		t.Fatalf("agent id %q is not a slug", result.Agent.ID)
	}
	if result.Agent.Name != names.DisplayName(result.Agent.ID) {
		t.Fatalf("derived name = %q, want %q", result.Agent.Name, names.DisplayName(result.Agent.ID))
	}
	if !strings.Contains(result.Agent.Name, " ") {
		t.Fatalf("derived display name %q is not two-word title case", result.Agent.Name)
	}
	if result.Token == "" || result.RoomID == "" {
		t.Fatalf("incomplete create result: %+v", result)
	}
	detail, err := env.app.GetAgentDetail(ctx, result.Agent.ID)
	if err != nil || detail.Agent.ID != result.Agent.ID || detail.RoomID != result.RoomID {
		t.Fatalf("detail by slug id: %+v err=%v", detail, err)
	}
	// Room title/display use the derived display name.
	room, found, err := env.store.GetRoom(ctx, result.RoomID)
	if err != nil || !found || !strings.Contains(room.Title, result.Agent.Name) {
		t.Fatalf("leader room title = %q err=%v", room.Title, err)
	}

	// Explicit name wins (trimmed) and ids stay generated slugs.
	explicit, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Name: "  周  ", Runtime: shared.RuntimeDSH, Model: "m", Provider: "p",
	})
	if err != nil {
		t.Fatalf("CreateLeader with name: %v", err)
	}
	if explicit.Agent.Name != "周" {
		t.Fatalf("explicit name = %q", explicit.Agent.Name)
	}
	if explicit.Agent.ID == result.Agent.ID {
		t.Fatalf("duplicate agent id %q", explicit.Agent.ID)
	}

	// Duplicate avoidance across many unnamed creations.
	seen := map[string]bool{result.Agent.ID: true, explicit.Agent.ID: true}
	for i := 0; i < 20; i++ {
		created, cerr := env.app.CreateLeader(ctx, shared.CreateAgentInput{
			Runtime: shared.RuntimeDSH, Model: "m", Provider: "p",
		})
		if cerr != nil {
			t.Fatalf("generated leader %d: %v", i, cerr)
		}
		if !names.ValidSlug(created.Agent.ID) || seen[created.Agent.ID] {
			t.Fatalf("generated id not unique/slug: %q", created.Agent.ID)
		}
		seen[created.Agent.ID] = true
		if created.Agent.Name != names.DisplayName(created.Agent.ID) {
			t.Fatalf("generated display = %q for %q", created.Agent.Name, created.Agent.ID)
		}
	}
}

func TestCreateNiumaGeneratesSlugIDAndDisplayName(t *testing.T) {
	env := newAppEnv(t)
	leaderID, _, _ := env.createLeader("周")

	created, toolErr := env.callTool(leaderID, "worker_spawn", map[string]any{"runtime": "fake"})
	if toolErr != nil {
		t.Fatalf("worker_spawn without name: %v", toolErr)
	}
	agentMap := created.(map[string]any)["agent"].(map[string]any)
	niumaID := agentMap["id"].(string)
	if !names.ValidSlug(niumaID) {
		t.Fatalf("niuma id %q is not a slug", niumaID)
	}
	if agentMap["name"] != names.DisplayName(niumaID) {
		t.Fatalf("niuma derived name = %v, want %q", agentMap["name"], names.DisplayName(niumaID))
	}

	// Explicit niuma name is preserved.
	explicit, toolErr := env.callTool(leaderID, "worker_spawn", map[string]any{"name": "开发一号", "runtime": "fake"})
	if toolErr != nil {
		t.Fatalf("worker_spawn with name: %v", toolErr)
	}
	explicitAgent := explicit.(map[string]any)["agent"].(map[string]any)
	if explicitAgent["name"] != "开发一号" || !names.ValidSlug(explicitAgent["id"].(string)) {
		t.Fatalf("explicit niuma = %v", explicitAgent)
	}

	// Blank name behaves like omitted: generator derives slug + display name.
	blank, toolErr := env.callTool(leaderID, "worker_spawn", map[string]any{"name": "   ", "runtime": "fake"})
	if toolErr != nil {
		t.Fatalf("worker_spawn with blank name: %v", toolErr)
	}
	blankAgent := blank.(map[string]any)["agent"].(map[string]any)
	blankID := blankAgent["id"].(string)
	if !names.ValidSlug(blankID) || blankAgent["name"] != names.DisplayName(blankID) {
		t.Fatalf("blank-name niuma = id:%q name:%v, want slug + %q", blankID, blankAgent["name"], names.DisplayName(blankID))
	}

	// Oversized explicit name is rejected before creating an agent.
	if _, toolErr := env.callTool(leaderID, "worker_spawn", map[string]any{
		"name": strings.Repeat("x", 121), "runtime": "fake",
	}); toolErr == nil || toolErr.Code != shared.CodeBadArg {
		t.Fatalf("oversized niuma name: want BAD_ARG, got %v", toolErr)
	}
}

// TestAgentNamingAgentCreateMCPWithoutNameUsesInternalNames covers #20 T1: CoS
// agent_create (role=leader and role=niuma) without name generates a valid slug
// id and derives the display name by the same rule as SuggestAgentName
// (/api/v1/agents/name-suggestion); an explicit name is still preserved.
func TestAgentNamingAgentCreateMCPWithoutNameUsesInternalNames(t *testing.T) {
	e := newM7Env(t)
	secID, _ := e.seedCoS()

	// /api/v1/agents/name-suggestion rule: valid slug + DisplayName(slug).
	suggestion, err := e.app.SuggestAgentName(e.ctx)
	if err != nil {
		t.Fatalf("SuggestAgentName: %v", err)
	}
	if !names.ValidSlug(suggestion.Slug) || suggestion.Name != names.DisplayName(suggestion.Slug) {
		t.Fatalf("SuggestAgentName = %+v, want valid slug with name == DisplayName(slug)", suggestion)
	}

	agentFrom := func(tag string, out map[string]any) (id, name string) {
		t.Helper()
		view, _ := out["agent"].(map[string]any)
		id, _ = view["id"].(string)
		name, _ = view["name"].(string)
		if !names.ValidSlug(id) {
			t.Fatalf("%s: agent id %q is not a valid slug", tag, id)
		}
		return id, name
	}

	// role=leader without name.
	leaderOut, serr := adminToolCall(t, e, secID, "agent_create", map[string]any{
		"role": "leader", "runtime": shared.RuntimeDSH, "model": "m", "provider": "p",
	})
	if serr != nil {
		t.Fatalf("agent_create leader without name: %v", serr)
	}
	leaderID, leaderName := agentFrom("agent_create leader without name", leaderOut)
	if leaderName != names.DisplayName(leaderID) {
		t.Fatalf("agent_create leader without name = %q, want names.DisplayName(%q) = %q", leaderName, leaderID, names.DisplayName(leaderID))
	}

	// role=niuma without name under an existing leader.
	niumaOut, serr := adminToolCall(t, e, secID, "agent_create", map[string]any{
		"role": "niuma", "leaderId": leaderID, "prompt": "do the work",
	})
	if serr != nil {
		t.Fatalf("agent_create niuma without name: %v", serr)
	}
	niumaID, niumaName := agentFrom("agent_create niuma without name", niumaOut)
	if niumaName != names.DisplayName(niumaID) {
		t.Fatalf("agent_create niuma without name = %q, want names.DisplayName(%q) = %q", niumaName, niumaID, names.DisplayName(niumaID))
	}
	if niumaID == leaderID {
		t.Fatalf("agent_create niuma reused leader id %q", leaderID)
	}

	// Explicit name is preserved; the id is still a generated slug.
	explicitOut, serr := adminToolCall(t, e, secID, "agent_create", map[string]any{
		"role": "leader", "name": "周", "runtime": shared.RuntimeDSH, "model": "m", "provider": "p",
	})
	if serr != nil {
		t.Fatalf("agent_create leader with explicit name: %v", serr)
	}
	explicitID, explicitName := agentFrom("agent_create leader explicit name", explicitOut)
	if explicitName != "周" {
		t.Fatalf("agent_create explicit name = %q, want 周", explicitName)
	}
	if explicitID == leaderID {
		t.Fatalf("agent_create explicit duplicate id %q", explicitID)
	}
}

func TestCreateLeaderExplicitSlug(t *testing.T) {
	env := newAppEnv(t)
	ctx := context.Background()

	// Explicit slug is honored; display name derives from it when omitted.
	result, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Slug: "setup-preview", Runtime: shared.RuntimeDSH, Model: "m", Provider: "p",
	})
	if err != nil {
		t.Fatalf("CreateLeader with slug: %v", err)
	}
	if result.Agent.ID != "setup-preview" || result.Agent.Name != "Setup Preview" {
		t.Fatalf("explicit-slug leader = id:%q name:%q", result.Agent.ID, result.Agent.Name)
	}
	// Explicit name wins over the slug-derived display name.
	named, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Slug: "custom-slug", Name: "周", Runtime: shared.RuntimeDSH, Model: "m", Provider: "p",
	})
	if err != nil || named.Agent.ID != "custom-slug" || named.Agent.Name != "周" {
		t.Fatalf("explicit slug+name = %+v err=%v", named.Agent, err)
	}
	// Surrounding whitespace is trimmed.
	padded, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Slug: "  padded-slug  ", Runtime: shared.RuntimeDSH, Model: "m", Provider: "p",
	})
	if err != nil || padded.Agent.ID != "padded-slug" {
		t.Fatalf("trimmed slug = %+v err=%v", padded.Agent, err)
	}

	// Duplicate slug -> CONFLICT; invalid / oversized slugs -> BAD_ARG.
	if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Slug: "setup-preview", Runtime: shared.RuntimeDSH, Model: "m", Provider: "p",
	}); err == nil {
		t.Fatalf("duplicate slug must conflict")
	} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeConflict {
		t.Fatalf("duplicate slug error = %v, want CONFLICT", err)
	}
	for _, bad := range []string{"Bad Slug", "UPPER", "-leading", "trailing-", "a--b", "a_b"} {
		if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
			Slug: bad, Runtime: shared.RuntimeDSH, Model: "m", Provider: "p",
		}); err == nil {
			t.Fatalf("invalid slug %q accepted", bad)
		} else if e, ok := shared.AsError(err); !ok || e.Code != shared.CodeBadArg {
			t.Fatalf("invalid slug %q error = %v, want BAD_ARG", bad, err)
		}
	}
	longSlug := strings.Repeat("a", 130)
	if _, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Slug: longSlug, Runtime: shared.RuntimeDSH, Model: "m", Provider: "p",
	}); err == nil {
		t.Fatalf("oversized slug-derived name accepted")
	}

	// Omitted slug still generates a valid id (regression guard).
	generated, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Runtime: shared.RuntimeDSH, Model: "m", Provider: "p",
	})
	if err != nil || !names.ValidSlug(generated.Agent.ID) {
		t.Fatalf("generated leader = %+v err=%v", generated.Agent, err)
	}

	// Setup preview round-trip: suggestion slug can be used verbatim on create.
	suggestion, err := env.app.SuggestAgentName(ctx)
	if err != nil {
		t.Fatalf("SuggestAgentName: %v", err)
	}
	fromSuggestion, err := env.app.CreateLeader(ctx, shared.CreateAgentInput{
		Slug: suggestion.Slug, Runtime: shared.RuntimeDSH, Model: "m", Provider: "p",
	})
	if err != nil || fromSuggestion.Agent.ID != suggestion.Slug || fromSuggestion.Agent.Name != suggestion.Name {
		t.Fatalf("suggestion round-trip = %+v err=%v (suggestion %+v)", fromSuggestion.Agent, err, suggestion)
	}
}
