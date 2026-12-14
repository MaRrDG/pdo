package web

import (
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"regexp"
	"sort"
	"strings"

	"pdo/internal/domain"
)

// BPMN layout grid (SVG user units). Columns come from longest-path layering,
// rows from the number of nodes sharing a (lane, column) slot.
const (
	laneBand = 36  // rotated lane-name band on the left of each lane
	lanePadL = 36  // gap between the band and the first column
	lanePadT = 30  // room for the role tag at the top of a lane
	lanePadB = 10  // breathing room under the last row
	padR     = 56  // right margin after the last column
	colW     = 188 // column pitch
	rowH     = 108 // row pitch inside a lane
	taskW    = 152
	taskH    = 58
	gwR      = 22 // gateway half-diagonal
	evR      = 16 // start/end event radius
	errR     = 11 // boundary error event radius
	cornerR  = 10 // rounded corner radius of orthogonal edges
)

type pt struct{ x, y float64 }

var svgIDRe = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// renderFlowSVG draws a BpmnFlow server-side: lanes with headers, rounded
// tasks with the intent key as subtitle, diamond gateways, start/end events,
// boundary error events on their host's border and orthogonal edges with
// rounded corners, arrowheads and condition pills. Intent-bearing nodes carry
// the TargetVM attributes (data-tgt, data-anchor, data-class:is-sel) so they
// are selectable and highlight with $sel; the server also renders the
// highlight for the tab's current focus. Every node keeps a data-anchor.
func renderFlowSVG(f *domain.BpmnFlow, s *domain.Snapshot, focus string, tgt func(domain.Node) *TargetVM) template.HTML {
	e := html.EscapeString
	nodes := map[string]domain.Node{}
	for _, n := range f.Nodes {
		nodes[n.ID] = n
	}
	// Longest-path column layering (boundary events share their host's column).
	col := map[string]int{}
	for _, n := range f.Nodes {
		col[n.ID] = 0
	}
	viaBoundary := map[string]bool{}
	for i := 0; i < len(f.Nodes)+2; i++ {
		for _, n := range f.Nodes {
			if n.Type == "boundaryError" {
				if c, ok := col[n.AttachedTo]; ok && col[n.ID] != c {
					col[n.ID] = c
				}
			}
		}
		for _, ed := range f.Edges {
			if nodes[ed.From].Type == "boundaryError" {
				viaBoundary[ed.To] = true
			}
			if _, ok := nodes[ed.To]; !ok {
				continue
			}
			if col[ed.To] < col[ed.From]+1 && col[ed.From] < len(f.Nodes) {
				col[ed.To] = col[ed.From] + 1
			}
		}
	}
	// Slots within (lane, column): main-path nodes first, error paths below.
	laneIdx := map[string]int{}
	for i, l := range f.Lanes {
		laneIdx[l.ID] = i
	}
	type key struct {
		lane string
		col  int
	}
	slots := map[key][]string{}
	order := append([]domain.Node(nil), f.Nodes...)
	sort.SliceStable(order, func(i, j int) bool { return !viaBoundary[order[i].ID] && viaBoundary[order[j].ID] })
	for _, n := range order {
		if n.Type == "boundaryError" {
			continue
		}
		k := key{n.LaneID, col[n.ID]}
		slots[k] = append(slots[k], n.ID)
	}
	laneRows := make([]int, len(f.Lanes))
	for k, ids := range slots {
		if i, ok := laneIdx[k.lane]; ok && len(ids) > laneRows[i] {
			laneRows[i] = len(ids)
		}
	}
	laneY := make([]float64, len(f.Lanes)+1)
	for i := range f.Lanes {
		rows := laneRows[i]
		if rows == 0 {
			rows = 1
		}
		laneY[i+1] = laneY[i] + float64(lanePadT+rows*rowH+lanePadB)
	}
	maxCol := 0
	for _, c := range col {
		if c > maxCol {
			maxCol = c
		}
	}
	x0 := float64(laneBand + lanePadL + taskW/2)
	width := x0 + float64(maxCol*colW) + taskW/2 + padR
	height := laneY[len(f.Lanes)]
	if height < rowH {
		height = rowH
	}
	center := map[string]pt{}
	for k, ids := range slots {
		li, ok := laneIdx[k.lane]
		if !ok {
			continue
		}
		for i, id := range ids {
			center[id] = pt{x0 + float64(k.col*colW), laneY[li] + lanePadT + float64(i*rowH) + rowH/2}
		}
	}
	for _, n := range f.Nodes {
		if n.Type == "boundaryError" {
			if h, ok := center[n.AttachedTo]; ok {
				// on the host's bottom border, towards its right corner
				center[n.ID] = pt{h.x + taskW/2 - 18, h.y + taskH/2}
			}
		}
	}

	uid := svgIDRe.ReplaceAllString(f.ID, "_")
	arr, arrErr := "arr-"+uid, "arr-err-"+uid
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="bpmn" viewBox="0 0 %.0f %.0f" width="%.0f" height="%.0f" xmlns="http://www.w3.org/2000/svg" role="group" aria-label="BPMN flow %s">`, width, height, width, height, e(f.Key))
	fmt.Fprintf(&b, `<defs><marker id="%s" viewBox="0 0 10 10" refX="10" refY="5" markerWidth="9" markerHeight="9" markerUnits="userSpaceOnUse" orient="auto-start-reverse"><path d="M0,1 L10,5 L0,9 z" class="arrow"/></marker>`, arr)
	fmt.Fprintf(&b, `<marker id="%s" viewBox="0 0 10 10" refX="10" refY="5" markerWidth="9" markerHeight="9" markerUnits="userSpaceOnUse" orient="auto-start-reverse"><path d="M0,1 L10,5 L0,9 z" class="arrow-err"/></marker></defs>`, arrErr)

	// lanes
	for i, l := range f.Lanes {
		role := l.ActorRoleID
		if ar, ok := s.ActorRoles[l.ActorRoleID]; ok {
			role = ar.Key
		}
		name := l.Name
		if name == "" {
			name = role
		}
		y, h := laneY[i], laneY[i+1]-laneY[i]
		cy := y + h/2
		fmt.Fprintf(&b, `<g class="lane"><rect x="0.5" y="%.1f" width="%.0f" height="%.0f" class="lane-bg"/>`, y+0.5, width-1, h)
		fmt.Fprintf(&b, `<rect x="0.5" y="%.1f" width="%d" height="%.0f" class="lane-band"/>`, y+0.5, laneBand, h)
		fmt.Fprintf(&b, `<text x="%d" y="%.0f" class="lane-label" transform="rotate(-90 %d %.0f)" text-anchor="middle" dominant-baseline="central">%s</text>`, laneBand/2, cy, laneBand/2, cy, e(name))
		if role != "" {
			tw := textW(role, 5.6) + 12
			fmt.Fprintf(&b, `<rect x="%d" y="%.0f" width="%.0f" height="16" rx="8" class="lane-role-bg"/><text x="%d" y="%.0f" class="lane-role">%s</text>`,
				laneBand+10, y+9, tw, laneBand+16, y+20.5, e(role))
		}
		b.WriteString(`</g>`)
	}

	// edges, then their labels on top
	var labels strings.Builder
	for _, ed := range f.Edges {
		from, okF := nodes[ed.From]
		to, okT := nodes[ed.To]
		a, okA := center[ed.From]
		z, okZ := center[ed.To]
		if !okF || !okT || !okA || !okZ {
			continue
		}
		end := pt{z.x - halfW(to), z.y}
		var pts []pt
		var lab pt // label anchor: start of the final horizontal approach
		switch {
		case from.Type == "boundaryError":
			start := pt{a.x, a.y + errR}
			pts = []pt{start, {start.x, end.y}, end}
			lab = pt{start.x + 8, end.y - 8}
		case abs(a.y-z.y) < 1 && z.x > a.x:
			start := pt{a.x + halfW(from), a.y}
			pts = []pt{start, end}
			lab = pt{start.x + 8, start.y - 8}
		case isGateway(from) && z.x > a.x && clearColumn(a.x, a.y, z.y, ed.From, ed.To, nodes, center):
			// BPMN habit: a gateway branch leaves from the top or bottom vertex
			dir := 1.0
			if z.y < a.y {
				dir = -1
			}
			start := pt{a.x, a.y + dir*gwR}
			pts = []pt{start, {a.x, end.y}, end}
			lab = pt{a.x + 10, end.y - 8}
		case z.x > a.x:
			start := pt{a.x + halfW(from), a.y}
			mx := (start.x + end.x) / 2
			pts = []pt{start, {mx, start.y}, {mx, end.y}, end}
			lab = pt{mx + 8, end.y - 8}
		default: // back edge: loop under the source and come in from the left
			start := pt{a.x, a.y + halfH(from)}
			low := maxf(a.y+halfH(from), z.y+halfH(to)) + 26
			pts = []pt{start, {start.x, low}, {end.x - 24, low}, {end.x - 24, end.y}, end}
			lab = pt{end.x - 20, low - 6}
		}
		cls, mk := "edge", arr
		if from.Type == "boundaryError" {
			cls, mk = "edge edge-err", arrErr
		}
		fmt.Fprintf(&b, `<path d="%s" class="%s" marker-end="url(#%s)"/>`, roundedPath(pts, cornerR), cls, mk)
		label := ed.Condition
		if ed.IsDefault {
			if label == "" {
				label = "default"
			} else {
				label += " (default)"
			}
		}
		if label != "" {
			tw := textW(label, 5.6)
			fmt.Fprintf(&labels, `<g class="edge-label"><rect x="%.0f" y="%.0f" width="%.0f" height="16" rx="5" class="edge-pill"/><text x="%.0f" y="%.0f">%s</text></g>`,
				lab.x-5, lab.y-11.5, tw+10, lab.x, lab.y, e(label))
		}
	}
	b.WriteString(labels.String())

	// gateways whose branches leave upwards keep their label below
	labelBelow := map[string]bool{}
	for _, ed := range f.Edges {
		if a, ok := center[ed.From]; ok {
			if z, ok := center[ed.To]; ok && z.y < a.y-1 {
				labelBelow[ed.From] = true
			}
		}
	}

	// nodes: boundary events last so they sit on top of their host's border
	drawOrder := append([]domain.Node(nil), f.Nodes...)
	sort.SliceStable(drawOrder, func(i, j int) bool {
		return drawOrder[i].Type != "boundaryError" && drawOrder[j].Type == "boundaryError"
	})
	for _, n := range drawOrder {
		c, ok := center[n.ID]
		if !ok {
			continue
		}
		ikey := ""
		var intent *domain.Intent
		if it, ok := s.Intents[n.IntentID]; ok {
			ikey, intent = it.Key, it
		}
		if n.Type == "boundaryError" {
			if host, ok := nodes[n.AttachedTo]; ok {
				if it, ok := s.Intents[host.IntentID]; ok {
					ikey, intent = it.Key, it
				}
			}
		}
		cls := "node node-" + n.Type
		attrs := fmt.Sprintf(` data-anchor="%s"`, e(anchorNode(n.ID)))
		if ikey != "" {
			if ikey == focus {
				cls += " is-sel"
			}
			host := n
			if n.Type == "boundaryError" {
				host = nodes[n.AttachedTo]
				host.ID = n.ID
			}
			if tgt != nil {
				if t := tgt(host); t != nil {
					t.Anchor = anchorNode(n.ID)
					attrs = " " + string(t.Attrs())
				}
			}
			aria := n.Label + ", intent " + ikey
			if n.Type == "boundaryError" {
				aria = "Error " + n.ErrorCode + " on " + nodes[n.AttachedTo].Label + ", intent " + ikey
			}
			attrs += fmt.Sprintf(` data-intent="%s" tabindex="0" role="button" aria-label="%s"`, e(ikey), e(aria))
			if intent != nil && intent.Status == domain.StatusStale {
				cls += " stale"
			}
		}
		fmt.Fprintf(&b, `<g class="%s"%s>`, cls, attrs)
		switch n.Type {
		case "startEvent":
			fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="%d" class="ev-start"/>`, c.x, c.y, evR)
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="node-sub" text-anchor="middle">%s</text>`, c.x, c.y+evR+16, e(n.Label))
		case "endEvent":
			fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="%d" class="ev-end"/>`, c.x, c.y, evR)
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="node-sub" text-anchor="middle">%s</text>`, c.x, c.y+evR+17, e(n.Label))
		case "intermediateTimer":
			// BPMN intermediate timer: double ring with a clock face.
			fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="%d" class="ev-timer"/><circle cx="%.0f" cy="%.0f" r="%d" class="ev-timer-inner"/>`, c.x, c.y, evR, c.x, c.y, evR-3)
			fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="8" class="ev-clock"/><path d="M%.0f,%.0f V%.0f L%.0f,%.0f" class="ev-clock-hand"/>`, c.x, c.y, c.x, c.y-5.5, c.y, c.x+3.5, c.y+2.5)
			if n.Timer != "" {
				fmt.Fprintf(&b, `<title>Timer: %s</title>`, e(n.Timer))
			}
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="node-sub" text-anchor="middle">%s</text>`, c.x, c.y+evR+16, e(n.Label))
			if n.Timer != "" {
				fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="node-timer" text-anchor="middle">%s</text>`, c.x, c.y+evR+29, e(n.Timer))
			}
		case "exclusiveGateway", "parallelGateway", "inclusiveGateway", "eventBasedGateway":
			fmt.Fprintf(&b, `<path d="M%.0f,%.0f L%.0f,%.0f L%.0f,%.0f L%.0f,%.0f Z" class="gw"/>`, c.x, c.y-gwR, c.x+gwR, c.y, c.x, c.y+gwR, c.x-gwR, c.y)
			switch n.Type {
			case "parallelGateway":
				fmt.Fprintf(&b, `<path d="M%.0f,%.0f V%.0f M%.0f,%.0f H%.0f" class="gw-mark"/>`, c.x, c.y-8, c.y+8, c.x-8, c.y, c.x+8)
			case "inclusiveGateway", "eventBasedGateway":
				fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="7" class="gw-mark"/>`, c.x, c.y)
			default:
				fmt.Fprintf(&b, `<path d="M%.0f,%.0f L%.0f,%.0f M%.0f,%.0f L%.0f,%.0f" class="gw-mark"/>`, c.x-6, c.y-6, c.x+6, c.y+6, c.x+6, c.y-6, c.x-6, c.y+6)
			}
			ly := c.y - gwR - 9
			if labelBelow[n.ID] {
				ly = c.y + gwR + 17
			}
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="node-sub gw-label" text-anchor="middle">%s</text>`, c.x, ly, e(n.Label))
		case "boundaryError":
			fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="%d" class="ev-err"/><circle cx="%.0f" cy="%.0f" r="%d" class="ev-err-inner"/>`, c.x, c.y, errR, c.x, c.y, errR-3)
			fmt.Fprintf(&b, `<path d="M%.1f,%.1f l-3.2,4.6 h3.4 l-2.4,4.4 l5.6,-6 h-3.4 l2.2,-3 z" class="err-mark"/>`, c.x+0.6, c.y-5.6)
			code := n.ErrorCode
			if code == "" {
				code = n.Label
			}
			// label under the host, left of the outgoing error edge
			tw := textW(code, 6.1)
			lx, ly := c.x-errR-6-tw, c.y+errR+18
			fmt.Fprintf(&b, `<rect x="%.0f" y="%.0f" width="%.0f" height="16" rx="5" class="err-pill"/><text x="%.0f" y="%.0f" class="node-err">%s</text>`,
				lx-5, ly-11.5, tw+10, lx, ly, e(code))
		default: // userTask, serviceTask, task, ...
			fmt.Fprintf(&b, `<rect x="%.0f" y="%.0f" width="%d" height="%d" rx="10" class="task"/>`, c.x-taskW/2, c.y-taskH/2, taskW, taskH)
			if n.Type == "userTask" {
				// Lucide "user", drawn small in the top-left corner
				fmt.Fprintf(&b, `<g class="task-kind" transform="translate(%.0f %.0f) scale(0.5)"><path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2"/><circle cx="12" cy="7" r="4"/><title>User task</title></g>`, c.x-taskW/2+7, c.y-taskH/2+6)
			} else if n.Type == "serviceTask" {
				fmt.Fprintf(&b, `<g class="task-kind" transform="translate(%.0f %.0f) scale(0.5)"><circle cx="12" cy="12" r="3"/><path d="M12 2v3M12 19v3M2 12h3M19 12h3M4.9 4.9l2.1 2.1M17 17l2.1 2.1M4.9 19.1 7 17M17 7l2.1-2.1"/><title>Service task</title></g>`, c.x-taskW/2+7, c.y-taskH/2+6)
			}
			lines := wrapLabel(n.Label, 20)
			ty := c.y - 5
			if ikey == "" {
				ty = c.y + 4
			}
			if len(lines) == 2 {
				ty -= 7
			}
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="task-label" text-anchor="middle">`, c.x, ty)
			for i, ln := range lines {
				if i == 0 {
					fmt.Fprintf(&b, `<tspan x="%.0f">%s</tspan>`, c.x, e(ln))
				} else {
					fmt.Fprintf(&b, `<tspan x="%.0f" dy="14">%s</tspan>`, c.x, e(ln))
				}
			}
			b.WriteString(`</text>`)
			if ikey != "" {
				fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="task-intent" text-anchor="middle">%s</text>`, c.x, c.y+taskH/2-14, e(shortKey(ikey, 24)))
			}
		}
		b.WriteString(`</g>`)
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

func isGateway(n domain.Node) bool { return strings.HasSuffix(n.Type, "Gateway") }

// clearColumn reports whether a vertical segment at x from y0 to y1 misses
// every node other than from and to.
func clearColumn(x, y0, y1 float64, from, to string, nodes map[string]domain.Node, center map[string]pt) bool {
	lo, hi := y0, y1
	if lo > hi {
		lo, hi = hi, lo
	}
	for id, c := range center {
		if id == from || id == to {
			continue
		}
		n := nodes[id]
		if n.Type == "boundaryError" && n.AttachedTo == from {
			continue
		}
		if abs(c.x-x) < halfW(n)+6 && c.y+halfH(n) > lo && c.y-halfH(n) < hi {
			return false
		}
	}
	return true
}

// roundedPath turns an orthogonal polyline into an SVG path whose bends are
// quarter-rounded with radius r (clamped to half of the shorter segment).
func roundedPath(pts []pt, r float64) string {
	if len(pts) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "M%.1f,%.1f", pts[0].x, pts[0].y)
	for i := 1; i < len(pts)-1; i++ {
		p, c, n := pts[i-1], pts[i], pts[i+1]
		d1, d2 := dist(p, c), dist(c, n)
		rr := minf(r, minf(d1/2, d2/2))
		if rr < 0.5 {
			fmt.Fprintf(&b, " L%.1f,%.1f", c.x, c.y)
			continue
		}
		a := pt{c.x + (p.x-c.x)/d1*rr, c.y + (p.y-c.y)/d1*rr}
		z := pt{c.x + (n.x-c.x)/d2*rr, c.y + (n.y-c.y)/d2*rr}
		fmt.Fprintf(&b, " L%.1f,%.1f Q%.1f,%.1f %.1f,%.1f", a.x, a.y, c.x, c.y, z.x, z.y)
	}
	last := pts[len(pts)-1]
	fmt.Fprintf(&b, " L%.1f,%.1f", last.x, last.y)
	return b.String()
}

// wrapLabel splits a task label into at most two lines of about max runes.
func wrapLabel(s string, max int) []string {
	if len([]rune(s)) <= max {
		return []string{s}
	}
	var l1, l2 []string
	n := 0
	for _, w := range strings.Fields(s) {
		wl := len([]rune(w))
		if len(l2) == 0 && (n == 0 || n+wl <= max) {
			l1 = append(l1, w)
			n += wl + 1
			continue
		}
		l2 = append(l2, w)
	}
	if len(l2) == 0 {
		return []string{strings.Join(l1, " ")}
	}
	second := strings.Join(l2, " ")
	if rs := []rune(second); len(rs) > max {
		second = string(rs[:max-3]) + "..."
	}
	return []string{strings.Join(l1, " "), second}
}

// shortKey keeps the tail of a long dotted intent key (the specific part).
func shortKey(k string, max int) string {
	r := []rune(k)
	if len(r) <= max {
		return k
	}
	return "..." + string(r[len(r)-(max-3):])
}

// textW estimates the rendered width of a short label.
func textW(s string, perRune float64) float64 { return float64(len([]rune(s))) * perRune }

func halfW(n domain.Node) float64 {
	switch {
	case n.Type == "startEvent" || n.Type == "endEvent" || n.Type == "intermediateTimer":
		return evR
	case isGateway(n):
		return gwR
	case n.Type == "boundaryError":
		return errR
	}
	return taskW / 2
}

func halfH(n domain.Node) float64 {
	switch {
	case n.Type == "startEvent" || n.Type == "endEvent" || n.Type == "intermediateTimer":
		return evR
	case isGateway(n):
		return gwR
	case n.Type == "boundaryError":
		return errR
	}
	return taskH / 2
}

func dist(a, b pt) float64 { return abs(a.x-b.x) + abs(a.y-b.y) } // orthogonal segments only

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

func minf(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// jsString encodes s as a JS string literal (JSON: quotes, backslashes, <, >,
// &, U+2028/9 escaped) for use inside Datastar expressions. The caller still
// HTML-escapes the whole attribute value.
func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
