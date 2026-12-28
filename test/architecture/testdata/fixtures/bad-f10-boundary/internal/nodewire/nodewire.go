package nodewire

import "fixture.example/badf10/internal/protocol"

const (
	TypeNodeHello  = "node.hello"
	TypeAgentStart = "hub.agent.start"
	TypePeerDirect = "node.peer.direct"
)

type AgentSpec struct {
	protocol.AgentSpec
	AgentID string `json:"agentId"`
	PeerURL string `json:"peerUrl,omitempty"`
}
