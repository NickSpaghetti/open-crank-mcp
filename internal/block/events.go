// Package block implements the Rex-style block model for open-crank:
// self-describing stateful blocks exposing typed methods, ordered inbound
// input events, and seq-numbered outbound streaming events.
package block

import (
	"sync"
	"sync/atomic"
)

// EventType distinguishes block-scoped events from server-scoped events.
const (
	EventTypeBlock  = "block_event"
	EventTypeServer = "server_event"
)

// DefaultSubBuffer is the default per-subscriber event buffer capacity before
// a slow subscriber is disconnected to prevent backpressure on the Simulator.
const DefaultSubBuffer = 256

// Event is one seq-ordered notification emitted by the server or a block.
type Event struct {
	Seq     uint64 `json:"seq"`
	Type    string `json:"type"`
	BlockID string `json:"block_id,omitempty"`
	Creator string `json:"creator,omitempty"`
	Name    string `json:"name"`
	Payload any    `json:"payload,omitempty"`
}

// Subscription receives events from an EventBus until Close is called or the
// subscriber falls behind its buffer cap (in which case Dropped() is true and
// Events() is closed).
type Subscription struct {
	id      uint64
	bus     *EventBus
	ch      chan Event
	dropped atomic.Bool
	once    sync.Once
}

// Events returns the channel of seq-ordered events.
func (s *Subscription) Events() <-chan Event {
	return s.ch
}

// Dropped reports whether this subscription was closed because it fell behind.
func (s *Subscription) Dropped() bool {
	return s.dropped.Load()
}

// Close unsubscribes and closes the event channel. Safe to call multiple times.
func (s *Subscription) Close() {
	s.once.Do(func() {
		s.bus.unsubscribe(s.id)
		close(s.ch)
	})
}

func (s *Subscription) drop() {
	s.dropped.Store(true)
	s.once.Do(func() {
		close(s.ch)
	})
}

// EventBus fans out seq-numbered events to active subscribers without blocking
// publishers.
type EventBus struct {
	mu     sync.Mutex
	seq    uint64
	nextID uint64
	subs   map[uint64]*Subscription
}

// NewEventBus creates an empty EventBus starting at seq 0.
func NewEventBus() *EventBus {
	return &EventBus{
		subs: make(map[uint64]*Subscription),
	}
}

// Seq returns the most recently published sequence number.
func (b *EventBus) Seq() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seq
}

// Subscribe registers a new subscriber and returns both the subscription and
// the current sequence number. Callers taking a state snapshot after Subscribe
// should apply only events with ev.Seq > snapshotSeq.
func (b *EventBus) Subscribe(bufSize int) (*Subscription, uint64) {
	if bufSize <= 0 {
		bufSize = DefaultSubBuffer
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	b.nextID++
	sub := &Subscription{
		id:  b.nextID,
		bus: b,
		ch:  make(chan Event, bufSize),
	}
	b.subs[sub.id] = sub
	return sub, b.seq
}

func (b *EventBus) unsubscribe(id uint64) {
	b.mu.Lock()
	delete(b.subs, id)
	b.mu.Unlock()
}

// Publish assigns the next monotonic seq to ev and delivers it to every
// subscriber. Subscribers whose buffer is full are disconnected rather than
// blocking the publisher.
func (b *EventBus) Publish(ev Event) Event {
	b.mu.Lock()
	b.seq++
	ev.Seq = b.seq

	var dropped []*Subscription
	for id, sub := range b.subs {
		select {
		case sub.ch <- ev:
		default:
			delete(b.subs, id)
			dropped = append(dropped, sub)
		}
	}
	b.mu.Unlock()

	for _, sub := range dropped {
		sub.drop()
	}
	return ev
}
