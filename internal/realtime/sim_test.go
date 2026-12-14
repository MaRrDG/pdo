package realtime

import (
	"context"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

func simScript(view string) SimScript {
	return SimScript{
		ActiveView: func() string { return view },
		Anchors:    func(string) []string { return []string{"br-social.posts", "br-social.feed"} },
		Lines:      func(string) []string { return []string{"checking the error path here"} },
	}
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout: %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// The simulated teammate is display-only: it moves a cursor with its own id,
// can be switched off (cursor removed at once) and its goroutine ends with
// the context, leaving no goroutine behind.
func TestSimStartStopNoLeak(t *testing.T) {
	before := runtime.NumGoroutine()
	h := NewCursorHub()
	s := NewSim(h, simScript("plan"))
	s.Step = 2 * time.Millisecond
	if s.Enabled() {
		t.Fatal("sim must be off by default")
	}
	s.SetEnabled(true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()

	waitUntil(t, "sim cursor appears", func() bool {
		c, ok := h.Get(SimWho.UserID, "sim")
		return ok && c.Sim && c.View == "plan" && (c.Anchor == "br-social.posts" || c.Anchor == "br-social.feed")
	})
	s.SetEnabled(false)
	if _, ok := h.Get(SimWho.UserID, "sim"); ok {
		t.Fatal("cursor still there after SetEnabled(false)")
	}
	time.Sleep(20 * time.Millisecond) // several ticks while disabled
	if _, ok := h.Get(SimWho.UserID, "sim"); ok {
		t.Fatal("disabled sim moved its cursor")
	}
	s.SetEnabled(true)
	waitUntil(t, "sim cursor returns", func() bool { _, ok := h.Get(SimWho.UserID, "sim"); return ok })

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not return after cancel")
	}
	if _, ok := h.Get(SimWho.UserID, "sim"); ok {
		t.Fatal("cursor left behind after stop")
	}
	waitUntil(t, "goroutines back to baseline", func() bool { return runtime.NumGoroutine() <= before })
}

func TestSimFollowsActiveViewAndHidesWhenNobodyIsHere(t *testing.T) {
	h := NewCursorHub()
	var view atomic.Value
	view.Store("intents")
	s := NewSim(h, SimScript{
		ActiveView: func() string { return view.Load().(string) },
		Anchors:    func(v string) []string { return []string{"anchor-" + v} },
	})
	s.Step = 2 * time.Millisecond
	s.SetEnabled(true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.Run(ctx)
	waitUntil(t, "sim on intents", func() bool { c, ok := h.Get(SimWho.UserID, "sim"); return ok && c.Anchor == "anchor-intents" })
	view.Store("plan")
	waitUntil(t, "sim follows to plan", func() bool {
		c, ok := h.Get(SimWho.UserID, "sim")
		return ok && c.View == "plan" && c.Anchor == "anchor-plan"
	})
	view.Store("")
	waitUntil(t, "sim leaves when nobody is here", func() bool { _, ok := h.Get(SimWho.UserID, "sim"); return !ok })
}
