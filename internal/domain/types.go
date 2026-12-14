// Package domain holds the pure PDO domain: entities, snapshots, ChangeSet
// Diff/Apply, validation, state machines and impact analysis. No I/O.
package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Status is the lifecycle status of an artefact.
type Status string

const (
	StatusProposed  Status = "proposed"
	StatusAccepted  Status = "accepted"
	StatusValidated Status = "validated"
	StatusStale     Status = "stale"
	StatusArchived  Status = "archived"
)

// Entity type names used in ops, locks and policy.
const (
	TypeInput       = "input"
	TypeRequirement = "requirement"
	TypeActorRole   = "actor_role"
	TypeBranch      = "branch"
	TypePhase       = "phase"
	TypeIntent      = "intent"
	TypeFlow        = "flow"
	TypeWireframe   = "wireframe"
	TypeLock        = "lock"
	TypeStage       = "stage"
	TypeProject     = "project"
)

// EntityTypes is the deterministic order used by Diff.
var EntityTypes = []string{TypeRequirement, TypeActorRole, TypeBranch, TypePhase, TypeIntent, TypeFlow, TypeWireframe, TypeLock}

// TraceLink ties an artefact to the requirements it comes from.
type TraceLink struct {
	RequirementIDs []string `json:"requirement_ids,omitempty"`
	Assumption     bool     `json:"assumption,omitempty"`
}

// Organization / Project / User.
type Project struct {
	ID         string    `json:"id"`
	Slug       string    `json:"slug"`
	OrgID      string    `json:"org_id"`
	Name       string    `json:"name"`
	ClientName string    `json:"client_name"`
	Stage      string    `json:"stage"`
	CreatedAt  time.Time `json:"created_at"`
	CreatedBy  string    `json:"created_by"`
}

type User struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Initials string `json:"initials"`
	Title    string `json:"title"` // display role, e.g. "Lead"
	Color    string `json:"color"`
}

// InitialInput is the immutable v0 baseline. There is no update path.
type InitialInput struct {
	ID          string    `json:"id"`
	ProjectID   string    `json:"project_id"`
	Kind        string    `json:"kind"` // baseline | addendum
	Brief       string    `json:"brief"`
	Goals       []string  `json:"goals"`
	Attachments []string  `json:"attachments,omitempty"`
	GatheredAt  time.Time `json:"gathered_at"`
	GatheredBy  string    `json:"gathered_by"`
	ContentHash string    `json:"content_hash"`
}

// ComputeHash returns the sha256 over the immutable content.
func (in *InitialInput) ComputeHash() string {
	h := sha256.New()
	h.Write([]byte(in.ID + "\x00" + in.Brief))
	for _, g := range in.Goals {
		h.Write([]byte("\x00" + g))
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// Verify reports whether the stored hash still matches the content.
func (in *InitialInput) Verify() bool { return in.ContentHash == in.ComputeHash() }

// Requirement lives in the version snapshot. Accepted requirements are immutable.
type Requirement struct {
	ID         string  `json:"id"`
	Key        string  `json:"key"`
	InputID    string  `json:"input_id"`
	Text       string  `json:"text"`
	Quote      string  `json:"quote,omitempty"`
	SourceSpan [2]int  `json:"source_span"`
	Kind       string  `json:"kind"`
	Confidence float64 `json:"confidence,omitempty"`
	Status     Status  `json:"status"`
	CreatedBy  string  `json:"created_by,omitempty"`
}

// Ambiguity is an open question recorded instead of an invented answer.
// Agents and people flag them on branches, intents, flows and wireframes.
type Ambiguity struct {
	Text       string `json:"text"`
	Assumption string `json:"assumption,omitempty"`
	Target     string `json:"target,omitempty"`    // part of the entity, e.g. "screen Compose post"
	RaisedBy   string `json:"raised_by,omitempty"` // user id
}

type Branch struct {
	ID          string      `json:"id"`
	Key         string      `json:"key"`
	Name        string      `json:"name"`
	ParentID    string      `json:"parent_id,omitempty"`
	Description string      `json:"description,omitempty"`
	Order       int         `json:"order"`
	Status      Status      `json:"status"`
	Trace       TraceLink   `json:"trace"`
	Ambiguities []Ambiguity `json:"ambiguities,omitempty"`
}

type Phase struct {
	ID           string    `json:"id"`
	BranchID     string    `json:"branch_id"`
	Order        int       `json:"order"`
	Name         string    `json:"name"`
	Goal         string    `json:"goal,omitempty"`
	Candidates   []string  `json:"candidates,omitempty"` // candidate intent names from the plan
	IntentIDs    []string  `json:"intent_ids,omitempty"`
	ExitCriteria []string  `json:"exit_criteria,omitempty"`
	Status       Status    `json:"status"`
	Trace        TraceLink `json:"trace"`
}

type ActorRole struct {
	ID          string    `json:"id"`
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Trace       TraceLink `json:"trace"`
}

type FieldSpec struct {
	Name        string         `json:"name"`
	Type        string         `json:"type"`
	Required    bool           `json:"required,omitempty"`
	Constraints map[string]any `json:"constraints,omitempty"`
	EnumValues  []string       `json:"enum_values,omitempty"`
	RefEntity   string         `json:"ref_entity,omitempty"`
}

type ErrorSpec struct {
	Code string `json:"code"`
	When string `json:"when"`
}

type StateTransition struct {
	Entity string `json:"entity"`
	From   string `json:"from"`
	To     string `json:"to"`
}

type Intent struct {
	ID                string            `json:"id"`
	Key               string            `json:"key"`
	Name              string            `json:"name"`
	Description       string            `json:"description,omitempty"`
	BranchID          string            `json:"branch_id"`
	Input             []FieldSpec       `json:"input,omitempty"`
	Output            []FieldSpec       `json:"output,omitempty"`
	Errors            []ErrorSpec       `json:"errors,omitempty"`
	AllowedActorRoles []string          `json:"allowed_actor_roles,omitempty"`
	Preconditions     []string          `json:"preconditions,omitempty"`
	Effects           []StateTransition `json:"effects,omitempty"`
	Emits             []string          `json:"emits,omitempty"`
	Internal          bool              `json:"internal,omitempty"`
	Status            Status            `json:"status"`
	Trace             TraceLink         `json:"trace"`
	Ambiguities       []Ambiguity       `json:"ambiguities,omitempty"`
}

// Field returns the named field from input or output.
func (it *Intent) Field(side, name string) (FieldSpec, bool) {
	list := it.Input
	if side == "output" {
		list = it.Output
	}
	for _, f := range list {
		if f.Name == name {
			return f, true
		}
	}
	return FieldSpec{}, false
}

// HasError reports whether code is a declared error.
func (it *Intent) HasError(code string) bool {
	for _, e := range it.Errors {
		if e.Code == code {
			return true
		}
	}
	return false
}

// BPMN.
type Lane struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ActorRoleID string `json:"actor_role_id"`
}

type Node struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Label      string `json:"label"`
	LaneID     string `json:"lane_id,omitempty"`
	IntentID   string `json:"intent_id,omitempty"`
	ErrorCode  string `json:"error_code,omitempty"`
	AttachedTo string `json:"attached_to,omitempty"`
	Timer      string `json:"timer,omitempty"`
}

type Edge struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	Condition string `json:"condition,omitempty"`
	IsDefault bool   `json:"is_default,omitempty"`
}

type BpmnFlow struct {
	ID       string    `json:"id"`
	Key      string    `json:"key"`
	Name     string    `json:"name"`
	BranchID string    `json:"branch_id"`
	Status   Status    `json:"status"`
	Trace    TraceLink `json:"trace"`
	Lanes    []Lane    `json:"lanes,omitempty"`
	Nodes    []Node    `json:"nodes,omitempty"`
	Edges    []Edge    `json:"edges,omitempty"`

	Ambiguities []Ambiguity `json:"ambiguities,omitempty"`
}

func (f *BpmnFlow) Node(id string) (Node, bool) {
	for _, n := range f.Nodes {
		if n.ID == id {
			return n, true
		}
	}
	return Node{}, false
}

func (f *BpmnFlow) Lane(id string) (Lane, bool) {
	for _, l := range f.Lanes {
		if l.ID == id {
			return l, true
		}
	}
	return Lane{}, false
}

// Wireframe.
type Binding struct {
	IntentID string `json:"intent_id"`
	Side     string `json:"side"` // input | output
	Field    string `json:"field"`
}

type Component struct {
	ID           string            `json:"id"`
	Kind         string            `json:"kind"` // field|display|list|action|state_badge|nav
	Label        string            `json:"label"`
	Hint         string            `json:"hint,omitempty"`
	Bind         *Binding          `json:"bind,omitempty"`
	IntentID     string            `json:"intent_id,omitempty"`
	ActorRoleIDs []string          `json:"actor_role_ids,omitempty"` // optional narrowing of who sees it
	OnSuccess    string            `json:"on_success,omitempty"`
	OnError      map[string]string `json:"on_error,omitempty"` // code -> screen id or inline message
	Target       string            `json:"target,omitempty"`   // nav target screen
}

type Screen struct {
	ID           string      `json:"id"`
	Key          string      `json:"key"`
	Name         string      `json:"name"`
	ActorRoleIDs []string    `json:"actor_role_ids,omitempty"`
	FlowNodeIDs  []string    `json:"flow_node_ids,omitempty"`
	Components   []Component `json:"components,omitempty"`
	States       []string    `json:"states,omitempty"`
	Status       Status      `json:"status"`
}

type Journey struct {
	ID     string   `json:"id"`
	Name   string   `json:"name"`
	FlowID string   `json:"flow_id"`
	Steps  []string `json:"steps"`
}

type Wireframe struct {
	ID       string    `json:"id"`
	Key      string    `json:"key"`
	Name     string    `json:"name"`
	BranchID string    `json:"branch_id"`
	Status   Status    `json:"status"`
	Trace    TraceLink `json:"trace"`
	Screens  []Screen  `json:"screens,omitempty"`
	Journeys []Journey `json:"journeys,omitempty"`

	Ambiguities []Ambiguity `json:"ambiguities,omitempty"`
}

func (w *Wireframe) Screen(id string) (Screen, bool) {
	for _, s := range w.Screens {
		if s.ID == id {
			return s, true
		}
	}
	return Screen{}, false
}

// Lock covers the target and its structural children in the same stage only.
type Lock struct {
	ID         string    `json:"id"`
	TargetType string    `json:"target_type"` // intent|flow|wireframe|branch|phase|stage|requirement
	TargetID   string    `json:"target_id"`
	Stage      string    `json:"stage"`
	Reason     string    `json:"reason"`
	LockedBy   string    `json:"locked_by"`
	At         time.Time `json:"at"`
}

// Snapshot is the full state of a version: stable ID -> artefact.
type Snapshot struct {
	Requirements map[string]*Requirement `json:"requirements"`
	ActorRoles   map[string]*ActorRole   `json:"actor_roles"`
	Branches     map[string]*Branch      `json:"branches"`
	Phases       map[string]*Phase       `json:"phases"`
	Intents      map[string]*Intent      `json:"intents"`
	Flows        map[string]*BpmnFlow    `json:"flows"`
	Wireframes   map[string]*Wireframe   `json:"wireframes"`
	Locks        map[string]*Lock        `json:"locks"`
}

// NewSnapshot returns an empty snapshot with all maps allocated.
func NewSnapshot() *Snapshot {
	return &Snapshot{
		Requirements: map[string]*Requirement{},
		ActorRoles:   map[string]*ActorRole{},
		Branches:     map[string]*Branch{},
		Phases:       map[string]*Phase{},
		Intents:      map[string]*Intent{},
		Flows:        map[string]*BpmnFlow{},
		Wireframes:   map[string]*Wireframe{},
		Locks:        map[string]*Lock{},
	}
}

// Clone deep-copies a snapshot.
func (s *Snapshot) Clone() *Snapshot {
	out := NewSnapshot()
	if s == nil {
		return out
	}
	b, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	if err := json.Unmarshal(b, out); err != nil {
		panic(err)
	}
	out.ensure()
	return out
}

func (s *Snapshot) ensure() {
	if s.Requirements == nil {
		s.Requirements = map[string]*Requirement{}
	}
	if s.ActorRoles == nil {
		s.ActorRoles = map[string]*ActorRole{}
	}
	if s.Branches == nil {
		s.Branches = map[string]*Branch{}
	}
	if s.Phases == nil {
		s.Phases = map[string]*Phase{}
	}
	if s.Intents == nil {
		s.Intents = map[string]*Intent{}
	}
	if s.Flows == nil {
		s.Flows = map[string]*BpmnFlow{}
	}
	if s.Wireframes == nil {
		s.Wireframes = map[string]*Wireframe{}
	}
	if s.Locks == nil {
		s.Locks = map[string]*Lock{}
	}
}

// CanonicalJSON returns a deterministic JSON encoding (map keys sorted).
func (s *Snapshot) CanonicalJSON() []byte {
	b, _ := json.Marshal(s)
	return b
}

// Hash returns a sha256 over the canonical snapshot.
func (s *Snapshot) Hash() string {
	sum := sha256.Sum256(s.CanonicalJSON())
	return "sha256:" + hex.EncodeToString(sum[:])
}

func rawOf[T any](m map[string]*T, id string) (json.RawMessage, bool) {
	v, ok := m[id]
	if !ok || v == nil {
		return nil, false
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, false
	}
	return b, true
}

func setRaw[T any](m map[string]*T, id string, raw json.RawMessage) error {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	m[id] = &v
	return nil
}

func idsOf[T any](m map[string]*T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Raw returns the JSON of an entity.
func (s *Snapshot) Raw(entityType, id string) (json.RawMessage, bool) {
	switch entityType {
	case TypeRequirement:
		return rawOf(s.Requirements, id)
	case TypeActorRole:
		return rawOf(s.ActorRoles, id)
	case TypeBranch:
		return rawOf(s.Branches, id)
	case TypePhase:
		return rawOf(s.Phases, id)
	case TypeIntent:
		return rawOf(s.Intents, id)
	case TypeFlow:
		return rawOf(s.Flows, id)
	case TypeWireframe:
		return rawOf(s.Wireframes, id)
	case TypeLock:
		return rawOf(s.Locks, id)
	}
	return nil, false
}

// SetRaw replaces an entity from JSON.
func (s *Snapshot) SetRaw(entityType, id string, raw json.RawMessage) error {
	s.ensure()
	switch entityType {
	case TypeRequirement:
		return setRaw(s.Requirements, id, raw)
	case TypeActorRole:
		return setRaw(s.ActorRoles, id, raw)
	case TypeBranch:
		return setRaw(s.Branches, id, raw)
	case TypePhase:
		return setRaw(s.Phases, id, raw)
	case TypeIntent:
		return setRaw(s.Intents, id, raw)
	case TypeFlow:
		return setRaw(s.Flows, id, raw)
	case TypeWireframe:
		return setRaw(s.Wireframes, id, raw)
	case TypeLock:
		return setRaw(s.Locks, id, raw)
	}
	return fmt.Errorf("unknown entity type %q", entityType)
}

// Delete removes an entity.
func (s *Snapshot) Delete(entityType, id string) {
	switch entityType {
	case TypeRequirement:
		delete(s.Requirements, id)
	case TypeActorRole:
		delete(s.ActorRoles, id)
	case TypeBranch:
		delete(s.Branches, id)
	case TypePhase:
		delete(s.Phases, id)
	case TypeIntent:
		delete(s.Intents, id)
	case TypeFlow:
		delete(s.Flows, id)
	case TypeWireframe:
		delete(s.Wireframes, id)
	case TypeLock:
		delete(s.Locks, id)
	}
}

// IDs returns sorted IDs for an entity type.
func (s *Snapshot) IDs(entityType string) []string {
	switch entityType {
	case TypeRequirement:
		return idsOf(s.Requirements)
	case TypeActorRole:
		return idsOf(s.ActorRoles)
	case TypeBranch:
		return idsOf(s.Branches)
	case TypePhase:
		return idsOf(s.Phases)
	case TypeIntent:
		return idsOf(s.Intents)
	case TypeFlow:
		return idsOf(s.Flows)
	case TypeWireframe:
		return idsOf(s.Wireframes)
	case TypeLock:
		return idsOf(s.Locks)
	}
	return nil
}

// Lookup helpers by human key.

func (s *Snapshot) IntentByKey(key string) *Intent {
	for _, id := range idsOf(s.Intents) {
		if s.Intents[id].Key == key {
			return s.Intents[id]
		}
	}
	return nil
}

func (s *Snapshot) BranchByKey(key string) *Branch {
	for _, id := range idsOf(s.Branches) {
		if s.Branches[id].Key == key {
			return s.Branches[id]
		}
	}
	return nil
}

func (s *Snapshot) RequirementByKey(key string) *Requirement {
	for _, id := range idsOf(s.Requirements) {
		if s.Requirements[id].Key == key {
			return s.Requirements[id]
		}
	}
	return nil
}

// BranchAncestors returns the branch id followed by its ancestors (self first).
func (s *Snapshot) BranchAncestors(branchID string) []string {
	var out []string
	seen := map[string]bool{}
	for id := branchID; id != "" && !seen[id]; {
		seen[id] = true
		out = append(out, id)
		b, ok := s.Branches[id]
		if !ok {
			break
		}
		id = b.ParentID
	}
	return out
}

// IsBranchWithin reports whether branchID equals or descends from ancestorID.
func (s *Snapshot) IsBranchWithin(branchID, ancestorID string) bool {
	for _, a := range s.BranchAncestors(branchID) {
		if a == ancestorID {
			return true
		}
	}
	return false
}

// SortedBranches returns branches ordered by tree (parent before children, by Order).
func (s *Snapshot) SortedBranches() []*Branch {
	var out []*Branch
	var walk func(parent string)
	walk = func(parent string) {
		var kids []*Branch
		for _, b := range s.Branches {
			if b.ParentID == parent {
				kids = append(kids, b)
			}
		}
		sort.Slice(kids, func(i, j int) bool {
			if kids[i].Order != kids[j].Order {
				return kids[i].Order < kids[j].Order
			}
			return kids[i].Key < kids[j].Key
		})
		for _, k := range kids {
			out = append(out, k)
			walk(k.ID)
		}
	}
	walk("")
	return out
}

// BranchDepth returns 0 for top-level branches.
func (s *Snapshot) BranchDepth(id string) int { return len(s.BranchAncestors(id)) - 1 }

// TopBranch returns the top-level ancestor of a branch.
func (s *Snapshot) TopBranch(id string) string {
	a := s.BranchAncestors(id)
	if len(a) == 0 {
		return ""
	}
	return a[len(a)-1]
}

// EntityKey returns a human key/name for any entity (best effort).
func (s *Snapshot) EntityKey(entityType, id string) string {
	switch entityType {
	case TypeRequirement:
		if r, ok := s.Requirements[id]; ok {
			return r.Key
		}
	case TypeActorRole:
		if r, ok := s.ActorRoles[id]; ok {
			return r.Key
		}
	case TypeBranch:
		if b, ok := s.Branches[id]; ok {
			return b.Key
		}
	case TypePhase:
		if p, ok := s.Phases[id]; ok {
			bk := ""
			if b, ok := s.Branches[p.BranchID]; ok {
				bk = b.Key
			}
			return bk + " / " + p.Name
		}
	case TypeIntent:
		if it, ok := s.Intents[id]; ok {
			return it.Key
		}
	case TypeFlow:
		if f, ok := s.Flows[id]; ok {
			return f.Key
		}
	case TypeWireframe:
		if w, ok := s.Wireframes[id]; ok {
			return w.Key
		}
	case TypeLock:
		if l, ok := s.Locks[id]; ok {
			return "lock " + l.TargetType + ":" + s.EntityKey(l.TargetType, l.TargetID)
		}
	}
	return id
}

// HasPrefixAny is a small helper.
func HasPrefixAny(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
