package web

import (
	"strings"
	"testing"

	"pdo/internal/domain"
)

// An intermediateTimer node renders as a BPMN timer event (double ring and
// clock face) with its label and ISO-8601 duration, and gets an event-sized
// box in the layout.
func TestIntermediateTimerRenders(t *testing.T) {
	f := &domain.BpmnFlow{ID: "fl_timer", Key: "test.timer", Name: "Timer", Lanes: []domain.Lane{{ID: "ln_a", Name: "Staff"}},
		Nodes: []domain.Node{
			{ID: "n_start", Type: "startEvent", Label: "Start", LaneID: "ln_a"},
			{ID: "n_wait", Type: "intermediateTimer", Label: "Wait a week", LaneID: "ln_a", Timer: "P7D"},
			{ID: "n_end", Type: "endEvent", Label: "Done", LaneID: "ln_a"},
		},
		Edges: []domain.Edge{{ID: "e1", From: "n_start", To: "n_wait"}, {ID: "e2", From: "n_wait", To: "n_end"}}}
	svg := string(renderFlowSVG(f, domain.NewSnapshot(), "", func(domain.Node) *TargetVM { return nil }))
	for _, want := range []string{`class="ev-timer"`, `class="ev-timer-inner"`, `class="ev-clock"`, `class="ev-clock-hand"`,
		`<title>Timer: P7D</title>`, `class="node-timer" text-anchor="middle">P7D</text>`, `>Wait a week</text>`} {
		if !strings.Contains(svg, want) {
			t.Errorf("timer SVG lacks %q", want)
		}
	}
	n := f.Nodes[1]
	if halfW(n) != evR || halfH(n) != evR {
		t.Fatalf("timer box %vx%v, want event radius %d", halfW(n), halfH(n), evR)
	}
}
