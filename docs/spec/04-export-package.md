# 04 — Export: Draft Package + ymirr Adapter

## 1. Principle

```
Validated Version ──▶ export.BuildPackage() ──▶ DraftPackage (our format, versioned) ──▶ export.Check() ──▶ Adapter
                                                                                                         ├── "draft-json" (POC, real)
                                                                                                         └── "ymirr"      (STUB — contract TBD)
```

> **ASSUMPTION A1 — ymirr ingestion contract is NOT defined.** Nothing in this document describes what
> ymirr accepts. The `ymirr` adapter is an interface with a stub implementation that returns the draft
> package unchanged and marks the export `unverified_target_contract: true`. The studio will define the
> real contract (format, transport, auth, IDs, idempotency) later. It will then be implemented as a
> mapping `DraftPackage → ymirr payload` with its own contract tests.

## 2. DraftPackage (format `pdo.package/v0.1`)

```json
{
  "format": "pdo.package/v0.1",
  "generated_at": "2026-12-14T10:00:00Z",
  "project": { "id": "prj_…", "name": "Acme Community App", "client": "Acme" },
  "version": { "id": "ver_…", "number": 4, "parent": 3, "validated_by": "usr_…", "content_hash": "sha256:…" },
  "baseline": {
    "input_id": "inp_…", "content_hash": "sha256:…",
    "requirements": [ { "key": "REQ-004", "text": "…", "kind": "functional" } ]
  },
  "branches": [ { "key": "social", "name": "Social", "parent": null, "requirements": ["REQ-001"] },
                { "key": "social.posts", "parent": "social", "…": "…" } ],
  "phases":   [ { "branch": "social.posts", "order": 1, "name": "MVP", "intents": ["social.post.create"] } ],
  "actor_roles": [ { "key": "member" }, { "key": "moderator" } ],
  "intents":  [ { "key": "social.post.create", "input": [], "output": [], "errors": [],
                  "allowed_actor_roles": ["member"], "effects": [], "emits": [], "requirements": ["REQ-004"] } ],
  "flows":    [ { "key": "social.publish-post", "lanes": [], "nodes": [], "edges": [] } ],
  "wireframes": [ { "branch": "social.posts", "screens": [], "journeys": [] } ],
  "history": {
    "versions": [ { "number": 3, "reason": "…", "author": "…", "origin": "manual" } ],
    "change_requests": [ { "id": "CR-0007", "status": "approved", "reason": "…", "decided_by": "…", "diff_summary": "…" } ]
  },
  "checks": { "passed": true, "results": [] }
}
```
* References use **keys**, not internal ULIDs, so the package can be read without the platform.
  Internal IDs are listed in an optional `_ids` map for round-trips.
* `content_hash` is computed over the canonical JSON (sorted keys). Re-exporting the same version gives
  byte-identical output.
* **What gets exported:** the HEAD version. Versions have no status of their own. **Export scope** is
  the set of branches whose plan is validated (default), or a subset the exporter picks.
  Every artefact in scope must be `validated`. Anything `proposed`, `accepted` or `stale` in scope
  blocks the export. Branches out of scope are excluded and listed as info.

## 3. Consistency checks (Go, deterministic)

| Code | Check | Severity |
|---|---|---|
| PKG001 | Exported version is HEAD; export scope is non-empty | blocking |
| PKG002 | Baseline hash matches the stored InitialInput hash | blocking |
| PKG003 | Every artefact traces to ≥1 requirement or is flagged `assumption` | warning |
| PKG004 | Intent keys unique; every reference (phase→intent, node→intent, component→intent) resolves | blocking |
| PKG005 | `ValidateFlow` passes for every flow | blocking |
| PKG006 | `ValidateWireframe` passes for every wireframe | blocking |
| PKG007 | Every intent is used by ≥1 flow **and** ≥1 screen action (or flagged `internal`) | warning |
| PKG008 | Every in-scope artefact is `validated` (none `proposed`, `accepted` or `stale`) | blocking |
| PKG009 | No open ChangeRequest targets this version's artefacts | warning |
| PKG010 | Every requirement of kind `functional` is covered by ≥1 intent | warning |

The Export Agent adds semantic findings on top of this (03-agents §5), but it cannot clear a blocking check.

## 4. Adapter interface

```go
type Adapter interface {
    Name() string                         // "draft-json", "ymirr"
    ContractVersion() string              // "pdo.package/v0.1", "ymirr/UNDEFINED"
    Export(ctx context.Context, pkg DraftPackage) (Artifact, error)
}
```
The export command (`app.Export(principal, versionID, adapter)`) requires the `export` permission. It
refuses to run while blocking checks fail. It records an `AuditEvent` with the package hash.
