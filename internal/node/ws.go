package node

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"

	"agent-groups/internal/nodewire"
)

func nodeWSURL(hubURL string) (string, error) {
	u, err := url.Parse(hubURL)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("unsupported hub URL scheme %q", u.Scheme)
	}
	u.Path = "/api/v1/nodes/ws"
	u.RawQuery = ""
	return u.String(), nil
}

// RunWS keeps one authenticated node WebSocket open until ctx is canceled or
// the connection breaks. A caller (cmd) is responsible for reconnecting.
func (c *Client) RunWS(ctx context.Context, cfg Config) error {
	wsURL, err := nodeWSURL(cfg.HubURL)
	if err != nil {
		return err
	}
	dialCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	conn, _, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + cfg.Token}},
	})
	cancel()
	if err != nil {
		return fmt.Errorf("connect node websocket: %w", err)
	}
	defer func() { _ = conn.CloseNow() }()

	hello, _ := json.Marshal(nodewire.Hello{
		Version: Version, Platform: platformName(), Arch: archName(),
		Capabilities: Capabilities(ctx),
	})
	if err := writeFrame(ctx, conn, nodewire.Frame{Type: nodewire.TypeNodeHello, Payload: hello}); err != nil {
		return err
	}
	fmt.Printf("node websocket connected: %s (%s)\n", cfg.Name, cfg.NodeID)

	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()

	readErr := make(chan error, 1)
	go func() {
		for {
			typ, data, err := conn.Read(ctx)
			if err != nil {
				readErr <- err
				return
			}
			if typ != websocket.MessageText {
				continue
			}
			var frame nodewire.Frame
			if err := json.Unmarshal(data, &frame); err != nil {
				continue
			}
			switch frame.Type {
			case nodewire.TypeNodeWelcome:
				// connection established
			case nodewire.TypeAgentStart, nodewire.TypeAgentDeliver, nodewire.TypeAgentStop, nodewire.TypeAgentCancel:
				var ack nodewire.Ack
				_ = json.Unmarshal(frame.Payload, &ack)
				ack.CommandID = frame.ID
				payload, _ := json.Marshal(ack)
				_ = writeFrame(ctx, conn, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
			}
		}
	}()

	for {
		select {
		case <-ctx.Done():
			_ = conn.Close(websocket.StatusNormalClosure, "shutdown")
			return ctx.Err()
		case err := <-readErr:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("node websocket read: %w", err)
		case <-heartbeat.C:
			payload, _ := json.Marshal(nodewire.Heartbeat{})
			if err := writeFrame(ctx, conn, nodewire.Frame{Type: nodewire.TypeNodeHeartbeat, Payload: payload}); err != nil {
				return err
			}
		}
	}

}

func writeFrame(ctx context.Context, conn *websocket.Conn, frame nodewire.Frame) error {
	raw, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	return conn.Write(ctx, websocket.MessageText, raw)
}

func platformName() string { return strings.ToLower(runtimeGOOS()) }
func archName() string     { return runtimeGOARCH() }
