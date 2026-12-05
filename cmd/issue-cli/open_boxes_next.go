package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// openBoxesNext is what still holds the issue's next move: the open boxes
// its checkbox gates wait on (the agent's to tick, and the owner's apart),
// every other unmet requirement, and the transition that ticks the agent's
// boxes and moves. It ticks nothing. ok is false when the issue has no next
// status or its workflow can't be read.
type openBoxesNext struct {
	Status, To string
	Boxes      []tracker.CheckboxItem
	Owner      []tracker.CheckboxItem
	Also       []transitionProblem
	Cmd        string
}

func nextMoveOf(ctx *Context, slug string) (n openBoxesNext, ok bool) {
	issue, _, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return n, false
	}
	base, err := issueWorkflow(ctx, issue)
	if err != nil || base == nil {
		return n, false
	}
	n.Status, n.To = issue.Status, base.NextRequiredStatus(issue.Status)
	if n.To == "" {
		return n, false
	}
	t := base.ResolveTransition(issue.Status, n.To)
	if t == nil {
		return n, false
	}
	guard := ownerTickGuard(ctx, issue)
	seen := map[int]bool{}
	for _, a := range t.Actions {
		if a.Type != "validate" {
			continue
		}
		for _, it := range tracker.RuleOpenBoxes(a.Rule, issue.BodyRaw) {
			if seen[it.Line] {
				continue
			}
			seen[it.Line] = true
			switch {
			case guard(issue.BodyRaw, tracker.CheckLines(issue.BodyRaw, []int{it.Line})) != nil,
				tracker.IsOwnerBox(it), base.ProofRequired(issue) && tracker.IsCriteriaSection(it.Section):
				n.Owner = append(n.Owner, it)
			default:
				n.Boxes = append(n.Boxes, it)
			}
		}
	}
	problems, _ := refusalProblems(ctx, base, issue, n.To, nil)
	for _, p := range problems {
		if len(p.boxes) == 0 {
			n.Also = append(n.Also, p)
		}
	}
	cmd := fmt.Sprintf("issue-cli transition %s --to %s", issue.Slug, shell.Quote(n.To))
	if ids := boxIDs(n.Boxes); len(ids) > 0 {
		cmd += " --check " + strings.Join(ids, " ")
	}
	n.Cmd = tracker.InjectProject(ctx.Project, cmd)
	return n, true
}

// boxIDs are the ids of items that have one.
func boxIDs(items []tracker.CheckboxItem) []string {
	var ids []string
	for _, it := range items {
		if it.ID != "" {
			ids = append(ids, it.ID)
		}
	}
	return ids
}

// printOpenBoxesAfterShip is ship's closing block: the boxes (with their
// text), what else the move waits on, then the transition as the last line.
func printOpenBoxesAfterShip(ctx *Context, w io.Writer, slug string, red bool) {
	n, ok := nextMoveOf(ctx, slug)
	if !ok {
		return
	}
	if red {
		fmt.Fprintln(w, "The check after landing is red: fix forward first, then tick and move.")
	}
	if len(n.Boxes) > 0 {
		fmt.Fprintf(w, "Open boxes before %s → %s (nothing is ticked for you: tick what is true):\n", n.Status, n.To)
		for _, it := range n.Boxes {
			fmt.Fprintf(w, "  %s [ ] %s\n", it.ID, truncateRunes(it.Text, 110))
		}
	}
	printOthers(w, n)
	fmt.Fprintf(w, "The issue is still at %s; next: %s\n", n.Status, n.Cmd)
}

// printOthers names the owner's boxes and the other unmet requirements.
func printOthers(w io.Writer, n openBoxesNext) {
	if ids := boxIDs(n.Owner); len(ids) > 0 {
		fmt.Fprintf(w, "The owner's or proof's, not yours to tick: %s\n", strings.Join(ids, " "))
	}
	for _, p := range n.Also {
		fmt.Fprintf(w, "Also unmet: %s\n", truncateRunes(p.Requirement, 160))
	}
}

// printOpenBoxesAfterReport is the same for a report issue's report: comment,
// in two last lines, as workers read comment through tail -2.
func printOpenBoxesAfterReport(ctx *Context, issue *tracker.Issue, text string) {
	wf, err := issueWorkflow(ctx, issue)
	if err != nil || wf == nil || wf.ActiveType != "report" || !strings.HasPrefix(strings.TrimSpace(text), "report:") {
		return
	}
	n, ok := nextMoveOf(ctx, issue.Slug)
	if !ok || len(n.Boxes) == 0 {
		return
	}
	printOthers(ctx.Stdout, n)
	fmt.Fprintf(ctx.Stdout, "The issue is still at %s; open boxes before %s: %s (tick what is true)\n", n.Status, n.To, strings.Join(boxIDs(n.Boxes), " "))
	fmt.Fprintf(ctx.Stdout, "Next: %s\n", n.Cmd)
}
