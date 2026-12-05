---
title: "Workshop Board"
order: 2
---

The Workshop Board is the viewer's new look: Map › Company › Hall › Station,
drawn as objects from a board game (thick outline, hard shadow, no gradients).
This page is what a worker needs before building or moving a Workshop Board
page: the rules, where the code and styles live, how to name a CSS class, what
to check when a page moves behind `?classic=1`, and every `wb/*` component. Its `.go` files, `templates/` and `static/` are under
`internal/viewer/`.

## Rules

- **Pages are built from `wb/*` components.** A new element is a new
  component in a `templates/_workshop*.html` file first, listed in that file's
  header comment and in the [catalog](#component-catalog) below. Look there
  before writing one: most things (chips, cards, empty states, folds, data
  tables, seg links) already exist.
- **English only.** The owner's own quotes stay as they wrote them.
- **Honest empty states.** When there is nothing to show, say what is missing
  and how to get it (`wb/empty`); never draw a fake or sample row.
- **No sidebar.** Workshop Board pages carry `wb/header` and its breadcrumb,
  not `_sidebar.html`. Workshop pages load the workshop stylesheets only
  (`{{stylesheets "workshop"}}` in `wb/head`), never the classic `style`
  ones.
- **Orange waits on the owner.** If something is orange, it waits on you;
  nothing else is orange. Yellow-black stripes mean YOLO only.
- **Classic pages.** A page that replaced a classic one keeps the old page at
  `?classic=1` until the Workshop page does everything the old one did; then
  the classic page goes and the Workshop page ignores the flag (the issue
  list, the company page, the agents canvas, Decisions, Updates, Health,
  Stats, Retros, Docs and Systems, the issue page with its Timeline and
  Evidence tabs, and the board and workboard, are gone:
  `TestRemovedClassicPagesAnswerTheWorkshopPage`,
  `TestStationTimelineAndEvidenceTabs`,
  `TestRemovedBoardsOpenTheDepartmentsHall`). A page born on the board
  has no `?classic=1`.
  What is still classic-only is listed, page by page, in the gap table of
  `ui/classic-page-gaps-move-what-still-lives-only-on-classic1-pages-into-the-workshop-board`
  (swept 2026-10-31): each row moved, sent to a child issue, or dropped
  with a decision. Before retiring a classic page, check its rows there;
  before adding to a classic page, add the Workshop half too.
- **Thumb-sized at phone width.** At 640px and below every button, link and
  key the owner acts with is at least 44px tall (square keys 44px wide). The
  rule lives in `static/workshop-phone-taps.css` ("phone width: tap
  targets"): add a new button class there, and give the page's phone
  session a `size: { target: …, min_height: 44 }` check (`phone-*.yaml`).
- **No sideways scroll at 390px.** The second phone block ("phone width:
  every page", `static/workshop-phone.css`) folds the header into one row (‹ up, the current crumb, the
  waiting count as "! N", ☰): a new header item goes inside
  `.wb-header-stats`, and the ☰ drawer (`map.drawer`, a checkbox and its
  label, no script) shows it with YOU and the view toggle. The hall's tabs
  (`hall.tabs`) stay out of the drawer: they are the hall's own navigation,
  one row under the header scrolling inside itself, reached with no tap.
  The company floor's own header (`wb/fl-header`) does the same with
  `.wb-fl-stats`. A
  table with value columns takes `wb-table--stack` and a `data-label` with
  the column name on each `td`, and becomes one card per row. Long text
  wraps, ellipsizes or scrolls inside its own box; never `overflow-x:
  hidden` on a page wrapper. A new page gets a step in a
  `phone-pages-*.yaml` session (inside_viewport at 390x844 fails on
  `scrollWidth`, naming the element that sticks out).
- **The title in the first screen.** At 390x844 a page's title sits in the
  top half (the "one screen" block, `static/workshop-phone-screen.css`, the last
  workshop part):
  the YOLO band is one 44px line (`wb/yolo-line`) that opens its card on a
  tap, and the company floor shows its rooms as a list (`wb/fl-list`)
  instead of the scaled plan. Nothing in that block changes a page above
  640px. A new page's h1 takes `data-testid="wb.title"` (or its own title
  id) and a phone step with `size: { target: wb.title, max_top: 422 }`:
  in `phone-fold.yaml`, or in a sibling session on the same scenario
  (`phone-fold-titles.yaml`) when the step belongs to another issue, since
  a session's step ids are its own issue's boxes.
- **One primary action.** Each card or row shows one primary action (a
  filled button: `wb-btn--you`, `--ink`, `--stamp`, `--youshadow`) and at
  most one other; the rest go under that card's ⋯ More menu, or on the
  detail they belong to (Updates' Decline sits inside Details). A disabled
  button is never the primary: the next action that works takes its place.
  The same action is reachable once per page. Not counted: Copy beside a
  command (`data-copy`), filters, tabs and view toggles (`aria-pressed`,
  `role=tab`), the header, and what is hidden (a closed menu, a closed
  form). The menu is markup, not a `wb/*` define (templates have no slots):

  ```html
  <details class="wb-menu" data-testid="<page>.<card>.menu">
    <summary class="wb-btn wb-btn--sm wb-menu-btn" aria-label="More on …">⋯ More</summary>
    <div class="wb-menu-list" role="menu">
      <button type="button" class="wb-btn" data-…>Moved action</button>
      <hr class="wb-menu-sep">
      <button type="button" class="wb-btn wb-menu-danger" data-…>Delete…</button>
    </div>
  </details>
  ```

  A moved button keeps its classes, `data-*` hooks and test id, so the
  page's script binds it as before; inside the list it draws as a menu item
  (40px, 44px at phone width). It opens with no script; `static/menu.js`
  (every page, from `wb/head`) closes it on a pick, Esc or a click outside.
  In a row use `⋯` alone. The guard is in the playtests: a
  `buttons: { max: N, within? }` check holds a page or card at its count,
  and the layout rule `one_primary` fails when two filled buttons share a
  parent (`buttons-*.yaml`, one session per page). The guarded pages and
  their counts, each measured one way: the `buttons` check on the page as
  its session opens it, on that session's scenario board, at 1440x900
  (2026-11-15; a session's `max` is that count, so one more action fails it):

  | Page | Session | Scenario | Count |
  |---|---|---|---|
  | Station | `buttons-station` | issue-tab | 7 |
  | Needs you | `buttons-needs-you` | needs-you | 11 |
  | CEO chat | `buttons-lead-chat` | leads | 6 |
  | Memory | `buttons-memory` | memory | 4 |
  | Updates | `buttons-updates` | updates | 2 per card (`within`) |
  | YOLO review | `buttons-yolo-review` | yolo-review | 9 |
  | Health | `buttons-health` | health | 6 |
  | Decisions | `buttons-decisions` | workbench | 13 |
  | Report | `buttons-report` | status | 3 |
  | Company | `buttons-company` | company-floor | 3 (1 at 390x844) |
  | Postmortems | `buttons-postmortems` | postmortems | 4 |

  The first four came down when the rule was written
  (`ui/fewer-buttons-one-primary-action-per-page-and-card-the-rest-under-more-the-rule-written-down-and-guarded`);
  its earlier figures (the CEO chat 19 → 8, Memory 7 → 5) were counted by
  hand and differ from the check's. A page that changes its actions on
  purpose updates its session's `max` and this row together.
- **Visual changes are the owner's call.** A worker shows a screenshot
  (`make shot URL=…`) and leaves an owner box; it never ticks it.

## Page facts that bite

What earlier workers learned the hard way (2026-10-31 retro sweep):

- **Workshop pages have one theme.** The workshop stylesheets have no theme switch:
  no `[data-theme]` blocks, no dark mode, no Dracula. The dark workbench,
  Dracula and light themes live in `static/style.css` and reach only the
  classic pages. An issue that asks for "all three themes" on a Workshop page
  asks for something the page cannot do yet: say so in the design and check
  the one theme.
- **Tokens go in CSS rules, never in an inline `style="{{.}}"`.**
  html/template filters a value it puts into a `style` attribute and
  replaces anything with `(`, `)`, `;`, `/` or quotes by `ZgotmplZ`, so
  `style="color:{{.}}"` with `var(--ink)` renders as `color:ZgotmplZ` and the
  colour is lost. Pass plain values only (`left:{{.Pos}}` with `40%`, a hex
  colour); for a token, add a modifier class whose rule in the page's
  `workshop-<view>.css` uses `var(--…)`.
- **A control that needs its script starts disabled.** A submit button or
  key that only works once `static/<page>.js` has wired it is rendered with
  `disabled` and the script enables it. Before the script runs (slow load, a
  script error, a playtest clicking early) the click then does nothing
  visible instead of posting a half-built form.
- **No random ids in text a playtest reads.** An id the server makes up per
  request (a nonce, a temp-file name, a generated key) stays in attributes
  and URLs, not in visible text: a session's `expect` reads text and fails
  on every run that draws a new one.
- **Every `wb-*` class a template names has a rule in a workshop stylesheet.** A
  class with no rule draws the element unstyled and fails a playtest's
  `styles_applied` check later (`wb-ny-sec--after` did).
  `TestWorkshopTemplateClassesHaveRules` (internal/viewer/workshop_guide_test.go) names each
  one with its template line. A class a script or a playtest selects by,
  with no rule on purpose, goes in its `wbHookClasses` with who reads it.
- **Which browser works on a Mac without Google Chrome.** The Playwright and chrome-devtools
  MCPs look for `/Applications/Google Chrome` and fail when it isn't installed.
  Use the repo's runner: `make shot URL=…` for one screenshot,
  `make ux-test S=<session>` for a session, `make serve SCENARIO=<name>` for
  a throwaway board to point them at. They find Playwright's Chrome for
  Testing under `~/Library/Caches/ms-playwright` themselves. For a saved
  mockup, `tools/mockup-shots/shots.py` runs with
  `uv run --with playwright tools/mockup-shots/shots.py <dir>`.

## Where things live

| What | Where |
|---|---|
| Components | `templates/_workshop.html` (shared) and one `templates/_workshop_<page>.html` per page; the header comment of each lists its components |
| Pages | `templates/<page>_wb.html`, `report.html`, `station.html`, `crew.html`… compose the components |
| View models | `workshop.go` (shared), `<page>_wb.go` or the page's Go file (named in the template's header) |
| Styles | `static/workshop.css` (tokens, header, layout, lots, right panel), then one `static/workshop-<view>.css` per page (`workshop-report.css`, `workshop-health.css`, `workshop-station.css`…), each under its `/* ---- <name> ---- */` banner. `css_bundles.go` lists them in cascade order; see [Stylesheets](#stylesheets) |
| Behaviour | `static/workshop.js` (shared), `static/<page>.js` |
| Test ids | `internal/testids/<page>.go`, one file per page; `TestTemplateTestIDs` keeps them in step with the templates |

`static/style*.css` also has a few `wb-*` classes (`wb-chip`, `wb-empty`,
`wb-panel`…): those belong to the classic workbench pages, which never load
the workshop stylesheets. Don't touch them for a Workshop page.

## Stylesheets

`static/style.css` and `static/workshop.css` were one file each; they are
split by view so branches that change different pages edit different files.
`internal/viewer/css_bundles.go` lists each bundle's parts in cascade order,
and a page's head writes `{{stylesheets "workshop"}}` (or `"style"`), one
`<link>` per part in that order, so the cascade is the one the single file
had. Every page loads every part of its bundle.

- A new page's rules go in its own `workshop-<view>.css`, added to the list
  where its rules should fall in the cascade (usually before the phone
  parts at the end, which override page rules at 640px and below).
- No file under `static/` is over 1000 lines
  (`TestCSSPartsListedAndShort`, which also fails on a CSS file no bundle
  lists). Split a part that grows past it, at a top-level rule.
- Each part closes every block it opens (`TestStylesheetsCloseEveryBlock`,
  `TestStyleCSSBracesBalanced`): a lost `}` no longer spills into the next
  part, but still swallows the rest of its own.
- The first part of each bundle holds the tokens (`:root`) every later part
  reads.

## CSS class names

Every Workshop page loads every workshop stylesheet, so a class
defined twice, in one part or in two, is a clash: the later rule wins on every page, not only the one
that wrote it. That is how the docs page title was drawn at 12.5px with an
ellipsis: the system page had defined its own `.wb-doc-title` further down.

- Search `static/workshop*.css` for a name before you use it. Generic names
  (`wb-ccard`, `wb-floor`, `wb-shelf`, `wb-h2`) are taken.
- A page's own classes carry the page in the name: `wb-sysdoc-title` on the
  system page, `upd-*` on Updates, `wb-crew-*` on Crew.
- A class shared by several pages (`wb-h2`, `wb-small`, `wb-cmd`,
  `wb-app--page`, `wb-h1--xl`) has one rule. Use it as it is, or add a
  modifier (`wb-h2--big`). Don't write a second rule for it.
- A class's rule sits in one banner block. A grouped selector
  (`.wb-a, .wb-b { … }`) may repeat a class only in the block that defines
  it. Rules inside `@media` are free to restate it.

`TestWorkshopCSSClassesDefinedOnce` (internal/viewer/workshop_guide_test.go) fails when a
`wb-*` class has two plain rules, or rules in two banner blocks, and names
both lines.

## Moving a page behind ?classic=1

When a Workshop page takes over a route, every test and playtest session that
opens the route for the old page breaks, on your branch and on every branch
that merges after you. Before you open the issue for review:

1. List what names the route: `issue-cli uses <route> --root .` (sessions,
   tests, templates, scripts, shell scripts, code; `<route>/` for the routes
   below it).
2. For each hit, decide: does it check the old page (point it at
   `<route>?classic=1`) or the thing the new page now does (port it to the
   new page's test ids)?
3. Port the old page's sessions with the page, or retire them in the same
   issue. Don't leave them for the next worker.
4. Links elsewhere that should open the old page (sidebar, classic
   tabs) get `?classic=1` too.
5. Run `make validate` and `make ux-test S=<session> ISSUE=<slug>` for every
   session you touched. `S=` alone filters by the branch's issue and says "no
   session matches".
6. Then run every session once: `make ux-test ISSUE=` (an empty `ISSUE=`
   runs them all; `mem-guard check` first, one run at a time). The grep in
   step 1 misses sessions that reach the page by a link: a workboard step
   clicked "more in the list" and landed on the moved list page, and
   updates TP8 and workflow-time TP4 stayed red on main after their pages
   moved because only the touched sessions ran. A red step is either a
   stale session (port it to the new ids, keeping every check it had) or a
   page that lost something (fix the page); say which in the commit.

## Removing a page

1. Compare what the two pages show, not only their actions: a part only the
   old page draws is a gap to fill first.
2. Size it in the design: `issue-cli uses <route> --root .`, the same for the
   routes below it (`<route>/`) and for the query (`'?classic=1'`), and
   `issue-cli uses <page>. --root .` for the page's test ids. Write the
   session and test counts into the design.
3. Port each session and test the list names, or retire it in this issue.
   Change the hits one by one: a blanket replace of `?classic=1` once changed
   another page's URL in the same file.
4. Remove the templates, handlers, scripts, test id list entries and the CSS
   rules only the removed markup used.
5. Run step 2's calls again: what is left is an old link that still redirects,
   or a miss.
6. Run every session once (step 6 above): a session that reaches the page by
   clicking a link names no route, so no list shows it.

## Component catalog

Every `{{define "wb/…"}}` in `templates/_workshop*.html`, by file.
`TestWorkshopCatalogMatchesDefines` (internal/viewer/workshop_guide_test.go) fails when a
component is missing here, listed under the wrong file, or listed but no
longer defined. Add the row when you add the component.

### templates/_workshop.html

| Component | What it draws | Data |
|---|---|---|
| `wb/head` | &lt;head&gt; links: fonts, styles | `page title (string)` |
| `wb/header` | brand, Map › Company › Hall, counters | `WbHeader` |
| `wb/crumbs` | the level breadcrumb | `[]WbCrumb` |
| `wb/crumb-up` | the phone's ‹: one level up | `[]WbCrumb` |
| `wb/robot` | one agent | `WbRobot` |
| `wb/robots` | a row of agents, "+N" past wbCrewMax | `WbCrew` |
| `wb/chip` | a pill | `WbChip` |
| `wb/chips` | a row of pills | `[]WbChip` |
| `wb/ceo` | the CEO robot with its latest line | `WbCEO` |
| `wb/progress` | a labelled bar | `*WbProgress` |
| `wb/bang` | the orange "!" with a count | `int` |
| `wb/skyline` | departments as buildings, plus a free lot | `[]WbBuilding` |
| `wb/bld-group` | a group's building, its rooms (and nested groups) inside | `WbBuilding` |
| `wb/lot` | a project on the map (L0) | `MapLot` |
| `wb/site` | a project not kicked off yet (L0) | `MapLot` |
| `wb/plan-card` | a blueprint card: something still to build | `WbPlanCard` |
| `wb/queue-card` | one thing waiting on the owner | `WbQueueCard` |
| `wb/side` | the right panel: Waiting on you + Radio | `[]WbQueueCard` |
| `wb/goal` | a goal in the header or a room | `WbGoal` |
| `wb/room-goals` | a room's goals as goal chips | `[]WbGoal` |
| `wb/shelf-link` | a room's way to its outputs shelf: in review, made this week | `WbShelfLink` |
| `wb/connectors` | a room's connectors (outside tools) with Check now | `*WbConnectors` |
| `wb/shelf-item` | one output on a shelf list | `WbShelfRow` |
| `wb/shelf-video` | a video output's player (`<video controls preload="metadata">` with its poster), on the reader and the Station | `WbShelfRow` |
| `wb/room-jobs` | a room's recurring jobs, last and next run | `[]WbJobLine` |
| `wb/room-spend` | a room's spend: tokens and estimated cost by week, its budget as "x of y", top issues (spend_view.go) | `*WbSpend` |
| `wb/week-report` | a group's latest week report: week, counts, plan or not, its file; or the command that writes one | `*WbWeekReport` |
| `wb/room-handoffs` | a room's handoffs: To forward, Asked, Inbox, each with its state chip (handoffs_view.go) | `*WbHandoffs` |
| `wb/handoff-list` | one list of a room's handoffs, at most 3 rows and +N more | `handoffListView` (`handoffList` func) |
| `wb/hq-shelf` | the shelf in HQ: in review across departments, the newest | `*WbHQShelf` |
| `wb/dept-lead` | a department's lead at its desk: Talk to it or spawn it | `WbDeptLead` |
| `wb/new-tile` | a dashed "+" tile still to build | `WbNewTile` |
| `wb/new-dept-form` | the template choice (radios, group, Preview): the picker page | `WbNewDeptTile` |
| `wb/queue-row` | a compact "waiting on you" row | `WbQueueCard` |
| `wb/radio` | what the CEO and agents said | `[]WbMessage` |
| `wb/message-box` | the box to message the CEO | `WbMessageBox` |
| `wb/crate` | an issue on the line, with its worker and what the classic card says | `WbCrate` |
| `wb/status-badges` | a status's optional and global badges | `WbHallStation` or `WbParking` |
| `wb/gate-card` | the owner's stamp between stations (L2) | `WbGateCard` |
| `wb/stamp-icon` | the stamp drawing | `none` |
| `wb/hall-station` | a station with its crates (L2) | `WbHallStation` |
| `wb/hall-stop` | a station or a gate | `WbHallStop` |
| `wb/done-station` | the end of the line | `WbDoneStation` |
| `wb/ci-scanner` | local CI on the line | `WbCIScanner` |
| `wb/parking` | parked issues and why | `WbParking` |
| `wb/hall-switch` | Product's and each department's workflow | `WbHallSwitch` |
| `wb/hall-types` | every type's path with its gates | `[]WbHallType` |
| `wb/agent-panel` | the selected issue and its worker | `WbAgentPanel` |
| `wb/numbers` | a titled list of figures | `WbNumbers` |
| `wb/conn-key` | the line swatch of one connection kind | `string` |
| `wb/parcel-key` | the legend's parcel of one kind of road traffic (request, handoff, output, dependency) | `string` |
| `wb/conn-item` | one request, output or dependency on /connections | `WbConnItem` |

### templates/_workshop_ceo.html

| Component | What it draws | Data |
|---|---|---|
| `wb/ceo-title` | the CEO, live, mode, view toggle, Open in tmux | `CEOTitle` |
| `wb/ceo-conv` | the conversation (turns, working line) | `CEOLive` |
| `wb/turn-you` | the owner's message | `CEOTurn` |
| `wb/turn-ceo` | the CEO's paragraphs and folded tools | `CEOTurn` |
| `wb/ceo-working` | the CEO at work, with Interrupt, or waiting on a permission prompt | `*CEOWorking` |
| `wb/ceo-terminal` | the raw pane | `CEOLive` |
| `wb/choice-card` | a menu the CEO waits on (a permission prompt in the conversation, others above the box) | `*CEOPrompt` |
| `wb/ceo-blocked` | a tool call the permission layer refused | `CEOBlocked` |
| `wb/ask-history` | an AskUserQuestion in the conversation | `*CEOQuestion` |
| `wb/ask-card` | the question widget on the pane, to answer | `CEOLive (.Pane.Ask)` |
| `wb/composer` | the message box | `CEOComposer` |
| `wb/session-controls` | the session's keys | `CEOChatPage` |
| `wb/ceo-side` | the right panel | `CEOLive` |
| `wb/waiting-band` | Waiting on you | `[]LeadWaiting` |
| `wb/ceo-questions` | the CEO's open questions | `[]CEOOpenQuestion` |
| `wb/ceo-workers` | the project's live workers | `[]CEOWorker` |
| `wb/ceo-live` | the polled parts, one &lt;template&gt; each | `CEOLive` |
| `wb/ceo-prompts` | the question or menu the session waits on | `CEOLive` |
| `wb/ceo-grid` | every CEO card on /leads, or the empty state | `[]LeadRow` |
| `wb/ceo-card` | one project's CEO on /leads | `LeadRow` |
| `wb/leads-dept` | one department lead on a /leads card | `LeadDeptRow` |
| `wb/lead-state` | a lead's state chip: working, waits on you, idle, couldn't read, not running | `string` |
| `wb/ceo-switcher` | the CEO chat's switcher sheet: every project's CEO and department leads with their state (`?part=switcher`) | `CEOSwitcher` |
| `wb/switch-lead` | one department lead in the switcher, its group's leads nested | `switchLead` |

### templates/_workshop_codemap.html

| Component | What it draws | Data |
|---|---|---|
| `wb/cm-lane` | one layer of the code map and its context boxes | `CodemapLane` |
| `wb/cm-context` | one context: name, package and line counts, its package chips (bold over 3k lines, a wavy underline when the package imports up a layer), the surface files that work in it | `CodemapContext` |
| `wb/cm-footprint` | `?files=` on the map: the contexts it works in and reaches, binaries, Watch, files not mapped | `*CodemapFootprint` |
| `wb/cm-matrix` | the imports between contexts, row imports column, upward cells red | `CodemapData` |
| `wb/cm-edges` | the imports that point up a layer (new or known leak, file:line) and the unmapped packages | `CodemapData` |

### templates/_workshop_crew.html

| Component | What it draws | Data |
|---|---|---|
| `wb/crew-card` | one agent: robot, name, state, issue | `WbCrewCard` |
| `wb/crew-column` | a department: its lead and its workers | `WbCrewColumn` |
| `wb/crew-row` | a titled row of cards (stopped, others) | `WbCrewRow` |
| `wb/crew-panel` | the selected agent: reach it, its issue | `*WbCrewPanel` |

### templates/_workshop_crew_all.html

| Component | What it draws | Data |
|---|---|---|
| `wb/crew-all-project` | one project's card on /crew: switches, leads, workers | `CrewProject` |
| `wb/crew-all-switch` | auto-start's or the queue's chip and its Pause / Resume | `*CrewSwitch` |
| `wb/crew-all-row` | one lead or worker with its actions | `CrewRow` |
| `wb/crew-all-sheets` | the confirm box and the Nudge and Tail sheets | none |

### templates/_workshop_decisions.html

| Component | What it draws | Data |
|---|---|---|
| `wb/stat-big` | a big number with its label | `WbStat` |
| `wb/summary-box` | a one-line verdict in a box | `WbSummaryBox` |
| `wb/filter-pill` | a filter as a link | `WbFilterPill` |
| `wb/search-bar` | a GET search box with filter pills | `WbSearchBar` |
| `wb/day-label` | a day across the log | `string` |
| `wb/you-quote` | the owner's words, with the YOU face | `string` |
| `wb/decision-alone` | "no words from you" / provisional: Confirm (records your words) / Question it (to the CEO) | `WbDecisionRow` |
| `wb/decision-row` | one D-n line | `WbDecisionRow` |
| `wb/decision-day` | a day: its cards, then its fold (one line when no card is drawn); also `?part=<day>`'s whole answer | `WbDecisionDay` |
| `wb/decision-fold` | a day's cards not drawn, as a link with their counts | `WbDecisionFold` |
| `wb/decision-thread` | one issue's decisions on a day | `WbDecisionThread` |
| `wb/bars` | a titled list of bars; rows in `More` fold under "+N more" | `WbBars` |
| `wb/count-bar` | one bar of `wb/bars` (label, track, count) | `WbCountBar` |
| `wb/command-card` | a titled note with the command to run | `WbCommandCard` |

### templates/_workshop_dept_new.html

| Component | What it draws | Data |
|---|---|---|
| `wb/dept-new-files` | the files adding a department writes or keeps | `DeptNewPlan` |
| `wb/dept-new-plan` | the preview of adding a department, with its groups' children | `DeptNewData` |
| `wb/dept-new-pick` | the picker page: the template choice when no template is asked (the floor's New department links here) | `DeptNewData` |
| `wb/dept-new-refused` | why a department can't be added, and the way back | `DeptNewData` |

### templates/_workshop_docs.html

| Component | What it draws | Data |
|---|---|---|
| `wb/binder` | the list of documents, by folder | `WbBinder` |
| `wb/binder-item` | one document in the binder | `WbBinderItem` |
| `wb/doc-head` | kind, system, date, title and lead | `*WbDoc` |
| `wb/guard-rule` | the guard rule callout | `string` |
| `wb/doc-sections` | chips linking to the "## " sections | `[]WbDocSection` |
| `wb/doc-body` | the rendered Markdown | `template.HTML` |
| `wb/side-label` | a small caps label over a side block | `string` |
| `wb/doc-guards` | the code a document guards | `*WbDocSide` |
| `wb/freshness` | how long ago it changed, as a bar | `WbFreshness` |
| `wb/doc-citer` | an issue or decision tied to the doc | `WbDocCiter` |
| `wb/doc-agents` | issues and decisions tied to the doc | `*WbDocSide` |
| `wb/doc-edit` | Edit in nvim | `string (POST URL)` |

### templates/_workshop_floor.html

| Component | What it draws | Data |
|---|---|---|
| `wb/fl-header` | one header row: crumbs, goal chips, counts | `FloorData` |
| `wb/fl-yolo` | the 34px YOLO strip (and the YOLO script's hook) | `WbYOLO` |
| `wb/fl-tile` | one room on the plan (HQ, Product, dept, wing, plot) | `FloorTile` |
| `wb/fl-stations` | a line as a fixed strip | `FloorTile` |
| `wb/fl-sub` | a department or nested group inside a wing | `FloorSub` |
| `wb/fl-roads` | corridors and connection roads under the tiles, with their moving parcels | `FloorPlan` |
| `wb/fl-rail` | Waiting on you, the Room, After YOLO and Radio tabs, the message box | `FloorData` |
| `wb/fl-insp` | one room in the rail | `FloorInspector` |
| `wb/fl-num` | one of a tile's three numbers | `FloorNum` |
| `wb/fl-goals` | a tile's goals as bars (detail level) | `[]WbGoal` |
| `wb/fl-list` | the floor on a phone: one row per room | `[]FloorListRow` |
| `wb/fl-actions` | the project's one-shot agent buttons (`project_actions`), a fold in HQ's room | `[]WbProjectAction` |
| `wb/action-dialog` | what a project action did: steps, session, prompt, or the refusal | `none` |

### templates/_workshop_hall_edit.html

| Component | What it draws | Data |
|---|---|---|
| `wb/edit-row` | one action row: type and its fields | `HallEditRow` |
| `wb/edit-edge` | one edge: gate switch and its rows | `HallEditEdge` |
| `wb/edit-preview` | the diff, its checks, Confirm | `HallEditData` |

### templates/_workshop_hall_part.html

| Component | What it draws | Data |
|---|---|---|
| `wb/part-edge` | one transition | `WbPartEdge` |
| `wb/part-edges` | transitions as rows, with actions | `[]WbPartEdge` |
| `wb/part-overlays` | the types and systems that change it | `[]WbPartOverlay` |
| `wb/part-prompt` | the status description and prompt | `HallPartData` |
| `wb/part-station` | the station opened | `HallPartData` |
| `wb/part-gate` | the gate opened | `HallPartData` |
| `wb/part-ci` | the CI scanner opened | `WbPartCI` |

### templates/_workshop_health.html

| Component | What it draws | Data |
|---|---|---|
| `wb/hall-tabs` | the hall's view toggle: Line \| Report \| Health | `*WbHallTabs` |
| `wb/health-range` | the 7 / 30 / 90 days / All toggle | `[]statsOption` |
| `wb/health-score` | "Score from measurements" | `WbHealthScore` |
| `wb/weight-bar` | the score's weight, a segment per sensor | `WbWeightBar` |
| `wb/health-hint` | the shortest way to (more of) a score | `*WbHealthHint` |
| `wb/give-agent` | hand a task to the CEO (lead/send) | `WbGiveAgent` |
| `wb/health-opinion` | "Agent opinion": the review agent and score | `WbHealthOpinion` |
| `wb/health-recs` | the review's proposed recommendations | `WbHealthOpinion` |
| `wb/health-rec` | a proposed recommendation: file or dismiss | `WbHealthRec` |
| `wb/copy-cmd` | a command with a Copy button | `string` |
| `wb/sensor-group` | a group of sensors (Code, Tests) | `WbSensorGroup` |
| `wb/sensor` | one sensor on its good → bad scale | `WbSensor` |
| `wb/look-list` | a ranked list with bars | `WbLookList` |
| `wb/refactor` | file a refactor issue for a file on both lists | `*WbRefactor` |
| `wb/trend-card` | a trend chart, or locked with what it lacks | `WbTrendCard` |
| `wb/health-setup` | "Measurement setup": warnings and lint | `WbHealthSetup` |
| `wb/lint-row` | one lint finding with its fix | `lint.Finding` |
| `wb/health-departments` | the departments family per department: on track, goals, outputs, jobs, handoffs (`#departments`) | `DeptHealth` |

### templates/_workshop_hq_report.html

| Component | What it draws | Data |
|---|---|---|
| `wb/hqr-box` | one box's section: a fold whose summary is the headline | `HQRBox` |
| `wb/hqr-headline` | the dot, the box's name and its headline parts | `HQRBox` |
| `wb/hqr-rows` | the detail: labelled rows of lines, or the empty line | `HQRBox` |

### templates/_workshop_issues.html

| Component | What it draws | Data |
|---|---|---|
| `wb/shelf-label` | a shelf's status label | `string` |
| `wb/crate-icon` | the crate drawing | `none` |
| `wb/crate-card` | one issue as a crate card | `WbCrateCard` |
| `wb/shelf` | one status's shelf of crate cards, "+N more" | `WbShelf` |
| `wb/create-issue` | the New issue dialog: title, system, status, type, priority, labels, body from the status's template; posts to /issues/create | `WbCreateIssue` |

### templates/_workshop_needs_you.html

| Component | What it draws | Data |
|---|---|---|
| `wb/ny-switch` | the project switcher across projects: a chip per project with its count, and Map | `NeedsYouData` |
| `wb/ny-bar` | Select all ready and Approve selected | `NeedsYouData` |
| `wb/ny-group` | one project's sections | `NeedsYouGroup` |
| `wb/ny-section` | one kind of row: To approve, To test, … | `NeedsYouSection` |
| `wb/ny-row` | one item waiting on you, its one-tap actions (Approve, clarify options, Reply, Open, Chat) | `WbQueueCard` |
| `wb/ny-after` | YOLO's after-the-fact queue: counts, oldest age, Review all, at most 8 rows, Agree on each | `NeedsYouGroup` |
| `wb/ny-empty` | nothing is waiting | `none` |
| `wb/ny-confirm` | the Approve dialog | `none` |

### templates/_workshop_owner_checks.html

| Component | What it draws | Data |
|---|---|---|
| `wb/oc-epic-bar` | the epic select, its status and counts | `OwnerChecksData` |
| `wb/oc-pick` | the epic cards to pick from | `OwnerChecksData` |
| `wb/oc-issue` | one issue's open owner boxes | `OwnerChecksIssue` |
| `wb/oc-box` | one box: tick, text, why, shot | `OwnerCheckBox` |
| `wb/oc-empty` | nothing waits for the owner's eyes | `OwnerChecksData` |

### templates/_workshop_socials.html

| Component | What it draws | Data |
|---|---|---|
| `wb/so-setup` | step 1: the tool's address, compose file and key | `SocialsData` |
| `wb/so-diff` | a projects.yaml change, +/- lines | `[]outputs.DiffLine` |
| `wb/so-hold` | the tool is up for a sign-in: until when, Done | `SocialsData` |
| `wb/so-network` | one network: state, what it needs, values, Connect | `SocialsNetwork` |
| `wb/so-channel` | one connected account: state, Disconnect | `SocialsChannel` |

### templates/_workshop_yolo_review.html

| Component | What it draws | Data |
|---|---|---|
| `wb/yr-summary` | issues, gates, owner checks, oldest, page; Agree all in the owner's browser | `YOLOReviewData` |
| `wb/yr-group` | one issue: head, evidence, gates, checks, its Agree and Back to | `YOLOReviewGroup` |
| `wb/yr-evidence` | the issue's shots, tests line and change | `YOLOReviewEvidence` |
| `wb/yr-gate` | one gate passed without the owner | `WbYOLOPass` |
| `wb/yr-check` | one owner box left open: Tick, Agree without it | `WbYOLOPass` |
| `wb/yr-question` | one answer the agent assumed in its clarify round, linked to the Station's form | `WbYOLOPass` |
| `wb/yr-decision` | one hard-decision act a lead relayed with the owner's words (its ref, what it did, who relayed it) | `WbYOLOPass` |
| `wb/yr-pager` | newer / older issues | `YOLOReviewData` |
| `wb/yr-all` | Agree all's confirm (owner's browser only): counts, oldest date, words, Cancel / Agree all | `YOLOReviewData` |

### templates/_workshop_memory.html

| Component | What it draws | Data |
|---|---|---|
| `wb/mem-filters` | the scope, kind, state, pin and group seg links | `[]MemoryFilter` |
| `wb/mem-entities` | the entity index: each #topic and @name with its count and who knows it, a link that filters to it (`?entity=`) | `MemoryData` |
| `wb/mem-group` | the memories under one entity (`?group=entity`), "No entity" last | `MemoryGroup` |
| `wb/mem-recent` | what agents learned in the last 7 days | `[]MemoryEventLine` |
| `wb/mem-row` | one memory: kind, scope, state, pin, source, links, the text to edit, Save / Pin / Delete, history | `MemoryRow` |
| `wb/mem-empty` | no memory matches, and the add command | `MemoryData` |

### templates/_workshop_report.html

| Component | What it draws | Data |
|---|---|---|
| `wb/view-toggle` | Board \| Report | `[]WbViewTab` |
| `wb/lock-icon` | a padlock | `none` |
| `wb/badge` | a small pill with a padlock, linking | `WbBadge` |
| `wb/report-title` | the title band: title, badges, buttons | `WbReportTitle` |
| `wb/action` | a button, link or copy-command | `WbAction` |
| `wb/stack-bar` | a stacked bar | `[]WbSegment` |
| `wb/squares` | one square per agent | `[]WbSquare` |
| `wb/legend` | counted lines under a big number | `[]WbLegendRow` |
| `wb/count-card` | a card with a big number | `WbCountCard` |
| `wb/bottleneck` | the dark banner: what holds things up | `WbBottleneck` |
| `wb/bar` | a labelled done/total bar | `WbBar` |
| `wb/where` | Where we are | `WbWhere` |
| `wb/epics` | the Epics card: every open epic by area, tabs, Version, filter, the close hint (`static/workshop-report.js`); nil hides it | `*WbEpics` |
| `wb/shipped` | Shipped in 7 days by system | `WbShipped` |
| `wb/score-box` | a score in a small box | `WbScoreBox` |
| `wb/health` | Code health | `WbHealth` |
| `wb/unlock-item` | one thing to enable | `WbUnlockItem` |
| `wb/unlock` | To unlock | `WbUnlock` |
| `wb/check-mark` | a met / not-met mark | `bool` |
| `wb/release` | Waiting for release: milestone, checks, release candidate, next steps, open issues, ## Unreleased, unpushed commits | `*StatusModel` |
| `wb/ci` | Local CI: state, last runs, what failed | `*StatusModel` |
| `wb/deploy` | Last deploy: when, who, each step's state and time, why the red one stopped, the command to go on (`issue-cli deploy --from`); an empty state naming the dry run | `*WbDeploy` |
| `wb/behind` | the installed build behind main (engine project only): `installed <describe> · main is N commits ahead`, the changelog entries since, the install command | `*StatusModel` |
| `wb/active-list` | Working on: each issue in flight with its status, age and agent; agents on issues not started | `WbActiveList` |
| `wb/active-row` | one issue in flight | `WbActiveRow` |
| `wb/released` | Recently released: the newest releases, or what the first one will be | `WbReleased` |
| `wb/queue` | the lead's Queue card: the counts, the first 5 items, done today, the refill line, the verdict | `*StatusModel` |
| `wb/autostart` | the Auto-start card | `*StatusModel` |
| `wb/nightly` | the Factory last night card | `*WbNightly` |
| `wb/bench` | the Benchmark card | `*WbBench` |

### templates/_workshop_retro.html

| Component | What it draws | Data |
|---|---|---|
| `wb/retro-presort` | Claude \| Codex and "Let an agent pre-sort" | `WbRetroPresort` |
| `wb/retro-loop` | the loop strip and its counters | `WbRetroLoop` |
| `wb/retro-list` | a column of retros (To sort, Processed) | `WbRetroList` |
| `wb/retro-item` | one retro in a list | `WbRetroItem` |
| `wb/retro-head` | the selected retro: chips, title, file | `WbRetroView` |
| `wb/retro-progress` | "Distributed k/n" and close / reopen | `WbRetroProgress` |
| `wb/retro-note` | the agent's note as written | `WbRetroView` |
| `wb/retro-finding` | one finding and where it goes | `WbRetroFinding` |
| `wb/retro-send` | the "Send to" box and its action | `WbRetroSend` |
| `wb/retro-bin` | a bin: how many findings go there | `WbRetroBin` |
| `wb/retro-pattern` | a term other issues' retros mention too | `*WbRetroPattern` |
| `wb/retro-bugs` | the Bugs view (`?view=bugs`): open / closed counts, a status filter, one card per tool bug report | `*WbRetroBugs` |
| `wb/retro-bug` | one tool bug report: issue, tool, time, text, Open / Fixed / Won't fix | `WbRetroBug` |

### templates/_workshop_shelf_read.html

| Component | What it draws | Data |
|---|---|---|
| `wb/odoc-toc` | the output reader's contents: headings with open comment counts | `[]OdocTocItem` |
| `wb/odoc-head` | an output's state, department, kind, version, issue and title | `ShelfReadData` |
| `wb/odoc-bar` | Read / Changes, Day / Night, Raw file, Approve / Reject | `ShelfReadData` |
| `wb/odoc-sheet` | the rendered markdown output, or the missing-file state | `ShelfReadData` |
| `wb/odoc-video` | a video output's player and its info line (type, size, poster), or the missing-file state | `ShelfReadData` |
| `wb/odoc-diff` | the previous version against this one, unchanged runs folded | `*OdocDiff` |
| `wb/odoc-margin` | the comment box and the open, moved and resolved threads | `ShelfReadData` |
| `wb/odoc-thread` | one comment thread with its messages, Reply and Resolve | `OdocThread` |

### templates/_workshop_station.html

| Component | What it draws | Data |
|---|---|---|
| `wb/issue-title` | the crate, title, chips and slug | `WbIssueTitle` |
| `wb/belt` | the issue's path, time per status | `WbBelt` |
| `wb/time-split` | where the time goes | `WbTimeSplit` |
| `wb/your-move` | the owner's steps, then the stamp | `WbYourMove` |
| `wb/move-task` | one numbered step before the stamp | `WbMoveTask` |
| `wb/stamp` | the gate approval with your words: each required approval, approve-then under a handoff status, optional approvals folded | `*WbStamp` |
| `wb/quality-card` | one card of the quality check | `WbQualityCard` |
| `wb/clarify` | the clarify round as one form: every question, its options with the cost, the recommendation first, Answer all | `*WbClarify` |
| `wb/clarify-q` | one question: options as radios, the owner's words, its assumed or answered state | `WbClarifyQuestion` |
| `wb/decisions` | the D-n list | `WbStatsDecisions` |
| `wb/decision` | one decision | `WbDecision` |
| `wb/change-card` | the files the work branch changed | `WbChangeCard` |
| `wb/tests-card` | tests, proofs and the checklist | `WbTestsCard` |
| `wb/check-group` | one section's checkboxes | `WbCheckGroup` |
| `wb/timeline-list` | the issue's life, newest first | `WbTimelineList` |
| `wb/station-agent` | the issue's agent | `WbStationAgent` |
| `wb/sessions` | tmux sessions on the issue | `WbSessionList` |
| `wb/body-index` | the body by section, with counts | `WbBodyIndex` |
| `wb/fields` | the fields: Status, Type, Priority, Assignee, Version and Labels edited in place, then read-only rows (system, created, epic, GitHub, score, shared files, CEO, other fields) | `WbFields` |
| `wb/move-preview` | a status change's transition preview: each rule, required fields, your words when it needs your approval | `*WbFieldEdit` |
| `wb/brief` | what this is: the lead paragraph, your words, the parent epic's bar | `*WbBrief` |
| `wb/approving` | what you're approving since the last gate: counts and events | `WbApproving` |
| `wb/mockups` | the issue's mockup images and the canvas link | `*WbMockups` |
| `wb/relations` | depends on, depended on by, decided by, each with its state | `*WbRelations` |
| `wb/epic-children` | an epic's children by version | `*WbEpicChildren` |
| `wb/full-body` | the body folded by section: tick a box, a comment thread on each block, the data table, Expand all, Edit with the body-hash guard | `WbBody` |
| `wb/dispatch` | the agent panel's actions: one primary (Open in tmux while the session runs, else Dispatch) and ⋯ More with the other agent, the workflow's custom actions, Send the prompt and the dispatch prompt; the steps | `WbStationAgent` |
| `wb/dispatch-first` | the first Dispatch button: routed, or to Claude | `WbDispatch` |
| `wb/issue-data` | the body's data table: status and tier selects, the comment edited in place, × (asks twice), filters by status and tier; a card per row at phone width | `*WbIssueData` |
| `wb/station-missing` | the sources the page could not read | `[]string` |
| `wb/station-outputs` | what the issue made, from the shelf | `*WbStationOutputs` |
| `wb/station-partner` | where the department's outside partner is with the issue: stage, awaiting you, spend, artifacts, the live view while it answers, or "partner format not understood" (docs/departments.md#partners) | `*WbPartner` |
| `wb/station-critique` | the fresh critic's newest run: verdict, who wrote the work and who read it, blocks and should with path:line, notes folded, Coverage (docs/Workflow/critique.md) | `*WbStationCritique` |
| `wb/station-affected` | the work branch's footprint on the code map at a verify or owner-test status: contexts it works in and reaches, binaries to rebuild, Watch when a changed package imports up a layer, packages by context folded, a link to the code map with the files highlighted (docs/workbench-files.md#code-map) | `*WbStationAffected` |

### templates/_workshop_station_tabs.html

| Component | What it draws | Data |
|---|---|---|
| `wb/station-tabs` | the strip under the station's head: Station, Timeline (the life's length), Evidence (the proven count) | `[]WbStationTab` |
| `wb/station-timeline` | the Timeline tab (`?tab=timeline`): where the time went, by stage, life by status, Your part, Your words, Left open, CI after merge | `StationTabData` |
| `wb/station-evidence` | the Evidence tab (`?tab=evidence`): shots, stills, files, criteria and their proofs, the change, verdict, playtest per step, link key, watch, stale text | `StationTabData` |

### templates/_workshop_stats.html

| Component | What it draws | Data |
|---|---|---|
| `wb/seg-links` | a row of options as links (seg.&lt;Name&gt;) | `WbSegLinks` |
| `wb/empty` | what is missing and what fills it | `WbEmpty` |
| `wb/gauge` | one gauge, locked or empty when no data | `WbGauge` |
| `wb/series-legend` | series swatches; a link toggles one | `[]LegendItem` |
| `wb/chart-card` | a chart, its table view and drill-down | `WbChartCard` |
| `wb/drill` | the issues behind a point or bar | `Drill` |
| `wb/data-table` | a table | `WbTable` |
| `wb/cell` | one data-table cell: text, code or a link | `WbCell` |
| `wb/table-card` | a titled table, or its empty state | `WbTable` |
| `wb/fold` | folded tables | `WbFold` |
| `wb/see-also` | a number another page owns, linked | `WbSeeAlso` |
| `wb/project-stat` | one project on /stats | `OverviewRow` |
| `wb/decisions-card` | the decision ledger counted (in force by scope, hard / soft, provisional, challenges, gate holds and briefings in the range), or its empty state | `WbStatsDecisions` |

### templates/_workshop_systems.html

| Component | What it draws | Data |
|---|---|---|
| `wb/figures` | big numbers with labels | `[]WbFigure` |
| `wb/crate-dot` | an issue as a small crate, by its state | `WbCrateDot` |
| `wb/crate-legend` | what the crate colours mean | `[]WbCrateKey` |
| `wb/code-chip` | a file on a workshop's CODE row | `WbCodeChip` |
| `wb/workshop` | a system as a workshop card | `WbWorkshop` |
| `wb/code-file` | a file on the code map | `WbCodeFile` |
| `wb/code-package` | a package on the code map | `WbCodePackage` |
| `wb/code-map` | packages → files → systems (draft w/o paths) | `WbCodeMap` |
| `wb/warning` | a red note | `*WbWarning` |
| `wb/unlock-card` | a locked feature and its action | `*WbUnlockCard` |
| `wb/trail` | the page crumb Systems › System › Family | `WbTrail` |
| `wb/link-row` | a row of links | `[]WbLink` |
| `wb/status-bar` | a bar per workflow status, with legend | `WbStatusBar` |
| `wb/floor` | a system's crates, legend and status bar | `WbFloor` |
| `wb/family-card` | a family with its progress | `FamilyCard` |
| `wb/epic-card` | an epic with issues in the system | `EpicCard` |
| `wb/families` | the families (or epics) panel | `*WbFamilies` |
| `wb/sys-decisions` | the latest decisions, decision-log rows | `WbSysDecisions` |
| `wb/design-doc` | the design doc's sections and their state | `*DocPanel` |
| `wb/guard-metrics` | the system's guard metrics | `*MetricsPanel` |
| `wb/knobs` | the knobs the system moves | `*KnobsPanel` |
| `wb/balance-note` | a balance: comment | `BalanceItem` |
| `wb/not-found` | the index's note for an unknown system | `string` |

### templates/_workshop_updates.html

| Component | What it draws | Data |
|---|---|---|
| `wb/upd-flash` | the line after a click, with Undo | `WbUpgradeFlash` |
| `wb/delivery` | template@version → the engine's | `WbDelivery` |
| `wb/upgrade-tree` | a square per feature | `WbUpgradeTree` |
| `wb/filters` | group filter pills with counts | `[]WbFilterChip` |
| `wb/unlocks` | what a feature unlocks, linked | `[]WbUnlock` |
| `wb/upgrade-card` | one proposed feature and its actions | `WbUpgradeCard` |
| `wb/upgrade-more` | the "N more" row | `WbUpgradeMore` |
| `wb/dept-templates` | Departments you can add | `[]WbDeptTemplate` |
| `wb/dept-updates` | Departments with new template text (`department update`) | `[]WbDeptUpdate` |
| `wb/declined` | declined features with Re-open | `[]WbDeclinedRow` |
| `wb/upd-tally` | the numbers across projects | `[]WbUpdTally` |
| `wb/upd-project` | one project's template and state | `UpdatesOverviewRow` |
| `wb/upd-note` | what "never scanned" means | `none` |

### templates/_workshop_yolo.html

| Component | What it draws | Data |
|---|---|---|
| `wb/yolo` | the header's part: switch (L1), count, band, dialog | `WbYOLO` |
| `wb/yolo-switch` | the switch in the company's header (L1) | `WbYOLO` |
| `wb/hazard-band` | the band under the header while YOLO is on | `WbYOLO` |
| `wb/yolo-line` | the band as one line on a phone (opens it) | `WbYOLO` |
| `wb/yolo-dialog` | the turn-on dialog (L1) | `WbYOLODialog` |
| `wb/yolo-tag` | the yellow YOLO marker | `string (text after "YOLO")` |
| `wb/yolo-review` | "Passed in YOLO": Agree / Back to (L3) | `WbYOLOReview` |
