package realtime

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Live cursors, selections and "/" chat bubbles. This layer is deliberately
// separate from the Bus: cursor traffic never publishes a ProjectEvent, so it
// never triggers a page re-render. Streams subscribe per view and receive a
// coalesced Frame at most once per Tick.

var (
	// ErrRateLimited is returned when a tab or user sends too fast.
	ErrRateLimited = errors.New("rate limited")
	// ErrBadInput is returned for invalid anchors or chat text.
	ErrBadInput = errors.New("invalid input")
)

// MaxChatLen bounds a "/" chat message (runes).
const MaxChatLen = 140

var anchorRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,79}$`)

// ValidAnchor reports whether a is an acceptable anchor id ("" is allowed
// by callers that treat it as "no anchor").
func ValidAnchor(a string) bool { return anchorRe.MatchString(a) }

// Who identifies the person behind a cursor (display only).
type Who struct {
	UserID, Name, Initials, Color string
}

// Cursor is one tab's pointer, anchor-relative: X/Y are fractions (0..1)
// inside the element whose data-anchor is Anchor.
type Cursor struct {
	ID     string // stable DOM id (hash of user+tab)
	Who    Who
	View   string
	Anchor string
	X, Y   float64
	Sel    string // anchor of the selected element ("" = none)
	Seen   time.Time
	Sim    bool

	winStart time.Time
	winCount int
}

// Chat is an ephemeral "/" message anchored like a cursor. Never persisted.
type Chat struct {
	ID     string
	Who    Who
	View   string
	Anchor string
	X, Y   float64
	Text   string
	Until  time.Time
}

// Frame is what one view's subscribers render: a cursor-layer update. All
// subscribers of a view get the same Frame value, so Render computes the
// markup once per view per tick and shares it.
type Frame struct {
	View    string
	Cursors []Cursor
	Chats   []Chat

	out *sharedRender
}

type sharedRender struct {
	once sync.Once
	s    string
}

// Render returns fn(f), computed once per frame and shared by every
// subscriber of the view (render cost is per view, not per viewer).
func (f Frame) Render(fn func(Frame) string) string {
	if f.out == nil {
		return fn(f)
	}
	f.out.once.Do(func() { f.out.s = fn(f) })
	return f.out.s
}

type cursorSub struct {
	view string
	ch   chan Frame
}

// CursorHub holds live cursors and chats for one project.
type CursorHub struct {
	mu       sync.Mutex
	cursors  map[string]*Cursor
	chats    []*Chat
	lastChat map[string]time.Time
	subs     map[int]*cursorSub
	nextSub  int
	nextChat int
	dirty    map[string]bool // views with pending changes
	now      func() time.Time

	Tick       time.Duration // coalescing tick (default 70ms, about 14 Hz)
	Idle       time.Duration // cursor dropped after this long without a move (default 5s)
	ChatTTL    time.Duration // chat bubble lifetime (default 5s)
	MaxRate    int           // cursor updates accepted per tab per second (default 20)
	ChatEvery  time.Duration // min interval between chats per user (default 1s)
	MaxPerView int           // cursors broadcast per view, most recent first (default 25)
}

func NewCursorHub() *CursorHub {
	return &CursorHub{cursors: map[string]*Cursor{}, lastChat: map[string]time.Time{}, subs: map[int]*cursorSub{},
		dirty: map[string]bool{}, now: time.Now, Tick: 70 * time.Millisecond, Idle: 5 * time.Second,
		ChatTTL: 5 * time.Second, MaxRate: 20, ChatEvery: time.Second, MaxPerView: 25}
}

func domID(prefix, s string) string {
	h := fnv.New32a()
	h.Write([]byte(s))
	return fmt.Sprintf("%s%08x", prefix, h.Sum32())
}

func clamp01(f float64) float64 {
	if f != f || f < 0 { // NaN or negative
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

// Move records a cursor position (and selection) for one tab. Coordinates
// are clamped to [0,1]; anchors must be valid ids. Returns ErrRateLimited
// when the tab exceeds MaxRate updates per second (the update is dropped).
func (h *CursorHub) Move(who Who, tab, view, anchor string, x, y float64, sel string) error {
	if !ValidAnchor(anchor) || (sel != "" && !ValidAnchor(sel)) || view == "" {
		return ErrBadInput
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	k := who.UserID + "\x00" + tab
	c, ok := h.cursors[k]
	now := h.now()
	if !ok {
		c = &Cursor{ID: domID("cur-", k)}
		h.cursors[k] = c
	}
	if now.Sub(c.winStart) >= time.Second {
		c.winStart, c.winCount = now, 0
	}
	c.winCount++
	if h.MaxRate > 0 && c.winCount > h.MaxRate {
		return ErrRateLimited
	}
	if c.View != "" && c.View != view {
		h.dirty[c.View] = true
	}
	c.Who, c.View, c.Anchor, c.X, c.Y, c.Sel, c.Seen = who, view, anchor, clamp01(x), clamp01(y), sel, now
	h.dirty[view] = true
	return nil
}

// MoveSim positions the simulated teammate (no rate limit; display only).
// alive (may be nil) is checked under the hub lock, so a concurrent Switch
// that turns the teammate off can never be undone by a late move.
func (h *CursorHub) MoveSim(who Who, view, anchor string, x, y float64, sel string, alive func() bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if alive != nil && !alive() {
		return
	}
	k := who.UserID + "\x00sim"
	c, ok := h.cursors[k]
	if !ok {
		c = &Cursor{ID: domID("cur-", k), Sim: true}
		h.cursors[k] = c
	}
	if c.View != "" && c.View != view {
		h.dirty[c.View] = true
	}
	c.Who, c.View, c.Anchor, c.X, c.Y, c.Sel, c.Seen = who, view, anchor, clamp01(x), clamp01(y), sel, h.now()
	h.dirty[view] = true
}

// Remove drops every cursor of a user (e.g. when the simulated teammate is turned off).
func (h *CursorHub) Remove(userID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.removeLocked(userID)
}

func (h *CursorHub) removeLocked(userID string) {
	for k, c := range h.cursors {
		if c.Who.UserID == userID {
			h.dirty[c.View] = true
			delete(h.cursors, k)
		}
	}
	keep := h.chats[:0]
	for _, m := range h.chats {
		if m.Who.UserID == userID {
			h.dirty[m.View] = true
			continue
		}
		keep = append(keep, m)
	}
	h.chats = keep
}

// Switch runs set under the hub lock and, if removeUser is not empty, drops
// that user's cursors and chats in the same critical section (see MoveSim).
func (h *CursorHub) Switch(set func(), removeUser string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	set()
	if removeUser != "" {
		h.removeLocked(removeUser)
	}
}

// Get returns a copy of a tab's cursor.
func (h *CursorHub) Get(userID, tab string) (Cursor, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c, ok := h.cursors[userID+"\x00"+tab]
	if !ok {
		return Cursor{}, false
	}
	return *c, true
}

// CleanChat trims and validates chat text: 1..MaxChatLen runes, no control
// characters. HTML escaping happens at render time.
func CleanChat(text string) (string, error) {
	text = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text))
	if text == "" || len([]rune(text)) > MaxChatLen {
		return "", ErrBadInput
	}
	return text, nil
}

// Say posts an ephemeral chat bubble (rate-limited per user unless sim).
func (h *CursorHub) Say(who Who, view, anchor string, x, y float64, text string, sim bool) error {
	return h.say(who, view, anchor, x, y, text, sim, nil)
}

func (h *CursorHub) say(who Who, view, anchor string, x, y float64, text string, sim bool, alive func() bool) error {
	text, err := CleanChat(text)
	if err != nil || !ValidAnchor(anchor) || view == "" {
		return ErrBadInput
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if alive != nil && !alive() {
		return nil
	}
	now := h.now()
	if !sim {
		if last, ok := h.lastChat[who.UserID]; ok && now.Sub(last) < h.ChatEvery {
			return ErrRateLimited
		}
		h.lastChat[who.UserID] = now
	}
	h.nextChat++
	h.chats = append(h.chats, &Chat{ID: fmt.Sprintf("chat-%d", h.nextChat), Who: who, View: view, Anchor: anchor,
		X: clamp01(x), Y: clamp01(y), Text: text, Until: now.Add(h.ChatTTL)})
	if len(h.chats) > 50 {
		h.chats = h.chats[len(h.chats)-50:]
	}
	h.dirty[view] = true
	return nil
}

// Subscribe returns a channel of frames for one view. The channel holds at
// most one pending frame (newer frames replace older ones).
func (h *CursorHub) Subscribe(view string) (<-chan Frame, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextSub++
	id := h.nextSub
	s := &cursorSub{view: view, ch: make(chan Frame, 1)}
	h.subs[id] = s
	h.dirty[view] = true // send the current layer to the newcomer
	return s.ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs, id)
	}
}

// Flush expires idle cursors and old chats, then sends one frame to every
// subscriber of each changed view. Run calls it every Tick.
func (h *CursorHub) Flush() {
	h.mu.Lock()
	now := h.now()
	for k, c := range h.cursors {
		if now.Sub(c.Seen) > h.Idle {
			h.dirty[c.View] = true
			delete(h.cursors, k)
		}
	}
	keep := h.chats[:0]
	for _, m := range h.chats {
		if now.After(m.Until) {
			h.dirty[m.View] = true
			continue
		}
		keep = append(keep, m)
	}
	h.chats = keep
	if len(h.dirty) == 0 {
		h.mu.Unlock()
		return
	}
	frames := map[string]Frame{}
	for view := range h.dirty {
		f := Frame{View: view, out: &sharedRender{}}
		for _, c := range h.cursors {
			if c.View == view {
				f.Cursors = append(f.Cursors, *c)
			}
		}
		if h.MaxPerView > 0 && len(f.Cursors) > h.MaxPerView { // keep the most recently moved
			sort.Slice(f.Cursors, func(i, j int) bool { return f.Cursors[i].Seen.After(f.Cursors[j].Seen) })
			f.Cursors = f.Cursors[:h.MaxPerView]
		}
		for _, m := range h.chats {
			if m.View == view {
				f.Chats = append(f.Chats, *m)
			}
		}
		sort.Slice(f.Cursors, func(i, j int) bool { return f.Cursors[i].ID < f.Cursors[j].ID })
		frames[view] = f
	}
	h.dirty = map[string]bool{}
	var targets []*cursorSub
	for _, s := range h.subs {
		if _, ok := frames[s.view]; ok {
			targets = append(targets, s)
		}
	}
	h.mu.Unlock()
	for _, s := range targets {
		f := frames[s.view]
		select { // replace a pending frame
		case <-s.ch:
		default:
		}
		select {
		case s.ch <- f:
		default:
		}
	}
}

// Run flushes every Tick until ctx is done.
func (h *CursorHub) Run(ctx context.Context) {
	t := time.NewTicker(h.Tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.Flush()
		}
	}
}
