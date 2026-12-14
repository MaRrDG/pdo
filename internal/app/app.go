// Package app is the single write path: EditDraft, CommitDraft,
// DecideChangeRequest, RunAgent, Validate, Export, Reset. No other package
// writes versions (see arch_test.go).
package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"pdo/internal/agents"
	"pdo/internal/domain"
	"pdo/internal/export"
	"pdo/internal/policy"
	"pdo/internal/realtime"
	"pdo/internal/seed"
	"pdo/internal/store"
)

var (
	ErrForbidden = errors.New("forbidden")
	ErrConflict  = errors.New("conflict")
	ErrInvalid   = errors.New("invalid")
	ErrNotFound  = errors.New("not found")
	ErrBlocked   = errors.New("blocked by export checks")
)

// App wires store, policy, agents and the event bus.
type App struct {
	mu         sync.Mutex
	st         *store.Memory
	perms      policy.PermissionSet
	agents     map[string]agents.Agent
	bus        *realtime.Bus
	now        func() time.Time
	lastExport *ExportResult
	lastReset  time.Time

	// Limits are the public-demo caps (see limits.go); set before use.
	Limits       Limits
	seedVersions int
	seedCRs      int
	writes       map[string][]time.Time // per-user write times (last minute)
	lastFlag     map[string]time.Time
}

func New(st *store.Memory, bus *realtime.Bus) *App {
	perms := policy.DefaultRoles()
	a := &App{st: st, perms: perms, agents: agents.Registry(perms), bus: bus, now: time.Now, Limits: DefaultLimits()}
	a.markSeed()
	return a
}

// ---------------------------------------------------------------- queries

func (a *App) Perms() policy.PermissionSet                   { return a.perms }
func (a *App) Project() domain.Project                       { return a.st.Project() }
func (a *App) Users() []domain.User                          { return a.st.Users() }
func (a *App) User(id string) (domain.User, bool)            { return a.st.User(id) }
func (a *App) Input() domain.InitialInput                    { return a.st.InitialInput() }
func (a *App) Head() *domain.Version                         { return a.st.Head() }
func (a *App) Versions() []*domain.Version                   { return a.st.Versions() }
func (a *App) VersionByNumber(n int) *domain.Version         { return a.st.VersionByNumber(n) }
func (a *App) ChangeRequests() []*domain.ChangeRequest       { return a.st.ChangeRequests() }
func (a *App) ChangeRequest(id string) *domain.ChangeRequest { return a.st.ChangeRequest(id) }
func (a *App) OpenDraft(userID string) *domain.Draft         { return a.st.OpenDraft(userID) }
func (a *App) Draft(id string) *domain.Draft                 { return a.st.Draft(id) }
func (a *App) AgentRuns() []*domain.AgentRun                 { return a.st.AgentRuns() }
func (a *App) Audit() []domain.AuditEvent                    { return a.st.Audit() }
func (a *App) Agent(name string) (agents.Agent, bool)        { ag, ok := a.agents[name]; return ag, ok }

func (a *App) UserName(id string) string {
	if u, ok := a.st.User(id); ok {
		return u.Name
	}
	return id
}

func (a *App) userNames() map[string]string {
	m := map[string]string{}
	for _, u := range a.st.Users() {
		m[u.ID] = u.Name
	}
	return m
}

// Principal is resolved server-side from the session user id.
func (a *App) Principal(userID string) (policy.Principal, bool) {
	if _, ok := a.st.User(userID); !ok {
		return policy.Principal{}, false
	}
	return policy.Principal{UserID: userID, ProjectID: a.st.Project().ID, Roles: a.st.Memberships(userID)}, true
}

// RoleName returns the display role(s) of a user.
func (a *App) RoleName(userID string) string {
	var names []string
	for _, m := range a.st.Memberships(userID) {
		n := a.perms[m.RoleID].Name
		if m.Scope != "project" {
			n += " (" + m.Scope + ")"
		}
		names = append(names, n)
	}
	return strings.Join(names, ", ")
}

// Decide evaluates one op for the principal against HEAD (UI badges).
func (a *App) Decide(p policy.Principal, op domain.Op) policy.Decision {
	return policy.Evaluate(p, op, a.st.Head().Snapshot, a.perms)
}

// DraftDecisions evaluates every op of a draft against current HEAD.
func (a *App) DraftDecisions(p policy.Principal, d *domain.Draft) []policy.Decision {
	head := a.st.Head().Snapshot
	out := make([]policy.Decision, len(d.Ops))
	for i, op := range d.Ops {
		out[i] = policy.Evaluate(p, op, head, a.perms)
	}
	return out
}

// CanDecideCR reports whether p may approve/reject the CR (UI affordance; the
// command re-checks).
func (a *App) CanDecideCR(p policy.Principal, cr *domain.ChangeRequest) policy.Decision {
	return policy.CanDecide(p, cr.RequestedBy, cr.ChangeSet.Ops, a.st.Head().Snapshot, a.perms)
}

func (a *App) audit(p policy.Principal, action, target, before, after, detail string) {
	a.st.AppendAudit(domain.AuditEvent{ID: a.st.NextID("aud_"), ProjectID: a.st.Project().ID, Actor: p.UserID, ViaAgent: p.ViaAgent,
		Action: action, Target: target, BeforeHash: before, AfterHash: after, Detail: detail, At: a.now()})
}

func (a *App) publish(kind string, actor string, refs ...string) {
	if a.bus == nil {
		return
	}
	a.bus.Publish(realtime.ProjectEvent{Kind: kind, Version: a.st.Head().Number, EntityRefs: refs, Actor: actor})
}

// --------------------------------------------------------------- commands

// validateOps checks that ops apply on base, that transitions are legal, and
// that status and locks change only through their dedicated op kinds:
// only OpTransition may change a status (a whole-entity update or an add
// carrying "status":"validated" is rejected), new entities/items start as
// proposed, and Lock entities are created/removed only by lock/unlock ops.
func validateOps(base *domain.Snapshot, ops []domain.Op) error {
	cur := base
	idx := base.StatusIndex()
	for _, op := range ops {
		if op.Kind == domain.OpApprove || op.Kind == domain.OpExport {
			return fmt.Errorf("%w: pseudo-op %s cannot be part of a draft", ErrInvalid, op.Kind)
		}
		if (op.EntityType == domain.TypeLock) != (op.Kind == domain.OpLock || op.Kind == domain.OpUnlock) {
			return fmt.Errorf("%w: locks change only via lock/unlock ops (got %s on %s)", ErrInvalid, op.Kind, op.EntityType)
		}
		if op.Kind == domain.OpTransition {
			if op.Path != "/status" && !strings.HasSuffix(op.Path, "/status") {
				return fmt.Errorf("%w: transition must target a status path", ErrInvalid)
			}
			var from, to domain.Status
			_ = jsonUnmarshal(op.Before, &from)
			_ = jsonUnmarshal(op.After, &to)
			if !domain.CanTransition(op.EntityType, from, to) {
				return fmt.Errorf("%w: transition %s → %s not allowed", ErrInvalid, from, to)
			}
		}
		next, err := domain.Apply(cur, domain.ChangeSet{Ops: []domain.Op{op}})
		if err != nil {
			return fmt.Errorf("%w: %v", ErrConflict, err)
		}
		nidx := next.StatusIndex()
		if op.Kind != domain.OpTransition && op.Kind != domain.OpLock {
			for k, s := range nidx {
				old, existed := idx[k]
				if existed && old != s {
					return fmt.Errorf("%w: status of %s may only change via a transition (%s → %s)", ErrInvalid, k, old, s)
				}
				if !existed && s != "" && s != domain.StatusProposed {
					return fmt.Errorf("%w: new %s must start as proposed, not %s", ErrInvalid, k, s)
				}
			}
		}
		if op.Kind == domain.OpTransition {
			for k, s := range nidx {
				if old, existed := idx[k]; !existed || old != s {
					if !strings.HasSuffix(k, op.EntityID+op.Path) {
						return fmt.Errorf("%w: transition changed an unexpected status (%s)", ErrInvalid, k)
					}
				}
			}
		}
		cur, idx = next, nidx
	}
	return nil
}

// EditDraft appends ops to the principal's draft (draftID "" = open or new
// draft on HEAD). Every op is evaluated immediately so the UI can show
// "needs approval" badges. Ops made by an agent carry OriginAgent.
func (a *App) EditDraft(p policy.Principal, draftID string, ops []domain.Op) (*domain.Draft, []policy.Decision, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.editDraft(p, draftID, ops, "", nil)
}

// decorate (optional) sets extra fields on the private draft copy before it is
// stored: stored records are never mutated after PutDraft (views read them
// without a.mu).
func (a *App) editDraft(p policy.Principal, draftID string, ops []domain.Op, source string, decorate func(*domain.Draft)) (*domain.Draft, []policy.Decision, error) {
	head := a.st.Head()
	var d *domain.Draft
	if draftID != "" {
		d = a.st.Draft(draftID)
		if d == nil {
			return nil, nil, ErrNotFound
		}
		if d.Owner != p.UserID {
			return nil, nil, fmt.Errorf("%w: drafts are per-user", ErrForbidden)
		}
		if d.Status != domain.DraftOpen {
			return nil, nil, fmt.Errorf("%w: draft is %s", ErrInvalid, d.Status)
		}
		cp := *d
		d = &cp
	} else {
		d = &domain.Draft{ID: a.st.NextID("drf_"), ProjectID: head.ProjectID, BaseVersionID: head.ID, Owner: p.UserID,
			Status: domain.DraftOpen, Source: source, CreatedAt: a.now()}
	}
	tagged := make([]domain.Op, len(ops))
	for i, op := range ops {
		if p.ViaAgent != "" {
			op.OriginAgent = p.ViaAgent
		}
		op.Derived = false // only platform code adds derived ops, at commit time
		tagged[i] = op
	}
	all := append(append([]domain.Op(nil), d.Ops...), tagged...)
	if err := validateOps(head.Snapshot, all); err != nil {
		return nil, nil, err
	}
	d.BaseVersionID = head.ID
	d.Ops = all
	if decorate != nil {
		decorate(d)
	}
	if draftID == "" { // one open draft per user: a new draft replaces the previous one
		if old := a.st.OpenDraft(p.UserID); old != nil {
			cp := *old
			cp.Status = domain.DraftDiscarded
			a.st.PutDraft(&cp)
		}
	}
	a.st.PutDraft(d)
	decs := make([]policy.Decision, len(all))
	for i, op := range all {
		decs[i] = policy.Evaluate(p, op, head.Snapshot, a.perms)
	}
	return d, decs, nil
}

// DiscardDraft marks the user's draft discarded.
func (a *App) DiscardDraft(p policy.Principal, draftID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	d := a.st.Draft(draftID)
	if d == nil {
		return ErrNotFound
	}
	if d.Owner != p.UserID {
		return fmt.Errorf("%w: drafts are per-user", ErrForbidden)
	}
	if d.Status != domain.DraftOpen {
		return fmt.Errorf("%w: draft is already %s", ErrInvalid, d.Status)
	}
	cp := *d
	cp.Status = domain.DraftDiscarded
	a.st.PutDraft(&cp)
	return nil
}

// CommitResult is what CommitDraft returns.
type CommitResult struct {
	Outcome   string // version | change_request | denied | needs_override (flag only; nothing written)
	Version   *domain.Version
	CR        *domain.ChangeRequest
	Decision  policy.Decision
	Decisions []policy.Decision
	Message   string
}

// CommitDraft re-evaluates every op against current HEAD (never trusting an
// earlier result): all ALLOW -> new Version; any REQUIRE_APPROVAL -> one
// ChangeRequest; any DENY -> refused, draft kept.
func (a *App) CommitDraft(p policy.Principal, draftID, reason string) (*CommitResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.commitDraft(p, draftID, reason)
}

func (a *App) commitDraft(p policy.Principal, draftID, reason string) (*CommitResult, error) {
	d := a.st.Draft(draftID)
	if d == nil {
		return nil, ErrNotFound
	}
	if d.Owner != p.UserID {
		return nil, fmt.Errorf("%w: drafts are per-user", ErrForbidden)
	}
	if d.Status != domain.DraftOpen {
		return nil, fmt.Errorf("%w: draft is already %s", ErrInvalid, d.Status)
	}
	if strings.TrimSpace(reason) == "" {
		return nil, fmt.Errorf("%w: a reason is required", ErrInvalid)
	}
	if len(d.Ops) == 0 {
		return nil, fmt.Errorf("%w: draft is empty", ErrInvalid)
	}
	head := a.st.Head()
	if err := validateOps(head.Snapshot, d.Ops); err != nil {
		if d.BaseVersionID != head.ID {
			return nil, fmt.Errorf("HEAD moved to v%d and the draft conflicts: %w", head.Number, err)
		}
		return nil, err
	}
	if d.BaseVersionID != head.ID { // rebase
		cp := *d
		cp.BaseVersionID = head.ID
		d = &cp
		a.st.PutDraft(d)
	}
	res := &CommitResult{}
	for _, op := range d.Ops {
		res.Decisions = append(res.Decisions, policy.Evaluate(p, op, head.Snapshot, a.perms))
	}
	res.Decision = policy.Combine(res.Decisions)
	viaAgent := ""
	for _, op := range d.Ops {
		if op.OriginAgent != "" {
			viaAgent = op.OriginAgent
			break
		}
	}
	switch res.Decision.Effect {
	case policy.Deny:
		res.Outcome = "denied"
		res.Message = "Commit refused: " + reasonsText(res.Decision.Reasons)
		a.audit(p, "commit.denied", d.ID, "", "", res.Message)
		return res, nil
	case policy.RequireApproval:
		// An identical pending CR (same requester, same ops) is returned, not duplicated.
		if dup := a.pendingDuplicate(p.UserID, d.Ops); dup != nil {
			dd := *d
			dd.Status = domain.DraftToCR
			a.st.PutDraft(&dd)
			res.Outcome = "change_request"
			res.CR = dup
			res.Message = fmt.Sprintf("Already pending as %s — no duplicate created", dup.ID)
			return res, nil
		}
		if err := a.checkWriteRate(p.UserID); err != nil {
			return nil, err
		}
		if n := a.pendingCount(p.UserID); n >= MaxPendingCRsPerUser {
			return nil, fmt.Errorf("%w: you already have %d pending change requests; withdraw some or wait for a decision", ErrInvalid, n)
		}
		cr, err := a.createCR(p, d, reason, res, viaAgent)
		if err != nil {
			return nil, err
		}
		a.noteWrite(p.UserID)
		res.Outcome = "change_request"
		res.CR = cr
		res.Message = fmt.Sprintf("Needs approval: %s — %s created", firstCode(res.Decision.Reasons), cr.ID)
		return res, nil
	}
	origin := "manual"
	if viaAgent != "" {
		origin = "agent_proposal"
	}
	if res.Decision.LockOverride && strings.TrimSpace(reason) == "" {
		return nil, fmt.Errorf("%w: a lock override needs a reason", ErrInvalid)
	}
	if err := a.checkWriteRate(p.UserID); err != nil {
		return nil, err
	}
	v, err := a.newVersion(p, head, d.Ops, reason, origin, "", viaAgent, res.Decision.LockOverride)
	if err != nil {
		return nil, err
	}
	a.noteWrite(p.UserID)
	cp := *d
	cp.Status = domain.DraftCommitted
	a.st.PutDraft(&cp)
	res.Outcome = "version"
	res.Version = v
	res.Message = fmt.Sprintf("Committed v%d", v.Number)
	if v.LockOverride {
		res.Message += " (lock override recorded)"
	}
	return res, nil
}

// MaxPendingCRsPerUser bounds how many proposed CRs one user may have open.
const MaxPendingCRsPerUser = 20

func (a *App) pendingCount(user string) int {
	n := 0
	for _, c := range a.st.ChangeRequests() {
		if c.RequestedBy == user && c.Status == domain.CRProposed {
			n++
		}
	}
	return n
}

func (a *App) pendingDuplicate(user string, ops []domain.Op) *domain.ChangeRequest {
	want := domain.MustJSON(ops)
	for _, c := range a.st.ChangeRequests() {
		if c.RequestedBy == user && c.Status == domain.CRProposed && domain.JSONEqual(domain.MustJSON(c.ChangeSet.Ops), want) {
			return c
		}
	}
	return nil
}

func firstCode(rs []policy.Reason) string {
	if len(rs) == 0 {
		return ""
	}
	return rs[0].Code
}

func reasonsText(rs []policy.Reason) string {
	var parts []string
	seen := map[string]bool{}
	for _, r := range rs {
		s := r.Code + " (" + r.Target + ")"
		if !seen[s] {
			seen[s] = true
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ", ")
}

func traceOf(s *domain.Snapshot, ops []domain.Op) domain.TraceLink {
	set := map[string]bool{}
	for _, op := range ops {
		raw, ok := s.Raw(op.EntityType, op.EntityID)
		if !ok {
			continue
		}
		var probe struct {
			Trace domain.TraceLink `json:"trace"`
		}
		_ = jsonUnmarshal(raw, &probe)
		for _, r := range probe.Trace.RequirementIDs {
			set[r] = true
		}
	}
	var ids []string
	for r := range set {
		ids = append(ids, r)
	}
	sort.Strings(ids)
	return domain.TraceLink{RequirementIDs: ids}
}

// newVersion is the only place a Version is created.
func (a *App) newVersion(p policy.Principal, head *domain.Version, ops []domain.Op, reason, origin, crID, viaAgent string, lockOverride bool) (*domain.Version, error) {
	if err := a.checkVersionCap(); err != nil {
		return nil, err
	}
	clean := make([]domain.Op, 0, len(ops))
	for _, op := range ops {
		if !op.Derived {
			clean = append(clean, op)
		}
	}
	rep, after, err := domain.Impact(head.Snapshot, domain.ChangeSet{BaseVersionID: head.ID, Ops: clean})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	derived := domain.StaleOps(after, rep)
	final := after
	if len(derived) > 0 {
		final, err = domain.Apply(after, domain.ChangeSet{Ops: derived})
		if err != nil {
			return nil, err
		}
	}
	if errs := domain.ValidateSchema(final); len(errs) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, strings.Join(errs, "; "))
	}
	all := append(clean, derived...)
	v := &domain.Version{ID: fmt.Sprintf("ver_%d", head.Number+1), ProjectID: head.ProjectID, Number: head.Number + 1, ParentID: head.ID,
		Snapshot: final, ChangeSet: domain.ChangeSet{BaseVersionID: head.ID, Ops: all}, Reason: reason, Origin: origin,
		ChangeRequestID: crID, Author: p.UserID, ViaAgent: viaAgent, LockOverride: lockOverride, Trace: traceOf(final, clean), CreatedAt: a.now()}
	a.st.AppendVersion(v)
	detail := reason
	if lockOverride {
		detail = "LOCK OVERRIDE: " + reason
	}
	a.audit(p, "version.commit", v.ID, head.Snapshot.Hash(), final.Hash(), detail)
	a.publish(realtime.KindVersion, p.UserID, v.ID)
	return v, nil
}

func (a *App) createCR(p policy.Principal, d *domain.Draft, reason string, res *CommitResult, viaAgent string) (*domain.ChangeRequest, error) {
	if err := a.checkCRCap(); err != nil {
		return nil, err
	}
	head := a.st.Head()
	cs := domain.ChangeSet{BaseVersionID: head.ID, Ops: d.Ops}
	rep, _, err := domain.Impact(head.Snapshot, cs)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrConflict, err)
	}
	cr := &domain.ChangeRequest{ID: a.st.NextID("CR-"), ProjectID: head.ProjectID, BaseVersionID: head.ID, BaseNumber: head.Number,
		ChangeSet: cs, Reason: reason, Impact: rep, RequestedBy: p.UserID, ViaAgent: viaAgent, Status: domain.CRProposed,
		DraftID: d.ID, Trace: traceOf(head.Snapshot, d.Ops), CreatedAt: a.now()}
	perms := map[string]bool{}
	var permList []string
	for _, dec := range res.Decisions {
		if dec.Effect != policy.RequireApproval {
			continue
		}
		for _, r := range dec.Reasons {
			cr.BlockedBy = append(cr.BlockedBy, domain.PolicyReason{Code: r.Code, Target: r.Target, Detail: r.Detail})
		}
		if s := dec.Approver.String(); s != "" && !perms[s] {
			perms[s] = true
			permList = append(permList, s)
		}
	}
	cr.RequiredPermission = strings.Join(permList, "; ")
	// Governance agent explains (optional; runs as the requester, read-only).
	var approvers []string
	for _, u := range a.st.Users() {
		pp, _ := a.Principal(u.ID)
		if u.ID != p.UserID && policy.CanDecide(pp, p.UserID, cs.Ops, head.Snapshot, a.perms).Effect == policy.Allow {
			approvers = append(approvers, u.Name)
		}
	}
	if prop, err := a.runAgentRaw(context.Background(), p, "governance", agents.Request{CR: cr, Approvers: approvers}); err == nil && prop.Approval != nil {
		cr.Notes = prop.Approval
	}
	a.st.PutChangeRequest(cr)
	dd := *d
	dd.Status = domain.DraftToCR
	a.st.PutDraft(&dd)
	a.audit(p, "change_request.create", cr.ID, "", "", reason)
	a.publish(realtime.KindCR, p.UserID, cr.ID)
	return cr, nil
}

// DecideChangeRequest approves or rejects a CR. Checks approve permission,
// not-own-CR, and that the base still applies (else -> conflicted).
// seenBase is the CR base version number the client rendered; a mismatch
// (stale page, CR from before a reset) is refused.
func (a *App) DecideChangeRequest(p policy.Principal, crID string, seenBase int, decision, comment string) (*domain.ChangeRequest, *domain.Version, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.st.ChangeRequest(crID)
	if c == nil {
		return nil, nil, ErrNotFound
	}
	if c.BaseNumber != seenBase {
		return nil, nil, fmt.Errorf("%w: %s is based on v%d, the page showed v%d; reload and review again", ErrConflict, c.ID, c.BaseNumber, seenBase)
	}
	cr := *c
	if decision != "approve" && decision != "reject" {
		return nil, nil, fmt.Errorf("%w: decision must be approve or reject", ErrInvalid)
	}
	if cr.Status != domain.CRProposed {
		return nil, nil, fmt.Errorf("%w: %s is %s", ErrInvalid, cr.ID, cr.Status)
	}
	if decision == "reject" && strings.TrimSpace(comment) == "" {
		return nil, nil, fmt.Errorf("%w: a comment is required to reject", ErrInvalid)
	}
	head := a.st.Head()
	dec := policy.CanDecide(p, cr.RequestedBy, cr.ChangeSet.Ops, head.Snapshot, a.perms)
	if dec.Effect != policy.Allow {
		a.audit(p, "change_request.decide.denied", cr.ID, "", "", reasonsText(dec.Reasons))
		return nil, nil, fmt.Errorf("%w: %s", ErrForbidden, reasonsText(dec.Reasons))
	}
	cr.Decisions = append(append([]domain.CRDecision(nil), cr.Decisions...), domain.CRDecision{By: p.UserID, Decision: decision, Comment: comment, At: a.now()})
	if decision == "reject" {
		cr.Status = domain.CRRejected
		a.st.PutChangeRequest(&cr)
		a.audit(p, "change_request.reject", cr.ID, "", "", comment)
		a.publish(realtime.KindCR, p.UserID, cr.ID)
		return &cr, nil, nil
	}
	if err := validateOps(head.Snapshot, cr.ChangeSet.Ops); err != nil {
		cr.Status = domain.CRConflicted
		a.st.PutChangeRequest(&cr)
		a.publish(realtime.KindCR, p.UserID, cr.ID)
		return &cr, nil, fmt.Errorf("%w: base v%d no longer applies to HEAD v%d", ErrConflict, cr.BaseNumber, head.Number)
	}
	reason := fmt.Sprintf("%s: %s", cr.ID, cr.Reason)
	v, err := a.newVersion(p, head, cr.ChangeSet.Ops, reason, "change_request", cr.ID, cr.ViaAgent, false)
	if err != nil {
		return nil, nil, err
	}
	cr.Status = domain.CRApproved
	cr.ResultVersionID = v.ID
	cr.ResultNumber = v.Number
	a.st.PutChangeRequest(&cr)
	a.audit(p, "change_request.approve", cr.ID, "", "", comment)
	a.publish(realtime.KindCR, p.UserID, cr.ID)
	return &cr, v, nil
}

// WithdrawChangeRequest: only the requester.
func (a *App) WithdrawChangeRequest(p policy.Principal, crID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	c := a.st.ChangeRequest(crID)
	if c == nil {
		return ErrNotFound
	}
	if c.RequestedBy != p.UserID {
		return fmt.Errorf("%w: only the requester can withdraw", ErrForbidden)
	}
	if !domain.CanTransitionCR(c.Status, domain.CRWithdrawn) {
		return fmt.Errorf("%w: %s is %s", ErrInvalid, c.ID, c.Status)
	}
	cr := *c
	cr.Status = domain.CRWithdrawn
	a.st.PutChangeRequest(&cr)
	a.audit(p, "change_request.withdraw", cr.ID, "", "", "")
	a.publish(realtime.KindCR, p.UserID, cr.ID)
	return nil
}

// ValidateOps builds the ops that validate (and auto-lock) an entity.
func (a *App) ValidateOps(entityType, entityID string) ([]domain.Op, error) {
	s := a.st.Head().Snapshot
	var ops []domain.Op
	tr := func(t, id string, from domain.Status) {
		if from != domain.StatusValidated {
			ops = append(ops, domain.Op{Kind: domain.OpTransition, EntityType: t, EntityID: id, Path: "/status", Before: domain.MustJSON(from), After: domain.MustJSON(domain.StatusValidated)})
		}
	}
	lock := func(targetType, targetID, stage, reason string) {
		id := "lock_" + targetID
		if targetType == domain.TypeBranch {
			id += "_plan"
		}
		if _, ok := s.Locks[id]; ok {
			return
		}
		l := domain.Lock{ID: id, TargetType: targetType, TargetID: targetID, Stage: stage, Reason: reason, At: a.now()}
		ops = append(ops, domain.Op{Kind: domain.OpLock, EntityType: domain.TypeLock, EntityID: id, After: domain.MustJSON(l)})
	}
	switch entityType {
	case domain.TypeBranch:
		b, ok := s.Branches[entityID]
		if !ok {
			return nil, ErrNotFound
		}
		for _, br := range s.SortedBranches() {
			if s.IsBranchWithin(br.ID, b.ID) {
				tr(domain.TypeBranch, br.ID, br.Status)
				for _, pid := range s.IDs(domain.TypePhase) {
					if ph := s.Phases[pid]; ph.BranchID == br.ID {
						tr(domain.TypePhase, pid, ph.Status)
					}
				}
			}
		}
		lock(domain.TypeBranch, b.ID, "plan", b.Name+" plan signed off")
	case domain.TypeIntent:
		it, ok := s.Intents[entityID]
		if !ok {
			return nil, ErrNotFound
		}
		tr(entityType, entityID, it.Status)
		lock(entityType, entityID, "intents", "validated")
	case domain.TypeFlow:
		f, ok := s.Flows[entityID]
		if !ok {
			return nil, ErrNotFound
		}
		if errs := domain.ValidateFlow(f, s); len(errs) > 0 {
			return nil, fmt.Errorf("%w: flow does not validate: %v", ErrInvalid, errs[0])
		}
		tr(entityType, entityID, f.Status)
		lock(entityType, entityID, "bpmn", "validated")
	case domain.TypeWireframe:
		w, ok := s.Wireframes[entityID]
		if !ok {
			return nil, ErrNotFound
		}
		for _, sc := range w.Screens {
			if sc.Status == domain.StatusStale {
				return nil, fmt.Errorf("%w: screen %q is stale; regenerate it first", ErrInvalid, sc.Name)
			}
		}
		if errs := domain.ValidateWireframe(w, s); len(errs) > 0 {
			return nil, fmt.Errorf("%w: wireframe does not validate: %v", ErrInvalid, errs[0])
		}
		tr(entityType, entityID, w.Status)
		lock(entityType, entityID, "wireframe", "validated")
	default:
		return nil, fmt.Errorf("%w: cannot validate %s", ErrInvalid, entityType)
	}
	if len(ops) == 0 {
		return nil, fmt.Errorf("%w: already validated", ErrInvalid)
	}
	return ops, nil
}

// Validate moves an entity to validated (auto-lock) through the normal draft
// + commit path.
func (a *App) Validate(p policy.Principal, entityType, entityID, reason string) (*CommitResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ops, err := a.ValidateOps(entityType, entityID)
	if err != nil {
		return nil, err
	}
	head := a.st.Head()
	d := &domain.Draft{ID: a.st.NextID("drf_"), ProjectID: head.ProjectID, BaseVersionID: head.ID, Owner: p.UserID,
		Status: domain.DraftOpen, Source: "validate", Ops: ops, CreatedAt: a.now()}
	a.st.PutDraft(d)
	res, err := a.commitDraft(p, d.ID, reason)
	if err != nil || res.Outcome != "version" {
		cp := *d
		cp.Status = domain.DraftDiscarded
		a.st.PutDraft(&cp)
	}
	return res, err
}

// MaxAmbiguityLen bounds a flagged ambiguity's text.
const MaxAmbiguityLen = 280

// FlagAmbiguityOp builds the op that records an open question on an entity
// (branch, intent, flow or wireframe). It is an ordinary add op on the
// entity, so policy evaluates it like any other edit of that entity.
func FlagAmbiguityOp(p policy.Principal, entityType, entityID, target, text string) (domain.Op, error) {
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > MaxAmbiguityLen {
		return domain.Op{}, fmt.Errorf("%w: describe the ambiguity in 1 to %d characters", ErrInvalid, MaxAmbiguityLen)
	}
	switch entityType {
	case domain.TypeBranch, domain.TypeIntent, domain.TypeFlow, domain.TypeWireframe:
	default:
		return domain.Op{}, fmt.Errorf("%w: cannot flag an ambiguity on %s", ErrInvalid, entityType)
	}
	op := domain.Op{Kind: domain.OpAdd, EntityType: entityType, EntityID: entityID, Path: "/ambiguities/-",
		After: domain.MustJSON(domain.Ambiguity{Text: text, Target: target, RaisedBy: p.UserID})}
	if p.ViaAgent != "" {
		op.OriginAgent = p.ViaAgent
	}
	return op, nil
}

// FlagAmbiguity records an open question on an entity through the normal
// draft + commit path (like Validate): every op is evaluated by policy for
// the principal, so ALLOW -> version, REQUIRE_APPROVAL -> change request,
// DENY -> refused. It uses a dedicated draft so the user's open agent draft
// is kept.
//
// An approver flagging a locked entity would be allowed only as a lock
// override, and an override needs the approver's own reason: without
// overrideReason nothing is written and the outcome is "needs_override"
// (the UI then asks for the reason explicitly). Flags are rate-limited per
// user (Limits.FlagEvery), capped per entity and deduplicated.
func (a *App) FlagAmbiguity(p policy.Principal, entityType, entityID, target, text, overrideReason string) (*CommitResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	if last, ok := a.lastFlag[p.UserID]; ok && a.Limits.FlagEvery > 0 && now.Sub(last) < a.Limits.FlagEvery {
		return nil, fmt.Errorf("%w: one flag every %ds", ErrRateLimited, int(a.Limits.FlagEvery.Seconds()))
	}
	head := a.st.Head()
	if _, ok := head.Snapshot.Raw(entityType, entityID); !ok {
		return nil, ErrNotFound
	}
	op, err := FlagAmbiguityOp(p, entityType, entityID, target, text)
	if err != nil {
		return nil, err
	}
	if err := a.checkAmbiguities(head.Snapshot, entityType, entityID, text); err != nil {
		return nil, err
	}
	key := head.Snapshot.EntityKey(entityType, entityID)
	reason := fmt.Sprintf("Flag ambiguity on %s %s", entityType, key)
	if dec := policy.Evaluate(p, op, head.Snapshot, a.perms); dec.Effect == policy.Allow && dec.LockOverride {
		why := strings.TrimSpace(overrideReason)
		if why == "" {
			return &CommitResult{Decision: dec, Decisions: []policy.Decision{dec}, Outcome: "needs_override",
				Message: fmt.Sprintf("%s %s is locked: flagging it is a lock override and needs your reason", entityType, key)}, nil
		}
		if len([]rune(why)) > MaxAmbiguityLen {
			return nil, fmt.Errorf("%w: keep the override reason under %d characters", ErrInvalid, MaxAmbiguityLen)
		}
		reason += ": " + why
	}
	a.lastFlag[p.UserID] = now
	d := &domain.Draft{ID: a.st.NextID("drf_"), ProjectID: head.ProjectID, BaseVersionID: head.ID, Owner: p.UserID,
		Status: domain.DraftOpen, Source: "flag-ambiguity", Ops: []domain.Op{op}, CreatedAt: a.now()}
	a.st.PutDraft(d)
	res, err := a.commitDraft(p, d.ID, reason)
	if err != nil || res.Outcome == "denied" {
		cp := *d
		cp.Status = domain.DraftDiscarded
		a.st.PutDraft(&cp)
	}
	return res, err
}

// AgentOutcome is what RunAgent returns.
type AgentOutcome struct {
	Run       *domain.AgentRun
	Proposal  agents.Proposal
	Draft     *domain.Draft
	Decisions []policy.Decision
	Denied    bool
	Message   string
}

// runAgentRaw runs an agent as the requesting user's principal with ViaAgent
// set, records the AgentRun, and returns the proposal. No writes besides the record.
func (a *App) runAgentRaw(ctx context.Context, p policy.Principal, name string, req agents.Request) (agents.Proposal, error) {
	out, run, err := a.runAgent(ctx, p, name, req)
	if run != nil {
		a.st.AppendAgentRun(run)
	}
	return out, err
}

func (a *App) runAgent(ctx context.Context, p policy.Principal, name string, req agents.Request) (agents.Proposal, *domain.AgentRun, error) {
	ag, ok := a.agents[name]
	if !ok {
		return agents.Proposal{}, nil, fmt.Errorf("%w: unknown agent %q", ErrNotFound, name)
	}
	ap := p
	ap.ViaAgent = name
	ap.AgentRunID = a.st.NextID("run_")
	req.UserName = a.UserName(p.UserID)
	in := a.st.InitialInput()
	req.Baseline = &in
	run := &domain.AgentRun{ID: ap.AgentRunID, Agent: name, OnBehalfOf: p.UserID, Instruction: req.Instruction, Model: agents.Model, StartedAt: a.now()}
	head := a.st.Head()
	c, err := ag.BuildContext(ap, head.Snapshot, req)
	if err != nil {
		return agents.Proposal{}, nil, err
	}
	run.InputRefs = c.InputRefs
	run.ContextHash = c.ContextHash
	prop, err := ag.Run(ctx, ap, c)
	if err != nil {
		run.ValidationErrors = []string{err.Error()}
	}
	for i := range prop.Ops {
		prop.Ops[i].OriginAgent = name
	}
	run.Output = domain.MustJSON(prop)
	run.FinishedAt = a.now()
	run.PolicyDecision = "NONE"
	if len(prop.Ops) > 0 {
		var ds []policy.Decision
		for _, op := range prop.Ops {
			ds = append(ds, policy.Evaluate(ap, op, head.Snapshot, a.perms))
		}
		run.PolicyDecision = string(policy.Combine(ds).Effect)
	}
	return prop, run, err // caller records the run (AppendAgentRun) once it is final
}

// RunAgent runs a stage agent as the requesting user. The proposal goes
// through EditDraft (a fresh per-user draft); if the user may not even
// propose, no draft is created and the outcome is "no permission to propose".
func (a *App) RunAgent(ctx context.Context, p policy.Principal, name string, req agents.Request) (*AgentOutcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if p.ViaAgent != "" {
		return nil, fmt.Errorf("%w: agents cannot invoke agents", ErrForbidden)
	}
	// Pre-check: a proposing agent needs the user to hold edit or propose on
	// the agent's stage (for the requested branch). Agents never widen rights.
	if ag, ok := a.agents[name]; ok {
		if stage := ag.Contract().Stage; stage == "plan" || stage == "intents" || stage == "bpmn" || stage == "wireframe" {
			head := a.st.Head().Snapshot
			t := domain.Target{Stage: stage, BranchID: req.BranchID, ProjectLevel: req.BranchID == ""}
			if !policy.Has(p, a.perms, policy.Propose, stage, t, head) {
				run := &domain.AgentRun{ID: a.st.NextID("run_"), Agent: name, OnBehalfOf: p.UserID, Instruction: req.Instruction, Model: agents.Model,
					PolicyDecision: "DENY", StartedAt: a.now(), FinishedAt: a.now(), ValidationErrors: []string{"NO_PERMISSION: no edit/propose on " + stage}}
				a.st.AppendAgentRun(run)
				a.audit(p, "agent.run.denied", name, "", "", run.ID)
				return &AgentOutcome{Run: run, Denied: true, Proposal: agents.Proposal{Lines: []string{
					fmt.Sprintf("Agent %s would run as %s (%s).", name, a.UserName(p.UserID), a.RoleName(p.UserID)),
					fmt.Sprintf("Policy check: %s has no edit or propose permission on stage %q.", a.UserName(p.UserID), stage),
					"Stopped before generating a proposal: agents inherit the user's permissions and cannot widen them."}},
					Message: fmt.Sprintf("%s has no permission to propose on %s (NO_PERMISSION). No draft, no change request, no version.", a.UserName(p.UserID), stage)}, nil
			}
		}
	}
	prop, run, err := a.runAgent(ctx, p, name, req)
	if run != nil {
		// Fill in run.DraftID first, then store: the stored record is never mutated.
		defer func() { a.st.AppendAgentRun(run) }()
	}
	if err != nil {
		return nil, err
	}
	out := &AgentOutcome{Run: run, Proposal: prop}
	a.audit(p, "agent.run", name, "", "", run.ID)
	if len(prop.Ops) == 0 {
		out.Message = "The agent proposed no changes."
		return out, nil
	}
	ap := p
	ap.ViaAgent = name
	ap.AgentRunID = run.ID
	head := a.st.Head()
	for _, op := range prop.Ops {
		out.Decisions = append(out.Decisions, policy.Evaluate(ap, op, head.Snapshot, a.perms))
	}
	comb := policy.Combine(out.Decisions)
	if comb.Effect == policy.Deny {
		out.Denied = true
		out.Message = fmt.Sprintf("%s has no permission to propose this change (%s). Agents inherit the user's permissions: no draft, no change request, no version.",
			a.UserName(p.UserID), reasonsText(comb.Reasons))
		return out, nil
	}
	// A new proposal replaces the user's previous open draft (see editDraft).
	d, decs, err := a.editDraft(ap, "", prop.Ops, name, func(d *domain.Draft) {
		d.AgentRunID = run.ID
		d.Rationale = prop.Rationale
		d.Ambiguities = append(append([]string(nil), prop.Ambiguities...), prop.Questions...)
	})
	if err != nil {
		return nil, err
	}
	run.DraftID = d.ID
	out.Draft = d
	out.Decisions = decs
	return out, nil
}

// ExportResult is the outcome of a successful export.
type ExportResult struct {
	Package  export.DraftPackage
	Artifact export.Artifact
	Review   *agents.ExportReview
	By       string
	At       time.Time
}

// ExportInput assembles the read-only export input for HEAD.
func (a *App) ExportInput() export.Input {
	head := a.st.Head()
	return export.Input{Project: a.st.Project(), Baseline: a.st.InitialInput(), Version: head, HeadID: head.ID,
		Versions: a.st.Versions(), CRs: a.st.ChangeRequests(), Users: a.userNames()}
}

// PreviewExport builds the package and checks without exporting.
func (a *App) PreviewExport() export.DraftPackage { return export.BuildPackage(a.ExportInput()) }

// Export needs the export permission and refuses while blocking checks fail.
func (a *App) Export(ctx context.Context, p policy.Principal, adapter export.Adapter) (*ExportResult, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	op := domain.Op{Kind: domain.OpExport, EntityType: domain.TypeProject, EntityID: a.st.Project().ID}
	if d := policy.Evaluate(p, op, a.st.Head().Snapshot, a.perms); d.Effect != policy.Allow {
		return nil, fmt.Errorf("%w: %s", ErrForbidden, reasonsText(d.Reasons))
	}
	in := a.ExportInput()
	pkg := export.BuildPackage(in)
	if !pkg.Checks.Passed {
		var fails []string
		for _, r := range pkg.Checks.Results {
			if r.Status == "fail" {
				fails = append(fails, r.Code)
			}
		}
		return nil, fmt.Errorf("%w: %s", ErrBlocked, strings.Join(fails, ", "))
	}
	art, err := adapter.Export(ctx, pkg)
	if err != nil {
		return nil, err
	}
	res := &ExportResult{Package: pkg, Artifact: art, By: p.UserID, At: a.now()}
	if prop, err := a.runAgentRaw(ctx, p, "export", agents.Request{Checks: pkg.Checks.Results, Versions: in.Versions}); err == nil {
		res.Review = prop.Review
	}
	a.lastExport = res
	a.audit(p, "export", fmt.Sprintf("v%d via %s", in.Version.Number, adapter.Name()), "", art.Hash, adapter.ContractVersion())
	a.publish(realtime.KindExport, p.UserID, in.Version.ID)
	return res, nil
}

// LastExport returns the last successful export if it is still for HEAD.
func (a *App) LastExport() *ExportResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.lastExport == nil || a.lastExport.Package.Version.ID != a.st.Head().ID {
		return nil
	}
	return a.lastExport
}

// Reset restores this project's seed state (any signed-in user) and
// broadcasts on this project's bus. ResetInterval rate-limits Reset per
// project (any user may reset the demo).
const ResetInterval = 10 * time.Second

// ErrRateLimited is returned when an action is attempted too often.
var ErrRateLimited = errors.New("rate limited")

func (a *App) Reset(p policy.Principal) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if now := a.now(); !a.lastReset.IsZero() && now.Sub(a.lastReset) < ResetInterval {
		wait := ResetInterval - now.Sub(a.lastReset)
		return fmt.Errorf("%w: the demo was just reset; try again in %ds", ErrRateLimited, int(wait.Seconds())+1)
	}
	// Only this project's seed: every project has its own App and store.
	e, ok := seed.ForSlug(a.st.Project().Slug)
	if !ok {
		return fmt.Errorf("%w: no seed for project %q", ErrNotFound, a.st.Project().Slug)
	}
	a.lastReset = a.now()
	a.st.Load(e.Build())
	a.markSeed()
	a.lastExport = nil
	a.audit(p, "demo.reset", "project", "", "", "")
	a.publish(realtime.KindReset, p.UserID)
	return nil
}
