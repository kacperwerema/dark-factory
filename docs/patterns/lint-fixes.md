---
title: Lint fixes on another issue
---

# Lint fixes on another issue

`issue-cli health lint` reports findings on the whole board, so a worker meets findings on issues that are not its own. A worker runs its own issue only (`start`, `claim` and `transition` on another slug are refused), and the same line decides which findings it may fix.

## The worker's

A worker fixes a finding on another issue only when **both** hold:

- Its own change caused the finding (its commit moved a SHA, its edit broke a link or a catalog entry).
- The fix is mechanical: a command prints exactly what it will change, such as `issue-cli health lint --check shas --fix`, which swaps a stale SHA in a done issue's `## Implementation` for the landed commit.

It says so in a `progress:` comment on its own issue, naming the other issue and the command.

## The lead's

Everything else is the lead's, and the worker files or names an issue instead of fixing it:

- A finding on another issue's report or output: an unsourced price (`reports`), an `## UNVERIFIED` list, a revision, a review.
- Follow-ups no issue or queue item quotes: filing them is the lead's.
- An issue's status, type, boxes, comments, decisions or rules (`rules`, `decisions`).
- A finding that was already on main before the worker's change: [a red on main gets an issue](lead-session.md#worker-rules), not a fix inside an unrelated branch.
- A fix that needs a judgement (which of several commits landed, whether a price is real).

A lint-cleanup issue that only works on the shelf and the board is the lead's to file and own, and it is the owner of those fixes.

See also [the lint family](../workbench-files.md) and [Worker rules](lead-session.md#worker-rules).
