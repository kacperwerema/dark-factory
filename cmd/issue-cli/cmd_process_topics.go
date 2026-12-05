package main

const processOverviewText = `== Dark Factory ==

You are working with a markdown-based issue tracker.
Issues are .md files in issues/<System>/ directories.

== Workflow ==
Every issue follows this lifecycle:
  idea → in design → backlog → in progress → testing → human-testing → documentation → shipping → done

== What each status means ==
  idea           Raw concept, just a title and rough description
  in design      Fleshing out requirements, approach, edge cases
  backlog        Designed and ready to implement
  in progress    Actively being worked on
  testing        Implementation done, verifying correctness
  human-testing  Manual verification by humans
  documentation  Updating docs to reflect the change
  shipping       Committing and pushing the changes
  done           Shipped, tested, documented

== Rules ==
  - Always use 'start' to begin work once the issue is approved for in progress in the viewer
  - Do NOT use 'claim' to begin work — it only sets assignee without starting
  - Never skip statuses — follow the order strictly
  - Always update docs before marking done
  - Reference other issues with #<slug> in the body
  - Use checkboxes [x] to track subtasks and acceptance criteria

== IMPORTANT: Command output ==
  - NEVER suppress stderr (no 2>/dev/null) — errors contain critical workflow guidance
  - NEVER use || true to ignore failures — non-zero exit codes mean something went wrong
  - ALWAYS read and act on the full output of every command — it contains next steps
  - If a command fails, fix the issue it describes, do not retry blindly

== Build/test failures from unrelated WIP files ==
  - If 'make test' or the build fails due to pre-existing untracked/WIP files unrelated to
    your issue, document the failure in a comment (issue-cli comment <slug> --text "..."),
    note that the cause is unrelated to your changes, and stop — do NOT modify, stash, or
    delete those files

== When you pick up an issue ==
  1. If the issue is in backlog, confirm it is approved for in-progress in the viewer
  2. issue-cli start <slug>          — starts the approved issue, claims it, and shows next steps
  3. If 'start' says approval is missing, stop and ask the human to approve it in the viewer
  4. Do the work, check off items
  5. Add ## Test Plan section with ### Automated and ### Manual
  6. issue-cli transition <slug> --to "testing"
  7. Log test results: issue-cli comment <slug> --text "tests: ..."
  8. issue-cli transition <slug> --to "documentation"
  9. Update docs: issue-cli comment <slug> --text "docs: ..."
  10. issue-cli transition <slug> --to "shipping"
  11. Commit and push the changes; check off the Shipping section
  12. issue-cli done <slug>

== Quick start ==
  issue-cli next --version 0.1    — find work for version 0.1
  issue-cli start <slug>          — pick up an issue at any status (claims + advances handoff states)
  issue-cli done <slug>           — finish when complete

Run 'issue-cli process <topic>' for details:
  workflow, format, transitions, schema, changes, testing, docs, systems, references
`

const processFormatText = `== Issue File Format ==

---
title: "Fix heat calculation overflow"
status: "idea"
system: "Combat"
version: "0.1"
assignee: "my-bot"
priority: "high"
labels:
  - bug
  - combat
---

Description in markdown. Supports checkboxes and #<slug> references.

== Required ==
  title — issue title (used to generate the URL slug)

== Optional ==
  status, system, version, assignee, priority, labels, created

== Decisions ==
  Numbered lines under ## Decisions (written by 'issue-cli decide'; listed
  on the viewer's Decisions tab). Ask questions in chat; record the outcome:
  - **D-3** · 2026-10-06 · chat: Only the main keep heals (replaces sim/x#D-1)
  Cite one from another issue as <slug>#D-n. A replaced decision that open
  issues still cite is "stale". See: issue-cli help decide
`

const processTestingText = `== Test Plan Convention ==

Before transitioning from testing → documentation, the issue body
must contain a ## Test Plan section with two subsections:

## Test Plan

### Automated
List tests you wrote. Include file paths and what they verify.
- [x] Unit: path/to/test.cs — what it tests
- [x] Integration: path/to/test.go — what it tests
- [ ] E2E: not applicable

### Manual
Steps for a human to perform. You design these but cannot check them off.
- [ ] Load a mech with 5+ heat sinks, fire all weapons
- [ ] Verify heat bar stays in range

Rules:
  - ### Automated must have at least one entry
  - ### Manual must have at least one entry
  - You check off ### Automated as you write tests
  - Only humans check off ### Manual items
  - A test results comment is required:
    issue-cli comment <slug> --text "tests: 3 unit tests added, all passing"
  - When the project has a playtest system, write the ### Manual steps as a
    playtest session (step id = checkbox id) so a machine runs what it can
    and the owner sees only the judgement steps: issue-cli process playtest

To add a Test Plan section to an issue:
  issue-cli append <slug> --body "## Test Plan

### Automated
- description of test

### Manual
- step for human to verify"
`

const processDocsText = `== Documentation Convention ==

Before marking an issue as done, you must log what docs were updated:

  issue-cli comment <slug> --text "docs: updated combat/heat.md"
  issue-cli comment <slug> --text "docs: not needed, internal refactor"

The "docs:" prefix is required. This is an honor system — the CLI
validates that the comment exists but trusts its content.
`

const processReferencesText = `== Issue References ==

Use #<slug> in the issue body to link to other issues:
  See #combat/fix-heat-overflow for related work.
  This depends on #321 (looked up by filename).

References are resolved by:
  1. Full slug match (e.g. #combat/fix-heat-overflow)
  2. Title slug match (e.g. #fix-heat-overflow)
  3. Filename match (e.g. #321 if the file is 321.md)
`
