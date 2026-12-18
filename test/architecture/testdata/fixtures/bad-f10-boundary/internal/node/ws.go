package node

import "fixture.example/badf10/internal/hub"

type Config struct{ HubURL string }

type wsClient struct{}

func (wsClient) Dial(string) error { return nil }

var websocket wsClient

func nodeWSURL(hubURL string) (string, error) { return hubURL, nil }

func Run(cfg Config) error {
	_ = hub.Placeholder
	_, _ = nodeWSURL(cfg.HubURL)
	return websocket.Dial(cfg.HubURL)
}
