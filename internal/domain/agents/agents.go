// Package agents holds agent-domain rules: input validation, lifecycle
// transitions and config merge semantics (D1 §3.2 agents, D4 agents tables).
//
// It does not touch storage, HTTP or runtimes; the application layer
// orchestrates those through ports.
package agents

import (
	"encoding/json"
	"strings"

	"agent-groups/internal/domain/shared"
)

// NameMaxLen is the maximum display name length.
const NameMaxLen = 120

// ValidateCreate validates POST /api/v1/agents input for a leader (M1).
func ValidateCreate(in shared.CreateAgentInput) *shared.Error {
	// Name is optional (task-30): when omitted the app derives a display name
	// from the generated slug id (e.g. brave-alice -> Brave Alice).
	name := strings.TrimSpace(in.Name)
	if name != "" && len(name) > NameMaxLen {
		return shared.BadArg("name is too long")
	}
	if in.Runtime == "" {
		return shared.BadArg("runtime is required (dsh|codex|claude|pi|opencode)")
	}
	if !shared.IsRuntime(in.Runtime) {
		return shared.BadArg("unsupported runtime " + in.Runtime + " (want dsh|codex|claude|pi|opencode; fake for dev/E2E)")
	}
	if in.Config != nil && len(in.Config) > 0 && !json.Valid(in.Config) {
		return shared.BadArg("config must be a JSON object")
	}
	return nil
}

// ValidStatus reports whether status is a known agent lifecycle state.
func ValidStatus(status string) bool {
	switch status {
	case shared.AgentCreated, shared.AgentStarting, shared.AgentIdle, shared.AgentRunning,
		shared.AgentStalled, shared.AgentStopped, shared.AgentError, shared.AgentArchived:
		return true
	}
	return false
}

// Runnable reports whether an agent in status can be assigned work and is
// expected to run it: starting/idle/running/stalled are runnable (an idle or
// stalled process is resumed by delivery; a starting one is coming up).
// created has never started, stopped/error are explicit non-runnable terminal
// states and archived is terminal. Assigning a task never starts an agent:
// stopped/error/archived/created targets are rejected explicitly instead.
func Runnable(status string) bool {
	switch status {
	case shared.AgentStarting, shared.AgentIdle, shared.AgentRunning, shared.AgentStalled:
		return true
	}
	return false
}

// CanTransition enforces the agent state machine (D1 §5.2).
func CanTransition(from, to string) bool {
	if from == to {
		return true
	}
	switch from {
	case shared.AgentCreated:
		return to == shared.AgentStarting || to == shared.AgentStopped || to == shared.AgentArchived
	case shared.AgentStarting:
		return to == shared.AgentIdle || to == shared.AgentRunning || to == shared.AgentError || to == shared.AgentStopped
	case shared.AgentIdle:
		return to == shared.AgentRunning || to == shared.AgentStopped || to == shared.AgentError || to == shared.AgentStalled
	case shared.AgentRunning:
		return to == shared.AgentIdle || to == shared.AgentStopped || to == shared.AgentError || to == shared.AgentStalled
	case shared.AgentStalled:
		return to == shared.AgentIdle || to == shared.AgentRunning || to == shared.AgentStopped || to == shared.AgentError
	case shared.AgentStopped:
		return to == shared.AgentStarting || to == shared.AgentArchived
	case shared.AgentError:
		return to == shared.AgentStarting || to == shared.AgentStopped || to == shared.AgentArchived
	case shared.AgentArchived:
		return false
	}
	return false
}

// AllowedFrom returns every status that may transition to `to` (used for
// atomic event-driven updates that must not overwrite a stop/archive racing in).
func AllowedFrom(to string) []string {
	all := []string{shared.AgentCreated, shared.AgentStarting, shared.AgentIdle, shared.AgentRunning,
		shared.AgentStalled, shared.AgentStopped, shared.AgentError, shared.AgentArchived}
	out := make([]string, 0, len(all))
	for _, from := range all {
		if CanTransition(from, to) {
			out = append(out, from)
		}
	}
	return out
}

// StatusFromRuntimeEvent maps a normalized runtime event to an agent status.
// It returns "" when the event carries no status change.
func StatusFromRuntimeEvent(typ, status string) string {
	switch typ {
	case "ready":
		return shared.AgentIdle
	case "turn.started":
		return shared.AgentRunning
	case "turn.finished":
		return shared.AgentIdle
	case "status":
		// The supervisor's transient "restarting" lifecycle signal after a
		// runtime crash maps to the recoverable "stalled" agent status so the
		// persisted row converges instead of staying running (RT-05). The
		// follow-up non-first ready is reported as status=idle by the supervisor.
		if status == "restarting" {
			return shared.AgentStalled
		}
		if ValidStatus(status) {
			return status
		}
		return ""
	case "fatal":
		return shared.AgentError
	}
	return ""
}

// MergeConfig shallow-merges patch over base; nil values in patch delete keys
// (JSON merge-patch semantics). The patch is validated strictly and its
// tool-facing aliases (projectId/inherit) are canonicalized by
// NormalizeConfigPatch; legacy alias keys in base are migrated to canonical
// names while unknown fields already stored in base are preserved. A nil/empty
// base starts from "{}".
func MergeConfig(base, patch json.RawMessage) (json.RawMessage, *shared.Error) {
	merged := map[string]json.RawMessage{}
	if len(base) > 0 {
		if err := json.Unmarshal(base, &merged); err != nil {
			return nil, shared.InternalErr("stored agent config is not a JSON object")
		}
		migrateLegacyConfigAliases(merged)
	}
	if len(patch) > 0 {
		normalized, derr := NormalizeConfigPatch(patch)
		if derr != nil {
			return nil, derr
		}
		var p map[string]json.RawMessage
		if err := json.Unmarshal(normalized, &p); err != nil {
			return nil, shared.BadArg("config must be a JSON object")
		}
		for k, v := range p {
			if len(v) == 0 || string(v) == "null" {
				delete(merged, k)
				continue
			}
			if k == "permissions" {
				// permissions is a nest of independent switches: merge-patch
				// semantics apply per switch (null deletes one switch) so a
				// partial update never wipes sibling permissions.
				mergedPerms, perr := mergePermissionsObject(merged[k], v)
				if perr != nil {
					return nil, perr
				}
				merged[k] = mergedPerms
				continue
			}
			merged[k] = v
		}
	}
	out, err := json.Marshal(merged)
	if err != nil {
		return nil, shared.InternalErr("encode agent config")
	}
	return out, nil
}

// mergePermissionsObject deep-merges a permissions patch object over the stored
// permissions object (JSON merge-patch semantics per switch: null removes one
// switch, omitted switches are preserved). Patch keys are canonicalized by
// NormalizeConfigPatch; canonical writes also drop a stale UI alias sibling.
func mergePermissionsObject(baseRaw, patchRaw json.RawMessage) (json.RawMessage, *shared.Error) {
	merged := map[string]json.RawMessage{}
	if len(baseRaw) > 0 && strings.TrimSpace(string(baseRaw)) != "null" {
		if err := json.Unmarshal(baseRaw, &merged); err != nil {
			return nil, shared.InternalErr("stored agent permissions is not a JSON object")
		}
	}
	var patch map[string]json.RawMessage
	if err := json.Unmarshal(patchRaw, &patch); err != nil {
		return nil, shared.BadArg("permissions must be a JSON object")
	}
	keepAliases := map[string]bool{}
	for k := range patch {
		if _, isAlias := permissionFieldAliases[k]; isAlias {
			keepAliases[k] = true
		}
	}
	for k, v := range patch {
		if _, isAlias := permissionFieldAliases[k]; isAlias {
			continue // mirrored after the canonical key is applied
		}
		for alias, canonical := range permissionFieldAliases {
			if k == canonical && !keepAliases[alias] {
				delete(merged, alias)
			}
		}
		if len(v) == 0 || strings.TrimSpace(string(v)) == "null" {
			delete(merged, k)
			continue
		}
		merged[k] = v
	}
	for alias := range keepAliases {
		merged[alias] = patch[alias]
	}
	out, err := json.Marshal(merged)
	if err != nil {
		return nil, shared.InternalErr("encode agent permissions")
	}
	return out, nil
}
