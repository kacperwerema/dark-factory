package main

import (
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// testPlanSection is the section whose template boxes a replace keeps.
const testPlanSection = "Test Plan"

// keepTestPlanBoxes refuses a replace of ## Test Plan that would take a box
// the workflow's append_section put there away from its id: the checks of
// later steps (check, transition --check, a session's step ids) name it. A
// ticked or unticked box and one with an N/A reason is the same box; a box
// reworded with check-edit is no template box any more.
func keepTestPlanBoxes(ctx *Context, issue *tracker.Issue, section, before, after string) error {
	if !strings.EqualFold(strings.TrimSpace(strings.TrimLeft(section, "# ")), testPlanSection) {
		return nil
	}
	wf := ctx.Project.LoadWorkflowForIssue(issue)
	if wf == nil {
		return nil
	}
	template := wf.SectionBoxes(testPlanSection)
	text := func(it tracker.CheckboxItem) string { return strings.TrimSpace(tracker.WithoutNA(it.Text)) }
	var now []tracker.CheckboxItem
	byID := map[string]string{}
	for _, it := range tracker.ListCheckboxes(after) {
		if strings.EqualFold(it.Section, testPlanSection) {
			now = append(now, it)
			byID[it.ID] = text(it)
		}
	}
	// Only a text's first box counts: in a doubled section the copy's boxes
	// are the ones --drop-copies is there to delete.
	seen := map[string]bool{}
	var ids, lines []string
	for _, it := range tracker.ListCheckboxes(before) {
		if !strings.EqualFold(it.Section, testPlanSection) || it.ID == "" || seen[text(it)] {
			continue
		}
		seen[text(it)] = true
		if byID[it.ID] == text(it) {
			continue
		}
		if !template[text(it)] && !template[strings.TrimSpace(it.Text)] {
			continue
		}
		what := "dropped"
		for _, n := range now {
			if text(n) == text(it) {
				what = "would become " + n.ID
				break
			}
		}
		ids = append(ids, it.ID)
		lines = append(lines, fmt.Sprintf("  %s (%s) %s", it.ID, what, it.Label()))
	}
	if len(ids) == 0 {
		return nil
	}
	slug := shell.Quote(issue.Slug)
	return fmt.Errorf("the new body takes the id from %s, boxes the workflow put under ## %s, and nothing changed:\n%s\n\nKeep each with its text, in this order, above any box you add (text and ### headings go anywhere; a removed box's \"<!-- removed …\" line keeps its slot).\nReword one, its id stays: issue-cli check-edit %s %s --text '<text>'\nDrop one, the others keep theirs: issue-cli check-remove %s %s\nAdd one after them: issue-cli check-add %s --section %s --text '<text>'",
		strings.Join(ids, " "), testPlanSection, strings.Join(lines, "\n"), slug, ids[0], slug, ids[0], slug, shell.Quote(testPlanSection))
}
