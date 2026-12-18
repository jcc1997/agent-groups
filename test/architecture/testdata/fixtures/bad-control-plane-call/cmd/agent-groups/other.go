package main

import (
	"os/exec"

	node "fixture.example/badcontrol/internal/node"
)

func Other() {
	_ = exec.Command("agent-groups", "node", "run")
	_ = node.Run
}
