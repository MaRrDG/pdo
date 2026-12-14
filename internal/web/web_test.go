package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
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

type env struct {
	t   *testing.T
	ts  *httptest.Server
	app *app.App
	hub *realtime.Hub
}

func newEnv(t *testing.T) *env {
	bus := realtime.NewBus()
	hub := realtime.NewHub(bus)
	a := app.New(store.NewMemory(seed.Build()), bus)
	srv := web.New(a, bus, hub, web.Options{Heartbeat: 50 * time.Millisecond})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return &env{t: t, ts: ts, app: a, hub: hub}
}

// client signs in as user and returns a cookie-carrying client.
func (e *env) client(user string) *http.Client {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := c.PostForm(e.ts.URL+"/signin", url.Values{"user": {user}})
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		e.t.Fatalf("signin status %d", resp.StatusCode)
	}
	return c
}

func (e *env) get(c *http.Client, path string) (int, string) {
	resp, err := c.Get(e.ts.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.ReplaceAll(string(b), `\/`, "/") // undo JS-string escaping of URLs
}

func (e *env) post(c *http.Client, path, signals string) (int, string) {
	req, _ := http.NewRequest(http.MethodPost, e.ts.URL+path, strings.NewReader(signals))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Datastar-Request", "true")
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.ReplaceAll(string(b), `\/`, "/") // undo JS-string escaping of URLs
}

func TestDemoScriptOverHTTP(t *testing.T) {
	e := newEnv(t)
	ana := e.client(seed.Ana)
	mario := e.client(seed.Mario)
	client := e.client(seed.Client)

	// Every page renders for every user.
	for _, v := range []string{"brief", "plan", "intents", "wireframe", "approvals", "export", "history"} {
		for _, c := range []*http.Client{ana, mario, client} {
			if code, body := e.get(c, "/p/acme/"+v); code != 200 || !strings.Contains(body, `id="view-content"`) {
				t.Fatalf("GET %s = %d", v, code)
			}
		}
	}
	// Unauthenticated GET redirects to sign-in.
	plain := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if code, _ := e.get(plain, "/p/acme/intents"); code != http.StatusSeeOther {
		t.Fatalf("expected redirect, got %d", code)
	}

	// Step 3: Ana asks the Intents agent; the proposal streams; commit -> CR.
	code, body := e.post(ana, "/p/acme/agent/intents-bpmn?branch=social.posts", `{"prompt":"`+seed.DemoPrompt+`"}`)
	if code != 200 || !strings.Contains(body, "event: datastar-patch-elements") {
		t.Fatalf("agent: %d %s", code, body)
	}
	if !strings.Contains(body, "Needs approval: LOCKED") {
		t.Fatalf("expected per-op LOCKED badges in the streamed draft:\n%s", body)
	}
	m := regexp.MustCompile(`/p/acme/drafts/(drf_\d+)/commit`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no commit url in agent response")
	}
	code, body = e.post(ana, "/p/acme/drafts/"+m[1]+"/commit", `{"reason":"Client wants longer posts (call 12 Dec)"}`)
	if code != 200 || !strings.Contains(body, "CR-0001") || !strings.Contains(body, "Needs approval: LOCKED") {
		t.Fatalf("commit: %d %s", code, body)
	}
	cr := e.app.ChangeRequest("CR-0001")
	if cr == nil || cr.Status != "proposed" || e.app.Head().Number != 3 {
		t.Fatalf("CR not created or HEAD moved")
	}

	// Ana cannot approve her own CR over HTTP either.
	_, body = e.post(ana, "/p/acme/crs/CR-0001/decide?d=approve&base=3", `{"comment":""}`)
	if !strings.Contains(body, "OWN_CHANGE_REQUEST") || e.app.Head().Number != 3 {
		t.Fatalf("own-CR approval not refused: %s", body)
	}
	// Mario sees the approve button; Ana does not.
	if _, page := e.get(mario, "/p/acme/approvals?cr=CR-0001"); !strings.Contains(page, "d=approve") || !strings.Contains(page, "REQ-004") {
		t.Fatalf("Mario should see Approve and trace REQ-004")
	}
	if _, page := e.get(ana, "/p/acme/approvals?cr=CR-0001"); strings.Contains(page, "d=approve") {
		t.Fatalf("Ana must not see Approve on her own CR")
	}

	// Step 4: Mario approves -> v4; Compose stale.
	code, body = e.post(mario, "/p/acme/crs/CR-0001/decide?d=approve&base=3", `{"comment":"ok"}`)
	if code != 200 || e.app.Head().Number != 4 {
		t.Fatalf("approve: %d %s (HEAD v%d)", code, body, e.app.Head().Number)
	}
	if _, page := e.get(ana, "/p/acme/wireframe"); !strings.Contains(page, `class="frame is-stale`) || !strings.Contains(page, "Stale</span>") {
		t.Fatalf("Compose screen should show stale")
	}

	// Step 5: Ana regenerates stale screens -> v5.
	_, body = e.post(ana, "/p/acme/agent/wireframe?branch=social.posts", `{"prompt":"Regenerate stale screens"}`)
	m = regexp.MustCompile(`/p/acme/drafts/(drf_\d+)/commit`).FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("no wireframe draft: %s", body)
	}
	e.post(ana, "/p/acme/drafts/"+m[1]+"/commit", `{"reason":"Regenerate stale screens after CR-0001"}`)
	if e.app.Head().Number != 5 {
		t.Fatalf("expected v5, got v%d", e.app.Head().Number)
	}

	// Step 6: Client asks the agent -> no permission to propose; nothing written.
	_, body = e.post(client, "/p/acme/agent/intents-bpmn?branch=social.posts", `{"prompt":"`+seed.DemoPrompt+`"}`)
	if !strings.Contains(body, "No permission to propose") || e.app.Head().Number != 5 || len(e.app.ChangeRequests()) != 1 {
		t.Fatalf("client agent must be refused: %s", body)
	}
	if _, page := e.get(client, "/p/acme/intents"); !strings.Contains(page, "Read only") {
		t.Fatalf("client should see read-only badges")
	}

	// Step 7: Mario validates the wireframe, exports, downloads.
	e.post(mario, "/p/acme/validate?type=wireframe&id=wf_posts", `{}`)
	if e.app.Head().Number != 6 {
		t.Fatalf("expected v6, got v%d", e.app.Head().Number)
	}
	_, body = e.post(mario, "/p/acme/export/run", `{}`)
	if !strings.Contains(body, "Export ready") {
		t.Fatalf("export: %s", body)
	}
	resp, err := mario.Get(e.ts.URL + "/p/acme/export/package.json")
	if err != nil {
		t.Fatal(err)
	}
	pkg, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(pkg), `"format": "pdo.package/v0.1"`) || !strings.Contains(string(pkg), `"number": 6`) {
		t.Fatalf("download: %d %s", resp.StatusCode, pkg[:min(len(pkg), 200)])
	}
	if code, _ := e.get(client, "/p/acme/export/package.json"); code != http.StatusForbidden {
		t.Fatalf("client download should be forbidden, got %d", code)
	}

	// Reset restores v3.
	e.post(client, "/p/acme/reset", `{}`)
	if e.app.Head().Number != 3 {
		t.Fatal("reset failed")
	}
}

func TestStreamEmitsPatchesAndPresence(t *testing.T) {
	e := newEnv(t)
	ana := e.client(seed.Ana)
	mario := e.client(seed.Mario)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.ts.URL+"/p/acme/stream?view=intents&tab=t1&branch=social.posts", nil)
	req.Header.Set("Datastar-Request", "true")
	resp, err := mario.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type %q", ct)
	}
	if resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatal("missing X-Accel-Buffering: no")
	}
	lines := make(chan string, 1000)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<22)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	waitFor := func(substr string) {
		t.Helper()
		for {
			select {
			case l, ok := <-lines:
				if !ok {
					t.Fatalf("stream closed before %q", substr)
				}
				if strings.Contains(l, substr) {
					return
				}
			case <-ctx.Done():
				t.Fatalf("timeout waiting for %q", substr)
			}
		}
	}
	waitFor("event: datastar-patch-elements")
	waitFor(`id="presence-bar"`)
	waitFor(": heartbeat")
	// Ana focuses social.post.create on her own tab: Mario's stream re-renders.
	if e.hub.Count() != 1 {
		t.Fatalf("expected 1 presence entry, got %d", e.hub.Count())
	}
	// Ana's tab joins via its own stream; simulate with a second stream + presence POST.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	req2, _ := http.NewRequestWithContext(ctx2, http.MethodGet, e.ts.URL+"/p/acme/stream?view=intents&tab=t2&branch=social.posts", nil)
	resp2, err := ana.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	go io.Copy(io.Discard, resp2.Body)
	deadline := time.Now().Add(time.Second)
	for e.hub.Count() < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	e.post(ana, "/p/acme/presence?tab=t2&view=intents&branch=social.posts", `{"sel":"social.post.create"}`)
	waitFor("Ana is viewing")
}

// Review fixes 3/5/7 over HTTP: oversize bodies refused, presence accepts
// only known focus values for the caller's own tab, decide needs the base.
func TestHTTPHardening(t *testing.T) {
	e := newEnv(t)
	ana := e.client(seed.Ana)
	code, _ := e.post(ana, "/p/acme/presence?tab=t1", `{"sel":"`+strings.Repeat("x", 70<<10)+`"}`)
	if code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize body: status %d", code)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.ts.URL+"/p/acme/stream?view=intents&tab=t9", nil)
	resp, err := ana.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	go io.Copy(io.Discard, resp.Body)
	deadline := time.Now().Add(time.Second)
	for e.hub.Count() < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	focus := func(sel string) string {
		e.post(ana, "/p/acme/presence?tab=t9&view=intents", `{"sel":`+strconvQuote(sel)+`}`)
		p, _ := e.hub.Get(seed.Ana, "t9")
		return p.Focus
	}
	if f := focus("social.post.create"); f != "social.post.create" {
		t.Fatalf("known intent key rejected: %q", f)
	}
	if f := focus("x' || alert(1) || '"); f != "" {
		t.Fatalf("unknown focus accepted: %q", f)
	}
	// Mario cannot drive Ana's tab.
	e.post(e.client(seed.Mario), "/p/acme/presence?tab=t9&view=intents", `{"sel":"social.post.create"}`)
	if p, _ := e.hub.Get(seed.Ana, "t9"); p.Focus != "" {
		t.Fatalf("another user changed ana's presence: %q", p.Focus)
	}
	_, body := e.post(e.client(seed.Mario), "/p/acme/crs/CR-0001/decide?d=approve", `{"comment":""}`)
	if !strings.Contains(body, "missing CR base version") {
		t.Fatalf("decide without base: %s", body)
	}
}

func strconvQuote(s string) string { b, _ := json.Marshal(s); return string(b) }
