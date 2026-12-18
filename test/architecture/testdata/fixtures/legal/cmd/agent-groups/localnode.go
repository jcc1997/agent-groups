package main

import (
	"os/exec"

	node "fixture.example/legal/internal/node"
)

func startLocalNode() error {
	_ = node.Config{}
	return exec.Command("agent-groups", "node", "run").Run()
}
