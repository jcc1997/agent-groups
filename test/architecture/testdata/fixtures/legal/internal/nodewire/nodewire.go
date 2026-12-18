package nodewire

const (
	TypeNodeHello  = "node.hello"
	TypeAgentStart = "hub.agent.start"
)

type AgentSpec struct {
	AgentID string `json:"agentId"`
	Runtime string `json:"runtime,omitempty"`
}
