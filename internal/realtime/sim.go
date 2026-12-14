package realtime

import (
	"context"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"
)

// SimWho is the simulated teammate: a distinct, display-only identity. It is
// not a principal, has no memberships and never writes anything; it only
// moves a cursor, selects and says things on the cursor layer.
var SimWho = Who{UserID: "sim_radu", Name: "Radu (sim)", Initials: "RS", Color: "#db2777"}

// SimScript tells the simulated teammate where it can go.
type SimScript struct {
	// ActiveView returns the view real users are on ("" = nobody here).
	ActiveView func() string
	// Anchors returns anchor ids present on a view (from the current HEAD).
	Anchors func(view string) []string
	// Lines returns what the teammate may say on a view.
	Lines func(view string) []string
}

// Sim drives the simulated teammate. One goroutine per project (Run), which
// returns when its context is cancelled.
type Sim struct {
	hub     *CursorHub
	script  SimScript
	enabled atomic.Bool
	Step    time.Duration // cursor update interval (default 110ms)
	rnd     *rand.Rand
	mu      sync.Mutex
}

func NewSim(hub *CursorHub, script SimScript) *Sim {
	s := &Sim{hub: hub, script: script, Step: 110 * time.Millisecond, rnd: rand.New(rand.NewSource(time.Now().UnixNano()))}
	// Off by default: no bot cursor or chat until toggled on manually.
	return s
}

// Enabled reports whether the teammate is shown.
func (s *Sim) Enabled() bool { return s.enabled.Load() }

// SetEnabled turns the teammate on or off; off removes its cursor at once.
func (s *Sim) SetEnabled(on bool) {
	remove := ""
	if !on {
		remove = SimWho.UserID
	}
	// Under the hub lock: a move racing with "off" either lands before the
	// removal or sees enabled=false (MoveSim checks it under the same lock).
	s.hub.Switch(func() { s.enabled.Store(on) }, remove)
}

type simLeg struct {
	view, anchor   string
	x0, y0, x1, y1 float64
	steps, i       int
	sel            string
}

// Run moves the cursor along scripted paths over real anchors until ctx is
// cancelled. Between legs it sometimes selects the anchor it is on and
// sometimes says a line.
func (s *Sim) Run(ctx context.Context) {
	t := time.NewTicker(s.Step)
	defer t.Stop()
	defer s.hub.Remove(SimWho.UserID)
	var leg *simLeg
	sinceChat := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if !s.enabled.Load() {
			leg = nil
			continue
		}
		view := ""
		if s.script.ActiveView != nil {
			view = s.script.ActiveView()
		}
		if view == "" {
			if leg != nil {
				s.hub.Remove(SimWho.UserID)
				leg = nil
			}
			continue
		}
		if leg == nil || leg.view != view || leg.i > leg.steps {
			leg = s.nextLeg(view, leg)
			if leg == nil {
				continue
			}
			sinceChat++
			if sinceChat >= 6 && s.script.Lines != nil {
				if lines := s.script.Lines(view); len(lines) > 0 && s.rnd.Intn(3) == 0 {
					sinceChat = 0
					_ = s.hub.say(SimWho, view, leg.anchor, leg.x1, leg.y1, lines[s.rnd.Intn(len(lines))], true, s.enabled.Load)
				}
			}
		}
		f := float64(leg.i) / float64(leg.steps)
		f = f * f * (3 - 2*f) // ease in-out
		s.hub.MoveSim(SimWho, view, leg.anchor, leg.x0+(leg.x1-leg.x0)*f, leg.y0+(leg.y1-leg.y0)*f, leg.sel, s.enabled.Load)
		leg.i++
	}
}

func (s *Sim) nextLeg(view string, prev *simLeg) *simLeg {
	if s.script.Anchors == nil {
		return nil
	}
	anchors := s.script.Anchors(view)
	if len(anchors) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := anchors[s.rnd.Intn(len(anchors))]
	l := &simLeg{view: view, anchor: a, x0: 0.15 + 0.2*s.rnd.Float64(), y0: 0.2 + 0.3*s.rnd.Float64(),
		x1: 0.45 + 0.4*s.rnd.Float64(), y1: 0.35 + 0.4*s.rnd.Float64(), steps: 10 + s.rnd.Intn(12)}
	if prev != nil && prev.sel != "" && s.rnd.Intn(2) == 0 {
		l.sel = prev.sel // keep a selection for a while
	} else if s.rnd.Intn(4) == 0 {
		l.sel = a
	}
	return l
}
