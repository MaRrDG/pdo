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

// newLiveEnv is newEnv plus the live layers (cursor coalescing) running, with
// the simulated teammate off.
//
// Determinism: presence publishes are made synchronous (Debounce 0), so each
// stream join puts exactly one presence event on the bus inside Join. The
// returned probe is a bus subscriber opened before any stream. Every full page
// re-render is caused by a bus event, so a test counts the join events on the
// probe (awaitJoins) and then asserts that the probe stays empty: that proves
// an endpoint caused no re-render without depending on wall-clock windows.
func newLiveEnv(t *testing.T) (*env, *web.Server, <-chan realtime.ProjectEvent) {
	return newLiveEnvWith(t, web.Options{Heartbeat: time.Second})
}

func newLiveEnvWith(t *testing.T, opt web.Options) (*env, *web.Server, <-chan realtime.ProjectEvent) {
	bus := realtime.NewBus()
	hub := realtime.NewHub(bus)
	hub.Debounce = 0
	probe, unsub := bus.Subscribe()
	a := app.New(store.NewMemory(seed.Build()), bus)
	srv := web.New(a, bus, hub, opt)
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
		unsub()
	})
	return &env{t: t, ts: ts, app: a, hub: hub}, srv, probe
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

// collect drains events for d. Only used for negative checks ("never sees").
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

// awaitEvent reads events until match returns true; it fails after 5s.
func awaitEvent(t *testing.T, ch <-chan string, what string, match func(string) bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				t.Fatalf("stream closed waiting for %s", what)
			}
			if match(ev) {
				return
			}
		case <-deadline:
			t.Fatalf("timeout waiting for %s", what)
		}
	}
}

// awaitJoins consumes the n presence events published by n stream joins.
// After it returns, nothing the joins caused is still to be published.
func awaitJoins(t *testing.T, e *env, probe <-chan realtime.ProjectEvent, n int) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for got := 0; got < n; {
		select {
		case ev := <-probe:
			if ev.Kind != realtime.KindPresence {
				t.Fatalf("unexpected bus event %+v", ev)
			}
			got++
		case <-deadline:
			t.Fatalf("saw %d join events, want %d (hub count %d)", got, n, e.hub.Count())
		}
	}
}

// assertQuietBus fails if anything was published since the probe was last read.
func assertQuietBus(t *testing.T, probe <-chan realtime.ProjectEvent, what string) {
	t.Helper()
	select {
	case ev := <-probe:
		t.Fatalf("%s published a bus event (re-renders every open page): %+v", what, ev)
	default:
	}
}

func isFullRender(ev string) bool {
	return strings.Contains(ev, `id="view-content"`) || strings.Contains(ev, `id="topbar"`)
}

func TestCursorEndpoint(t *testing.T) {
	e, srv, probe := newLiveEnv(t)
	ana, mario, client := e.client(seed.Ana), e.client(seed.Mario), e.client(seed.Client)

	// no live stream for the tab yet: refused
	if code, _ := e.post(ana, "/p/acme/cursor?tab=a1", `{"a":"view","x":0.5,"y":0.5}`); code != http.StatusConflict {
		t.Fatalf("cursor without stream: %d", code)
	}
	marioEv := e.sseEvents(mario, "intents", "m1")
	clientEv := e.sseEvents(client, "plan", "c1")
	anaEv := e.sseEvents(ana, "intents", "a1")
	awaitJoins(t, e, probe, 3)

	// clamped, anchor-relative, selection anchor carried; publishes nothing
	if code, body := e.post(ana, "/p/acme/cursor?tab=a1", `{"a":"int-social.post.create","x":1.7,"y":-3,"s":"node-n_create"}`); code != http.StatusNoContent {
		t.Fatalf("cursor: %d %s", code, body)
	}
	assertQuietBus(t, probe, "a cursor POST")
	c, ok := srv.Cursors().Get(seed.Ana, "a1")
	if !ok || c.X != 1 || c.Y != 0 || c.View != "intents" || c.Sel != "node-n_create" {
		t.Fatalf("stored cursor %+v", c)
	}

	// Mario (same view) gets Ana's cursor in a cursor-layer-only patch. Full
	// renders read on the way are the join re-renders still being written
	// (their bus events were consumed by awaitJoins), not cursor effects.
	late := 0
	var marioLayer string
	awaitEvent(t, marioEv, "Ana's cursor on Mario's stream", func(ev string) bool {
		if !strings.Contains(ev, `id="cursor-layer"`) || !strings.Contains(ev, `data-u="usr_ana"`) {
			if isFullRender(ev) {
				late++
			}
			return false
		}
		if isFullRender(ev) {
			t.Fatalf("cursor patch carries page fragments:\n%.300s", ev)
		}
		for _, want := range []string{`data-a="int-social.post.create"`, `data-x="1.0000"`, `data-y="0.0000"`, `data-s="node-n_create"`, ">Ana<"} {
			if !strings.Contains(ev, want) {
				t.Fatalf("cursor patch lacks %s:\n%s", want, ev)
			}
		}
		marioLayer = ev
		return true
	})
	t.Logf("full renders read before the cursor patch (initial + join re-renders): %d", late)
	// Client is on another view: never sees Ana's cursor.
	for _, ev := range collect(clientEv, 100*time.Millisecond) {
		if strings.Contains(ev, `data-u="usr_ana"`) {
			t.Fatalf("cursor leaked to another view:\n%s", ev)
		}
	}
	// Review fix 3: the layer is rendered once per view per tick and shared,
	// so Ana receives the very same bytes as Mario (her own cursor included;
	// live.js hides body[data-me]'s cursors client-side).
	awaitEvent(t, anaEv, "the shared cursor layer on Ana's stream", func(ev string) bool {
		if !strings.Contains(ev, `id="cursor-layer"`) || !strings.Contains(ev, `data-u="usr_ana"`) {
			return false
		}
		if ev != marioLayer {
			t.Fatalf("viewers of one view got different cursor layers:\n%s\n---\n%s", ev, marioLayer)
		}
		return true
	})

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
	assertQuietBus(t, probe, "cursor traffic")
}

func TestChatEndpoint(t *testing.T) {
	e, srv, probe := newLiveEnv(t)
	srv.Cursors().ChatTTL = 150 * time.Millisecond
	ana, mario := e.client(seed.Ana), e.client(seed.Mario)
	marioEv := e.sseEvents(mario, "intents", "m1")
	_ = e.sseEvents(ana, "intents", "a1")
	awaitJoins(t, e, probe, 2)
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
	assertQuietBus(t, probe, "chat")

	// the bubble shows (escaped), then a later cursor layer comes without it
	const escaped = "&lt;img src=x onerror=alert(1)&gt; checking the error path"
	checkLayer := func(ev string) bool {
		if strings.Contains(ev, "<img src=x") {
			t.Fatalf("chat not escaped:\n%s", ev)
		}
		return strings.Contains(ev, `id="cursor-layer"`)
	}
	awaitEvent(t, marioEv, "chat bubble", func(ev string) bool {
		return checkLayer(ev) && strings.Contains(ev, escaped)
	})
	awaitEvent(t, marioEv, "chat bubble to expire", func(ev string) bool {
		return checkLayer(ev) && !strings.Contains(ev, escaped)
	})
	if e.app.Head().Number != head {
		t.Fatal("chat must never write a version")
	}
	assertQuietBus(t, probe, "chat expiry")
}

func TestActFlagGoesThroughPolicyOverHTTP(t *testing.T) {
	e := newEnv(t)
	e.app.Limits.FlagEvery = 0 // flag rate: TestFlagLimitsOverHTTP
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
