---
title: "GitHub Integration"
order: 7
---

## Issue Reference

Issues can link back to a GitHub issue via `number` and `repo` frontmatter fields:

```yaml
number: 42
repo: "owner/repo"
```

When both are set, the station's Fields card shows a clickable link to `https://github.com/owner/repo/issues/42`.

## Auto-Close on Done

When an issue is marked `done` in the web UI and has both `number` and `repo` set, the server automatically closes the corresponding GitHub issue and posts a comment with the implementation details from the issue body.

It runs `gh issue close` with gh's own login, so sign gh in once (`gh auth login`). To use another token, such as a GitHub App's, set `github_token_command:` at the top of `projects.yaml` (beside `viewer_url:`) to a shell command that prints it; the viewer runs it before each close and hands the output to gh as `GH_TOKEN`. There is no default. A close that fails is logged on the viewer's stderr with the step that failed (the token command or `gh issue close`) and what to do; it is not retried.

```yaml
github_token_command: "gh-app-token"   # optional; unset, gh uses its own login
projects:
  - ...
```

## Syncing from GitHub Projects

The sync script downloads all items from a GitHub Project and writes them as markdown files:

```bash
scripts/sync-issues.sh <owner> <project-number> [output-dir]
```

Example:

```bash
scripts/sync-issues.sh my-username 4 ./issues
```

This pulls all items, organizes them by system field into subdirectories, and writes markdown files with YAML frontmatter. The output directory is cleaned before writing.

## Project Settings

GitHub features are off until a project turns them on in `projects.yaml`:

```yaml
- name: "My Project"
  repo: "owner/repo"
  supports_github: true      # shows the GitHub tab and auto-closes issues marked done
  import_status: "in design" # optional
```

Issues imported from the GitHub tab land in the workflow's **first status** (e.g. `idea`), so they go through the full process from the start. Set `import_status` to land them somewhere else.
