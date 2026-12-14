package web

import (
	"net/url"
	"strings"
	"testing"

	"pdo/internal/seed"
)

func TestPlanGroupsBranchesIntoPhaseColumns(t *testing.T) {
	s := newViewServer(t)
	ana := viewUser(t, s, seed.Ana)
	pg := s.buildPage(ana, "plan", url.Values{}, "t1")
	if pg.Plan == nil || len(pg.Plan.Cols) != 3 {
		t.Fatalf("plan VM missing or wrong columns: %+v", pg.Plan)
	}
	want := map[string][]string{
		"mvp":  {"social.posts", "social.feed", "runs"},
		"p2":   {"social.story", "social.gamification"},
		"open": {"events"},
	}
	for _, col := range pg.Plan.Cols {
		var got []string
		for _, c := range col.Cards {
			got = append(got, c.Key)
		}
		if strings.Join(got, ",") != strings.Join(want[col.Key], ",") {
			t.Errorf("column %s = %v, want %v", col.Key, got, want[col.Key])
		}
	}
	if !pg.Plan.Cols[2].Questions || pg.Plan.Cols[0].Questions {
		t.Error("open questions belong to the Not planned column only")
	}
	posts := pg.Plan.Cols[0].Cards[0]
	if strings.Join(posts.Crumb, "/") != "Social" || !posts.Locked || len(posts.Intents) != 5 || len(posts.ExitCriteria) == 0 || posts.Amb != 1 {
		t.Fatalf("posts card: crumb %v locked %v intents %d exit %d amb %d", posts.Crumb, posts.Locked, len(posts.Intents), len(posts.ExitCriteria), posts.Amb)
	}
	if c := posts.Intents[0]; c.Short != "post.create" || !strings.Contains(c.Href, "/p/acme/intents?") || !strings.Contains(c.Href, "focus=social.post.create") {
		t.Fatalf("intent chip: %+v", c)
	}
	sum := pg.Plan.Summary
	if sum.Branches != 7 || sum.Validated != 5 || len(sum.Segs) != 7 || sum.Questions != 3 || sum.Intents != 6 || sum.IntentsOK != 6 {
		t.Fatalf("summary: %+v", sum)
	}

	html := renderView(t, s, "plan", pg)
	for _, w := range []string{`class="plan-sum"`, `class="sum-bar"`, `Phase 1 · MVP`, `Phase 2`, `Not planned &amp; open questions`, `id="plan-questions"`,
		`data-anchor="br-social.posts" data-tgt="branch:br_posts"`, `data-exit-toggle="br-social.posts"`, `class="exit-list" data-exit-for="br-social.posts"`,
		`class="lock-ic"`, `<span class="count">3</span>`} {
		if !strings.Contains(html, w) {
			t.Errorf("plan view lacks %q", w)
		}
	}
	if r, bad := emojiRune(html); bad {
		t.Fatalf("plan view contains glyph %U", r)
	}
}
