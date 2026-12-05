package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/experiment"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var experimentCommand = &Command{
	Name:      "experiment",
	ShortHelp: "The experiment loop: propose a change from retros, measure it on the benchmark, the owner adopts (sub: candidates|init|show|list|run|record|rollback)",
	LongHelp: `The experiment loop (factory/factory-experiment-loop): a change to prompts,
workflow.yaml or a tool, made on an issue's branch and measured on the
benchmark against main. The verdict is advice: the owner adopts the change,
even in YOLO (YOLO passes no gate of an issue labelled experiment).

  1. candidates            what retros keep asking for (read-only)
  2. init <slug> ...       turn a proposal (any status, e.g. idea) into an experiment
  3. run <slug>            benchmark main and the branch, compare, record the verdict
  then the owner adopts it at its gates, or it is parked as rejected.

Subcommands:
  candidates [--min 3] [--all]
      Workflow-bin findings of the retros grouped by a term that comes back
      in --min or more issues, then single findings of the last 30 days.
      Each row names the open experiment that already uses its retros.
  init <slug> --hypothesis "..." --target <metric>:<up|down>:<threshold>
       [--source retros/<file>]... [--change <glob>]... [--benchmark <name>]
      Adds the experiment label when the issue lacks it (other labels kept,
      status unchanged), then writes the experiment block.
      Metrics: pass_rate, gates_first_try, rework, judge (in their units);
      tokens, cost, wall (threshold is a fraction of the baseline).
  show <slug>
      The block and its verdict.
  list
      Every experiment issue and its verdict.
  run <slug> [--ref HEAD] [--benchmark <name>] [--baseline <run>] [--dry-run]
      Guard (no protected path, only --change paths, contains main), then
      the baseline run (reused when one measured main's sha) and the
      candidate run (bench run --setup <ref>), then record. The plan ends
      with the Reach line (issue-cli prompt-cell: how many tasks walk
      through a prompt cell the branch edits) and the cost: tokens, hours,
      USD (or prices.yaml unset) from the benchmark's newest finished run.
      --dry-run prints the guard and the plan and runs nothing.
      --baseline <run> pins a finished run as the baseline when main has
      moved: the branch is cut from the commit that run measured, which
      stands in for main (the guard, the diff), and it is never run
      again, so one baseline serves every candidate cut from it.
  record <slug> --baseline <run> --candidate <run>
      Judge two finished benchmark runs and record the verdict: the block,
      an experiment: comment, and on promising an "Experiment result"
      section. Beside it, each workflow's verdict (bench compare's By
      workflow), marked changed or control by the files the candidate
      changed since main; advice only, the owner adopts.
  queue <slug> [--ref <branch>] --quote "<owner's words>"
      The owner's word to run it on a night: bench nightly runs the oldest
      queued experiment once against that night's baseline and records the
      verdict; it never adopts. The owner, or a lead with the owner's words;
      workers are refused. --ref defaults to work/<slug>.
  unqueue <slug>
      Take it off the queue before a night runs it.
  rollback <slug>
      Make branch revert/<slug> reverting the commits on main with the
      trailer "Experiment: <slug>". main is not touched; review and merge it.

The benchmark, its holdout, its budget and the protected paths are the
owner's (bench config outside every repo); nothing here writes them.`,
	Run:         runExperiment,
	Subcommands: []string{"candidates", "init", "show", "list", "run", "record", "rollback", "queue", "unqueue"},
}

func init() {
	registerCommand(experimentCommand)
}

func runExperiment(ctx *Context, args []string) error {
	if ctx.Project == nil {
		return fmt.Errorf("experiment needs a project — pass --project <slug> or run from a project root")
	}
	if len(args) == 0 {
		fmt.Fprintln(ctx.Stdout, "The experiment loop: candidates → init → run; the owner adopts.")
		fmt.Fprintln(ctx.Stdout, "  issue-cli experiment candidates         what retros keep asking for")
		fmt.Fprintln(ctx.Stdout, "  issue-cli experiment init <slug> ...    the hypothesis and target on an issue labelled experiment")
		fmt.Fprintln(ctx.Stdout, "  issue-cli experiment run <slug>         benchmark main and the branch, record the verdict")
		fmt.Fprintln(ctx.Stdout, "See issue-cli experiment --help.")
		return nil
	}
	rest := args[1:]
	switch args[0] {
	case "candidates":
		return runExperimentCandidates(ctx, rest)
	case "init":
		return runExperimentInit(ctx, rest)
	case "show":
		return runExperimentShow(ctx, rest)
	case "list":
		return runExperimentList(ctx, rest)
	case "run":
		return runExperimentRun(ctx, rest)
	case "record":
		return runExperimentRecord(ctx, rest)
	case "rollback":
		return runExperimentRollback(ctx, rest)
	case "queue":
		return runExperimentQueue(ctx, rest, true)
	case "unqueue":
		return runExperimentQueue(ctx, rest, false)
	}
	return &usageError{msg: fmt.Sprintf("unknown experiment subcommand %q (candidates, init, show, list, run, record, rollback, queue, unqueue)", args[0])}
}

// multiFlag is a repeatable string flag.
type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// experimentIssues are the project's issues labelled experiment.
func experimentIssues(ctx *Context) ([]*tracker.Issue, error) {
	issues, err := tracker.LoadIssues(ctx.Project.IssueDir)
	if err != nil {
		return nil, err
	}
	var out []*tracker.Issue
	for _, is := range issues {
		if experiment.Is(is.Labels) {
			out = append(out, is)
		}
	}
	return out, nil
}

// experimentIssue finds slug and refuses an issue without the label.
func experimentIssue(ctx *Context, slug string) (*tracker.Issue, error) {
	issue, _, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return nil, err
	}
	if !experiment.Is(issue.Labels) {
		return nil, fmt.Errorf("%s is not labelled %s: an experiment is an issue with that label; issue-cli experiment init %s --hypothesis \"...\" --target <metric>:<up|down>:<threshold> adds it",
			issue.Slug, experiment.Label, issue.Slug)
	}
	return issue, nil
}

// labelExperiment adds the experiment label to a proposal (any status,
// other labels kept); false when it already had it.
func labelExperiment(issue *tracker.Issue) (bool, error) {
	if experiment.Is(issue.Labels) {
		return false, nil
	}
	labels := append(slices.Clone(issue.Labels), experiment.Label)
	if err := tracker.UpdateIssueFrontmatter(issue.FilePath, tracker.IssueUpdate{Labels: labels}); err != nil {
		return false, err
	}
	issue.Labels = labels
	return true, nil
}

func orDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// trackerDirs are the project's issue folder and retros/, relative to the
// repository at repo, when they are inside it.
func trackerDirs(proj *tracker.Project, repo string) []string {
	top, err := experiment.TopLevel(repo)
	if err != nil {
		return nil
	}
	if r, err := filepath.EvalSymlinks(top); err == nil {
		top = r
	}
	var out []string
	for _, d := range []string{proj.IssueDir, filepath.Join(projectRoot(proj), "retros")} {
		abs, err := filepath.Abs(d)
		if err != nil {
			continue
		}
		if r, err := filepath.EvalSymlinks(abs); err == nil {
			abs = r
		}
		if rel, err := filepath.Rel(top, abs); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			out = append(out, filepath.ToSlash(rel))
		}
	}
	return out
}

func orValue(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// experimentHeaderLine is the "Experiment:" line show and start print for an
// issue labelled experiment: its target and verdict, and that the owner
// adopts it even in YOLO. "" for other issues.
func experimentHeaderLine(proj *tracker.Project, issue *tracker.Issue) string {
	if !experiment.Is(issue.Labels) {
		return ""
	}
	b, _ := experiment.Load(issue.FilePath)
	if b == nil {
		return tracker.InjectProject(proj, fmt.Sprintf("Experiment: no block yet (issue-cli experiment init %s --hypothesis ... --target ...); %s, even in YOLO", issue.Slug, tracker.YOLOOwnerAdopts))
	}
	next := ""
	if b.Verdict == "" {
		next = tracker.InjectProject(proj, fmt.Sprintf("; measure it: issue-cli experiment run %s --dry-run", issue.Slug))
	}
	return fmt.Sprintf("Experiment: %s · %s%s; %s, even in YOLO", b.Target, b.VerdictLine(), next, tracker.YOLOOwnerAdopts)
}
