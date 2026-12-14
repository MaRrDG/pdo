package domain

import (
	"fmt"
	"sort"
)

// ValidationError is a rule violation found by ValidateFlow / ValidateWireframe.
type ValidationError struct {
	Rule   string `json:"rule"`
	Entity string `json:"entity"` // flow or wireframe key
	Target string `json:"target"` // node / component / screen id
	Msg    string `json:"msg"`
}

func (e ValidationError) Error() string {
	return fmt.Sprintf("%s [%s] %s: %s", e.Entity, e.Rule, e.Target, e.Msg)
}

var taskTypes = map[string]bool{"task": true, "userTask": true, "serviceTask": true}

// ValidateFlow enforces 01-domain-model §3 BpmnFlow rules 1–5.
func ValidateFlow(f *BpmnFlow, s *Snapshot) []ValidationError {
	var errs []ValidationError
	add := func(rule, target, msg string, a ...any) {
		errs = append(errs, ValidationError{Rule: rule, Entity: f.Key, Target: target, Msg: fmt.Sprintf(msg, a...)})
	}
	nodes := map[string]Node{}
	var starts, ends []string
	for _, n := range f.Nodes {
		nodes[n.ID] = n
		switch n.Type {
		case "startEvent":
			starts = append(starts, n.ID)
		case "endEvent":
			ends = append(ends, n.ID)
		}
	}
	// Rule 1
	if len(starts) != 1 {
		add("FLOW1", f.Key, "expected exactly one startEvent, found %d", len(starts))
	}
	if len(ends) == 0 {
		add("FLOW1", f.Key, "expected at least one endEvent")
	}
	out := map[string][]Edge{}
	for _, e := range f.Edges {
		if _, ok := nodes[e.From]; !ok {
			add("FLOW1", e.ID, "edge from unknown node %q", e.From)
		}
		if _, ok := nodes[e.To]; !ok {
			add("FLOW1", e.ID, "edge to unknown node %q", e.To)
		}
		out[e.From] = append(out[e.From], e)
	}
	if len(starts) == 1 {
		seen := map[string]bool{starts[0]: true}
		queue := []string{starts[0]}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			next := []string{}
			for _, e := range out[cur] {
				next = append(next, e.To)
			}
			for _, n := range f.Nodes { // boundary events ride on their host task
				if n.Type == "boundaryError" && n.AttachedTo == cur {
					next = append(next, n.ID)
				}
			}
			for _, nx := range next {
				if !seen[nx] {
					seen[nx] = true
					queue = append(queue, nx)
				}
			}
		}
		for _, n := range f.Nodes {
			if !seen[n.ID] {
				add("FLOW1", n.ID, "node %q is not reachable from the start", n.Label)
			}
		}
	}
	for _, n := range f.Nodes {
		// Rule 2
		if taskTypes[n.Type] {
			it, ok := s.Intents[n.IntentID]
			if n.IntentID == "" || !ok {
				add("FLOW2", n.ID, "task %q does not reference an existing intent", n.Label)
				continue
			}
			// Rule 3
			if n.Type == "userTask" {
				lane, ok := f.Lane(n.LaneID)
				if !ok {
					add("FLOW3", n.ID, "userTask %q has no lane", n.Label)
				} else if !contains(it.AllowedActorRoles, lane.ActorRoleID) {
					add("FLOW3", n.ID, "lane %q actor role is not allowed to run %s", lane.Name, it.Key)
				}
			}
		}
		// Rule 4
		if n.Type == "exclusiveGateway" {
			for _, e := range out[n.ID] {
				if e.Condition == "" && !e.IsDefault {
					add("FLOW4", e.ID, "gateway %q edge has no condition and is not default", n.Label)
				}
			}
		}
		// Rule 5
		if n.Type == "boundaryError" {
			host, ok := nodes[n.AttachedTo]
			if !ok {
				add("FLOW5", n.ID, "boundary error is not attached to a task")
				continue
			}
			it, ok := s.Intents[host.IntentID]
			if !ok || !it.HasError(n.ErrorCode) {
				add("FLOW5", n.ID, "error code %q is not declared on the attached intent", n.ErrorCode)
			}
		}
	}
	return errs
}

// ValidateWireframe enforces the wireframe rules.
func ValidateWireframe(w *Wireframe, s *Snapshot) []ValidationError {
	var errs []ValidationError
	add := func(rule, target, msg string, a ...any) {
		errs = append(errs, ValidationError{Rule: rule, Entity: w.Key, Target: target, Msg: fmt.Sprintf(msg, a...)})
	}
	screens := map[string]bool{}
	for _, sc := range w.Screens {
		screens[sc.ID] = true
	}
	for _, sc := range w.Screens {
		for _, c := range sc.Components {
			target := sc.Name + " · " + c.Label
			if c.Bind != nil {
				it, ok := s.Intents[c.Bind.IntentID]
				if !ok {
					add("WF2", target, "bound intent %q does not exist", c.Bind.IntentID)
				} else if _, ok := it.Field(c.Bind.Side, c.Bind.Field); !ok {
					add("WF2", target, "field %q is not in %s.%s", c.Bind.Field, it.Key, c.Bind.Side)
				}
			}
			if c.Kind == "action" {
				it, ok := s.Intents[c.IntentID]
				if c.IntentID == "" || !ok {
					add("WF1", target, "action does not point at an existing intent")
					continue
				}
				roles := c.ActorRoleIDs
				if len(roles) == 0 {
					roles = sc.ActorRoleIDs
				}
				for _, r := range roles {
					if !contains(it.AllowedActorRoles, r) {
						name := r
						if ar, ok := s.ActorRoles[r]; ok {
							name = ar.Key
						}
						add("WF3", target, "action %s is shown to %s, who may not run it", it.Key, name)
					}
				}
				for _, e := range it.Errors {
					if _, ok := c.OnError[e.Code]; !ok {
						add("WF4", target, "error %s of %s has no on_error handling", e.Code, it.Key)
					}
				}
				if c.OnSuccess != "" && !screens[c.OnSuccess] {
					add("WF5", target, "on_success target %q is not a screen", c.OnSuccess)
				}
			}
			if c.Kind == "nav" && c.Target != "" && !screens[c.Target] {
				add("WF5", target, "nav target %q is not a screen", c.Target)
			}
		}
	}
	for _, j := range w.Journeys {
		if _, ok := s.Flows[j.FlowID]; !ok {
			add("WF6", j.Name, "journey references unknown flow %q", j.FlowID)
		}
		for _, st := range j.Steps {
			if !screens[st] {
				add("WF6", j.Name, "journey step %q is not a screen", st)
			}
		}
	}
	return errs
}

// ValidateAll runs both validators over every flow and wireframe.
func ValidateAll(s *Snapshot) []ValidationError {
	var errs []ValidationError
	for _, id := range s.IDs(TypeFlow) {
		errs = append(errs, ValidateFlow(s.Flows[id], s)...)
	}
	for _, id := range s.IDs(TypeWireframe) {
		errs = append(errs, ValidateWireframe(s.Wireframes[id], s)...)
	}
	return errs
}

// ValidateSchema checks structural invariants that block a commit.
func ValidateSchema(s *Snapshot) []string {
	var errs []string
	keys := map[string]string{}
	for _, id := range s.IDs(TypeIntent) {
		it := s.Intents[id]
		if it.Key == "" {
			errs = append(errs, "intent "+id+" has no key")
		}
		if other, dup := keys[it.Key]; dup {
			errs = append(errs, fmt.Sprintf("intent key %s is used by %s and %s", it.Key, other, id))
		}
		keys[it.Key] = id
		if _, ok := s.Branches[it.BranchID]; !ok {
			errs = append(errs, "intent "+it.Key+" references unknown branch")
		}
	}
	sort.Strings(errs)
	return errs
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Contains is exported for other packages.
func Contains(list []string, v string) bool { return contains(list, v) }

// ---- state machines ----

var artefactTransitions = map[Status][]Status{
	StatusProposed:  {StatusAccepted},
	StatusAccepted:  {StatusValidated, StatusStale},
	StatusValidated: {StatusStale},
	StatusStale:     {StatusValidated, StatusAccepted},
}

// CanTransition reports whether an artefact may move from -> to.
func CanTransition(entityType string, from, to Status) bool {
	if entityType == TypeRequirement {
		return from == StatusProposed && to == StatusAccepted
	}
	for _, t := range artefactTransitions[from] {
		if t == to {
			return true
		}
	}
	return false
}

var crTransitions = map[string][]string{
	CRDraft:      {CRProposed},
	CRProposed:   {CRApproved, CRRejected, CRConflicted, CRWithdrawn},
	CRConflicted: {CRProposed, CRWithdrawn},
}

// CanTransitionCR reports whether a ChangeRequest may move from -> to.
func CanTransitionCR(from, to string) bool {
	for _, t := range crTransitions[from] {
		if t == to {
			return true
		}
	}
	return false
}
