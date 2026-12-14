package web

// Plan branch panel: the expanded view of one branch, opened from a plan card.
// Its open state is the plan URL's ?branch=<key>, so it is linkable and comes
// back on refresh. It renders into #bx-host, which sits outside #main: the
// SSE stream's morph never touches it; branch-panel.js reloads it through
// GET /p/{project}/plan/panel (a Datastar patch) when it opens, when the
// browser history moves, and after every server re-render of #main.

import (
	"net/http"
	"net/url"

	"github.com/starfederation/datastar-go/datastar"

	"pdo/internal/domain"
	"pdo/internal/policy"
	"pdo/internal/realtime"
)

// CrumbVM is one ancestor in the panel's breadcrumb.
type CrumbVM struct{ Key, Name, Href, Status string }

// PanelPhaseVM is one phase of the branch, with its exit criteria expanded.
type PanelPhaseVM struct {
	Name, Status, Goal       string
	ExitCriteria, Candidates []string
}

// PanelIntentVM is one intent of the branch: name, key, who may call it.
type PanelIntentVM struct {
	Key, Name, Status, Href string
	Roles                   []string
	Locked                  bool
}

// PanelReqVM is one traced requirement with its full text. BriefHref jumps
// to the highlighted source span on the brief (empty when the brief has no
// span for it).
type PanelReqVM struct {
	Key, Kind, Text, Status, BriefHref string
}

// BranchPanelVM is the expanded branch.
type BranchPanelVM struct {
	Key, Name, Desc, Status string
	Crumb                   []CrumbVM
	Locked                  bool
	LockReason              string
	Phases                  []PanelPhaseVM
	Kids                    []CrumbVM
	Intents                 []PanelIntentVM
	Reqs                    []PanelReqVM
	Amb                     []AmbVM
	Flows, Screens          []UseVM
	Viewers                 []PresVM
	// Actions mirror the floating toolbar (same target, same endpoints);
	// only what policy allows this principal is rendered.
	T                  TargetVM
	CanAI, CanFlag     bool
	FlagApproval       bool
	CanTrace, ReadOnly bool
	FlagWhy, AIWhy     string
}

// anchorPanel is the panel's own target anchor (the card keeps br-<key>).
func anchorPanel(key string) string { return "bx-" + key }

// planPanelSrc is the endpoint branch-panel.js loads the panel from.
func (s *Server) planPanelSrc(c *pageCtx) string {
	q := url.Values{"tab": {c.tab}}
	if v := c.q.Get("v"); v != "" {
		q.Set("v", v)
	}
	return "/p/" + s.slug + "/plan/panel?" + q.Encode()
}

// planPanelVM builds the panel for the plan URL's ?branch=, or nil when it is
// absent or names no branch of the viewed version.
func (s *Server) planPanelVM(c *pageCtx) *BranchPanelVM {
	sn := c.snap
	b := sn.BranchByKey(c.q.Get("branch"))
	if b == nil {
		return nil
	}
	key := b.Key
	vm := &BranchPanelVM{Key: b.Key, Name: b.Name, Desc: b.Description, Status: string(b.Status), ReadOnly: c.ver.ID != c.head.ID,
		Viewers: s.others(c, func(e realtime.Presence) bool { return e.BranchKey == key || e.Focus == key })}
	anc := sn.BranchAncestors(b.ID) // self first, root last
	for i := len(anc) - 1; i >= 1; i-- {
		if ab, ok := sn.Branches[anc[i]]; ok {
			vm.Crumb = append(vm.Crumb, CrumbVM{Key: ab.Key, Name: ab.Name, Href: s.hrefFor("plan", c.q, map[string]string{"branch": ab.Key})})
		}
	}
	if l := lockOf(sn, domain.TypeBranch, b.ID); l != nil {
		vm.Locked, vm.LockReason = true, l.Reason
	}
	for _, k := range s.childrenOf(sn, b.ID) {
		vm.Kids = append(vm.Kids, CrumbVM{Key: k.Key, Name: k.Name, Status: string(k.Status), Href: s.hrefFor("plan", c.q, map[string]string{"branch": k.Key})})
	}

	// phases, and the requirements and intents they add to the branch
	reqIDs := append([]string(nil), b.Trace.RequirementIDs...)
	var intentIDs []string
	for _, ph := range s.phasesOf(sn, b.ID) {
		vm.Phases = append(vm.Phases, PanelPhaseVM{Name: ph.Name, Status: string(ph.Status), Goal: ph.Goal,
			ExitCriteria: ph.ExitCriteria, Candidates: ph.Candidates})
		reqIDs = append(reqIDs, ph.Trace.RequirementIDs...)
		intentIDs = append(intentIDs, ph.IntentIDs...)
	}
	for _, id := range sn.IDs(domain.TypeIntent) {
		if sn.IsBranchWithin(sn.Intents[id].BranchID, b.ID) {
			intentIDs = append(intentIDs, id)
		}
	}
	for _, id := range uniq(intentIDs) {
		it, ok := sn.Intents[id]
		if !ok {
			continue
		}
		iv := PanelIntentVM{Key: it.Key, Name: it.Name, Status: string(it.Status), Locked: lockOf(sn, domain.TypeIntent, it.ID) != nil,
			Href: s.hrefFor("intents", c.q, map[string]string{"branch": sn.Branches[it.BranchID].Key, "focus": it.Key})}
		for _, rid := range it.AllowedActorRoles {
			if r, ok := sn.ActorRoles[rid]; ok && r.Name != "" {
				iv.Roles = append(iv.Roles, r.Name)
			} else {
				iv.Roles = append(iv.Roles, roleKeys(sn, []string{rid})...)
			}
		}
		vm.Intents = append(vm.Intents, iv)
	}

	// requirements: full text; "Show in brief" only where the brief marks a span
	marked := map[string]bool{}
	for _, sg := range s.briefVM(c).Segments {
		if sg.Req != "" {
			marked[sg.Req] = true
		}
	}
	briefBase := s.hrefFor("brief", c.q, nil)
	for _, id := range uniq(reqIDs) {
		r, ok := sn.Requirements[id]
		if !ok {
			continue
		}
		rv := PanelReqVM{Key: r.Key, Kind: r.Kind, Text: r.Text, Status: string(r.Status)}
		if marked[r.Key] {
			rv.BriefHref = briefBase + "#" + anchorSource(r.Key)
		}
		vm.Reqs = append(vm.Reqs, rv)
	}

	vm.Amb = branchAmbiguities(sn, b)
	for i := range vm.Amb {
		if vm.Amb[i].By != "" {
			vm.Amb[i].By = s.app.UserName(vm.Amb[i].By)
		}
	}

	// flows and wireframe screens that cover the branch (either direction,
	// as on Intents & BPMN: a parent's flow covers its sub-branches)
	related := func(branchID string) bool {
		return sn.IsBranchWithin(branchID, b.ID) || sn.IsBranchWithin(b.ID, branchID)
	}
	for _, id := range sn.IDs(domain.TypeFlow) {
		f := sn.Flows[id]
		if !related(f.BranchID) {
			continue
		}
		bk := ""
		if fb, ok := sn.Branches[f.BranchID]; ok {
			bk = fb.Key
		}
		vm.Flows = append(vm.Flows, UseVM{Kind: "flow", Name: f.Name, Key: f.Key, Status: string(f.Status),
			Href: s.hrefFor("intents", c.q, map[string]string{"branch": bk, "focus": f.Key})})
	}
	for _, id := range sn.IDs(domain.TypeWireframe) {
		w := sn.Wireframes[id]
		if !related(w.BranchID) {
			continue
		}
		bk := ""
		if wb, ok := sn.Branches[w.BranchID]; ok {
			bk = wb.Key
		}
		for _, sc := range w.Screens {
			vm.Screens = append(vm.Screens, UseVM{Kind: "screen", Name: sc.Name, Key: sc.Key, Detail: w.Name, Status: string(sc.Status),
				Href: s.hrefFor("wireframe", c.q, map[string]string{"branch": bk, "focus": sc.Name})})
		}
	}

	// the toolbar's actions, evaluated server-side for this principal
	vm.T = s.target(c, domain.TypeBranch, b.ID, "", b.Key, anchorPanel(b.Key), b.Name, "Branch", reqIDs)
	vm.CanAI, vm.AIWhy = vm.T.AI == "1", vm.T.AIWhy
	vm.CanFlag, vm.FlagApproval, vm.FlagWhy = vm.T.Flag != "deny" && vm.T.Flag != "", vm.T.Flag == "approval", vm.T.FlagWhy
	vm.CanTrace = vm.T.Trace != ""
	return vm
}

// anchorSource is the id of a requirement's highlighted span on the brief.
func anchorSource(key string) string { return "src-" + key }

// handlePlanPanel: GET /p/{project}/plan/panel?tab=&branch=&v= patches
// #bx-host with the panel for that branch (empty for none or unknown).
func (s *Server) handlePlanPanel(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	q := r.URL.Query()
	tab := q.Get("tab")
	if len(tab) > 32 {
		tab = tab[:32]
	}
	pq := url.Values{}
	for _, k := range []string{"v", "branch"} {
		if v := q.Get(k); v != "" {
			pq.Set(k, v)
		}
	}
	pg := s.buildPage(u, "plan", pq, tab)
	_ = datastar.NewSSE(w, r).PatchElements(s.renderString("plan-panel", pg))
}
