package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/starfederation/datastar-go/datastar"

	"pdo/internal/agents"
	"pdo/internal/app"
	"pdo/internal/domain"
	"pdo/internal/policy"
	"pdo/internal/realtime"
)

// ---------------------------------------------------------------- anchors
//
// Anchors are stable ids (data-anchor) on canvas elements. Cursors, selection
// rings, chat bubbles and the AI overlay are positioned relative to them, so
// they line up whatever the window size, scroll or zoom.

func anchorBranch(key string) string  { return "br-" + key }
func anchorIntent(key string) string  { return "int-" + key }
func anchorNode(id string) string     { return "node-" + id }
func anchorFlow(id string) string     { return "flow-" + id }
func anchorScreen(id string) string   { return "scr-" + id }
func anchorComp(id string) string     { return "cmp-" + id }
func anchorCR(id string) string       { return "cr-" + id }
func anchorReq(key string) string     { return "req-" + key }
func anchorCheck(code string) string  { return "chk-" + code }
func anchorVersion(n int) string      { return fmt.Sprintf("ver-%d", n) }
func anchorEpic(key string) string    { return "epic-" + key }
func anchorProto(scrID string) string { return "proto-" + scrID }

// viewAnchors lists anchors the simulated teammate may visit on a view (the
// default page of that view at HEAD).
func (s *Server) viewAnchors(view string) []string {
	sn := s.app.Head().Snapshot
	var out []string
	switch view {
	case "brief":
		for _, id := range sn.IDs(domain.TypeRequirement) {
			out = append(out, anchorReq(sn.Requirements[id].Key))
		}
	case "plan":
		for _, b := range sn.SortedBranches() {
			if len(s.childrenOf(sn, b.ID)) == 0 {
				out = append(out, anchorBranch(b.Key))
			}
		}
	case "intents":
		posts := sn.BranchByKey(s.demo.IntentsBranch)
		for _, id := range sn.IDs(domain.TypeIntent) {
			if it := sn.Intents[id]; posts != nil && sn.IsBranchWithin(it.BranchID, posts.ID) {
				out = append(out, anchorIntent(it.Key))
			}
		}
		for _, id := range sn.IDs(domain.TypeFlow) {
			for _, n := range sn.Flows[id].Nodes {
				if n.IntentID != "" {
					out = append(out, anchorNode(n.ID))
				}
			}
		}
	case "wireframe":
		for _, id := range sn.IDs(domain.TypeWireframe) {
			for _, sc := range sn.Wireframes[id].Screens {
				out = append(out, anchorScreen(sc.ID))
			}
		}
	case "approvals":
		for _, cr := range s.app.ChangeRequests() {
			out = append(out, anchorCR(cr.ID))
		}
	case "export":
		for _, r := range s.app.PreviewExport().Checks.Results {
			out = append(out, anchorCheck(r.Code))
		}
	case "history":
		vs := s.app.Versions()
		for i := len(vs) - 1; i >= 0 && len(out) < 10; i-- { // newest, always on page 1
			out = append(out, anchorVersion(vs[i].Number))
		}
	}
	if len(out) == 0 {
		out = []string{"view"}
	}
	return out
}

// simScript wires the simulated teammate to real anchors and to the view the
// most recently active real user is on.
func (s *Server) simScript() realtime.SimScript {
	return realtime.SimScript{
		ActiveView: func() string {
			var best realtime.Presence
			for _, p := range s.hub.Users() {
				if p.LastSeen.After(best.LastSeen) {
					best = p
				}
			}
			return best.View
		},
		Anchors: s.viewAnchors,
		Lines:   func(view string) []string { return s.demo.SimLines[view] },
	}
}

// Run drives the live layers (cursor coalescing, simulated teammate) of every
// project until ctx is cancelled.
func (s *Server) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, ps := range s.list {
		wg.Add(2)
		go func() { defer wg.Done(); ps.cur.Run(ctx) }()
		go func() { defer wg.Done(); ps.sim.Run(ctx) }()
	}
	wg.Wait()
}

// Cursors exposes the cursor hub (tests, main).
func (s *Server) Cursors() *realtime.CursorHub { return s.cur }

// Sim exposes the simulated teammate (tests, main).
func (s *Server) Sim() *realtime.Sim { return s.sim }

// ---------------------------------------------------------------- cursor layer

type cursorLayerVM struct {
	Cursors []realtime.Cursor
	Chats   []realtime.Chat
}

// cursorLayer renders a view's cursor layer. It is the same markup for every
// viewer of the view (rendered once per tick via Frame.Render); each client
// hides its own user's cursors itself (live.js, body[data-me]).
func (s *Server) cursorLayer(f realtime.Frame) string {
	return f.Render(func(f realtime.Frame) string {
		s.layerRenders.Add(1)
		return s.renderString("cursor-layer", cursorLayerVM{Cursors: f.Cursors, Chats: f.Chats})
	})
}

func whoOf(u domain.User) realtime.Who {
	return realtime.Who{UserID: u.ID, Name: u.Name, Initials: u.Initials, Color: u.Color}
}

type cursorIn struct {
	A string  `json:"a"`
	X float64 `json:"x"`
	Y float64 `json:"y"`
	S string  `json:"s"`
	T string  `json:"t"`
}

func readJSON(r *http.Request, v any) error {
	d := json.NewDecoder(r.Body)
	return d.Decode(v)
}

// handleCursor: POST /p/{project}/cursor?tab=. Plain JSON (sent by live.js at
// most 12/s); the tab must have a live stream (presence entry), whose view
// decides who sees the cursor. Never publishes a ProjectEvent.
func (s *Server) handleCursor(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	pres, ok := s.hub.Get(u.ID, r.URL.Query().Get("tab"))
	if !ok {
		http.Error(w, "no live stream for this tab", http.StatusConflict)
		return
	}
	var in cursorIn
	if err := readJSON(r, &in); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	switch err := s.cur.Move(whoOf(u), pres.Tab, pres.View, in.A, in.X, in.Y, in.S); {
	case errors.Is(err, realtime.ErrRateLimited):
		http.Error(w, "slow down", http.StatusTooManyRequests)
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadRequest)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// handleChat: POST /p/{project}/chat?tab=. Ephemeral "/" bubble: 1..140
// chars, 1 per second per user, escaped at render, never stored.
func (s *Server) handleChat(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	pres, ok := s.hub.Get(u.ID, r.URL.Query().Get("tab"))
	if !ok {
		http.Error(w, "no live stream for this tab", http.StatusConflict)
		return
	}
	var in cursorIn
	if err := readJSON(r, &in); err != nil {
		http.Error(w, "bad json", http.StatusBadRequest)
		return
	}
	switch err := s.cur.Say(whoOf(u), pres.View, in.A, in.X, in.Y, in.T, false); {
	case errors.Is(err, realtime.ErrRateLimited):
		http.Error(w, "one message per second", http.StatusTooManyRequests)
	case err != nil:
		http.Error(w, fmt.Sprintf("messages are 1 to %d characters", realtime.MaxChatLen), http.StatusBadRequest)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// SimToggleEvery rate-limits the simulated-teammate toggle globally.
const SimToggleEvery = 3 * time.Second

// handleSim: POST /p/{project}/sim?on=0|1 toggles the simulated teammate
// (display only, for everyone). Any signed-in user may toggle it, at most
// once per SimToggleEvery overall; the label change reaches other pages via
// the debounced presence broadcast (never a direct bus publish).
func (s *Server) handleSim(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	on := r.URL.Query().Get("on") == "1"
	s.simMu.Lock()
	now := time.Now()
	if !s.simLast.IsZero() && now.Sub(s.simLast) < SimToggleEvery {
		s.simMu.Unlock()
		_ = sendToast(datastar.NewSSE(w, r), "warn", "The simulated teammate was just toggled; try again in a few seconds")
		return
	}
	s.simLast = now
	s.simMu.Unlock()
	s.sim.SetEnabled(on)
	s.hub.Poke() // palette label changes on every page, coalesced with presence
	sse := datastar.NewSSE(w, r)
	msg := "Simulated teammate turned off"
	if on {
		msg = "Simulated teammate turned on"
	}
	_ = sendToast(sse, "ok", msg)
}

// ---------------------------------------------------------------- targets

// TargetVM describes a selectable canvas element: what it refers to and what
// the viewer may do with it (pre-evaluated by policy for the toolbar).
type TargetVM struct {
	Ref, Sel, Anchor, Label, Kind, Stage string
	Flag, FlagWhy                        string // allow | approval | deny
	AI, AIWhy                            string // "1" | "0"
	Prompt                               string
	Trace                                string
	Selected                             bool
}

// Attrs renders the data-* attributes live.js and Datastar use. Every value
// is HTML-escaped; the Datastar expression uses a JS string literal.
func (t TargetVM) Attrs() template.HTMLAttr {
	e := html.EscapeString
	s := fmt.Sprintf(`data-anchor="%s" data-tgt="%s" data-sel="%s" data-label="%s" data-kind="%s" data-flag="%s" data-flag-why="%s" data-ai="%s" data-ai-why="%s" data-prompt="%s" data-trace="%s" data-class:is-sel="%s"`,
		e(t.Anchor), e(t.Ref), e(t.Sel), e(t.Label), e(t.Kind), e(t.Flag), e(t.FlagWhy), e(t.AI), e(t.AIWhy), e(t.Prompt), e(t.Trace),
		e("$sel == "+jsString(t.Sel)))
	return template.HTMLAttr(s)
}

var stageAgent = map[string]string{policy.StagePlan: "discovery-plan", policy.StageIntents: "intents-bpmn", policy.StageBpmn: "intents-bpmn", policy.StageWireframe: "wireframe"}

func stageOf(entityType string) string {
	switch entityType {
	case domain.TypeBranch, domain.TypePhase:
		return policy.StagePlan
	case domain.TypeIntent:
		return policy.StageIntents
	case domain.TypeFlow:
		return policy.StageBpmn
	case domain.TypeWireframe:
		return policy.StageWireframe
	}
	return ""
}

// humanReason turns a policy reason into short UI copy.
func humanReason(rs []policy.Reason) string {
	if len(rs) == 0 {
		return ""
	}
	r := rs[0]
	switch r.Code {
	case "LOCKED":
		return "Locked: " + r.Target + " needs approval"
	case "NO_EDIT_PERMISSION":
		return "You can only propose here: needs approval"
	case "NO_PERMISSION", "NO_ACCESS":
		return "Read only for your role"
	case "AGENT_FORBIDDEN":
		return "Agents cannot approve, validate or lock"
	case "IMMUTABLE":
		return "Frozen: " + r.Detail
	case "NO_APPROVE_PERMISSION":
		return "Needs approve on " + strings.TrimPrefix(r.Detail, "needs approve on ")
	case "NO_VALIDATE_PERMISSION":
		return "Needs validate permission"
	case "NO_EXPORT_PERMISSION":
		return "Needs export permission"
	case "OWN_CHANGE_REQUEST":
		return "You requested it: someone else approves"
	}
	return r.Code + ": " + r.Detail
}

// target pre-evaluates what the viewer may do with an entity.
func (s *Server) target(c *pageCtx, entityType, entityID, part, sel, anchor, label, kind string, reqIDs []string) TargetVM {
	t := TargetVM{Ref: entityType + ":" + entityID, Sel: sel, Anchor: anchor, Label: label, Kind: kind, Stage: stageOf(entityType),
		Selected: sel != "" && sel == c.focus, Trace: strings.Join(reqKeys(c.snap, reqIDs), " ")}
	if part != "" {
		t.Ref += "/" + part
	}
	head := c.head.Snapshot
	if c.ver.ID != c.head.ID {
		t.Flag, t.FlagWhy, t.AI, t.AIWhy = "deny", "Viewing an old version", "0", "Viewing an old version"
		return t
	}
	op, err := app.FlagAmbiguityOp(c.p, entityType, entityID, part, "probe")
	if err != nil {
		t.Flag, t.FlagWhy = "deny", "Not supported here"
	} else {
		d := policy.Evaluate(c.p, op, head, s.app.Perms())
		switch d.Effect {
		case policy.Allow:
			t.Flag = "allow"
			if d.LockOverride {
				t.FlagWhy = "Lock override is recorded"
			}
		case policy.RequireApproval:
			t.Flag, t.FlagWhy = "approval", humanReason(d.Reasons)
		default:
			t.Flag, t.FlagWhy = "deny", humanReason(d.Reasons)
		}
	}
	branchID := ""
	if raw, ok := head.Raw(entityType, entityID); ok {
		var probe struct {
			ID       string `json:"id"`
			BranchID string `json:"branch_id"`
		}
		_ = json.Unmarshal(raw, &probe)
		branchID = probe.BranchID
		if entityType == domain.TypeBranch {
			branchID = probe.ID
		}
	}
	agent := stageAgent[t.Stage]
	t.Prompt = s.prompt(agent)
	if policy.Has(c.p, s.app.Perms(), policy.Propose, t.Stage, domain.Target{Stage: t.Stage, BranchID: branchID, ProjectLevel: branchID == ""}, head) {
		t.AI = "1"
	} else {
		t.AI, t.AIWhy = "0", "Needs propose on "+t.Stage
	}
	return t
}

// resolvedTarget is a parsed data-tgt reference checked against HEAD.
type resolvedTarget struct {
	EntityType, EntityID, Part, PartLabel, Key, BranchID, Stage string
}

var refRe = regexp.MustCompile(`^(branch|intent|flow|wireframe|screen):([A-Za-z0-9_]{1,64})(?:/([A-Za-z0-9_]{1,64}))?$`)

func resolveRef(sn *domain.Snapshot, ref string) (resolvedTarget, bool) {
	m := refRe.FindStringSubmatch(ref)
	if m == nil {
		return resolvedTarget{}, false
	}
	kind, id, part := m[1], m[2], m[3]
	rt := resolvedTarget{EntityType: kind, EntityID: id, Part: part}
	switch kind {
	case "branch":
		b, ok := sn.Branches[id]
		if !ok {
			return rt, false
		}
		rt.Key, rt.BranchID = b.Key, b.ID
	case "intent":
		it, ok := sn.Intents[id]
		if !ok {
			return rt, false
		}
		rt.Key, rt.BranchID = it.Key, it.BranchID
	case "flow":
		f, ok := sn.Flows[id]
		if !ok {
			return rt, false
		}
		rt.Key, rt.BranchID = f.Key, f.BranchID
	case "wireframe", "screen":
		w, ok := sn.Wireframes[id]
		if !ok {
			return rt, false
		}
		rt.EntityType, rt.Key, rt.BranchID = domain.TypeWireframe, w.Key, w.BranchID
		if part != "" {
			sc, ok := w.Screen(part)
			if !ok {
				return rt, false
			}
			rt.PartLabel = "screen " + sc.Name
			rt.Key = sc.Name
		}
	}
	rt.Stage = stageOf(rt.EntityType)
	return rt, true
}

type actSignals struct {
	Tgt    string `json:"tgt"`
	Anc    string `json:"anc"`
	Flag   string `json:"flag"`
	Ask    string `json:"ask"`
	Prompt string `json:"prompt"`
	Ovr    string `json:"ovr"` // lock-override reason (approver flag on a locked target)
}

// handleAct: POST /p/{project}/act/{action}?tab= for the floating toolbar.
// refine / propose run the stage agent as the cookie principal with the
// target in context; flag records an ambiguity through app.FlagAmbiguity
// (draft + commit, evaluated by policy).
func (s *Server) handleAct(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal) {
	var sg actSignals
	_ = datastar.ReadSignals(r, &sg)
	action := r.PathValue("action")
	anchor := sg.Anc
	if !realtime.ValidAnchor(anchor) {
		anchor = ""
	}
	rt, ok := resolveRef(s.app.Head().Snapshot, sg.Tgt)
	if !ok {
		sse := datastar.NewSSE(w, r)
		_ = sendToast(sse, "err", "Select a branch, intent, flow or screen first")
		return
	}
	switch action {
	case "flag":
		res, err := s.app.FlagAmbiguity(p, rt.EntityType, rt.EntityID, rt.PartLabel, sg.Flag, sg.Ovr)
		sse := datastar.NewSSE(w, r)
		if err != nil {
			_ = sendToast(sse, "err", err.Error())
			return
		}
		vm := map[string]any{"Res": res, "CRHref": "", "Draft": nil, "Title": "Flag ambiguity", "Target": rt.Key, "Anchor": anchor, "User": u.Name,
			"OverrideURL": "/p/" + s.slug + "/act/flag?" + url.Values{"tab": {r.URL.Query().Get("tab")}}.Encode()}
		if res.CR != nil {
			vm["CRHref"] = "/p/" + s.slug + "/approvals?cr=" + res.CR.ID + "&focus=" + res.CR.ID
		}
		_ = sse.PatchElements(s.renderString("ai-overlay-result", vm))
		if res.Outcome == "needs_override" {
			// Nothing written: the overlay asks for the override reason and keeps
			// the question; the approver must confirm explicitly.
			_ = sendToast(sse, "warn", res.Message)
			return
		}
		_ = sse.PatchSignals([]byte(`{"flag":"","ovr":""}`))
		_ = sendToast(sse, outcomeKind(res.Outcome), res.Message)
	case "refine", "propose":
		agent := stageAgent[rt.Stage]
		instr := s.prompt(agent)
		if action == "propose" && strings.TrimSpace(sg.Ask) != "" {
			instr = sg.Ask
		}
		title := "Refine " + rt.Key
		if action == "propose" {
			title = "Propose a change to " + rt.Key
		}
		s.streamAgent(w, r, u, p, agent, agents.Request{Instruction: instr + "\nTarget: " + rt.Key, BranchID: rt.BranchID}, anchor, title)
	default:
		http.NotFound(w, r)
	}
}

func outcomeKind(outcome string) string {
	switch outcome {
	case "denied":
		return "err"
	case "change_request":
		return "warn"
	}
	return "ok"
}

// streamAgent runs a stage agent and streams its proposal into the AI
// overlay anchored to the target: line by line, a few words at a time, then
// the draft diff with the viewer's pre-evaluated commit action.
func (s *Server) streamAgent(w http.ResponseWriter, r *http.Request, u domain.User, p policy.Principal, name string, req agents.Request, anchor, title string) {
	out, err := s.app.RunAgent(r.Context(), p, name, req)
	sse := datastar.NewSSE(w, r)
	if err != nil {
		_ = sendToast(sse, "err", err.Error())
		return
	}
	if title == "" {
		if ag, ok := s.app.Agent(name); ok {
			title = ag.Contract().Title
		}
	}
	res := AgentResultVM{Agent: name, User: u.Name, Lines: out.Proposal.Lines, Denied: out.Denied, Message: out.Message,
		Ambiguities: out.Proposal.Ambiguities, Anchor: anchor, Title: title}
	_ = sse.PatchElements(s.renderString("ai-overlay-stream", res))
	for i, line := range out.Proposal.Lines {
		words := strings.Fields(noGlyph(line))
		step := 3
		chunks := (len(words) + step - 1) / step
		for j := 1; j <= chunks; j++ {
			end := j * step
			if end > len(words) {
				end = len(words)
			}
			if s.opt.StreamDelay > 0 {
				d := s.opt.StreamDelay / time.Duration(chunks+1)
				if d < 25*time.Millisecond {
					d = 25 * time.Millisecond
				}
				select {
				case <-r.Context().Done():
					return
				case <-time.After(d):
				}
			}
			li := fmt.Sprintf(`<li id="ln-%d"%s>%s</li>`, i, map[bool]string{true: ` class="typing"`, false: ""}[end < len(words)], template.HTMLEscapeString(strings.Join(words[:end], " ")))
			if j == 1 {
				_ = sse.PatchElements(li, datastar.WithSelectorID("agent-log"), datastar.WithModeAppend())
			} else {
				_ = sse.PatchElements(li)
			}
		}
	}
	if s.opt.StreamDelay > 0 {
		time.Sleep(s.opt.StreamDelay)
	}
	res.Draft = s.draftVM(p, out.Draft)
	_ = sse.PatchElements(s.renderString("ai-overlay-done", res))
	if out.Draft != nil {
		if rsn := s.reason(name); rsn != "" {
			b, _ := json.Marshal(map[string]string{"reason": rsn})
			_ = sse.PatchSignals(b)
		}
	}
	if out.Denied {
		_ = sendToast(sse, "err", "No permission to propose: agents inherit your permissions")
	}
}

// ---------------------------------------------------------------- commit action labels

// ActionVM is the commit button for a draft, pre-evaluated for the viewer.
type ActionVM struct {
	Kind   string // apply | approval | deny
	Label  string // "Apply" | "Send for approval" | "Cannot apply"
	Target string // "v4" for apply
	Why    string
}

// commitAction maps the combined policy decision of a draft to the button the
// viewer sees: ALLOW -> Apply to vN (lock override noted), REQUIRE_APPROVAL ->
// Send for approval (with the reason), DENY -> disabled with the reason.
func commitAction(decs []policy.Decision, headNumber int) ActionVM {
	comb := policy.Combine(decs)
	switch comb.Effect {
	case policy.Allow:
		a := ActionVM{Kind: "apply", Label: "Apply", Target: fmt.Sprintf("v%d", headNumber+1)}
		if comb.LockOverride {
			a.Label = "Apply with lock override"
			a.Why = "You may override the lock; the override is recorded on the version"
		}
		return a
	case policy.RequireApproval:
		return ActionVM{Kind: "approval", Label: "Send for approval", Why: humanReason(comb.Reasons)}
	}
	return ActionVM{Kind: "deny", Label: "Cannot apply", Why: humanReason(comb.Reasons)}
}

// impactLines summarises domain.Impact for the overlay and approvals.
func impactLines(rep domain.ImpactReport) (flows, screens, phases, errs []string) {
	for _, f := range rep.Flows {
		state := "still valid"
		if f.Stale {
			state = "becomes stale"
		}
		if f.Kind == "now_invalid" {
			state = "now invalid"
		}
		flows = append(flows, fmt.Sprintf("Flow %s, node %s: %s", f.FlowKey, quoteList(f.NodeLabels), state))
	}
	for _, sc := range rep.Screens {
		state := "references the changed intent"
		if sc.Stale {
			state = "becomes stale"
		}
		screens = append(screens, fmt.Sprintf("Screen %q %s: %s", sc.ScreenName, state, strings.Join(sc.Reasons, "; ")))
	}
	for _, ph := range rep.Phases {
		phases = append(phases, fmt.Sprintf("Phase %s: %s", ph.Name, strings.ReplaceAll(ph.Kind, "_", " ")))
	}
	for _, e := range rep.ValidationErrorsAfterApply {
		errs = append(errs, e.Error())
	}
	return
}

// ---------------------------------------------------------------- glyphs

// noGlyph replaces arrows and symbol glyphs that backend messages and seed
// data contain, so no emoji-like characters reach the UI (icons are SVG).
var glyphs = strings.NewReplacer("→", "to", "←", "from", "↔", "and", "∅", "none", "▾", "", "⚠", "", "✓", "", "✗", "", "⟨", "", "⟩", "", "⚡", "")

func noGlyph(s string) string { return strings.TrimSpace(glyphs.Replace(s)) }

// ClientContentAttr marks an element whose text is the client's own words
// (the frozen brief): it is rendered verbatim, so glyph replacement skips it
// and the emoji scan of rendered pages ignores it. App chrome never uses it.
const ClientContentAttr = "data-client-content"

// replaceGlyphs applies glyphs to rendered HTML except inside client-content
// regions.
func replaceGlyphs(s string) string {
	rs := clientRegions(s)
	if len(rs) == 0 {
		return glyphs.Replace(s)
	}
	var b strings.Builder
	pos := 0
	for _, r := range rs {
		b.WriteString(glyphs.Replace(s[pos:r[0]]))
		b.WriteString(s[r[0]:r[1]])
		pos = r[1]
	}
	b.WriteString(glyphs.Replace(s[pos:]))
	return b.String()
}

// clientRegions returns the byte ranges [start, end) of the elements that
// carry ClientContentAttr in rendered HTML: from the opening tag's '<' to the
// end of its matching closing tag (same-name nesting counted). Text inside
// such elements is HTML-escaped (or JSON with < escaped), so a literal '<'
// there never starts a tag.
func clientRegions(s string) [][2]int {
	var out [][2]int
	pos := 0
	for pos < len(s) {
		i := strings.Index(s[pos:], ClientContentAttr)
		if i < 0 {
			break
		}
		i += pos
		lt := strings.LastIndexByte(s[:i], '<')
		if lt < 0 || strings.IndexByte(s[lt:i], '>') >= 0 { // not inside a start tag
			pos = i + len(ClientContentAttr)
			continue
		}
		name := tagName(s[lt+1:])
		end := -1
		if name != "" {
			end = matchClose(s, lt, name)
		}
		if end < 0 {
			pos = i + len(ClientContentAttr)
			continue
		}
		out = append(out, [2]int{lt, end})
		pos = end
	}
	return out
}

func tagName(s string) string {
	n := 0
	for n < len(s) && (s[n] >= 'a' && s[n] <= 'z' || s[n] >= 'A' && s[n] <= 'Z' || s[n] >= '0' && s[n] <= '9') {
		n++
	}
	return strings.ToLower(s[:n])
}

// matchClose returns the index just past the closing tag that matches the
// start tag of name at start, or -1.
func matchClose(s string, start int, name string) int {
	open, shut := "<"+name, "</"+name+">"
	depth, i := 0, start
	for i < len(s) {
		c := strings.Index(s[i:], shut)
		if c < 0 {
			return -1
		}
		if o := strings.Index(s[i:], open); o >= 0 && o < c {
			if k := i + o + len(open); k < len(s) && (s[k] == ' ' || s[k] == '>' || s[k] == '/' || s[k] == '\t' || s[k] == '\n') {
				depth++
			}
			i += o + len(open)
			continue
		}
		depth--
		i += c + len(shut)
		if depth <= 0 {
			return i
		}
	}
	return -1
}

// sortedKeys is a small helper for deterministic maps.
func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
