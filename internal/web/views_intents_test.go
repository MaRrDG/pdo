package web

import (
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"pdo/internal/app"
	"pdo/internal/domain"
	"pdo/internal/realtime"
	"pdo/internal/seed"
	"pdo/internal/store"
)

// newViewServer builds a Server over the seed data (no HTTP listener).
func newViewServer(t *testing.T) *Server {
	t.Helper()
	bus := realtime.NewBus()
	hub := realtime.NewHub(bus)
	a := app.New(store.NewMemory(seed.Build()), bus)
	return New(a, bus, hub, Options{Heartbeat: 50 * time.Millisecond})
}

func viewUser(t *testing.T, s *Server, id string) domain.User {
	t.Helper()
	for _, u := range s.app.Users() {
		if u.ID == id {
			return u
		}
	}
	t.Fatalf("no user %s", id)
	return domain.User{}
}

// renderView executes one view template without the server's glyph filter,
// so the test sees exactly what the template and view model produce.
func renderView(t *testing.T, s *Server, name string, pg *Page) string {
	t.Helper()
	var b strings.Builder
	if err := s.tmpl.ExecuteTemplate(&b, name, pg); err != nil {
		t.Fatalf("render %s: %v", name, err)
	}
	return b.String()
}

// emojiRune reports the first rune in the emoji / pictograph / arrow ranges
// the UI must not contain (icons are SVG).
func emojiRune(s string) (rune, bool) {
	for _, r := range s {
		switch {
		case r >= 0x2190 && r <= 0x2BFF, r >= 0x1F000 && r <= 0x1FAFF, r >= 0x2600 && r <= 0x27BF, r == 0xFE0F:
			return r, true
		}
	}
	return 0, false
}

func TestFlowSVGRendersSeedNodesWithAnchors(t *testing.T) {
	s := newViewServer(t)
	sn := s.app.Head().Snapshot
	f := sn.Flows["fl_publish"]
	if f == nil {
		t.Fatal("seed flow fl_publish missing")
	}
	tgt := func(n domain.Node) *TargetVM {
		it, ok := sn.Intents[n.IntentID]
		if !ok {
			return nil
		}
		return &TargetVM{Ref: "intent:" + it.ID, Sel: it.Key, Label: it.Key, Kind: "Intent"}
	}
	svg := string(renderFlowSVG(f, sn, "social.post.create", tgt))
	if got := strings.Count(svg, `<g class="node `); got != len(f.Nodes) {
		t.Fatalf("rendered %d nodes, want %d", got, len(f.Nodes))
	}
	for _, n := range f.Nodes {
		if !strings.Contains(svg, `data-anchor="`+anchorNode(n.ID)+`"`) {
			t.Errorf("node %s has no data-anchor", n.ID)
		}
		if n.Label != "" && n.Type != "boundaryError" && !strings.Contains(svg, ">"+n.Label+"<") {
			t.Errorf("node %s label %q not rendered", n.ID, n.Label)
		}
	}
	// intent-bearing nodes (tasks and the boundary error on a task) are selectable
	for _, id := range []string{"n_create", "n_review", "n_too_long"} {
		re := regexp.MustCompile(`<g class="node [^"]*" data-anchor="node-` + id + `" data-tgt="intent:`)
		if !re.MatchString(svg) {
			t.Errorf("node %s is not a selectable target", id)
		}
	}
	// the focused intent is highlighted server-side, others are not
	if !regexp.MustCompile(`<g class="node node-userTask is-sel" data-anchor="node-n_create"`).MatchString(svg) {
		t.Error("focused intent's task not highlighted")
	}
	if regexp.MustCompile(`<g class="node node-userTask is-sel" data-anchor="node-n_review"`).MatchString(svg) {
		t.Error("unfocused task highlighted")
	}
	for _, want := range []string{`class="lane-label"`, `>Member<`, `>Moderator<`, `class="lane-role">member<`,
		`class="ev-end"`, `class="gw"`, `class="gw-mark"`, `class="ev-err"`, `>POST_TOO_LONG<`, `class="edge edge-err"`,
		`marker-end="url(#arr-fl_publish)"`, `class="edge-pill"`, `>no (default)<`, `>yes<`, `>keep<`, `>hide<`, ` Q`} {
		if !strings.Contains(svg, want) {
			t.Errorf("svg lacks %q", want)
		}
	}
	if r, bad := emojiRune(svg); bad {
		t.Fatalf("svg contains glyph %U", r)
	}
}

func TestFlowSVGEscapesHostileText(t *testing.T) {
	f := &domain.BpmnFlow{ID: `f"1`, Key: `k<script>`, Lanes: []domain.Lane{{ID: "l", Name: `<b>lane</b>`, ActorRoleID: `r"&`}},
		Nodes: []domain.Node{
			{ID: "s", Type: "startEvent", Label: `<img src=x onerror=alert(1)>`, LaneID: "l"},
			{ID: "n", Type: "userTask", Label: `T"><script>alert(1)</script>`, LaneID: "l", IntentID: "i"},
			{ID: "b", Type: "boundaryError", ErrorCode: `E<1>`, AttachedTo: "n", LaneID: "l"},
			{ID: "g", Type: "exclusiveGateway", Label: "G", LaneID: "l"},
			{ID: "e", Type: "endEvent", Label: "E", LaneID: "l"},
		},
		Edges: []domain.Edge{{ID: "1", From: "s", To: "n"}, {ID: "2", From: "n", To: "g"}, {ID: "3", From: "g", To: "e", Condition: `<x>&'"`}, {ID: "4", From: "b", To: "e"}}}
	s := &domain.Snapshot{Intents: map[string]*domain.Intent{"i": {ID: "i", Key: `a'b"<c>`}}}
	tgt := func(n domain.Node) *TargetVM {
		return &TargetVM{Sel: s.Intents[n.IntentID].Key, Label: s.Intents[n.IntentID].Key}
	}
	svg := string(renderFlowSVG(f, s, "", tgt))
	for _, bad := range []string{"<script", "<img", "<b>lane", "<x>", `E<1>`, `a'b"<c>`, `id="arr-f"1"`} {
		if strings.Contains(svg, bad) {
			t.Fatalf("unescaped %q in svg: %s", bad, svg)
		}
	}
	if !strings.Contains(svg, `data-intent="a&#39;b&#34;&lt;c&gt;"`) {
		t.Fatalf("intent key not escaped in data-intent: %s", svg)
	}
	if !strings.Contains(svg, `marker-end="url(#arr-f_1)"`) {
		t.Fatalf("marker id not sanitised: %s", svg)
	}
}

func TestIntentsPageRendersDrawerForSelectedIntent(t *testing.T) {
	s := newViewServer(t)
	ana := viewUser(t, s, seed.Ana)
	pg := s.buildPage(ana, "intents", url.Values{"focus": {"social.post.create"}}, "t1")
	if pg.Intents == nil || pg.Intents.Branch != "social.posts" {
		t.Fatalf("intents VM missing or wrong branch: %+v", pg.Intents)
	}
	var card *IntentCardVM
	for i := range pg.Intents.Cards {
		if pg.Intents.Cards[i].Key == "social.post.create" {
			card = &pg.Intents.Cards[i]
		}
	}
	if card == nil || !card.Selected {
		t.Fatal("social.post.create card missing or not selected")
	}
	if len(card.Flows) != 1 || card.Flows[0].Key != "social.publish-post" || len(card.Screens) == 0 {
		t.Fatalf("uses not computed: flows %+v screens %+v", card.Flows, card.Screens)
	}
	html := renderView(t, s, "intents", pg)
	// the drawer opens on $sel and renders the selected intent's inspector visible
	if !strings.Contains(html, `class="drawer" data-class:open="[`) {
		t.Fatal("drawer not rendered")
	}
	m := regexp.MustCompile(`(?s)<article class="insp" data-show="\$sel == &#34;social.post.create&#34;"\s*>(.*?)</article>`).FindStringSubmatch(html)
	if m == nil {
		t.Fatalf("selected intent's inspector missing or hidden")
	}
	body := m[1]
	for _, want := range []string{"Create post", "social.post.create", `<table class="io">`, "<code>body</code>", "required", "max length 500",
		"<code>post_id</code>", "POST_TOO_LONG", "AUTHOR_MUTED", "member", "author is not muted", "Post: none to pending_review / published",
		"PostPublished", "Publish post", "Compose post", "REQ-004", "Locked", "Validated", `data-drawer-close`} {
		if !strings.Contains(body, want) {
			t.Errorf("inspector lacks %q", want)
		}
	}
	// other intents' inspectors are rendered hidden
	if !strings.Contains(html, `data-show="$sel == &#34;social.post.react&#34;" style="display:none"`) {
		t.Error("unselected inspector not hidden")
	}
	// canvas, chips and nodes stay selectable
	for _, want := range []string{`class="canvas pz" id="pz-fl_publish"`, `data-pz-act="fit"`, `class="intent-chip is-sel`, `data-anchor="node-n_create"`, `data-anchor="int-social.post.create"`} {
		if !strings.Contains(html, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(html, `class="flow-switch"`) {
		t.Error("flow switcher shown for a single flow")
	}
	if r, bad := emojiRune(html); bad {
		t.Fatalf("intents view contains glyph %U", r)
	}
}

func TestIntentsFlowSwitcherForSeveralFlows(t *testing.T) {
	s := newViewServer(t)
	ana := viewUser(t, s, seed.Ana)
	pg := s.buildPage(ana, "intents", url.Values{"branch": {"social.posts"}}, "t1")
	f2 := pg.Intents.Flows[0]
	f2.ID, f2.Name, f2.Default = "fl_other", "Other flow", false
	pg.Intents.Flows = append(pg.Intents.Flows, f2)
	pg.Intents.MultiFlow = true
	html := renderView(t, s, "intents", pg)
	for _, want := range []string{`class="flow-switch"`, `data-flow-tab="fl_publish" data-flow-for="flows-social-posts"`, `data-flow-tab="fl_other"`,
		`class="flow-pane is-default" data-flow="fl_publish"`, `class="flow-pane " data-flow="fl_other"`} {
		if !strings.Contains(html, want) {
			t.Errorf("multi-flow page lacks %q", want)
		}
	}
}
