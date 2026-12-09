package events

import (
	"encoding/json"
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
	bus.Publish("todo.created", map[string]any{"todoId": "todo_1"})

	// Replay of everything after id 0.
	replay, ch, cancel := bus.Subscribe(0, 8)
	defer cancel()
	if len(replay) != 2 {
		t.Fatalf("replay = %d, want 2", len(replay))
	}
	if replay[0].Type != "message.created" || replay[1].ID != 2 {
		t.Fatalf("replay = %+v", replay)
	}
	var payload map[string]any
	if err := json.Unmarshal(replay[0].Data, &payload); err != nil || payload["roomId"] != "room_1" {
		t.Fatalf("event data = %s", replay[0].Data)
	}

	// Replay resumes after the given id and only new live events follow.
	replay, ch2, cancel2 := bus.Subscribe(2, 8)
	defer cancel2()
	if len(replay) != 0 {
		t.Fatalf("replay after id 2 = %+v", replay)
	}
	last := bus.Publish("room.closed", map[string]any{"roomId": "room_1"})
	if last != 3 {
		t.Fatalf("event id = %d, want 3", last)
	}
	ev, ok := recv(t, ch2, time.Second)
	if !ok || ev.Type != "room.closed" || ev.ID != 3 {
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
