package main

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// epicTypeName is the type of work that groups other issues (workflow.yaml
// types: epic). An issue other issues name in parent: is an epic whatever its
// type says (tracker.IsEpic); one typed feature from before the epic type
// existed takes the epic path when it closes.
const epicTypeName = "epic"

// epicRetypeStatus is where a parent issue lands on the epic's path when it
// is retyped from another type: its own status when the epic path has it,
// the epic's first status while the issue is still at its own type's first,
// else the epic's last status before its end (in progress: the children are
// being built). "" when the project has no epic type.
func epicRetypeStatus(base *tracker.WorkflowConfig, issue *tracker.Issue) string {
	if base == nil || !base.HasTypes() {
		return ""
	}
	if _, ok := base.Types[epicTypeName]; !ok {
		return ""
	}
	epic := base.ForType(epicTypeName)
	if epic.GetStatusIndex(issue.Status) != -1 {
		return issue.Status
	}
	if strings.EqualFold(issue.Status, base.FirstStatus(issue.Type)) {
		return base.FirstStatus(epicTypeName)
	}
	return epic.MergeStatus()
}

// epicCloseShortcut lets a parent issue typed something else than epic (a
// feature from before the epic type) close in one transition: when to ends
// the epic's path and the issue's own path refuses the move, it checks the
// children and the epic's own boxes, refuses naming each open one (nothing
// changes), else retypes the issue to epic at its work status so the move
// runs on the epic's own rules (children_closed, its boxes and the owner's
// approval). It returns the issue and workflow the transition goes on with;
// a --dry-run works on the retyped copy in memory. Not a parent, or a move
// its own path allows: both come back as they were.
func epicCloseShortcut(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, issues []*tracker.Issue, a transitionArgs) (*tracker.Issue, *tracker.WorkflowConfig, error) {
	to, dry := a.to, a.dryRun
	if strings.EqualFold(issue.Type, epicTypeName) || wf.IsValidTransition(issue.Status, to) {
		return issue, wf, nil
	}
	children := tracker.EpicChildren(issues, issue.Slug)
	if len(children) == 0 {
		return issue, wf, nil
	}
	base := ctx.Project.LoadWorkflow()
	at := epicRetypeStatus(base, issue)
	if at == "" {
		return issue, wf, nil
	}
	epic := base.ForType(epicTypeName)
	if !epic.IsLastStatus(to) || epic.GetStatusIndex(to) == -1 {
		return issue, wf, nil
	}
	if at == to || !epic.IsValidTransition(at, to) {
		return issue, wf, nil
	}
	sort.Slice(children, func(i, j int) bool { return children[i].Slug < children[j].Slug })
	values := childrenClosedValues(epic, at, to)
	var states, open []string
	for _, c := range children {
		state := c.Slug + " (" + c.Status + ")"
		states = append(states, state)
		closed := ctx.Project.IssueClosed(c)
		if len(values) > 0 {
			closed = containsFold(values, c.Status)
		}
		if !closed {
			open = append(open, state)
		}
	}
	if len(open) > 0 {
		return nil, nil, fmt.Errorf("failed to transition: %s is the parent of %d issues and closes in one step only when every child is done or parked; still open: %s\n\nNothing was changed. Finish or park them first (issue-cli list --parent %s)",
			issue.Slug, len(children), strings.Join(open, ", "), issue.Slug)
	}
	retyped := *issue
	retyped.Type = epicTypeName
	retyped.Status = at
	if err := epicBoxesRefusal(ctx, epic, &retyped, a); err != nil {
		return nil, nil, err
	}
	from := issue.Type
	if from == "" {
		from = base.DefaultType
	}
	fmt.Fprintf(ctx.Stdout, "Epic: %s is the parent of %d issues, every one closed: %s\n", issue.Slug, len(children), strings.Join(states, ", "))
	if dry {
		fmt.Fprintf(ctx.Stdout, "Dry run: would retype it %s → %s at %q and close it on the epic's path\n", from, epicTypeName, at)
	} else {
		move := ""
		if at != issue.Status {
			move = at
		}
		if err := tracker.SetIssueType(issue.FilePath, epicTypeName, move); err != nil {
			return nil, nil, fmt.Errorf("failed to retype %s to epic: %w", issue.Slug, err)
		}
		fmt.Fprintf(ctx.Stdout, "✓ Type: %s → %s, status %s → %s: it closes on the epic's path\n", from, epicTypeName, issue.Status, at)
		reread, _, err := findIssueOrErr(ctx, issue.Slug)
		if err != nil {
			return nil, nil, err
		}
		retyped = *reread
	}
	ewf, err := issueWorkflow(ctx, &retyped)
	if err != nil {
		return nil, nil, err
	}
	return &retyped, ewf, nil
}

// epicBoxesRefusal is the epic edge's checkbox rule on epic, the retyped copy
// of a parent the one-step close has not written yet, with the call's --check
// boxes ticked in memory: a refusal comes before the retype. nil when the
// edge has no such rule or it passes.
func epicBoxesRefusal(ctx *Context, wf *tracker.WorkflowConfig, epic *tracker.Issue, a transitionArgs) error {
	t := wf.ResolveTransition(epic.Status, a.to)
	if t == nil {
		return nil
	}
	if len(a.checkIDs) > 0 {
		// tickTransitionBoxes prints these lines when it ticks.
		out, said := ctx.Stdout, &bytes.Buffer{}
		ctx.Stdout = said
		ticked, err := probeTicked(ctx, epic, a.checkIDs)
		ctx.Stdout = out
		if err != nil {
			fmt.Fprint(ctx.Stdout, said.String())
			return err
		}
		epic = ticked
	}
	for _, act := range t.Actions {
		if act.Type != "validate" || !tracker.IsAllCheckboxesRule(act.Rule) {
			continue
		}
		if err := wf.CheckValidateAction(act, epic); err != nil {
			return fmt.Errorf("failed to transition: %s closes in one step only when its own boxes are done: %w\n\nNothing was changed. A box check refuses (a criterion the proof gate covers) can be ticked once it is an epic: issue-cli set-type %s %s", epic.Slug, err, epic.Slug, epicTypeName)
		}
	}
	return nil
}

// childrenClosedValues is the statuses the epic's children_closed rule on
// from → to accepts, or nil when it names none (or has no such rule).
func childrenClosedValues(epic *tracker.WorkflowConfig, from, to string) []string {
	t := epic.ResolveTransition(from, to)
	if t == nil {
		return nil
	}
	for _, a := range t.Actions {
		if a.Type == "validate" && strings.TrimSpace(a.Rule) == "children_closed" {
			return a.Values
		}
	}
	return nil
}
