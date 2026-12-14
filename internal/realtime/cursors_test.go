package realtime

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var ana = Who{UserID: "usr_ana", Name: "Ana", Initials: "AN", Color: "#0891b2"}

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }
func newTestHub() (*CursorHub, *clock) {
	h := NewCursorHub()
	c := &clock{t: time.Unix(1_800_000_000, 0)}
	h.now = c.now
	return h, c
}

func recv(t *testing.T, ch <-chan Frame) Frame {
	t.Helper()
	select {
	case f := <-ch:
		return f
	default:
		t.Fatal("no frame pending")
		return Frame{}
	}
}

func TestCursorClampAndValidation(t *testing.T) {
	h, _ := newTestHub()
	if err := h.Move(ana, "t1", "intents", "int-social.post.create", 1.7, -3, ""); err != nil {
		t.Fatal(err)
	}
	c, ok := h.Get(ana.UserID, "t1")
	if !ok || c.X != 1 || c.Y != 0 {
		t.Fatalf("not clamped: %+v", c)
	}
	nan := 0.0
	nan = nan / nan
	if err := h.Move(ana, "t1", "intents", "view", nan, 0.5, ""); err != nil {
		t.Fatal(err)
	}
	if c, _ := h.Get(ana.UserID, "t1"); c.X != 0 {
		t.Fatalf("NaN not clamped: %v", c.X)
	}
	for _, bad := range []string{"", "<script>", `a"b`, strings.Repeat("a", 81), "-x"} {
		if err := h.Move(ana, "t1", "intents", bad, 0, 0, ""); !errors.Is(err, ErrBadInput) {
			t.Fatalf("anchor %q accepted", bad)
		}
	}
	if err := h.Move(ana, "t1", "intents", "view", 0, 0, "x y"); !errors.Is(err, ErrBadInput) {
		t.Fatal("bad selection anchor accepted")
	}
}

func TestCursorRateLimitPerTab(t *testing.T) {
	h, clk := newTestHub()
	var limited int
	for i := 0; i < h.MaxRate+5; i++ {
		if err := h.Move(ana, "t1", "plan", "view", 0.5, 0.5, ""); errors.Is(err, ErrRateLimited) {
			limited++
		}
	}
	if limited != 5 {
		t.Fatalf("limited %d, want 5", limited)
	}
	// another tab of the same user has its own budget
	if err := h.Move(ana, "t2", "plan", "view", 0.5, 0.5, ""); err != nil {
		t.Fatalf("second tab limited: %v", err)
	}
	clk.add(time.Second)
	if err := h.Move(ana, "t1", "plan", "view", 0.5, 0.5, ""); err != nil {
		t.Fatalf("window did not reset: %v", err)
	}
}

func TestFramesAreCoalescedPerViewAndIdleCursorsDrop(t *testing.T) {
	h, clk := newTestHub()
	intents, stopI := h.Subscribe("intents")
	defer stopI()
	plan, stopP := h.Subscribe("plan")
	defer stopP()
	h.Flush()
	recv(t, intents) // initial layers for newcomers
	recv(t, plan)

	for i := 0; i < 5; i++ { // a burst becomes one frame
		_ = h.Move(ana, "t1", "intents", "view", float64(i)/10, 0.5, "")
	}
	h.Flush()
	f := recv(t, intents)
	if len(f.Cursors) != 1 || f.Cursors[0].X != 0.4 {
		t.Fatalf("frame %+v", f)
	}
	select {
	case f := <-plan:
		t.Fatalf("plan subscriber got an intents cursor: %+v", f)
	default:
	}
	// moving to another view clears it from the old one
	_ = h.Move(ana, "t1", "plan", "view", 0.1, 0.1, "")
	h.Flush()
	if f := recv(t, intents); len(f.Cursors) != 0 {
		t.Fatalf("cursor still on intents: %+v", f)
	}
	if f := recv(t, plan); len(f.Cursors) != 1 {
		t.Fatalf("cursor missing on plan: %+v", f)
	}
	clk.add(h.Idle + time.Millisecond)
	h.Flush()
	if f := recv(t, plan); len(f.Cursors) != 0 {
		t.Fatalf("idle cursor not dropped: %+v", f)
	}
}

func TestChatLimitsAndExpiry(t *testing.T) {
	h, clk := newTestHub()
	ch, stop := h.Subscribe("intents")
	defer stop()
	h.Flush()
	recv(t, ch)
	if err := h.Say(ana, "intents", "view", 0.5, 0.5, strings.Repeat("x", MaxChatLen+1), false); !errors.Is(err, ErrBadInput) {
		t.Fatal("over-long chat accepted")
	}
	if err := h.Say(ana, "intents", "view", 0.5, 0.5, " \n\t ", false); !errors.Is(err, ErrBadInput) {
		t.Fatal("blank chat accepted")
	}
	if err := h.Say(ana, "intents", "view", 0.5, 0.5, strings.Repeat("é", MaxChatLen), false); err != nil {
		t.Fatalf("140 runes refused: %v", err)
	}
	if err := h.Say(ana, "intents", "view", 0.5, 0.5, "again", false); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("second chat within 1s: %v", err)
	}
	clk.add(h.ChatEvery)
	if err := h.Say(ana, "intents", "view", 0.5, 0.5, "line\x00two", false); err != nil {
		t.Fatal(err)
	}
	h.Flush()
	f := recv(t, ch)
	if len(f.Chats) != 2 || f.Chats[1].Text != "line two" {
		t.Fatalf("chats %+v", f.Chats)
	}
	clk.add(h.ChatTTL + time.Millisecond)
	h.Flush()
	if f := recv(t, ch); len(f.Chats) != 0 {
		t.Fatalf("chats not expired: %+v", f.Chats)
	}
}
