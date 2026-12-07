package main

import (
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// strayHeadingsError refuses a section body whose headings sit at the
// section's level or above: written, each would end the section there and
// leave a section of its own after it. It names each line, its form one level
// below the section, and the append that makes a section of its own.
func strayHeadingsError(slug, section string, level int, stray []tracker.StrayHeading) error {
	name := strings.TrimSpace(strings.TrimLeft(section, "# "))
	heading := strings.Repeat("#", level) + " " + name
	var b strings.Builder
	noun := "a heading"
	if len(stray) > 1 {
		noun = "headings"
	}
	fmt.Fprintf(&b, "the body has %s at the level of %s or above, which would end the section there and start new sections after it, so nothing changed:\n", noun, heading)
	for _, s := range stray {
		fmt.Fprintf(&b, "  line %d: %s  →  %s\n", s.Line, s.Heading, s.Demoted)
	}
	_, title, _ := strings.Cut(strings.TrimLeft(stray[0].Heading, "#"), " ")
	fmt.Fprintf(&b, "\nTo keep it inside %s, write it as %s.\n", heading, stray[0].Demoted)
	fmt.Fprintf(&b, "For a section of its own: issue-cli append %s --section %s --body '<text>'\n", shell.Quote(slug), shell.Quote(strings.TrimSpace(title)))
	fmt.Fprintf(&b, "A stray section from before: issue-cli replace %s --section '<name>' --delete-section", shell.Quote(slug))
	return fmt.Errorf("%s", b.String())
}

// deleteSection is replace --section X --delete-section: the section goes,
// heading and text, under the owner tick guard and the Test Plan box check.
func deleteSection(ctx *Context, slug, section string, force bool) error {
	issue, _, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return err
	}
	guard := ownerTickGuard(ctx, issue)
	var removed string
	var n int
	var droppedBoxes []tracker.CheckboxItem
	_, _, err = tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
		next, heading, count, err := tracker.DeleteSection(body, section, force)
		if err != nil {
			return body, false, err
		}
		if err := guard(body, next); err != nil {
			return body, false, err
		}
		if err := keepTestPlanBoxes(ctx, issue, section, body, next); err != nil {
			return body, false, err
		}
		removed, n = heading, count
		droppedBoxes = droppedCheckboxes(body, next, section)
		return next, true, nil
	})
	if err != nil {
		return writeErr("failed to delete section", err)
	}
	noun := "lines"
	if n == 1 {
		noun = "line"
	}
	name := strings.TrimSpace(strings.TrimLeft(section, "# "))
	fmt.Fprintf(ctx.Stdout, "✓ Deleted section %q from %s: %s and %d %s of text\n", name, issue.Slug, removed, n, noun)
	if len(droppedBoxes) > 0 {
		ids := make([]string, len(droppedBoxes))
		for i, b := range droppedBoxes {
			ids[i] = b.ID
		}
		fmt.Fprintf(ctx.Stdout, "⚠ its boxes went with it; %s no longer name a box\n", strings.Join(ids, " "))
	}
	return nil
}
