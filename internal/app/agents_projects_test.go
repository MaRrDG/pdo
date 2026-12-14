package app_test

import (
	"strings"
	"testing"

	"pdo/internal/agents"
	"pdo/internal/app"
	"pdo/internal/domain"
	"pdo/internal/export"
	"pdo/internal/realtime"
	"pdo/internal/seed"
	"pdo/internal/seed/seedtest"
	"pdo/internal/store"
)

// checkProposalOps: every op carries the agent's provenance and none of them
// approves, validates or locks.
func checkProposalOps(t *testing.T, agent string, ops []domain.Op) {
	t.Helper()
	for _, op := range ops {
		if op.OriginAgent != agent {
			t.Errorf("%s: op without provenance: %+v", agent, op)
		}
		if op.Kind == domain.OpApprove || op.IsValidateOp() || op.IsLockOp() {
			t.Errorf("%s: decision op in a proposal: %+v", agent, op)
		}
	}
}

// checkApplies: the ops apply cleanly to a copy of HEAD and every flow and
// wireframe still validates.
func checkApplies(t *testing.T, label string, head *domain.Snapshot, ops []domain.Op) *domain.Snapshot {
	t.Helper()
	if errs := domain.ValidateAll(head); len(errs) > 0 {
		t.Fatalf("%s: HEAD already invalid: %v", label, errs)
	}
	before := string(head.CanonicalJSON())
	after, err := domain.Apply(head, domain.ChangeSet{Ops: ops})
	if err != nil {
		t.Fatalf("%s: proposal does not apply to HEAD: %v", label, err)
	}
	if string(head.CanonicalJSON()) != before {
		t.Fatalf("%s: Apply mutated HEAD", label)
	}
	for _, id := range after.IDs(domain.TypeFlow) {
		if errs := domain.ValidateFlow(after.Flows[id], after); len(errs) > 0 {
			t.Errorf("%s: flow %s invalid after apply: %v", label, id, errs)
		}
	}
	for _, id := range after.IDs(domain.TypeWireframe) {
		if errs := domain.ValidateWireframe(after.Wireframes[id], after); len(errs) > 0 {
			t.Errorf("%s: wireframe %s invalid after apply: %v", label, id, errs)
		}
	}
	if errs := domain.ValidateSchema(after); len(errs) > 0 {
		t.Errorf("%s: schema invalid after apply: %v", label, errs)
	}
	return after
}

type agentCase struct {
	agent, instr, branch, reason string
	wantOps                      bool
	wantOutcome                  string // version | change_request (when wantOps)
	wantLine                     string // substring of the streamed lines
}

func demoPrompt(t *testing.T, slug, agent string) string {
	t.Helper()
	e, ok := seed.ForSlug(slug)
	if !ok || e.Demo.Prompts[agent] == "" {
		t.Fatalf("no demo prompt for %s/%s", slug, agent)
	}
	return e.Demo.Prompts[agent]
}

// runCase runs the case as Ana through the app, checks the proposal against
// HEAD, commits it and, for a change request, has Mario approve it: the
// resulting HEAD must still validate.
func runCase(t *testing.T, a *app.App, tc agentCase) *app.AgentOutcome {
	t.Helper()
	ana, mario := pr(t, a, seed.Ana), pr(t, a, seed.Mario)
	head := a.Head()
	out, err := a.RunAgent(ctx, ana, tc.agent, agents.Request{Instruction: tc.instr, BranchID: tc.branch})
	if err != nil {
		t.Fatalf("%s: %v", tc.agent, err)
	}
	if out.Denied {
		t.Fatalf("%s: Ana denied: %s", tc.agent, out.Message)
	}
	lines := strings.Join(out.Proposal.Lines, "\n")
	if tc.wantLine != "" && !strings.Contains(lines, tc.wantLine) {
		t.Errorf("%s: lines miss %q:\n%s", tc.agent, tc.wantLine, lines)
	}
	checkProposalOps(t, tc.agent, out.Proposal.Ops)
	if !tc.wantOps {
		if len(out.Proposal.Ops) != 0 || out.Draft != nil || len(out.Proposal.Ambiguities) == 0 {
			t.Fatalf("%s %q: expected no ops and an ambiguity, got %+v", tc.agent, tc.instr, out.Proposal)
		}
		return out
	}
	if len(out.Proposal.Ops) == 0 || out.Draft == nil {
		t.Fatalf("%s %q: expected a draft, got %+v", tc.agent, tc.instr, out)
	}
	checkProposalOps(t, tc.agent, out.Draft.Ops)
	checkApplies(t, tc.agent+" "+tc.instr, head.Snapshot, out.Proposal.Ops)
	res, err := a.CommitDraft(ana, out.Draft.ID, tc.reason)
	if err != nil {
		t.Fatalf("%s: commit: %v", tc.agent, err)
	}
	if res.Outcome != tc.wantOutcome {
		t.Fatalf("%s: outcome %s, want %s (%s)", tc.agent, res.Outcome, tc.wantOutcome, res.Message)
	}
	if res.CR != nil {
		cr := a.ChangeRequest(res.CR.ID)
		if cr.ViaAgent != tc.agent || cr.Notes == nil || cr.Notes.Summary == "" {
			t.Fatalf("%s: CR without agent provenance or governance notes: %+v", tc.agent, cr)
		}
		if _, _, err := a.DecideChangeRequest(mario, cr.ID, cr.BaseNumber, "approve", ""); err != nil {
			t.Fatalf("%s: approve %s: %v", tc.agent, cr.ID, err)
		}
	}
	if a.Head().Number != head.Number+1 {
		t.Fatalf("%s: HEAD v%d, want v%d", tc.agent, a.Head().Number, head.Number+1)
	}
	if errs := domain.ValidateAll(a.Head().Snapshot); len(errs) > 0 {
		t.Fatalf("%s: new HEAD invalid: %v", tc.agent, errs)
	}
	return out
}

// Every proposing agent in the Acme seed, run as Ana (Designer).
func TestScriptedAgentsPerProject(t *testing.T) {
	cases := map[string][]agentCase{
		seed.Slug: {
			{agent: "discovery-plan", instr: demoPrompt(t, seed.Slug, "discovery-plan"), reason: "Event sign-ups (REQ-010)", wantOps: true, wantOutcome: "change_request", wantLine: "REQ-010"},
			{agent: "intents-bpmn", instr: demoPrompt(t, seed.Slug, "intents-bpmn"), branch: "br_posts", reason: "Longer posts", wantOps: true, wantOutcome: "change_request", wantLine: "social.post.create"},
			{agent: "wireframe", instr: demoPrompt(t, seed.Slug, "wireframe"), branch: "br_posts", wantLine: "No stale screens found."},
		},
	}
	for slug, list := range cases {
		e, _ := seed.ForSlug(slug)
		for _, tc := range list {
			t.Run(slug+"/"+tc.agent+"/"+tc.instr, func(t *testing.T) {
				a := app.New(store.NewMemory(e.Build()), realtime.NewBus())
				runCase(t, a, tc)
				// Same request, same output: scripted agents are deterministic.
				b := app.New(store.NewMemory(e.Build()), realtime.NewBus())
				o1, _ := b.RunAgent(ctx, pr(t, b, seed.Ana), tc.agent, agents.Request{Instruction: tc.instr, BranchID: tc.branch})
				o2, _ := b.RunAgent(ctx, pr(t, b, seed.Ana), tc.agent, agents.Request{Instruction: tc.instr, BranchID: tc.branch})
				if string(domain.MustJSON(o1.Proposal)) != string(domain.MustJSON(o2.Proposal)) {
					t.Fatal("scripted output is not deterministic")
				}
			})
		}
	}
}

// The demo chain in a second (test-only) project with its own App: the
// Client viewer is denied at every proposing agent, then a change request
// with governance notes, approval, regeneration, sign-off and an export
// review, none of which touches Acme.
func TestAgentsChainInSecondProject(t *testing.T) {
	seedtest.Register()
	acme := newApp(t)
	a := app.New(store.NewMemory(seedtest.Build()), realtime.NewBus())
	mario, ana, client := pr(t, a, seed.Mario), pr(t, a, seed.Ana), pr(t, a, seed.Client)
	for _, name := range []string{"discovery-plan", "intents-bpmn", "wireframe"} {
		out, err := a.RunAgent(ctx, client, name, agents.Request{Instruction: demoPrompt(t, seedtest.Slug, name), BranchID: "br_posts"})
		if err != nil {
			t.Fatal(err)
		}
		if !out.Denied || out.Draft != nil || len(out.Proposal.Ops) != 0 {
			t.Fatalf("client ran %s: %+v", name, out)
		}
	}
	if a.Head().Number != 3 || len(a.ChangeRequests()) != 0 {
		t.Fatal("client agent runs wrote something")
	}

	// Intents: longer posts on the locked create intent -> CR with notes.
	out, err := a.RunAgent(ctx, ana, "intents-bpmn", agents.Request{Instruction: demoPrompt(t, seedtest.Slug, "intents-bpmn"), BranchID: "br_posts"})
	if err != nil || out.Draft == nil {
		t.Fatalf("intents: %v %+v", err, out)
	}
	res, err := a.CommitDraft(ana, out.Draft.ID, "Longer posts")
	if err != nil || res.CR == nil {
		t.Fatalf("commit: %v %+v", err, res)
	}
	n := a.ChangeRequest(res.CR.ID).Notes
	if n == nil || !strings.Contains(n.Summary, "social.post.create") || !strings.Contains(n.TraceExplanation, "REQ-004") {
		t.Fatalf("governance notes: %+v", n)
	}
	if _, _, err := a.DecideChangeRequest(mario, res.CR.ID, res.CR.BaseNumber, "approve", ""); err != nil {
		t.Fatal(err)
	}
	// Regenerate the stale screens, sign off the wireframe, export.
	runCase(t, a, agentCase{agent: "wireframe", instr: demoPrompt(t, seedtest.Slug, "wireframe"), branch: "br_posts", reason: "Regenerate", wantOps: true, wantOutcome: "version"})
	if r, err := a.Validate(mario, domain.TypeWireframe, "wf_posts", "Signed off"); err != nil || r.Outcome != "version" {
		t.Fatalf("validate: %v %+v", err, r)
	}
	ex, err := a.Export(ctx, mario, export.DraftJSON{})
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if rv := ex.Review; rv == nil || len(rv.ReleaseNotes) == 0 || !strings.Contains(strings.Join(rv.ReleaseNotes, "\n"), "Longer posts") {
		t.Fatalf("export review: %+v", ex.Review)
	}
	if ex.Package.Project.ID != seedtest.ProjectID || ex.Package.Baseline.ContentHash != a.Input().ContentHash {
		t.Fatalf("export package project = %+v", ex.Package.Project)
	}
	// Every version is a valid Diff/Apply step.
	vs := a.Versions()
	for i := 1; i < len(vs); i++ {
		got, err := domain.Apply(vs[i-1].Snapshot, vs[i].ChangeSet)
		if err != nil || string(got.CanonicalJSON()) != string(vs[i].Snapshot.CanonicalJSON()) {
			t.Fatalf("v%d changeset does not reproduce snapshot: %v", i, err)
		}
	}
	if acme.Head().Number != 3 || len(acme.ChangeRequests()) != 0 {
		t.Fatal("the second project's chain touched Acme")
	}
}

// An unknown project (not Acme) gets the generic fallback: no ops, one
// ambiguity, nothing borrowed from a seeded project.
func TestScriptedAgentsUnknownProject(t *testing.T) {
	d := seed.Build()
	const pid = "prj_other"
	d.Project.ID, d.Project.Slug, d.Project.Name, d.Project.ClientName = pid, "other", "Other client", "Other S.A."
	d.Input.ProjectID, d.Input.Brief = pid, "Brief: a warehouse wants to track pallets between two depots."
	d.Input.ContentHash = d.Input.ComputeHash()
	for i := range d.Memberships {
		d.Memberships[i].ProjectID = pid
	}
	for _, v := range d.Versions {
		v.ProjectID = pid
	}
	a := app.New(store.NewMemory(d), realtime.NewBus())
	ana := pr(t, a, seed.Ana)
	for _, name := range []string{"discovery-plan", "intents-bpmn", "wireframe"} {
		for _, instr := range []string{seed.DemoPrompt, "Propose a plan for event sign-ups (REQ-010).", "Regenerate stale screens"} {
			out, err := a.RunAgent(ctx, ana, name, agents.Request{Instruction: instr, BranchID: "br_posts"})
			if err != nil {
				t.Fatal(err)
			}
			p := out.Proposal
			lines := strings.Join(p.Lines, "\n")
			if out.Denied || out.Draft != nil || len(p.Ops) != 0 || len(p.Ambiguities) != 1 || len(p.Questions) != 0 ||
				!strings.Contains(p.Ambiguities[0], "no demo script") || strings.Contains(lines, "social.") {
				t.Fatalf("%s %q: expected the generic fallback, got %+v", name, instr, out)
			}
		}
	}
	if a.Head().Number != 3 || len(a.ChangeRequests()) != 0 {
		t.Fatal("fallback wrote something")
	}
	// Governance on a human-made CR: explanation without project-specific notes.
	op := domain.Op{Kind: domain.OpUpdate, EntityType: domain.TypeIntent, EntityID: "int_post_create", Path: "/input/body/constraints/max_length",
		Before: domain.MustJSON(500), After: domain.MustJSON(1000)}
	dr, _, err := a.EditDraft(ana, "", []domain.Op{op})
	if err != nil {
		t.Fatal(err)
	}
	res, err := a.CommitDraft(ana, dr.ID, "Longer posts")
	if err != nil || res.CR == nil {
		t.Fatalf("commit: %v %+v", err, res)
	}
	n := a.ChangeRequest(res.CR.ID).Notes
	if n == nil || n.Summary == "" || strings.Contains(strings.Join(n.RiskNotes, " "), "REQ-004") {
		t.Fatalf("unknown-project governance notes: %+v", n)
	}
}
