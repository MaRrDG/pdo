package web

import (
	"encoding/json"
	"fmt"
	"html/template"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"pdo/internal/agents"
	"pdo/internal/app"
	"pdo/internal/domain"
	"pdo/internal/export"
	"pdo/internal/policy"
	"pdo/internal/realtime"
	"pdo/internal/seed"
)

// ---------------------------------------------------------------- view models

type UserVM struct {
	ID, Name, Initials, Color, Title, RoleName string
	Active                                     bool
}

type PresVM struct {
	Name, Initials, Color, Role, Where, Verb, Focus string
	Typing, IsMe                                    bool
}

type StepVM struct {
	Key, Label, Href string
	Active           bool
	Dots             []PresVM
	Badge            int
	Mine             int
}

type VersionVM struct {
	Number          int
	Href            string
	Current, IsHead bool
	Reason, Author  string
}

type Page struct {
	Me          UserVM
	P           policy.Principal
	Users       []UserVM
	Project     domain.Project
	View        string
	Title       string
	Tab         string
	StreamURL   string
	PresenceURL string
	TypingURL   string
	Path        string
	Head        int
	ViewNum     int
	ReadOnly    bool
	HeadHref    string
	Versions    []VersionVM
	OpenCRs     int
	Presence    []PresVM
	Steps       []StepVM
	HistoryStep StepVM
	Focus       string
	BranchKey   string
	Signals     string

	Brief     *BriefVM
	Plan      *PlanVM
	Intents   *IntentsVM
	WF        *WireframePageVM
	Approvals *ApprovalsVM
	Export    *ExportVM
	History   *HistoryVM
	Agent     *AgentVM
}

type pageCtx struct {
	user  domain.User
	p     policy.Principal
	view  string
	q     url.Values
	tab   string
	focus string
	snap  *domain.Snapshot
	ver   *domain.Version
	head  *domain.Version
	pres  []realtime.Presence
}

var stepDefs = []struct{ Key, Label string }{
	{"brief", "Brief (v0)"}, {"plan", "Plan"}, {"intents", "Intents & BPMN"}, {"wireframe", "Wireframe"}, {"approvals", "Approvals"}, {"export", "Export"},
}

var viewTitles = map[string]string{"brief": "Brief · v0 baseline", "plan": "Plan · branches & phases", "intents": "Intents & BPMN",
	"wireframe": "Functional wireframe", "approvals": "Approvals", "export": "Export · pdo.package/v0.1", "history": "Version history"}

func (s *Server) presVM(e realtime.Presence, me string) PresVM {
	view := viewTitles[e.View]
	if i := strings.Index(view, " ·"); i > 0 {
		view = view[:i]
	}
	verb := "viewing"
	if e.Typing {
		verb = "editing"
	}
	where := view
	if e.Focus != "" {
		where += " · " + verb + " " + e.Focus
	} else if e.BranchKey != "" {
		where += " · " + e.BranchKey
	}
	return PresVM{Name: e.Name, Initials: e.Initials, Color: e.Color, Role: e.Role, Where: where, Verb: verb, Focus: e.Focus, Typing: e.Typing, IsMe: e.UserID == me}
}

func (s *Server) others(c *pageCtx, match func(realtime.Presence) bool) []PresVM {
	var out []PresVM
	for _, e := range c.pres {
		if e.UserID != c.user.ID && match(e) {
			out = append(out, s.presVM(e, c.user.ID))
		}
	}
	return out
}

func (s *Server) hrefFor(view string, q url.Values, extra map[string]string) string {
	nq := url.Values{}
	for _, k := range []string{"v", "branch", "cr", "focus"} {
		if q.Get(k) != "" && (view == q.Get("_view") || k == "v") {
			nq.Set(k, q.Get(k))
		}
	}
	for k, v := range extra {
		if v == "" {
			nq.Del(k)
		} else {
			nq.Set(k, v)
		}
	}
	u := "/p/" + seed.Slug + "/" + view
	if enc := nq.Encode(); enc != "" {
		u += "?" + enc
	}
	return u
}

// buildPage builds the full view model for one principal + view.
func (s *Server) buildPage(user domain.User, view string, q url.Values, tab string) *Page {
	p, _ := s.app.Principal(user.ID)
	head := s.app.Head()
	ver := head
	if n, err := strconv.Atoi(q.Get("v")); err == nil {
		if v := s.app.VersionByNumber(n); v != nil {
			ver = v
		}
	}
	q = cloneValues(q)
	q.Set("_view", view)
	sanitizeQuery(q, head.Snapshot, s.app)
	c := &pageCtx{user: user, p: p, view: view, q: q, tab: tab, snap: ver.Snapshot, ver: ver, head: head, pres: s.hub.Users()}
	c.focus = q.Get("focus")
	if e, ok := s.hub.Get(user.ID, tab); ok && e.Focus != "" {
		c.focus = e.Focus
	}
	pg := &Page{P: p, Project: s.app.Project(), View: view, Title: viewTitles[view], Tab: tab, Head: head.Number, ViewNum: ver.Number,
		ReadOnly: ver.ID != head.ID, Focus: c.focus, BranchKey: q.Get("branch")}
	pg.Me = UserVM{ID: user.ID, Name: user.Name, Initials: user.Initials, Color: user.Color, Title: user.Title, RoleName: s.app.RoleName(user.ID)}
	for _, u := range s.app.Users() {
		pg.Users = append(pg.Users, UserVM{ID: u.ID, Name: u.Name, Initials: u.Initials, Color: u.Color, Title: u.Title, RoleName: s.app.RoleName(u.ID), Active: u.ID == user.ID})
	}
	pg.Path = s.hrefFor(view, q, nil)
	pg.HeadHref = s.hrefFor(view, q, map[string]string{"v": ""})
	// stream / presence URLs carry the page context
	sq := url.Values{}
	sq.Set("view", view)
	sq.Set("tab", tab)
	for _, k := range []string{"v", "branch", "cr", "focus"} {
		if q.Get(k) != "" {
			sq.Set(k, q.Get(k))
		}
	}
	pg.StreamURL = "/p/" + seed.Slug + "/stream?" + sq.Encode()
	pq := url.Values{"tab": {tab}, "view": {view}, "branch": {q.Get("branch")}}
	pg.PresenceURL = "/p/" + seed.Slug + "/presence?" + pq.Encode()
	pq.Set("typing", "1")
	pg.TypingURL = "/p/" + seed.Slug + "/presence?" + pq.Encode()

	vs := s.app.Versions()
	for i := len(vs) - 1; i >= 0; i-- {
		v := vs[i]
		pg.Versions = append(pg.Versions, VersionVM{Number: v.Number, Href: s.hrefFor(view, q, map[string]string{"v": strconv.Itoa(v.Number)}),
			Current: v.ID == ver.ID, IsHead: v.ID == head.ID, Reason: v.Reason, Author: s.app.UserName(v.Author)})
	}
	mine := 0
	for _, cr := range s.app.ChangeRequests() {
		if cr.Status == domain.CRProposed {
			pg.OpenCRs++
			if s.app.CanDecideCR(p, cr).Effect == policy.Allow {
				mine++
			}
		}
	}
	for _, e := range c.pres {
		pg.Presence = append(pg.Presence, s.presVM(e, user.ID))
	}
	for _, sd := range stepDefs {
		key := sd.Key
		st := StepVM{Key: key, Label: sd.Label, Href: s.hrefFor(key, q, nil), Active: key == view,
			Dots: s.others(c, func(e realtime.Presence) bool { return e.View == key })}
		if key == "approvals" {
			st.Badge = pg.OpenCRs
			st.Mine = mine
		}
		pg.Steps = append(pg.Steps, st)
	}
	pg.HistoryStep = StepVM{Key: "history", Label: "Version history", Href: s.hrefFor("history", q, nil), Active: view == "history",
		Dots: s.others(c, func(e realtime.Presence) bool { return e.View == "history" })}

	switch view {
	case "brief":
		pg.Brief = s.briefVM(c)
	case "plan":
		pg.Plan = s.planVM(c)
	case "intents":
		pg.Intents = s.intentsVM(c, pg)
	case "wireframe":
		pg.WF = s.wireframeVM(c)
	case "approvals":
		pg.Approvals = s.approvalsVM(c)
	case "export":
		pg.Export = s.exportVM(c)
	case "history":
		pg.History = s.historyVM(c)
	}
	if !pg.ReadOnly {
		switch view {
		case "plan":
			pg.Agent = s.agentVM(c, "discovery-plan", "Propose a plan for event sign-ups (REQ-010).", "")
		case "intents":
			pg.Agent = s.agentVM(c, "intents-bpmn", seed.DemoPrompt, pg.BranchKey)
		case "wireframe":
			pg.Agent = s.agentVM(c, "wireframe", "Regenerate stale screens", pg.BranchKey)
		}
	}
	sig := map[string]any{"sel": c.focus, "req": "", "comment": ""}
	if pg.Agent != nil {
		sig["prompt"] = pg.Agent.Prompt
		sig["reason"] = pg.Agent.Reason
	}
	b, _ := json.Marshal(sig)
	pg.Signals = string(b)
	return pg
}

// MaxFocusLen bounds presence focus / selection values.
const MaxFocusLen = 80

// knownFocus returns f only if it names something that exists (intent key,
// screen name, branch key, requirement key, CR id) and is short; else "".
func knownFocus(f string, snap *domain.Snapshot, a *app.App) string {
	if f == "" || len(f) > MaxFocusLen {
		return ""
	}
	if snap.IntentByKey(f) != nil || snap.BranchByKey(f) != nil || snap.RequirementByKey(f) != nil {
		return f
	}
	for _, w := range snap.Wireframes {
		for _, sc := range w.Screens {
			if sc.Name == f {
				return f
			}
		}
	}
	if strings.HasPrefix(f, "CR-") && a.ChangeRequest(f) != nil {
		return f
	}
	return ""
}

// knownBranch returns k only if it is an existing branch key.
func knownBranch(k string, snap *domain.Snapshot) string {
	if k == "" || len(k) > MaxFocusLen || snap.BranchByKey(k) == nil {
		return ""
	}
	return k
}

// sanitizeQuery drops unknown focus/branch/cr values before they reach
// presence, URLs or templates.
func sanitizeQuery(q url.Values, snap *domain.Snapshot, a *app.App) {
	for k, v := range map[string]string{"focus": knownFocus(q.Get("focus"), snap, a), "branch": knownBranch(q.Get("branch"), snap)} {
		if v == "" {
			q.Del(k)
		} else {
			q.Set(k, v)
		}
	}
	if cr := q.Get("cr"); cr != "" && (len(cr) > MaxFocusLen || a.ChangeRequest(cr) == nil) {
		q.Del("cr")
	}
}

func cloneValues(q url.Values) url.Values {
	out := url.Values{}
	for k, v := range q {
		out[k] = append([]string(nil), v...)
	}
	return out
}

func lockOf(s *domain.Snapshot, entityType, id string) *domain.Lock {
	t := domain.ResolveTarget(domain.Op{EntityType: entityType, EntityID: id}, s)
	return domain.LockFor(t, s)
}

func reqKeys(s *domain.Snapshot, ids []string) []string {
	var out []string
	for _, id := range ids {
		if r, ok := s.Requirements[id]; ok {
			out = append(out, r.Key)
		}
	}
	return out
}

func roleKeys(s *domain.Snapshot, ids []string) []string {
	var out []string
	for _, id := range ids {
		if r, ok := s.ActorRoles[id]; ok {
			out = append(out, r.Key)
		} else {
			out = append(out, id)
		}
	}
	return out
}

func slotID(prefix, key string) string {
	r := strings.NewReplacer(".", "-", "/", "-", " ", "-", ":", "-")
	return prefix + "-" + r.Replace(key)
}

// ---------------------------------------------------------------- brief

type Seg struct {
	Text, Req string
}

type ReqVM struct {
	Key, Kind, Text, Quote, Status string
}

type BriefVM struct {
	Input       domain.InitialInput
	HashOK      bool
	Segments    []Seg
	Reqs        []ReqVM
	GatheredBy  string
	NoReqsInVer bool
}

func (s *Server) briefVM(c *pageCtx) *BriefVM {
	in := s.app.Input()
	vm := &BriefVM{Input: in, HashOK: in.Verify(), GatheredBy: s.app.UserName(in.GatheredBy)}
	type span struct {
		a, b int
		key  string
	}
	var spans []span
	for _, id := range c.snap.IDs(domain.TypeRequirement) {
		r := c.snap.Requirements[id]
		vm.Reqs = append(vm.Reqs, ReqVM{Key: r.Key, Kind: r.Kind, Text: r.Text, Quote: r.Quote, Status: string(r.Status)})
		if r.SourceSpan[1] > r.SourceSpan[0] && r.SourceSpan[0] >= 0 {
			spans = append(spans, span{r.SourceSpan[0], r.SourceSpan[1], r.Key})
		}
	}
	sort.Slice(vm.Reqs, func(i, j int) bool { return vm.Reqs[i].Key < vm.Reqs[j].Key })
	sort.Slice(spans, func(i, j int) bool { return spans[i].a < spans[j].a })
	pos := 0
	for _, sp := range spans {
		if sp.a < pos || sp.b > len(in.Brief) {
			continue
		}
		vm.Segments = append(vm.Segments, Seg{Text: in.Brief[pos:sp.a]}, Seg{Text: in.Brief[sp.a:sp.b], Req: sp.key})
		pos = sp.b
	}
	vm.Segments = append(vm.Segments, Seg{Text: in.Brief[pos:]})
	vm.NoReqsInVer = len(vm.Reqs) == 0
	return vm
}

// ---------------------------------------------------------------- plan

type PhaseVM struct {
	Name, Goal, Status string
	Intents            []string
	Candidates         []string
	Reqs               []string
	Assumption         bool
}

type BranchVM struct {
	ID, Key, Name, Desc, Status string
	Depth                       int
	Locked                      bool
	LockReason                  string
	Reqs                        []string
	Phases                      []PhaseVM
	Dots                        []PresVM
	Slot                        string
	CanValidate                 bool
	Assumption                  bool
}

type AmbVM struct{ Branch, Text, Assumption string }

type PlanVM struct {
	Tree        []BranchVM
	Ambiguities []AmbVM
}

func (s *Server) planVM(c *pageCtx) *PlanVM {
	vm := &PlanVM{}
	sn := c.snap
	for _, b := range sn.SortedBranches() {
		bv := BranchVM{ID: b.ID, Key: b.Key, Name: b.Name, Desc: b.Description, Status: string(b.Status), Depth: sn.BranchDepth(b.ID),
			Reqs: reqKeys(sn, b.Trace.RequirementIDs), Slot: slotID("pb", b.Key), Assumption: b.Trace.Assumption}
		key := b.Key
		bv.Dots = s.others(c, func(e realtime.Presence) bool { return e.BranchKey == key })
		if l := lockOf(sn, domain.TypeBranch, b.ID); l != nil {
			bv.Locked = true
			bv.LockReason = l.Reason
		}
		if b.ParentID == "" && b.Status != domain.StatusValidated && c.ver.ID == c.head.ID {
			op := domain.Op{Kind: domain.OpTransition, EntityType: domain.TypeBranch, EntityID: b.ID, Path: "/status", Before: domain.MustJSON(b.Status), After: domain.MustJSON(domain.StatusValidated)}
			bv.CanValidate = policy.Evaluate(c.p, op, sn, s.app.Perms()).Effect == policy.Allow && len(s.phasesOf(sn, b.ID)) > 0
		}
		for _, ph := range s.phasesOf(sn, b.ID) {
			pv := PhaseVM{Name: ph.Name, Goal: ph.Goal, Status: string(ph.Status), Candidates: ph.Candidates, Reqs: reqKeys(sn, ph.Trace.RequirementIDs), Assumption: ph.Trace.Assumption}
			for _, iid := range ph.IntentIDs {
				if it, ok := sn.Intents[iid]; ok {
					pv.Intents = append(pv.Intents, it.Key)
				}
			}
			bv.Phases = append(bv.Phases, pv)
		}
		for _, a := range b.Ambiguities {
			vm.Ambiguities = append(vm.Ambiguities, AmbVM{Branch: b.Key, Text: a.Text, Assumption: a.Assumption})
		}
		vm.Tree = append(vm.Tree, bv)
	}
	return vm
}

func (s *Server) phasesOf(sn *domain.Snapshot, branchID string) []*domain.Phase {
	var out []*domain.Phase
	for _, id := range sn.IDs(domain.TypePhase) {
		if ph := sn.Phases[id]; ph.BranchID == branchID {
			out = append(out, ph)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}

// ---------------------------------------------------------------- intents

type FieldVM struct {
	Name, Type, Constraints string
	Required                bool
}

type IntentCardVM struct {
	ID, Key, Name, Desc, Status string
	Locked                      bool
	Input, Output               []FieldVM
	Errors                      []domain.ErrorSpec
	Roles, Reqs, Pre, Emits     []string
	Effects                     []string
	Viewers                     []PresVM
	Badge, BadgeClass           string
	CanValidate, Selected       bool
	Slot                        string
	Branch                      string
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
	SVG                   template.HTML
	Errors                []string
	Lanes                 []string
}

type IntentsVM struct {
	Nav    []BranchNavVM
	Branch string
	Cards  []IntentCardVM
	Flows  []FlowVM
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
			parts = append(parts, fmt.Sprintf("%s %v", k, f.Constraints[k]))
		}
		if len(f.EnumValues) > 0 {
			parts = append(parts, "("+strings.Join(f.EnumValues, ", ")+")")
		}
		if f.RefEntity != "" {
			parts = append(parts, "→ "+f.RefEntity)
		}
		fv.Constraints = strings.Join(parts, " · ")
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
			return "Locked · you may override", "chip-warn"
		}
		return "You can edit", "chip-ok"
	case policy.RequireApproval:
		return "Edits need approval: " + d.Reasons[0].Code, "chip-amber"
	}
	return "Read only", "chip-muted"
}

func (s *Server) intentsVM(c *pageCtx, pg *Page) *IntentsVM {
	sn := c.snap
	branchKey := c.q.Get("branch")
	if branchKey == "" || sn.BranchByKey(branchKey) == nil {
		branchKey = "social.posts"
	}
	pg.BranchKey = branchKey
	sel := sn.BranchByKey(branchKey)
	vm := &IntentsVM{Branch: branchKey}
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
	for _, id := range sn.IDs(domain.TypeIntent) {
		it := sn.Intents[id]
		if !sn.IsBranchWithin(it.BranchID, sel.ID) {
			continue
		}
		key := it.Key
		card := IntentCardVM{ID: it.ID, Key: it.Key, Name: it.Name, Desc: it.Description, Status: string(it.Status),
			Input: fieldVMs(it.Input), Output: fieldVMs(it.Output), Errors: it.Errors, Roles: roleKeys(sn, it.AllowedActorRoles),
			Reqs: reqKeys(sn, it.Trace.RequirementIDs), Pre: it.Preconditions, Emits: it.Emits, Selected: it.Key == c.focus,
			Slot: slotID("ic", it.Key), Branch: sn.Branches[it.BranchID].Key}
		for _, e := range it.Effects {
			card.Effects = append(card.Effects, fmt.Sprintf("%s: %s → %s", e.Entity, e.From, e.To))
		}
		card.Locked = lockOf(sn, domain.TypeIntent, it.ID) != nil
		card.Badge, card.BadgeClass = s.editBadge(c, domain.TypeIntent, it.ID)
		card.Viewers = s.others(c, func(e realtime.Presence) bool { return e.Focus == key })
		if c.ver.ID == c.head.ID && it.Status != domain.StatusValidated {
			op := domain.Op{Kind: domain.OpTransition, EntityType: domain.TypeIntent, EntityID: it.ID, Path: "/status", Before: domain.MustJSON(it.Status), After: domain.MustJSON(domain.StatusValidated)}
			card.CanValidate = policy.Evaluate(c.p, op, sn, s.app.Perms()).Effect == policy.Allow
		}
		vm.Cards = append(vm.Cards, card)
	}
	for _, id := range sn.IDs(domain.TypeFlow) {
		f := sn.Flows[id]
		if !sn.IsBranchWithin(f.BranchID, sel.ID) && !sn.IsBranchWithin(sel.ID, f.BranchID) {
			continue
		}
		fv := FlowVM{ID: f.ID, Key: f.Key, Name: f.Name, Status: string(f.Status), Locked: lockOf(sn, domain.TypeFlow, f.ID) != nil,
			SVG: renderFlowSVG(f, sn, c.focus, pg.PresenceURL)}
		for _, e := range domain.ValidateFlow(f, sn) {
			fv.Errors = append(fv.Errors, e.Error())
		}
		if c.ver.ID == c.head.ID && f.Status != domain.StatusValidated {
			op := domain.Op{Kind: domain.OpTransition, EntityType: domain.TypeFlow, EntityID: f.ID, Path: "/status", Before: domain.MustJSON(f.Status), After: domain.MustJSON(domain.StatusValidated)}
			fv.CanValidate = policy.Evaluate(c.p, op, sn, s.app.Perms()).Effect == policy.Allow
		}
		vm.Flows = append(vm.Flows, fv)
	}
	return vm
}

// ---------------------------------------------------------------- wireframe

type KV struct{ K, V string }

type CompVM struct {
	Kind, Label, Hint, Binding, IntentKey, OnSuccess, Target string
	OnError                                                  []KV
	Roles                                                    []string
	Changed                                                  bool
}

type ScreenVM struct {
	Key, Name, Status string
	Roles, States     []string
	FlowNodes         []string
	Comps             []CompVM
	Viewers           []PresVM
	Selected          bool
}

type JourneyVM struct {
	Name, Flow string
	Steps      []string
}

type WFVM struct {
	ID, Key, Name, Status, Branch string
	Locked, CanValidate           bool
	Screens                       []ScreenVM
	Journeys                      []JourneyVM
	StaleCount                    int
	Errors                        []string
	Badge, BadgeClass             string
}

type WireframePageVM struct {
	Wireframes []WFVM
}

func (s *Server) wireframeVM(c *pageCtx) *WireframePageVM {
	sn := c.snap
	vm := &WireframePageVM{}
	ik := func(id string) string {
		if it, ok := sn.Intents[id]; ok {
			return it.Key
		}
		return id
	}
	for _, id := range sn.IDs(domain.TypeWireframe) {
		w := sn.Wireframes[id]
		wv := WFVM{ID: w.ID, Key: w.Key, Name: w.Name, Status: string(w.Status), Branch: sn.Branches[w.BranchID].Key, Locked: lockOf(sn, domain.TypeWireframe, w.ID) != nil}
		wv.Badge, wv.BadgeClass = s.editBadge(c, domain.TypeWireframe, w.ID)
		scName := map[string]string{}
		for _, sc := range w.Screens {
			scName[sc.ID] = sc.Name
		}
		route := func(v string) string {
			if n, ok := scName[v]; ok {
				return "→ " + n
			}
			return v
		}
		for _, sc := range w.Screens {
			key := sc.Name
			sv := ScreenVM{Key: sc.Key, Name: sc.Name, Status: string(sc.Status), Roles: roleKeys(sn, sc.ActorRoleIDs), States: sc.States,
				Selected: c.focus == sc.Name, Viewers: s.others(c, func(e realtime.Presence) bool { return e.Focus == key })}
			if sc.Status == domain.StatusStale {
				wv.StaleCount++
			}
			if f := firstFlow(sn, w); f != nil {
				for _, nid := range sc.FlowNodeIDs {
					if n, ok := f.Node(nid); ok {
						sv.FlowNodes = append(sv.FlowNodes, n.Label)
					}
				}
			}
			for _, cp := range sc.Components {
				cv := CompVM{Kind: cp.Kind, Label: cp.Label, Hint: cp.Hint, Roles: roleKeys(sn, cp.ActorRoleIDs)}
				if cp.Bind != nil {
					short := ik(cp.Bind.IntentID)
					if i := strings.LastIndex(short, "."); i >= 0 {
						short = short[i+1:]
					}
					cv.Binding = short + "." + cp.Bind.Side + "." + cp.Bind.Field
					if cp.Kind == "list" {
						cv.Binding = ik(cp.Bind.IntentID) + " → " + cp.Bind.Field + "[]"
					}
				}
				if cp.IntentID != "" {
					cv.IntentKey = ik(cp.IntentID)
				}
				if cp.OnSuccess != "" {
					cv.OnSuccess = route(cp.OnSuccess)
				}
				if cp.Target != "" {
					cv.Target = route(cp.Target)
				}
				keys := make([]string, 0, len(cp.OnError))
				for k := range cp.OnError {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					cv.OnError = append(cv.OnError, KV{k, route(cp.OnError[k])})
				}
				sv.Comps = append(sv.Comps, cv)
			}
			wv.Screens = append(wv.Screens, sv)
		}
		for _, j := range w.Journeys {
			jv := JourneyVM{Name: j.Name}
			if f, ok := sn.Flows[j.FlowID]; ok {
				jv.Flow = f.Key
			}
			for _, st := range j.Steps {
				jv.Steps = append(jv.Steps, scName[st])
			}
			wv.Journeys = append(wv.Journeys, jv)
		}
		for _, e := range domain.ValidateWireframe(w, sn) {
			wv.Errors = append(wv.Errors, e.Error())
		}
		if c.ver.ID == c.head.ID && w.Status != domain.StatusValidated {
			op := domain.Op{Kind: domain.OpTransition, EntityType: domain.TypeWireframe, EntityID: w.ID, Path: "/status", Before: domain.MustJSON(w.Status), After: domain.MustJSON(domain.StatusValidated)}
			wv.CanValidate = policy.Evaluate(c.p, op, sn, s.app.Perms()).Effect == policy.Allow
		}
		vm.Wireframes = append(vm.Wireframes, wv)
	}
	return vm
}

func firstFlow(sn *domain.Snapshot, w *domain.Wireframe) *domain.BpmnFlow {
	for _, j := range w.Journeys {
		if f, ok := sn.Flows[j.FlowID]; ok {
			return f
		}
	}
	return nil
}

// ---------------------------------------------------------------- diff rows

type DiffRow struct {
	Kind, Entity, Path, Before, After, Agent string
	Derived                                  bool
	Decision, DecisionClass                  string
}

func diffRows(sn *domain.Snapshot, ops []domain.Op, decs []policy.Decision) []DiffRow {
	var out []DiffRow
	for i, op := range ops {
		r := DiffRow{Kind: op.Kind, Entity: op.EntityType + " " + sn.EntityKey(op.EntityType, op.EntityID), Path: op.Path,
			Before: domain.Short(op.Before), After: domain.Short(op.After), Agent: op.OriginAgent, Derived: op.Derived}
		if op.Path == "" && (op.Kind == domain.OpAdd || op.Kind == domain.OpLock) {
			r.Before = "∅"
			r.After = summarize(op.After)
		}
		if op.Path == "" && (op.Kind == domain.OpRemove || op.Kind == domain.OpUnlock) {
			r.Before = summarize(op.Before)
			r.After = "∅"
		}
		if i < len(decs) {
			r.Decision = decs[i].Label()
			switch decs[i].Effect {
			case policy.Allow:
				r.DecisionClass = "chip-ok"
			case policy.RequireApproval:
				r.DecisionClass = "chip-amber"
			default:
				r.DecisionClass = "chip-deny"
			}
		}
		out = append(out, r)
	}
	return out
}

func summarize(raw json.RawMessage) string {
	var probe map[string]any
	if json.Unmarshal(raw, &probe) != nil {
		return domain.Short(raw)
	}
	for _, k := range []string{"key", "name", "target_id", "id"} {
		if v, ok := probe[k].(string); ok {
			return fmt.Sprintf("{%s: %s, …}", k, v)
		}
	}
	return domain.Short(raw)
}

// ---------------------------------------------------------------- approvals

type CRRowVM struct {
	ID, Status, Reason, Requester, Via, Href string
	Base                                     int
	Active                                   bool
	Viewers                                  []PresVM
}

type CRDetailVM struct {
	ID, Status, Reason, Requester, RequesterRole, Via, RequiredPermission string
	Base, Result                                                          int
	BlockedBy                                                             []string
	Diff                                                                  []DiffRow
	ImpactFlows, ImpactScreens, ImpactPhases, ImpactErrors                []string
	Severity                                                              string
	Trace                                                                 []ReqVM
	Notes                                                                 *domain.ApprovalNotes
	Decisions                                                             []string
	CanDecide, CanWithdraw                                                bool
	WhyNot                                                                string
	DecideURL, ApproveURL, RejectURL, WithdrawURL                         string
}

type ApprovalsVM struct {
	List     []CRRowVM
	Selected *CRDetailVM
}

// MaxListedCRs bounds how many decided CRs the approvals list renders.
const MaxListedCRs = 50

func (s *Server) approvalsVM(c *pageCtx) *ApprovalsVM {
	vm := &ApprovalsVM{}
	crs := s.app.ChangeRequests()
	selID := c.q.Get("cr")
	if selID == "" {
		for i := len(crs) - 1; i >= 0; i-- {
			if crs[i].Status == domain.CRProposed {
				selID = crs[i].ID
				break
			}
		}
		if selID == "" && len(crs) > 0 {
			selID = crs[len(crs)-1].ID
		}
	}
	// One pass over presence (by focus), one pass over CRs: every pending CR
	// (bounded per user) plus the most recent MaxListedCRs decided ones.
	viewers := map[string][]PresVM{}
	for _, e := range c.pres {
		if e.UserID != c.user.ID && e.Focus != "" {
			viewers[e.Focus] = append(viewers[e.Focus], s.presVM(e, c.user.ID))
		}
	}
	var sel *domain.ChangeRequest
	decided := 0
	for i := len(crs) - 1; i >= 0; i-- {
		cr := crs[i]
		if cr.ID == selID {
			sel = cr
		}
		if cr.Status != domain.CRProposed {
			if decided++; decided > MaxListedCRs && cr.ID != selID {
				continue
			}
		}
		vm.List = append(vm.List, CRRowVM{ID: cr.ID, Status: cr.Status, Reason: cr.Reason, Requester: s.app.UserName(cr.RequestedBy), Via: cr.ViaAgent,
			Base: cr.BaseNumber, Active: cr.ID == selID, Href: s.hrefFor("approvals", c.q, map[string]string{"cr": cr.ID, "focus": cr.ID}),
			Viewers: viewers[cr.ID]})
	}
	cr := sel
	if cr == nil {
		return vm
	}
	base := s.app.VersionByNumber(cr.BaseNumber)
	sn := c.head.Snapshot
	if base != nil {
		sn = base.Snapshot
	}
	d := &CRDetailVM{ID: cr.ID, Status: cr.Status, Reason: cr.Reason, Requester: s.app.UserName(cr.RequestedBy), RequesterRole: s.app.RoleName(cr.RequestedBy),
		Via: cr.ViaAgent, RequiredPermission: cr.RequiredPermission, Base: cr.BaseNumber, Result: cr.ResultNumber, Severity: cr.Impact.Severity, Notes: cr.Notes,
		Diff: diffRows(sn, cr.ChangeSet.Ops, nil)}
	seenBlock := map[string]bool{}
	for _, r := range cr.BlockedBy {
		line := fmt.Sprintf("%s · %s — %s", r.Code, r.Target, r.Detail)
		if !seenBlock[line] {
			seenBlock[line] = true
			d.BlockedBy = append(d.BlockedBy, line)
		}
	}
	for _, f := range cr.Impact.Flows {
		state := "still valid"
		if f.Stale {
			state = "STALE"
		}
		if f.Kind == "now_invalid" {
			state = "now invalid"
		}
		d.ImpactFlows = append(d.ImpactFlows, fmt.Sprintf("flow %s: node %s — references changed intent (%s)", f.FlowKey, quoteList(f.NodeLabels), state))
	}
	for _, sc := range cr.Impact.Screens {
		state := "references changed intent"
		if sc.Stale {
			state = "STALE"
		}
		d.ImpactScreens = append(d.ImpactScreens, fmt.Sprintf("screen %q — %s: %s", sc.ScreenName, state, strings.Join(sc.Reasons, "; ")))
	}
	for _, ph := range cr.Impact.Phases {
		d.ImpactPhases = append(d.ImpactPhases, fmt.Sprintf("phase %s — %s", ph.Name, strings.ReplaceAll(ph.Kind, "_", " ")))
	}
	for _, e := range cr.Impact.ValidationErrorsAfterApply {
		d.ImpactErrors = append(d.ImpactErrors, e.Error())
	}
	for _, id := range cr.Trace.RequirementIDs {
		if r, ok := sn.Requirements[id]; ok {
			d.Trace = append(d.Trace, ReqVM{Key: r.Key, Text: r.Text, Kind: r.Kind})
		}
	}
	for _, dec := range cr.Decisions {
		line := fmt.Sprintf("%s %sd", s.app.UserName(dec.By), dec.Decision)
		if dec.Comment != "" {
			line += ": " + dec.Comment
		}
		d.Decisions = append(d.Decisions, line+" · "+dec.At.Format("15:04:05"))
	}
	if cr.Status == domain.CRProposed {
		dec := s.app.CanDecideCR(c.p, cr)
		d.CanDecide = dec.Effect == policy.Allow
		if !d.CanDecide && len(dec.Reasons) > 0 {
			d.WhyNot = dec.Reasons[0].Code + ": " + dec.Reasons[0].Detail
		}
		d.CanWithdraw = cr.RequestedBy == c.user.ID
	}
	d.DecideURL = "/p/" + seed.Slug + "/crs/" + cr.ID + "/decide"
	// base = the CR base version this page showed; the server refuses a mismatch.
	d.ApproveURL = d.DecideURL + "?" + url.Values{"d": {"approve"}, "base": {strconv.Itoa(cr.BaseNumber)}}.Encode()
	d.RejectURL = d.DecideURL + "?" + url.Values{"d": {"reject"}, "base": {strconv.Itoa(cr.BaseNumber)}}.Encode()
	d.WithdrawURL = "/p/" + seed.Slug + "/crs/" + cr.ID + "/withdraw"
	vm.Selected = d
	return vm
}

func quoteList(l []string) string {
	var out []string
	for _, s := range l {
		out = append(out, strconv.Quote(s))
	}
	return strings.Join(out, ", ")
}

// ---------------------------------------------------------------- export

type ExportVM struct {
	CanRead, CanExport bool
	WhyNot             string
	Head               int
	Checks             []export.CheckResult
	Passed             bool
	Scope, Excluded    []string
	Last               *app.ExportResult
	LastBy             string
	Counts             string
}

func (s *Server) exportVM(c *pageCtx) *ExportVM {
	vm := &ExportVM{Head: c.head.Number}
	rd := policy.Has(c.p, s.app.Perms(), policy.Read, policy.StageExport, domain.Target{Stage: policy.StageExport, ProjectLevel: true}, c.head.Snapshot)
	vm.CanRead = rd
	if !rd {
		vm.WhyNot = "NO_ACCESS: your role has no access to the export stage"
		return vm
	}
	d := s.app.Decide(c.p, domain.Op{Kind: domain.OpExport, EntityType: domain.TypeProject, EntityID: s.app.Project().ID})
	vm.CanExport = d.Effect == policy.Allow
	if !vm.CanExport && len(d.Reasons) > 0 {
		vm.WhyNot = d.Reasons[0].Code + ": " + d.Reasons[0].Detail
	}
	pkg := s.app.PreviewExport()
	vm.Checks = pkg.Checks.Results
	vm.Passed = pkg.Checks.Passed
	vm.Scope = pkg.Scope.Branches
	vm.Excluded = pkg.Scope.Excluded
	vm.Counts = fmt.Sprintf("%d branches · %d phases · %d intents · %d flows · %d wireframes", len(pkg.Branches), len(pkg.Phases), len(pkg.Intents), len(pkg.Flows), len(pkg.Wireframes))
	if last := s.app.LastExport(); last != nil {
		vm.Last = last
		vm.LastBy = s.app.UserName(last.By)
	}
	return vm
}

// ---------------------------------------------------------------- history

type VersionRowVM struct {
	Number                              int
	Author, Reason, Origin, CR, Via, At string
	LockOverride, IsHead                bool
	Diff                                []DiffRow
	Href                                string
	Reqs                                []string
}

type HistoryVM struct {
	Rows  []VersionRowVM
	Audit []string
}

func (s *Server) historyVM(c *pageCtx) *HistoryVM {
	vm := &HistoryVM{}
	vs := s.app.Versions()
	for i := len(vs) - 1; i >= 0; i-- {
		v := vs[i]
		base := domain.NewSnapshot()
		if i > 0 {
			base = vs[i-1].Snapshot
		}
		ref := v.Snapshot
		_ = base
		row := VersionRowVM{Number: v.Number, Author: s.app.UserName(v.Author), Reason: v.Reason, Origin: v.Origin, CR: v.ChangeRequestID, Via: v.ViaAgent,
			At: v.CreatedAt.Format("2 Jan 15:04"), LockOverride: v.LockOverride, IsHead: v.ID == c.head.ID,
			Href: s.hrefFor("brief", url.Values{}, map[string]string{"v": strconv.Itoa(v.Number)}), Reqs: reqKeys(ref, v.Trace.RequirementIDs)}
		if v.Number == 0 {
			row.Diff = []DiffRow{{Kind: "baseline", Entity: "input " + s.app.Input().ID, Before: "∅", After: "frozen brief + goals (" + s.app.Input().ContentHash[:19] + "…)"}}
		} else {
			// keys resolve against the new snapshot (adds) or the old one (removes)
			rows := diffRows(ref, v.ChangeSet.Ops, nil)
			for j, op := range v.ChangeSet.Ops {
				if _, ok := ref.Raw(op.EntityType, op.EntityID); !ok {
					rows[j].Entity = op.EntityType + " " + base.EntityKey(op.EntityType, op.EntityID)
				}
			}
			row.Diff = rows
		}
		vm.Rows = append(vm.Rows, row)
	}
	au := s.app.Audit()
	for i := len(au) - 1; i >= 0 && len(vm.Audit) < 30; i-- {
		e := au[i]
		line := fmt.Sprintf("%s · %s · %s %s", e.At.Format("15:04:05"), s.app.UserName(e.Actor), e.Action, e.Target)
		if e.ViaAgent != "" {
			line += " (via " + e.ViaAgent + ")"
		}
		if e.Detail != "" {
			line += " — " + e.Detail
		}
		vm.Audit = append(vm.Audit, line)
	}
	return vm
}

// ---------------------------------------------------------------- agent panel

type AgentVM struct {
	Name, Title, Role, Stage, Prompt, Reason, RunURL string
	Must, MustNot                                    []string
	Permissions                                      string
	Draft                                            *DraftVM
	Branch                                           string
}

type DraftVM struct {
	ID, Rationale, CommitURL, DiscardURL, Combined, CombinedClass, Source string
	Rows                                                                  []DiffRow
	Ambiguities                                                           []string
}

func (s *Server) agentVM(c *pageCtx, name, prompt, branch string) *AgentVM {
	ag, ok := s.app.Agent(name)
	if !ok {
		return nil
	}
	ct := ag.Contract()
	reason := map[string]string{"intents-bpmn": "Client wants longer posts + one photo (call 12 Dec)", "wireframe": "Regenerate stale screens after CR-0001",
		"discovery-plan": "Event sign-ups proposal (REQ-010)"}[name]
	q := url.Values{"tab": {c.tab}}
	if branch != "" {
		q.Set("branch", branch)
	}
	vm := &AgentVM{Name: name, Title: ct.Title, Role: ct.Role, Stage: ct.Stage, Prompt: prompt, Reason: reason, Must: ct.Must, MustNot: ct.MustNot,
		Permissions: ct.Permissions, RunURL: "/p/" + seed.Slug + "/agent/" + name + "?" + q.Encode(), Branch: branch}
	vm.Draft = s.draftVM(c.p, s.app.OpenDraft(c.user.ID))
	return vm
}

func (s *Server) draftVM(p policy.Principal, d *domain.Draft) *DraftVM {
	if d == nil || d.Status != domain.DraftOpen {
		return nil
	}
	decs := s.app.DraftDecisions(p, d)
	comb := policy.Combine(decs)
	vm := &DraftVM{ID: d.ID, Rationale: d.Rationale, Ambiguities: d.Ambiguities, Source: d.Source, Rows: diffRows(s.app.Head().Snapshot, d.Ops, decs),
		CommitURL: "/p/" + seed.Slug + "/drafts/" + d.ID + "/commit", DiscardURL: "/p/" + seed.Slug + "/drafts/" + d.ID + "/discard"}
	switch comb.Effect {
	case policy.Allow:
		vm.Combined, vm.CombinedClass = "Commit will create a new version", "chip-ok"
		if comb.LockOverride {
			vm.Combined = "Commit will override a lock (recorded)"
		}
	case policy.RequireApproval:
		vm.Combined, vm.CombinedClass = "Commit will create a change request ("+comb.Reasons[0].Code+")", "chip-amber"
	default:
		vm.Combined, vm.CombinedClass = "Commit will be refused", "chip-deny"
	}
	return vm
}

// agentOutcomeVM is used for the immediate (non-draft) result of an agent run.
type AgentResultVM struct {
	Agent       string
	User        string
	Lines       []string
	Denied      bool
	Message     string
	Ambiguities []string
	Draft       *DraftVM
	Review      *agents.ExportReview
}
