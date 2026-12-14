package web

import (
	"encoding/json"
	"fmt"
	"html"
	"html/template"
	"sort"
	"strings"

	"pdo/internal/domain"
)

const (
	laneHeader = 96
	colW       = 168
	rowH       = 92
	taskW      = 128
	taskH      = 52
	padTop     = 22
)

type pt struct{ x, y float64 }

// renderFlowSVG draws a BpmnFlow server-side: lanes, tasks, gateways,
// events, boundary errors and conditional edges. Task nodes carry
// data-class:hl so selecting an intent highlights them client-side; the
// server also renders the highlight for the tab's current focus.
func renderFlowSVG(f *domain.BpmnFlow, s *domain.Snapshot, focus string, tgt func(domain.Node) *TargetVM) template.HTML {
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
		for _, e := range f.Edges {
			if nodes[e.From].Type == "boundaryError" {
				viaBoundary[e.To] = true
			}
			if col[e.To] < col[e.From]+1 {
				col[e.To] = col[e.From] + 1
			}
		}
	}
	// Slots within (lane, column).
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
		laneY[i+1] = laneY[i] + float64(rows*rowH+padTop)
	}
	maxCol := 0
	for _, c := range col {
		if c > maxCol {
			maxCol = c
		}
	}
	width := float64(laneHeader + 40 + (maxCol+1)*colW)
	height := laneY[len(f.Lanes)] + 2
	center := map[string]pt{}
	for k, ids := range slots {
		li := laneIdx[k.lane]
		for i, id := range ids {
			center[id] = pt{float64(laneHeader + 30 + k.col*colW + taskW/2), laneY[li] + float64(padTop/2) + float64(i*rowH) + float64(rowH)/2 + 4}
		}
	}
	for _, n := range f.Nodes {
		if n.Type == "boundaryError" {
			h := center[n.AttachedTo]
			center[n.ID] = pt{h.x + taskW/2 - 18, h.y + taskH/2}
		}
	}

	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="bpmn" viewBox="0 0 %.0f %.0f" width="%.0f" height="%.0f" xmlns="http://www.w3.org/2000/svg" role="group" aria-label="BPMN flow %s">`, width, height, width, height, html.EscapeString(f.Key))
	b.WriteString(`<defs><marker id="arr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0,0 L10,5 L0,10 z" fill="#a1a1aa"/></marker></defs>`)
	for i, l := range f.Lanes {
		role := l.ActorRoleID
		if ar, ok := s.ActorRoles[l.ActorRoleID]; ok {
			role = ar.Key
		}
		fmt.Fprintf(&b, `<g class="lane"><rect x="1" y="%.0f" width="%.0f" height="%.0f" class="lane-bg"/><rect x="1" y="%.0f" width="%d" height="%.0f" class="lane-head"/>`,
			laneY[i]+1, width-2, laneY[i+1]-laneY[i], laneY[i]+1, laneHeader-60, laneY[i+1]-laneY[i])
		cy := (laneY[i] + laneY[i+1]) / 2
		fmt.Fprintf(&b, `<text x="20" y="%.0f" class="lane-label" transform="rotate(-90 20 %.0f)" text-anchor="middle">%s</text>`, cy, cy, html.EscapeString(l.Name))
		fmt.Fprintf(&b, `<text x="44" y="%.0f" class="lane-role">%s</text></g>`, laneY[i]+16, html.EscapeString(role))
	}
	// edges
	for _, e := range f.Edges {
		from, to := nodes[e.From], nodes[e.To]
		a, z := center[e.From], center[e.To]
		start := pt{a.x + halfW(from), a.y}
		if from.Type == "boundaryError" {
			start = pt{a.x, a.y + 10}
		}
		end := pt{z.x - halfW(to), z.y}
		var d string
		switch {
		case from.Type == "boundaryError":
			d = fmt.Sprintf("M%.0f,%.0f L%.0f,%.0f L%.0f,%.0f", start.x, start.y, start.x, end.y, end.x, end.y)
		case abs(start.y-end.y) < 1:
			d = fmt.Sprintf("M%.0f,%.0f L%.0f,%.0f", start.x, start.y, end.x, end.y)
		default:
			mx := start.x + 22
			d = fmt.Sprintf("M%.0f,%.0f L%.0f,%.0f L%.0f,%.0f L%.0f,%.0f", start.x, start.y, mx, start.y, mx, end.y, end.x, end.y)
		}
		cls := "edge"
		if from.Type == "boundaryError" {
			cls += " edge-err"
		}
		fmt.Fprintf(&b, `<path d="%s" class="%s" marker-end="url(#arr)"/>`, d, cls)
		label := e.Condition
		if e.IsDefault {
			if label == "" {
				label = "default"
			} else {
				label += " (default)"
			}
		}
		if label != "" {
			lx, ly := start.x+28, start.y-6
			if abs(start.y-end.y) >= 1 && from.Type != "boundaryError" {
				lx, ly = start.x+28, end.y-6
			}
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="edge-label">%s</text>`, lx, ly, html.EscapeString(label))
		}
	}
	// nodes
	for _, n := range f.Nodes {
		c := center[n.ID]
		ikey := ""
		if it, ok := s.Intents[n.IntentID]; ok {
			ikey = it.Key
		}
		if n.Type == "boundaryError" {
			if host, ok := nodes[n.AttachedTo]; ok {
				if it, ok := s.Intents[host.IntentID]; ok {
					ikey = it.Key
				}
			}
		}
		cls := "node node-" + n.Type
		attrs := fmt.Sprintf(` data-anchor="%s"`, html.EscapeString(anchorNode(n.ID)))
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
			attrs += fmt.Sprintf(` data-intent="%s" tabindex="0" role="button" aria-label="%s"`, html.EscapeString(ikey), html.EscapeString(n.Label+", intent "+ikey))
			if it, ok := s.Intents[n.IntentID]; ok && it.Status == domain.StatusStale {
				cls += " stale"
			}
		}
		fmt.Fprintf(&b, `<g class="%s"%s>`, cls, attrs)
		switch n.Type {
		case "startEvent":
			fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="16" class="ev-start"/>`, c.x, c.y)
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="node-sub" text-anchor="middle">%s</text>`, c.x, c.y+32, html.EscapeString(n.Label))
		case "endEvent":
			fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="16" class="ev-end"/>`, c.x, c.y)
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="node-sub" text-anchor="middle">%s</text>`, c.x, c.y+34, html.EscapeString(n.Label))
		case "exclusiveGateway", "parallelGateway":
			fmt.Fprintf(&b, `<path d="M%.0f,%.0f L%.0f,%.0f L%.0f,%.0f L%.0f,%.0f Z" class="gw"/>`, c.x, c.y-22, c.x+22, c.y, c.x, c.y+22, c.x-22, c.y)
			if n.Type == "parallelGateway" {
				fmt.Fprintf(&b, `<path d="M%.0f,%.0f V%.0f M%.0f,%.0f H%.0f" class="gw-mark"/>`, c.x, c.y-8, c.y+8, c.x-8, c.y, c.x+8)
			} else {
				fmt.Fprintf(&b, `<path d="M%.0f,%.0f L%.0f,%.0f M%.0f,%.0f L%.0f,%.0f" class="gw-mark"/>`, c.x-6, c.y-6, c.x+6, c.y+6, c.x+6, c.y-6, c.x-6, c.y+6)
			}
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="node-sub" text-anchor="middle">%s</text>`, c.x, c.y-30, html.EscapeString(n.Label))
		case "boundaryError":
			fmt.Fprintf(&b, `<circle cx="%.0f" cy="%.0f" r="11" class="ev-err"/><use href="#i-zap" x="%.0f" y="%.0f" width="12" height="12" class="err-mark"/>`, c.x, c.y, c.x-6, c.y-6)
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="node-err">%s</text>`, c.x+15, c.y+16, html.EscapeString(n.ErrorCode))
		default:
			fmt.Fprintf(&b, `<rect x="%.0f" y="%.0f" width="%d" height="%d" rx="8" class="task"/>`, c.x-taskW/2, c.y-taskH/2, taskW, taskH)
			fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="task-label" text-anchor="middle">%s</text>`, c.x, c.y-4, html.EscapeString(n.Label))
			if ikey != "" {
				fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="task-intent" text-anchor="middle">%s</text>`, c.x, c.y+13, html.EscapeString(ikey))
			}
			if n.Type == "userTask" {
				fmt.Fprintf(&b, `<text x="%.0f" y="%.0f" class="task-kind">user</text>`, c.x-taskW/2+6, c.y-taskH/2+11)
			}
		}
		b.WriteString(`</g>`)
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

func halfW(n domain.Node) float64 {
	switch n.Type {
	case "startEvent", "endEvent":
		return 16
	case "exclusiveGateway", "parallelGateway":
		return 22
	case "boundaryError":
		return 11
	}
	return taskW / 2
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// jsString encodes s as a JS string literal (JSON: quotes, backslashes, <, >,
// &, U+2028/9 escaped) for use inside Datastar expressions. The caller still
// HTML-escapes the whole attribute value.
func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
