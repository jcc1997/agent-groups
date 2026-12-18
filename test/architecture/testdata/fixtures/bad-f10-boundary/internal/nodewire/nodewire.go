package nodewire

const (
	TypeNodeHello  = "node.hello"
	TypeAgentStart = "hub.agent.start"
	TypePeerDirect = "node.peer.direct"
)

type AgentSpec struct {
	AgentID string `json:"agentId"`
	PeerURL string `json:"peerUrl,omitempty"`
}
