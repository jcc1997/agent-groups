package runtime

import (
	"reflect"
	"strings"
)

// SpecReuseCompatible reports whether an alive supervisor started with
// existingSpec (the spec validated at its Spawn) and currently reporting
// currentSession can be reused for next without restarting (RT-12).
//
// Every start-affecting field must match: runtime, model, provider, cwd/
// worktree, permission mode, MCP/token env, env map, role/team identity,
// prompts/skills/guidance and turn/queue limits. InstructionDigest is a
// Hub-side audit field and is ignored. Session compatibility follows the
// Spawn contract: the next SessionID may repeat the original requested
// SessionID or match the runtime's current session; an empty SessionID after
// a non-empty requested one (reset-session) or any other value restarts.
//
// An empty token in next (the caller omitted it and validateSpec generates a
// fresh one) is treated as unspecified so omitted tokens do not force a
// restart; explicit token changes still do.
func SpecReuseCompatible(existingSpec AgentSpec, currentSession string, next AgentSpec) bool {
	if existingSpec.AgentID != next.AgentID {
		return false
	}
	if !sessionReuseCompatible(existingSpec.SessionID, currentSession, next.SessionID) {
		return false
	}
	a := existingSpec
	b := next
	a.SessionID, b.SessionID = "", ""
	a.InstructionDigest, b.InstructionDigest = "", ""
	if len(a.Skills) == 0 {
		a.Skills = nil
	}
	if len(b.Skills) == 0 {
		b.Skills = nil
	}
	nextTokenEnv := b.TokenEnv
	if nextTokenEnv == "" {
		nextTokenEnv = "AG_AGENT_TOKEN"
	}
	if strings.TrimSpace(b.Env[nextTokenEnv]) == "" && strings.TrimSpace(b.Env["AG_AGENT_TOKEN"]) == "" {
		a.Env = envWithoutTokens(a.Env, a.TokenEnv)
		b.Env = envWithoutTokens(b.Env, b.TokenEnv)
	}
	return reflect.DeepEqual(a, b)
}

func sessionReuseCompatible(requestedSession, currentSession, nextSession string) bool {
	if nextSession == requestedSession {
		return true
	}
	return nextSession != "" && nextSession == currentSession
}

func envWithoutTokens(env map[string]string, tokenEnv string) map[string]string {
	if env == nil {
		return nil
	}
	if tokenEnv == "" {
		tokenEnv = "AG_AGENT_TOKEN"
	}
	out := make(map[string]string, len(env))
	for key, value := range env {
		if key == tokenEnv || key == "AG_AGENT_TOKEN" {
			continue
		}
		out[key] = value
	}
	return out
}
