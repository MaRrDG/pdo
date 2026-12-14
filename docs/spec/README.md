# PDO Studio Platform — Technical Specification (v0.1, draft)

> Status: **draft for team review** · Date: 2026-12-14 · Stack: **Go + Datastar** (server-rendered hypermedia over SSE)

## 1. What this is

A collaborative platform for a PDO (Product Design & Operations) studio. It turns an initial client
input into a phased plan, organised by branches, then into actionable **intents**, **BPMN flows**, a
**functional wireframe**, and finally a **versioned package** ready for export to **ymirr**.

Every step is traceable back to the immutable client input (v0). Every change is versioned with an
explicit diff. Every change goes through code-enforced permissions, and no human or AI agent can bypass them.

## 2. The main cycle

```
 ┌──────────────┐   ┌──────────────────┐   ┌──────────────┐   ┌──────────────┐   ┌──────────────────┐
 │ Initial Input│──▶│ Plan             │──▶│ Intents +    │──▶│ Functional   │──▶│ Validation &     │
 │ (v0, frozen) │   │ branches/phases  │   │ BPMN flows   │   │ Wireframe    │   │ Export (ymirr)   │
 └──────────────┘   └──────────────────┘   └──────────────┘   └──────────────┘   └──────────────────┘
        ▲                    ▲  │                  ▲  │                ▲  │                 │
        │                    └──┘ iterate          └──┘ iterate        └──┘ iterate          │
        └──────────────────── every artefact links back to v0 requirements ◀─────────────────┘
```

* **v0 / Baseline**: the brief, goal and gathered information. It is written once and never mutated.
  Requirements are extracted from it as addressable `Requirement` records (`REQ-001`…), so later
  artefacts can cite *which sentence of the brief* they come from.
* **v1, v2, …**: each is an immutable snapshot of the whole project state. It carries a diff against its
  parent, an author, a reason, and links to the requirements and change requests that caused it.
* **Cyclic**: any stage can be revisited. Changing an upstream artefact, such as an intent, triggers
  impact analysis on downstream artefacts, such as BPMN flows and wireframe screens. The affected items
  are marked `stale` until someone regenerates or re-validates them.

## 3. Architecture at a glance

```
 Browser (Datastar: data-* attributes, signals, SSE morph)
    │  GET page  ──▶  full HTML (templ)
    │  POST/PUT  ──▶  command (intent of the *platform*, e.g. ProposeChange)
    │  GET /stream ◀─ SSE: patch-elements / patch-signals (live updates + presence)
    ▼
 Go HTTP server (net/http + datastar-go SDK)
    ├── Command layer ─── Policy Engine (deterministic RBAC/ABAC, locks)  ◀── single choke point
    │                      └─ allowed → apply → new Version (diff)       
    │                      └─ denied  → ChangeRequest (proposal + diff + impact)
    ├── Domain core (pure Go): versioning, diff, state machines, schema validation, impact graph
    ├── Agent runtime: 5 stage agents, run "as" the requesting user (Claude API, structured outputs)
    ├── Event bus (in-process pub/sub) ─▶ SSE fan-out per project ─▶ all connected clients
    └── Store: Postgres (event log + snapshots, JSONB artefacts)   [POC: in-memory]
```

**Key principle:** deterministic logic lives in Go code. That means permissions, states, versioning,
diffs, schema validation and consistency checks. AI is used only to *structure, propose and generate*.
AI output always arrives as a **proposal**, and the same code path a human uses decides it.

## 4. Documents in this spec

| File | Contents |
|---|---|
| [01-domain-model.md](01-domain-model.md) | Core entities, relationships, Go types, invariants, state machines |
| [02-governance.md](02-governance.md) | Roles, permissions, locks, policy evaluation, change-request workflow, non-bypass rules |
| [03-agents.md](03-agents.md) | Contracts for the 5 stage agents (role, input, output, boundaries) + shared agent runtime rules |
| [04-export-package.md](04-export-package.md) | Draft package format, consistency checks, ymirr adapter (**assumption**) |
| [05-e2e-example.md](05-e2e-example.md) | Worked example: brief → Social branch → intents/BPMN → wireframe → change needing approval |
| [06-realtime-and-poc.md](06-realtime-and-poc.md) | Real-time/presence design with Datastar + scope of the POC demo |
| [07-strict-governance-and-contributions.md](07-strict-governance-and-contributions.md) | **Strict mode:** every change needs another human's approval, stage sign-off gates, solo self-approval with reason, contributions view |

## 5. Decisions

| # | Decision | Why |
|---|---|---|
| D1 | Go + Datastar, server-rendered (`html/template` or templ: builder's choice) | Server stays authoritative. Permissions can't be bypassed from the client. SSE gives live collaboration and streaming AI output. Ships as one binary. |
| D2 | Versions are immutable full snapshots + stored diff | Trivial "what did v3 look like" and diff between any two versions. Artefact sizes are small (JSON), so storage is cheap. |
| D3 | One policy engine, one command path for humans **and** agents | Rules out a separate, weaker path for AI. |
| D4 | Agents produce *proposals* (typed JSON, schema-validated), never writes | AI can't mutate state; it can only suggest. |
| D5 | Agent calls carry the **requesting user's principal**; agent tools are checked against that user's permissions | Asking an agent can never get more done than the user could do directly. |
| D6 | Export = internal draft package + pluggable `ymirr` adapter | The ymirr contract isn't confirmed yet. Checks run on the draft package now. |
| D7 | Visual editing is "structured edit" (forms + generated diagrams), not freeform canvas, in v1 | This is Datastar's weak spot. A bpmn-js island can be added later behind the same command API. |

## 6. Explicit assumptions (to verify)

| # | Assumption | Owner |
|---|---|---|
| A1 | **ymirr ingestion contract/schema is unknown.** The adapter is a stub that emits the draft package unchanged. | Studio, to define |
| A2 | BPMN is stored as our own JSON graph (subset of BPMN 2.0 semantics). BPMN 2.0 XML export is a later adapter. | Builder |
| A3 | One project = one client engagement; multi-project tenancy via `Organization`. | Studio |
| A4 | Real-time collaboration is per-entity (structured edits + live refresh + presence), not character-level co-typing. | Agreed in design talk |
| A5 | LLM provider: Claude via `github.com/anthropics/anthropic-sdk-go/v2`, model `claude-opus-5-5`, structured outputs. POC uses scripted agents. | Builder |

## 7. Calls made after the builder review (please check)

| # | Call |
|---|---|
| C1 | A lock covers its target + structural children in the **same stage** only (plan lock ≠ intents lock). |
| C2 | `approve` holders can **override a lock** directly (reason required, audited). Otherwise a single Lead deadlocks. |
| C3 | Every op carries `OriginAgent`. Agent-made approve/validate/lock ops are rejected **even if a human commits them**. |
| C4 | Requirements are versioned (proposed → accepted). Accepting needs `validate` on `input`. Accepted requirements are immutable. |
| C5 | Stale = a screen that binds an intent whose I/O/errors changed. A flow is stale only if it fails validation or actor roles/errors changed. |
| C6 | Drafts are per user. |
| C7 | Diff paths address list items by stable key (`/input/body/...`), never by index. |
| C8 | Export = HEAD, scoped to branches with a validated plan. Every in-scope artefact must be validated. |

## 8. Out of scope (v0.1)

Final visual/aesthetic design, client-facing portal, billing, the real ymirr API integration, a
freeform drag-and-drop BPMN modeler, and character-level CRDT editing.
