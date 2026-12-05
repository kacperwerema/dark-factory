package main

import (
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/experiment"
)

func runExperimentInit(ctx *Context, args []string) error {
	slug, rest, err := requireSlug(args, "experiment init")
	if err != nil {
		return err
	}
	fs := newFlagSet("experiment init", ctx)
	hyp := fs.String("hypothesis", "", "what the change should improve, and why (required)")
	target := fs.String("target", "", "<metric>:<up|down>:<threshold> (required)")
	bench := fs.String("benchmark", "", "the benchmark to measure on (default: the only one in the owner's bench dir)")
	var source, change multiFlag
	fs.Var(&source, "source", "retros/<file> the finding came from (repeatable)")
	fs.Var(&change, "change", "a glob the branch may change (repeatable; default: anything not protected)")
	if err := parseFlags(ctx, fs, rest); err != nil {
		return err
	}
	if strings.TrimSpace(*hyp) == "" || strings.TrimSpace(*target) == "" {
		return &usageError{msg: fmt.Sprintf("experiment init needs --hypothesis and --target\n\nExample:\n  issue-cli experiment init %s --hypothesis \"naming check-script in the guidance cuts refused gates\" --target gates_first_try:up:0.05 --source retros/<file>.md --change workflow.yaml", slug)}
	}
	t, err := experiment.ParseTarget(*target)
	if err != nil {
		return err
	}
	issue, _, err := findIssueOrErr(ctx, slug)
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
	if b.Verdict != "" && (b.Target != t) {
		return fmt.Errorf("%s already has a verdict on %s: a new target is a new experiment", issue.Slug, b.Target)
	}
	b.Hypothesis, b.Target = normalizeEscapedText(*hyp), t
	if len(source) > 0 {
		b.Source = normalizeSources(source)
	}
	if len(change) > 0 {
		b.Change = change
	}
	if *bench != "" {
		b.Benchmark = *bench
	}
	labelled, err := labelExperiment(issue)
	if err != nil {
		return err
	}
	if err := experiment.Save(issue.FilePath, b); err != nil {
		return err
	}
	if labelled {
		fmt.Fprintf(ctx.Stdout, "✓ Labelled %s %s\n", issue.Slug, experiment.Label)
	}
	fmt.Fprintf(ctx.Stdout, "✓ Experiment block written on %s: %s\n", issue.Slug, t)
	fmt.Fprintf(ctx.Stdout, "Next: make the change on the branch, then issue-cli experiment run %s --dry-run\n", issue.Slug)
	return nil
}

func normalizeSources(src []string) []string {
	var out []string
	for _, s := range src {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !strings.HasPrefix(s, "retros/") {
			s = "retros/" + s
		}
		out = append(out, s)
	}
	return out
}
