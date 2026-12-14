package domain

import (
	"encoding/json"
	"time"
)

// Version is an immutable snapshot of the whole project state.
type Version struct {
	ID              string    `json:"id"`
	ProjectID       string    `json:"project_id"`
	Number          int       `json:"number"`
	ParentID        string    `json:"parent_id,omitempty"`
	Snapshot        *Snapshot `json:"snapshot"`
	ChangeSet       ChangeSet `json:"changeset"`
	Reason          string    `json:"reason"`
	Origin          string    `json:"origin"` // manual | agent_proposal | change_request | baseline
	ChangeRequestID string    `json:"change_request_id,omitempty"`
	Author          string    `json:"author"` // always a human user id
	ViaAgent        string    `json:"via_agent,omitempty"`
	LockOverride    bool      `json:"lock_override,omitempty"`
	Trace           TraceLink `json:"trace"`
	CreatedAt       time.Time `json:"created_at"`
}

// Draft is the only mutable workspace. Drafts are per-user.
type Draft struct {
	ID            string    `json:"id"`
	ProjectID     string    `json:"project_id"`
	BaseVersionID string    `json:"base_version_id"`
	Owner         string    `json:"owner"`
	Ops           []Op      `json:"ops"`
	Status        string    `json:"status"` // open | committed | converted_to_cr | discarded
	Source        string    `json:"source,omitempty"`
	AgentRunID    string    `json:"agent_run_id,omitempty"`
	Rationale     string    `json:"rationale,omitempty"`
	Ambiguities   []string  `json:"ambiguities,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
}

const (
	DraftOpen      = "open"
	DraftCommitted = "committed"
	DraftToCR      = "converted_to_cr"
	DraftDiscarded = "discarded"
)

// PolicyReason is a machine-readable reason (mirrors policy.Reason; kept here
// so ChangeRequest stays a pure domain record).
type PolicyReason struct {
	Code   string `json:"code"`
	Target string `json:"target"`
	Detail string `json:"detail,omitempty"`
}

type CRDecision struct {
	By       string    `json:"by"`
	Decision string    `json:"decision"`
	Comment  string    `json:"comment,omitempty"`
	At       time.Time `json:"at"`
}

// ApprovalNotes is the Governance agent's explanation attached to a CR.
type ApprovalNotes struct {
	Summary            string   `json:"summary"`
	WhyBlocked         []string `json:"why_blocked,omitempty"`
	RiskNotes          []string `json:"risk_notes,omitempty"`
	SuggestedReviewers []string `json:"suggested_reviewers,omitempty"`
	TraceExplanation   string   `json:"trace_explanation,omitempty"`
}

type ChangeRequest struct {
	ID                 string         `json:"id"`
	ProjectID          string         `json:"project_id"`
	BaseVersionID      string         `json:"base_version_id"`
	BaseNumber         int            `json:"base_number"`
	ChangeSet          ChangeSet      `json:"changeset"`
	Reason             string         `json:"reason"`
	Impact             ImpactReport   `json:"impact"`
	BlockedBy          []PolicyReason `json:"blocked_by"`
	RequiredPermission string         `json:"required_permission"`
	RequestedBy        string         `json:"requested_by"`
	ViaAgent           string         `json:"via_agent,omitempty"`
	Status             string         `json:"status"`
	Decisions          []CRDecision   `json:"decisions,omitempty"`
	ResultVersionID    string         `json:"result_version_id,omitempty"`
	ResultNumber       int            `json:"result_number,omitempty"`
	DraftID            string         `json:"draft_id,omitempty"`
	Notes              *ApprovalNotes `json:"notes,omitempty"`
	Trace              TraceLink      `json:"trace"`
	CreatedAt          time.Time      `json:"created_at"`
}

const (
	CRDraft      = "draft"
	CRProposed   = "proposed"
	CRApproved   = "approved"
	CRRejected   = "rejected"
	CRWithdrawn  = "withdrawn"
	CRConflicted = "conflicted"
)

// AgentRun is an append-only record of an agent invocation.
type AgentRun struct {
	ID               string          `json:"id"`
	Agent            string          `json:"agent"`
	OnBehalfOf       string          `json:"on_behalf_of"`
	Instruction      string          `json:"instruction"`
	InputRefs        []string        `json:"input_refs,omitempty"`
	ContextHash      string          `json:"context_hash"`
	Output           json.RawMessage `json:"output,omitempty"`
	ValidationErrors []string        `json:"validation_errors,omitempty"`
	PolicyDecision   string          `json:"policy_decision"`
	DraftID          string          `json:"draft_id,omitempty"`
	ChangeRequestID  string          `json:"change_request_id,omitempty"`
	Model            string          `json:"model"`
	StartedAt        time.Time       `json:"started_at"`
	FinishedAt       time.Time       `json:"finished_at"`
}

// AuditEvent is the append-only log.
type AuditEvent struct {
	ID         string    `json:"id"`
	ProjectID  string    `json:"project_id"`
	Actor      string    `json:"actor"`
	ViaAgent   string    `json:"via_agent,omitempty"`
	Action     string    `json:"action"`
	Target     string    `json:"target"`
	BeforeHash string    `json:"before_hash,omitempty"`
	AfterHash  string    `json:"after_hash,omitempty"`
	Detail     string    `json:"detail,omitempty"`
	At         time.Time `json:"at"`
}
