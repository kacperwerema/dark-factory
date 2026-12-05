package main

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/bench"
	"github.com/kacperwerema/dark-factory/internal/experiment"
	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/tokens"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func runExperimentShow(ctx *Context, args []string) error {
	slug, rest, err := requireSlug(args, "experiment show")
	if err != nil {
		return err
	}
	fs := newFlagSet("experiment show", ctx)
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
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, map[string]any{"slug": issue.Slug, "experiment": b})
	}
	w := ctx.Stdout
	fmt.Fprintf(w, "== Experiment: %s ==\n", issue.Slug)
	if b == nil {
		fmt.Fprintf(w, "No experiment block yet: issue-cli experiment init %s --hypothesis ... --target ...\n", issue.Slug)
		return nil
	}
	fmt.Fprintf(w, "Hypothesis: %s\n", b.Hypothesis)
	fmt.Fprintf(w, "Target:     %s\n", b.Target)
	if b.Benchmark != "" {
		fmt.Fprintf(w, "Benchmark:  %s\n", b.Benchmark)
	}
	if len(b.Change) > 0 {
		fmt.Fprintf(w, "Change:     %s\n", strings.Join(b.Change, ", "))
	}
	if len(b.Source) > 0 {
		fmt.Fprintf(w, "Source:     %s\n", strings.Join(b.Source, " "))
	}
	if b.Baseline != nil {
		fmt.Fprintf(w, "Baseline:   %s %s run %s\n", b.Baseline.Ref, gitdir.ShortSHA(b.Baseline.SHA), orDash(b.Baseline.Run))
	}
	if b.Candidate != nil {
		fmt.Fprintf(w, "Candidate:  %s %s run %s\n", b.Candidate.Ref, gitdir.ShortSHA(b.Candidate.SHA), orDash(b.Candidate.Run))
	}
	fmt.Fprintf(w, "Verdict:    %s\n", b.VerdictLine())
	for _, r := range b.Reasons {
		fmt.Fprintf(w, "  - %s\n", r)
	}
	printExperimentWorkflows(w, b)
	if b.Adopted != nil && b.Adopted.RolledBack != "" {
		fmt.Fprintf(w, "Rollback:   branch %s prepared\n", b.Adopted.RolledBack)
	}
	switch q := b.Queue; {
	case q.Waiting():
		fmt.Fprintf(w, "Queue:      waiting for a night (%s, queued %s by %s on %q)\n", q.Ref, q.At.Format("2006-01-02"), q.By, q.Quote)
	case q != nil:
		fmt.Fprintf(w, "Queue:      night %s took it%s\n", q.Ran, map[bool]string{true: " — skipped: " + q.Why, false: ""}[q.Why != ""])
	case b.Adopted == nil:
		fmt.Fprintln(w, "Queue it for a night: "+tracker.InjectProject(ctx.Project, "issue-cli experiment queue "+issue.Slug+" --quote \"<owner's words>\""))
	}
	return nil
}

func runExperimentList(ctx *Context, args []string) error {
	fs := newFlagSet("experiment list", ctx)
	if err := parseFlags(ctx, fs, args); err != nil {
		return err
	}
	exps, err := experimentIssues(ctx)
	if err != nil {
		return err
	}
	type row struct {
		Slug    string `json:"slug"`
		Status  string `json:"status"`
		Verdict string `json:"verdict"`
		Line    string `json:"line"`
	}
	var rows []row
	for _, is := range exps {
		b, _ := experiment.Load(is.FilePath)
		r := row{Slug: is.Slug, Status: is.Status, Line: b.VerdictLine()}
		if b != nil {
			r.Verdict = b.Verdict
		}
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Slug < rows[j].Slug })
	if ctx.JSONOutput {
		if rows == nil {
			rows = []row{}
		}
		return writeJSON(ctx.Stdout, rows)
	}
	if len(rows) == 0 {
		fmt.Fprintf(ctx.Stdout, "No experiments yet (issues labelled %s). Start from: issue-cli experiment candidates\n", experiment.Label)
		return nil
	}
	for _, r := range rows {
		fmt.Fprintf(ctx.Stdout, "%-48s %-14s %s\n", r.Slug, r.Status, r.Line)
	}
	return nil
}

// experimentWorkflows are the per-workflow verdicts of b's two runs, read
// as internal/bench runs and marked by the files the candidate's sha
// changed since main; the note says why they are missing or unmarked.
func experimentWorkflows(proj *tracker.Project, b *experiment.Block) ([]experiment.WorkflowResult, string) {
	if b.Baseline == nil || b.Candidate == nil || b.Baseline.Run == "" || b.Candidate.Run == "" {
		return nil, "no runs to compare"
	}
	ra, err := bench.LoadRun(b.Benchmark, b.Baseline.Run)
	if err != nil {
		return nil, "baseline run not readable: " + err.Error()
	}
	rb, err := bench.LoadRun(b.Benchmark, b.Candidate.Run)
	if err != nil {
		return nil, "candidate run not readable: " + err.Error()
	}
	vs := bench.CompareByWorkflow(ra, rb)
	if len(vs) == 0 {
		return nil, "the runs have no tasks"
	}
	note := ""
	ref := b.Candidate.SHA
	if ref == "" {
		ref = b.Candidate.Ref // bench run --setup <ref>: the commit it built
	}
	if ref == "" {
		note = "not marked: the candidate run names no commit (bench run --setup <ref>)"
	} else if aff, err := branchAffected(proj, ".", ref); err != nil {
		note = "not marked: " + err.Error()
	} else {
		bench.MarkWorkflows(vs, aff)
	}
	data, err := json.Marshal(vs)
	if err != nil {
		return nil, err.Error()
	}
	var out []experiment.WorkflowResult
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err.Error()
	}
	return out, note
}

// printExperimentWorkflows is the By workflow block of record, run and
// show.
func printExperimentWorkflows(w io.Writer, b *experiment.Block) {
	if len(b.Workflows) == 0 {
		if b.WorkflowsNote != "" {
			fmt.Fprintf(w, "By workflow: %s\n", b.WorkflowsNote)
		}
		return
	}
	fmt.Fprintln(w, "By workflow (advice beside the verdict; the owner adopts):")
	for _, v := range b.Workflows {
		mark := ""
		switch {
		case len(v.ChangedBy) > 0:
			mark = " [changed: " + bench.FilesText(v.ChangedBy) + "]"
		case v.Mark != "":
			mark = " [" + v.Mark + "]"
		}
		fmt.Fprintf(w, "  %s: %s · %d tasks%s\n", v.Workflow, v.Verdict, v.Tasks, mark)
		fmt.Fprintf(w, "      pass %.0f%% → %.0f%% · score %s → %s · tokens %s → %s · cost $%.2f → $%.2f · wall %s → %s\n",
			v.PassRateA*100, v.PassRateB*100, scoreText(v.ScoreA), scoreText(v.ScoreB),
			tokens.Format(v.TokensA), tokens.Format(v.TokensB), v.USDA, v.USDB, secText(v.WallA), secText(v.WallB))
		if len(v.Why) > 0 {
			fmt.Fprintf(w, "      %s\n", strings.Join(v.Why, "; "))
		}
	}
	if b.WorkflowsNote != "" {
		fmt.Fprintf(w, "  (%s)\n", b.WorkflowsNote)
	}
	for _, n := range noisyResults(b.Workflows) {
		fmt.Fprintf(w, "  ⚠ %s\n", n)
	}
}

// noisyResults is bench.NoisyControls over the stored results.
func noisyResults(rs []experiment.WorkflowResult) []string {
	var vs []bench.WorkflowVerdict
	for _, r := range rs {
		vs = append(vs, bench.WorkflowVerdict{Workflow: r.Workflow, Mark: r.Mark, Verdict: r.Verdict})
	}
	return bench.NoisyControls(vs)
}
