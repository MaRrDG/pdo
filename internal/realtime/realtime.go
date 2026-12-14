// Package realtime holds the in-process event bus and presence registry.
package realtime

import (
	"sort"
	"sync"
	"time"
)

// Event kinds.
const (
	KindVersion  = "version"
	KindCR       = "change_request"
	KindDraft    = "draft"
	KindPresence = "presence"
	KindReset    = "reset"
	KindExport   = "export"
)

// ProjectEvent is published after every successful write or presence change.
type ProjectEvent struct {
	Kind       string
	Version    int
	EntityRefs []string
	Actor      string
}

// Bus is a tiny fan-out pub/sub. Slow subscribers drop events; since every
// event triggers a full re-render of the subscriber's fragments, a pending
// event in the buffer is enough to stay correct.
type Bus struct {
	mu   sync.Mutex
	next int
	subs map[int]chan ProjectEvent
}

func NewBus() *Bus { return &Bus{subs: map[int]chan ProjectEvent{}} }

func (b *Bus) Subscribe() (<-chan ProjectEvent, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.next++
	id := b.next
	ch := make(chan ProjectEvent, 32)
	b.subs[id] = ch
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if c, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(c)
		}
	}
}

func (b *Bus) Publish(e ProjectEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, ch := range b.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

// Subscribers returns the number of live subscribers.
func (b *Bus) Subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

// Presence is display-only; it never grants or blocks anything.
type Presence struct {
	Tab         string
	UserID      string
	Name        string
	Initials    string
	Role        string
	Color       string
	View        string
	BranchKey   string
	Focus       string
	Typing      bool
	TypingUntil time.Time
	LastSeen    time.Time
	Gen         uint64 // connection generation; a newer stream for the same tab wins

	winStart time.Time // per-tab update rate limit window
	winCount int
}

// Hub tracks one presence entry per (user, tab) stream connection. Entries are
// keyed by user too, so one user can never touch another user's tab entry.
// Presence broadcasts are coalesced: N changes within Debounce -> 1 event.
type Hub struct {
	mu       sync.Mutex
	entries  map[string]*Presence
	bus      *Bus
	now      func() time.Time
	gen      uint64
	pending  bool
	TTL      time.Duration
	Debounce time.Duration // presence broadcast coalescing window (default 250ms)
	MaxRate  int           // presence updates accepted per tab per second (default 10)
}

func NewHub(bus *Bus) *Hub {
	return &Hub{entries: map[string]*Presence{}, bus: bus, now: time.Now, TTL: 30 * time.Second,
		Debounce: 250 * time.Millisecond, MaxRate: 10}
}

func key(user, tab string) string { return user + "\x00" + tab }

// publish schedules one coalesced presence event (trailing edge).
func (h *Hub) publish() {
	h.mu.Lock()
	if h.pending {
		h.mu.Unlock()
		return
	}
	h.pending = true
	d := h.Debounce
	h.mu.Unlock()
	fire := func() {
		h.mu.Lock()
		h.pending = false
		h.mu.Unlock()
		h.bus.Publish(ProjectEvent{Kind: KindPresence})
	}
	if d <= 0 {
		fire()
		return
	}
	time.AfterFunc(d, fire)
}

// Join registers a tab when its stream connects and returns the connection
// generation to pass to Leave.
func (h *Hub) Join(p Presence) uint64 {
	h.mu.Lock()
	h.gen++
	p.Gen = h.gen
	p.LastSeen = h.now()
	cp := p
	h.entries[key(p.UserID, p.Tab)] = &cp
	h.mu.Unlock()
	h.publish()
	return p.Gen
}

// Leave removes a tab when its stream closes — only if no newer stream for
// the same tab has joined since (gen must match).
func (h *Hub) Leave(user, tab string, gen uint64) {
	h.mu.Lock()
	k := key(user, tab)
	e, ok := h.entries[k]
	ok = ok && e.Gen == gen
	if ok {
		delete(h.entries, k)
	}
	h.mu.Unlock()
	if ok {
		h.publish()
	}
}

// Touch records a heartbeat; false if the entry is gone or now belongs to a
// newer connection.
func (h *Hub) Touch(user, tab string, gen uint64) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	e, ok := h.entries[key(user, tab)]
	if !ok || e.Gen != gen {
		return false
	}
	e.LastSeen = h.now()
	return true
}

// Update changes view/branch/focus/typing for one of user's tabs. Returns
// false if the tab is unknown or the per-tab rate limit is exceeded (dropped).
func (h *Hub) Update(user, tab string, view, branch, focus string, typing bool) bool {
	h.mu.Lock()
	e, ok := h.entries[key(user, tab)]
	if !ok {
		h.mu.Unlock()
		return false
	}
	now := h.now()
	if now.Sub(e.winStart) >= time.Second {
		e.winStart, e.winCount = now, 0
	}
	e.winCount++
	if h.MaxRate > 0 && e.winCount > h.MaxRate {
		h.mu.Unlock()
		return false
	}
	changed := e.View != view || e.BranchKey != branch || e.Focus != focus || (typing && !e.Typing)
	if view != "" {
		e.View = view
	}
	e.BranchKey = branch
	e.Focus = focus
	e.LastSeen = now
	if typing {
		e.Typing = true
		e.TypingUntil = now.Add(3 * time.Second)
	}
	h.mu.Unlock()
	if changed {
		h.publish()
	}
	return true
}

// Get returns a copy of one of user's tab entries.
func (h *Hub) Get(user, tab string) (Presence, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e, ok := h.entries[key(user, tab)]
	if !ok {
		return Presence{}, false
	}
	return *e, true
}

// Reap expires stale entries and typing flags; publishes if anything changed.
func (h *Hub) Reap() {
	h.mu.Lock()
	now := h.now()
	changed := false
	for k, e := range h.entries {
		if now.Sub(e.LastSeen) > h.TTL {
			delete(h.entries, k)
			changed = true
			continue
		}
		if e.Typing && now.After(e.TypingUntil) {
			e.Typing = false
			changed = true
		}
	}
	h.mu.Unlock()
	if changed {
		h.publish()
	}
}

// Run reaps periodically until stop is closed.
func (h *Hub) Run(stop <-chan struct{}) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			h.Reap()
		}
	}
}

// Users aggregates tabs to one entry per user (most recently active tab wins).
func (h *Hub) Users() []Presence {
	h.mu.Lock()
	defer h.mu.Unlock()
	by := map[string]Presence{}
	for _, e := range h.entries {
		cur, ok := by[e.UserID]
		if !ok || e.LastSeen.After(cur.LastSeen) || (e.Typing && !cur.Typing) {
			by[e.UserID] = *e
		}
	}
	out := make([]Presence, 0, len(by))
	for _, p := range by {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Count returns the number of live tab entries.
func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.entries)
}

// Poke schedules one coalesced presence broadcast (same debounce as joins),
// for display-only changes that every page should pick up (e.g. the
// simulated teammate toggle label).
func (h *Hub) Poke() { h.publish() }

// TryJoin is Join with a per-user cap on concurrent tabs: it refuses (false)
// when user already has max other tabs connected. A reconnect of the same
// tab replaces its entry and is never refused. max <= 0 means no cap.
func (h *Hub) TryJoin(p Presence, max int) (uint64, bool) {
	h.mu.Lock()
	if max > 0 {
		n := 0
		for k, e := range h.entries {
			if e.UserID == p.UserID && k != key(p.UserID, p.Tab) {
				n++
			}
		}
		if n >= max {
			h.mu.Unlock()
			return 0, false
		}
	}
	h.gen++
	p.Gen = h.gen
	p.LastSeen = h.now()
	cp := p
	h.entries[key(p.UserID, p.Tab)] = &cp
	h.mu.Unlock()
	h.publish()
	return p.Gen, true
}
