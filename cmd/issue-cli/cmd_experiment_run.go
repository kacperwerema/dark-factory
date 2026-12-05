package main

import (
	"fmt"

	"github.com/kacperwerema/dark-factory/internal/experiment"
	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/spend"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// experimentBenchmark picks the benchmark: the flag, the block's, or the
// only one in the owner's bench dir.
func experimentBenchmark(flagVal string, b *experiment.Block, benchDir string) (string, error) {
	return experiment.PickBenchmark(flagVal, b, benchDir)
}

// experimentPlan is what run does, worked out before anything runs.
type experimentPlan struct {
	Benchmark string
	MainSHA   string
	Ref       string
	RefSHA    string
	Problems  []string
	Baseline  *experiment.Run // reused, nil when it must run
	// Pinned: Baseline is the run --baseline named, and PinSHA the commit
	// it measured, which stands in for main (the guard, the diff).
	Pinned bool
	PinSHA string
}

func planExperiment(ctx *Context, issue *tracker.Issue, b *experiment.Block, ref, benchFlag, pin string) (*experimentPlan, error) {
	benchDir := experiment.BenchDir()
	name, err := experimentBenchmark(benchFlag, b, benchDir)
	if err != nil {
		return nil, err
	}
	p := &experimentPlan{Benchmark: name, Ref: ref}
	repo := "."
	if p.MainSHA, err = experiment.SHA(repo, "main"); err != nil {
		return nil, err
	}
	if p.RefSHA, err = experiment.SHA(repo, ref); err != nil {
		return nil, err
	}
	// base is the commit both runs start from: main, or the pinned run's.
	base := p.MainSHA
	if pin != "" {
		run, sha, err := experiment.Pinned(benchDir, name, pin)
		if err != nil {
			return nil, err
		}
		if full, err := experiment.SHA(repo, sha); err == nil {
			sha = full
		}
		p.Baseline, p.Pinned, p.PinSHA, base = run, true, sha, sha
	}
	if p.RefSHA == base {
		p.Problems = append(p.Problems, ref+" is the base itself: make the change on the issue's branch first")
	}
	switch {
	case pin != "" && !experiment.Contains(repo, ref, base):
		p.Problems = append(p.Problems, fmt.Sprintf("%s does not contain the pinned run's commit %s: cut the branch from it (git switch -c <branch> %s), so both runs differ only by the change", ref, gitdir.ShortSHA(base), gitdir.ShortSHA(base)))
	case pin != "":
		if mb, err := experiment.MergeBase(repo, ref, "main"); err == nil && mb != base && !experiment.Contains(repo, base, mb) {
			p.Problems = append(p.Problems, fmt.Sprintf("%s has main's commits after the pinned run's %s (up to %s): the candidate would measure them too; cut the branch from %s and put only the change on it", ref, gitdir.ShortSHA(base), gitdir.ShortSHA(mb), gitdir.ShortSHA(base)))
		}
	case !experiment.Contains(repo, ref, p.MainSHA):
		why := fmt.Sprintf("%s does not contain main (%s): merge main, then run again, so both runs differ only by the change", ref, gitdir.ShortSHA(p.MainSHA))
		if last := experiment.LastFinished(benchDir, name); last != nil {
			why += fmt.Sprintf(", or pin a baseline the branch was cut from: --baseline <run> (newest finished: %s)", last.ID)
		}
		p.Problems = append(p.Problems, why)
	}
	protected, err := experiment.Protected(benchDir, name)
	if err != nil {
		return nil, err
	}
	changed, err := experiment.Changed(repo, base, ref)
	if err != nil {
		return nil, err
	}
	changed = experiment.WorkRecords(changed, trackerDirs(ctx.Project, repo))
	for _, pr := range experiment.Guard(changed, protected, b.Change) {
		p.Problems = append(p.Problems, pr.String())
	}
	if !p.Pinned {
		p.Baseline = experiment.Baseline(benchDir, name, p.MainSHA)
	}
	return p, nil
}

func runExperimentRun(ctx *Context, args []string) error {
	slug, rest, err := requireSlug(args, "experiment run")
	if err != nil {
		return err
	}
	fs := newFlagSet("experiment run", ctx)
	ref := fs.String("ref", "HEAD", "the experiment's branch or commit")
	benchFlag := fs.String("benchmark", "", "the benchmark (default: the block's)")
	dry := fs.Bool("dry-run", false, "print the guard and the plan, run nothing")
	quote := fs.String("quote", "", "the owner's words starting the benchmark runs, passed to bench run")
	pin := fs.String("baseline", "", "a finished run of the benchmark to use as the baseline; the branch is cut from the commit it measured, which stands in for main")
	if err := parseFlags(ctx, fs, rest); err != nil {
		return err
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
		return fmt.Errorf("%s has no experiment block: issue-cli experiment init %s --hypothesis ... --target ...", issue.Slug, issue.Slug)
	}
	p, err := planExperiment(ctx, issue, b, *ref, *benchFlag, *pin)
	if err != nil {
		return err
	}
	w := ctx.Stdout
	fmt.Fprintf(w, "== Experiment run: %s ==\n", issue.Slug)
	fmt.Fprintf(w, "Target: %s · benchmark %s\n", b.Target, p.Benchmark)
	if len(p.Problems) > 0 {
		fmt.Fprintln(w, "Guard: refused")
		for _, pr := range p.Problems {
			fmt.Fprintf(w, "  ✗ %s\n", pr)
		}
		return fmt.Errorf("experiment run refused for %s (%d problem(s) above)", issue.Slug, len(p.Problems))
	}
	if p.Pinned {
		fmt.Fprintf(w, "Guard: ok (no protected path, cut from the pinned %s)\n", gitdir.ShortSHA(p.PinSHA))
	} else {
		fmt.Fprintln(w, "Guard: ok (no protected path, contains main)")
	}
	label := "experiment:" + issue.Slug + "@" + gitdir.ShortSHA(p.RefSHA)
	if p.Pinned {
		fmt.Fprintf(w, "Baseline: pinned run %s (%s%s)\n", p.Baseline.ID, gitdir.ShortSHA(p.PinSHA), pinnedBehind(p))
	} else if p.Baseline != nil {
		fmt.Fprintf(w, "Baseline: reuse run %s (main %s)\n", p.Baseline.ID, gitdir.ShortSHA(p.MainSHA))
	} else {
		fmt.Fprintf(w, "Baseline: bench run %s --setup %s (main)\n", p.Benchmark, gitdir.ShortSHA(p.MainSHA))
	}
	fmt.Fprintf(w, "Candidate: bench run %s --setup %s --label %s\n", p.Benchmark, gitdir.ShortSHA(p.RefSHA), label)
	fmt.Fprintln(w, experimentReachLine(ctx, issue, b, p))
	costSHA := p.MainSHA
	if p.Pinned {
		costSHA = p.PinSHA
	}
	cost := spend.ExperimentCost(p.Benchmark, baselineID(p.Baseline), costSHA)
	fmt.Fprintf(w, "Cost: %s\n", cost.Line)
	for _, d := range cost.Detail {
		fmt.Fprintf(w, "  %s\n", d)
	}
	if *dry {
		fmt.Fprintln(w, "(dry run — nothing was run)")
		return nil
	}
	bench := lookupCommand("bench")
	if bench == nil {
		return fmt.Errorf("this build has no bench command yet (factory/factory-benchmark-and-evals): run the two benchmark runs when it lands, then issue-cli experiment record %s --baseline <run> --candidate <run>", issue.Slug)
	}
	benchDir := experiment.BenchDir()
	runBench := func(sha, label string) (*experiment.Run, error) {
		a := []string{"run", p.Benchmark, "--setup", sha, "--label", label}
		if *quote != "" {
			a = append(a, "--quote", *quote)
		}
		if err := bench.Run(ctx, a); err != nil {
			return nil, err
		}
		r := experiment.Labelled(benchDir, p.Benchmark, label)
		if r == nil {
			return nil, fmt.Errorf("bench run finished but no run labelled %s is in %s", label, experiment.RunsDir(benchDir, p.Benchmark))
		}
		return r, nil
	}
	base := p.Baseline
	if base == nil {
		if base, err = runBench(p.MainSHA, "experiment-baseline@"+gitdir.ShortSHA(p.MainSHA)); err != nil {
			return err
		}
	}
	cand, err := runBench(p.RefSHA, label)
	if err != nil {
		return err
	}
	b.Benchmark = p.Benchmark
	b.Baseline = &experiment.RunRef{Ref: "main", SHA: p.MainSHA, Run: base.ID}
	if p.Pinned {
		b.Baseline = &experiment.RunRef{Ref: "pin", SHA: p.PinSHA, Run: base.ID}
	}
	b.Candidate = &experiment.RunRef{Ref: *ref, SHA: p.RefSHA, Run: cand.ID}
	return recordExperiment(ctx, issue, b, base, cand)
}

// baselineID is the reused baseline run's id, "" when the baseline must run.
func baselineID(r *experiment.Run) string {
	if r == nil {
		return ""
	}
	return r.ID
}

// pinnedBehind says how far main has moved past the pinned commit.
func pinnedBehind(p *experimentPlan) string {
	if p.PinSHA == p.MainSHA {
		return "; main is still there"
	}
	n, err := experiment.CommitsBetween(".", p.PinSHA, p.MainSHA)
	if err != nil {
		return "; main has moved"
	}
	return fmt.Sprintf("; main is %d commit(s) past it", n)
}

// experimentReachLine is prompt-cell's Reach line for the branch against
// the plan's base, so the plan says before the spend whether the tasks
// walk through a prompt cell the change edits.
func experimentReachLine(ctx *Context, issue *tracker.Issue, b *experiment.Block, p *experimentPlan) string {
	r := &cellReport{Slug: issue.Slug, Base: "main", BaseSHA: p.MainSHA, Ref: p.Ref, RefSHA: p.RefSHA}
	if p.Pinned {
		r.BaseSHA = p.PinSHA
	}
	if err := r.fill(ctx.Project, ".", nil); err != nil {
		return "Reach: unknown (" + err.Error() + ")"
	}
	r.tasks(ctx, issue, b, p.Benchmark)
	return r.reachLine() + " (issue-cli prompt-cell " + issue.Slug + " --ref " + p.Ref + ")"
}
