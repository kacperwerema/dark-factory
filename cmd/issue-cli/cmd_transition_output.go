package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

func buildTransitionOutput(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, from, to string, result tracker.TransitionResult) transitionOutput {
	next, nextOptional, optionals := defaultNextStep(wf, issue.Status)

	guidance := []string{}
	if prompt := strings.TrimSpace(wf.StatusPrompt(issue.Status)); prompt != "" {
		guidance = append(guidance, prompt)
	}
	guidance = append(guidance, result.InjectedPrompts...)
	if line := criteriaGuidance(wf, issue, issue.Status); line != "" {
		guidance = append(guidance, line)
	}

	statusOptional := false
	if s := wf.GetStatus(issue.Status); s != nil {
		statusOptional = s.Optional
	}
	var nextRequires, nextSideEffects []string
	var nextCommand, nextNote string
	if next != "" {
		guidance = append(guidance, wf.EntryPrompts(issue.Status, next)...)
		nextRequires, nextSideEffects = issueTransitionContract(wf, issue, issue.Status, next)
		nextCommand, nextNote = nextStepCommand(wf, issue.Slug, issue.Status, next)
	}
	checklist := collectChecklist(issue.BodyRaw, boxOwners(ctx, issue))
	ownerChecks := ""
	for _, it := range checklist {
		if it.Owner != "" && !it.Checked {
			ownerChecks = ownerChecksURL(ctx.Project, issue)
		}
	}
	return transitionOutput{
		From:                 from,
		To:                   to,
		Status:               issue.Status,
		StatusOptional:       statusOptional,
		Done:                 next == "" && !statusOptional,
		Slug:                 issue.Slug,
		File:                 issue.FilePath,
		SideEffects:          transitionSideEffects(result),
		Checklist:            checklist,
		OwnerChecks:          ownerChecks,
		BodyChanged:          result.BodyChanged,
		CommentsChanged:      false,
		Type:                 wf.ActiveType,
		TypePath:             typePath(wf),
		NextStatus:           next,
		NextStatusOptional:   nextOptional,
		OptionalNextStatuses: optionals,
		NextRequires:         nextRequires,
		NextSideEffects:      nextSideEffects,
		NextCommand:          nextCommand,
		NextCommandNote:      nextNote,
		nextBoxes:            nextMoveBoxes(wf, issue, next, boxOwners(ctx, issue)),
		Guidance:             guidance,
	}
}

// defaultNextStep picks the status to suggest after status: the next required
// one, else the first remaining optional one (allOptional), plus the optional
// side-paths. Side statuses (parked) are dropped when nothing required is
// left, so a finished issue gets no next step.
func defaultNextStep(wf *tracker.WorkflowConfig, status string) (next string, allOptional bool, optionals []string) {
	required, optionals := wf.DefaultNextStatus(status)
	if required != "" {
		return required, false, optionals
	}
	var onPath []string
	for _, o := range optionals {
		if !wf.IsSideStatus(o) {
			onPath = append(onPath, o)
		}
	}
	if len(onPath) == 0 {
		return "", false, nil
	}
	return onPath[0], true, onPath[1:]
}

func transitionSideEffects(result tracker.TransitionResult) []string {
	var effects []string
	if result.Update.Assignee != nil {
		if *result.Update.Assignee == "" {
			effects = append(effects, "assignee cleared")
		} else {
			effects = append(effects, fmt.Sprintf("assignee set to %q", *result.Update.Assignee))
		}
	}
	if result.ClearedApproval {
		effects = append(effects, "approval consumed")
	}
	if result.PromotedApproval != "" {
		effects = append(effects, fmt.Sprintf("queued approval for %q is now active — run issue-cli start to continue", result.PromotedApproval))
	}
	sections := sectionEffects(result)
	effects = append(effects, sections...)
	if result.BodyAppended && len(sections) == 0 {
		effects = append(effects, "workflow content appended to issue body")
	} else if result.BodyChanged && !result.BodyAppended {
		effects = append(effects, "issue body updated")
	}
	if len(result.InjectedPrompts) > 0 {
		effects = append(effects, fmt.Sprintf("%d entry guidance prompt(s) injected", len(result.InjectedPrompts)))
	}
	return effects
}

// sectionEffects names each gate section a transition created or topped up
// with missing boxes, so an agent sees which checklist it now has to work.
func sectionEffects(result tracker.TransitionResult) []string {
	var out []string
	for _, sec := range result.Sections {
		switch {
		case sec.Created:
			out = append(out, fmt.Sprintf("## %s appended", sec.Title))
		case sec.BoxesAdded > 0:
			out = append(out, fmt.Sprintf("## %s existed — added %s", sec.Title, missingBoxes(sec.BoxesAdded)))
		case sec.StartersSkipped > 0:
			out = append(out, fmt.Sprintf("## %s existed with its own boxes — kept them, left out the %d starter box(es)", sec.Title, sec.StartersSkipped))
		}
	}
	return out
}

// sectionDryRunEffects rewrites the static "appends ## X section" side
// effect for each section the issue already has: the transition adds only
// the boxes it lacks, or leaves it as is.
func sectionDryRunEffects(wf *tracker.WorkflowConfig, issue *tracker.Issue, from, to string, fields map[string]string, effects []string) []string {
	probe := *issue
	result := wf.ApplyTransitionWithFields(&probe, from, to, fields)
	for _, sec := range result.Sections {
		if sec.Created {
			continue
		}
		line := fmt.Sprintf("Side-effect: ## %s exists with all its boxes — left as is", sec.Title)
		if sec.BoxesAdded > 0 {
			line = fmt.Sprintf("Side-effect: ## %s exists — adds %s", sec.Title, missingBoxes(sec.BoxesAdded))
		}
		if sec.StartersSkipped > 0 {
			line = fmt.Sprintf("Side-effect: ## %s exists with its own boxes — kept, starter boxes left out", sec.Title)
		}
		static := fmt.Sprintf("Side-effect: appends ## %s section", sec.Title)
		for i, e := range effects {
			if e == static {
				effects[i] = line
			}
		}
	}
	return effects
}

func missingBoxes(n int) string {
	if n == 1 {
		return "1 missing box"
	}
	return fmt.Sprintf("%d missing boxes", n)
}

// collectChecklist is body's boxes for a transition's output; owner (when
// not nil) says why a box is the owner's (boxOwners).
func collectChecklist(body string, owner func(tracker.CheckboxItem) string) []transitionChecklistItem {
	var items []transitionChecklistItem
	for _, it := range tracker.ListCheckboxes(body) {
		item := transitionChecklistItem{
			Section: it.Section,
			Index:   it.Index,
			ID:      it.ID,
			Text:    it.Text,
			More:    it.More,
			Checked: it.Checked,
		}
		if owner != nil {
			item.Owner = owner(it)
		}
		items = append(items, item)
	}
	return items
}

func printTransitionResult(ctx *Context, output transitionOutput) error {
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, output)
	}
	fmt.Fprintln(ctx.Stdout, moveLine(output.From, output.To))
	ctx.Stdout.Write(output.preMove)
	fmt.Fprintf(ctx.Stdout, "file: %s\n", output.File)
	statusDisp := output.Status
	if output.StatusOptional {
		statusDisp += " (optional)"
	}
	if output.Type != "" {
		statusDisp += " | Type: " + output.Type
	}
	fmt.Fprintf(ctx.Stdout, "Status: %s\n", statusDisp)
	for _, effect := range output.SideEffects {
		fmt.Fprintf(ctx.Stdout, "✓ %s\n", capitalize(effect))
	}
	fmt.Fprintln(ctx.Stdout)

	printWorkflowNextStepsFromData(ctx.Stdout, output)
	return nil
}

func printWorkflowNextStepsFromData(w io.Writer, output transitionOutput) {
	printTransitionChecklist(w, output)
	printTransitionGuidance(w, output)
	if output.Done {
		fmt.Fprintln(w, "== Done ==")
		fmt.Fprintf(w, "  %s is the end of the workflow: nothing is left to do on this issue.\n", output.Status)
	}
	if output.NextStatus != "" {
		printTransitionNext(w, output)
	}
}

// printTransitionChecklist prints the == Checklist == block, by section,
// with the owner footer and the check hints.
func printTransitionChecklist(w io.Writer, output transitionOutput) {
	checklist, slug := output.Checklist, output.Slug
	if len(checklist) == 0 {
		return
	}
	checked := 0
	for _, item := range checklist {
		if item.Checked {
			checked++
		}
	}
	fmt.Fprintf(w, "== Checklist (%d/%d) ==\n", checked, len(checklist))
	const noSection = "\x00"
	lastSection := noSection
	hint := false
	for _, item := range checklist {
		if item.Section != lastSection {
			lastSection = item.Section
			header := item.Section
			if header == "" {
				header = "(no section)"
			}
			fmt.Fprintf(w, "## %s\n", header)
		}
		hint = printTransitionChecklistItem(w, item) || hint
	}
	if output.OwnerChecks != "" {
		fmt.Fprintln(w, ownerFooter(output.OwnerChecks))
	}
	if hint {
		fmt.Fprintf(w, "Tick done boxes by id, several at once: issue-cli check %s <id> [<id>...]\n", slug)
		fmt.Fprintf(w, "Box text wrong? issue-cli check-edit %s <id> --text \"...\" (untick: issue-cli uncheck %s <id>; drop, other ids stay: issue-cli check-remove %s <id>)\n", slug, slug, slug)
	}
	fmt.Fprintln(w)
}

// printTransitionChecklistItem prints one box; it reports whether the box
// is an open one the agent can tick by id.
func printTransitionChecklistItem(w io.Writer, item transitionChecklistItem) bool {
	mark := " "
	if item.Checked {
		mark = "x"
	}
	prefix := ""
	if item.Owner != "" {
		prefix = ownerMark
	}
	defer printBoxMore(w, item.More)
	if item.ID == "" {
		fmt.Fprintf(w, "  %d. [%s] %s%s\n", item.Index, mark, prefix, item.Text)
		return false
	}
	fmt.Fprintf(w, "  %s [%s] %s%s\n", item.ID, mark, prefix, tracker.StripCheckboxID(item.ID, item.Text))
	return !item.Checked && item.Owner == ""
}

// printTransitionGuidance prints the == Guidance == block.
func printTransitionGuidance(w io.Writer, output transitionOutput) {
	if len(output.Guidance) == 0 && output.YOLORule == "" {
		return
	}
	fmt.Fprintln(w, "== Guidance ==")
	for _, prompt := range output.Guidance {
		fmt.Fprintf(w, "- %s\n", prompt)
	}
	if output.YOLORule != "" {
		// The paragraph is in the briefing and start: one line here.
		fmt.Fprintf(w, "- %s\n", tracker.YOLORulePointer)
	}
	fmt.Fprintln(w)
}

// printTransitionNext prints the == Next == block: the next command, the
// next move's contract and the optional side-paths.
func printTransitionNext(w io.Writer, output transitionOutput) {
	slug := output.Slug
	fmt.Fprintln(w, "== Next ==")
	suffix := ""
	if output.NextStatusOptional {
		suffix = "   (optional — every remaining status is optional)"
	}
	cmd := output.NextCommand
	if cmd == "" {
		cmd = fmt.Sprintf("issue-cli transition %s --to %s", slug, shell.Quote(output.NextStatus))
	}
	fmt.Fprintf(w, "  %s%s\n", cmd, suffix)
	if strings.HasPrefix(cmd, "issue-cli transition ") {
		printCheckHint(w, output.nextBoxes, hasOpenBox(output.Checklist))
	}
	if output.NextCommandNote != "" {
		fmt.Fprintf(w, "  %s\n", output.NextCommandNote)
	}
	renderNextTransitionContract(w, output.NextRequires, output.NextSideEffects)
	if len(output.OptionalNextStatuses) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Optional side-paths:")
		for _, opt := range output.OptionalNextStatuses {
			fmt.Fprintf(w, "  issue-cli transition %s --to %s\n", slug, shell.Quote(opt))
		}
	}
}
