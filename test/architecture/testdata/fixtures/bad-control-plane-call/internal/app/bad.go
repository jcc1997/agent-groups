package app

import (
	"os/exec"

	node "fixture.example/badcontrol/internal/node"
	adapter "fixture.example/badcontrol/internal/runtime/adapters/claude"
)

func Bad() {
	_ = exec.Command("agent-groups", "node", "run")
	_ = node.Run
	_ = adapter.Run
}
