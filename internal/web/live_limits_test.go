package web_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"pdo/internal/app"
	"pdo/internal/realtime"
	"pdo/internal/seed"
	"pdo/internal/web"
)

// Review fix 3: a user gets at most MaxTabsPerUser live streams; the extra
// one gets a "too many tabs" toast and is closed. A reconnect of an existing
// tab is never refused.
func TestStreamCapPerUser(t *testing.T) {
	e, _, probe := newLiveEnvWith(t, web.Options{Heartbeat: time.Second, MaxTabsPerUser: 2})
	ana := e.client(seed.Ana)
	_ = e.sseEvents(ana, "intents", "a1")
	_ = e.sseEvents(ana, "plan", "a2")
	awaitJoins(t, e, probe, 2)
	third := e.sseEvents(ana, "brief", "a3")
	var got []string
	for ev := range third { // the server closes the refused stream
		got = append(got, ev)
	}
	if len(got) != 1 || !strings.Contains(got[0], "Too many open tabs (2)") {
		t.Fatalf("refused stream: %q", got)
	}
	if e.hub.Count() != 2 {
		t.Fatalf("presence count %d", e.hub.Count())
	}
	// same tab reconnecting is fine; other users are not affected
	_ = e.sseEvents(ana, "intents", "a1")
	_ = e.sseEvents(e.client(seed.Mario), "intents", "m1")
	awaitJoins(t, e, probe, 2)
	if e.hub.Count() != 3 {
		t.Fatalf("presence count %d after reconnect + Mario", e.hub.Count())
	}
}

// Review fix 2: the sim toggle goes through the debounced presence path and
// is rate-limited globally (any user may toggle it).
func TestSimToggleDebouncedAndRateLimited(t *testing.T) {
	e, srv, probe := newLiveEnv(t)
	srv.Sim().SetEnabled(true)
	_, body := e.post(e.client(seed.Client), "/p/acme/sim?on=0", "{}")
	if !strings.Contains(body, "Simulated teammate turned off") || srv.Sim().Enabled() {
		t.Fatalf("toggle off: %s", body)
	}
	select {
	case ev := <-probe:
		if ev.Kind != realtime.KindPresence || ev.Actor != "" {
			t.Fatalf("toggle must use the hub's presence broadcast: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no presence broadcast after the toggle")
	}
	_, body = e.post(e.client(seed.Mario), "/p/acme/sim?on=1", "{}")
	if !strings.Contains(body, "just toggled") || srv.Sim().Enabled() {
		t.Fatalf("second toggle within %s: %s", web.SimToggleEvery, body)
	}
	assertQuietBus(t, probe, "a refused sim toggle")
}

// Review fix 1: flag flood limits reach the user as toasts; nothing written.
func TestFlagLimitsOverHTTP(t *testing.T) {
	e := newEnv(t)
	ana := e.client(seed.Ana)
	flagAt := func(text string) string {
		_, body := e.post(ana, "/p/acme/act/flag?tab=a1", fmt.Sprintf(`{"tgt":"screen:wf_posts/scr_compose","anc":"scr-scr_compose","flag":%q}`, text))
		return body
	}
	base := e.app.Head().Number
	if body := flagAt("Counter past 500?"); !strings.Contains(body, "result ok") {
		t.Fatalf("first flag: %s", body)
	}
	if body := flagAt("Another one"); !strings.Contains(body, "one flag every 2s") || e.app.Head().Number != base+1 {
		t.Fatalf("flag rate: %s", body)
	}
	e.app.Limits.FlagEvery = 0
	if body := flagAt("counter past 500"); !strings.Contains(body, "already flagged") {
		t.Fatalf("duplicate: %s", body)
	}
	e.app.Limits.MaxVersions = 1
	if body := flagAt("Something new"); !strings.Contains(body, "Demo limit reached") || !strings.Contains(body, "Reset demo") {
		t.Fatalf("version cap: %s", body)
	}
	if e.app.Head().Number != base+1 {
		t.Fatalf("HEAD v%d", e.app.Head().Number)
	}
}

// Review fix 5: an approver flagging a locked intent gets an explicit
// override step (button + required reason); nothing is written before it.
func TestApproverFlagOverrideOverHTTP(t *testing.T) {
	e := newEnv(t)
	e.app.Limits.FlagEvery = 0
	mario := e.client(seed.Mario)
	base := e.app.Head().Number
	sig := `{"tgt":"intent:int_post_create","anc":"int-social.post.create","flag":"Photo required?"%s}`
	_, body := e.post(mario, "/p/acme/act/flag?tab=m1", fmt.Sprintf(sig, ""))
	for _, want := range []string{"Apply with lock override", "data-bind:ovr", "!$ovr.trim()", "/p/acme/act/flag?tab=m1", "is locked"} {
		if !strings.Contains(body, want) {
			t.Fatalf("override step lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `"flag":""`) || e.app.Head().Number != base {
		t.Fatal("no write and the question must be kept before the override is confirmed")
	}
	_, body = e.post(mario, "/p/acme/act/flag?tab=m1", fmt.Sprintf(sig, `,"ovr":"Client call 12 Dec"`))
	v := e.app.Head()
	if !strings.Contains(body, "lock override recorded") || v.Number != base+1 || !v.LockOverride || !strings.Contains(v.Reason, "Client call 12 Dec") {
		t.Fatalf("override commit: v%d %v %q\n%s", v.Number, v.LockOverride, v.Reason, body)
	}
}

// Review fix 6: the palette opens a change request, it never approves one.
func TestPaletteOpensChangeRequests(t *testing.T) {
	e := newEnv(t)
	e.app.Limits.FlagEvery = 0
	_, _ = e.post(e.client(seed.Ana), "/p/acme/act/flag?tab=a1", `{"tgt":"intent:int_post_create","flag":"Photo required?"}`)
	if len(e.app.ChangeRequests()) != 1 {
		t.Fatal("setup: no CR")
	}
	_, page := e.get(e.client(seed.Mario), "/p/acme/intents?branch=social.posts")
	if !strings.Contains(page, `data-label="Open CR-0001"`) || !strings.Contains(page, "/p/acme/approvals?cr=CR-0001") {
		t.Fatal("palette lacks Open CR-0001")
	}
	if strings.Contains(page, "Approve CR-0001") || strings.Contains(page, "decide?d=approve") {
		t.Fatal("palette must not approve from a command")
	}
}

// Review fix 1d: menu/palette list the latest versions only; History pages.
func TestVersionListsAreBounded(t *testing.T) {
	e := newEnv(t)
	e.app.Limits = app.Limits{} // no caps: build a long history
	ana := e.client(seed.Ana)
	for i := 0; i < 60; i++ {
		_, body := e.post(ana, "/p/acme/act/flag?tab=a1", fmt.Sprintf(`{"tgt":"screen:wf_posts/scr_compose","flag":"question %d"}`, i))
		if !strings.Contains(body, "result ok") {
			t.Fatalf("flag %d: %.300s", i, body)
		}
	}
	head := e.app.Head().Number // 3 + 60
	_, page := e.get(ana, "/p/acme/intents")
	if n := strings.Count(page, `role="menuitem" href="/p/acme/intents?v=`); n != web.MenuVersions {
		t.Fatalf("version menu has %d entries, want %d", n, web.MenuVersions)
	}
	if n := strings.Count(page, `data-label="Open v`); n != web.MenuVersions {
		t.Fatalf("palette lists %d versions", n)
	}
	_, page = e.get(ana, "/p/acme/history")
	if n := strings.Count(page, `class="ver `); n != web.HistoryPage {
		t.Fatalf("history page 1 shows %d versions", n)
	}
	if !strings.Contains(page, fmt.Sprintf("v%d to v%d of %d versions", head, head-web.HistoryPage+1, head+1)) || !strings.Contains(page, "hp=1") {
		t.Fatal("history pager missing")
	}
	_, page = e.get(ana, "/p/acme/history?hp=1")
	if n := strings.Count(page, `class="ver `); n != head+1-web.HistoryPage {
		t.Fatalf("history page 2 shows %d versions", n)
	}
}
