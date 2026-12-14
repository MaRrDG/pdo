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
	"pdo/internal/store"
	"pdo/internal/web"
)

// liveEnv is newEnv plus the live layers (cursor coalescing) running. The
// simulated teammate is off so frames are deterministic.
func newLiveEnv(t *testing.T) (*env, *web.Server) {
	bus := realtime.NewBus()
	hub := realtime.NewHub(bus)
	a := app.New(store.NewMemory(seed.Build()), bus)
	srv := web.New(a, bus, hub, web.Options{Heartbeat: time.Second})
	srv.Sim().SetEnabled(false)
	srv.Cursors().Tick = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Run(ctx); close(done) }()
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		cancel()
		<-done
	})
	return &env{t: t, ts: ts, app: a, hub: hub}, srv
}

// sseEvents opens a stream and returns its events (one string per event).
func (e *env) sseEvents(c *http.Client, view, tab string) <-chan string {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	e.t.Cleanup(cancel)
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, e.ts.URL+"/p/acme/stream?view="+view+"&tab="+tab, nil)
	req.Header.Set("Datastar-Request", "true")
	resp, err := c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { resp.Body.Close() })
	out := make(chan string, 1000)
	go func() {
		defer close(out)
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 1<<20), 1<<23)
		var b strings.Builder
		for sc.Scan() {
			if sc.Text() == "" {
				if b.Len() > 0 {
					out <- b.String()
					b.Reset()
				}
				continue
			}
			b.WriteString(sc.Text())
			b.WriteByte('\n')
		}
	}()
	return out
}

// collect drains events for d.
func collect(ch <-chan string, d time.Duration) []string {
	var got []string
	deadline := time.After(d)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return got
			}
			got = append(got, ev)
		case <-deadline:
			return got
		}
	}
}

func waitPresence(t *testing.T, e *env, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for e.hub.Count() < n {
		if time.Now().After(deadline) {
			t.Fatalf("presence count %d, want %d", e.hub.Count(), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestCursorEndpoint(t *testing.T) {
	e, srv := newLiveEnv(t)
	ana, mario, client := e.client(seed.Ana), e.client(seed.Mario), e.client(seed.Client)

	// no live stream for the tab yet: refused
	if code, _ := e.post(ana, "/p/acme/cursor?tab=a1", `{"a":"view","x":0.5,"y":0.5}`); code != http.StatusConflict {
		t.Fatalf("cursor without stream: %d", code)
	}
	marioEv := e.sseEvents(mario, "intents", "m1")
	clientEv := e.sseEvents(client, "plan", "c1")
	anaEv := e.sseEvents(ana, "intents", "a1")
	waitPresence(t, e, 3)
	collect(marioEv, 300*time.Millisecond) // initial renders + presence re-renders
	collect(clientEv, 100*time.Millisecond)
	collect(anaEv, 100*time.Millisecond)

	// clamped, anchor-relative, selection anchor carried
	if code, body := e.post(ana, "/p/acme/cursor?tab=a1", `{"a":"int-social.post.create","x":1.7,"y":-3,"s":"node-n_create"}`); code != http.StatusNoContent {
		t.Fatalf("cursor: %d %s", code, body)
	}
	c, ok := srv.Cursors().Get(seed.Ana, "a1")
	if !ok || c.X != 1 || c.Y != 0 || c.View != "intents" || c.Sel != "node-n_create" {
		t.Fatalf("stored cursor %+v", c)
	}

	// Mario (same view) gets a cursor-layer patch, and only that.
	var seen bool
	for _, ev := range collect(marioEv, 300*time.Millisecond) {
		if strings.Contains(ev, `id="view-content"`) || strings.Contains(ev, `id="topbar"`) {
			t.Fatalf("cursor traffic caused a full re-render:\n%.300s", ev)
		}
		if strings.Contains(ev, `id="cursor-layer"`) && strings.Contains(ev, `data-u="usr_ana"`) {
			seen = true
			for _, want := range []string{`data-a="int-social.post.create"`, `data-x="1.0000"`, `data-y="0.0000"`, `data-s="node-n_create"`, ">Ana<"} {
				if !strings.Contains(ev, want) {
					t.Fatalf("cursor patch lacks %s:\n%s", want, ev)
				}
			}
		}
	}
	if !seen {
		t.Fatal("Mario did not get Ana's cursor")
	}
	// Client is on another view: never sees Ana's cursor.
	for _, ev := range collect(clientEv, 100*time.Millisecond) {
		if strings.Contains(ev, `data-u="usr_ana"`) {
			t.Fatalf("cursor leaked to another view:\n%s", ev)
		}
	}
	// Ana does not get her own cursor back.
	for _, ev := range collect(anaEv, 100*time.Millisecond) {
		if strings.Contains(ev, `data-u="usr_ana"`) {
			t.Fatalf("own cursor echoed:\n%s", ev)
		}
	}

	// bad input
	for _, body := range []string{`{"a":"<script>","x":0,"y":0}`, `{"a":"view","x":0,"y":0,"s":"a b"}`, `not json`} {
		if code, _ := e.post(ana, "/p/acme/cursor?tab=a1", body); code != http.StatusBadRequest {
			t.Fatalf("%s: %d", body, code)
		}
	}
	// per-tab rate limit (the client sends at most 12/s; the server allows 20/s)
	limited := 0
	for i := 0; i < 30; i++ {
		if code, _ := e.post(ana, "/p/acme/cursor?tab=a1", `{"a":"view","x":0.5,"y":0.5}`); code == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited == 0 {
		t.Fatal("no 429 after 30 cursor updates in a burst")
	}
}

func TestChatEndpoint(t *testing.T) {
	e, srv := newLiveEnv(t)
	srv.Cursors().ChatTTL = 150 * time.Millisecond
	ana, mario := e.client(seed.Ana), e.client(seed.Mario)
	marioEv := e.sseEvents(mario, "intents", "m1")
	_ = e.sseEvents(ana, "intents", "a1")
	waitPresence(t, e, 2)
	collect(marioEv, 300*time.Millisecond)
	head := e.app.Head().Number

	if code, _ := e.post(ana, "/p/acme/chat?tab=a1", `{"a":"view","x":0.5,"y":0.5,"t":"`+strings.Repeat("x", 141)+`"}`); code != http.StatusBadRequest {
		t.Fatalf("141 chars: %d", code)
	}
	if code, _ := e.post(ana, "/p/acme/chat?tab=a1", `{"a":"view","x":0.5,"y":0.5,"t":"   "}`); code != http.StatusBadRequest {
		t.Fatalf("blank: %d", code)
	}
	evil := `<img src=x onerror=alert(1)> checking the error path`
	if code, body := e.post(ana, "/p/acme/chat?tab=a1", `{"a":"int-social.post.create","x":0.2,"y":0.8,"t":"`+strings.ReplaceAll(evil, `"`, `\"`)+`"}`); code != http.StatusNoContent {
		t.Fatalf("chat: %d %s", code, body)
	}
	if code, _ := e.post(ana, "/p/acme/chat?tab=a1", `{"a":"view","x":0.5,"y":0.5,"t":"again"}`); code != http.StatusTooManyRequests {
		t.Fatalf("second chat within 1s: %d", code)
	}

	var shown, gone bool
	for _, ev := range collect(marioEv, 600*time.Millisecond) {
		if !strings.Contains(ev, `id="cursor-layer"`) {
			continue
		}
		if strings.Contains(ev, "<img src=x") {
			t.Fatalf("chat not escaped:\n%s", ev)
		}
		if strings.Contains(ev, "&lt;img src=x onerror=alert(1)&gt; checking the error path") {
			shown = true
		} else if shown {
			gone = true // a later layer without the bubble: it expired
		}
	}
	if !shown || !gone {
		t.Fatalf("chat shown=%v expired=%v", shown, gone)
	}
	if e.app.Head().Number != head {
		t.Fatal("chat must never write a version")
	}
}

func TestActFlagGoesThroughPolicyOverHTTP(t *testing.T) {
	e := newEnv(t)
	ana, client := e.client(seed.Ana), e.client(seed.Client)
	base := e.app.Head().Number

	// Ana on the Compose screen of the Posts wireframe: allowed -> new version.
	code, body := e.post(ana, "/p/acme/act/flag?tab=a1", `{"tgt":"screen:wf_posts/scr_compose","anc":"scr-scr_compose","flag":"Counter past 500?"}`)
	if code != 200 || e.app.Head().Number != base+1 {
		t.Fatalf("Ana flag: %d HEAD v%d\n%s", code, e.app.Head().Number, body)
	}
	if !strings.Contains(body, `id="ai-overlay"`) || !strings.Contains(body, `data-at="scr-scr_compose"`) {
		t.Fatalf("flag result not anchored to the screen:\n%s", body)
	}
	// Ana on a locked intent: change request.
	_, body = e.post(ana, "/p/acme/act/flag?tab=a1", `{"tgt":"intent:int_post_create","anc":"int-social.post.create","flag":"Photo required?"}`)
	if !strings.Contains(body, "CR-0001") || e.app.Head().Number != base+1 {
		t.Fatalf("Ana on locked intent should open a CR:\n%s", body)
	}
	// Client: denied, nothing written.
	_, body = e.post(client, "/p/acme/act/flag?tab=c1", `{"tgt":"screen:wf_posts/scr_compose","anc":"scr-scr_compose","flag":"Why?"}`)
	if !strings.Contains(body, "result deny") || e.app.Head().Number != base+1 || len(e.app.ChangeRequests()) != 1 {
		t.Fatalf("Client flag must be denied:\n%s", body)
	}
	// Unknown or malformed targets never reach the app.
	_, body = e.post(ana, "/p/acme/act/flag?tab=a1", `{"tgt":"requirement:req_1","flag":"x"}`)
	if !strings.Contains(body, "Select a branch") {
		t.Fatalf("bad target: %s", body)
	}
}

// The toolbar pre-evaluates per target: Client's targets say deny with a reason.
func TestToolbarTargetsArePreEvaluated(t *testing.T) {
	e := newEnv(t)
	_, page := e.get(e.client(seed.Client), "/p/acme/intents?branch=social.posts")
	if !strings.Contains(page, `data-tgt="intent:int_post_create"`) || !strings.Contains(page, `data-flag="deny"`) || !strings.Contains(page, `data-ai="0"`) {
		t.Fatal("Client targets should be pre-evaluated as deny / no AI")
	}
	_, page = e.get(e.client(seed.Ana), "/p/acme/intents?branch=social.posts")
	if !strings.Contains(page, `data-flag="approval"`) || !strings.Contains(page, `data-ai="1"`) {
		t.Fatal("Ana on locked intents: flag needs approval, AI allowed")
	}
}

// The streamed overlay ends with the pre-evaluated commit button.
func TestOverlayButtonsArePolicyLabelled(t *testing.T) {
	e := newEnv(t)
	_, body := e.post(e.client(seed.Ana), "/p/acme/act/propose?tab=a1",
		`{"tgt":"intent:int_post_create","anc":"int-social.post.create","ask":"`+seed.DemoPrompt+`"}`)
	for _, want := range []string{`id="ai-overlay"`, `data-at="int-social.post.create"`, `id="agent-log"`, "Send for approval", "Locked: intent social.post.create needs approval"} {
		if !strings.Contains(body, want) {
			t.Fatalf("overlay lacks %q:\n%s", want, body)
		}
	}
	_, body = e.post(e.client(seed.Mario), "/p/acme/act/refine?tab=m1", `{"tgt":"intent:int_post_create","anc":"int-social.post.create"}`)
	if !strings.Contains(body, "Apply with lock override") {
		t.Fatalf("Mario should get the lock-override apply:\n%s", body)
	}
	_, body = e.post(e.client(seed.Client), "/p/acme/act/refine?tab=c1", `{"tgt":"intent:int_post_create"}`)
	if !strings.Contains(body, "No permission to propose") || strings.Contains(body, "/commit") {
		t.Fatalf("Client must get no commit button:\n%s", body)
	}
}
