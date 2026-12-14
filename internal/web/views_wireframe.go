package web

// Wireframe view model: spec frames and the clickable prototype data.

import (
	"encoding/json"
	"net/url"
	"sort"
	"strings"

	"pdo/internal/domain"
	"pdo/internal/policy"
	"pdo/internal/realtime"
	"pdo/internal/seed"
)

// ---------------------------------------------------------------- wireframe

type KV struct{ K, V string }

type CompVM struct {
	ID, Kind, Label, Hint, Binding, IntentKey, OnSuccess, Target string
	OnError                                                      []KV
	Roles                                                        []string
}

type ScreenVM struct {
	ID, Key, Name, Status string
	Roles, States         []string
	FlowNodes             []string
	Comps                 []CompVM
	Viewers               []PresVM
	Selected              bool
	Device                string // phone | desktop
	T                     TargetVM
}

type JourneyVM struct {
	Name, Flow string
	Steps      []string
}

// ProtoCompVM is a component in the clickable prototype. Routes are screen
// ids (navigate) or "inline: message" text (shown in place).
type ProtoCompVM struct {
	Kind, Label, Hint                 string
	IntentKey, Node                   string
	Entity, From, To                  string
	Success, Target                   string
	Errors                            string // JSON object code -> route
	SuccessName, TargetName, ErrCodes string
}

type ProtoScreenVM struct {
	ID, Name, Device string
	Comps            []ProtoCompVM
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
	Proto                         []ProtoScreenVM
	ErrCodes                      []string
	Amb                           []AmbVM
	T                             TargetVM
	CanRegenerate                 bool
	RegenURL                      string
}

type WireframePageVM struct {
	Wireframes []WFVM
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
		nodeOfIntent := map[string]string{}
		if f != nil {
			for _, n := range f.Nodes {
				if n.IntentID != "" && nodeOfIntent[n.IntentID] == "" {
					nodeOfIntent[n.IntentID] = n.Label
				}
			}
		}
		seenIntent := map[string]bool{}
		errSet := map[string]bool{}
		for _, sc := range w.Screens {
			key := sc.Name
			var reqIDs []string
			ps := ProtoScreenVM{ID: sc.ID, Name: sc.Name, Device: "phone"}
			sv := ScreenVM{ID: sc.ID, Key: sc.Key, Name: sc.Name, Status: string(sc.Status), Roles: roleKeys(sn, sc.ActorRoleIDs), States: sc.States, Device: "phone",
				Selected: c.focus == sc.Name, Viewers: s.others(c, func(e realtime.Presence) bool { return e.Focus == key })}
			if sc.Status == domain.StatusStale {
				wv.StaleCount++
			}
			if f != nil {
				for _, nid := range sc.FlowNodeIDs {
					if n, ok := f.Node(nid); ok {
						sv.FlowNodes = append(sv.FlowNodes, n.Label)
					}
				}
			}
			for _, cp := range sc.Components {
				cv := CompVM{ID: cp.ID, Kind: cp.Kind, Label: cp.Label, Hint: cp.Hint, Roles: roleKeys(sn, cp.ActorRoleIDs)}
				pc := ProtoCompVM{Kind: cp.Kind, Label: cp.Label, Hint: cp.Hint}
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
				if cp.IntentID != "" {
					cv.IntentKey = ik(cp.IntentID)
					pc.IntentKey = cv.IntentKey
					pc.Node = nodeOfIntent[cp.IntentID]
					if it, ok := sn.Intents[cp.IntentID]; ok && len(it.Effects) > 0 {
						pc.Entity, pc.From, pc.To = it.Effects[0].Entity, it.Effects[0].From, it.Effects[0].To
					}
				}
				if cp.OnSuccess != "" {
					cv.OnSuccess = route(cp.OnSuccess)
					pc.Success, pc.SuccessName = cp.OnSuccess, route(cp.OnSuccess)
				}
				if cp.Target != "" {
					cv.Target = route(cp.Target)
					pc.Target, pc.TargetName = cp.Target, route(cp.Target)
				}
				errs := map[string]string{}
				var codes []string
				for _, k := range sortedKeys(cp.OnError) {
					cv.OnError = append(cv.OnError, KV{k, route(cp.OnError[k])})
					errs[k] = cp.OnError[k]
					codes = append(codes, k)
					errSet[k] = true
				}
				eb, _ := json.Marshal(errs)
				pc.Errors, pc.ErrCodes = string(eb), strings.Join(codes, " ")
				sv.Comps = append(sv.Comps, cv)
				ps.Comps = append(ps.Comps, pc)
			}
			sv.T = s.target(c, domain.TypeWireframe, w.ID, sc.ID, sc.Name, anchorScreen(sc.ID), sc.Name, "Screen", uniq(reqIDs))
			if len(reqIDs) == 0 {
				sv.T.Trace = strings.Join(reqKeys(sn, w.Trace.RequirementIDs), " ")
			}
			wv.Screens = append(wv.Screens, sv)
			wv.Proto = append(wv.Proto, ps)
		}
		for k := range errSet {
			wv.ErrCodes = append(wv.ErrCodes, k)
		}
		sort.Strings(wv.ErrCodes)
		for _, j := range w.Journeys {
			jv := JourneyVM{Name: j.Name}
			if f, ok := sn.Flows[j.FlowID]; ok {
				jv.Flow = f.Key
			}
			for _, st := range j.Steps {
				jv.Steps = append(jv.Steps, scName[st])
			}
			wv.Journeys = append(wv.Journeys, jv)
		}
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
