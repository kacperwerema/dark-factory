---
title: "YOLO Mode"
order: 4
---

# YOLO Mode

YOLO mode is the strongest switch in the engine. For a window the owner chose, `require_human_approval` gates pass without the owner. The gates don't go away: each pass is marked on the issue, and the owner reviews it after the fact.

It skips only the human. CI, agent tests, proofs, agent code review, retros and the agents' permission prompts stay on. YOLO starts no agents: it only stops gates from blocking the ones already running.

## Turning it on

YOLO is always turned on with an end and the owner's words:

- in the viewer, from the company level (L1) of the Workshop Board: the dialog lists the gates that will pass, what still guards, the duration and the valves;
- or by the project lead, when the owner asks in lead chat:

```bash
issue-cli yolo on --until 08:00 --quote "go yolo till morning"   # until morning (the default in the dialog)
issue-cli yolo on --until 4h --quote "…"
issue-cli yolo on --until off --quote "…"                          # until turned off: spelled out on purpose
```

Workers can never turn it on, extend it or review passes. `--no-ci-valve` drops the CI valve, and `--allow-releases` unlocks `release publish`.

`issue-cli yolo status`, `extend --until …`, `off [--reason …]`.

State lives in the main checkout under `.yolo/` (ignored by git, like `.ci/`): `.yolo/<project>.json` holds the current window (since, until, who, the words, valves), and `.yolo/<project>.log.jsonl` the closed ones with why they ended (`expired`, `valve: CI red 34 min`, `turned off by …`).

## What passes, and what still waits

While YOLO is on, `issue-cli transition` (and `issue-cli start` on a backlog or other handoff issue) passes a gate when all of these hold:

- the step is forward along the issue's path (not backwards);
- the target status is not optional (diverting to `parked` still needs the owner);
- the issue is not labelled `experiment`: an experiment's change is adopted by the owner, so every gate of it waits (the refusal and `transition --dry-run` say so; see [Experiments](../workflow-stats.md#experiments)). The label is set by the owner: the viewer's post-mortem Agree and `experiment init` set it, `issue-cli create --label experiment` on a new issue, and `issue-cli update <slug> --label experiment` marks one already filed. An open `question:` comment holds nothing: a YOLO worker asks and goes on;
- the gate is not the adoption gate of an issue labelled `trial` (and not `experiment`). A trial is a change to try and keep or drop on what it measures, as a sweep or a post-mortem proposes one: `issue-cli create` labels a title starting "Try:" `trial` by itself (`--label trial` and `update <slug> --label trial` set it by hand). Its gates up to the build and its tests pass like any issue's; the gate that adopts it waits for the owner, and the refusal says to stop and post a `question:` comment asking the owner to adopt or drop it (D-1 of workflow/a-trial-titled-try-waits-for-the-owner-at-its-adoption-gate-only-and-yolo-passes-the-gates-before-it). The adoption gate is `yolo.AdoptionGate`: of the steps on the issue's type's path that need an approval, start at or after the work status and end in a status that isn't optional, the one ending furthest along. In this repo's workflow: `human-testing → documentation` for feature and bugfix, `testing → shipping` for tweak, `in progress → shipping` for docs, `human-testing → done` for report, `in progress → done` for epic; chore has none, so nothing of a chore trial waits. An issue labelled both `trial` and `experiment` (`experiment init` on a trial) holds at every gate;
- the issue is not labelled `design-first` while the gate leaves the status with the `design` [role](overview.md#status-roles-role) (`in design → backlog` in the bundled workflow): the owner looks at the design before the build, so that one gate waits and the issue is in Needs you; its later gates pass as usual, and on a path with no design status the label holds nothing;
- no box marked `(owner)` that is due before the build is open, while the gate ends at or before the work status (`in design → backlog` and `backlog → in progress`, or `idea → in progress` on the bugfix path). A box is due before the build when its text says so ("A design sketch shown to the owner before building … (owner)", "before the build", "before implementation", "before any code") or it sits in the section of a status before the work status (`## Idea`, `## Design`), `tracker.OwnerBoxesBeforeBuild`. The refusal names each box and says to stop; the issue waits on the gate in Needs you, and once the owner ticks the box YOLO passes the gate. Every other `(owner)` box still waits in the after-the-fact queue (see [Owner checks](#owner-checks));
- the gate is not `owner_only` (see [Gates YOLO never passes](#gates-yolo-never-passes));
- nothing else is missing: every checkbox, proof, field and shell gate still applies.

The pass writes the marker on the issue, the same shape as any approval comment:

```
approval: "YOLO" (yolo · agent-shop · from in design, 2026-10-29) → backlog
```

Stats, the Timeline and the Evidence tab read it as an approval. The rest of the run is unchanged.

The Human Testing approval passes too, like any gate, whatever the status holding the `owner-test` [role](overview.md#status-roles-role) is called, and waits for the owner's review after the fact (the owner's decision, D-1 of `cli/under-yolo-transition-human-testing-documentation-dry-run-says-ready-the`). Only YOLO passes it: `approve --to human-testing` from the CEO still refuses.

At `human-testing → documentation` the worker runs the guided checks and playtests itself (`issue-cli check-script <slug> --yes`, `make ux-test ISSUE=<slug>`) and leaves the evidence; the `YOLO:` line in `start` and `show` says so.

These still wait for the owner: the gates listed under [Gates YOLO never passes](#gates-yolo-never-passes), merging and pushing rules the lead holds, and anything the lead's brief reserves.

## Gates YOLO never passes

A review after the fact can't take back money spent or a post that went out. A step that spends money or publishes outside the machine sits behind a gate marked `owner_only`, and YOLO never passes it:

```yaml
transitions:
  - from: "owner review"
    to: "publish"
    actions:
      - type: "require_human_approval"
        status: "publish"
        owner_only: true
```

- With YOLO on, `transition` and `start` refuse it: "YOLO is on, but this gate is the owner's even in YOLO: the step spends money or publishes outside the machine … Stop here and tell your lead." `transition --dry-run` keeps the approval among what's missing and says the same, and the Next hint in `start` / `show` stops saying YOLO will pass it. Nothing is written on the issue.
- The issue keeps waiting on that approval, so it is in Needs you like any gate. The owner approves it as today: in the viewer (the issue, or Needs you's bulk approve), or the CEO relays their words with `issue-cli approve <slug> --to <status> --quote "…"`. It is not a YOLO pass, so it doesn't go in the after-the-fact queue.
- With YOLO off, `owner_only` changes nothing: it is an ordinary approval.
- `owner_only` belongs on the `require_human_approval` action; on any other action it does nothing (lint says so). A type or system overlay can add it to an edge, and `replace: true` on an overlay edge without it drops it, so lint reads each type's merged path.

The gates YOLO never passes, listed by `issue-cli yolo status` (`never_passes` in `--json`), `yolo on`, the turn-on dialog ("Yours even in YOLO"), the sidebar and hazard bands ("never passes: N", the list on hover) and `yolo.json`:

- owner_only: spends money or publishes outside the machine. Each such gate on the paths of Product's workflow and of every department with its own file, with the types that walk it when not all do;
- a gate into an optional status: a side step the owner chooses. Listed when a path has one, such as an approval on the way into `parked`;
- every gate of an issue labelled experiment: the owner adopts experiments;
- the adoption gate of an issue labelled trial (a Try: title): the owner adopts or drops a trial; its earlier gates pass;
- the design gate of an issue labelled design-first: the owner looks at the design before the build;
- the gates up to the build while an (owner) box due before the build is open: the owner ticks it first (tracker.OwnerBoxesBeforeBuild);
- release publish: external releases wait for the owner. Listed while releases are locked (the default; `yolo on --allow-releases` unlocks them for the window, and the valves line says so).

One rule decides a step: `yolo.Eligible`, which the transition asks. `yolo on` and the turn-on dialog list what passes by asking it for each step on each type's path (`yolo.Gates`), so a step that needs an approval is in that list or in this one, never both on one path.

The bundled `content` and `marketing` templates have `owner_only` on `owner review → publish`: every marketing channel (piece, seo-pass, social, and the ppc / cold-outreach slots once uncommented) launches, posts or sends in `publish`. A project on an older copy gets it from `issue-cli workflow upgrade` (catalog entry `owner-only-gates`).

`issue-cli health lint` (check `owner-only`) warns when:

- a path enters a status named `publish`, `launch` or `send` through a gate that isn't `owner_only` (or has no approval at all);
- a department has a connector with `sends: true` (it publishes or spends, [Connectors](../departments.md#connectors)) and the workflow its issues walk has no `owner_only` gate;
- `owner_only` sits on an action that isn't an approval.

## Safety valves

- **CI red for more than 30 minutes** turns YOLO off. The viewer's watcher checks every 30 s, and `issue-cli transition` checks too, so the valve works without the viewer running. The clock starts at the first red run (`red_at` in `.ci/state.json`). Without local CI the valve can't work, and `yolo on` says so.
- **No external releases**: `release publish` refuses while YOLO is on unless it was turned on with `--allow-releases`. `release publish <version> --dry-run` still runs: it writes nothing and lists the YOLO window as what the real run waits on.
- **The end**: an expired window reads as off everywhere, even before anything writes it down.

## How agents find out

- `start`, `show` and `context` print `YOLO: on until 08:00 (…)` next to the Lead line.
- The briefing and `start` print the YOLO rule, one paragraph (`tracker.YOLORule`):

  > YOLO rule: don't ask the owner and don't stop at gates. Answer open questions yourself: the design's go in its ## Clarify round, each marked assumed (issue-cli clarify <slug> --assume); record any other answer you give yourself with issue-cli decide <slug> --provisional --text "..."; put what you can't answer in a question: comment and go on. Gates pass and the owner reviews them after the fact. Still the owner's, even in YOLO: experiments, a trial's adoption gate, release publish, a gate into an optional status, the design gate of an issue labelled design-first, the gates up to the build while an (owner) box due before the build is open, product-policy rules, and anything that spends money or publishes outside the machine (owner_only gates); for those post a question: comment and stop.

  It reads the same on every path. The Human Testing approval is not in it: YOLO passes that gate too, so a worker doesn't stop at `human-testing`.

  Product-policy rules name no gate: nothing in the code holds them, so a worker judges what counts. `start` and `transition` print it in their guidance block in place of the status and entry guidance sentences that say to ask, clarify with or tell the human, or to stop and end the turn (`tracker.YOLOGuidance`); the other sentences print as written. `show` and `transition` print one line in its place, `YOLO on: the rule is in your briefing.` (`tracker.YOLORulePointer`), so the paragraph prints once a session. With YOLO off the guidance is unchanged.
- The dispatch prompt follows: under YOLO its "stop at every gate" lines, the start / ask / transition steps (the ask step names the issue's slug, not `<slug>`) and the in design / backlog reminders carry the YOLO wording, and its status guidance goes through the same filter with the rule after it.
- `transition` prints `YOLO: gate in design → backlog passed without the owner, marked for review after the fact`. Its next step says to run the gated transition instead of stopping.
- `start` on a backlog issue passes the gate the same way, judging it as already claimed (in design → backlog clears the assignee), and prints the same line under its AUTO-ADVANCED banner.
- `transition` passes the gate only when the approval is all it still lacks. When something else is open, it refuses with that and not with the approval: after backlog cleared the assignee, a lead's `transition --to "in progress"` says `no assignee — re-claim the issue with: issue-cli start <slug>` and `YOLO passes the "in progress" approval once this is done`, and leaves no YOLO approval behind. A gate that YOLO doesn't pass (YOLO off, owner-only) still says `not human-approved`.
- `transition --dry-run` drops the approval requirement YOLO would pass and says why.
- When YOLO has just ended, a refused gate says when and why (`YOLO turned off at 07:12 (valve: CI red 34 min)`).
- Decisions made with `decide` and no `--quote` while YOLO is on are recorded with how `YOLO`. `--provisional` adds the word explicitly (`YOLO, provisional`), with or without YOLO. The Decisions log shows them as "without your words": Confirm records your words on the same D-n (no CEO needed), Question it goes to the CEO. Decisions marked `(provisional…)` in their text get the same box ("Provisional — not confirmed by you yet."), even with a relayed quote.

## Review after the fact

Every pass waits in the "after the fact" queue until the owner reviews it:

- `issue-cli yolo queue` lists them (slug, from → to, by whom, when; an owner check by its box, text and why);
- **Agree** (sidebar, the issue page, or `issue-cli yolo review <slug> --agree --quote "…"`) writes `yolo-review: agreed "<words>" (<how>, <date>) → <status>`;
- **Back to <status>** (viewer only) moves the issue back to the status it left at the gate, with the owner's words, and writes `yolo-review: back to <status> "<words>" …`. The move is the same one Send back for fixes uses (`tracker.MoveBack`), so it works on workflows that declare no backward edge. The lead and the worker see it on the trail.

The queue is derived from comments: a YOLO approval with no later `yolo-review:` for the same status.

### Reviewing the queue together

The review unit is the issue. The queue holds one entry per issue (`yolo.Entry`: its gates passed without the owner, and the owner checks they left open), and every count is the number of issues, with "N gates, M owner checks" as detail: the header's "N issues to review after the fact", the map's lot, the classic sidebar, Needs you's After the fact (`needs-you.json` `after_count`, `after_gates`, `after_checks`), `yolo.json` and `issue-cli yolo status` / `yolo queue` (`--json` lists the entries).

`/p/<project>/yolo/review` (yolo_review.go) is the whole queue on one page: one card per issue, the issue with the oldest waiting item first, 15 issues a page. Each card shows the issue's evidence from its Evidence tab (up to two playtest shots, the last `tests:` line and whether it ran after the last change, the branch's commits, files, lines and top areas), its gates, and its owner checks:

- **Agree** (one per issue) covers every gate still waiting: one `yolo-review: agreed …` comment per gate. The owner checks stay.
- Each **owner check** is the owner's on its own: **Tick** (`…/owner-checks/tick`, the box is ticked on the issue) or **Agree without it** (the box stays unticked).
- **Back to <status>** (one per issue, words required) moves the issue once, to the status it left at its latest gate, and settles its gates and owner checks with `yolo-review: back to <status> …`.
- **Agree all** (the summary, in the owner's signed-in browser only) agrees the whole queue at once, every page of it: gates, assumed answers, decision items and owner checks. A confirm names the counts ("229 issues · 439 gates · 218 owner checks") and the oldest date, with optional words (default "Agree all on the YOLO review page, <date>"). It posts the items the page loaded (`{slug, key, comment}` each) and agrees each key through the same record as the issue's Agree; a key with a waiting pass the page did not show (it came in after the page loaded) is skipped, so is one nothing waits under any more. Owner checks are agreed without a tick: their boxes stay open. The page reloads to what is left with "Agreed N items on M issues ✓ · K skipped".

Every write is the owner's: `yolo/review`, `yolo/review/all`, `…/yolo-review` and `owner-checks/tick` are owner-only routes (docs/API/security.md), so an agent, curl or a forged header gets 403. The page is linked from the header's count, the company's "To review after YOLO", Needs you and `issue-cli yolo status` / `yolo queue`.

### Owner checks

A box only the owner can check (see [Proof Links](proof.md#owner-checks): a playtest judgement step, a guided
check step the machine run left to the owner, a criterion marked `(owner)`) neither blocks YOLO nor passes
silently (one due before the build is the exception: it holds the gates up to the build, see
[What passes, and what still waits](#what-passes-and-what-still-waits)):

- `criteria_proven` at `testing → human-testing` doesn't count an unproven owner check; every other criterion
  still needs its proof.
- The box stays unticked: no trailer ticks it. The transition writes, once per box while it waits,
  `yolo-owner-check: AC6: owner check, not done (playtest judgement step TP9) "<box text>" · from testing`
  and prints the same line.
- It waits in the queue as "AC6: owner check, not done" (`yolo queue`, the sidebar, the company's list, Needs
  you, and on the issue under Passed in YOLO with its text and why). It leaves the queue when the box is
  ticked, or on the owner's review: Agree (`yolo review <slug> --agree --status AC6 --quote "…"`) or Back to
  the status it left.

Boxes outside the criteria that are the owner's join the same queue: every box in `## Human Testing` (HT1,
"Human verification complete if required") and any box marked `(owner)` (anywhere in its text, or starting `Owner visual check …`; [Proof Links](proof.md#owner-checks)), such as the bugfix path's
Manual box "Repro steps re-run and the bug is gone (owner)". Nothing gates on them, so they are queued when a
YOLO gate passes from `testing` on (an approval gate, the proof or guided-check gate at `human-testing`) and
when the issue reaches `done`. A worker never ticks them.

An owner check also leaves the queue when the owner sends the issue back (Send back for fixes, a `rejected:`
comment by the owner); the next YOLO gate queues it again if the box is still unticked.

`check-script <slug> --yes` ticks nothing either: a passing machine run ends with "Left to the owner: TP4." per
script and lists every box on the issue still the owner's (`Left to the owner on <slug>`), with why.

An experiment's owner checks still block, like its gates. With YOLO off nothing changes.

### Assumed answers

Under YOLO the design's questions are not asked; they are answered. When a YOLO gate passes on an issue whose `## Clarify` still has open answers, `transition` marks each one `assumed — YOLO: took the recommendation (D-k)`, records D-k as a provisional decision naming the question, and prints `YOLO: clarify Q1 (D-3), Q2 (D-4) assumed`. This replaces `decide --provisional` lines and `question:` comments for those questions ([The clarify round](../workflow.md#the-clarify-round)).

Each assumed answer on an issue that has a YOLO pass joins that issue's entry (`yolo.Entry.Questions`, "1 gate, 2 assumed answers"). It is listed on the review page (with a link to the Station's Clarify card) and under Passed in YOLO on the Station. It leaves the queue in either of two ways:

- **The owner answers it** in the Clarify form. The assumed line becomes the owner's answer and a D-n decision that replaces the assumption's provisional one.
- **The owner reviews it**: the issue's Agree covers its gates and its assumed answers together (one `yolo-review: agreed … → Q2` per answer), and Back to settles them with the gates.

An assumed answer is never counted twice: while the review holds it, it is not a Needs you Clarify row. An assumed answer on an issue that YOLO never passed waits on Needs you like an open one.

A lead's relayed act on a hard decision (`decide --hard`, `--amend` of a hard line, `--replaces` of a hard one, each with the owner's `--quote`) posts a `decision: <ref> <what>, "<words>" — relayed by <lead> (YOLO)` comment while YOLO is on. It joins the issue's entry as a relayed decision (`yolo.Entry.Decisions`, "1 relayed decision"), and the issue's Agree settles it (`yolo-review: agreed … → <ref>`). See [Decision ledger](../workflow.md#decision-ledger).

A decision hold YOLO passes (`decisions_cited`, `citations_current`) doesn't stop the transition: it posts `yolo-hold: <rule> <ref> from <status>: <why>` (once while one for the same rule and ref waits), and the output says `YOLO: decisions_cited: <ref> not cited in ## Design — passed, in the after-the-fact queue`. It joins the issue's entry as a decision hold ("1 decision hold", `Pass.Hold` names the rule), the Station and the review page show it as `<ref>: <rule> passed in YOLO`, and the issue's Agree settles it. `transition --dry-run` lists the holds it would pass and writes nothing. Experiments' gates never defer them.

## Where it shows

- Every classic project page: a hazard line in the sidebar while on (until, passed, valves, Extend / Turn off now), and "N after the fact" with Agree / Back until the queue is empty.
- The Workshop Board (yolo_wb.go, templates/_workshop_yolo.html):
  - L1, the company: the **YOLO** switch in the header opens the turn-on dialog (the gates from workflow.yaml, what still guards, until 08:00 / 4 hours / until turned off, the valves, your words). While on, the Product room's gates stand open and the room carries "YOLO · N"; the side panel lists "To review after YOLO". The switch lives only here.
  - Every project screen (company, hall and its tabs, Report, the issue, the CEO chat): the hazard band under the header while on ("Gates pass without you · since 22:10 · turns off at 08:00 · passed: N · CI guards · no releases") with Extend (until 08:00, 4 more hours, until turned off) and Turn off now; "N to review after the fact" in the header while the queue waits.
  - L0, the map: the lot in yellow-black stripes with "YOLO until 08:00", and "N after the fact" in place of the orange "!". The counter stays after YOLO ends until the queue is empty.
  - L2, the hall: gates drawn raised (barrier up) while on; a crate that passed a gate in YOLO carries the yellow YOLO marker to the end of the line, reviewed or not.
  - L3, the issue: "Passed in YOLO" above Your move, one form per unreviewed pass, with Agree and Back to <status>.
  - Decisions: a decision recorded in YOLO (how `YOLO`) carries the YOLO tag in the Decisions log ("The agent decided alone in YOLO", Confirm / Question it) and on the issue ("YOLO · without your words").

Yellow-black stripes mean YOLO only; orange stays the owner's colour.

## Endpoints

- `GET /p/<project>/yolo.json`: state, passes, queue (one entry per issue: `slug`, `gates`, `checks`, `oldest`).
- `POST /p/<project>/yolo/on` `{until, words, ci_valve, releases}`, `/yolo/extend` `{until}`, `/yolo/off` `{reason}`.
- `POST /p/<project>/issue/<slug>/yolo-review` `{status, verdict: agree|back, words}`.
- `GET /p/<project>/yolo/review[?page=N]`: the review page; `POST /p/<project>/yolo/review` `{slug, verdict: agree|back, words}`: the owner's verdict on one issue's entry, answers `{ok, verdict, settled, checks_left, to}`.
- `POST /p/<project>/yolo/review/all` `{items: [{slug, key, comment}], words}`: Agree all over the items the page loaded, answers `{ok, agreed, issues, skipped: [{slug, key, why}]}`; an empty list is 400.

All writes go through the usual same-origin check.
