// Package adapters is the hub-side driver registry for the non-DSH runtimes
// (D2 v0.3 §1.1): codex / claude / pi / opencode are in-process library drivers, each one
// goroutine per agent inside the hub process. There is no adapter subprocess and
// no adapter CLI subcommand.
//
// The manager calls NewDriver per agent, then runs the driver with the
// normalized JSONL frame contract over an io.Pipe pair (adapterproto.Driver,
// D2 §1.2); the driver itself spawns and supervises the external agent process.
package adapters

import (
	"fmt"

	"agent-groups/internal/runtime/adapterproto"
	"agent-groups/internal/runtime/adapters/claude"
	"agent-groups/internal/runtime/adapters/codex"
	"agent-groups/internal/runtime/adapters/opencode"
	"agent-groups/internal/runtime/adapters/pi"
)

// Runtime ids with an in-process driver.
const (
	RuntimeCodex    = "codex"
	RuntimeClaude   = "claude"
	RuntimePi       = "pi"
	RuntimeOpencode = "opencode"
	RuntimeDSH      = "dsh"
)

// Driver is the in-process driver contract shared with the manager (D2 v0.3 §1.1).
type Driver = adapterproto.Driver

// NewDriver constructs the in-process driver for one agent. The manager calls it
// per agent; dsh/fake have no driver here because DSH is a hub-side socket
// control plane and the fake runtime is implemented directly in the runtime
// package.
func NewDriver(runtimeName string, base adapterproto.Config) (adapterproto.Driver, error) {
	switch runtimeName {
	case RuntimeCodex:
		return codex.New(codex.Config{Config: base, TurnTimeoutMs: int64(base.Limits.TurnIdleTimeoutMs)})
	case RuntimeClaude:
		return claude.New(claude.Config{Config: base, TurnTimeoutMs: base.Limits.TurnIdleTimeoutMs})
	case RuntimePi:
		return pi.New(pi.Config{Config: base, TurnTimeoutMs: base.Limits.TurnIdleTimeoutMs})
	case RuntimeOpencode:
		return opencode.New(opencode.Config{Config: base, TurnTimeoutMs: base.Limits.TurnIdleTimeoutMs})
	default:
		return nil, fmt.Errorf("no in-process driver for runtime %q", runtimeName)
	}
}
