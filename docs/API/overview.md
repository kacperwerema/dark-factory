---
title: "API Overview"
order: 1
---

## Scope

The API system covers HTTP handlers, routing, JSON endpoints, and server-side logic. The handler code is split across cohesive files by responsibility (routes, list, board, detail, mutate, data, comments, workflow, dispatch, github), with shared helpers in `template_funcs.go`, `tmux.go`, and `helpers.go`.

## Key Files

The viewer's code is the `internal/viewer` package: the `.go` files, `templates/` and `static/` named on this page are under `internal/viewer/` (the binary's `main` is `cmd/issue-viewer`).

- `main.go` — `run` (flags, listener, signals), `newHTTPServer` (timeouts), `serve` (graceful shutdown); `Run` is what `cmd/issue-viewer`'s `main` calls; it exits non-zero on a `Run` error
- `background.go` — `background`: goroutines that outlive a request (`Go(name, fn)`, `Wait(deadline)`), with the shutdown context `ctx` and the deadline context `hard`
- `routes.go` — `Server` struct, `NewServer`, `Routes`, `handleProjectRoutes` dispatcher (owner gate, then the per-area route functions `projectRouteAreas` lists, tried in order), project list page (logs per-project load errors with the slug)
- `owner.go` — the owner credential on loopback: `/owner` sign-in (`handleOwner`: a one-time code shown outside HTTP, `-owner-code`), the `iv_owner` session (`ownerAuth`; `owner_store.go` keeps the sessions' hashes in `$XDG_STATE_HOME/ai-workflow-engine/owner/sessions.json`, 0600, so a restart doesn't sign the owner out), `fromOwner`, and the owner gate (`ownerOnlyRoute`, `refuseNonOwner`, whose 403 carries `X-Owner-Sign-In: /owner` for `static/owner-signin.js`, the sign-in in place) on every O route of [Security](security.md#owner-sign-in)
- `origin.go` — `hostAllowed` (Host allowlist, 421), `sameOriginOnly` (cross-origin write guard), `-host` helpers (`defaultHost`, `listenAddr`, `isLoopbackHost`, `allowedHostsFor`)
- `template_funcs.go` — `funcMap`, `statusColor`/`priorityColor`/`assigneeColor`, `linkIssueRefs`, status ordering helpers
- `helpers.go` — `projectRoot`, `fileExists`, `resolveProjectWorkDir`, `valueOrDash`, `trimSnippet`
- `images.go` — `rewriteRelativeImages` (relative `<img src>` → `/files/`), `handleProjectFile` (image-only, root-confined `/p/<project>/files/` route)
- `tmux.go` — agent session listing (`listTmuxSessions`), matching (`sessionMatchesIssue`), notification (`tmuxSendKeys`), existence probe (`agentrun.HasSession`, through `agentTmuxTarget`)
- `handlers_list.go` — list view, filters, `IssueView`, `attachScores`, `/hash` polling (plus the `pages` value from `pagesHash`), `/issues.json` (each issue carries the server's `status_color`, `status_text_color` and `priority_color`; for a client to paint with)
- `handlers_pages.go` — project pages: the frame (`pageView`), `/pages/<n>`, the sandboxed `/page-raw/` route (`resolvePageFile`: page folders only, extension allowlist, no symlink escape), `pagesHash`, `/status.json` (`statusJSON`). See [Workbench Files](../workbench-files.md#project-pages-status_page-pages)
- `handlers_graph.go` — the graph view
- `handlers_detail.go` — `GET /issue/<slug>` (the station), approvals.json, transition preview, `findIssueBySlug`
- `handlers_issue_mutate.go` — update/create/delete/approve/upload, edit-in-nvim full-file editor goroutine (writes the entire markdown file to a temp, parse-validates on save, calls `tracker.RewriteIssueFile`)
- `handlers_data.go` — `/data` endpoints (`extractDataSlugAndID` + add/set-status/set-comment/remove)
- `handlers_comments.go` — comment add/get/toggle/delete
- `handlers_workflow.go` — retros, bug status, docs pages
- `handlers_dispatch.go` — agent dispatch, `startAgentSession`, `buildAgentPrompt`, `buildRetrosReviewPrompt`
- `handlers_github.go` — github page, fetch, import
- `connections_view.go` — connections between departments (`/connections`, `/connections.json`), the floor's roads and rooms' ⇄ counts, the map lot's ⇄ chip; the model is `internal/connections`
- `shelf.go` — the departments' outputs shelf (`/shelf`, `/shelf/review`, the sandboxed `/shelf/file/` route with Range for videos), the company page's 📦 links and HQ block, the shelf rows in Waiting on you; the record is `internal/outputs`
- `shelf_read.go` — the output reader (`/shelf/read/<id>`) and its comment writes (`/shelf/comment`, `/shelf/comment/resolve`); comments, versions, render and diff are in `internal/outputs`
- `connectors_view.go` — department connectors on the company page (the room's 🔌 block, Check now, `/connectors.json`), their Needs you rows; the run-time side is `internal/connectors`
- `decisions_expiry.go` — An expired hard decision's Needs you row (`decisionExpiryNeedsYou` over `tracker.ExpiredHard`) and its Renew / Let go (`POST …/decisions/<slug>/<D-n>/renew|let-go`), logged as `owner-browser`
- `decisions_confirm.go` — Confirm a decision (`POST …/decisions/<slug>/<D-n>/confirm`): the owner's words on the same D-n line (`tracker.ConfirmDecisionAs`), and with `hard` the owner making it hard; logged as `owner-browser`
- `send_back.go` — Send back for fixes (`POST …/issue/<slug>/send-back`): target, move, `rejected:` comment, worker nudge
- `owner_checks.go` — the Owner checks page (`/owner-checks?epic=<slug>`, `/owner-checks/tick`): every open owner box under an epic, with its shot; the owner-only tick
- `needs_you.go` — the Needs you list (`/needs-you`, `/needs-you.json`, `/needs-you/approve`, and `/needs-you` across projects): `needsYouRows`, the list every waiting-on-you count is the length of, `needsYouTotal` (across projects, bug reports once), and the bulk approve
- `jobs_view.go` — recurring jobs on the pages: Needs you's Due jobs rows, `POST /jobs/<dept>/<job>/run`, the department room's job lines and status.md's `Jobs:` line; reads no mem-guard and starts nothing on its own
- `handlers_lead_chat.go` — the lead chat's model and endpoints (`/lead.json`, `/lead/send`, `/lead/key`: `buildLeadChat`, `cleanPane`, `leadQuestions`, `cleanMessage`) and `/leads`
- `ceo_images.go` — images in the CEO chat: `/lead/image` (`handleCEOImage`), the prompt's `[Image: <path>]` lines (`ceoImageLines`) and the owner's turn thumbnails (`ceoTurnImages`)
- `ceo_chat.go` — the CEO chat page (`/lead`, `?part=live`: `buildCEOChat`, `buildCEOLive`); `ceo_transcript.go` reads the lead's Claude Code transcript (`leadTranscript`, `readLeadTranscript`, `parseTranscript`, `openCEOQuestions`); `ceo_pane.go` reads the pane (`parseCEOPane`: the fallback turns, working line, menu, mode); `ceo_question.go` the AskUserQuestion widget on the pane and `/lead/answer` (`parsePaneAsk`, `paneAnswerSteps`); `ceo_switcher.go` the switcher and /leads' rows (`leadRows`, `readLeadState`, `paneLeadState`)
- `handlers_agents.go` — agents.json (`buildAgentsModel`, `AgentsModel`), agent detail, `handleAgentOpen` (open a session in a terminal), `handleLeadSpawn`
- `internal/agentrun/` — the shared tmux + worktree launcher (`Start`, `Paste`, `CapturePane`, `CaptureHistory`, `SendKey`) used by the server and `issue-cli`; `lead.go` holds `LeadSpec` and `DepartmentLeadSpec` so `POST /lead/spawn` and `issue-cli lead spawn` start identical sessions
- `internal/tracker/lead.go`, `lead_brief.go` — epic link (`ParentSlug`, `IsEpic`, `EpicChildren`), `LeadSessionName`, `LeadFor` routing, `IssueWorktree` (`work/<slug>` from HEAD; epics and their children get no special branch, and an old `base:` on an epic is a plain custom field), the lead brief's default text and handoff notes; `internal/briefing` renders the dispatch prompt and the lead briefs
- `internal/tracker/issue.go` — Issue struct, ParseIssue, LoadIssues, frontmatter update (every scalar write goes through `setFrontmatterScalar`: literal replace, `escapeYAMLScalar`), `RewriteIssueFile` (parse-validated, locked, atomic full-file write)
- `internal/tracker/doc.go` — DocPage struct, LoadDocs
- `internal/tracker/workflow_config.go` — `WorkflowConfig`, `LoadWorkflow`, `DefaultWorkflow`, status/transition accessors, prompt + template helpers
- `internal/tracker/workflow_transition.go` — `ApplyTransition*`, `StartIssueOnce`, `MarkIssueDoneOnce`, `IsValidTransition`, `Next*Status`
- `internal/tracker/workflow_validate.go` — `ValidateTransition`, `Validate`, `checkRule`, `DescribeAction`
- `internal/tracker/workflow_preview.go` — `PreviewTransition` and the `TransitionPreview*` types
- `internal/tracker/workflow_merge.go` — `Clone`, `ForSystem`, `Merge`, `appendUnique*` (system overlay merging)
- `internal/tracker/workflow_schema.go` — reflection-based YAML schema docs (`WorkflowActionTypes`, `WorkflowValidationRules`, `WorkflowSchemaSections`)
- `internal/tracker/heading.go` — shared section/heading helpers (`appendToSection`, `findHeadingMatches`, `parseHeadingLine`, …) used by both the workflow and issue files
- `internal/tracker/data.go` — `DataStore` sidecar (`<slug>.data.json`); the four `/data` endpoints are thin wrappers over `AddEntry` / `SetEntryStatus` / `SetEntryComment` / `RemoveEntry`. See [Per-issue Data Store](../data-store.md).

## Design Considerations

When working on API changes:

- If the change affects UI-visible state, identify the source of truth (server-side file vs. client state)
- Server-side polling uses the `/hash` endpoint for cache invalidation — check whether your change affects the hash
- Every request whose `Host` (port stripped, any case) is not `localhost`, `127.0.0.1`, `[::1]` or a `*.localhost` name gets `421 Misdirected Request` before anything else runs (`hostAllowed` in `origin.go`, the outermost wrapper in `Routes`). This applies to every method and route, GETs, `/static/` and `/page-raw/` included. It closes DNS rebinding: a page whose name now resolves to 127.0.0.1 is same-origin to itself, so `sameOriginOnly` would pass it, but it still sends its own name as `Host`. Other names come from `allowed_hosts:` and `viewer_url:`'s host (`configHosts`) in `projects.yaml` and, when `-host` is not loopback, from the bind address (every interface address for `0.0.0.0`, `::` or `""`); `allowedHostsFor` builds the list and the startup warning prints it. The 421 body is one line naming the allowed hosts and the config key. Tests that call `Routes()` with `httptest.NewRequest` must set `req.Host` (it defaults to `example.com`)
- Every non-GET/HEAD request a browser sends for another site gets a 403 before any handler runs (`sameOriginOnly` in `origin.go`, wrapping `Routes`): `Sec-Fetch-Site: cross-site`, or an `Origin` whose host is not the request's `Host` — another port on localhost and `Origin: null` (a sandboxed project page) included. The UI's own fetches are same-origin; curl and `issue-cli` send neither header and pass. Do not add CORS headers to write endpoints
- A **public** request is one whose Host is not loopback, or one with any proxy header. It passes `identityGate` (`identity.go`) only with a verified Cloudflare Access owner token and `identity:` configured; otherwise it gets 403, so the viewer fails closed. `securityHeaders` (`headers.go`) is the outermost wrapper: it sets nosniff, X-Frame-Options, Referrer-Policy and a base CSP, and caps request bodies. The threat model, route inventory, barriers and go-public checklist are in [Security](security.md). Read it before adding a route or anything that runs a command
- An owner decision (an O route in [Security](security.md#route-inventory): approve, YOLO, auto-start, send-back, reviews, station edits, owner checks, department add, health recommendations, memory edits) gets `403` (`owner sign-in needed`, header `X-Owner-Sign-In: /owner`: in the owner's browser any page's fetch then opens the sign-in dialog and sends the request again) unless the request carries the owner's `iv_owner` session from `/owner`, or a verified identity on a public name (`ownerOnlyRoute` / `fromOwner` in `owner.go`). Browser headers don't count. A new owner route goes into `ownerOnlyRoute`, the inventory's O rows and `ownerRoutes` in `owner_test.go` (`TestOwnerRoutesListedInSecurityDoc` keeps them in step). Tests posting an O route use `newTestServer` (signed in as the owner) and `strangerHeader` for a request without the session
- The server binds `127.0.0.1` by default (`-host`, `defaultHost`); a non-loopback bind prints a startup warning
- The `http.Server` has timeouts: ReadHeader 5s, Read 30s, Write 60s, Idle 120s (constants in `main.go`). `WriteTimeout` bounds a whole handler, so keep handlers well under 60s; long work belongs in the background, not in the request. There are no streaming endpoints; adding one would need its own write deadline (`http.ResponseController`)
- Shutdown: the first SIGINT/SIGTERM cancels the signal context and calls `Shutdown`. In-flight requests and `s.bg` work share a 10s grace, and the names still running at the deadline are logged. The second signal gets the default handling and kills the process
- Never start a bare `go` from a handler for work that outlives the request: use `s.bg.Go("<name>", fn)` so shutdown waits for it and can name it. Inside `fn`, wait or poll on `s.bg.ctx` (cancelled when shutdown starts), and run subprocesses that should finish during the grace period with `exec.CommandContext(s.bg.hard, …)` (cancelled at the deadline). Detached processes that are meant to outlive the server (agent tmux sessions, `issue-cli ci run --detach`) are not tracked
- Changes to issue update endpoints must preserve the atomic write + file lock pattern in `issue.go`
- JSON responses should include a `status` field for consistency
- The viewer never builds a URL from the request: no `Host` / `X-Forwarded-*` rebuild and no `ISSUE_VIEWER_URL` for agents. Absolute links come from `viewer_url` (or the running viewer's address) through issue-cli; see [CLI: `dispatch` and `status`](../CLI/overview.md#dispatch-and-status)
- Tmux-backed flows (`startAgentSession`, `startIssueBodyEditor`) probe `agentrun.HasSession` before creating a session (`agentrun.Start` for the agent, `createAgentTmux` in `startIssueBodyEditor` for nvim). When a session with the target name already exists (and is more than a bare shell: `agentrun.Start` replaces those) they skip setup (no re-prompt of the agent, no nvim relaunch, no save-on-exit goroutine) and just open a terminal attached to the existing session. The `/dispatch` response uses `status: "reattached"` with a single step of the same status; `edit-in-nvim` adds `reattached: true`. The UI renders both as a yellow warning banner/toast distinct from the normal success/error styling. When the project sets `tmux_session`, these flows address the window `=<tmux_session>:=<name>` instead of a session (`agentTmuxTarget`), create it with `new-window` in the shared session, and only open a terminal if no client is attached to it. A new agent is created detached, running as the window's own command with its env (`-e`) and cwd (`-c`) passed to tmux (`agentrun.CreateTmux`, `agentrun.AgentCommand`); nothing is typed into its shell and dispatch never selects its window (`agentrun.ShowStep`). A re-attach still goes through `attachAgentStep`. A lead (`Spec.LeadScope` set) skips both: it follows `lead_terminal:` through `agentrun.LeadTerminalStep` (`internal/agentrun/leadview.go` for `tmux-window`), and `terminal:` placeholders are filled by `agentrun.ExpandTerminal`.

## Endpoints

| Method | Path                                          | Description                    |
|:-------|:----------------------------------------------|:-------------------------------|
| GET    | `/`                                           | Issue list view                |
| GET    | `/owner`                                      | Owner sign-in page: signed in or not, Show me a code, the code box, Sign out |
| POST   | `/owner/code`                                 | Make a one-time code and show it outside HTTP (macOS dialog or the viewer's terminal, `-owner-code`); `303` to `/owner?sent=…`, `?wait=1` within 30s of the last code. The code never appears in an answer |
| POST   | `/owner/pair`                                 | Form `code` (and `next`): the right code sets the `iv_owner` cookie (HttpOnly, SameSite=Strict) and `303`s to `next` or `/owner`; a wrong, used or expired code gets `403` (`303` to `/owner?wrong=1` for a browser) |
| POST   | `/owner/signout`                              | End this browser's owner session |
| GET    | `/board`, `/workboard`                        | `302` to the hall (`?department=` kept for a department with a workflow file) |
| GET    | `/graph`                                      | Workflow status graph          |
| GET    | `/docs`                                       | Documentation viewer           |
| GET    | `/issue/<slug>`                               | The station (`?tab=`)          |
| PATCH  | `/issue/<slug>`                               | Update issue frontmatter/body  |
| POST   | `/issue/<slug>/dispatch`                      | Dispatch the issue's worker — body `{agent, force?}`. The spec comes from `agentrun.DispatchSpec`, shared with `issue-cli dispatch`. `409` with `{status: "waiting-on-gate", gate}` when the issue only waits on the owner's approval and no worker is live, `409` with `{status: "held", hold}` when it can't start (closed, an open `depends_on`, a missing prerequisite file: [Held](../agent-dispatch.md#held-closed-depends_on-a-prerequisite-file)); `force: true` dispatches anyway |
| POST   | `/issue/<slug>/dispatch/reprompt`             | Re-send the current briefing into the live worker (`agentrun.Reprompt`, as `issue-cli dispatch <slug> --reprompt`); `409` with `status: "no-session"` when none runs |
| POST   | `/issue/<slug>/edit-in-nvim`                  | Open the full markdown file (frontmatter + body) in nvim via tmux. See [Edit in nvim](#edit-in-nvim) below. |
| POST   | `/issue/<slug>/check-script`                  | ▶ Run checks: start the owner's run of the issue's [guided check scripts](../patterns/guided-check-scripts.md) in a tmux window named `check-script-<slug>` (`checks.WindowName`: the slug's `/` and `.` become `-`), in the issue's worktree, running `issue-cli --project <p> check-script <slug>` then a "Press Enter to close" pause, with the viewer's `ISSUE_VIEWER_CONFIG`. It is created like an agent's home (`agentrun.CreateTmux`: a window in `tmux_session`, else its own session) and opened like one (`AttachStep`: the terminal, or the window selected; headless with `terminal: none`). Returns the dispatch response: `status` `started`, `already-running` (the window is live: only brought back), `error`; `404` with `no-scripts` when no script names the issue (`handlers_checks.go`) |
| POST   | `/issue/<slug>/playtest`                      | ▶ Run playtest: open tmux window `playtest-<slug>` in the checkout holding a session that names the issue (worktree first) running `playtest_command` (default `make playtest ISSUE=<slug>`), or with `?report=1` `playtest_report` (default `make playtest-report ISSUE=<slug> APPLY=1`), then a "Press Enter to close" pause; env `PLAYTEST_PROJECT`, `PLAYTEST_CHROME` (the viewer's, else Playwright's Chrome for Testing on a Mac), `ISSUE_VIEWER_CONFIG`. Created and opened like ▶ Run checks. Returns the dispatch response plus `since` (when it started); `status` `started`, `already-running` (only brought back), `error`; `404` `off` when `wf.PlaytestForOwner()` is false, `404` `no-playtest` when no session names the issue (`handlers_playtest.go`) |
| GET    | `/issue/<slug>/playtest?since=<RFC3339>`      | The run's state for the page: `{running, session, runs: [{session, started, steps: [{id, title, verdict}]}], passed, failed, open}`; `running` while the window lives, `runs` the judge runs started at or after `since` (without it, the newest per session) |
| POST   | `/issue/<slug>/checkbox`                      | Tick or untick one task-list box — body `{line, checked, base_body_hash}`, `line` being the box's `data-line` (1-based in the body). Flips only that box (`tracker.ToggleIssueTaskBox`, under the issue lock) and returns `{body, body_hash}`; `409` when the body changed since `base_body_hash` or the box is already `checked`; `400` when the line holds no task-list box (a `[ ]` in code or prose) or a field is missing. `403` when the tick would tick an owner box (`proof.OwnerTicks`: Human Testing, `(owner)`, owner-only criterion, judgement step) and the request isn't from the owner's browser (`fromOwnerBrowser`); a body save through `POST /issue/<slug>` is refused the same way See [Checkbox clicks](../UI/overview.md#checkbox-clicks) |
| POST   | `/issue/<slug>/approve`                       | Toggle human approval; timestamps it in the stats sidecar (`last_approval`) and nudges the agent's tmux session (`agentrun.Nudge`: bracketed paste, then the pane is read until the text is in the conversation, Enter pressed again while it sits in the input box). A nudge that never lands is `notification_error` and is logged |
| GET    | `/issue/<slug>/comments`                      | List issue comments (each with `author`, read from ` — recorded by` on older ones) |
| POST   | `/issue/<slug>/comments`                      | Add comment (signed `author: owner`) |
| POST   | `/issue/<slug>/data`                          | Add a row to the per-issue data store — body `{description, status, tier?}`, returns `{id}` |
| POST   | `/issue/<slug>/data/<id>/status`              | Set a row's status — body `{status}` |
| POST   | `/issue/<slug>/data/<id>/tier`                | Set a row's tier (second axis; pass empty string to clear) — body `{tier}` |
| POST   | `/issue/<slug>/data/<id>/comment`             | Set a row's comment — body `{comment}` |
| DELETE | `/issue/<slug>/data/<id>`                     | Remove a row (id is not reused) |
| GET    | `/hash`                                       | Content hash for polling: `{hash}`, plus `pages` when the project has project pages (changes when a page file changes) |
| GET    | `/status.json`                                | The Status model project pages receive by postMessage. It and `status.md` are kept up to 15 s: a repeat call inside that window gets the same stand-up unless a file in the issue folders, the queue or a deploy record changed, so a tmux session, CI or nightly result can show up to 15 s late (`status_cache.go`) |
| GET    | `/pages/<n>`                                  | A `workbench.pages` entry in the viewer frame |
| GET    | `/page-raw/<path>`                            | A project page or asset under a configured page's folder, with CSP `sandbox`, `nosniff`; 404 otherwise |
| GET    | `/needs-you`                                  | The [Needs you list](../UI/overview.md#needs-you-list): every item waiting on the owner, by section. `/needs-you` without `/p/<project>` lists every project |
| GET    | `/needs-you.json`                             | The same rows: `{project, count, rows: [{kind, label, slug, title, note, age, action, url, since, tone, blocking, from, target, ready, run_url}], after: [{slug, status, url}], url}`. `count` is the number every waiting-on-you count shows |
| POST   | `/issue/<slug>/send-back`                     | Send back for fixes. Body `{text, to?}`: moves the issue to the status before it on its path (or to `to`, an earlier status on the path, or the current one for no move), writes the owner's words as `rejected: "<words>" (viewer, <date>) → back to <status>` (or `→ stays in <status>`) and nudges the worker's tmux session as an approval does. A back edge declared in workflow.yaml runs as a transition. Without one, the move is the owner's override (`tracker.MoveBack`): the status changes, `human_approval` and `queued_approval` are cleared, the assignee stays, and the stat row is recorded (the Timeline counts it as rework). Returns `{status, from, back_to, notified_session, notification_error}`. 400 without text or for a `to` not earlier on the path; 409 at the path's first status, done or parked. Same-origin only |
| POST   | `/decisions/<slug>/<D-n>/confirm`             | Confirm a decision. Body `{text?}`: rewrites that D-n line in place (`tracker.ConfirmDecision`): the words become its quote (none given: the quote it has, else `Confirmed.`), every `(provisional…)` parenthesis leaves the text, and the how loses `YOLO` / `provisional` and ends `confirmed by owner <date>`. Date, deferred, also considered and replaces stay, so the ref and its citations stay valid. With `"hard": true` it also makes the decision hard in the same write; on a decision that already has the owner's words, it only adds `hard` to the attribute group (the Make hard button). Every write goes to `<issues>/.decisions/log.jsonl`. Returns `{status, ref, quote, line, hard}`. 404 for no issue or no such D-n; 409 for a superseded decision, one that already has the owner's words (without `hard`), or one already hard. Owner only (403 without the owner's sign-in), same-origin only |
| POST   | `/decisions/<slug>/<D-n>/renew`, `/decisions/<slug>/<D-n>/let-go` | An expired hard decision's Needs you actions. `renew {expires, text?}` sets a new `expires:` (today or later; `tracker.RenewDecisionAs`); `let-go {text?}` writes `ended: <today>` into an expired decision's group (`tracker.LetGoDecisionAs`). Only the attribute group changes; the owner's words, when given, are a `decision: … — the owner` comment. Logged as `renewed` / `expired` events. Returns `{status, ref, line, expires, ended}`. 400 for a bad or past date; 404 for no issue or no such D-n; 409 for a replaced decision, one with no `expires:`, one let go, the same date, or (let go) one not expired. Owner only (403 without the owner's sign-in), same-origin only |
| POST   | `/needs-you/approve`                          | Body `{items: [{slug, status}], words}`: stamps each gate that still waits only on that approval (the station's record: `human_approval`, approval time, `words` as an `approval:` comment). No transition, no agent message. Returns `{results: [{slug, status, ok, error, words_error}]}`; a failed item does not stop the rest. 400 without items. Same-origin only |
| GET    | `/owner-checks`                               | The [Owner checks page](../UI/overview.md#owner-checks): `?epic=<slug>` lists every open owner box (`proof.Report.OwnerWaiting`) of the epic and its children, grouped by issue, with the playtest shot that goes with each box; `?epic=all` every issue; no `epic` the epic picker. 404 for an unknown epic |
| POST   | `/owner-checks/tick`                          | Body `{slug, id, text}`: ticks one owner box for the owner and adds an `owner-check: <ID> ticked on the Owner checks page: <text>` comment by `owner`. 403 unless the request comes from the viewer's own page in a browser (`Sec-Fetch-Site: same-origin` or a same-host `Origin`): curl and agent sessions are refused. 409 when the box is no longer the owner's, already ticked, gone, or its text changed; 404 for an unknown issue. Returns `{ok, id, comment_error?}` |
| POST   | `/jobs/<dept>/<job>/run`                      | ▶ Start run on a due recurring job (Needs you's Due jobs): creates the run issue in the department from the job's brief and dispatches it like `issue-cli job run --quote`, with a `dispatch:` comment quoting the click and a `start` line in `<issues>/.jobs/runs.jsonl`. Returns the dispatch response (`status`, `session`, `attach_cmd`, `steps`). 404 for an unknown job, 409 when it is not due or its schedule is broken. Same-origin only |
| GET    | `/shelf[?dept=<name>&state=<state>]`          | The [outputs shelf](../departments.md#outputs-shelf): department and state tabs, a row per output |
| POST   | `/shelf/review`                               | Form fields `id`, `verdict` (`approve`/`reject`), plus `dept`, `state` to return to: records the owner's review (quote "approved on the shelf" or "rejected on the shelf"), then redirects to the shelf. Same-origin only |
| GET    | `/shelf/file/<path>`                          | A file on the shelf, only from inside `<issues>/.outputs/files`, with CSP `sandbox`, `nosniff`; 404 otherwise. A .mp4/.webm gets its media type, and a `Range` request gets 206 with the same headers (the video player's seeks) |
| GET    | `/shelf/read/<id>[?view=changes]`             | The reader for a markdown output (404 for any other): rendered document, contents, the comment margin; `view=changes` diffs the previous version |
| POST   | `/shelf/comment`                              | JSON `{id, text, anchor?: {heading, heading_text, quote, prefix, suffix}, thread?}`: opens a thread (no anchor: the whole document) or replies to `thread`; posts a `revise:` comment on the output's issue. The owner's browser only (`fromOwnerBrowser`, 403 otherwise). 201 `{thread, trail}` |
| POST   | `/shelf/comment/resolve`                      | JSON `{id, thread, reopen?}`: resolves or reopens a thread. The owner's browser only |
| GET    | `/connections[?from=<box>&to=<box>&kind=<kind>]` | [Connections](../departments.md#connections) between HQ, Product and the departments: from / to / kind tabs, one section per line with its open issues and the reason, closed ones folded |
| GET    | `/connections.json[?from=&to=&kind=]`         | The same lines as JSON (`connections.Edge`: from, to, kind, via, open, closed) |
| POST   | `/connectors/check`                           | Form field `dept`: runs that department's [connector](../departments.md#connectors) checks in the background, then redirects to `/company?checking=<unix>&dept=<key>#dept-<key>`, where the room polls until they are in. 400 for a department without connectors. Same-origin only |
| GET    | `/connectors.json[?dept=<key>]`               | The connectors: kind, sends, each secret's reference as set or missing (never a value), the last check. 404 for an unknown department |
| GET    | `/hall?department=<name>`                     | A department's own hall: its workflow file as the line, its issues, every type's path; every hall route below takes the same query. 404 for an unknown department or one on Product's workflow |
| GET    | `/hall/station/<status>`                      | A [hall](../UI/overview.md#product-hall-drill-into-a-part) station opened: every issue there, the prompt, ways in and out, overlays. `<status>` is lower case with spaces as dashes; 404 for an unknown status |
| GET    | `/hall/station/<status>/edit`                 | The station's [Edit form](../UI/overview.md#editing-a-station); 404 without a workflow file |
| POST   | `/hall/station/<status>/edit/preview`         | Form fields `hash`, `description`, `prompt`, per edge `e<i>-present`, `e<i>-gate` and one value per action row of `e<i>-type`, `-rule`, `-status`, `-title`, `-body`, `-prompt`, `-field`, `-value`, `-section`, `-values` (comma separated), `-pattern`, `-min`, `-max`, `-command`, `-timeout_seconds`, `-ref_key`, `-linked_status`, `-hint`: the diff and checks, nothing written; 409 when `hash` is stale. Same-origin only |
| POST   | `/hall/station/<status>/edit/save`            | The same fields plus `reason`: writes the workflow file and commits it on main, then 303 to the station with `?saved=<sha>` (a department file git does not track: written in place, no `reason`, no commit, `?saved=in-place`); 400 with the reason when refused, 409 when stale. Same-origin only |
| GET    | `/hall/gate/<status>`                         | The gate before the status: gating transitions, issues waiting, YOLO barrier, overlays; 404 when no gate stands there |
| GET    | `/hall/ci`                                    | The CI scanner opened: state, commands, failures, landed since green, blamed issues, log tail; 404 without `ci:` |
| GET    | `/agents`                                     | Crew (see [UI](../UI/overview.md#crew)) |
| GET    | `/agents.json`                                | Canvas model: `project_lead`, `department_leads` (one per department, `kind: department-lead`, its `department`; live or not), `epics` (each open epic's issue and children running/total), `workers` (each with its issue's `department`, empty for Product), `unfinished`, `others`, `listed_at` |
| GET    | `/agents/detail?session=<name>&issue=<slug>`  | Selected-agent panel: the issue's last 5 comments, `branch`/`against`/`diff_stat`. `400` unless `session` is an `agent-*`/`lead-*` name |
| POST   | `/agents/open`                                | Open a live session in a terminal, like a dispatch re-attach — body `{session}`. Returns `{status: "opened", steps, attach_cmd, switch_cmd}`. When a terminal is already attached it opens none: `status: "focused"` when i3 brought the window titled with the session name to the front, else `"already-open"`. With `terminal: none` it opens nothing: in `tmux_session` mode it selects the agent's window (`"selected"`). A `lead-*` follows `lead_terminal:` instead: unset or `none` is that same headless answer even when `terminal:` is set; otherwise it runs `agentrun.LeadTerminalStep` (`status: "opened"`; with `tmux-window`, an existing tab is left as it is). `409` with `status: "no-session"` when it isn't running, `400` for a name that isn't `agent-*`/`lead-*` |
| GET    | `/telemetry`                                  | The owner's view of other installs' anonymous usage, read from `telemetry_data:` (a telemetry collector's store); `?range=7d|30d|90d|all`. Reads only |
| GET    | `/updates`                                    | The Updates tab: workflow features to adopt (see [UI](../UI/overview.md#updates-tab)); `404` for a built-in or `template: custom` workflow |
| POST   | `/updates/decline`, `/updates/reopen`         | Form field `id`: record the feature as declined, or drop it from the record (`workflow scan --declined` / `--forget`); only the `features:` block changes. Redirects to `/updates?declined=<id>` / `?reopened=<id>`, or `?error=` |
| GET    | `/departments/new`                            | Query `template`, `parent` (a group, optional): the preview of adding a department from a bundled template, the plan `department add --dry-run` prints, or the reason it is refused. Writes nothing ([departments](../departments.md#templates)) |
| POST   | `/departments/add`                            | Form fields `template`, `parent`: installs the department (depttemplate Plan/Apply), re-reads the project from projects.yaml, 303 to `/company?added=<name>&wrote=N&kept=M`. 409 with the preview page and the reason for a template the project has, 400 for another refusal; both write nothing; 403 unless the owner's browser sent it (`Sec-Fetch-Site: same-origin` or a same-host `Origin`) |
| POST   | `/updates/install`                            | Form fields `id`, `words`: start the install agent `agent-<project>-install-<id>` with a brief built from the proposal and the answer. Redirects to `/updates?installing=<id>`; an id that isn't proposed redirects with `?error=` |
| GET    | `/lead`                                       | [CEO chat](../agent-dispatch.md#lead-chat): with `?dept=<name>`, that department lead's chat (its URLs carry `dept`, its side panel lists only the department's workers; unknown is `404`): the conversation read from the lead's transcript (the pane when there is none), the question card, the message box, keys, Waiting on you, questions, workers; `?part=live` is the polled HTML parts (`<template data-part="conv|term|prompt|side">`); `?part=switcher` is the switcher's sheet: every project's CEO and department leads with their state, panes read on request under a 2 s deadline ([on a phone](../agent-dispatch.md#the-ceo-chat-on-a-phone)) |
| GET    | `/lead.json`                                  | With `?dept=<name>` the department lead's (as for `/lead`, `/lead/send`, `/lead/key` and `/lead/answer`; the session is built from projects.yaml, an unknown department is `404`). `{session, display, live, pane, questions, open_questions, source, attach_cmd, max_bytes, turns, older, working, prompt, ask, mode}` (`source`: `transcript` or `pane`; `turns`: `{from: you|ceo, text, tools, images, bubbles: [{html, markdown}], calls: [{name, label}], asks: [{id, questions: [{header, question, multi_select, options, answer}], answered}]}`; `open_questions`: `[{kind: ask|sentence, text, id}]`, never an answered one, and `questions` their texts; `ask`: the widget on the pane, `{tabs, question, multi, options: [{key, label, description, checked}], other, cursor, review, answers}`; `prompt`: `{title, question, detail, choices: [{key, text, selected}]}`): the pane is `capture-pane -S -2000`, escape sequences stripped; with `?waiting=1` also `waiting` (`kind`, `title`, `url`, `detail`, `action`, `action_url`, `age`) and `waiting_included: true` |
| POST   | `/lead/image`                                 | Multipart, the image in `file`: a PNG, JPEG, GIF or WebP (sniffed) of at most 10 MB, kept in `.agent-logs/<lead>/chat/images/<sha256[:16]>.<ext>`. Returns `{path, url}`: the absolute path for `/lead/send` and the thumbnail under `/files/`; `413` `too-large`, `415` `not-image`, `400` no file |
| POST   | `/lead/send`                                  | Body `{text, images}` (`application/json`, at most 20 KB after control characters are dropped): pasted into the live lead with `agentrun.Paste` and Enter. `images` are paths `/lead/image` returned (at most 5); each adds an `[Image: <path>]` line at the end, and text may then be empty; `400` `bad-image` for a path outside the chat images folder. Returns the dispatch response with `status: "sent"`; `409` `no-session` when the lead isn't running, `400` empty, `413` too large, `415` not JSON, `502` when tmux failed |
| POST   | `/lead/answer`                                | Body `{question, picks, other}`: answers the AskUserQuestion on the lead's screen (`picks` are option keys from 1, `other` at most 500 characters, on one line) by pressing its keys. `{status: "sent"}`; `409` `moved-on` when the screen shows another question or none (nothing pressed), `409` `no-session`, `400` when the answer doesn't fit (one answer for a single choice) |
| POST   | `/lead/key`                                   | Body `{key}`, one of `Escape`, `Enter`, `Up`, `Down`, `1`, `2`, `3`, `SendNow`, `Expand`, `Background`, `CtrlC` (one per 5 s), `ShiftTab`: pressed in the live lead (`agentrun.SendKey`). `{status: "sent"}`; `400` for any other key, `409` `no-session` |
| POST   | `/lead/spawn`                                 | Start (or re-attach) the project lead; optional `agent`. Returns the dispatch `{status, session, steps}`. What opens follows `lead_terminal:` like `issue-cli lead spawn`, never `terminal:`: unset is headless and the response carries `attach_cmd`/`switch_cmd`; `tmux-window` adds a detached tab to `lead_window_session` (a `warning` step plus the hints when it can't). A body with `epic` gets `422`: one lead per project. `?dept=<name>` starts that department's lead `lead-<project>-<dept>` instead (an unknown department is `404`) |

## JSON routes

Every route that answers JSON is public or internal. A public route is read outside the viewer's own pages (issue-cli, the issue-approve mod, a script or a playtest), so its keys are frozen for 1.x:

> Within 1.x a public viewer JSON route may gain keys but never loses, renames or retypes one.

A POST's answer is inside the freeze just as a GET's is: `POST issue/<slug>/approve` and `POST issue/<slug>/check-script` are pinned beside the GETs. `internal/viewer/testdata/json-shapes/<name>.json` pins each public route's key paths and types (a POST's from the answer to its case's body), taken from a sandbox board; `TestViewerJSONShapes` fails on a removed, renamed or retyped key and only notes an added one (`go test ./internal/viewer -run TestViewerJSONShapes -update` records it). It shares its compare with issue-cli's `--json` shapes (`internal/jsonshape`, [CLI](../CLI/overview.md#adding-a-command)). An internal route is read only by the viewer's own JS and templates: its body may change with them. `needs-you.json`, `agents.json` and `lead.json` are pinned beside the six read by tools; `issues.json`, `hash`, `connectors.json` and `metrics.json` belong to the pages' JS and are outside the freeze (D-1 of factory/viewer-json-routes-a-publicinternal-classification-guard-and-shape-files-for-the-public-ones-one-compare-shared-with-issue-cli, from report o-20261129-a1a5).

### Shared state files

The same rule holds for the state files that stay on disk across an upgrade and that another build or process reads: within 1.x a shared state file may gain keys but never loses, renames or retypes one. They are `viewer.json`, `<issue>.data.json`, `<issue>.stats.json`, `.ci/state.json`, `.ci/runs/<sha>.json`, and the `.health/` snapshots and opinions (also `issue-cli-sync.json` and `issue-cli-visibility.json`). `internal/jsonfile/testdata/state-shapes/<name>.json` pins their key paths and types (`TestStateFileShapes`), and `testdata/state-samples/v0.65.4/` holds each as the last release wrote it, which `TestStateFilesLoadFromLastRelease` must still load. Every other `jsonfile.Write` (auto-start, queue, jobs, bench, connectors, the payments kit, the owner's session store and the rest) is internal: read only by the same install or build, so it may change; `TestEveryStateFileIsClassified` puts each write site in the shared or the internal list, with why.

**Outside the freeze, among the routes:** `issues.json`, `hash`, `connectors.json` and `metrics.json` belong to the pages' JS (D-1 above). Every route the table below marks `public` is inside it.

`TestEveryJSONRouteIsClassified` reads routes.go: a route whose handler can answer JSON (it reaches a func that sets `Content-Type: application/json` or encodes into the response) needs a key in `jsonRoutes` (`internal/viewer/json_routes_test.go`), a public one a case in `viewerShapeCases`, and this table the same rows and classes. Routes are under `/p/<project>/` unless they start with `/`.

| Route | Class | Read by |
|:--|:--|:--|
| `GET release.json` | public | issue-cli release reads its rows (cmd/issue-cli/cmd_release.go fetchReleaseRows); internal/checks/lib.sh's stand-in viewer serves it |
| `GET status.json` | public | issue-cli status --json prints it (cmd_status.go); dispatch-status-cli.sh compares the two byte for byte |
| `GET issue/<slug>/approvals.json` | public | the issue-approve Claude Code mod (claude-mods/issue-approve/hooks/register.tsx, typed in types/index.d.ts) |
| `GET /project-for` | public | the issue-approve mod finds its project from its folder (register.tsx) |
| `POST issue/<slug>/approve` | public | the issue-approve mod approves a gate (register.tsx); the Station's approve button |
| `POST issue/<slug>/check-script` | public | the issue-approve mod starts the guided checks (register.tsx); the Station's button |
| `GET needs-you.json` | public | playtest sessions (needs-you.yaml) and internal/checks read it; pinned by D-1 |
| `GET agents.json` | public | playtest sessions (one-terminal-hints, remove-sub-leads, agent-routing) read it and the CHANGELOG records its keys; pinned by D-1 |
| `GET lead.json` | public | scripts/security-check.sh and static/ceo-chat.js; pinned by D-1 |
| `GET /debug/pprof/` | internal | a refusal (refuseNonOwner) only; the profiles are pprof's |
| `GET /manifest.webmanifest` | internal | the browser reads the app manifest (push_view.go) |
| `GET /push` | internal | the Phone notifications page (static/push.js) |
| `POST /push/<action>` | internal | static/push.js and the service worker (static/sw.js) |
| `POST action/<id>` | internal | templates/_project_actions.html |
| `GET agents/detail` | internal | the Crew page's agent panel (handlers_agents.go) |
| `POST agents/open` | internal | static/crew.js, static/station.js |
| `POST autostart/<action>` | internal | static/crew-all.js |
| `GET connections.json` | internal | the Connections page's JS (connections_view.go JSONURL) |
| `GET connectors.json` | internal | the Connectors page's JS (connectors_view.go StateURL): outside the freeze (D-1) |
| `POST crew/<action>` | internal | static/crew-all.js |
| `GET crew/tail` | internal | static/crew-all.js |
| `POST decisions/<ref>/confirm` | internal | the decisions page (decisions_confirm.go) |
| `POST decisions/<ref>/let-go` | internal | the decisions page (decisions_expiry.go) |
| `POST decisions/<ref>/renew` | internal | the decisions page (decisions_expiry.go) |
| `POST decisions/challenge/resolve` | internal | static/needs-you.js |
| `POST docs/<page>/edit-in-nvim` | internal | static/station.js |
| `POST github/fetch` | internal | templates/github.html |
| `POST github/import` | internal | templates/github.html |
| `GET hash` | internal | static/workshop.js and page.html poll it as a change signal (cmd/viewer-memory too): outside the freeze (D-1) |
| `POST issue/<slug>` | internal | the Station's edits (handleUpdateIssue) |
| `POST issue/<slug>/action/<id>` | internal | templates/_project_actions.html |
| `POST issue/<slug>/checkbox` | internal | the Station's boxes (station.go) |
| `POST issue/<slug>/clarify` | internal | static/needs-you.js, the Station's clarify form |
| `GET issue/<slug>/comments` | internal | static/station-body.js |
| `POST issue/<slug>/comments` | internal | static/station-body.js |
| `POST issue/<slug>/comments/delete` | internal | static/station-body.js |
| `POST issue/<slug>/comments/toggle` | internal | static/station-body.js |
| `POST issue/<slug>/data` | internal | static/station-body.js; agents use issue-cli data |
| `DELETE issue/<slug>/data/<id>` | internal | static/station-body.js |
| `POST issue/<slug>/data/<id>/comment` | internal | static/station-body.js |
| `POST issue/<slug>/data/<id>/status` | internal | static/station-body.js |
| `POST issue/<slug>/data/<id>/tier` | internal | static/station-body.js |
| `POST issue/<slug>/delete` | internal | the Station's delete button |
| `POST issue/<slug>/dispatch` | internal | the Station's start button (_workshop_station.html) |
| `GET issue/<slug>/dispatch-prompt` | internal | the dispatch dialog (_project_actions.html) |
| `POST issue/<slug>/dispatch/reprompt` | internal | static/station.js |
| `POST issue/<slug>/edit-in-nvim` | internal | static/station.js |
| `POST issue/<slug>/partner` | internal | static/needs-you.js, static/station.js |
| `GET issue/<slug>/playtest` | internal | static/playtest-run.js |
| `POST issue/<slug>/playtest` | internal | static/playtest-run.js |
| `POST issue/<slug>/send-back` | internal | static/needs-you.js, static/station.js |
| `GET issue/<slug>/transition` | internal | the Station's transition preview (station_more.go) |
| `POST issue/<slug>/type` | internal | static/station.js |
| `POST issue/<slug>/yolo-review` | internal | static/yolo-review.js |
| `GET issues.json` | internal | the list and board pages' JS; security-check.sh and internal/timing only time it: outside the freeze (D-1) |
| `POST issues/create` | internal | static/workshop-issues.js, static/workshop-health.js |
| `POST jobs/<name>/run` | internal | the jobs card (jobs_view.go) |
| `POST lead/answer` | internal | the lead chat page's question cards (ceo_question.go) |
| `POST lead/file` | internal | static/ceo-chat.js |
| `POST lead/image` | internal | static/ceo-chat.js |
| `POST lead/key` | internal | the lead chat page (ceo_chat.go) |
| `POST lead/send` | internal | static/ceo-chat.js, static/workshop-retro.js |
| `POST lead/spawn` | internal | templates/_project_actions.html |
| `GET memory.json` | internal | the memory page; agents use issue-cli memory (memory_view.go) |
| `GET metrics` | internal | the Metrics page; handleMetrics answers metrics.json too |
| `GET metrics.json` | internal | templates/metrics.html: outside the freeze (D-1) |
| `POST needs-you/approve` | internal | static/needs-you.js |
| `POST owner-checks/tick` | internal | static/owner-checks.js, static/yolo-review.js |
| `POST owner-steps/<id>` | internal | static/needs-you.js |
| `POST postmortem/<id>/decide` | internal | static/postmortem.js |
| `POST postmortems/default-after` | internal | the post-mortems page (postmortem_defaults.go) |
| `POST postmortems/defaults` | internal | the post-mortems page (postmortem_defaults.go) |
| `POST postmortems/mark` | internal | static/postmortems.js |
| `POST postmortems/undo` | internal | static/postmortems.js |
| `POST queue/<action>` | internal | static/crew-all.js |
| `POST retros/bug/<id>/status` | internal | static/workshop-retro.js |
| `POST retros/retro/<id>/status` | internal | static/workshop-retro.js |
| `POST retros/review` | internal | static/workshop-retro.js |
| `POST shelf/comment` | internal | the shelf reader (shelf_read.go) |
| `POST shelf/comment/resolve` | internal | the shelf reader (shelf_read.go) |
| `POST upload` | internal | the issue page's attachments |
| `GET yolo.json` | internal | static/yolo.js, static/workshop-yolo.js |
| `POST yolo/<action>` | internal | static/yolo.js, static/workshop-yolo.js |
| `POST yolo/review` | internal | static/yolo-review.js |
| `POST yolo/review/all` | internal | static/yolo-review.js |

## Edit in nvim

`POST /issue/<slug>/edit-in-nvim` launches a tmux + nvim session over the full markdown file — frontmatter and body — so keyboard-driven users can edit metadata (labels, priority, custom fields, body) without leaving the editor. The endpoint is fire-and-forget: it returns `{status: "launched", session, message}` once nvim is running, and the actual write-back happens asynchronously after the editor exits.

**Save path.** When nvim exits with code 0, a goroutine in `handlers_issue_mutate.go` runs:

1. Parse the temp file via `tracker.ParseIssue`. On parse error, the change is rejected.
2. Hash-check the on-disk file against the snapshot taken at launch time. If a sidebar save raced, the nvim write loses (existing behavior).
3. Persist via `tracker.RewriteIssueFile`, which holds `withIssueLock`, validates parseability again, and writes atomically through `writeFileAtomically`. The user's exact byte sequence is preserved — comment placement, key order, and blank lines all survive.

**Shutdown.** The save-on-exit goroutine runs through `s.bg` (`awaitBodyEdit`), and its `tmux wait-for` is bound to the shutdown context. If the server stops while nvim is open, the edit session is killed and the issue gets `edit-in-nvim aborted: server shut down; nvim session closed, changes discarded`. A write-back that has already started finishes within the grace period.

**Failure surfacing.** Each rejection path drops a comment on the issue with source `edit-in-nvim` (e.g. `edit-in-nvim aborted: invalid issue file: …`). Users discover failures on next page reload via the existing comments timeline — no polling endpoint or new toast plumbing.

**Trust model.** nvim is treated as a power-user free-form editor: every frontmatter field — including workflow-managed ones like `status`, `started_at`, `human_approval`, `number`, `repo` — can be changed. Bypassing workflow validators is the explicit point of the feature; users who want guarded edits should use the sidebar UI or `issue-cli set-meta` (which enforces `ProtectedFrontmatterFields`). The frontend (`templates/detail.html:editInNvim`) is unchanged; it shows a "launched" toast and walks away.
