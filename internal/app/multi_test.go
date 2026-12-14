package app_test

import (
	"testing"

	"pdo/internal/app"
	"pdo/internal/domain"
	"pdo/internal/realtime"
	"pdo/internal/seed"
	"pdo/internal/seed/seedtest"
	"pdo/internal/store"
)

// Each project has its own App: a write, a change request and a Reset in a
// second (test-only) project touch only that project, and Reset restores
// that project's own seed.
func TestProjectsHaveSeparateAppsAndSeeds(t *testing.T) {
	seedtest.Register()
	acme := app.New(store.NewMemory(seed.Build()), realtime.NewBus())
	other := app.New(store.NewMemory(seedtest.Build()), realtime.NewBus())
	acme.Limits.FlagEvery, other.Limits.FlagEvery = 0, 0
	mario, ana := pr(t, other, seed.Mario), pr(t, other, seed.Ana)
	if mario.ProjectID != seedtest.ProjectID {
		t.Fatalf("principal project = %s", mario.ProjectID)
	}
	res, err := other.Validate(mario, domain.TypeWireframe, "wf_posts", "Validate the posts wireframe")
	if err != nil || res.Outcome != "version" {
		t.Fatalf("validate: %v %+v", err, res)
	}
	res, err = other.FlagAmbiguity(ana, domain.TypeIntent, "int_post_create", "", "Photo required?", "")
	if err != nil || res.Outcome != "change_request" {
		t.Fatalf("flag on a locked intent: %v %+v", err, res)
	}
	if acme.Head().Number != 3 || len(acme.ChangeRequests()) != 0 || other.Head().Number != 4 || len(other.ChangeRequests()) != 1 {
		t.Fatal("writes crossed projects")
	}
	if acme.Head().Snapshot.Wireframes["wf_posts"].Status == domain.StatusValidated {
		t.Fatal("the validation leaked into Acme")
	}
	if err := other.Reset(mario); err != nil {
		t.Fatal(err)
	}
	if other.Project().Slug != seedtest.Slug || other.Head().Number != 3 || len(other.ChangeRequests()) != 0 ||
		other.Input().Brief != seedtest.Brief || other.Head().Snapshot.Wireframes["wf_posts"].Status == domain.StatusValidated {
		t.Fatal("the second project's reset did not restore its own seed")
	}
	if err := acme.Reset(pr(t, acme, seed.Mario)); err != nil {
		t.Fatalf("Acme reset limited by the other project's reset: %v", err)
	}
	if acme.Project().Slug != seed.Slug || acme.Input().Brief != seed.Brief || acme.Head().Snapshot.Flows["fl_publish"] == nil {
		t.Fatal("Acme reset did not restore the Acme seed")
	}
}
