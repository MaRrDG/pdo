# 05 — End-to-end Example: "Acme Runners" community app

This example is also the **seed data of the POC demo**.

People (all project-scoped): **Mario** (Lead), **Ana** (Product Designer), **Radu** (Business Analyst), **Client** (Client Viewer).

Version timeline: **v0** brief only → **v1** requirements + plan (accepted) → **v2** Posts intents,
actor roles, flow, wireframe (accepted) → **v3** Mario validates the Social plan, Posts intents and
flow (the wireframe stays *accepted*). The **POC seed ends at v3**. The demo then creates live: **v4**
(approved CR) → **v5** (regenerated stale screens) → **v6** (wireframe validated) → export.

## Step 0 — Initial input (v0, frozen)

> **Brief (from client call, 2 Dec):** "Acme Runners is a running club with ~3,000 members. We want an
> app where members can share their runs and short posts, see what others are doing in a feed, post
> 24h stories from races, and earn badges for streaks. Moderators must be able to hide inappropriate
> content. Later we may want event sign-ups. Budget allows an MVP in Q1."
>
> **Goals:** increase weekly engagement; keep the community safe.

Requirements: proposed by the Discovery agent, each with a `source_span`. Mario accepts them in v1 (`validate` on `input`):

| Key | Kind | Text |
|---|---|---|
| REQ-001 | goal | Increase weekly member engagement |
| REQ-002 | goal | Keep the community safe |
| REQ-003 | functional | Members share runs |
| REQ-004 | functional | Members share short text posts |
| REQ-005 | functional | Members see others' activity in a feed |
| REQ-006 | functional | Members post 24h stories |
| REQ-007 | functional | Members earn badges for streaks |
| REQ-008 | functional | Moderators can hide inappropriate content |
| REQ-009 | constraint | MVP in Q1 |
| REQ-010 | open_question | "Later we may want event sign-ups": not in scope yet |

## Step 1 — Plan by branches and phases (v1)

The Discovery & Plan agent proposes:
```
Social (REQ-001, REQ-002)
├── Posts        (REQ-004, REQ-008)     Phase 1 MVP: create, react, report, moderate
├── Feed         (REQ-005)              Phase 1 MVP: chronological feed · Phase 2: ranked feed (assumption)
├── Story        (REQ-006)              Phase 2: 24h stories
└── Gamification (REQ-007)              Phase 2: streak badges
Runs             (REQ-003)              Phase 1 MVP: log run, share run to feed
Events           (REQ-010)              — not planned (open question)
```
Ambiguities it flags rather than invents:
* "short text posts": what is the max length? (it proposes 500 as an **assumption**)
* "ranked feed" is not in the brief, so it is marked `assumption: true`
* Are stories visible to all members or to followers only?

Mario puts the proposal into his draft and edits it in the kickoff: he moves Story to Phase 2 and
removes the ranked feed. He accepts the requirements and the plan, then commits **v1** with the reason
"Initial plan agreed in kickoff". The plan is *accepted*, not yet validated, so intents can still be
assigned to phases freely.

## Step 2 — Intents & BPMN for Social → Posts (v2, v3)

The Intents & BPMN agent proposes (abridged):

| Key | Input | Output | Actor roles | Errors | Effects |
|---|---|---|---|---|---|
| `social.post.create` | body: text, required, max 500 · run_id: ref Run, optional | post_id, status | member | POST_TOO_LONG, AUTHOR_MUTED | Post: ∅ → pending_review / published |
| `social.post.react` | post_id, reaction: enum(like, clap, fire) | reaction_count | member | POST_NOT_FOUND | — |
| `social.post.report` | post_id, reason: enum(spam, abuse, other), note: text? | report_id | member | ALREADY_REPORTED | Post: published → flagged |
| `social.post.moderate` | post_id, decision: enum(keep, hide), note: text? | status | moderator | POST_NOT_FOUND | Post: flagged/pending_review → published / hidden |
| `social.post.list_flagged` | cursor?: string | posts[], next_cursor | moderator | — | — |
| `social.feed.list` *(owned by `social.feed`)* | cursor?: string | posts[], next_cursor | member, moderator | — | — |

The post intents are owned by sub-branch `social.posts`. Actor roles: `member`, `moderator`.

**Flow `social.publish-post`:**
```
 Lane member:     (start) → [userTask: Create post ⟨social.post.create⟩] ──▶ <auto-check: contains flagged terms?>
                                     └─(boundaryError POST_TOO_LONG, attached_to "Create post")→ (end: rejected)
                  <gateway> ──no (default)──▶ (end: published)
                  <gateway> ──yes──▶
 Lane moderator:  [userTask: Review post ⟨social.post.moderate⟩] ──▶ <decision?> ──keep──▶ (end: published)
                                                                            └──hide──▶ (end: hidden)
```
`ValidateFlow` passes: both user tasks' lanes match their intents' actor roles, the gateway has a
condition and a default, and the boundary error code exists on the intent.

Ana (Designer, `edit` on intents/bpmn/wireframe) commits the intents, actor roles, flow and the
wireframe from Step 3 together as **v2**. Mario then validates the Social plan, the Posts intents and
the flow, which locks them, and commits **v3**. He leaves the wireframe *accepted* for now.

## Step 3 — Functional wireframe (committed in v2)

The Wireframe agent generates screens bound to intents:
```
┌ Feed (member, moderator) ───────────────┐   ┌ Compose post (member) ──────────────┐
│ list ⟨social.feed.list → posts[]⟩       │   │ field  body  ⟨create.input.body⟩    │
│  each: body · author · reactions        │   │        counter "0/500"              │
│  [React ▾] ⟨social.post.react⟩          │   │ field  run   ⟨create.input.run_id⟩  │
│     POST_NOT_FOUND → inline             │   │ [Publish] ⟨social.post.create⟩      │
│  [Report]  ⟨social.post.report⟩ → modal │   │   ok → Feed · POST_TOO_LONG → inline│
│     ALREADY_REPORTED → inline           │   │   AUTHOR_MUTED → banner             │
│ [+ New post] → Compose                  │   └─────────────────────────────────────┘
└─────────────────────────────────────────┘
┌ Moderation queue (moderator) ───────────────────┐
│ list ⟨social.post.list_flagged → posts[]⟩       │
│ [Keep] [Hide] ⟨social.post.moderate⟩            │   states: empty · loading · error
│     POST_NOT_FOUND → inline                     │
└─────────────────────────────────────────────────┘
Journey "publish-post" ↔ flow social.publish-post: Feed → Compose → Feed | Moderation queue
```
`ValidateWireframe` passes: every action is bound to an intent, every error is handled, and the
Moderation queue is visible to moderators only.

## Step 4 — A change that requires approval (CR → v4)

Ana tells the Intents agent: *"Client called: posts should allow up to 1000 characters and one photo."*

1. The agent runs **as Ana** and produces a proposal:
   ```
   update intent social.post.create /input/body/constraints/max_length  500 → 1000
   update intent social.post.create /input/-   add {name: photo, type: file, required: false, constraints: {mime: image/*, max_mb: 10}}
   ```
2. Both ops carry `OriginAgent: intents-bpmn`. `CommitDraft` evaluates each op.
   `social.post.create` is **validated, so it is locked**. Ana has `edit` on intents but not `approve`,
   so the result is **REQUIRE_APPROVAL** (`LOCKED`). Nothing is overwritten. If Mario had made the same
   request, his `approve` would allow a lock override with a reason.
3. A ChangeRequest **CR-0001** is created (status `proposed`, `via_agent: intents-bpmn`):
   * **Impact, computed in code:** flow `social.publish-post`: node "Create post" references the
     changed intent and is still valid, because actor roles and errors are unchanged. Screen "Compose
     post" binds the changed intent's input, so it will go **stale**.
   * **Trace:** REQ-004 "short text posts". The Governance agent notes: *"1000 chars + photo stretches
     'short text posts'. Confirm with the client and consider recording an addendum to v0."*
4. Mario sees the approval card and approves it. He cannot approve his own CR, but this one is Ana's.
   This produces **v4** (`origin: change_request`, `change_request_id: CR-0001`). The diff and history
   are kept. Every connected user sees the update live, and the "Compose post" screen shows a **stale** badge.
5. Ana asks the Wireframe agent to regenerate the stale screens. The agent adds a photo picker and
   updates the counter to "0/1000". The wireframe is not locked, so Ana's `edit` gives **ALLOW** and she
   commits **v5**.

## Step 5 — Export

Mario validates the wireframe, which commits **v6**, and the export checks run. The scope is Social,
whose plan is validated. PKG007 warns that `social.feed.list` and `social.post.list_flagged` are not
used by any flow. Mario accepts the warning. The package `pdo.package/v0.1` for **v6** is built with
hash `sha256:…` and handed to the `ymirr` adapter stub, flagged `unverified_target_contract`.

Trace: the package's `history` shows v0 → v6, CR-0001 with Ana's reason and Mario's approval, and every
intent links back to REQ-xxx in the frozen brief.
