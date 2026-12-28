package protocol

type AgentSpec struct {
	AgentID string `json:"agentId"`
	Runtime string `json:"runtime,omitempty"`
}
