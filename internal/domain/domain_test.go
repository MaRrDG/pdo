package domain_test

import (
	"errors"
	"strings"
	"testing"

	"pdo/internal/domain"
	"pdo/internal/seed"
)

func seedV(t *testing.T, n int) *domain.Snapshot {
	t.Helper()
	return seed.Build().Versions[n].Snapshot
}

// demoChangeSet is the "1000 characters and one photo" proposal.
func demoChangeSet() domain.ChangeSet {
	photo := domain.FieldSpec{Name: "photo", Type: "file", Constraints: map[string]any{"mime": "image/*", "max_mb": 10}}
	return domain.ChangeSet{BaseVersionID: "ver_3", Ops: []domain.Op{
		{Kind: domain.OpUpdate, EntityType: domain.TypeIntent, EntityID: "int_post_create", Path: "/input/body/constraints/max_length",
			Before: domain.MustJSON(500), After: domain.MustJSON(1000)},
		{Kind: domain.OpAdd, EntityType: domain.TypeIntent, EntityID: "int_post_create", Path: "/input/photo", After: domain.MustJSON(photo)},
	}}
}

func TestDiffApplyRoundTripSeed(t *testing.T) {
	d := seed.Build()
	for i := 1; i < len(d.Versions); i++ {
		a, b := d.Versions[i-1].Snapshot, d.Versions[i].Snapshot
		cs := domain.Diff(a, b)
		if len(cs.Ops) == 0 {
			t.Fatalf("v%d->v%d: empty diff", i-1, i)
		}
		got, err := domain.Apply(a, cs)
		if err != nil {
			t.Fatalf("v%d->v%d apply: %v", i-1, i, err)
		}
		if string(got.CanonicalJSON()) != string(b.CanonicalJSON()) {
			t.Fatalf("v%d->v%d: Apply(a, Diff(a,b)) != b", i-1, i)
		}
		// Determinism.
		if string(domain.MustJSON(cs)) != string(domain.MustJSON(domain.Diff(a, b))) {
			t.Fatalf("diff not deterministic")
		}
	}
}

func TestDiffUsesKeyedPaths(t *testing.T) {
	v3 := seedV(t, 3)
	after, err := domain.Apply(v3, demoChangeSet())
	if err != nil {
		t.Fatal(err)
	}
	cs := domain.Diff(v3, after)
	paths := []string{}
	for _, op := range cs.Ops {
		paths = append(paths, op.Kind+" "+op.Path)
	}
	joined := strings.Join(paths, ",")
	if !strings.Contains(joined, "update /input/body/constraints/max_length") || !strings.Contains(joined, "add /input/photo") {
		t.Fatalf("expected keyed paths, got %v", paths)
	}
	back, err := domain.Apply(v3, cs)
	if err != nil || string(back.CanonicalJSON()) != string(after.CanonicalJSON()) {
		t.Fatalf("round trip failed: %v", err)
	}
	// Reverse diff also round-trips.
	rev := domain.Diff(after, v3)
	orig, err := domain.Apply(after, rev)
	if err != nil || string(orig.CanonicalJSON()) != string(v3.CanonicalJSON()) {
		t.Fatalf("reverse round trip failed: %v", err)
	}
}

func TestApplyConflict(t *testing.T) {
	v3 := seedV(t, 3)
	cs := demoChangeSet()
	cs.Ops[0].Before = domain.MustJSON(400)
	if _, err := domain.Apply(v3, cs); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
}

func TestValidateSeedPasses(t *testing.T) {
	for n := 2; n <= 3; n++ {
		s := seedV(t, n)
		if errs := domain.ValidateAll(s); len(errs) > 0 {
			t.Fatalf("v%d: unexpected validation errors: %v", n, errs)
		}
		if errs := domain.ValidateSchema(s); len(errs) > 0 {
			t.Fatalf("v%d: schema errors: %v", n, errs)
		}
	}
}

func TestValidateFlowBroken(t *testing.T) {
	s := seedV(t, 3).Clone()
	f := s.Flows["fl_publish"]
	// Rule 3: put the moderator task in the member lane.
	for i := range f.Nodes {
		if f.Nodes[i].ID == "n_review" {
			f.Nodes[i].LaneID = "ln_member"
		}
		if f.Nodes[i].ID == "n_too_long" {
			f.Nodes[i].ErrorCode = "NOPE" // rule 5
		}
	}
	// Rule 4: drop the default flag.
	for i := range f.Edges {
		if f.Edges[i].ID == "e_4" {
			f.Edges[i].IsDefault = false
			f.Edges[i].Condition = ""
		}
	}
	// Rule 1: an unreachable node; Rule 2: task without intent.
	f.Nodes = append(f.Nodes, domain.Node{ID: "n_orphan", Type: "task", Label: "Orphan", LaneID: "ln_member"})
	rules := map[string]bool{}
	for _, e := range domain.ValidateFlow(f, s) {
		rules[e.Rule] = true
	}
	for _, r := range []string{"FLOW1", "FLOW2", "FLOW3", "FLOW4", "FLOW5"} {
		if !rules[r] {
			t.Errorf("expected rule %s to fail, got %v", r, rules)
		}
	}
}

func TestValidateWireframeBroken(t *testing.T) {
	s := seedV(t, 3).Clone()
	w := s.Wireframes["wf_posts"]
	for i := range w.Screens {
		if w.Screens[i].ID == "scr_compose" {
			c := &w.Screens[i].Components[2]
			delete(c.OnError, "AUTHOR_MUTED")              // WF4
			w.Screens[i].Components[0].Bind.Field = "nope" // WF2
		}
		if w.Screens[i].ID == "scr_feed" {
			w.Screens[i].Components[1].ActorRoleIDs = nil // React now shown to moderators: WF3
		}
	}
	rules := map[string]bool{}
	for _, e := range domain.ValidateWireframe(w, s) {
		rules[e.Rule] = true
	}
	for _, r := range []string{"WF2", "WF3", "WF4"} {
		if !rules[r] {
			t.Errorf("expected rule %s to fail, got %v", r, rules)
		}
	}
}

func TestImpactDemoChangeSet(t *testing.T) {
	v3 := seedV(t, 3)
	rep, after, err := domain.Impact(v3, demoChangeSet())
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Flows) != 1 || rep.Flows[0].FlowID != "fl_publish" || rep.Flows[0].Stale {
		t.Fatalf("expected publish-post referenced and still valid, got %+v", rep.Flows)
	}
	if rep.Flows[0].Kind != "references_changed_intent" || !domain.Contains(rep.Flows[0].NodeIDs, "n_create") {
		t.Fatalf("expected node n_create referenced: %+v", rep.Flows[0])
	}
	var compose *domain.ScreenImpact
	for i := range rep.Screens {
		if rep.Screens[i].ScreenID == "scr_compose" {
			compose = &rep.Screens[i]
		}
		if rep.Screens[i].ScreenID == "scr_feed" || rep.Screens[i].ScreenID == "scr_modq" {
			t.Fatalf("unexpected screen impact %+v", rep.Screens[i])
		}
	}
	if compose == nil || !compose.Stale {
		t.Fatalf("Compose screen must be stale: %+v", rep.Screens)
	}
	txt := strings.Join(compose.Reasons, ";")
	if !strings.Contains(txt, "photo") || !strings.Contains(txt, "body") {
		t.Fatalf("expected body + photo reasons, got %q", txt)
	}
	if rep.Severity != "medium" || len(rep.ValidationErrorsAfterApply) != 0 {
		t.Fatalf("severity %s errs %v", rep.Severity, rep.ValidationErrorsAfterApply)
	}
	stale := domain.StaleOps(after, rep)
	if len(stale) != 2 {
		t.Fatalf("expected screen+wireframe stale ops, got %+v", stale)
	}
	final, err := domain.Apply(after, domain.ChangeSet{Ops: stale})
	if err != nil {
		t.Fatal(err)
	}
	sc, _ := final.Wireframes["wf_posts"].Screen("scr_compose")
	if sc.Status != domain.StatusStale || final.Wireframes["wf_posts"].Status != domain.StatusStale {
		t.Fatalf("compose not stale after derived ops")
	}
	if final.Intents["int_post_create"].Status != domain.StatusValidated || final.Flows["fl_publish"].Status != domain.StatusValidated {
		t.Fatalf("intent/flow must stay validated")
	}
}

func TestInitialInputHash(t *testing.T) {
	d := seed.Build()
	if !d.Input.Verify() {
		t.Fatal("hash mismatch")
	}
	in := d.Input
	in.Brief += " tampered"
	if in.Verify() {
		t.Fatal("tamper not detected")
	}
}

func TestStateMachine(t *testing.T) {
	if !domain.CanTransition("intent", "accepted", "validated") || domain.CanTransition("intent", "proposed", "validated") {
		t.Fatal("artefact transitions wrong")
	}
	if !domain.CanTransitionCR("proposed", "approved") || domain.CanTransitionCR("approved", "proposed") {
		t.Fatal("cr transitions wrong")
	}
}
