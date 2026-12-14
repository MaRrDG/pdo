package app_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"pdo/internal/app"
	"pdo/internal/domain"
	"pdo/internal/policy"
	"pdo/internal/seed"
)

// "Flag ambiguity" is a real draft op committed through policy: an unlocked
// entity the principal may edit -> new version; a locked intent -> change
// request; a read-only role -> denied with nothing written.
func TestFlagAmbiguityGoesThroughPolicy(t *testing.T) {
	a := newApp(t)
	a.Limits.FlagEvery = 0 // the per-user flag rate is tested in limits_test.go
	ana, client := pr(t, a, seed.Ana), pr(t, a, seed.Client)
	base := a.Head().Number

	// Ana (designer) on the Posts wireframe, Compose screen: allowed -> v4.
	res, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "screen Compose post", "What does the counter show past 500?")
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "version" || a.Head().Number != base+1 {
		t.Fatalf("Ana on wireframe: outcome %q, HEAD v%d (%s)", res.Outcome, a.Head().Number, res.Message)
	}
	raw, _ := a.Head().Snapshot.Raw(domain.TypeWireframe, "wf_posts")
	var wf domain.Wireframe
	_ = json.Unmarshal(raw, &wf)
	if n := len(wf.Ambiguities); n != 1 || wf.Ambiguities[0].RaisedBy != seed.Ana || wf.Ambiguities[0].Target != "screen Compose post" {
		t.Fatalf("ambiguity not recorded on the wireframe: %+v", wf.Ambiguities)
	}

	// Ana on a locked intent: the lock turns it into a change request.
	head := a.Head().Number
	res, err = flag(a, ana, domain.TypeIntent, "int_post_create", "", "Is a photo required or optional?")
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "change_request" || res.CR == nil || a.Head().Number != head {
		t.Fatalf("Ana on locked intent: outcome %q, HEAD v%d", res.Outcome, a.Head().Number)
	}
	if !strings.Contains(res.Message, "LOCKED") {
		t.Fatalf("expected the LOCKED reason, got %q", res.Message)
	}

	// Client (viewer): denied, nothing written, no CR.
	crs := len(a.ChangeRequests())
	res, err = flag(a, client, domain.TypeWireframe, "wf_posts", "", "Why?")
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "denied" || a.Head().Number != head || len(a.ChangeRequests()) != crs {
		t.Fatalf("Client: outcome %q, HEAD v%d, CRs %d", res.Outcome, a.Head().Number, len(a.ChangeRequests()))
	}
	// The flag uses its own draft: Client has no open draft left behind.
	if d := a.OpenDraft(seed.Client); d != nil {
		t.Fatalf("denied flag left an open draft %s", d.ID)
	}
}

func TestFlagAmbiguityValidatesInput(t *testing.T) {
	a := newApp(t)
	ana := pr(t, a, seed.Ana)
	if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", "   "); !errors.Is(err, app.ErrInvalid) {
		t.Fatalf("empty text: %v", err)
	}
	if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", strings.Repeat("x", app.MaxAmbiguityLen+1)); !errors.Is(err, app.ErrInvalid) {
		t.Fatalf("too long: %v", err)
	}
	if _, err := flag(a, ana, domain.TypeWireframe, "wf_nope", "", "x"); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("unknown entity: %v", err)
	}
	if _, err := app.FlagAmbiguityOp(ana, domain.TypeRequirement, "req_1", "", "x"); !errors.Is(err, app.ErrInvalid) {
		t.Fatalf("requirements are immutable here: %v", err)
	}
	// Provenance: an agent principal marks the op as agent-originated.
	ag := ana
	ag.ViaAgent = "intents-bpmn"
	op, err := app.FlagAmbiguityOp(ag, domain.TypeIntent, "int_post_create", "", "x")
	if err != nil || op.OriginAgent != "intents-bpmn" {
		t.Fatalf("OriginAgent not set: %+v %v", op, err)
	}
}

// flag calls FlagAmbiguity without a lock-override reason.
func flag(a *app.App, p policy.Principal, typ, id, target, text string) (*app.CommitResult, error) {
	return a.FlagAmbiguity(p, typ, id, target, text, "")
}
