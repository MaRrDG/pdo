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
	Key, Label, Href, Icon string
	Active                 bool
	Dots                   []PresVM
	Badge                  int
	Mine                   int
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
	Palette     []CmdGroupVM
	SimOn       bool
	Projects    []ProjectVM // switcher
	TraceJSON   template.JS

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

var stepDefs = []struct{ Key, Label, Icon string }{
	{"brief", "Brief", "book-open"}, {"plan", "Plan", "kanban"}, {"intents", "Intents & BPMN", "workflow"},
	{"wireframe", "Wireframe", "smartphone"}, {"approvals", "Approvals", "git-pull-request"}, {"export", "Export", "package"},
}

var viewTitles = map[string]string{"brief": "Brief", "plan": "Plan", "intents": "Intents & BPMN",
	"wireframe": "Wireframe", "approvals": "Approvals", "export": "Export", "history": "History"}

func (s *Server) presVM(e realtime.Presence, me string) PresVM {
	view := viewTitles[e.View]
	verb := "viewing"
	if e.Typing {
		verb = "editing"
	}
	where := view
	if e.Focus != "" {
		where += ", " + verb + " " + e.Focus
	} else if e.BranchKey != "" {
		where += ", " + e.BranchKey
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
	u := "/p/" + s.slug + "/" + view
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
		ReadOnly: ver.ID != head.ID, Focus: c.focus, BranchKey: q.Get("branch"), SimOn: s.sim.Enabled()}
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
	for _, k := range []string{"v", "branch", "cr", "focus", "hp"} {
		if q.Get(k) != "" {
			sq.Set(k, q.Get(k))
		}
	}
	pg.StreamURL = "/p/" + s.slug + "/stream?" + sq.Encode()
	pq := url.Values{"tab": {tab}, "view": {view}, "branch": {q.Get("branch")}}
	pg.PresenceURL = "/p/" + s.slug + "/presence?" + pq.Encode()
	pq.Set("typing", "1")
	pg.TypingURL = "/p/" + s.slug + "/presence?" + pq.Encode()

	// Version menu and palette: the latest MenuVersions (plus the one being
	// viewed); the full list is on History, paginated. Renders stay bounded
	// however many versions the demo accumulates.
	vs := s.app.Versions()
	for i := len(vs) - 1; i >= 0; i-- {
		v := vs[i]
		if len(vs)-1-i >= MenuVersions && v.ID != ver.ID {
			continue
		}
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
		st := StepVM{Key: key, Label: sd.Label, Icon: sd.Icon, Href: s.hrefFor(key, q, nil), Active: key == view,
			Dots: s.others(c, func(e realtime.Presence) bool { return e.View == key })}
		if key == "approvals" {
			st.Badge = pg.OpenCRs
			st.Mine = mine
		}
		pg.Steps = append(pg.Steps, st)
	}
	pg.HistoryStep = StepVM{Key: "history", Label: "History", Icon: "history", Href: s.hrefFor("history", q, nil), Active: view == "history",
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
			pg.Agent = s.agentVM(c, "discovery-plan", s.prompt("discovery-plan"), "")
		case "intents":
			pg.Agent = s.agentVM(c, "intents-bpmn", s.prompt("intents-bpmn"), pg.BranchKey)
		case "wireframe":
			pg.Agent = s.agentVM(c, "wireframe", s.prompt("wireframe"), pg.BranchKey)
		}
	}
	pg.Projects = s.projectVMs(s.slug)
	pg.Palette = s.paletteVM(c, pg)
	pg.TraceJSON = s.traceJSON()
	sig := map[string]any{"sel": c.focus, "req": "", "comment": "", "tgt": "", "anc": "", "flag": "", "ask": "", "ovr": ""}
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
// screen name, branch key, flow key, requirement key, CR id) and is short;
// else "".
func knownFocus(f string, snap *domain.Snapshot, a *app.App) string {
	if f == "" || len(f) > MaxFocusLen {
		return ""
	}
	if snap.IntentByKey(f) != nil || snap.BranchByKey(f) != nil || snap.RequirementByKey(f) != nil {
		return f
	}
	for _, fl := range snap.Flows {
		if fl.Key == f {
			return f
		}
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

func uniq(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// ---------------------------------------------------------------- trace data

type traceItem struct {
	Key, Kind, Text, Before, Quote, After string
}

// traceJSON is the frozen v0 brief cut around each requirement's source span,
// used by the read-only "Trace to v0" popover.
func (s *Server) traceJSON() template.JS {
	in := s.app.Input()
	sn := s.app.Head().Snapshot
	out := map[string]traceItem{}
	for _, id := range sn.IDs(domain.TypeRequirement) {
		r := sn.Requirements[id]
		a, b := r.SourceSpan[0], r.SourceSpan[1]
		if a < 0 || b > len(in.Brief) || b <= a {
			continue
		}
		from, to := a-60, b+60
		if from < 0 {
			from = 0
		}
		if to > len(in.Brief) {
			to = len(in.Brief)
		}
		for from > 0 && from < a && (in.Brief[from]&0xC0) == 0x80 {
			from--
		}
		for to < len(in.Brief) && to > b && (in.Brief[to]&0xC0) == 0x80 {
			to++
		}
		out[r.Key] = traceItem{Key: r.Key, Kind: r.Kind, Text: noGlyph(r.Text), Before: in.Brief[from:a], Quote: in.Brief[a:b], After: in.Brief[b:to]}
	}
	bs, _ := json.Marshal(out) // json escapes <, >, & so this is safe inside <script>
	return template.JS(bs)     // the brief cuts are client content, kept verbatim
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
			r.Before = ""
			r.After = summarize(op.After)
		}
		if op.Path == "" && (op.Kind == domain.OpRemove || op.Kind == domain.OpUnlock) {
			r.Before = summarize(op.Before)
			r.After = ""
		}
		if r.Before == "∅" {
			r.Before = ""
		}
		if r.After == "∅" {
			r.After = ""
		}
		if i < len(decs) {
			r.Decision = decs[i].Label()
			switch decs[i].Effect {
			case policy.Allow:
				r.DecisionClass = "pill-ok"
			case policy.RequireApproval:
				r.DecisionClass = "pill-amber"
			default:
				r.DecisionClass = "pill-deny"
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
	for _, k := range []string{"key", "name", "target_id", "id", "text"} {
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
		line := fmt.Sprintf("%s on %s: %s", r.Code, r.Target, r.Detail)
		if !seenBlock[line] {
			seenBlock[line] = true
			d.BlockedBy = append(d.BlockedBy, line)
		}
	}
	d.ImpactFlows, d.ImpactScreens, d.ImpactPhases, d.ImpactErrors = impactLines(cr.Impact)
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
		d.Decisions = append(d.Decisions, line+" at "+dec.At.Format("15:04:05"))
	}
	if cr.Status == domain.CRProposed {
		dec := s.app.CanDecideCR(c.p, cr)
		d.CanDecide = dec.Effect == policy.Allow
		if !d.CanDecide && len(dec.Reasons) > 0 {
			d.WhyNot = dec.Reasons[0].Code + ": " + dec.Reasons[0].Detail
		}
		d.CanWithdraw = cr.RequestedBy == c.user.ID
	}
	d.DecideURL = "/p/" + s.slug + "/crs/" + cr.ID + "/decide"
	// base = the CR base version this page showed; the server refuses a mismatch.
	d.ApproveURL = d.DecideURL + "?" + url.Values{"d": {"approve"}, "base": {strconv.Itoa(cr.BaseNumber)}}.Encode()
	d.RejectURL = d.DecideURL + "?" + url.Values{"d": {"reject"}, "base": {strconv.Itoa(cr.BaseNumber)}}.Encode()
	d.WithdrawURL = "/p/" + s.slug + "/crs/" + cr.ID + "/withdraw"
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
	Failing            []string
}

func (s *Server) exportVM(c *pageCtx) *ExportVM {
	vm := &ExportVM{Head: c.head.Number}
	rd := policy.Has(c.p, s.app.Perms(), policy.Read, policy.StageExport, domain.Target{Stage: policy.StageExport, ProjectLevel: true}, c.head.Snapshot)
	vm.CanRead = rd
	if !rd {
		vm.WhyNot = "Your role has no access to the export stage"
		return vm
	}
	d := s.app.Decide(c.p, domain.Op{Kind: domain.OpExport, EntityType: domain.TypeProject, EntityID: s.app.Project().ID})
	vm.CanExport = d.Effect == policy.Allow
	if !vm.CanExport && len(d.Reasons) > 0 {
		vm.WhyNot = humanReason(d.Reasons)
	}
	pkg := s.app.PreviewExport()
	vm.Checks = pkg.Checks.Results
	vm.Passed = pkg.Checks.Passed
	vm.Scope = pkg.Scope.Branches
	vm.Excluded = pkg.Scope.Excluded
	for _, r := range pkg.Checks.Results {
		if r.Status == "fail" {
			vm.Failing = append(vm.Failing, r.Code)
		}
	}
	vm.Counts = fmt.Sprintf("%d branches, %d phases, %d intents, %d flows, %d wireframes", len(pkg.Branches), len(pkg.Phases), len(pkg.Intents), len(pkg.Flows), len(pkg.Wireframes))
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

// MenuVersions bounds the version menu and the palette's version list;
// HistoryPage is the History page size (newest first, ?hp=N pages back).
const (
	MenuVersions = 20
	HistoryPage  = 50
)

type HistoryVM struct {
	Rows             []VersionRowVM
	Audit            []string
	Total            int
	From, To         int    // version numbers shown (newest, oldest)
	NewerHref, Older string // pagination links ("" = none)
}

func (s *Server) historyVM(c *pageCtx) *HistoryVM {
	vm := &HistoryVM{}
	vs := s.app.Versions()
	vm.Total = len(vs)
	page, _ := strconv.Atoi(c.q.Get("hp"))
	if page < 0 || page*HistoryPage >= len(vs) {
		page = 0
	}
	top := len(vs) - 1 - page*HistoryPage // newest index on this page
	bottom := top - HistoryPage + 1
	if bottom < 0 {
		bottom = 0
	}
	if page > 0 {
		vm.NewerHref = s.hrefFor("history", url.Values{}, map[string]string{"hp": strconv.Itoa(page - 1)})
	}
	if bottom > 0 {
		vm.Older = s.hrefFor("history", url.Values{}, map[string]string{"hp": strconv.Itoa(page + 1)})
	}
	for i := top; i >= bottom; i-- {
		v := vs[i]
		if vm.From == 0 && i == top {
			vm.From = v.Number
		}
		vm.To = v.Number
		base := domain.NewSnapshot()
		if i > 0 {
			base = vs[i-1].Snapshot
		}
		ref := v.Snapshot
		row := VersionRowVM{Number: v.Number, Author: s.app.UserName(v.Author), Reason: v.Reason, Origin: strings.ReplaceAll(v.Origin, "_", " "), CR: v.ChangeRequestID, Via: v.ViaAgent,
			At: v.CreatedAt.Format("2 Jan 15:04"), LockOverride: v.LockOverride, IsHead: v.ID == c.head.ID,
			Href: s.hrefFor("brief", url.Values{}, map[string]string{"v": strconv.Itoa(v.Number)}), Reqs: reqKeys(ref, v.Trace.RequirementIDs)}
		if v.Number == 0 {
			row.Diff = []DiffRow{{Kind: "baseline", Entity: "input " + s.app.Input().ID, After: "frozen brief and goals (" + s.app.Input().ContentHash[:19] + "…)"}}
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
		line := fmt.Sprintf("%s  %s %s %s", e.At.Format("15:04:05"), s.app.UserName(e.Actor), e.Action, e.Target)
		if e.ViaAgent != "" {
			line += " (via " + e.ViaAgent + ")"
		}
		if e.Detail != "" {
			line += ": " + e.Detail
		}
		vm.Audit = append(vm.Audit, line)
	}
	return vm
}

// ---------------------------------------------------------------- agent composer & overlay

type AgentVM struct {
	Name, Title, Role, Stage, Prompt, Reason, RunURL string
	Must, MustNot                                    []string
	Permissions                                      string
	Draft                                            *DraftVM
	Branch                                           string
	CanPropose                                       bool
	WhyNot                                           string
}

type DraftVM struct {
	ID, Rationale, CommitURL, DiscardURL, Combined, CombinedClass, Source string
	Rows                                                                  []DiffRow
	Ambiguities                                                           []string
	Action                                                                ActionVM
	ImpactFlows, ImpactScreens, ImpactPhases, ImpactErrors                []string
	Severity                                                              string
}

func (s *Server) agentVM(c *pageCtx, name, prompt, branch string) *AgentVM {
	ag, ok := s.app.Agent(name)
	if !ok {
		return nil
	}
	ct := ag.Contract()
	q := url.Values{"tab": {c.tab}}
	if branch != "" {
		q.Set("branch", branch)
	}
	vm := &AgentVM{Name: name, Title: ct.Title, Role: ct.Role, Stage: ct.Stage, Prompt: prompt, Reason: s.reason(name), Must: ct.Must, MustNot: ct.MustNot,
		Permissions: ct.Permissions, RunURL: "/p/" + s.slug + "/agent/" + name + "?" + q.Encode(), Branch: branch}
	bid := ""
	if b := c.head.Snapshot.BranchByKey(branch); b != nil {
		bid = b.ID
	}
	vm.CanPropose = policy.Has(c.p, s.app.Perms(), policy.Propose, ct.Stage, domain.Target{Stage: ct.Stage, BranchID: bid, ProjectLevel: bid == ""}, c.head.Snapshot)
	if !vm.CanPropose {
		vm.WhyNot = "Your role cannot propose on " + ct.Stage + "; the agent would run with your permissions"
	}
	vm.Draft = s.draftVM(c.p, s.app.OpenDraft(c.user.ID))
	return vm
}

func (s *Server) draftVM(p policy.Principal, d *domain.Draft) *DraftVM {
	if d == nil || d.Status != domain.DraftOpen {
		return nil
	}
	head := s.app.Head()
	decs := s.app.DraftDecisions(p, d)
	comb := policy.Combine(decs)
	vm := &DraftVM{ID: d.ID, Rationale: d.Rationale, Ambiguities: d.Ambiguities, Source: d.Source, Rows: diffRows(head.Snapshot, d.Ops, decs),
		CommitURL: "/p/" + s.slug + "/drafts/" + d.ID + "/commit", DiscardURL: "/p/" + s.slug + "/drafts/" + d.ID + "/discard",
		Action: commitAction(decs, head.Number)}
	switch comb.Effect {
	case policy.Allow:
		vm.Combined, vm.CombinedClass = "Commit creates a new version", "pill-ok"
		if comb.LockOverride {
			vm.Combined = "Commit overrides a lock (recorded)"
		}
	case policy.RequireApproval:
		vm.Combined, vm.CombinedClass = "Commit creates a change request ("+comb.Reasons[0].Code+")", "pill-amber"
	default:
		vm.Combined, vm.CombinedClass = "Commit will be refused", "pill-deny"
	}
	if rep, _, err := domain.Impact(head.Snapshot, domain.ChangeSet{BaseVersionID: head.ID, Ops: d.Ops}); err == nil {
		vm.ImpactFlows, vm.ImpactScreens, vm.ImpactPhases, vm.ImpactErrors = impactLines(rep)
		vm.Severity = rep.Severity
	}
	return vm
}

// AgentResultVM is the AI overlay while and after an agent runs.
type AgentResultVM struct {
	Agent       string
	User        string
	Title       string
	Anchor      string
	Lines       []string
	Denied      bool
	Message     string
	Ambiguities []string
	Draft       *DraftVM
	Review      *agents.ExportReview
}

// ---------------------------------------------------------------- command palette

type CmdVM struct {
	Label, Hint, Icon string
	Kind              string // link | post | js
	Href, URL, JS     string
	Confirm           string
	Disabled          bool
	Why               string
	Keywords          string
}

type CmdGroupVM struct {
	Title string
	Cmds  []CmdVM
}

// paletteVM lists what the principal can run here; commands they cannot run
// are listed disabled with the reason. Commands only call existing endpoints.
func (s *Server) paletteVM(c *pageCtx, pg *Page) []CmdGroupVM {
	sn := c.head.Snapshot
	perms := s.app.Perms()
	var groups []CmdGroupVM

	nav := CmdGroupVM{Title: "Go to"}
	for _, st := range pg.Steps {
		nav.Cmds = append(nav.Cmds, CmdVM{Label: "Go to " + st.Label, Icon: st.Icon, Kind: "link", Href: st.Href, Keywords: st.Key})
	}
	nav.Cmds = append(nav.Cmds, CmdVM{Label: "Go to History", Icon: "history", Kind: "link", Href: pg.HistoryStep.Href, Keywords: "versions audit"})
	groups = append(groups, nav)

	sel := CmdGroupVM{Title: "Select"}
	for _, b := range sn.SortedBranches() {
		sel.Cmds = append(sel.Cmds, CmdVM{Label: "Branch " + b.Name, Hint: b.Key, Icon: "git-branch", Kind: "link",
			Href: s.hrefFor("plan", url.Values{}, map[string]string{"focus": b.Key}), Keywords: b.Key})
	}
	for _, id := range sn.IDs(domain.TypeIntent) {
		it := sn.Intents[id]
		sel.Cmds = append(sel.Cmds, CmdVM{Label: "Intent " + it.Name, Hint: it.Key, Icon: "workflow", Kind: "link",
			Href: s.hrefFor("intents", url.Values{}, map[string]string{"branch": sn.Branches[it.BranchID].Key, "focus": it.Key}), Keywords: it.Key})
	}
	for _, id := range sn.IDs(domain.TypeWireframe) {
		for _, sc := range sn.Wireframes[id].Screens {
			sel.Cmds = append(sel.Cmds, CmdVM{Label: "Screen " + sc.Name, Hint: sc.Key, Icon: "smartphone", Kind: "link",
				Href: s.hrefFor("wireframe", url.Values{}, map[string]string{"focus": sc.Name}), Keywords: sc.Key})
		}
	}
	groups = append(groups, sel)

	ai := CmdGroupVM{Title: "AI"}
	ai.Cmds = append(ai.Cmds,
		CmdVM{Label: "Ask AI to refine the selection", Icon: "sparkles", Kind: "js", JS: "refine", Hint: "Select something on the canvas first", Keywords: "agent refine"},
		CmdVM{Label: "Flag an ambiguity on the selection", Icon: "flag", Kind: "js", JS: "flag", Keywords: "question"},
		CmdVM{Label: "Trace the selection to v0", Icon: "quote", Kind: "js", JS: "trace", Keywords: "requirement brief"})
	for _, a := range []struct{ name, label, stage, branch, view string }{
		{"discovery-plan", s.demo.Labels["discovery-plan"], policy.StagePlan, "", "plan"},
		{"intents-bpmn", s.demo.Labels["intents-bpmn"], policy.StageIntents, s.demo.IntentsBranch, "intents"},
		{"wireframe", s.demo.Labels["wireframe"], policy.StageWireframe, s.demo.IntentsBranch, "wireframe"},
	} {
		if a.label == "" {
			continue
		}
		bid := ""
		if b := sn.BranchByKey(a.branch); b != nil {
			bid = b.ID
		}
		cmd := CmdVM{Label: a.label, Hint: a.name + " agent", Icon: "bot", Kind: "post", Keywords: a.name}
		q := url.Values{"tab": {c.tab}}
		if a.branch != "" {
			q.Set("branch", a.branch)
		}
		cmd.URL = "/p/" + s.slug + "/agent/" + a.name + "?" + q.Encode()
		if c.view != a.view {
			cmd.Kind, cmd.Href, cmd.Hint = "link", s.hrefFor(a.view, url.Values{}, nil), "Opens "+viewTitles[a.view]+" first"
		}
		if !policy.Has(c.p, perms, policy.Propose, a.stage, domain.Target{Stage: a.stage, BranchID: bid, ProjectLevel: bid == ""}, sn) {
			cmd.Disabled, cmd.Why = true, "Needs propose on "+a.stage
		}
		ai.Cmds = append(ai.Cmds, cmd)
	}
	groups = append(groups, ai)

	act := CmdGroupVM{Title: "Actions"}
	for _, cr := range s.app.ChangeRequests() {
		if cr.Status != domain.CRProposed {
			continue
		}
		// Opens the approval detail (diff, impact, decide there); the palette
		// never approves blind.
		cmd := CmdVM{Label: "Open " + cr.ID, Hint: noGlyph(cr.Reason), Icon: "git-pull-request", Kind: "link", Keywords: "approve review cr change request",
			Href: "/p/" + s.slug + "/approvals?" + url.Values{"cr": {cr.ID}, "focus": {cr.ID}}.Encode()}
		act.Cmds = append(act.Cmds, cmd)
	}
	exp := s.app.Decide(c.p, domain.Op{Kind: domain.OpExport, EntityType: domain.TypeProject, EntityID: s.app.Project().ID})
	run := CmdVM{Label: "Run export", Icon: "package", Kind: "post", URL: "/p/" + s.slug + "/export/run", Keywords: "package"}
	if exp.Effect != policy.Allow {
		run.Disabled, run.Why = true, humanReason(exp.Reasons)
	} else if pkg := s.app.PreviewExport(); !pkg.Checks.Passed {
		var fails []string
		for _, r := range pkg.Checks.Results {
			if r.Status == "fail" {
				fails = append(fails, r.Code)
			}
		}
		run.Disabled, run.Why = true, "Blocking checks fail: "+strings.Join(fails, ", ")
	}
	act.Cmds = append(act.Cmds, run)
	dl := CmdVM{Label: "Download package JSON", Icon: "download", Kind: "link", Href: "/p/" + s.slug + "/export/package.json", Keywords: "export"}
	if !policy.Has(c.p, perms, policy.Read, policy.StageExport, domain.Target{Stage: policy.StageExport, ProjectLevel: true}, sn) {
		dl.Disabled, dl.Why = true, "Your role cannot read exports"
	} else if s.app.LastExport() == nil {
		dl.Disabled, dl.Why = true, "Run the export for HEAD first"
	}
	act.Cmds = append(act.Cmds, dl)
	simLabel, simURL := "Turn on the simulated teammate", "/p/"+s.slug+"/sim?on=1"
	if pg.SimOn {
		simLabel, simURL = "Turn off the simulated teammate", "/p/"+s.slug+"/sim?on=0"
	}
	act.Cmds = append(act.Cmds, CmdVM{Label: simLabel, Hint: "Radu (sim) moves a cursor; display only", Icon: "mouse-pointer-2", Kind: "post", URL: simURL, Keywords: "bot sim teammate"})
	act.Cmds = append(act.Cmds, CmdVM{Label: "Reset demo", Hint: "Restores v3 for everyone", Icon: "rotate-ccw", Kind: "post", URL: "/p/" + s.slug + "/reset",
		Confirm: "Reset the demo to the seed state (v3) for everyone?", Keywords: "seed"})
	groups = append(groups, act)

	vg := CmdGroupVM{Title: "Versions"}
	for _, v := range pg.Versions {
		label := fmt.Sprintf("Open v%d", v.Number)
		if v.IsHead {
			label += " (HEAD)"
		}
		vg.Cmds = append(vg.Cmds, CmdVM{Label: label, Hint: v.Author + ": " + noGlyph(v.Reason), Icon: "history", Kind: "link", Href: v.Href, Keywords: "version"})
	}
	groups = append(groups, vg)
	return groups
}
