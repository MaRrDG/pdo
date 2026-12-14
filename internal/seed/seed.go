// Package seed builds the "Acme Runners" example (05-e2e-example) through v3.
package seed

import (
	"fmt"
	"strings"
	"time"

	"pdo/internal/domain"
	"pdo/internal/policy"
)

const (
	ProjectID = "prj_acme"
	Slug      = "acme"

	Mario  = "usr_mario"
	Ana    = "usr_ana"
	Radu   = "usr_radu"
	Client = "usr_client"
)

// Data is everything the store needs to start the demo.
type Data struct {
	Project     domain.Project
	Users       []domain.User
	Memberships []policy.Membership
	Input       domain.InitialInput
	Versions    []*domain.Version
}

// Brief is the frozen v0 text.
const Brief = `Brief (from client call, 2 Dec): "Acme Runners is a running club with ~3,000 members. We want an app where members can share their runs and short posts, see what others are doing in a feed, post 24h stories from races, and earn badges for streaks. Moderators must be able to hide inappropriate content. Later we may want event sign-ups. Budget allows an MVP in Q1."

Goals: increase weekly engagement; keep the community safe.`

func day(d int, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }

func j(v any) []byte { return domain.MustJSON(v) }

// Build returns fresh seed data (new pointers on every call).
func Build() *Data {
	d := &Data{
		Project: domain.Project{ID: ProjectID, Slug: Slug, OrgID: "org_studio", Name: "Acme Runners Community App",
			ClientName: "Acme Runners", Stage: "wireframe", CreatedAt: day(2, 9), CreatedBy: Mario},
		Users: []domain.User{
			{ID: Mario, Name: "Mario", Initials: "MA", Title: "Lead", Color: "#7c3aed"},
			{ID: Ana, Name: "Ana", Initials: "AN", Title: "Product Designer", Color: "#0891b2"},
			{ID: Radu, Name: "Radu", Initials: "RA", Title: "Business Analyst", Color: "#d97706"},
			{ID: Client, Name: "Client", Initials: "CL", Title: "Client Viewer", Color: "#64748b"},
		},
		Memberships: []policy.Membership{
			{UserID: Mario, ProjectID: ProjectID, RoleID: "lead", Scope: "project"},
			{UserID: Ana, ProjectID: ProjectID, RoleID: "designer", Scope: "project"},
			{UserID: Radu, ProjectID: ProjectID, RoleID: "analyst", Scope: "project"},
			{UserID: Client, ProjectID: ProjectID, RoleID: "viewer", Scope: "project"},
		},
	}
	d.Input = domain.InitialInput{ID: "inp_v0", ProjectID: ProjectID, Kind: "baseline", Brief: Brief,
		Goals: []string{"increase weekly engagement", "keep the community safe"}, GatheredAt: day(2, 10), GatheredBy: Mario}
	d.Input.ContentHash = d.Input.ComputeHash()

	s0 := domain.NewSnapshot()
	s1 := buildV1(&d.Input)
	s2 := buildV2(s1)
	s3 := buildV3(s2)

	mk := func(n int, parent *domain.Version, snap *domain.Snapshot, author, reason, origin string, at time.Time, reqs ...string) *domain.Version {
		v := &domain.Version{ID: fmt.Sprintf("ver_%d", n), ProjectID: ProjectID, Number: n, Snapshot: snap,
			Reason: reason, Origin: origin, Author: author, CreatedAt: at, Trace: domain.TraceLink{RequirementIDs: reqs}}
		var base *domain.Snapshot
		if parent != nil {
			v.ParentID = parent.ID
			base = parent.Snapshot
		}
		cs := domain.Diff(base, snap)
		if parent != nil {
			cs.BaseVersionID = parent.ID
		}
		v.ChangeSet = cs
		return v
	}
	v0 := mk(0, nil, s0, Mario, "Baseline: client brief and goals gathered (call 2 Dec)", "baseline", day(2, 10))
	v1 := mk(1, v0, s1, Mario, "Initial plan agreed in kickoff; requirements accepted", "agent_proposal", day(3, 16), "req_001", "req_002")
	v1.ViaAgent = "discovery-plan"
	v2 := mk(2, v1, s2, Ana, "Posts intents, actor roles, publish-post flow and wireframe", "agent_proposal", day(8, 15), "req_004", "req_008")
	v2.ViaAgent = "intents-bpmn"
	v3 := mk(3, v2, s3, Mario, "Validate Social plan, Posts intents and publish-post flow", "manual", day(10, 11), "req_004", "req_005", "req_008")
	d.Versions = []*domain.Version{v0, v1, v2, v3}
	return d
}

type reqDef struct{ id, key, kind, text, quote string }

var reqDefs = []reqDef{
	{"req_001", "REQ-001", "goal", "Increase weekly member engagement", "increase weekly engagement"},
	{"req_002", "REQ-002", "goal", "Keep the community safe", "keep the community safe"},
	{"req_003", "REQ-003", "functional", "Members share runs", "share their runs"},
	{"req_004", "REQ-004", "functional", "Members share short text posts", "short posts"},
	{"req_005", "REQ-005", "functional", "Members see others' activity in a feed", "see what others are doing in a feed"},
	{"req_006", "REQ-006", "functional", "Members post 24h stories", "post 24h stories from races"},
	{"req_007", "REQ-007", "functional", "Members earn badges for streaks", "earn badges for streaks"},
	{"req_008", "REQ-008", "functional", "Moderators can hide inappropriate content", "Moderators must be able to hide inappropriate content"},
	{"req_009", "REQ-009", "constraint", "MVP in Q1", "Budget allows an MVP in Q1"},
	{"req_010", "REQ-010", "open_question", "\"Later we may want event sign-ups\": not in scope yet", "Later we may want event sign-ups"},
}

func tr(reqs ...string) domain.TraceLink { return domain.TraceLink{RequirementIDs: reqs} }

func buildV1(in *domain.InitialInput) *domain.Snapshot {
	s := domain.NewSnapshot()
	for _, r := range reqDefs {
		i := strings.Index(in.Brief, r.quote)
		s.Requirements[r.id] = &domain.Requirement{ID: r.id, Key: r.key, InputID: in.ID, Text: r.text, Quote: r.quote,
			SourceSpan: [2]int{i, i + len(r.quote)}, Kind: r.kind, Confidence: 0.9, Status: domain.StatusAccepted, CreatedBy: "agent:discovery-plan"}
	}
	A := domain.StatusAccepted
	br := func(id, key, name, parent string, order int, desc string, t domain.TraceLink, amb ...domain.Ambiguity) {
		s.Branches[id] = &domain.Branch{ID: id, Key: key, Name: name, ParentID: parent, Order: order, Description: desc, Status: A, Trace: t, Ambiguities: amb}
	}
	br("br_social", "social", "Social", "", 1, "Community features: posts, feed, stories, gamification", tr("req_001", "req_002"))
	br("br_posts", "social.posts", "Posts", "br_social", 1, "Short posts, reactions, reporting and moderation", tr("req_004", "req_008"),
		domain.Ambiguity{Text: "\"short text posts\": what is the max length?", Assumption: "500 characters (assumption)"})
	br("br_feed", "social.feed", "Feed", "br_social", 2, "Chronological feed of member activity", tr("req_005"),
		domain.Ambiguity{Text: "\"ranked feed\" is not in the brief", Assumption: "removed by Radu; chronological only"})
	br("br_story", "social.story", "Story", "br_social", 3, "24h stories from races", tr("req_006"),
		domain.Ambiguity{Text: "Are stories visible to all members or to followers only?"})
	br("br_gamif", "social.gamification", "Gamification", "br_social", 4, "Streak badges", tr("req_007"))
	br("br_runs", "runs", "Runs", "", 2, "Log a run, share a run to the feed", tr("req_003"))
	br("br_events", "events", "Events", "", 3, "Not planned: open question REQ-010", tr("req_010"))

	ph := func(id, branch string, order int, name, goal string, cands []string, t domain.TraceLink) {
		s.Phases[id] = &domain.Phase{ID: id, BranchID: branch, Order: order, Name: name, Goal: goal, Candidates: cands, Status: A, Trace: t,
			ExitCriteria: []string{"intents validated", "flow validated", "wireframe validated"}}
	}
	ph("ph_posts_mvp", "br_posts", 1, "Phase 1 · MVP", "Members post, react, report; moderators moderate", []string{"create", "react", "report", "moderate"}, tr("req_004", "req_008", "req_009"))
	ph("ph_feed_mvp", "br_feed", 1, "Phase 1 · MVP", "Chronological feed", []string{"list feed"}, tr("req_005", "req_009"))
	ph("ph_story_p2", "br_story", 2, "Phase 2", "24h stories", []string{"post story", "view story"}, tr("req_006"))
	ph("ph_gamif_p2", "br_gamif", 2, "Phase 2", "Streak badges", []string{"award badge"}, tr("req_007"))
	ph("ph_runs_mvp", "br_runs", 1, "Phase 1 · MVP", "Log run, share run to feed", []string{"log run", "share run"}, tr("req_003", "req_009"))
	return s
}

func fs(name, typ string, req bool) domain.FieldSpec {
	return domain.FieldSpec{Name: name, Type: typ, Required: req}
}

func buildV2(prev *domain.Snapshot) *domain.Snapshot {
	s := prev.Clone()
	A := domain.StatusAccepted
	s.ActorRoles["ar_member"] = &domain.ActorRole{ID: "ar_member", Key: "member", Name: "Member", Description: "Club member", Trace: tr("req_003", "req_004")}
	s.ActorRoles["ar_moderator"] = &domain.ActorRole{ID: "ar_moderator", Key: "moderator", Name: "Moderator", Description: "Hides inappropriate content", Trace: tr("req_008")}

	body := fs("body", "text", true)
	body.Constraints = map[string]any{"max_length": 500}
	runID := fs("run_id", "ref", false)
	runID.RefEntity = "Run"
	postID := fs("post_id", "ref", true)
	postID.RefEntity = "Post"
	reaction := fs("reaction", "enum", true)
	reaction.EnumValues = []string{"like", "clap", "fire"}
	reason := fs("reason", "enum", true)
	reason.EnumValues = []string{"spam", "abuse", "other"}
	decision := fs("decision", "enum", true)
	decision.EnumValues = []string{"keep", "hide"}
	posts := fs("posts", "list<Post>", true)

	s.Intents["int_post_create"] = &domain.Intent{ID: "int_post_create", Key: "social.post.create", Name: "Create post", BranchID: "br_posts",
		Description:       "A member publishes a short text post, optionally attached to a run.",
		Input:             []domain.FieldSpec{body, runID},
		Output:            []domain.FieldSpec{fs("post_id", "ref", true), fs("status", "enum", true)},
		Errors:            []domain.ErrorSpec{{Code: "POST_TOO_LONG", When: "body exceeds max_length"}, {Code: "AUTHOR_MUTED", When: "author is muted"}},
		AllowedActorRoles: []string{"ar_member"}, Preconditions: []string{"author is not muted"},
		Effects: []domain.StateTransition{{Entity: "Post", From: "∅", To: "pending_review / published"}},
		Emits:   []string{"PostPublished"}, Status: A, Trace: tr("req_004")}
	s.Intents["int_post_react"] = &domain.Intent{ID: "int_post_react", Key: "social.post.react", Name: "React to post", BranchID: "br_posts",
		Input: []domain.FieldSpec{postID, reaction}, Output: []domain.FieldSpec{fs("reaction_count", "int", true)},
		Errors:            []domain.ErrorSpec{{Code: "POST_NOT_FOUND", When: "post does not exist or is hidden"}},
		AllowedActorRoles: []string{"ar_member"}, Emits: []string{"PostReacted"}, Status: A, Trace: tr("req_001", "req_004")}
	s.Intents["int_post_report"] = &domain.Intent{ID: "int_post_report", Key: "social.post.report", Name: "Report post", BranchID: "br_posts",
		Input: []domain.FieldSpec{postID, reason, fs("note", "text", false)}, Output: []domain.FieldSpec{fs("report_id", "ref", true)},
		Errors:            []domain.ErrorSpec{{Code: "ALREADY_REPORTED", When: "member already reported this post"}},
		AllowedActorRoles: []string{"ar_member"}, Effects: []domain.StateTransition{{Entity: "Post", From: "published", To: "flagged"}},
		Emits: []string{"PostReported"}, Status: A, Trace: tr("req_002", "req_008")}
	s.Intents["int_post_moderate"] = &domain.Intent{ID: "int_post_moderate", Key: "social.post.moderate", Name: "Moderate post", BranchID: "br_posts",
		Input: []domain.FieldSpec{postID, decision, fs("note", "text", false)}, Output: []domain.FieldSpec{fs("status", "enum", true)},
		Errors:            []domain.ErrorSpec{{Code: "POST_NOT_FOUND", When: "post does not exist"}},
		AllowedActorRoles: []string{"ar_moderator"}, Effects: []domain.StateTransition{{Entity: "Post", From: "flagged / pending_review", To: "published / hidden"}},
		Emits: []string{"PostModerated"}, Status: A, Trace: tr("req_008")}
	s.Intents["int_post_list_flagged"] = &domain.Intent{ID: "int_post_list_flagged", Key: "social.post.list_flagged", Name: "List flagged posts", BranchID: "br_posts",
		Input: []domain.FieldSpec{fs("cursor", "string", false)}, Output: []domain.FieldSpec{posts, fs("next_cursor", "string", false)},
		AllowedActorRoles: []string{"ar_moderator"}, Status: A, Trace: tr("req_008")}
	s.Intents["int_feed_list"] = &domain.Intent{ID: "int_feed_list", Key: "social.feed.list", Name: "List feed", BranchID: "br_feed",
		Input: []domain.FieldSpec{fs("cursor", "string", false)}, Output: []domain.FieldSpec{posts, fs("next_cursor", "string", false)},
		AllowedActorRoles: []string{"ar_member", "ar_moderator"}, Status: A, Trace: tr("req_005")}

	s.Flows["fl_publish"] = &domain.BpmnFlow{ID: "fl_publish", Key: "social.publish-post", Name: "Publish post", BranchID: "br_posts", Status: A,
		Trace: tr("req_004", "req_008"),
		Lanes: []domain.Lane{{ID: "ln_member", Name: "Member", ActorRoleID: "ar_member"}, {ID: "ln_moderator", Name: "Moderator", ActorRoleID: "ar_moderator"}},
		Nodes: []domain.Node{
			{ID: "n_start", Type: "startEvent", Label: "Start", LaneID: "ln_member"},
			{ID: "n_create", Type: "userTask", Label: "Create post", LaneID: "ln_member", IntentID: "int_post_create"},
			{ID: "n_too_long", Type: "boundaryError", Label: "POST_TOO_LONG", ErrorCode: "POST_TOO_LONG", AttachedTo: "n_create", LaneID: "ln_member"},
			{ID: "n_end_rejected", Type: "endEvent", Label: "Rejected", LaneID: "ln_member"},
			{ID: "n_check", Type: "exclusiveGateway", Label: "Flagged terms?", LaneID: "ln_member"},
			{ID: "n_end_published", Type: "endEvent", Label: "Published", LaneID: "ln_member"},
			{ID: "n_review", Type: "userTask", Label: "Review post", LaneID: "ln_moderator", IntentID: "int_post_moderate"},
			{ID: "n_decision", Type: "exclusiveGateway", Label: "Decision?", LaneID: "ln_moderator"},
			{ID: "n_end_kept", Type: "endEvent", Label: "Published", LaneID: "ln_moderator"},
			{ID: "n_end_hidden", Type: "endEvent", Label: "Hidden", LaneID: "ln_moderator"},
		},
		Edges: []domain.Edge{
			{ID: "e_1", From: "n_start", To: "n_create"},
			{ID: "e_2", From: "n_create", To: "n_check"},
			{ID: "e_3", From: "n_too_long", To: "n_end_rejected"},
			{ID: "e_4", From: "n_check", To: "n_end_published", Condition: "no", IsDefault: true},
			{ID: "e_5", From: "n_check", To: "n_review", Condition: "yes"},
			{ID: "e_6", From: "n_review", To: "n_decision"},
			{ID: "e_7", From: "n_decision", To: "n_end_kept", Condition: "keep"},
			{ID: "e_8", From: "n_decision", To: "n_end_hidden", Condition: "hide"},
		},
	}

	gone := map[string]string{"POST_NOT_FOUND": "inline: post no longer exists"}
	st := []string{"empty", "loading", "error"}
	s.Wireframes["wf_posts"] = &domain.Wireframe{ID: "wf_posts", Key: "social.posts.wireframe", Name: "Social · Posts", BranchID: "br_posts", Status: A,
		Trace: tr("req_004", "req_005", "req_008"),
		Screens: []domain.Screen{
			{ID: "scr_feed", Key: "feed", Name: "Feed", ActorRoleIDs: []string{"ar_member", "ar_moderator"}, Status: A, States: st,
				Components: []domain.Component{
					{ID: "c_feed_list", Kind: "list", Label: "Posts", Hint: "each: body · author · reactions", Bind: &domain.Binding{IntentID: "int_feed_list", Side: "output", Field: "posts"}},
					{ID: "c_feed_react", Kind: "action", Label: "React ▾", IntentID: "int_post_react", ActorRoleIDs: []string{"ar_member"}, OnError: gone},
					{ID: "c_feed_report", Kind: "action", Label: "Report", Hint: "opens modal", IntentID: "int_post_report", ActorRoleIDs: []string{"ar_member"},
						OnError: map[string]string{"ALREADY_REPORTED": "inline: you already reported this post"}},
					{ID: "c_feed_new", Kind: "nav", Label: "+ New post", Target: "scr_compose", ActorRoleIDs: []string{"ar_member"}},
				}},
			{ID: "scr_compose", Key: "compose", Name: "Compose post", ActorRoleIDs: []string{"ar_member"}, FlowNodeIDs: []string{"n_create", "n_too_long"}, Status: A, States: st,
				Components: []domain.Component{
					{ID: "c_compose_body", Kind: "field", Label: "body", Hint: "counter 0/500", Bind: &domain.Binding{IntentID: "int_post_create", Side: "input", Field: "body"}},
					{ID: "c_compose_run", Kind: "field", Label: "run", Hint: "optional: attach a run", Bind: &domain.Binding{IntentID: "int_post_create", Side: "input", Field: "run_id"}},
					{ID: "c_compose_publish", Kind: "action", Label: "Publish", IntentID: "int_post_create", OnSuccess: "scr_feed",
						OnError: map[string]string{"POST_TOO_LONG": "inline: shorten your post", "AUTHOR_MUTED": "banner: you are muted"}},
				}},
			{ID: "scr_modq", Key: "moderation-queue", Name: "Moderation queue", ActorRoleIDs: []string{"ar_moderator"}, FlowNodeIDs: []string{"n_review", "n_decision"}, Status: A, States: st,
				Components: []domain.Component{
					{ID: "c_modq_list", Kind: "list", Label: "Flagged / pending posts", Bind: &domain.Binding{IntentID: "int_post_list_flagged", Side: "output", Field: "posts"}},
					{ID: "c_modq_keep", Kind: "action", Label: "Keep", IntentID: "int_post_moderate", OnError: gone},
					{ID: "c_modq_hide", Kind: "action", Label: "Hide", IntentID: "int_post_moderate", OnError: gone},
				}},
		},
		Journeys: []domain.Journey{{ID: "j_publish", Name: "publish-post", FlowID: "fl_publish", Steps: []string{"scr_feed", "scr_compose", "scr_feed", "scr_modq"}}},
	}
	return s
}

func buildV3(prev *domain.Snapshot) *domain.Snapshot {
	s := prev.Clone()
	V := domain.StatusValidated
	s.Phases["ph_posts_mvp"].IntentIDs = []string{"int_post_create", "int_post_react", "int_post_report", "int_post_moderate", "int_post_list_flagged"}
	s.Phases["ph_feed_mvp"].IntentIDs = []string{"int_feed_list"}
	for _, id := range []string{"br_social", "br_posts", "br_feed", "br_story", "br_gamif"} {
		s.Branches[id].Status = V
	}
	for _, id := range []string{"ph_posts_mvp", "ph_feed_mvp", "ph_story_p2", "ph_gamif_p2"} {
		s.Phases[id].Status = V
	}
	at := day(10, 11)
	s.Locks["lock_br_social_plan"] = &domain.Lock{ID: "lock_br_social_plan", TargetType: domain.TypeBranch, TargetID: "br_social", Stage: "plan",
		Reason: "Social plan signed off", LockedBy: Mario, At: at}
	for _, id := range s.IDs(domain.TypeIntent) {
		s.Intents[id].Status = V
		s.Locks["lock_"+id] = &domain.Lock{ID: "lock_" + id, TargetType: domain.TypeIntent, TargetID: id, Stage: "intents",
			Reason: "validated in v3", LockedBy: Mario, At: at}
	}
	s.Flows["fl_publish"].Status = V
	s.Locks["lock_fl_publish"] = &domain.Lock{ID: "lock_fl_publish", TargetType: domain.TypeFlow, TargetID: "fl_publish", Stage: "bpmn",
		Reason: "validated in v3", LockedBy: Mario, At: at}
	return s
}

// DemoPrompt is the pre-filled agent request of the demo script.
const DemoPrompt = "Client called: posts should allow up to 1000 characters and one photo."
