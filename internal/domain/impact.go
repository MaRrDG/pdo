package domain

import (
	"encoding/json"
	"fmt"
	"sort"
)

// Target describes what an op touches, for policy and impact.
type Target struct {
	EntityType   string
	EntityID     string
	Key          string
	Stage        string // input|plan|intents|bpmn|wireframe|export|governance
	BranchID     string // owning branch ("" for project-level)
	ProjectLevel bool
	Status       Status
	Exists       bool
}

// StageOf returns the governance stage for an entity type.
func StageOf(entityType string) string {
	switch entityType {
	case TypeInput, TypeRequirement:
		return "input"
	case TypeBranch, TypePhase:
		return "plan"
	case TypeIntent, TypeActorRole:
		return "intents"
	case TypeFlow:
		return "bpmn"
	case TypeWireframe:
		return "wireframe"
	case TypeLock:
		return "governance"
	case TypeProject:
		return "export"
	}
	return "governance"
}

// ResolveTarget finds stage, owning branch and status for an op's target.
func ResolveTarget(op Op, s *Snapshot) Target {
	t := Target{EntityType: op.EntityType, EntityID: op.EntityID, Stage: StageOf(op.EntityType)}
	raw, ok := s.Raw(op.EntityType, op.EntityID)
	t.Exists = ok
	if !ok {
		raw = op.After // new entity: read from the proposed value
		if len(raw) == 0 {
			raw = op.Before
		}
	}
	var probe struct {
		Key      string `json:"key"`
		Status   Status `json:"status"`
		BranchID string `json:"branch_id"`
		ParentID string `json:"parent_id"`
	}
	if len(raw) > 0 && (op.Path == "" || ok) {
		_ = json.Unmarshal(raw, &probe)
	}
	t.Key = probe.Key
	t.Status = probe.Status
	switch op.EntityType {
	case TypeInput, TypeRequirement, TypeActorRole, TypeProject:
		t.ProjectLevel = true
	case TypeLock:
		t.ProjectLevel = true
	case TypeBranch:
		if ok {
			t.BranchID = op.EntityID
		} else {
			t.BranchID = probe.ParentID
			t.ProjectLevel = probe.ParentID == ""
		}
	default:
		t.BranchID = probe.BranchID
	}
	if t.Key == "" {
		t.Key = s.EntityKey(op.EntityType, op.EntityID)
	}
	if op.EntityType == TypeProject && op.Kind == OpExport {
		t.Stage = "export"
	}
	return t
}

// LockFor returns the lock that covers the target (same stage only), or nil.
func LockFor(t Target, s *Snapshot) *Lock {
	for _, id := range s.IDs(TypeLock) {
		l := s.Locks[id]
		switch {
		case l.TargetType == t.EntityType && l.TargetID == t.EntityID:
			return l
		case l.TargetType == TypeStage && l.TargetID == t.Stage:
			return l
		case l.TargetType == TypeBranch && t.BranchID != "" && l.Stage == t.Stage && s.IsBranchWithin(t.BranchID, l.TargetID):
			return l
		}
	}
	return nil
}

// ---- Impact ----

type FlowImpact struct {
	FlowID     string   `json:"flow_id"`
	FlowKey    string   `json:"flow_key"`
	NodeIDs    []string `json:"node_ids"`
	NodeLabels []string `json:"node_labels"`
	Kind       string   `json:"kind"` // references_changed_intent | now_invalid
	Stale      bool     `json:"stale"`
	Reasons    []string `json:"reasons,omitempty"`
}

type ScreenImpact struct {
	WireframeID  string   `json:"wireframe_id"`
	ScreenID     string   `json:"screen_id"`
	ScreenName   string   `json:"screen_name"`
	ComponentIDs []string `json:"component_ids"`
	Kind         string   `json:"kind"` // binds_changed_intent | references_changed_intent
	Stale        bool     `json:"stale"`
	Reasons      []string `json:"reasons,omitempty"`
}

type PhaseImpact struct {
	PhaseID string `json:"phase_id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
}

type ImpactReport struct {
	Flows                      []FlowImpact      `json:"flows,omitempty"`
	Screens                    []ScreenImpact    `json:"screens,omitempty"`
	Phases                     []PhaseImpact     `json:"phases,omitempty"`
	ValidationErrorsAfterApply []ValidationError `json:"validation_errors_after_apply,omitempty"`
	Severity                   string            `json:"severity"`
}

func sameJSON(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// Impact applies the changeset to a copy and walks the dependency graph
// downstream from every touched intent. Flows/wireframes are re-validated on
// the copy, so "would break flow X" is computed, not guessed.
func Impact(base *Snapshot, cs ChangeSet) (ImpactReport, *Snapshot, error) {
	after, err := Apply(base, cs)
	if err != nil {
		return ImpactReport{}, nil, err
	}
	rep := ImpactReport{Severity: "low"}
	touched := map[string]bool{}
	for _, op := range cs.Ops {
		if op.EntityType == TypeIntent && !op.Derived {
			touched[op.EntityID] = true
		}
	}
	ioChanged := map[string]bool{}    // input/output/errors changed
	rolesChanged := map[string]bool{} // allowed_actor_roles/errors changed
	newInputs := map[string][]string{}
	changedFields := map[string]map[string]bool{}
	for id := range touched {
		a, b := base.Intents[id], after.Intents[id]
		if a == nil || b == nil {
			ioChanged[id] = true
			rolesChanged[id] = true
			continue
		}
		if !sameJSON(a.Input, b.Input) || !sameJSON(a.Output, b.Output) || !sameJSON(a.Errors, b.Errors) {
			ioChanged[id] = true
		}
		if !sameJSON(a.AllowedActorRoles, b.AllowedActorRoles) || !sameJSON(a.Errors, b.Errors) {
			rolesChanged[id] = true
		}
		changedFields[id] = map[string]bool{}
		for _, f := range b.Input {
			old, ok := a.Field("input", f.Name)
			if !ok {
				newInputs[id] = append(newInputs[id], f.Name)
			} else if !sameJSON(old, f) {
				changedFields[id]["input/"+f.Name] = true
			}
		}
		for _, f := range b.Output {
			if old, ok := a.Field("output", f.Name); !ok || !sameJSON(old, f) {
				changedFields[id]["output/"+f.Name] = true
			}
		}
	}

	// Flows
	for _, fid := range after.IDs(TypeFlow) {
		f := after.Flows[fid]
		var nodeIDs, labels, reasons []string
		stale := false
		for _, n := range f.Nodes {
			if touched[n.IntentID] {
				nodeIDs = append(nodeIDs, n.ID)
				labels = append(labels, n.Label)
				if rolesChanged[n.IntentID] {
					stale = true
					reasons = append(reasons, fmt.Sprintf("allowed actor roles or errors of %s changed", after.Intents[n.IntentID].Key))
				}
			}
		}
		verrs := ValidateFlow(f, after)
		if len(nodeIDs) == 0 && len(verrs) == 0 {
			continue
		}
		fi := FlowImpact{FlowID: fid, FlowKey: f.Key, NodeIDs: nodeIDs, NodeLabels: labels, Kind: "references_changed_intent", Reasons: reasons}
		if len(verrs) > 0 {
			fi.Kind = "now_invalid"
			stale = true
			for _, e := range verrs {
				fi.Reasons = append(fi.Reasons, e.Msg)
			}
		}
		if len(nodeIDs) == 0 && fi.Kind != "now_invalid" {
			continue
		}
		fi.Stale = stale
		rep.Flows = append(rep.Flows, fi)
	}

	// Screens
	for _, wid := range after.IDs(TypeWireframe) {
		w := after.Wireframes[wid]
		for _, sc := range w.Screens {
			var comps, reasons []string
			stale := false
			calls := map[string]bool{}
			bound := map[string]map[string]bool{}
			for _, c := range sc.Components {
				hit := ""
				if c.Kind == "action" && touched[c.IntentID] {
					hit = c.IntentID
					calls[c.IntentID] = true
				}
				if c.Bind != nil && touched[c.Bind.IntentID] {
					hit = c.Bind.IntentID
					if bound[hit] == nil {
						bound[hit] = map[string]bool{}
					}
					bound[hit][c.Bind.Side+"/"+c.Bind.Field] = true
					if changedFields[hit][c.Bind.Side+"/"+c.Bind.Field] {
						reasons = append(reasons, fmt.Sprintf("%s %q: bound field %s changed", c.Kind, c.Label, c.Bind.Field))
					}
				}
				if hit != "" {
					comps = append(comps, c.ID)
					if ioChanged[hit] {
						stale = true
					}
				}
			}
			for id := range calls {
				for _, name := range newInputs[id] {
					if !bound[id]["input/"+name] {
						reasons = append(reasons, fmt.Sprintf("new input %q of %s has no component", name, after.Intents[id].Key))
					}
				}
			}
			if len(comps) == 0 {
				continue
			}
			kind := "references_changed_intent"
			if stale {
				kind = "binds_changed_intent"
				if len(reasons) == 0 {
					reasons = append(reasons, "input/output/errors of a called intent changed")
				}
			}
			rep.Screens = append(rep.Screens, ScreenImpact{WireframeID: wid, ScreenID: sc.ID, ScreenName: sc.Name, ComponentIDs: comps, Kind: kind, Stale: stale, Reasons: reasons})
		}
	}

	// Phases
	for _, pid := range after.IDs(TypePhase) {
		p := after.Phases[pid]
		for _, iid := range p.IntentIDs {
			if touched[iid] {
				rep.Phases = append(rep.Phases, PhaseImpact{PhaseID: pid, Name: p.Name, Kind: "references_changed_intent"})
				break
			}
		}
	}
	rep.ValidationErrorsAfterApply = ValidateAll(after)
	switch {
	case len(rep.ValidationErrorsAfterApply) > 0:
		rep.Severity = "high"
	default:
		for _, s := range rep.Screens {
			if s.Stale {
				rep.Severity = "medium"
			}
		}
		for _, f := range rep.Flows {
			if f.Stale {
				rep.Severity = "medium"
			}
		}
	}
	return rep, after, nil
}

// StaleOps returns derived transition->stale ops for everything the report marks
// stale, computed against the already-applied snapshot.
func StaleOps(after *Snapshot, rep ImpactReport) []Op {
	var ops []Op
	wfStale := map[string]bool{}
	ids := []string{}
	for _, si := range rep.Screens {
		if !si.Stale {
			continue
		}
		w := after.Wireframes[si.WireframeID]
		sc, ok := w.Screen(si.ScreenID)
		if !ok || sc.Status == StatusStale {
			continue
		}
		ops = append(ops, Op{Kind: OpTransition, EntityType: TypeWireframe, EntityID: si.WireframeID,
			Path: "/screens/" + escapeSeg(si.ScreenID) + "/status", Before: MustJSON(sc.Status), After: MustJSON(StatusStale), Derived: true})
		if !wfStale[si.WireframeID] {
			wfStale[si.WireframeID] = true
			ids = append(ids, si.WireframeID)
		}
	}
	sort.Strings(ids)
	for _, wid := range ids {
		w := after.Wireframes[wid]
		if w.Status != StatusStale {
			ops = append(ops, Op{Kind: OpTransition, EntityType: TypeWireframe, EntityID: wid, Path: "/status",
				Before: MustJSON(w.Status), After: MustJSON(StatusStale), Derived: true})
		}
	}
	for _, fi := range rep.Flows {
		f := after.Flows[fi.FlowID]
		if fi.Stale && f != nil && f.Status != StatusStale {
			ops = append(ops, Op{Kind: OpTransition, EntityType: TypeFlow, EntityID: fi.FlowID, Path: "/status",
				Before: MustJSON(f.Status), After: MustJSON(StatusStale), Derived: true})
		}
	}
	return ops
}
