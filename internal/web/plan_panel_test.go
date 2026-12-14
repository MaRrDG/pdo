package web_test

import (
	"html"
	"net/url"
	"strings"
	"testing"

	"pdo/internal/seed"
)

// panelHTML cuts the branch panel host out of a rendered plan page.
func panelHTML(t *testing.T, page string) string {
	t.Helper()
	i := strings.Index(page, `<div id="bx-host"`)
	if i < 0 {
		t.Fatal("plan page has no #bx-host")
	}
	j := strings.Index(page[i:], `<div id="sel-toolbar"`)
	if j < 0 {
		t.Fatal("no toolbar after #bx-host")
	}
	return page[i : i+j]
}

// The expanded branch (?branch=<key>) renders server-side with every traced
// requirement's full text and a link per intent into Intents and BPMN, for
// Acme and the test-only second project, and all four demo users; the
// Client viewer gets no write actions. An unknown key renders the plan
// without a panel.
func TestPlanBranchPanel(t *testing.T) {
	e := newMultiEnv(t)
	cases := []struct{ slug, branch string }{{"acme", "social.posts"}, {"demo2", "social.feed"}}
	users := []string{seed.Mario, seed.Ana, seed.Radu, seed.Client}
	for _, tc := range cases {
		sn := e.apps[tc.slug].Head().Snapshot
		b := sn.BranchByKey(tc.branch)
		if b == nil {
			t.Fatalf("%s: no branch %s", tc.slug, tc.branch)
		}
		reqIDs := append([]string(nil), b.Trace.RequirementIDs...)
		var intentIDs []string
		for _, ph := range sn.Phases {
			if ph.BranchID == b.ID {
				reqIDs = append(reqIDs, ph.Trace.RequirementIDs...)
				intentIDs = append(intentIDs, ph.IntentIDs...)
			}
		}
		if len(reqIDs) == 0 || len(intentIDs) == 0 {
			t.Fatalf("%s: fixture branch %s has no requirements or intents", tc.slug, tc.branch)
		}
		for _, uid := range users {
			c := e.client(uid)
			code, page := e.get(c, "/p/"+tc.slug+"/plan?branch="+url.QueryEscape(tc.branch))
			if code != 200 {
				t.Fatalf("%s %s: GET plan?branch = %d", tc.slug, uid, code)
			}
			p := panelHTML(t, page)
			for _, want := range []string{`id="bx" data-key="` + tc.branch + `"`, `role="dialog"`, `data-bx-close`, html.EscapeString(b.Name),
				`data-anchor="bx-` + tc.branch + `"`, `Exit criteria`, `Requirements`, `Open questions`, `Flows and screens`} {
				if !strings.Contains(p, want) {
					t.Errorf("%s %s: panel lacks %q", tc.slug, uid, want)
				}
			}
			for _, id := range reqIDs {
				r := sn.Requirements[id]
				if r == nil {
					continue
				}
				if !strings.Contains(p, html.EscapeString(r.Text)) || !strings.Contains(p, `data-trace-key="`+r.Key+`"`) {
					t.Errorf("%s %s: panel lacks requirement %s full text", tc.slug, uid, r.Key)
				}
			}
			for _, id := range intentIDs {
				it := sn.Intents[id]
				href := `href="/p/` + tc.slug + `/intents?branch=` + url.QueryEscape(sn.Branches[it.BranchID].Key) + `&amp;focus=` + url.QueryEscape(it.Key) + `"`
				if !strings.Contains(p, href) || !strings.Contains(p, html.EscapeString(it.Name)) {
					t.Errorf("%s %s: panel lacks intent link %s", tc.slug, uid, href)
				}
			}
			hasWrite := strings.Contains(p, `data-bx-act="refine"`) || strings.Contains(p, `data-bx-act="flag"`) || strings.Contains(p, `data-bx-act="propose"`)
			if uid == seed.Client && hasWrite {
				t.Errorf("%s: the Client viewer sees write actions in the panel", tc.slug)
			}
			if uid == seed.Mario && !hasWrite {
				t.Errorf("%s: the lead sees no write action in the panel", tc.slug)
			}
			if !strings.Contains(p, `data-bx-act="trace"`) {
				t.Errorf("%s %s: no Trace to v0 in the panel", tc.slug, uid)
			}
			if bad := scanText("panel", p); len(bad) > 0 {
				t.Errorf("%s %s: panel contains glyphs: %v", tc.slug, uid, bad)
			}
		}

		// unknown or hostile keys: the plan renders, without a panel
		mario := e.client(seed.Mario)
		for _, k := range []string{"no.such.branch", `x"><script>`, strings.Repeat("a", 200)} {
			code, page := e.get(mario, "/p/"+tc.slug+"/plan?branch="+url.QueryEscape(k))
			if code != 200 || !strings.Contains(page, `id="view-content"`) {
				t.Fatalf("%s: GET plan?branch=%q = %d", tc.slug, k, code)
			}
			if p := panelHTML(t, page); strings.Contains(p, `id="bx"`) {
				t.Errorf("%s: unknown branch %q rendered a panel", tc.slug, k)
			}
		}

		// the endpoint branch-panel.js loads from patches #bx-host
		code, body := e.get(mario, "/p/"+tc.slug+"/plan/panel?tab=t1&branch="+url.QueryEscape(tc.branch))
		if code != 200 || !strings.Contains(body, "event: datastar-patch-elements") || !strings.Contains(body, `id="bx-host"`) || !strings.Contains(body, `data-key="`+tc.branch+`"`) {
			t.Fatalf("%s: panel endpoint = %d\n%.400s", tc.slug, code, body)
		}
		if code, body = e.get(mario, "/p/"+tc.slug+"/plan/panel?tab=t1&branch=nope"); code != 200 || strings.Contains(body, `id="bx"`) {
			t.Fatalf("%s: panel endpoint for an unknown branch = %d", tc.slug, code)
		}
	}
}

// "Show in brief" points at a span the brief page carries as an anchor.
func TestPlanPanelShowInBriefAnchors(t *testing.T) {
	e := newMultiEnv(t)
	mario := e.client(seed.Mario)
	_, page := e.get(mario, "/p/demo2/plan?branch=social.posts")
	p := panelHTML(t, page)
	_, brief := e.get(mario, "/p/demo2/brief")
	n := 0
	for _, part := range strings.Split(p, `href="/p/demo2/brief#`)[1:] {
		id := part[:strings.Index(part, `"`)]
		if !strings.Contains(brief, `id="`+id+`"`) {
			t.Errorf("brief has no anchor %q", id)
		}
		n++
	}
	if n == 0 {
		t.Fatal("no Show in brief link in the panel")
	}
}
