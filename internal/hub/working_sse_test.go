package hub

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"agent-groups/internal/app"
	"agent-groups/internal/domain/shared"
	"agent-groups/internal/runtime"
)

func waitHubReadyEvent(t *testing.T, env *testEnv, after int64, agentID string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		replay, _, cancel := env.app.Bus().Subscribe(after, 256)
		cancel()
		for _, ev := range replay {
			if ev.Type != "agent.status" {
				continue
			}
			var payload map[string]any
			if json.Unmarshal(ev.Data, &payload) != nil {
				continue
			}
			ag, _ := payload["agent"].(map[string]any)
			if ag["id"] == agentID && payload["reason"] == "ready" {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("runtime ready event for %s not processed", agentID)
}

func getAgentDetailData(t *testing.T, env *testEnv, agentID string) map[string]any {
	t.Helper()
	status, body := env.do(http.MethodGet, "/api/v1/agents/"+agentID, env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET agent %s = %d %v", agentID, status, body)
	}
	return dataOf(t, body)["agent"].(map[string]any)
}

func roomMessageCount(t *testing.T, env *testEnv, roomID string) int {
	t.Helper()
	status, body := env.do(http.MethodGet, "/api/v1/rooms/"+roomID+"/messages?afterSeq=0&limit=50", env.boss, nil)
	if status != http.StatusOK {
		t.Fatalf("GET messages %s = %d %v", roomID, status, body)
	}
	msgs, _ := dataOf(t, body)["messages"].([]any)
	return len(msgs)
}

// TestAgentWorkingSSEStartClearNoPersistence drives the real boss SSE stream:
// turn.started emits agent.working {agentId, agentName, role, roomId,
// working:true} scoped to the leader's current site, the read-only projection
// matches while active, turn.finished emits working:false, and no messages row
// is ever written for the indicator.
func TestAgentWorkingSSEStartClearNoPersistence(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, leaderRoom := env.createLeader("Leader SSE", "dsh", "")
	_ = leaderToken

	beforeStart := env.app.Bus().LastID()
	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+leaderID+"/start", env.boss, nil); status != http.StatusOK {
		t.Fatalf("start leader = %d %v", status, body)
	}
	waitHubReadyEvent(t, env, beforeStart, leaderID)

	after := env.app.Bus().LastID()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		env.server.URL+"/api/v1/events?after="+fmt.Sprintf("%d", after), nil)
	if err != nil {
		t.Fatalf("new SSE request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.boss)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open SSE stream: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d", resp.StatusCode)
	}
	br := bufio.NewReader(resp.Body)

	// Turn starts → agent.working=true arrives on the boss stream.
	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: leaderID, TurnID: "turn-sse"}
	var start map[string]any
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && start == nil {
		ev, ok := readSSEFrame(t, br, time.Until(deadline))
		if !ok {
			break
		}
		if ev["type"] != app.EventAgentWorking {
			continue
		}
		data, _ := ev["data"].(map[string]any)
		if data["agentId"] == leaderID && data["working"] == true {
			start = data
		}
	}
	if start == nil {
		t.Fatalf("no agent.working start event on SSE")
	}
	if start["agentName"] != "Leader SSE" || start["role"] != shared.RoleLeader || start["roomId"] != leaderRoom || start["reason"] != "turn.started" {
		t.Fatalf("agent.working start payload = %v", start)
	}
	for _, key := range []string{"at", "since"} {
		if v, _ := start[key].(string); v == "" {
			t.Fatalf("agent.working start missing %s: %v", key, start)
		}
	}

	// Reload/API projection reflects the live state; no chat message persisted.
	agent := getAgentDetailData(t, env, leaderID)
	if agent["working"] != true || agent["workingRoomId"] != leaderRoom || agent["currentRoomId"] != leaderRoom {
		t.Fatalf("agent projection while working = %v", agent)
	}
	if got := roomMessageCount(t, env, leaderRoom); got != 0 {
		t.Fatalf("message count after working start = %d, want 0 (indicator must not persist)", got)
	}

	// Turn finishes → agent.working=false clears the same agent/room.
	env.rt.events <- runtime.Event{Type: runtime.EventTurnFinished, AgentID: leaderID, TurnID: "turn-sse", Status: "completed"}
	var stop map[string]any
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && stop == nil {
		ev, ok := readSSEFrame(t, br, time.Until(deadline))
		if !ok {
			break
		}
		if ev["type"] != app.EventAgentWorking {
			continue
		}
		data, _ := ev["data"].(map[string]any)
		if data["agentId"] == leaderID && data["working"] == false {
			stop = data
		}
	}
	if stop == nil {
		t.Fatalf("no agent.working clear event on SSE")
	}
	if stop["roomId"] != leaderRoom || stop["reason"] != "turn.finished" || stop["agentName"] != "Leader SSE" {
		t.Fatalf("agent.working clear payload = %v", stop)
	}
	agent = getAgentDetailData(t, env, leaderID)
	if agent["working"] == true {
		t.Fatalf("agent projection after finish still working: %v", agent)
	}
	if got := roomMessageCount(t, env, leaderRoom); got != 0 {
		t.Fatalf("message count after working clear = %d, want 0 (indicator must not persist)", got)
	}
}

// TestAgentWorkingSSEIncludesOffice: T6 opens team/office rooms to the boss, so
// niuma work in an office room reaches the boss SSE stream and the read-only
// projection exactly like office messages.
func TestAgentWorkingSSEIncludesOffice(t *testing.T) {
	env := newTestEnv(t)
	leaderID, leaderToken, _ := env.createLeader("Leader Office", "dsh", "")
	beforeStart := env.app.Bus().LastID()
	if status, body := env.do(http.MethodPost, "/api/v1/agents/"+leaderID+"/start", env.boss, nil); status != http.StatusOK {
		t.Fatalf("start leader = %d %v", status, body)
	}
	waitHubReadyEvent(t, env, beforeStart, leaderID)

	beforeSpawn := env.app.Bus().LastID()
	spawned, terr := env.toolData(leaderToken, "worker_spawn", map[string]any{"name": "Niuma Office", "prompt": "do the work"})
	if terr != nil {
		t.Fatalf("worker_spawn failed: %v", terr)
	}
	data := spawned.(map[string]any)
	agent := data["agent"].(map[string]any)
	niumaID := agent["id"].(string)
	officeRoom, _ := data["roomId"].(string)
	if niumaID == "" || officeRoom == "" {
		t.Fatalf("worker_spawn response incomplete: %v", data)
	}
	waitHubReadyEvent(t, env, beforeSpawn, niumaID)

	after := env.app.Bus().LastID()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		env.server.URL+"/api/v1/events?after="+fmt.Sprintf("%d", after), nil)
	if err != nil {
		t.Fatalf("new SSE request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+env.boss)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open SSE stream: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	br := bufio.NewReader(resp.Body)

	env.rt.events <- runtime.Event{Type: runtime.EventTurnStarted, AgentID: niumaID, TurnID: "turn-office"}
	// The office working start must arrive on the boss SSE stream.
	var got map[string]any
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && got == nil {
		ev, ok := readSSEFrame(t, br, time.Until(deadline))
		if !ok {
			break
		}
		if ev["type"] != app.EventAgentWorking {
			continue
		}
		if payload, _ := ev["data"].(map[string]any); payload["agentId"] == niumaID && payload["working"] == true {
			got = payload
		}
	}
	if got == nil {
		t.Fatalf("no office agent.working start event on boss SSE")
	}
	if got["roomId"] != officeRoom || got["role"] != shared.RoleNiuma || got["reason"] != "turn.started" {
		t.Fatalf("office agent.working payload = %v, want room %s role niuma", got, officeRoom)
	}
	waitDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitDeadline) {
		agent := getAgentDetailData(t, env, niumaID)
		if agent["working"] == true && agent["workingRoomId"] == officeRoom {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if agent := getAgentDetailData(t, env, niumaID); agent["working"] != true || agent["workingRoomId"] != officeRoom {
		t.Fatalf("office working projection = %v, want working at %s", agent, officeRoom)
	}
	if raw, _ := json.Marshal(map[string]any{"agentId": niumaID, "roomId": officeRoom, "working": true}); !env.app.BossEventVisible(app.EventAgentWorking, raw) {
		t.Fatalf("BossEventVisible rejected agent.working for office room")
	}
}
