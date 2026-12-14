# 05 — End-to-end Example: "Acme Runners" community app

This example is also the **seed data of the POC demo**.

People: **Mario** (Lead), **Ana** (Product Designer, scoped to `branch:social`), **Radu** (Business Analyst), **Client** (Client Viewer).

## Step 0 — Initial input (v0, frozen)

> **Brief (from client call, 2 Dec):** "Acme Runners is a running club with ~3,000 members. We want an
> app where members can share their runs and short posts, see what others are doing in a feed, post
> 24h stories from races, and earn badges for streaks. Moderators must be able to hide inappropriate
> content. Later we may want event sign-ups. Budget allows an MVP in Q1."
>
> **Goals:** increase weekly engagement; keep the community safe.

Requirements accepted by Mario (extracted by the Discovery agent, each with `source_span`):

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

The team edits the proposal. Radu moves Story to Phase 2 and removes the ranked feed. Mario accepts it
and commits **v1** with the reason "Initial plan agreed in kickoff". Mario then validates the Social plan,
which **locks** it.

## Step 2 — Intents & BPMN for Social → Posts (v2, v3)

The Intents & BPMN agent proposes (abridged):

| Key | Input | Output | Actor roles | Errors | Effects |
|---|---|---|---|---|---|
| `social.post.create` | body: text, required, max 500 · run_id: ref Run, optional | post_id, status | member | POST_TOO_LONG, AUTHOR_MUTED | Post: ∅ → pending_review / published |
| `social.post.react` | post_id, reaction: enum(like, clap, fire) | reaction_count | member | POST_NOT_FOUND | — |
| `social.post.report` | post_id, reason: enum(spam, abuse, other), note: text? | report_id | member | ALREADY_REPORTED | Post: published → flagged |
| `social.post.moderate` | post_id, decision: enum(keep, hide), note: text? | status | moderator | POST_NOT_FOUND | Post: flagged/pending_review → published / hidden |
| `social.feed.list` | cursor?: string | posts[], next_cursor | member, moderator | — | — |

Actor roles: `member`, `moderator`.

**Flow `social.publish-post`:**
```
 Lane member:     (start) → [userTask: Create post ⟨social.post.create⟩] ──▶ <auto-check: contains flagged terms?>
                                     └─(boundaryError POST_TOO_LONG)→ (end: rejected)
                  <gateway> ──no (default)──▶ (end: published)
                  <gateway> ──yes──▶
 Lane moderator:  [userTask: Review post ⟨social.post.moderate⟩] ──▶ <decision?> ──keep──▶ (end: published)
                                                                            └──hide──▶ (end: hidden)
```
`ValidateFlow` passes: both user tasks' lanes match their intents' actor roles, the gateway has a
condition and a default, and the boundary error code exists on the intent.

Ana (Designer, `edit` on intents in Social) commits **v2**. Mario validates the Posts intents and flow,
which locks them, and commits **v3**.

## Step 3 — Functional wireframe (part of v3)

The Wireframe agent generates screens bound to intents:
```
┌ Feed (member, moderator) ───────────────┐   ┌ Compose post (member) ──────────────┐
│ list ⟨social.feed.list → posts[]⟩       │   │ field  body  ⟨create.input.body⟩    │
│  each: body · author · reactions        │   │        counter "0/500"              │
│  [React ▾] ⟨social.post.react⟩          │   │ field  run   ⟨create.input.run_id⟩  │
│  [Report]  ⟨social.post.report⟩ → modal │   │ [Publish] ⟨social.post.create⟩      │
│ [+ New post] → Compose                  │   │   ok → Feed · POST_TOO_LONG → inline│
└─────────────────────────────────────────┘   │   AUTHOR_MUTED → banner             │
┌ Moderation queue (moderator) ───────────┐   └─────────────────────────────────────┘
│ list flagged/pending posts              │
│ [Keep] [Hide] ⟨social.post.moderate⟩    │   states: empty · loading · error
└─────────────────────────────────────────┘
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
2. `CommitDraft` evaluates each op. `social.post.create` is **validated, so it is locked**. Ana has `edit`
   on intents but not `approve`, so the result is **REQUIRE_APPROVAL** (`LOCKED`). Nothing is overwritten.
3. A ChangeRequest **CR-0001** is created (status `proposed`, `via_agent: intents-bpmn`):
   * **Impact, computed in code:** flow `social.publish-post`: node "Create post" references the
     changed intent and is still valid. Screen "Compose post": field `body` counter shows "500", so it
     is now **stale**, and a new input `photo` has no component, so it is **stale** too.
   * **Trace:** REQ-004 "short text posts". The Governance agent notes: *"1000 chars + photo stretches
     'short text posts'. Confirm with the client and consider recording an addendum to v0."*
4. Mario sees the approval card and approves it. He cannot approve his own CR, but this one is Ana's.
   This produces **v4** (`origin: change_request`, `change_request_id: CR-0001`). The diff and history
   are kept. Every connected user sees the update live, and the "Compose post" screen shows a **stale** badge.
5. Ana asks the Wireframe agent to regenerate the stale screens. The agent adds a photo picker and
   updates the counter to "0/1000". The wireframe is not locked, so Ana's `edit` gives **ALLOW** and she
   commits **v5**.

## Step 5 — Export

Mario validates the wireframe and the export checks run. PKG007 warns that `social.feed.list` is not
used by any flow. Mario accepts the warning. The package `pdo.package/v0.1` for **v6** is built with
hash `sha256:…` and handed to the `ymirr` adapter stub, flagged `unverified_target_contract`.

Trace: the package's `history` shows v0 → v6, CR-0001 with Ana's reason and Mario's approval, and every
intent links back to REQ-xxx in the frozen brief.
