package policy_test

import (
	"testing"

	"pdo/internal/domain"
	"pdo/internal/policy"
	"pdo/internal/seed"
)

func principal(user string, d *seed.Data) policy.Principal {
	p := policy.Principal{UserID: user, ProjectID: seed.ProjectID}
	for _, m := range d.Memberships {
		if m.UserID == user {
			p.Roles = append(p.Roles, m)
		}
	}
	return p
}

func TestEvaluateRules(t *testing.T) {
	d := seed.Build()
	v3 := d.Versions[3].Snapshot
	perms := policy.DefaultRoles()
	mario, ana, radu, client := principal(seed.Mario, d), principal(seed.Ana, d), principal(seed.Radu, d), principal(seed.Client, d)
	anaBranch := policy.Principal{UserID: "usr_x", ProjectID: seed.ProjectID, Roles: []policy.Membership{{UserID: "usr_x", ProjectID: seed.ProjectID, RoleID: "designer", Scope: "branch:br_runs"}}}
	nobody := policy.Principal{UserID: "usr_nobody", ProjectID: seed.ProjectID}

	maxLen := domain.Op{Kind: domain.OpUpdate, EntityType: domain.TypeIntent, EntityID: "int_post_create", Path: "/input/body/constraints/max_length", Before: domain.MustJSON(500), After: domain.MustJSON(1000)}
	agentMaxLen := maxLen
	agentMaxLen.OriginAgent = "intents-bpmn"
	wfHint := domain.Op{Kind: domain.OpUpdate, EntityType: domain.TypeWireframe, EntityID: "wf_posts", Path: "/screens/scr_compose/components/c_compose_body/hint", Before: domain.MustJSON("counter 0/500"), After: domain.MustJSON("counter 0/1000")}
	flowLabel := domain.Op{Kind: domain.OpUpdate, EntityType: domain.TypeFlow, EntityID: "fl_publish", Path: "/name", Before: domain.MustJSON("Publish post"), After: domain.MustJSON("Publish a post")}
	runsPhase := domain.Op{Kind: domain.OpUpdate, EntityType: domain.TypePhase, EntityID: "ph_runs_mvp", Path: "/goal", Before: domain.MustJSON("Log run, share run to feed"), After: domain.MustJSON("Log run")}
	socialPhase := domain.Op{Kind: domain.OpAssign, EntityType: domain.TypePhase, EntityID: "ph_story_p2", Path: "/intent_ids", After: domain.MustJSON("int_feed_list")}
	reqEdit := domain.Op{Kind: domain.OpUpdate, EntityType: domain.TypeRequirement, EntityID: "req_004", Path: "/text", Before: domain.MustJSON("Members share short text posts"), After: domain.MustJSON("x")}
	inputEdit := domain.Op{Kind: domain.OpUpdate, EntityType: domain.TypeInput, EntityID: "inp_v0", Path: "/brief"}
	validateWF := domain.Op{Kind: domain.OpTransition, EntityType: domain.TypeWireframe, EntityID: "wf_posts", Path: "/status", Before: domain.MustJSON("accepted"), After: domain.MustJSON("validated")}
	agentValidate := validateWF
	agentValidate.OriginAgent = "wireframe"
	lockWF := domain.Op{Kind: domain.OpLock, EntityType: domain.TypeLock, EntityID: "lock_wf_posts", After: domain.MustJSON(domain.Lock{ID: "lock_wf_posts", TargetType: "wireframe", TargetID: "wf_posts", Stage: "wireframe"})}
	approveIntent := domain.Op{Kind: domain.OpApprove, EntityType: domain.TypeIntent, EntityID: "int_post_create"}
	agentApprove := approveIntent
	agentApprove.OriginAgent = "governance"
	exportOp := domain.Op{Kind: domain.OpExport, EntityType: domain.TypeProject, EntityID: seed.ProjectID}

	cases := []struct {
		name   string
		p      policy.Principal
		op     domain.Op
		effect policy.Effect
		code   string
		lockOv bool
	}{
		// Rule 1: immutable
		{"1 input immutable even for lead", mario, inputEdit, policy.Deny, "IMMUTABLE", false},
		{"1 accepted requirement immutable", mario, reqEdit, policy.Deny, "IMMUTABLE", false},
		// Rule 2: agent provenance can never decide/validate/lock
		{"2 agent op validate by lead", mario, agentValidate, policy.Deny, "AGENT_FORBIDDEN", false},
		{"2 agent op approve", mario, agentApprove, policy.Deny, "AGENT_FORBIDDEN", false},
		{"2 via-agent principal validate", func() policy.Principal { p := mario; p.ViaAgent = "wireframe"; return p }(), validateWF, policy.Deny, "AGENT_FORBIDDEN", false},
		// Rule 3: no read
		{"3 no membership no access", nobody, maxLen, policy.Deny, "NO_ACCESS", false},
		{"3 branch-scoped member cannot read other branch", anaBranch, maxLen, policy.Deny, "NO_ACCESS", false},
		{"3 viewer has no export read", client, exportOp, policy.Deny, "NO_ACCESS", false},
		// Rule 4: special ops
		{"4 lead validates", mario, validateWF, policy.Allow, "", false},
		{"4 designer cannot validate", ana, validateWF, policy.Deny, "NO_VALIDATE_PERMISSION", false},
		{"4 lead locks", mario, lockWF, policy.Allow, "", false},
		{"4 designer cannot lock", ana, lockWF, policy.Deny, "NO_LOCK_PERMISSION", false},
		{"4 lead exports", mario, exportOp, policy.Allow, "", false},
		{"4 designer cannot export", ana, exportOp, policy.Deny, "NO_EXPORT_PERMISSION", false},
		{"4 lead approves", mario, approveIntent, policy.Allow, "", false},
		{"4 designer cannot approve", ana, approveIntent, policy.Deny, "NO_APPROVE_PERMISSION", false},
		// Rule 5: locks
		{"5 locked + approve => override", mario, maxLen, policy.Allow, "LOCK_OVERRIDE", true},
		{"5 locked + edit => approval", ana, maxLen, policy.RequireApproval, "LOCKED", false},
		{"5 agent op on locked => approval (not deny)", ana, agentMaxLen, policy.RequireApproval, "LOCKED", false},
		{"5 locked + read only => deny", client, maxLen, policy.Deny, "NO_PERMISSION", false},
		{"5 plan lock covers phases (assign)", radu, socialPhase, policy.RequireApproval, "LOCKED", false},
		{"5 plan lock does not cover wireframe", ana, wfHint, policy.Allow, "", false},
		// Rule 6: edit
		{"6 analyst edits unlocked plan", radu, runsPhase, policy.Allow, "", false},
		// Rule 7: propose
		{"7 designer proposes on plan", ana, runsPhase, policy.RequireApproval, "NO_EDIT_PERMISSION", false},
		{"7 analyst proposes on locked bpmn => LOCKED", radu, flowLabel, policy.RequireApproval, "LOCKED", false},
		// Rule 8: deny
		{"8 viewer cannot edit unlocked", client, wfHint, policy.Deny, "NO_PERMISSION", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := policy.Evaluate(c.p, c.op, v3, perms)
			if got.Effect != c.effect {
				t.Fatalf("effect = %s, want %s (%+v)", got.Effect, c.effect, got.Reasons)
			}
			if c.code != "" && (len(got.Reasons) == 0 || got.Reasons[0].Code != c.code) {
				t.Fatalf("reason = %+v, want %s", got.Reasons, c.code)
			}
			if got.LockOverride != c.lockOv {
				t.Fatalf("lock override = %v", got.LockOverride)
			}
		})
	}
}

func TestRule7ProposeOnUnlockedBpmn(t *testing.T) {
	d := seed.Build()
	v2 := d.Versions[2].Snapshot // flow not yet locked
	op := domain.Op{Kind: domain.OpUpdate, EntityType: domain.TypeFlow, EntityID: "fl_publish", Path: "/name", Before: domain.MustJSON("Publish post"), After: domain.MustJSON("x")}
	got := policy.Evaluate(principal(seed.Radu, d), op, v2, policy.DefaultRoles())
	if got.Effect != policy.RequireApproval || got.Reasons[0].Code != "NO_EDIT_PERMISSION" {
		t.Fatalf("got %+v", got)
	}
}

func TestCanDecide(t *testing.T) {
	d := seed.Build()
	v3 := d.Versions[3].Snapshot
	perms := policy.DefaultRoles()
	ops := []domain.Op{{Kind: domain.OpUpdate, EntityType: domain.TypeIntent, EntityID: "int_post_create", Path: "/name"}}
	mario := principal(seed.Mario, d)
	if got := policy.CanDecide(mario, seed.Ana, ops, v3, perms); got.Effect != policy.Allow {
		t.Fatalf("Mario should decide Ana's CR: %+v", got)
	}
	if got := policy.CanDecide(mario, seed.Mario, ops, v3, perms); got.Effect != policy.Deny || got.Reasons[0].Code != "OWN_CHANGE_REQUEST" {
		t.Fatalf("requester must not approve own CR: %+v", got)
	}
	if got := policy.CanDecide(principal(seed.Radu, d), seed.Ana, ops, v3, perms); got.Effect != policy.Deny {
		t.Fatalf("analyst has no approve: %+v", got)
	}
	viaAgent := mario
	viaAgent.ViaAgent = "governance"
	if got := policy.CanDecide(viaAgent, seed.Ana, ops, v3, perms); got.Effect != policy.Deny || got.Reasons[0].Code != "AGENT_FORBIDDEN" {
		t.Fatalf("agent must never decide: %+v", got)
	}
}

// Review fix 1: validate/lock are detected semantically, not by Path=="/status".
func TestSemanticValidateAndLockDetection(t *testing.T) {
	d := seed.Build()
	v3 := d.Versions[3].Snapshot
	perms := policy.DefaultRoles()
	ana, radu, mario := principal(seed.Ana, d), principal(seed.Radu, d), principal(seed.Mario, d)

	before, _ := v3.Raw(domain.TypeWireframe, "wf_posts")
	wf := *v3.Wireframes["wf_posts"]
	wf.Status = domain.StatusValidated
	whole := domain.Op{Kind: domain.OpUpdate, EntityType: domain.TypeWireframe, EntityID: "wf_posts", Path: "", Before: before, After: domain.MustJSON(wf)}
	agentWhole := whole
	agentWhole.OriginAgent = "wireframe"
	addValidated := domain.Op{Kind: domain.OpAdd, EntityType: domain.TypePhase, EntityID: "ph_x",
		After: domain.MustJSON(domain.Phase{ID: "ph_x", BranchID: "br_runs", Name: "x", Status: domain.StatusValidated})}
	addLock := domain.Op{Kind: domain.OpAdd, EntityType: domain.TypeLock, EntityID: "lock_x",
		After: domain.MustJSON(domain.Lock{ID: "lock_x", TargetType: "wireframe", TargetID: "wf_posts", Stage: "wireframe"})}

	cases := []struct {
		name string
		p    policy.Principal
		op   domain.Op
		code string
	}{
		{"ana + agent whole-entity validate", ana, agentWhole, "AGENT_FORBIDDEN"},
		{"radu whole-entity validate", radu, whole, "NO_VALIDATE_PERMISSION"},
		{"ana whole-entity validate (no agent)", ana, whole, "NO_VALIDATE_PERMISSION"},
		{"mario + agent whole-entity validate", mario, agentWhole, "AGENT_FORBIDDEN"},
		{"radu add phase as validated", radu, addValidated, "NO_VALIDATE_PERMISSION"},
		{"ana add lock entity via add", ana, addLock, "NO_LOCK_PERMISSION"},
	}
	for _, c := range cases {
		dec := policy.Evaluate(c.p, c.op, v3, perms)
		if dec.Effect != policy.Deny || len(dec.Reasons) == 0 || dec.Reasons[0].Code != c.code {
			t.Errorf("%s: got %s %+v, want DENY %s", c.name, dec.Effect, dec.Reasons, c.code)
		}
	}
	if !whole.IsValidateOp() || !addValidated.IsValidateOp() || !addLock.IsLockOp() {
		t.Fatal("semantic detection failed")
	}
}
