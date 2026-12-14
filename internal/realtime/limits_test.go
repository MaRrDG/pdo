package realtime

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

// Review fix 3: at most MaxPerView cursors per frame, the most recent kept;
// every subscriber of a view gets the same frame and Render runs once.
func TestFramesCapCursorsAndShareRender(t *testing.T) {
	h, clk := newTestHub()
	a, stopA := h.Subscribe("plan")
	defer stopA()
	b, stopB := h.Subscribe("plan")
	defer stopB()
	h.Flush()
	recv(t, a)
	recv(t, b)
	for i := 0; i < h.MaxPerView+5; i++ {
		who := Who{UserID: fmt.Sprintf("u%02d", i), Name: "U"}
		if err := h.Move(who, "t", "plan", "view", 0.5, 0.5, ""); err != nil {
			t.Fatal(err)
		}
		clk.add(time.Millisecond)
	}
	h.Flush()
	fa, fb := recv(t, a), recv(t, b)
	if len(fa.Cursors) != h.MaxPerView {
		t.Fatalf("%d cursors broadcast, cap %d", len(fa.Cursors), h.MaxPerView)
	}
	for _, c := range fa.Cursors {
		if c.Who.UserID < "u05" {
			t.Fatalf("an older cursor (%s) was kept over a newer one", c.Who.UserID)
		}
	}
	var renders atomic.Int32
	render := func(f Frame) string { renders.Add(1); return fmt.Sprint(len(f.Cursors)) }
	if fa.Render(render) != fb.Render(render) || renders.Load() != 1 {
		t.Fatalf("rendered %d times for one view", renders.Load())
	}
}

// Review fix 4: SetEnabled(false) can never be undone by a racing move.
func TestSimOffWinsOverRacingMoves(t *testing.T) {
	h := NewCursorHub()
	s := NewSim(h, SimScript{ActiveView: func() string { return "plan" }, Anchors: func(string) []string { return []string{"view"} }})
	s.Step = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// a second, tight mover racing the toggles (what Run does on its tick)
	go func() {
		for ctx.Err() == nil {
			h.MoveSim(SimWho, "plan", "view", 0.5, 0.5, "", s.enabled.Load)
		}
	}()
	go s.Run(ctx)
	for i := 0; i < 300; i++ {
		s.SetEnabled(false)
		if _, ok := h.Get(SimWho.UserID, "sim"); ok {
			t.Fatalf("iteration %d: cursor present right after SetEnabled(false)", i)
		}
		time.Sleep(100 * time.Microsecond)
		if _, ok := h.Get(SimWho.UserID, "sim"); ok {
			t.Fatalf("iteration %d: a racing move re-created the cursor", i)
		}
		s.SetEnabled(true)
	}
}

// Review fix 3: TryJoin caps tabs per user; reconnects are not refused.
func TestTryJoinCapsTabsPerUser(t *testing.T) {
	h := NewHub(NewBus())
	h.Debounce = 0
	p := func(user, tab string) Presence { return Presence{UserID: user, Tab: tab} }
	for _, tab := range []string{"a", "b"} {
		if _, ok := h.TryJoin(p("ana", tab), 2); !ok {
			t.Fatalf("tab %s refused", tab)
		}
	}
	if _, ok := h.TryJoin(p("ana", "c"), 2); ok {
		t.Fatal("third tab accepted")
	}
	if _, ok := h.TryJoin(p("ana", "a"), 2); !ok {
		t.Fatal("reconnect of an existing tab refused")
	}
	if _, ok := h.TryJoin(p("mario", "a"), 2); !ok || h.Count() != 3 {
		t.Fatalf("other users must not be limited (count %d)", h.Count())
	}
}

// Review fix 2: Poke goes through the debounce (one event for a burst).
func TestPokeIsDebounced(t *testing.T) {
	bus := NewBus()
	h := NewHub(bus)
	h.Debounce = 30 * time.Millisecond
	ch, stop := bus.Subscribe()
	defer stop()
	for i := 0; i < 10; i++ {
		h.Poke()
	}
	select {
	case ev := <-ch:
		if ev.Kind != KindPresence {
			t.Fatalf("event %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no presence event")
	}
	select {
	case ev := <-ch:
		t.Fatalf("burst of pokes produced a second event %+v", ev)
	case <-time.After(100 * time.Millisecond):
	}
}
