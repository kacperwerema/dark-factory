---
title: "Board Configuration"
order: 5
---

## Overview

The `board` section in `workflow.yaml` sets which fields a crate on the hall shows (`card_fields`). `columns` is still accepted, but nothing reads it.

## Columns

`board.columns` was the column list of the classic board and the workboard. Both pages are gone (ui/remove-the-classic-board-and-workboard-classic1), and **the hall does not read it**: its line is every status in `statuses:`, in that order, whether or not the key is set. A workflow file that still sets it loads as before, so you can leave it or delete it. To change the order of the stations, change the order of `statuses:`.

A department with its own workflow file ([Department workflows](workflow.md#department-workflows)) has a hall of its own, with its own file's statuses.

## Card Fields

`board.card_fields` sets which issue fields appear on each crate of the hall. The order in the list determines the display order:

```yaml
board:
  card_fields:
    - system
    - labels
    - priority
    - assignee
```

Supported field names:

| Field      | Renders as                          |
|:-----------|:------------------------------------|
| `system`   | System tag text                     |
| `labels`   | Individual label badges             |
| `priority` | Priority text                       |
| `assignee` | Assignee name                       |
| `version`  | Version string                      |
| `number`   | Issue number prefixed with `#`      |

Any other name falls through to custom frontmatter fields. If an issue has a matching frontmatter key (e.g. `waiting: infra-team`), its value renders as a pill; list values render as individual badges. Empty values are skipped. This lets custom workflows surface blocker fields like `waiting`, `team`, `pr_author`, or `due` directly on the hall without code changes.

If omitted, defaults to `system` and `labels`.

## Full Example

```yaml
board:
  card_fields:
    - system
    - labels
    - priority
    - assignee
```
