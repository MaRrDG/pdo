package web

// Wireframe view model: one device frame per screen, the journey strip that
// maps journey steps to BPMN nodes, and the prototype model proto.js plays
// (client-side only, never writes).

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"html/template"
	"net/url"
	"sort"
	"strings"

	"pdo/internal/domain"
	"pdo/internal/policy"
	"pdo/internal/realtime"
	"pdo/internal/seed"
)

// ---------------------------------------------------------------- wireframe

// WFFieldVM is what a bound intent field promises: type and constraints.
type WFFieldVM struct {
	Type      string   `json:"type,omitempty"`
	Required  bool     `json:"required,omitempty"`
	MaxLength int      `json:"max_length,omitempty"`
	Enum      []string `json:"enum,omitempty"`
	Ref       string   `json:"ref,omitempty"`
	Tags      []string `json:"tags,omitempty"` // human constraint labels
}

// InputVM is an intent input collected by a sheet (menu or modal action).
type InputVM struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Required bool     `json:"required,omitempty"`
	Enum     []string `json:"enum,omitempty"`
}

// RouteVM is one on_error route: another screen, an inline message or a banner.
type RouteVM struct {
	Code       string `json:"code"`
	Kind       string `json:"kind"` // screen | inline | banner
	Screen     string `json:"screen,omitempty"`
	ScreenName string `json:"screen_name,omitempty"`
	Text       string `json:"text,omitempty"`
	Node       string `json:"node,omitempty"` // boundary error node id on the flow
}

// TransVM is the state transition an action's intent declares. To may list
// alternatives ("pending_review / published"); Pick is the one this action
// produces, or -1 when the gateway Via decides (To[0] is its default).
type TransVM struct {
	Entity string   `json:"entity"`
	From   []string `json:"from"`
	To     []string `json:"to"`
	Pick   int      `json:"pick"`
	Via    string   `json:"via,omitempty"`
}

type CompVM struct {
	ID            string     `json:"id"`
	Kind          string     `json:"kind"`
	Label         string     `json:"label"`
	Hint          string     `json:"hint,omitempty"`
	Menu          bool       `json:"menu,omitempty"`  // collects intent inputs in a sheet first
	Modal         bool       `json:"modal,omitempty"` // that sheet is a modal (hint "opens modal")
	Roles         []string   `json:"roles,omitempty"`
	Binding       string     `json:"bind,omitempty"`
	Field         *WFFieldVM `json:"field,omitempty"`
	IntentKey     string     `json:"intent,omitempty"`
	IntentName    string     `json:"intent_name,omitempty"`
	Inputs        []InputVM  `json:"inputs,omitempty"`
	Node          string     `json:"node,omitempty"` // BPMN task id
	NodeLabel     string     `json:"node_label,omitempty"`
	Trans         *TransVM   `json:"transition,omitempty"`
	OnSuccess     string     `json:"on_success,omitempty"`
	OnSuccessName string     `json:"on_success_name,omitempty"`
	OnError       []RouteVM  `json:"on_error,omitempty"`
	Returns       []string   `json:"returns,omitempty"`     // every code the intent can return
	LengthCode    string     `json:"length_code,omitempty"` // code returned when a bound field is too long
	Target        string     `json:"target,omitempty"`
	TargetName    string     `json:"target_name,omitempty"`
}

type NodeVM struct {
	ID, Label, Type, Class string
}

type ScreenVM struct {
	ID, Key, Name, Status string
	Roles, States         []string
	FlowNodes             []NodeVM
	Comps                 []CompVM
	Viewers               []PresVM
	Selected              bool
	Device                string // phone
	T                     TargetVM
	// prototype bar options, copied from the wireframe
	WF       string
	AllRoles []string
	ErrCodes []string
}

type JStepVM struct {
	N                  int
	Screen, Name       string
	Roles              []string
	Nodes              []NodeVM
	LinkLabel, LinkKey string // how the previous step leads here
	LinkKind           string // ok | nav | handoff ("" for the first step)
}

type JourneyVM struct {
	Name, Flow, FlowName string
	Steps                []JStepVM
}

type WFVM struct {
	ID, Key, Name, Status, Branch string
	Locked, CanValidate           bool
	Screens                       []ScreenVM
	Journeys                      []JourneyVM
	StaleCount                    int
	Errors                        []string
	Badge, BadgeClass             string
	Intents                       []ChipVM
	ErrCodes                      []string
	Amb                           []AmbVM
	T                             TargetVM
	CanRegenerate                 bool
	RegenURL                      string
	ProtoJSON                     template.JS // JSON with <, >, & escaped
	ProtoVer                      string
}

type WireframePageVM struct {
	Wireframes []WFVM
}

// protoModel is the behaviour model proto.js reads from the JSON script.
type protoModel struct {
	WF      string                    `json:"wf"`
	Roles   []string                  `json:"roles"`
	Codes   []string                  `json:"codes"`
	Screens map[string]protoScreen    `json:"screens"`
	Comps   map[string]CompVM         `json:"comps"`
	Steps   map[string][]protoStepRef `json:"steps"` // screen id -> journey steps showing it
}

type protoScreen struct {
	Name  string   `json:"name"`
	Roles []string `json:"roles"`
	Nodes []string `json:"nodes,omitempty"`
}

type protoStepRef struct {
	Journey int `json:"j"`
	Step    int `json:"n"`
}

// protoJSON marshals v for a <script type="application/json"> element.
// encoding/json escapes <, >, & and U+2028/9, so no value can close the
// script element or start markup.
func protoJSON(v any) template.JS {
	b, err := json.Marshal(v)
	if err != nil {
		return template.JS("{}")
	}
	return template.JS(b)
}

// cleanLabel drops a trailing menu glyph ("React" + down-triangle) and
// reports it: the view draws a chevron icon instead of the text glyph.
func cleanLabel(s string) (string, bool) {
	t := strings.TrimSpace(s)
	for _, g := range []string{"\u25be", "\u25bc", "\u2304"} {
		if strings.HasSuffix(t, g) {
			return strings.TrimSpace(strings.TrimSuffix(t, g)), true
		}
	}
	return s, false
}

// stateName shows the "entity does not exist yet" state (empty set) as a word.
func stateName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "\u2205" || s == "-" {
		return "none"
	}
	return s
}

func splitStates(s string) []string {
	var out []string
	for _, p := range strings.Split(s, "/") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, stateName(p))
		}
	}
	if len(out) == 0 {
		out = []string{"none"}
	}
	return out
}

func toInt(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

func fieldVM(f domain.FieldSpec) *WFFieldVM {
	fv := &WFFieldVM{Type: f.Type, Required: f.Required, Enum: f.EnumValues, Ref: f.RefEntity}
	if f.Required {
		fv.Tags = append(fv.Tags, "required")
	} else {
		fv.Tags = append(fv.Tags, "optional")
	}
	if f.RefEntity != "" {
		fv.Tags = append(fv.Tags, "ref "+f.RefEntity)
	} else if f.Type != "" {
		fv.Tags = append(fv.Tags, f.Type)
	}
	keys := make([]string, 0, len(f.Constraints))
	for k := range f.Constraints {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := f.Constraints[k]
		switch k {
		case "max_length":
			fv.MaxLength = toInt(v)
			fv.Tags = append(fv.Tags, fmt.Sprintf("max %d chars", fv.MaxLength))
		case "max_mb":
			fv.Tags = append(fv.Tags, fmt.Sprintf("max %v MB", v))
		case "mime":
			fv.Tags = append(fv.Tags, fmt.Sprint(v))
		default:
			fv.Tags = append(fv.Tags, fmt.Sprintf("%s %v", strings.ReplaceAll(k, "_", " "), v))
		}
	}
	if len(f.EnumValues) > 0 {
		fv.Tags = append(fv.Tags, strings.Join(f.EnumValues, " | "))
	}
	return fv
}

func nodeClass(t string) string {
	switch t {
	case "userTask", "serviceTask", "task":
		return "task"
	case "boundaryError":
		return "error"
	case "exclusiveGateway", "parallelGateway":
		return "gateway"
	}
	return "event"
}

// parseRoute reads an on_error value: a screen id, "inline: msg" or "banner: msg".
func parseRoute(code, v string, scName map[string]string) RouteVM {
	r := RouteVM{Code: code}
	if n, ok := scName[v]; ok {
		r.Kind, r.Screen, r.ScreenName = "screen", v, n
		return r
	}
	kind, text, ok := strings.Cut(v, ":")
	kind = strings.TrimSpace(kind)
	if ok && (kind == "inline" || kind == "banner") {
		r.Kind, r.Text = kind, strings.TrimSpace(text)
	} else {
		r.Kind, r.Text = "inline", strings.TrimSpace(v)
	}
	return r
}

// transition derives what an action does to its intent's entity. When the
// intent lists alternative outcomes, an input enum the action's label names
// picks one (Keep / Hide on decision keep|hide); otherwise the exclusive
// gateway after the intent's task decides, and its default branch goes first.
func transition(it *domain.Intent, label string, f *domain.BpmnFlow, taskID string) *TransVM {
	if len(it.Effects) == 0 {
		return nil
	}
	e := it.Effects[0]
	tv := &TransVM{Entity: e.Entity, From: splitStates(e.From), To: splitStates(e.To), Pick: 0}
	if len(tv.To) < 2 {
		return tv
	}
	tv.Pick = -1
	l := strings.ToLower(strings.TrimSpace(label))
	for _, in := range it.Input {
		if len(in.EnumValues) != len(tv.To) {
			continue
		}
		for i, ev := range in.EnumValues {
			if strings.ToLower(ev) == l {
				tv.Pick = i
				return tv
			}
		}
	}
	if f == nil || taskID == "" {
		return tv
	}
	for _, ed := range f.Edges {
		if ed.From != taskID {
			continue
		}
		g, ok := f.Node(ed.To)
		if !ok || nodeClass(g.Type) != "gateway" {
			continue
		}
		tv.Via = g.Label
		for _, ge := range f.Edges {
			if ge.From != g.ID || !ge.IsDefault {
				continue
			}
			if end, ok := f.Node(ge.To); ok {
				for i, o := range tv.To {
					if strings.EqualFold(o, end.Label) {
						tv.To[0], tv.To[i] = tv.To[i], tv.To[0]
					}
				}
			}
		}
	}
	return tv
}

func protoVer(b template.JS) string {
	h := fnv.New64a()
	h.Write([]byte(b))
	return fmt.Sprintf("%x", h.Sum64())
}

func (s *Server) wireframeVM(c *pageCtx) *WireframePageVM {
	sn := c.snap
	vm := &WireframePageVM{}
	ik := func(id string) string {
		if it, ok := sn.Intents[id]; ok {
			return it.Key
		}
		return id
	}
	for _, id := range sn.IDs(domain.TypeWireframe) {
		w := sn.Wireframes[id]
		wv := WFVM{ID: w.ID, Key: w.Key, Name: w.Name, Status: string(w.Status), Branch: sn.Branches[w.BranchID].Key, Locked: lockOf(sn, domain.TypeWireframe, w.ID) != nil,
			T: s.target(c, domain.TypeWireframe, w.ID, "", w.Key, "wf-"+w.ID, w.Name, "Wireframe", w.Trace.RequirementIDs)}
		wv.Badge, wv.BadgeClass = s.editBadge(c, domain.TypeWireframe, w.ID)
		for _, a := range w.Ambiguities {
			wv.Amb = append(wv.Amb, AmbVM{Text: a.Text, Target: a.Target, By: s.app.UserName(a.RaisedBy)})
		}
		scName := map[string]string{}
		for _, sc := range w.Screens {
			scName[sc.ID] = sc.Name
		}
		route := func(v string) string {
			if n, ok := scName[v]; ok {
				return n
			}
			return v
		}
		f := firstFlow(sn, w)
		taskOfIntent := map[string]domain.Node{}
		errNode := map[string]string{} // task id|code -> boundary error node id
		if f != nil {
			for _, n := range f.Nodes {
				if n.IntentID != "" {
					if _, ok := taskOfIntent[n.IntentID]; !ok {
						taskOfIntent[n.IntentID] = n
					}
				}
				if n.ErrorCode != "" && n.AttachedTo != "" {
					errNode[n.AttachedTo+"|"+n.ErrorCode] = n.ID
				}
			}
		}
		model := protoModel{WF: w.ID, Screens: map[string]protoScreen{}, Comps: map[string]CompVM{}, Steps: map[string][]protoStepRef{}}
		roleSet := map[string]bool{}
		seenIntent := map[string]bool{}
		errSet := map[string]bool{}
		for _, sc := range w.Screens {
			key := sc.Name
			var reqIDs []string
			sv := ScreenVM{ID: sc.ID, Key: sc.Key, Name: sc.Name, Status: string(sc.Status), Roles: roleKeys(sn, sc.ActorRoleIDs), States: sc.States, Device: "phone", WF: w.ID,
				Selected: c.focus == sc.Name, Viewers: s.others(c, func(e realtime.Presence) bool { return e.Focus == key })}
			for _, r := range sv.Roles {
				if !roleSet[r] {
					roleSet[r] = true
					model.Roles = append(model.Roles, r)
				}
			}
			if sc.Status == domain.StatusStale {
				wv.StaleCount++
			}
			ps := protoScreen{Name: sc.Name, Roles: sv.Roles}
			if f != nil {
				for _, nid := range sc.FlowNodeIDs {
					if n, ok := f.Node(nid); ok {
						sv.FlowNodes = append(sv.FlowNodes, NodeVM{ID: n.ID, Label: n.Label, Type: n.Type, Class: nodeClass(n.Type)})
						ps.Nodes = append(ps.Nodes, n.ID)
					}
				}
			}
			for _, cp := range sc.Components {
				cv := CompVM{ID: cp.ID, Kind: cp.Kind, Hint: cp.Hint, Roles: roleKeys(sn, cp.ActorRoleIDs)}
				cv.Label, cv.Menu = cleanLabel(cp.Label)
				intentID := cp.IntentID
				if cp.Bind != nil {
					short := ik(cp.Bind.IntentID)
					if i := strings.LastIndex(short, "."); i >= 0 {
						short = short[i+1:]
					}
					cv.Binding = short + "." + cp.Bind.Side + "." + cp.Bind.Field
					if cp.Kind == "list" {
						cv.Binding = ik(cp.Bind.IntentID) + " " + cp.Bind.Field + "[]"
					}
					if it, ok := sn.Intents[cp.Bind.IntentID]; ok && cp.Kind == "field" {
						if fs, ok := it.Field(cp.Bind.Side, cp.Bind.Field); ok {
							cv.Field = fieldVM(fs)
						}
					}
					if intentID == "" {
						intentID = cp.Bind.IntentID
					}
				}
				if it, ok := sn.Intents[intentID]; ok {
					reqIDs = append(reqIDs, it.Trace.RequirementIDs...)
					if !seenIntent[it.ID] {
						seenIntent[it.ID] = true
						wv.Intents = append(wv.Intents, ChipVM{Key: it.Key, Name: it.Name, Status: string(it.Status), Locked: lockOf(sn, domain.TypeIntent, it.ID) != nil})
					}
				}
				if it, ok := sn.Intents[cp.IntentID]; ok {
					cv.IntentKey, cv.IntentName = it.Key, it.Name
					task, onFlow := taskOfIntent[it.ID]
					if onFlow {
						cv.Node, cv.NodeLabel = task.ID, task.Label
					}
					cv.Trans = transition(it, cv.Label, f, task.ID)
					for _, e := range it.Errors {
						cv.Returns = append(cv.Returns, e.Code)
						if strings.Contains(e.When, "max_length") {
							cv.LengthCode = e.Code
						}
					}
					if cv.Menu || strings.Contains(strings.ToLower(cp.Hint), "modal") {
						cv.Modal = !cv.Menu
						cv.Menu = true
						for _, in := range it.Input {
							if in.RefEntity == "" {
								cv.Inputs = append(cv.Inputs, InputVM{Name: in.Name, Type: in.Type, Required: in.Required, Enum: in.EnumValues})
							}
						}
					}
				} else if cp.IntentID != "" {
					cv.IntentKey = ik(cp.IntentID)
				}
				if cp.OnSuccess != "" {
					cv.OnSuccess, cv.OnSuccessName = cp.OnSuccess, route(cp.OnSuccess)
				}
				if cp.Target != "" {
					cv.Target, cv.TargetName = cp.Target, route(cp.Target)
				}
				for _, k := range sortedKeys(cp.OnError) {
					r := parseRoute(k, cp.OnError[k], scName)
					if cv.Node != "" {
						r.Node = errNode[cv.Node+"|"+k]
					}
					cv.OnError = append(cv.OnError, r)
					errSet[k] = true
				}
				for _, k := range cv.Returns {
					errSet[k] = true
				}
				sv.Comps = append(sv.Comps, cv)
				model.Comps[cv.ID] = cv
			}
			sv.T = s.target(c, domain.TypeWireframe, w.ID, sc.ID, sc.Name, anchorScreen(sc.ID), sc.Name, "Screen", uniq(reqIDs))
			if len(reqIDs) == 0 {
				sv.T.Trace = strings.Join(reqKeys(sn, w.Trace.RequirementIDs), " ")
			}
			wv.Screens = append(wv.Screens, sv)
			model.Screens[sc.ID] = ps
		}
		for k := range errSet {
			wv.ErrCodes = append(wv.ErrCodes, k)
		}
		sort.Strings(wv.ErrCodes)
		for i := range wv.Screens {
			wv.Screens[i].AllRoles = model.Roles
			wv.Screens[i].ErrCodes = wv.ErrCodes
		}
		model.Codes = wv.ErrCodes
		for ji, j := range w.Journeys {
			jv := JourneyVM{Name: j.Name}
			if fl, ok := sn.Flows[j.FlowID]; ok {
				jv.Flow, jv.FlowName = fl.Key, fl.Name
			}
			var prev *ScreenVM
			for si, st := range j.Steps {
				var cur *ScreenVM
				for k := range wv.Screens {
					if wv.Screens[k].ID == st {
						cur = &wv.Screens[k]
					}
				}
				step := JStepVM{N: si + 1, Screen: st, Name: route(st)}
				if cur != nil {
					step.Roles, step.Nodes = cur.Roles, cur.FlowNodes
				}
				if prev != nil {
					step.LinkKind = "handoff"
					for _, cp := range prev.Comps {
						if cp.Kind == "action" && cp.OnSuccess == st {
							step.LinkKind, step.LinkLabel, step.LinkKey = "ok", cp.Label, cp.IntentKey
							break
						}
						if cp.Kind == "nav" && cp.Target == st {
							step.LinkKind, step.LinkLabel = "nav", cp.Label
							break
						}
					}
					if step.LinkKind == "handoff" {
						step.LinkLabel = strings.Join(step.Roles, ", ")
					}
				}
				jv.Steps = append(jv.Steps, step)
				model.Steps[st] = append(model.Steps[st], protoStepRef{Journey: ji, Step: si + 1})
				prev = cur
			}
			wv.Journeys = append(wv.Journeys, jv)
		}
		wv.ProtoJSON = protoJSON(model)
		wv.ProtoVer = protoVer(wv.ProtoJSON)
		for _, e := range domain.ValidateWireframe(w, sn) {
			wv.Errors = append(wv.Errors, e.Error())
		}
		if c.ver.ID == c.head.ID && w.Status != domain.StatusValidated {
			op := domain.Op{Kind: domain.OpTransition, EntityType: domain.TypeWireframe, EntityID: w.ID, Path: "/status", Before: domain.MustJSON(w.Status), After: domain.MustJSON(domain.StatusValidated)}
			wv.CanValidate = policy.Evaluate(c.p, op, sn, s.app.Perms()).Effect == policy.Allow
		}
		if c.ver.ID == c.head.ID && wv.StaleCount > 0 {
			wv.CanRegenerate = policy.Has(c.p, s.app.Perms(), policy.Propose, policy.StageWireframe, domain.Target{Stage: policy.StageWireframe, BranchID: w.BranchID}, c.head.Snapshot)
			wv.RegenURL = "/p/" + seed.Slug + "/agent/wireframe?" + url.Values{"tab": {c.tab}, "branch": {wv.Branch}}.Encode()
		}
		vm.Wireframes = append(vm.Wireframes, wv)
	}
	return vm
}

func firstFlow(sn *domain.Snapshot, w *domain.Wireframe) *domain.BpmnFlow {
	for _, j := range w.Journeys {
		if f, ok := sn.Flows[j.FlowID]; ok {
			return f
		}
	}
	return nil
}
