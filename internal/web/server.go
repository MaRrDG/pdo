// Package web serves the Datastar UI: server-rendered HTML per principal,
// one SSE stream per tab, per-connection re-render on every event.
package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	// MaxTabsPerUser caps concurrent live streams per user (default 8; <0 = no cap).
	MaxTabsPerUser int
}

// Project wires one project: its App (store, limits, Reset) and its own event
// bus and presence hub. Nothing is shared between projects except the users.
type Project struct {
	App *app.App
	Bus *realtime.Bus
	Hub *realtime.Hub
}

// shared is what every project's Server has in common: templates, options,
// the one mux and the project registry (display order).
type shared struct {
	tmpl   *template.Template
	opt    Options
	mux    *http.ServeMux
	list   []*Server
	byslug map[string]*Server
}

// Server serves one project; every /p/{project}/... request is dispatched to
// that project's Server, whose app, bus, presence hub, cursor layer and
// simulated teammate belong to that project only.
type Server struct {
	*shared
	slug string
	demo seed.Demo
	app  *app.App
	bus  *realtime.Bus
	hub  *realtime.Hub
	cur  *realtime.CursorHub
	sim  *realtime.Sim

	layerRenders atomic.Int64 // cursor-layer renders (tests: once per view per tick)
	simMu        sync.Mutex
	simLast      time.Time // last simulated-teammate toggle (per-project rate limit)
}

var views = map[string]bool{"brief": true, "plan": true, "intents": true, "wireframe": true, "approvals": true, "export": true, "history": true}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// New serves a single project (tests, simple setups).
func New(a *app.App, bus *realtime.Bus, hub *realtime.Hub, opt Options) *Server {
	return NewMulti(opt, Project{App: a, Bus: bus, Hub: hub})
}

// NewMulti serves N projects keyed by slug, in the given order. It returns
// the first project's Server; Handler and Run cover every project.
func NewMulti(opt Options, projects ...Project) *Server {
	if len(projects) == 0 {
		panic("web: no project")
	}
	if opt.Heartbeat == 0 {
		opt.Heartbeat = 15 * time.Second
	}
	if opt.MaxTabsPerUser == 0 {
		opt.MaxTabsPerUser = 8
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
		// vurl is relative: every page is /p/{project}/{view}, so it resolves
		// to the current project's validate endpoint.
		"vurl": func(t, id string) string {
			return "validate?" + url.Values{"type": {t}, "id": {id}}.Encode()
		},
		// cvar sets the per-person colour custom property (seed colours only).
		"cvar": func(c string) template.CSS {
			if !hexColor.MatchString(c) {
				c = "#71717a"
			}
			return template.CSS("--c:" + c)
		},
		"bg": func(c string) template.CSS {
			if !hexColor.MatchString(c) {
				c = "#71717a"
			}
			return template.CSS("background:" + c)
		},
		"short": func(s string, n int) string {
			if len([]rune(s)) <= n {
				return s
			}
			return string([]rune(s)[:n-1]) + "…"
		},
		"fx":          func(f float64) string { return strconv.FormatFloat(f, 'f', 4, 64) },
		"aBranch":     anchorBranch,
		"aIntent":     anchorIntent,
		"aScreen":     anchorScreen,
		"aComp":       anchorComp,
		"aCR":         anchorCR,
		"aReq":        anchorReq,
		"aCheck":      anchorCheck,
		"aVersion":    anchorVersion,
		"aEpic":       anchorEpic,
		"aFlow":       anchorFlow,
		"aProto":      anchorProto,
		"plural":      func(n int, one, many string) string { return map[bool]string{true: one, false: many}[n == 1] },
		"statusLabel": statusLabel,
		// asset is a static URL with a content-hash query, so a new build never
		// runs against stale cached CSS/JS.
		"asset": func(name string) string { return "/static/" + name + "?v=" + assetVersion },
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[fmt.Sprint(kv[i])] = kv[i+1]
			}
			return m
		},
	}
	t := template.Must(template.New("").Funcs(funcs).ParseFS(templateFS, "templates/*.html"))
	sh := &shared{tmpl: t, opt: opt, mux: http.NewServeMux(), byslug: map[string]*Server{}}
	for _, p := range projects {
		slug := p.App.Project().Slug
		if _, dup := sh.byslug[slug]; dup || slug == "" {
			panic("web: duplicate or empty project slug " + slug)
		}
		s := &Server{shared: sh, slug: slug, app: p.App, bus: p.Bus, hub: p.Hub, cur: realtime.NewCursorHub()}
		if e, ok := seed.ForSlug(slug); ok {
			s.demo = e.Demo
		}
		s.sim = realtime.NewSim(s.cur, s.simScript())
		sh.list = append(sh.list, s)
		sh.byslug[slug] = s
	}
	root := sh.list[0]
	root.routes()
	return root
}

// Project returns the Server of a project (nil if unknown).
func (s *Server) Project(slug string) *Server { return s.byslug[slug] }

// Slug is this Server's project slug.
func (s *Server) Slug() string { return s.slug }

// prompt / reason are the demo's pre-filled agent instruction and commit
// reason for this project.
func (s *Server) prompt(agent string) string { return s.demo.Prompts[agent] }
func (s *Server) reason(agent string) string { return s.demo.Reasons[agent] }

// statusLabel is the human copy for a status pill.
func statusLabel(st any) string {
	switch fmt.Sprint(st) {
	case "validated":
		return "Validated"
	case "accepted":
		return "Accepted"
	case "proposed":
		return "Proposed"
	case "stale":
		return "Stale"
	case "rejected":
		return "Rejected"
	case "approved":
		return "Approved"
	case "withdrawn":
		return "Withdrawn"
	case "conflicted":
		return "Conflicted"
	}
	return fmt.Sprint(st)
}

func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	static, _ := fs.Sub(staticFS, "static")
	fileServer := http.FileServer(http.FS(static))
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", cacheStatic(fileServer)))
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	s.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.currentUser(r); ok {
			http.Redirect(w, r, "/projects", http.StatusSeeOther)
			return
		}
		http.Redirect(w, r, "/signin", http.StatusSeeOther)
	})
	s.mux.HandleFunc("GET /signin", s.handleSigninPage)
	s.mux.HandleFunc("POST /signin", s.handleSignin)
	s.mux.HandleFunc("POST /signout", s.handleSignout)
	s.mux.HandleFunc("GET /projects", s.handleProjects)
	// Project routes: withUser resolves {project} to that project's Server
	// and calls the handler on it (method expressions, so every handler body
	// works on its own project's app, bus and hubs).
	s.mux.HandleFunc("GET /p/{project}/stream", s.withUser((*Server).handleStream))
	s.mux.HandleFunc("GET /p/{project}/export/package.json", s.withUser((*Server).handleDownload))
	s.mux.HandleFunc("GET /p/{project}/plan/panel", s.withUser((*Server).handlePlanPanel))
	s.mux.HandleFunc("GET /p/{project}/{view}", s.withUser((*Server).handlePage))
	s.mux.HandleFunc("GET /p/{project}", func(w http.ResponseWriter, r *http.Request) {
		ps := s.Project(r.PathValue("project"))
		if ps == nil {
			http.NotFound(w, r)
			return
		}
		http.Redirect(w, r, "/p/"+ps.slug+"/brief", http.StatusSeeOther)
	})
	s.mux.HandleFunc("POST /p/{project}/presence", s.withUser((*Server).handlePresence))
	s.mux.HandleFunc("POST /p/{project}/agent/{agent}", s.withUser((*Server).handleAgent))
	s.mux.HandleFunc("POST /p/{project}/drafts/{id}/commit", s.withUser((*Server).handleCommit))
	s.mux.HandleFunc("POST /p/{project}/drafts/{id}/discard", s.withUser((*Server).handleDiscard))
	s.mux.HandleFunc("POST /p/{project}/crs/{id}/decide", s.withUser((*Server).handleDecide))
	s.mux.HandleFunc("POST /p/{project}/crs/{id}/withdraw", s.withUser((*Server).handleWithdraw))
	s.mux.HandleFunc("POST /p/{project}/validate", s.withUser((*Server).handleValidate))
	s.mux.HandleFunc("POST /p/{project}/export/run", s.withUser((*Server).handleExport))
	s.mux.HandleFunc("POST /p/{project}/reset", s.withUser((*Server).handleReset))
	s.mux.HandleFunc("POST /p/{project}/cursor", s.withUser((*Server).handleCursor))
	s.mux.HandleFunc("POST /p/{project}/chat", s.withUser((*Server).handleChat))
	s.mux.HandleFunc("POST /p/{project}/sim", s.withUser((*Server).handleSim))
	s.mux.HandleFunc("POST /p/{project}/act/{action}", s.withUser((*Server).handleAct))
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

// userHandler runs on the Server of the request's project.
type userHandler func(ps *Server, w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal)

func (s *Server) withUser(h userHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ps := s.Project(r.PathValue("project"))
		if ps == nil {
			http.NotFound(w, r)
			return
		}
		u, ok := ps.currentUser(r)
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
		p, ok := ps.app.Principal(u.ID)
		if !ok {
			http.Error(w, "not a member of this project", http.StatusForbidden)
			return
		}
		h(ps, w, r, u, p)
	}
}

// safeNext keeps sign-in redirects inside the app.
func safeNext(next string) string {
	if strings.HasPrefix(next, "/p/") || next == "/projects" {
		return next
	}
	return ""
}

func (s *Server) handleSigninPage(w http.ResponseWriter, r *http.Request) {
	var users []UserVM
	for _, u := range s.app.Users() {
		users = append(users, UserVM{ID: u.ID, Name: u.Name, Initials: u.Initials, Color: u.Color, Title: u.Title, RoleName: s.app.RoleName(u.ID)})
	}
	s.render(w, "signin", map[string]any{"Users": users, "Next": safeNext(r.URL.Query().Get("next"))})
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
	next := safeNext(r.FormValue("next"))
	if next == "" {
		next = "/projects"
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
	w.Write([]byte(replaceGlyphs(buf.String())))
}

// renderString renders a fragment. Backend messages and seed data may carry
// arrows or symbol glyphs; they are replaced so only SVG icons reach the UI.
func (s *Server) renderString(name string, data any) string {
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
		log.Printf("render %s: %v", name, err)
		return fmt.Sprintf(`<div id="toast" class="toast err">render error: %s</div>`, template.HTMLEscapeString(err.Error()))
	}
	return replaceGlyphs(buf.String())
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

// ---------------------------------------------------------------- projects

// ProjectVM is one project card (landing page) or switcher entry.
type ProjectVM struct {
	Slug, Name, Client, Stage, Href string
	Head, OpenCRs, Versions         int
	Current                         bool
}

// projectVMs summarises every project; current marks the one being viewed.
func (s *Server) projectVMs(current string) []ProjectVM {
	var out []ProjectVM
	for _, ps := range s.list {
		pr := ps.app.Project()
		vm := ProjectVM{Slug: ps.slug, Name: pr.Name, Client: pr.ClientName, Stage: pr.Stage, Href: "/p/" + ps.slug + "/brief",
			Current: ps.slug == current, Versions: len(ps.app.Versions())}
		if h := ps.app.Head(); h != nil {
			vm.Head = h.Number
		}
		for _, cr := range ps.app.ChangeRequests() {
			if cr.Status == domain.CRProposed {
				vm.OpenCRs++
			}
		}
		out = append(out, vm)
	}
	return out
}

// handleProjects: GET /projects, the landing page after sign-in.
func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	u, ok := s.currentUser(r)
	if !ok {
		http.Redirect(w, r, "/signin?next=/projects", http.StatusSeeOther)
		return
	}
	me := UserVM{ID: u.ID, Name: u.Name, Initials: u.Initials, Color: u.Color, Title: u.Title, RoleName: s.app.RoleName(u.ID)}
	s.render(w, "projects", map[string]any{"Me": me, "Projects": s.projectVMs("")})
}

// fragments renders everything a stream re-sends on an event (never on
// cursor traffic, which only patches #cursor-layer).
func (s *Server) fragments(pg *Page, withAgent bool) string {
	var b strings.Builder
	for _, name := range []string{"topbar", "stepper", "content", "palette-cmds"} {
		b.WriteString(s.renderString(name, pg))
		b.WriteString("\n")
	}
	if withAgent {
		b.WriteString(s.renderString("ai-overlay", pg))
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
	frames, unsubFrames := s.cur.Subscribe(view)
	defer unsubFrames()
	sse := datastar.NewSSE(w, r)

	pres := realtime.Presence{Tab: tab, UserID: u.ID, Name: u.Name, Initials: u.Initials, Role: u.Title, Color: u.Color,
		View: view, BranchKey: branch, Focus: focus}
	gen, ok := s.hub.TryJoin(pres, s.opt.MaxTabsPerUser)
	if !ok {
		// Every stream costs a subscriber on the bus and the cursor layer:
		// one user gets at most MaxTabsPerUser live tabs.
		_ = sendToast(sse, "warn", fmt.Sprintf("Too many open tabs (%d). Close one and reload this page to see live changes.", s.opt.MaxTabsPerUser))
		return
	}
	join := func() uint64 { return s.hub.Join(pres) }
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
		case f := <-frames:
			// Cursor layer only: a small patch, never a page re-render.
			if err := sse.PatchElements(s.cursorLayer(f)); err != nil {
				return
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
	icon := map[string]string{"ok": "circle-check", "warn": "triangle-alert", "err": "circle-x"}[kind]
	if icon == "" {
		icon = "info"
	}
	return fmt.Sprintf(`<div id="toast" class="toast %s" data-ts="%d" role="status"><svg class="ic" aria-hidden="true"><use href="#i-%s"/></svg><span>%s</span></div>`,
		kind, time.Now().UnixNano(), icon, template.HTMLEscapeString(noGlyph(msg)))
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

// handleAgent runs the view's stage agent from the AI composer; the result
// streams into the docked AI overlay.
func (s *Server) handleAgent(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	sg := readSignals(r)
	name := r.PathValue("agent")
	branchID := ""
	if b := s.app.Head().Snapshot.BranchByKey(r.URL.Query().Get("branch")); b != nil {
		branchID = b.ID
	}
	s.streamAgent(w, r, u, p, name, agents.Request{Instruction: sg.Prompt, BranchID: branchID}, "", "")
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
		vm["CRHref"] = "/p/" + s.slug + "/approvals?cr=" + res.CR.ID + "&focus=" + res.CR.ID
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
	_ = sse.PatchElements(s.renderString("draft-discarded", nil))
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
		msg += fmt.Sprintf(", v%d is HEAD", v.Number)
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
			msg = "Export refused: " + msg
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
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-v%d.pdo-package.json"`, s.slug, last.Package.Version.Number))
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

// assetVersion is a short hash over every embedded static file.
var assetVersion = func() string {
	h := sha256.New()
	_ = fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := staticFS.ReadFile(p)
		if err != nil {
			return err
		}
		h.Write([]byte(p))
		h.Write(b)
		return nil
	})
	return fmt.Sprintf("%x", h.Sum(nil))[:10]
}()
