package app_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"pdo/internal/app"
	"pdo/internal/domain"
	"pdo/internal/seed"
)

type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time      { return c.t }
func (c *fakeClock) add(d time.Duration) { c.t = c.t.Add(d) }

func withClock(a *app.App) *fakeClock {
	c := &fakeClock{t: time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)}
	a.SetClock(c.now)
	return c
}

func ambiguities(t *testing.T, a *app.App, typ, id string) []domain.Ambiguity {
	t.Helper()
	raw, _ := a.Head().Snapshot.Raw(typ, id)
	var ent struct {
		Ambiguities []domain.Ambiguity `json:"ambiguities"`
	}
	if err := json.Unmarshal(raw, &ent); err != nil {
		t.Fatal(err)
	}
	return ent.Ambiguities
}

// Review fix 1a: one flag per user every FlagEvery; other users unaffected.
func TestFlagRateLimitPerUser(t *testing.T) {
	a := newApp(t)
	clk := withClock(a)
	ana, mario := pr(t, a, seed.Ana), pr(t, a, seed.Mario)
	if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", "q1"); err != nil {
		t.Fatal(err)
	}
	head := a.Head().Number
	if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", "q2"); !errors.Is(err, app.ErrRateLimited) {
		t.Fatalf("second flag within 2s: %v", err)
	}
	if a.Head().Number != head {
		t.Fatal("a rate-limited flag wrote a version")
	}
	if _, err := flag(a, mario, domain.TypeWireframe, "wf_posts", "", "q3"); err != nil {
		t.Fatalf("Mario is limited by Ana's flag: %v", err)
	}
	clk.add(a.Limits.FlagEvery)
	if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", "q2"); err != nil {
		t.Fatalf("after the gap: %v", err)
	}
}

// Review fix 1a: a general per-user write limit (versions + new CRs).
func TestWriteRateLimitPerUser(t *testing.T) {
	a := newApp(t)
	clk := withClock(a)
	a.Limits.FlagEvery, a.Limits.WritesPerMin = 0, 2
	ana, mario := pr(t, a, seed.Ana), pr(t, a, seed.Mario)
	for i := 0; i < 2; i++ {
		if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", fmt.Sprint("q", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", "q2"); !errors.Is(err, app.ErrRateLimited) {
		t.Fatalf("third write in a minute: %v", err)
	}
	if _, err := flag(a, mario, domain.TypeWireframe, "wf_posts", "", "q3"); err != nil {
		t.Fatalf("limit must be per user: %v", err)
	}
	clk.add(time.Minute)
	if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", "q2"); err != nil {
		t.Fatalf("after a minute: %v", err)
	}
}

// Review fix 1b: at most MaxAmbiguities per entity, duplicates refused.
func TestFlagCapAndDuplicates(t *testing.T) {
	a := newApp(t)
	a.Limits.FlagEvery = 0
	ana := pr(t, a, seed.Ana)
	if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", "Counter past 500?"); err != nil {
		t.Fatal(err)
	}
	head := a.Head().Number
	if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "screen Feed", "  counter   PAST 500 "); !errors.Is(err, app.ErrInvalid) || !strings.Contains(err.Error(), "already flagged") {
		t.Fatalf("duplicate accepted: %v", err)
	}
	for i := 2; i <= a.Limits.MaxAmbiguities; i++ {
		if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", fmt.Sprint("question ", i)); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(ambiguities(t, a, domain.TypeWireframe, "wf_posts")); n != a.Limits.MaxAmbiguities {
		t.Fatalf("%d ambiguities", n)
	}
	head = a.Head().Number
	if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", "one too many"); !errors.Is(err, app.ErrInvalid) {
		t.Fatalf("cap not enforced: %v", err)
	}
	if a.Head().Number != head {
		t.Fatal("a refused flag wrote a version")
	}
}

// Review fix 1c: versions and CRs since the seed are capped; Reset starts over.
func TestDemoCapsAndReset(t *testing.T) {
	a := newApp(t)
	a.Limits.FlagEvery, a.Limits.MaxVersions, a.Limits.MaxCRs = 0, 2, 1
	ana, mario := pr(t, a, seed.Ana), pr(t, a, seed.Mario)
	seedHead := a.Head().Number
	for i := 0; i < 2; i++ {
		if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", fmt.Sprint("q", i)); err != nil {
			t.Fatal(err)
		}
	}
	_, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", "q2")
	if !errors.Is(err, app.ErrDemoLimit) || !strings.Contains(err.Error(), "Reset demo") {
		t.Fatalf("version cap: %v", err)
	}
	if a.Head().Number != seedHead+2 {
		t.Fatalf("HEAD v%d", a.Head().Number)
	}
	if _, err := flag(a, ana, domain.TypeIntent, "int_post_create", "", "photo?"); err != nil {
		t.Fatal(err) // a CR is not a version
	}
	if _, err := flag(a, ana, domain.TypeIntent, "int_post_moderate", "", "appeal?"); !errors.Is(err, app.ErrDemoLimit) {
		t.Fatalf("CR cap: %v", err)
	}
	if err := a.Reset(mario); err != nil {
		t.Fatal(err)
	}
	if _, err := flag(a, ana, domain.TypeWireframe, "wf_posts", "", "q2"); err != nil {
		t.Fatalf("after reset: %v", err)
	}
}

// Review fix 5: an approver on a locked entity never overrides silently.
func TestApproverFlagOnLockedNeedsExplicitOverride(t *testing.T) {
	a := newApp(t)
	a.Limits.FlagEvery = 0
	mario := pr(t, a, seed.Mario)
	head, crs := a.Head().Number, len(a.ChangeRequests())
	res, err := a.FlagAmbiguity(mario, domain.TypeIntent, "int_post_create", "", "Photo required?", "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "needs_override" || !res.Decision.LockOverride || a.Head().Number != head || len(a.ChangeRequests()) != crs || a.OpenDraft(seed.Mario) != nil {
		t.Fatalf("no reason: outcome %q, HEAD v%d, CRs %d", res.Outcome, a.Head().Number, len(a.ChangeRequests()))
	}
	res, err = a.FlagAmbiguity(mario, domain.TypeIntent, "int_post_create", "", "Photo required?", "  Client call 12 Dec  ")
	if err != nil {
		t.Fatal(err)
	}
	v := a.Head()
	if res.Outcome != "version" || v.Number != head+1 || !v.LockOverride || !strings.Contains(v.Reason, "Client call 12 Dec") {
		t.Fatalf("with reason: outcome %q, v%d override=%v reason %q", res.Outcome, v.Number, v.LockOverride, v.Reason)
	}
	// Ana (not an approver) on the same lock still gets a change request.
	if res, err := a.FlagAmbiguity(pr(t, a, seed.Ana), domain.TypeIntent, "int_post_create", "", "Max photos?", "I insist"); err != nil || res.Outcome != "change_request" {
		t.Fatalf("Ana: %v %+v", err, res)
	}
}
