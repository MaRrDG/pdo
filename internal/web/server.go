// Package web serves the Datastar UI: server-rendered HTML per principal,
// one SSE stream per tab, per-connection re-render on every event.
package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/starfederation/datastar-go/datastar"

	"pdo/internal/agents"
	"pdo/internal/app"
	"pdo/internal/domain"
	"pdo/internal/export"
	"pdo/internal/policy"
	"pdo/internal/realtime"
	"pdo/internal/seed"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static/*
var staticFS embed.FS

const cookieName = "pdo_user"

// MaxBody caps every POST body (signals, forms).
const MaxBody = 64 << 10

// Options tune timing (tests use zero delays).
type Options struct {
	StreamDelay time.Duration // delay between streamed agent lines
	Heartbeat   time.Duration // SSE heartbeat interval
}

type Server struct {
	app  *app.App
	bus  *realtime.Bus
	hub  *realtime.Hub
	tmpl *template.Template
	opt  Options
	mux  *http.ServeMux
}

var views = map[string]bool{"brief": true, "plan": true, "intents": true, "wireframe": true, "approvals": true, "export": true, "history": true}

func New(a *app.App, bus *realtime.Bus, hub *realtime.Hub, opt Options) *Server {
	if opt.Heartbeat == 0 {
		opt.Heartbeat = 15 * time.Second
	}
	funcs := template.FuncMap{
		"join":  strings.Join,
		"jsstr": jsString, // JS string literal for Datastar expressions in non-JS attribute contexts
		"statusClass": func(s any) string {
			return "st-" + fmt.Sprint(s)
		},
		"slot":     slotID,
		"add":      func(a, b int) int { return a + b },
		"contains": strings.Contains,
		"vurl": func(t, id string) string {
			return "/p/" + seed.Slug + "/validate?" + url.Values{"type": {t}, "id": {id}}.Encode()
		},
		"indent": func(d int) template.CSS {
			return template.CSS(fmt.Sprintf("padding-left:%dpx", 10+d*18))
		},
		"bg": func(c string) template.CSS { return template.CSS("background:" + c) },
		"short": func(s string, n int) string {
			if len([]rune(s)) <= n {
				return s
			}
			return string([]rune(s)[:n-1]) + "…"
		},
	}
	t := template.Must(template.New("").Funcs(funcs).ParseFS(templateFS, "templates/*.html"))
	s := &Server{app: a, bus: bus, hub: hub, tmpl: t, opt: opt, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	static, _ := fs.Sub(staticFS, "static")
	fileServer := http.FileServer(http.FS(static))
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", cacheStatic(fileServer)))
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	s.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.currentUser(r); ok {
			http.Redirect(w, r, "/p/"+seed.Slug+"/brief", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/signin", http.StatusSeeOther)
	})
	s.mux.HandleFunc("GET /signin", s.handleSigninPage)
	s.mux.HandleFunc("POST /signin", s.handleSignin)
	s.mux.HandleFunc("POST /signout", s.handleSignout)
	s.mux.HandleFunc("GET /p/{project}/stream", s.withUser(s.handleStream))
	s.mux.HandleFunc("GET /p/{project}/export/package.json", s.withUser(s.handleDownload))
	s.mux.HandleFunc("GET /p/{project}/{view}", s.withUser(s.handlePage))
	s.mux.HandleFunc("GET /p/{project}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/p/"+seed.Slug+"/brief", http.StatusSeeOther)
	})
	s.mux.HandleFunc("POST /p/{project}/presence", s.withUser(s.handlePresence))
	s.mux.HandleFunc("POST /p/{project}/agent/{agent}", s.withUser(s.handleAgent))
	s.mux.HandleFunc("POST /p/{project}/drafts/{id}/commit", s.withUser(s.handleCommit))
	s.mux.HandleFunc("POST /p/{project}/drafts/{id}/discard", s.withUser(s.handleDiscard))
	s.mux.HandleFunc("POST /p/{project}/crs/{id}/decide", s.withUser(s.handleDecide))
	s.mux.HandleFunc("POST /p/{project}/crs/{id}/withdraw", s.withUser(s.handleWithdraw))
	s.mux.HandleFunc("POST /p/{project}/validate", s.withUser(s.handleValidate))
	s.mux.HandleFunc("POST /p/{project}/export/run", s.withUser(s.handleExport))
	s.mux.HandleFunc("POST /p/{project}/reset", s.withUser(s.handleReset))
}

func cacheStatic(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=300")
		h.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------- identity

// currentUser resolves the session user server-side from the cookie.
func (s *Server) currentUser(r *http.Request) (domain.User, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return domain.User{}, false
	}
	return s.app.User(c.Value)
}

type userHandler func(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal)

func (s *Server) withUser(h userHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if pr := r.PathValue("project"); pr != "" && pr != seed.Slug {
			http.NotFound(w, r)
			return
		}
		u, ok := s.currentUser(r)
		if !ok {
			if r.Method == http.MethodGet && r.Header.Get("Datastar-Request") == "" {
				http.Redirect(w, r, "/signin?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
				return
			}
			http.Error(w, "sign in first", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.ContentLength > MaxBody {
				http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, MaxBody)
		}
		p, _ := s.app.Principal(u.ID)
		h(w, r, u, p)
	}
}

func (s *Server) handleSigninPage(w http.ResponseWriter, r *http.Request) {
	var users []UserVM
	for _, u := range s.app.Users() {
		users = append(users, UserVM{ID: u.ID, Name: u.Name, Initials: u.Initials, Color: u.Color, Title: u.Title, RoleName: s.app.RoleName(u.ID)})
	}
	next := r.URL.Query().Get("next")
	if !strings.HasPrefix(next, "/p/") {
		next = ""
	}
	s.render(w, "signin", map[string]any{"Users": users, "Next": next, "Project": s.app.Project()})
}

func (s *Server) handleSignin(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, MaxBody)
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	u, ok := s.app.User(r.FormValue("user"))
	if !ok {
		http.Error(w, "unknown user", http.StatusBadRequest)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: u.ID, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: 7 * 24 * 3600})
	next := r.FormValue("next")
	if !strings.HasPrefix(next, "/p/") {
		next = "/p/" + seed.Slug + "/brief"
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) handleSignout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1})
	http.Redirect(w, r, "/signin", http.StatusSeeOther)
}

// ---------------------------------------------------------------- rendering

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("render %s: %v", name, err)
		http.Error(w, "render error: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(buf.Bytes())
}

func (s *Server) renderString(name string, data any) string {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("render %s: %v", name, err)
		return fmt.Sprintf(`<div id="toast" class="toast err">render error: %s</div>`, template.HTMLEscapeString(err.Error()))
	}
	return buf.String()
}

func newTab() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) handlePage(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	view := r.PathValue("view")
	if !views[view] {
		http.NotFound(w, r)
		return
	}
	pg := s.buildPage(u, view, r.URL.Query(), newTab())
	s.render(w, "layout", pg)
}

// fragments renders everything a stream re-sends on an event.
func (s *Server) fragments(pg *Page, withAgent bool) string {
	var b strings.Builder
	b.WriteString(s.renderString("topbar", pg))
	b.WriteString("\n")
	b.WriteString(s.renderString("stepper", pg))
	b.WriteString("\n")
	b.WriteString(s.renderString("content", pg))
	if withAgent && pg.Agent != nil {
		b.WriteString("\n")
		b.WriteString(s.renderString("agent-output", pg.Agent))
	}
	return b.String()
}

// ---------------------------------------------------------------- SSE stream

func (s *Server) handleStream(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	q := r.URL.Query()
	view := q.Get("view")
	if !views[view] {
		view = "brief"
	}
	tab := q.Get("tab")
	if tab == "" {
		tab = newTab()
	}
	if len(tab) > 32 {
		tab = tab[:32]
	}
	head := s.app.Head().Snapshot
	branch, focus := knownBranch(q.Get("branch"), head), knownFocus(q.Get("focus"), head, s.app)
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("Cache-Control", "no-cache")
	rc := http.NewResponseController(w)
	// The server has a ReadTimeout; a long-lived stream must not inherit it.
	_ = rc.SetReadDeadline(time.Time{})
	events, unsub := s.bus.Subscribe()
	defer unsub()
	sse := datastar.NewSSE(w, r)

	join := func() uint64 {
		return s.hub.Join(realtime.Presence{Tab: tab, UserID: u.ID, Name: u.Name, Initials: u.Initials, Role: u.Title, Color: u.Color,
			View: view, BranchKey: branch, Focus: focus})
	}
	gen := join()
	// Only this connection's entry is removed: a newer stream for the same tab
	// (reconnect) has a newer generation and survives this deferred Leave.
	defer func() { s.hub.Leave(u.ID, tab, gen) }()

	send := func(withAgent bool) error {
		pg := s.buildPage(u, view, q, tab)
		return sse.PatchElements(s.fragments(pg, withAgent))
	}
	if err := send(false); err != nil {
		return
	}
	hb := time.NewTicker(s.opt.Heartbeat)
	defer hb.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-hb.C:
			// SSE comment heartbeat keeps nginx/Cloudflare from idling the stream out.
			if _, err := fmt.Fprintf(w, ": heartbeat %d\n\n", time.Now().Unix()); err != nil {
				return
			}
			if err := rc.Flush(); err != nil {
				return
			}
			if !s.hub.Touch(u.ID, tab, gen) {
				if _, ok := s.hub.Get(u.ID, tab); !ok {
					gen = join() // reaped (e.g. after a long stall): re-register
				}
			}
		case ev, ok := <-events:
			if !ok {
				return
			}
			withAgent := ev.Kind == realtime.KindReset
			// coalesce a burst of events into one re-render
		drain:
			for {
				select {
				case e2, ok := <-events:
					if !ok {
						return
					}
					if e2.Kind == realtime.KindReset {
						withAgent = true
					}
				default:
					break drain
				}
			}
			if err := send(withAgent); err != nil {
				return
			}
		}
	}
}

// ---------------------------------------------------------------- commands

type signals struct {
	Sel     string `json:"sel"`
	Prompt  string `json:"prompt"`
	Reason  string `json:"reason"`
	Comment string `json:"comment"`
}

func readSignals(r *http.Request) signals {
	var sg signals
	_ = datastar.ReadSignals(r, &sg)
	return sg
}

// sendToast uses replace mode so the CSS fade animation restarts.
func sendToast(sse *datastar.ServerSentEventGenerator, kind, msg string) error {
	return sse.PatchElements(toast(kind, msg), datastar.WithModeReplace())
}

func toast(kind, msg string) string {
	return fmt.Sprintf(`<div id="toast" class="toast %s" data-ts="%d">%s</div>`, kind, time.Now().UnixNano(), template.HTMLEscapeString(msg))
}

func (s *Server) handlePresence(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	sg := readSignals(r)
	q := r.URL.Query()
	// Only known, short values reach presence (and so every other tab).
	head := s.app.Head().Snapshot
	view := q.Get("view")
	if !views[view] {
		view = ""
	}
	s.hub.Update(u.ID, q.Get("tab"), view, knownBranch(q.Get("branch"), head), knownFocus(sg.Sel, head, s.app), q.Get("typing") == "1")
	datastar.NewSSE(w, r) // empty event stream: nothing to patch for the caller
}

func (s *Server) handleAgent(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	sg := readSignals(r)
	name := r.PathValue("agent")
	q := r.URL.Query()
	branchID := ""
	head := s.app.Head().Snapshot
	if b := head.BranchByKey(q.Get("branch")); b != nil {
		branchID = b.ID
	}
	out, err := s.app.RunAgent(r.Context(), p, name, agents.Request{Instruction: sg.Prompt, BranchID: branchID})
	sse := datastar.NewSSE(w, r)
	if err != nil {
		_ = sendToast(sse, "err", err.Error())
		return
	}
	res := AgentResultVM{Agent: name, User: u.Name, Lines: out.Proposal.Lines, Denied: out.Denied, Message: out.Message, Ambiguities: out.Proposal.Ambiguities}
	// Stream the scripted proposal line by line (the real agent would stream tokens).
	_ = sse.PatchElements(s.renderString("agent-stream", res))
	for _, line := range out.Proposal.Lines {
		if s.opt.StreamDelay > 0 {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(s.opt.StreamDelay):
			}
		}
		_ = sse.PatchElements(fmt.Sprintf(`<li>%s</li>`, template.HTMLEscapeString(line)), datastar.WithSelectorID("agent-log"), datastar.WithModeAppend())
	}
	if s.opt.StreamDelay > 0 {
		time.Sleep(s.opt.StreamDelay)
	}
	res.Draft = s.draftVM(p, out.Draft)
	_ = sse.PatchElements(s.renderString("agent-result", res))
	if out.Denied {
		_ = sendToast(sse, "err", "No permission to propose: agents inherit your permissions")
	}
}

func (s *Server) handleCommit(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	sg := readSignals(r)
	res, err := s.app.CommitDraft(p, r.PathValue("id"), sg.Reason)
	sse := datastar.NewSSE(w, r)
	if err != nil {
		_ = sendToast(sse, "err", err.Error())
		return
	}
	vm := map[string]any{"Res": res, "CRHref": "", "Draft": nil}
	if res.CR != nil {
		vm["CRHref"] = "/p/" + seed.Slug + "/approvals?cr=" + res.CR.ID + "&focus=" + res.CR.ID
	}
	if res.Outcome == "denied" {
		vm["Draft"] = s.draftVM(p, s.app.Draft(r.PathValue("id")))
	}
	_ = sse.PatchElements(s.renderString("commit-result", vm))
	kind := "ok"
	if res.Outcome == "denied" {
		kind = "err"
	} else if res.Outcome == "change_request" {
		kind = "warn"
	}
	_ = sendToast(sse, kind, res.Message)
}

func (s *Server) handleDiscard(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	err := s.app.DiscardDraft(p, r.PathValue("id"))
	sse := datastar.NewSSE(w, r)
	if err != nil {
		_ = sendToast(sse, "err", err.Error())
		return
	}
	_ = sse.PatchElements(`<div id="agent-output" class="agent-output"><p class="muted">Draft discarded.</p></div>`)
}

func (s *Server) handleDecide(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	sg := readSignals(r)
	decision := r.URL.Query().Get("d")
	sse := datastar.NewSSE(w, r)
	base, err := strconv.Atoi(r.URL.Query().Get("base"))
	if err != nil {
		_ = sendToast(sse, "err", "missing CR base version: reload the page")
		return
	}
	cr, v, err := s.app.DecideChangeRequest(p, r.PathValue("id"), base, decision, sg.Comment)
	if err != nil {
		_ = sendToast(sse, "err", err.Error())
		return
	}
	msg := fmt.Sprintf("%s %s", cr.ID, cr.Status)
	if v != nil {
		msg += fmt.Sprintf(" → v%d is HEAD", v.Number)
	}
	_ = sendToast(sse, "ok", msg)
	_ = sse.PatchSignals([]byte(`{"comment":""}`))
}

func (s *Server) handleWithdraw(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	err := s.app.WithdrawChangeRequest(p, r.PathValue("id"))
	sse := datastar.NewSSE(w, r)
	if err != nil {
		_ = sendToast(sse, "err", err.Error())
		return
	}
	_ = sendToast(sse, "ok", r.PathValue("id")+" withdrawn")
}

func (s *Server) handleValidate(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	q := r.URL.Query()
	head := s.app.Head().Snapshot
	reason := fmt.Sprintf("Validate %s %s", q.Get("type"), head.EntityKey(q.Get("type"), q.Get("id")))
	res, err := s.app.Validate(p, q.Get("type"), q.Get("id"), reason)
	sse := datastar.NewSSE(w, r)
	if err != nil {
		_ = sendToast(sse, "err", err.Error())
		return
	}
	kind := "ok"
	if res.Outcome != "version" {
		kind = "err"
	}
	_ = sendToast(sse, kind, res.Message)
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	_, err := s.app.Export(r.Context(), p, export.DraftJSON{})
	sse := datastar.NewSSE(w, r)
	if err != nil {
		msg := err.Error()
		if errors.Is(err, app.ErrBlocked) {
			msg = "Export refused — " + msg
		}
		_ = sendToast(sse, "err", msg)
		return
	}
	_ = sendToast(sse, "ok", "Export ready: download pdo.package/v0.1 JSON")
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	if !policy.Has(p, s.app.Perms(), policy.Read, policy.StageExport, domain.Target{Stage: policy.StageExport, ProjectLevel: true}, s.app.Head().Snapshot) {
		http.Error(w, "NO_ACCESS: your role cannot read exports", http.StatusForbidden)
		return
	}
	last := s.app.LastExport()
	if last == nil {
		http.Error(w, "No export for HEAD yet: run the export first (needs the export permission and passing checks).", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="acme-v%d.pdo-package.json"`, last.Package.Version.Number))
	w.Header().Set("X-Package-Hash", last.Artifact.Hash)
	w.Write(last.Artifact.Bytes)
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	sse := datastar.NewSSE(w, r)
	if err := s.app.Reset(p); err != nil {
		_ = sendToast(sse, "warn", err.Error())
		return
	}
	_ = sendToast(sse, "ok", "Demo reset to seed state (v3) by "+u.Name)
}

// Shutdown helper for main.
func (s *Server) Context() context.Context { return context.Background() }
