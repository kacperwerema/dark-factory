package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var checkRemoveCommand = &Command{
	Name:      "check-remove",
	ShortHelp: "Remove checkboxes by id; the other boxes keep their ids",
	LongHelp: `Remove boxes, addressed by their ids from 'issue-cli checklist'. Each one
becomes a hidden line ("<!-- removed AC6: <text> -->") that keeps its slot,
so every other box keeps its id: after removing AC6, AC7 is still AC7, and
the Proves: trailers that name it still prove it. A removed id is never
reused (issue-cli check-add appends a box with the next id). Several ids
in one call are all-or-nothing.

Examples:
  issue-cli check-remove <slug> AC6
  issue-cli check-remove <slug> AC6 AC7

It refuses a box the workflow put in a section a gate waits on (Design,
Implementation, ...): tick it, or say why it doesn't apply with
issue-cli check <slug> <id> --na "<reason>" (named forms: issue-cli check
--help). A copy of such a box (the same text twice in the section, as an
appended body that repeats the template writes it) can go while another
copy stays; naming every copy is refused. An agent can't
remove the owner's boxes (see issue-cli uncheck --help). Links that proved a
removed criterion are listed; prove --list shows them as strays.`,
	Run: runCheckRemove,
}

func init() {
	registerCommand(checkRemoveCommand)
}

func runCheckRemove(ctx *Context, args []string) error {
	slug, rest, err := issueSlug(ctx, args, "check-remove")
	if err != nil {
		return err
	}
	fs := newFlagSet("check-remove", ctx)
	if err := parseFlagsArgs(ctx, fs, rest, minArgs(1, &usageError{msg: fmt.Sprintf("check-remove needs box ids (see issue-cli checklist %s)\n\nExample:\n  issue-cli check-remove %s AC6", slug, slug)})); err != nil {
		return err
	}
	issue, _, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return err
	}
	_, targets, err := tracker.RemoveBoxes(issue.BodyRaw, fs.Args())
	if err != nil {
		return fmt.Errorf("%w\n\nNothing was removed. Run: issue-cli checklist %s", err, issue.Slug)
	}
	copies := tracker.BoxCopies(issue.BodyRaw)
	if err := refuseGateBoxes(ctx, issue, targets, copies); err != nil {
		return err
	}
	report := boxProofReport(ctx, issue)
	if err := refuseOwnerBoxes(ctx, issue, report, fs.Args(), "remove"); err != nil {
		return err
	}

	var removed []tracker.CheckboxItem
	newBody, _, err := tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
		next, r, err := tracker.RemoveBoxes(body, fs.Args())
		if err != nil {
			return body, false, err
		}
		removed = r
		return next, next != body, nil
	})
	if err != nil {
		return fmt.Errorf("%w\n\nRun: issue-cli checklist %s", err, issue.Slug)
	}
	for _, it := range removed {
		fmt.Fprintf(ctx.Stdout, "✓ Removed: %s\n", checkboxLabel(it))
		if kept := survivingCopies(copies[it.ID], removed); len(kept) > 0 {
			fmt.Fprintf(ctx.Stdout, "  It was a copy of %s, which stays.\n", idList(kept))
		}
		if c, ok := report.criterion(it.ID); ok && len(c.Links) > 0 {
			var links []string
			for _, l := range c.Links {
				links = append(links, string(l.Kind)+" "+l.Ref)
			}
			fmt.Fprintf(ctx.Stdout, "  Its links no longer prove anything: %s (issue-cli prove %s --list)\n", strings.Join(links, ", "), issue.Slug)
		}
	}
	fmt.Fprintln(ctx.Stdout, "  The other boxes keep their ids.")
	total, checked := tracker.CountCheckboxes(newBody)
	fmt.Fprintf(ctx.Stdout, "  Progress: %d/%d\n", checked, total)
	fmt.Fprintf(ctx.Stdout, "file: %s\n", issue.FilePath)
	return nil
}

// survivingCopies is the copies a removal leaves in place: those not
// among removed.
func survivingCopies(copies, removed []tracker.CheckboxItem) []tracker.CheckboxItem {
	var out []tracker.CheckboxItem
	for _, c := range copies {
		gone := false
		for _, r := range removed {
			gone = gone || r.Line == c.Line
		}
		if !gone {
			out = append(out, c)
		}
	}
	return out
}

// idList joins the boxes' ids: "D1", "D1 and D3", "D1, D3 and D8".
func idList(items []tracker.CheckboxItem) string {
	var ids []string
	for _, it := range items {
		ids = append(ids, it.ID)
	}
	if len(ids) < 2 {
		return strings.Join(ids, "")
	}
	return strings.Join(ids[:len(ids)-1], ", ") + " and " + ids[len(ids)-1]
}

// refuseGateBoxes refuses removing a box the workflow writes into a section
// a gate waits on: removing it would get round the gate. A copy of such a
// box (the same label twice in the section, as an appended body that
// repeats the template writes it) can go while another copy stays; naming
// every copy is refused with the call that removes only the later ones.
func refuseGateBoxes(ctx *Context, issue *tracker.Issue, targets []tracker.CheckboxItem, copies map[string][]tracker.CheckboxItem) error {
	wf := ctx.Project.LoadWorkflowForIssue(issue)
	var hit []tracker.CheckboxItem
	for _, it := range targets {
		if !wf.GatesSection(it.Section) || !wf.SectionBoxes(it.Section)[strings.TrimSpace(it.Text)] {
			continue
		}
		if len(copies[it.ID]) == 0 {
			hit = append(hit, it)
			continue
		}
		if len(survivingCopies(copies[it.ID], targets)) > 0 {
			continue // another copy stays, and with it the gate's box
		}
		group := append([]tracker.CheckboxItem{it}, copies[it.ID]...)
		sort.Slice(group, func(i, j int) bool { return group[i].Line < group[j].Line })
		if group[0].Line != it.Line {
			continue // reported with the first copy
		}
		var later []string
		for _, c := range group[1:] {
			later = append(later, c.ID)
		}
		return fmt.Errorf("%s are the same box twice (%s), the workflow's, in a section a gate waits on: removing every copy would take the gate's box away; nothing was removed.\n\nRemove only the copy:\n  issue-cli check-remove %s %s",
			idList(group), it.Label(), issue.Slug, strings.Join(later, " "))
	}
	if len(hit) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("these boxes are the workflow's, in a section a gate waits on; nothing was removed:")
	for _, it := range hit {
		fmt.Fprintf(&b, "\n  %s %s", it.ID, it.Label())
	}
	if tracker.NANoForm(hit[0].Section) {
		fmt.Fprintf(&b, "\n\nTick it plainly when it's done (shipping steps have no N/A form):\n  issue-cli check %s %s", issue.Slug, hit[0].ID)
		return fmt.Errorf("%s", b.String())
	}
	fmt.Fprintf(&b, "\n\nTick it when done, or say why it doesn't apply:\n  issue-cli check %s %s\n  issue-cli check %s %s --na \"no page changes\"\nThe N/A forms:\n%s",
		issue.Slug, hit[0].ID, issue.Slug, hit[0].ID, tracker.NAFormsHelp("  "))
	return fmt.Errorf("%s", b.String())
}
