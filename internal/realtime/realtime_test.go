package realtime

import (
	"fmt"
	"testing"
	"time"
)

func drainCount(ch <-chan ProjectEvent) int {
	n := 0
	for {
		select {
		case <-ch:
			n++
		default:
			return n
		}
	}
}

// Review fix 6: an old stream's deferred Leave must not remove a newer
// stream's entry for the same tab; entries are tied to their user.
func TestPresenceGenerationsAndOwnership(t *testing.T) {
	h := NewHub(NewBus())
	h.Debounce = 0
	g1 := h.Join(Presence{Tab: "t", UserID: "ana"})
	g2 := h.Join(Presence{Tab: "t", UserID: "ana"}) // reconnect
	h.Leave("ana", "t", g1)
	if _, ok := h.Get("ana", "t"); !ok {
		t.Fatal("old Leave removed the newer stream's entry")
	}
	if h.Touch("ana", "t", g1) {
		t.Fatal("old generation touched the newer entry")
	}
	if h.Update("mario", "t", "intents", "", "x", false) {
		t.Fatal("another user updated ana's tab")
	}
	h.Leave("ana", "t", g2)
	if h.Count() != 0 {
		t.Fatal("current Leave did not remove the entry")
	}
}

// Review fix 5: presence updates are rate-limited per tab and broadcasts are
// coalesced (N updates -> 1 event per debounce window).
func TestPresenceRateLimitAndDebounce(t *testing.T) {
	bus := NewBus()
	ch, unsub := bus.Subscribe()
	defer unsub()
	h := NewHub(bus)
	h.Debounce = 50 * time.Millisecond
	h.Join(Presence{Tab: "t", UserID: "ana"})
	ok := 0
	for i := 0; i < 25; i++ {
		if h.Update("ana", "t", "intents", "", fmt.Sprint("k", i), false) {
			ok++
		}
	}
	if ok != h.MaxRate {
		t.Fatalf("accepted %d updates in one second, want %d", ok, h.MaxRate)
	}
	time.Sleep(150 * time.Millisecond)
	if n := drainCount(ch); n != 1 {
		t.Fatalf("join + %d updates produced %d events, want 1", ok, n)
	}
}
