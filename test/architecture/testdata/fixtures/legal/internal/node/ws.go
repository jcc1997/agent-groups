package node

import "fixture.example/legal/internal/infra/detect"

type Config struct {
	HubURL string
	Probe  detect.Detector
}

type wsClient struct{}

func (wsClient) Dial(string) error { return nil }

var websocket wsClient

func nodeWSURL(hubURL string) (string, error) { return hubURL, nil }

func Run(cfg Config) error {
	_, _ = nodeWSURL(cfg.HubURL)
	return websocket.Dial(cfg.HubURL)
}
