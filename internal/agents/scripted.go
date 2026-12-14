package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"pdo/internal/domain"
	"pdo/internal/policy"
)

const politeNote = "Scripted demo agent: in this proof of concept I only understand the demo requests. A real deployment would call Claude with the same permission-filtered context."

// ---------------------------------------------------------------- Discovery

type Discovery struct{ base }

func (a *Discovery) Name() string { return "discovery-plan" }
func (a *Discovery) Contract() Contract {
	return Contract{Name: a.Name(), Title: "Discovery & Plan agent", Stage: "plan",
		Role:        "Turns v0 (brief, goals) into requirements, branches and a phased plan.",
		Must:        []string{"cite source spans", "tie every branch/phase to a requirement or mark it an assumption", "flag scope that contradicts the goal"},
		MustNot:     []string{"define intents, roles or flows", "mark anything accepted/validated", "change v0 or accepted requirements"},
		Permissions: "read on input and plan; proposals committed under the user's plan rights"}
}
func (a *Discovery) BuildContext(p policy.Principal, s *domain.Snapshot, r Request) (Context, error) {
	return a.filter(p, s, r)
}
func (a *Discovery) Run(ctx context.Context, p policy.Principal, c Context) (Proposal, error) {
	switch projectOf(c) {
	case projectAcme:
		return a.runAcme(ctx, p, c)
	}
	return unscripted(a.Name(), c), nil
}

// runAcme is the Acme Runners script: a phase for event sign-ups (REQ-010).
func (a *Discovery) runAcme(_ context.Context, p policy.Principal, c Context) (Proposal, error) {
	s := c.Snapshot
	instr := strings.ToLower(c.Req.Instruction)
	pr := Proposal{Lines: []string{fmt.Sprintf("Running as %s (agent %s): reading the frozen brief and %d accepted requirements.", c.Req.UserName, a.Name(), len(s.Requirements))}}
	if !strings.Contains(instr, "event") {
		pr.Rationale = "No recognised planning request."
		pr.Ambiguities = []string{politeNote + " Try: \"Propose a plan for event sign-ups (REQ-010).\""}
		pr.Lines = append(pr.Lines, "No change proposed.", pr.Ambiguities[0])
		return pr, nil
	}
	ev := s.BranchByKey("events")
	if ev == nil {
		pr.Ambiguities = []string{"The Events branch is not visible to you; nothing proposed."}
		pr.Lines = append(pr.Lines, pr.Ambiguities[0])
		return pr, nil
	}
	for _, ph := range s.Phases {
		if ph.BranchID == ev.ID {
			pr.Ambiguities = []string{"Events already has a phase; nothing new to propose."}
			pr.Lines = append(pr.Lines, pr.Ambiguities[0])
			return pr, nil
		}
	}
	phase := domain.Phase{ID: "ph_events_later", BranchID: ev.ID, Order: 1, Name: "Later · Event sign-ups", Goal: "Members sign up for club events and races",
		Candidates: []string{"list events", "sign up for event", "cancel sign-up"}, Status: domain.StatusProposed,
		Trace: domain.TraceLink{RequirementIDs: []string{"req_010"}, Assumption: true}, ExitCriteria: []string{"client confirms event sign-ups are in scope"}}
	pr.Ops = []domain.Op{{Kind: domain.OpAdd, EntityType: domain.TypePhase, EntityID: phase.ID, After: domain.MustJSON(phase), OriginAgent: a.Name()}}
	pr.Rationale = "REQ-010 mentions event sign-ups as a later possibility; a proposed (assumption) phase keeps it visible without committing scope."
	pr.Ambiguities = []string{"REQ-010 is an open question: confirm with the client before planning it.", "Do event sign-ups need payment or capacity limits?"}
	pr.Questions = []string{"Should event sign-ups be part of the Q1 MVP (REQ-009)?"}
	pr.Lines = append(pr.Lines,
		"Found open question REQ-010 \"Later we may want event sign-ups\" (source span in v0).",
		"Proposed op: add phase events / Later · Event sign-ups (status proposed, assumption: true, trace REQ-010)",
		"Ambiguity: "+pr.Ambiguities[0],
		"Ambiguity: "+pr.Ambiguities[1],
		"Done. The proposal goes into your draft; Commit runs the policy engine.")
	return pr, nil
}

// ------------------------------------------------------------- Intents/BPMN

type IntentsBPMN struct{ base }

func (a *IntentsBPMN) Name() string { return "intents-bpmn" }
func (a *IntentsBPMN) Contract() Contract {
	return Contract{Name: a.Name(), Title: "Intents & BPMN agent", Stage: "intents",
		Role:        "Extracts intents from an accepted branch, defines actor roles and rules, composes BPMN flows, explains impact.",
		Must:        []string{"follow <branch>.<entity>.<verb>", "reuse existing intents", "every task references an intent", "every gateway branch has a condition"},
		MustNot:     []string{"compute impact itself", "touch other branches unless named", "mark anything validated"},
		Permissions: "read on plan/intents/bpmn for the branch; commit under the user's intents/bpmn rights"}
}
func (a *IntentsBPMN) BuildContext(p policy.Principal, s *domain.Snapshot, r Request) (Context, error) {
	return a.filter(p, s, r)
}
func (a *IntentsBPMN) Run(ctx context.Context, p policy.Principal, c Context) (Proposal, error) {
	switch projectOf(c) {
	case projectAcme:
		return a.runAcme(ctx, p, c)
	}
	return unscripted(a.Name(), c), nil
}

// runAcme is the Acme Runners script: longer posts and one photo.
func (a *IntentsBPMN) runAcme(_ context.Context, p policy.Principal, c Context) (Proposal, error) {
	s := c.Snapshot
	instr := strings.ToLower(c.Req.Instruction)
	branch := "the selected branch"
	if b, ok := s.Branches[c.Req.BranchID]; ok {
		branch = b.Key
	}
	pr := Proposal{Lines: []string{fmt.Sprintf("Running as %s (agent %s): reading %s — %d intents, %d flows visible to you.", c.Req.UserName, a.Name(), branch, len(s.Intents), len(s.Flows))}}
	want1000 := strings.Contains(instr, "1000") || strings.Contains(instr, "1,000")
	wantPhoto := strings.Contains(instr, "photo") || strings.Contains(instr, "image")
	if !want1000 && !wantPhoto {
		pr.Rationale = "No recognised change request."
		pr.Ambiguities = []string{politeNote + " Try: \"Client called: posts should allow up to 1000 characters and one photo.\""}
		pr.Lines = append(pr.Lines, "No change proposed.", pr.Ambiguities[0])
		return pr, nil
	}
	it := s.IntentByKey("social.post.create")
	if it == nil {
		pr.Ambiguities = []string{"Intent social.post.create is not visible to you, so I cannot propose a change to it."}
		pr.Lines = append(pr.Lines, pr.Ambiguities[0])
		return pr, nil
	}
	pr.Lines = append(pr.Lines, fmt.Sprintf("Matched the request to existing intent %s (%s). Reusing it, not creating a new one.", it.Key, reqLabel(s, it.Trace.RequirementIDs)))
	if want1000 {
		body, ok := it.Field("input", "body")
		var cur any
		if ok && body.Constraints != nil {
			cur = body.Constraints["max_length"]
		}
		if fmt.Sprint(cur) == "1000" {
			pr.Lines = append(pr.Lines, "body.max_length is already 1000.")
		} else {
			op := domain.Op{Kind: domain.OpUpdate, EntityType: domain.TypeIntent, EntityID: it.ID, Path: "/input/body/constraints/max_length",
				Before: domain.MustJSON(cur), After: domain.MustJSON(1000), OriginAgent: a.Name()}
			if cur == nil {
				op.Before = nil
			}
			pr.Ops = append(pr.Ops, op)
			pr.Lines = append(pr.Lines, fmt.Sprintf("Proposed op: update intent %s /input/body/constraints/max_length  %s → 1000", it.Key, domain.Short(op.Before)))
		}
	}
	if wantPhoto {
		if _, ok := it.Field("input", "photo"); ok {
			pr.Lines = append(pr.Lines, "Input photo already exists.")
		} else {
			photo := domain.FieldSpec{Name: "photo", Type: "file", Required: false, Constraints: map[string]any{"mime": "image/*", "max_mb": 10}}
			pr.Ops = append(pr.Ops, domain.Op{Kind: domain.OpAdd, EntityType: domain.TypeIntent, EntityID: it.ID, Path: "/input/photo", After: domain.MustJSON(photo), OriginAgent: a.Name()})
			pr.Lines = append(pr.Lines, fmt.Sprintf("Proposed op: add intent %s /input/photo  %s", it.Key, q(photo)))
		}
	}
	pr.Rationale = "Client request (call): longer posts and one optional photo. Errors and actor roles are unchanged, so the publish-post flow stays structurally valid."
	pr.Ambiguities = []string{"\"1000 chars + photo\" stretches REQ-004 \"short text posts\". Confirm with the client and consider recording an addendum to v0."}
	pr.Questions = []string{"Is one photo the maximum, or could posts carry a gallery later?"}
	pr.Lines = append(pr.Lines,
		"Ambiguity: "+pr.Ambiguities[0],
		"Impact is not computed by me: the platform computes it in Go when you commit.",
		"Done. The proposal goes into your draft; Commit runs the policy engine.")
	return pr, nil
}

// ---------------------------------------------------------------- Wireframe

type Wireframe struct{ base }

func (a *Wireframe) Name() string { return "wireframe" }
func (a *Wireframe) Contract() Contract {
	return Contract{Name: a.Name(), Title: "Functional Wireframe agent", Stage: "wireframe",
		Role:        "Generates functional screens (fields, actions, states, journeys) from intents and flows. Not visual design.",
		Must:        []string{"bind every field to an intent field", "cover every intent error", "regenerate only stale screens"},
		MustNot:     []string{"invent fields/actions without an intent", "add colours, typography or layout aesthetics"},
		Permissions: "read on intents/bpmn/wireframe; commit under the user's wireframe rights"}
}
func (a *Wireframe) BuildContext(p policy.Principal, s *domain.Snapshot, r Request) (Context, error) {
	return a.filter(p, s, r)
}
func (a *Wireframe) Run(ctx context.Context, p policy.Principal, c Context) (Proposal, error) {
	switch projectOf(c) {
	case projectAcme:
		return a.runAcme(ctx, p, c)
	}
	return unscripted(a.Name(), c), nil
}

// runAcme is the Acme Runners script: regenerate the stale screens only.
func (a *Wireframe) runAcme(_ context.Context, p policy.Principal, c Context) (Proposal, error) {
	pr := Proposal{Lines: []string{fmt.Sprintf("Running as %s (agent %s): looking for stale screens.", c.Req.UserName, a.Name())}}
	a.regenerateStale(c, &pr)
	if len(pr.Ops) == 0 {
		pr.Rationale = "Nothing to regenerate."
		pr.Ambiguities = append(pr.Ambiguities, "No stale screens found. "+politeNote)
		pr.Lines = append(pr.Lines, "No stale screens found.")
		return pr, nil
	}
	pr.Rationale = "Only stale screens were regenerated from the current intents; no visual design was added."
	pr.Lines = append(pr.Lines, "Done. The proposal goes into your draft; Commit runs the policy engine.")
	return pr, nil
}

// regenerateStale proposes, for every stale screen in the requested branch,
// the components and hints its called intents now need, then moves the
// screen (and a stale wireframe) back to accepted. It is project independent:
// it reads only the intents the screens already call or bind.
func (a *Wireframe) regenerateStale(c Context, pr *Proposal) {
	s := c.Snapshot
	for _, wid := range s.IDs(domain.TypeWireframe) {
		w := s.Wireframes[wid]
		if c.Req.BranchID != "" && !s.IsBranchWithin(w.BranchID, c.Req.BranchID) && !s.IsBranchWithin(c.Req.BranchID, w.BranchID) {
			continue
		}
		stale := 0
		for _, sc := range w.Screens {
			if sc.Status != domain.StatusStale {
				continue
			}
			stale++
			pr.Lines = append(pr.Lines, fmt.Sprintf("Screen %q is stale; regenerating it only.", sc.Name))
			bound := map[string]bool{}
			calls := []string{}
			for _, comp := range sc.Components {
				if comp.Bind != nil {
					bound[comp.Bind.IntentID+"/"+comp.Bind.Side+"/"+comp.Bind.Field] = true
				}
				if comp.Kind == "action" && !domain.Contains(calls, comp.IntentID) {
					calls = append(calls, comp.IntentID)
				}
			}
			base := "/screens/" + sc.ID + "/components/"
			for _, comp := range sc.Components {
				if comp.Bind == nil || comp.Bind.Side != "input" {
					continue
				}
				it, ok := s.Intents[comp.Bind.IntentID]
				if !ok {
					continue
				}
				f, ok := it.Field("input", comp.Bind.Field)
				if !ok || f.Constraints == nil || f.Constraints["max_length"] == nil {
					continue
				}
				hint := fmt.Sprintf("counter 0/%v", f.Constraints["max_length"])
				if comp.Hint != hint {
					pr.Ops = append(pr.Ops, domain.Op{Kind: domain.OpUpdate, EntityType: domain.TypeWireframe, EntityID: w.ID, Path: base + comp.ID + "/hint",
						Before: domain.MustJSON(comp.Hint), After: domain.MustJSON(hint), OriginAgent: a.Name()})
					pr.Lines = append(pr.Lines, fmt.Sprintf("Proposed op: update %s · field %s hint %q → %q", sc.Name, comp.Label, comp.Hint, hint))
				}
			}
			for _, iid := range calls {
				it, ok := s.Intents[iid]
				if !ok {
					pr.Ambiguities = append(pr.Ambiguities, fmt.Sprintf("Screen %s calls an intent you cannot read.", sc.Name))
					continue
				}
				for _, f := range it.Input {
					if bound[iid+"/input/"+f.Name] {
						continue
					}
					comp := domain.Component{ID: "c_" + sc.Key + "_" + f.Name, Kind: "field", Label: f.Name,
						Bind: &domain.Binding{IntentID: iid, Side: "input", Field: f.Name}}
					if f.Type == "file" {
						comp.Label = f.Name + " picker"
						comp.Hint = fmt.Sprintf("optional · %v · max %v MB", f.Constraints["mime"], f.Constraints["max_mb"])
					}
					pr.Ops = append(pr.Ops, domain.Op{Kind: domain.OpAdd, EntityType: domain.TypeWireframe, EntityID: w.ID, Path: base + comp.ID,
						After: domain.MustJSON(comp), OriginAgent: a.Name()})
					pr.Lines = append(pr.Lines, fmt.Sprintf("Proposed op: add %s · field %q bound to %s.input.%s", sc.Name, comp.Label, it.Key, f.Name))
				}
			}
			pr.Ops = append(pr.Ops, domain.Op{Kind: domain.OpTransition, EntityType: domain.TypeWireframe, EntityID: w.ID, Path: "/screens/" + sc.ID + "/status",
				Before: domain.MustJSON(sc.Status), After: domain.MustJSON(domain.StatusAccepted), OriginAgent: a.Name()})
			pr.Lines = append(pr.Lines, fmt.Sprintf("Proposed op: transition screen %s stale → accepted", sc.Name))
		}
		if stale > 0 && w.Status == domain.StatusStale {
			pr.Ops = append(pr.Ops, domain.Op{Kind: domain.OpTransition, EntityType: domain.TypeWireframe, EntityID: w.ID, Path: "/status",
				Before: domain.MustJSON(w.Status), After: domain.MustJSON(domain.StatusAccepted), OriginAgent: a.Name()})
			pr.Lines = append(pr.Lines, fmt.Sprintf("Proposed op: transition wireframe %s stale → accepted", w.Key))
		}
	}
}

// --------------------------------------------------------------- Governance

type Governance struct{ base }

func (a *Governance) Name() string { return "governance" }
func (a *Governance) Contract() Contract {
	return Contract{Name: a.Name(), Title: "Governance, Diff & Approval agent", Stage: "governance",
		Role:        "Explains decisions and prepares approval packages. Never decides.",
		Must:        []string{"use only the facts provided", "point out contradictions with requirements or v0"},
		MustNot:     []string{"approve, reject, validate or lock", "change the changeset", "suggest workarounds that avoid approval"},
		Permissions: "read only; output is optional"}
}
func (a *Governance) BuildContext(p policy.Principal, s *domain.Snapshot, r Request) (Context, error) {
	return a.filter(p, s, r)
}
func (a *Governance) Run(ctx context.Context, p policy.Principal, c Context) (Proposal, error) {
	switch projectOf(c) {
	case projectAcme:
		return a.runAcme(ctx, p, c)
	}
	return a.explain(c, explainHooks{trace: intentTrace}), nil
}

// runAcme explains an Acme Runners change request (REQ-004 "short text posts").
func (a *Governance) runAcme(_ context.Context, p policy.Principal, c Context) (Proposal, error) {
	risks := func(s *domain.Snapshot, cr *domain.ChangeRequest) []string {
		maxUp, addsFile := false, false
		reqs := map[string]bool{}
		for _, op := range cr.ChangeSet.Ops {
			if op.Derived {
				continue
			}
			if strings.HasSuffix(op.Path, "/max_length") {
				var before, after float64
				_ = json.Unmarshal(op.Before, &before)
				_ = json.Unmarshal(op.After, &after)
				maxUp = after > before
			}
			if op.Kind == domain.OpAdd && strings.Contains(string(op.After), `"type":"file"`) {
				addsFile = true
			}
			for _, r := range intentTrace(s, op) {
				reqs[r] = true
			}
		}
		if reqs["req_004"] && (maxUp || addsFile) {
			return []string{"1000 chars + photo stretches 'short text posts' (REQ-004). Confirm with the client and consider recording an addendum to v0."}
		}
		return nil
	}
	return a.explain(c, explainHooks{risks: risks, trace: intentTrace}), nil
}

// explainHooks are the project-specific parts of a governance explanation.
type explainHooks struct {
	risks func(*domain.Snapshot, *domain.ChangeRequest) []string // notes after the stale-screen notes
	trace func(*domain.Snapshot, domain.Op) []string             // requirement ids an op traces to
}

// explain builds the approval notes from code-computed facts only: the
// changeset, the policy reasons and the impact report.
func (a *Governance) explain(c Context, h explainHooks) Proposal {
	cr := c.Req.CR
	if cr == nil {
		return Proposal{Rationale: "no change request given"}
	}
	s := c.Snapshot
	n := &domain.ApprovalNotes{SuggestedReviewers: c.Req.Approvers}
	var parts []string
	reqs := map[string]bool{}
	for _, op := range cr.ChangeSet.Ops {
		if op.Derived {
			continue
		}
		key := s.EntityKey(op.EntityType, op.EntityID)
		parts = append(parts, fmt.Sprintf("%s %s %s", op.Kind, key, op.Path))
		for _, r := range h.trace(s, op) {
			reqs[r] = true
		}
	}
	via := ""
	if cr.ViaAgent != "" {
		via = " (prepared via agent " + cr.ViaAgent + ")"
	}
	n.Summary = fmt.Sprintf("%s asks%s: %s. Reason: %q.", c.Req.UserName, via, strings.Join(parts, "; "), cr.Reason)
	for _, r := range cr.BlockedBy {
		n.WhyBlocked = append(n.WhyBlocked, fmt.Sprintf("%s — %s: %s", r.Code, r.Target, r.Detail))
	}
	risks := h.risks
	for _, si := range cr.Impact.Screens {
		if si.Stale {
			n.RiskNotes = append(n.RiskNotes, fmt.Sprintf("Screen %q will be marked stale and needs regeneration.", si.ScreenName))
		}
	}
	if risks != nil {
		n.RiskNotes = append(n.RiskNotes, risks(s, cr)...)
	}
	var keys []string
	for r := range reqs {
		keys = append(keys, r)
	}
	sort.Strings(keys)
	n.TraceExplanation = "Traces to " + reqLabel(s, keys) + "."
	return Proposal{Approval: n, Rationale: "explanation only; the decision is computed by the policy engine",
		Lines: []string{"Explained " + cr.ID + " from code-computed facts."}}
}

// intentTrace is the requirement trace of the intent an op touches (if any).
func intentTrace(s *domain.Snapshot, op domain.Op) []string {
	if it, ok := s.Intents[op.EntityID]; ok {
		return it.Trace.RequirementIDs
	}
	return nil
}

// ------------------------------------------------------------------- Export

type Exporter struct{ base }

func (a *Exporter) Name() string { return "export" }
func (a *Exporter) Contract() Contract {
	return Contract{Name: a.Name(), Title: "ymirr Export agent", Stage: "export",
		Role:        "Adds a semantic review and release notes on top of the deterministic checks.",
		Must:        []string{"report semantic gaps", "write release notes traced to requirements"},
		MustNot:     []string{"edit artefacts", "clear a blocking check", "export a version that isn't validated"},
		Permissions: "review only; the export itself needs the export permission"}
}
func (a *Exporter) BuildContext(p policy.Principal, s *domain.Snapshot, r Request) (Context, error) {
	return a.filter(p, s, r)
}
func (a *Exporter) Run(_ context.Context, p policy.Principal, c Context) (Proposal, error) {
	s := c.Snapshot
	rv := &ExportReview{Blocking: []string{}, Warnings: []string{}, SemanticFindings: []string{}, ReleaseNotes: []string{}}
	for _, r := range c.Req.Checks {
		switch {
		case r.Status == "fail":
			rv.Blocking = append(rv.Blocking, r.Code+": "+strings.Join(r.Details, "; "))
		case r.Status == "warn":
			rv.Warnings = append(rv.Warnings, r.Code+": "+strings.Join(r.Details, "; "))
		}
	}
	inFlow := map[string]bool{}
	for _, f := range s.Flows {
		for _, n := range f.Nodes {
			inFlow[n.IntentID] = true
		}
	}
	for _, id := range s.IDs(domain.TypeIntent) {
		if it := s.Intents[id]; !inFlow[id] && !it.Internal {
			rv.SemanticFindings = append(rv.SemanticFindings, fmt.Sprintf("Intent %s has no flow; it is only reachable from screens.", it.Key))
		}
	}
	for _, b := range s.SortedBranches() {
		if b.ParentID == "" || b.Status != domain.StatusValidated {
			continue
		}
		hasP1 := false
		for _, ph := range s.Phases {
			if ph.BranchID == b.ID && ph.Order == 1 {
				hasP1 = true
			}
		}
		if !hasP1 {
			rv.SemanticFindings = append(rv.SemanticFindings, fmt.Sprintf("%s branch has no phase 1 scope (planned for a later phase).", b.Name))
		}
	}
	for _, v := range c.Req.Versions {
		if v.Number == 0 {
			continue
		}
		rv.ReleaseNotes = append(rv.ReleaseNotes, fmt.Sprintf("v%d — %s [%s]", v.Number, v.Reason, strings.Join(reqKeysOf(s, v.Trace.RequirementIDs), ", ")))
	}
	return Proposal{Review: rv, Rationale: "semantic review only; cannot clear a blocking check", Lines: []string{"Reviewed the draft package."}}, nil
}

func reqKeysOf(s *domain.Snapshot, ids []string) []string {
	var out []string
	for _, id := range ids {
		if r, ok := s.Requirements[id]; ok {
			out = append(out, r.Key)
		}
	}
	return out
}
