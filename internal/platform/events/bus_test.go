package events

import (
	"encoding/json"
	"strings"
	"sync"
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

func TestCancelClosesChannelAndStopsDelivery(t *testing.T) {
	bus := New()
	_, ch, cancel := bus.Subscribe(0, 4)
	cancel()
	cancel() // idempotent
	bus.Publish("system.notice", map[string]any{"n": 1})
	select {
	case ev, ok := <-ch:
		if ok {
			t.Fatalf("received event after cancel: %+v", ev)
		}
	case <-time.After(time.Second):
		t.Fatalf("subscriber channel was not closed by cancel")
	}
}

// TestConcurrentPublishAndCancel fans out to a pool of subscribers while
// churners cancel and replace them and publishers publish concurrently. It
// guards the send/close race between Publish and Subscription.cancel: a
// subscriber must never be sent on after its channel is closed.
func TestConcurrentPublishAndCancel(t *testing.T) {
	bus := New()
	const (
		poolSize   = 128
		publishers = 4
		churners   = 4
		pubIter    = 300
		cancelIter = 600
	)
	var wg sync.WaitGroup
	perChurner := poolSize / churners
	for worker := 0; worker < churners; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			cancels := make([]func(), perChurner)
			for i := range cancels {
				_, _, cancel := bus.Subscribe(bus.LastID(), 1)
				cancels[i] = cancel
			}
			for j := 0; j < cancelIter; j++ {
				slot := j % perChurner
				cancels[slot]()
				_, _, cancel := bus.Subscribe(bus.LastID(), 1)
				cancels[slot] = cancel
			}
			for _, cancel := range cancels {
				cancel()
			}
		}(worker)
	}
	for worker := 0; worker < publishers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < pubIter; j++ {
				bus.Publish("system.notice", map[string]any{"worker": worker, "n": j})
			}
		}(worker)
	}
	wg.Wait()
}

// TestConcurrentSubscribeReplayIsAtomic subscribes while events are being
// published: every event must reach the subscriber exactly once, either in
// the replay snapshot or on the live channel.
func TestConcurrentSubscribeReplayIsAtomic(t *testing.T) {
	bus := New()
	const (
		pre  = 100
		live = 200
	)
	for i := 0; i < pre; i++ {
		bus.Publish("system.notice", i)
	}
	start := make(chan struct{})
	pubDone := make(chan struct{})
	go func() {
		<-start
		for i := 0; i < live; i++ {
			bus.Publish("system.notice", i)
		}
		close(pubDone)
	}()
	close(start)
	replay, ch, cancel := bus.Subscribe(0, pre+live)
	defer cancel()
	seen := make(map[int64]int, pre+live)
	for _, ev := range replay {
		seen[ev.ID]++
	}
	<-pubDone
	last := bus.LastID()
	deadline := time.After(2 * time.Second)
	for int64(len(seen)) < last {
		select {
		case ev := <-ch:
			seen[ev.ID]++
		case <-deadline:
			t.Fatalf("timed out with %d/%d events observed", len(seen), last)
		}
	}
	for id := int64(1); id <= last; id++ {
		if got := seen[id]; got != 1 {
			t.Fatalf("event %d observed %d times, want exactly once", id, got)
		}
	}
}
