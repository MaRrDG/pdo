// Package store holds repositories. The POC uses memory only. Only
// internal/app may call the write methods (enforced by an architecture test).
package store

import (
	"fmt"
	"sync"

	"pdo/internal/domain"
	"pdo/internal/policy"
	"pdo/internal/seed"
)

// Memory is an in-memory store. It is not safe for concurrent writers on its
// own: internal/app serialises every command with its own lock.
type Memory struct {
	mu          sync.RWMutex
	project     domain.Project
	users       []domain.User
	memberships []policy.Membership
	input       domain.InitialInput
	versions    []*domain.Version
	headID      string
	drafts      []*domain.Draft
	crs         []*domain.ChangeRequest
	runs        []*domain.AgentRun
	audit       []domain.AuditEvent
	seq         map[string]int
}

// NewMemory returns a store loaded with seed data.
func NewMemory(d *seed.Data) *Memory {
	m := &Memory{}
	m.Load(d)
	return m
}

// Load replaces the whole state (used by Reset demo).
func (m *Memory) Load(d *seed.Data) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.project = d.Project
	m.users = d.Users
	m.memberships = d.Memberships
	m.input = d.Input
	m.versions = d.Versions
	m.headID = d.Versions[len(d.Versions)-1].ID
	m.drafts = nil
	m.crs = nil
	m.runs = nil
	m.audit = nil
	// ID sequences survive a reset: CR/draft/run numbers stay monotonic, so a
	// stale approve from before a reset can never hit a different CR.
	if m.seq == nil {
		m.seq = map[string]int{}
	}
}

// NextID returns a sequential id with a prefix.
func (m *Memory) NextID(prefix string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq[prefix]++
	return fmt.Sprintf("%s%04d", prefix, m.seq[prefix])
}

// --- read methods ---

func (m *Memory) Project() domain.Project { m.mu.RLock(); defer m.mu.RUnlock(); return m.project }
func (m *Memory) Users() []domain.User {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]domain.User(nil), m.users...)
}

func (m *Memory) User(id string) (domain.User, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, u := range m.users {
		if u.ID == id {
			return u, true
		}
	}
	return domain.User{}, false
}

func (m *Memory) Memberships(userID string) []policy.Membership {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []policy.Membership
	for _, ms := range m.memberships {
		if ms.UserID == userID {
			out = append(out, ms)
		}
	}
	return out
}

// InitialInput: Create and Get only — there is no update path.
func (m *Memory) InitialInput() domain.InitialInput {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.input
}

func (m *Memory) Versions() []*domain.Version {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]*domain.Version(nil), m.versions...)
}

func (m *Memory) Head() *domain.Version {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, v := range m.versions {
		if v.ID == m.headID {
			return v
		}
	}
	return nil
}

func (m *Memory) Version(id string) *domain.Version {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, v := range m.versions {
		if v.ID == id {
			return v
		}
	}
	return nil
}

func (m *Memory) VersionByNumber(n int) *domain.Version {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, v := range m.versions {
		if v.Number == n {
			return v
		}
	}
	return nil
}

func (m *Memory) Draft(id string) *domain.Draft {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, d := range m.drafts {
		if d.ID == id {
			return d
		}
	}
	return nil
}

// OpenDraft returns the user's newest open draft (drafts are per-user).
func (m *Memory) OpenDraft(owner string) *domain.Draft {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for i := len(m.drafts) - 1; i >= 0; i-- {
		d := m.drafts[i]
		if d.Owner == owner && d.Status == domain.DraftOpen {
			return d
		}
	}
	return nil
}

func (m *Memory) ChangeRequests() []*domain.ChangeRequest {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]*domain.ChangeRequest(nil), m.crs...)
}

func (m *Memory) ChangeRequest(id string) *domain.ChangeRequest {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, c := range m.crs {
		if c.ID == id {
			return c
		}
	}
	return nil
}

func (m *Memory) AgentRuns() []*domain.AgentRun {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]*domain.AgentRun(nil), m.runs...)
}

func (m *Memory) Audit() []domain.AuditEvent {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]domain.AuditEvent(nil), m.audit...)
}

// --- write methods (internal/app only) ---

// Caps keep a public demo bounded: logs are rings of the last MaxLog entries;
// closed drafts and decided CRs beyond the caps are dropped oldest-first
// (open drafts and pending CRs are always kept).
const (
	MaxLog          = 500
	MaxClosedDrafts = 200
	MaxDecidedCRs   = 500
)

func tail[T any](s []T, n int) []T {
	if len(s) <= n {
		return s
	}
	return append([]T(nil), s[len(s)-n:]...)
}

// prune drops the oldest elements for which closed() is true until at most
// max of them remain.
func prune[T any](s []T, max int, closed func(T) bool) []T {
	n := 0
	for _, x := range s {
		if closed(x) {
			n++
		}
	}
	if n <= max {
		return s
	}
	drop := n - max
	out := make([]T, 0, len(s)-drop)
	for _, x := range s {
		if drop > 0 && closed(x) {
			drop--
			continue
		}
		out = append(out, x)
	}
	return out
}

// AppendVersion adds an immutable version and moves HEAD to it.
func (m *Memory) AppendVersion(v *domain.Version) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.versions = append(m.versions, v)
	m.headID = v.ID
}

func (m *Memory) PutDraft(d *domain.Draft) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, x := range m.drafts {
		if x.ID == d.ID {
			m.drafts[i] = d
			return
		}
	}
	m.drafts = append(m.drafts, d)
	m.drafts = prune(m.drafts, MaxClosedDrafts, func(x *domain.Draft) bool { return x.Status != domain.DraftOpen })
}

func (m *Memory) PutChangeRequest(c *domain.ChangeRequest) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, x := range m.crs {
		if x.ID == c.ID {
			m.crs[i] = c
			return
		}
	}
	m.crs = append(m.crs, c)
	m.crs = prune(m.crs, MaxDecidedCRs, func(x *domain.ChangeRequest) bool { return x.Status != domain.CRProposed })
}

func (m *Memory) AppendAgentRun(r *domain.AgentRun) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs = tail(append(m.runs, r), MaxLog)
}

func (m *Memory) AppendAudit(e domain.AuditEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.audit = tail(append(m.audit, e), MaxLog)
}
