package web

import (
	"context"
	"strings"
	"testing"

	"pdo/internal/agents"
	"pdo/internal/app"
	"pdo/internal/policy"
	"pdo/internal/realtime"
	"pdo/internal/seed"
	"pdo/internal/store"
)

// The overlay's commit button is the combined policy decision of the draft
// for the viewer: Ana on a locked intent -> Send for approval (Locked);
// Mario (approver) -> Apply with lock override to v4; Client -> Cannot apply.
func TestCommitActionLabels(t *testing.T) {
	a := app.New(store.NewMemory(seed.Build()), realtime.NewBus())
	p := func(u string) policy.Principal { pr, _ := a.Principal(u); return pr }
	out, err := a.RunAgent(context.Background(), p(seed.Ana), "intents-bpmn", agents.Request{Instruction: seed.DemoPrompt, BranchID: "br_posts"})
	if err != nil || out.Draft == nil {
		t.Fatalf("agent: %v", err)
	}
	head := a.Head().Number

	ana := commitAction(a.DraftDecisions(p(seed.Ana), out.Draft), head)
	if ana.Kind != "approval" || ana.Label != "Send for approval" || !strings.HasPrefix(ana.Why, "Locked: ") {
		t.Fatalf("Ana: %+v", ana)
	}
	mario := commitAction(a.DraftDecisions(p(seed.Mario), out.Draft), head)
	if mario.Kind != "apply" || mario.Label != "Apply with lock override" || mario.Target != "v4" {
		t.Fatalf("Mario: %+v", mario)
	}
	client := commitAction(a.DraftDecisions(p(seed.Client), out.Draft), head)
	if client.Kind != "deny" || client.Label != "Cannot apply" || client.Why == "" {
		t.Fatalf("Client: %+v", client)
	}
}
