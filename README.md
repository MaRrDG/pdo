# PDO Studio — proof-of-concept demo

A throwaway Go + [Datastar](https://data-star.dev) demo of the PDO Studio platform. The spec is in [`docs/spec/`](docs/spec/README.md), and the POC scope is in [06-realtime-and-poc.md](docs/spec/06-realtime-and-poc.md).

The demo shows:

* the staged cycle (Brief → Plan → Intents & BPMN → Wireframe → Approvals → Export)
* the frozen v0 baseline with traceable requirements
* immutable versions with diffs
* approvals driven by the real policy engine
* five scripted agents that run as the requesting user's principal
* live updates and presence over one SSE stream per tab

## Run

```sh
go run ./cmd/pdo            # listens on :8080 (set PORT to change it)
```

Open http://localhost:8080 and pick an identity. For the demo, use two browsers (or one normal window and one private window), each signed in as a different person.

| User | Role | Notes |
|---|---|---|
| Mario | Lead | edit/approve/validate on plan, intents, bpmn and wireframe; export; lock |
| Ana | Product Designer | edit on intents/bpmn/wireframe, propose on plan |
| Radu | Business Analyst | edit on input/plan/intents, propose on bpmn/wireframe |
| Client | Client Viewer | read only, no access to export |

The state is in memory and seeded with the Acme Runners example through **v3**. Any signed-in user can click **Reset demo** to restore the seed for everyone (at most once every 10 s; CR/draft numbers keep counting up across resets).

```sh
go test ./...                                           # unit + HTTP smoke tests
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build ./cmd/pdo
docker build -t pdo-demo . && docker run --rm -p 8080:8080 pdo-demo
```

## Demo script (06 §3)

1. Open two browsers, one as **Ana** and one as **Mario**. Each sees the other in the top presence bar and as dots on the stepper.
2. Ana opens **Intents & BPMN** and clicks the `social.post.create` card. Mario sees "Ana · viewing social.post.create" in the presence bar and on the card. The flow's *Create post* task is highlighted.
3. Ana clicks **Ask agent** with the pre-filled prompt. The scripted Intents agent streams its proposal, and each op shows **Needs approval: LOCKED**. She clicks **Commit**: the result is *Needs approval: LOCKED — CR-0001 created*. Mario's Approvals badge updates live.
4. Mario opens **Approvals → CR-0001**. He sees the diff (`max_length 500 → 1000`, `add /input/photo`), the impact (flow node still valid, Compose screen **STALE**), the trace to REQ-004 and the Governance agent's note. He clicks **Approve**, and **v4** appears for both users. The Compose screen shows **⚠ stale**.
5. Ana opens **Wireframe** and clicks **Regenerate stale screens**, then **Commit**. The wireframe isn't locked, so the commit is ALLOW and creates **v5**: the counter reads `0/1000` and a photo picker is added.
6. Sign in as **Client** (the user menu, top right). Everything is read-only. Asking the agent returns **No permission to propose**: no draft, no CR, no version.
7. Mario opens **Wireframe → Validate & lock wireframe**, which creates **v6**. Then he opens **Export → Run export** and **Download package JSON** (`pdo.package/v0.1`). PKG007/PKG010 warn, and "Send to ymirr" is disabled because the contract is not defined yet.

The version selector in the top bar opens any older version read-only. **Version history** shows each version's diff and the audit log.

## Layout

```
cmd/pdo              main (composition root)
internal/domain      entities, Snapshot, ChangeSet Diff/Apply (keyed JSON pointers), ValidateFlow/ValidateWireframe, Impact, state machines
internal/policy      Evaluate (first match wins), CanDecide, role table
internal/app         the only write path: EditDraft, CommitDraft, DecideChangeRequest, RunAgent, Validate, Export, Reset
internal/agents      Agent interface + 5 scripted agents (no store/app imports)
internal/export      pdo.package/v0.1 builder, checks PKG001–PKG010, draft-json adapter, ymirr stub
internal/store       in-memory repository
internal/realtime    event bus + presence hub (30 s expiry)
internal/seed        Acme Runners seed (v0–v3)
internal/web         handlers, SSE stream, html/template views, server-side BPMN SVG, embedded Datastar 1.0.5
```

## Notes

* The Datastar client v1.0.5 is vendored at `internal/web/static/datastar.js` and served from the embedded FS, so there is no CDN dependency at runtime. The server uses `github.com/starfederation/datastar-go` v1.2.2.
* SSE responses set `X-Accel-Buffering: no` and `Cache-Control: no-cache`, and send a comment heartbeat every 15 s. This lets them run behind nginx and Cloudflare.
* There is no real auth. The "sign in as" cookie is a user id, and the server resolves memberships from it. Do not expose the demo with real data.
