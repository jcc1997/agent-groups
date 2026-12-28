package nodewire

import "fixture.example/legal/internal/protocol"

const (
	TypeNodeHello  = "node.hello"
	TypeAgentStart = "hub.agent.start"
)

type AgentSpec struct {
	protocol.AgentSpec
}
