// Package policy is the single, pure permission choke point (02-governance §4).
package policy

import (
	"fmt"
	"strings"

	"pdo/internal/domain"
)

type Action string

const (
	Read          Action = "read"
	Edit          Action = "edit"
	Propose       Action = "propose"
	Approve       Action = "approve"
	Validate      Action = "validate"
	LockAct       Action = "lock"
	Export        Action = "export"
	ManageMembers Action = "manage_members"
)

// Stages.
const (
	StageInput      = "input"
	StagePlan       = "plan"
	StageIntents    = "intents"
	StageBpmn       = "bpmn"
	StageWireframe  = "wireframe"
	StageExport     = "export"
	StageGovernance = "governance"
)

var Stages = []string{StageInput, StagePlan, StageIntents, StageBpmn, StageWireframe, StageExport, StageGovernance}

// RolePermission is an allow entry. Default is deny.
type RolePermission struct {
	Action    Action `json:"action"`
	Stage     string `json:"stage"`
	ScopeKind string `json:"scope_kind"` // project | branch
}

type Role struct {
	ID    string           `json:"id"`
	Name  string           `json:"name"`
	Perms []RolePermission `json:"perms"`
}

// Membership binds a user to a role with a scope: "project" or "branch:<id>".
type Membership struct {
	UserID    string `json:"user_id"`
	ProjectID string `json:"project_id"`
	RoleID    string `json:"role_id"`
	Scope     string `json:"scope"`
}

// PermissionSet maps role id -> role.
type PermissionSet map[string]Role

// Principal is built server-side from the session, never from client input.
type Principal struct {
	UserID     string
	ProjectID  string
	Roles      []Membership
	ViaAgent   string // "" for direct human action
	AgentRunID string
}

type Effect string

const (
	Allow           Effect = "ALLOW"
	RequireApproval Effect = "REQUIRE_APPROVAL"
	Deny            Effect = "DENY"
)

type Reason struct {
	Code   string `json:"code"`
	Target string `json:"target"`
	Detail string `json:"detail,omitempty"`
}

type Permission struct {
	Action Action `json:"action"`
	Stage  string `json:"stage"`
	Scope  string `json:"scope"`
}

func (p Permission) String() string {
	if p.Action == "" {
		return ""
	}
	return fmt.Sprintf("%s on %s (%s)", p.Action, p.Stage, p.Scope)
}

type Decision struct {
	Effect       Effect     `json:"effect"`
	Reasons      []Reason   `json:"reasons"`
	Approver     Permission `json:"approver"`
	LockOverride bool       `json:"lock_override,omitempty"`
}

// Label is a short UI label for a decision.
func (d Decision) Label() string {
	code := ""
	if len(d.Reasons) > 0 {
		code = d.Reasons[0].Code
	}
	switch d.Effect {
	case Allow:
		if d.LockOverride {
			return "Allowed (lock override)"
		}
		return "Allowed"
	case RequireApproval:
		return "Needs approval: " + code
	}
	return "Denied: " + code
}

// DefaultRoles is the role table of 02-governance §2 (with the input-stage
// changes: Lead read/edit/validate, Analyst read/edit).
func DefaultRoles() PermissionSet {
	p := func(stage string, acts ...Action) []RolePermission {
		var out []RolePermission
		for _, a := range acts {
			out = append(out, RolePermission{Action: a, Stage: stage, ScopeKind: "project"})
		}
		return out
	}
	join := func(lists ...[]RolePermission) []RolePermission {
		var out []RolePermission
		for _, l := range lists {
			out = append(out, l...)
		}
		return out
	}
	return PermissionSet{
		"lead": {ID: "lead", Name: "Lead", Perms: join(
			p(StageInput, Read, Edit, Validate),
			p(StagePlan, Edit, Approve, Validate),
			p(StageIntents, Edit, Approve, Validate),
			p(StageBpmn, Edit, Approve, Validate),
			p(StageWireframe, Edit, Approve, Validate),
			p(StageExport, Export),
			p(StageGovernance, ManageMembers, LockAct),
		)},
		"designer": {ID: "designer", Name: "Product Designer", Perms: join(
			p(StageInput, Read),
			p(StagePlan, Propose),
			p(StageIntents, Edit),
			p(StageBpmn, Edit),
			p(StageWireframe, Edit),
			p(StageExport, Read),
		)},
		"analyst": {ID: "analyst", Name: "Business Analyst", Perms: join(
			p(StageInput, Read, Edit),
			p(StagePlan, Edit),
			p(StageIntents, Edit),
			p(StageBpmn, Propose),
			p(StageWireframe, Propose),
			p(StageExport, Read),
		)},
		"viewer": {ID: "viewer", Name: "Client Viewer", Perms: join(
			p(StageInput, Read),
			p(StagePlan, Read),
			p(StageIntents, Read),
			p(StageBpmn, Read),
			p(StageWireframe, Read),
		)},
	}
}

// implies: any action implies read; edit implies propose.
func grants(have, want Action) bool {
	if have == want {
		return true
	}
	if want == Read {
		return true
	}
	if want == Propose && have == Edit {
		return true
	}
	return false
}

// scopeCovers: project memberships cover everything; branch memberships cover
// only entities owned by that branch (or its sub-branches), never project-level ones.
func scopeCovers(scope string, t domain.Target, snap *domain.Snapshot) bool {
	if scope == "project" || scope == "" {
		return true
	}
	if !strings.HasPrefix(scope, "branch:") || t.ProjectLevel || t.BranchID == "" {
		return false
	}
	return snap.IsBranchWithin(t.BranchID, strings.TrimPrefix(scope, "branch:"))
}

// Has reports whether the principal holds action on (stage, scope of target).
func Has(p Principal, perms PermissionSet, a Action, stage string, t domain.Target, snap *domain.Snapshot) bool {
	if a == Read && t.ProjectLevel && len(p.Roles) > 0 && stage != StageExport {
		// every project member implicitly reads project-level entities
		return true
	}
	for _, m := range p.Roles {
		if m.ProjectID != "" && p.ProjectID != "" && m.ProjectID != p.ProjectID {
			continue
		}
		if !scopeCovers(m.Scope, t, snap) {
			continue
		}
		for _, rp := range perms[m.RoleID].Perms {
			if rp.Stage == stage && grants(rp.Action, a) {
				return true
			}
		}
	}
	return false
}

// HasStage reports whether the principal holds action on stage at project scope
// or on any branch (used for UI affordances only, never for decisions).
func HasStage(p Principal, perms PermissionSet, a Action, stage string) bool {
	for _, m := range p.Roles {
		for _, rp := range perms[m.RoleID].Perms {
			if rp.Stage == stage && grants(rp.Action, a) {
				return true
			}
		}
	}
	return false
}

func scopeOf(t domain.Target) string {
	if t.ProjectLevel || t.BranchID == "" {
		return "project"
	}
	return "branch:" + t.BranchID
}

func deny(code, target, detail string) Decision {
	return Decision{Effect: Deny, Reasons: []Reason{{Code: code, Target: target, Detail: detail}}}
}

// isDecisionOp detects decisions semantically: approve, any op touching a lock,
// and any op that would write status validated (transition, whole-entity
// update or add alike).
func isDecisionOp(op domain.Op) bool {
	return op.Kind == domain.OpApprove || op.IsLockOp() || op.IsValidateOp()
}

// isAcceptOp: requirement transition->accepted is a validate-class special op.
func isAcceptRequirement(op domain.Op) bool {
	if op.EntityType != domain.TypeRequirement {
		return false
	}
	return op.WritesStatus(domain.StatusAccepted)
}

// Evaluate is the single choke point. First match wins:
//  1. InitialInput or accepted Requirement               -> DENY IMMUTABLE
//  2. agent-originated approve/validate/lock/unlock op   -> DENY AGENT_FORBIDDEN
//  3. no read on (stage, scope)                          -> DENY NO_ACCESS
//  4. special ops: approve/validate/lock/unlock/export   -> ALLOW if held else DENY
//  5. target or same-stage ancestor locked: approve -> ALLOW (lock override);
//     edit/propose -> REQUIRE_APPROVAL LOCKED; else DENY
//  6. edit -> ALLOW   7. propose -> REQUIRE_APPROVAL NO_EDIT_PERMISSION   8. DENY NO_PERMISSION
func Evaluate(p Principal, op domain.Op, snap *domain.Snapshot, perms PermissionSet) Decision {
	t := domain.ResolveTarget(op, snap)
	if op.Kind == domain.OpExport {
		t = domain.Target{EntityType: domain.TypeProject, EntityID: op.EntityID, Key: "export", Stage: StageExport, ProjectLevel: true}
	}
	tgt := t.Key
	if tgt == "" {
		tgt = op.EntityID
	}
	tgt = op.EntityType + " " + tgt

	// 1. immutability
	if op.EntityType == domain.TypeInput {
		return deny("IMMUTABLE", tgt, "the v0 baseline is frozen")
	}
	if op.EntityType == domain.TypeRequirement && t.Exists && t.Status == domain.StatusAccepted && op.Kind != domain.OpApprove {
		return deny("IMMUTABLE", tgt, "accepted requirements are frozen")
	}
	// 2. agents never decide, validate or lock
	if isDecisionOp(op) && (op.OriginAgent != "" || p.ViaAgent != "") {
		agent := op.OriginAgent
		if agent == "" {
			agent = p.ViaAgent
		}
		return deny("AGENT_FORBIDDEN", tgt, "agent "+agent+" may not approve, validate or lock")
	}
	// 3. read
	if !Has(p, perms, Read, t.Stage, t, snap) {
		return deny("NO_ACCESS", tgt, "no read on "+t.Stage+" ("+scopeOf(t)+")")
	}
	// 4. special ops
	switch {
	case op.Kind == domain.OpApprove:
		if Has(p, perms, Approve, t.Stage, t, snap) {
			return Decision{Effect: Allow}
		}
		return deny("NO_APPROVE_PERMISSION", tgt, "needs approve on "+t.Stage+" ("+scopeOf(t)+")")
	case op.IsValidateOp() || isAcceptRequirement(op):
		if Has(p, perms, Validate, t.Stage, t, snap) {
			return Decision{Effect: Allow}
		}
		return deny("NO_VALIDATE_PERMISSION", tgt, "needs validate on "+t.Stage+" ("+scopeOf(t)+")")
	case op.IsLockOp():
		gt := domain.Target{Stage: StageGovernance, ProjectLevel: true}
		if Has(p, perms, LockAct, StageGovernance, gt, snap) {
			return Decision{Effect: Allow}
		}
		return deny("NO_LOCK_PERMISSION", tgt, "needs lock on governance")
	case op.Kind == domain.OpExport:
		if Has(p, perms, Export, StageExport, t, snap) {
			return Decision{Effect: Allow}
		}
		return deny("NO_EXPORT_PERMISSION", tgt, "needs export")
	}
	// 5. locks (same stage only)
	if l := domain.LockFor(t, snap); l != nil {
		detail := fmt.Sprintf("%s locked (%s)", snap.EntityKey(l.TargetType, l.TargetID), l.Reason)
		if Has(p, perms, Approve, t.Stage, t, snap) {
			return Decision{Effect: Allow, LockOverride: true, Reasons: []Reason{{Code: "LOCK_OVERRIDE", Target: tgt, Detail: detail}}}
		}
		if Has(p, perms, Edit, t.Stage, t, snap) || Has(p, perms, Propose, t.Stage, t, snap) {
			return Decision{Effect: RequireApproval, Reasons: []Reason{{Code: "LOCKED", Target: tgt, Detail: detail}},
				Approver: Permission{Action: Approve, Stage: t.Stage, Scope: scopeOf(t)}}
		}
		return deny("NO_PERMISSION", tgt, "locked, and no edit/propose on "+t.Stage)
	}
	// 6–8
	if Has(p, perms, Edit, t.Stage, t, snap) {
		return Decision{Effect: Allow}
	}
	if Has(p, perms, Propose, t.Stage, t, snap) {
		return Decision{Effect: RequireApproval, Reasons: []Reason{{Code: "NO_EDIT_PERMISSION", Target: tgt, Detail: "can only propose on " + t.Stage}},
			Approver: Permission{Action: Approve, Stage: t.Stage, Scope: scopeOf(t)}}
	}
	return deny("NO_PERMISSION", tgt, "no edit or propose on "+t.Stage+" ("+scopeOf(t)+")")
}

// Combine folds per-op decisions: any DENY wins, then any REQUIRE_APPROVAL.
func Combine(ds []Decision) Decision {
	out := Decision{Effect: Allow}
	for _, d := range ds {
		switch d.Effect {
		case Deny:
			if out.Effect != Deny {
				out = Decision{Effect: Deny}
			}
			out.Reasons = append(out.Reasons, d.Reasons...)
		case RequireApproval:
			if out.Effect == Allow {
				out = Decision{Effect: RequireApproval, Approver: d.Approver}
			}
			if out.Effect == RequireApproval {
				out.Reasons = append(out.Reasons, d.Reasons...)
			}
		case Allow:
			if d.LockOverride && out.Effect == Allow {
				out.LockOverride = true
				out.Reasons = append(out.Reasons, d.Reasons...)
			}
		}
	}
	return out
}

// CanDecide checks whether p may approve/reject a CR: never their own, never
// via an agent, and approve on every (stage, scope) the CR's ops touch.
func CanDecide(p Principal, requestedBy string, ops []domain.Op, snap *domain.Snapshot, perms PermissionSet) Decision {
	if p.UserID == requestedBy {
		return deny("OWN_CHANGE_REQUEST", "change request", "a requester can never approve their own change request")
	}
	var ds []Decision
	seen := map[string]bool{}
	for _, op := range ops {
		if op.Derived {
			continue
		}
		k := op.EntityType + "/" + op.EntityID
		if seen[k] {
			continue
		}
		seen[k] = true
		aop := domain.Op{Kind: domain.OpApprove, EntityType: op.EntityType, EntityID: op.EntityID, After: op.After, Before: op.Before}
		ds = append(ds, Evaluate(p, aop, snap, perms))
	}
	return Combine(ds)
}

// CanRead is used to permission-filter agent context.
func CanRead(p Principal, entityType, id string, snap *domain.Snapshot, perms PermissionSet) bool {
	t := domain.ResolveTarget(domain.Op{EntityType: entityType, EntityID: id}, snap)
	return Has(p, perms, Read, t.Stage, t, snap)
}
