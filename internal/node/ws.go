package node

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"agent-groups/internal/domain/shared"
	"agent-groups/internal/nodewire"
	"agent-groups/internal/version"
)

// Sentinel errors returned by RunWS so the caller can tell terminal protocol /
// credential failures (do not reconnect) from ordinary broken connections
// (reconnect after a short backoff).
var (
	// ErrProtocolMismatch means the Hub's node.welcome carried an unexpected
	// protocol version or a non-empty error; reconnecting cannot fix it.
	ErrProtocolMismatch = errors.New("node protocol mismatch")
	// ErrNodeRevoked means the Hub sent hub.node.revoked; agents were stopped
	// and the node must not reconnect.
	ErrNodeRevoked = errors.New("node revoked by hub")
	// ErrAuthRejected means the Hub rejected the node token at handshake time.
	ErrAuthRejected = errors.New("node authentication rejected")
)

const (
	wsDialTimeout        = 15 * time.Second
	wsWelcomeTimeout     = 15 * time.Second
	wsWriteTimeout       = 10 * time.Second
	wsCloseWaitTimeout   = 3 * time.Second
	wsRevokedStopTimeout = 15 * time.Second
)

// wsHeartbeatInterval is the node.heartbeat cadence (15s, matching the Hub
// liveness windows). It is a var so unit tests can shorten it.
var wsHeartbeatInterval = 15 * time.Second

// nodeLifecycleRecoveringWindow bounds how long after process start the node
// reports lifecycle=recovering over node.hello / node.heartbeat (the Hub shows
// the node as "recovering" during its restart/recovery window); after that it
// reports lifecycle=online. Vars so tests can shorten/control the window.
var (
	nodeLifecycleRecoveringWindow = 15 * time.Second
	nodeStartedAt                 = time.Now()
)

// currentNodeLifecycle returns the lifecycle this node advertises in
// node.hello / node.heartbeat.
func currentNodeLifecycle() string {
	if time.Since(nodeStartedAt) < nodeLifecycleRecoveringWindow {
		return shared.NodeLifecycleRecovering
	}
	return shared.NodeLifecycleOnline
}

// newConnectionEpoch returns the random hex epoch for one WebSocket
// connection (fresh on every connect/reconnect; P1).
func newConnectionEpoch() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failure is practically impossible; keep a non-empty
		// unique-ish fallback so the writer never sends an empty epoch.
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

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

// RunWS keeps one authenticated node WebSocket open until ctx is canceled, the
// connection breaks, or the Hub revokes the node. The caller (cmd) is
// responsible for reconnecting on ordinary errors and stopping on
// ErrProtocolMismatch / ErrNodeRevoked / ErrAuthRejected.
//
// exec is the Node execution plane that receives hub.agent.* commands and
// supplies runtime events. It is shared across reconnects; nil is tolerated for
// diagnostics (commands are rejected with INTERNAL).
func (c *Client) RunWS(ctx context.Context, cfg Config, exec *Executor) error {
	wsURL, err := nodeWSURL(cfg.HubURL)
	if err != nil {
		return err
	}
	dialCtx, cancel := context.WithTimeout(ctx, wsDialTimeout)
	conn, resp, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + cfg.Token}},
	})
	cancel()
	if err != nil {
		if resp != nil {
			if resp.Body != nil {
				_ = resp.Body.Close()
			}
			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				return fmt.Errorf("%w: HTTP %d", ErrAuthRejected, resp.StatusCode)
			}
		}
		return fmt.Errorf("connect node websocket: %w", err)
	}
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	// coder/websocket defaults to a 32KB read limit; start payloads carry the
	// full resolved SystemPrompt + Skills, so use the shared wire bound.
	conn.SetReadLimit(nodewire.MaxFrameBytes)

	// P1: every connection gets a fresh epoch. The writer stamps it on every
	// Node→Hub frame and hello/heartbeat carry it explicitly.
	epoch := newConnectionEpoch()
	writer := newWSWriter(conn, epoch)
	defer writer.closeNow()

	var agents []nodewire.AgentSnapshot
	bootID := ""
	if exec != nil {
		agents = exec.Snapshot()
		bootID = exec.BootID()
	}
	// Kick off model discovery off the handshake path so node.hello is never
	// delayed by the 10s probe timeout; the result rides the next heartbeat.
	ensureModelsAsync()
	helloPayload, err := json.Marshal(nodewire.Hello{
		Protocol:     nodewire.ProtocolVersion,
		Version:      Version,
		Platform:     platformName(),
		Arch:         archName(),
		Epoch:        epoch,
		BootID:       bootID,
		Lifecycle:    currentNodeLifecycle(),
		Capabilities: Capabilities(ctx),
		Agents:       agents,
	})
	if err != nil {
		return fmt.Errorf("encode node.hello: %w", err)
	}
	if err := writer.write(ctx, nodewire.Frame{ID: "hello", Type: nodewire.TypeNodeHello, Payload: helloPayload}); err != nil {
		return fmt.Errorf("send node.hello: %w", err)
	}

	welcomeFrame, err := readFrameWithin(ctx, conn, wsWelcomeTimeout)
	if err != nil {
		return fmt.Errorf("read node.welcome: %w", err)
	}
	if welcomeFrame.Type != nodewire.TypeNodeWelcome {
		return fmt.Errorf("%w: expected node.welcome, got %q", ErrProtocolMismatch, welcomeFrame.Type)
	}
	var welcome nodewire.Welcome
	if err := json.Unmarshal(welcomeFrame.Payload, &welcome); err != nil {
		return fmt.Errorf("%w: invalid node.welcome payload", ErrProtocolMismatch)
	}
	if welcome.Protocol != nodewire.ProtocolVersion || welcome.Error != "" {
		return fmt.Errorf("%w: hub protocol=%d error=%q (node protocol=%d)",
			ErrProtocolMismatch, welcome.Protocol, welcome.Error, nodewire.ProtocolVersion)
	}
	// Build compatibility is advisory: the hub accepts connections from
	// out-of-range nodes so they can update, and tells us its range here.
	// Warn once per connection when this node's build is outside it.
	if !version.CompatibleBuild(welcome.HubVersion, Version, welcome.NodeCompatMin, welcome.NodeCompatMax) {
		slog.Warn("node build is outside the hub's compatible range; update the node",
			"nodeVersion", Version, "hubVersion", welcome.HubVersion,
			"compatMin", welcome.NodeCompatMin, "compatMax", welcome.NodeCompatMax)
	}
	fmt.Printf("node websocket connected: %s (%s)\n", cfg.Name, cfg.NodeID)
	if c.OnConnected != nil {
		c.OnConnected()
	}
	// REL-4: if this build rolled back to the previous binary, report the
	// failed update command now that the hub connection is live.
	c.flushUpdateFailureReport(writer)

	heartbeat := time.NewTicker(wsHeartbeatInterval)
	defer heartbeat.Stop()

	// The read loop only parses frames and enqueues work; Spawn/Send run in the
	// Executor's per-agent workers so a slow runtime never stalls the socket.
	readErr := make(chan error, 1)
	readLoopDone := make(chan struct{})
	go func() {
		defer close(readLoopDone)
		readErr <- c.readLoop(ctx, cfg, conn, exec, writer)
	}()

	// The event pump is bound to this connection: it stops (and is awaited)
	// before RunWS returns so a reconnect never races an old pump. Events that
	// arrive while disconnected stay buffered in the Manager's event channel.
	pumpCtx, pumpCancel := context.WithCancel(ctx)
	var pumpWG sync.WaitGroup
	if exec != nil {
		pumpWG.Add(1)
		go func() {
			defer pumpWG.Done()
			pumpEvents(pumpCtx, exec, writer)
		}()
	}

	shutdown := func(graceful bool) {
		pumpCancel()
		if graceful {
			_ = conn.Close(websocket.StatusNormalClosure, "shutdown")
		} else {
			_ = conn.CloseNow()
		}
		pumpWG.Wait()
		select {
		case <-readLoopDone:
		case <-time.After(wsCloseWaitTimeout):
		}
		writer.markClosed()
	}

	var heartbeatSeq int64
	for {
		select {
		case <-ctx.Done():
			shutdown(true)
			return ctx.Err()

		case err := <-readErr:
			if errors.Is(err, ErrNodeRevoked) {
				// Revocation is terminal: stop every agent before exiting so no
				// runtime process survives a revoked node.
				if exec != nil {
					stopCtx, stopCancel := context.WithTimeout(context.Background(), wsRevokedStopTimeout)
					exec.StopAll(stopCtx)
					stopCancel()
					// Best-effort final full snapshot (all agents stopped) before
					// the socket closes; the Hub also stops them on revoke.
					_ = writeSnapshotFrame(ctx, exec, writer)
				}
				shutdown(false)
				return err
			}
			shutdown(false)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("node websocket read: %w", err)

		case <-heartbeat.C:
			heartbeatSeq++
			ensureModelsAsync()
			payload, _ := json.Marshal(nodewire.Heartbeat{
				Seq:    heartbeatSeq,
				Epoch:  epoch,
				SentAt: time.Now().UTC().Format(time.RFC3339Nano),
				Agents: exec.HealthDigest(),
				// Self-reported lifecycle: recovering shortly after process start
				// (Hub shows "recovering"), then online.
				Lifecycle: currentNodeLifecycle(),
				// Never block the heartbeat loop on runtime CLI probes: use the
				// cached snapshot and let it refresh asynchronously when stale.
				Capabilities: CapabilitiesSnapshot(),
			})
			if err := writer.write(ctx, nodewire.Frame{Type: nodewire.TypeNodeHeartbeat, Payload: payload}); err != nil {
				shutdown(false)
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return fmt.Errorf("node heartbeat: %w", err)
			}
		}
	}
}

// readLoop reads frames from the Hub connection and hands agent commands to
// the Executor's asynchronous queue. It never calls Spawn/Send itself.
func (c *Client) readLoop(ctx context.Context, cfg Config, conn *websocket.Conn, exec *Executor, writer *wsWriter) error {
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		if typ != websocket.MessageText {
			continue
		}
		var frame nodewire.Frame
		if err := json.Unmarshal(data, &frame); err != nil {
			continue
		}
		switch frame.Type {
		case nodewire.TypeAgentStart, nodewire.TypeAgentDeliver, nodewire.TypeAgentStop, nodewire.TypeAgentCancel, nodewire.TypeAgentCompact, nodewire.TypeToolOutputWrite:
			reply := func(f nodewire.Frame) error { return writer.write(ctx, f) }
			if exec == nil {
				payload, _ := json.Marshal(nodewire.Ack{
					CommandID: frame.ID, ErrorCode: shared.CodeInternal, Error: "node executor is not configured",
				})
				_ = writer.write(ctx, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
				continue
			}
			exec.Dispatch(frame, reply)

		case nodewire.TypeNodeUpdate:
			// Self-update runs off the read loop so heartbeats/agent frames keep
			// flowing while the artifact downloads. A second update while one is
			// in flight is rejected with UPDATE_FAILED. handleNodeUpdate releases
			// the slot before it writes the failure ack (#131).
			if !c.beginNodeUpdate() {
				payload, _ := json.Marshal(nodewire.Ack{
					CommandID: frame.ID, ErrorCode: shared.CodeUpdateFailed,
					Error: "another node update is already in progress",
				})
				_ = writer.write(ctx, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
				continue
			}
			updateFrame := frame
			go func() {
				c.handleNodeUpdate(ctx, cfg, updateFrame, writer)
			}()

		case nodewire.TypeNodeModelsRefresh:
			// Model discovery runs off the read loop so heartbeats/agent frames
			// keep flowing while the 10s-bounded probe runs. The ack carries the
			// refreshed capabilities snapshot for the Hub to persist.
			refreshFrame := frame
			go func() {
				ack := nodewire.Ack{CommandID: refreshFrame.ID}
				var req nodewire.ModelsRefresh
				if err := json.Unmarshal(refreshFrame.Payload, &req); err != nil {
					ack.ErrorCode = shared.CodeBadArg
					ack.Error = "invalid models refresh payload"
				} else {
					if strings.TrimSpace(req.CommandID) != "" {
						ack.CommandID = req.CommandID
					}
					if err := handleModelsRefresh(ctx, req.Runtime); err != nil {
						if se, ok := shared.AsError(err); ok {
							ack.ErrorCode = se.Code
							ack.Error = se.Message
						} else {
							ack.ErrorCode = shared.CodeInternal
							ack.Error = "models refresh failed"
						}
					} else {
						ack.Capabilities = Capabilities(ctx)
					}
				}
				payload, _ := json.Marshal(ack)
				_ = writer.write(ctx, nodewire.Frame{ID: refreshFrame.ID, Type: nodewire.TypeNodeAck, Payload: payload})
			}()

		case nodewire.TypeNodePing:
			// P1 active probe: reply immediately with node.pong on the same
			// frame ID and EchoSeq=ping.Seq; no agent action is taken.
			var ping nodewire.NodePing
			_ = json.Unmarshal(frame.Payload, &ping)
			pongPayload, _ := json.Marshal(nodewire.NodePong{
				Seq:     ping.Seq,
				EchoSeq: ping.Seq,
				SentAt:  time.Now().UTC().Format(time.RFC3339Nano),
			})
			_ = writer.write(ctx, nodewire.Frame{ID: frame.ID, Type: nodewire.TypeNodePong, Payload: pongPayload})

		case nodewire.TypeNodeRevoked:
			var revoked nodewire.NodeRevoked
			_ = json.Unmarshal(frame.Payload, &revoked)
			if reason := strings.TrimSpace(revoked.Reason); reason != "" {
				return fmt.Errorf("%w: %s", ErrNodeRevoked, reason)
			}
			return ErrNodeRevoked

		case nodewire.TypeNodeWelcome:
			// Already consumed before the read loop started; ignore duplicates.

		default:
			// Forward compatibility: an unknown (or newer-hub) frame is ignored
			// rather than killing the connection, but surface it so a dropped
			// command is diagnosable instead of silently timing out at the Hub
			// (#149: hub.agent.compact was dropped here before it was wired).
			slog.Warn("node ignoring unsupported hub frame", "type", frame.Type, "frameId", frame.ID)
		}
	}
}

// pumpEvents forwards runtime events (node.agent.event) and coalesced full
// agent snapshots (node.agent.snapshot) on the current connection. Snapshots
// are connection-scoped: a signal left pending while disconnected is answered
// after reconnect with the latest full view (hello already carries one). On a
// write failure it closes the socket so RunWS notices the dead connection
// instead of silently dropping events.
func pumpEvents(ctx context.Context, exec *Executor, writer *wsWriter) {
	events := exec.Events()
	snapSignal := exec.SnapshotSignal()
	for {
		if ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			payload, err := json.Marshal(agentEventFromRuntime(ev))
			if err != nil {
				continue
			}
			if err := writer.write(ctx, nodewire.Frame{Type: nodewire.TypeNodeEvent, Payload: payload}); err != nil {
				_ = writer.conn.CloseNow()
				return
			}
		case <-snapSignal:
			if err := writeSnapshotFrame(ctx, exec, writer); err != nil {
				_ = writer.conn.CloseNow()
				return
			}
		}
	}
}

// writeSnapshotFrame sends one node.agent.snapshot frame carrying the current
// full agent view (replace-all semantics).
func writeSnapshotFrame(ctx context.Context, exec *Executor, writer *wsWriter) error {
	snapshot := nodewire.Snapshot{Agents: exec.Snapshot()}
	if snapshot.Agents == nil {
		snapshot.Agents = []nodewire.AgentSnapshot{}
	}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	return writer.write(ctx, nodewire.Frame{Type: nodewire.TypeNodeSnapshot, Payload: payload})
}

func readFrameWithin(ctx context.Context, conn *websocket.Conn, timeout time.Duration) (nodewire.Frame, error) {
	readCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		typ, data, err := conn.Read(readCtx)
		if err != nil {
			return nodewire.Frame{}, err
		}
		if typ != websocket.MessageText {
			continue
		}
		var frame nodewire.Frame
		if err := json.Unmarshal(data, &frame); err != nil {
			continue
		}
		return frame, nil
	}
}

// wsWriter serializes writes from the heartbeat ticker, the event pump and the
// per-agent ack workers onto one WebSocket connection.
type wsWriter struct {
	conn   *websocket.Conn
	epoch  string
	mu     sync.Mutex
	closed bool
}

func newWSWriter(conn *websocket.Conn, epoch string) *wsWriter {
	return &wsWriter{conn: conn, epoch: epoch}
}

func (w *wsWriter) write(ctx context.Context, frame nodewire.Frame) error {
	// Every Node→Hub frame carries this connection's epoch; inbound frames
	// are never copied/echoed (callers build fresh outbound frames).
	if w.epoch != "" {
		frame.Epoch = w.epoch
	}
	raw, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	writeCtx, cancel := context.WithTimeout(ctx, wsWriteTimeout)
	defer cancel()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return errors.New("node websocket writer is closed")
	}
	return w.conn.Write(writeCtx, websocket.MessageText, raw)
}

// closeNow immediately closes the connection and marks the writer closed. Safe
// to call more than once and concurrently with an in-flight write.
func (w *wsWriter) closeNow() {
	_ = w.conn.CloseNow()
	w.markClosed()
}

func (w *wsWriter) markClosed() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
}

func platformName() string { return strings.ToLower(runtimeGOOS()) }
func archName() string     { return runtimeGOARCH() }
