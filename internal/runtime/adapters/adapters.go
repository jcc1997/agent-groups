// Package adapters is the single entry point for the shared binary's
// `adapter` subcommand (D2 §1.1):
//
//	agent-groups adapter --runtime <codex|claude|pi> --config <path>
//
// The DSH runtime has no subprocess adapter: it is driven by the hub-side
// unix-socket control plane in package runtime (plugins/dsh speaks it directly),
// so asking for `--runtime dsh` here is an error rather than a silent no-op.
package adapters

import (
	"fmt"
	"strings"

	"agent-groups/internal/runtime/adapters/claude"
	"agent-groups/internal/runtime/adapters/codex"
	"agent-groups/internal/runtime/adapters/pi"
)

// Supported runtime ids for the adapter subcommand.
const (
	RuntimeCodex  = "codex"
	RuntimeClaude = "claude"
	RuntimePi     = "pi"
	RuntimeDSH    = "dsh"
)

// Runtime returns the runtime id requested by args (`--runtime <id>`), or "".
func Runtime(args []string) string {
	for i := 0; i < len(args); i++ {
		switch {
		case args[i] == "--runtime" || args[i] == "-runtime":
			if i+1 < len(args) {
				return strings.TrimSpace(args[i+1])
			}
		case strings.HasPrefix(args[i], "--runtime="):
			return strings.TrimSpace(strings.TrimPrefix(args[i], "--runtime="))
		}
	}
	return ""
}

// Run dispatches to the runtime adapter matching `--runtime`. cmd/agent-groups
// wires its `adapter` subcommand to this function.
func Run(args []string) error {
	switch Runtime(args) {
	case RuntimeCodex:
		return codex.Run(args)
	case RuntimeClaude:
		return claude.Run(args)
	case RuntimePi:
		return pi.Run(args)
	case RuntimeDSH:
		return fmt.Errorf("runtime %q is not an adapter subprocess: the hub drives the DSH Host over its unix socket control plane", RuntimeDSH)
	case "":
		return fmt.Errorf("adapter: --runtime is required (want codex|claude|pi)")
	default:
		return fmt.Errorf("adapter: unsupported runtime %q (want codex|claude|pi)", Runtime(args))
	}
}
