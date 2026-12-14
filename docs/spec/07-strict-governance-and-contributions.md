# 07 — Strict Governance ("every step needs human approval") & Contributions

> Status: decided with the user on 2026-12-14. It reflects the studio lead's concept: *every step of every phase needs a human approval, and everyone's contribution must be visible.*
> This extends [02-governance.md](02-governance.md). Where they differ, this document wins for projects in `strict` mode.

## 1. Decisions

| # | Decision |
|---|---|
| S1 | Each project has an `approval_mode`: `strict` (new default, for every project including the demo seeds) or `standard` (the 02 behaviour). |
| S2 | **Four-eyes on every change.** In `strict` mode, no change is applied directly, whether a person typed it or an AI proposed it. Every committed draft becomes a ChangeRequest, which **another human** with `approve` on the touched (stage, scope) must approve. |
| S3 | **Stage gates.** Each stage must be formally **signed off** before the next stage opens for that branch: Brief → Plan → Intents → BPMN → Wireframe → Export. |
| S4 | **Solo approver exception.** If *no other* eligible approver exists for a CR, the requester may approve it themselves, but only with a typed reason. The decision is recorded as `self_approved: true` and shown everywhere as "Self-approved". |
| S5 | **Contributions are first-class.** Every op records who authored it, who approved it and which AI agent assisted. A Contributions view and per-artefact authorship make everyone's contribution visible and exportable. |

## 2. Policy changes (strict mode)

`Evaluate` (02 §4) keeps rules 1–4 and 8 unchanged. In strict mode, rules 5–7 change:

5′. If the target or a same-stage ancestor is locked, or the principal holds `edit` or `propose`, the result is **REQUIRE_APPROVAL** (`FOUR_EYES`, or `LOCKED` if locked). In strict mode there are no lock overrides, because a direct apply never happens.
6′. With no `edit` or `propose` permission, the result is **DENY**.

Additional rules:
* **Validate is four-eyes too.** `transition→validated` needs `validate`, and the validator **must not be an author** of the artefact's current content (any op since its last validation). The solo exception (S4) applies, with a reason.
* **Gate rule (new rule 4b, checked after rule 4):** an op on stage *N* for branch *B* is **DENY** (`GATE_CLOSED`) unless stage *N−1* is `signed_off` for *B*. Stage order: `input → plan → intents → bpmn → wireframe → export`. Brief/input is project-level. Plan onwards is per top-level branch.
* Rule 2 still applies (agents are never allowed approve, validate, lock or sign-off). Agents' proposals are the **invoker's** proposals and always become CRs.

### Deciding a CR (strict)
```
can_decide(p, cr):
  p has approve on every (stage, scope) the CR touches                → else NO_PERMISSION
  p != cr.requested_by                                                 → ok
  p == cr.requested_by and eligible_approvers(cr) \ {p} is empty
       and decision carries a non-empty reason                          → ok, self_approved = true
  otherwise                                                            → SELF_APPROVAL_FORBIDDEN
eligible_approvers(cr) = project members holding approve on all touched (stage, scope)
```
The UI explains this: "Needs approval by: Mario (Lead)". In the solo case it shows "No other approver: you may self-approve with a reason."

## 3. Stage gates

```
StageGate { project_id, stage, branch_key ("" for project-level), status, history[] }
status: open → submitted → signed_off
                  │            └── reopen (CR, approved) ──▶ open   (downstream gates → needs_resignoff)
                  └── withdrawn ──▶ open
```
* **Submit for sign-off** (any member with `edit` on the stage): allowed only when the stage's in-scope artefacts are all `validated` and no CR is pending on them. The UI shows a checklist.
* **Sign off** (needs `approve` on the stage, by a human, and not the submitter; S4 applies): writes a versioned op `gate.sign_off`. It is recorded with signer, time, version and an optional note.
* **Reopen** a signed-off gate to change something: this is a CR (with a reason) that needs approval. Once approved, the gate goes back to `open`, and every **downstream** gate for that branch becomes `needs_resignoff`. Their artefacts stay as they are, flagged until signed off again.
* Gates are part of the version snapshot, so every sign-off is diffable and traceable.
* UI: the stepper shows each stage's gate status per selected branch: lock, signed-off check-mark icon (SVG), "awaiting sign-off", or "needs re-sign-off". A **Sign-off panel** lists the checklist, submitter, and the Sign off / Request changes actions.

## 4. Contributions

### Data
* `Op` gains `Author` (the principal whose draft produced the op) next to `OriginAgent`.
* `Version` gains `ApprovedBy`, `SelfApproved`, and `Contributors` (the distinct authors of its ops).
* `ChangeRequest.decisions` already records approvers. `StageGate.history` records submitters and signers. `Ambiguity.RaisedBy` records who raised a question.
* All of these are computed from the version chain, not stored separately, so there is one source of truth.

### Views
1. **Contributions page** (new stepper item or top-bar link):
   * **Per person:** changes authored (by stage), changes approved, rejected, self-approved, sign-offs, questions raised, AI-assisted share (ops with `OriginAgent`), last activity.
   * **Timeline:** a chronological feed of contribution events, filterable by person, stage, branch and kind.
   * **Matrix:** people × stages, with counts.
2. **Per-artefact authorship** (inspector drawer and cards): created by, last changed by, approved/validated by, AI-assisted (agent name), plus a per-field "blame" from the version ops, e.g. `/input/body/constraints/max_length` changed by Ana via intents-bpmn, approved by Mario in v4.
3. **Export:** the package gets a `contributions` section with per-person totals and per-artefact authorship.

## 5. What does not change
Immutability of v0 and accepted requirements, OriginAgent provenance, the agent non-bypass rules, export checks, and per-user principals from the server session all stay as they are.

## 6. Demo impact
The seed runs in `strict` mode and contains sign-offs consistent with its story: Acme signs off Brief and Plan for Social. In the Acme demo script, Ana's agent change becomes CR-0001 (`FOUR_EYES` / `LOCKED`), and Mario approves it. Only Leads hold `approve`, and Mario is the only Lead in the seed. So Mario's own changes can only be **self-approved with a reason**, and that shows up visibly as "Self-approved". This demonstrates S4.
