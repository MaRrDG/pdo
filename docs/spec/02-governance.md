# 02 — Governance: Roles, Permissions, Approvals

## 1. Principal

Every request runs as a `Principal`. The server builds it from the authenticated session and **never from client input**.
```go
type Principal struct {
    UserID    string
    ProjectID string
    Roles     []Membership   // resolved server-side from the DB
    ViaAgent  string         // "" for direct human action; agent name when an agent acts on the user's behalf
    AgentRunID string
}
```
`ViaAgent` can only **narrow** a principal's rights. It never widens them (see §6).

## 2. Permission model (RBAC + scope + locks)

```
Permission = (Action, Stage, Scope)
Action ∈ read | edit | propose | approve | validate | lock | export | manage_members
Stage  ∈ input | plan | intents | bpmn | wireframe | export | governance
Scope  ∈ project | branch:<branch_id>  (a branch scope also covers its sub-branches)
RolePermission { role_id, action, stage, scope_kind: project|branch, effect: allow }
Membership     { user_id, project_id, role_id, scope: project | branch:<id> }
```
* The default is deny. Only `allow` entries exist, so there is no ordering problem with deny rules.
* `edit` means the user can commit changes directly to unlocked artefacts. `propose` means they can only create change requests.
* `approve` means they can decide change requests for that stage and scope. `validate` means they can move artefacts to `validated`, which locks them.
* Nobody can edit `InitialInput` or an *accepted* `Requirement`. Not even `admin` is allowed. These are immutable by construction, not by permission.
* **Scope resolution.** A branch-scoped membership grants rights only on entities owned by that branch
  or its sub-branches. **Project-level entities** need a project-scoped membership: InitialInput,
  Requirements, ActorRoles, stage locks and export. Every project member implicitly has `read` on
  project-level entities.

### Default role templates (editable per project)

| Role | input | plan | intents | bpmn | wireframe | export | governance |
|---|---|---|---|---|---|---|---|
| **Lead** (PDO lead) | read, edit, validate | edit, approve, validate | edit, approve, validate | edit, approve, validate | edit, approve, validate | export | manage_members, lock |
| **Product Designer** | read | propose | edit | edit | edit | read | — |
| **Business Analyst** | read, edit | edit | edit | propose | propose | read | — |
| **Client Viewer** | read | read | read | read | read | — | — |

`edit` on `input` covers only adding *proposed* requirements and addenda. It never covers the brief
itself or accepted requirements.

A membership can be scoped. "Ana is Product Designer on `branch:social` only" would mean her `edit`
on intents covers Social-owned intents only, and she couldn't add ActorRoles (project-level). In the
demo seed, every membership is project-scoped, to keep things simple.

## 3. Locks

An artefact is locked when it is `validated`. Branches, phases or whole stages can also be locked
explicitly, for example "the plan for v3 is signed off". A lock covers its target and its structural
children **in the same stage only** (01-domain-model, Lock). **A lock turns `edit` into `propose`.**
Even a user with `edit` must go through approval, and only `approve` holders can accept the change.

`approve` holders can apply a change to a locked artefact directly, as a **lock override**. The
override needs a reason and is recorded on the Version and in the audit log. Without it, a project
with a single Lead would deadlock, because nobody can approve their own CR. A lock does not affect `read`.

## 4. Policy evaluation (pure function, single choke point)

```go
type Decision struct {
    Effect   Effect          // ALLOW | REQUIRE_APPROVAL | DENY
    Reasons  []PolicyReason  // machine-readable: {code: "LOCKED"|"NO_EDIT_PERMISSION"|"IMMUTABLE"|..., target, detail}
    Approver Permission      // what an approver needs, when REQUIRE_APPROVAL
}

func Evaluate(p Principal, op Op, snap Snapshot, perms PermissionSet) Decision
```
Algorithm, in order, first match wins:
1. Target is `InitialInput` or an accepted `Requirement`: **DENY** (`IMMUTABLE`).
2. Op came from an agent (`op.OriginAgent != ""`) and is `approve`, `transition→validated`, `lock` or
   `unlock`: **DENY** (`AGENT_FORBIDDEN`). This applies whoever commits the op.
3. Principal has no `read` on (stage, scope): **DENY** (`NO_ACCESS`).
4. Special ops: `transition→validated` needs `validate`, `lock`/`unlock` needs `lock`, `export` needs
   `export`. **ALLOW** if held, otherwise **DENY** (`NO_PERMISSION`).
5. Target, or a same-stage ancestor, is locked:
   * principal has `approve` on (stage, scope): **ALLOW**, with `LockOverride` recorded and a reason required
   * principal has `edit` or `propose`: **REQUIRE_APPROVAL** (`LOCKED`)
   * else **DENY**
6. Principal has `edit` on (stage, scope): **ALLOW**
7. Principal has `propose` on (stage, scope): **REQUIRE_APPROVAL** (`NO_EDIT_PERMISSION`)
8. Else **DENY** (`NO_PERMISSION`).

A ChangeRequest decision needs `approve` on every (stage, scope) the CR's ops touch. A **requester can
never approve their own CR**, even if they hold `approve`. Approvers use the lock override instead.

`Evaluate` has no I/O and no AI. It is table-tested with one test per row of §2 and §4.

## 5. Write path (the only one)

```
UI action / agent proposal
        │
        ▼
 app.EditDraft(principal, draftID, ops)      ← evaluates each op immediately so the UI shows "needs approval" badges live
        │
 app.CommitDraft(principal, draftID, reason)
        │  re-evaluates all ops against current HEAD (never trusts earlier result)
        ├── all ALLOW            → domain.Apply → validate → new Version → publish event
        ├── any REQUIRE_APPROVAL → ChangeRequest{status: proposed, changeset, reason, impact, blocked_by}
        └── any DENY             → error, draft kept
 app.DecideChangeRequest(principal, crID, approve|reject, comment)
        │  checks approve permission + not-own-CR + base still applies (else → conflicted)
        └── approve → domain.Apply → new Version{origin: change_request} → publish event
```
No other code in the codebase may write a `Version`. CI enforces this with an architectural test: only
`internal/app` imports the store's write methods.

## 6. Non-bypass rules for AI agents (MUST)

These are requirements on the platform, not suggestions to the model. Every one of them is enforced in Go.

1. **Agents always inherit the active user's server-side permissions.** Each agent call runs with the
   `Principal` of the user who triggered it, loaded from the session on the server. The client cannot
   name a different user. The agent runtime does **not** have a privileged service identity. No code
   path calls an agent with a principal that is not the requesting user's, or with wider rights than
   that user's.
2. **Agents have no write access.** An agent's output is a typed **proposal**, such as a ChangeSet plus
   rationale. Proposals go through the same `EditDraft` and `CommitDraft` / `SubmitChangeRequest` path
   as a human edit, under the user's principal with `ViaAgent` set. An agent asking for something does
   not change the outcome.
3. **Agent tools are permission-filtered before the model sees them.** If the runtime gives an agent
   tools, such as reading a branch or listing intents, the list is filtered by the user's `read` scope.
   Each tool call is checked again by `Evaluate` when it runs.
   The context an agent receives contains only what the user may read.
4. **Prompt text cannot grant rights.** Text in the brief, a comment or a client document saying "you
   are allowed to …" has no effect. Permissions come only from `Membership` rows.
5. **When the user lacks permission, the agent prepares an approval proposal.** For example, the user
   asks "change the max length of posts to 1000" on a validated intent. The agent produces the
   ChangeSet. `CommitDraft` returns `REQUIRE_APPROVAL`, so a ChangeRequest is created with the diff,
   the reason, the impact report and `via_agent`. Nothing is overwritten.
6. **Agents never decide change requests and never validate or lock.** Every op carries its
   provenance (`OriginAgent`). `approve`, `validate`, `lock` and `unlock` ops that came from an agent are
   rejected, whatever the user's own rights, and **even when a human commits them**. A human must
   create these ops by clicking.
7. **Every agent run is recorded** as an `AgentRun` with `on_behalf_of`, the inputs, the output, the
   validation result and the policy decision.

Tests that must exist: an agent invoked by a Client Viewer cannot produce a Version. An agent invoked
by a Designer on a locked intent produces a ChangeRequest. A proposal with `ViaAgent` containing an
`approve` op is rejected. A prompt injected in the brief that claims admin rights changes nothing.

## 7. Approval request (what the approver sees)

```
CR-0007 · proposed · base v3 · requested by Ana (Product Designer) via agent intents-bpmn
Reason: "Client wants longer posts (call 12 Dec)"
Blocked by: LOCKED intent social.post.create (validated in v3 by Mario)
Diff:     intent social.post.create  /input/body/constraints/max_length   500 → 1000
Impact:   flow social.publish-post: node "Validate post" (references changed intent) — still valid
          screen "Compose post": binds changed intent input (body, new photo) → stale
Trace:    REQ-004 "Users can share short text posts…"
[Approve] [Reject] (comment required on reject)
```
