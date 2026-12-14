package store

import (
	"fmt"
	"testing"

	"pdo/internal/domain"
	"pdo/internal/seed"
)

// Review fix 4b/4d: logs are rings; closed drafts and decided CRs are pruned
// oldest-first while open drafts and pending CRs are kept.
func TestCaps(t *testing.T) {
	m := NewMemory(seed.Build())
	for i := 0; i < MaxLog+100; i++ {
		m.AppendAudit(domain.AuditEvent{ID: fmt.Sprint(i)})
		m.AppendAgentRun(&domain.AgentRun{ID: fmt.Sprint(i)})
	}
	if a, r := m.Audit(), m.AgentRuns(); len(a) != MaxLog || len(r) != MaxLog || a[0].ID != "100" || r[MaxLog-1].ID != fmt.Sprint(MaxLog+99) {
		t.Fatalf("ring caps wrong: audit %d runs %d", len(a), len(r))
	}
	m.PutDraft(&domain.Draft{ID: "open", Owner: "u", Status: domain.DraftOpen})
	m.PutChangeRequest(&domain.ChangeRequest{ID: "pending", Status: domain.CRProposed})
	for i := 0; i < MaxClosedDrafts+50; i++ {
		m.PutDraft(&domain.Draft{ID: fmt.Sprint("d", i), Status: domain.DraftDiscarded})
	}
	for i := 0; i < MaxDecidedCRs+50; i++ {
		m.PutChangeRequest(&domain.ChangeRequest{ID: fmt.Sprint("c", i), Status: domain.CRApproved})
	}
	if m.Draft("open") == nil || m.Draft("d0") != nil || len(m.drafts) != MaxClosedDrafts+1 {
		t.Fatalf("draft pruning wrong: %d", len(m.drafts))
	}
	if m.ChangeRequest("pending") == nil || m.ChangeRequest("c0") != nil || len(m.crs) != MaxDecidedCRs+1 {
		t.Fatalf("CR pruning wrong: %d", len(m.crs))
	}
}

// Review fix 7: Load (reset) keeps ID sequences monotonic.
func TestLoadKeepsSequences(t *testing.T) {
	m := NewMemory(seed.Build())
	a := m.NextID("CR-")
	m.Load(seed.Build())
	if b := m.NextID("CR-"); b == a {
		t.Fatalf("sequence reset: %s then %s", a, b)
	}
}
