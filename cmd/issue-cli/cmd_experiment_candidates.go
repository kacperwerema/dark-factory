package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/experiment"
	"github.com/kacperwerema/dark-factory/internal/retro"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func runExperimentCandidates(ctx *Context, args []string) error {
	fs := newFlagSet("experiment candidates", ctx)
	minFlag := fs.Int("min", 3, "issues a term must come back in to make a pattern")
	allFlag := fs.Bool("all", false, "list every single finding, not the first 10")
	if err := parseFlags(ctx, fs, args); err != nil {
		return err
	}
	entries, err := retro.Load(projectRoot(ctx.Project) + "/retros")
	if err != nil {
		return err
	}
	exps, err := experimentIssues(ctx)
	if err != nil {
		return err
	}
	var open []experiment.Open
	for _, is := range exps {
		if ctx.Project.IssueClosed(is) {
			continue
		}
		if b, _ := experiment.Load(is.FilePath); b != nil {
			open = append(open, experiment.Open{Slug: is.Slug, Source: b.Source})
		}
	}
	stop := map[string]bool{"issue-cli": true, strings.ToLower(ctx.Project.Slug): true}
	if all, err := tracker.LoadIssues(ctx.Project.IssueDir); err == nil {
		for _, is := range all {
			if is.System != "" {
				stop[strings.ToLower(strings.ReplaceAll(is.System, " ", "-"))] = true
			}
		}
	}
	patterns, singles := experiment.Candidates(entries, open, stop, *minFlag, ctx.now())
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, map[string]any{"patterns": nonNil(patterns), "singles": nonNil(singles)})
	}
	w := ctx.Stdout
	if len(patterns)+len(singles) == 0 {
		fmt.Fprintf(w, "No Workflow findings in %d retros to propose from.\n", len(entries))
		return nil
	}
	fmt.Fprintf(w, "== Experiment candidates (%d retros) ==\n", len(entries))
	if len(patterns) > 0 {
		fmt.Fprintf(w, "\nPatterns (a term in the Workflow findings of %d+ issues):\n", *minFlag)
		for _, c := range patterns {
			fmt.Fprintf(w, "  %s — %d issues: %s\n", c.Term, len(c.Issues), strings.Join(c.Issues, ", "))
			printCandidateTail(w, c)
		}
	}
	if len(singles) > 0 {
		fmt.Fprintln(w, "\nSingle findings (last 30 days):")
		for i, c := range singles {
			if i == 10 && !*allFlag {
				fmt.Fprintf(w, "  … %d more (--all)\n", len(singles)-10)
				break
			}
			fmt.Fprintf(w, "  %s\n", c.Issues[0])
			printCandidateTail(w, c)
		}
	}
	fmt.Fprintln(w, "\nNext: propose one on the issue trail; the lead or the owner files the issue (at idea is fine), then")
	fmt.Fprintln(w, "  issue-cli experiment init <slug> --hypothesis \"...\" --target <metric>:<up|down>:<threshold> --source <retro>")
	return nil
}

func printCandidateTail(w io.Writer, c experiment.Candidate) {
	fmt.Fprintf(w, "      e.g. %s\n", truncateRunes(c.Sample, 160))
	fmt.Fprintf(w, "      retros: %s\n", strings.Join(c.Retros, " "))
	if c.Experiment != "" {
		fmt.Fprintf(w, "      already an experiment: %s\n", c.Experiment)
	}
}

func nonNil(c []experiment.Candidate) []experiment.Candidate {
	if c == nil {
		return []experiment.Candidate{}
	}
	return c
}
