package web_test

import (
	"encoding/json"
	"html"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"pdo/internal/app"
	"pdo/internal/realtime"
	"pdo/internal/seed"
	"pdo/internal/store"
	"pdo/internal/web"
)

// protoDoc mirrors the parts of the prototype model the tests check.
type protoDoc struct {
	WF      string   `json:"wf"`
	Roles   []string `json:"roles"`
	Codes   []string `json:"codes"`
	Screens map[string]struct {
		Name  string   `json:"name"`
		Roles []string `json:"roles"`
	} `json:"screens"`
	Comps map[string]struct {
		Kind      string `json:"kind"`
		Label     string `json:"label"`
		Menu      bool   `json:"menu"`
		Modal     bool   `json:"modal"`
		Intent    string `json:"intent"`
		Node      string `json:"node"`
		OnSuccess string `json:"on_success"`
		Target    string `json:"target"`
		LenCode   string `json:"length_code"`
		Field     *struct {
			MaxLength int      `json:"max_length"`
			Required  bool     `json:"required"`
			Tags      []string `json:"tags"`
		} `json:"field"`
		Trans *struct {
			Entity string   `json:"entity"`
			From   []string `json:"from"`
			To     []string `json:"to"`
			Pick   int      `json:"pick"`
			Via    string   `json:"via"`
		} `json:"transition"`
		OnError []struct {
			Code, Kind, Screen, Text, Node string
		} `json:"on_error"`
		Inputs []struct {
			Name string   `json:"name"`
			Enum []string `json:"enum"`
		} `json:"inputs"`
	} `json:"comps"`
}

var protoRe = regexp.MustCompile(`(?s)<script type="application/json" class="proto-data" id="proto-data-([^"]+)" data-wf="[^"]*" data-ver="([^"]*)">(.*?)</script>`)

func protoOf(t *testing.T, page string) (protoDoc, string, string) {
	t.Helper()
	m := protoRe.FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no prototype JSON script in page")
	}
	var d protoDoc
	if err := json.Unmarshal([]byte(m[3]), &d); err != nil {
		t.Fatalf("prototype JSON does not parse: %v\n%s", err, m[3])
	}
	return d, m[2], m[3]
}

// compHTML is the markup of one component inside the given frame html.
func compHTML(frame, cid string) string {
	i := strings.Index(frame, `data-cid="`+cid+`"`)
	if i < 0 {
		return ""
	}
	rest := frame[i+1:]
	if j := strings.Index(rest, `data-cid="`); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// frameHTML is the <article> of one screen frame.
func frameHTML(page, scrID string) string {
	i := strings.Index(page, `data-anchor="scr-`+scrID+`"`)
	if i < 0 {
		return ""
	}
	start := strings.LastIndex(page[:i], "<article")
	end := strings.Index(page[i:], "</article>")
	if start < 0 || end < 0 {
		return ""
	}
	return page[start : i+end]
}

func TestWireframeFramePerScreenWithAnchors(t *testing.T) {
	e := newEnv(t)
	w := e.app.Head().Snapshot.Wireframes["wf_posts"]
	for _, u := range []string{seed.Ana, seed.Mario, seed.Radu, seed.Client} {
		_, page := e.get(e.client(u), "/p/acme/wireframe")
		if n := strings.Count(page, `<article class="frame`); n != len(w.Screens) {
			t.Fatalf("%s: %d frames, want %d", u, n, len(w.Screens))
		}
		for _, sc := range w.Screens {
			f := frameHTML(page, sc.ID)
			if f == "" {
				t.Fatalf("%s: no frame with anchor scr-%s", u, sc.ID)
			}
			head := f[:strings.Index(f, ">")]
			for _, want := range []string{`data-tgt="wireframe:wf_posts/` + sc.ID + `"`, `data-sel="` + sc.Name + `"`, `data-kind="Screen"`, `tabindex="0"`} {
				if !strings.Contains(head, want) {
					t.Errorf("%s: frame %s tag misses %s: %s", u, sc.ID, want, head)
				}
			}
			for _, want := range []string{
				`class="proto-host" id="ph-wf_posts-` + sc.ID + `" data-ignore-morph`, // morph-ignored prototype host
				`class="device phone"`, `data-p="back"`, `data-p="reset"`, `data-p="err"`, `data-p="role"`,
				`<div class="pp" data-screen="` + sc.ID + `"`, // first paint: the home screen
				"<b class=\"fh-name\">" + sc.Name + "</b>",
			} {
				if !strings.Contains(f, want) {
					t.Errorf("%s: frame %s misses %s", u, sc.ID, want)
				}
			}
			for _, r := range sc.ActorRoleIDs {
				key := e.app.Head().Snapshot.ActorRoles[r].Key
				if !strings.Contains(f, `<span class="tag tag-role">`+key+`</span>`) {
					t.Errorf("%s: frame %s misses role %s", u, sc.ID, key)
				}
			}
			if !strings.Contains(page, `data-jump="`+sc.ID+`"`) {
				t.Errorf("journey strip misses step for %s", sc.ID)
			}
		}
		// every screen page is available to navigate to, once, in the hidden source
		src := page[strings.Index(page, `id="pp-src-wf_posts"`):]
		src = src[:strings.Index(src, `<script type="application/json" class="proto-data"`)]
		for _, sc := range w.Screens {
			if strings.Count(src, `data-screen="`+sc.ID+`"`) != 1 {
				t.Errorf("pp-src should carry screen %s once", sc.ID)
			}
		}
		// journey steps map to BPMN nodes: Compose realises Create post + POST_TOO_LONG
		if !strings.Contains(page, `class="bn bn-task" data-node="n_create"`) || !strings.Contains(page, `class="bn bn-error" data-node="n_too_long"`) {
			t.Errorf("journey strip does not map steps to flow nodes")
		}
		if !strings.Contains(page, `class="jr-link jr-ok"`) || !strings.Contains(page, `class="jr-link jr-nav"`) || !strings.Contains(page, `class="jr-link jr-handoff"`) {
			t.Errorf("journey links (ok / nav / handoff) missing")
		}
	}
}

func TestWireframeEveryActionShowsIntentKey(t *testing.T) {
	e := newEnv(t)
	sn := e.app.Head().Snapshot
	_, page := e.get(e.client(seed.Ana), "/p/acme/wireframe")
	n := 0
	for _, sc := range sn.Wireframes["wf_posts"].Screens {
		f := frameHTML(page, sc.ID)
		for _, cp := range sc.Components {
			if cp.Kind != "action" {
				continue
			}
			n++
			key := sn.Intents[cp.IntentID].Key
			c := compHTML(f, cp.ID)
			if !strings.Contains(c, `data-act="`+cp.ID+`"`) || !strings.Contains(c, `<code class="ikey">`+key+`</code>`) {
				t.Errorf("action %s on %s does not show intent key %s:\n%s", cp.ID, sc.ID, key, c)
			}
			for code := range cp.OnError {
				if !strings.Contains(c, `>`+code+`</span>`) {
					t.Errorf("action %s does not show on_error %s", cp.ID, code)
				}
			}
			if !strings.Contains(page, `class="ichip" data-ikey="`+key+`"`) {
				t.Errorf("intent rail misses %s", key)
			}
		}
	}
	if n < 5 {
		t.Fatalf("expected the seed's 5 actions, saw %d", n)
	}
	// the menu glyph in "React" + down-triangle becomes an icon, not text
	if c := compHTML(frameHTML(page, "scr_feed"), "c_feed_react"); !strings.Contains(c, `>React<svg class="ic"`) || !strings.Contains(c, `#i-chevron-down`) {
		t.Errorf("React menu should render a chevron icon: %s", c)
	}
	// bound fields show their intent constraints: body max 500 -> counter 0/500
	body := compHTML(frameHTML(page, "scr_compose"), "c_compose_body")
	for _, want := range []string{`data-count="c_compose_body" data-max="500">0/500</span>`, `<code class="bind">create.input.body</code>`, `>max 500 chars<`, `>required<`} {
		if !strings.Contains(body, want) {
			t.Errorf("body field misses %s:\n%s", want, body)
		}
	}
}

func TestWireframePrototypeModel(t *testing.T) {
	e := newEnv(t)
	_, page := e.get(e.client(seed.Ana), "/p/acme/wireframe")
	d, ver, _ := protoOf(t, page)
	if !strings.Contains(page, `id="pp-src-wf_posts" hidden data-ver="`+ver+`"`) {
		t.Fatalf("page source and model versions differ")
	}
	if d.WF != "wf_posts" || strings.Join(d.Roles, ",") != "member,moderator" {
		t.Fatalf("model header: %+v %v", d.WF, d.Roles)
	}
	for _, want := range []string{"ALREADY_REPORTED", "AUTHOR_MUTED", "POST_NOT_FOUND", "POST_TOO_LONG"} {
		if !strings.Contains(strings.Join(d.Codes, " "), want) {
			t.Errorf("error codes miss %s: %v", want, d.Codes)
		}
	}
	pub := d.Comps["c_compose_publish"]
	if pub.Intent != "social.post.create" || pub.OnSuccess != "scr_feed" || pub.Node != "n_create" || pub.LenCode != "POST_TOO_LONG" {
		t.Errorf("publish: %+v", pub)
	}
	errs := map[string]string{}
	for _, r := range pub.OnError {
		errs[r.Code] = r.Kind + "|" + r.Text + "|" + r.Node
	}
	if errs["POST_TOO_LONG"] != "inline|shorten your post|n_too_long" || errs["AUTHOR_MUTED"] != "banner|you are muted|" {
		t.Errorf("publish on_error routes: %v", errs)
	}
	if tr := pub.Trans; tr == nil || tr.Entity != "Post" || strings.Join(tr.From, ",") != "none" || tr.Pick != -1 || tr.Via != "Flagged terms?" ||
		strings.Join(tr.To, ",") != "published,pending_review" {
		t.Errorf("publish transition (default branch of Flagged terms? first): %+v", pub.Trans)
	}
	keep, hide := d.Comps["c_modq_keep"], d.Comps["c_modq_hide"]
	if keep.Trans == nil || hide.Trans == nil || keep.Trans.To[keep.Trans.Pick] != "published" || hide.Trans.To[hide.Trans.Pick] != "hidden" {
		t.Errorf("moderate Keep/Hide must pick published/hidden: %+v %+v", keep.Trans, hide.Trans)
	}
	if rep := d.Comps["c_feed_report"]; rep.Trans == nil || rep.Trans.From[0] != "published" || rep.Trans.To[0] != "flagged" || !rep.Modal || len(rep.Inputs) != 2 {
		t.Errorf("report: %+v", rep)
	}
	if r := d.Comps["c_feed_react"]; !r.Menu || r.Modal || r.Label != "React" || len(r.Inputs) != 1 || strings.Join(r.Inputs[0].Enum, ",") != "like,clap,fire" {
		t.Errorf("react menu: %+v", r)
	}
	if nv := d.Comps["c_feed_new"]; nv.Kind != "nav" || nv.Target != "scr_compose" {
		t.Errorf("new post nav: %+v", nv)
	}
	if b := d.Comps["c_compose_body"]; b.Field == nil || b.Field.MaxLength != 500 || !b.Field.Required {
		t.Errorf("body field constraints: %+v", b.Field)
	}
	if s := d.Screens["scr_modq"]; s.Name != "Moderation queue" || strings.Join(s.Roles, ",") != "moderator" {
		t.Errorf("modq screen: %+v", s)
	}
}

// A hostile label or route cannot close the JSON script or inject markup.
func TestWireframePrototypeJSONEscaped(t *testing.T) {
	data := seed.Build()
	sn := data.Versions[len(data.Versions)-1].Snapshot
	evil := `</script><script>alert(1)</script><b x='1'>&amp;`
	comps := sn.Wireframes["wf_posts"].Screens[1].Components
	for i := range comps {
		if comps[i].ID == "c_compose_publish" {
			comps[i].Label = "Publish " + evil
			comps[i].OnError["POST_TOO_LONG"] = "inline: " + evil
		}
	}
	bus := realtime.NewBus()
	hub := realtime.NewHub(bus)
	a := app.New(store.NewMemory(data), bus)
	ts := httptest.NewServer(web.New(a, bus, hub, web.Options{Heartbeat: 50 * time.Millisecond}).Handler())
	t.Cleanup(ts.Close)
	e := &env{t: t, ts: ts, app: a, hub: hub}
	_, page := e.get(e.client(seed.Ana), "/p/acme/wireframe")
	if strings.Contains(page, "<script>alert(1)") {
		t.Fatalf("raw script injected into the page")
	}
	d, _, raw := protoOf(t, page)
	if strings.ContainsAny(raw, "<>") || !strings.Contains(raw, `\u003c/script\u003e`) || !strings.Contains(raw, `\u0026amp;`) {
		t.Fatalf("JSON not HTML-safe: %s", raw)
	}
	pub := d.Comps["c_compose_publish"]
	if pub.Label != "Publish "+evil {
		t.Errorf("label did not round-trip: %q", pub.Label)
	}
	found := false
	for _, r := range pub.OnError {
		found = found || (r.Code == "POST_TOO_LONG" && r.Text == evil)
	}
	if !found {
		t.Errorf("route text did not round-trip: %+v", pub.OnError)
	}
	// and in the markup it is text, not tags
	if !strings.Contains(page, html.EscapeString("Publish "+evil)) {
		t.Errorf("label not HTML-escaped in the frame")
	}
}

// After CR-0001 (body max 500 -> 1000) is approved, Compose post is stale;
// regenerating clears it and adds the photo picker.
func TestWireframeStaleAfterLongerPostsCR(t *testing.T) {
	e := newEnv(t)
	ana, mario := e.client(seed.Ana), e.client(seed.Mario)
	_, body := e.post(ana, "/p/acme/agent/intents-bpmn?branch=social.posts", `{"prompt":"`+seed.DemoPrompt+`"}`)
	m := regexp.MustCompile(`/p/acme/drafts/(drf_\d+)/commit`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no draft")
	}
	e.post(ana, "/p/acme/drafts/"+m[1]+"/commit", `{"reason":"Client wants longer posts (call 12 Dec)"}`)
	if code, _ := e.post(mario, "/p/acme/crs/CR-0001/decide?d=approve&base=3", `{"comment":"ok"}`); code != 200 || e.app.Head().Number != 4 {
		t.Fatalf("approve failed (HEAD v%d)", e.app.Head().Number)
	}
	_, page := e.get(ana, "/p/acme/wireframe")
	if !strings.Contains(page, `class="frame is-stale`) || !strings.Contains(page, "Stale</span>") || !strings.Contains(page, "1 stale screen<") {
		t.Fatalf("Compose screen should show stale")
	}
	compose := frameHTML(page, "scr_compose")
	if !strings.HasPrefix(compose, `<article class="frame is-stale`) || !strings.Contains(compose, "A bound intent changed after this screen was generated") {
		t.Errorf("stale markup not on the Compose frame")
	}
	if strings.HasPrefix(frameHTML(page, "scr_feed"), `<article class="frame is-stale`) {
		t.Errorf("Feed must not be stale")
	}
	// the counter follows the intent (1000), the stale hint still says 0/500
	if b := compHTML(compose, "c_compose_body"); !strings.Contains(b, `data-max="1000">0/1000<`) || !strings.Contains(b, "counter 0/500") {
		t.Errorf("stale body field: %s", b)
	}
	if !strings.Contains(page, "Regenerate stale screens</button>") {
		t.Errorf("Ana should see Regenerate stale screens")
	}
	// the header button sends its own prompt, not whatever is in the composer
	if !strings.Contains(page, `, {payload: {prompt: 'Regenerate stale screens'}})">`) {
		t.Errorf("header Regenerate does not send the literal prompt")
	}
	d, _, _ := protoOf(t, page)
	if f := d.Comps["c_compose_body"].Field; f == nil || f.MaxLength != 1000 {
		t.Errorf("model max_length after CR: %+v", f)
	}

	_, body = e.post(ana, "/p/acme/agent/wireframe?branch=social.posts", `{"prompt":"Regenerate stale screens"}`)
	m = regexp.MustCompile(`/p/acme/drafts/(drf_\d+)/commit`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no wireframe draft")
	}
	e.post(ana, "/p/acme/drafts/"+m[1]+"/commit", `{"reason":"Regenerate stale screens after CR-0001"}`)
	_, page = e.get(ana, "/p/acme/wireframe")
	if strings.Contains(page, `class="frame is-stale`) {
		t.Errorf("no screen should be stale after regenerating")
	}
	compose = frameHTML(page, "scr_compose")
	if !strings.Contains(compose, `data-cid="c_compose_photo"`) || !strings.Contains(compose, "Add a photo") || !strings.Contains(compose, ">image/*<") {
		t.Errorf("photo picker missing after regenerate")
	}
	if b := compHTML(compose, "c_compose_body"); !strings.Contains(b, "counter 0/1000") {
		t.Errorf("regenerated hint: %s", b)
	}
}
