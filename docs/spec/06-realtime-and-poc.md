# 06 — Real-time Collaboration (Datastar) & POC Demo Scope

## 1. Real-time model

* **One SSE stream per browser tab:** `GET /p/{project}/stream?view=<page>&ctx=<branch-or-entity>`,
  opened with Datastar (`data-init="@get('/p/acme/stream?…')"`).
* **In-process event bus** (`internal/realtime`): commands publish `ProjectEvent{kind, version, entity_refs, actor}`
  after every successful write (version committed, CR created or decided, draft changed, presence changed).
* **Per-connection re-render:** when an event arrives, each connection re-renders the fragments it
  shows **for its own principal** and sends them with `PatchElements` (morph). This matters because
  the HTML depends on the viewer's permissions. Approve buttons, "needs approval" badges and editable
  fields all differ per user. The server never sends HTML that a user's permissions don't allow.
* **Heartbeat:** a comment or no-op event every 15 s keeps connections alive through nginx and Cloudflare. The
  stream response sets `X-Accel-Buffering: no` and `Cache-Control: no-cache`.
* **Conflicts:** all writes go to versions or drafts, so there is no last-writer-wins on shared state.
  A commit on a stale base is rebased or rejected (01-domain-model, Draft).

## 2. Presence

```go
type Presence struct {
    UserID, Name, Role string    // platform role, e.g. "Lead"
    Color             string     // stable per user
    View              string     // "brief" | "plan" | "intents" | "bpmn" | "wireframe" | "approvals" | "export"
    BranchKey         string     // e.g. "social.posts" (optional)
    Focus             string     // entity key being edited/viewed, e.g. "social.post.create" (optional)
    Typing            bool       // true while editing a draft field (debounced, 3 s)
    LastSeen          time.Time
}
```
* A presence entry is registered when a stream connects and removed when it closes or after 30 s of no
  heartbeat. Changes to `View`/`Focus` are posted by the client (`@post('/p/acme/presence')` on navigation/focus).
* It is shown in three places: (a) a **top presence bar** with an avatar per user (initials, role
  colour) and their current step, (b) **small avatar dots** next to each stage in the stepper and each
  branch in the tree for whoever is there, (c) **"Ana is editing…"** on an entity card when someone
  has it focused or is typing.
* Presence is display-only. It never grants or blocks anything.

---

## 3. POC demo — scope

**Goal:** show the studio what the product will look and feel like. This covers the staged flow,
v0 traceability, versions and diffs, permission-driven approval with an agent, and live collaboration
with presence. It is a **throwaway proof of concept**, not the production codebase.

| In | Out |
|---|---|
| Go 1.24+, `net/http`, `github.com/starfederation/datastar-go`, server-rendered HTML (`html/template` or `templ`) | Real auth (a "sign in as" picker is used instead) |
| In-memory store seeded with the 05 example (state through v3), **Reset demo** button | Postgres, persistence across restarts |
| Policy engine, Diff/Apply, ValidateFlow, ValidateWireframe, Impact (real Go code, unit-tested) | Real Claude calls (agents are **scripted** behind the real `Agent` interface) |
| SSE live updates + presence across tabs/users | Drag-and-drop BPMN editing |
| Export of `pdo.package/v0.1` JSON + check results | Real ymirr adapter |

### Screens

1. **Sign in as:** Mario (Lead), Ana (Designer), Radu (Analyst), Client (Viewer), all project-scoped. Sets a cookie.
   The server resolves the principal from it. A header switch lets the user change identity quickly.
2. **Layout:** top bar (project, version selector `v0…vN`, presence avatars, current user/role) and left
   **stepper** (Brief → Plan → Intents & BPMN → Wireframe → Approvals → Export), each step with
   presence dots. The main area shows the step.
3. **Brief (v0):** the frozen brief with a lock icon and hash, and the requirements table
   (REQ-xxx, kind). Hovering a requirement highlights its source span.
4. **Plan:** branch tree (Social → Posts/Feed/Story/Gamification, Runs, Events) with phases per branch,
   status chips (proposed/accepted/validated/stale), lock icons and requirement tags. **Ambiguities**
   are listed in an amber panel. There is a "Run Discovery agent" button that streams a scripted
   proposal, which can be accepted into a draft.
5. **Intents & BPMN:** for the selected branch, intent cards (key, I/O fields, actor roles, errors,
   status, lock). The BPMN flow is drawn **server-side as SVG**, with lanes, tasks, gateways and the
   error boundary. Selecting an intent highlights the flow nodes that reference it.
   * An **"Ask agent"** box with a pre-filled example: *"Client called: posts should allow up to 1000
     characters and one photo."* The scripted Intents agent streams its proposal (diff ops). Then
     **Commit** goes through the real policy engine.
6. **Wireframe:** functional screens drawn as plain grey boxes (fields, actions with their intent key,
   error routes) and the journey strip. Stale screens get a badge and a "Regenerate stale screens" action.
7. **Approvals:** the list of CRs, and a detail view with reason, blocked-by reasons, a **diff view**
   (path, before → after), impact list, trace links, and Approve/Reject. Approve/Reject appear only for
   users with `approve` who are not the requester.
8. **Versions:** in the version selector or a drawer, each version shows number, author, reason and
   origin, with a diff against the previous one. Viewing an old version is read-only.
9. **Export:** the check results table (PKG001…PKG010) and a download of the JSON package. "Send to
   ymirr" is disabled, with a note that the contract is to be defined.

### The demo script (must work end to end)

1. Open two browsers: **Ana** and **Mario**. Each sees the other in the presence bar and on the stepper.
2. Ana opens Intents → `social.post.create`. Mario sees "Ana: viewing social.post.create".
3. Ana asks the agent for 1000 chars + photo, and the proposal streams in. She clicks Commit, gets a
   **"Needs approval: LOCKED"** result, and CR-0001 is created. Mario's Approvals badge updates live.
4. Mario opens CR-0001 and sees the diff, the impact (the flow node references the changed intent but
   is still valid, and the Compose screen will go stale) and trace REQ-004. He approves, **v4** appears
   for both users live, and the Compose screen shows **stale**.
5. Ana regenerates the stale screens and commits. The wireframe is accepted but not locked, so the
   commit is allowed, giving **v5**.
6. Client (Viewer) sees everything read-only. Asking the agent as Client yields "no permission to
   propose". This shows that agents inherit the user's permissions.
7. Mario validates the wireframe (**v6**), runs Export, and downloads the package.

### Deployment (demo)

* Multi-stage `Dockerfile` that builds a static Go binary into a distroless or alpine image and listens on `:8080`.
* On the VPS: container `pdo-demo`, `-p 127.0.0.1:3016:8080`, `--restart unless-stopped`; published
  with `sm add pdo 3016 --container pdo-demo --title "PDO Studio (demo)"` at **https://pdo.mario-theodor.ro**.
