---
title: "Playtest: a web app (chromedp)"
order: 21
---

# Playtest example: a web app driven by headless Chrome

This is how issue-viewer playtests its own board. Copy the parts your web app
needs. The shared shape is in `issue-cli process playtest`.

## Layout

```
internal/testids/<page>.go      every data-testid id and pattern, one file per page
templates/*.html                data-testid="board.card.{{tid .Slug}}" on what steps point at
testids_test.go                 fails when templates and the list drift apart
playtest/sessions/<name>.yaml   sessions (step id = checkbox id)
playtest/scenarios/<name>/      scenario.yaml, workflow.yaml, tracker/<System>/*.md fixtures, optional root/
cmd/playtest/                   the runner: check | ux-test | playtest | report
cmd/playtest/assets/checks.js   DOM checks, layout rules, action helpers (both modes)
cmd/playtest/assets/overlay.js  the owner's overlay (injected; the board has none)
.playtest/runs/                 gitignored: results.yaml, logs/, shots/
```

The make targets:

- `make playtest-check`, which is part of `make validate`. It checks step ids
  against the real board when it finds one, from the primary checkout or a
  worktree alike (the order is under Test ids below), and reads the issue
  files once. A project named but not listed, or a fresh clone with no board,
  gets one `note:` line and a shape-only check, so it still passes. A session
  whose issue has left the board stays shape-only under the note that counts
  them.
- `make ux-test [ISSUE=…] [S=…] [STEP=TP2,TP3] [REPEAT=2]`
- `make ux-test ALL=1`: every session, on any branch (it drops `ISSUE=` and `S=`)
- `make playtest [ISSUE=…]`
- `make playtest-report ISSUE=… [APPLY=1]`

In a dispatched worktree (branch `work/<slug>`) `ISSUE` defaults to `<slug>`, so a plain `make playtest` or `make playtest-report APPLY=1` works on that issue. On any other branch it stays empty, and passing `ISSUE=` runs every session. `S=` narrows within that issue, so to run another issue's session from a worktree pass both: `make ux-test ISSUE= S=local-ci`.

`make ux-test ALL=1` runs every session whatever the branch. Local CI runs it every night as the slow tier (`ci.nightly` in workflow.yaml, after 03:00 when `mem-guard check` allows it), so a session that a page move broke goes red overnight instead of staying stale on main. Each failed step prints `FAIL <session>/<step> <title>`, and the tier's `failures:` regex reads those lines: `issue-cli ci status --tier slow` names what went red, and the red log is kept in `.ci/red/` like any red CI run's. A red nightly run doesn't turn main red or blame anyone.

## Test ids

- An id is `page.area.element`, lower snake case with dots between levels.
  In the list, `*` stands for any one segment (a status, a slug) and `#` for
  an index.
- Templates build dynamic segments with `tid`, which lower-cases and turns
  spaces and dots into `_`:
  `data-testid="issues.shelf.{{tid .Status}}"` gives
  `issues.shelf.in_progress`.
- Ids set from JS take two forms that the test can read:
  - `el.dataset.testid = 'station.fullbody.box.' + i`
  - a literal `data-testid="issues.crate.' + idx + '"` inside an HTML
    string.
- Every id goes in its page's file under `internal/testids/` (`sidebar.go`,
  `hall.go`, ...), which appends to `testids.IDs`. `TestTemplateTestIDs`
  fails on an unlisted template id or an unused entry. `playtest check`
  rejects a session target that matches no entry, and suggests the closest.
  It checks step ids against the board named by `LIVE_BOARD`, else the
  project's (`-project`, `PLAYTEST_PROJECT`, a worker's `ISSUE_VIEWER_PROJECT`,
  or the configured project whose issues dir is this repo's), else the board
  beside the git common dir, so it reads the same one from the primary
  checkout, a worktree and a machine with no issue-cli. A project named but
  not listed, or a clone with no board, is one note and a shape check only.
- Label containers too (`nav.sidebar`, `board.filters`). A `layout_ignore`
  on a container waives everything inside it.

## Scenarios: isolation lives in the runner

Each step at each viewport runs on a scenario no earlier step changed, in
its own browser context (cookies, storage and page state never carry over).
A session's steps share one staged scenario (cmd/playtest/shared.go). A
pristine board serves any step. A step whose actions start with a setup of
`post:`, `write:`, `cli:` or `tmux:` (its leading setup) leaves the board
in that state, and the next step that starts with the very same setup runs
on it and skips those actions (its log says so); any other step gets a
fresh board. A step hands its board on unless one of these holds:

- a `post:`, `write:`, `upload:`, `cli:` or `tmux:` action comes after its
  leading setup, or it has a `cli:` check;
- its page sent the board anything but GET, HEAD or OPTIONS (a button that
  posts, a form, a drag);
- a file under the scenario changed after its leading setup (the board's own
  start-up writes aside: `proj/.health` and its stats warm-up's line in
  `proj/.agent-logs/clilog.jsonl`; its health snapshot's cli start-up run
  folder, `state/ai-workflow-engine/machine/cli-startup/`; and issue-cli's
  sha-keyed git cache, `proj/.git/issue-cli-gitcache.jsonl`);
- it failed, or the board is 60 s old.

When the next step can't use the board a step leaves, its board is staged
in the background while the step runs, and finished boards stop in the
background. Each run prints `boards: N staged, M reused by a later step`; each step's log
says `shared board: not shared on: <why>`. When a step passes alone
(`STEP=`) and fails in its session, rule sharing out with
`make ux-test FRESH=1` (`playtest ux-test -fresh`): a board per step, staged
and stopped in line, the old way. `scripts/ux-test-ab.sh [SESSION …]` runs
sessions both ways and prints the time each took and every step whose
status differs.

Each staged scenario has:

- **Its own project:** a temp dir under `/tmp/pt-…`, with a marker file in
  it. The fixtures are copied into `proj/issues/` and committed to a new git
  repo. Fixtures live under `tracker/`, never under `issues/`, so they never
  read as a real issues tree.
- **Files beside the issues:** with `root: <folder>` in `scenario.yaml`,
  that folder is copied into the project root as is: `sessions/` handoff
  notes, a `CHANGELOG.md`, `playtest/sessions/` and `.playtest/runs/`
  (the `status` scenario uses it).
- **Its own config:** a `projects.yaml` that points only at that project.
  `project: { extra: "…" }` in `scenario.yaml` adds raw YAML to that
  project's entry (`company:`, `departments:`; the `departments` scenario
  uses it). `extra_config:` (a map) adds top-level keys to the
  `projects.yaml` (`allowed_hosts:`, `identity:`, `telemetry_data:` …);
  `projects` and `viewer_url` are the stager's and refused, as is
  `telemetry_data` next to the folder form `telemetry_data:`.
- **Fresh binaries:** `issue-viewer` and `issue-cli` built from the
  checkout, once per run, and put first on `PATH`.
- **Its own board:** on a free port.
- **Its own environment:**
  - `HOME` and the XDG dirs point into the temp dir, so the scenario
    viewer's `viewer.json` never replaces the real one.
  - `ISSUE_VIEWER_CONFIG` is the scenario's config.
  - `TMUX` is unset, and `TMUX_TMPDIR` is a private dir that also holds a
    marker. tmux calls refuse to run without the marker, and teardown's
    `kill-server` only runs when it is there.
  - Agent variables (`CLAUDECODE`, `AGENT_NAME`, …) and the caller's
    `ISSUE_VIEWER_PROJECT` are dropped: a worker's own project would name a
    scenario's leads.
  - `ISSUE_VIEWER_NO_MACHINE=1` turns off the host's own readings: the disk
    (`internal/diskuse`) and fseventsd. A scenario's Needs you count is the
    fixture's whatever the host's volume says (at 86% used every session
    counted a Disk row, 2026-11-17). A session that tests such a row pins
    its own reading.
  - `ISSUE_VIEWER_READ_AFRESH=1` makes the viewer read tmux, mem-guard and
    the load on every request, so a step sees the sessions its `tmux:` setup
    just started. A viewer without it keeps each reading for 500 ms.
- **A pinned order:** the board sorts issues by file mtime, so each fixture's
  mtime is set from its `created:` date.

Slugs come from the issue title (`card-titles-overflow-on-a-phone`), with
the system folder lower-cased (`ui/…`), not from the file name.

### Generated issues

A scenario that needs volume (hundreds of issues) lists them under
`generate:` in `scenario.yaml` instead of committing one fixture per issue.
The runner writes them into `proj/issues/` next to the fixtures, before it
pins the times:

```yaml
generate:
  - { count: 300, dir: Sim, title: "Sim idea %03d", status: idea, created: "2026-08-01" }
  - { count: 6, dir: Sim, title: "Revise %02d", status: backlog, extra: "labels:\n  - needs-revision" }
  - { count: 25, dir: Sim, title: "Build %02d", status: in progress, body: "## Plan\n- [ ] Build it" }
```

- `title` is a fmt pattern with one `%d`, numbered from 1. The slug comes
  from it as usual (`sim/sim-idea-001`).
- `dir` is both the folder under `issues/` and the `system`. Leave it out
  for issues at the root.
- `created` pins the mtime like a fixture's `created:`.
- `extra` is raw frontmatter added to each issue, and `body` is the body.
- A bad entry (no count, no status, or a title without one `%`) fails
  `make playtest-check`.
- **Example:** `playtest/scenarios/status-scale/`.

`kind: retro` writes retrospectives instead, into the project root's
`retros/`, in the form `issue-cli retrospective` writes (for the Retro
page's pager without a committed file per retro):

```yaml
generate:
  - { kind: retro, count: 67, dir: UI, title: "Pager %02d", status: done, created: "2026-09-01", extra: "ReviewStatus: open" }
```

- `title` gives the Title line and the Issue slug (`ui/pager-01`); `dir`
  is the System; `status` the Status line; `extra` raw header lines
  (`ReviewStatus: processed`); `body` the labelled lines (default one
  `Tooling/workflow friction:` line naming the number).
- Retro 1 is dated `created` (a date or `-3d`; default 2026-10-01) at
  12:00 UTC, each next one an hour later, in its Date line and mtime
  alike: the order is the same every run and the highest number is the
  newest.
- `kind` is `issue` (the default) or `retro`; anything else fails
  `make playtest-check`.
- **Example:** `playtest/scenarios/retro-pager/` (67 to sort, 33
  processed).

### Dates relative to the run (`{{at -Nd}}`)

A record a time-windowed page counts (a critique run, a decision audit
event) ages out of the window if its date is fixed: the Stats page's
`?range=all` is the last 30 days when no fixture health snapshot is older.
Write its timestamp as a token instead; the runner replaces every one in
the staged project (the `issues:` tree and `root:`) before the first
commit:

```json
{"run": {"id": "20261031T100000.000000000Z", "at": "{{at -8d 10:00}}", ...}}
```

- `{{at -8d}}` is midnight UTC eight days before the run's date,
  `{{at -8d 10:00}}` 10:00 UTC that day, written as RFC 3339
  (`2026-11-22T10:00:00Z`).
- Any other `{{at …}}` fails the staging, naming the file; other `{{…}}`
  (a workflow's `{{slug}}`) is left alone.
- A record id that carries a date stays as written: ids are opaque.
- `TestWindowedPageScenariosDoNotRot` (cmd/playtest) fails a session step
  that reads a windowed page (`/stats`, `/telemetry` short of
  `?range=all`) over pinned `.jsonl` records that no fixture snapshot or
  `?days=3650` keeps in range.
- **Example:** `playtest/scenarios/critique/`, `playtest/scenarios/decisions-stats/`.

### Claude Code transcripts (spend)

A view that reads spend (`internal/spend`) needs Claude Code sessions. List
them under `transcripts:`; the runner writes each as a session file under
the scenario's home (`~/.claude/projects/<cwd slug>/`), numbers only.
`CLAUDE_CONFIG_DIR` is dropped from the scenario's environment, so the real
transcripts never show.

```yaml
transcripts:
  - cwd: .worktrees/seo/landing-page          # an issue's worktree; "" is the project root
    messages:
      - {model: claude-test, input: 20000, output: 9000, cache_read: 1200000}
      - {ago: -7d, model: claude-test, input: 10000}   # last week
  - agent: lead-acme-marketing                 # a named session in the project root
    messages:
      - {model: claude-test, input: 2000}
```

- **Example:** `playtest/scenarios/spend/`.

### Git history and branches

A scenario that needs git history or open branches (a view over branches, knob history) adds these keys to `scenario.yaml`, next to `root:`. Each `files:` names a folder in the scenario:

```yaml
root: files                   # copied into the project root, in the first commit
commits:                      # applied on main afterwards, in order
  - files: commits/pass1
    message: "Play calls balance pass 1"
branches:
  - name: work/sim/keep-redesign
    worktree: true            # .worktrees/work-sim-keep-redesign
    commits:
      - files: branches/keep
        message: "Keep: outer ring"
    uncommitted: branches/keep-run   # overlaid in the worktree, not committed
  - name: work/economy/shop-prices   # no worktree: committed on the branch only
    commits:
      - files: branches/shop
```

- **Fixed commit dates:** scenario commits get fixed dates, an hour apart from 2026-10-01 12:00 UTC, so shas and dates match between runs and `REPEAT=2` passes.
- **Worktrees** are excluded from the project's own commits.
- **Upstream:** `upstream: <branch>` makes main track that branch (`git branch -u`), so views that compare main with its upstream have one. Create the branch with `from: main~N` to leave main N commits ahead. Example: `playtest/scenarios/release/`.
- **Tags:** `tags: [{name: v1.5.0-rc.1, ref: main~1}]` makes annotated tags after the commits (`ref` defaults to main), dated like the commits. **Repo:** `project.repo:` goes into the scenario's projects.yaml; the engine's repo (`kacperwerema/dark-factory`) makes the board treat the project as the engine. Example: `playtest/scenarios/release-rc/` (a release candidate soaking).
- **Tags on a branch:** a branch's own `tags:` (same shape) are made after its commits, `ref` defaulting to the branch tip, so a tag can sit on a commit main lacks: a release branch `release/v1.5` (worktree `.worktrees/release-v1.5`) with `{name: v1.5.0-rc.1, ref: release/v1.5~1}` and `{name: v1.5.0-rc.2}`. Top-level tags are still made before any branch. Example: `playtest/scenarios/release-branch/` (the release card reading the branch: picked fixes, rc.2, not validated).
- **Example:** `playtest/scenarios/metrics/` (the Metrics view).

## The runner (cmd/playtest)

- **Browser:** chromedp. It drives the installed Chrome or Chromium, else
  the newest Chrome for Testing under `~/Library/Caches/ms-playwright`
  (a Mac without Chrome in /Applications); set `PLAYTEST_CHROME` for another, or `PLAYTEST_CHROME=none` to turn the browser off (the public CI does: every Chrome test skips). ux-test runs headless, with a new browser
  context per step and viewport, so storage and cookies start empty.
- **Injected scripts:** `checks.js` is added to every document with
  `Page.addScriptToEvaluateOnNewDocument`. A second script turns off CSS
  animations and transitions.
- **Waiting:**
  - Actions wait up to 5s for their target to exist and be visible,
    enabled and uncovered (the runner hit-tests the target's centre).
  - Checks settle: they are evaluated again until they pass or
    `settle_ms` runs out (default 3000).
  - So a navigation or a fetch never needs a sleep.
- **Viewports:** `session_checks.viewports`, by default `1440x900` and
  `390x844`. A step's own `viewports: [1440x900]` runs it at only those of
  the session's (another size is refused): for a step that checks one
  layout while another step checks the other, such as the CEO chat's
  desktop controls row and its phone More fold.
- **Reduced motion:** `session_checks.reduced_motion: true` makes the
  browser report `prefers-reduced-motion: reduce` (Emulation.setEmulatedMedia)
  for every step of the session, to check a page's still version. SVG
  animations (`animateMotion`) keep running otherwise: the injected script
  only stops CSS ones.
- **What fails a step:**
  - **Console:** an error or exception in the console, unless
    `console_ignore` matches it (`session_checks.console: no_errors`, the
    default). It reads the browser log too, so a Content-Security-Policy
    violation (an inline script without the nonce, a blocked inline handler
    or style) fails the step.
  - **Layout rules:**
    - `inside_viewport`: no sideways page scroll. When the page does scroll
      sideways, the error names the element that causes it.
    - `no_page_scroll`: the page scrolls neither way: the document is no
      taller or wider than the viewport, and no shown id outside a panel
      that scrolls (overflow auto or scroll) ends past the viewport, so a
      page that hides its overflow can't cut a control off. For a screen
      that must fit its view, like the company floor.
    - `no_clipping`: text fits its box.
    - `no_overlap`: sibling ids don't overlap.
    - `no_zero_size_text`: no text in a 0-wide or 0-high box.
    - `styles_applied`: every class on a visible test id element is
      matched by a style rule that is active at this viewport: a top-level
      rule, or one inside an `@media` that matches or an `@supports` that
      holds. A class counts when the element matches the rule's selector
      up to the class's compound, so `.ctx .title` styles a `.ctx` that
      wraps a title, while `.row.dim .x` doesn't style a plain `.row`.
      Pseudo-classes are ignored (`.btn:hover` styles `.btn`). A class only
      JS reads gets a `js-` prefix; otherwise add the rule or waive the id
      with `layout_ignore`. The error reads `class "status-epic" has no CSS
      rule active at 1440x900`. The first 25 are listed, then a count.
      It caught v0.48.0: a lost `}` put the rest of `style.css` inside a
      `max-width: 900px` block, the desktop pages rendered unstyled, and
      every content check and the four rules above still passed.
    - `one_primary`: no two filled buttons share a parent: one primary
      action per card or row (docs/UI/workshop-board.md, "One primary
      action"). A filled button has a background that is neither
      transparent nor near white; a disabled one doesn't count. The error
      names both labels: `a second primary beside "Agree": "Stamp"`.
- **On failure:** the log holds the actions, the processes' output, and
  every test id on the page with its rect, visible and enabled state and
  text.
- **Determinism:** `REPEAT=2` compares statuses, check results, layout and
  console output across runs (not pixels) and prints the first difference.

### Actions

| Action | Example |
|:--|:--|
| `open` | `open: /p/{project}/hall` (`{project}`, `{base}`, `{dir}` expand); a load Chrome fails on a suspended network (`net::ERR_NETWORK_IO_SUSPENDED`, `net::ERR_NETWORK_CHANGED`), or one the page's own navigation interrupted (`Not attached to an active page`, `net::ERR_ABORTED`: a board page reloads itself when its project changes), is loaded again until it loads, up to the action budget; a page still navigating on its own past the budget fails the step with `the page kept navigating on its own` |
| `reload` | `reload: true`; loaded again like `open` |
| `click` / `hover` | `click: board.transition_modal.confirm`. A real mouse event at the centre; refused when the target is hidden, disabled or covered. |
| `type` | `type: { target: list.search, text: csv, enter: true }` (clears first unless `clear: false`; `text: "{owner_code}"` types the owner sign-in code the board printed last, after a page asked for one) |
| `select` | `select: { target: list.filter.status, value: backlog }` |
| `key` | `key: Escape` (also `"1"`–`"4"`, `f`, `+`, `-`: keys a page binds itself, and `Control+1`, `Control+f`, `Meta+f` to check it leaves the browser's own alone) |
| `drag` | `drag: { target: board.card.ui/x, to: board.column.backlog.cards }`. A real mouse drag (native HTML5 drag and drop) when both ends are on screen, else synthetic drag events. |
| `wait_for` | `wait_for: board.toast`, `wait_for: { hidden: board.transition_modal, ms: 8000 }`, `wait_for: { url: { contains: status=backlog } }` |
| `wait` | `wait: 500` (ms; prefer `wait_for`) |
| `post` | `post: { path: /p/{project}/issue/x/approve, json: {status: done}, status: 200 }`. `headers: {Origin: "null"}` sends extra headers. |
| `write` | `write: { path: docs/status/index.html, text: "<p>v2</p>" }`. Replaces a file under the scenario's project root (a page an agent rewrites). |
| `upload` | `upload: { target: lead_chat.image_input, path: files/shot.png }`. Picks a file under the scenario's project root in a file input, as the file dialog does (its change event fires; the input may be hidden). |
| `cli` | `cli: [transition, cli/x, --to, backlog]` or `{ args: […], exit: 1 }`. Runs the scenario's issue-cli. |
| `tmux` | `tmux: [new-session, -d, -s, lead]`. Runs on the private server. A stand-in agent pane on a page that tells a live agent from a bare shell (the Crew pages, push) starts as `[new-session, -d, -s, agent-x, cat, -]`: tmux runs a single command through `$SHELL -c`, and until the shell execs it the pane reads as an exited agent. |
| `snapshot` | `snapshot: { name: before, target: board.column.backlog.count }` |
| `check` | `check: { count: { pattern: list.row.*, equals: 2 } }`. An inline check that must pass now. |

### Stubs

A step can install scripts that run in its page before the page's own (`stubs: [keyboard]`): browser APIs headless Chrome doesn't play the way a phone does. The names are a closed list, one file each in `cmd/playtest/assets/stubs/`; the validator refuses any other and lists the known ones. The ids a stub draws are in `testids.StubIDs`.

| Stub | What it does |
|:--|:--|
| `keyboard` | An on-screen keyboard: while a text box has focus, `window.visualViewport` is 340px shorter than the window (the layout viewport keeps its size, as on iOS), its `resize` fires, and a fixed block `playtest.keyboard` covers the bottom. Check `below: [lead_chat.send, playtest.keyboard]`. |
| `speech-recognition` | A fake `SpeechRecognition`: `start()` hears "status" (interim) then "status please" (final); `stop()`/`abort()` delivers "late words" 200ms later, then `onend`. It counts the page's non-GET fetches to a `/lead/` route in the hidden `playtest.lead_posts`. |
| `no-speech-recognition` | A browser without speech recognition (both constructors undefined). |

### Checks

| Check | Passes when |
|:--|:--|
| `exists` / `absent` | in the DOM / missing or hidden |
| `visible` / `hidden` | shown with a size / present but not shown |
| `enabled` / `disabled` | shown and not disabled / disabled |
| `selected` | checked, selected, aria-selected/pressed, or class `active`/`selected`/`approved` |
| `text_equals` / `text_contains` | `{ target, text }` on whitespace-normalised text (an input's value). A shown element is read as it looks (`innerText`), so text under `text-transform: uppercase` is matched in capitals (`text: "PROJECT ACTIONS · 3"`); a hidden one is read as written |
| `value_equals` | `{ target, value }` on a form control |
| `count` | `{ pattern, within?, equals\|min\|max }` visible matches |
| `buttons` | `{ max\|min\|equals, within? }` visible buttons on the page or inside `within`: `button`, input buttons, `role=button`, and a link or summary with "btn" in its class; toggles (`aria-pressed`, `role=tab`), Copy (`data-copy`), the header and nav, and anything hidden (a closed menu) don't count. A failure lists the counted labels |
| `url` | `{ equals\|contains\|matches }` on path and query |
| `changed` / `unchanged` | `{ target, since: <snapshot> }` |
| `issue` | `{ slug, field, equals }`, `{ slug, checkbox: P1, checked: true }`, `{ slug, comment_contains }`, `{ slug, body_contains }`. Reads the scenario's issue file. |
| `cli` | `{ args, exit?, contains?, not_contains? }` |
| `tmux` | `{ session, present }` or `{ pane, contains?, not_contains? }` on the private server |
| `http` | `{ path, status?, contains?, json: { "a.0.b": value } }` |
| `beside` | `[a, b]` or `{ a, b, gap_max? }`: b starts right of a's right edge and their vertical extents overlap (one row); `gap_max` caps the gap in px |
| `below` | `[a, b]` or `{ a, b }`: b starts below a's bottom edge |
| `inside` | `{ target, within }`: target's box lies wholly inside within's (±1px), as it is now: nothing is scrolled into view first |
| `css` | `{ target, property, equals \| in: [..] \| not }` on the computed value, e.g. `{ target: board.column.backlog, property: display, equals: flex }` |
| `size` | `{ target, min_width?, max_width?, min_height?, max_height?, max_top? }` in CSS px, from the element's box; `max_top` is its top edge from the top of the page (scrolling doesn't change it): `max_top: 422` at 390x844 puts a page's title in the first half of the first screen |
| `media` | `{ target, state: loaded \| playing }` on a `<video>`/`<audio>` (the target or the first one inside it): `loaded` = metadata read and a duration, `playing` = not paused and its time past 0; any media error fails it. Wait for it: `wait_for: { media: { target: shelf.video, state: playing }, ms: 8000 }` after a `click` on the player |

Content checks pass on an unstyled page that stacks top to bottom, and so do
the layout rules. Give each view a few shape checks for its main
structure: the sidebar `beside` the page, columns `beside` each other,
sections `below` the header, a progress bar with a `size`. A failure shows
both boxes (`x 260..976 y 130..388`) or the measured value.

A list such as `visible: [a, b]` becomes one check per item.

## The overlay (make playtest)

- **Window:** the runner opens a visible Chrome window that it drives.
- **Bridge:** `chromedp.ExposeFunc` adds `window.__ptSend`, the overlay's
  line to the runner (`{type:'hello'}` returns the state). The overlay
  script is injected like `checks.js`, so the board has no playtest code.
- **Each judgement step:**
  1. The runner starts a fresh scenario and replays `from` and `setup` in
     the window. A badge shows meanwhile; it doesn't take clicks.
  2. The dock shows DO / EXPECT / WHY, the step list (YOU or AUTO, each with
     its last ux-test result), and the DOM checks evaluated live. Runner
     checks (`issue`, `cli`, …) run when the owner passes the step.
  3. Targets pulse, with numbered chips. Arrows point at targets off screen.
     Hovering a target shows its note, EXPECT and WHY.
- **Keys:**
  - Alt+P passes the step.
  - Alt+F fails it. It asks for a note and saves a screenshot without the
    overlay.
  - Alt+S skips, and Alt+R replays from a fresh scenario.
  - Alt+N records an opinion on the element under the mouse.
  - F10 hides the dock, and Alt+Q quits.
- **Results:** the playtest reuses the last ux-test of the same build, or
  runs one first. It writes a `-judge` run. A build is the short commit, plus
  `+<hash>` of the uncommitted change for a dirty tree: the diff against HEAD
  and each untracked file's name and content, so an edit to a new file is a
  new build. The id is read again once the binaries are built: a tree that
  changed during `go build` is build `unknown`, which no run reuses and the
  flaky count pairs with nothing.
- **Several sessions** (an issue with two sessions):
  - When every judgement step of a session has a verdict, the next session
    starts in its own tab. The previous tab is blanked.
  - After the last session, Alt+Q (or closing the window) finishes.
  - Closing the window part-way stops the run, and names the sessions
    still to judge.

## Report

- `make playtest-report ISSUE=…` names the project it reports to
  (`PLAYTEST_PROJECT`, else the worker's `ISSUE_VIEWER_PROJECT`, else the
  configured project whose issues dir is this repo's) and lists the runs it
  read and their builds. It warns about runs from an older build, then
  prints the boxes to tick, the comments to post, and the steps with no
  result.
- `APPLY=1` calls `issue-cli --project <project> check …` and
  `comment … --text "playtest: …"`, then reads the checklist back: a box it
  meant to tick that is still open is named, and the run fails. It records
  posted comments in the run's `reported.yaml`, so a second APPLY doesn't
  repeat them.

## One screenshot (make shot)

`make shot URL=<page> [W=390] [H=844] [FULL=1] [SCROLL=<selector>] [OUT=file.png]`
runs `playtest shot`: the same browser, one page, one PNG (default 1280x800
into `.playtest/shot.png`; `FULL=1` takes the whole page). It waits for the
load event and the body, then 300 ms, never for the network to go idle, so
Workshop pages that poll don't hang it. Workshop pages are one screen tall
and scroll inside (the company floor `.wb-map`, `.wb-scroll`), so on a page
that doesn't scroll itself `FULL=1` unrolls the inner scroller hiding the
most: it and its ancestors drop their height cap and clip, the page gets a
resize (the roads redraw), then the full shot. `SCROLL=<selector>` unrolls
that element instead (and implies `FULL=1`); a selector that matches nothing
fails the shot. Point it at a throwaway board (the
demo staged by `scripts/readme-shots.sh --serve`, or a scenario), not the
owner's viewer.

## One page's weight and speed (make page-metrics)

`make page-metrics URL=<page> [W=390] [H=844] [ROUNDS=5] [BASE=<ref>] [SCENARIO=<name>]`
runs `playtest page-metrics` in the same headless Chrome: it loads the page
ROUNDS times (default 5), each in a fresh browser context with the cache
off, and prints the bytes over the wire (the document, and the requests
that ended by the load event: a poll after it is left out), the HTML's
decoded size, the DOM's element count at the load event, and the load
event's time as best and median (DOMContentLoaded beside it). A load time
means little without the machine's load, so it measures the way
`timing.Check` does: each page load is followed by a blank baseline page
served from the runner, the report gives the baseline's best and the
page's multiple of it, and the 1-minute load average and core count before
and after, with `saturated` above the cores and `overloaded` past
`timing.OverloadFactor` of them. Nothing is injected into the page (no
reduced-motion style), so the node count is the page's own. `URL=` and
`BASE=` work as for `make shot` below.

## A scenario board on demand (make serve) and before/after shots

`make serve SCENARIO=<name> [BASE=main] [PORT=n] [DIR=dir]` runs
`playtest serve`: it builds the checkout, stages the scenario exactly as
ux-test does (own `HOME`, XDG dirs and tmux socket, so the shared
`viewer.json` is never written), starts the board detached on `PORT` when
it is free (else a free port, with a `port N is taken` note) and exits,
printing each board's URL and log, the shot command and the stop command.
`BASE=<ref>` also builds that ref (`git archive` into a temp folder, no
worktree) and serves the same scenario fixtures from this checkout on a
second board. The record is `.playtest/serve/<scenario>.json`; serving the
same scenario again refuses and names the live URL.

`make shot URL=/p/<project>/company` with a path URL shoots the served
board (`SCENARIO=` picks one when several are served). `BASE=main` shoots
both boards: `OUT` (default `.playtest/shot.png`) and `OUT` with `.base`
before the extension. `HTML=1` also saves each page's rendered HTML beside
its PNG and prints the `diff -u <base> <head>` command, for a "renders the
same" check. With no served board for that BASE, shot says which
`make serve` to run.

`make serve-stop [SCENARIO=<name>]` stops what serve started: it signals a
board only when the pid's command line still names that board's
`projects.yaml`, removes only folders carrying the scenario marker, and
deletes the record. Never stop a sandbox viewer by binary path or port.

## Picking sessions (ISSUE= and S=)

On a work branch `ISSUE` defaults to the branch's slug. `S=<session>` drops
that default and runs the named session whoever's issue it is. With both
`ISSUE=` and `S=` given and no match, the error names the issue filter and,
when the session belongs to another issue, that issue. A named session keeps its shots, and when it is another issue's its run goes
to the project root's `.playtest/runs/`, where that issue's Evidence tab
reads it (see the shared contract's "A session asked for by name").

## README screenshots (playtest shots)

`make readme-shots` reuses the runner's browser for the README's pictures.
`scripts/readme-shots.sh` copies `demo/` to a temp folder, points `HOME`,
`XDG_STATE_HOME` and `CLAUDE_CONFIG_DIR` into it, starts the CEO
(`lead-demo`, a fixture transcript and pane from `demo/shots/`) and three
workers on a private tmux socket, and starts the viewer on a free port.
`playtest shots -list docs/images/shots.yaml -base URL -out docs/images`
then shoots each page at 1280 px, 2x, in the light theme. `-only a.png,b.png`
retakes some. Teardown kills only that socket's server and that viewer.
Look at every picture before committing: the repo is public.

## Pitfalls

Each of these has cost a worker a full ux-test run to find. One line and one
example each.

- **REPEAT=2 compares each check's text, so check stable values only.** Ids,
  shas, times and ports differ in run 2 (scenario commits have fixed dates,
  so their shas hold). Check the words and counts around them:
  `text_contains: { target: company.room.dept, text: "📦 2 to review" }`,
  not the random output id the shelf also shows.
- **`cli:` runs issue-cli in the scenario folder, which names the project
  `proj`.** Per-project commands need the board's slug:
  `cli: [--project, "{project}", autostart, status]`.
- **playtest-report finds the board and defaults to the branch's slug.** The
  project is `PLAYTEST_PROJECT`, else a dispatched worker's
  `ISSUE_VIEWER_PROJECT`, else the configured project whose issues dir is this
  repo's (the report prints it on its `project:` line). After APPLY it reads
  the checklist back and fails naming any box still unticked. On another
  board pass the project, and the issue when the branch isn't `work/<slug>`
  (a session that lives on a sibling issue's branch):
  `PLAYTEST_PROJECT=dark-factory make playtest-report ISSUE=factory/yolo-mode`.
- **The first health snapshot lands seconds after the board starts.** A step
  that reads snapshot data (Stats charts like Disk use, the Health score
  components, the Status Health card's lint line) waits for it first:
  `wait_for: { http: { path: "/p/{project}/stats?range=all", contains: 'data-testid="stats.chart.storage"' }, ms: 30000 }`.
- **A tmux window started from a button ends with "Press Enter to close this
  window."** Wait for that line (the window exists before its command is
  done), press Enter, then check the page:
  `wait_for: { tmux: { pane: playtest-ui-play-due, contains: "Press Enter to close" }, ms: 15000 }`
  then `tmux: [send-keys, -t, playtest-ui-play-due, Enter]`. The whole step
  is `playtest/sessions/example-tmux-window.yaml`.
- **go test doesn't run the sessions' `contains:` checks, so a rename misses
  them.** After changing words the owner sees, search the sessions and run
  the ones that match:
  `/usr/bin/grep -rln "Lead" playtest/sessions` then
  `make ux-test ISSUE= S=<session>`.
- **A step on the company floor opens on Product, and `open: /p/{project}/company#room-<box>` picks the room.** HQ is `#room-hq`. Use the link instead of a click when a step needs another room (it was checked at 390px, `make shot URL='/p/<project>/company#room-hq' W=390`). The page's `/hash` baseline is taken 4 s after load (`static/workshop.js`), so a change made in the first 4 s does not reload it.
- **A step's shot is its last page.** To show two pages, split the step and
  chain the second with `from: <first step's id>`.
- **playtest-report reads runs by build.** It marks a run from before your last
  merge of main "not the current build", so run the final `REPEAT=2` after
  that merge.

## Gotchas found while building it

- HTML5 drag and drop doesn't start from plain CDP mouse events. Use
  `chromedp.DragAndDropXY` (it intercepts the drag) or synthetic
  `DragEvent`s.
- Elements that only show on hover (the comment eye) need a `hover` on their
  block first.
- A popover that closes after submit can't be checked by its text. Check the
  state it leaves behind (a count, the file).
- A class that only marks state for JS (`just-dropped`) fails
  `styles_applied`; name it `js-just-dropped`. A marker class nothing reads
  is dead: drop it.
- Shape checks run at every viewport of the session. A check that holds
  only on desktop (two columns) goes in a desktop session, not one that
  also runs at phone width.
- Waive a known layout bug with `layout_ignore` on its container and a
  comment naming the bug; remove the waiver when it is fixed. A pan surface
  (`canvas.world`) is waived for good: it is meant to run past the screen.
- The classic pages with the sidebar are the graph, the canvas, Metrics,
  Balance and GitHub: a step that checks the sidebar opens one of them. A
  sidebar tab that leads to a Workshop page is checked by its URL after the
  click; `?classic=1` opens no page of its own.
- On macOS the scenario lives under `/var`, a link to `/private/var`, and
  tmux can report a session's folder resolved. Code that matches paths
  (agentrun.ForProject) has to accept both forms.
