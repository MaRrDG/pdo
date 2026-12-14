package web_test

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"pdo/internal/app"
	"pdo/internal/realtime"
	"pdo/internal/seed"
	"pdo/internal/seed/seedtest"
	"pdo/internal/store"
	"pdo/internal/web"
)

// multiEnv serves every seeded project plus the test-only second project
// (seedtest), each with its own store, app, bus
// and presence hub (as cmd/pdo does).
type multiEnv struct {
	*env
	srv  *web.Server
	apps map[string]*app.App
	hubs map[string]*realtime.Hub
}

func newMultiEnv(t *testing.T) *multiEnv {
	seedtest.Register()
	var ps []web.Project
	m := &multiEnv{apps: map[string]*app.App{}, hubs: map[string]*realtime.Hub{}}
	for _, e := range seed.Projects() {
		bus := realtime.NewBus()
		hub := realtime.NewHub(bus)
		hub.Debounce = 0
		a := app.New(store.NewMemory(e.Build()), bus)
		a.Limits.FlagEvery = 0
		ps = append(ps, web.Project{App: a, Bus: bus, Hub: hub})
		m.apps[e.Slug], m.hubs[e.Slug] = a, hub
	}
	m.srv = web.NewMulti(web.Options{Heartbeat: 50 * time.Millisecond}, ps...)
	ts := httptest.NewServer(m.srv.Handler())
	t.Cleanup(ts.Close)
	m.env = &env{t: t, ts: ts, app: m.apps["acme"], hub: m.hubs["acme"]}
	return m
}

func TestProjectsPageListsBoth(t *testing.T) {
	e := newMultiEnv(t)
	mario := e.client(seed.Mario)
	// sign-in lands on /projects, and so does /
	plain := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := mario.Get(e.ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusSeeOther || loc != "/projects" {
		t.Fatalf("/ = %d %q, want redirect to /projects", resp.StatusCode, loc)
	}
	if code, _ := e.get(plain, "/projects"); code != http.StatusSeeOther {
		t.Fatalf("/projects without sign-in = %d", code)
	}
	code, page := e.get(mario, "/projects")
	if code != 200 {
		t.Fatalf("/projects = %d", code)
	}
	for _, want := range []string{`data-project="acme"`, `data-project="demo2"`, "Acme Runners Community App", seedtest.Name, seedtest.ClientName,
		`href="/p/demo2/brief"`, "<b>v3</b>", "wireframe"} {
		if !strings.Contains(page, want) {
			t.Errorf("/projects lacks %q", want)
		}
	}
	// the top bar switcher lists both projects, the current one marked
	_, page = e.get(mario, "/p/demo2/plan")
	if !strings.Contains(page, `class="menu-item current" role="menuitem" href="/p/demo2/brief"`) ||
		!strings.Contains(page, `class="menu-item " role="menuitem" href="/p/acme/brief"`) {
		t.Fatal("project switcher missing or current project not marked")
	}
	if code, _ := e.get(mario, "/p/nope/brief"); code != http.StatusNotFound {
		t.Fatalf("unknown project = %d, want 404", code)
	}
}

func TestSecondProjectPagesRender(t *testing.T) {
	e := newMultiEnv(t)
	for _, u := range []string{seed.Mario, seed.Ana, seed.Radu, seed.Client} {
		c := e.client(u)
		for _, v := range []string{"brief", "plan", "intents", "wireframe", "approvals", "export", "history"} {
			if code, body := e.get(c, "/p/demo2/"+v); code != 200 || !strings.Contains(body, `id="view-content"`) {
				t.Fatalf("GET /p/demo2/%s as %s = %d", v, u, code)
			}
		}
	}
	mario := e.client(seed.Mario)
	_, page := e.get(mario, "/p/demo2/intents?branch=social.posts")
	if !strings.Contains(page, "social.post.create") {
		t.Error("second project intents page lacks its intents")
	}
	_, page = e.get(mario, "/p/demo2/brief")
	for _, k := range []string{`title="REQ-001"`, `title="REQ-004"`, `title="REQ-010"`} {
		if !strings.Contains(page, k) {
			t.Errorf("brief does not highlight %s", k)
		}
	}
	if !strings.Contains(page, "Sample Co note") {
		t.Error("brief page does not show the second project's own brief")
	}
	// project-scoped URLs everywhere on a second-project page
	if strings.Contains(page, "/p/acme/stream") || !strings.Contains(page, "/p/demo2/stream?") || !strings.Contains(page, "/p/demo2/cursor?tab=") {
		t.Fatal("second project page carries another project's URLs")
	}
	if _, acme := e.get(mario, "/p/acme/brief"); strings.Contains(acme, "Sample Co note") {
		t.Fatal("the second project's brief leaked into Acme")
	}
}

// A write, a change request, a reset and presence in the second project
// never touch Acme.
func TestProjectsAreIsolated(t *testing.T) {
	e := newMultiEnv(t)
	acme, other := e.apps["acme"], e.apps["demo2"]
	mario, ana := e.client(seed.Mario), e.client(seed.Ana)

	// write: Mario validates the second project posts wireframe -> v4
	_, body := e.post(mario, "/p/demo2/validate?type=wireframe&id=wf_posts", `{}`)
	if other.Head().Number != 4 || acme.Head().Number != 3 {
		t.Fatalf("validate: other v%d, acme v%d (%.300s)", other.Head().Number, acme.Head().Number, body)
	}
	if acme.Head().Snapshot.Wireframes["wf_posts"].Status == other.Head().Snapshot.Wireframes["wf_posts"].Status {
		t.Fatal("the second project validation leaked into Acme")
	}
	// change request: Ana flags a locked intent of the second project -> CR there only
	_, body = e.post(ana, "/p/demo2/act/flag?tab=a1", `{"tgt":"intent:int_post_create","flag":"Are videos allowed too?"}`)
	if len(other.ChangeRequests()) != 1 || len(acme.ChangeRequests()) != 0 {
		t.Fatalf("flag: other %d CRs, acme %d (%.300s)", len(other.ChangeRequests()), len(acme.ChangeRequests()), body)
	}
	// an Acme CR id does not resolve in the second project
	_, _ = e.post(ana, "/p/acme/act/flag?tab=a1", `{"tgt":"intent:int_post_create","flag":"Photo required?"}`)
	if len(acme.ChangeRequests()) != 1 {
		t.Fatal("setup: no Acme CR")
	}
	if _, body := e.post(mario, "/p/demo2/crs/CR-0001/decide?d=approve&base=3", `{}`); acme.ChangeRequests()[0].Status != "proposed" {
		t.Fatalf("deciding in the second project touched the Acme CR: %.300s", body)
	}
	// reset: the second project back to its seed; Acme keeps its CR; per-project rate limit
	if _, body := e.post(mario, "/p/demo2/reset", `{}`); !strings.Contains(body, "Demo reset") {
		t.Fatalf("reset other: %.300s", body)
	}
	if other.Head().Number != 3 || len(other.ChangeRequests()) != 0 || other.Project().Slug != "demo2" {
		t.Fatalf("other after reset: v%d, %d CRs, %s", other.Head().Number, len(other.ChangeRequests()), other.Project().Slug)
	}
	if acme.Head().Number != 3 || len(acme.ChangeRequests()) != 1 || acme.Project().Slug != "acme" {
		t.Fatal("resetting the second project touched Acme")
	}
	if _, body := e.post(mario, "/p/acme/reset", `{}`); !strings.Contains(body, "Demo reset") || len(acme.ChangeRequests()) != 0 {
		t.Fatalf("Acme reset is rate-limited by the the second project reset: %.300s", body)
	}

	// presence: a live the second project tab is present in the second project only
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.ts.URL+"/p/demo2/stream?view=plan&tab=t1", nil)
	req.Header.Set("Datastar-Request", "true")
	resp, err := ana.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<23)
	if !sc.Scan() { // first event: the stream has joined presence
		t.Fatal("no stream event")
	}
	if _, ok := e.hubs["demo2"].Get(seed.Ana, "t1"); !ok {
		t.Fatal("Ana is not present in the second project")
	}
	if len(e.hubs["acme"].Users()) != 0 {
		t.Fatal("the second project presence leaked into Acme")
	}
	// cursor and chat need a live tab in that project
	if code, _ := e.post(ana, "/p/acme/chat?tab=t1", `{"a":"view","x":0.5,"y":0.5,"t":"hi"}`); code != http.StatusConflict {
		t.Fatalf("chat on Acme with a the second project tab = %d, want 409", code)
	}
	if code, _ := e.post(ana, "/p/demo2/cursor?tab=t1", `{"a":"view","x":0.5,"y":0.5}`); code != http.StatusNoContent {
		t.Fatalf("cursor on the second project = %d", code)
	}
	if _, ok := e.srv.Project("demo2").Cursors().Get(seed.Ana, "t1"); !ok {
		t.Fatal("cursor not on the the second project layer")
	}
	if _, ok := e.srv.Project("acme").Cursors().Get(seed.Ana, "t1"); ok {
		t.Fatal("the second project cursor leaked into Acme")
	}
}
