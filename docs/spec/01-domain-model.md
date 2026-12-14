# 01 — Domain Model

## 1. Two kinds of "role" (read this first)

The platform deals with two unrelated role systems. Mixing them up is the most likely modelling bug.

| Concept | Name in code | Example | Used by |
|---|---|---|---|
| Studio team member's role **on the platform** | `Role` / `Membership` | Lead, Product Designer, Analyst, Client Viewer | Governance: who may edit/approve what |
| Actor role **inside the product being designed** | `ActorRole` | Member, Creator, Moderator, Guest | Intents (`allowed_actor_roles`), BPMN lanes, wireframe screens |

## 2. Entity overview

```
Organization 1─* Project
Project 1─1 InitialInput (v0, immutable) 1─* Requirement (REQ-xxx, immutable, extracted from v0)
Project 1─* Version (v0, v1, v2 … immutable snapshots, linked list via parent_id)
Project 1─1 HEAD → Version         Project 1─* Draft (mutable workspace on top of a base Version)
Version  ── snapshot contains ──▶ Branch*, Phase*, ActorRole*, Intent*, BpmnFlow*, FunctionalWireframe*, Lock*
Branch   1─* Branch (sub-branches)    Branch 1─* Phase    Phase *─* Intent (scope assignment)
Intent   *─* BpmnFlow (via task nodes)  Intent *─* Screen (via actions/field bindings)
Every artefact ──TraceLink──▶ Requirement* (and/or other artefacts it was derived from)
Project 1─* Membership (user, Role, scope)   Role 1─* RolePermission
Project 1─* ChangeRequest ──base──▶ Version ──result──▶ Version
Project 1─* AgentRun (who asked, which agent, input refs, output proposal, policy decision)
Project 1─* AuditEvent (append-only, everything)
```

### Identity rule
Every artefact has a **stable ID** (ULID, e.g. `int_01J…`) and a **human key** (e.g. `social.post.create`).
Its stable ID does not change from version to version, so diffs and trace links stay valid. A version
snapshot is a map `stableID → artefact content`.

## 3. Core entities

### Project
| Field | Type | Notes |
|---|---|---|
| id | ULID | |
| org_id | ULID | |
| name, client_name | string | |
| head_version_id | ULID | current validated line; moves only via `CommitVersion` |
| stage | enum | `intake → planning → intents → wireframe → export` (informational, cyclic allowed) |
| created_at / created_by | | |

### InitialInput (v0 baseline) — **immutable**
| Field | Type | Notes |
|---|---|---|
| id, project_id | ULID | 1:1 with project |
| brief | markdown | raw text as received |
| goals | []string | |
| attachments | []AssetRef | files, links, transcripts |
| gathered_at, gathered_by | | |
| content_hash | sha256 | computed at insert; checked on every read (tamper evidence) |

There is no update path at the storage layer. The repository type has only `Create` and `Get`. In
Postgres, a trigger rejects `UPDATE`/`DELETE`. If the client sends new material later, it becomes an
**Addendum**: a new `InitialInput` row with `kind=addendum` and its own requirements. v0 is never edited.

### Requirement — **immutable once accepted**
`id`, `key` (`REQ-001`), `input_id`, `text`, `source_span` (character offsets into the brief), `kind`
(`goal | functional | constraint | non_functional | open_question`), `status` (`proposed | accepted`),
`confidence`, `created_by`.
Requirements live in the **version snapshot**. v0 holds only the InitialInput, and requirements are
first added in v1. The Discovery agent proposes them (`add requirement`, status `proposed`). A human
accepts them with `transition requirement→accepted`, which needs `validate` on stage `input`. Once
accepted, a requirement's text and span are frozen: `Evaluate` returns `IMMUTABLE`.

### Version — **immutable**
| Field | Type | Notes |
|---|---|---|
| id | ULID | |
| project_id | ULID | |
| number | int | v0 = baseline (contains only the InitialInput), then 1, 2, 3… |
| parent_id | ULID? | null only for v0 |
| snapshot | JSONB | full state: branches, phases, actor roles, intents, flows, wireframes, locks |
| changeset | ChangeSet | diff vs parent (see §5) |
| reason | string | required, free text |
| origin | enum | `manual | agent_proposal | change_request` |
| change_request_id | ULID? | when origin = change_request |
| author | Principal | the human accountable (agents never author; see 02-governance §6) |
| trace | TraceLink | requirements this version addresses |
| created_at | | |

### Draft — the only mutable thing
`id`, `project_id`, `base_version_id`, `owner` (user), `ops` (ChangeSet being built), `status`
(`open | committed | converted_to_cr | discarded`). Edits from the UI and accepted agent proposals
collect here. **Drafts are per user.** There are no shared drafts: each collaborator works in their
own draft and sees the others' work as versions and presence. **Committing** a draft runs the policy engine over every op (02-governance §4):
* all ops `ALLOW`, giving a new `Version` with `parent = HEAD`. If HEAD moved, the draft is rebased first, and conflicts block the commit.
* any op `REQUIRE_APPROVAL`: the whole draft becomes one `ChangeRequest`. It is never split silently.
* any op `DENY`: the commit is refused with a reason. The draft remains so it can be fixed.

### Branch
`id`, `key` (`social`), `name`, `parent_branch_id?` (sub-branches: `social.feed`), `description`,
`status` (`proposed | accepted | validated | stale | archived`), `trace`, `ambiguities` ([]Ambiguity).

### Phase
`id`, `branch_id`, `order`, `name` (e.g. "MVP", "Phase 2"), `goal`, `intent_ids` (scope),
`exit_criteria`, `status` (`proposed | accepted | validated | stale`), `trace`.
**Scope control:** an intent enters a phase only through an op `AssignIntentToPhase`. When the phase is
`validated`, that op requires approval.

### ActorRole (product role)
`id`, `key` (`member`, `moderator`), `name`, `description`, `trace`.

### Intent — single source of truth for an action
| Field | Type | Notes |
|---|---|---|
| id, key | | key is unique per project: `<top-level-branch>.<entity>.<verb>`, e.g. `social.post.create` |
| name | string | "Create post" |
| description | string | |
| branch_id | ULID | owning (sub-)branch, e.g. `social.posts`; scoping and permissions use this |
| input | []FieldSpec | what it receives |
| output | []FieldSpec | what it returns |
| errors | []ErrorSpec | `{code, when}` e.g. `POST_TOO_LONG` |
| allowed_actor_roles | []ActorRole id | who may execute it **in the product** |
| preconditions | []string | business rules, e.g. "author is not muted" |
| effects | []StateTransition | `{entity: "Post", from: "draft", to: "published"}` |
| emits | []string | domain events, e.g. `PostPublished` |
| status | enum | `proposed | accepted | validated | stale` |
| trace | TraceLink | |

`FieldSpec = {name, type (string|text|int|bool|enum|ref|file|datetime|list<…>), required, constraints, enum_values?, ref_entity?}`

**Channel-independence:** an intent is identified only by its key. Channel and interface details (web
button, mobile gesture, API endpoint, chatbot command) are bindings that *reference* the intent. The
intent never holds them. Two screens that call `social.post.create` call the same intent.

### BpmnFlow
```
BpmnFlow { id, key, name, branch_id, status, trace,
  lanes:  [ {id, actor_role_id} ],
  nodes:  [ {id, type, label, lane_id?, intent_id?, error_code?, attached_to?, timer?} ],   // attached_to: task node id (boundaryError)
  edges:  [ {id, from, to, condition?, is_default?} ] }
node.type ∈ startEvent | endEvent | task | userTask | serviceTask |
            exclusiveGateway | parallelGateway | boundaryError | intermediateTimer
```
Rules enforced in code (`ValidateFlow`):
1. Exactly one `startEvent` and at least one `endEvent`, and every node can be reached from the start.
2. Every `task`, `userTask` and `serviceTask` references an existing intent (`intent_id`).
3. A `userTask` sits in a lane whose actor role is in that intent's `allowed_actor_roles`.
4. Every outgoing edge of an `exclusiveGateway` has a condition, or is marked `is_default`.
5. A `boundaryError` has `attached_to` a task node, and its `error_code` must be in that task's intent `errors`.

### FunctionalWireframe
```
FunctionalWireframe { id, branch_id, status, trace, screens: [Screen], journeys: [Journey] }
Screen  { id, key, name, status, actor_role_ids, flow_node_ids,  // status per screen (stale tracking); flow_node_ids = BPMN steps it realises
          components: [ Component ], states: [ "empty"|"loading"|"error"|<entity state> ] }
Component { id, kind: field|display|list|action|state_badge|nav,
            label, bind: {intent_id, side: input|output, field}?,   // fields bind to intent I/O
            intent_id?,                                            // actions call an intent
            on_success: screen_id?, on_error: {code → screen_id|message}? }
Journey { id, name, flow_id, steps: [screen_id] }
```
Rules (`ValidateWireframe`): every `action` points at an existing intent. Every bound field exists in
that intent's input or output. An action is shown only on screens whose actor roles are allowed to run
the intent. Every intent error has an `on_error` handling path.

### Lock
`{id, target: EntityRef | Stage | Branch, stage, reason, locked_by, at}`. Locks are part of the version
snapshot, because locking is itself a versioned change. Moving an entity to `validated` adds a lock on it.
**A lock covers its target and that target's structural children in the same stage only.** For
example, validating the Social plan locks Social's branches and phases (the plan stage). It does not
lock the intents, flows or wireframes under Social. Assigning an intent to a locked phase is an op on
that phase, so it needs approval.

### Membership / Role / RolePermission → see [02-governance.md](02-governance.md)

### ChangeRequest
| Field | Type | Notes |
|---|---|---|
| id, project_id | | |
| base_version_id | ULID | version the diff was computed against |
| changeset | ChangeSet | the proposed diff |
| reason | string | required |
| impact | ImpactReport | computed in code (see §6) |
| blocked_by | []PolicyReason | why approval was required (which lock or which missing permission) |
| required_permission | Permission | e.g. `approve` on `intents` scoped `branch:social` |
| requested_by | Principal | human |
| via_agent | string? | e.g. `intents-bpmn` if an agent prepared it **on behalf of** `requested_by` |
| status | enum | `draft → proposed → approved / rejected`, also `withdrawn`, `conflicted` |
| decisions | []Decision | `{by, decision, comment, at}`, append-only |
| result_version_id | ULID? | set when approved and applied |

### AgentRun
`{id, agent, on_behalf_of: Principal, input_refs, context_hash, output (raw + parsed), validation_errors,
policy_decision, draft_id?, change_request_id?, model, tokens, started_at, finished_at}`, append-only.
It gives a full record of what each agent was given and what it returned.

### AuditEvent
Append-only log: `{id, project_id, actor (Principal), action, target, before_hash, after_hash, at}`.

## 4. State machines (enforced in code)

```
Artefact (Branch, Phase, Intent, Flow, Wireframe):
  proposed ──accept──▶ accepted ──validate──▶ validated (auto-lock)
      │                   │  ▲                    │
      └──reject──▶ (removed in next version)      └── upstream change ──▶ stale ──revalidate──▶ validated
                          └── upstream change ──▶ stale ──fix/accept──┘

ChangeRequest:
  draft ──submit──▶ proposed ──approve──▶ approved ──apply──▶ (result_version_id set)
                       │ ├──reject──▶ rejected
                       │ └──HEAD moved & conflicts──▶ conflicted ──rebase──▶ proposed
                       └──withdraw (by requester)──▶ withdrawn
```
A transition not shown is rejected by `Transition(entity, event)`. Each transition writes an AuditEvent.

## 5. ChangeSet (diff format)

```go
type Op struct {
    Kind       string          // "add" | "remove" | "update" | "assign" | "unassign" | "transition" | "lock" | "unlock"
    EntityType string          // "intent", "phase", "branch", "flow", "wireframe", "actor_role", "lock"
    EntityID   string
    Path       string          // pointer inside the entity, e.g. "/input/body/constraints/max_length"
    Before     json.RawMessage // exact previous value (required for update/remove) → makes diffs reviewable and revertible
    After      json.RawMessage
    OriginAgent string         // "" if typed by a human; agent name if the op came from an agent proposal (provenance survives a human commit)
}
type ChangeSet struct { BaseVersionID string; Ops []Op }
```
**List items are addressed by stable key, never by index.** FieldSpec, error, node, edge, screen and
component lists are keyed by `name`, `code` or `id`. To add a list item, use op kind `add` with the
item's key path, e.g. `/input/photo`. This keeps diffs deterministic and makes rebase conflicts detectable.

`Diff(versionA, versionB) ChangeSet` is deterministic: entities are ordered by stable ID and fields by
JSON pointer. Applying `Diff(a,b)` to `a` yields `b`. Property tests check this.

## 6. Impact analysis (deterministic)

An in-memory **dependency graph** is built from the snapshot:
`Requirement ← Branch ← Phase ↔ Intent ← FlowNode ← Flow`, `Intent ← Component ← Screen ← Wireframe`.
`Impact(changeset)` walks the graph downstream from every touched entity and returns:
```
ImpactReport { flows: [{flow_id, node_ids, kind: "references_changed_intent" | "now_invalid"}],
               screens: [{screen_id, component_ids, kind}],
               phases: [...], validation_errors_after_apply: [...], severity: low|medium|high }
```
It **applies the changeset to a copy** and reruns `ValidateFlow`/`ValidateWireframe`, so "would
break flow X" is computed, not guessed. AI may *explain* the report but never computes it.

**Stale rules.** The app applies these automatically as extra `transition→stale` ops inside the same new Version:
* A **Screen** becomes stale if any intent it binds or calls had its `input`, `output` or `errors` changed.
* A **Flow** becomes stale only if `ValidateFlow` fails after apply, or a referenced intent's
  `allowed_actor_roles` or `errors` changed. Otherwise the impact report lists its nodes as
  "references changed intent (still valid)".
* An **Intent** changed through an approved CR keeps its status. A validated intent stays validated and locked.

## 7. Go package layout (target)

```
/cmd/pdo                 main
/internal/domain         entities, ChangeSet, Diff/Apply, validation, state machines, impact graph (pure, no I/O)
/internal/policy         policy engine (pure)
/internal/app            commands (EditDraft, CommitDraft, SubmitCR, DecideCR, RunAgent…), the single write path
/internal/agents         agent contracts, prompt builders, output schemas, runtime (on-behalf-of)
/internal/export         draft package builder, consistency checks, adapters (ymirr = stub)
/internal/store          repositories (memory for POC, postgres later)
/internal/realtime       event bus, SSE hub, presence
/internal/web            handlers + templ views (Datastar)
```
