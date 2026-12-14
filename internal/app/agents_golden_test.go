package app_test

import (
	"bytes"
	"encoding/json"
	goflag "flag"
	"os"
	"path/filepath"
	"testing"

	"pdo/internal/agents"
	"pdo/internal/app"
	"pdo/internal/domain"
	"pdo/internal/export"
	"pdo/internal/seed"
)

var updateAgentGolden = goflag.Bool("update-agent-golden", false, "rewrite testdata/acme_agents.golden.json")

// acmeAgentTranscript runs every scripted agent on the Acme seed (demo
// prompts, unrecognised prompts, the CR -> approve -> regenerate chain, the
// governance notes and the export review) and returns the outputs as JSON.
func acmeAgentTranscript(t *testing.T) []byte {
	t.Helper()
	type entry struct {
		Name     string `json:"name"`
		Proposal any    `json:"proposal,omitempty"`
		Notes    any    `json:"notes,omitempty"`
		Review   any    `json:"review,omitempty"`
	}
	var out []entry
	run := func(a *app.App, user, name, instr, branch string) *app.AgentOutcome {
		t.Helper()
		o, err := a.RunAgent(ctx, pr(t, a, user), name, agents.Request{Instruction: instr, BranchID: branch})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		out = append(out, entry{Name: name + " | " + user + " | " + instr, Proposal: o.Proposal})
		return o
	}
	demo, _ := seed.ForSlug(seed.Slug)
	fresh := func() *app.App { return newApp(t) }

	run(fresh(), seed.Ana, "discovery-plan", demo.Demo.Prompts["discovery-plan"], "")
	run(fresh(), seed.Radu, "discovery-plan", demo.Demo.Prompts["discovery-plan"], "")
	run(fresh(), seed.Ana, "discovery-plan", "Tell me a joke", "")
	run(fresh(), seed.Ana, "intents-bpmn", seed.DemoPrompt, "br_posts")
	run(fresh(), seed.Ana, "intents-bpmn", "posts up to 1000 characters", "br_posts")
	run(fresh(), seed.Ana, "intents-bpmn", "add a photo", "br_posts")
	run(fresh(), seed.Ana, "intents-bpmn", "Tell me a joke", "br_posts")
	run(fresh(), seed.Ana, "wireframe", "Regenerate stale screens", "br_posts")
	run(fresh(), seed.Ana, "wireframe", "Regenerate stale screens", "")

	// Chain: CR (governance notes) -> approve -> regenerate -> validate -> export review.
	a := fresh()
	mario, ana := pr(t, a, seed.Mario), pr(t, a, seed.Ana)
	o := run(a, seed.Ana, "intents-bpmn", seed.DemoPrompt, "br_posts")
	res, err := a.CommitDraft(ana, o.Draft.ID, "Client wants longer posts")
	if err != nil || res.CR == nil {
		t.Fatalf("commit: %v %+v", err, res)
	}
	out = append(out, entry{Name: "governance notes CR-0001", Notes: a.ChangeRequest(res.CR.ID).Notes})
	if _, _, err := a.DecideChangeRequest(mario, res.CR.ID, res.CR.BaseNumber, "approve", ""); err != nil {
		t.Fatal(err)
	}
	o = run(a, seed.Ana, "wireframe", "Regenerate stale screens", "br_posts")
	if _, err := a.CommitDraft(ana, o.Draft.ID, "Regenerate stale screens after CR-0001"); err != nil {
		t.Fatal(err)
	}
	if r, err := a.Validate(mario, domain.TypeWireframe, "wf_posts", "Wireframe signed off"); err != nil || r.Outcome != "version" {
		t.Fatalf("validate: %v %+v", err, r)
	}
	ex, err := a.Export(ctx, mario, export.DraftJSON{})
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, entry{Name: "export review after v6", Review: ex.Review})

	// Export review on the seed v3 (blocking checks present), run directly.
	a = fresh()
	ag, _ := a.Agent("export")
	in := a.Input()
	req := agents.Request{Checks: a.PreviewExport().Checks.Results, Versions: a.Versions(), UserName: "Mario", Baseline: &in}
	c, err := ag.BuildContext(pr(t, a, seed.Mario), a.Head().Snapshot, req)
	if err != nil {
		t.Fatal(err)
	}
	p, err := ag.Run(ctx, pr(t, a, seed.Mario), c)
	if err != nil {
		t.Fatal(err)
	}
	out = append(out, entry{Name: "export review on v3", Review: p.Review, Proposal: p})

	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

// TestAcmeAgentOutputUnchanged pins the Acme scripted output byte for byte
// (golden captured from the code before per-project scripts existed).
func TestAcmeAgentOutputUnchanged(t *testing.T) {
	got := acmeAgentTranscript(t)
	path := filepath.Join("testdata", "acme_agents.golden.json")
	if *updateAgentGolden {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(got, want) {
		t.Fatalf("Acme agent output changed:\n%s", firstDiff(string(want), string(got)))
	}
}

func firstDiff(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	lo := i - 200
	if lo < 0 {
		lo = 0
	}
	hi := func(s string) string {
		if i+200 < len(s) {
			return s[lo : i+200]
		}
		return s[lo:]
	}
	return "want: ..." + hi(a) + "\n got: ..." + hi(b)
}
