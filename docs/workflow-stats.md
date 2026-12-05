---
title: "Workflow Stats"
order: 9
---

## What it is

`/p/<project>/stats` is a project-level tab that surfaces the approximate token cost of the workflow itself: how much the bot reads on every transition and on every fresh agent dispatch. The intent is to make workflow weight visible so steps that are not pulling their weight can be trimmed.

Token counts use a `len(s) / 4` approximation — a well-known proxy for Claude/GPT-family BPE tokenization. Numbers are useful for **relative comparison**, not as exact counts for any specific model.

## What is recorded

A per-issue sidecar `<issue>.stats.json` is written next to the markdown file every time `tracker.ApplyTransitionToFile` runs a successful transition, and when `issue-cli start` advances a handoff status (`StartIssueOnce`).

```json
{
  "transitions": [
    {
      "from": "idea",
      "to": "in design",
      "ts": "2026-04-30T12:00:00Z",
      "static_tokens": 123,
      "dynamic_tokens": 456,
      "actual_tokens": null,
      "approved_at": "2026-04-30T11:59:58Z",
      "branch_head": "4cbe7ea1f0…"
    },
    {
      "from": "shipping",
      "to": "done",
      "ts": "2026-04-30T16:00:00Z",
      "static_tokens": 80,
      "dynamic_tokens": 900,
      "actual_tokens": null,
      "branch_head": "a3b2e33c9d…",
      "merge_sha": "a3b2e33c9d…"
    }
  ],
  "last_approval": { "status": "testing", "at": "2026-04-30T12:20:00Z" },
  "dispatches": [
    { "at": "2026-04-30T11:58:10Z", "session": "agent-cli-foo", "agent": "claude",
      "model": "claude-sonnet-5-5", "base_branch": "main", "base_sha": "4d4d4e7c1a…" }
  ]
}
```

- **`static_tokens`** — sum of approximate token counts over the workflow scaffolding the bot reads on this specific transition: every `transitionActions` body (`validate` rules, `append_section` titles+bodies, `inject_prompt` prompts, `require_human_approval` markers), plus the legacy `Template` for the target status, plus the target status's entry-guidance `Prompt`. Pure function of `workflow.yaml`.
- **`dynamic_tokens`** — `static_tokens` plus the issue body and joined comment text **at the moment of transition**. Snapshotted because the body drifts after transition.
- **`actual_tokens`** — reserved for a future hybrid pass that records measured agent-run token counts. Always `null` today; nullable in the schema so adding actuals later requires no migration.
- **`approved_at`** (optional) — when the viewer recorded the human approval this transition consumed. Absent when the transition needed no approval, or when the approval did not come through the viewer's approve endpoint (for example an older server binary). It is never guessed from detection time.
- **`branch_head`** (optional) — the head of the issue's `work/<slug>` branch when the transition ran, looked up in the project's checkout (`workdir`). Absent when there is no such branch. The issue's commits stay reachable from it after the branch is deleted.
- **`merge_sha`** (optional, on the move to `done` only) — the checkout's `HEAD` when it contains `branch_head`: the commit the shipping step fast-forwarded main to, and the one [local CI](workflow.md#local-ci) tests (`.ci/runs/<sha>.json`). Absent when main does not contain the branch. A git error never fails a transition; the fields are just left out.
- **`last_approval`** — scratch state for the next transition row. The viewer's approve handler writes it, and clears it when the approval is toggled off. A transition that consumes an approval copies a matching `last_approval` into `approved_at`, then clears it.

- **`dispatches`** (optional) — every launch of an agent on the issue from the viewer (board, detail page, API), oldest first: when, the tmux session, and the agent (`claude`, `codex`). Re-attaching to a live session is not a dispatch; lead launches are not recorded (they have no issue). `model` (optional) is the model passed with `--model` (a routing rule's `model:`, the docs and report default, or `agent_models`); absent when none was, and in records from before it existed. `base_branch` and `base_sha` (optional) are what the issue's `work/<slug>` branch was cut from: the worktree's start point, else the branch the project checkout had checked out (`HEAD` when detached), and its commit. Only the dispatch that creates the branch writes them; a redispatch onto an existing worktree or branch leaves them out, so the first row that has them is the issue's base (`tracker.DispatchBase`, the `Base:` line of `issue-cli show` and `start`).

Together these give exact gate latency: status entry (the previous row's `ts`) → approval (`approved_at`) → transition (`ts`). The issue page's [Timeline tab](#timeline-tab) uses them.

### Waiting on you

How long you held a gate is derived, not recorded. For each row with `approved_at`:

> waiting on you = `approved_at` − the end of the agent's last `issue-cli` call while the issue was in that row's `from` status, before `approved_at`

An agent that asks for approval stops, so its last call is when you became the blocker. If you approve while the agent is still working, the wait is about 0; time the agent spends answering your questions counts as agent time. With no agent call in the status, the wait runs from when the issue entered it. The one miss: an approval given while the agent sat idle away from a gate counts that idle time as waiting. Call times come from the [clilog](CLI/telemetry.md#the-clilog) (`ts + dur_ms`). `tracker.OwnerWaits(store, callEnds)` computes it for the Timeline tab and project health.

Sidecars written before v0.49.0 may also hold `pending_wait` and per-row `wait_started_at`, written by the removed `issue-cli transition|start --wait`. They are ignored on load and dropped the next time the sidecar is saved.

`tracker.MarkIssueDoneOnce` (the rare multi-step "mark as done" fast-path) bypasses `ApplyTransitionToFile` and so does not record per-step stats. Acceptable for now — this path is uncommon.

Issues that transitioned before the feature shipped have no sidecar. The Stats tab treats a missing sidecar as "no records", never an error.

## Stats page

`/p/<project>/stats` (the hall tabs' Stats, or sidebar: More → Stats) opens the Workshop Board page, "Hall stats" (`stats_view_wb.go`, `templates/stats_wb.html`, components in `templates/_workshop_stats.html`): Now gauges, Trends, Decisions, [Spec flow](#spec-flow), Where the time goes, Token cost, CLI usage and the time tables folded at the bottom. Lines of code and the test ratio are not drawn here: code shape is Health's (its Trends have the lines-of-code chart), so a "Code shape is on Health" card gives the latest figure and links there. The page head links **All projects' stats** (`/stats`), says when your options were remembered, and the time section states the split rules, and the Big files gauge links to Health too. A block without data says what is missing and the command that fills it (a trend: `health backfill`; Big files: `health snapshot`; CLI usage: `telemetry report`; recorded transitions: `transition`); the time bars offer "Show all time". `/stats` without a project compares every project, one card each (`stats_overview_wb.html`).

Once a snapshot has a [benchmark](benchmark.md) run, Trends adds **Factory benchmark pass rate**: the `bench.pass_rate` of each benchmark's newest run, one line per benchmark, the run's label in each point's tooltip.

**Options** are query parameters, so every view is a link:

- `range`: `7d`, `30d` (default), `90d` or `all` (since the oldest snapshot or done issue). The old `?days=N` still works as a custom range and opens the time tables.
- `group`: `type` (default), `system`, `epic` (the `parent:` slug) or `version`, for the "By <group>" bars and their drill-downs.
- `p=90` switches the cycle chart to p90, `scale=share` the by-status bars to shares, `hide=<type,…>` hides series (click a legend entry), and `drill=…` opens the issues behind a bar or point.
- `static/workshop-stats.js` remembers the last options per project (`stats:<slug>` in localStorage, read and written in try/catch). A visit without options restores them. Everything works without the script.

**Now: gauges.**

| Gauge | From | Limit |
|:--|:--|:--|
| Waiting on you | the range's aggregate: waiting / (agent + waiting + idle) over the issues with CLI calls, and beside it the share without its 3 longest waits ([Waiting by gate](#waiting-by-gate)) | `health.limits.waiting_share`, default 25% |
| Current milestone | `internal/milestone`, as the Status page's release card: done / total | none |
| Big files | the latest snapshot's `codebase.big_files` | `health.limits.big_files`, default 10 |
| CI green rate, static context tokens | "No data yet": static context is drawn as the Context floor trend | |

A gauge over its limit says "Over limit" with an icon, never colour alone.

**Trends** are lines from the [health snapshots](workbench-files.md#health-snapshots), one point per day: the day's last snapshot.

- **Cycle time by type:** `workflow.cycle.p50|p90{type}`; a type's point is left out on days it had no issues in its window.
- **Waiting on you:** `workflow.time.share{kind=waiting}` with the limit as a dashed line.
- **Agent working time per issue:** `workflow.working.p50|p90{type=all}`.
- **Rework and gate failures:** `workflow.rework.loops{type=all}`, and the `workflow.gate_failures` rows with `dry_run=false` summed; the dry runs are in each point's tooltip.
- **Lines of code:** `codebase.source_lines`, with the test ratio and its sparkline in the subtitle.
- **Context floor:** the `context` family's `context.floor.p50{role=worker}` (median first-turn tokens of the worker sessions started that day) beside `context.turn.p50`, the session count in each point's tooltip; a day without a worker session has no point. Backfill draws it from the transcripts. Per box and session: `issue-cli spend --context`.
- **Disk use:** the `storage` family's latest total (`storage.total_mb`) and a bar per area (worktrees, playtest shots, `.git`, `.agent-logs`, attachments), with the total's line once two snapshots have it. Past sizes can't be backfilled, so the line starts with the family's first daily snapshot. The subtitle points at `issue-cli playtest prune --all`. The metric names are in [Workbench Files](workbench-files.md#health-snapshots).

Each workflow point covers the issues done in the 30 days before its snapshot, so a point's issues (click it) come from that window. A line breaks across a missing day, and a vertical "data starts" marker shows where history begins. Charts whose family no snapshot has yet (CI and `make validate` duration, ux-test duration, the context floor) are dashed "No data yet" cards saying what would bring them; flaky ux-test steps are the Health page's `flaky` component. With fewer than two snapshots in the range, a hint names `issue-cli --project <slug> health backfill`. A family that failed in the latest snapshot shows its error on its charts.

**Where the time goes** is live: the range's [project aggregate](#project-aggregate), split exactly as each issue's Timeline tab splits it.

- **By status:** hours of agent working, waiting on you and idle summed per status (Hours / Share toggle). A few long waits dominate the sums, so the time tables keep the p50 / p90.
- **By <group>:** the same split per group-by value; the 12 largest are drawn, the rest summed into one bar.
- **Issues done per week by type:** stacked columns (per month for ranges over half a year).
- **Drill-downs:** a bar, segment or point lists its issues (12, then "N more"), each linking to its Timeline tab, with cycle, agent time and loops.

**Charts** are SVG drawn on the server (`internal/chart`): no chart library, no inline script, so they work under a strict CSP.

- **Accessible:** `role="img"` and an `aria-label` on each chart, a `<title>` on every mark (the hover tooltip), and a Table button per chart that swaps it for the same numbers as rows (a plain `<details>` without JavaScript).
- **Colours:** classes (`s-agent`, `s-waiting`, `s-idle`, `s-feature`, `s-bugfix`, `s-tweak`, `s-none`, …) mapped (in `static/style-stats.css`) to the theme's `--chart-*` tokens in `static/style.css`, in dark, Dracula and light. A type of work keeps its colour on every chart. The dark palette passes the colour-vision checks (worst adjacent ΔE 9.4); the light one is below 3:1 contrast for aqua and amber, which the table view covers.

**Speed.** The aggregate is cached per project, keyed by the done issues (slug and file time):

- It is built once for the widest window asked for, and narrower ranges filter it (`Report.Filter`).
- It is warmed when the server starts, over 120 days, so every range but All is ready for the first visit.
- Once there is one, a request never builds it. When a done issue changed, or the range asks for more than it covers, the page shows the last one with a line under the title ("Updating: these numbers were built 4 Nov 13:02; reload in a few seconds", and how far back they reach when that is less than the range), and the new one is built in the background. A visit before the first build lands (a fresh viewer, the start-up warm-up still running) starts that build in the background and waits for it at most half a second: a small project gets its numbers at once, a big one gets the page with "Building these numbers for the first time since the viewer started" under the title, and the browser reloads it every 3 s (a `Refresh` header) until they are in.
- It is rebuilt in the background after 15 minutes as well, while the old one is served without that line, because clilogs move on without touching an issue file.
- The CLI usage report is cached the same way and never blocks the page; until the first one lands, its section says so.
- An 800-issue project renders in about 85 ms warm. On big projects the shared sidebar costs more than the page (see `ui/sidebar-waiting-on-owner-count-is-slow-on-big-projects-1-s-per-page-on-kestrel`).

**/stats (all projects)** reads only snapshots, never the live aggregate:

- **Rows:** one per repository, with waiting on you (a meter with the limit tick and an "over" chip), cycle p50, rework share, issues done in 30 days, lines of code, test ratio, big files and the latest snapshot. Each value has a sparkline over 7, 30 or 90 days.
- **Order:** sorted by issues done, waiting on you, cycle p50 or lines of code.
- **No snapshots yet:** projects without snapshots, with health off, or sharing another project's repository are named on one line at the end.

### By model

`issue-cli stats --by-model [--days N]` (default 30, calendar days) and the **By model** table in the Stats page's time tables compare the issues done in the window by type of work and the model their worker ran on. Source: this repo's cost work, 2026-11-15 ([The model per type of work](agent-dispatch.md#the-model-per-type-of-work)).

- **Model.** From the sidecar's worker dispatches (`agent-<slug>`): the one model they share; `default` when none passed `--model` (the project's or the CLI's own, and every dispatch recorded before models were); `mixed` when they differ. An issue never dispatched has no row.
- **Columns.** Issues; reopened, the issues with a backward transition (the type table's Sent back) and their share; red rounds, the sum and p50 of each issue's red check results in its sidecar, the reds of one check at one branch head counting once; tokens p50, from the worker sessions' transcripts over `issue-cli spend`'s 4 weeks. An issue whose work started before that window, or whose transcripts can't be read, is `unknown` (with `n of m read`), never 0.
- **Stages.** An issue whose dispatches ran under `routing: stages:` (the sidecar's dispatch `stage`) is not `mixed`: it counts once in a `<model> (plan)` and once in a `<model> (build)` row, each with the red rounds recorded while that model ran (from its dispatch to the next one) and the transcript tokens of that time. `--json` rows carry `stage` ([The model per stage](agent-dispatch.md#the-model-per-stage)).
- **Rows.** `all` first, then each type, each model by name. The page shows the table once some issue ran on a named model; until then it says how to get one. Its tokens are read in the background build of the page's cached aggregate, only then. `--json` gives the rows with `tokens_p50: null` when unknown. Plain `issue-cli stats` ends with a `By model:` hint once a dispatch recorded a model.

### Waiting by gate

`issue-cli stats --waiting [--days N] [--json]` (default 30 calendar days), the Waiting on you gauge and the **Waiting by gate** table in the Stats page's time tables take the waiting share apart. Source: report o-20261129-20a1, where the 3 longest status visits held 42.7% of all waiting, so the share alone said little about a normal issue.

- **Without the longest waits.** The share again with the 3 longest status visits' waiting (`timeline.Band`, one visit to one status) taken out of both sides: (waiting − those) / (agent + waiting + idle − those) (`Report.WaitingWithout`). The CLI names each visit (wait, gate, issue); the gauge adds "· N% without the 3 longest waits" when it reads differently.
- **By gate.** Waiting summed by the status waited in and the status it left to (the next visit's status, or the done transition's for the last one; `→ (end)` when there is none), the most first: visits that held waiting, waiting, share of all waiting, p50 / p90 over those visits (`Report.WaitingByGate`). The rows add up to the share's waiting (`TestWaitingByGateSumsToTheShare`).
- **Data.** Each issue's visits with waiting are kept on `IssueStat.Bands`; issues without CLI calls have none, as the share leaves them out. Plain `issue-cli stats` ends with a `Waiting on you, …: issue-cli stats --waiting` hint; it never splits issues itself, so it stays fast (D-1 of factory/the-waiting-share-shown-with-and-without-its-three-longest-bands-and-waiting-by-gate-in-stats-and-on-the-stats-page).

### Spec flow

`issue-cli stats --spec-flow [--days N | --all] [--json]` (default 30 calendar days) and the Stats page's **Spec flow** section (after Decisions, its range the page's) count what the spec-flow pieces left on disk (`internal/specflow`, one count for both). Nothing is cached: one log, the issues the page already loaded, and only the `*-postmortem-*` retros. Plain `issue-cli stats` ends with a `Spec flow:` line once any record exists.

- **Critique runs** (`<issues>/.critique/runs.jsonl`, by `at`): per run the issue, edge, agent, verdict, blocks · should · note (output problems count as blocks, as the gate does) and how long the critic took (`took_ms`, recorded since this section; older runs show "—", never 0). A gated run whose blocks held the gate has one outcome: **fixed** (the next run on the same issue and edge was clear), **overridden** (the owner's override on it), **held again** (the next run held too: a red round), **still holds** (no later run). A failed run judges nothing: it is counted as failed, never as clear, and the next run after a held one skips failed runs. A run by hand holds nothing. Tokens are not recorded (the critic's argv prints plain text); the critic replay in `factory/spec-flow-in-use-…` brings them. Totals: runs, gated, failed, findings by severity, each outcome, and the median time over the timed runs ("n of m timed").
- **Clarify rounds** (each issue body's `## Clarify`, `tracker.ParseClarify`): questions, owner-answered, assumed, open; "Nothing to ask" is a design with no question. Dated by the newest owner answer, else the issue's `created`; the day counts when any of it is in range. Totals and questions per design.
- **Red-round questions** (each issue's `question: red rounds: <check> — …` comments, `redrounds.Questions`, by comment date): raised, open, resolved, per issue and check.
- **Post-mortem actions** (each issue's newest post-mortem, `postmortem.Newest`, by its `Date:`): proposed, applied (an `Applied:` line, or a box ticked by hand), refused (and of them by default, unjudged), overtaken, waiting.

None of it adds a waiting-on-you row: the Needs you page counts what waits now ([One waiting-on-you count](departments.md#settled-rules)). The page shows the newest 40 rows per card and says how many there are; the CLI lists them all. An empty card says what fills it. Source: factory/issue-cli-stats-spec-flow-and-a-stats-page-section-critic-findings-held-or-overridden-clarify-answered-or-assumed-red-rounds-post-mortem-actions (split from spec-flow-in-use's first criterion).

## What the Stats tab shows

Below the dashboard, under Tables, three folded sections hold six blocks, in order:

1. **Where the time goes (done in the last 30 days)**: the [project aggregate](#project-aggregate) of the Timeline tab's split. Tables per type of work (cycle p50/p90, rework loops, issues sent back, rework share, dispatches), time per status by type (in status, agent, waiting on you, idle, each p50 / p90; `all` open, the types folded), approval waits per gated transition, and refused transitions by error class, dry runs apart. It names the issues with no CLI calls (status time only) and counts done issues it could not read. From the dashboard's cached aggregate, over its range; `?days=N` opens it.
2. **Dispatch base prompt** — single-row table showing `tracker.AgentDispatchPromptStaticCost()`: the `len(s) / 4` cost of the constant scaffolding text in `tracker.AgentDispatchPromptTemplate` that the issue viewer writes into every fresh agent dispatch. Per-dispatch, not per-transition — kept as a separate metric so it does not over-count when a transition happens without a fresh dispatch.
3. **Static reference — by transition** — every `(from → to)` pair declared in the project's `workflow.yaml`, with its pure static cost. Wildcard `from: "*"` edges are expanded into one row per source status. Sorted by token count descending so the heaviest transitions surface first. Independent of recorded data, so this block is always populated.
4. **Recorded transitions — average cost** — averages of `static_tokens` and `dynamic_tokens` per `(from → to)` across every issue with recorded transitions, plus a count. Sorted by avg dynamic descending.
5. **Per-issue totals** — sum of `dynamic_tokens` across each issue's recorded transitions, sorted descending. Issue title links to the detail view.
6. **CLI usage (last 30 days)**: how `issue-cli` is used in this project, from the local names-only [usage telemetry](CLI/telemetry.md). It has tables for commands (calls, failures, error %, p50 ms), never-used commands, aliases, subcommands, topics and flags, errors, unknown commands and flags tried, and retry sequences.
   - The handler runs `issue-cli [--config $ISSUE_VIEWER_CONFIG --project <slug>] --json telemetry report --since 30d` with a 5 s timeout and `ISSUE_CLI_TELEMETRY_SKIP=1`, so page loads aren't counted as usage. It shells out because only the CLI binary knows its own command registry.
   - The report is cached per project for 5 minutes and refreshed in the background; the page never waits for it.
   - Every failure becomes an inline notice, never a 500: `issue-cli` not on PATH, an exec error, bad JSON, a newer report version, telemetry disabled for the project, or no calls in the window.

## Timeline tab

The issue page's second tab (`/p/<project>/issue/<slug>?tab=timeline`) shows where one issue's time went. It is built on each visit from files already on disk, by `loadTimelineSources` (`timeline_sources.go`) and `buildTimeline` (`timeline.go`), and replaces the old Agent Timeline list.

**Sources.** If one can't be read, the tab says so in a "Could not read N of 5 sources" box and hides what depends on it. It never errors.

| Source | Read from | Without it |
|:--|:--|:--|
| Stats sidecar | `<issue>.stats.json`: transitions, `approved_at`, and `dispatches`, `branch_head`, `merge_sha` when present | No status bands or approvals |
| CLI log | `.agent-logs/<agent>/<agent>.clilog` in the issue's worktree and in the project, under the assignee, `agent-<system>-<name>` and `agent-<name>`; the per-project `.agent-logs/clilog.jsonl` (the lead's and your calls too), filtered by slug; the pre-v0.54 `$TMPDIR/issue-cli-logs/actions.jsonl` while it exists, filtered by project and slug. Deduped on `ts` + args | Agent, waiting and idle are "—"; the CLI calls filter is empty |
| Work branch | `git log --first-parent` from `work/<slug>`, else the last recorded `branch_head`, else `merge_sha` (one call, 2 s timeout) | Commits and CI after merge are not shown |
| Comments | the issue file | — |
| Playtest runs | `.playtest/runs/*/*/results.yaml` in the project and in `.worktrees/<slug>/`, where `issue:` is the slug | No playtest events or playtest rework |
| Critique runs | `<issues>/.critique/runs.jsonl`, the issue's runs with overrides folded in (read once per pass) | No critique-held rework: the hold's time stays waiting or idle |

Local CI runs (`.ci/runs/<sha>.json`) are read from the merge sha. For a done issue with none recorded, the branch head is used, which equals the merge after a fast-forward.

**The life** runs from the first dispatch (else the agent's first call in a per-agent log, else the first transition) to the `→ done` transition, or to now while the issue is in flight. Calls on the issue before that (the lead writing it up) fold into one "before dispatch" line and count toward nothing.

**Where the time went.** Activity is an issue-cli call (its end: `ts` + `dur_ms`, or `ts` for pre-v0.54 records) or a commit on the work branch. The life is split at each activity and at each approval, and every piece is classified once:

1. Each approval's wait is [waiting on you](#what-is-recorded) as `tracker.OwnerWaits` derives it: from the agent's last call in that status to `approved_at`. It is **waiting on you** whatever the rules below say of that time, except inside a critique hold (see Rework).
2. In a status only you can move on (its exit needs your approval: `in design`, `human-testing` in the bundled workflow), any other gap of 15 min or more is **waiting on you**.
3. Any other gap of 15 min or more is **idle** (the same 15 min as `agentIdleAfter` in `agent_state.go`).
4. Everything else is **agent working**.

So agent working + waiting on you + idle = the total. A question answered in chat shows as idle, because nothing records it.

**Rework.** A loop opens in one of three ways:
- at a backward transition, and closes when the issue is back in the status it left;
- at a failed playtest run from `testing` onward, and closes at the next run in the same mode (judge or auto) where every failed step passes;
- at a critique run that holds the gate (blocks, a failed run or an output problem, no override) when it is the last gated critique run in its status visit, and closes when the issue leaves that status. The gate waits on the worker fixing the critic's blocks, not on you, so the waiting inside it counts as rework too, an approval wait included: an approval does not pass a held critic. A wait up to an approval given before the hold stays waiting. A run by hand (no gate) or a later run that clears leaves the visit to the rules above. Source: factory/a-design-held-by-a-critique-block-counts-as-work-not-as-waiting-on-the-owner-20-of-waiting-misfiled (D-1, D-2).

Failed runs before testing are the agent iterating and don't count. Agent time inside a loop is rework: it is part of agent working, drawn purple on the bar.

**Life by status** has one band per status, with its span and the agent, waiting, idle and rework time inside it. Its events:
- **The agent's writes, grouped:** decisions (matched to their D-n), sections written, boxes ticked, comments (kind = their prefix: `progress`, `tests`, `docs` …), refused calls (exit ≠ 0).
- **Approvals:** "Approved → <status>", with your words quoted under it, or "no words recorded". The words come from the `approval:` comment that pairs with the approval: the latest one made after the previous transition and up to this one, whose `→` statuses name the target. A comment written before the `→` suffix matches any target, a pre-0.54 day-only date counts when its day overlaps that window, and each comment pairs once (`approvalWords`). A move out of `human-testing` on an approval that left no `approval:` comment naming its target (the viewer's button or Needs you with an empty words box) writes one itself, by `transition` or `done`: `approval: "" (no words saved · from human-testing, <date>) → <status> — recorded by <session>`, so the gate's passer is on the trail and its waiting can be counted by who it waited on; one already there is not written again (`recordGatePasser`).
- **Commits:** a merge of main into the branch is one muted line.
- **Playtest runs**, and the first CI run on main.
- **Rows for time:** amber waits, grey idle gaps and a purple loop row.
- **After done:** calls fold into one line.

Filters (`&show=`):
- `all`
- `you`: approvals, your playtest runs, decisions, waits
- `commits`
- `tests`: `tests:`/`playtest:`/`ci:` comments, every playtest run, CI
- `cli`: every call, in the old Agent Timeline's form, with the workflow actions each transition saw and the exit code; runs of reads fold into one line that opens

The clilog keeps no free text (`clilog.Placeholder`: `‹text n=… h=…›`). Comment text comes back from the issue's comments the way the old list did it (`FillRedactedComments`: the comment saved during the call, else the one whose placeholder matches). A decision is matched by its `--text` or `--quote` placeholder. A value with no match stays a placeholder. A failed call shows `(failed: <err_class>)`, and a refused gate reads "refused: approval missing".

**Side column:**
- **Your part:** each wait.
- **Your words:** decisions with your quote, and each approval with its words and how they came (`viewer`, `in the lead chat`), or "no words recorded". The count of quoted entries includes approvals with words.
- **Left open at done:** unticked boxes; a section with more than 3 open shows as a count; failed playtest steps are marked.
- **CI after merge:** the first run on main that contains the issue, and how many runs since were green.

The tab label on every tab ("5h 0m", "1h 50m so far") reads only the stats sidecar and the first line of each per-agent clilog.

### Project aggregate

`timeline.Aggregate` runs every issue done in the last 30 days through the tab's own code (`timeline.Load`, `timeline.Split`), so the project numbers are the tabs' numbers summed, never a second derivation. /stats and the `workflow` health family ([Health snapshots](workbench-files.md#health-snapshots)) both read it.

- **In the window:** the issue is `done` and its last transition to `done` in the stats sidecar is in the last 30 days. Done issues without one are counted as unread and left out.
- **Per issue:** cycle time (the tab's total), and per status (a status visited twice sums) the time in it and its agent, waiting and idle time. Approval waits are `OwnerWaits`. Rework is the tab's loops plus the count of backward transitions.
- **No CLI calls:** cycle time and time in status only; agent, waiting and idle show "—" on /stats.
- **Gate failures:** `transition` calls with exit ≠ 0, keyed by the status the call was made in, its `--to` and its `err_class`. Dry runs are counted apart: they are the agent checking before it asks.
- **Percentiles:** nearest-rank p50 and p90 over the issues in the row.
- **Cost:** each clilog and each playtest results file is read once per aggregate (`timeline.Cache`), and each issue costs two git calls. On Kestrel (65 issues in the window) it takes about half a second.

## Traces

A trace is one record per issue of what each stage cost: one **span** per status visit (entering a status to leaving it; a status entered twice is two spans). It is built from what is already recorded, and it never leaves the machine: it holds sizes, counts, times and ids, never a briefing's or a transcript's text.

| Span field | From |
|---|---|
| `status`, `from`, `to`, `wall_sec`, `open` | the stats sidecar's transitions; the open span runs to now |
| `agents`, `sessions` | the sidecar's dispatches (the one running when the visit starts, and each in it) and the transcript's session ids |
| `models` | the transcript messages timed in the visit |
| `briefing` (`kind`, `bytes`, `tokens`, `memories`, `decisions`), `briefings` | the sidecar's `briefings`: the first briefing sent in the visit, and how many |
| `tokens` (`in`, `out`, `cache_read`, `cache_write`, `known`) | the Claude Code transcripts of sessions in the issue's worktree (`bench.EachMessage`, the sessions `internal/spend` counts as the issue's), each message by its time |
| `cli_calls`, `cli_refused`, `calls_known` | the clilogs the Timeline reads |
| `gate` (`to`, `tries`, `first_try`) | the transition out, and the refused real `transition --to` the same status before it (dry runs don't count) |
| `back`, `entered_back` | the move out (in) goes to (comes from) a status earlier (later) in the workflow's order |
| `ships` (`at`, `landed`, `lock_wait_sec`, `merge_sec`, `rounds` [`check`, `sec`], `landed_check_sec`, `total_sec`) | the sidecar's `ships`: each `issue-cli ship` run started in the visit (the shipping span), landed or not, with the seconds its verdict line ends with |

**Briefings** are the one thing added to what was recorded: a launched dispatch, a delivered reprompt (the prompt they paste) and `issue-cli start` (its own output) append `{at, kind, status, session, bytes, tokens, memories, decisions}` to the stats sidecar's `briefings`. Tokens are `tokens.Estimate` (bytes / 4), an estimate. The memory ids are the briefing's pins (a dispatch) or the memories start printed; the decision refs those of its Decisions in force block. Reads (`show`, `dispatch-prompt`, `trace`, `critique --brief`) record none.

**Unknown is not zero.** A visit no transcript covers (a Codex worker, whose rollout files give totals per session only; transcripts on another machine) has `tokens.known: false` and shows "—"; without a clilog the calls and first tries are unknown; an issue started before briefings were recorded has none. Nothing is backfilled.

**Where it is:**

- `<issues>/.traces/<slug>.jsonl`, one span a line, rewritten whole after every real `transition` (which prints `Trace: <file> (issue-cli trace <slug>)`; a failed write is a warning, never a failed transition). The call that made the move is in the clilog only after it exits, so the file counts it at the next transition.
- `issue-cli trace <slug>`: the spans as a table by stage, `--json` as JSON, `--write` rewrites the file.
- The issue page's **Timeline tab** has a **By stage** table, one row per span, built live from the same sources, with a line naming what was not read.
- A benchmark run's `run.json` has a `trace` on each task record (see [the benchmark](benchmark.md#reading-results)), and `bench compare` a **By stage** section.

**Ship runs** are recorded too: each `issue-cli ship` run that got past its preflight appends `{at, landed, lock_wait_sec, merge_sec, rounds, landed_check_sec, total_sec}` to the sidecar's `ships` (`tracker.RecordShip`). `lock_wait_sec` is the fast-forward waiting on another git's `index.lock`, `merge_sec` the merges of main, `rounds` one entry per round's check (`check`, `re-check`, or `skipped` for a remembered PASS), `landed_check_sec` the full check on the landed tree (absent when it did not run).

Code: `internal/trace` (Build, ByStage, the file), `internal/issuetrace` (an issue's sources), `tracker.RecordBriefing`, `tracker.RecordShip`.

## Implementation

Bare file names (`handlers_stats.go`, `templates/…`, `static/…`) are in `internal/viewer/`.

- `internal/tokens/estimate.go` — `Estimate(s string) int = len(s) / 4`. Single function, easy to swap for a real BPE later.
- `internal/tracker/stats.go` — `TransitionStat`, `StatsStore`, `Dispatch`, sidecar I/O (`StatsSidecarPath`, `LoadStats`, `SaveStats`, `AppendTransitionStat`, `RecordDispatch`), and the cost functions `StaticTransitionCost(wf, from, to)` and `DynamicTransitionCost(wf, from, to, body, comments)`.
- `internal/tracker/stats_wait.go` — `OwnerWaits`, the derived "waiting on you" per approved gate.
- `internal/agentrun/agentrun.go` — `Start` appends a `dispatches` entry once the agent's tmux session is created.
- `internal/tracker/dispatch.go` — `AgentDispatchPromptTemplate` constant (single source of truth shared with `handlers_dispatch.go`; named `{{slug}}`, `{{system}}`, … placeholders that `BuildAgentPrompt` fills from `agentPromptFields`) and `AgentDispatchPromptStaticCost()`.
- `internal/tracker/workflow_transition.go` — `ApplyTransitionToFileWithFields` snapshots a `TransitionStat` after a successful transition, capturing the pre-transition body and comments for the dynamic cost, and `branchShas` adds `branch_head` / `merge_sha` (`WorkflowConfig.RepoRoot`, set from the project).
- `internal/timeline/` — the Timeline tab's derivation: `Load` (stats sidecar, clilogs, work branch, playtest runs), `Split` (bands, gaps, owner waits, rework), `Aggregate` and the `workflow` health family. `timeline.go` and `timeline_sources.go` at the root build the tab's view on top.
- `handlers_stats.go` — the `/stats` route handler. Walks the project's issues and aggregates per-(from→to) and per-issue, and builds the time section with `timeline.Aggregate`. `runTelemetryReport` (package var, stubbed in tests) and `loadCLIUsage` produce the CLI usage block.
- `stats_dashboard.go` — the dashboard model: options, gauges, trends from the snapshots, time bars, weekly columns, drill-downs. `buildDashboard` reads nothing from disk.
- `stats_cache.go` — the per-project aggregate and CLI usage cache, and `warmStats` at server start.
- `stats_overview.go`, `templates/stats_overview_wb.html` — `/stats` across projects.
- `stats_view_wb.go`, `templates/stats_wb.html`, `templates/_workshop_stats.html` — the Workshop Board page: `buildStatsWb` turns `StatsData` into `wb/*` cards (`wb/gauge`, `wb/chart-card`, `wb/table-card`, `wb/fold`, `wb/see-also`, `wb/empty`, `wb/seg-links`, `wb/project-stat`). The hall header is built in parallel with the stats (`handleStats`).
- `internal/chart/` — line, stacked bars, columns, gauge and sparkline as SVG, each with `Table()`.
- `internal/milestone/` — the current milestone (`Pick`, `Released`) and the `milestone` health family.
- `static/workshop-stats.js` — Copy buttons and remembered options.

## Measure before and after

An improvement to the factory's cost (a smaller briefing, fewer tools for workers, fewer turns per issue) records the same numbers before and after it ships, from `issue-cli spend` ([By kind of session](departments.md#by-kind-of-session-spend-kinds), [Turns by cause](departments.md#turns-by-cause-spend-turns)):

1. **Before**, on the issue's branch before it merges: pick a window that ends now and is long enough to hold typical work (7 days), and record both views with fixed times, so a rerun gives the same numbers:

   ```bash
   T1=$(date -u +%Y-%m-%dT%H:%M:%SZ)
   issue-cli spend --kinds --all-projects --json --since 2026-11-11T00:00:00Z --until "$T1" > before-kinds.json
   issue-cli spend --turns --json --since 2026-11-11T00:00:00Z --until "$T1" > before-turns.json
   ```

   Attach both to the issue (`issue-cli attach <slug> before-kinds.json --section "Measurement"`) and write the rows the change aims at (say `dark-factory worker`, its turns and USD per session, or the share of `read` turns) and the window in a `## Measurement` section.
2. **After**: once the change has run for a window of the same length (7 days after the merge), run the same two commands with that window's `--since`/`--until` and attach `after-*.json`.
3. **Compare per unit, not in total**: the amount of work differs between windows, so compare tokens or USD per session, per turn or per issue of the same kind (`tokens / sessions` of a row, `by_cause.read.turns / turns`). Use the same prices on both sides (`--prices <file>` pins them; the output marks each price `assumed` or `confirmed`).

The JSON's `rows` and `workers` carry `project`, `kind`, `job`, `type`, `stage`, `sessions`, `turns`, the token counts, `usd_estimate`, `share` and `weekly_limit_share`; `--turns` carries each issue's `by_cause` (turns and `context_tokens` per cause: `transition`, `validate`, `read`, `red_round`, `edit`, `run`, `git`, `issue_cli_read`, `explore`, `text_only`, `rest`), `transitions_refused`, `red_rounds`, `dry_runs`, `follow_on_reads`, `follow_on_explore` and `follow_on_explore_context_tokens`. A window measured before the causes were split has its edit, run, git, issue-cli read, explore and text-only turns in `rest`: compare `rest` plus those across such a pair. Nothing in either is text from a transcript.

## Experiments

The experiment loop (factory/factory-experiment-loop) measures a change to prompts, `workflow.yaml` or a tool before the owner adopts it. It goes propose → experiment → adopt, and the benchmark (factory/factory-benchmark-and-evals) is its yardstick.

**What an experiment is.** An ordinary issue labelled `experiment`. Its walk is the usual feature or tweak path, and its change is code on its branch. The issue's data sidecar holds an `experiment` block: hypothesis, the retros it came from (`source`), the globs the branch may change (`change`), the target (`metric`, `up|down`, `threshold`), the benchmark, the baseline and candidate runs, the verdict with its reasons and numbers, and later `adopted` / `rolled_back`. `issue-cli show` and `start` print an `Experiment:` line under the header.

**Propose.** `issue-cli experiment candidates [--min 3]` reads the retros' Workflow-bin findings (the Base workflow and Subsystem workflow lines, the same parsing as the Retro sorting room, `internal/retro`). It lists the terms that come back in `--min` or more issues (code-like names such as `check-script`, the workflow's own prefixes inside a sentence such as `tests:`, `Proves:` or `Catalog:`, and all-caps names such as CHANGELOG; plain words aren't grouped, being too noisy), then the single findings of the last 30 days, each with its retros and any open experiment already using them. It writes nothing. An agent proposes on the issue trail; the lead or the owner files the proposal as an issue (at `idea` is fine, no label needed). One command turns it into an experiment: `issue-cli experiment init <slug> --hypothesis "…" --target gates_first_try:up:0.05 --source retros/<file> [--change workflow.yaml]` adds the `experiment` label (other labels and the status stay) and writes the block. The other `experiment` subcommands refuse an issue without the label and name this command.

Targets: `pass_rate`, `gates_first_try`, `rework`, `judge`, with the threshold in the metric's own units; `tokens`, `cost`, `wall`, with the threshold as a fraction of the baseline.

**Experiment.** `issue-cli experiment run <slug>`, on the issue's branch:

1. Guard. The branch contains main (merge main first). Its diff against main touches no protected path and, when `change` is set, only those globs. Protected paths are the `protected:` list of the owner's `<bench dir>/<benchmark>.yaml`, or by default `internal/bench/**`, `internal/experiment/**`, `internal/health/bench*`, `cmd/issue-cli/cmd_bench*`, `cmd/issue-cli/cmd_experiment*`. The loop can't change its own yardstick, and nothing in it writes the bench config.
2. Baseline. A finished run that measured main's sha is reused; otherwise `bench run <benchmark> --setup <main sha>`.
3. Candidate. `bench run <benchmark> --setup <branch sha> --label experiment:<slug>@<sha>`.
4. Verdict:
   - **broken**: the runs can't be compared (a run didn't finish, other tasks or holdout size, another model or Claude Code version, no value for the metric);
   - **rejected**: a task that passed now fails, the pass rate drops, or the target misses its threshold. A pass-rate move under one task counts as no change;
   - **promising**: otherwise.
5. Record. The block, an `experiment:` comment with the numbers (holdout only as passed n/m), and on promising a `## Experiment result` table.
6. By workflow. Beside the verdict, each workflow's own verdict (`bench compare`'s By workflow), marked changed or control by the files the candidate's commit changed since main ([which workflows a branch changed](benchmark.md#which-workflows-a-branch-changed)). They go in the block as `workflows:` (with `workflows_note:` when they are missing or unmarked), on the `experiment:` comment's `workflows:` tail, in a By workflow table under `## Experiment result`, and in `experiment show`. They are advice: the overall verdict and its target are unchanged, and a control turning net negative is a warning line.

**Which prompt cells it reaches.** A type's own status `prompt:` replaces the base one ([Types of Work](Workflow/types.md)), so a prompt is a cell: (type, status). `issue-cli prompt-cell <slug>` says, before any run, which cells a proposal edits and which benchmark tasks walk through them. With a branch (`--ref`, else `work/<slug>`), it reads the workflow file at main and at the branch; a cell is edited when its status prompt or an `inject_prompt` on an edge into it differs, and a change in one `systems:` overlay is listed as `type · status · system`. A proposal with no branch names them: `--cell "in progress"` is the base prompt (every type that shares it), `--cell tweak:in progress` one type's cell. Tasks are the benchmark's, else the slugs under the proposal's `## Bench tasks`; a task is reached when an edited cell is on its type's path at or after its start, and a missed one says why (`tweak has its own in progress prompt`, `tweak's path skips in design`, `starts at testing, after in progress`). It ends `Reach: N of M tasks` and writes nothing; `--json` prints the same. `experiment run` prints that Reach line in its plan.

**A pinned baseline.** Main's sha moves with every merge, so the baseline found by main's sha is gone the next day. `experiment run <slug> --baseline <run>` pins a finished run of the benchmark instead: the branch is cut from the commit that run measured, which stands in for main in the guard and the diff, and the run is never run again (`Baseline: pinned run <id> (<sha>; main is N commit(s) past it)`; the block records `baseline: {ref: pin, …}`). So one baseline serves every candidate of a pass cut from that commit. A branch that merged main's later commits is refused (the candidate would measure them too), and so is a run that didn't finish. Without `--baseline` nothing changes; the refusal for a branch that no longer contains main names the newest finished run to pin. The nightly keeps tonight's baseline.

`--dry-run` prints the guard and the plan and runs nothing. The plan ends with a `Cost:` line, also printed before a real run: `≈ 210M tokens, 9.2 h, $… ` for the runs it will start (both, or only the candidate when the baseline on main's sha is reused, said under it), from the benchmark's newest finished run's mean per task times its task count (`bench run`'s estimate, `bench.ForecastRun`). USD is priced with today's `prices.yaml` (a figure the run recorded wins); `prices.yaml unset` when there is none, `USD unknown` or `≥ $…` when it misses a model, with the note saying which. No finished run, or no benchmark, says so and names no number. An experiment issue's page shows the same estimate as a **Cost preview** row in its Fields card until the experiment has a verdict. `experiment record <slug> --baseline <run> --candidate <run>` judges two runs that already exist. Runs start only from a session the owner started, or on a night the owner queued it for.

**Queue for a night.** `issue-cli experiment queue <slug> [--ref <branch>] --quote "<owner's words>"` (the owner, or a lead with the owner's words; workers are refused) writes `queue: {at, by, quote, ref}` into the block; `--ref` defaults to `work/<slug>`. The next `bench nightly` runs the oldest queued experiment once against that night's baseline and records the verdict as above; the entry gets the night's date (`ran`), or `why` when the guard skipped it. `experiment unqueue <slug>` takes it off; `experiment show` prints the queue line, or the queue command for an experiment not yet adopted ([Every night](benchmark.md#every-night)).

**Adopt.** The owner adopts the change, even in YOLO: YOLO passes no gate of an issue labelled `experiment` ([YOLO](Workflow/yolo.md)). A rejected experiment is parked with its reason. The adopted commits carry the trailer `Experiment: <slug>`. A change that adds or bumps a catalog feature may name it in its entry file, `workflow-features/<id>.yaml` (`experiment: {slug, measured: <verdict line>}`), and the Updates card shows "Measured by experiment …".

**Roll back.** `issue-cli experiment rollback <slug>` creates branch `revert/<slug>` with one `revert(experiment): …` commit reverting the commits on main with that trailer. It never touches main; the owner reviews and merges it. The numbers stay in the sidecar.

Code: `internal/experiment/` (block, `Judge`, `Guard`, `Protected`, `Candidates`, `EditedCells`/`NamedCells`/`Reach` in cells.go, `Pinned` in pin.go, the git helpers), `cmd/issue-cli/cmd_experiment*.go` (one file per subcommand), `cmd/issue-cli/cmd_prompt_cell.go`, the exception in `internal/yolo/eligible.go`.

## Out of scope (today)

- **Actual measured tokens.** No plumbing into the agent dispatch / Claude API response path. The sidecar reserves the field; the population pass is a follow-up.
- **Per-model breakdown.** One approximation across the board.
- **Token cost on the Timeline tab.** Dropped on 2026-10-22; the Stats tab is the only place token estimates show.
- **Backfilling historical transitions.** Only transitions performed after the feature shipped are recorded.
- **Storing the verbatim input string.** Counts only; if "why is this transition expensive?" becomes a real question, snapshot text can be added later.
