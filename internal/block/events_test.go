package block

import (
	"testing"
)

func TestEventBusSeqAndSnapshot(t *testing.T) {
	bus := NewEventBus()

	e1 := bus.Publish(Event{Type: EventTypeServer, Name: "first"})
	if e1.Seq != 1 {
		t.Fatalf("e1.Seq = %d, want 1", e1.Seq)
	}

	sub, snapSeq := bus.Subscribe(8)
	defer sub.Close()
	if snapSeq != 1 {
		t.Fatalf("snapSeq = %d, want 1", snapSeq)
	}

	e2 := bus.Publish(Event{Type: EventTypeBlock, BlockID: "blk_01", Creator: CreatorSimulator, Name: OutboundGameLog})
	e3 := bus.Publish(Event{Type: EventTypeBlock, BlockID: "blk_01", Creator: CreatorSimulator, Name: OutboundExited})

	got2 := <-sub.Events()
	got3 := <-sub.Events()
	if got2.Seq != 2 || got2.Seq != e2.Seq {
		t.Errorf("got2.Seq = %d, want 2", got2.Seq)
	}
	if got3.Seq != 3 || got3.Seq != e3.Seq {
		t.Errorf("got3.Seq = %d, want 3", got3.Seq)
	}
}

func TestEventBusDropsSlowSubscriberWithoutBlocking(t *testing.T) {
	bus := NewEventBus()
	slow, _ := bus.Subscribe(1)
	fast, _ := bus.Subscribe(8)
	defer fast.Close()

	// Fill slow's buffer (1) and overflow it (2).
	bus.Publish(Event{Type: EventTypeServer, Name: "a"})
	bus.Publish(Event{Type: EventTypeServer, Name: "b"})

	if !slow.Dropped() {
		t.Fatal("slow.Dropped() = false, want true")
	}

	// Fast subscriber must receive both events intact.
	g1 := <-fast.Events()
	g2 := <-fast.Events()
	if g1.Name != "a" || g2.Name != "b" {
		t.Errorf("fast got %q, %q, want a, b", g1.Name, g2.Name)
	}
}

func TestEventBusDefaultBufferAndDistinctSubscribers(t *testing.T) {
	bus := NewEventBus()
	s1, _ := bus.Subscribe(0)
	s2, _ := bus.Subscribe(0)
	defer s2.Close()

	s1.Close()
	bus.Publish(Event{Type: EventTypeServer, Name: "only-s2"})

	ev := <-s2.Events()
	if ev.Name != "only-s2" || bus.Seq() != 1 {
		t.Errorf("s2 got %+v, seq=%d", ev, bus.Seq())
	}
}
