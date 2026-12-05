package main

import (
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// shipStatusRefusal is why ship refuses an issue that is not at the status
// its type lands from (WorkflowConfig.LandStatus), with the transition to
// make; no reason when it is there, or its path has no such status.
func shipStatusRefusal(ctx *Context, issue *tracker.Issue) (lines []string, reason string) {
	wf, err := issueWorkflow(ctx, issue)
	if err != nil || wf == nil {
		return nil, ""
	}
	land := wf.LandStatus()
	if land == "" || strings.EqualFold(strings.TrimSpace(issue.Status), land) {
		return nil, ""
	}
	typ := "issue"
	if issue.Type != "" {
		typ = issue.Type
	}
	at := fmt.Sprintf("ship: %s is at %s; its path (%s) lands from %s", issue.Slug, issue.Status, typ, land)
	// A status past the landing one, or off the path, leads there by no
	// forward transition.
	if next := wf.NextRequiredStatus(issue.Status); next != "" && wf.GetStatusIndex(issue.Status) < wf.GetStatusIndex(land) {
		lines = []string{
			fmt.Sprintf("%s, and the gate %s → %s still waits. Make that transition first, then each one up to %s:", at, issue.Status, next, land),
			"  " + tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli transition %s --to %s", issue.Slug, shell.Quote(next))),
		}
	} else {
		lines = []string{at + ", and no forward transition leads there: ask the lead."}
	}
	return lines, fmt.Sprintf("issue at %s, it ships from %s", issue.Status, land)
}

// shipByHandRefusal refuses --by-hand to a worker, and without a why.
func shipByHandRefusal(ctx *Context, issues []*tracker.Issue, why string) error {
	if me := guardWho(ctx, issues, "ship --by-hand"); me.Role == tracker.RoleWorker {
		return fmt.Errorf("workers don't land by hand: a worker's branch lands from its landing status, through the gates before it. Ask the lead on your issue trail:\n  %s",
			tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli comment %s \"question: land by hand, because …\"", valueOr(me.Slug, "<slug>"))))
	}
	if why == "" {
		return fmt.Errorf(`--by-hand needs a reason: --by-hand "<why the lead asked for it>"`)
	}
	return nil
}
