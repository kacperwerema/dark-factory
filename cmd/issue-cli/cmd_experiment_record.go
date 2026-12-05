package main

import (
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/bench"
	"github.com/kacperwerema/dark-factory/internal/experiment"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func runExperimentRecord(ctx *Context, args []string) error {
	slug, rest, err := requireSlug(args, "experiment record")
	if err != nil {
		return err
	}
	fs := newFlagSet("experiment record", ctx)
	baseFlag := fs.String("baseline", "", "the baseline run id (main)")
	candFlag := fs.String("candidate", "", "the candidate run id (the branch)")
	benchFlag := fs.String("benchmark", "", "the benchmark (default: the block's)")
	if err := parseFlags(ctx, fs, rest); err != nil {
		return err
	}
	if *baseFlag == "" || *candFlag == "" {
		return &usageError{msg: "experiment record needs --baseline <run> and --candidate <run>"}
	}
	issue, err := experimentIssue(ctx, slug)
	if err != nil {
		return err
	}
	b, err := experiment.Load(issue.FilePath)
	if err != nil {
		return err
	}
	if b == nil {
		return fmt.Errorf("%s has no experiment block: issue-cli experiment init %s first", issue.Slug, issue.Slug)
	}
	benchDir := experiment.BenchDir()
	name, err := experimentBenchmark(*benchFlag, b, benchDir)
	if err != nil {
		return err
	}
	base, err := experiment.LoadRun(benchDir, name, *baseFlag)
	if err != nil {
		return fmt.Errorf("baseline run: %w", err)
	}
	cand, err := experiment.LoadRun(benchDir, name, *candFlag)
	if err != nil {
		return fmt.Errorf("candidate run: %w", err)
	}
	b.Benchmark = name
	b.Baseline = &experiment.RunRef{Ref: orValue(base.Setup.Ref, "main"), SHA: base.Setup.SHA, Run: base.ID}
	b.Candidate = &experiment.RunRef{Ref: cand.Setup.Ref, SHA: cand.Setup.SHA, Run: cand.ID}
	return recordExperiment(ctx, issue, b, base, cand)
}

// recordExperiment judges the two runs and writes the verdict: the block,
// the experiment: comment and, when promising, the Experiment result
// section the owner reads at the gate.
func recordExperiment(ctx *Context, issue *tracker.Issue, b *experiment.Block, base, cand *experiment.Run) error {
	verdict, reasons, res := experiment.Judge(base, cand, b.Target)
	b.Verdict, b.Reasons, b.Result = verdict, reasons, res
	b.Workflows, b.WorkflowsNote = experimentWorkflows(ctx.Project, b)
	if err := experiment.Save(issue.FilePath, b); err != nil {
		return err
	}
	comment := fmt.Sprintf("experiment: %s; tokens %+d, cost %+.2f USD, wall %+.1fm; runs %s (baseline) %s (candidate)",
		b.VerdictLine(), res.TokensDelta, res.USDDelta, res.WallDelta/60, base.ID, cand.ID)
	if line := b.WorkflowsLine(); line != "" {
		comment += "; workflows: " + line
	}
	if err := tracker.AddCommentBy(issue.FilePath, 0, comment, "cli", commentAuthor(ctx.Project, issue)); err != nil {
		return fmt.Errorf("verdict saved, comment failed: %w", err)
	}
	if verdict == experiment.Promising {
		section := experimentResultSection(b, base, cand)
		if _, _, err := tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
			return tracker.AppendIssueBody(body, section)
		}); err != nil {
			return fmt.Errorf("verdict saved, result section failed: %w", err)
		}
	}
	w := ctx.Stdout
	fmt.Fprintf(w, "Verdict: %s\n", b.VerdictLine())
	for _, r := range reasons {
		fmt.Fprintf(w, "  - %s\n", r)
	}
	printExperimentWorkflows(w, b)
	switch verdict {
	case experiment.Promising:
		fmt.Fprintln(w, "Next: the owner adopts it at the issue's gates (YOLO does not pass them); the numbers are under ## Experiment result.")
	case experiment.Rejected:
		fmt.Fprintf(w, "Next: park it with the reason: issue-cli transition %s --to parked --field parked_reason=\"experiment rejected: %s\"\n", issue.Slug, reasons[0])
	default:
		fmt.Fprintln(w, "Next: the runs can't be compared; fix the cause above and run again (a fresh baseline if the model or Claude Code changed).")
	}
	return nil
}

func experimentResultSection(b *experiment.Block, base, cand *experiment.Run) string {
	r := b.Result
	var sb strings.Builder
	sb.WriteString("## Experiment result\n\n")
	fmt.Fprintf(&sb, "Verdict: **%s** on benchmark %s. The owner adopts it; YOLO does not.\n\n", b.Verdict, b.Benchmark)
	sb.WriteString("| | baseline (main) | candidate |\n|---|---|---|\n")
	fmt.Fprintf(&sb, "| run | %s | %s |\n", base.ID, cand.ID)
	fmt.Fprintf(&sb, "| %s (target: %s) | %v | %v |\n", b.Target.Metric, b.Target, r.MetricA, r.MetricB)
	fmt.Fprintf(&sb, "| pass rate | %.2f | %.2f |\n", r.PassA, r.PassB)
	if r.HoldoutB != "" {
		fmt.Fprintf(&sb, "| holdout | %s | %s |\n", r.HoldoutA, r.HoldoutB)
	}
	fmt.Fprintf(&sb, "| tokens | %d | %d |\n", base.SpentTokens, cand.SpentTokens)
	fmt.Fprintf(&sb, "| cost (USD) | %.2f | %.2f |\n", base.SpentUSD, cand.SpentUSD)
	fmt.Fprintf(&sb, "\nRegressions: %d · tasks improved: %d.\n", r.Regressions, r.Improved)
	if len(b.Workflows) > 0 {
		sb.WriteString("\n### By workflow\n\n")
		sb.WriteString("Advice beside the verdict above: changed workflows are the ones the branch's files reach, controls the rest.\n\n")
		sb.WriteString("| workflow | mark | verdict | pass rate | score | tokens | cost (USD) | wall |\n|---|---|---|---|---|---|---|---|\n")
		for _, v := range b.Workflows {
			mark := orDash(v.Mark)
			if len(v.ChangedBy) > 0 {
				mark += " (" + bench.FilesText(v.ChangedBy) + ")"
			}
			fmt.Fprintf(&sb, "| %s | %s | %s | %.2f → %.2f | %s → %s | %d → %d | %.2f → %.2f | %s → %s |\n",
				v.Workflow, mark, v.Verdict, v.PassRateA, v.PassRateB, scoreText(v.ScoreA), scoreText(v.ScoreB),
				v.TokensA, v.TokensB, v.USDA, v.USDB, secText(v.WallA), secText(v.WallB))
		}
		for _, n := range noisyResults(b.Workflows) {
			fmt.Fprintf(&sb, "\n⚠ %s.\n", n)
		}
	}
	if b.WorkflowsNote != "" {
		fmt.Fprintf(&sb, "\nBy workflow: %s.\n", b.WorkflowsNote)
	}
	sb.WriteString("\nRolling it back later: `issue-cli experiment rollback <slug>` (the commits carry `Experiment: <slug>`).")
	return sb.String()
}

func runExperimentRollback(ctx *Context, args []string) error {
	slug, rest, err := requireSlug(args, "experiment rollback")
	if err != nil {
		return err
	}
	fs := newFlagSet("experiment rollback", ctx)
	if err := parseFlags(ctx, fs, rest); err != nil {
		return err
	}
	issue, err := experimentIssue(ctx, slug)
	if err != nil {
		return err
	}
	shas, err := experiment.AdoptedCommits(".", "main", issue.Slug)
	if err != nil {
		return err
	}
	if len(shas) == 0 {
		return fmt.Errorf("no commit on main carries the trailer %q: nothing of %s was adopted", experiment.Trailer+": "+issue.Slug, issue.Slug)
	}
	branch, err := experiment.PrepareRevert(".", "main", issue.Slug, shas)
	if err != nil {
		return err
	}
	b, err := experiment.Load(issue.FilePath)
	if err != nil {
		return err
	}
	if b == nil {
		b = &experiment.Block{}
	}
	if b.Adopted == nil {
		b.Adopted = &experiment.Adopted{Commit: shas[0]}
	}
	b.Adopted.RolledBack = branch
	if err := experiment.Save(issue.FilePath, b); err != nil {
		return err
	}
	fmt.Fprintf(ctx.Stdout, "✓ Branch %s reverts %d commit(s) of %s; main is unchanged.\n", branch, len(shas), issue.Slug)
	fmt.Fprintf(ctx.Stdout, "Next: review it (git log main..%s), then the owner merges it. The experiment's numbers stay in its sidecar.\n", branch)
	return nil
}
