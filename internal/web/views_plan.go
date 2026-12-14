package web

// Plan view model: summary strip, epics, phase columns of branch cards, open
// questions (in the "Not planned" column).

import (
	"sort"
	"strings"

	"pdo/internal/domain"
	"pdo/internal/policy"
	"pdo/internal/realtime"
)

// ---------------------------------------------------------------- plan

type ChipVM struct {
	Key, Short, Name, Status, Href string
	Locked                         bool
}

type PlanCardVM struct {
	ID, Key, Name, Parent, Status string
	Crumb                         []string // ancestor branch names, root first
	Phase, PhaseStatus, Goal      string
	Locked                        bool
	LockReason                    string
	Reqs                          []string
	Intents                       []ChipVM
	Candidates                    []string
	ExitCriteria                  []string
	Amb                           int
	Assumption                    bool
	Viewers                       []PresVM
	T                             TargetVM
}

type PlanColVM struct {
	Key, Title, Hint string
	Cards            []PlanCardVM
	Questions        bool // this column also lists the open questions
}

type EpicVM struct {
	ID, Key, Name, Status string
	Locked                bool
	LockReason            string
	CanValidate           bool
	Children              int
	Amb                   int
	Reqs                  []string
	Viewers               []PresVM
	T                     TargetVM
}

type AmbVM struct{ Branch, Text, Assumption, Target, By string }

// StatusCountVM is one entry of the summary legend.
type StatusCountVM struct {
	Status string
	N      int
}

// SegVM is one branch in the summary's segmented status bar.
type SegVM struct{ Name, Key, Status string }

type PlanSummaryVM struct {
	Branches, Validated int
	ByStatus            []StatusCountVM
	Segs                []SegVM
	Intents, IntentsOK  int
	Stale               int
	Questions           int
}

type PlanVM struct {
	Summary     PlanSummaryVM
	Epics       []EpicVM
	Cols        []PlanColVM
	Ambiguities []AmbVM
	Panel       *BranchPanelVM // expanded branch (?branch=), views_plan_panel.go
	PanelSrc    string
}

func (s *Server) childrenOf(sn *domain.Snapshot, id string) []*domain.Branch {
	var out []*domain.Branch
	for _, b := range sn.SortedBranches() {
		if b.ParentID == id {
			out = append(out, b)
		}
	}
	return out
}

// branchAmbiguities collects open questions on a branch and on the intents,
// flows and wireframes that live in it.
func branchAmbiguities(sn *domain.Snapshot, b *domain.Branch) []AmbVM {
	var out []AmbVM
	add := func(list []domain.Ambiguity, where string) {
		for _, a := range list {
			t := where
			if a.Target != "" {
				t = a.Target
			}
			out = append(out, AmbVM{Branch: b.Key, Text: a.Text, Assumption: a.Assumption, Target: t, By: a.RaisedBy})
		}
	}
	add(b.Ambiguities, "")
	for _, id := range sn.IDs(domain.TypeIntent) {
		if it := sn.Intents[id]; it.BranchID == b.ID {
			add(it.Ambiguities, "intent "+it.Key)
		}
	}
	for _, id := range sn.IDs(domain.TypeFlow) {
		if f := sn.Flows[id]; f.BranchID == b.ID {
			add(f.Ambiguities, "flow "+f.Key)
		}
	}
	for _, id := range sn.IDs(domain.TypeWireframe) {
		if w := sn.Wireframes[id]; w.BranchID == b.ID {
			add(w.Ambiguities, "wireframe "+w.Key)
		}
	}
	return out
}

// phaseColumn maps a phase to its board column: 0 MVP, 1 Phase 2, 2 not planned.
func phaseColumn(ph *domain.Phase) int {
	switch {
	case strings.HasPrefix(strings.ToLower(ph.Name), "later"):
		return 2
	case ph.Order == 1:
		return 0
	case ph.Order == 2:
		return 1
	}
	return 2
}

// shortIntentKey drops the leading namespace segment of a dotted key
// ("social.post.create" -> "post.create") for compact chips.
func shortIntentKey(k string) string {
	if i := strings.Index(k, "."); i > 0 && strings.Count(k, ".") >= 2 {
		return k[i+1:]
	}
	return k
}

func statusRank(st string) int {
	for i, s := range []string{"validated", "accepted", "proposed", "stale", "rejected", "draft", "archived"} {
		if s == st {
			return i
		}
	}
	return 99
}

func (s *Server) planVM(c *pageCtx) *PlanVM {
	vm := &PlanVM{}
	sn := c.snap
	cols := []PlanColVM{
		{Key: "mvp", Title: "Phase 1 · MVP", Hint: "Committed first release"},
		{Key: "p2", Title: "Phase 2", Hint: "Planned after the MVP"},
		{Key: "open", Title: "Not planned & open questions", Hint: "No phase yet, or waiting on an answer", Questions: true},
	}
	counts := map[string]int{}
	for _, b := range sn.SortedBranches() {
		key := b.Key
		counts[string(b.Status)]++
		vm.Summary.Branches++
		if b.Status == domain.StatusValidated {
			vm.Summary.Validated++
		}
		if b.Status == domain.StatusStale {
			vm.Summary.Stale++
		}
		vm.Summary.Segs = append(vm.Summary.Segs, SegVM{Name: b.Name, Key: b.Key, Status: string(b.Status)})
		viewers := s.others(c, func(e realtime.Presence) bool { return e.BranchKey == key || e.Focus == key })
		ambs := branchAmbiguities(sn, b)
		for i := range ambs {
			if ambs[i].By != "" {
				ambs[i].By = s.app.UserName(ambs[i].By)
			}
		}
		vm.Ambiguities = append(vm.Ambiguities, ambs...)
		lock := lockOf(sn, domain.TypeBranch, b.ID)
		kids := s.childrenOf(sn, b.ID)
		if b.ParentID == "" {
			ep := EpicVM{ID: b.ID, Key: b.Key, Name: b.Name, Status: string(b.Status), Children: len(kids), Amb: len(ambs), Reqs: reqKeys(sn, b.Trace.RequirementIDs), Viewers: viewers,
				T: s.target(c, domain.TypeBranch, b.ID, "", b.Key, anchorEpic(b.Key), b.Name, "Branch", b.Trace.RequirementIDs)}
			for _, k := range kids {
				ep.Amb += len(branchAmbiguities(sn, k))
			}
			if lock != nil {
				ep.Locked, ep.LockReason = true, lock.Reason
			}
			if b.Status != domain.StatusValidated && c.ver.ID == c.head.ID {
				op := domain.Op{Kind: domain.OpTransition, EntityType: domain.TypeBranch, EntityID: b.ID, Path: "/status", Before: domain.MustJSON(b.Status), After: domain.MustJSON(domain.StatusValidated)}
				ep.CanValidate = policy.Evaluate(c.p, op, sn, s.app.Perms()).Effect == policy.Allow && len(s.phasesOf(sn, b.ID))+len(kids) > 0
			}
			vm.Epics = append(vm.Epics, ep)
		}
		if len(kids) > 0 {
			continue // parents are epics; cards are leaf branches
		}
		parent := ""
		if pb, ok := sn.Branches[b.ParentID]; ok {
			parent = pb.Name
		}
		var crumb []string
		anc := sn.BranchAncestors(b.ID) // self first, root last
		for i := len(anc) - 1; i >= 1; i-- {
			if ab, ok := sn.Branches[anc[i]]; ok {
				crumb = append(crumb, ab.Name)
			}
		}
		base := PlanCardVM{ID: b.ID, Key: b.Key, Name: b.Name, Parent: parent, Crumb: crumb, Status: string(b.Status), Reqs: reqKeys(sn, b.Trace.RequirementIDs),
			Amb: len(ambs), Assumption: b.Trace.Assumption, Viewers: viewers,
			T: s.target(c, domain.TypeBranch, b.ID, "", b.Key, anchorBranch(b.Key), b.Name, "Branch", b.Trace.RequirementIDs)}
		if lock != nil {
			base.Locked, base.LockReason = true, lock.Reason
		}
		phases := s.phasesOf(sn, b.ID)
		if len(phases) == 0 {
			cols[2].Cards = append(cols[2].Cards, base)
			continue
		}
		for i, ph := range phases {
			card := base
			if i > 0 { // a second phase of the same branch gets its own anchor
				card.T.Anchor = anchorBranch(b.Key) + "-" + ph.ID
			}
			card.Phase, card.PhaseStatus, card.Goal, card.Candidates = ph.Name, string(ph.Status), ph.Goal, ph.Candidates
			card.ExitCriteria = ph.ExitCriteria
			card.Reqs = uniq(append(append([]string(nil), card.Reqs...), reqKeys(sn, ph.Trace.RequirementIDs)...))
			card.Assumption = card.Assumption || ph.Trace.Assumption
			for _, iid := range ph.IntentIDs {
				if it, ok := sn.Intents[iid]; ok {
					card.Intents = append(card.Intents, ChipVM{Key: it.Key, Short: shortIntentKey(it.Key), Name: it.Name, Status: string(it.Status),
						Locked: lockOf(sn, domain.TypeIntent, it.ID) != nil,
						Href:   s.hrefFor("intents", c.q, map[string]string{"branch": b.Key, "focus": it.Key})})
				}
			}
			cols[phaseColumn(ph)].Cards = append(cols[phaseColumn(ph)].Cards, card)
		}
	}
	for st, n := range counts {
		vm.Summary.ByStatus = append(vm.Summary.ByStatus, StatusCountVM{Status: st, N: n})
	}
	sort.Slice(vm.Summary.ByStatus, func(i, j int) bool {
		return statusRank(vm.Summary.ByStatus[i].Status) < statusRank(vm.Summary.ByStatus[j].Status)
	})
	for _, it := range sn.Intents {
		vm.Summary.Intents++
		if it.Status == domain.StatusValidated {
			vm.Summary.IntentsOK++
		}
	}
	vm.Summary.Questions = len(vm.Ambiguities)
	vm.Cols = cols
	vm.Panel, vm.PanelSrc = s.planPanelVM(c), s.planPanelSrc(c)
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
