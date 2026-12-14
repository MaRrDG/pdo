package web

// Intents & BPMN view model: branch picker, intent chip rail, flow canvases
// (with a switcher when a branch has several flows) and the inspector drawer.

import (
	"encoding/json"
	"fmt"
	"html/template"
	"sort"
	"strings"

	"pdo/internal/domain"
	"pdo/internal/policy"
	"pdo/internal/realtime"
)

// ---------------------------------------------------------------- intents

type FieldVM struct {
	Name, Type, Constraints string
	Required                bool
}

// UseVM is one place an intent is used: a flow (with the nodes that call it)
// or a wireframe screen.
type UseVM struct {
	Kind, Name, Key, Detail, Status, Href string
}

type IntentCardVM struct {
	ID, Key, Name, Desc, Status string
	Locked                      bool
	LockReason                  string
	Input, Output               []FieldVM
	Errors                      []domain.ErrorSpec
	Roles, Reqs, Pre, Emits     []string
	Effects                     []string
	Viewers                     []PresVM
	Badge, BadgeClass           string
	CanValidate, Selected       bool
	Slot                        string
	Branch                      string
	Nodes                       []string
	Flows, Screens              []UseVM
	Impact                      string
	Stale                       bool
	Amb                         []AmbVM
	T                           TargetVM
}

type BranchNavVM struct {
	Key, Name, Href string
	Depth, Count    int
	Active          bool
	Dots            []PresVM
	Slot            string
}

type FlowVM struct {
	ID, Key, Name, Status string
	Locked, CanValidate   bool
	Default               bool // shown first when the branch has several flows
	SVG                   template.HTML
	Errors                []string
	Lanes                 []string
	Tasks                 int
	T                     TargetVM
}

type IntentsVM struct {
	Nav        []BranchNavVM
	Branch     string
	BranchName string
	Cards      []IntentCardVM
	Flows      []FlowVM
	MultiFlow  bool
	Group      string // DOM id of the flow group (flow switcher scope)
	DrawerKeys string // JS array literal of intent keys (opens the drawer)
}

func fieldVMs(fs []domain.FieldSpec) []FieldVM {
	var out []FieldVM
	for _, f := range fs {
		fv := FieldVM{Name: f.Name, Type: f.Type, Required: f.Required}
		var parts []string
		keys := make([]string, 0, len(f.Constraints))
		for k := range f.Constraints {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf("%s %v", strings.ReplaceAll(k, "_", " "), f.Constraints[k]))
		}
		if len(f.EnumValues) > 0 {
			parts = append(parts, "one of "+strings.Join(f.EnumValues, ", "))
		}
		if f.RefEntity != "" {
			parts = append(parts, "refers to "+f.RefEntity)
		}
		fv.Constraints = strings.Join(parts, ", ")
		out = append(out, fv)
	}
	return out
}

// editBadge tells the viewer what an edit to this entity would do for them.
func (s *Server) editBadge(c *pageCtx, entityType, id string) (string, string) {
	op := domain.Op{Kind: domain.OpUpdate, EntityType: entityType, EntityID: id, Path: "/description"}
	d := policy.Evaluate(c.p, op, c.snap, s.app.Perms())
	switch d.Effect {
	case policy.Allow:
		if d.LockOverride {
			return "Locked, you may override", "pill-warn"
		}
		return "You can edit", "pill-ok"
	case policy.RequireApproval:
		return "Edits need approval: " + d.Reasons[0].Code, "pill-amber"
	}
	return "Read only", "pill-muted"
}

// intentUses lists the flows (and their nodes) and wireframe screens that
// call or bind the intent: what an edit to it can make stale.
func (s *Server) intentUses(c *pageCtx, it *domain.Intent) (flows, screens []UseVM) {
	sn := c.snap
	nodeIntent := map[string]string{} // flow node id -> intent id
	for _, id := range sn.IDs(domain.TypeFlow) {
		f := sn.Flows[id]
		var labels []string
		for _, n := range f.Nodes {
			nodeIntent[n.ID] = n.IntentID
			if n.IntentID == it.ID {
				labels = append(labels, n.Label)
			}
		}
		if len(labels) > 0 {
			bk := ""
			if b, ok := sn.Branches[f.BranchID]; ok {
				bk = b.Key
			}
			flows = append(flows, UseVM{Kind: "flow", Name: f.Name, Key: f.Key, Detail: strings.Join(labels, ", "), Status: string(f.Status),
				Href: s.hrefFor("intents", c.q, map[string]string{"branch": bk, "focus": it.Key})})
		}
	}
	for _, id := range sn.IDs(domain.TypeWireframe) {
		w := sn.Wireframes[id]
		bk := ""
		if b, ok := sn.Branches[w.BranchID]; ok {
			bk = b.Key
		}
		for _, sc := range w.Screens {
			var how []string
			for _, cp := range sc.Components {
				if cp.IntentID == it.ID {
					how = append(how, noGlyph(cp.Label))
				} else if cp.Bind != nil && cp.Bind.IntentID == it.ID {
					how = append(how, noGlyph(cp.Label)+" ("+cp.Bind.Side+")")
				}
			}
			for _, nid := range sc.FlowNodeIDs {
				if nodeIntent[nid] == it.ID && len(how) == 0 {
					how = append(how, "flow step")
				}
			}
			if len(how) > 0 {
				screens = append(screens, UseVM{Kind: "screen", Name: sc.Name, Key: w.Key, Detail: strings.Join(uniq(how), ", "), Status: string(sc.Status),
					Href: s.hrefFor("wireframe", c.q, map[string]string{"branch": bk, "focus": ""})})
			}
		}
	}
	return flows, screens
}

func impactNote(it *domain.Intent, locked bool, flows, screens int) string {
	where := ""
	switch {
	case flows > 0 && screens > 0:
		where = fmt.Sprintf("%d %s and %d %s", flows, plural(flows, "flow", "flows"), screens, plural(screens, "screen", "screens"))
	case flows > 0:
		where = fmt.Sprintf("%d %s", flows, plural(flows, "flow", "flows"))
	case screens > 0:
		where = fmt.Sprintf("%d %s", screens, plural(screens, "screen", "screens"))
	}
	switch {
	case it.Status == domain.StatusStale:
		if where != "" {
			return "Stale: an upstream change touched this intent. Re-validate it; the " + where + " using it stay stale until then."
		}
		return "Stale: an upstream change touched this intent. Re-validate it."
	case where == "":
		return "Nothing uses this intent yet, so a change has no downstream impact."
	case locked:
		return "Locked. A change goes through approval and can mark the " + where + " using it as stale."
	}
	return "A change can mark the " + where + " using it as stale."
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (s *Server) intentsVM(c *pageCtx, pg *Page) *IntentsVM {
	sn := c.snap
	branchKey := c.q.Get("branch")
	if branchKey == "" || sn.BranchByKey(branchKey) == nil {
		branchKey = s.demo.IntentsBranch
		if it := sn.IntentByKey(c.focus); it != nil {
			branchKey = sn.Branches[it.BranchID].Key
		}
	}
	pg.BranchKey = branchKey
	sel := sn.BranchByKey(branchKey)
	vm := &IntentsVM{Branch: branchKey, Group: slotID("flows", branchKey)}
	for _, b := range sn.SortedBranches() {
		n := 0
		for _, it := range sn.Intents {
			if sn.IsBranchWithin(it.BranchID, b.ID) {
				n++
			}
		}
		key := b.Key
		vm.Nav = append(vm.Nav, BranchNavVM{Key: b.Key, Name: b.Name, Depth: sn.BranchDepth(b.ID), Count: n, Active: b.Key == branchKey,
			Href: s.hrefFor("intents", c.q, map[string]string{"branch": b.Key, "focus": ""}), Slot: slotID("ib", b.Key),
			Dots: s.others(c, func(e realtime.Presence) bool { return e.BranchKey == key })})
	}
	if sel == nil {
		return vm
	}
	vm.BranchName = sel.Name
	nodesOf := map[string][]string{}
	for _, id := range sn.IDs(domain.TypeFlow) {
		for _, n := range sn.Flows[id].Nodes {
			if n.IntentID != "" {
				nodesOf[n.IntentID] = append(nodesOf[n.IntentID], n.Label)
			}
		}
	}
	var keys []string
	for _, id := range sn.IDs(domain.TypeIntent) {
		it := sn.Intents[id]
		if !sn.IsBranchWithin(it.BranchID, sel.ID) {
			continue
		}
		key := it.Key
		keys = append(keys, key)
		card := IntentCardVM{ID: it.ID, Key: it.Key, Name: it.Name, Desc: it.Description, Status: string(it.Status),
			Input: fieldVMs(it.Input), Output: fieldVMs(it.Output), Errors: it.Errors, Roles: roleKeys(sn, it.AllowedActorRoles),
			Reqs: reqKeys(sn, it.Trace.RequirementIDs), Pre: it.Preconditions, Emits: it.Emits, Selected: it.Key == c.focus,
			Slot: slotID("ic", it.Key), Branch: sn.Branches[it.BranchID].Key, Nodes: nodesOf[it.ID], Stale: it.Status == domain.StatusStale,
			T: s.target(c, domain.TypeIntent, it.ID, "", it.Key, anchorIntent(it.Key), it.Key, "Intent", it.Trace.RequirementIDs)}
		for _, e := range it.Effects {
			card.Effects = append(card.Effects, noGlyph(fmt.Sprintf("%s: %s to %s", e.Entity, e.From, e.To)))
		}
		for _, a := range it.Ambiguities {
			card.Amb = append(card.Amb, AmbVM{Text: a.Text, Assumption: a.Assumption, By: s.app.UserName(a.RaisedBy)})
		}
		if l := lockOf(sn, domain.TypeIntent, it.ID); l != nil {
			card.Locked, card.LockReason = true, l.Reason
		}
		card.Flows, card.Screens = s.intentUses(c, it)
		card.Impact = impactNote(it, card.Locked, len(card.Flows), len(card.Screens))
		card.Badge, card.BadgeClass = s.editBadge(c, domain.TypeIntent, it.ID)
		card.Viewers = s.others(c, func(e realtime.Presence) bool { return e.Focus == key })
		if c.ver.ID == c.head.ID && it.Status != domain.StatusValidated {
			op := domain.Op{Kind: domain.OpTransition, EntityType: domain.TypeIntent, EntityID: it.ID, Path: "/status", Before: domain.MustJSON(it.Status), After: domain.MustJSON(domain.StatusValidated)}
			card.CanValidate = policy.Evaluate(c.p, op, sn, s.app.Perms()).Effect == policy.Allow
		}
		vm.Cards = append(vm.Cards, card)
	}
	kb, _ := json.Marshal(keys)
	vm.DrawerKeys = string(kb)
	focusIntent := sn.IntentByKey(c.focus)
	defaultIdx := -1
	for _, id := range sn.IDs(domain.TypeFlow) {
		f := sn.Flows[id]
		if !sn.IsBranchWithin(f.BranchID, sel.ID) && !sn.IsBranchWithin(sel.ID, f.BranchID) {
			continue
		}
		fv := FlowVM{ID: f.ID, Key: f.Key, Name: f.Name, Status: string(f.Status), Locked: lockOf(sn, domain.TypeFlow, f.ID) != nil,
			T: s.target(c, domain.TypeFlow, f.ID, "", f.Key, anchorFlow(f.ID), f.Key, "Flow", f.Trace.RequirementIDs)}
		for _, l := range f.Lanes {
			fv.Lanes = append(fv.Lanes, l.Name)
		}
		for _, n := range f.Nodes {
			if n.IntentID != "" {
				fv.Tasks++
				if focusIntent != nil && n.IntentID == focusIntent.ID && defaultIdx < 0 {
					defaultIdx = len(vm.Flows)
				}
			}
		}
		fv.SVG = renderFlowSVG(f, sn, c.focus, func(n domain.Node) *TargetVM {
			it, ok := sn.Intents[n.IntentID]
			if !ok {
				return nil
			}
			t := s.target(c, domain.TypeIntent, it.ID, "", it.Key, anchorNode(n.ID), it.Key, "Intent", it.Trace.RequirementIDs)
			return &t
		})
		for _, e := range domain.ValidateFlow(f, sn) {
			fv.Errors = append(fv.Errors, noGlyph(e.Error()))
		}
		if c.ver.ID == c.head.ID && f.Status != domain.StatusValidated {
			op := domain.Op{Kind: domain.OpTransition, EntityType: domain.TypeFlow, EntityID: f.ID, Path: "/status", Before: domain.MustJSON(f.Status), After: domain.MustJSON(domain.StatusValidated)}
			fv.CanValidate = policy.Evaluate(c.p, op, sn, s.app.Perms()).Effect == policy.Allow
		}
		vm.Flows = append(vm.Flows, fv)
	}
	if len(vm.Flows) > 0 {
		if defaultIdx < 0 {
			defaultIdx = 0
		}
		vm.Flows[defaultIdx].Default = true
	}
	vm.MultiFlow = len(vm.Flows) > 1
	return vm
}
