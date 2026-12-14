package seed

import (
	"sync"

	"pdo/internal/domain"
	"pdo/internal/policy"
)

// Demo is the per-project demo script the UI pre-fills: agent prompts and
// commit reasons, the default Intents branch, palette labels and the lines
// the simulated teammate says. It is display data only.
type Demo struct {
	IntentsBranch string            // default branch on the Intents view and for the palette agents
	Prompts       map[string]string // agent name -> pre-filled instruction
	Reasons       map[string]string // agent name -> pre-filled commit reason
	Labels        map[string]string // agent name -> palette label
	SimLines      map[string][]string
}

// Entry is one seeded project.
type Entry struct {
	Slug  string
	Build func() *Data // fresh data (new pointers) on every call
	Demo  Demo
}

// Projects lists the seeded projects in display order: the built-in ones,
// then any added with Register.
func Projects() []Entry {
	regMu.RLock()
	defer regMu.RUnlock()
	return append([]Entry{{Slug: Slug, Build: Build, Demo: acmeDemo}}, registered...)
}

var (
	regMu      sync.RWMutex
	registered []Entry
)

// Register adds a project to the registry, after the built-in ones. It is a
// hook for tests that serve more than one project; the demo binary only
// serves the built-in seed. A slug that is already registered is a no-op.
func Register(e Entry) {
	if e.Slug == "" || e.Build == nil {
		panic("seed: Register needs a slug and a Build func")
	}
	regMu.Lock()
	defer regMu.Unlock()
	if e.Slug == Slug {
		return
	}
	for _, r := range registered {
		if r.Slug == e.Slug {
			return
		}
	}
	registered = append(registered, e)
}

// ForSlug returns the seed entry of a project.
func ForSlug(slug string) (Entry, bool) {
	for _, e := range Projects() {
		if e.Slug == slug {
			return e, true
		}
	}
	return Entry{}, false
}

// users are the four demo identities, members of every project.
func users() []domain.User {
	return []domain.User{
		{ID: Mario, Name: "Mario", Initials: "MA", Title: "Lead", Color: "#7c3aed"},
		{ID: Ana, Name: "Ana", Initials: "AN", Title: "Product Designer", Color: "#0891b2"},
		{ID: Radu, Name: "Radu", Initials: "RA", Title: "Business Analyst", Color: "#d97706"},
		{ID: Client, Name: "Client", Initials: "CL", Title: "Client Viewer", Color: "#64748b"},
	}
}

// memberships makes the four users project-scoped members of projectID.
func memberships(projectID string) []policy.Membership {
	return []policy.Membership{
		{UserID: Mario, ProjectID: projectID, RoleID: "lead", Scope: "project"},
		{UserID: Ana, ProjectID: projectID, RoleID: "designer", Scope: "project"},
		{UserID: Radu, ProjectID: projectID, RoleID: "analyst", Scope: "project"},
		{UserID: Client, ProjectID: projectID, RoleID: "viewer", Scope: "project"},
	}
}

var acmeDemo = Demo{
	IntentsBranch: "social.posts",
	Prompts:       map[string]string{"discovery-plan": "Propose a plan for event sign-ups (REQ-010).", "intents-bpmn": DemoPrompt, "wireframe": "Regenerate stale screens"},
	Reasons: map[string]string{"intents-bpmn": "Client wants longer posts + one photo (call 12 Dec)", "wireframe": "Regenerate stale screens after CR-0001",
		"discovery-plan": "Event sign-ups proposal (REQ-010)"},
	Labels: map[string]string{"discovery-plan": "Propose event sign-ups plan", "intents-bpmn": "Ask for longer posts and a photo", "wireframe": "Regenerate stale screens"},
	SimLines: map[string][]string{
		"brief":     {"REQ-004 says short posts, keep that in mind", "the hash is still verified, good"},
		"plan":      {"is Stories really phase 2?", "events is still an open question", "runs could share to the feed"},
		"intents":   {"checking the error path here", "POST_TOO_LONG goes to the end event", "moderation needs both outcomes"},
		"wireframe": {"compose needs the counter hint", "what happens when the author is muted?", "feed looks fine on mobile"},
		"approvals": {"reading the impact now", "this one touches a locked intent"},
		"export":    {"PKG008 still failing?", "scope is Social only"},
		"history":   {"v4 came from the CR", "nice, every op reproduces the snapshot"},
	},
}
