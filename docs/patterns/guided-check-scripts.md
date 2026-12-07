---
title: "Guided check scripts"
order: 21
---

# Guided check scripts

Some manual checks can't be [playtest sessions](playtest/README.md): CLI
commands, API routes, tmux and dispatch behaviour, scripts, anything run from a
shell. Without a guided check script, the agent hands the owner a list of
commands to copy, paste and judge. With one, the agent commits
`scripts/checks/<name>.sh` on the issue branch and the owner runs **one
command**:

```
issue-cli check-script <slug>
```

(or presses **▶ Run checks** on the issue page, the Status page or the
issue-approve band). The script walks the owner through each check, one step
at a time. Each step:

- prints its id and the boxes it proves, **what** it checks, **why**, what to
  **look at** and what to **expect**
- runs its commands, showing each command, its output and its exit code
- checks what a machine can (✓/✗) and asks the owner about the rest (y/n)
- waits for Enter before the next step; `q` stops, and everything the script
  started is cleaned up, also on Ctrl-C

The script ends with one line per step and the boxes that passed. In the
owner's run from a terminal it offers to tick those boxes on the issue and to
comment the failures as `checks: …`. The agent reads those comments as test
results, the same way it reads `playtest:` comments.

It is the `guided-check-scripts` workflow feature: `issue-cli workflow
upgrade` proposes it to development-template projects, and `issue-cli init`'s
development template has it.

## Adopting it in a project

For a project lead. Five steps, about ten minutes:

1. **Use an issue-cli that has it** (v0.54.0 or later, or a build of main):
   `issue-cli check-script --lib | head -3` prints the library's header. If
   it says unknown command, update issue-cli first (`make install` in
   issue-viewer).
2. **See the proposal:** the project's Updates tab in the viewer, or
   `issue-cli --project <p> workflow upgrade`. Both list
   `guided-check-scripts` with what it adds, why, where, and a snippet.
3. **Copy the snippet into the project's `workflow.yaml`**, adapted to its
   status names. If the project has no `human-testing` or `shipping` status,
   put those lines in the status where the owner checks or the agent merges.
   The snippet has these parts:
   - a line in the `testing` prompt (agents write the script with `--new`,
     pass `--yes`, never tick the owner's boxes)
   - a line in the `human-testing` prompt (the owner runs
     `issue-cli check-script <slug>`)
   - a line in the `shipping` prompt (remove the script before the merge)
   - a Test Plan `### Manual` box on the transition that starts the work
   - a Shipping box
4. **Record it:** `issue-cli --project <p> workflow scan`, which writes
   `guided-check-scripts@v0.54.0` into the `features:` record, then
   `issue-cli --project <p> process workflow` to see the workflow still loads.
   Run records go to
   `.agent-logs/checks/`, so make sure `.agent-logs/` is in `.gitignore`.
5. **Tell the agents.** New transitions append the new boxes, and running
   agents pick up the prompt lines at their next status. Issues already past
   testing keep their old Test Plan.

That is all a project needs: the library ships with issue-cli, and nothing
else is copied in. Projects with heavier setups (a game, GPU slots, a
server) write their own helpers inside each script, as Kestrel's
`writable-debug-api.sh` does for its game. ▶ Run checks on the board works
for every project the viewer serves. The issue-approve band's Run checks
needs the mod set up for that project, which is a separate follow-up.

## Playtest session or script?

| The check is about | Use |
| --- | --- |
| what a page shows, how it reads, a click in the browser or the game | a playtest session |
| a command's output, an HTTP route, tmux windows, files written, a process started | a guided check script |
| `dispatch`, `lead spawn`, `department add` (the worker guard refuses them in a worker's script, even on a sandbox) | a playtest session's `cli:` check for what one says or refuses (the scenario drops the worker's identity and runs its own tmux server: `playtest/sessions/dispatch-held.yaml`); a Go test with a clean env for a real start (`TestNewcomerWalkthrough`) |

An issue can have both. Each Manual box belongs to one of them (a session
step id, a script step's `--box`), so the owner checks nothing twice. The
issue page asks for one thing at a time: the playtest, then the checks, then
the approval. The Status page lists the issue under Playtest and under Checks,
and the board card and the issue-approve band show both.

## Writing one

```
issue-cli check-script <slug> --new <name>   # starts scripts/checks/<name>.sh, one step per unticked Manual box
issue-cli check-script --lib                 # the helper library and its API
issue-cli check-script <slug> --yes          # machine run: pass it before handing over
issue-cli check-script <slug> --yes --cli <path>  # check another issue-cli ($ISSUE_CLI), e.g. a branch build
issue-cli check-script <slug> --repro --cli <old build>  # prove the script catches the bug; the gate never reads it
```

A bugfix's script should fail on the build without the fix. Show it with
`--repro --cli <that build>` (the installed issue-cli, or one built from
main): the run exits 0 when the script fails, and its record
(`<time>-repro.txt`) is not the human-testing gate's, so it doesn't matter
whether it comes before or after the branch build's passing `--yes` run.
A plain `--yes --cli <that build>` is kept out of the gate too: when the
named build is older than the checkout's code (the same comparison as the
stale-build refusal), check-script says so and writes its records as
repros, with a normal run's exit codes.

`--new` makes `scripts/checks/` when the branch has none. Main never has
the folder (scripts are dropped before the merge, see
[Where scripts live](#where-scripts-live)), so don't create it by hand or
commit a `.gitkeep`.

`$ISSUE_CLI` is the issue-cli a script checks (`sic` and `sandbox_project`
run it unless `$SANDBOX_ISSUE_CLI` says otherwise): `--cli <path>`, else the
branch build at `<worktree>/issue-cli` (`go build -o ./issue-cli ./cmd/issue-cli`,
what the briefing tells a worker to make when the installed build is behind
main), else the issue-cli running the scripts. Ticking always uses the latter.

A machine run refuses a branch build (the implicit one, or `--cli` on the same
file) that does not hold the checkout's code under `cmd/` and `internal/`: Go
sources (not a `_test.go`) and embedded files (not a clilog or other file a run
leaves), so a pass is never about old code. A build made from a clean commit is
compared with that commit's files; one made from uncommitted code by the files'
mtimes. It names the change and prints the build command. A commit of code the
build holds, or of tests and docs, is no change; a commit that deletes a file
after such a build is, so rebuild and run again. Any other command run by such a build still runs, and ends with a
one-line warning on stderr (docs/CLI/overview.md#flags---help-and-exit-codes). The owner's run from a terminal and a `--cli` path elsewhere are not
compared.

A script is short: a header, the library, then the steps.

```bash
#!/usr/bin/env bash
# issue: cli/issue-cli-dispatch-issue-cli-status      ← check-script finds the script by this line
# shellcheck source=/dev/null disable=SC2034,SC2154
source "${CHECKS_LIB:?run me with: issue-cli check-script <slug>}"
checks_intro "issue-cli status prints the viewer's stand-up. About 2 minutes."

step MV1 "status prints the stand-up" --box HT2 \
  --what "issue-cli status against a sandbox viewer" \
  --why "agents read the board through it instead of raw HTTP" \
  --look "the list of agents" --expect "the worker is listed with its issue"
run issue-cli status
expect '[ $code = 0 ]' "status answered"
ask "Does the stand-up list the worker?"

summary --all HT1
```

The library is built into issue-cli and is never copied into the project.
`check-script` hands it to the script as `$CHECKS_LIB`, together with
`CHECKS_SLUG`, `CHECKS_PROJECT`, `CHECKS_ROOT` (the checkout it runs in; the
library cds there), `CHECKS_DIR` (the folder the script and its files sit
in) and `CHECKS_ISSUE_CLI` (the binary that ticks).
`issue-cli check-script --lib` prints the library: its header is the full
API reference.

### Steps and boxes

- `step <id> <title> --box <ids>` names the checkboxes the step proves. A
  box passes only when **every** step naming it passed. Without `--box` the
  box is the step id; `checks_default_box TP2` sets one for every step that
  doesn't name its own.
- The same step id twice adds a second part to one step. It passes only if
  both parts did.
- `summary --all HT1` ticks HT1 only when every step passed, for an issue
  with one box for the whole check (several: `--all HT1,TP3`).
  `summary --then "Approve documentation when you're happy."` is the owner's
  closing line when nothing failed.
- A step must prove something: one that closes with no `expect`,
  `eventually`, `ask` or `skip` (only `run` or `show`) fails with "step
  proves nothing". Each part of a repeated step id counts on its own.
- `step` clears `$out` and `$code`: a step that reads them without its own
  `run` fails its check instead of reading the last step's output.
- Inside a step: `run <cmd…>` (sets `$out` and `$code`, and returns the
  code, so `run x; expect '[ $? = 0 ]'` reads it; `run` with no command,
  such as an empty `"$cmd"`, fails the step with "run needs a command"),
  `expect '<cond>'
  "<meaning>"`, `eventually '<cond>' "<meaning>" [seconds]` (retried every 0.2 s, for
  things that happen a moment later; seconds may be 0.5, and a non-number
  fails the step), `ask "<question>"`, `skip "<why>"`,
  `show <image>` (keeps a copy, opens it in an owner run: `xdg-open`, or
  `open` on macOS; a missing file fails the step), `keep <file> [name]` (copies it to
  `.agent-logs/checks/<name>/files/`, sets `$kept`). In `expect` and
  `eventually`, `$?` is the exit code of the command before them:
  `wait_for_url "$url" 60; expect '[ $? = 0 ]' "the viewer answers"`.
  The condition runs in a subshell: an `exit` in it is its verdict (a loop
  ending in `exit 1` / `exit 0` is fine), and a variable it sets doesn't
  reach later steps. It runs under `pipefail`: `expect 'false | cat'`
  fails, and so can `printf '%s' "$out" | grep -q x` on a long `$out`
  (grep stops reading); use `grep -q x <<< "$out"` or `grep x > /dev/null`.
  An empty condition fails the step ("expect needs a condition"), and so
  does one that would pass without checking: an unquoted `$out` or `$code`
  in a `[ ]` test (`[ -n $out ]` on an empty `$out` is `[ -n ]`, true;
  write `[ -n "$out" ]` or `[[ -n $out ]]`; `[ $code = 0 ]` stays fine, an
  empty `$code` fails it, and so does a quoted `$out` inside a quoted
  `$( )`: `[ "$(grep -c x <<< "$out")" = 1 ]`) and `! is_worker` (write
  `is_not_worker`).
  A check that fails with no step open (before the first `step`, after
  `step_end`) fails the run: `summary` lists it as "failed outside a step".
  `step_active` is true while the step runs (not skipped);
  `step_end` closes it early.

### Machine run and owner run

| | owner run | machine run |
| --- | --- | --- |
| when | stdin is a terminal | `--yes`, or stdin is not a terminal (agents, CI, `yes \| …`) |
| `ask` | asks y/n | marks the step "needs your eyes" |
| `--touches-real` steps | run after an explicit y | skipped |
| Enter between steps | yes | no |
| ticks and comments | offered at the end | never |
| run record | `.agent-logs/checks/<name>/<time>-owner.txt` | `…-machine.txt` |

`<time>` is the UTC second (`20261206T125630Z`). A second run in the same second gets `.01`, `.02` … after it (`20261206T125630Z.01-machine.txt`), so neither writes over the other and the later sorts last; `keep` names its copies under `files/` the same way.

Only the owner ticks the owner's Manual boxes. An agent passes the machine
run and hands over. The viewer offers ▶ Run checks until an owner run record
exists.

### Safety helpers

These come from the first scripts' mistakes:

- Sourcing the library unsets `ISSUE_CLI_LOG`: in a worker's shell every
  sandbox call (`sic`, a viewer, the script's own `$ISSUE_CLI`) would land in
  the worker's clilog and count against it in the Timeline and CLI error
  telemetry. The library's tick and comment on the real issue run with the
  caller's environment and keep it. `scripts/security-check.sh` starts its
  sandbox viewer without it the same way.
- `sandbox_dir [var]`: a temp folder outside any `.worktrees/`, removed on
  exit. Scratch projects inside `.worktrees/` make issue-cli take the caller
  for a worker and refuse dispatch and lead spawn. Its path is resolved
  (`pwd -P`): no `//` from a `TMPDIR` ending in a slash, and `/private/var`
  rather than `/var` on macOS, so it matches the paths issue-cli and a viewer
  print. The first `sandbox_dir` points `XDG_STATE_HOME` and
  `XDG_CONFIG_HOME` at its `state/` and `config/`: a viewer or issue-cli the
  script starts never reads or writes the shared `viewer.json` or
  `projects.yaml`. Later ones leave them where they are. Before the folder
  goes, every process whose `CODEX_HOME` or `CLAUDE_CONFIG_DIR` (or command
  line) is inside it is stopped (`issue-cli doctor leaks --under <dir>
  --stop`): a real CLI a step started there, and the daemon it detached.
- `sandbox_project <name> [template]`: a throwaway project (git repo,
  `issue-cli init`, its own projects.yaml). `XDG_STATE_HOME`,
  `XDG_CONFIG_HOME` and `ISSUE_VIEWER_CONFIG` point into it. Ticking the
  real issue at the end runs with the caller's own values. `sic …` runs issue-cli against it;
  `SANDBOX_ISSUE_CLI` picks the binary, e.g. a build of the branch (build it
  from `$CHECKS_ROOT`, where the library cds; `$ISSUE_CLI` is already the
  branch build when check-script found one). It sets `$SANDBOX` to the
  sandbox folder (the project folder's parent) unless an earlier
  `sandbox_dir` set it.
- `sandbox_project --add <name> [template]`: a second project in the same
  sandbox and projects.yaml, set up the same way, in
  `$SANDBOX_ADDED_DIR` / `$SANDBOX_ADDED_PROJECT`; `sic` stays on the first.
- `sandbox_issue "<title>" [create flags]`: an issue on the sandbox project
  (after `sandbox_project`), made with `sic create`. `$SANDBOX_ISSUE` is the
  slug create prints (`system/name` with `--system`: never rebuild it from
  the path) and `$SANDBOX_ISSUE_FILE` its file; a failed create stops the
  script (exit 2) with create's message. A check of `prove --list` that
  needs a criterion proven but still open links it with `sic prove
  "$SANDBOX_ISSUE" AC1 --value "…" --no-tick` (every link call without
  `--no-tick` ticks, and `uncheck` refuses a proven box); never write the
  issue's `.data.json` by hand.
- `sandbox_git_repo [var] [name]`: a plain git repo in the sandbox with
  `.worktrees/` in its `.gitignore` (so `git add -A` never sweeps a
  worktree in), one commit on `main`, and a local bare remote
  (`$SANDBOX_REMOTE`) as `origin` with `main` pushed and tracked. Its local
  config has an author, no signing or hooks, and no auto maintenance or gc.
- `private_tmux [--clean]` and `ptmux …`: a tmux server of the script's own
  (a short `TMUX_TMPDIR`, `$CHECKS_TMUX_DIR`, and a marker file). On exit
  `kill-server` runs on that server only. A tmux server and each new session
  take the environment of the client that starts them, and panes inherit it:
  with `--clean` the server and every `ptmux` call run in `clean_shell`'s
  environment, so an agent started in a pane finds the stand-in, not the real
  `claude`.
- `stand_in claude [body]`, `clean_shell <cmd…>` and `expect_stand_in_ran
  claude`: run commands with no profile or rc and a recording stand-in first
  on PATH, then check the stand-in ran. Never use `$SHELL -lic` in a check
  that starts agents: a login shell rereads the profile, and the real
  `claude` gets in front of the stand-in. `stand_in --agent claude` stays
  alive like an agent and appends what it is sent to `claude.input`
  (`expect_stand_in_got claude "<text>"`), so a re-sent prompt never lands in
  a shell.
- `background <var> [clean_shell] <cmd…>` (a sandbox viewer, a server: its
  pid in `$var`, killed on exit), `free_port [var]`, `wait_for_url [--any-status] <url> [seconds]` (true
  once the url answers below HTTP 400, any status with `--any-status`;
  seconds may be 0.5; default 60 s: a freshly built viewer can take over
  10 s to start on a loaded Mac).
- `sandbox_project` also takes `--workflow <file>` (a copy instead of `init`)
  and `--name <display name>`; its config is headless (`terminal: "none"`).
  The project's own settings can be appended to `$SANDBOX_CONFIG` indented
  four spaces (they land under the project); top-level keys such as
  `viewer_url` and `allowed_hosts` go above `projects:`, unindented.
  `sic` goes through `clean_shell` once a stand-in exists. `sandbox_git_identity` gives sandbox
  git commands an author and no global config (no signing, hooks or aliases).
- `step … --touches-real "<what it creates>"`: for anything in the owner's
  real environment, such as a window in their tmux session. It lists what it
  creates and runs only after an explicit y. Register its cleanup with
  `on_exit` before creating anything. `step` returns 1 when such a step is
  skipped, so wrap its commands: `if step …; then …; fi`.
- `on_exit <cmd…>`: cleanup that runs on exit, `q`, Ctrl-C or a kill, last
  registered first.

### Owner-only commands in a sandbox

`clean_shell` starts its command with `env -i`, which drops the profile,
the tmux session and the folder, so it carries the caller's identity
instead: `ISSUE_VIEWER_ISSUE_SLUG`, `ISSUE_VIEWER_LEAD_SCOPE`, `AGENT_NAME`,
`CLAUDECODE`, and for a worker known only by its tmux name or its folder
under `.worktrees/`, `ISSUE_VIEWER_WORKER` (the library asks `issue-cli lead
whoami` once, before anything leaves the worktree). The worker guards still
see a worker in every `sic` and `clean_shell` call. Never unset or empty
those variables, and never give a sandbox issue the worker's slug
(`TestCheckScriptsKeepTheWorkerIdentity` scans the scripts for both).

On the sandbox `sandbox_project` makes, owner-only commands pass for a
worker anyway: `department add/remove`, `job run`, `output review`, a
transition or claim of another issue, `yolo on`, owner-box ticks, `decide
--hard`, `approve`. `sandbox_project` writes `.issue-cli-sandbox` beside the
sandbox's projects.yaml, and the guard passes a command only while all of
this holds (cmd/issue-cli/sandbox_pass.go):

- the config came from `--config` or `$ISSUE_VIEWER_CONFIG`, and is not the
  owner's (the default projects.yaml or the one viewer.json names);
- the marker sits beside it and names its own folder;
- that folder is under `/tmp`, `/var/tmp` or `/var/folders` (not `$TMPDIR`,
  which a worker sets) and outside every `.worktrees/`;
- every project path (issues, docs, workflow, workdir, department files, a
  workdir's `.git` file target) and both `$XDG_STATE_HOME` and
  `$XDG_CONFIG_HOME` resolve inside it, symlinks followed.

The marker declares; containment is the check, since a worker can write any
file under the temp dir. A pass prints `sandbox: the worker guard passed
<verb> for worker (marked sandbox <folder>)` on stderr and marks the call's
clilog record `"sandbox": true`. When it doesn't pass on a sandbox-looking
config the refusal is followed by `not a marked sandbox: <the condition that
failed>`, and `issue-cli lead whoami` (`--json`: `"sandbox"`) says the same.
Keep the settings you add to `$SANDBOX_CONFIG` inside the sandbox folder.

What starts an agent stays refused for a worker even on a marked sandbox
(the owner's rule, for now): `dispatch`, `lead spawn`, `lead message`,
`queue next --start`, `health review --spawn`, `postmortem start`,
`experiment queue`, `bench run`, `bench nightly`. The refusal adds `sandbox:
<verb> stays refused in a sandbox (owner's rule, D-4); tell the owner if
this blocks a check`, and the clilog record gets `"sandbox_refused": true`.
Skip those steps in a worker's run (`if is_worker; then skip "the owner's
run covers this"; fi`); `is_worker` asks `issue-cli lead whoami`, the
guard's own test. It has three answers: 0 a worker, 1 not, 2 issue-cli
couldn't say. So `! is_worker` is wrong (true on a broken issue-cli): for
"not a worker" use `is_not_worker`, true only on a real no. Whether a new guarded command passes in a sandbox is the
owner's call, asked in that command's design
(`TestEveryWorkerGuardConsultsTheSandboxPass` names a guard with no rule).

The sandbox variables are exported for the rest of the script. Ticking the
real issue at the end runs with the environment the script started with.

### Shared stand-ins

Stand-ins that check scripts kept writing for themselves, now in the library:

- `stand_in_viewer`: a stand-in viewer, `python3 -m http.server` on a free
  port serving `$STAND_IN_VIEWER_DIR`, killed on exit. Put what issue-cli
  fetches under it (`p/<project>/release.json`); `$VIEWER_URL` is its address,
  and `viewer_url:` goes at the top of `$SANDBOX_CONFIG`.

  ```bash
  sandbox_project relcut
  stand_in_viewer
  mkdir -p "$STAND_IN_VIEWER_DIR/p/relcut"
  echo '{"milestone":{"version":"0.54"}}' > "$STAND_IN_VIEWER_DIR/p/relcut/release.json"
  ```

- `stand_in_claude_box <session> [--swallow-first-enter]`: a stand-in for
  Claude Code's input box in a `ptmux` session (after `private_tmux`):
  submitted lines above a `❯` line between two rules, `⏵⏵ auto mode on`
  under it. `--swallow-first-enter` takes the first Enter after a paste as
  part of the paste, as the real box sometimes does: the stand-in for paste
  and nudge bugs. `expect_box_submitted <session> "<text>"` checks a line was
  submitted, `expect_box_empty <session>` that nothing is left typed.
- `sandbox_yolo_on`: turns YOLO on in the sandbox by writing its own
  `.yolo/<project>.json`, kept for older scripts: on a marked sandbox `sic
  yolo on --until 4h --quote "…"` works for a worker too. Check it with
  `sic yolo status`.
- `seed_department <template> [--parent <group>]`: puts a department
  template on the sandbox as `department add` would, without running it (a
  worker is refused). It reads `sic department add <template> --dry-run`,
  writes the files the plan writes (workflow files with `issue-cli workflow
  init --out`, the rest from `$SEED_DEPARTMENT_TEMPLATES`, by default the
  engine's `cmd/issue-cli/templates/departments`), and adds the plan's
  `departments:` entry to `$SANDBOX_CONFIG`. Call it after the project's other
  settings: the entry goes at the end.

### Gotchas

- The script may not sit in the repository. After the merge `check-script`
  runs it from history, written into a temporary folder, so never compute
  paths from `BASH_SOURCE` or `$0`: the repository is `$CHECKS_ROOT`, and
  the files beside the script are in `$CHECKS_DIR` (see
  [Where scripts live](#where-scripts-live)).
- `run` runs its command in a subshell to capture the output. Call helpers
  that change the script's state (`sandbox_dir`, `sandbox_project`,
  `private_tmux`, `on_exit`, `cd`, `export`) directly, never through `run`.
- `step`, `expect`, `eventually`, `ask`, `skip`, `step_end` and `summary`
  must run in the script's own shell: in a pipeline's loop (`cmd | while
  read …`), `( … )` or `$( … )` their result would never reach `summary`, so
  they stop the subshell naming it and the run fails with exit 2. Loop over
  a command's lines with `while read -r x; do …; done < <(cmd)`.
- shellcheck can't see that `sandbox_dir build` assigns `build`, and sees
  `$out`/`$code` used only inside `expect` strings: declare sandbox variables
  first (`build=`) and put `# shellcheck source=/dev/null
  disable=SC2034,SC2154` above the source line (`--new` writes it).
- `TestLibPassesShellcheck` skips where shellcheck isn't installed, as on a
  stock Mac (`make test` says so): after changing `lib.sh` or one of its
  parts in `internal/checks/lib/` (a new helper goes in the part of its
  concern; issue-cli inlines the parts into the one library it ships),
  `make linux-check` runs it.
- A viewer writes `viewer.json` under `XDG_STATE_HOME`: start sandbox viewers
  after `sandbox_dir` or `sandbox_project`, which move it into the sandbox
  (the project's own when there is one). Without them a
  viewer with a temp-folder config leaves the shared `viewer.json` alone,
  so issue-cli outside the script can't find it. Never pass
  `-record-viewer` from a script.
- A step a script can't take, the briefing's rule: The worker guard refuses issue-cli dispatch, department add and lead spawn from your shell and scripts, even on a sandbox: cover them in a playtest cli: check (dispatch-held.yaml) or a clean-env Go test with private tmux (TestNewcomerWalkthrough in newcomer_test.go); never strip the guard's environment.
- A viewer outside a script, the briefing's rule: A sandbox viewer you start by hand gets its own state dir (XDG_STATE_HOME=<sandbox>/state issue-viewer -config <sandbox>/projects.yaml), never the owner's viewer.json; never pass -record-viewer.
- Read anything you need from the owner's real environment (their tmux
  session, `$TMUX`) before `private_tmux`, and only in an owner run.
- `sandbox_dir` is removed on exit, with any screenshot in it: `show` or
  `keep` the file so it stays next to the run record.
- Don't `set -e`: a failing check is recorded against its step, not a reason
  to stop the script.

## Where scripts live

Scripts stay **on the issue branch**. They are committed there for the owner
to run from the worktree, and a last commit removes them before the merge, so
main never collects them. The Shipping section has a box for it.

The owner's run may still be due after the merge. When the issue's checkout
has no script for it, `check-script <slug>` looks in git history: the newest
commit reachable from main (and from `work/<slug>`, while that branch exists)
that removed a `scripts/checks/*.sh` whose `# issue:` line names the slug. It
runs that copy from the project folder and says where it came from. The
files the script keeps beside it (`scripts/checks/<name>-*`, `<name>.*` and
a `<name>/` folder, a probe or a fixture) come back from the same commit,
written next to it in a temporary folder that `$CHECKS_DIR` names:

```
scripts/checks/nudge-delivery.sh from history (removed in ea7e704 before the merge): running it from /home/me/issue-viewer
```

`--list` marks it `from history: removed in <sha> before the merge`, and
`--list --json` adds `"from": "<commit>"`. A script on disk always wins. The library
is versioned with issue-cli, so a branch's script runs with the library of
the issue-cli that runs it.

The issue's checkout is its worktree (`worktree:` in workflow.yaml); when the
workflow declares none, it is the git worktree checked out on the branch its
`branch:` field names or on `work/<slug>`, whatever its folder is called.
Without one, a project whose workers branch as they like
(`<system>/<short>` in `.worktrees/<short>`) is covered by the scripts
themselves: while the main checkout holds no script for the slug, the one
linked worktree whose `scripts/checks/*.sh` names it is the checkout. Two or
more such worktrees: check-script runs from the one you are in, else names
them all and stops. Before a script exists (`--new`), and while the main
checkout holds none, the one worktree whose branch ends in the slug or whose
`HANDOFF.md` names it is the checkout
([Finding the issue's branch](../Workflow/proof.md#finding-the-issues-branch)).
With none of these (a slug with a space, such as `level design/…`, can't
have a `work/` branch) it is the worktree of the project check-script runs
from, and only from the main checkout the project folder. There, "no check
scripts" also says what the lookup tried and the fix: rename the branch to
`work/<slug>`, or `issue-cli set-meta <slug> --key branch --value <name>`.
`--new` writes there, and `--list`, `--yes`, the owner's run and ▶ Run checks
look there, except once the branch is merged: a worktree whose HEAD is
already on main and that holds no uncommitted change is older than main, so
they run from the project folder and say so.

The library needs bash 4 or newer. issue-cli runs the scripts with bash from
PATH when it is new enough, else `/opt/homebrew/bin/bash`,
`/usr/local/bin/bash` or `/opt/local/bin/bash`, and puts that bash first on
the script's PATH. Stock macOS has only bash 3.2: `brew install bash`.

When the workflow uses check scripts, `transition --to human-testing` waits
for a passing machine run: each script's newest record under
`.agent-logs/checks/<name>/*-machine.txt` must have at least one step, no
failed step (needs your eyes and skipped are fine) and `result: pass`.
`summary` with no steps fails; a script that opened a step and ends before
`summary` (no summary, or an `exit` before it) fails with a failing record;
and `check-script --yes` writes a failing record itself when a script wrote
none after it started or exited non-zero over a passing one, so an older pass
is never the gate's. A script's own `trap … EXIT` runs from the library's
handler, in a subshell, and can't hide a failure or skip `on_exit`. `--dry-run` lists it with the fix,
`issue-cli check-script <slug> --yes`.

Fine for the gate, but not checked: the boxes of a step the newest machine run
left to the owner (needs your eyes, or skipped) are the owner's. No `Proves:`
trailer ticks such a box, and under YOLO the transition lists each one still
unticked in the after-the-fact queue as "TP3: owner check, not done"
([YOLO Mode](../Workflow/yolo.md#owner-checks)). A passing machine run says
so: each script's summary ends "Left to the owner: TP3." (instead of the old
"Nothing ticked."), and `check-script --yes` then lists every box on the issue
still the owner's, HT1 among them.

So an `ask` belongs in a step whose boxes are the owner's anyway: an `ask`
added to a step whose `--box` names a box the machine checks prove (an
automated Test Plan box, a criterion) hands that box to the owner too, and
`check` refuses it to a worker. Both `check-script --yes`'s list and the
refusal name the step and the way back: drop the `ask`, or move it to a step
of its own on an owner box (`step S2 "looks" --box HT1`), then re-run
`check-script <slug> --yes`; the newest machine run decides, so the box is
the worker's again. A skipped step says the same for its `skip` (or
`--touches-real`).

## How it is wired

- `issue-cli check-script <slug> --list` lists the issue's scripts (exit 1
  when there are none). `show`, `start` and `transition` print a **Guided
  checks** block at testing and human-testing when the workflow uses the
  feature.
- The viewer: when an issue at human-testing has a script with no owner run,
  the Needs-you band shows **▶ Run checks** and the command, the Status page
  lists it under Checks, and its card carries a "run checks" marker.
  ▶ Run checks starts the owner's run in a tmux window named
  `check-script-<slug>` in the issue's worktree: a window in the project's
  shared session, or its own session, opened like an agent (`terminal:`). A
  second press brings back the running window.
- The issue-approve mod probes `check-script <slug> --list` at start and
  after each turn, and its ▶ Run checks asks the viewer to do the same.

## Example

Kestrel's `scripts/checks/writable-debug-api.sh` (the first one) drives a
game on an invisible screen: it starts the game, sends debug-API actions,
saves screenshots for the owner to judge, and stops the game and its GPU
slot on exit. issue-viewer's first three (issue-cli prove, dispatch and
status, the lead tab) are kept as library examples under
`internal/checks/testdata/ported/`.
`make ported-checks [LIB=<path>] [ONLY=<name>]` runs them as machine runs
(`scripts/ported-checks.sh`): this checkout's issue-cli, the library from
`LIB=` (default `internal/checks/lib.sh`), nothing ticked. Run it after a
library change; a step that only the owner's run can do is skipped under
`is_worker`.
