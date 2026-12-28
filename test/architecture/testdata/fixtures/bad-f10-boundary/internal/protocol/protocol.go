package protocol

type AgentSpec struct {
	AgentID string `json:"agentId"`
	PeerURL string `json:"peerUrl,omitempty"`
}
