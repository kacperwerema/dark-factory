package main

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var replaceCommand = &Command{
	Name:      "replace",
	ShortHelp: "Replace content of an existing section, or one line of it",
	LongHelp: `Replace the body of an existing top-level section, or one line of it.

Whole section:
  issue-cli replace <slug> --section "Design" --body "updated approach"
  issue-cli replace <slug> --section "Design" --body-file design.md
  cat design.md | issue-cli replace <slug> --section "Design" --body-file -

--body-file <path> (or - for stdin) reads the new content as raw bytes, as
append does, which avoids shell mangling of backticks and parentheses.
A new body with no checkbox of its own is text for a checklist section: the
old section's boxes stay (ticks and ids kept) above its first ### heading,
and the output names them. Old boxes under ### headings can't be placed, so
that is refused, nothing written. To add text only, use append --section.
A new body that lacks a ### heading, or a checkbox the old section had, is
still written, with a warning naming each dropped heading, and each dropped
box by its old id and text with the check-add line that puts one back
(a later transition --check <id> would name a box that is gone).
Under ## Test Plan the workflow's own boxes keep their ids: a new body that
drops one or gives it another id is refused with the ids, nothing written.

A section that is in the issue twice is refused (--force takes the first copy
only). --drop-copies keeps the first and deletes the others of its level under
the same heading, naming each; with a body the kept one gets it:
  issue-cli replace <slug> --section "Design" --drop-copies
  issue-cli replace <slug> --section "Design" --drop-copies --body-file design.md

A heading in the body at the section's level or above (## or # under a ##
section; outside fenced code) would end the section there and leave new
sections after it, so it is refused with each line and its ### form, nothing
written. Deeper headings stay inside the section. append --section refuses
the same.

Delete a section, heading and text (a stray one, say):
  issue-cli replace <slug> --section "Voice" --delete-section
--force deletes the first of two copies; ticked owner boxes and the
workflow's Test Plan boxes are refused as for a replace.

One line, by number or by a regexp that matches exactly one line:
  issue-cli replace <slug> --section "Design" --line 14 --text "new line"
  issue-cli replace <slug> --section "Design" --match "^- Risk:" --text "- Risk: none"

--line is the line's number in the issue file, as cat -n or an editor shows
it. When the line can't be chosen, the error lists the section with those
numbers.
To change a checkbox's text, use: issue-cli check-edit <slug> <id> --text "...";
to untick or drop one, issue-cli uncheck / check-remove <slug> <id>. Rewriting
a section's boxes renumbers the ids after a removed one, and Proves: trailers
that name them stop pointing at the right box.`,
	Run: runReplace,
}

func init() {
	registerCommand(replaceCommand)
}

func runReplace(ctx *Context, args []string) error {
	slug, rest, err := issueSlug(ctx, args, "replace")
	if err != nil {
		return err
	}
	fs := newFlagSet("replace", ctx)
	bodyFlag := fs.String("body", "", "new section content")
	textFlag := fs.String("text", "", "alias for --body")
	bodyFileFlag := fs.String("body-file", "", "read the new content from file (or - for stdin); avoids shell mangling")
	sectionFlag := fs.String("section", "", "section name to replace")
	forceFlag := fs.Bool("force", false, "force replace even when section is absent")
	lineFlag := fs.Int("line", 0, "replace only this line of the section, by its line number in the issue file")
	matchFlag := fs.String("match", "", "replace only the one line this regexp matches")
	dropCopiesFlag := fs.Bool("drop-copies", false, "keep the first copy of a doubled section and delete the others")
	deleteFlag := fs.Bool("delete-section", false, "delete the section, heading and text")
	if err := parseFlags(ctx, fs, rest); err != nil {
		return err
	}
	if *deleteFlag {
		for _, f := range []string{"body", "text", "body-file", "line", "match", "drop-copies"} {
			if flagWasSet(fs, f) {
				return &usageError{msg: "replace --delete-section takes no --" + f + ": it deletes the whole section, heading and text"}
			}
		}
		if strings.TrimSpace(*sectionFlag) == "" {
			return &usageError{msg: fmt.Sprintf("replace --delete-section requires --section\n\nExample:\n  issue-cli replace %s --section \"Voice\" --delete-section", slug)}
		}
		return deleteSection(ctx, slug, *sectionFlag, *forceFlag)
	}
	inline := normalizeEscapedText(*bodyFlag)
	if inline == "" {
		inline = normalizeEscapedText(*textFlag)
	}
	inlineSet := flagWasSet(fs, "body") || flagWasSet(fs, "text")
	text, err := resolveBodyInput(ctx, inline, inlineSet, *bodyFileFlag, flagWasSet(fs, "body-file"))
	if err != nil {
		return err
	}
	section := *sectionFlag
	force := *forceFlag
	if strings.TrimSpace(section) == "" {
		return fmt.Errorf("replace requires --section\n\nExample:\n  issue-cli replace %s --section \"Design\" --body \"updated approach\"", slug)
	}
	lineSet, matchSet := flagWasSet(fs, "line"), flagWasSet(fs, "match")
	if *dropCopiesFlag && (lineSet || matchSet || force) {
		return &usageError{msg: "replace --drop-copies takes no --line, --match or --force: it keeps the first copy of a section and deletes the others"}
	}
	keepText := *dropCopiesFlag && !inlineSet && !flagWasSet(fs, "body-file")
	if text == "" && !keepText {
		return fmt.Errorf("replace requires --body or --body-file\n\nExamples:\n  issue-cli replace %s --section \"Design\" --body \"updated approach\"\n  issue-cli replace %s --section \"Design\" --body-file design.md", slug, slug)
	}

	if lineSet || matchSet {
		return replaceLine(ctx, slug, section, text, *lineFlag, *matchFlag, lineSet, matchSet)
	}

	issue, _, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return err
	}

	guard := ownerTickGuard(ctx, issue)
	var dropped, droppedCopies []string
	var droppedBoxes, addedBoxes []tracker.CheckboxItem
	var testPlanShort, keptBoxes bool
	var before, after string
	_, _, err = tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
		if !keepText {
			if stray := tracker.StrayHeadings(text, tracker.SectionLevel(body, section)); stray != nil {
				return body, false, strayHeadingsError(issue.Slug, section, tracker.SectionLevel(body, section), stray)
			}
		}
		old, _ := tracker.SectionText(body, section)
		// A body with no box of its own is prose for a checklist section:
		// the old section's boxes stay after it (ids, ticks and N/A kept).
		// Boxes under a ### heading have no place a replace could tell, so
		// that case is refused below instead.
		text := text
		keptBoxes = false
		var nestedBoxes []string
		if mine, _ := tracker.BoxLines(text); !keepText && mine == nil {
			carry, nested := tracker.BoxLines(old)
			switch {
			case nested:
				nestedBoxes = carry
			case carry != nil:
				text = tracker.InsertAboveSubheadings(text, strings.Join(carry, "\n"))
				keptBoxes = true
			}
		}
		var next string
		var ok bool
		var err error
		if *dropCopiesFlag {
			newText := &text
			if keepText {
				newText = nil
			}
			next, droppedCopies, err = tracker.DropSectionCopies(body, section, newText)
			ok = err == nil
		} else {
			next, ok, err = tracker.ReplaceIssueBodySection(body, section, text, force)
		}
		before, after = body, next
		if err == nil && ok {
			err = guard(body, next)
		}
		if err == nil && ok && !keepText {
			err = keepTestPlanBoxes(ctx, issue, section, body, next)
		}
		if err == nil && ok && nestedBoxes != nil {
			err = nestedBoxesError(issue.Slug, section, nestedBoxes)
		}
		if !keepText {
			dropped = droppedSubheadings(old, text)
		}
		if err == nil && ok {
			droppedBoxes = droppedCheckboxes(body, next, section)
			addedBoxes = droppedCheckboxes(next, body, section)
		}
		if strings.EqualFold(strings.TrimSpace(strings.TrimLeft(section, "# ")), "Test Plan") {
			auto, manual := tracker.HasTestPlan(next)
			testPlanShort = !auto || !manual
		}
		return next, ok, err
	})
	if err != nil {
		return writeErr("failed to replace", err)
	}
	fmt.Fprintf(ctx.Stdout, "✓ Replaced section %q in %s\n", section, issue.Slug)
	for _, c := range droppedCopies {
		fmt.Fprintf(ctx.Stdout, "  dropped: %s\n", c)
	}
	if len(dropped) > 0 {
		fmt.Fprintf(ctx.Stdout, "⚠ the new body drops %s, which the old section had\n", strings.Join(dropped, ", "))
		if testPlanShort {
			fmt.Fprintln(ctx.Stdout, "  has_test_plan needs `### Automated` and `### Manual` under ## Test Plan: put them back before the next transition")
		}
	}
	printDroppedBoxes(ctx, issue.Slug, section, droppedBoxes, len(addedBoxes) > 0)
	if keptBoxes {
		printKeptBoxes(ctx, issue.Slug, section, after)
	}
	printDesignEditPreview(ctx.Stdout, ctx, issue, before, after)
	return nil
}

// droppedCheckboxes lists each box of section in before that the section in
// after no longer holds, in before's order. Boxes match by text (whitespace
// and case folded), each new box standing in for one old one, so a reworded
// box counts as dropped and a re-ticked or moved one doesn't.
func droppedCheckboxes(before, after, section string) []tracker.CheckboxItem {
	name := strings.TrimSpace(strings.TrimLeft(section, "# "))
	key := func(text string) string { return strings.ToLower(strings.Join(strings.Fields(text), " ")) }
	have := map[string]int{}
	for _, it := range tracker.ListCheckboxes(after) {
		if strings.EqualFold(it.Section, name) {
			have[key(it.Text)]++
		}
	}
	var dropped []tracker.CheckboxItem
	for _, it := range tracker.ListCheckboxes(before) {
		if !strings.EqualFold(it.Section, name) {
			continue
		}
		if k := key(it.Text); have[k] > 0 {
			have[k]--
		} else {
			dropped = append(dropped, it)
		}
	}
	return dropped
}

// nestedBoxesError refuses a body with no box of its own over a section
// whose boxes sit under ### headings: kept at the body's top they would leave
// their heading, dropped the gate that wants them would refuse later.
func nestedBoxesError(slug, section string, boxes []string) error {
	name := strings.TrimSpace(strings.TrimLeft(section, "# "))
	return fmt.Errorf("the new body has no box of its own, and the old ## %s has boxes under its ### headings, so replace can't tell where they go and nothing changed:\n%s\n\nWrite them in the body under their headings, as they are, to keep their ids.\nTo add text only: issue-cli append %s --section %s --body '<text>'\nOne should go: issue-cli check-remove %s <id>",
		name, strings.Join(boxes, "\n"), shell.Quote(slug), shell.Quote(name), shell.Quote(slug))
}

// printKeptBoxes says which boxes of section a prose-only body kept, and how
// to drop one that should go.
func printKeptBoxes(ctx *Context, slug, section, body string) {
	name := strings.TrimSpace(strings.TrimLeft(section, "# "))
	var ids []string
	for _, it := range tracker.ListCheckboxes(body) {
		if strings.EqualFold(it.Section, name) {
			ids = append(ids, it.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	what := fmt.Sprintf("the %d boxes", len(ids))
	if len(ids) == 1 {
		what = "the box"
	}
	fmt.Fprintf(ctx.Stdout, "  kept %s the old section had (the body has none of its own): %s\n", what, strings.Join(ids, " "))
	fmt.Fprintf(ctx.Stdout, "  one should go? issue-cli check-remove %s <id>; to rewrite the boxes, write them in the body\n", shell.Quote(slug))
}

// printDroppedBoxes warns about the boxes a replace dropped: each by its old
// id, and the check-add line that puts one back. With boxes the old section
// lacked too (added), a dropped one may only be reworded: check-edit does that
// and keeps its id.
func printDroppedBoxes(ctx *Context, slug, section string, boxes []tracker.CheckboxItem, added bool) {
	if len(boxes) == 0 {
		return
	}
	ids := make([]string, len(boxes))
	for i, b := range boxes {
		ids[i] = b.ID
	}
	noun, verb := "boxes", "name them"
	if len(boxes) == 1 {
		noun, verb = "box", "names it"
	}
	fmt.Fprintf(ctx.Stdout, "⚠ the new body drops %d %s the old section had; %s no longer %s:\n", len(boxes), noun, strings.Join(ids, " "), verb)
	for _, b := range boxes {
		tick := " "
		if b.Checked {
			tick = "x"
		}
		fmt.Fprintf(ctx.Stdout, "  %s [%s] %s\n", b.ID, tick, b.Label())
	}
	name := strings.TrimSpace(strings.TrimLeft(section, "# "))
	fmt.Fprintf(ctx.Stdout, "  put one back: issue-cli check-add %s --section %s --text '<text>'\n", shell.Quote(slug), shell.Quote(name))
	if added {
		fmt.Fprintf(ctx.Stdout, "  only a box's text changed? next time, to keep its id: issue-cli check-edit %s %s --text '<new text>'\n", shell.Quote(slug), boxes[0].ID)
	}
}

// droppedSubheadings lists each "### " heading of old that new lacks, in
// old's order, compared without case; headings inside fenced code don't count.
func droppedSubheadings(old, new string) []string {
	have := map[string]bool{}
	for _, h := range subheadings(new) {
		have[strings.ToLower(h)] = true
	}
	var dropped []string
	for _, h := range subheadings(old) {
		if key := strings.ToLower(h); !have[key] {
			have[key] = true
			dropped = append(dropped, "`"+h+"`")
		}
	}
	return dropped
}

// subheadings returns the "### " heading lines of text, trimmed, outside
// fenced code.
func subheadings(text string) []string {
	var out []string
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fenced = !fenced
			continue
		}
		if !fenced && strings.HasPrefix(trimmed, "### ") {
			out = append(out, strings.Join(strings.Fields(trimmed), " "))
		}
	}
	return out
}

// replaceLine is replace --line / --match: one line of the section.
func replaceLine(ctx *Context, slug, section, text string, line int, match string, lineSet, matchSet bool) error {
	if lineSet && matchSet {
		return &usageError{msg: "replace takes --line or --match, not both"}
	}
	var re *regexp.Regexp
	if matchSet {
		var err error
		if re, err = regexp.Compile(match); err != nil {
			return &usageError{msg: fmt.Sprintf("--match is not a valid regexp: %v", err)}
		}
	}
	issue, _, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return err
	}
	var old, before, after string
	guard := ownerTickGuard(ctx, issue)
	_, _, err = tracker.UpdateIssueBodyAt(issue.FilePath, func(body string, first int) (string, bool, error) {
		next, was, err := tracker.ReplaceSectionLine(body, section, first, line, re, text)
		if err != nil {
			return body, false, err
		}
		old, before, after = was, body, next
		return next, next != body, guard(body, next)
	})
	if err != nil {
		return writeErr("failed to replace", err)
	}
	fmt.Fprintf(ctx.Stdout, "✓ Replaced a line of section %q in %s\n", section, issue.Slug)
	fmt.Fprintf(ctx.Stdout, "  was: %s\n", old)
	fmt.Fprintf(ctx.Stdout, "  now: %s\n", text)
	printDesignEditPreview(ctx.Stdout, ctx, issue, before, after)
	return nil
}
