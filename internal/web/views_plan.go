package web

// Plan view model: epics, phase columns of branch cards, open questions.

import (
	"sort"
	"strings"

	"pdo/internal/domain"
	"pdo/internal/policy"
	"pdo/internal/realtime"
)

// ---------------------------------------------------------------- plan

type ChipVM struct {
	Key, Name, Status string
	Locked            bool
}

type PlanCardVM struct {
	ID, Key, Name, Parent, Status string
	Phase, PhaseStatus, Goal      string
	Locked                        bool
	LockReason                    string
	Reqs                          []string
	Intents                       []ChipVM
	Candidates                    []string
	Amb                           int
	Assumption                    bool
	Viewers                       []PresVM
	T                             TargetVM
}

type PlanColVM struct {
	Key, Title, Hint string
	Cards            []PlanCardVM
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

type PlanVM struct {
	Epics       []EpicVM
	Cols        []PlanColVM
	Ambiguities []AmbVM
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

func (s *Server) planVM(c *pageCtx) *PlanVM {
	vm := &PlanVM{}
	sn := c.snap
	cols := []PlanColVM{
		{Key: "mvp", Title: "Phase 1 · MVP", Hint: "Committed for the Q1 MVP"},
		{Key: "p2", Title: "Phase 2", Hint: "Planned after the MVP"},
		{Key: "open", Title: "Not planned", Hint: "Open questions and branches without a phase"},
	}
	for _, b := range sn.SortedBranches() {
		key := b.Key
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
		base := PlanCardVM{ID: b.ID, Key: b.Key, Name: b.Name, Parent: parent, Status: string(b.Status), Reqs: reqKeys(sn, b.Trace.RequirementIDs),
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
			card.Reqs = uniq(append(append([]string(nil), card.Reqs...), reqKeys(sn, ph.Trace.RequirementIDs)...))
			card.Assumption = card.Assumption || ph.Trace.Assumption
			for _, iid := range ph.IntentIDs {
				if it, ok := sn.Intents[iid]; ok {
					card.Intents = append(card.Intents, ChipVM{Key: it.Key, Name: it.Name, Status: string(it.Status), Locked: lockOf(sn, domain.TypeIntent, it.ID) != nil})
				}
			}
			col := 2
			switch {
			case strings.HasPrefix(strings.ToLower(ph.Name), "later"):
				col = 2
			case ph.Order == 1:
				col = 0
			case ph.Order == 2:
				col = 1
			}
			cols[col].Cards = append(cols[col].Cards, card)
		}
	}
	vm.Cols = cols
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
