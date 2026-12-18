package hub

import (
	"os/exec"

	node "fixture.example/badcontrol/internal/node"
)

func Bad() {
	_ = exec.Command("agent-groups", "node", "run")
	_ = node.Run
}
