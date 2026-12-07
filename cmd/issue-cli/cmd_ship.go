package main

import (
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/checks"
	"github.com/kacperwerema/dark-factory/internal/ci"
	"github.com/kacperwerema/dark-factory/internal/ship"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var shipCommand = &Command{
	Name:      "ship",
	ShortHelp: "Land the issue's branch on local main: merge main, check, fast-forward, re-merge when main moved",
	LongHelp: `Land the issue's work branch on local main, in its worktree:

  1. merge local main into the branch ("chore(merge): main into <slug>"),
     unless main is already in it;
  2. run the full check (--check, else the project's ci.run commands
     without a tier: make validate here), unless it already passed on
     this HEAD: in an earlier ship, or, when the check is make validate,
     in your own run of it (recorded in the worktree's git dir) with the
     tree clean and main not ahead; the skip line names the record;
  3. git -C <main checkout> merge --ff-only <branch>, tried again for up
     to 30s while another git holds that checkout's index.lock;
  4. when that refuses because main moved: merge main again and, on a
     clean merge, run the re-check (go build, go vet and the touched
     packages' tests; the full check without a go.mod), then fast-forward
     again, up to --rounds times;
  5. after a landing that came through a re-check, run the full check on
     the landed tree.

Before step 1 ship refuses, with exit 1, an issue that is not at the
status its type lands from: the last status before the end of its path,
when that status's guidance has the worker land the branch (shipping here).
It names that status and the transition to make. A path without one (a
chore, a report, a workflow that ships another way) ships from any status.
--by-hand "<why>" lands anyway when the lead asked for it; the why goes in
the progress: comment, and a worker can't use it.

Before step 1, when the issue's Shipping list has a changelog box, the
branch must add a line under ## Unreleased of the changelog the box names
(else workbench.changelog) since its merge base with main; if it adds none,
ship refuses with exit 1 before any merge or check, naming the box and the
"docs(changelog): ..." commit to make. --no-changelog skips this for an
issue that rightly has no entry, and once the branch lands ticks the open
changelog box "N/A: no changelog entry, shipped with --no-changelog". A
changelog box already ticked N/A (check <box> --na "<why>") needs no flag,
nor does a tweak whose branch changes no file, its changelog box ticked
"N/A: board data only, no file changed"; that N/A on a branch that changes
a file refuses the ship. A repeat ship (the branch landed once, then took
another commit) needs no new line: when one of the branch's own commits
since its dispatch base added a line under ## Unreleased that main still
has, ship prints "ship: the branch's changelog line is already on main
(<path>): <line>" and goes on.

Before step 1, a branch that adds or changes files under scripts/checks/
since its merge base with main is refused with exit 1, naming them and the
"chore(checks): drop the guided check script before the merge" commit to
make: guided check scripts stay on the issue branch and never reach main
(check-script still finds a dropped one in the branch's history).
--keep-checks lands them anyway, for a script meant for main.

A conflict, a red check or a fast-forward refused for another reason
(uncommitted changes in the main checkout) stops it, main untouched. It
never pushes, forces or skips hooks, and it ticks no box but the
changelog box of a --no-changelog landing.

The last line on stdout is the verdict, and the exit code matches it:
  ship: LANDED <sha> [<seconds>]                                     exit 0
  ship: NOT LANDED (<reason>) [<seconds>]                            exit 1
  ship: LANDED <sha>, check after landing FAIL (<steps>) [<seconds>] exit 3
It is the only line matching ^ship: (NOT )?LANDED: wait for that, not for
PASS or FAIL. make validate's step lines are echoed indented while a check
runs; its own verdict line is not (it stays in the check's log).
[<seconds>] says where the run's time went, once its first merge started:
"[lock wait 0s, merge 2s, round 1 check 412s, round 2 re-check 40s,
landed check 398s, total 860s]" (lock wait: the fast-forward waiting on
another git's index.lock; a round whose check was skipped reads "skipped").
The same fields go in the issue's stats sidecar and on the shipping span of
its trace (issue-cli trace <slug>, "ships"). A refusal before the merge
has no bracket.
A red make validate names the test step's failing packages,
"check FAIL (vet, test: internal/ci, internal/ship) at <sha>", and the
line before the verdict is the first tmuxguard leftover line when a test
binary left files in TMPDIR ("ship: tmuxguard: <bin> left ..."), so a
leftover reads apart from a failing test without the log. A red test is
followed by "ship: main has <sha> <subject> touching <path>: merge main
and re-run" for each commit main has since the merge base that touches a
failing test's file or package.
Read that line, not $? of a pipe: "issue-cli ship | tail" exits 0 on a
refusal. On exit 3 main holds the branch: fix forward at once and post a
tests: comment naming the red step.

A landing posts one progress: comment naming the sha each check ran on.
The lines before the verdict name the boxes still open before the issue's
next move, by id, and the transition that ticks and moves
(issue-cli transition <slug> --to <next> --check <ids>); it ticks none itself.
The lead can land a worker's branch by naming the issue: issue-cli ship <slug>.

Examples:
  issue-cli ship
  issue-cli ship --dry-run
  issue-cli ship --no-changelog
  issue-cli ship --keep-checks
  issue-cli ship <slug> --by-hand "main is red, the fix can't wait"
  issue-cli ship <slug> --check "make validate" --rounds 2`,
	Run: runShip,
}

func init() {
	registerCommand(shipCommand)
}

func runShip(ctx *Context, args []string) error {
	slug, rest, err := issueSlug(ctx, args, "ship")
	if err != nil {
		return err
	}
	fs := newFlagSet("ship", ctx)
	check := fs.String("check", "", "the full check, a shell command (default: the project's ci.run commands without a tier)")
	recheck := fs.String("recheck", "", `the check after a clean re-merge, a shell command, or "full" (default: go build, go vet, the touched packages' tests)`)
	rounds := fs.Int("rounds", ship.DefaultRounds, "re-merges after a moved main before giving up")
	dryRun := fs.Bool("dry-run", false, "print the plan and run nothing")
	noChangelog := fs.Bool("no-changelog", false, "skip the check that the branch adds a changelog line under ## Unreleased")
	keepChecks := fs.Bool("keep-checks", false, "land the branch though it adds files under scripts/checks/ (a guided check script meant for main)")
	byHand := fs.String("by-hand", "", "why this lands though the issue is not at its landing status (the lead's or the owner's; never a worker's)")
	if err := parseFlags(ctx, fs, rest); err != nil {
		return err
	}
	issue, issues, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return err
	}
	why := strings.TrimSpace(*byHand)
	if flagSet(fs, "by-hand") {
		if err := shipByHandRefusal(ctx, issues, why); err != nil {
			return ctx.refuse("ship/by_hand", err)
		}
	}
	o, err := shipOptions(ctx, issue)
	if err != nil {
		return err
	}
	if *check != "" {
		o.Check = []string{*check}
	}
	switch strings.TrimSpace(*recheck) {
	case "":
	case "full":
		o.Recheck = o.Check
	default:
		o.Recheck = []string{*recheck}
	}
	o.Rounds = *rounds
	o.Out, o.Now = ctx.Stdout, ctx.Now
	var refusal, notes []string
	reason, rule := "", ""
	if !*noChangelog {
		fallback := ""
		if wf := ctx.Project.LoadWorkflow(); wf != nil {
			fallback = wf.Workbench.Changelog
		}
		refusal, reason = shipChangelogRefusal(issue, o.Worktree, o.Main, fallback)
		rule = "ship/changelog"
		if reason != "" && (boardDataChangelog(ctx, issue) || changelogBoxNA(issue)) {
			refusal, reason = nil, ""
		}
		if reason == "" {
			notes, refusal = refusal, nil
		}
	}
	if !*keepChecks {
		if lines, r := shipCheckScriptsRefusal(o.Worktree, o.Main); r != "" {
			refusal, reason, rule = lines, r, "ship/check_scripts"
		}
	}
	// The N/A boxes first: --no-changelog doesn't skip them.
	if why := boardDataRefusal(ctx, issue); why != "" {
		refusal, reason, rule = []string{"ship: " + why}, "N/A boxes no longer hold", "ship/na_boxes"
	}
	// The status before both: nothing else matters until the gates passed.
	if why == "" {
		if lines, r := shipStatusRefusal(ctx, issue); r != "" {
			refusal, reason, rule = lines, r, "ship/land_status"
		}
	}
	if *dryRun {
		fmt.Fprintf(ctx.Stdout, "ship %s (dry run, nothing runs):\n", o.Branch)
		for _, l := range notes {
			fmt.Fprintln(ctx.Stdout, "  "+l)
		}
		if reason != "" {
			fmt.Fprintf(ctx.Stdout, "  ship would refuse (%s)\n", reason)
			for _, l := range refusal {
				fmt.Fprintln(ctx.Stdout, "  "+l)
			}
		}
		for _, l := range ship.Plan(o) {
			fmt.Fprintln(ctx.Stdout, "  "+l)
		}
		return nil
	}
	if reason != "" {
		for _, l := range refusal {
			fmt.Fprintln(ctx.Stdout, l)
		}
		fmt.Fprintf(ctx.Stdout, "ship: NOT LANDED (%s)\n", reason)
		return ctx.refuse(rule, &exitCodeError{Code: 1})
	}
	for _, l := range notes {
		fmt.Fprintln(ctx.Stdout, l)
	}
	fmt.Fprintln(ctx.Stdout, shipDurationLine(o.Check))
	res := ship.Run(o)
	if res.Times != nil {
		// The trace's shipping span reads it; a failed write never changes
		// the verdict.
		_ = tracker.RecordShip(issue.FilePath, *res.Times)
	}
	if res.Landed {
		text := "progress: ship: " + strings.Join(res.Records, "; ")
		if why != "" {
			text += "; landed by hand at " + issue.Status + ": " + why
		}
		_ = tracker.AddCommentBy(issue.FilePath, 0, text, "cli", commentAuthor(ctx.Project, issue))
		if *noChangelog {
			if line := tickNoChangelogBox(ctx, issue); line != "" {
				fmt.Fprintln(ctx.Stdout, line)
			}
		}
		printOpenBoxesAfterShip(ctx, ctx.Stdout, issue.Slug, res.ExitCode() != ship.ExitLanded)
	}
	fmt.Fprintln(ctx.Stdout, res.Verdict())
	if code := res.ExitCode(); code != 0 {
		return &exitCodeError{Code: code}
	}
	return nil
}

// shipOptions finds the issue's branch and worktree, the main checkout and
// the branch it ships into, and the project's full check.
func shipOptions(ctx *Context, issue *tracker.Issue) (ship.Options, error) {
	root := projectRoot(ctx.Project)
	b := checks.IssueBranch(root, issue)
	if !b.Found() || b.Worktree == "" {
		return ship.Options{}, fmt.Errorf("ship: no worktree on %s's branch (looked for %s)", issue.Slug, strings.Join(b.Tried, ", "))
	}
	st, ok := tracker.MainCheckoutState(root)
	if !ok {
		return ship.Options{}, fmt.Errorf("ship: %s is not in a git repository", root)
	}
	main := shipsInto(root, issue)
	if main == "" {
		main = "main"
	}
	o := ship.Options{
		Worktree: b.Worktree, MainDir: st.Path, Main: main, Branch: b.Name,
		Slug: issue.Slug, Prepare: ci.PrepareInstall,
	}
	if wf := ctx.Project.LoadWorkflow(); wf != nil && wf.CI != nil {
		for _, c := range wf.CI.Run {
			if c.TierName() == tracker.CIDefaultTier && strings.TrimSpace(c.Cmd) != "" {
				o.Check = append(o.Check, c.Cmd)
			}
		}
	}
	return o, nil
}

// shipDurationLine is ship's first line once it runs: the full check takes
// minutes (one took 120 s), past the 2-minute default timeout of an agent's
// shell tool, which then loses the run.
func shipDurationLine(check []string) string {
	what := "the full check"
	if c := strings.Join(check, " && "); c != "" {
		what += " (" + c + ")"
	}
	return "ship: runs " + what + " and takes minutes: run it with a long timeout (10 minutes) or in the background, then read its last line."
}
