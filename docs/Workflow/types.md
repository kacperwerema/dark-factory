---
title: "Types of Work"
order: 2
---

> **Status: slice 1 implemented** (issue `workflow/types-of-work-epic-new-feature-bugfix-tweak-each-with-its-own-workflow`).
> Slice 2 (see "Slices") is not built yet. The code is in `internal/tracker/workflow_types.go`,
> `cmd/issue-cli/cmd_set_type.go`, `cmd/issue-cli/types.go` and `types_view.go`.

## Why

A project has one lifecycle. Every issue walks it, including a five-minute tweak the owner already decided in a
playtest. Types let a project give each kind of work (for example `feature`, `tweak`, `bugfix`, `epic`) its own
path through the statuses, with its own gates, validators, prompts and appended sections.

What already exists, and why it isn't enough:

| Feature | What it can do | Why it isn't types |
|:--|:--|:--|
| `systems:` overlays | override prompts, append actions | cannot drop a status or a gate |
| `optional: true` | skip a status going forward | applies to every issue, not one kind |
| explicit skip edges | e.g. `design → in progress` | open to every issue; hints still point at the linear next |
| `field_in` on a frontmatter key | gate a skip edge to `type: tweak` | hints, `process` and approve buttons still show the feature path |
| conventions in prompt text | "Umbrella issues: …" paragraphs | every agent reads every branch; nothing is enforced |

Types are not only for software work: a department's own workflow file can have them too. The Marketing template uses one type per channel (`piece`, `seo-pass`; see [Channels as types](../departments.md#channels-as-types)), and a recurring job picks its runs' type with `type:`.

Parent/child links (epic ↔ children) are **not** part of this design. They belong to
`umbrella-issue-grouping-multiple-issues`. Here, `epic` is only a type with its own path and prompts.

## Owner's choices (2026-10-06)

1. **Type overlays with a path** (not one full workflow per type, not per-status tags, not just gated skip edges).
2. **Retype**: an agent may change the type only while the issue is at its type's first status. After that, it's a
   human action in the viewer.
3. **Inherit + lint**: base edges whose two ends are both on the type's path are kept. A lint flags gaps.
4. **Epic scope**: type only. Parent links stay with the umbrella issue.

## Schema

```yaml
default_type: feature          # required when types: is present

types:
  <name>:
    description: "..."         # shown in process output, the create form and the type badge tooltip
    path: [s1, s2, ...]        # optional; the base statuses this type walks. Omitted = every base status
    statuses: [...]            # same as systems.<X>.statuses: prompt/description/template overrides
    transitions:               # same as systems.<X>.transitions, plus:
      - from: a
        to: b
        replace: true          # optional; this edge's actions and fields replace the base edge's instead of appending
        actions: [...]
```

- `path` entries must be names from the base `statuses:` list. An unknown entry is dropped and reported by the lint (not a
  load error: a failed load silently falls back to the default workflow). The base order wins: `path` picks statuses,
  it doesn't reorder them (the lint warns when `path` is listed out of base order).
- A type's `statuses` overrides and `transitions` that leave its `path` are ignored, and the lint reports them.
- A status only one type uses (say `repro`) still goes in the base `statuses:` list. The other types leave it out of
  their `path`. The base list is the **vocabulary and the order of the hall's stations**.
- `replace: true` is also accepted on `systems.<X>.transitions`, but only types need it.

## Resolution: `ForIssue`

One resolver builds the per-issue config. `Project.LoadWorkflowForIssue` calls it, and so does every per-issue call
site that calls `ForSystem` today (`handlers_workflow.go`, `cmd_process.go`):

```
base ──ForType(type)──▶ scoped ──Merge(system overlay)──▶ per-issue config
```

`ForType(t)`:

1. Clone the base. If `t` names no type (the project has no `types:`, or the type is unknown), return the clone.
2. If the type has a `path`, keep only those statuses in `Statuses` (base order), and keep only base transitions whose
   `from` (or `*`) and `to` are both on the path.
3. Merge the type's `statuses` and `transitions` with the existing `Merge` (descriptions and prompts override, actions
   append and dedupe). A transition with `replace: true` overwrites the base edge's `Actions` and `Fields`.

Then the system overlay merges as it does today. Its edges with an end off the path are dropped.

Because `Statuses` and `Transitions` are rewritten, everything downstream follows the type with no further changes:
`IsValidTransition` (the linear fallback runs on the path, so `idea → in progress` is the tweak's +1),
`NextRequiredStatus`, `DefaultNextStatus`, `RequiredHumanApproval`, `TransitionPrompts`, the approve buttons in the
detail view, and the dispatch prompt.

**Off-path rescue.** If the issue's current status isn't on its type's path (a hand edit, or a human retyped it
without picking a status), `ForIssue` keeps that status at its base position and marks it `global: true`. The issue
can then move to any status on its path. `show`, `start` and `transition` print a warning naming the path.

**The type of an issue** is the `type:` frontmatter key. It's empty when unset, and the issue then gets
`default_type`. An unknown value also gets `default_type`, plus a warning:
`type "chore" is not defined (types: feature, tweak, bugfix, epic); using default "feature". Fix: issue-cli set-type <slug> <type>`.

### Combining with system overlays

The order is base → type → system, so a system's status `prompt` replaces the type's prompt for that status (the
`Merge` rules as they are today). Systems that add guidance should use `prompt_append:` on the status, which keeps the
type's prompt and adds their lines after it (or `inject_prompt` on an edge, for guidance about that one move).
The lint flags a status prompt that both a type and a system set, and names `prompt_append`.

### Lint

`WorkflowConfig.Lint() []string`. Its output shows in `issue-cli process workflow` under
`== Warnings (workflow.yaml) ==`. Checks:

- `default_type` is missing or names no type; a `path` entry isn't a base status; a `path` is out of base order.
- **Section gaps**: an edge on a type's path validates `section_checkboxes_checked: X`, `section_has_checkboxes: X`,
  `has_section` or `section_min_length` on a section the base workflow appends somewhere, but no edge on the type's
  path appends it. Sections the base never appends (written by people, like `Repro`) are not flagged. Example: `type tweak: shipping → done checks section "Shipping", but nothing on tweak's
  path appends it — add an append_section to the edge into "shipping"`.
- A type and a system both override the prompt of the same status.

## CLI

Every change is a hint in CLI output, so agents in any project find types without prompt text.

| Command | Change |
|:--|:--|
| `create --type <t>` | New flag. The issue starts at the type's first status. Omitted: `default_type`, and the output says `type: feature (default; also: tweak, bugfix, epic — issue-cli set-type <slug> <type> while at idea)`. Unknown type: an error listing the types. |
| `set-type <slug> <type>` | New command. Allowed while the issue is at its current type's first status. The new type must contain that status; otherwise it sets the new type's first status. Later: refused with `type changes after "idea" are the human's call: ask them to change Type in the issue viewer (detail sidebar)`, except `set-type <parent> epic` on an issue other issues name in `parent:`, at any status (onto the epic's in progress when off its path); `transition <parent> --to done` does that retype itself when every child is done or parked ([CLI](../CLI/overview.md#types-of-work)). |
| `set-meta --key type` | Refused in projects with `types:`, with a hint pointing to `set-type`. Projects without `types:` keep `type` as a plain custom field. |
| `process workflow [--type t]` | No `--type`: the base lifecycle, then `== Types ==` with one line per type: name, description and path (`idea → in progress → playtest → shipping → done`). With `--type`: that type's lifecycle. Lint warnings at the end. |
| `process transitions [--type t] [<slug>]` | Scoped with `ForType`, then the system. The header names both: `== Transition Rules — type "tweak", system "UI" (issue ui/x) ==`. |
| `show`, `start`, `transition` | The header shows `Type: tweak`. The `Workflow lifecycle` line is the type's path. `== Next ==` comes from the scoped config. A bad-order error names the path: `cannot transition from "idea" to "discussion" — type "tweak" goes idea → in progress → … (must go to "in progress" next)`. |
| `list` | A `--type` filter (untyped issues count as `default_type`). Rows show the type column only when the project has types. `next` and `search` don't filter by type yet. |
| `--json` outputs | A `type` field (omitempty) on issue objects, plus `type_path` on `show` and `transition`. |

## Viewer

- **Board**: columns stay the base `statuses:` list (one board for every type). Cards get a type badge; `type` joins
  the default `card_fields` when `types:` is defined. There's a `?type=` filter next to `?system=`. Dragging a card
  already goes through the per-issue transition endpoint, so the type is enforced there.
- **Graph**: `?type=t` draws that type's path, and its approval markers come from the scoped config.
- **Detail**: the sidebar shows Type. The human can change it with a select (`POST /p/<proj>/issue/<slug>/type`).
  When the current status is off the new path, the form asks which status on the new path to move to. The approve
  buttons and the transition preview already use `LoadWorkflowForIssue`, so they follow the type.
- **Create form**: a type select, defaulting to `default_type`.
- **Dispatch**: the prompt builders already load the per-issue config. The briefing adds one line:
  `Type: tweak (idea → in progress → playtest → shipping → done)`.

## Migration and compatibility

- **Projects without `types:`**: `ForType` returns the base clone, so `ForIssue` returns exactly what `ForSystem`
  returns today. A `type:` key in frontmatter stays a plain custom field (still shown in the sidebar, still settable
  with `set-meta`). Tests: a golden test over every issue in this repo and in a fixture copy of Siege Cup's
  `workflow.yaml` asserts `ForIssue(i)` deep-equals today's `ForSystem(i.System)`, plus snapshot tests of
  `process workflow`, `process transitions` and `show` output for a project with no types.
- **Adding `types:` to an existing project**: issues without `type:` get `default_type`. Make that the type with no
  `path` (the full base) and nothing changes for them. No file rewrites are needed.
- **Stats**: transitions recorded before types carry no type. In slice 2 the `/stats` tab groups them under the
  default type.

## The `docs` type

The bundled `development` template and this repo's workflow.yaml have a fifth type for docs, README and screenshot
issues (issue `workflow/test-plan-named-na-cases-and-a-docs-type-of-work`). Those walked the feature path and
wrote N/A into every testing box.

- Path: `idea → in progress → shipping → done` (plus `parked` here).
- `idea → in progress`: body not empty, the owner's approval, an assignee; appends `## Implementation` (docs or
  screenshots changed as the body says, no code; `make validate` green).
- `in progress → shipping` (the type's own edge): Implementation ticked, a `docs:` comment, the owner's approval
  (they read the docs); appends `## Shipping`.
- No Test Plan, so no playtest, check-script or ux-test boxes. If the work needs code, the agent says the type should
  become tweak or feature.
- Lint check `types` warns on an open docs issue whose `## Wanted` or open criterion names a test, a package or a `.go` path: that work needs a type with a Test Plan.
- Catalog entry `docs-type` (requires `types-of-work`).

Other changes that don't fit a testing box keep their type and tick the box with a named N/A form
(`issue-cli check <slug> <id> --na "<reason>"`, [CLI](../CLI/overview.md#na-boxes-check---na)).

## The `report` type

Research and report-only issues (a benchmark pack, an upgrade plan, an experiment backlog) walked the feature path:
13 boxes ticked N/A, and an empty commit made only so `commits_reference_issue` passed and main could be
fast-forwarded. Their product is a file, and `sessions/` (gitignored, primary checkout only) was no place a worker could
write from its worktree. The `report` type in the bundled `development` template and this repo's workflow.yaml (issue
`workflow/a-report-type-of-work-research-and-report-only-issues-skip-the-build-path`):

- Path: `idea → in progress → human-testing → done` (plus `parked` here). No new base statuses, so no new board
  column and feature's path is unchanged. The type's prompts give the reused statuses their meaning: `in progress` is
  research and writing, `human-testing` is the owner's review.
- `idea → in progress`: body not empty, the owner's approval, an assignee; appends `## Research` (the questions listed
  in the body, the report on the shelf, code fixes listed under Follow-ups for the lead to file).
- At `idea` the type's own prompt tells the worker to move to `in progress` before it researches or writes, and
  `output add` refuses a report still at the first status of a path whose first move waits on an approval, with that
  `transition` as the fix. On a memory hold the lead's tick names an idle worker whose issue sits before its gate with a
  worker's `report:` comment and every Acceptance criteria box ticked as "finished at <status> without moving", with
  the move to make, not as waiting on the owner (2026-11-23: a report shelved at idea read as not started).
- `in progress → human-testing` (the type's own edge): Research ticked, `has_output: report`, a `report:` comment
  (the findings in a paragraph and the follow-ups); appends `## Owner Review` with one box marked `(owner)`.
- `human-testing → done` (the type's own edge): the owner's approval only. No Shipping, no `commits_reference_issue`:
  nothing is committed. Under YOLO the gate passes, and the open `(owner)` box goes to the after-the-fact queue.
- The report is an output on the departments' shelf, kind `report`:
  `issue-cli output add --issue <slug> --kind report --title "..." --file <report.md>` copies it to
  `<issues>/.outputs/files/`, with the work files (the private tracker too), from any folder. The issue's page lists it
  under Outputs with a link to the file, and the owner approves or rejects it on the shelf (`output review` is never a
  worker's).
- Once the report is on the shelf and the issue waits on the owner, its worker holds no worker slot, and the lead's tick closes its idle session; a re-dispatch resumes it ([A report waiting on your review](../agent-dispatch.md#a-report-waiting-on-your-review)).
- `has_output` failing prints the `output add` command; `show`, `start` and `transition` print the shelf hint for an
  issue whose path gates on it. Lint check `reports` warns on an issue past the gate whose report is gone (never added,
  file deleted, or rejected and not replaced), and on a done report whose Follow-ups list no issue or queue item quotes:
  a follow-up with no home ([what counts as quoting](../workbench-files.md)), once per issue however many outputs it
  has. An issue whose body names the report's output id (`o-YYYYMMDD-xxxx`) counts as coverage, in any status, done ones
  too; one such issue or queue item covers the whole report, so name in each issue which follow-up it takes. A follow-up that is the owner's call ends `(owner)`, or sits under a sub-heading or lead-in line naming the owner
  ("Owner actions:"); the check leaves those out and counts only the engine and docs work.
- Vendor facts come from the vendor's own page: the `in progress` prompt tells the worker to read prices, plans, limits
  and API fields with the web-fetch agent, put the page's URL beside each, and end the report with an `## UNVERIFIED`
  list (what no first-party page confirmed, or none). Lint check `reports` warns on a report past the gate whose newest
  output cites a price (a currency sign or code beside a number) or an API field (a line naming an API, endpoint,
  parameter or field with a name in backticks) and has no http(s) URL and no UNVERIFIED heading or lead-in line
  (`outputs.UnsourcedVendorFact`, internal/outputs/sources.go). What our own agents' tokens cost is no vendor price
  ("4,983 turns, 138M tokens, about $70"): a line that names tokens, turns, sessions, workers or leads and counts
  tokens or turns, or stands in a report measured from the Claude Code transcripts or `issue-cli spend`. A line with a
  rate ($5 per million), a plan or a one-time price still needs its source. GitHub star counts are no price; a price in
  a star table is.
- A score or health target a report sets names the arithmetic it rests on (current value, inputs, formula); the `in progress` prompt says so.
- Catalog entry `report-type` (requires `types-of-work`). When the lead files an issue it picks the type
  ([which type to file](../patterns/lead-session.md#which-type-to-file)).

## The `chore` type

A recurring job's housekeeping: no code, no commit, nothing for the owner to review. A `chore` walks idea → in progress → done with one Chore box and a `progress:` comment, no approval, and its close starts no post-mortem. It exists because a nightly job on the `report` path waits on the owner every night: its run holds the next one (`job due`: "last run … is still in …") unless the job sets `overlap: true`, and either way adds a Needs you row. A bundled brief asks for it through `builtinTypes` (`internal/jobs/builtin.go`); `builtin:lead-flush` does. A workflow without the type refuses the run and names the upgrade.

A brief that changes a file the repo tracks (code, docs, `workflow.yaml`, a department's `role.md`) is not a chore: it needs a commit and a ship. `issue-cli create --type chore` warns when the body names such a file, with the `set-type` line. The chore's idea prompt tells its worker to retype it there, while `set-type` still works; at `in progress`, where it doesn't, a step that turns out to change a tracked file is left undone and named in a `question:` comment for the lead to file as its own issue.

## Slices

1. **MVP** (this issue's acceptance criteria): the schema (`types`, `default_type`, `path`, `replace`), `ForType` /
   `ForIssue` with the off-path rescue, `Lint`, `Issue.Type`, `create --type`, `set-type`, `set-meta` refusal,
   `process --type`, the `show` / `start` / `transition` hints, list/next filters, the board badge and filter, the
   graph `?type=`, the detail Type select, the create form, and the dispatch line.
2. **Later**: per-type rows on `/stats` and `issue-cli stats`; a commented `types:` block in the `development` init
   template; parent links (`umbrella-issue-grouping-multiple-issues`), which can then replace the "Umbrella children"
   prompt paragraphs with an overlay keyed on having a parent.

## Worked example: Siege Cup (`wipe-manager`)

The base `workflow.yaml` keeps its lifecycle (idea → discussion → design → backlog → in progress → balance → playtest →
documentation → shipping → done, plus `parked` and `obsolete`). `feature` is the base. The "Umbrella issues: …"
paragraphs move out of the base prompts into `epic`, and the base `documentation → shipping` append gets a
`&shipping_section` anchor so the tweak and the bugfix reuse it.

```yaml
default_type: feature

types:
  feature:
    description: "New rules, numbers or content: the full path"
    # no path: every base status, every base edge

  tweak:
    description: "Already decided by the owner (who, when, in the body); no new rules or numbers; about half a day"
    path: [idea, in progress, playtest, shipping, done, obsolete]
    statuses:
      - name: "in progress"
        prompt: |
          Tweak: build exactly what the body says the owner decided. If it needs a new rule or number, stop and ask the
          human to change the type to feature in the viewer. Take a `--shot` screenshot before changing anything.
      - name: "playtest"
        prompt: |
          Post the before and after screenshots in one `shots:` comment with the `make run ARGS="..."` to see it,
          and ask the owner to approve them.
    transitions:
      - from: "idea"                       # the tweak's one human gate to start
        to: "in progress"
        actions:
          - type: validate
            rule: body_not_empty
          - type: require_human_approval
            status: "in progress"
          - type: validate
            rule: has_assignee
          - type: append_section
            title: Implementation
            body: |
              - [ ] Before screenshot taken (path in a comment)
              - [ ] Change made as decided, nothing more
              - [ ] `make test` green
      - from: "in progress"
        to: "playtest"
        actions:
          - type: validate
            rule: "section_checkboxes_checked: Implementation"
          - type: validate
            rule: "has_comment_prefix: shots:"
            hint: 'issue-cli comment {{slug}} --text "shots: before <png>, after <png>; make run ARGS=\"...\""'
          - type: validate
            rule: "has_comment_prefix: tests:"
          - type: append_section
            title: Playtest
            body: |
              - [ ] Owner approved the before/after screenshots
      - from: "playtest"                   # the owner's approval of the screenshots ships it
        to: "shipping"
        actions:
          - type: validate
            rule: "section_checkboxes_checked: Playtest"
          - type: require_human_approval
            status: shipping
          - *shipping_section              # add &shipping_section to the base documentation → shipping append_section
    # Inherited from the base: idea/in progress/playtest → obsolete, shipping → done.

  bugfix:
    description: "Something that worked is broken: repro and a failing test first, then the fix"
    path: [idea, in progress, playtest, shipping, done, obsolete]
    statuses:
      - name: "in progress"
        prompt: |
          Bugfix: first write a test that fails on the bug and commit it on its own (sha in a `repro:` comment), then fix
          it. No design doc. If the fix changes a rule or a number, stop and ask the human to make it a feature.
    transitions:
      - from: "idea"                       # no human gate: a confirmed bug can be picked up directly
        to: "in progress"
        actions:
          - type: validate
            rule: has_section
            section: Repro
            hint: "Add the steps, seed and expected vs actual: issue-cli append {{slug}} --body \"## Repro\\n...\""
          - type: validate
            rule: has_assignee
          - type: append_section
            title: Implementation
            body: |
              - [ ] Failing test committed first (sha in a `repro:` comment)
              - [ ] Fix makes it pass; no other behaviour changes
              - [ ] `make test` green
      - from: "in progress"
        to: "playtest"
        actions:
          - type: validate
            rule: "section_checkboxes_checked: Implementation"
          - type: validate
            rule: "has_comment_prefix: repro:"
          - type: append_section
            title: Playtest
            body: |
              - [ ] Human confirmed the repro no longer happens (`make run ARGS="..."` given)
      - from: "playtest"
        to: "shipping"
        actions:
          - type: validate
            rule: "section_checkboxes_checked: Playtest"
          - type: require_human_approval
            status: shipping
          - *shipping_section

  epic:
    description: "Umbrella: owns the design; children ship to master on their own; balance and polish playtest happen once, here"
    # no path: the full lifecycle, with the umbrella's own meaning per status
    statuses:
      - name: "in progress"
        prompt: |
          Epic: nothing is built on this issue. Children (issues with `parent: <this slug>`) branch from master and ship to master like any issue.
          Tick Implementation when every child has shipped, and list them.
      - name: "balance"
        prompt: |
          The joint pass: fold the children's `balance:` comments into a list, tune to the targets this design names,
          and keep the tuning history here.
      - name: "playtest"
        prompt: "The polish playtest for the whole feature, with cases as usual."
      - name: "shipping"
        prompt: "Close the epic when the human decides; run `make test` on master first."
    transitions:
      - from: "backlog"
        to: "in progress"
        replace: true                      # drop the feature's per-issue build checklist
        actions:
          - type: require_human_approval
            status: "in progress"
          - type: validate
            rule: has_assignee
          - &epic_implementation
            type: append_section
            title: Implementation
            body: |
              - [ ] Every child shipped to master (listed with #slug)
              - [ ] `make test` green on master
      - from: "design"                     # the fast lane needs the same replacement
        to: "in progress"
        replace: true
        actions:
          - type: validate
            rule: "section_checkboxes_checked: Design"
          - type: validate
            rule: "section_has_checkboxes: Acceptance Criteria"
          - type: require_human_approval
            status: "in progress"
          - type: validate
            rule: has_assignee
          - *epic_implementation
      - from: "in progress"
        to: "balance"
        replace: true                      # no per-issue tests: comment; children carry those
        actions:
          - type: validate
            rule: "section_checkboxes_checked: Implementation"
          - type: validate
            rule: field_not_empty
            field: base
          - type: append_section
            title: Balance
            body: |
              - [ ] Children's `balance:` comments folded into one list
              - [ ] Targets from this design met, or the gap logged on #sim/balance
              - [ ] Tuning history recorded (change → result)
```

What the lint reports for this file: nothing. Each type's `shipping → done` checks `Shipping`, and the tweak's and
the bugfix's `playtest → shipping` append it. A tweak's `in progress → playtest` and a bugfix's `idea → in progress`
have no base edge, so they are the type's own.

What an agent sees on a tweak:

```
$ issue-cli create --title "Bigger play cards, no book, no card bans" --system UI --type tweak
✓ Created ui/bigger-play-cards-no-book-no-card-bans (type: tweak, status: idea)
  Path: idea → in progress → playtest → shipping → done

$ issue-cli transition ui/bigger-play-cards-no-book-no-card-bans --to discussion
✗ cannot transition from "idea" to "discussion" — type "tweak" goes idea → in progress → playtest → shipping → done (must go to "in progress" next)
```
