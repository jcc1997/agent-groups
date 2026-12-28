package runtime

// Regression tests for static review RT-09: DSH unix socket writes had no
// deadline, so a plugin that stopped reading could block deliver/cancel/stop
// and Manager.Close forever, and Close did not actively close active plugin
// connections.

import (
	"context"
	"net"
	"testing"
	"time"
)

// stalledDSHClient performs the hello/ready handshake and then stops reading,
// so every hub→plugin write on the synchronous net.Pipe blocks until the hub
// applies a write deadline or closes the connection.
func stalledDSHClient(t *testing.T, m *Manager, agentID, token string) *testDSHClient {
	t.Helper()
	client, _ := startTestDSHConn(t, m)
	handshakeTestDSHClient(t, client, agentID, token, "sess-stall")
	// The client reads ready_result before the handler attaches the connection;
	// wait for the supervisor to bind it so Send exercises the blocked write.
	eventually(t, time.Second, func() bool {
		sup := m.agent(agentID)
		return sup != nil && sup.getConn() != nil
	})
	return client
}

// TestDSHSendWriteDeadlineWhenPluginStalls: Send/deliver to a plugin that
// stopped reading must fail with DELIVER_TIMEOUT within RequestTimeout instead
// of blocking forever on the socket write.
func TestDSHSendWriteDeadlineWhenPluginStalls(t *testing.T) {
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.RequestTimeout = 200 * time.Millisecond
	})
	const id = "ag-dsh-write-stall"
	s := newSupervisor(m, specFor("dsh", id))
	s.setState(StateIdle)
	s.markEnded()
	m.mu.Lock()
	m.agents[id] = s
	m.mu.Unlock()

	_ = stalledDSHClient(t, m, id, s.token)

	done := make(chan error, 1)
	go func() {
		_, err := m.Send(context.Background(), id, "hello", ModeFollowup)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("Send to a stalled plugin succeeded, want write timeout")
		}
		if !IsCode(err, CodeDeliverTimeout) {
			t.Fatalf("Send error code = %q (%v), want DELIVER_TIMEOUT", CodeOf(err), err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Send blocked on a stalled DSH socket write past the write deadline")
	}
}

// TestDSHSendWriteRespectsContextDeadline: a caller context deadline shorter
// than RequestTimeout bounds the socket write as well.
func TestDSHSendWriteRespectsContextDeadline(t *testing.T) {
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.RequestTimeout = 10 * time.Second
	})
	const id = "ag-dsh-write-ctx"
	s := newSupervisor(m, specFor("dsh", id))
	s.setState(StateIdle)
	s.markEnded()
	m.mu.Lock()
	m.agents[id] = s
	m.mu.Unlock()

	_ = stalledDSHClient(t, m, id, s.token)

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := m.Send(ctx, id, "hello", ModeFollowup)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("Send to a stalled plugin succeeded, want write timeout")
		}
		if !IsCode(err, CodeDeliverTimeout) {
			t.Fatalf("Send error code = %q (%v), want DELIVER_TIMEOUT", CodeOf(err), err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Send blocked on a stalled DSH socket write despite a 150ms context deadline")
	}
}

// TestDSHStopFrameWriteBounded: stop() writing its best-effort error frame to
// a plugin that stopped reading must use a short timeout instead of blocking
// for RequestTimeout (or forever).
func TestDSHStopFrameWriteBounded(t *testing.T) {
	m := newTestManager(t, func(deps *ManagerDeps) {
		deps.RequestTimeout = 10 * time.Second
		deps.StopTimeout = 200 * time.Millisecond
	})
	const id = "ag-dsh-stop-stall"
	s := newSupervisor(m, specFor("dsh", id))
	s.mu.Lock()
	s.started = true
	s.state = StateIdle
	s.mu.Unlock()
	s.markEnded() // no run loop: stop returns as soon as the stop frame write is done

	server, client := net.Pipe()
	defer func() { _ = client.Close() }()
	c := newDSHConn(server)
	s.mu.Lock()
	s.conn = c
	c.attached = true
	s.mu.Unlock()

	start := time.Now()
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		done <- s.stop(ctx, m.deps.StopTimeout)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("stop: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("stop blocked on a stalled DSH socket write")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("stop took %s on a stalled socket, want a short bounded write", elapsed)
	}
	if got := s.currentState(); got != StateStopped {
		t.Fatalf("state after stop = %q, want stopped", got)
	}
	c.close()
}

// TestDSHConnCloseUnblocksStalledWrite: closing a connection must not wait
// behind a writer blocked on the socket, and must unblock that write promptly
// without a panic; later writes report a closed connection error.
func TestDSHConnCloseUnblocksStalledWrite(t *testing.T) {
	server, client := net.Pipe()
	defer func() { _ = client.Close() }()
	c := newDSHConn(server)

	writeDone := make(chan error, 1)
	go func() {
		writeDone <- c.write(&dshFrame{Type: "cancel", RequestID: "stalled"})
	}()
	// Give the writer time to block on the synchronous pipe.
	time.Sleep(50 * time.Millisecond)

	closeDone := make(chan struct{})
	go func() {
		c.close()
		close(closeDone)
	}()
	select {
	case <-closeDone:
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("dshConn.close blocked behind a stalled write")
	}
	select {
	case err := <-writeDone:
		if err == nil {
			t.Fatalf("stalled write returned nil after close, want error")
		}
	case <-time.After(time.Second):
		t.Fatalf("dshConn.close did not unblock the stalled write")
	}
	if err := c.write(&dshFrame{Type: "cancel"}); err == nil {
		t.Fatalf("write after close succeeded, want closed connection error")
	}
}

// TestManagerCloseClosesActiveDSHConns: Manager.Close must actively close
// accepted plugin connections so idle handleDSHConn readers (and the manager
// wait group) do not keep shutdown blocked until an agent process exits.
func TestManagerCloseClosesActiveDSHConns(t *testing.T) {
	m := newTestManager(t, nil)
	const id = "ag-dsh-close"
	s := newSupervisor(m, specFor("dsh", id))
	s.setState(StateIdle)
	s.markEnded() // no run loop: only the connection close can unblock shutdown
	m.mu.Lock()
	m.agents[id] = s
	m.mu.Unlock()

	client, done := startTestDSHConn(t, m)
	handshakeTestDSHClient(t, client, id, s.token, "sess-close")

	closeDone := make(chan error, 1)
	go func() { closeDone <- m.Close() }()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Manager.Close blocked waiting for an idle active DSH connection")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatalf("handleDSHConn did not exit after Manager.Close closed its connection")
	}
	_ = client.conn.SetReadDeadline(time.Now().Add(time.Second))
	buf := make([]byte, 1)
	if _, err := client.conn.Read(buf); err == nil {
		t.Fatalf("plugin side of the connection was not closed by Manager.Close")
	}
}
