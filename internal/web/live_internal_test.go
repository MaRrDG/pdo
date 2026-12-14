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

// Review fix 3: the cursor layer is rendered once per view per tick, however
// many viewers the view has.
func TestCursorLayerRenderedOncePerView(t *testing.T) {
	bus := realtime.NewBus()
	s := New(app.New(store.NewMemory(seed.Build()), bus), bus, realtime.NewHub(bus), Options{})
	var subs []<-chan realtime.Frame
	for i := 0; i < 5; i++ {
		ch, stop := s.cur.Subscribe("intents")
		defer stop()
		subs = append(subs, ch)
	}
	s.cur.Flush()
	for _, ch := range subs {
		<-ch
	}
	before := s.layerRenders.Load()
	who := realtime.Who{UserID: seed.Ana, Name: "Ana", Initials: "AN", Color: "#0891b2"}
	if err := s.cur.Move(who, "a1", "intents", "view", 0.5, 0.5, ""); err != nil {
		t.Fatal(err)
	}
	s.cur.Flush()
	var first string
	for i, ch := range subs {
		out := s.cursorLayer(<-ch)
		if i == 0 {
			first = out
		} else if out != first {
			t.Fatal("viewers of one view got different layers")
		}
	}
	if n := s.layerRenders.Load() - before; n != 1 {
		t.Fatalf("%d renders for 5 viewers of one view", n)
	}
	if !strings.Contains(first, `data-u="usr_ana"`) {
		t.Fatalf("layer: %s", first)
	}
}
