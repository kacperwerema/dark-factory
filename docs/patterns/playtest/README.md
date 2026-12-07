---
title: "Playtest sessions"
order: 20
---

# Playtest sessions

A playtest session is an issue's manual checks, written once as a YAML file
and run two ways:

- **ux-test**: a machine runs every step's checks with no human, the same
  way every time. Agents run it before human-testing.
- **playtest**: the owner sees only the steps a machine can't judge (look and
  feel, whether something reads well), on the real UI, in an overlay. Each
  step has Pass, Fail or Skip and notes.

A **report** then ticks the issue's boxes that passed and posts each failure
and opinion as a comment.

Each project builds its own playtest system, because a web app, a game and a
CLI are driven differently. What projects share is the shape below. Two
worked examples show how to build one:

- `issue-cli process playtest web`: a web app driven by headless Chrome
  (issue-viewer's own board).
- `issue-cli process playtest game`: a game engine, after Kestrel's
  in-game playtest.

Checks that aren't on a screen (CLI commands, API routes, tmux, scripts) are
not playtest sessions: they come as a guided check script,
`scripts/checks/<name>.sh`, run with `issue-cli check-script <slug>` (start
one with `--new <name>`; the helpers: `issue-cli check-script --lib`). See
docs/patterns/guided-check-scripts.md.

## The shape every project shares

### A session file

```yaml
session: board-basics          # name; usually the file name
issue: ui/some-issue-slug      # the issue whose checkboxes the steps tick; it must be on the board
issue_was: ui/an-old-slug      # optional: the issue the steps were written for, when it left the board
title: One line for reports and the overlay
scenario: basic                # the known starting state every step uses
seed: 4127                     # optional: anything random is seeded
session_checks: {}             # run-wide checks: layout, console/log errors, sizes

steps:
  - id: TP3                    # the issue's checkbox id (issue-cli checklist)
    title: One line
    from: TP2                  # optional: replay TP2's setup and act first
    setup: []                  # actions that bring the step to its state (both modes)
    act: []                    # the actions under test: ux-test does them, the owner does them in a playtest
    checks: []                 # machine checks, evaluated after act
    targets: []                # ids the overlay highlights: id or {id, note}
    do: What the owner does    # a step with expect: is a judgement step
    expect: What the owner should see
    why: Why it matters
    proves: [AC2]              # optional: the acceptance criteria this step proves
```

The rules:

- `issue:` names an issue on the project's board: `playtest check` refuses
  one that isn't, naming the board's nearest slug. When the issue a session
  was written for leaves the board, point `issue:` at the issue that owns the
  feature now and keep the old slug in `issue_was:`. The step ids stay the
  old issue's box ids, so check reads them for shape only, and moving the
  session is not adding steps to another issue's session.
- A step's `id` is a checkbox id from the issue (`issue-cli checklist <slug>`
  shows them, e.g. `TP3`). That is how a result finds its box. See
  [How a step id maps to a box](#how-a-step-id-maps-to-a-box).
- **A step with `expect:` is a judgement step.** Only judgement steps reach
  the owner. A step without one is machine-only.
- `proves:` lists the acceptance criteria the step shows working (ids from
  the issue's `## Acceptance Criteria`). Copy it into the step's result, so
  `issue-cli prove` finds the link with no extra call; the step's latest
  verdict is the link's check. Reject ids that aren't the issue's criteria.
- `proves:` on a judgement step makes that criterion the owner's: only their
  pass or their own tick closes it. A machine step, a `Proves:` trailer or a
  test proving the same criterion never ticks it, so an agent's `check` is
  refused and the issue can close with the box open. Prove a criterion one
  way: if a machine step is the proof, leave `proves:` off the judgement step;
  if the step is automated, drop its `do:` and `expect:`.
  `make playtest-check` warns, at the session file and line, when an open
  issue's judgement step lists a criterion in `proves:` that is not ticked
  yet, so the author learns the criterion is the owner's before
  `prove --run` says so (leave it when the owner is meant to check it); it
  warns when an open issue's judgement step and machine step prove the same
  criterion; `issue-cli prove <slug> --list` and the
  transition into the `criteria_proven` gate warn when a judgement step
  lists one a test or commit link (a `Proves:` trailer or `prove --test`)
  also proves, naming the step to drop `proves:` from. A warning, not a gate.
  Details: docs/Workflow/proof.md, Owner checks.
- Every step starts fresh from its scenario, so steps never depend on the
  order they ran in, and any step can be replayed alone.
- The actions and checks are each project's own vocabulary. Name them after
  what your app has (a web app clicks targets; a game also has probes and
  rigs).
- Check shape as well as content. A screen whose styles failed to load
  still has all its text, so give the vocabulary a way to say where things
  are and that styling applied (the web runner's `beside`, `below`, `size`
  and `styles_applied`; a game's `primary`).

#### How a step id maps to a box

A step id must be a checkbox id of the session's issue: `make playtest-check`
(in `make validate`) fails a session whose step id the issue has no box for.
Add the box first (`issue-cli check-add`), or, in design, use the `TP` ids the
Test Plan will get (below).

A box id is its `## ` section's abbreviation followed by the box's
position in that section, counting ticked boxes, unticked boxes and
removed-box slots (`<!-- removed … -->`). `issue-cli checklist <slug>`
prints them; read the ids from there, not from the heading.

- The abbreviation is the initials of the heading's words: `## Test Plan`
  gives `TP`, `## Acceptance Criteria` gives `AC`.
- A one-word heading gives its first letter: `## Reports` gives `R` (so
  its boxes are `R1`, `R2`, not `RP1`).
- When an earlier section already took that abbreviation, the first word
  grows one letter at a time: after `## Repro` took `R`, `## Reports`
  gives `Re`. The sections are taken in order of their first box.
- Ids never shift once a box exists: ticking, editing or removing a box
  (`check-remove` leaves a slot) keeps every other id.

A session written in design, before in progress appends `## Test Plan`,
can already use `TP1`, `TP2`, …: when the Test Plan is appended, it
starts with one box per such step (`TP1: <step title> (playtest <session>)`,
a gap kept as a removed slot), and its own boxes number after them
(`TP4` …). The session is read from the issue's worktree, then the
checkout. A Test Plan that already exists is never renumbered.

When a step is renumbered or removed in the session file, a run made
before still lists the old id. `issue-cli prove <slug> --list` shows that
run's `proves:` link as `stale: <session> has no step <id> now` and it
proves nothing; run the session again to link the new id.

### A run's results.yaml

Keep every run in a gitignored folder,
`.playtest/runs/<session>/<time>-<mode>/`, holding `results.yaml`, logs and
screenshots:

```yaml
session: board-basics
issue: ui/some-issue-slug
mode: auto                     # auto (ux-test) or judge (playtest)
build: 3f2a1c9+ab12cd34        # the commit, plus a hash of local changes
started: 2026-10-21T12:54:53+02:00
steps:
  - id: TP3
    title: …
    judgement_step: true
    status: pass               # pass | fail | skip | pending
    proves: [AC2]              # copied from the session step, when it has one
    duration_ms: 4210          # the step's time at every size, setup included (REPEAT ignores it)
    viewports:                 # or resolutions: one entry per size, each with its checks, layout, errors, screenshot
      - viewport: 1440x900
        status: pass
        screenshot: shots/TP3-1440x900.png   # relative to the run folder
    judge:                     # judge runs only
      status: fail
      note: the hover card hides the drop target
      screenshot: shots/TP3-fail.png
      checks: []
      opinions: [{ target: board.search, note: too small }]
reduced: "2026-11-22"          # set when the shots were shrunk (below)
```

- **Paths:** `screenshot:` is relative to the run folder, so a run that moves still finds its shots. A reader resolves
  a shot as `shots/<file name>` next to `results.yaml`, which also covers older runs with absolute paths.
- **Own sessions only:** an auto run keeps the shots of the run's own issue's sessions. The own issue is `-issue`, else
  the `work/<slug>` branch the repo is on. Another issue's session keeps its `results.yaml` and the shots of failing
  sizes, nothing else, and ux-test prints "shots kept for <issue> only" once. Judge runs keep every shot. With no own
  issue (on main) every shot is kept.
- **A session asked for by name** (`-s`, `make ux-test S=<session>`) keeps its shots whoever's it is. When it is
  another issue's and the repo is a linked worktree, its run goes to the project root's `.playtest/runs/`, not the
  worktree's: the Evidence tab reads only the root and the issue's own worktree, and prune clears other issues' runs
  from a worktree. The runner prints where the run went.
- **At done:** `issue-cli transition <slug> --to done` keeps the latest auto and judge run of each of the issue's own
  sessions (a game's `ux-test` / `playtest` count as auto / judge), moves them to the project root's `.playtest/runs/`
  and deletes the rest of the worktree's runs and the runner's cached binaries (`runs/.bin`), so removing the worktree
  keeps the evidence. An own run is deleted only when a newer run of its session and mode is kept; the run a kept
  `-cached` run takes its shots from, an own run of another mode and a run it can't classify are kept too. It prints
  `archived N of M runs, deleted K` (a ⚠ when none of the issue's M runs was archived).
  `issue-cli playtest prune <slug> | --all [--dry-run]` does the same for worktrees that already exist (an open issue
  only loses other issues' runs).
- **Reduced:** the viewer's daily health pass shrinks the shots of issues done `health.shrink_shots_after_days` ago
  (default 30, `0` off), in `shots/` or beside `results.yaml`, to JPEGs at most 720 px wide and three screens tall,
  and sets `reduced:`. Every check and verdict stays. A scenario under `playtest/scenarios/` that commits `.playtest/runs`
  sets `shrink_shots_after_days: 0` in its workflow, or its dated shots go when they age out and a page's `.png` link
  gives a 404 (`TestScenarioShotsDontAgeOut`).

#### What the viewer reads

The issue page's Evidence and Timeline tabs, and the proof links, read every `results.yaml` whose `issue:` is the
issue, in the project checkout's and the issue worktree's `.playtest/runs/`. They read two schemas, converted to one
when the file is loaded:

| | This repo's runner (above) | A game's runner (Kestrel) |
|:--|:--|:--|
| `started:` | RFC 3339 with an offset | also local time with no offset (`2026-10-24T11:04:20`) |
| `mode:` | `auto` / `judge` | `ux-test` / `playtest` (read as `auto` / `judge`) |
| Judgement step | `judgement_step: true` | `judgement: true` |
| Your verdict | `judge.status` | `verdict:` on the step |
| Screen sizes and shots | `viewports[].viewport`, `.screenshot` | `screenshots: [MV3@1920x1080.png]`: one view per `@WxH` in a name or `layout[].resolution` |
| Checks | `viewports[].checks[]`: `check`, `pass`, `actual` | `checks[]` on the step: `kind` + `subject`, `passed`, `reason` (on every view) |
| Layout | `viewports[].layout[]`: the broken rules | `layout[]`: every rule per `resolution`, `passed`, `failures[]` |
| Shot file | `shots/<name>` in the run folder | `<name>` beside `results.yaml` |

Also read: `id`, `title`, `status`, `proves`, `session`, `issue`, `build`, `reduced`. A run whose `started:` or YAML
can't be read is listed at the top of both tabs, not dropped silently.

- **Shots:** each step a criterion points to (`proves:` or a link) gets its shot from the newest run that has the shot
  file, so a run that saved none (a game's `-cached` replay) is passed over. When no step proves a criterion, the
  Shots card shows every step of each session's latest ux-test run instead. Add `proves: [AC…]` to the session steps
  so shots line up with criteria.

### The e2e results file (for local CI)

When `CI_RESULTS_DIR` is set (a local CI run, see Local CI: Test results in `docs/workflow.md`), ux-test also writes `$CI_RESULTS_DIR/e2e.json`, or the path given with `-results`. It covers every session it ran:

```json
{"started": "2026-10-23T18:00:00Z", "finished": "2026-10-23T18:03:10Z",
 "sessions": [{"session": "board-basics", "issue": "ui/some-issue-slug", "duration_ms": 60000,
               "steps": [{"id": "TP3", "status": "pass", "duration_ms": 20000}]}]}
```

A `ci.run` entry `{kind: e2e, format: playtest, file: e2e.json}` feeds it to the health tests family. Another project's runner (Kestrel's GPU ux-test) can write the same shape. A step is one test, a session one part, and the issue slug's first segment the area.

### Four commands

| Command | What it does |
|:--|:--|
| check | Validates every session with no app running: schema, action and check names, targets that exist, scenarios that exist, step ids that are checkboxes in the issue. Part of the project's test target. |
| ux-test | Runs the machine checks. Exits non-zero on any failure. `REPEAT=2` runs twice and fails on any difference. |
| playtest | The owner's judgement steps, in an overlay on the real UI: highlighted targets, DO / EXPECT / WHY, live checks, Pass / Fail / Skip / Replay, opinions on elements. |
| report | Prints what the last runs mean for the issue. With `APPLY=1` it ticks the boxes that passed with `issue-cli check <slug> <ids…>`, and posts each failure and opinion with `issue-cli comment <slug> --text "playtest: …"`. |

The report ticks a box when:

- **Machine step:** its ux-test passed.
- **Judgement step:** the owner passed it, and its machine checks (if any)
  passed too.

The report posts each failure and each opinion as a comment, only once.

### Pitfalls

Each of these cost a failed ux-test round before it was written down.
`check` refuses the first four; the rest it can't see.

- **`*` and `#` are one whole segment.** `board.column.*` matches
  `board.column.backlog`; `status-*` or `board.col*` is a literal that
  matches nothing.
- **`open` goes under `act:`** (or `setup:`), never `checks:`. The same
  holds for every action (click, type, cli as an action…).
- **Test ids are lower snake case with dots.** A dash or capital in a
  listed id fails `TestIDsAreWellFormed` in `make validate`; a dash is fine
  only inside the value a `*` matches (a slug).
- **A value that starts with a quote ends at the closing quote.**
  `expect: "Saved" shows on the card` is a YAML error; quote the whole
  value: `expect: '"Saved" shows on the card'`.
- **Checks run after `act:`.** A step that clicks a filter can't also check
  the unfiltered page: give that its own step (`from:` the earlier one).
- **Zero-size boxes are invisible.** `count`, `visible` and the layout
  `styles_applied` rule only see elements with a non-zero box: a straight
  SVG path (zero height) or an empty span counts as absent. Point at its
  container instead.
- **Test ids a script sets must also appear in a template.**
  `TestTemplateTestIDs` scans the templates (and `dataset.testid = '…'` in
  static JS); an id built some other way in JS isn't listed. Put the id on
  a template element, or set it in the `dataset.testid = 'x.' + i` form.
- **Scenario box ids come from the section heading.** `## Reports` gives
  `R1`, not `RP1`: read the ids with `issue-cli checklist` on the scenario
  board, don't guess them.
- **A `slug:` pin in a scenario issue is folder-relative.** In
  `tracker/UI/x.md`, `slug: x` gives the slug `ui/x`; don't write the full
  slug in the pin.
- **The `http` check is not signed in as the owner.** An owner-only GET
  answers 403 there; check the 403, and the page itself in the browser.
- **The viewer writes today's health snapshot at start**, over a dated
  fixture snapshot. A session that needs the fixture's numbers adds
  `cli: [health, snapshot]` (or the fixture write) to its `setup:`.

### Wiring it into the workflow

Add these to the project's `workflow.yaml`. The bundled `development`
template has opt-in wording to adapt.

- **In progress, Test Plan:**
  - "Playtest session covers the Manual steps (step id = checkbox id) and
    `make playtest-check` passes (or N/A with reason)".
  - New UI elements a step points at get a test id.
- **Testing:** "`make ux-test ISSUE=<slug> REPEAT=2` passes, run once before
  handoff (or N/A with reason)".
- **Human-testing prompt:** the owner runs `make playtest ISSUE=<slug>`, then
  `make playtest-report ISSUE=<slug> APPLY=1`.

### Playtests for the agents only (`playtest:`)

A top-level `playtest:` key in `workflow.yaml` says who runs the sessions:

```yaml
playtest: agents   # owner (default) | agents | off
```

- `owner` (or no key): agents run `make ux-test`, the owner runs
  `make playtest`. An issue in human-testing with a session that has no
  judged run shows "Playtest <slug>" in Waiting on you, a playtest step on
  the issue page and a playtest marker on its card.
- `agents`: agents still write sessions and run `make ux-test`; nothing asks
  the owner to run one. Reword the human-testing prompt so it doesn't either.
- `off`: the project has no playtests; same for the owner as `agents`.

Code that shows an owner-facing playtest action asks
`wf.PlaytestForOwner()` (internal/tracker) rather than reading the key.
This repo's own workflow.yaml sets `playtest: agents`.

### Run it from the page (`playtest_command:`, `playtest_report:`)

With the owner's playtest on, the viewer offers **▶ Run playtest** wherever
it says one is due: the station's playtest step and the Evidence tab's
Playtest card. The click opens tmux window
`playtest-<slug>` in the checkout that holds the session (the issue's
worktree first), with `PLAYTEST_PROJECT=<project>` and `PLAYTEST_CHROME`
(the viewer's own, else on a Mac the newest Chrome for Testing in
Playwright's cache), and runs the project's command. The page says it is
running until the window closes, then lists each step of the judge runs
started since the click and shows **Tick passed boxes**, which runs the
report command in the same window and reloads the page when it ends.
Nothing is ticked without that click.

```yaml
playtest_command: "make playtest ISSUE={slug}"                  # the default
playtest_report: "make playtest-report ISSUE={slug} APPLY=1"     # the default
```

`{slug}` is the issue's slug. Set both when your runner is not this repo's
make targets; a department's own workflow file uses Product's unless it
sets them. The page's copy line shows the same command. The endpoint is
`POST /p/<project>/issue/<slug>/playtest` (`?report=1` for the report) and
`GET` for the state (`handlers_playtest.go`); `cmd/playtest` also falls back
to Playwright's Chrome when none is on the PATH.

## Building one for your project

1. **Label what steps point at.** Give every element a stable id
   (`page.area.element`), listed in one file. Add a test that fails when the
   UI and that list drift apart.
2. **Make scenarios.** A scenario is a named starting state that a step can
   rebuild from nothing: fixtures, an isolated config, temp state, and a
   fixed seed and clock where it matters. The runner owns the isolation
   (separate HOME, config, sockets and ports), so a session can't get it
   wrong.
3. **Write check** first. It is cheap, and it catches most mistakes.
4. **Write ux-test.** For each step, start on a scenario no earlier step
   changed (a fresh one, or one a read-only step handed on), run `from`, then
   `setup`, then `act`, then the checks. Wait for conditions with a budget
   and never sleep blindly. Take a screenshot per step and size. Dump the
   available targets into a failing step's log.
5. **Write the overlay.** Show it only for judgement steps. Inject it from
   outside, so the product ships without it. Implement the checks once and
   use them both in ux-test and live in the overlay.
6. **Write report** on top of `issue-cli check` and `issue-cli comment`.
7. **Add make targets** (`playtest-check`, `ux-test`, `playtest`,
   `playtest-report`) and wire the workflow as above.
