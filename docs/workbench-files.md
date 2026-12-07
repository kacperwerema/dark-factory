---
title: "Workbench Files: Metrics and Knobs"
order: 8
---

# Workbench files: metrics and knobs

The **Metrics** view (`/p/<project>/metrics`) and the system-page panels show a project's guard metrics and tuning knobs. They read JSON files that the project writes, such as a probe run or a knob export. The viewer never stores values or targets, and it never parses source code: change the files in the repo, and the page reloads.

The same block also points the viewer at the project's own HTML pages: a custom Status page and extra sidebar pages, shown sandboxed. See [Project pages](#project-pages-status_page-pages).

`workbench.release_candidates: true` puts a release candidate before each release. It changes no files and only affects the Status page's Waiting for release card ([UI](UI/overview.md)) and the lead brief. The flow is in [Roadmap: Cutting a release](roadmap.md#cutting-a-release-candidate-soak-publish).

The engine also writes files of its own here: [Health snapshots](#health-snapshots), the project's size and workflow measured each day into `.health/snapshots/`.

A project points at the files in the optional `workbench:` block of its `workflow.yaml`. Every path is relative to the project root. Validation rejects absolute paths and paths that leave the root, and the reader refuses symlinks that leave it and files over 2 MB.

```yaml
workbench:
  metrics:
    probe_results: docs/balance/snapshot.json   # glob allowed: the newest run.date is the master run
    targets: docs/balance/targets.json          # optional: bands kept apart from the results
  tuning:
    - build/workbench/knobs.json                # knob export files
  systems:
    Sim:
      paths: [src/sim/, "**/*Sim*.cs"]             # the system's code: the Systems page code map
      metrics: [full-holds, stage-share, open-*]   # ids, globs allowed
      knobs: [OpeningPrep, Role*]                  # names, globs allowed
      families:
        Play calls:
          umbrella: ai/play-calls
          metrics: [dominant-plays]                # a family's list wins over its system's
```

- **Metrics entry:** with `metrics` or `tuning` set, the sidebar shows **Metrics** after Balance, with a red "N off" when any master metric is off.
- **Branches only:** a git project with neither key still gets the entry, labelled **Branches** and showing only the Branches tab.
- **System paths:** `paths:` on a system are repo globs of its code, relative to the repository root. The Systems page code map reads them and stops being a draft once every system has them ([UI: The Systems page code map](UI/overview.md#the-systems-page-code-map)); a system's own Workshop page lists exactly its files ([UI: The Workshop page](UI/overview.md#the-workshop-page-one-system)). `issue-cli health lint` warns on a glob that matches no file.

## Metric run (`metrics.probe_results`)

```json
{
  "run": {"date": "2026-09-29", "commit": "208225f", "n": 200, "command": "make balance", "dirty": false},
  "metrics": [
    {"id": "stuck", "name": "Stuck fighters in the run", "group": "Headline",
     "band": {"min": null, "max": 0, "unit": "count", "max_exclusive": false},
     "value": 10, "n": null, "verdict": "fail", "probe": "Pacing", "source": "et-core §12"}
  ]
}
```

- **Required fields:** only `metrics[].id` and `metrics[].value`.
  - Without `name`, the id is shown.
  - Without `band`, the Target shows "—" and a banner names the file and the missing fields.
  - A top-level `date`, `commit` and `n` stand in for a missing `run` header, so rust-manager's current `snapshot.json` reads as it is.
- **`value`:** a number, or a string that is shown as written (`"n/a"`).
- **`verdict`:** `pass`/`ok`, `near`, `fail`/`off` or `notmeasured`, in any case. When it is missing, the viewer works it out from the band, as ok or off. Only the file can say "near", because the noise margin is the project's own maths.
- **`band.unit`:** controls formatting only.
  - `pct` and `share` show as `7%`;
  - `count` shows `0.28`;
  - `seconds` shows `132 s`;
  - `ms` shows `268 ms`;
  - `points` shows `+2`.
- **`group`:** splits the table into sections, such as Headline and Slice.
- **The master run:** when the glob matches several files, the newest `run.date` is the master run (ties go to the newest file). Older matches are ignored, not merged.
- **Run age:** the Master run card counts the commits since `run.commit` that touch the knob files' folders, or every commit when there is no knob export ("191 commits to Sim/ since this run").

## Metric targets (`metrics.targets`, optional)

```json
{"metrics": [{"id": "stuck", "name": "Stuck fighters in the run", "group": "Headline", "band": {"max": 0, "unit": "count"}, "source": "et-core §12"}]}
```

- **Merging:** the targets file wins for `name`, `group`, `band` and `source`, and the run supplies `value`, `n` and `verdict`.
- **A target with no run row** is listed as "not measured".

## Branch values

Metrics are matched by `id` alone, with no fuzzy matching, so a rename shows as one metric removed and another added. For each open branch (see [Branches](#branches)), the viewer looks for the branch's own run at the same relative path:

1. **In the branch's worktree.** The file may be uncommitted and newer than anything committed.
2. **Committed on the branch** (`git show <branch>:<path>`), for a branch without a worktree. Its cell is marked "committed".

A branch value is shown only when it differs from master's. Otherwise the cell shows "—".

| Case | What the Branch cell shows |
|:--|:--|
| The run's `run.commit` is older than the branch head | "run N commits behind"; "run from another branch" when the commit is not on the branch |
| The branch's file has a different `band` for the id (and no targets file sets one) | "band ≥ 10% on branch"; the branch verdict is checked against that band |
| An id only in the branch run | its own row, Master "—", and a "branch only" chip |
| A master id missing from a branch run that has other rows | "not measured on <branch>" |

## Knob export (`tuning`)

```json
{"knobs": [{"name": "OpeningPrep", "value": "20", "comment": "stage 1: the defenders' set-up before the clock starts", "file": "Sim/Tuning.cs", "line": 11}]}
```

- **`value`:** printed as given; a number or a boolean is turned into text.
- **`file` and `line`:** where the knob lives in the repo. A knob without them shows no history.
- **History:** one `git log -p` per knob file on the main checkout. A commit counts as a change when its changed lines assign the knob's name (`Name = value` or `Name: value`), giving `30 → 20 · Play calls balance pass 2`. Up to 10 changes are kept.
- **Branch edits:** each open branch's diff against its merge-base, read the same way. These give the Knobs tab's "also edited on N branches" chip.

Generate the export from the code (a probe test, reflection, a script), never by hand, so it matches what the code really does.

## Branches

The Branches tab and the station's Shared files row use git only; no file is involved.

- **Open branches:** every git worktree except the main checkout, plus unmerged `work/*` branches whose issue exists and is not done or parked. A branch maps to its issue by name: `work/<slug>`.
- **The base a branch is compared with:**
  1. the open branch its head descends from (it was forked from that branch);
  2. otherwise, main (`origin/HEAD`, then `main`, then `master`).
- **Hot files:** a file changed on two or more open branches. "Hot" means three or more.
- **Shared changes:** a change is marked shared, and hidden by default, when it is not real overlap. That is either:
  - a branch carrying another branch's commits (forked from it): the commits count once, for the branch nearer the fork point;
  - the change of a branch that another branch touching the file is stacked on.
- **Cost:** git calls time out after 5 s, so a slow repo shows "git timed out" rather than hanging the page. Calls keyed by commit sha are cached for the life of the server.

## Dependencies

- **`depends_on`** in an issue's frontmatter lists the issues it waits on. See [Issue File Format](issue-format.md#frontmatter-fields). When one of them has a live worker, the Workshop Board shows this issue's worker as waiting on an agent, as for `blocked_on`.
- **Decided by** lists the decisions an issue's body cites (`slug#D-n`), with their state from the [decisions index](issue-format.md#decisions).
- **Where they show:** both appear on the station, on the Branches tab and in `issue-cli show`.

## Example: rust-manager

rust-manager writes `docs/balance/snapshot.json` with `make balance` (Tests/Balance/Report.cs). The file has ids, values, n and verdicts, but no bands or names, so the view shows its 39 metrics with the "no band" banner. To fill the view:

- **Bands and names:** `make balance` adds `name`, `group` and `band` from `Tests/Balance/Targets.cs`, plus a `run` header.
- **Branch values:** `make balance-check` writes its partial snapshot into the worktree at the same path.
- **Knobs:** a `make knobs` export of `Sim/Tuning.cs` fills the Knobs tab.

## Health snapshots

A project health snapshot is a dated JSON file. Its families record:

- how big the project is and what shape it is in
- how its tests run
- how its workflow is going
- what the newest agent review thought

Every snapshot also gets the derived health score. Snapshots build up into a history read by:

- the Health view (`/p/<project>/health`)
- the Stats page (`/p/<project>/stats`) and `/stats`, which compares the projects
- later, the "getting worse" alerts

`issue-cli health` prints the latest one.

- **Where:** `.health/snapshots/<YYYY-MM-DD>T<HHMM>.json` (local time) in the main checkout. `.health/` writes its own `.gitignore`, so the snapshots stay on this machine and no repo has to ignore them.
- **When:**
  - **Daily:** the viewer looks every 10 minutes and takes one for each project (once per repository) that has none from today.
  - **After CI:** `issue-cli ci run` takes one after each default-tier run, red or green, at the commit it tested. A failed snapshot prints `health: no snapshot: <why>` and never changes the CI result.
  - **By hand:** `issue-cli health snapshot`.
  - **After a review:** `issue-cli health review record` takes one (trigger `review`), so the new opinion shows at once.
  - **The past:** `issue-cli health backfill [--days 90]` computes one snapshot for each past day that has none, as it stood at 23:59 that day: the codebase at the commit the branch had then, the workflow over the issues done by then. Days before the branch's first commit get the workflow rows only; the milestone family only knows the present and is left out. A new project gets its trend lines on day one this way.
- **Who:** every project in a git repository. `health.off: true` turns snapshots off, and a project outside git is skipped.
- **Kept:** every snapshot from the last 35 days, and after that the last snapshot of each day. A snapshot in the same minute replaces the earlier one.

### File

```json
{
  "run": {"date": "2026-10-23T14:05", "project": "issue-viewer", "branch": "main", "commit": "c55d815", "trigger": "daily", "duration_ms": 412},
  "families": {"codebase": {"ms": 380, "metrics": 142}, "tests": {"ms": 4, "metrics": 9, "warnings": ["health.e2e_sessions (default playtest/sessions/*.yaml) matched no file, so no e2e session rows"]}, "workflow": {"ms": 20000, "metrics": 0, "error": "timed out after 20s"}},
  "metrics": [
    {"id": "codebase.lines{kind=code}", "metric": "codebase.lines", "labels": {"kind": "code"}, "value": 61082, "name": "Lines in text files", "group": "codebase", "band": {"unit": "count"}}
  ]
}
```

- **`run.trigger`:** `daily`, `ci`, `manual`, `backfill` or `review`.
- **`families`:** one entry per registered family, with its time, row count and `hint` (see [Adding a family](#adding-a-family)). A family that fails, panics or runs past its timeout gets `error`, and its rows are missing. The other families are still written. `warnings` lists what a family could not measure as configured, such as a glob that matched no file; its rows are still written. `issue-cli health` prints each one under the family's line (`⚠ …`), and the Health view lists them under Derived health.
- **Rows:**
  - `metric` and `labels` are the series key.
  - `id` is `metric{k=v,...}` with the labels sorted, or the bare name when there are no labels.
  - `group` is the family. `name` is the metric's one-line description.
  - `band.unit` is `count`, `seconds`, `share` (0..1) or `bytes`.
  - Rows keep the Metrics view's row shape (`id`, `value`, `name`, `group`, `band`).
- **Names:** `<family>.<snake_case path>`, with snake_case label keys and `all` for a rollup row. Names are stable: a rename breaks every chart drawn from them.

### Config (`health:` in workflow.yaml, all optional)

```yaml
health:
  big_file_lines: 1000                  # a big file has more lines than this
  test_globs: ["**/*_test.go", "**/*Tests.cs"]   # replaces the defaults
  exclude: ["vendor/**", "**/*.min.js"] # left out of the codebase counts
  timeout: 20s                          # per family
  off: false                            # true: no snapshots
  limits:                               # the Stats page gauges' thresholds
    waiting_share: 0.25                 # share of issue time waiting on you
    big_files: 10                       # files over big_file_lines
  e2e_sessions: ["playtest/sessions/*.yaml"]   # the tests family's playtest sessions (default)
  long_func_lines: 80                   # a long function has more lines than this
  shrink_shots_after_days: 30           # shrink playtest shots of issues done this long ago (0: never)
  score:                                # override a derived-score component
    unit_wait: {good: 60s, bad: 240s, weight: 20}
    e2e_coverage: {weight: 0}           # 0 turns a component off
```

- **Globs:** `**` matches any number of folders. A glob without a `/` matches the file name in any folder, as in `.gitignore`.
- **Limits:** a key left out takes its default (above); `0` turns that limit off, and a negative value fails validation. The "getting worse" alerts are meant to share this block.
- **Default test globs:** `**/*_test.go`, `**/*Tests.cs`, `**/*Test.cs`, `**/*.test.js`, `**/*.test.ts`, `**/test_*.py` and `**/*_test.py`.
- **Score bounds:** `good` and `bad` take a number, a duration (`60s`, `10m`: seconds) or a percentage (`5%`: 0.05). See [Scores](#scores).
- **Kestrel:** sets `e2e_sessions: ["Data/Scenarios/*.yaml"]`.
- **Shrinking shots:** once a day, after the daily snapshot, the viewer shrinks the playtest shots in the project root's `.playtest/runs/` whose issue has been done `shrink_shots_after_days` days (default 30; `0` turns it off, a negative value fails validation). Each PNG, in the run's `shots/` or beside its `results.yaml` (a game's runner saves them there), becomes a JPEG at most 720 px wide and three screens tall, cut from the top, and the run's `results.yaml` points at the new names (`screenshot:`, or a game's `screenshots:` list) and gets `reduced: <date>`; every check and verdict stays. It logs one line per project when it changed something (`health: <project>: shrank shots of 4 issues done before 2026-09-23: 15.2 MB → 1.9 MB`). Runs reach the root at done, see [`playtest prune`](CLI/overview.md#playtest-prune).

### The codebase family

It reads git objects at the head of the main branch: one `git ls-tree`, then one `git cat-file --batch`. It never reads the working tree, so uncommitted changes in the main checkout don't count. The branch is `ci.branch`, else the branch checked out in the main checkout. On Kestrel (3,300 files, 160 MB) it takes under a second.

- **Left out:** `exclude` matches, the project's issues dir when it is inside the repo, `.worktrees/` and `.health/`. Symlinks and submodules are skipped too.
- **Binary files:** a file with a NUL byte in its first 8 KB, or a file over 2 MB, is counted in `codebase.binary_files` and nowhere else.
- **Kinds:**
  - `code` is a source language (Go, C#, JS/TS, Python, Rust, shell, CSS, HTML, templates and so on).
  - `test` is a code file that matches `test_globs`. When no code file matches, the family warns "health.test_globs (…) matched no code file", naming the configured globs or "default" and the defaults.
  - `docs` is Markdown, txt, rst and adoc.
  - `data` is JSON, YAML, TOML, XML, CSV and SVG.
  - `other` is any other text file.
- **Languages:** the extension decides the language. Unknown extensions all count as `other`, so the `lang` labels stay a short, stable set.

| Metric | Labels | Value |
|:--|:--|:--|
| `codebase.files`, `codebase.lines` | `kind`: code, test, docs, data, other (all five, 0 when empty) | text files and lines by kind |
| `codebase.files`, `codebase.lines` | `area`: the top-level folder, `.` for files at the root | by area |
| `codebase.files`, `codebase.lines` | `lang`: go, csharp, js, markdown, yaml, ... , other | by language |
| `codebase.source_lines` | none | code + test lines |
| `codebase.test_ratio` | none | test lines / code lines (`share`) |
| `codebase.binary_files` | none | binary files and files over 2 MB |
| `codebase.big_files` | none | files over `big_file_lines` |
| `codebase.big_file.lines` | `path` | the 20 biggest of them, by lines |
| `codebase.growth.files`, `codebase.growth.lines` | `kind`, `window`: 7d or 30d | the change over the window |
| `codebase.growth.base_age_days` | `window` | how old the comparison point actually is, in days |

**Growth** compares the kind totals with the newest snapshot taken at or before 7 (or 30) days ago. When no such snapshot exists, as on a new install, the family measures the tree where the branch stood then:

1. **The branch's reflog**, which is exact.
2. **Commit dates**, when the reflog doesn't go back that far: the newest commit made at or before that date.

A repository younger than the window has no growth rows for that window.

### The workflow family

Where the time goes, from `internal/timeline`: every issue done in the last 30 days goes through the same `Load` and `Split` as its Timeline tab (`?tab=timeline`), so a project number and the tab never disagree. An issue counts when its last transition to `done` in the stats sidecar falls in the window. The time rules (agent, waiting on you, idle, rework, the 15 min gap) are in [Workflow Stats](workflow-stats.md), "Timeline tab". The Stats page shows the same numbers, as charts and tables, from the same aggregate (cached per project).

- **Left out:** issues not done or done earlier, and done issues with no recorded transition to `done` (counted in `workflow.unread`).
- **No CLI calls:** an issue without clilog records counts for `cycle` and `status.total` only, and in `workflow.issues_unsplit`.
- **Labels:** `type` is the issue's `type:` (`none` without one) or `all`. `status` is a workflow status. `transition` is `from→to`. Percentiles are nearest-rank over the issues in the row.
- **Gate failures:** refused `transition` calls need the `exit` and `err_class` that clilog records carry from v0.54 on. `dry_run=true` is the agent checking with `--dry-run` before it asks, as the guidance tells it to; `false` is a real attempt.

| Metric | Labels | Value |
|:--|:--|:--|
| `workflow.issues` | `type` | issues done in the window |
| `workflow.issues_unsplit` | `type` | of those, issues without CLI calls |
| `workflow.unread` | none | done issues with no recorded transition to done |
| `workflow.cycle.p50`, `.p90` | `type` | life from the first dispatch (else the agent's first call) to done, `seconds` |
| `workflow.status.total.p50`, `.p90` | `status`, `type` | time in the status, `seconds` |
| `workflow.status.working.p50`, `.p90` | `status`, `type` | agent working in the status, rework included |
| `workflow.status.waiting.p50`, `.p90` | `status`, `type` | waiting on the owner in the status |
| `workflow.status.idle.p50`, `.p90` | `status`, `type` | idle in the status |
| `workflow.approvals` | `transition` | approvals recorded at the transition |
| `workflow.approval_wait.p50`, `.p90` | `transition` | from the agent's last call in the status to the approval, `seconds` |
| `workflow.rework.loops` | `type` | rework loops: backward transitions and failed playtests from testing on |
| `workflow.rework.backward` | `type` | backward transitions |
| `workflow.rework.share` | `type` | agent time inside rework loops / agent working time (`share`) |
| `workflow.dispatches.p50`, `.p90` | `type` | agent dispatches per issue (recorded from v0.54 on) |
| `workflow.working.p50`, `.p90` | `type` | agent working time per issue, over the issues with CLI calls, `seconds` |
| `workflow.time.working`, `.waiting`, `.idle` | `type` | agent working, waiting on the owner and idle time summed over the issues with CLI calls, `seconds` |
| `workflow.time.share` | `kind`: waiting | waiting on the owner / (working + waiting + idle) over all types (`share`); only when there is split time |
| `workflow.gate_failures` | `transition`, `err_class`, `dry_run` | refused transition calls |

On Kestrel (813 issues, 65 in the window) the family takes about half a second.

### The milestone family

The current milestone, from `internal/milestone` (the same `Pick` the Status page's release card uses): the lowest version after the newest release (the changelog's first version heading, else the newest git tag) that still has issues. Optional statuses such as parked are left out of the total.

| Metric | Labels | Value |
|:--|:--|:--|
| `milestone.done` | `version` | its issues in the final status |
| `milestone.total` | `version` | its issues, side statuses left out |

No rows when no version has issues. It knows only the present, so `issue-cli health backfill` leaves it out.

### The tests family

It runs no tests. It reads three sources:

- **Local CI:** the newest run at or before the snapshot that wrote results for each kind, from `ci.run[].results` ([Local CI: Test results](workflow.md#test-results-results)). `internal/ci` plugs the reader in from its own `init()` (`health.SetTestResults`), so `internal/health` imports no package that plugs into it.
- **ux-test runs:** every `results.yaml` under the main checkout's `.playtest/runs` (an issue's own runs move there at done) and local CI's `.worktrees/.ci/.playtest/runs`, started in the 14 calendar days up to the snapshot. A step that failed and passed on one build (the run's `build:`, the short commit plus `+<hash>` for a dirty tree, untracked files' content included) is flaky: nothing changed between the two runs. A run whose checkout changed while its binaries were built is build `unknown` and pairs with no other. Steps that were cached, skipped or pending didn't run and don't count; owner playtest (judge) runs and runs with no build don't either. `internal/ci` plugs this in too (`health.SetE2ERuns`, read by `playtestruns.Flaky`). `.ci/results`' e2e files are made from the same runs, so they are not read again.
- **Sessions:** the playtest session files at the commit (`health.e2e_sessions`).

**Load.** Local CI reads the load average before and after each command that has `results:` entries and keeps the reading whose 1-minute average is the higher, with the core count, on the run's summary: `load` is the 1-minute average, `load5` the 5-minute one, `cores` the cores (in `.ci/runs/<sha>.json`; the snapshot's `tests.load` and `tests.load5`). The CI log's `results:` line says `…, 294.0 s wall, load 16.4 on 14 cores (unit.json)`. A run above its cores marks its slowest tests: the rows' names, the Health view's Slowest tests subtitle and the review pack's slowest-tests line all say so, since those tests may not be slow on their own. The reader is `internal/loadavg`, the same one auto-start holds starts on.

Without results there are no rows for that kind, not zeros. `issue-cli health` then says how to add them. When `e2e_sessions` (configured or the default `playtest/sessions/*.yaml`) matches no file, the family warns "health.e2e_sessions (…) matched no file, so no e2e session rows" instead of writing nothing silently.

| Metric | Labels | Value |
|:--|:--|:--|
| `tests.count` | `kind`: unit, e2e; `result`: all, pass, fail, skip | top-level tests in that run (e2e: playtest steps) |
| `tests.skipped` | `kind`, `reason`: `tool:<name>`, `os:<name>`, `env:<VAR>`, `short`, `checkout:<name>`, `other` | skipped tests in that run by the reason their skip message names ([Skipping a test](testing.md#skipping-a-test)); Go test results only, no rows for a run recorded before 2026-11-29 |
| `tests.subtests` | `kind` | subtests (Go `t.Run`) |
| `tests.wall_seconds` | `kind` | the suite's own wall time (first to last event, or the file's start and finish), not the command's |
| `tests.wall_seconds_best` | `kind`, `window`: 5runs | the lowest wall of the last 5 CI runs with results of that kind (`unit_wait` scores it) |
| `tests.wall_runs` | `kind` | how many runs the best wall was taken from (at most 5) |
| `tests.load`, `tests.cores` | `kind` | load1: the machine's **1-minute** load average around the run (the higher of the readings just before and just after the command with `results:`) and its cores; no rows without a reading |
| `tests.load5` | `kind` | load5: the machine's **5-minute** load average, from the same reading as `tests.load`; it shows whether the load was a spike (load1 well above load5) or lasted. No row without a reading, or for a run recorded before 2026-11-29 |
| `tests.sum_seconds` | `kind` | per-test time summed; more than the wall when tests run in parallel |
| `tests.per_test_ms` | `kind`, `stat`: mean, p50, p90, mean_without_top | per-test runtime, ms; `mean_without_top` is the mean of the tests outside the top part (below) |
| `tests.top_part.per_test_ms`, `tests.top_part.tests`, `tests.top_part.share` | `kind`, `part` | the part with the most summed test time (on dark-factory `internal/bench`, 39% of it on 2026-11-29), set apart: its mean per test (ms), its tests and its share of `tests.sum_seconds`. No rows with one part only, or without the per-test list |
| `tests.run_age_days` | `kind` | how old the CI run is |
| `tests.part.seconds` | `kind`, `part` | the 10 slowest parts (Go package, test class, playtest session): the wall clock's critical path |
| `tests.slow` | `kind` | tests over 1 s (unit) or steps over 30 s (e2e) |
| `tests.count_by_area` | `kind`, `area` | tests per area: the package's top folder (Go), the namespace segment after the test assembly's root (TRX), the class's first segment (JUnit) |
| `tests.slowest.seconds` | `kind`, `test` | the 10 slowest tests (`<package>.<Test>` for Go); when the run's load was above its cores, each row's name says "run under load 15.2 on 14 cores: times inflated" (the id stays the same) |
| `tests.e2e.sessions`, `tests.e2e.steps` | `system` (and `all`) | playtest sessions and steps in the tree, by their issue's system |
| `tests.e2e.coverage` | none | issues done in 90 days whose system has a session / issues done with a system (`share`); only types whose path has the testing status count, so chores, reports and docs never do, and system names that differ only in case are one system |
| `tests.e2e.uncovered` | `system` | issues done in 90 days in a system without a session, counted the same way |

| `tests.e2e.flaky_share` | `window`: 14d | ux-test steps that failed and passed on one build / steps run (`share`) |
| `tests.e2e.flaky_steps`, `tests.e2e.steps_run`, `tests.e2e.runs` | `window`: 14d | the flaky steps, the distinct steps that passed or failed, and the ux-test runs behind the share |
| `tests.e2e.flaky` | `step`: `<session>/<step>` | each flaky step (at most 10), so `issue-cli health --family tests` names them |

With no ux-test run in the window there are no flaky rows, so the score's `flaky` component says "no data" with what fills it (`make ux-test`, or local CI's slow tier), never 0%. No family writes `tests.e2e.estimated_seconds` yet: `e2e_wait` reads only a CI run under 14 days old.

A project whose test classes share one namespace (Kestrel) gets a coarse area split.

### The shape family

It reads the git objects at the snapshot's commit, in the same single pass the codebase family uses. It also reads one `git log --numstat` over the 30 days before the snapshot. Its source files are code files, tests included; function length counts code only.

| Metric | Labels | Value |
|:--|:--|:--|
| `shape.funcs` | `lang` | functions read |
| `shape.func_lines` | `stat`: p50, p90, max | function length in lines, signature to closing brace |
| `shape.long_funcs` | none | functions over `long_func_lines` |
| `shape.long_funcs.share` | none | of all functions (`share`) |
| `shape.long_func.lines` | `path`, `func` | the 20 longest (`Type.Method` for Go methods) |
| `shape.unparsed_files` | `lang` | code files whose functions could not be read: a Go syntax error, or a language without a reader (Ruby, Lua, F#, ...) |
| `shape.big_lines.share` | none | source lines in files over `big_file_lines` / source lines |
| `shape.churn.lines`, `shape.churn.commits` | `path`, `window`: 30d | the 20 most-churned source files: lines added + removed, commits |
| `shape.churn.big_share` | `window`: 30d | the share of that churn in big files |
| `shape.hotspot` | `path` | big files changed in 5+ commits in 30 days: lines × commits |

How functions are read:

- **Go** with `go/parser`, which is exact.
- **Brace languages** (C#, JS/TS, Java, Kotlin, C/C++, Rust, Swift, PHP, shell, shaders) with a scanner. It skips comments, strings and char literals (in shell only `#` at a word start is a comment: `//`, `/*` and `*/` are text, as in `${x//a/b}` or a `*/dir/*` glob) and counts a block whose header has a name and a parameter list, without a control keyword, an assignment or a lambda. Constructors and local functions count; lambdas and initializers don't.
- **Python and GDScript** by indentation after `def` / `func`.
- **Languages without functions** (CSS, HTML, SQL, templates) are not measured.

On Kestrel the family takes about a second and finds 5,600 C# methods.

### The storage family

How much disk the project takes, by area: one walk of the main checkout by a pool of 8 readers (a 13 GB checkout in about 4 s; a cancelled run stops it), sizes from `lstat` (symlinks are not followed), within the family timeout. It only knows the present, so `issue-cli health backfill` leaves it out and the Stats page's **Disk use** card draws its line from the second daily snapshot on. The card lists the newest snapshot's areas with a bar each.

| Metric | Labels | Value |
|:--|:--|:--|
| `storage.total_mb` | none | the checkout, everything included (MB, 2^20 bytes) |
| `storage.git_mb` | none | `.git/` |
| `storage.worktrees_mb` | none | `.worktrees/`, without the worktrees' `.playtest/` and without `.worktrees/.ci` |
| `storage.worktrees` | none | worktrees under `.worktrees/` (count, `.ci` left out) |
| `storage.ci_worktree_mb` | none | local CI's worktree `.worktrees/.ci`, the checkout its runs test (its `.playtest/` included) |
| `storage.playtest_mb` | none | playtest runs and shots: `.playtest/` in the checkout and in every worktree |
| `storage.agent_logs_mb` | none | `.agent-logs/` (clilogs, dispatch prompts) |
| `storage.ci_mb` | none | local CI's `.ci/`: run records and logs, kept red logs (`.ci/red/`), test results |
| `storage.attachments_mb` | none | the issues dir's `attachments/` (walked on its own when it is outside the checkout) |

On this repo (45 worktrees, 3.2 GB) the walk takes about a quarter of a second.

Beside the checkout it counts what the factory fills elsewhere on the machine (`internal/diskuse`): Go's build cache and the agent transcripts. Every worktree is a different path and a build keys its cache entries by directory, so each worktree's builds and tests write their own copy; Go trims only entries unused for 5 days. On 2026-11-16 the cache held 159 GB while the checkout's total said 4.3 GB.

| Metric | Labels | Value |
|:--|:--|:--|
| `storage.gocache_mb` | none | Go's build cache: `$GOCACHE`, else the user cache dir's `go-build` (`~/Library/Caches/go-build` on a Mac). None with `GOCACHE=off` or no folder |
| `storage.gocache_new_mb` | none | cache files created in the 24 hours before the reading, by birth time: what the day wrote before the trim. macOS only (Linux's `stat` has no birth time) |
| `storage.transcripts_mb` | none | the agent transcripts: Claude Code's `projects/` (`$CLAUDE_CONFIG_DIR`, else `~/.claude`) and Codex's `sessions/` (`$CODEX_HOME`, else `~/.codex`) |
| `storage.volume_used_pct` | none | the cache's volume (on macOS the Data volume: `df /` shows the sealed system volume, a few percent), used / (used + available) as `df` counts it (percent) |
| `storage.clean_freed_mb` | none | what the last nightly clean freed, all areas together; its help names when it ran and the volume's use before and after. None without a clean in the last 3 days |

They are the machine's, not the project's, and stay out of `storage.total_mb`. The cache is about a million files (a walk takes 20 s on a busy Mac, as long as the family timeout), so the reading is kept in `$XDG_STATE_HOME/ai-workflow-engine/machine/disk.json` (the last 14) and reused for an hour. A snapshot refreshes it first when it is an hour old, before the families and outside their timeout (that snapshot takes about 20 s longer), and the running viewer's health tick refreshes it in the background. A family that still finds none under an hour old walks with half its time left, then uses the newest reading under 3 days old, with a warning. The net growth a day is the change of `storage.gocache_mb` between two daily snapshots.

**Needs you** lists one row, once across projects, while the cache is over 100 GB (the newest reading, if under 3 days old) or the volume is over 85% used (read live with `statfs`; the page never walks). The row names the nightly clean (below) and how its last run went, or why it waits, and the fix by hand, `go clean -cache`, run in a terminal while no worker is running: a build or test running then fails. A playtest scenario's board reads none of this (`ISSUE_VIEWER_NO_MACHINE=1`), so its counts don't follow the host's disk. The Health page's **Where to look** lists the cache, the day's new entries, the transcripts and the checkout under **Disk outside the checkout**.

### The nightly clean

`issue-cli clean` frees the disk the factory fills, once for the whole machine: every project in projects.yaml. The viewer's health tick (every 10 minutes) starts it detached as `issue-cli clean --if-due` every night after `clean.at` (default 04:00, after local CI's 03:00 nightly tier), and early while the data volume is over 85% used and the last clean is over 6 hours old. Nothing else runs it, and no agent does: a job's run would be an agent spending tokens on work with no judgement in it, and a live worker beside the clean (factory/a-nightly-clean-job-keeps-the-disk-down-go-cache-cap-transcripts-over-14-days-health-snapshots-merged-worktrees-and-playtest-runs#D-1).

Holds are per area (factory/clean-holds-per-area-not-all-at-once-only-the-go-cache-waits-on-a-running-go-test-and-an-over-cap-cache-is-trimmed-by-day), each recorded with why (the Needs you disk row shows it); the next tick tries again:
- mem-guard saying no holds the whole clean: nothing changes;
- a go build, test, vet, run, install or generate, a compiler or linker under the toolchain's `pkg/tool/`, a `*.test` binary, or a live local CI run (`.ci/lock` in any project's main checkout) holds only `gocache`, read right before the areas run (a process list that can't be read holds it too); a CI run also holds its project's `worktrees` (it runs in a linked worktree). The other areas run beside it: `tmp` keeps what a live process holds open. The report's `gocache` line says `waits: <why>`, and a `waited` line lists the areas that waited.

A cache that waited is tried alone (`--if-due`, cache only) on each tick until it runs. In the day the tick also starts the cache alone once the hourly disk reading (taken after the cache last ran) has it over its cap by more than 25% (`clean.CacheOver`), so it can't overshoot by a day's growth between nights (34 GB to 59.7 GB on 2026-11-21). A clean that has waited more than 3 hours, whole or the cache, is said once on the lead tick with the hold that kept it (`clean: waits since …`).

Live workers don't hold it: auto-start keeps workers running around the clock, and the cache loses only its oldest entries, as Go's own trim does beside other builds (a build refreshes an entry's mtime when it uses it). Source: factory/a-nightly-clean-job-keeps-the-disk-down-go-cache-cap-transcripts-over-14-days-health-snapshots-merged-worktrees-and-playtest-runs#D-6 (provisional under YOLO).

| Area | What goes | Limit |
|:--|:--|:--|
| `gocache` | Go's build cache over the cap: the oldest entries by mtime (Go refreshes an entry's mtime when a build uses it) until it is under the cap, so the hot ones stay. Only entries in the two-hex-character entry folders: files, and the `<hash>-d/` folders where Go caches a linked binary of `go run` and `go test` (one entry at the folder's mtime, removed whole, as Go's own trim does) | `clean.gocache_cap_gb`, 40 GB |
| `transcripts` | `*.jsonl` under Claude Code's `projects/` and Codex's `sessions/` last written over N calendar days ago; never a `memory/` folder, never another file, never a live session's file (it is written all the time). A folder a transcript went from goes when that left it empty | `clean.transcript_days`, 14 days |
| `tmp` | entries in `$TMPDIR` the factory and its tests made (`clean.FactoryTmp`: `pt-bins-*`, `com.google.chrome.for.testing.*`, `go-build*`, `issue-cli-*`, `issue-viewer-*`, `dft-*`, `testbin-*`, make's `dark-factory-cover-*.out`, the playtest ones; a name counts only with its random part, so `pt-` takes `pt-123456`, never `pt-notes`), whose newest file is older than the limit and that no live process holds (one `lsof` call: open files, working directories, running executables). Another project's names only under `clean.tmp_prefixes`. `lsof` failing leaves the area alone and says so | `clean.tmp_hours`, 24 h |
| `snapshots <project>` | `.health/snapshots`: the last N calendar days in full, of each older day only the newest | `clean.snapshot_days`, 7 days |
| `worktrees <project>` | as `issue-cli worktrees prune`: merged, clean, idle, not live | its rules |
| `playtest <project>` | as `issue-cli playtest prune --all` | its rules |

The report is one line per area with the MB freed, then the total and the data volume's use before and after. The result is kept in `$XDG_STATE_HOME/ai-workflow-engine/machine/clean.json` (the last 14, the last hold, the cache's wait and when it last ran), a lock beside it lets one clean run at a time, and the viewer's starts log to `clean.log` there. The storage family's `storage.clean_freed_mb` shows the last one. `issue-cli clean --dry-run` reports what each area would free and deletes nothing; a worker may run only that. A test binary or a playtest scenario never cleans (`diskuse.Live`).

The off switches, in projects.yaml (set by hand; the engine never writes it):

```yaml
clean:
  off: true            # clean.off: no clean at all
  at: "04:00"
  gocache_cap_gb: 40
  transcript_days: 14
  snapshot_days: 7
  tmp_hours: 24
  tmp_prefixes: ["orchard-"]   # another project's temp names the tmp area may take
projects:
  - slug: shop
    clean_off: true    # this project's snapshots, worktrees and playtest runs are left alone
```

### The machine family

What the Mac's own daemons cost, for now `fseventsd`, macOS's file-event daemon (`internal/fseventsd`). Every Claude Code and Codex session watches its worktree through it, and its cost grows with the paths its clients have registered, not with the event rate: on 2026-11-15, after 16 days, it ran at ~100% CPU with a 13.2 GB physical footprint, which mem-guard counted as used memory, so worker starts were held. Restarting it brought it to 3 MB.

| Metric | Labels | Value |
|:--|:--|:--|
| `machine.fseventsd_cpu` | none | `ps` %CPU (percent; past 100 on several cores) |
| `machine.fseventsd_footprint_mb` | none | the physical footprint, `top`'s MEM column (MB; `ps` RSS when `top` gives none) |

No root is needed. The running viewer records a reading every 10 minutes (the health watcher's tick) in `$XDG_STATE_HOME/ai-workflow-engine/machine/fseventsd.json`, the last 6; the daily snapshot uses the newest reading from the last half hour, else takes one. Without fseventsd (Linux) there is no metric and no error, and backfill leaves the family out.

**When it runs away:** a footprint over 2 GB on the newest reading, or CPU over 50% on two readings of the same daemon 9 to 30 minutes apart. Then Needs you gets one row (kind `machine`, listed and counted once across projects, like unsent bug reports, and not pushed) with its size, its share of memory and CPU, and `issue-cli status` (status.md) a `Machine:` line. Both name the owner's fix, `sudo killall fseventsd` (launchd starts it again at once). Nothing in the factory runs it. Readings older than half an hour (the viewer was down) say nothing.

### The cli family

What one `issue-cli` call costs before it does any work (`internal/health/cli.go`). Agents make hundreds of calls an issue, and the clilog's duration starts at `main`, after exec and package init, so nothing else times the start.

| Metric | Labels | Value |
|:--|:--|:--|
| `cli.startup_ms` | `cmd=version`, `stat=p50` or `stat=max` | wall time of one `issue-cli version` over 5 runs (ms) |

The family times the `issue-cli` on PATH (the installed build agents call, so the series moves with an install), or else the snapshot's own executable when that is an issue-cli. It runs one untimed warm-up first: the first exec of a new build waits on macOS's first-exec check, about 0.4 s, which is not the code's ([testing.md](testing.md#a-wait-in-macoss-first-exec-check)). Each run is outside any project: its own working folder under the machine's state (`$XDG_STATE_HOME/ai-workflow-engine/machine/cli-startup/<pid>`, removed after the runs, and taken by a later snapshot when a killed one left it 10 minutes), no `ISSUE_VIEWER_*` variable, and `XDG_STATE_HOME` and `XDG_CONFIG_HOME` in that folder, so no run writes a clilog or telemetry line into a real project. With no issue-cli to time there is no row, plus a warning. A test binary times none (`testing.Testing()`): a snapshot a test takes, such as a viewer's or a playtest's, runs no real issue-cli. Backfill leaves the family out. `issue-cli health` prints the p50 and max on the family's line.

Measured on 2026-11-29 (main at 9c3ab97, 20 runs each, load 18 to 24 on 14 cores): `version` warm p50 20.7 ms (`list` 25.2, `ref` 23.7), a hello-world Go binary 3.4 ms, a first exec about 0.4 s. Package init is about 5 ms of that, and main's own body under 3 ms. The rest is exec and page-in of a 33 MB binary. A branch build (`./issue-cli` in a checkout) adds the stale-build walk to every call, 110 to 250 ms at that load. The installed build skips it.

**The budget:** `TestIssueCLIStartupStaysUnderItsBudget` (cmd/issue-cli/startup_budget_test.go) holds a fresh build's `version` to 60 ms (about 3× the measured p50), or 4× the same binary's `hook read-nudge` on a slow machine, through `timing.Check`. `hook read-nudge` returns at the top of main, so it pays the same exec and init. When the test fails, something now costs every call before its work: an `init()` (`GODEBUG=inittrace=1 issue-cli version` lists each package's) or a walk, git call or file read in main's path.

### The lint family

`issue-cli health lint`'s checks over workflow.yaml and the board (`internal/lint`), counted. Every finding is a warning: lint lowers the score, it never fails a run. The exception is history: a decision scoped to a department `projects.yaml` no longer has, when the board still holds that department's work (an output, an issue's `department:`), and outputs of such a department. They are records of a department removed on purpose, so the report lists them as info lines and leaves them out of the count. A department the board never saw is a typo and still warns.

`issue-cli health lint --workflow <file> [--projects <file>]` runs the same checks on a candidate workflow file or projects.yaml before the merge that makes it live and prints only the warnings it adds (`+`) or removes (`-`) against the live files; it records nothing, so the family counts the live files only ([CLI: health lint --workflow](CLI/overview.md#health)).

- **The checks:**
  - `undated`: issues without `created:`.
  - `workflow`: the warnings `process workflow` prints.
  - `schema`: unknown keys, missing `statuses:`/`transitions:`, deprecated keys, a validate `rule:` this build doesn't know (a typo, or a workflow file newer than the installed issue-cli).
  - `template`: the `template:` stamp against the bundled template.
  - `placeholders`: `{{name}}` a field never fills.
  - `sections`: gates on sections no template writes the way the gate needs.
  - `untracked`: a department's files git does not track (its role prompt, workflow file, job briefs, anything under `departments/<key>/`), as `department add` leaves them; the fix is the `git add … && git commit … --` for exactly those files. Ignored files aren't flagged; a project outside git gets none ([Departments](departments.md#templates)).
  - `paths`: a `workbench.systems` `paths:` glob that matches no file in the repository, or leaves it.
  - `contexts`: the [code map](#code-map): a Go package no context lists, an import up a layer that `leaks:` doesn't list (with its file:line), a leak that no longer happens, a context name or key used twice, a package two contexts claim, a `layer:` naming no layer, a `packages:` entry matching no package.
  - `owner-only`: a step that spends or publishes behind a gate YOLO may pass: a path entering `publish` / `launch` / `send` without an `owner_only` gate, a department with a `sends: true` connector whose workflow has none, `owner_only` on a non-approval action ([YOLO Mode](Workflow/yolo.md#gates-yolo-never-passes)).
  - `owner-marker`: an open acceptance criterion on an open issue that reads like the owner's check ("the owner confirms it reads well") but has no `(owner)` marker, so `criteria_proven` counts it as the agent's. The fix is `issue-cli check-edit <slug> <id> --text "… (owner)"`.
  - `after-install`: a line of an open issue's `## Test Plan` opening with "After install" or "Live:" that no `after install:` acceptance criterion carries (the line names no AC whose text holds `(after install: <command>)`): prose nobody runs, since `criteria_proven` doesn't list it and the lead's `issue-cli search "after install:"` doesn't find it. The fix is `issue-cli check-add <slug> --section "Acceptance Criteria" --text "… (after install: <command>)"`; `issue-cli transition` prints the same warning on the move into shipping ([Proof after the install](Workflow/proof.md#proof-after-the-install)).
  - `show-footer`: an issue section holding `issue-cli show`'s own output: `== Checklist (n/m) ==`, the tick hints, `== Decisions in force ==`, `== Test Plan ==`, `== Comments (n) ==`, `== Shared files ==`, whole lines from the first column outside fenced code, so a quote in a code span, blockquote, indented block or fence doesn't warn. A section rebuilt from `show` runs on past the last heading and pastes stale boxes and comments in; no gate notices. Closed issues count too, since the paste can land minutes before the close. The finding names the issue and section; the fix is `issue-cli replace <slug> --section "<name>" --body-file <the section without them>`, read from the issue file.
  - `criteria`: an open acceptance criterion on an open issue that names nothing that could fail it: no test (a `TestName`, "tests", a fixture), no command (a span in backticks, `issue-cli`, "exits 1") and no playtest step ("playtest", "step", a shot, `(visual)`, a guided check script). The message quotes a vague word it leans on ("works", "is clear", "looks good"). Owner boxes (`(owner)`), ticked, N/A and template boxes and closed issues are skipped. So is every box on an issue whose type has a `path:` without the testing (verify-role) status, such as report, docs and chore: nothing runs a test there, and a report's boxes are met by the report on the shelf and its follow-ups, which the `reports` check reads. Its Must not findings still apply. It also warns about an issue past design whose `## Must not` still holds only the template's placeholder. And about each `## Must not` item past design that ends with neither `→ ACn` (the criterion that fails when it is broken; the box must exist) nor `→ none: <why>`. The fix is `issue-cli check-edit <slug> <id> --text "… (test: TestName)"`, or `(owner)` when only the owner can judge it. `issue-cli transition` prints the same warnings when an issue leaves design (an edge that validates `criteria_checkboxes:`); they never refuse the move ([Proof Links](Workflow/proof.md#criteria-a-command-can-fail)).
  - `na-boxes`: a ticked box on an open issue whose N/A reason is out of form (empty, a `<placeholder>` left, a named form without its test or session, under three words), or an N/A on the owner's box (`## Human Testing`, `(owner)`). The forms: `issue-cli check --help` ([N/A boxes](CLI/overview.md#na-boxes-check---na)).
  - `types`: an open `docs`-type issue whose `## Wanted` or open acceptance criterion names a test (a `TestName`, "a test", "go test"), a package (`internal/…`, `pkg/…`, "Go package") or a `.go` path: the docs path has no Test Plan, so that work would ship unchecked. `cmd/…` alone, the word "tests" and a ticked or N/A box stay quiet: READMEs quote install lines, and a criterion may name a check that already runs. The fix is `issue-cli set-type <slug> tweak` at the first status, later the owner's Type on the issue page, or a rewording.
  - `reports`: an issue past a `has_output` gate (the `report` type's `in progress → human-testing`) whose output is gone from the shelf: never added (a hand edit), its file deleted, or rejected and not replaced. Fix: `issue-cli output add --issue <slug> --kind report --file <file>`. It also warns on a done report whose markdown output has a list under a Follow-ups heading while nothing quotes the report: no other issue is its child or names its slug, output id or `output <short id>` in the body, and no queue item but its own names one (an issue body naming the output id, `o-YYYYMMDD-xxxx`, counts as coverage whatever its status). It warns once per issue, naming the newest output, and leaves out the owner's items: one ending `(owner)`, or under a sub-heading or lead-in line naming the owner. Fix: `issue-cli queue add --idea "<the follow-up> (from <slug>)"`, or file an issue that names the report. See [Types of Work](Workflow/types.md#the-report-type).
  - `departments`: `projects.yaml`'s `company:` and `departments:` ([Departments](departments.md)): a role prompt file that doesn't exist, `rolls_up:` naming no goal above, bad goal fields, `connections:` routes, outputs shelf lines it skipped, files gone and outputs waiting for review, and an open issue whose `system:` names a department it isn't in.
  - `department`: a department's own workflow file (`departments: workflow:`) that doesn't load, a project-wide key such as `ci:` in it, or an issue whose status that file lacks.
  - `roles`: status `role:` keys ([status roles](Workflow/overview.md#status-roles-role)): an unknown role, one role on two statuses or on a closing status, a file filling some roles but not all (how a renamed status looks).
  - `rules`: the machine's `rules.md` and a project's `rules:` ([Rules](workflow.md#rules)): a line that reaches nobody, a repeated key or id, a layer over the briefing's cap, a project rule with no text, `narrows:` naming no machine rule, or a project rule contradicting a machine one without `narrows:`.
  - `routing`: `routing:` rules that pick the agent CLI ([Agent Dispatch](agent-dispatch.md)): an agent not installed or not a command name, an unknown type, status or department, a rule after a catch-all, a fallback that repeats or leaves out the default.
  - `workers`: `workers:` settings a worker launch can't use ([Agent Dispatch](agent-dispatch.md#worker-setup)): a `setup:` other than `lean` or `full`, an `mcp:` item with no server or naming a server the owner's Claude Code config does not define, a type the file does not define, a plugin that is not `name@marketplace`.
  - `memory`: `memory: embedder:` settings search can't use ([Shared Memory](memory.md)): both or neither of `url` and `command`, a URL that leaves this machine, no model, a bad timeout or `min_similarity`; memories whose `--at` names a status no workflow has; a cluster of 3 or more memories in one scope that retell one fact (each linked pair shares 45% or more of the shorter one's words), named by id with `memory edit` and `memory forget` as the merge; and a project pitfall or howto with no `--at` whose text names a step (in design, in progress, "at shipping"), with the `memory edit <id> --at` to set.
  - `evals`: `evals:` entries the [factory benchmark](benchmark.md) can't use: no or a repeated id, an unknown score, a pass outside 0-1, a type the file doesn't define.
  - `critique`: the [fresh critic](Workflow/critique.md)'s settings: a `critique:` timeout that doesn't parse, an agent with no read-only command, a `critique:` block no edge uses, a critique gate out of the first status.
  - `hints`: a validate action whose `hint:` its rule never shows. The structured rules and the legacy checkbox, assignee, test-plan, comment-prefix, `has_output`, `outputs_approved`, `criteria_*`, `approved_for`, `decisions_*`, `citations_current`, `decision_unchallenged` and `critique` rules put the hint in place of their fix and keep what is wrong (`tracker.RuleShowsHint`); `commits_reference_issue` and `handoff_answered` keep their own text, so a hint there is never read. The finding names the edge and the rule.
  - `decisions`: a D-n line's attribute group the decision ledger can't use ([Decision ledger](workflow.md#decision-ledger)): a trailing `{…}` that names a decision key (scope, hard, at, paths, expires, ended) but doesn't parse, so the line silently reads as scope issue, soft (legacy text such as `{from: marketing, to: product, via: hq}` names no key and stays quiet), or a scope naming a system no issue or `workbench.systems` has, a department not in `projects.yaml`, a type no workflow defines; `hard` without the owner's words (`NeedsOwnerWords`: no quote, or a provisional or YOLO mark); a `paths:` glob that matches no file of the repository; an `at:` status in none of the project's workflow files. Replaced decisions are skipped. Each finding names the ref and the `decide` command that fixes it (the owner's, for a hard one). It reads the board, so it runs once.
  - `comment-refs`: a comment on an open issue citing a decision that has no D-n line: a bare `D-5` or `#D-5` when the issue's own `## Decisions` ends at D-4, or `<other>#D-9` where `<other>` is a known issue without D-9 (another project's slug is not judged; a slug shortened with an ellipsis, `brand…#D-9`, is judged only when it starts exactly one known slug; a bare `D-5` repeating an `<other>#D-5` the same comment names is that ref; fenced lines and word parts such as `AD-5` are skipped). Each finding names the issue, the comment's number and author, and the D-ids the issue has; the fix is the author's `comment edit <slug> <n>` when it is their latest, else a new comment with the right ref. `issue-cli comment` prints the same warning when it writes one. Closed issues are skipped. It reads the board, so it runs once.
  - `shas`: a commit ref (7 to 40 lowercase hex, with a letter and a digit) in a done issue's `## Implementation` that the main branch (`ci.branch`, else the main checkout's) does not reach: most often the SHA from before an amend or a rebase, while the commit that landed has another. The fix is the landed SHA (`git log --oneline main --grep '<slug>'`); `issue-cli health lint --check shas --fix` makes the swap where it is mechanical: of the commits on main whose message names the issue's slug, exactly one has the stale commit's subject; or none has, and exactly one commit on main has the stale commit's `git patch-id` (an amend that only rewords, or a rebase; the swap line then ends `(same patch-id)`). Two or more with that patch-id swap nothing and are listed in the reason. A patch-id match is kept too when its message names another issue on the board and not this one, or when another done issue's `## Implementation` names the stale or the landed commit, and so is a change no patch-id tells apart (a merge, or a file without a text hunk: binary, mode only, empty). It rewrites only that ref's whole words in `## Implementation`, one write per issue under the issue lock, prints each swap, and lists each ref it kept with why (no such commit by subject or patch, with the one main commit of that subject as a hint when there is one; or several). An issue that quotes another issue's stale SHA keeps it, since its slug finds nothing and the other issue names that commit too. A ref git doesn't know is left alone (another repository's commit, an attachment's hash), and so is a short ref that names several objects. One `git cat-file --batch-check` and one `git rev-list --stdin` call per run, whatever the number of issues; outside git, nothing.
  - `goal-without-work`: each goal in `projects.yaml` (HQ's, Product's, every department's) and each open epic with nothing behind it: no open, unparked issue whose `goal:` names it, no active queue item whose `goal:` (or whose issue's) names it, no job filling it (a `source:` that is the job's metrics file), and for an HQ or group goal no covered goal rolling up into it; an epic needs an open child or an active queue item for it or a child. The finding names the goal (`hq/clients (Paying clients)`) or the epic and the command that adds work (`issue-cli create --title "…" --goal <key>`, `queue add --idea "…" --goal <key>`, `create --parent <epic>`). A project with no goals at all gets one note instead (no warning, so a new project starts clean), fixed by the owner's `department update hq --goal …`. The queue's out-of-work line names the same goals ([Work behind a goal](departments.md#work-behind-a-goal)).
  - `roadmap-behind`: `docs/roadmap.md`'s version table (rows whose first cell starts with a version, `| **0.60** … |`) stopping before the running milestone, the highest `version:` an open issue carries (a patch, `0.60.1`, counts as `0.60`). One warning naming every milestone of that major between the table's highest row and the running one that the table lacks, so a far `1.0` row doesn't hide a missing `0.61`. The fix is a docs issue that adds the rows. A project with no `docs/roadmap.md` (or `docs:` folder), no versioned open issue, or no row of the running major is quiet. It reads the board, so it runs once.
  - `worktrees`: a workflow with no `worktree: true` whose open issues have worktrees under `.worktrees/` all the same, made by hand: one warning naming how many and two of them, with the fix `worktree: true` (dispatch then makes `.worktrees/<slug>` on `work/<slug>`). A warning only: a project may keep making its own. The issue's worktree is found the way prove and check-script find it ([Proof Links](Workflow/proof.md#finding-the-issues-branch)).
  - `testids`: a playtest session step (`playtest/sessions/*.yaml`) whose selector names a data-testid that `internal/testids` doesn't list: a target field, a `targets:` entry, or `data-testid="…"` in a string such as an `http` check's `contains:`. The step would fail only in Chrome. It runs only on a repository that has `internal/testids` (this engine), and names the session file, line and step id. The list is read from that repository's `internal/testids/*.go` on disk (the string literals appended to `IDs`, `FixtureIDs` or `StubIDs`), not from the ids built into the running issue-cli, so a build older than the tree doesn't call a new id unknown; a folder that lists none falls back to the built-in list.
  [CLI: health](CLI/overview.md#health) has each rule.
- **When it runs:** in every snapshot: the one `issue-cli ci run` takes after each run, and the viewer's daily one. It reads the present files, so backfill leaves it out. The Health view also runs lint live: its **Lint** section lists every warning with its fix (50, then the command for the rest). The Status page's Health card shows the snapshot's count (`3 lint warnings`), linking to it.

| Metric | Labels | Value |
|:--|:--|:--|
| `lint.warnings` | none | every warning (the `lint` score component) |
| `lint.findings` | `check` | warnings per check, for checks that found any |

### Scores

After the families ran, every snapshot gets the derived health score. It isn't a family: `Derive` reads the snapshot's rows, and the snapshot from 30 days before for `test_balance`. Each component maps one measured value linearly from `good` (100) to `bad` (0), clamped. It rewards fast feedback and lean code (D-4): more tests are never a reward, only their cost counts.

| Component | Measured value | good → bad | Weight |
|:--|:--|:--|--:|
| `unit_wait` | `tests.wall_seconds_best{kind=unit,window=5runs}`: the best unit wall of the last 5 CI runs (a snapshot without that row: `tests.wall_seconds{kind=unit}`) | 60 s → 240 s | 20 |
| `unit_cost_trend` | change of the median `tests.per_test_ms{kind=unit,stat=mean}` over the last 7 days against the median over the 7 days centred on 30 days ago (26.5 to 33.5 days back), each from the snapshots whose `tests.load{kind=unit}` is below `tests.cores{kind=unit}` only (see below) | +10% → +100% | 10 |
| `e2e_wait` | e2e wall (CI run under 14 days old, else `tests.e2e.estimated_seconds`) | 10 min → 40 min | 10 |
| `e2e_coverage` | `tests.e2e.coverage` | 90% → 50% | 10 |
| `flaky` | `tests.e2e.flaky_share{window=14d}` | 0% → 5% | 10 |
| `big_files` | `shape.big_lines.share` | 5% → 30% | 15 |
| `long_funcs` | `shape.long_funcs.share` | 2% → 10% | 10 |
| `test_balance` | change in `codebase.test_ratio` vs 30 days ago (without that snapshot: from the 30-day growth rows); a rise counts as 0 | −0.02 → −0.15 | 10 |
| `hotspots` | `shape.churn.big_share{window=30d}` | 10% → 50% | 5 |
| `lint` | `lint.warnings` (issue-cli health lint) | 0 → 20 | 10 |
| `departments` | `departments.on_track` ([the departments family](#the-departments-family)); optional | 90% → 50% | 10 |

**`unit_cost_trend` compares like with like.** A run under load has inflated times, and one snapshot 30 days back can be an odd one, so the component takes medians of quiet runs on both sides: the snapshot being taken and those of the 7 days before it, against those of the 7 days centred on 30 days ago. A snapshot counts only when its unit run's load reading is below its cores; one under load or without a reading is left out on both sides. Snapshots taken before 2026-11-17 carry no `tests.load` (local CI recorded none yet), so they never count. Without a quiet snapshot on either side the component has no data. The top part's share and the mean without it (`tests.top_part.*`, `tests.per_test_ms{stat=mean_without_top}`) are reported beside it, not scored.

- **Why `unit_wait` takes the best of 5 runs:** local CI runs while workers run `make validate`, so one run's wall measures the machine's load as much as the suite. On 16 Nov 2026 the same tests took 3.3 min one evening and 4.9 min at load 9–16 that night, a 25-point drop. The fastest recent run is the suite's cost on the quietest machine it saw, and a real slowdown lifts every run, so it still shows within 5 runs. CPU seconds (`tests.sum_seconds`) are no way out: each test's own time stretches under load too (6.65 s alone, 38.67 s in that run). The Health view's wall-time chart still plots each run's own wall.
- **Missing data:** a component without data is left out and the weights are renormalised over the rest.
- **e2e_wait** reads the newest local CI run with `e2e` results, the slow tier's (`issue-cli ci run --tier slow`, nightly). `.ci/runs` keeps the newest 50 runs of each tier, so a day of merges never prunes that run.
- **Optional components** (`departments`) without data are left out entirely: no weight row and not in the coverage, so a project without departments scores exactly as before.
- **The total** is written only when at least half the weight has data. Below that the Health view says what is missing.
- **No data at all:** no score rows, not a zero.

| Metric | Labels | Value |
|:--|:--|:--|
| `score.derived` | none | the derived health, 0–100 |
| `score.coverage` | none | weight with data / total weight (`share`) |
| `score.component` | `component` | each sub-score, 0–100 |
| `score.component.value` | `component` | the measured value behind it |
| `score.component.weight` | `component` | its weight; present for every enabled component, so one without a sub-score has no data |
| `score.component.waits_days` | `component` | calendar days until a component only time can give data has some; its name is the sentence the Health views show instead of the plain reason. Only `unit_cost_trend` writes it: 26.5 days (30 less half the window) after the oldest snapshot on disk with `tests.per_test_ms{kind=unit,stat=mean}` from a run below its core count |

On 23 Oct 2026 issue-viewer scored 86–87 from 6 of 9 components. The `lint` component (24 Oct) makes ten.

### The agent opinion

`issue-cli health review` (or Run review on the Health view) has an agent review the project:

1. It writes an evidence pack, `.health/reviews/<ts>/evidence.md`. The pack holds:
   - the score's components
   - tests per kind, with the slowest parts and tests and tests per area next to lines per area
   - e2e coverage per system
   - the biggest files, hotspots and longest functions
   - lines from the 10 newest retros that mention tests, speed or size
   - the previous review and what its cited metrics are now

   Every number carries its row id.
2. The prompt (`internal/health/review_prompt.md`) asks for:
   - a 0–100 score
   - a 60–200 word assessment
   - 1–6 recommendations, each with a kind, evidence (a row id or a repo path), an effort and the expected effect

   More tests are not a goal.
3. The agent records it with `issue-cli health review record <file>`. That refuses anything whose evidence points at a metric not in the snapshot or a path not at the main head, and lists each problem with its fix.
4. The review is stored as `.health/opinions/<YYYY-MM-DD>T<HHMM>.json`: score, assessment, recommendations, reviewer, the snapshot read and the derived score then. Each recommendation's state is `proposed`, `filed` (with the issue slug) or `dismissed` (with the reason).
5. Only the owner turns a recommendation into work:
   - **Viewer:** File as issue on the Health view; the click is the decision.
   - **CLI:** `issue-cli health review file R2 --quote "<their words>"`.

   Either one creates an `idea` issue labelled `health`, with the evidence and the decision. Its type is `feature` for `add_e2e` and `tweak` for the rest, and its system comes from a `system=` label in the evidence. Dismiss works the same way.

   An issue that already exists for a recommendation (a review run whose brief asked it to file its findings creates them with `issue-cli create`) is linked instead: `issue-cli health review link R2 <slug>` marks it filed as that issue. It creates nothing and records no decision, so any agent may run it. The Health view and `health review show` show a filed recommendation's issue with its status.

The `opinion` family puts the newest review into every snapshot, so the line holds as a step between reviews. In backfill it returns `ErrNoPast`.

| Metric | Labels | Value |
|:--|:--|:--|
| `opinion.score` | none | the newest review's score |
| `opinion.age_days` | none | its age |
| `opinion.recommendations` | `kind`, `state` | its recommendations |

A review over 7 days old is flagged on the Health view, on the Status card and in `/status.md`. Nothing runs by itself (D-3).

### The bench family

The newest finished run of every [factory benchmark](benchmark.md) with a task in the project (`internal/bench`). `issue-cli bench run` takes a snapshot of each such project when a run ends (trigger `bench`), and the daily snapshot repeats the newest run. It reads the present runs, so backfill leaves it out. The holdout appears only as counts. Stats draws `bench.pass_rate` as "Factory benchmark pass rate".

| Metric | Labels | Value |
|:--|:--|:--|
| `bench.pass_rate` | `benchmark`, `setup` (the run's label) | tasks passed, share of scored tasks (holdout and broken left out) |
| `bench.tasks` | same | scored tasks |
| `bench.holdout.passed`, `bench.holdout.total` | same | holdout tasks passed, scored |
| `bench.judge` | same | mean judge score 0-5 (only with a judge) |
| `bench.gates_first_try` | same | transitions that passed on the first try, share (only with gates) |
| `bench.tokens` | same | tokens the run spent (only when every task's usage was read) |
| `bench.cost` | same | cost of the run, USD |
| `bench.wall` | same | wall time summed over the tasks, seconds |
| `bench.cli_refused`, `bench.rework` | same | refused issue-cli calls, backward transitions |

### The departments family

Per department in `projects.yaml` (`internal/deptfamily`): are its goals moving, does the owner review its outputs in time, do its jobs run when due, do handoffs sit. A project without departments gets no rows, and its score is unchanged (the `departments` component is optional). It reads the present logs (`.goals/`, `.outputs/`, `.jobs/`, the handoff issues), so backfill leaves it out. Rows carry box keys and goal ids, never titles.

- **On track** is the mean of the shares a department has: goals moving, outputs reviewed in time, jobs on time. A department with none of them is **not measured yet**: it has no `on_track` row and is left out of the mean, never counted as 0. It starts being measured with a goal value that has one from 7 days before, an output reviewed (or past its review window), or a job's first run: a job that has never run counts as due but not as late. The project's `departments.on_track` is the mean over the measured departments and drives the `departments` score component; with none measured there is no project row, and the derived score leaves the component out.
- **Limits** (`health.limits`): `outputs_review_days` (default 7: an output counts as reviewed in time within this many days of being added) and `handoff_age_days` (default 7: the Health view marks a department whose oldest open inbox handoff is older). 0 turns `handoff_age_days` off.
- **Where it shows:** the Health view's **Departments** table (`/health#departments`), a `♥ N% on track` item on each room's foot on the company page (title: the three shares; `♥ not measured yet` for a department with nothing to measure, the title saying what starts it), the Report's Health card and `/status.md` (`Departments: N% on track (1 of 2 measured) · M outputs waiting`, or `Departments: not measured yet (starts with …)`), and the Stats card "Departments on track", one line per department.
- **Spend** joins once department budgets land (`departments.spend{department}`); the family has the hook.

| Metric | Labels | Value |
|:--|:--|:--|
| `departments.count` | none | departments in projects.yaml |
| `departments.measured` | none | departments with an `on_track` row |
| `departments.on_track` | none, or `department` | mean of the shares below (`share`) |
| `departments.goal.progress` | `department`, `goal` | each goal's progress, 0–100 |
| `departments.goals.progress` | `department` | mean progress of its goals |
| `departments.goals.moving` | `department` | goals whose progress rose in 7 days or is at 100, of those also in the snapshot 7 days before (`share`; needs that snapshot) |
| `departments.goals.delta` | `department` | mean progress change over 7 days, points |
| `departments.outputs.reviewed` | `department` | outputs of the last 30 days reviewed within `outputs_review_days`, of those reviewed or older than that (`share`) |
| `departments.outputs.waiting` | `department` | outputs in review now |
| `departments.jobs.on_time` | `department` | of the jobs that have run at least once, those not late, i.e. not due for over a day without a run (`share`; no row until a job's first run) |
| `departments.jobs.due`, `departments.jobs.missed` | `department` | jobs due now; periods missed since each job's last run |
| `departments.handoffs.open` | `department`, `dir` (`in`, `out`) | open handoffs to and from it |
| `departments.handoffs.oldest_days` | `department` | age of its oldest open inbox handoff, days |

### The decisions family

The decision ledger counted (`internal/decisionstats`, `Measure`): the same numbers as the Stats page's Decisions card. It reads the issue bodies' D-n lines and `<issues>/.decisions/log.jsonl` as they are now, so backfill leaves it out. It is not a score component. `decisions.total` is always written (0 is a real count); the rest only once the project has a decision or a logged event. Rows carry scope kinds and briefing kinds, never refs or text. Stats draws "Decisions in force" (hard, soft, provisional, gate holds) once a snapshot has a decision.

| Metric | Labels | Value |
|:--|:--|:--|
| `decisions.total` | none | D-n lines in the project |
| `decisions.in_force` | none | not replaced, deferred or expired |
| `decisions.in_force_by_scope` | `scope` (`issue`, `type`, `system`, `department`, `project`) | in force by scope kind |
| `decisions.hard`, `decisions.soft` | none | in force, by strength |
| `decisions.provisional` | none | in force and marked YOLO or provisional, not confirmed: what `decisions --state provisional` lists |
| `decisions.no_quote` | none | in force, unmarked, with no quote; with `decisions.provisional`, all in force that wait for the owner's words |
| `decisions.challenges_open` | none | refs challenged and not resolved |
| `decisions.holds` | none | `held` events in the last 30 days |
| `decisions.injected` | none | `injected` events (briefings that carried the block) in the last 30 days |
| `decisions.injected_by_briefing` | `briefing` | the same by briefing kind |

### The context family

The fixed floor of the worker sessions (`internal/spend`, `ContextMetrics`): of the sessions in an issue's worktree whose first turn is on the snapshot's calendar day, up to its time, the median first-turn context (input + cache read + cache write: CLAUDE.md, the briefing, tools). Read from Claude Code's transcripts as [`spend --context`](departments.md#context-per-turn-spend---context) reads them, numbers only; transcripts are dated, so backfill draws the past days. Not a score component. Stats draws "Context floor" (floor p50 beside turn p50), so a change to CLAUDE.md, a briefing or the launch config shows up the next day.

| Metric | Labels | Value |
|:--|:--|:--|
| `context.floor.sessions` | `role=worker` | worker sessions started that day with a floor (not resumed); always written, 0 is a real count |
| `context.floor.p50` | `role=worker` | their median first-turn context, tokens |
| `context.turn.p50` | `role=worker` | median context per turn of the worker sessions started that day, tokens |
| `context.floor.share` | `role=worker` | floor × turns over the context they read |

### Adding a family

A family is a Go function registered from `init()` in a package both binaries import (the server and `issue-cli`), so every snapshot includes it, whoever takes it. `internal/health` is the registry: it imports none of the packages that register into it (the code map's Health registry context sits on the core layer, below every domain context), so a family lives in the package that owns its data, and what health itself needs from such a package is plugged in the same way (`health.SetTestResults` from `internal/ci`):

```go
func init() { health.Register("workflow", workflowFamily) }

func workflowFamily(ctx context.Context, env health.Env) ([]health.Metric, error) {
	// env: Root (main checkout), Project, Workflow, Config, Branch, Commit, Now, Backfill
	return []health.Metric{{Name: "workflow.status.working.p50", Labels: map[string]string{"status": "all", "type": "all"}, Value: 840, Unit: health.UnitSeconds, Help: "Median agent working time per status"}}, nil
}
```

- **Pointer:** `health.Describe("workflow", "tables: /stats")` (also from `init()`) stores a one-line pointer with the family's result (`families.<name>.hint`). `issue-cli health` prints it after the family's `ok, N metrics`, so agents find where to read more.
- **Errors:** return an error only when the whole family fails. Skip and count the bad parts instead.
- **Warnings:** `health.Warn(ctx, format, args...)` records something the family could not measure as configured (`families.<name>.warnings`), so a setting that matches nothing is said rather than counted as zero.
- **Backfill:** with `env.Backfill` set, `Now` is a past day and `Commit` where the branch stood then (`""` before the first commit). A family that can only measure the present returns `health.ErrNoPast`, and the day's snapshot leaves it out instead of recording an error.
- **Context:** honour `ctx`, because it is cancelled at the family timeout.
- **Docs:** document each name and its labels in a subsection here.

## Code map

The code map is a second grouping of a repository, beside `workbench.systems`. Systems group *issues* (and give a system page its files through `paths:`). Contexts group *Go packages*, and they sit on layers, so the engine can tell which way an import points and what a change reaches through reverse imports. It lives in `internal/codemap` and is read by `issue-cli codemap`, `issue-cli affected`, the Station's Affected block, the critic's brief, `/p/<project>/codemap` and the lint check `contexts`.

```yaml
workbench:
  codemap_exclude:              # folders the map leaves out (fixture trees holding Go files)
    - playtest/scenarios/**
  layers:                       # bottom first: an import may point down a layer or stay in its own
    - {name: kernel, shared: true}
    - {name: core, shared: true}
    - {name: domain}
    - {name: checks}
    - {name: surfaces}
  contexts:                     # a list: file order breaks ties, and a repeated name is linted
    - name: "Board & workflow core"
      key: core                 # short id for --json, ?files= and leaks; default: the name lowercased with dashes
      layer: core
      summary: "Issues, workflow.yaml, transitions, the feature catalog."
      paths: [workflow.yaml, workflows/]   # non-Go files that belong here
      leaks:                    # known upward imports, "<from dir> -> <to dir>"
        - internal/tracker -> internal/memory
      packages:
        - internal/tracker/...  # dir/... takes every package under it
        - internal/wfedit
```

- **Packages.** `packages:` are package directories relative to the repository root. An exact directory beats a `dir/...` entry, and a longer `dir/...` beats a shorter one (here `internal/telemetry` is in the kernel and `internal/telemetry/share` in Measurement). If two contexts claim a package equally, the first in the file owns it and lint warns. A package no context claims shows as **unmapped**.
- **Imports.** They are read from the source with `go/parser` (imports only). There is no `go list` and no toolchain. Every non-test `.go` file counts except those under `testdata/`, `vendor/`, dot or underscore folders, a nested module or `codemap_exclude:`, and files with a `//go:build ignore` line. Build tags are not evaluated, so the map is a superset of every platform's graph. Only imports of the repository's own module count.
- **Layers.** An import is *upward* when the imported package's context sits on a higher layer than the importer's. `leaks:` on the importer's context lists the known ones. Lint warns on any other one, with the file and line, and on a leak that no longer happens. A `shared:` layer is one every layer uses (the kernel, the core): a surface file importing only shared contexts works in none of them.
- **Surface files.** Files of packages on the top layer (here `internal/viewer` and `cmd/issue-cli`) each get the non-shared contexts they import, so `postmortem_queue.go` reads as Knowledge & learning.
- **Cache.** The viewer and `issue-cli` keep the project's map per main head and workflow.yaml stat (`codemap.ForProject`). Pages pay for one tree walk per main commit (`TestCodemapParsesOncePerHead`).
- **No Go.** A repository without `go.mod` gets a map of `paths:` only: `affected` maps files by globs and says it has no import graph.

### A change's footprint

`issue-cli affected <slug>` (or `--files <list>`, or `--files -` for stdin) maps changed files like this:

- A changed non-test `.go` file changes its package.
- The packages importing it, directly or not, are **reached**.
- The change **works in** three kinds of context:
  - the changed packages' own
  - the contexts each changed surface file imports
  - the contexts a changed non-Go file's `paths:` match
- It **reaches** the reached packages' other contexts.
- **Rebuild** lists the `main` packages changed or reached.
- **Watch** lists the changed packages that import up a layer.
- Test files and `testdata/` reach nothing.
- A `.go` file in a folder that is no package on the map's tree is a *new package*. It maps by its folder.

With `<slug>` the files are the work branch's changes since it left main (`tracker.BranchChanges`, the diff `decisions_respected` reads). Run in the branch's worktree (another worktree of the project's repository), the map is that worktree's tree and workflow.yaml, so an import the branch adds counts now; from the project's checkout it is main's, and the branch's imports count once it merges. `--root <dir>` reads another checkout. `issue-cli codemap` reads the same way.

The Station shows this footprint as its **Affected** block at a status with role `verify` or `owner-test` (testing and human-testing). The block shows:
- pills for the contexts the change works in, then the ones it reaches
- the binaries to rebuild
- a Watch pill when a changed package imports up a layer
- the packages by context, folded
- a link to the map with the files lit

`transition` into such a status prints one `Footprint:` line. The [fresh critic](Workflow/critique.md)'s brief lists the same lines under "Footprint (from the code map, not the author)".

### The page

`/p/<project>/codemap` (sidebar: Code map, shown when `contexts:` is set) draws:
- one lane per layer, top first
- a box per context, with its package chips: bold over 3k lines, a wavy red underline when the package imports up a layer
- the imports between contexts as a matrix, with upward cells in red
- the upward imports and the unmapped packages

Clicking a chip paints what the package depends on in teal and what reaches it in orange, and fills the Selection panel. `?files=a,b` paints a footprint as `affected` computes it, on the server.

The engine's own map (this repository's workflow.yaml) is the first hand-drawn map's: 12 contexts over 5 layers, with its three upward imports listed as leaks (the briefings in `tracker`). `lint` registers its own health family and the station editor gets lint's check as a function (`wfedit.Apply`'s `check`), so nothing below `lint` imports it.

## Project pages (`status_page`, `pages`)

A project can show its own HTML pages in the viewer: a richer status update, a balance report, an ideas page. Projects (and their agents) write them as plain files in the repo. Both keys are optional, and without them nothing changes.

```yaml
workbench:
  status_page: docs/status/index.html   # /status shows this page by default
  pages:                                # extra pages, listed under Status in the sidebar
    - title: "Balance report"
      path: docs/reports/balance.html
```

- **`status_page`:** `/status` shows the page inside the normal viewer frame (sidebar and header). Two tabs sit at the top: **Project status** (the default) and **Built-in** (`/status?view=builtin`), the Report, which then carries a Project page | Report switch. The built-in page is always one click away, and `/status.md` stays built-in.
- **`pages`:** each entry is an indented row under Status in the sidebar, at `/p/<project>/pages/<n>` (`n` is its place in the list, from 0), in the same frame without the tabs.
- **Paths:** relative to the project root, inside it, ending in `.html` or `.htm`. Each `pages` entry needs a `title`. `issue-cli process workflow` prints a bad key under `== Warnings (workflow.yaml) ==`. A configured file that is missing shows a card in place of the page, naming the key and the fix. On `/status` the card also links to the built-in page.
- **The header** shows the page's path, how long ago it changed and an **Open raw** link.

### Sandbox

A page is arbitrary HTML and its scripts run, but it is kept away from the viewer:

- The frame embeds it as `<iframe sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox allow-top-navigation-by-user-activation">` with **no `allow-same-origin`**. The page gets an opaque origin (`null`), so it can't read the viewer's cookies or storage, or read viewer API responses.
- Links: a link with `target="_top"` may replace the whole tab when clicked (e.g. to an issue). A script can't navigate the viewer on its own. `target="_blank"` opens a new tab.
- The viewer refuses every non-GET request whose `Origin` is `null` (403), so a page can't approve, comment or dispatch.
- `GET /p/<project>/page-raw/<path>` serves the page and its assets. It serves only files under the folder of a configured page (for `docs/status/index.html`, everything under `docs/status/`), with these extensions: html, htm, css, js, json, svg, png, jpg, jpeg, gif, webp, woff2. Responses carry the right `Content-Type`, `X-Content-Type-Options: nosniff`, `Cache-Control: no-cache` and `Content-Security-Policy: sandbox …; default-src 'self'; connect-src 'self'; form-action 'none'; …; frame-ancestors 'self'`, so opening the raw URL directly is sandboxed too.
- **Everything stays on the viewer.** The CSP lets a page load scripts, styles, images, fonts and data only from the viewer (its own folder), plus inline script and style and `data:` images. `fetch`, beacons and forms to another host are blocked, so a page can't send the status it is posted anywhere. Put a chart library next to the page rather than loading it from a CDN.
- Anything else gets a 404: other folders, `..`, symlinks that leave the root, directories (there is no listing), and any path through a dot-folder or to a dot-file (`.ci/`, `.health/`, `.worktrees/`, `.env.json`).
- The page's own `fetch("data.json")` comes from origin `null`, and the response allows it (`Access-Control-Allow-Origin: null`).
- Give pages a folder of their own. A page at the project root is served on its own: the root's other files (its assets included) are not, because the root holds the work files.

### Refresh

`/hash` returns a `pages` value besides `hash` when the project has pages. It changes when a file under the page folders is added, removed or rewritten (at most 500 files are counted). The frame polls every 2 s and reloads only the iframe when `pages` changes, and the header then reads "changed just now · reloaded". Other views ignore `pages`, so a rewritten report doesn't reload the board.

### Live status (postMessage)

The frame sends the page the built-in Status model, so a page can show live counts without any network access:

```js
{ type: "issue-viewer.status", project: "Atlas", status: { … } }
```

It is sent when the iframe loads, again whenever the issues change (`/hash`'s `hash`), and whenever the page asks with `parent.postMessage({type: "issue-viewer.status.request"}, "*")`. The frame ignores every other message. The frame's origin is opaque, so the status goes out with target `*`. It is sent only while the frame shows the page the viewer loaded. If the page navigates itself (a link, `location = …`, even a reload of its own), no status is sent until the viewer reloads the frame, after a file change or a page reload. `status` has this shape (also at `GET /p/<project>/status.json`):

```json
{
  "project": "Atlas",
  "as_of": "2026-10-22T13:39:00Z",
  "open": 3,
  "all": { "done": 1, "total": 4 },
  "versions": [{ "label": "0.9", "done": 9, "total": 12 }],
  "epics": [{ "slug": "ui/atlas-redesign", "title": "Atlas redesign", "status": "in progress", "done": 0, "total": 2 }],
  "active": [{ "slug": "ui/search", "title": "Search as you type", "status": "human-testing", "agent": "stopped" }],
  "waiting": [{ "slug": "ui/route-planner-panel", "title": "Route planner panel", "kind": "gate", "to": "backlog" }],
  "shipped": [{ "version": "v1.4.0", "date": "2026-10-20", "text": "Route planner shows travel time per leg." }]
}
```

`kind` is `gate`, `playtest` or `question`, and `to` is a gate's target status. `text` is the release summary as plain text (markdown stripped, clipped at 140 characters). Lists are empty, never missing.

### Minimal page

`docs/status/index.html`:

```html
<!DOCTYPE html>
<html lang="en">
<head><meta charset="utf-8"><title>Status</title><link rel="stylesheet" href="style.css"></head>
<body>
  <h1>This week</h1>
  <p>Open issues: <strong id="open">…</strong></p>
  <p><a href="/p/atlas/hall" target="_top">Open the board</a></p>
  <script>
    window.addEventListener('message', function (e) {
      if (e.data && e.data.type === 'issue-viewer.status') {
        document.getElementById('open').textContent = e.data.status.open;
      }
    });
    if (window.parent !== window) parent.postMessage({type: 'issue-viewer.status.request'}, '*');
  </script>
</body>
</html>
```

The `project-pages` playtest scenario (`playtest/scenarios/project-pages/`) is a fuller example with a sibling stylesheet and script.
