package events

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func recv(t *testing.T, ch <-chan Event, timeout time.Duration) (Event, bool) {
	t.Helper()
	select {
	case ev := <-ch:
		return ev, true
	case <-time.After(timeout):
		return Event{}, false
	}
}

func TestPublishSubscribeAndReplay(t *testing.T) {
	bus := New()
	bus.Publish("message.created", map[string]any{"roomId": "room_1"})
	// M7 / CR-004 SSE surface: site.changed / meeting.updated / message.updated
	// are the new event types (todo.* events were removed).
	bus.Publish("site.changed", map[string]any{
		"agentId": "ag_1", "previousRoomId": "room_1", "currentRoomId": "room_2",
		"reason": "force_recall", "actor": "boss",
	})
	bus.Publish("meeting.updated", map[string]any{"meeting": map[string]any{"id": "mtg_1", "status": "open"}})
	bus.Publish("message.updated", map[string]any{"roomId": "room_1", "message": map[string]any{"id": "msg_1"}})

	// Replay of everything after id 0.
	replay, ch, cancel := bus.Subscribe(0, 16)
	defer cancel()
	if len(replay) != 4 {
		t.Fatalf("replay = %d, want 4", len(replay))
	}
	wantTypes := []string{"message.created", "site.changed", "meeting.updated", "message.updated"}
	for i, want := range wantTypes {
		if replay[i].Type != want || replay[i].ID != int64(i+1) {
			t.Fatalf("replay[%d] = %+v, want type %s id %d", i, replay[i], want, i+1)
		}
	}
	if strings.Contains(replay[1].Type, "todo") || strings.Contains(replay[2].Type, "todo") {
		t.Fatalf("todo event type must not be used anymore: %+v", replay)
	}
	var payload map[string]any
	if err := json.Unmarshal(replay[1].Data, &payload); err != nil || payload["currentRoomId"] != "room_2" || payload["reason"] != "force_recall" {
		t.Fatalf("site.changed data = %s", replay[1].Data)
	}

	// Replay resumes after the given id and only new live events follow.
	replay, ch2, cancel2 := bus.Subscribe(4, 8)
	defer cancel2()
	if len(replay) != 0 {
		t.Fatalf("replay after id 4 = %+v", replay)
	}
	last := bus.Publish("room.closed", map[string]any{"roomId": "room_1"})
	if last != 5 {
		t.Fatalf("event id = %d, want 5", last)
	}
	ev, ok := recv(t, ch2, time.Second)
	if !ok || ev.Type != "room.closed" || ev.ID != 5 {
		t.Fatalf("live event = %+v ok=%v", ev, ok)
	}
	_ = ch
}

func TestRingBufferBounded(t *testing.T) {
	bus := New()
	bus.ringCap = 4
	for i := 0; i < 10; i++ {
		bus.Publish("system.notice", map[string]any{"n": i})
	}
	replay, _, cancel := bus.Subscribe(0, 8)
	defer cancel()
	if len(replay) != 4 {
		t.Fatalf("replay len = %d, want 4 (bounded ring)", len(replay))
	}
	if replay[0].ID != 7 || replay[3].ID != 10 {
		t.Fatalf("ring ids = %d..%d, want 7..10", replay[0].ID, replay[3].ID)
	}
}

func TestCancelRemovesSubscriber(t *testing.T) {
	bus := New()
	_, _, cancel := bus.Subscribe(0, 4)
	cancel()
	cancel() // idempotent
	if got := bus.LastID(); got != 0 {
		t.Fatalf("lastID = %d", got)
	}
}
