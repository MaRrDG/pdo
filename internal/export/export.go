// Package export builds the pdo.package/v0.1 draft package, runs the
// deterministic consistency checks PKG001–PKG010 and hosts the adapters.
package export

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"pdo/internal/domain"
)

const Format = "pdo.package/v0.1"

// Input is everything BuildPackage / Check need (read-only).
type Input struct {
	Project  domain.Project
	Baseline domain.InitialInput // as stored
	Version  *domain.Version     // version to export
	HeadID   string
	Versions []*domain.Version
	CRs      []*domain.ChangeRequest
	Users    map[string]string // id -> name
}

type PkgProject struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Client string `json:"client"`
}

type PkgVersion struct {
	ID          string `json:"id"`
	Number      int    `json:"number"`
	Parent      *int   `json:"parent"`
	ValidatedBy string `json:"validated_by"`
	ContentHash string `json:"content_hash"`
}

type PkgRequirement struct {
	Key  string `json:"key"`
	Text string `json:"text"`
	Kind string `json:"kind"`
}

type PkgBaseline struct {
	InputID      string           `json:"input_id"`
	ContentHash  string           `json:"content_hash"`
	Requirements []PkgRequirement `json:"requirements"`
}

type PkgScope struct {
	Branches []string `json:"branches"`
	Excluded []string `json:"excluded"`
}

type PkgBranch struct {
	Key          string   `json:"key"`
	Name         string   `json:"name"`
	Parent       *string  `json:"parent"`
	Requirements []string `json:"requirements"`
	Assumption   bool     `json:"assumption,omitempty"`
}

type PkgPhase struct {
	Branch       string   `json:"branch"`
	Order        int      `json:"order"`
	Name         string   `json:"name"`
	Goal         string   `json:"goal,omitempty"`
	Intents      []string `json:"intents"`
	ExitCriteria []string `json:"exit_criteria,omitempty"`
	Requirements []string `json:"requirements"`
}

type PkgActorRole struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type PkgIntent struct {
	Key               string                   `json:"key"`
	Name              string                   `json:"name"`
	Branch            string                   `json:"branch"`
	Input             []domain.FieldSpec       `json:"input"`
	Output            []domain.FieldSpec       `json:"output"`
	Errors            []domain.ErrorSpec       `json:"errors"`
	AllowedActorRoles []string                 `json:"allowed_actor_roles"`
	Preconditions     []string                 `json:"preconditions,omitempty"`
	Effects           []domain.StateTransition `json:"effects"`
	Emits             []string                 `json:"emits"`
	Requirements      []string                 `json:"requirements"`
}

type PkgLane struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	ActorRole string `json:"actor_role"`
}

type PkgNode struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Label      string `json:"label"`
	Lane       string `json:"lane,omitempty"`
	Intent     string `json:"intent,omitempty"`
	ErrorCode  string `json:"error_code,omitempty"`
	AttachedTo string `json:"attached_to,omitempty"`
	Timer      string `json:"timer,omitempty"`
}

type PkgFlow struct {
	Key          string        `json:"key"`
	Name         string        `json:"name"`
	Branch       string        `json:"branch"`
	Lanes        []PkgLane     `json:"lanes"`
	Nodes        []PkgNode     `json:"nodes"`
	Edges        []domain.Edge `json:"edges"`
	Requirements []string      `json:"requirements"`
}

type PkgComponent struct {
	ID         string            `json:"id"`
	Kind       string            `json:"kind"`
	Label      string            `json:"label"`
	Hint       string            `json:"hint,omitempty"`
	Bind       string            `json:"bind,omitempty"` // intent.side.field
	Intent     string            `json:"intent,omitempty"`
	ActorRoles []string          `json:"actor_roles,omitempty"`
	OnSuccess  string            `json:"on_success,omitempty"`
	OnError    map[string]string `json:"on_error,omitempty"`
	Target     string            `json:"target,omitempty"`
}

type PkgScreen struct {
	Key        string         `json:"key"`
	Name       string         `json:"name"`
	ActorRoles []string       `json:"actor_roles"`
	FlowNodes  []string       `json:"flow_nodes,omitempty"`
	Components []PkgComponent `json:"components"`
	States     []string       `json:"states"`
}

type PkgJourney struct {
	Name  string   `json:"name"`
	Flow  string   `json:"flow"`
	Steps []string `json:"steps"`
}

type PkgWireframe struct {
	Key          string       `json:"key"`
	Branch       string       `json:"branch"`
	Screens      []PkgScreen  `json:"screens"`
	Journeys     []PkgJourney `json:"journeys"`
	Requirements []string     `json:"requirements"`
}

type PkgHistVersion struct {
	Number        int    `json:"number"`
	Reason        string `json:"reason"`
	Author        string `json:"author"`
	Origin        string `json:"origin"`
	ChangeRequest string `json:"change_request,omitempty"`
	ViaAgent      string `json:"via_agent,omitempty"`
}

type PkgHistCR struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
	RequestedBy string `json:"requested_by"`
	ViaAgent    string `json:"via_agent,omitempty"`
	DecidedBy   string `json:"decided_by,omitempty"`
	DiffSummary string `json:"diff_summary"`
}

type PkgHistory struct {
	Versions       []PkgHistVersion `json:"versions"`
	ChangeRequests []PkgHistCR      `json:"change_requests"`
}

type CheckResult struct {
	Code     string   `json:"code"`
	Title    string   `json:"title"`
	Severity string   `json:"severity"` // blocking | warning
	Status   string   `json:"status"`   // pass | fail | warn
	Details  []string `json:"details,omitempty"`
}

type PkgChecks struct {
	Passed  bool          `json:"passed"`
	Results []CheckResult `json:"results"`
}

// DraftPackage is the pdo.package/v0.1 document.
type DraftPackage struct {
	Format      string            `json:"format"`
	GeneratedAt string            `json:"generated_at"`
	Project     PkgProject        `json:"project"`
	Version     PkgVersion        `json:"version"`
	Baseline    PkgBaseline       `json:"baseline"`
	Scope       PkgScope          `json:"scope"`
	Branches    []PkgBranch       `json:"branches"`
	Phases      []PkgPhase        `json:"phases"`
	ActorRoles  []PkgActorRole    `json:"actor_roles"`
	Intents     []PkgIntent       `json:"intents"`
	Flows       []PkgFlow         `json:"flows"`
	Wireframes  []PkgWireframe    `json:"wireframes"`
	History     PkgHistory        `json:"history"`
	Checks      PkgChecks         `json:"checks"`
	IDs         map[string]string `json:"_ids"`
}

// Scope returns the in-scope branch ids: top-level branches whose plan is
// validated, plus all their sub-branches. Others are excluded (info).
func Scope(s *domain.Snapshot) (in map[string]bool, excluded []string) {
	in = map[string]bool{}
	for _, b := range s.SortedBranches() {
		top := s.Branches[s.TopBranch(b.ID)]
		if top != nil && top.Status == domain.StatusValidated {
			in[b.ID] = true
		} else if b.ParentID == "" {
			excluded = append(excluded, b.Key)
		}
	}
	return in, excluded
}

func reqKeys(s *domain.Snapshot, t domain.TraceLink) []string {
	out := []string{}
	for _, id := range t.RequirementIDs {
		if r, ok := s.Requirements[id]; ok {
			out = append(out, r.Key)
		} else {
			out = append(out, id)
		}
	}
	return out
}

func roleKeys(s *domain.Snapshot, ids []string) []string {
	out := []string{}
	for _, id := range ids {
		if r, ok := s.ActorRoles[id]; ok {
			out = append(out, r.Key)
		} else {
			out = append(out, id)
		}
	}
	return out
}

func intentKey(s *domain.Snapshot, id string) string {
	if it, ok := s.Intents[id]; ok {
		return it.Key
	}
	return id
}

func screenKey(w *domain.Wireframe, id string) string {
	if sc, ok := w.Screen(id); ok {
		return sc.Key
	}
	return id
}

func validatedBy(in Input) string {
	for i := len(in.Versions) - 1; i >= 0; i-- {
		v := in.Versions[i]
		if v.Number > in.Version.Number {
			continue
		}
		for _, op := range v.ChangeSet.Ops {
			if op.IsValidateOp() {
				return in.Users[v.Author]
			}
		}
	}
	return ""
}

// BuildPackage builds the package for in.Version (only validated artefacts of
// in-scope branches are included) and attaches the check results.
func BuildPackage(in Input) DraftPackage {
	s := in.Version.Snapshot
	scope, excluded := Scope(s)
	V := domain.StatusValidated
	pkg := DraftPackage{
		Format:      Format,
		GeneratedAt: in.Version.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
		Project:     PkgProject{ID: in.Project.ID, Name: in.Project.Name, Client: in.Project.ClientName},
		Version:     PkgVersion{ID: in.Version.ID, Number: in.Version.Number, ValidatedBy: validatedBy(in), ContentHash: s.Hash()},
		Baseline:    PkgBaseline{InputID: in.Baseline.ID, ContentHash: in.Baseline.ContentHash, Requirements: []PkgRequirement{}},
		Scope:       PkgScope{Branches: []string{}, Excluded: excluded},
		Branches:    []PkgBranch{}, Phases: []PkgPhase{}, ActorRoles: []PkgActorRole{}, Intents: []PkgIntent{},
		Flows: []PkgFlow{}, Wireframes: []PkgWireframe{}, IDs: map[string]string{},
	}
	if pkg.Scope.Excluded == nil {
		pkg.Scope.Excluded = []string{}
	}
	if in.Version.ParentID != "" {
		for _, v := range in.Versions {
			if v.ID == in.Version.ParentID {
				n := v.Number
				pkg.Version.Parent = &n
			}
		}
	}
	for _, id := range s.IDs(domain.TypeRequirement) {
		r := s.Requirements[id]
		if r.Status == domain.StatusAccepted {
			pkg.Baseline.Requirements = append(pkg.Baseline.Requirements, PkgRequirement{Key: r.Key, Text: r.Text, Kind: r.Kind})
			pkg.IDs[r.Key] = r.ID
		}
	}
	sort.Slice(pkg.Baseline.Requirements, func(i, j int) bool { return pkg.Baseline.Requirements[i].Key < pkg.Baseline.Requirements[j].Key })
	for _, b := range s.SortedBranches() {
		if !scope[b.ID] || b.Status != V {
			continue
		}
		pkg.Scope.Branches = append(pkg.Scope.Branches, b.Key)
		pb := PkgBranch{Key: b.Key, Name: b.Name, Requirements: reqKeys(s, b.Trace), Assumption: b.Trace.Assumption}
		if p, ok := s.Branches[b.ParentID]; ok {
			k := p.Key
			pb.Parent = &k
		}
		pkg.Branches = append(pkg.Branches, pb)
		pkg.IDs[b.Key] = b.ID
		var phases []*domain.Phase
		for _, ph := range s.Phases {
			if ph.BranchID == b.ID && ph.Status == V {
				phases = append(phases, ph)
			}
		}
		sort.Slice(phases, func(i, j int) bool { return phases[i].Order < phases[j].Order })
		for _, ph := range phases {
			pp := PkgPhase{Branch: b.Key, Order: ph.Order, Name: ph.Name, Goal: ph.Goal, Intents: []string{}, ExitCriteria: ph.ExitCriteria, Requirements: reqKeys(s, ph.Trace)}
			for _, iid := range ph.IntentIDs {
				pp.Intents = append(pp.Intents, intentKey(s, iid))
			}
			pkg.Phases = append(pkg.Phases, pp)
		}
	}
	for _, id := range s.IDs(domain.TypeActorRole) {
		a := s.ActorRoles[id]
		pkg.ActorRoles = append(pkg.ActorRoles, PkgActorRole{Key: a.Key, Name: a.Name})
		pkg.IDs[a.Key] = a.ID
	}
	for _, id := range s.IDs(domain.TypeIntent) {
		it := s.Intents[id]
		if !scope[it.BranchID] || it.Status != V {
			continue
		}
		pkg.Intents = append(pkg.Intents, PkgIntent{Key: it.Key, Name: it.Name, Branch: s.Branches[it.BranchID].Key,
			Input: nz(it.Input), Output: nz(it.Output), Errors: nz(it.Errors), AllowedActorRoles: roleKeys(s, it.AllowedActorRoles),
			Preconditions: it.Preconditions, Effects: nz(it.Effects), Emits: nz(it.Emits), Requirements: reqKeys(s, it.Trace)})
		pkg.IDs[it.Key] = it.ID
	}
	for _, id := range s.IDs(domain.TypeFlow) {
		f := s.Flows[id]
		if !scope[f.BranchID] || f.Status != V {
			continue
		}
		pf := PkgFlow{Key: f.Key, Name: f.Name, Branch: s.Branches[f.BranchID].Key, Edges: nz(f.Edges), Requirements: reqKeys(s, f.Trace)}
		for _, l := range f.Lanes {
			pf.Lanes = append(pf.Lanes, PkgLane{ID: l.ID, Name: l.Name, ActorRole: roleKeys(s, []string{l.ActorRoleID})[0]})
		}
		for _, n := range f.Nodes {
			pn := PkgNode{ID: n.ID, Type: n.Type, Label: n.Label, Lane: n.LaneID, ErrorCode: n.ErrorCode, AttachedTo: n.AttachedTo, Timer: n.Timer}
			if n.IntentID != "" {
				pn.Intent = intentKey(s, n.IntentID)
			}
			pf.Nodes = append(pf.Nodes, pn)
		}
		pkg.Flows = append(pkg.Flows, pf)
		pkg.IDs[f.Key] = f.ID
	}
	for _, id := range s.IDs(domain.TypeWireframe) {
		w := s.Wireframes[id]
		if !scope[w.BranchID] || w.Status != V {
			continue
		}
		pw := PkgWireframe{Key: w.Key, Branch: s.Branches[w.BranchID].Key, Screens: []PkgScreen{}, Journeys: []PkgJourney{}, Requirements: reqKeys(s, w.Trace)}
		for _, sc := range w.Screens {
			ps := PkgScreen{Key: sc.Key, Name: sc.Name, ActorRoles: roleKeys(s, sc.ActorRoleIDs), FlowNodes: sc.FlowNodeIDs, States: sc.States, Components: []PkgComponent{}}
			for _, c := range sc.Components {
				pc := PkgComponent{ID: c.ID, Kind: c.Kind, Label: c.Label, Hint: c.Hint, ActorRoles: roleKeys(s, c.ActorRoleIDs)}
				if len(pc.ActorRoles) == 0 {
					pc.ActorRoles = nil
				}
				if c.Bind != nil {
					pc.Bind = intentKey(s, c.Bind.IntentID) + "." + c.Bind.Side + "." + c.Bind.Field
				}
				if c.IntentID != "" {
					pc.Intent = intentKey(s, c.IntentID)
				}
				if c.OnSuccess != "" {
					pc.OnSuccess = screenKey(w, c.OnSuccess)
				}
				if c.Target != "" {
					pc.Target = screenKey(w, c.Target)
				}
				if len(c.OnError) > 0 {
					pc.OnError = map[string]string{}
					for k, v := range c.OnError {
						pc.OnError[k] = screenKey(w, v)
					}
				}
				ps.Components = append(ps.Components, pc)
			}
			pw.Screens = append(pw.Screens, ps)
		}
		for _, jn := range w.Journeys {
			pj := PkgJourney{Name: jn.Name, Steps: []string{}}
			if f, ok := s.Flows[jn.FlowID]; ok {
				pj.Flow = f.Key
			}
			for _, st := range jn.Steps {
				pj.Steps = append(pj.Steps, screenKey(w, st))
			}
			pw.Journeys = append(pw.Journeys, pj)
		}
		pkg.Wireframes = append(pkg.Wireframes, pw)
		pkg.IDs[w.Key] = w.ID
	}
	for _, v := range in.Versions {
		if v.Number > in.Version.Number {
			continue
		}
		hv := PkgHistVersion{Number: v.Number, Reason: v.Reason, Author: in.Users[v.Author], Origin: v.Origin, ChangeRequest: v.ChangeRequestID, ViaAgent: v.ViaAgent}
		pkg.History.Versions = append(pkg.History.Versions, hv)
	}
	pkg.History.ChangeRequests = []PkgHistCR{}
	for _, c := range in.CRs {
		h := PkgHistCR{ID: c.ID, Status: c.Status, Reason: c.Reason, RequestedBy: in.Users[c.RequestedBy], ViaAgent: c.ViaAgent, DiffSummary: DiffSummary(in.Version.Snapshot, c.ChangeSet)}
		for _, d := range c.Decisions {
			h.DecidedBy = in.Users[d.By]
		}
		pkg.History.ChangeRequests = append(pkg.History.ChangeRequests, h)
	}
	results := Check(in)
	pkg.Checks = PkgChecks{Passed: Passed(results), Results: results}
	return pkg
}

func nz[T any](l []T) []T {
	if l == nil {
		return []T{}
	}
	return l
}

// DiffSummary renders a changeset as one line per op.
func DiffSummary(s *domain.Snapshot, cs domain.ChangeSet) string {
	var parts []string
	for _, op := range cs.Ops {
		if op.Derived {
			continue
		}
		p := fmt.Sprintf("%s %s %s%s", op.Kind, op.EntityType, s.EntityKey(op.EntityType, op.EntityID), op.Path)
		if op.Kind == domain.OpUpdate || op.Kind == domain.OpTransition {
			p += " " + domain.Short(op.Before) + " → " + domain.Short(op.After)
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "; ")
}

// Passed reports whether no blocking check failed.
func Passed(rs []CheckResult) bool {
	for _, r := range rs {
		if r.Severity == "blocking" && r.Status == "fail" {
			return false
		}
	}
	return true
}

// Check runs PKG001–PKG010 deterministically.
func Check(in Input) []CheckResult {
	s := in.Version.Snapshot
	scope, excluded := Scope(s)
	V := domain.StatusValidated
	var out []CheckResult
	res := func(code, title, sev string, details []string) {
		st := "pass"
		if len(details) > 0 {
			if sev == "blocking" {
				st = "fail"
			} else {
				st = "warn"
			}
		}
		out = append(out, CheckResult{Code: code, Title: title, Severity: sev, Status: st, Details: details})
	}
	// PKG001
	var d []string
	if in.Version.ID != in.HeadID {
		d = append(d, fmt.Sprintf("v%d is not HEAD", in.Version.Number))
	}
	if len(scope) == 0 {
		d = append(d, "no branch has a validated plan: nothing in scope")
	}
	res("PKG001", "Version is HEAD and has a validated scope", "blocking", d)
	// PKG002
	d = nil
	if !in.Baseline.Verify() {
		d = append(d, "stored InitialInput hash does not match its content")
	}
	res("PKG002", "Baseline hash matches the stored InitialInput", "blocking", d)
	// PKG003
	d = nil
	trace := func(kind, key string, t domain.TraceLink) {
		if len(t.RequirementIDs) == 0 && !t.Assumption {
			d = append(d, kind+" "+key+" has no requirement and is not flagged assumption")
		}
	}
	for _, b := range s.SortedBranches() {
		if scope[b.ID] {
			trace("branch", b.Key, b.Trace)
		}
	}
	for _, id := range s.IDs(domain.TypeIntent) {
		if it := s.Intents[id]; scope[it.BranchID] {
			trace("intent", it.Key, it.Trace)
		}
	}
	for _, id := range s.IDs(domain.TypeFlow) {
		if f := s.Flows[id]; scope[f.BranchID] {
			trace("flow", f.Key, f.Trace)
		}
	}
	res("PKG003", "Every artefact traces to a requirement (or is an assumption)", "warning", d)
	// PKG004
	d = nil
	keys := map[string]bool{}
	for _, id := range s.IDs(domain.TypeIntent) {
		k := s.Intents[id].Key
		if keys[k] {
			d = append(d, "duplicate intent key "+k)
		}
		keys[k] = true
	}
	for _, id := range s.IDs(domain.TypePhase) {
		for _, iid := range s.Phases[id].IntentIDs {
			if _, ok := s.Intents[iid]; !ok {
				d = append(d, "phase "+s.EntityKey(domain.TypePhase, id)+" → unknown intent "+iid)
			}
		}
	}
	for _, id := range s.IDs(domain.TypeFlow) {
		for _, n := range s.Flows[id].Nodes {
			if n.IntentID != "" {
				if _, ok := s.Intents[n.IntentID]; !ok {
					d = append(d, "flow node "+n.ID+" → unknown intent "+n.IntentID)
				}
			}
		}
	}
	for _, id := range s.IDs(domain.TypeWireframe) {
		for _, sc := range s.Wireframes[id].Screens {
			for _, c := range sc.Components {
				ref := c.IntentID
				if c.Bind != nil {
					ref = c.Bind.IntentID
				}
				if ref != "" {
					if _, ok := s.Intents[ref]; !ok {
						d = append(d, "component "+c.ID+" → unknown intent "+ref)
					}
				}
			}
		}
	}
	res("PKG004", "Intent keys unique, every reference resolves", "blocking", d)
	// PKG005 / PKG006
	d = nil
	for _, id := range s.IDs(domain.TypeFlow) {
		if f := s.Flows[id]; scope[f.BranchID] {
			for _, e := range domain.ValidateFlow(f, s) {
				d = append(d, e.Error())
			}
		}
	}
	res("PKG005", "ValidateFlow passes for every flow", "blocking", d)
	d = nil
	for _, id := range s.IDs(domain.TypeWireframe) {
		if w := s.Wireframes[id]; scope[w.BranchID] {
			for _, e := range domain.ValidateWireframe(w, s) {
				d = append(d, e.Error())
			}
		}
	}
	res("PKG006", "ValidateWireframe passes for every wireframe", "blocking", d)
	// PKG007
	d = nil
	inFlow, inAction := map[string]bool{}, map[string]bool{}
	for _, f := range s.Flows {
		for _, n := range f.Nodes {
			inFlow[n.IntentID] = true
		}
	}
	for _, w := range s.Wireframes {
		for _, sc := range w.Screens {
			for _, c := range sc.Components {
				if c.Kind == "action" {
					inAction[c.IntentID] = true
				}
			}
		}
	}
	for _, id := range s.IDs(domain.TypeIntent) {
		it := s.Intents[id]
		if !scope[it.BranchID] || it.Internal {
			continue
		}
		var miss []string
		if !inFlow[id] {
			miss = append(miss, "no flow")
		}
		if !inAction[id] {
			miss = append(miss, "no screen action")
		}
		if len(miss) > 0 {
			d = append(d, it.Key+": "+strings.Join(miss, ", "))
		}
	}
	res("PKG007", "Every intent is used by a flow and a screen action", "warning", d)
	// PKG008
	d = nil
	notValidated := func(kind, key string, st domain.Status) {
		if st != V {
			d = append(d, fmt.Sprintf("%s %s is %s", kind, key, st))
		}
	}
	for _, b := range s.SortedBranches() {
		if scope[b.ID] {
			notValidated("branch", b.Key, b.Status)
		}
	}
	for _, id := range s.IDs(domain.TypePhase) {
		if p := s.Phases[id]; scope[p.BranchID] {
			notValidated("phase", s.EntityKey(domain.TypePhase, id), p.Status)
		}
	}
	for _, id := range s.IDs(domain.TypeIntent) {
		if it := s.Intents[id]; scope[it.BranchID] {
			notValidated("intent", it.Key, it.Status)
		}
	}
	for _, id := range s.IDs(domain.TypeFlow) {
		if f := s.Flows[id]; scope[f.BranchID] {
			notValidated("flow", f.Key, f.Status)
		}
	}
	for _, id := range s.IDs(domain.TypeWireframe) {
		if w := s.Wireframes[id]; scope[w.BranchID] {
			notValidated("wireframe", w.Key, w.Status)
			for _, sc := range w.Screens {
				if sc.Status == domain.StatusStale || sc.Status == domain.StatusProposed {
					d = append(d, fmt.Sprintf("screen %s is %s", sc.Name, sc.Status))
				}
			}
		}
	}
	res("PKG008", "No artefact in scope is proposed, stale or not yet validated", "blocking", d)
	// PKG009
	d = nil
	for _, c := range in.CRs {
		if c.Status != domain.CRProposed && c.Status != domain.CRConflicted {
			continue
		}
		for _, op := range c.ChangeSet.Ops {
			t := domain.ResolveTarget(op, s)
			if t.ProjectLevel || scope[t.BranchID] {
				d = append(d, c.ID+" ("+c.Status+") targets "+t.Key)
				break
			}
		}
	}
	res("PKG009", "No open change request targets this version", "warning", d)
	// PKG010
	d = nil
	covered := map[string]bool{}
	for _, it := range s.Intents {
		for _, r := range it.Trace.RequirementIDs {
			covered[r] = true
		}
	}
	inScopeReq := map[string]bool{}
	for _, b := range s.Branches {
		if scope[b.ID] {
			for _, r := range b.Trace.RequirementIDs {
				inScopeReq[r] = true
			}
		}
	}
	for _, id := range s.IDs(domain.TypeRequirement) {
		r := s.Requirements[id]
		if r.Kind == "functional" && inScopeReq[id] && !covered[id] {
			d = append(d, r.Key+" \""+r.Text+"\" has no intent")
		}
	}
	res("PKG010", "Every functional requirement in scope is covered by an intent", "warning", d)
	if len(excluded) > 0 {
		out = append(out, CheckResult{Code: "INFO", Title: "Out of scope (plan not validated): " + strings.Join(excluded, ", "), Severity: "info", Status: "pass"})
	}
	return out
}

// Canonical returns canonical JSON (sorted keys, compact) and its sha256.
func Canonical(pkg DraftPackage) ([]byte, string, error) {
	b, err := json.Marshal(pkg)
	if err != nil {
		return nil, "", err
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, "", err
	}
	c, err := json.Marshal(v)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(c)
	return c, "sha256:" + hex.EncodeToString(sum[:]), nil
}

// Artifact is what an adapter produces.
type Artifact struct {
	Adapter                  string `json:"adapter"`
	ContractVersion          string `json:"contract_version"`
	ContentType              string `json:"content_type"`
	Hash                     string `json:"hash"`
	Bytes                    []byte `json:"-"`
	UnverifiedTargetContract bool   `json:"unverified_target_contract,omitempty"`
}

// Adapter exports a DraftPackage to a target.
type Adapter interface {
	Name() string
	ContractVersion() string
	Export(ctx context.Context, pkg DraftPackage) (Artifact, error)
}

// DraftJSON emits the package as indented canonical JSON.
type DraftJSON struct{}

func (DraftJSON) Name() string            { return "draft-json" }
func (DraftJSON) ContractVersion() string { return Format }
func (DraftJSON) Export(_ context.Context, pkg DraftPackage) (Artifact, error) {
	c, h, err := Canonical(pkg)
	if err != nil {
		return Artifact{}, err
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, c, "", "  "); err != nil {
		return Artifact{}, err
	}
	return Artifact{Adapter: "draft-json", ContractVersion: Format, ContentType: "application/json", Hash: h, Bytes: buf.Bytes()}, nil
}

// Ymirr is a STUB: the ymirr ingestion contract is undefined (assumption A1).
// It returns the draft package unchanged and flags the target contract unverified.
type Ymirr struct{}

func (Ymirr) Name() string            { return "ymirr" }
func (Ymirr) ContractVersion() string { return "ymirr/UNDEFINED" }
func (Ymirr) Export(ctx context.Context, pkg DraftPackage) (Artifact, error) {
	a, err := DraftJSON{}.Export(ctx, pkg)
	a.Adapter = "ymirr"
	a.ContractVersion = "ymirr/UNDEFINED"
	a.UnverifiedTargetContract = true
	return a, err
}
