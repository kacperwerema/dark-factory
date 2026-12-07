---
title: "Validation and Test Rules"
order: 89
---

What `make validate` runs, and the rules a test in this repo follows: on macOS and Linux, on a loaded machine, with tmux, stand-in agent CLIs and git kept to the test. CLAUDE.md keeps the short form and links here.

## make validate

`make validate` runs its cheap steps one by one beside the full suite (each logs to a file, printed whole with a `[<step>]` lead when it ends; a red one says so at once): `make merge-check` (no MERGE_HEAD in the checkout's own git dir, no tracked line starting with a conflict marker, each named file:line; fixtures that need one go on `MERGE_CHECK_ALLOW`), `gofmt -l` (fmt-check), `go vet ./...` (vet), `make catalog-check`, `make link-check` (every relative markdown link points at a file, spelled in the exact case of its name on disk), `make leak-check` (the tracked tree's leak scan), `make codemap-check` (every package mapped in `workbench.contexts`, no new upward import; names the unmapped package and the fix), `make guard-check` (the repo-wide guard tests listed in `scripts/guard-tests.txt`, each failure with its rule from [Guard tests](#guard-tests): docs tables, doc numbers, every-X-is-listed checks; a new `TestEvery*`, `Test*ListedInDocs` or `TestDocNumbers*`, or any test that walks the repo, goes on that list; the suite skips them then, `GUARD_SKIP`, and cover-cli adds their coverage, `TestValidateRunsTheGuardTestsOnce`), `make playtest-check`, and beside them the full test
suite (test; tools/test-shards runs the slowest packages' tests in several go test processes each, `TEST_SHARD_PKGS`: cmd/issue-cli in `TEST_SHARDS` (default 4), internal/viewer and internal/bench 3, internal/agentrun 2; split by the newest local CI run's times and kept while a package's tests stay the same, beside the rest) and a coverage gate on `cmd/issue-cli` (cover-cli; floor: `CLI_COVERAGE_FLOOR`,
default 70). Packages come from go test's cache when nothing they read changed: `scripts/test-cache.txt` lists every test package `cached` or `fresh` (-count=1, with why: it asks git about the checkout, reads this machine), plus `fresh-test` tests that run on their own beside the cached run; a live-board test (`liveboard.Dir`) skips in the cached run and fails there unless it has a fresh-test line (`TestEveryTestPackageIsInTheCacheList`). `TEST_CACHE=0` runs everything fresh, as local CI's slow tier does. A test writes nothing into the checkout: a folder a test walks is hashed with each entry's size and mtime, so one stray file reruns every walker. The suite writes cmd/issue-cli's profile (`-coverpkg`, `CLI_COVER_PROFILE`, in TMPDIR, merged across the shards) and cover-cli reads it instead of running those tests again; `make cover-cli` alone runs them itself (`TestValidateCoverageFloorReadsTheTestRun`). Use it before proposing a change that touches
`cmd/issue-cli/`. Every step runs even after a red one; a red step prints `validate: red so far: <step>, <step>` at once, so a worker watching the log can stop there. A red test step on a work branch is followed by `validate: main has <sha> <subject> touching <path>: merge main and re-run` for each commit main has since the merge base that touches a failing test's file or package (tools/main-fix-hint, `MAIN_FIX_HINT`): merge main first, it may have fixed the test already; the briefing's Local CI line says how many commits main is ahead of the branch's base. Its last line on stdout is `validate: PASS` or `validate: FAIL (<step>, <step>)`, naming each red step;
each step prints `validate: <step> <seconds>s` when it ends and
`validate: total <seconds>s` comes just before the verdict (local CI keeps
them as the run's `steps` in `.ci/runs/<sha>.json`, and `issue-cli ci status`
names the slowest):
read that line, not a wrapper's exit code (a backgrounded `make validate > log; echo $?`
reports the echo's 0). To wait for it (a Monitor, an until-loop), match `^validate: (PASS|FAIL)`, never any `validate:` line: the first line is `validate: log` or `validate: full log`. `issue-cli ship` doesn't echo its check's `validate: PASS`; its own verdict is its last line, the only one matching `^ship: (NOT )?LANDED`. `VALIDATE_STEPS=` runs a subset. In a linked worktree it also writes its whole output, stderr too, to `VALIDATE_LOG` as it runs, by default the worktree's own git dir (`git rev-parse --git-path validate.log`), and its first line names the file, `validate: log <path>`: one file per worktree, never a shared /tmp name another session's run can overwrite, and outside the work tree, where a growing file would make go test's cache miss for every test that walks the checkout. `VALIDATE_LOG=<file>` names another, `VALIDATE_LOG=` turns it off, the main checkout has none, and a run already redirected into that file (`make validate > "$(git rev-parse --git-path validate.log)" 2>&1`, the briefing's shell note) is not written twice (`TestValidateWritesItsLogIntoTheWorktreesGitDir`). One run at a time per log: validate takes `<log>.lock`, a directory holding its pid and start time, beside `VALIDATE_LOG` and beside `VALIDATE_FULL_LOG` when it is a fixed file, and removes it when it ends; a second run while that pid lives prints `validate: refused: another make validate (pid <n>, since <time>) is writing <log>: …` and `validate: FAIL (another validate is writing <log>)` and exits 2 without touching either log, and a lock whose pid is gone is taken over. A shell redirect into the log truncates it before make starts, which no rule can stop: wait for the first run (`kill -0 <pid>`) or give each run its own `VALIDATE_LOG=` and `VALIDATE_FULL_LOG=` (`TestValidateRefusesWhileAnotherRunWritesItsLog`). `make validate-stop` (same `VALIDATE_LOG=` and `VALIDATE_FULL_LOG=`) stops the run in the lock and every process under it (TERM, then KILL after `VALIDATE_STOP_WAIT` seconds, 10), removes both locks and ends each log with `validate: FAIL (stopped by make validate-stop)`; a lock whose run is gone is only removed, and with no run it says so and exits 0 (`TestValidateStopCancelsARunAndReleasesItsLog`). A PASS of the whole step list, with no other make variable set by hand, a clean tree (untracked files too) at start and end, and HEAD unmoved, adds `<sha> <UTC time> <seconds>s` to `ship/validated` in the same git dir, and `issue-cli ship` doesn't run the check again on that commit (`TestValidateRecordsItsPassPerCommit`): commit everything, docs and changelog too, before the run you mean to ship on.

Outside CI, `make validate` prints the short form (`VALIDATE_OUTPUT=short`): stdout keeps `validate: full log <path>`, the `red so far` and `main has` lines, the total and the verdict, so a PASS is three lines; on FAIL, before the total, each red step's first 20 lines that aren't noise (starting at the first `--- FAIL`, `FAIL` or `panic:` line when there is one; go test's `ok` and no-test lines, passing tests, the go and make command lines, make's overriding and ignoring-old warnings in GNU make 4.x's `recipe` and make 3.81's `commands` wording, blank lines) follow `validate: <step> red, its first lines (all of it: <path>):`, each indented two spaces. The whole output, every step's and stderr, goes to that full log, `VALIDATE_FULL_LOG`: in a linked worktree `git rev-parse --git-path validate-full.log` beside `validate.log`, which now holds the short form; elsewhere a new file under TMPDIR that is kept. Read the failing step's tail there (`grep -n -- '--- FAIL' <path>`, `tail -n 60 <path>`), never the whole file. With `CI` set (local CI's runner, GitHub Actions) and under `issue-cli ship`, which sets `VALIDATE_OUTPUT=full`, stdout is the whole output as before: local CI's step lines and failing tests and ship's failing packages and main-fix hints are read from it (`TestValidateShortOutputKeepsTheVerdictAndTheRedLines`, `TestShipsCheckGetsMakeValidatesWholeOutput`). A Makefile test that appends stub targets to a copy of the Makefile builds it with `stubMakefile` (internal/viewer/makefile_validate_test.go), which takes out the real rule of each target it stubs: a target defined twice makes every make run print an overriding warning into the step logs.

### Test tiers

`make validate` is the fast tier. Local CI's slow tier (`issue-cli ci run --tier slow`, and the nightly after 03:00) runs `make test TEST_CACHE=0 SLOW_TESTS=1`, `make fuzz-smoke`, `make ux-test ALL=1` and `make race` ([race tier](#race-tier)); `issue-cli ci status` prints how long each took in the tier's newest run (`tier slow at <sha> took: …`). `SLOW_TESTS=1` sets `DF_SLOW_TESTS=1` for the suite; a test that calls `slowtier.Only(t, why)` skips without it and says how to run it (`DF_SLOW_TESTS=1 go test -run <name> ./<pkg>`). A test goes there only when a cheaper fast-tier test beside it already proves the path works, and it costs a whole run.

The slow-tier-only tests, each with the fast-tier tests beside it that prove the same path:

- `TestBenchSmokeFailsWhenTheHarnessBreaks` (cmd/issue-cli): a second whole smoke run of the fixture (8 s idle, ~40 s in a loaded validate) for the broken-scorer and `--keep` paths. In validate: `TestBenchSmokePassesOnTheFixture` (one whole smoke run) and internal/bench's `TestSmoke*`.
- `TestBenchCandidatesCheckReplaysWithoutModelOrBenchmarkWrites` (cmd/issue-cli): `bench candidates --replay` end to end, worktrees and go test on a fixture repo (2.7 s idle, ~23 s loaded). In validate: internal/bench's `TestReplay*` and `TestBenchCandidatesNeedReplayForSlugs` (the usage error and footer hint).

A path-gated test runs in `make validate` only when the change since main (its merge-base, committed or not, untracked files too; `scripts/touches.sh`) touches the paths it drives, and always in the slow tier; a plain `go test` runs it too. cmd/playtest's Chrome tests (every test that starts with `needChrome`, ~50 s of the package's ~60 s) are gated on the Makefile's `PLAYTEST_E2E_PATHS`: `cmd/playtest/`, `playtest/`, `internal/viewer/templates/` and `internal/viewer/static/`. `make test` sets `DF_PLAYTEST_E2E=1` or `0` from it (`1` under `SLOW_TESTS=1`), and a gated-out test skips with the paths in its message (`DF_PLAYTEST_E2E=1 go test -run <name> ./cmd/playtest` runs it). On main the change is empty, so local CI's default tier leaves them to the slow tier and the nightly. `TestChromeGatePathsMatchTheMakefile` keeps the path list and the Makefile in step, and `TestTouchesSaysWhetherTheChangeSinceMainHitsAPath` checks the script.

### Fuzz targets

The parsers that read and write the owner's files have Go fuzz targets in internal/tracker/fuzz_test.go: `FuzzParseIssue` (title, assignee, a label and a set-meta field written through the frontmatter writers read back exactly, the body untouched, a second write the same bytes; a refused write leaves a file that parses), `FuzzParseDecisionLines` (a decision rendered as `decide` writes it reads back as written, and any body's D-n lines parse again to the same decision), `FuzzParseChecklist` (ticking a box changes its line only, every box keeps its id and section, CRLF keeps its `\r`) and `FuzzLoadWorkflow` (any bytes load without a panic, and a loaded config lints the same after Clone and from the cache). Their seeds are committed under internal/tracker/testdata/fuzz/<name>/ (the `$`, newline and CRLF cases), so a plain `go test` and `make validate` run every seed. `make fuzz-smoke [FUZZTIME=10s] [FUZZ_PARALLEL=2]` fuzzes each target past its seeds; local CI's slow tier runs it. A failing input lands in the package's testdata/fuzz/<name>/: commit it with the fix, or file the bug and keep the input out. A new `func Fuzz…` goes on the Makefile's `FUZZ_TARGETS` with seeds of its own (`TestEveryFuzzTargetIsInFuzzSmoke`). `decisionRoundTrips` skips the decision texts the line format reads differently today, each named with its bugfix issue.

### Race tier

`make race` runs `go test -race -count=1` over the packages that start goroutines of their own: internal/viewer, internal/tracker, internal/ci, internal/agentrun and internal/memguard whole (`RACE_PKGS`, with cmd/playtest's Chrome tests gated out), and of cmd/playtest only its worker pool's tests (`RACE_PLAYTEST_RUN`). It is the slow tier's last command, never in `make validate`: the race detector makes a test binary several times slower and bigger. A race it finds fails the test it ran in (`--- FAIL: <test>` with a `WARNING: DATA RACE` report above it), so the tier goes red the way any failing test makes it; each real race gets its own bugfix issue. A timing check (`timing.Check`) whose result is slow skips there instead of failing, through `SkipSaturated` (`race detector: …`, reason `os:race`): the detector slows some paths far more than their baseline, and the tier is after races, not time; self-checks, which read `Slow` without `SkipSaturated`, still prove their check bites. `TestRaceTargetFailsOnARace` (internal/checks) plants a race in a scratch copy of the Makefile and wants the target red, and the same test with a lock green. Run one package by hand with `make race RACE_PKGS=./internal/ci RACE_PLAYTEST_RUN=`.

### Guard tests

`make guard-check` runs the guard tests alone, in about 10 seconds: run it after your first commit that touches `cmd/` or `internal/` (the commit-msg hook says so), not first at `make validate`. On every branch commit the hook also names the two limits a test file meets as it is created or grows, each with its guard test and fix: a staged `.go` file over 900 lines or over the 1000-line cap (`TestNoGoFileOverAThousandLines`), a staged test's `os.WriteFile` or `os.Chmod` with an execute bit outside `standin.Write` (`TestAdoptedTestsWriteStandInsThroughTheHelper`), and a production function under `cmd/` or `internal/` that gains a bare `exec.Command` without an `execNoDeadline` line (`TestEveryExecCommandHasADeadlineOrIsListed`). It also names a file a guard wants changed with a staged one: a department template file whose pin in `internal/depttemplate/testdata/current.sha256` still holds its old hash (`TestBundledFilesChangeOnlyWithTheirEarlierHash`), a `docs/patterns/playtest` guide whose generated copy differs (`TestPlaytestGuidesInSync`), and a workflow template whose stamp no catalog entry has, or an entry past it (`TestWorkflowFeatureCatalogMatchesBundledTemplates`). Before the edit, `issue-cli affected --files <files>` lists the guards a template, playtest guide, `internal/briefing` file or doc page meets, with one `go test` line per package. Each guard test that fails gets a `guard-check: <test>` line under the go test output with its rule from the table below, the table's file:line and the page that says more. Every test in `scripts/guard-tests.txt` has one row here (`TestGuardTestsTableNamesEveryGuardTest`); a row's cells hold no `|`. The list's order doesn't matter, so it merges with `merge=union` (`.gitattributes`, `TestGuardListMergesByUnion`): two branches that add neighbouring lines don't conflict there. This table does not: keep both rows by hand.

| Test | Rule | More |
|---|---|---|
| `TestEveryTestPackageIsInTheCacheList` | Every test package has one line in scripts/test-cache.txt: `cached ./<pkg>`, or `fresh ./<pkg> <why>` when a test reads what go test's cache can't see (git about this checkout, this machine, the live board); a live-board test also gets a `fresh-test` line. | [make validate](#make-validate) |
| `TestEveryCommandJoinsEveryRegistry` | A new command or subcommand joins commandAccess, readSamples (a command with a read mode; the sample call must write a clilog record), guardVerbs for a guarded verb and the Commands table: walk "Adding a command". | [Adding a command](CLI/overview.md#adding-a-command) |
| `TestCommandWideTestsListsEveryTestOverAllCommands` | A test that loops over every registered command is listed in commandWideTests (command_checklist_test.go), so the checklist test's `-run` line names it. | [Adding a command](CLI/overview.md#adding-a-command) |
| `TestCommandsTableNamesOnlyCommands` | Each row of the Commands table names a registered command or alias. | [Adding a command](CLI/overview.md#adding-a-command) |
| `TestEveryCommandHelpNeedsNoProject` | `<cmd> --help` runs without a config: help loads no project, and a command that runs with no project at all (one that reads only files) is named in bypassProjErr (main.go). | [Adding a command](CLI/overview.md#adding-a-command) |
| `TestEveryJSONCommandHasAShape` | A command whose Run reaches a read of `ctx.JSONOutput` has a case in jsonShapeCases (json_shapes_cases_test.go), so a file under cmd/issue-cli/testdata/json-shapes pins its `--json` keys, with no list of exceptions. The walk skips the dispatcher (`main`, `run`, `runTraced`: an edge into it is a name collision) and a read that only moves text to stderr (`if ctx.JSONOutput { w = ctx.Stderr }`). | [Adding a command](CLI/overview.md#adding-a-command) |
| `TestCLISurfaceIsPinned` | Every command, subcommand, alias and flag name in cmd/issue-cli/testdata/cli-surface.txt is still in the registry: within 1.x a name is added, never removed or renamed. A new name passes and prints `-update-cli-surface`; a name going before 1.0 is on the test's `removedBefore1` list, with its reason. | [Flags, `--help` and exit codes](CLI/overview.md#flags---help-and-exit-codes) |
| `TestEveryCommandInWorkflowPromptsParses` | An `issue-cli` call written in workflow.yaml's prompts, hints, section bodies or jobs is one the CLI's own parser accepts: write it on one line, in a code span, with `<placeholders>` and quoted values; fix the call the line names, or the command. | [Adding a command](CLI/overview.md#adding-a-command) |
| `TestEveryCommandRejectsUnknownFlags` | Every command and subcommand parses its flags through parseFlags, parseFlagsArgs or parsePositionals before acting, so `--no-such-flag` exits 2 naming it; flags parsed by hand (a vendor's after ` -- `) go in ExtraFlags. | [Adding a command](CLI/overview.md#adding-a-command) |
| `TestEveryHelpHintNamesRealFlags` | A flag named in a ShortHelp, LongHelp or usage line is one that command defines. | [Adding a command](CLI/overview.md#adding-a-command) |
| `TestEveryWorkerGuardConsultsTheSandboxPass` | Each worker guard asks the sandbox pass under a verb in guardVerbs, and every verb there has a guard; a new guard's rule is the owner's call in that command's design. | [Owner-only commands in a sandbox](patterns/guided-check-scripts.md#owner-only-commands-in-a-sandbox) |
| `TestEveryCleanAreaIsInTheGrowthTable` | Every `issue-cli clean` area is a row of the table of what grows and what bounds it. | [What grows over time](fs-churn.md#what-grows-over-time-and-what-bounds-it) |
| `TestFactoryTmpNamesEveryTempPattern` | A new `os.MkdirTemp("", …)` or `os.CreateTemp("", …)` name outside tests, or in a file with a TestMain, is added to FactoryTmp (internal/clean/tmp.go), so the nightly clean takes a leftover one. | [What grows over time](fs-churn.md#what-grows-over-time-and-what-bounds-it) |
| `TestPlaytestGuidesInSync` | issue-cli's copy of docs/patterns/playtest is generated: run `go generate ./cmd/issue-cli/...` after editing a guide. | [UI checks](#ui-checks) |
| `TestEverySessionNamesAnExistingIssue` | A playtest session's `issue:` is on the board (`make playtest-check` refuses one that isn't and names the nearest slug); a session whose issue left the board points at the issue that owns the feature now, with the old slug in `issue_was:`. | [UI checks](#ui-checks) |
| `TestWindowedPageScenariosDoNotRot` | A playtest step that reads a time-windowed page (`/stats`, `/telemetry` short of `?range=all`) over its scenario's dated `.jsonl` records keeps them in the window on any date: date them `{{at -Nd HH:MM}}`, or open `?days=3650`, or start `?range=all` with a fixture snapshot no newer than the oldest record. | [Dates relative to the run](patterns/playtest/web-app.md#dates-relative-to-the-run-at--nd) |
| `TestEveryPaneSenderIsListed` | Code outside internal/agentrun that types into an agent's pane is listed in paneSenders (suggestion_test.go) with its delivery check. | [Code Structure](code-structure.md) |
| `TestDocNumbersInSync` | docs/numbers.md is generated from the constants: run `go generate ./internal/docnumbers/...`, never edit it by hand. | [Numbers](numbers.md) |
| `TestDocNumbersCopiesAgree` | A sentence that quotes a number reads the constant's value: change the sentence, the constant is the source. | [Numbers](numbers.md) |
| `TestLintChecksListedInDocs` | Every registered lint check has a bullet under "The checks" in the lint family, and every bullet names one. | [Adding a lint check](CLI/overview.md#adding-a-lint-check) |
| `TestEveryExecCommandHasADeadlineOrIsListed` | A production `exec.Command` (outside `_test.go`, cmd/playtest, cmd/viewer-memory and tools) runs as `exec.CommandContext` with a stated limit, or its function is in execNoDeadline (internal/procs/exec_deadline_test.go) with why it may wait; a read on the lead tick or a viewer request takes a limit (agentrun.ReadOutput for tmux and ps), and an entry whose function has none left is removed from the list. Moving an `exec.Command` into a new function changes its key (`<file> <func>`): rename the entry, or the moved call is new to the test and the old line is stale (both turn it red). | [A loaded machine](#a-loaded-machine) |
| `TestEveryCallerGoesThroughThePackage` | Go code runs mem-guard and compares memory only through internal/memguard: no copy of its lines or load comparisons. | [Code Structure](code-structure.md) |
| `TestEveryGoBuildInATestGoesThroughTestbin` | A test that needs a binary of this module asks testbin.Path for it, never its own `go build`. | [Code Structure](code-structure.md) |
| `TestEveryTimeLimitGoesThroughTheHelper` | A test with a time limit runs through timing.Check, never its own clock comparison. | [A loaded machine](#a-loaded-machine) |
| `TestEveryTimingSelfCheckReadsMissed` | A timing self-check (the old or made-slow op must fail) is listed in selfChecks (internal/timing/selfcheck_guard_test.go) and reads its Result through `Missed()`, never `Slow`; a negative read of `Slow` or a `Check.Slowed` call elsewhere is a self-check to list. | [Timing self-checks](#timing-self-checks) |
| `TestEveryTestBinaryDropsTMUX` | Every test binary's TestMain is tmuxguard.Main, so no test reaches the shared tmux server. | [macOS and Linux](#macos-and-linux) |
| `TestCloneCopiesEveryField` | A field added to WorkflowConfig gets its line in Clone (workflow_merge.go). | [Workflow engine](Workflow/overview.md#key-files) |
| `TestEveryRuleHasASummary` | A validator rule has a summary (structuredSummary or validationSummary) for process transitions and the previews. | [Validation Rules](Workflow/overview.md#validation-rules) |
| `TestEveryRuleIsInTheDocs` | docs/workflow.md names every validator rule. | [Validation Rules](Workflow/overview.md#validation-rules) |
| `TestEveryYOLODroppedSentenceIsListed` | Each sentence YOLO drops from a status or entry prompt of workflow.yaml and the bundled templates is in internal/tracker/testdata/yolo_dropped.txt, so a rule a reworded prompt loses under YOLO shows in the diff; `UPDATE_GOLDEN=1` rewrites the list. | [YOLO mode](Workflow/yolo.md) |
| `TestNoClosedStatusLiteralsOutsideTracker` | Outside internal/tracker no code compares a status with "done" or "parked": ask tracker.IsClosedStatus, IsLastStatus, IsParkedStatus or Project.IssueDone; a comparison that isn't about an issue's status goes in notIssueStatuses (closed_status_test.go) with why. | [Workflow engine](Workflow/overview.md#key-files) |
| `TestEarlierWorkflowsDifferInWordingOnly` | An earlier workflow text under internal/depttemplate/testdata/earlier differs from today's template in wording alone; when a template gains a key, status or gate, drop its earlier workflow hash and text, so `workflow upgrade` offers the change. | [Bringing a template change into a live department](departments.md#bringing-a-template-change-into-a-live-department) |
| `TestSettledRulesTableMatchesDoc` | Every rule and D-n ref "Settled rules" cites has a row in the settled-rules table, and every row is one it cites. | [Settled rules](departments.md#settled-rules) |
| `TestEveryJSONRouteIsClassified` | A route whose handler can answer JSON has a key in jsonRoutes (internal/viewer/json_routes_test.go): public with a case in viewerShapeCases, so a file under internal/viewer/testdata/json-shapes pins its keys, or internal with its reader; the JSON routes table lists the same routes and classes. | [JSON routes](API/overview.md#json-routes) |
| `TestEveryRouteIsInTheSecurityInventory` | A route you add or change gets a row in the route inventory, classified R/W/O/X. | [Route inventory](API/security.md#route-inventory) |
| `TestOwnerRoutesListedInSecurityDoc` | Every O row of the route inventory has a request in ownerRoutes (owner_test.go), and every request there is an O row. | [Route inventory](API/security.md#route-inventory) |
| `TestEveryWorkflowFeatureHasACatalogEntry` | A workflow.yaml key, validator rule or action type has a catalog entry that detects it (a probe or `rule_in:`). | [Adding or changing a catalog entry](Workflow/overview.md#adding-or-changing-a-catalog-entry) |
| `TestEveryEntryDetectsItsOwnSnippet` | A catalog entry's probes find its own snippet. | [Adding or changing a catalog entry](Workflow/overview.md#adding-or-changing-a-catalog-entry) |
| `TestEveryEntryHasSourcesThatExist` | A catalog entry names the code behind it in `sources:`, and every source matches a tracked file. | [Adding or changing a catalog entry](Workflow/overview.md#adding-or-changing-a-catalog-entry) |
| `TestNoGoFileOverAThousandLines` | No Go file in the repo, test files included, is over 1000 lines (maxGoFileLines, internal/health/filesize_test.go): split one that would cross by subcommand, helper or concern, never raise the limit. | [Code Structure](code-structure.md) |
| `TestEveryFuzzTargetIsInFuzzSmoke` | Every `func Fuzz…` in the repo is on the Makefile's FUZZ_TARGETS as `<package>:<name>`, with committed seeds under its package's testdata/fuzz/<name>/, and every listed target exists. | [Fuzz targets](#fuzz-targets) |
| `TestGuardCheckListsEveryGuardTest` | A new `TestEvery*`, `Test*ListedInDocs` or `TestDocNumbers*` test, or a test under any name that walks the repo (it, or a helper it calls, walks a tree or lists git's files from the repo root), goes on scripts/guard-tests.txt; one that is no guard says `// not a guard test: <why>` above it. Every line there names a test that exists. | [Guard tests](#guard-tests) |
| `TestGuardTestsTableNamesEveryGuardTest` | Every test in scripts/guard-tests.txt has one row in this table, and every row names a listed test. | [Guard tests](#guard-tests) |
| `TestPositionalCountsAreCheckedInTheParse` | A command refuses a wrong number of positionals inside its parse (the counts parseFlagsArgs takes), so a parse-only call sees it; a count that only says which flags go together is named in handCountsByHand with why. | [Adding a command](CLI/overview.md#adding-a-command) |
| `TestMainBranchResolvedOnce` | No code outside gitmain spells the main-branch candidates: call gitmain.Branch, tracker.MainBranch or gitmain.PickBranch. | [Code Structure](code-structure.md) |
| `TestNoTmuxFormatUsesATab` | A tmux format holds no tab: build it with agentrun.Format and read it with SplitFields. | [macOS and Linux](#macos-and-linux) |
| `TestOneMemoryLineRule` | The memory line is written in autostart.MemoryHolds alone: call it, or MachineHoldOf for its kind and text. | [Code Structure](code-structure.md) |
| `TestOneShortSHA` | A hash is shown at one length, cut by gitdir.ShortSHA; a cut of something else goes in notAHash with why. | [One-source tests](#one-source-tests) |
| `TestEveryStateFileIsClassified` | Every jsonfile.Write call site is in sharedStateWrites (the file is read by another process, build or release: it gets a stateFiles entry, a shape under internal/jsonfile/testdata/state-shapes and a sample from the last release) or in internalStateWrites with why (statefiles_guard_test.go). | [One-source tests](#one-source-tests) |
| `TestOneJSONWrite` | A JSON file rewritten in place goes through jsonfile.Write; a file that is no state file is listed with why. | [One-source tests](#one-source-tests) |
| `TestOneTempName` | Non-test code names no temp file path + ".tmp": a whole-file write goes through gitfile.WriteAtomic. | [One-source tests](#one-source-tests) |
| `TestOneDayWindow` | A "last N days" window is period.DaysBack; a span that isn't one goes in notADateWindow with why. | [A loaded machine](#a-loaded-machine) |
| `TestOneWeekBoundary` | Code that works out a Monday or writes an ISO week calls internal/period. | [One-source tests](#one-source-tests) |
| `TestChromedpPrefixDefinedOnce` | chromedp's profile name is spelled in internal/procs alone: use procs.ChromedpProfilePrefix. | [One-source tests](#one-source-tests) |
| `TestOneShellQuote` | shell.Quote is the only shell quoter in the tree. | [One-source tests](#one-source-tests) |
| `TestAdoptedTestsWriteStandInsThroughTheHelper` | An executable a test writes goes through standin.Write; a mode that is no stand-in says `not a stand-in: <why>` on its line or the line above. | [macOS and Linux](#macos-and-linux) |
| `TestOneTokenFormatter` | A token count is shortened by tokens.Format alone. | [One-source tests](#one-source-tests) |
| `TestActiveCheckHasOneHome` | Whether a decision is in force is asked of DecisionEntry.ActiveOn, never checked inline. | [One-source tests](#one-source-tests) |
| `TestLeadDutiesHaveOneSource` | The lead's duties sentence is written in lead_brief.go's LeadDuties alone. | [One-source tests](#one-source-tests) |
| `TestNoStatusNameLiterals` | Outside status_role.go no string literal equals a lifecycle status name: ask WorkflowConfig.HasRole or RoleStatus; one that isn't a status, or is display only, goes in notAStatusMeaning with why. | [Status roles](Workflow/overview.md#status-roles-role) |
| `TestRuleSplitHasOneSource` | A rule string is split with tracker.SplitRule, never by hand. | [Validation Rules](Workflow/overview.md#validation-rules) |
| `TestEverySkipNamesAReason` | Every t.Skip, t.Skipf and t.SkipNow names a reason on the list in internal/testskip/testskip.go: a missing tool, an OS, an env var, `-short` or the checkout's state; a skip under `if testing.Short()` names `-short`. A bare skip, a variable alone (`t.Skip(err)`) or a reason off the list fails. | [Skipping a test](#skipping-a-test) |
| `TestDocImagesReferenced` | Every file in docs/images is named by some markdown file: delete it or link it. | [Guard tests](#guard-tests) |
| `TestProfileOutputsNotTracked` | No profile output (`*.test`, `*.prof`) is tracked, and each is gitignored. | [Guard tests](#guard-tests) |

### Skipping a test

A test that can't run on a machine skips with a message that names why, from one short list (internal/testskip/testskip.go), so `issue-cli health --family tests` can count a run's skips by reason (`tests.skipped{kind=unit,reason=tool:git}`). The message names, first in its text:

- a missing tool: `t.Skip("no git")`, `t.Skip("tmux not installed")`; one from a variable reads `t.Skipf("no %s on this machine", tool)` or `t.Skip(tool + " not on PATH")`
- an OS or what it lets a test do: `"Keychain is macOS only"`, `"needs a non-root unix user"`, `"no symlinks:"`, `"saturated run:"`
- an env var: `"set CHECK_REAL_CODEX=1 to run the real codex"`, a helper's `"HEAP_GUARD_HELPER unset: …"`
- `-short`: `t.Skip("-short: builds issue-cli")`, required under `if testing.Short()`
- the checkout: `"not a git checkout:"`, `"no merge base with main"`

Wrap an error: `t.Skip("no Chrome:", err)`, never `t.Skip(err)`. A new kind of reason is a new entry on the list, with its words. A skip message the run can't classify counts as `other`. `TestEverySkipNamesAReason` holds the repo to it.

### One-source tests

A rule with one place in the code has a test that walks the tree and fails on a second copy; add yours there, with its why, instead of a copy:

- `TestOneShortSHA` (internal/gitdir): a hash is shown at one length, cut in one place; a cut of something else with the same shape goes in `notAHash`, with why.
- `TestOneShellQuote` (internal/shell): `shell.Quote` is the only quoter in the tree, and every form it writes comes back from `sh` as one word.
- `TestOneJSONWrite` (internal/jsonfile): a JSON file rewritten in place goes through `jsonfile.Write`; a file that is no state file (a JSON lines log) is listed with why.
- `TestOneDayWindow`: a "last N days" window starts at `period.DaysBack` ([A loaded machine](#a-loaded-machine)).

### A process test waits on state the process writes last

A test of a process (a viewer, a stand-in agent, a worker) waits for the state the process writes last, such as its final record or the file renamed into place, never for the first sign that it started: an earlier state still has writes to come, and the test then reads half a result. It never plants state in a store a live process also writes (a state file, a log, a board folder): the process overwrites it, or the two interleave. It starts the process on an empty store of its own and lets the process write it, or stops the process before it writes the fixture.

A test that signals a process it started also ends what that process started: a process stopped by a signal exits where it is, and a child it left running (a `tmux` client making `$TMUX_TMPDIR/tmux-<uid>`) can write into the test's `t.TempDir` while its cleanup removes it ("directory not empty"), or after. Start it as its own process group and end the group, as `startGroup` and `endGroup` do in `cmd/issue-cli/cmd_lead_tick_signal_test.go`. The group is gone when `kill(-pgid, 0)` gives ESRCH, not when it stops giving nil: on macOS a group whose last member is a zombie nobody has reaped yet gives EPERM, and under load that lasts (`endPgid` waits for ESRCH).

## macOS and Linux

It has to pass on macOS as well as Linux. `make linux-check` runs the public
CI's steps (.github/workflows/ci.yml) in an `ubuntu:24.04` container on the
working tree: apt tmux, shellcheck, curl, and gcc with libc6-dev (go test -race
needs cgo, as on the runner), Go through GOTOOLCHAIN, a non-root user,
`PLAYTEST_CHROME=none`; it needs docker and refuses when `mem-guard check` is
blocked, and its last line is `linux-check: PASS` or `linux-check: FAIL (<step>)`.
When its image build fails with BuildKit's `lease does not exist` (another
`docker build` ran at the same time), it says so and to rerun it alone, and exits 2.
`make linux-check PKG=./internal/x RUN=TestY` runs only that `go test` there
(either variable alone works) and says the run was a subset.
Run it for a change to ci.yml, lib.sh, file ordering, tmux parsing or anything
that leans on the Mac's case-insensitive disk: public CI runs only after a
release publish. `make test` says when shellcheck is missing, since go test
hides the skip of `TestLibPassesShellcheck`. On a Mac, `t.TempDir()` is under
`/var`, a link to `/private/var`: a test that compares printed paths uses the
resolved dir (`realTempDir` in cmd/issue-cli). That dir is also too deep for
a tmux socket (~104 bytes), so `isolateTmux` keeps `TMUX_TMPDIR` under `/tmp`.
A test talks to its tmux server only with `-S <own socket>` (`testTmux`), and
kills it only that way (`TestTmuxCallsInTestsNameTheirSocket`). `tmuxguard.KillServer` does that kill and returns once nothing the server ran is left: a bare `kill-server` returns while the panes' processes still run, and under load one wrote into its test's `t.TempDir` after the cleanup removed it. A playtest scenario's `Stop` uses it too (a pane's zsh saved `.zsh_history` into the folder `Stop` was removing). A test that starts a process which starts its own (the viewer starts the nightly clean, `git`, `lsof`) stops it with `procs.StopTree`, not `Process.Kill`, for the same reason (TestNewcomerWalkthrough left its TempDir in TMPDIR that way). Its wait covers the whole call, the process lists included, so a cleanup gives it 30 s. A tmux `-F` format is built with `agentrun.Format` and read with
`agentrun.SplitFields`, never a tab: tmux prints a tab as `_` without a UTF-8
locale (`TestNoTmuxFormatUsesATab`). Every test
package's `TestMain` calls `internal/tmuxguard`, which drops `$TMUX` for the
whole binary (`TestEveryTestBinaryDropsTMUX`) and points `CODEX_HOME` and
`CLAUDE_CONFIG_DIR` at empty folders: a real agent CLI finds no login, and
what it writes there fails the run (`TestNoTestReachesARealAgentCLI`), so a
test that seems to pass can still exit 1 naming the CLI. It also points
`TMPDIR` at a private `$TMPDIR/dft-*` folder for the binary's run and removes
it at exit: anything a test left in it (an `os.MkdirTemp("", …)` nobody
removed, a package-level helper's folder) fails the binary with
`tmuxguard: <pkg>.test left <name> in TMPDIR`
(`TestTestBinaryLeavingATempEntryFails`). Make it with `t.TempDir`, or remove
a folder shared by the whole binary in `TestMain` after `m.Run`. What test
binaries share on purpose (internal/standin's warmed scripts) goes under
`DF_SHARED_TMPDIR`.
`CHECK_REAL_CODEX=1` gives codex its real home back
(`TestRealCLIRunsNeedTheirSwitch`). A test never reads the owner's
config: a package whose code reads `~/.config/ai-workflow-engine` (the
machine's rules.md, projects.yaml) points `XDG_CONFIG_HOME` at a temp folder
in its `TestMain`, as cmd/issue-cli and internal/lint do
(`TestLintTestsNeverReadTheOwnersRules`), so a stray line in the owner's
file can't turn every worktree red; a test that wants one sets its own with
`t.Setenv`. Nor its machine memory store: `tmuxguard` points `XDG_DATA_HOME`
at an empty folder for every test binary, so a brief a test renders
(`MemoryPromptSection`, `MemoryLeadLine`, a lead brief) never lists the
owner's machine memories, which a CI runner lacks
(`TestNoTestReadsTheMachineStore` plants one at the real store's path and
fails when a brief shows it). `HOME` stays, since go build's cache, git's
identity and a pane's login shell read it; a test that wants machine
memories seeds them under its own `t.Setenv("XDG_DATA_HOME", t.TempDir())`.
Nor does a test read this machine's own state: the disk
(`diskuse.Live`) and fseventsd (`fseventsd.Live`) are off in a test binary,
so a host over a line never adds a row to a Needs you count; a test of
those readings stubs them (`stubRun`), and internal/viewer's `TestMain`
fails the binary if an fseventsd reading lands in its shared state dir
(`TestATestBinaryNeverRecordsTheHostsFseventsd`). A viewer test server's
background work ends with its test: `newTestServer` waits for the server's
background runner before the test's stubs are put back (a test building a
`Server` itself calls `waitBackground`), or the restore races a read still
running (`TestStatsPageBackgroundUsageEndsWithTheTest`). A test that starts a stand-in agent CLI in
a pane sets PATH inside the start command (`PATH=<bin>:$PATH; trap : INT;
codex go`): `tmux -e PATH` doesn't survive the pane's login shell.
`#{pane_current_command}` differs too: a pane started as `sleep 600` reads
`sleep` on macOS, whose `/bin/sh` (bash) execs a lone command, but `sh` on
Ubuntu, whose dash forks it and stays the pane's process. A test that waits for
a pane to run its command starts it with `exec` (`exec sleep 600`, crewSession
in crew_all_test.go), so the pane's own process is the command everywhere.
A stand-in
executable a test writes goes through `standin.Write` (internal/standin):
macOS checks a fresh executable on its first exec, now and then for over
10 s, and caches the result per file, so the helper keeps each distinct body
once in a cache folder named by its sha256, runs it there as a no-op and
hard-links it in. The checks wait in one queue (0.4 s each, so 40 fresh
binaries ahead are over 10 s) and a cached file's result can be lost, so every
`standin.Write`, a cache hit included, and lib.sh's `stand_in` run the no-op
before they return: no timed wait or poll after it pays the check. What differs between tests (a fixture, a log path) comes from the
environment, so a stand-in keeps one body.
A git shim (a `git` on PATH that logs or counts calls, then runs the real one)
is such a stand-in: write it with `standin.Write`, a constant body whose log
path and real git come from environment variables, and a fresh repo per count
(m-eb3453's how-to: `issue-cli memory show m-eb3453`).
`TestAdoptedTestsWriteStandInsThroughTheHelper` holds every `_test.go` in
the module to it; a mode that is no stand-in says `not a stand-in: <why>`.
BSD `script` has no `-c` (internal/checks `ptyCommand`), and tests that
dispatch use `terminal: none`; an unset terminal is i3-msg where it is on
PATH and headless elsewhere (`agentrun.TerminalNone`).

### When Docker hangs

`make linux-check` and the Linux playtests need docker. When a docker call
hangs, a worker does not restart Docker: it is shared by every worker on the
machine, and a restart kills their containers. The worker posts a
`question:` comment (`issue-cli comment "question: docker hangs on <command>"`)
and stops; the owner restarts Docker (2026-12-05, for issue 871).

## A loaded machine

It also has to pass on a loaded machine: CI runs while several workers run
`make validate`. A timing test keeps its absolute limit for a quiet machine
and, when the machine is slow, compares against a cheaper request timed in
the same run (`TestStatsPageFastOnABigProject`): it times the two in
turns over several rounds and compares the best of each, since one sample
can land in a burst of load. `timing.Check` (internal/timing) is that
shape: `Check{Limit, Ratio, Max, Rounds}.Run(op, base)`; a timeout check
sets `Max` under the time the uncut command takes, and its baseline is a
command that ends by itself at the budget. When the 1-minute load is above
the core count, a heavier op loses more to it than its baseline, so Ratio
doubles (`SaturatedSlack`) and the result names the load. A baseline
has to do the same kind of work as the op: a sample that starts ps and
lsof against a ps alone was 3.7× it at load 13
(`TestSampleUnder200ms`); against the same two processes it is ~1×, so
its Ratio is 1.5 with `Slack: 1`, which keeps Ratio on a saturated
machine (doubled, a sample made 3× slower would pass). Above
`OverloadFactor` (4) × the core count no ratio holds (bd92098 measured
/systems at 51× its baseline at load 114 on 14 cores, 2.5× two minutes
later at load 13), so a check never fails on load alone: still slow with
the 1-minute load past 4× the cores at the end of its rounds (load that
rose during them counts), it waits up to `SettleWait` (30 s) for the load
to fall, measures again, and when the second measurement is slow at that
load too, the result is `Skipped`, not `Slow`, and `r.SkipSaturated(t)`
skips the test with `skipped: saturated (load N on C cores)`. Every caller
calls it before reading `r.Slow`. The start-up budget of issue-cli itself is one such check (`TestIssueCLIStartupStaysUnderItsBudget`, baseline the same binary's `hook read-nudge`; [workbench-files.md](workbench-files.md#the-cli-family)). A slow result prints `[timing.Check]`,
which local CI reads to re-run a timing-only red once
([workflow.md](workflow.md#when-it-goes-red)). A test of a check's verdict
pins `Check.Load` to a stand-in reading (and `Check.Sleep`, so an
overloaded reading does not wait). One timed sample held to a
fixed limit, or a retry loop by hand against one (a fixed floor such as
`max(300ms, k×base)` counts), fails `TestEveryTimeLimitGoesThroughTheHelper`
(a guard test) with its file:line; a sample that must stay single (a lower bound) says why
in a `// one sample: <why>` comment. A test waits for a file or
pane with a retry loop, never one fixed sleep, and gives a binary it built
in the same run (go build, then start a viewer) at least 60 s to answer:
its first exec can wait on macOS's check for over 10 s. Code that dates two records
that must agree reads the clock once. A date rule counts calendar days, not
24-hour spans (a DST day is 23 or 25 hours; a "last N days" window starts at `period.DaysBack`, `TestOneDayWindow`), and its fixtures pin `now` instead of reading the clock. A stand-in that writes a record a test
polls for writes it aside and renames it into place: sh line-buffers printf,
so a record written in place can be read half done. A stand-in that only
has to stay alive does it without a child: a child (`sleep 600`) outlives
the signal that ends its sh. `exec` the sleep, or `read` from a pipe the test
holds when the stand-in's own command line must stay readable. `issue-cli
ship` stops reading a check's output 5 s after the check ends, whatever
still holds it. Every git a test
binary starts runs with `maintenance.auto` and `gc.auto` off (git detaches
a maintenance run after commit, merge and fetch that can still be writing
`.git/objects` at cleanup): tmuxguard adds them as `GIT_CONFIG_*` entries,
so a helper that sets `cmd.Env` starts from `os.Environ()`
(`TestChildGitRunsQuiet`). A test that reads the live board (the real issues,
not a fixture) gets its folder from `liveboard.Dir(t)` (internal/liveboard):
the primary checkout's `issues/` beside the git common dir, since a worktree
has none, and a skip on a fresh clone with no board; `LIVE_BOARD=<dir>`
names another. A stand-in clock that ticks on every `now()`
must not be read by a poll loop whose tick count depends on speed. To check a test under
load, `scripts/under-load.sh [-c cpu] [-m mb] [-l load] [-r runs] -- <command>` runs it beside
a CPU and memory hog it starts and stops itself (refuses when `mem-guard
check` is blocked, stops at 70%). It has a load cap too, `-l` (default 4× the
cores, against the 1-minute load): past it with its busy loops counted it
does not start (exit 4), and once the load gets there it stops its hogs and
lets the command finish without them: it prints the reason, and the exit
status is the command's. To repeat a test, use `-r <runs>`, not `go test
-count=<runs>`: `-count` is one process, so TestMain (a `buildTestBinaries`)
and the first exec of each file it builds happen once, in the first run;
`-r` starts the command again for each run beside the same hogs, names
each failed run, ends with `<failed> of <runs> runs failed` and exits with
the first failed run's status. Past the load cap the later runs go without
hogs, and that last line names the run where they stopped.

### Timing a branch build

A perf criterion on an issue-cli command is measured on two builds made the same way, not the branch's `./issue-cli` against the installed one. A file named `./issue-cli` at the root of a checkout is a branch build, and every call it makes runs the stale-build check beside the command (cmd/issue-cli/stale_build.go): two git calls on a current build, and on a build older than its code a walk of `cmd/` and `internal/` too. Measured on 2026-12-06 (best of 7, `--help`): 0.09 s for a current branch build and for the same binary copied out, 0.13 s for a stale one; the walk can reach 250 ms on a cold disk. So:

1. Build the branch, then copy it out of the checkout, where the check stays quiet: `D="$(git rev-parse --git-path timing)"; mkdir -p "$D"; /bin/cp ./issue-cli "$D/issue-cli"`.
2. Build the old code the same way, outside the checkout too: `mkdir -p "$D/old" && git archive main | tar -x -C "$D/old"`, then `(cd "$D/old" && go build -o ../issue-cli-old ./cmd/issue-cli)`.
3. Time both on the same input in turns, several rounds, and compare the best of each (`/usr/bin/time -p "$D/issue-cli" --project <slug> <command>`), as [`timing.Check`](#a-loaded-machine) does.

In the clilog, split a command's durations by what it was given before reading its p50: `issue-cli telemetry report` splits transition by destination status ([`== Transition by destination status ==`](CLI/telemetry.md)), and a sweep of 150 names is not a single call.

### A wait in macOS's first-exec check

`under-load.sh` cannot bring back a test that stalls on the exec of a file
nobody has run yet: that wait is in syspolicyd's queue, with the CPU idle
(beside 14 busy loops a never-run stand-in's first exec took 0.26 s, as on a
quiet machine). `scripts/fresh-queue.sh [-n loops] [-- <command>]` can: it
keeps the queue full of fresh scripts (48 loops by default, `-n 0` is the
control) and runs the command with an empty `DF_SHARED_TMPDIR`. A stand-in
from `standin.Write` then waits in its warm run, before the test's timed exec;
a file the test writes any other way waits in the timed exec. Without a
command it runs a stand-in of its own twice and prints both times: 11.6 and
11.9 s for the first exec with 48 loops, 0.3 s with none, 0.01 s for the
second. `go test` has a fresh binary of its own to run, which waits too:
build it first (`go test -c`) and run it once. Every other first exec on the
machine waits while it runs, so keep it short.
internal/bench's benchmark-run tests give their sandboxes a go stand-in
(`Env.Go`, `fakeGo` in bench_test.go: the hidden tests pass when the worker
changed a tracked file) and run outside the package's `heavy` cap
(`standinParallel`); the tests of the scoring itself (`realGo`), the replays
and the fixture's own tests run the real go test, within it (`parallel`).

To see whether a stall was this, count the checks in the minutes around it.
A scan takes about 0.3 s, so about 200 a minute is a full queue:

```bash
log show --start '2026-11-24 22:00:00' --end '2026-11-24 22:03:00' --style compact \
  --predicate 'process == "syspolicyd" AND eventMessage CONTAINS "performScan"'
```

The paths in it are hashes. A file that was gone when its turn came is
logged by name: `eventMessage CONTAINS "couldn"` finds it.

### Timing self-checks

A timing test that proves its check bites (the page made N× slower must
fail) times a stand-in through the same check: `op, base :=
check.Slowed(n, op, base)`, then `check.Run(op, base)`. A bare N× of the
real page is not enough: where the baseline is slow too, N× can sit inside
Ratio× it (v0.65.0's public CI: a /status of 36 ms against a /board of
60 ms is 180 ms at 5×, within 3×). `Slowed` keeps the stand-in at least
twice both `Limit` and `Ratio`× the slowest baseline it has seen, so it fails
on any machine. On a saturated run the ratio doubles and the stand-in may
pass: when the `Result` passed with `Saturated` set, the self-check
`t.Skip`s with `r.String()` (it names the load) instead of failing
(`statusSelfCheck`, `TestStatusSelfCheckCatchesASlowedPageOnASlowRunner`).
A self-check reads `r.Missed()`, not `r.Slow`: past `OverloadFactor`× the
cores an operation slow twice comes back `Skipped` with `Slow` false, and
`!r.Slow` reads that as the stand-in passing (TestBuildStaleCurrentBuildBeatsTheWalk
at load 63 on 14 cores). Each self-check is listed in `selfChecks`
(internal/timing/selfcheck_guard_test.go) with the name of the `Result` it
reads, and `TestEveryTimingSelfCheckReadsMissed` fails when that `Result`'s
`Slow` is read, or when a negative read of `Slow` (`!r.Slow`) or a
`Check.Slowed` call sits in a function the list doesn't name. A positive
check (`if r.Slow { t.Error(r) }` after `r.SkipSaturated(t)`) reads `Slow`:
`SkipSaturated` has skipped a `Skipped` result by then.

## Shell

The worker briefing's `## Shell on this machine` section says what
applies on yours (zsh, macOS BSD tools, rtk), detected from `$SHELL`, the OS
and `rtk` on PATH; the same notes are in docs/getting-started.md#shell-notes.

## UI checks

UI checks run as playtest sessions:

- `make ux-test [ISSUE=<slug>] [S=<session>] [REPEAT=2]` runs them in headless
  Chrome against a throwaway scenario board. `S=` runs that session even when
  it belongs to another issue than the branch's; that run keeps its shots and
  goes to the project root's `.playtest/runs`, where its issue's Evidence tab
  reads it.
- `make playtest-check` refuses an issue path (`open:`, a `post:` or `http`
  path) whose issue the scenario's tracker doesn't have, unless the session
  makes it or the check expects a 4xx: an issue's slug comes from its title,
  not its file name. It and `make ux-test` refuse a step a `work/<slug>`
  branch adds to another issue's session, before a run could record on that
  issue's Evidence tab: put the step in a session of your own.
- Steps share a session's scenario board while each leaves it unchanged
  (no changing action, no page POST, no changed file, no failure); the run's
  `boards: N staged, M reused` line says how many. A step that passes alone
  and fails in its session: `make ux-test S=<session> FRESH=1` stages a
  board per step, the old way, and `scripts/ux-test-ab.sh <session>` diffs
  both ways ([Scenarios](patterns/playtest/web-app.md#scenarios-isolation-lives-in-the-runner)).
- `make ux-test ALL=1` runs every session, on any branch. Local CI runs it
  every night (`ci.nightly`: the slow tier after 03:00 when mem-guard allows;
  `issue-cli ci status --tier slow` names each red `<session>/<step>`).
  Console `no_errors` (the default) also catches CSP violations.
- ux-test runs `JOBS=` sessions side by side (default 3), each worker with its
  own headless Chrome; every step already stages its own scenario (temp dir,
  port, tmux socket). It runs one while `mem-guard check` says BLOCKED, and a
  worker after the first stops taking sessions once it does; `-headed` runs
  one. Each session's lines print together when it ends; the FAIL lines and
  e2e.json keep the sessions' order.
- `make shot URL=<page> [W=390] [FULL=1] [SCROLL=<sel>] [OUT=…]` takes one
  screenshot of one page (headless, waits for load, not network idle);
  FULL=1 on a page that only scrolls inside (the Workshop floor) unrolls its
  biggest scroller, SCROLL= names it. `URL=/p/…` shoots the board
  `make serve` runs; `BASE=main` shoots its before board too (OUT and
  OUT.base), `HTML=1` saves both pages' HTML for a diff.
- `make page-metrics URL=<page> [W=390] [ROUNDS=5] [BASE=main]` (or
  `make page-weight`, the same target) prints one page's bytes over the
  wire, its largest response (document or subresource) with its URL, DOM
  node count and load time (best and median of cache-less loads in the
  runner's Chrome) against a blank baseline page, with the machine's load
  and cores beside them; no throwaway chromedp program needed.
- `make serve SCENARIO=<name> [BASE=main]` leaves an isolated scenario
  board running (and one built from BASE beside it), prints the URLs;
  `make serve-stop [SCENARIO=<name>]` stops them. Use it instead of a
  hand-started sandbox viewer.
- The playtest guides' one source is docs/patterns/playtest; issue-cli embeds a generated copy: after editing them run `go generate ./cmd/issue-cli/...` (TestPlaytestGuidesInSync).
- `make playtest ISSUE=<slug>` shows the owner the judgement steps in an
  overlay.
- `make playtest-report ISSUE=<slug> [APPLY=1]` ticks the boxes that passed.

See [docs/patterns/playtest/web-app.md](patterns/playtest/web-app.md).

## Measuring viewer memory

The viewer runs for days, so a cache that keeps old issues shows up only as RSS in the tick a day later. Three tools, cheapest first:

1. **The heap guard test**, `TestViewerHeapStaysFlatOverFileTouches` (internal/viewer/heap_guard_test.go): touches every file of a 200-issue board round after round through the handlers and holds the post-GC live heap to 4 MB of growth. It runs in every `make validate`. Run it first. It catches a holder of each round's old copies, but not a sawtooth over hours, a real page mix, or who holds the memory.
2. **A replay**, `make viewer-memory ARGS="replay -issues <dir> [-docs <dir>] [-for 2h] [-every 5m] [-dump-at 40m,100m] [-ref <commit>]"`. It builds `./cmd/issue-viewer` with `-tags heapdump` (from `-ref` in a temporary worktree for a control run) and copies the issues tree, plus the `workflow.yaml` beside it, into a sandbox (`-dir`, default a `viewer-memory-*` temp dir). It starts the viewer there on a free loopback port with its own HOME, XDG dirs and TMUX_TMPDIR and `-owner-code terminal`, and signs in as the owner. Then it replays the board's day: two tabs each polling `/p/<project>/hash` every 4 s, reloading a page every 60 s and moving to the next page every 5 min; an issue page every 20 s; a global page every 2 min; and every 30 s three files touched and one given an appended line, in the copy only. It writes one row to `<sandbox>/samples.csv` every `-every` and takes a heap dump into `<sandbox>/dumps/` at each `-dump-at`. At the end it prints a summary and stops the viewer, also on Ctrl-C. The sandbox stays behind for reading: remove it when you are done (dumps are about the heap's size each).
3. **A heap dump and its walk**, `make viewer-memory ARGS="walk <dump> -bin <sandbox>/issue-viewer [-site tracker.ParseIssue] [-top 25] [-depth 3]"`. It reads a `debug.WriteHeapDump` file (`internal/heapdump`; viewcore does not run on this Mac) and marks what the data, bss, goroutine-stack and finalizer roots reach. It lists live bytes by allocation site, and with `-site` it shows who holds the live objects allocated there: grouped by root (a package variable by its symbol, with `-bin`, or a stack frame by its function), each with its shortest path and every hop's size and site. Only sampled objects carry a site: replay's `-rate` (runtime.MemProfileRate in the viewer, default 4096 bytes) sets how many, and the report says how many live bytes have none. To dump a sandbox viewer by hand: `viewer-memory dump -base <url> -cookie <iv_owner> -o <file>`. Only a `-tags heapdump` build has the route (docs/API/security.md).

**Read the live heap after a GC in the same request.** `viewer-memory sample -base <url> -cookie <iv_owner> [-pid <pid>]` takes one reading the way replay does: `heap?debug=1&gc=1`, so HeapAlloc is read right after that request's GC (`live_heap_mb`). A sampler that fetches `heap?gc=1` and then `heap?debug=1` in a second request reads live plus garbage since that GC. One did, and showed a stats-rebuild sawtooth as linear growth of 7.6 MB/h (report o-20261127-3c71; memory m-49b03b).

**Read the summary by its slope and swing, not its endpoints.** The summary gives the least-squares slope in MB/h over the run and after the first 15 minutes (caches and the stats aggregate fill during warm-up), and the swing (max − min). A swing far above slope × hours is a sawtooth: something keeps garbage until a rebuild drops it. Its first and last samples can sit anywhere on a tooth. One sample far above its neighbours is a page being built while it was read; it is not a level. The last sample waits 15 s after the load stops for that reason. A flat live heap with RSS and `heap_inuse_mb` climbing is fragmentation and spans not returned to the OS, not live data. A leak fix is proven by a 2 h replay of the branch beside one of main (`-ref main`) in the same hours: the replay of ui/issue-viewer-stops-holding-old-issue-file-copies-find-the-retainer-and-parseissue-keeps-no-field-that-pins-a-whole-file went from main's 6.5 MB/h sawtooth to 0.46 MB/h.

**Never the live viewer.** `sample` and `dump` refuse port 8090 and any host but loopback, and replay starts its own viewer. The owner's viewer is never profiled, dumped or restarted for a measurement.

`TestReplayEndToEnd` (cmd/viewer-memory) builds the tagged viewer and replays it for 30 s with a dump. It runs in the slow tier. The fast tier covers sample (one request carrying both), the 8090 refusal, the driver's page mix and the summary. `internal/heapdump`'s test dumps a child process and finds a kept buffer through its package variable.

## Reading the agent logs (clilog and telemetry)

An investigator measuring what agents ran (which calls, how long, how they ended) reads the project's `.agent-logs/`, not `~/.local/state/issue-cli/`: that global directory only gets records when no project resolved. Both logs are JSON lines, rotated at 10 MB to `<name>.1` (read `.1` first, then the file), and gitignored.

| Path | One line per | Fields |
|:--|:--|:--|
| `<root>/.agent-logs/clilog.jsonl` (+ `.1`) | `issue-cli` call, written when it ends | `ts` (start), `pid`, `ppid`, `args` (command, flag names, slug, ids, structural flag values; free text becomes `‹text n=… h=…›`), `exit`, `err_class` (failures only), `dur_ms`; sometimes `sandbox`, `sandbox_refused`, `red` |
| `<root>/.agent-logs/telemetry.jsonl` (+ `.1`) | call, names only | `v`, `ts`, `dur_ms`, `cmd`, `sub`, `alias`, `flags` (names, no values), `project`, `issue`, `assignee`, `safe` (`to`, `section`), `exit`, `err_class`, `unknown`, `caller`, `agent`, `tmux`, `pid`, `ppid`, `args_hash`, `ver` |
| `<root>/.agent-logs/<agent>/<agent>.clilog` | one agent's calls on its issue | the clilog fields |
| `<root>/.agent-logs/<agent>/dispatch-prompt.txt` | the briefing as sent | text |

Neither log holds an error message: `err_class` (`approval_missing`, `validation`, `invalid_transition`, `usage`, …) is all that says why a call failed, so match a failing line to the agent's session for the text. The clilog has the arguments and the telemetry has the caller (`caller`, `agent`, `tmux`) and `ver`; join them on `pid`. A worker's sandbox run (a scratch build or `go test ./...`) can inherit `$ISSUE_CLI_LOG` and append to the worker's own clilog. Full field rules: [the clilog](CLI/telemetry.md#the-clilog) and [where events go](CLI/telemetry.md#where-events-go).
