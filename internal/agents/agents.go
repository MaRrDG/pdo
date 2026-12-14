// Package agents defines the stage-agent contract and the five scripted POC
// agents. Agents never write: they return proposals. This package does not
// import internal/store or internal/app (enforced by an architecture test).
package agents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"

	"pdo/internal/domain"
	"pdo/internal/export"
	"pdo/internal/policy"
)

// Model is what a real deployment would call; the POC uses scripted outputs.
const Model = "scripted (stand-in for claude-opus-5-5)"

// Contract is rendered in the UI ("about this agent").
type Contract struct {
	Name        string
	Title       string
	Role        string
	Stage       string // stage its proposals are committed under
	Must        []string
	MustNot     []string
	Permissions string
}

// Request is what the app passes in (server-side data only, never client principals).
type Request struct {
	Instruction string
	BranchID    string
	UserName    string
	Baseline    *domain.InitialInput
	CR          *domain.ChangeRequest
	Approvers   []string
	Checks      []export.CheckResult
	Versions    []*domain.Version
}

// Context is the permission-filtered input an agent sees.
type Context struct {
	Snapshot    *domain.Snapshot // only what the user may read
	Req         Request
	InputRefs   []string
	ContextHash string
}

// ExportReview is the Export agent's output.
type ExportReview struct {
	Blocking         []string `json:"blocking"`
	Warnings         []string `json:"warnings"`
	SemanticFindings []string `json:"semantic_findings"`
	ReleaseNotes     []string `json:"release_notes"`
}

// Proposal is the typed output of every agent.
type Proposal struct {
	Ops         []domain.Op           `json:"ops"`
	Rationale   string                `json:"rationale"`
	Ambiguities []string              `json:"ambiguities,omitempty"`
	Questions   []string              `json:"questions,omitempty"`
	Lines       []string              `json:"lines"` // streamed to the UI
	Approval    *domain.ApprovalNotes `json:"approval,omitempty"`
	Review      *ExportReview         `json:"review,omitempty"`
}

// Agent is the contract every stage agent implements.
type Agent interface {
	Name() string
	Contract() Contract
	BuildContext(p policy.Principal, snap *domain.Snapshot, req Request) (Context, error)
	Run(ctx context.Context, p policy.Principal, c Context) (Proposal, error)
}

// base implements permission-filtered context building.
type base struct {
	perms policy.PermissionSet
}

// filter copies only the entities the principal may read (02-governance §6.3).
func (b base) filter(p policy.Principal, snap *domain.Snapshot, req Request) (Context, error) {
	out := domain.NewSnapshot()
	var refs []string
	for _, t := range domain.EntityTypes {
		for _, id := range snap.IDs(t) {
			if !policy.CanRead(p, t, id, snap, b.perms) {
				continue
			}
			raw, _ := snap.Raw(t, id)
			if err := out.SetRaw(t, id, raw); err != nil {
				return Context{}, err
			}
			refs = append(refs, t+":"+id)
		}
	}
	sort.Strings(refs)
	h := sha256.New()
	h.Write(out.CanonicalJSON())
	h.Write([]byte(req.Instruction))
	return Context{Snapshot: out, Req: req, InputRefs: refs, ContextHash: "sha256:" + hex.EncodeToString(h.Sum(nil))[:16]}, nil
}

// Registry returns the five scripted agents.
func Registry(perms policy.PermissionSet) map[string]Agent {
	b := base{perms: perms}
	list := []Agent{&Discovery{b}, &IntentsBPMN{b}, &Wireframe{b}, &Governance{b}, &Exporter{b}}
	m := map[string]Agent{}
	for _, a := range list {
		m[a.Name()] = a
	}
	return m
}

func q(v any) string { return domain.Short(domain.MustJSON(v)) }

func reqLabel(s *domain.Snapshot, ids []string) string {
	out := ""
	for _, id := range ids {
		if r, ok := s.Requirements[id]; ok {
			if out != "" {
				out += ", "
			}
			out += fmt.Sprintf("%s %q", r.Key, r.Text)
		}
	}
	return out
}
