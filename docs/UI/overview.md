---
title: "UI Overview"
order: 1
---

## Scope

The UI system covers HTML templates, CSS styling, and client-side JavaScript for all web views.

## Key Files

The viewer's code is the `internal/viewer` package: the `.go` files, `templates/` and `static/` named on this page are under `internal/viewer/` (the binary's `main` is `cmd/issue-viewer`).

- `templates/issues_wb.html` — the crate store, every issue (`issues_wb.go`; see [Crate store](#crate-store))
- `templates/company_floor.html` — the company floor (`company_floor.go`; see [The company floor](#the-company-floor))
- `templates/station_tab.html` — the station's Timeline and Evidence tabs (`?tab=timeline`, `?tab=evidence`; `station_tabs.go`, components in `templates/_workshop_station_tabs.html`): the timeline view is built by `timeline.go` on `internal/timeline`'s `Split` (`timeline_sources.go` reads its files; rules in [Workflow Stats](../workflow-stats.md#timeline-tab)), the evidence by `evidence.go`
- `templates/station.html` — the station (`/issue/<slug>`; `station.go`, components in `templates/_workshop_station.html`; see [Issue page tabs](#issue-page-tabs))
- `templates/graph.html` — workflow status graph
- `templates/crew.html` — the Crew page (Workshop Board L1, `/agents`): the org chart, stopped jobs, selected-agent panel (`crew.go`; components in `templates/_workshop_crew.html`, JS in `static/crew.js`)
- `templates/crew_all.html` — the Crew page across projects (`/crew`): a card per project with its CEO, department leads and live workers, memory and load at the top; signed in as the owner, Start a lead, Stop, Nudge, Tail, and Pause / Resume for auto-start and the queue, each asking first; Tail reads the pane with escapes and shows a dimmed suggestion in Claude Code's input box as `(greyed suggestion, not typed: …)` (`agentrun.MarkSuggestion`) (`crew_all.go`; components in `templates/_workshop_crew_all.html`, JS in `static/crew-all.js`; routes and rules in [Security](../API/security.md))
- `templates/canvas.html` — issues canvas: version columns × epic or system rows, pan and zoom (`handlers_canvas.go` builds it)
- `templates/docs_wb.html` — the docs reader (`docs_wb.go`)
- `templates/_sidebar.html` — the project sidebar on every project page (see [Navigation and theme](#navigation-and-theme)); `nav.go` lists the views
- `templates/_project_actions.html` — the project-action dispatch modal, included by the sidebar
- `templates/balance.html` — balance board (`handlers_balance.go`, board built by `tracker.BuildBalanceBoard`). Its sidebar entry shows only when `workbench.balance` is set
- `templates/report.html` — the project Status page, the Report (`report.go`, `handlers_status.go`; the model is `buildStatus` in `status.go`, the "waiting on you" rule is `attention.go`)
- `templates/page.html`, `templates/_status_tabs.html` — the frame around a project's own HTML page (`workbench.status_page` / `pages`), and the Project status / Built-in tabs (`handlers_pages.go`). See [Project pages](#project-pages)
- `templates/updates_wb.html`, `templates/updates_overview_wb.html` (`/updates` across projects; components `wb/upd-tally`, `wb/upd-project`, `wb/upd-note` in `_workshop_updates.html`) — the Updates tab and `/updates` (`updates.go`, `updates_wb.go`; the plan is `internal/workflowupgrade.BuildPlan`). See [Updates tab](#updates-tab)
- `templates/decisions_wb.html` — the decisions log (`decisions_wb.go`, index built by `tracker.BuildDecisionIndex`)
- `templates/systems_wb.html`, `templates/system_wb.html` — the systems index and system / family pages (`handlers_systems.go`, `systems_wb.go`, `system_wb.go`; the model is built in `systems.go`, the design doc panel in `docsections.go`). See [System pages](#system-pages)
- `templates/metrics.html` — Metrics view: guard metrics, knobs, branches (`handlers_metrics.go`; readers in `internal/tracker/metrics.go`, `knobs.go`, `branches.go`, `deps.go`)
- `static/style.css` — the classic pages' CSS: theme tokens for dark, Dracula and light, then the shared pieces; `static/style-<view>.css` each view, loaded after it in the order `css_bundles.go` lists (`{{stylesheets "style"}}`)
- `static/fonts/` — Archivo and JetBrains Mono (woff2, OFL), served by the viewer itself
- `internal/testids/` — every `data-testid` the templates carry (playtest targets), one file per page appending to `IDs`

## Navigation and theme

Every project page has the left sidebar from `templates/_sidebar.html`:

- **All projects** link and the **project block**: name, version (projects.yaml `version`) and open-issue count.
- **New issue** links to `/?new=1`, which opens the crate store's own dialog.
- **Views**: Status (with an amber count of what waits on the owner), Systems (when any issue has a `system`, or `workbench.systems` is set), Board (the hall, `/hall`), List, Balance (when `workbench.balance` is set), Metrics, Decisions, Updates (when the project's `workflow.yaml` is based on a bundled template, with an amber count of features to decide) and Docs, then a **More** group with Graph, Canvas, Agents, Retros, Stats and GitHub (when `supports_github` is set).
  - The current view has `aria-current="page"`.
  - More opens on load when the current view is in it; otherwise the browser remembers it open or closed (`localStorage` key `nav.more`).
- **N agents running**, linking to Agents. It is hidden at 0.
- A **screen panel** on the Metrics view (`withPanel` in `handlers_metrics.go`).
- **Actions** (Spawn lead and the `project_actions:` buttons) and the **theme swatches**, at the bottom.

Below 900px the sidebar stacks above the page. There is no phone menu yet. The Workshop Board pages have their own phone layout (one header row with a ☰ drawer, the YOLO band as one line, the company floor as a list of rooms): see [Workshop Board](workshop-board.md).

**Adding a view.** Add one entry to `navViews` in `nav.go` (key, label, path, `More`, optional `Show`), then start the template with:

```html
<body>
<div class="app">
{{template "sidebar" (sidebar .Prefix "<key>")}}
<div class="app-main">
  …the page…
</div>
</div>
</body>
```

The `sidebar` template func builds the `Nav` for the page's project, so page data only needs `Prefix`. A page with its own screen panel renders `sidebar-open`, the panel, then `sidebar-close`. `TestProjectPagesRenderSidebar` fails for a project page without the sidebar.

**Theme tokens.** `static/style.css` starts with the tokens. The dark default is the workbench look; Dracula and light set the same names under `[data-theme]`:

- surfaces: `--bg`, `--bg-sidebar`, `--bg-secondary` (cards), `--bg-tertiary` (hover), `--bg-active`
- lines: `--border`, `--border-subtle`
- text: `--text`, `--text-nav`, `--text-secondary`, `--text-link`, `--accent`
- four tones for chips and state: `--amber`, `--blue`, `--green`, `--red`, each with `-bg` and `-border`
- fonts: `--font-sans` (Archivo), `--font-mono` (JetBrains Mono)

Use the shared classes rather than new colours:

- `.page-head`, with `.page-title` and `.page-sub`
- `.label`
- `.chip`, plus `.chip-amber`, `.chip-blue`, `.chip-green` or `.chip-red`
- `.card`
- `.btn` and `.btn-primary`

Status colours stay per status (`statusColor`). A status chip tints its colour with `.status-chip` and `--c`.

Charts are inline SVG from `internal/chart`, drawn on the server: marks use `currentColor`, and a series class (`s-agent`, `s-waiting`, `s-idle`, `s-feature`, `s-bugfix`, `s-tweak`, `s-none`, …) maps to the theme's `--chart-*` token. Each chart has `role="img"`, an `aria-label`, a `<title>` per mark and a table view. The stats page is the first user; see [Workflow Stats: Stats page](../workflow-stats.md#stats-page).

## Views

| Route             | Template      | Description                                     |
|:------------------|:--------------|:------------------------------------------------|
| `/`               | `issues_wb.html` | The crate store, the hall's **Issues** tab: every issue as a crate on shelves by status. See [Crate store](#crate-store) |
| `/board`, `/workboard` | (redirect) | The hall, or with `?department=` that department's hall; an old `?classic=1` link too. See [Old board links](#old-board-links) |
| `/graph`          | `graph.html`  | Workflow DAG with stale highlighting             |
| `/agents`         | `crew.html` | Crew: the CEO, department leads, workers and how to reach them (see below) |
| `/crew` (across projects) | `crew_all.html` | Every project's leads and workers on one phone-width page, with the owner's Start / Stop / Nudge / Tail / Pause |
| `/canvas`         | `canvas.html` | Issues canvas: versions × epics (or systems), see [Issues canvas](#issues-canvas) |
| `/docs`           | `docs_wb.html` | Docs on the Workshop Board: the binder lists pages by folder, each named folder a fold, the one holding the open page open |
| `/issue/<slug>`   | `station.html`, `station_tab.html` | The station and its tabs: Station, Timeline (`?tab=timeline`, `&show=`), Evidence (`?tab=evidence`: is it proven?). An old `?classic=1` link opens the same. See [Issue page tabs](#issue-page-tabs) |
| `/stats`          | `stats_wb.html` | Hall stats on the Workshop Board (`stats_view_wb.go`, components in `_workshop_stats.html`). The dashboard: gauges (waiting on you, milestone, big files), trend lines from the health snapshots, where the time goes by status and group, issues done per week, drill-downs to the issues; options `range`, `group` (remembered per project by `static/workshop-stats.js`). The time tables, token-cost estimates and CLI usage are folded below. See [Workflow Stats: Stats page](../workflow-stats.md#stats-page) |
| `/stats` (top level, no `/p/<project>`) | `stats_overview_wb.html` | Every project compared from its health snapshots: one card each with waiting on you, cycle p50, rework share, issues done, lines of code, test ratio and big files, with sparklines; `range` (7/30/90 days) and `sort` links |
| `/telemetry` (top level) | `telemetry_wb.html` | Other installs' anonymous usage from a telemetry collector's store (`telemetry_view.go`, `telemetry_data:` in projects.yaml): installs per day, versions, most and least used commands, features, workflows, platforms, error rate per command; `range` links; honest empty states when unset or empty. See [CLI Usage Telemetry: The owner's view](../CLI/telemetry.md#the-owners-view) |
| `/balance`        | `balance.html` | `?system=` scopes it to one system's issues (the system pages link here). Typed balance notes grouped by metric (state chip, hypothesis / change / evidence / verdict, earlier notes), joint passes from `balance_pass:` issues with **Start pass** (the existing dispatch endpoint), free-text notes under Unsorted. Shown only with `workbench.balance`; otherwise its sidebar entry is hidden and the page explains how to turn it on. Reloads when `/hash` changes, like `/decisions` |
| `/systems`        | `systems_wb.html` | One card per system, most open first: summary and design doc (from `workbench.systems`), open / done counts, status bar, waiting-on-you count and family chips, plus a "No system" line. See [System pages](#system-pages) |
| `/systems/<System>[/<Family>]` | `system_wb.html` | One Workshop page per system or configured family. Unknown names get a 404 on the Systems page with a note. See [System pages](#system-pages) |
| `/health`         | `health_wb.html` | The Health view, right below Status in the sidebar (with the derived score beside it). See [Health view](#health-view) |
| `/status`         | `report.html` | Where the project stands: progress, work in flight, next steps, what waits on the owner, what shipped. See [Status page](#status-page) |
| `/status`         | `page.html`   | With `workbench.status_page`: the project's own page, with Project status / Built-in tabs. `?view=builtin` shows the Report with a **Project page | Report** switch on top. See [Project pages](#project-pages) |
| `/status.md`      | (text)        | The Status page as markdown (`text/markdown`), for pasting as a stand-up |
| `/status.json`    | (JSON)        | The Status model the frame posts to project pages (shape in [Workbench Files](../workbench-files.md#live-status-postmessage)) |
| `/pages/<n>`      | `page.html`   | The `n`th `workbench.pages` entry in the viewer frame; 404 when out of range |
| `/page-raw/<path>` | (file)       | A project page or one of its assets, sandboxed by CSP; only files under a configured page's folder |
| `/decisions`      | `decisions_wb.html` | Generated index of every `D-n` decision: how it was made, recording issue, citing issues, state (active / deferred / superseded / superseded · still cited). System and state chips (`?system=`, `?state=`). Draws the newest issue cards until 60 decisions are drawn (`decisionsDrawMax`); the rest of each day is one line with its counts, a link `?open=<YYYY-MM-DD>` (repeatable, `?open=all` draws every day) that workshop.js turns into a fetch of that day alone (`?part=<day>`) put in place, with the day kept in the URL. Header counts, pills, bars and hygiene are the whole log's. Refreshes live like every Workshop Board page |
| `/retros`        | `retro_wb.html` | The Retro sorting room: To sort and Processed retros (8 each and "+N older"; the show-all view `?all=1` pages each list 30 at a time, `to_sort_page=` / `processed_page=`, test ids `retro.list.range`, `.newer`, `.older`), and **Bugs** (`?view=bugs`, test ids `retro.bugs*`): tool bug reports linked to this project's issues, open / closed counts, a status filter (`?bug_status=`), Open / Fixed / Won't fix posting to `retros/bug/<file>/status`. The loop strip's Bugs step opens it |

| `/updates`        | `updates_wb.html` | Workflow features the project could adopt, with Decline, Re-open and Install with an agent. See [Updates tab](#updates-tab) |
| `/updates` (top level, no `/p/<project>`) | `updates_overview_wb.html` | Workflow updates on the Workshop Board: the Map › Workflow updates header with the Waiting count summed over every project, a tally (projects, stamped and behind, never scanned, to decide) and one card per project in its map colour (template stamp, state chip, to decide, record, newest proposal, **Open its updates**; a built-in or custom workflow says it has no catalog to compare). The map's *Workflow updates (N)* links here. Test ids `updates_overview.*`; session `global-screens` |
| `/metrics`        | `metrics.html` | Guard metrics, knobs and branch overlap, read from the project's files and git (see [Metrics view](#metrics-view)). `/metrics.json` returns the same data; `?sig=1` only the reload signature |

In projects whose `workflow.yaml` defines `types:` ([Types of Work](../Workflow/types.md)), the crate store and the hall's crates show the type, the store filters by it (`?type=`), `type` joins the default board card fields, `/graph?type=<t>` draws that type's path, and the detail sidebar has a **Type** select (`POST /p/<project>/issue/<slug>/type`; a `409` with `statuses` asks the human which status on the new path to move to). Without `types:` none of these controls render.

## Old board links

The classic board (`/board?classic=1`, drag-and-drop) and the workboard (`/workboard?classic=1`) are gone (ui/remove-the-classic-board-and-workboard-classic1, carrying out factory/workshop-board-new-ui-l0-l1-l2#D-3). `/board` and `/workboard` redirect to the hall, with or without `classic=1`; `?department=<name>` opens that department's hall when it has a workflow file, else Product's, which holds its issues. Other old query parameters are ignored. Canvas and Graph stay classic pages, reachable from More and by URL, not linked from any Workshop Board page; the graph takes `?department=`.

What the two pages did is elsewhere: filters, search, sort and New issue in the [crate store](#crate-store); status changes, dispatch and delete on the station; fields, badges, time in status, markers, epic line and stopped agent on the [hall's crates](#product-hall-drill-into-a-part); what waits on the owner in the [Needs you list](#needs-you-list); an issue whose status the workflow does not list, or that has none, on its shelf in the crate store. Not carried over: drag and drop, filters on the line, the layout toggle, column collapse, hide empty, quiet cards, image paste in the New issue form, the waiting-first order inside a column, the card legend, the Systems panel and [`board.columns`](../board-configuration.md#columns).

## Card markers

A crate on the hall and a row on a [system page](#system-pages) carry the issue's markers (`cardMarkers` in `markers.go`):

| Chip | Tone | When |
|:--|:--|:--|
| `approve <status> · 2 h` | amber | the next transition's approval is the only thing missing (`GateInfo.Ready` from `attention.go`); hidden while a playtest or check script is due |
| `playtest · 30 m` | amber | human-testing with a playtest session to judge |
| `run checks · 30 m` | amber | human-testing with a [guided check script](../patterns/guided-check-scripts.md) and no owner run (`Attention.ChecksDue`); the tooltip names `issue-cli check-script <slug>` |
| `question` | amber | the newest comment starts with `question:` |
| `blocked on <slug>` / `<slug> done` / `(not found)` | red / grey struck / red | `blocked_on` (see [Issue format](../issue-format.md)) |
| `needs revision[ · why]` | red | the `needs-revision` label or the `needs_revision` field |
| `parked · <reason>` | grey | status parked; the reason is the first line of `## Parked Record` |

A view that lists issues builds a `markerCtx` (`newMarkerCtxFor`) once per request. Test ids: `marker.<kind>`. The session `workboard-markers` (the `workboard` scenario) covers them on the hall.

## System pages

`/systems/<System>` joins one system's issues, families, design doc, decisions and balance notes on one read-only page. A family page, `/systems/<System>/<Family>`, is the same page scoped to an umbrella's children inside that system (ui/workbench-sidebar-and-system-pages D-1). The whole page is rebuilt from the repo files on each request, and it reloads when `/hash` changes.

- **Which systems.** A system is every distinct issue `system` value, matched case-insensitively, plus every key under `workbench.systems`. A project without the block still gets a page per system (D-2). Summary, design doc and families need the block, and an unconfigured page shows a hint naming `workbench.systems.<name>`.
- **Header.**
  - the summary;
  - chips: open / done counts (side statuses such as `obsolete` are counted separately), one chip per family (or the system's `umbrella`), and **N waiting on you**: this system's issue rows of the Needs you list (`needsYouIssueRows`, `waitingOnOwner` in `attention.go`);
  - links: the design doc, Board and List filtered by `?system=`, and the decisions count.
- **Issues.**
  - The status bar runs in workflow order without side statuses.
  - Chips are toned by position: the final status green, the first neutral, the first half blue, the second half amber.
  - Rows are ordered furthest along first, then by the newest status change. A system page shows 8 rows and a family page 30, with a footer counting the rest and linking to the list.
  - Each row carries the [marker chips](#card-markers) (waiting on you, blocked on, needs revision, parked).
- **Families and epics.** Configured families come first, with progress over their children in this system. Then come the epics that the system's issues name in `parent:` (with the whole-epic count when an epic spans systems), and finally the number of open issues in neither.
- **Design doc sections.** The doc is read from the project root and split on `## ` headings (frontmatter dropped, fences ignored). Each section is marked:
  - **stale** when it cites a `<slug>#D-n` that the decisions index marks replaced;
  - **changed / new / removed on branch** when an open branch (`tracker.OpenBranches`) edited it since its merge-base. The branch's copy is compared with the merge-base copy, not with main's, so an old branch that is behind main marks nothing;
  - **current** otherwise.

  Results are cached by branch head. Section names link to the heading ids that doc pages now render (goldmark `WithAutoHeadingID`). A doc that exists only on branches is reported as such.
- **Recent decisions.** The 3 newest indexed decisions of the members, with "All N" linking to `/decisions?system=`. When none are indexed but members keep free-form `## Decisions` sections, the panel points at `issue-cli decide`.
- **Balance notes.** Up to 3 open or unsorted `balance:` notes. They link to `/balance?system=` when the Balance view exists, and the panel is hidden without notes.
- **Guard metrics and knobs.** `systemMetricsPanels` (`handlers_metrics_panels.go`) builds them from the system's (or family's) `metrics:` / `knobs:` lists. They render through the `wb/guard-metrics` / `wb/knobs` components in `templates/_workshop_systems.html`, and are left out when the project has no metric or tuning source or the system lists none.

### The Workshop page (one system)

`/systems/<System>[/<Family>]` renders the Workshop Board version (`system_wb.go`, `templates/system_wb.html`, components in `templates/_workshop_systems.html`, styles in `static/workshop-system.css`, "L2: one system"). The model wraps `buildSystemPage` unchanged, so the content and its rules are the ones listed above. Drawn as `wb/*` components (no owner mockup; factory/system-detail-screen D-1, D-2):

- **Head.** The hall header with the Systems tab current, a `wb/trail` crumb (Systems › System › Family), the summary or the not-configured hint, the umbrella chip (red when the umbrella is missing), links (items waiting on you, all issues, the line, the design doc) and `wb/figures`: open, done, gates for you.
- **Workshop floor** (`wb/floor`). Every issue as a `wb/crate-dot` in the Systems index's states, with its legend, and a `wb/status-bar` per workflow status (side statuses counted in a note).
- **Issues.** The page's rows (8 on a system, 30 on a family, open first) as the crate store's `wb/crate-card`s: status, worker robot, waiting-on-you, CI and YOLO chips, epic progress and the remaining markers as tags; "+N more in the list" links to the list.
- **Families or epics** (`wb/families`, `wb/family-card`, `wb/epic-card`). Hidden on a family page and when there are none.
- **Recent decisions** (`wb/sys-decisions`). The 3 newest as the decisions log's `wb/decision-row` (no Confirm box here; it is on the log), "All N" to `/decisions?system=`.
- **Side.** The system's own code map (`codeIndex.codeMapOf`: the files its `paths:` match, or a Draft from the files its issues name; `shared` = another system owns it too), `wb/design-doc`, `wb/guard-metrics`, `wb/knobs` and balance notes (`wb/balance-note`). Each is hidden when it has no data.
- At 1000px and below the side moves under the main column.

Config, in `workflow.yaml`:

```yaml
workbench:
  systems:
    UI:
      summary: "Templates, views and client-side behaviour"
      design_doc: docs/UI/overview.md
      paths: [templates/, static/, "*_view.go"]
      families:
        Workbench:
          umbrella: ui/workbench-redesign-inbox-system-pages-balance-board-and-decisions-index
```

`issue-cli process schema` lists every key (`WorkbenchSystem`, `WorkbenchFamily`).

### The Systems page code map

The Workshop Systems page (`/p/<project>/systems`, `systems_wb.go`, components in `templates/_workshop_systems.html`) has a code map on the right: packages, their files, and the systems that own each file. Hotspots from the latest health snapshot are marked `hot`, and a file owned by several systems is marked `shared`.

- **Who owns a file.** A system with `paths:` owns the repository files its globs match (`tracker.MatchGlob`, the syntax `health.test_globs` uses: `**` any directories, a pattern without a slash matches the file name anywhere, `dir/` everything under it). Paths are relative to the repository root. The file list is `git ls-files --cached --others --exclude-standard`, so ignored folders such as `.worktrees/` never count. Without git it is a walk that skips dot-folders. A system without `paths:` owns the files its issues name.
- **Draft.** The map is marked **Draft** while any system on the page (an issue's `system` or a `workbench.systems` key) has no `paths:`, and its note names those systems. When every system has paths, the note says the map comes from `workbench.systems`. A hotspot nobody owns shows `?`, and its hover says why.
- **CODE row.** A workshop's row lists 3 of its files: the ones its issues name most first, then hotspots. "no file matches its paths" means a glob matches nothing (`issue-cli health lint --check paths` names it).
- **Unlock card.** A system missing from `workbench.systems` gets the "Unlock: workbench.systems" card. When every system is configured but some lack `paths:`, the card is "Unlock: a confirmed code map", and its message asks the CEO to draft the globs from the current map.

## Status page

`/p/<project>/status` is the first sidebar entry. It answers "where are we" without asking the lead. It is read-only, and everything comes from repo files. `buildStatus` (`status.go`) holds the rules and is tested without HTTP; the grouping and the caps are in `status_groups.go`.

`/status` opens the Report (`report.go`, the Workshop Board look; components in `templates/_workshop_report.html`), built from the same `StatusModel`. The classic Status page is gone: `?classic=1` opens the Report. The Report's side column carries the release flow as `wb/release` and `wb/ci` (`status.release_wait.*`, `status.ci.*`): Waiting for release (milestone readiness with a link to each open issue, the checks, Ready to cut or the release candidate with its cut, pick or publish step, Unreleased, Not pushed) and Local CI (state, blame, last runs boxes). Each is hidden when its part of the model is nil, the same rules as below. Under Where we are the **Epics** card (`wb/epics`, `WbEpics`, `report.epics`) is the `EpicsView` below: every open epic by area with the tabs, Version select, filter, "+N → later", "close?" and running chips. It opens on every version and the All tab, it is left out without open epics, and `static/workshop-report.js` remembers its tab, version, filter and folds under `report-epics:<project>` (a remembered fold, `details[data-fold]`, doesn't hold the minute refresh). Above them, on the engine project only, `wb/behind` (`build_behind.go`, `status.behind.*`) says when this viewer's build is behind the project's main: `installed <describe> · main is N commits ahead`, the `## Unreleased` entries the installed commit's changelog lacks, and `cd <repo> && make install` (shown, never run). It is hidden for a `dev` build, a describe git can't resolve, a build at main, and every other project; status.md carries it as `## Installed build behind main`.

**Layout.** Three count cards in a row (Waiting on you, Agents in the project, What's next), then a main column (bottleneck, Working on, Where we are, Epics, Shipped) beside a side column (build behind main, the queue, auto-start, Waiting for release, Local CI, deploys, Recently released, Code health, nightly, bench, To unlock). A card without data is left out.

**Code health card** (`report.health`, `healthCard` in `health_view.go`). Only shown with a health snapshot; it reads the newest one, however old. It holds:

- the derived score and the agent opinion, the weakest component with its measured value
- "N recommendations wait for you" (`report.health.recs`), linking to the Health view's review
- the snapshot's lint count (`report.health.lint`), linking to the Health view's Lint section; missing when the snapshot predates the lint family

**Privacy badges after the title** (`report.badge`, one for work files and one for code; green / amber / red / grey). `privacy_view.go` builds them; the `title` carries the full sentence ("Work files private: ai-workflow-engine-tracker, last backup 12m ago"), and a badge to set up has its To unlock item with the fix. The states are in [Workflow: Private work and code](../workflow.md#what-status-shows). All local (`git ls-files`, the tracker's git folder and sync file, the public branch's remote-tracking ref), cached a minute per project. The projects list shows the same two markers on each card (`projects.privacy.<kind>`), and the `/stats` overview a Privacy column (`stats.overview.privacy.<kind>`) and the counts under its title (`stats.overview.privacy`). `status.md` gets one line per badge after the summary line.

`status.md` gets a `## Health` section with the same facts, including `- Lint: 3 lint warnings · issue-cli --project <slug> health lint`, and `issue-cli health review --spawn` when the review is missing or old.

**Lists are capped** (the `cap…` constants in `status_groups.go`): the first rows, then the rest in a "+K more" that opens in place, without JS. Working on shows 6, epics per area 8, the release-wait open list 10, Unreleased 5.

- **Title** (`report.title`): the project, the privacy badges, the lead's state, Copy as markdown and `status.md`.
- **Where we are** (`report.where`, `MilestoneView`): the All issues bar, then a bar per version, the current milestone first (the version Waiting for release cuts, `pickMilestone`):
  - one bar split by status (`report.where.milestone`) with a legend of counts, and the open issues by area (`report.where.areas`)
  - further versions fold behind "+N more versions" (`report.where.more_versions`)
  - with no `version:` set, a locked note (`report.where.locked`) leading to the To unlock card
- **Epics** (`report.epics`, `EpicsView`): open epics grouped by **area**, the epic's `system` lower-cased (else its slug prefix, else `other`).
  - One panel per version that has epic children (`report.epics.panel.<version>`), then "all". A version's panel counts **only the children in that version** (D-3), so the area totals add up to the milestone's. The server renders every panel and hides all but one; the Version select swaps them.
  - Tabs: **Active** (an epic with a done child), **Not started**, **All** (the default), with counts per panel. Under Active an area with nothing started stays as a folded row, so the page still shows what exists.
  - The text filter matches area names, epic slugs and titles, and opens matching areas without saving that.
  - Area rows (`report.epics.area.<area>`) show a chevron, a bar, done/total and the epic count; areas with progress come first (most done first) and start open, the rest by size, folded. Inside, epics are furthest along first.
  - `status.md` shows the current panel: one line per active area with its epics (5), then the not-started areas on one line (8).
- **Shipped** (`report.shipped`): the last 7 days by system, 6 systems (`reportShippedRows`): each row the system's newest issue that reached the final status, its date and "+N more" into the crate store. **Full list** links the rest. `status.md` groups them by area (`ShippedArea`).
- **Recently released** (`report.released`): the newest 3 releases from the changelog (or git tags), each with its version, the date and the summary. Summaries render their inline markdown (bold, code, links; raw HTML dropped) as `Release.SummaryHTML`; `status.md` and `status.json` get plain text (`SummaryText`, clipped at 140). With none (`report.released.empty`): "No releases yet: vX.Y.0 will be the first", then a hint to point `workbench.changelog` at the changelog. The hint is left out when the `features:` record declines `status-changelog`.
- **Working on** (`report.active`, a row per issue `report.active.row.<slug>`):
  - every issue from in progress up to (not including) done: title, status, time in status and agent state from the agents model
  - the time is the stats sidecar's last transition into the status; without one it is the file's mtime, marked `≈`; a stale one is red
- **What's next** (`report.card.next`): the backlog and parked counts, and **Full plan** (`report.next.full`), the `## Next` section of the project lead's newest handoff note (`tracker.NewestHandoffNote`) as markdown, with slugs in code spans linked to their issues. `status.md` lists the backlog by priority and the parked issues with the first line of their `## Parked Record`.
- **Waiting on you** (`report.card.waiting`; the count is the length of `needsYouRows`), by kind, with a link to the Needs you page:
  - gates whose approval is the only unmet requirement (`WorkflowConfig.ReadyForApproval`, which skips `command_succeeds`)
  - human-testing issues with a playtest session (`issue: <slug>`) and no `-judge` run
  - human-testing issues with a guided check script (`# issue: <slug>`, in the worktree or the project) and no owner run record (`.agent-logs/checks/<name>/*-owner.txt`): "N to check"
  - issues whose newest comment starts with `question:`
  - issue-cli bug reports queued on this machine because `report-bug` found no engine project (`clibug.PendingCount`): one line naming the count and `issue-cli report-bug --send`, one more on the waiting count, and a line in `status.md`
  - a note counts gates whose checklist is still open
  - the sidebar's Status count is the same number
- **Local CI** (only with a `ci:` block; `ci_view.go`), in the side column:
  - a state chip (green, red, amber when CI can't run) and the one-liner `issue-cli ci status` prints
  - **Last runs:** the last 12 default-tier runs as boxes, oldest first (`status.ci.run.<sha>`, `data-state`), with a dashed box for a live run; each tooltip has the commit, result, age, duration and what failed; a red box with a kept log (`.ci/red/`) is a link to it (`/p/<project>/ci/log/<name>`, plain text, `handleCILog`)
  - **Last red log** (`status.ci.lastred`), green or red: a link "red at <sha> · <age> ago" to the newest kept red log (its path in the tooltip); `status.md` gets a `Last red log:` line under `Local CI:`
  - while red: the failing command and tests, the issues that landed since the last green run (and how many commits had no issue), the bugfix issue with `on_red: file_issue`, and the log tail in a `<details>`
  - red CI is the first entry under Waiting on you and adds one to the waiting count and the sidebar's Status number; `status.md` gets a `Local CI:` line, the tail while red, and the waiting entry
  - the same state gives the merged issues a red `ci-red` marker (`markers.go`, `ciMarkers`), which done crates get too
- **Waiting for release** (`release_wait.go`), in the side column:
  - **Milestone:** the lowest issue `version:` after the newest released version (the top `## vX.Y.Z` changelog heading, else the newest git tag). `0.53` and `v0.53.0` compare equal. Parked issues don't count, and a version with only parked issues is skipped. With no release yet, it is the lowest version with an open issue. It shows done/total, its open issues (furthest along first, with status and assignee), and a chip: amber `vX.Y.0 not ready` or green `ready to cut`.
  - **Checks** (`status.release_wait.check.<key>`, `data-ok`):
    - `issues`: every milestone issue done.
    - `ci`: only with a `ci:` block. Local CI is green and its green commit is the branch head, read from `.ci/state.json` (nothing re-runs). When it fails, a red second line says why (red since, head not tested yet, can't run, no run yet), with a link to the Local CI card. Once the milestone's release branch exists (and on a patch row) it reads `Local CI not red on main` instead (`ciNotRedCheck`): green at any commit passes, red, no run or an error fails; the candidate itself is read by `validated`.
    - `changelog`: only with a changelog. At least one entry under `## Unreleased`.
  - **Ready to cut vX.Y.0** (`status.release_wait.ready`), when every check passes: rename `## Unreleased` to `## vX.Y.0 — <today>` with a focus summary, then push with the owner's go-ahead.
  - **Release candidates** (`release_candidate.go`), only with `workbench.release_candidates: true` ([Roadmap: Cutting a release](../roadmap.md#cutting-a-release-candidate-soak-publish)). The card never shows Ready to cut vX.Y.0. Instead:
    - **Candidate** (`status.release_wait.candidate`), folded to one summary line (`.candidate.summary`: tag, cut age, merges since, ran by N of M, open reports, a red "not the candidate"); a click opens the rows (`.candidate.fold`, remembered like the card's other folds). The newest local tag `vX.Y.0-rc.N` (`git for-each-ref refs/tags/vX.Y.0-rc.*`, numeric order), when it was cut, and the commits after it that touch more than the changelog (`git rev-list --count <tag>..<head> -- . ':(exclude)<changelog>'`). Both calls are vars for tests.
    - **Check `soaked`:** nothing merged after the candidate but the changelog. When it fails, it says `N commits since rc.K: cut rc.K+1`. Once `release/vX.Y` exists (`issue-cli release cut`), the count is on that branch ("Nothing picked onto release/vX.Y after rc.K") and the hint adds `issue-cli release cut vX.Y.0`.
    - **Check `picked`:** only with the release branch. Every done milestone issue's commits are on it: the non-merge commits on main with a `Refs: <slug>` line in any paragraph (the set `release pick` picks; guided check script commits left out), by patch or by a branch commit's `(cherry picked from commit <sha>)` line (`privacy.UnpickedIssues`, through `gitUnpicked`, a var for tests). `main..work/<slug>` is read only for an issue with no such commit on main: a work branch that merged main carries other issues' commits, and its own commits dropped before the merge. When it fails it lists `issue-cli release pick <slugs>`.
    - **Not on release/v0.N, no Refs: line** (`status.release_wait.norefs`, on the patch row `status.release_wait.patch.norefs`; `.commit.<sha>` per commit): main's non-merge commits since the branch point that the branch lacks by patch or by a `(cherry picked from commit <sha>)` line and that carry no `Refs:` line, so `release pick <slug>` never finds them (`privacy.NoRefs`, through `gitNoRefs`, a var for tests). Commits that change only the changelog or guided check scripts are left out. Each shows its sha, subject and `issue-cli release pick <sha>`; status.md lists them under the row, `release.json` as `no_refs`, and `release publish --dry-run` prints them. Not a check: main also carries the next version's work.
    - **Guided check scripts on release/v0.N that main no longer has** (`status.release_wait.stray_checks`, on the patch row `status.release_wait.patch.stray_checks`): the `scripts/checks/` files on the release branch that main's tip lacks, by file name (`privacy.StrayChecks`, through `gitStrayChecks`, a var for tests). status.md lists them under the row, `release.json` as `stray_checks`, and `release publish --dry-run` prints them (read from git). Not a check.
    - **Check `validated`:** only with the release branch and a candidate (milestone and patch rows). `issue-cli release check vX.Y.Z` recorded a commit (git config `issue-cli-release.<branch>.validated`, `privacy.ValidatedTip`, a var for tests) that is the candidate tag's or the branch tip's. Fails with `not validated: issue-cli release check …` or `validated at <sha>, not at <tag>`. Like `soaked`, it never holds a cut: it waits for the candidate.
    - **Ready to cut release candidate …** (`status.release_wait.cut_rc`, chip `ready to cut vX.Y.0-rc.N`): every other check passes and there is no candidate yet, or merges came after the newest one. The steps: `issue-cli release cut vX.Y.0` (the branch and its worktree the first time, the rc tag, never pushed), install from the release worktree, restart, tell the other leads; fixes are picked onto the branch.
    - **Soaking** (`status.release_wait.publish`, chip `vX.Y.0-rc.N soaking`): a candidate with every check met. It says to publish only on the owner's ok, then, with `privacy.code: snapshots`, `cd <release worktree> && issue-cli release publish vX.Y.0`; otherwise rename `## Unreleased` and push.
    - **On the engine project** (`engine_project:`, else the project whose repo is the engine's; `Server.engine`), the card adds `status.release_wait.candidate.running`, which shows the viewer's own build and the newest issue-cli `ver` in any usage log, `data-stale` when either is not the tag. It also adds `.projects`: each configured project's calls on the exact tag from its `.agent-logs/telemetry.jsonl` (`telemetry.ScanVersion`), as Ran, Not yet or No usage log. `.reports` lists the open `cli-bug` issues whose body or report: comments carry `- issue-cli: vX.Y.0-rc.N…`, with the newest rc they were found in. `.fixed` lists those closed after the cut, whose fixes soak in the next candidate. The check `reports` passes when none is open.
    - **Silver badge:** while a candidate exists, the card shows `vX.Y.0-rc.N · release candidate · soaking <age>` in silver under its title (`status.rc_badge`): something is being tested, and for how long.
    - `status.md` puts the verdict on the milestone line and adds `- Candidate …`, `- Running: …`, `- Ran <tag>: …`, `- Open reports from candidates (N):` and `- Fixed since <tag>, soak in <next>: …`.
  - **Unreleased:** each top-level bullet under `## Unreleased` (wrapped lines joined, nested bullets left out, clipped at 140 characters), with a count. Hidden without a changelog, or when the changelog has no `## Unreleased` and there is no milestone.
  - **Not pushed:** commits on the branch (`ci.branch`, else the checked-out one) that aren't on its upstream, and the age of the newest. Hidden without an upstream (or when it is gone). It costs one `git for-each-ref` per render (`gitBranchState`, a var for tests).
  - **Folds:** the open list is headed "Open in 0.N · 20 · 1 in progress, 2 in design, …" and shows 10 rows, then "+K more" (`status.release_wait.open.more`); Unreleased shows 5, then "+K more". Unreleased lines render their inline markdown.
  - A row with no data is hidden; with nothing to show, the card is hidden. `status.md` gets a `## Waiting for release` block after the current milestone, with the verdict and reasons on the milestone line, the open list capped at 10 with `+K more: issue-cli list --version <v> --status open`.
- **Where releases come from:**
  - The changelog is `workbench.changelog` in `workflow.yaml` (relative to the project root), or `CHANGELOG.md` when that exists.
  - Without either, the page lists the newest 3 git tags.
  - This repo sets `workbench.changelog: cmd/issue-cli/CHANGELOG.md`.

**`status.md`** follows the page, for the lead and for pasting as a stand-up: the summary line, `## Waiting on you`, `## Working on`, `## Current milestone` (by status, open by area, the Local CI line) or `## Where we are`, `## Health`, `## Waiting for release`, `## Epics (<version>)`, `## Next`, `## Recently shipped: N in 7 days` (one line per area: newest 3 slugs, then `+K more (issue-cli list --status done --system <S>)`), `## Versions` (one line) and `## Recently released`. Every list stops at its cap (10 for Waiting on you, Working on and the open list) with "+K more" and, where one exists, the `issue-cli list` command for the rest.

**Copy as markdown** fetches `status.md` onto the clipboard and shows "✓ Copied" for 2 s. Without a clipboard (plain http on another host) it opens `status.md` instead.

## Health view

`/p/<project>/health` (`health_view.go`, `health_view_wb.go`, `templates/health_wb.html`) shows the derived health score and the agent opinion, from the health snapshots and `.health/opinions/` only. Every number and metric is in [Workbench files: Scores](../workbench-files.md#scores) and [The agent opinion](../workbench-files.md#the-agent-opinion).

- **Now:** two cards side by side (stacked on a phone).
  - **Derived health:** a 0–100 gauge, its 7- and 30-day change and the share of the weight it comes from. Under it, the component table: what each part measures and its good → bad range, the measured value, a sub-score bar and the weight; a part without data says why. Below it, the newest snapshot's family warnings (`health.warnings`), one line each with the family in mono: a glob that matched no file, say. Session `catalog-truth` checks it.
  - **Agent opinion:** the gauge, the review's age (amber with a clock after 7 days) and **Run review**. Run review POSTs `/health/review` and starts the review agent `review-<project>` headless, like `issue-cli health review --spawn`. Below come the assessment and the recommendations. Proposed ones have **File as issue** (`/health/recommendation/<R#>/file`) and **Dismiss** with an optional reason (`…/dismiss`). Filed ones link their issue. The owner's click is the decision recorded on the new issue (`how: viewer`).
- **Lint** (`health.lint`, `#lint`): `issue-cli health lint` run over workflow.yaml and the issues (`lint_view.go`), in the Measurement setup card. The run is kept per project for 30 seconds (`lintCache`): a reload inside that window reuses it, and the first request after it is served the last run while a new one is built in the background, so an edit shows by the next request. A scenario viewer (`ISSUE_VIEWER_READ_AFRESH=1`) keeps nothing and runs lint on every load. The row counts the warnings and gives the command. Each warning is one line (`health.lint.row`): check and where in mono, the message, and the fix in muted text. The first ones show, the rest fold (`health.lint.rest`), and past 50 a line counts the others (`health.lint.more`). The `lint` row in the component table scores the same count from the snapshot ([The lint family](../workbench-files.md#the-lint-family)). Session `health-lint` runs on `playtest/scenarios/lint`.
- **Trends** (`?range=7d|30d|90d|all`, one point per snapshot):
  - **Health scores:** both scores on a 0–100 axis.
  - **Unit tests: count vs runtime** and **End-to-end tests: count vs runtime:** each draws the count above and the wall time below, in two aligned panels on one time axis, count blue (`--chart-count`) and runtime orange (`--chart-runtime`). Never a second y-axis (D-6).
  - Without results for a kind the chart says how to get them.
- **Where to look:** the top 5 hotspots, longest functions, slowest tests and parts, and systems without a playtest.

After a POST the page shows a one-line flash (`health.flash`), an error in red. Test ids are `health.*` in `internal/testids`. Sessions:

- `health-view`: desktop and phone
- `health-layout`: 1440 px geometry, and Health below Status in the sidebar

They run on `playtest/scenarios/health`, whose `health.off: true` keeps the fixture snapshots the newest.

## Updates tab

`/p/<project>/updates` (`updates.go`, `updates_wb.go`, `templates/updates_wb.html`) shows the operator what `issue-cli workflow upgrade` would propose: catalog features the project's `workflow.yaml` (the file `Project.LoadWorkflow` reads) lacks and nobody declined. It is the only place upgrades surface: no `issue-cli` command and no lead nudges about them. The rules are in [Workflow: Upgrading workflow.yaml](../Workflow/overview.md#upgrading-workflowyaml).

- **Sidebar:** Updates after Decisions, with an amber count of what is undecided. Hidden for a built-in or `template: custom` workflow.
- **Delivery box:** the stamp → the bundled version with a state chip (`behind`, `N undecided` and `not recorded` amber, `up to date` green, `no stamp`). `not recorded` means nothing is left to propose but the file has features its record doesn't list (`issue-cli workflow scan`); the `/updates` overview uses the same states, the record's installed / declined counts, and the terminal command.
- **Category chips** (`?category=`) with counts.
- **Cards:** the first ones show, **Show all** (`?all=1`) the rest. Each shows the title, `id@version`, the category, and the entry's first sentence. **Details** unfolds What, Why, Where, Ask (the question), the snippet and Decline. An update to an installed feature is titled "Update: …" with the installed version.
- **Decline** and **Re-open** are form POSTs (`/updates/decline`, `/updates/reopen`, field `id`) that rewrite only the `features:` block, through the same writer as `workflow scan`. After a decline the flash offers **Undo** (re-open), and the row is marked "just now" in Declined.
- **Install with an agent** opens a panel in the card: what the agent will do, an optional answer to the entry's question, and **Start the agent** (`POST /updates/install`, fields `id`, `words`). It starts `agent-<project>-install-<id>` through the project-action dispatch in the project checkout. Its brief: read the entry, ask the question (or use the answer), adapt the snippet, `process workflow`, `workflow scan --installed <id>`, leave the stamp while others are undecided, show the diff, commit only when told. While that session runs, the card shows "installing", the attach command and a link to Agents, and no Decline.
- **Installed** ids as chips, and **Declined** rows with Re-open.
- Plans are cached per workflow file by mtime and size, so the sidebar count costs nothing on most pages.

Test ids are `upd.*` and `updates_overview.*` (and `projects.updates*`, `nav.tab.updates.count`). Session `updates` on `playtest/scenarios/updates` (a v0.36.0 development workflow with a record and ci): the install step fakes a live agent with a `cat` session, so nothing is launched.

## Project pages

With `workbench.status_page` or `workbench.pages` in `workflow.yaml`, the viewer shows the project's own HTML pages: config, sandbox rules and the postMessage shape are in [Workbench Files](../workbench-files.md#project-pages-status_page-pages).

- **Frame** (`page.html`): the sidebar, a header with the title, the page's path, its age and **Open raw**, then a full-height `<iframe>` (only the iframe scrolls). It is sandboxed without `allow-same-origin`, and the iframe gets a white background.
  - On `/status` the header also has the tabs (`status.tabs`); `status.html` shows the same tabs, Built-in selected, when `status_page` is set.
  - A missing file or a bad path shows the `page.missing` card in place of the iframe.
- **Sidebar:** `Nav.Pages` render as `.nav-sub` rows right after Status (`nav.page.<n>`); the active one is highlighted and Status is not.
- **Refresh:** the frame polls `/hash`. When its `pages` value changes, the frame reloads only the iframe and shows "· reloaded" (`page.source.reloaded`). When `hash` changes, it re-posts the status.
- **Origin guard:** `sameOriginOnly` (`origin.go`) answers 403 to any non-GET/HEAD request from another origin, `Origin: null` included, so a page may read but never write.

## Issues canvas

`/p/<project>/canvas` (**Canvas** under More in the sidebar, after Graph) is a read-only map of what each epic holds and what each version plans. `buildCanvas` in `handlers_canvas.go` holds every rule and is unit-tested without HTTP. The template only renders the view model.

- **Columns** are the distinct `version:` values, sorted as dotted numbers (0.2 before 0.10). Each header shows "done/total", side-status counts and a status-coloured bar.
- **The "no version" column** is hidden unless `?nover=1`, and the toolbar says how many issues it hides. When no issue has a version, the column is the only one and the toggle is disabled.
- **Closed statuses** are `tracker.IsClosedStatus`: the workflow's end (`done`, else the last status that isn't `optional: true`), anything listed after it (obsolete), and parked. Side statuses are left out of "done/total" and listed separately. Closed cards are dimmed. With `?done=collapse`, each cell folds them into a "✓ 17 done · 20 obsolete" chip; clicking the chip turns collapse off.
- **Rows** come from `?rows=`:
  - `epic` (the default) gives one row per epic. An epic is an issue with `type: epic` (EPIC), or one that another issue's `parent:` (or legacy `umbrella:`) points at (UMBRELLA).
    - The header shows status and a roll-up over all children, visible or not.
    - A sub-epic is listed after its parent, indented, with "↳ in <parent>".
    - An epic with no visible children shows one note across the row instead of cells, with a **Show no version** button when version hiding caused it.
    - "No epic" is the last row. A card whose `parent:` matches no issue lands there with an "unknown parent" marker.
    - Parent cycles list each epic once.
  - `system` gives one row per `system:`, with "No system" last. Epics appear as cards, and every card under an epic carries a **⧉ <epic>** badge.
- **Folding:** every lane, in both row modes, starts folded: the header shrinks to three lines (title on one line), and each cell shows a count per open status (coloured dot, workflow order) and one "✓ n" for closed cards instead of the cards.
  - A click anywhere on a lane head but its title link (or the ▸/▾ button) unfolds or folds it. **Expand all** / **Fold all** sit in the toolbar.
  - Open lanes go in `?open=<key>,<key>` (lane keys: epic slug, `no epic`, or the system) via `history.replaceState` and the toolbar's hidden `open` field, so a reload or a toolbar change keeps them. The server drops keys that match no lane.
  - The pan starts capturing the pointer only after it moves 4px, so a plain click reaches the head and a drag pans without folding.
- **Epic filter** (`?epic=<slug>`, epic rows only): the toolbar's **Epic** select lists every epic in lane order, sub-epics indented. Picking one shows its lane and its sub-epics, unfolded, without "No epic". Folding there is not written to the URL, and **All** brings every lane back folded.
- **Toolbar changes** submit through `submit()`, which leaves empty fields out of the URL.
- **Highlight** comes from `?hl=<epic slug>`, a row's Highlight button, or a card's badge. It rings the epic's cards and sorts them first, fades the rest, and shows a "Highlight ⧉ <epic> ×" chip.
  - Client-side changes are mirrored into the URL with `history.replaceState`, and `data-order` restores the original card order when the highlight is cleared.
  - `/canvas?hl=<slug>` opens with that epic highlighted.
- **Pan and zoom** come from `initPanZoom(viewport, world, controls)` in `canvas.html`: a CSS transform on the grid.
  - Drag the background or use the wheel to pan. Ctrl+wheel zooms around the pointer, and − / + step 10% between 20% and 200%. Fit scales the grid to the viewport width.
  - The function has no canvas-specific names, so another map view can reuse it.
  - Nothing is saved: the layout is always computed.
- **Parent lookup** is `epicParentSlug` (`parent:`, then `umbrella:`). Swap it for `tracker.ParentSlug` once the lead-engineer branch lands.
- **Test ids** are `canvas.*`: lanes are keyed by epic slug, `no_epic` or the system; columns and cells by version (`0_1`, `no_version`). The playtest sessions are `playtest/sessions/canvas-basics.yaml` (its steps click Expand all first), `canvas-fold.yaml` and `canvas-phone.yaml`, on the `canvas` scenario.

## Metrics view

`/p/<project>/metrics` is read-only over files the project writes and over git. The file formats, branch matching and overlap rules are in [Workbench Files](../workbench-files.md).

- **Sidebar entry:** "Metrics" after Balance when `workbench.metrics` or `workbench.tuning` is set. When any master metric is off it carries a red "N off" note, read from the metric files with no git call. A git project with neither key gets the entry as "Branches", with only the Branches tab. A project that has neither key nor git gets no entry.
- **Tabs** (`?tab=metrics|knobs|branches`, each with its own sidebar screen panel through `Nav.Panel`):
  - **Guard metrics** (panel: Sources):
    - OK / Near / Off counts;
    - the Master run card (file, date, commit, N, "N commits to … since this run") and the Branch runs card;
    - filters: `?system=`, `?group=`, `?only=off`, `?q=`;
    - the table: metric, system, target, master, branch values with their markers, verdict chip (✓ ok, ≈ near, ✗ off), n and probe;
    - a banner for file problems (no band, unreadable file).
  - **Knobs** (panel: Knob files):
    - filters: `?system=`, `?file=`, `?edited=1`, `?recent=1`, `?q=`;
    - one card per file with each knob's value, comment and last change;
    - a click on a row opens its history on master and the edits on open branches.
  - **Branches** (panel: Legend):
    - **Open branches:** branch, issue and status, or "no issue", or "base of N open branches"; base; commits ahead; files changed; depends on / decided by; hints with a fix command (a cited decision that was replaced; commits shared with no `depends_on`).
    - **Hot files:** `?hot=2` switches to two-branch files; `?shared=1` shows shared-commit and base overlap.
- **Station:** the Relations card lists **Depends on**, **Depended on by** and **Decided by** (with the decision's state), and the Fields card **Shared files** ("2 hot files with 2 other branches"). Each row shows only when it has something. `depends_on` is not repeated among the custom fields.
- **Balance board:** a metric group whose id is in the metric files shows its band and master value next to the heading.
- **Refresh:** the page polls `/hash` and `/metrics.json?sig=1` every 10 s and reloads when either changes: the issues, the metric or knob files (master and worktrees), or a branch head.
- **Cost:** a cold load runs about 1 s of git on rust-manager (11 branches) and a warm one about 0.2 s. Git calls time out after 5 s. Without git, the file values render and the other parts say "git not available for this project".

## Design Considerations

Building or moving a Workshop Board page: read [Workshop Board](workshop-board.md) first (rules, `wb/*` component catalog, CSS class names, the `?classic=1` checklist).

When working on UI changes:

- Templates use Go's `html/template` — changes require a server restart (assets are embedded)
- For work that launches local tools or editors, decide whether to reuse existing tmux/alacritty patterns
- Handlers must not block on local processes — use goroutines for async operations
- User feedback after actions (dispatch, approve, save) goes through the toast notification system on the board, and a status line beside the control on Workshop Board pages
- The dispatch modal (board ▶) answers a `409 waiting-on-gate` with a banner instead of steps (`gateBanner`, `dispatch.gate`): "Waiting on your approval for <status> … Nothing was started", an **Approve** link to `#approve-<status>` (`dispatch.gate.approve`) and **Dispatch anyway** (`dispatch.gate.force`), which re-posts with `force: true`. "Prompt sent" is hidden then. The station says the same under its dispatch buttons (`station.dispatch.steps`), with a link to the stamp. Balance's **Start pass** toasts the gate. See [Agent Dispatch](../agent-dispatch.md#waiting-on-a-gate)
- Status colours come from `statusColor` in `template_funcs.go`. Its map keys are in `canonicalStatusKey` form (lower case, spaces as hyphens), so `in-progress`, not `in progress`.
- Board card fields and columns are driven by `workflow.yaml` — see [Board Configuration](../board-configuration.md)
- Templates carry no inline `on…=` handlers and every inline `<script>` has `nonce="{{cspNonce}}"`. The page CSP allows nothing else (docs/API/security.md, "How the script CSP works"). An element binds an event with `data-click="{{onCall "fn" arg…}}"` (also `data-change`, `data-input`, `data-keydown`, `data-blur`; args `"$this"`, `"$event"`, `"$value"`), plus `data-stop` and `data-autosubmit`. `static/events.js` binds them.
- The station substitutes `<!-- data -->` markers in the rendered body with an inline data table (status dropdown + contenteditable comment + remove button). Markdown HTML comments require `goldmark/renderer/html.WithUnsafe()`, which is enabled in `internal/tracker/issue.go`. See [Per-issue Data Store](../data-store.md).

## Mockups in design

UI issues get mockups before the written design. The UI overlay in `workflow.yaml` adds a `## Mockups` section when an issue enters `in design`, and its boxes must be ticked before `backlog` (or before `in progress`, when the human approves starting straight from design).

1. Build the mockups as a Claude artifact: a Design canvas with one artboard per screen, or an HTML page for a single view or a comparison of options. Use real project data.
2. Link the artifact in frontmatter with `issue-cli set-meta <slug> --key mockups --value <url>`. It renders as a link in the detail sidebar.
3. Artifacts are private, so save the sources under `issues/attachments/<issue-name>/`.
4. Make screenshots with `tools/mockup-shots/shots.py issues/attachments/<issue-name>/` (Python Playwright; it drives Playwright's own browser, else the Chrome the playtest runner finds). It writes `<screen>.png` next to each source:
   - **Design artboards** (`*.dc.html`) need the claude.ai runtime, so they render through a small offline shim (`tools/mockup-shots/dc-shim.js`) covering `{{holes}}`, `<sc-for>`, `<sc-if>` and `renderVals()`. Each screen shows its initial state; event handlers are ignored.
   - **HTML pages** saved from an artifact have no `<!doctype>` or `<head>` (claude.ai adds them at publish time); the script adds them so the page doesn't render in quirks mode.
   - Captures are full height, wait for web fonts, and pin the colour scheme (`--scheme dark|light`, default dark). A page with a box that scrolls sideways (a board) is widened until nothing is cut off; `--width` sets the width yourself.
   - `--shot "<css>=<name>"` (repeatable) adds a close-up of one element as `<name>.png`; `--selector "<css>"` shoots every match as `<screen>-<n>.png`. Sticky and fixed bars are pinned in place for these so they don't cover the shot.
5. Under `## Mockups`, add one subsection per screen with its image (path relative to the issue file) and a description of the layout, regions, states and interactions, detailed enough to build from without opening the artifact.

Issues with no visible change write why under `## Mockups` and tick the boxes.

Images saved on an agent's worktree branch don't show on the board until that branch is merged, because the viewer reads `issues/attachments/` from the main checkout. For a screenshot that should show at once (a playtest shot, a before/after), use `issue-cli attach <slug> <file> --section "<name>"`: it saves into the main checkout's attachments folder and appends the link. Example: `ui/workbench-redesign-inbox-system-pages-balance-board-and-decisions-index`.

## Test ids and playtest sessions

A UI issue's manual checks are written as a playtest session (`playtest/sessions/<name>.yaml`). `make ux-test` runs the session in headless Chrome against a throwaway scenario board, and `make playtest` shows the owner the steps that need their judgement in an overlay. The full guide is [docs/patterns/playtest/web-app.md](../patterns/playtest/web-app.md).

- **Labelling elements:** an element a step points at gets a `data-testid`:
  - The id is `page.area.element`, lower snake case.
  - Dynamic segments use the `tid` template func: `data-testid="issues.shelf.{{tid .Status}}"`.
  - From JS, set it as `el.dataset.testid = 'detail.body.checkbox.' + i`.
- **The id list:** every id or pattern (`*` any one segment, `#` an index) goes in its page's file under `internal/testids/` (`sidebar.go`, `hall.go`, ...). `TestTemplateTestIDs` fails when that list and the ids the templates and `static/*.js` draw drift apart (an id a script only looks up in a selector doesn't count), and `make playtest-check` rejects session targets that aren't listed.
- **Containers:** label containers too (`nav.sidebar`, `issues.shelves`). A session's `layout_ignore` on a container waives a known layout bug inside it.
- **Known bug:** at phone width (390px) the classic pages' headers don't wrap. Sessions waive them with `layout_ignore`.

## Crate store

`/p/<project>/` (`issues_wb.go`, `templates/issues_wb.html`, components in `templates/_workshop_issues.html`) is the project's issue list as a Workshop Board page, the hall's **Issues** tab (`hall.tab.issues`, after Line in every hall header). No owner design yet: it was drafted from the design system and the Decisions page's layout (factory/issue-list-screen D-1, provisional).

- **Shelves** (`wb/shelf`, `issues.shelf.<status>`): one per status in `workflow.yaml` order, statuses the workflow doesn't know after them, done and parked last. Done and parked show the 10 most recently changed crates (`storeFolded`) and a "+N more in done" link to `?status=done`. Within a shelf, crates waiting on the owner come first, then those with a live worker.
- **Crate** (`wb/crate-card`, `issues.crate.<slug>`): the title links to the station (`/issue/<slug>`); the slug; system and type as pills that filter; the version; priority as a chip (critical and high red); labels as dashed pills that filter; the score when `scoring:` is on; the created date. A live worker draws its robot instead of the crate icon. Markers as on the hall: what waits on the owner (`gate · <status>`, `question`, `playtest to run`, `checks to run`; the crate is tinted), `CI` when blamed for red, `YOLO` when it passed a gate in YOLO.
- **Filters**: the query parameters (`status`, `system`, `priority`, `label`, `assignee` with `_claimed` / `_unclaimed`, `type`, `search`, `sort=score`), and `show=open|you|agent` for the quick pills All · Open · Waiting on you · Agent at work. Every applied filter is a pill with × (`filter.clear_<field>`); the search box keeps the others. `sort=score` (or `scoring.default_sort: score_desc`) turns the shelves into one list by score, each crate naming its status.
- **Side facets** (`bars.issues_<field>`): By system, By priority, By type (with `types:`), By assignee (plus Claimed / Unclaimed) and Labels, then By status and By version, the top 8 rows by count with the rest in a "+N more" fold, the applied value always listed. A row counts the issues the *other* filters leave, so it never promises crates that won't show; clicking applies it, clicking the lit row drops it.
- **Empty states**: no issues (`issues.empty`: how to create one) and no match (`issues.nomatch` with Clear).
- **New issue** (`issues.new`) opens the store's own dialog (`wb/create-issue`, test ids `issues.create.*`): title, system (preset from the store's system filter), status, type, priority, labels, and the body, which follows the chosen status's template until you type in it. Create posts to `/issues/create` and opens the new issue's station. `?new=1` opens it on load, `&status=<status>` presets the status. The sidebar's New issue on the remaining classic pages opens it too. `createOptions` (`handlers_list.go`) says which statuses it offers: every one before the queue status.

The page refreshes live like every Workshop Board page: `static/workshop.js` polls `/hash` every 4 s and reloads on a change, held while a field has focus, a dialog, a `details[data-hold]` or a shown `[data-hold-open]` form is open, or for 10 s after a click; a reload once a minute stays as the fallback. The CEO chat and edit pages are left out.

## Product hall: drill into a part

`/p/<project>/hall` (`hall.go`) draws workflow.yaml as the Product line. Each part of it opens a page of its own (`hall_part.go`, `templates/hall_part.html`, components in `templates/_workshop_hall_part.html`), with the Workshop header and the crumb Product hall › <part>. A station's page has **Edit** (below).

- **Station** (`hall.station.open`, the station's head; Done `hall.done.open` and Parking `hall.parking.open` when the workflow has `done` / `parked`) → `/hall/station/<status>`, the status in lower case with spaces as dashes. It lists every Product issue in the status as crates linking to their pages (no four-crate cap; Done lists every done issue), the status description and prompt (folded past 600 characters), the ways in and out with each action in words (`actionWords`: checks, approval, sections added, prompt given, fields set, fields asked), `*` edges as "any status", and the neighbour steps with no `transitions:` entry as implied. Each edge links to the station at its other end. **Overlays** lists every type and system that changes the status: its prompt or description, its edges (`replace: true` says "replaces the base edge"), and types whose `path:` skips it.
- **Gate** (`hall.gate`) → `/hall/gate/<status>`: the transitions that need the owner's approval to enter the status with everything else they check, the issues waiting at it and for how long, "barrier up" while YOLO is on, and the overlays' gating edges. A status no gate stands before is 404.
- **CI scanner** (`hall.ci`) → `/hall/ci`: green or red on the branch, last run, last green, red since, the failing command and failures, the `ci.run` commands by tier, what landed since green, the blamed issues, the log tail, and a link to the Status page for every run. 404 without a `ci:` block; before the first run it shows the commands and "no run yet".

- **A crate** (`hall.crate`, `wb/crate`; details in `hall_crate.go`) says what the issue is and how it stands. The tan box is the slug, with the robot and the `?`, `CI` and `YOLO` tags, and links to the hall with the crate picked (on a station's page, to the issue). Under it: the title (`hall.crate.title`); the score when `scoring:` is on (`hall.crate.score`) and the fields of `board.card_fields` (`hall.crate.field`); the time in status (`hall.crate.age`, amber past a day, never in the first status, parked or done); the card markers (`marker.<kind>`: approve, playtest, run checks, blocked on, needs revision, parked; a question or CI red already shown as a tag is not repeated); the epic line (`hall.crate.epic`); "agent stopped" when work started and no session runs (`hall.crate.stopped`). A done crate shows title, fields, score and CI red only.
- **Optional and global statuses** have dashed badges (`hall.station.optional`, `hall.station.global`) on the station's head, on Parking and on the station's page.

`issue-cli process transitions` ends with a line pointing at these pages, for agents to hand the owner.

### A department's hall

A department with its own workflow file (projects.yaml `departments: workflow:`, e.g. Marketing's `workflows/marketing.yaml`) has a hall of its own at `/p/<project>/hall?department=<name>` (`hall_scope.go`). Every hall page takes the same query (`/hall/station/<status>?department=…`, `/hall/gate/…`, the Edit form) and every link on it keeps it, so a Marketing station opens Marketing's stations, gates and Edit. It draws the department's file as the line with the department's issues only (Product's hall leaves them out, and holds every other issue: Product's, and those of a department without a workflow file); it has no CI scanner (`/hall/ci?department=…` is 404) and no Retro card, and shows Parking only when its file has `parked`. Done counts its issues finished in the last 7 days. An unknown department, or one that runs on Product's workflow, is 404 with the reason; a file that doesn't load shows its error as a banner (`hall.error`) in place of the line, with the switcher still there, and its stations and Edit answer the error.

- **Switcher** (`hall.switch`, `wb/hall-switch`): under the title, Product and each department with a workflow file as pills, the current one dark. Drawn only when the project has a department file, so a project without one sees no change.
- **Paths by type** (`hall.types`, a row `hall.type`, `wb/hall-types`): on every hall whose file has `types:`, each type (the default first, marked "default") with its path as status chips linking to their stations (`WorkflowConfig.ForType`, so a type's own overlay counts), an orange gate (`hall.type.gate`) before a step whose entry needs the owner's approval, and "only you, even in YOLO" when that gate is `owner_only:`.
- **Ways in:** the floor's department inspector has "Open its hall" (`floor.dept.hall`) under its line, and `issue-cli department show <dept>` prints `Workflow: <file> · its hall …: <url>`.

### Editing a station

**Edit** (`hall.part.edit`) on a station's page opens `/hall/station/<status>/edit` (`hall_edit.go`, `templates/hall_edit.html`, components in `templates/_workshop_hall_edit.html`, JS in `static/hall-edit.js`). It is shown only when the project has a workflow file (`workflow:` in projects.yaml, else a `workflow.yaml` where the viewer runs; `Project.WorkflowPath`). The editing is `internal/wfedit`.

- **The form:** the status's description and prompt; each base `transitions:` entry into and out of the station with its actions as rows (type and the fields that type reads; ↑ ↓ ✕, + Add action); on each way in, the switch **Your approval to enter <status>**, which adds or removes the edge's `require_human_approval`. Type and system overlay entries and `from: "*"` edges are listed under **Edited by hand** with their line. Statuses themselves (add, rename, reorder) and other top-level blocks are not editable here.
- **Preview** (`hall.edit.preview`) changes nothing on disk. It shows the unified diff of the file, the summary ("prompt edited, gate into testing removed"), how many issues sit in the station (they pick the change up on their next `issue-cli` call) and the file's other lint warnings. With YOLO on and a gate added or removed, it says YOLO's gate list changes. Only the edited `statuses:`/`transitions:` items are re-encoded and spliced into the file's own text, so comments, quoting and every other line stay byte for byte. The preview refuses (red, no Confirm) an unknown action type or validation rule, an approval for a status the file lacks, an empty rule, title, prompt or field, a new schema finding, and any text that doesn't read back as exactly the change. Actions the edge already had are not re-checked.
- **Confirm** (`hall.edit.confirm`) needs a reason (quoted in the commit). It greys out when the form changes after the preview. It writes the file and makes one commit on main in the repo holding it, touching only that file: `workflow(<file>): <status>: <summary>`, body `Owner: "<reason>"`. It refuses, with the fix, a file that changed since the form opened (409), a checkout not on main, an untracked file or one with uncommitted changes; if the commit fails the file goes back as it was. Then the station page says `Saved: … commit <sha> on main` (`hall.part.saved`).
- **A department file git does not track** (workflows/ in the engine's own repo): the form says "Not tracked by git" (`hall.edit.untracked`), has no reason box, and Confirm reads "write in place, no commit". Save (`wfedit.Write`) checks the hash, writes the file aside and renames it over (mode kept), reads it back and parses it, and puts the old text back if that fails; it never runs git, so nothing is committed or staged. The station page then says "Saved in place" (`?saved=in-place`). A tracked department file commits like Product's.
- **A gate kept on stays as the file has it**, `owner_only:` and `hint:` included; an `owner_only:` gate shows "only you, even in YOLO" beside its switch (`hall.edit.owner_only`). Changing `owner_only:` is done in the file.
- Agents have no command for this: only the owner edits gates.

## Issue page tabs

`/p/<project>/issue/<slug>` opens the station (`station.go`, the Workshop Board look; an old `?classic=1` link opens it too); its Timeline and Evidence tabs are the station's (`station_tabs.go`, components in `_workshop_station_tabs.html`, styles in `workshop-station-tabs.css`), under the same head as the Station tab. It has Rename, Edit in nvim and Delete… in the title's ⋯ More menu; the Fields card edits Status (through the `/transition` preview, and the approval with your words when the move needs it), Type (asking for a status when the new path lacks the current one), Priority, Assignee, Version and Labels, and lists GitHub, score, shared files, the CEO route, extra fields and, on an experiment that has no verdict yet, the **Cost preview** (what `experiment run` would spend, baseline reused or not: [Experiments](../workflow-stats.md#experiments)); the Agent card shows one primary (Open in tmux while the session runs, else Dispatch) and keeps the rest in its ⋯ More (the other agent, Send the prompt, the custom actions, the dispatch prompt); it dispatches to Claude or Codex, runs the workflow's custom actions, shows each step and a gate refusal with Dispatch anyway, and links the dispatch prompt; the brief, what you're approving since the last gate, mockups, relations and an epic's children by version have their cards; the Body card shows the body by `##` section with Expand all, clickable boxes and Edit, both guarded by the body hash (409 when the file changed), and `#body-<id>` opens a section.

On the station the owner's steps come first (playtest, guided checks, an open question), then the stamp: the gate's targets (under a handoff status also "I approve <status>, and then <next>", which queues the next approval; each approval into an optional status in its own fold, named by the transition's `cta_label` or "Divert to <status>", opened by its `#approve-<status>` link), the words box, **Stamp it** and **Send back for fixes**. Send back needs words. It posts them to `…/send-back`, which moves the issue back one status on its path, saves the words as a `rejected:` comment and tells the worker. The line under the buttons says "Sent back to <status>. Told <session>." or that no worker is live, then the page reloads. The stamp is never locked. While steps are open a note says so ("Steps 1–2 are still open: you can stamp ahead."). On the hall the message box starts empty when the page picks the issue itself; when you pick one it holds `<slug>: `, never approval words, so a stray Enter approves nothing. The stamp posts to the owner-only `…/approve`.

On the station's Body panel every block has a comment button; pressed, its thread opens under the block (add, Done / Reopen, Delete asks twice), and a section's row counts its open comments (`station_body.go`, `static/station-body.js`). Blocks are numbered as top-level elements in order; a `## ` heading is one. A comment whose block the body no longer has shows on the last block, with the block it was on; an empty body shows "No description provided." as block 0. The data table is drawn at `<!-- data -->`, or after the body when the issue has rows and no marker.

The tab strip is `wb/station-tabs` (`station.tab.station`, `.timeline`, `.evidence`), links without JS:

- **Station**: the default, and what any unknown `?tab=` opens. See [What the station reads](#what-the-station-reads).
- **Timeline** (`?tab=timeline`): where the issue's time went. Its label carries the total ("5h 0m", or "… so far" in flight). It is built only when this tab is open and has its own side column:
  - **Missing sources:** a pale yellow "Could not read N of 5 sources" box, when a source is missing.
  - **Where the time went:** the total, then agent working (with its rework), waiting on you, idle, rework loops and commits. Under them, a bar cut by time in blue (agent), orange (waiting), purple (rework) and grey (idle), with the statuses and clock ticks under it.
  - **Life by status:** one band per status, its header with the agent time (blue), waiting, idle and rework inside it, then its events, orange wait rows, grey idle rows and purple loop rows. The filters are links (`&show=you|commits|tests|cli`); **CLI calls** is the old Agent Timeline, with the workflow actions each transition saw.
  - **Side column:** Your part, Your words, Left open at done (done issues), CI after merge.

  The rules (what counts as waiting, idle and rework) are in [Workflow Stats](../workflow-stats.md#timeline-tab). It wraps to one column at phone width.
- **Evidence** (`?tab=evidence`): is it proven? See [The Evidence tab](#the-evidence-tab). Its label carries the count on every tab.

Each tab is a URL, so a lead or an agent can hand the owner a link: `issue-cli show` prints `Timeline: <url>?tab=timeline` and `Evidence: <url>?tab=evidence` (and `Brief: …`, the sentence the station leads with), and `issue-cli prove --list` ends with the Evidence link. Tab and filter links carry `aria-current="true"` (`page` stays the sidebar's). Test ids: `station.tabs`, `station.tab.*`, `evidence.*` (see the Evidence tab), `timeline.*` (`timeline.total`, `.working`, `.waiting`, `.idle`, `.rework`, `.commits`, `.bar`, `.filter.<key>`, `.band`, `.wait`, `.idlegap`, `.reworkloop`, `.folded`, `.cli.call`, `.cli.actions`, `.side.*`, `.missing`). The playtest session is `playtest/sessions/timeline-tab.yaml` on scenario `playtest/scenarios/timeline`.

## What the station reads

`IssueTab` in `issue_tab.go` is the station's model beside its timeline and proofs (`ui/issue-tab-brief-needs-you-bar-and-a-folded-body`): `buildIssueTab` reads nothing from disk; `readStation` (`station_tabs.go`) gathers its inputs: the Timeline's sources (`loadTimelineSources` and `buildTimeline`), `ownerAttention`, the board card's agent line (`cardAgents.footer`), `lastCliCall` and `epicProgress`, so every part says what the other views say.

- **What this is:** the brief (`tracker.Brief`, see [Issue File Format](../issue-format.md#the-brief)), then your words: the first decision quote on the issue that you said, then the newest `approval:` words, then the parent epic's first such quote ("epic D-n"). A quote with `how` "recorded by agent", or a "(Recommended)" pick, is not your words. The epic's progress follows.
- **The path** (`station.belt`): the type's path, with the time spent in each status (from the Timeline's bands). It marks "gate: you" on each status entered through an approval.
- **Your move** (`station.move`) shows the same items as Status's Needs you, with the same wait ("waiting 2m · since 12:31", "≈" when the time is the file's mtime). Beside the stamp sits the CEO's `issue-cli approve <slug> --to "…" --quote "…"` line (`station.ceo_command`). Quiet, it says who has the issue: working, with the last call; idle; stopped, queued, parked with its reason, done, or nobody. A gate whose checklist is still open, or one you approved that the agent has not moved through yet, adds one line.
  - **playtest:** the project's playtest command (`playtest_command:`, default `make playtest ISSUE=<slug>`) with **▶ Run playtest** (`station.move.run_playtest`) and Copy. ▶ Run playtest opens tmux window `playtest-<slug>`; the line under it (`station.move.playtest_result`) says it is running, then lists each judged step, and **Tick passed boxes** (`station.move.playtest_tick`) runs the report and reloads. The Evidence tab's Playtest card (`evidence.playtest.run`, `.result`, `.tick`) offers the same while the playtest is due; both are `static/playtest-run.js`. See [Run it from the page](../patterns/playtest/README.md#run-it-from-the-page-playtest_command-playtest_report). Session `run-playtest` on `playtest/scenarios/run-playtest`.
  - **checks:** the check script's command with **Run the checks** (`station.move.run_checks`).
  - **question:** the question and an answer box (`station.move.answer`). Answer posts the text as a block-0 comment, which clears the question.
- **What you're approving** (`station.approving`) covers what was recorded since the newest transition that passed your gate, else since the newest dispatch. Counters for sections, decisions, boxes (their ids), comments (their prefixes) and commits appear only when non-zero (`station.approving.count.<key>`). Then the last 10 Timeline events and status changes; refused dry runs are left out.
- **Mockups:** the first image under each `###` of `## Mockups`.
- **The body** (`station.fullbody`): one row per `##` section (`station.fullbody.section.<id>`, "Intro" before the first), with its box count and open comments. A muted line in the body index names the sections later transitions will add.

The cost is the Timeline's sources on every view, about 10–20 ms on this board. Playtest sessions: `issue-tab.yaml` and `issue-tab-phone.yaml` on `playtest/scenarios/issue-tab`.

## The Evidence tab

The tab answers "is it proven?" (`ui/evidence-tab-proof-shots-and-criteria`). `EvidenceTab` in `evidence.go` is its model: `buildEvidence` reads nothing from disk, and `loadEvidenceTab` gathers its inputs. It is built only on this tab. The report behind it is `proof.Collect`, the one `issue-cli prove --list` and the `criteria_proven` gate read (see [Proof Links](../Workflow/proof.md)), so the three never disagree.

**The label** (on every tab, `evidenceLabel`):
- green "n / n proven" when every criterion has a passing link;
- pale yellow (class `amber`) "p / n proven" when one is short and the gate covers the issue or any link exists;
- grey "n ticked · 0 linked" when there are criteria, no links, and the gate doesn't cover the issue;
- no count without Acceptance Criteria checkboxes.

An issue with no `created:` is dated by its first recorded transition or dispatch for the colour (the gate itself counts it as covered). Building the report costs at most about 40 ms on this repo's issues: test names are looked up in one `git grep`, and `internal/timeline` keeps parsed `results.yaml` files per process (path, size, mtime).

**Main column:**
- **Shots:** one card per playtest step a criterion links to, from the latest auto run that has the step and its shot file, in `<root>/.playtest/runs` or the issue's worktree. When no step proves a criterion, one card per step of each session's latest auto run that has a shot, and the header says so. A game's runs (Kestrel's schema) read the same; see [What the viewer reads](../patterns/playtest/README.md#what-the-viewer-reads).
  - Each card is tagged with the criteria it proves and its result. The first card is large.
  - The widest screen shows first, with chips that swap it (`evPickView`). A failed screen is shown instead, with its failing check. A phone screen shows at 390 px, top-aligned, and on a phone the large card opens on it.
  - A shot is looked up as `shots/<file>` next to its `results.yaml` (`.png`, then `.jpg` for a reduced run), then `<file>` beside it (a game's runner), so moved runs and old absolute paths both resolve. It is served by `/files/`, and a click opens the full page.
  - A linked step with no run shows "has no run yet". A step that ran without a shot (a judgement step) stays off the grid. The latest run's other steps are folded under "N other steps … prove no criterion".
- **Stills:** the images `issue-cli evidence add` saved in the issue's `<issues>/_evidence/<slug>/` (`tracker.ListEvidence`, dot and underscore files left out), by name, each with its step chip when the name starts with one (`TP3-…`), served by `/files/`. The card is left out when it has no image. Test ids `evidence.stills`, `evidence.still.#`.
- **Files:** the folder's other files (a CPU profile, a `pprof -top` capture), by name, each a row with its step chip, size and an **Open** link through `/files/`: a text file opens as text, anything else downloads. Left out when there are none. Test ids `evidence.files`, `evidence.file.#`. See [`evidence`](../CLI/overview.md#evidence).
- **Criteria → proof:** each criterion, every link's kind, ref and source (`prove`, `trailer <sha>`, `proves: in <session>`) and its check state, with the fix line under a failing one. Unproven rows are pale yellow: they wait on the agent, so not the owner's orange. Then stray links ("Unknown criterion AC9") and the ways to prove one. Not covered and unlinked: "ticked · no link" rows, with nothing guessed.
- **Change:** the first-parent, non-merge commits in the range the proof checks read (`proof.LogRange`), then files by area (the first folder, two for `internal/` and `cmd/`, `(root)` at the top) with + and −, and the lines added in test files (`proof.IsTestPath`).

**Side column:**
- **Verdict:** the status, the proven count, the merge sha and time (or the branch head while live), and CI after the merge. Then the newest `tests:` comment, said to be after or before the last code commit (docs-only commits don't count), and time from dispatch and waiting on you, as on the Timeline tab.
- **Playtest, per step:** while your playtest is due, ▶ Run playtest and the command it runs come first (see Needs you). Then each step's latest machine result and the screens it ran at. Your verdict comes from the latest judge run, else the newest `approval:` / `playtest:` comment naming the step, whose words are quoted.
- **How links are checked:** the key.
- **Watch:** `risk:` comments; "risk: none" reads as none.
- **Stale text:** past design, the body lines under an Open questions heading, or that start "Open question:", or that use pending or TBD as a value (`stale_text.go`).
  - Skipped: code, checkboxes, struck-through lines, lines citing a D-n or saying "answered", and the Decisions, Acceptance Criteria, Test Plan, Testing, Human Testing, Documentation and Shipping sections.
  - Each line shows "Likely answered by" the D-n or `Clarifications` bullet that shares at least 3 distinctive words, else "No decision matches".

Under 720 px the cards stack as Verdict, Shots, Criteria (rows, no table), Playtest, Change, Watch, Stale text, Key, with no sideways scroll.

Test ids: `evidence.label`, `evidence.tab`, `.missing`, `.empty`, `.shots`, `.shots.empty`, `.shots.other`, `.shot.<step>`, `.shot.vp.<viewport>`, `.criteria`, `.criterion.<id>`, `.link`, `.strays`, `.change`, `.change.area`, `.verdict`, `.playtest`, `.playtest.step.<id>`, `.key`, `.watch`, `.stale`, `.stale.line`. Sessions `evidence-tab` (with the Stats page's Disk use card) and `evidence-tab-phone` on scenario `playtest/scenarios/evidence-tab`.

## Checkbox clicks

The renderer (`tracker.newIssueMarkdown`) gives each task-list box in the body `data-line`, its 1-based line in the body (`Issue.BodyRaw`, from the goldmark parse). Only real task-list items get one: a `[ ]` in inline code, a code block or prose is not a box. The station enables the `input[data-line]` boxes in its body and numbers them `station.fullbody.box.#` in document order.

A click posts `{line, checked, base_body_hash}` to `POST /issue/<slug>/checkbox`. The server re-parses the body under the issue lock and flips only the box on that line (`tracker.ToggleIssueTaskBox`), so every other byte of the body stays. Until 2026-10-24 the page found "the nth `[ ]`" with a regex over the raw markdown, which also counted code and prose, and every box below a quoted `[ ]` saved the box above it.

- 409 when the body changed since the page loaded (the stale-body message below), or when the box is already in the asked state (the page showed something else).
- 400 when the line holds no task-list box.
- On any refusal the click is undone, the error shows in the Body card's status line, and a 409 reloads the page after it.
- A success returns `{body, body_hash}`; the page puts both on `station.fullbody.textarea` and the hash, so clicks in a row and a later editor Save start from the written body.

Session `checkbox-below-code` ticks a box below inline-code, prose and fenced `[ ]`.

## Stale body saves

The editor's **Save** on `/issue/<slug>` posts the whole body (`{"body": …}` to `POST /issue/<slug>`). An agent or the CLI may have written the file since the page loaded (a transition appending `## Documentation`, say), and posting the page's copy would erase that. So the page sends `base_body_hash`, the hash of the body it started from (`data-body-hash` on `station.fullbody`, `tracker.BodyHash`), as a checkbox click does:

- The server compares it with the file's body under the issue lock (`tracker.UpdateIssueFrontmatterIfBody`; `tracker.ToggleIssueTaskBox` for a click). When they differ it writes nothing and answers 409 with "This issue changed since the page loaded …", shown in the Body card's status line.
- A refused checkbox click is undone and the page reloads after the message. A refused Save keeps the text in the editor so it can be copied.
- A successful save returns `body_hash`; the page keeps it, so saves in a row keep saving.
- A body write without `base_body_hash` (a script, an older page) is applied as before.

## Needs you list

Every "N waiting on you" count leads to one list of what waits on the owner: `/p/<project>/needs-you`, and `/needs-you` across projects (one group per project, with its colour and a link to its own list). `needs_you.go` builds it. Both pages render the same components from `templates/_workshop_needs_you.html`: `wb/ny-switch` (the project switcher, across projects only), `wb/ny-bar`, `wb/ny-group` (its `Named` flag shows the project heading on the page across projects), `wb/ny-section`, `wb/ny-row`, `wb/ny-after`, `wb/ny-empty` and `wb/ny-confirm`.
- **One list, one count.** `needsYouRows` is the list: red CI, ready gates, partner stages, playtests and check scripts to run, open `question:` comments, clarify rounds, outputs to review (one row per department), failing connectors, due jobs, a nightly regression, post-mortems, decision challenges, expired hard decisions and unsent `issue-cli report-bug` reports (listed once across projects). Red CI comes first, then the oldest. The sidebar's Status count, every Workshop Board header (`map.waiting`), the map's lots, the company panel, the hall, the Report's Waiting on you card, `status.md`, the lead chat's Waiting on you, `/crew`, `/updates` and `/leads` are all its length (across projects the sum, with bug reports once: `needsYouTotal`). `TestNeedsYouEveryKindCountsEverywhere` holds a row of every kind and reads each page; `TestNoPageCountsWaitingOnOwnerItself` refuses `len(waitingOnOwner(` outside `needs_you.go`. A system's or family's chip is a slice of the issue rows (`needsYouIssueRows`), not a total. The lead chat's poll reuses its rows for 10 seconds (`liveWaitingTTL`).
- **How long a question waits.** A `question:` row's age counts from the question comment, not from the issue's status: whole days from one day on (`5 d`), hours under a day; a comment whose date doesn't parse keeps the status's age with its `≈`. Other rows count from the status (`questionOpenedAt`, `questionAge` in `needs_you.go`).
- **Where the counts link.** The header's "N waiting on you" goes to the project's list (the map's and All CEOs' go to `/needs-you`). The sidebar's amber Status number is its own link to the list, while the word Status still opens the Status page. The Report's Waiting on you card has **See all and approve**, its bottleneck's **Approve gates** opens the list when more than one gate waits, and the company panel has **See all and approve**. The map's Waiting on you panel and the CEO chat's Waiting band each have a See all link.
- **The remote home.** On the public name, `/` is this list across projects for a request the identity gate verified (`verifiedIdentity`, `handleProjectList`); `/?map=1` still opens the map, and loopback keeps the map at `/`. The page across projects has a switcher on top: a chip per project with its count (the length of its rows) to its own list, and Map. Every Map crumb and chip links `/?map=1` (`mapURL`), which is the map on loopback and on the public name.
- **Sections.** CI red, To approve, To test, To answer, Outputs to review, Other. Each row keeps its own action, in one tap where it can be: **Approve** and Review for a gate (one gate, no confirm), **▶ Run checks** (the station's `POST …/check-script`) and Check for check scripts, **▶ Play** (the station's `POST …/playtest`) and Open for a playtest, View status, Open shelf. A **question** row shows the question's text and **Reply** opens a box in the row; Send posts your comment (`POST …/issue/<slug>/comments`), so the newest comment is no longer a question. A **clarify** row lists up to 3 waiting questions with their options as buttons, the recommended one first, each with its cost; a tap posts that option to `POST …/issue/<slug>/clarify` (the Station's route, its owner check and change check) with the option's label marked "(tapped on Needs you)" as the words, so the decision never reads as typed words, and `from: needs-you`, so the comment says "on Needs you". More questions, or one without options, show **Answer on the station**. An expired hard **decision** row (To answer, `decisions_expiry.go`) has a date (today + 90 days), an optional words box, **Renew** (`POST …/decisions/<slug>/<D-n>/renew`) and **Let go** (`…/let-go`), both owner-only; the row says what happened. Every issue row also has **Chat** (the project's CEO chat).
- **Approving together.** Only ready gates (the approval is all the transition still needs) have a checkbox. **Select all ready (N)** and **Approve selected (N)** open one confirm listing each issue as `slug: from → to`, with one optional words box for the batch. **Approve all listed** posts each project's gates to its `POST …/needs-you/approve`. A row's own **Approve** stamps that one gate without the confirm. Each row then shows "Approved for <status> ✓" or why it was not stamped.
- **What a stamp writes.** It writes the station's record (`stampApproval`, shared with `POST /issue/<slug>/approve`): `human_approval`, the approval time in the stats sidecar, and the words as an `approval:` comment on each issue. Nothing moves and no agent session is messaged: the lead or the worker picks the stamp up. An issue already approved is skipped, never toggled off.
- **Playtests and YOLO.** With `playtest: agents` or `off` in workflow.yaml there are no playtest rows. While YOLO is on, the gates it passed show under **After the fact**, below the list and not counted. A row whose issue has a passed gate or an assumed answer has **Agree** (`POST …/yolo/review`, the review page's Agree: every passed gate and assumed answer of the issue; owner checks stay). Back to, which needs your words, stays on the review page.

Test ids are `needs_you.*`, and the sessions are `playtest/sessions/needs-you.yaml` (scenario `needs-you`) and `playtest/sessions/remote-home.yaml` (scenario `remote-home`: one row of each one-tap kind at 390px).

## Phone notifications

`/push` (`templates/push.html`, `push_view.go`, `static/push.js`) is the owner's page for Web Push: **This browser** (subscribed or not, Notify me here, Send a test, Stop on this browser), **Devices** (label and date; the one you're on is outlined, `push.js` finds it by hashing its own endpoint), a device the push service removed, and **Settings** (mute per project, quiet hours, the contact for the push services). Buttons and settings show only to the signed-in owner. **🔔 Notify my phone** on Needs you and a link on `/owner` lead there.

Every Workshop page's head (`wb/head`) links `/manifest.webmanifest` (`start_url: /needs-you`, standalone) with credentials and `/apple-touch-icon.png`, so "Add to Home Screen" gives a full-screen app on Needs you. `/sw.js` is served from the root (scope `/`): it shows the push, opens its link on a tap (focusing an open window on it), and re-subscribes on `pushsubscriptionchange`. It caches nothing.

Test ids are `push.*` (`internal/testids/push.go`); the sessions are `playtest/sessions/phone-notifications.yaml` and `phone-notifications-phone.yaml` (390px), on the `needs-you` scenario.

## Owner checks

`/p/<project>/owner-checks?epic=<slug>` (`owner_checks.go`, components `wb/oc-*` in `templates/_workshop_owner_checks.html`, JS `static/owner-checks.js`) gathers every box only the owner can tick under an epic: the epic itself and its children (`parent:`/`umbrella:`). Which boxes count is `proof.Report.OwnerWaiting()`, the set the YOLO queue and `issue-cli uncheck` use: criteria linked to a playtest judgement step, boxes whose id is a judgement step, boxes a guided check left to the owner, `## Human Testing` boxes and boxes marked `(owner)`.
- **Layout.** The Workshop header (Map › project › Owner checks), the title with the box count, an epic bar (a select of every epic with its child count plus "Every issue in the project", the epic's status, "open the epic ›", "N issues with an open owner box · M boxes"), then one card per issue with open owner boxes: title, slug, status and "Evidence tab ›", then one row per box: the tick square, the id and text, the orange reason chip, the playtest run line and the shot.
- **The shot.** It is the step whose id the reason names ("playtest judgement step TP3"), else a step whose id is the box id: the latest ux-test run with a shot of it, else the playtest run, widest view, through the Evidence tab's helpers. It links to the full image. No step: "No shot for this box · see the Evidence tab" (hidden at phone width).
- **No epic.** Without `epic` the page shows the epic cards to pick from; `epic=all` lists every issue (it reads every issue's proof, so it is slower). An unknown epic answers 404 with the picker.
- **The tick is the owner's.** The tick posts `{slug, id, text}` to `POST …/owner-checks/tick`. Only the viewer's own page in a browser passes (`fromOwnerBrowser`, as for adding a department); curl and agent sessions get 403 with the issue-trail question to ask instead. The box must still be the owner's, open, and worded as shown, or the row says why it was not ticked. A tick writes `- [x]` under the issue lock and an `owner-check:` comment by `owner`; a YOLO owner-check entry for that box is then settled ("ticked").
- **Where it is linked.** Needs you's title bar ("Owner checks under an epic ›"), the epic's close-out section, and the refusal `issue-cli uncheck`/`check-remove` gives an agent.

Test ids are `owner_checks.*` (each box `owner_checks.box.<slug>.<id>` with `.tick`, `.why`, `.msg`, `.shot`, `.noshot`), and the session is `playtest/sessions/owner-checks.yaml` (scenario `owner-checks`).

## Post-mortem actions

`/p/<project>/postmortems` (`postmortem_queue.go`, `templates/postmortems.html`, JS `static/postmortems.js`) gathers every open action of the post-mortems Needs you counts, so the owner answers copies of one lesson once, without opening each page.

- **Layout.** The Workshop header (Map › project › Post-mortem actions), the title with the count of open actions, a bar of place links with how many actions sit in groups of copies, how many answers cover them all ("3 answers cover all 5") and a link to the fixed ones, then one card per place, biggest first.
- **Groups.** A group of copies is one row: a chip ("5 say the same"), its newest action's title, and "from" with a link to every post-mortem it came from. Its copies fold under "The N copies", each a row with a checkbox, the action, its place and issue, and Open › to its post-mortem page. The place's other actions are one folded "N alone" group.
- **Ticked at the start.** Every copy of a group, so one answer covers it, and nothing in "alone". The foot's "all" box ticks or unticks every row.
- **Acting.** The foot's Agree (the one primary), Refuse and Overtaken act on the ticked rows and carry their count. The first click turns the button into "Confirm: …"; the second posts to `POST …/postmortems/mark` with the note. A tick or typing ends the waiting confirm. Agree applies the group's first ticked copy once (a memory, a one-file commit, an experiment) and ticks the others "as" it; in "alone" each ticked row is applied on its own. Each row shows its own outcome, and the page reloads when nothing failed. Overtaken takes a commit on main. A row that's no longer open fails alone.
- **Fixed already.** A card under the places lists the actions that need no answer: their `Fixed:` issue is done or commit is on main, or a memory has their words already ("fixed by <slug>", "known as m-…"). They aren't in the count, the rows or Needs you. A row whose linked issue is still open stays in its place with "fix underway: <slug> (<status>)".
- **Undoing.** The **Marked lately** card under the places lists the owner's marks of the last 7 days with their outcome lines, and shows on an empty queue too. Nothing starts ticked. Undo takes the same two clicks and posts to `POST …/postmortems/undo`; each row shows its own result, and a reopened action goes back to its place's card.
- **Defaults.** The bar's **Apply defaults to all N…** (rendered for the owner's signed-in browser) opens a confirm in the bar's place: how many are refused and how many name an open fix, that nothing is agreed or written elsewhere, the last retro sweep, the "older than" cut (both counts follow it), words, and Refuse N by default (`POST …/postmortems/defaults`). The folded **Default after** card sets the timed default (`POST …/postmortems/default-after`). A default run is one row under Marked lately with Undo all N, two clicks; its actions are folded below it. Rules: [The default](../workflow.md#post-mortem).
- **Only the owner.** Every act is the owner's browser (`fromOwner`, an O route); agents link fixes with `issue-cli postmortem fixed` instead.
- **Where it is linked.** Needs you's title bar, when a post-mortem row is listed; each post-mortem page's title bar; `issue-cli postmortem list` and `list --grouped`, which prints the same rows.

## Approving two steps at once

The stamp offers one move per approval-gated next step. When that step lands on a handoff status (`backlog`, `human-testing`) whose own next step also needs an approval, a second move, **I approve backlog, and then in progress**, approves both.
- It posts `{"status":"backlog","then":"in progress"}` to `POST /issue/<slug>/approve`, which writes `human_approval: backlog` plus `queued_approval: in progress` (see [Issue File Format](../issue-format.md#custom-fields)).
- The agent's tmux session gets one nudge naming both statuses.
- **Take the stamp back** clears both. Stamping it on an issue already approved for `backlog` only adds the queued approval.

## Approving with your words

The stamp has one **Your words** box (`approve_words.station`). It goes with whichever move you stamp.
- **Filled:** the request carries `words`, and the approve handler writes an `approval: "<words>" (viewer, <date>) → <status>` comment (source `app`). That is the same comment `issue-cli approve --quote` writes, and an approve-then names both statuses (`→ backlog, in progress`). The agent's nudge quotes the words in place of the canned line. The message says "with your words".
- **Empty, blank, or taking the stamp back:** no comment and the canned nudge.
- **Comment write fails:** the approval still stands (`words_error` in the response), and the message says the words were not saved.

The Timeline shows the words beside the approval (see [Timeline tab](../workflow-stats.md#timeline-tab)).

## The company floor

`/p/<project>/company` is the **floor** (factory/company-floor-v2-the-whole-company-on-one-screen-a-fixed-map-with-an-inspector-panel): the whole company on one screen, as a fixed plan with an inspector rail. An old `?classic=1` link opens it too.

- **The plan** (`floorPlan` in `company_floor.go`) is 1032px wide: HQ (250×330) and Product (760 wide, its line as a station strip) on row 1; groups as wings and departments as tiles from row 2, rows of at most 842px so the right-hand column stays free for roads. A group with more than two departments is a big wing on a row of its own, its rooms in rows of three. Sizes come only from the plan's shape (counts, depth, stations), never from what a room holds: tiles keep their size, a long line shows its first 17 stations and `+K`, and the overflow is in the inspector (`TestCompanyFloorTilesKeepPlanSize`). Roads between rooms are routed on the server around the tiles (`floorRoads`, `TestCompanyFloorRoadsAvoidTiles`).
- **The view** (`static/company-floor.js`) always scales the plan to fit the view as a CSS transform, again on every resize. There is no panning, zoom, minimap or 1–4 keys: the whole floor is on screen, so moving around added nothing (factory/company-floor-one-click-on-hq-or-the-ceo-opens-the-chat-no-moving-around-while-everything-fits-on-screen). If a later, bigger floor no longer fits, moving around can come back then. Level of detail follows the fit scale (`data-lod` and `--lod` on `floor.view`): far below 0.6 (names, numbers and the chat links only, the links shortened to "Chat →"; all grown with `--inv` to stay readable), compact below 1, normal (outputs) below 1.3, detail (goals and spend) above.
- **One click to a chat**: on HQ the CEO's robot row (`floor.hq.chat`, "Chat with the CEO →") opens `/p/<project>/lead`; each department tile, wing and sub-room has "Chat with the lead →" (the lead's name in its title) (`floor.dept.chat`, `floor.group.chat`, `floor.sub.chat`) to `/lead?dept=<key>`, also while the lead is not running (the chat page starts it). The same link is first in HQ's and every department's inspector (`floor.chat`). Clicking a room's name still opens its inspector.
- **The rail**: Waiting on you (the first rows of `needsYouRows`, the same list and count as every other waiting count, `TestCompanyFloorWaitingCount`), then the Room, After YOLO and Radio tabs, then the message box. Clicking a room's name picks it: its inspector shows (every goal, job, output, connector, handoff, spend and the room's actions, `TestCompanyFloorKeepsItsActions`), its tile gets a ring and the hash becomes `#room-<box>` (replaced, no history entry). `#dept-<key>` (Needs you, Check now), `?dept=`, `?added=` open that room; without JS, `:target` opens it (`TestCompanyFloorWithoutJSOpensOneRoom`, Chrome with scripts off). Below 900px the rail drops under the floor and the page scrolls.
- **Where the floor opens and how to link a room**: with no hash the floor opens on **Product**, not HQ (the server renders HQ's inspector `hidden` and Product's not; `land()` in `company-floor.js` keeps the open one). To open another room send the link `/p/<project>/company#room-<box>` (`#room-hq`, `#room-product`): checked at 390px, where `#room-hq` shows HQ's inspector full width. `static/workshop.js` polls `/hash` every 4 s and keeps the first answer as its baseline, so a change in the first 4 s after load does not reload the page.
- **The YOLO strip** (`wb/fl-yolo`, 34px) replaces the band on this page: since when, passed, the valves, "never passes: N" (the gates in its title), Extend and Turn off.

Components: `templates/_workshop_floor.html` (`wb/fl-*`), page `templates/company_floor.html`, styles in `static/workshop-floor.css` ("L1: the company floor"). Testids: `internal/testids/company_floor.go`. Playtest: `playtest/sessions/company-floor.yaml` (1440x900, 1280x800, 1024x700, with the `no_page_scroll` layout rule) and `phone-company-floor.yaml` on scenario `company-floor`; `company-floor-long.yaml` on scenario `company-floor-long` (a five-department wing, long titles, six goals, YOLO on) reads each kind of tile's computed size against the plan, checks with `inside` that the bottom row lies in the view at Fit, fits the 1330px-tall plan whole and finds the overflow in the inspector. `company-floor-lod.yaml` reads the level of detail at Fit on each viewport. At phone width the floor is scaled to about 0.35, so the rail's Rooms list (44px rows) is the way to a room.

## New department

The floor's **+ New department** plot (`newDeptTile` in `dept_add.go`) counts the bundled department templates the project hasn't added (`Template.Installed`), or says every one is added. The plot (`tile.new_department`) and the phone list's last row (`floor.list.new_dept`) are plain links to `…/departments/new`: with no `template=` that page is the picker (`dept_new.pick`, `wb/dept-new-pick`, its form `wb/new-dept-form`). The floor's plot is `overflow: hidden`, so a popover inside it would be clipped: keep it a link. The form GETs the preview page `templates/dept_new.html` (components in `_workshop_dept_new.html`), whose **Add** POSTs `…/departments/add`. After Add the company page shows `company.added` and outlines the new room (`WbRoomDept.Added`). The Updates page's department cards link to the same preview (`upd.dept.<key>.add`). Any viewer write to projects.yaml must re-read the project (`reloadProject`): the viewer loads projects.yaml once at start. Testids: `internal/testids/company.go`, `dept_new.go`. Playtest: `playtest/sessions/new-department.yaml`, `department-add-once.yaml`, `floor-new-department.yaml` and `phone-floor-new-department.yaml` on scenario `new-department`. See [Departments](../departments.md#templates).

## Connections

`companyConnections` (`connections_view.go`) is one row per line between two rooms: from → (HQ →) to, the kind, the open count. The floor draws them as **roads** (ui/roads-between-departments-the-map-shows-roads-with-work-moving-on-them-instead-of-dependency-lines). `companyRoads` (`roads_view.go`) folds the rows into `WbConnections.Roads`, one per pair of boxes: its open traffic per direction and kind (request, handoff, output, dependency, in the sender's colour), the rows it carries, `route` (`undeclared` when any traffic is off the declared routes, `quiet` when only unused declared edges), a label and a link to the drill-in in its busier direction. A request relayed via HQ travels two roads; a group's relay inside its own room stays one.

`floorRoads` (`company_floor.go`) routes each road through the plan's corridors, one per pair of tiles: a department in a wing takes its wing's road, so traffic inside one wing has none. A road (`floor.road`, title = its label) links to the drill-in, is marked when it is off the declared routes (`wb-fl-road--off`), carries a count, and moves its open traffic as **parcels** (`floorParcels`, `floor.parcel`: SVG `animateMotion` along the road from the sender's end; ● request, ▲ handoff, ■ output, ◆ dependency; up to 3 per flow, 1 on a dense floor, 60 a page; `TestFloorRoadsCarryParcels`). A quiet road has none. With `prefers-reduced-motion` the parcels are hidden and the counts stay. The legend names the shapes and links **All connections** (`floor.connections`), shown once the project has departments.

Room inspectors add `⇄ in N · out M`; the map's lot a `⇄ N` chip (`chip.connections`). The drill-in is `templates/connections.html` (from / to / kind tabs, a section per line, closed items in a fold); it lists every line, the ones inside a wing too. Testids: `internal/testids/company_floor.go`, `connections.go`. Playtest: `playtest/sessions/connections.yaml` on scenario `connections`, `roads.yaml` and `roads-still.yaml` (reduced motion) on `company-scale`. See [Departments](../departments.md#connections).

**At scale** (ui/the-map-at-scale-10-lots-and-nested-groups-stay-readable-and-fast). A floor with more than 3 departments and 8 or more lines is *dense* (`connDense`, `WbConnections.Dense`): one parcel per flow. Groups nest up to 3 deep (factory/nested-groups-a-group-inside-a-group-with-goals-rolling-up-and-the-map-drawing-it): `companyGroupRooms`, `mapDepartmentsOf` and `crewGroupColumns` build each level, a nested group is a sub-room with its departments as chips on the floor, and the map draws its building inside its group's (`wb/bld-group`, recursive). The map lot's skyline narrows every building, rooms at any depth, to fit the lot (`fitSkyline` in `map.go`). The render path parses each department's workflow once (`tracker.WorkflowMemo`), reuses the lot's issues and agents, reads what waits on the owner once and builds the rooms concurrently; `TestCompanyPageFastAtScale` keeps it under 150 ms, or 12× `/issues.json` on a slow machine. Playtest: `playtest/sessions/company-scale.yaml` on scenario `company-scale` (15 departments, three groups, 26 lines); Go tests load the same scenario with `scenarioProject` (`company_scale_test.go`).

## Radio

The **Radio** tab of the company floor's rail (`floor.tab.radio`, `#radio`; `TestCompanyFloorHasTheRadio`) is what the CEO and agents said:

- **The CEO's lines** come first, newest first: the paragraphs the CEO wrote in its tmux pane (tool calls left out), up to 8, while it runs. They have no time.
- **Comments** follow, newest first: `progress:` and `question:` comments (any case) on the project's issues from the last 7 days, up to 8. Each line shows the [author](../issue-format.md#comments) (else the comment's source), "on <issue>" linking to the issue, a `progress` or `question` chip and the age. The avatar is CEO for the CEO, the department's initial and L for a department lead, You for the owner, W for anyone else. Other comments (`approval:`, `dispatch:`, `ci:`, free text) stay off the Radio.
- Only issue files written to in the last 7 days are read. Workers' cross-session messages are not on disk and do not show.
- With neither, the Radio says what will show up there. The map's Radio tab is still a placeholder.

`radio.go` (`radioComments`) builds the comment lines; `company.go` adds them below `leadRadio`'s. Playtest: `playtest/sessions/radio-comments.yaml`.

## Crew

`/p/<project>/agents` is the **Crew** page, a Workshop Board page one level below the project (Map › project › Crew). It is reached from the header's working / idle / waiting-on-an-agent / waiting-on-you counts on every project page (waiting on you counts the agents at your gate or with a question, so the box adds up to the live agents the floor draws) (`WbHeader.CrewURL`), the **Crew →** link in the Company HQ room's foot, and the sidebar's Agents entry. It is server-rendered from the same `AgentsModel` as `agents.json` (`buildCrew` in `crew.go`) and refreshes live like the other Workshop Board pages; its summary says `live · tmux checked Ns ago`. No owner mockup exists: it is drafted from the design system (`factory/agents-screen` D-1, provisional).

- **Hero:** the number of live agents and a one-line verdict: how many live workers wait at a gate or with a question, and how many jobs stopped; "Nobody here waits on you" when none.
- **Org chart:** You → the CEO card (live, or *not running* with **Start the CEO**) → one column per department: Product first (run by the CEO, no lead card), then `departments:` in order, each with its lead's card (**Start the <dept> lead** posts to `lead/spawn?dept=`) and its live workers, those waiting on you first, then working, then idle.
- **`wb/crew-card`:** the robot in the agent's state, the session name, its state in words (the [agent states](#agent-states) below), the issue linking to its station, the status and the epic as pills, the last issue-cli call. The card links to `?agent=<session>`.
- **Stopped jobs** (dashed cards, with **Copy** `issue-cli dispatch <slug>`, the gate they are ready for and "retro not swept") and **Other sessions** (live `agent-*` / `lead-*` sessions not bound to an issue) are rows of their own, hidden when empty. With no live worker the page says so and shows the dispatch command.
- **Panel** (`?agent=<session>`): **Open in a terminal** (`POST agents/open`, its outcome in words), the attach command or, with `terminal: none`, the switch command, the issue and its status, **Approve the <gate> gate at the station →** (the station's approve, which has the words box; gates are not approved here, D-2), the last issue-cli command, the branch against main with its `git diff --stat` (one git call, for the selected agent only) and the issue's last 5 comments. A name that is unknown or not an `agent-*` / `lead-*` name shows the hint.

Playtest: `playtest/sessions/crew.yaml`.

## Agent states

`GET /p/<project>/agents.json` (the `AgentsModel` in `handlers_agents.go`) is who is working on what, built from `tmux ls`, the issues' `parent:` links and git; Crew, the hall's crates and the floor draw from it. Each open epic's children running and total are in it too. `GET /p/<project>/agents/detail?session=<name>&issue=<slug>` is one agent's last comments and its branch's `git diff --stat` against `main`.

Worker states:

- *working*: live session, nothing pending, an issue-cli call in the last 15 minutes (or no readable clilog);
- *idle*: live session, but its newest issue-cli call ended 15 minutes ago or more. The time is the newest call end (`ts + dur_ms`, see [the clilog](../CLI/telemetry.md#the-clilog)) across the agent's clilogs: `<workdir>/.agent-logs/<session>/<session>.clilog`, the assignee's, and the one in its worktree written before v0.54. Records naming another `--project` are skipped, because test runs in the agent's shell log fixture projects;
- *at gate*: the next transition needs a human approval not yet given (the gate's status is shown);
- *question*: the issue's newest comment starts with `question:`;
- *stopped*: no live session, but a worktree or an active status (`in progress` up to, not including, `done`). "retro not swept" is added when a retro for the issue is not yet processed or archived.

**Open in a terminal** (`POST /p/<project>/agents/open` `{"session"}`) runs the same attach as a dispatch re-attach (the project's `terminal`, or in `tmux_session` mode a `select-window` plus a terminal only when no client is attached). A session that already has a terminal attached never gets a second window: on i3 the window titled with the session name is focused (`focused`; the default i3 + alacritty terminal titles its windows that way), otherwise the panel says it is already open (`already-open`). With `terminal: none` nothing opens: in `tmux_session` mode the agent's window is selected (`selected`). The lead follows `lead_terminal:` instead of `terminal:`: unset or `none` gives that headless answer, and `tmux-window` adds (or leaves alone) its tab in `lead_window_session` ([Agent Dispatch](../agent-dispatch.md#lead-terminal)). The panel shows `Inside tmux: <switch_cmd> · From a shell: <attach_cmd>`; the attach command is prefixed `TMUX_TMPDIR=…` when the board runs on a private tmux server. Panes and messages are on the **CEO chat** page ([Agent Dispatch](../agent-dispatch.md#lead-chat)), for the project lead and department leads; workers are watched in tmux.

Spawn buttons POST `{}` to `/p/<project>/lead/spawn` and show the launch steps in a modal. It runs the same `agentrun.LeadSpec` as `issue-cli lead spawn`. A body naming an `epic` returns `422`: there is one lead per project.

The station's Fields card has a **CEO** row: the project lead, whether it is live, and the issue's epic.

## Project actions

The sidebar's **Actions** group has **Spawn lead** (`POST /p/<project>/lead/spawn`) on every project page, followed by one button per `project_actions:` entry. Each button POSTs to `POST /p/<project>/action/<id>` (handler `handleProjectAction` in `handlers_dispatch.go`), which dispatches a one-shot agent with no issue context — prompts template with `{{project}}` only. The dispatch result modal is `project-actions-modal` in `templates/_project_actions.html`. This mirrors the per-issue custom action buttons on the station, which come from `issue_actions:` (legacy alias: `actions:`). The sidebar reads the actions from the project's workflow (`Nav.ProjectActions`).

The Workshop Board has the same buttons on the company floor: HQ's room (`#room-hq`) has a **PROJECT ACTIONS** fold, one row per entry, left out when the workflow has none (`wb/fl-actions`). A row posts to the same `POST /p/<project>/action/<id>`, so whoever the classic sidebar refuses is refused here (`TestProjectActionRefusalsMatchTheClassicSidebar`). `static/project-actions.js` shows the launch in a dialog (`wb/action-dialog`): the steps, the tmux session and the prompt sent, or the server's own words when it refuses. The page does not reload while the dialog is open. Playtest: `project-actions` on scenario `project-actions`.

## The CEO chat on a phone

The CEO chat (`/p/<project>/lead`, `templates/_workshop_ceo.html`, `static/ceo-chat.js`) is built for the owner's phone too; the full behaviour is in [Agent Dispatch](../agent-dispatch.md#the-ceo-chat-on-a-phone).

- **≤640px:** the chat column is `calc(var(--ceo-vh) - var(--ceo-top))`, set from `visualViewport` by ceo-chat.js, so the box stays above the on-screen keyboard; `wb-ceo-kbd` on the column hides the band and the keys while typing. `wb-more-open` (the **More** toggle, `lead_chat.keys_more`) shows the controls marked `wb-ctl--more` and the mode switch; Interrupt and ↑ ↓ ↵ 1 2 3 always show.
- **Dictation:** `lead_chat.mic` and `lead_chat.mic_lang` are rendered `hidden` and shown by the script only when `SpeechRecognition` / `webkitSpeechRecognition` exists; `lead_chat.mic_state` is the listening line with the interim words.
- **Camera:** `lead_chat.camera` shows under `(pointer: coarse)` and clicks `lead_chat.camera_input` (`accept="image/*" capture="environment"`).
- **Switcher:** `lead_chat.switch` fetches `?part=switcher` into `lead_chat.switcher` (`wb/ceo-switcher`; rows `lead_chat.switcher.lead.<project>[.<dept>]`, state chips `wb/lead-state` with `data-state`). Esc, a tap outside or Close shuts it; each open reads again. The orange dot on Switch means another lead waits on you.
- **Playtests:** sessions `ceo-chat-phone-remote` (with the `keyboard`, `speech-recognition` and `no-speech-recognition` stubs) and `ceo-chat-switcher`.
