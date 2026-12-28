// Package events is the in-process domain event bus behind the boss SSE stream
// (D1 §4.3 EventBus, D3 §3.3). Events get a monotonically increasing id so a
// reconnecting client can resume with Last-Event-ID; a bounded ring keeps the
// tail for replay and evicted ids simply fall back to the message REST API.
package events

import (
	"encoding/json"
	"sync"
	"time"
)

// DefaultBuffer is how many recent events are kept for Last-Event-ID replay.
const DefaultBuffer = 1024

// Event is one SSE event (id is the SSE id, data is the JSON payload).
type Event struct {
	ID   int64           `json:"-"`
	Type string          `json:"type"`
	TS   string          `json:"ts"`
	Data json.RawMessage `json:"data"`
}

// Bus is a fan-out event bus with replay from an id.
type Bus struct {
	mu      sync.Mutex
	nextID  int64
	ring    []Event
	ringCap int
	subs    map[int64]*subscriber
	nextSub int64
}

// subscriber is one live subscription. mu serializes delivery against close
// so a concurrent Publish can never send on a channel cancel has closed; the
// bus lock is never held while delivering.
type subscriber struct {
	mu     sync.Mutex
	ch     chan Event
	closed bool
}

func newSubscriber(buffer int) *subscriber {
	return &subscriber{ch: make(chan Event, buffer)}
}

// deliver performs a non-blocking send. A full or cancelled subscriber drops
// the event; slow consumers can resync via REST.
func (s *subscriber) deliver(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.ch <- ev:
	default:
	}
}

func (s *subscriber) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	close(s.ch)
}

// New builds an event bus with the default replay buffer.
func New() *Bus {
	return &Bus{ringCap: DefaultBuffer, subs: map[int64]*subscriber{}}
}

// Publish assigns the next id and fans the event out to live subscribers.
func (b *Bus) Publish(typ string, data any) int64 {
	raw, err := json.Marshal(data)
	if err != nil {
		raw = []byte(`{}`)
	}
	b.mu.Lock()
	b.nextID++
	ev := Event{ID: b.nextID, Type: typ, TS: time.Now().UTC().Format(time.RFC3339), Data: raw}
	if len(b.ring) >= b.ringCap {
		copy(b.ring, b.ring[1:])
		b.ring[len(b.ring)-1] = ev
	} else {
		b.ring = append(b.ring, ev)
	}
	subs := make([]*subscriber, 0, len(b.subs))
	for _, sub := range b.subs {
		subs = append(subs, sub)
	}
	b.mu.Unlock()
	for _, sub := range subs {
		sub.deliver(ev)
	}
	return ev.ID
}

// Subscribe registers a live subscriber and returns the events after afterID
// that are still in the replay ring, atomically with the registration so no
// event is missed or duplicated.
func (b *Bus) Subscribe(afterID int64, buffer int) (replay []Event, ch <-chan Event, cancel func()) {
	if buffer < 1 {
		buffer = 64
	}
	out := newSubscriber(buffer)
	b.mu.Lock()
	for _, ev := range b.ring {
		if ev.ID > afterID {
			replay = append(replay, ev)
		}
	}
	id := b.nextSub
	b.nextSub++
	b.subs[id] = out
	lastID := b.nextID
	b.mu.Unlock()

	var once sync.Once
	cancel = func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, id)
			b.mu.Unlock()
			out.close()
		})
	}
	_ = lastID
	return replay, out.ch, cancel
}

// OldestID returns the id of the oldest event still in the replay ring (0 when
// the ring is empty).
func (b *Bus) OldestID() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.ring) == 0 {
		return 0
	}
	return b.ring[0].ID
}

// LastID returns the id of the newest published event.
func (b *Bus) LastID() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.nextID
}
