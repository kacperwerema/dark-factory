package main

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var appendCommand = &Command{
	Name:      "append",
	ShortHelp: "Append content to issue body",
	LongHelp: `Append content to the issue body. With --section, append into an existing
section; if --body starts with a heading the issue has at that level (or a
shallower one), it auto-routes into that section. A deeper heading of the name
is a different section: "## X" on an issue with only "### X" starts a new one.
A sub-heading of the body that the section already has ("### Automated" into
a Test Plan with one) is not written twice: its lines go under it, and the
success line names it. An append that still leaves a heading twice warns.
A box line (- [ ] or - [x]) whose text the section already has as a box
is skipped and named, with the check call that ticks it.

Use --body-file <path> (or --body-file - for stdin) to supply the body as raw
bytes, which avoids shell mangling of backticks and parentheses in inline code.

To fix one line of a section instead of adding a correction paragraph, name
the line exactly with --replace: the one line that reads it (leading and
trailing spaces aside) becomes --body. No match, or several, is refused with
the section's numbered lines. (Same as issue-cli replace --match.) Text that
is only part of a line is refused too, naming that line and the call with the
whole line to send. To replace
a whole section, use issue-cli replace <slug> --section "<name>" --body-file <file>;
a bare --replace is refused with both commands named. --replace can't delete
a line, and it swaps one line for one line: an empty --body, or several lines
on either side, is refused with the replace --section call that can.

For screenshots use issue-cli attach <slug> <file> --section "<name>": it saves
the image where the viewer serves it and appends its link.

Examples:
  issue-cli append <slug> --section "Design" --body "- [ ] edge case covered"
  issue-cli append <slug> --body "## Test Plan\n\n### Automated\n- test 1"
  issue-cli append <slug> --section "Design" --body-file design.md
  issue-cli append <slug> --section "Design" --replace "- Risk: tbd" --body "- Risk: none"
  printf '%s' "- uses ` + "`Asteroid.NetRate`" + ` (workers × yield)" | issue-cli append <slug> --body-file -`,
	Run: runAppend,
}

func init() {
	registerCommand(appendCommand)
}

func runAppend(ctx *Context, args []string) error {
	slug, rest, err := issueSlug(ctx, args, "append")
	if err != nil {
		return err
	}
	fs := newFlagSet("append", ctx)
	bodyFlag := fs.String("body", "", "content to append")
	textFlag := fs.String("text", "", "alias for --body")
	bodyFileFlag := fs.String("body-file", "", "read body from file (or - for stdin); avoids shell mangling")
	sectionFlag := fs.String("section", "", "section name to append into")
	forceFlag := fs.Bool("force", false, "force append even when target section is missing")
	replaceFlag := fs.String("replace", "", "replace this one exact line of --section with --body instead of appending")
	if err := parseFlags(ctx, fs, rest); err != nil {
		if strings.HasPrefix(err.Error(), "flag needs an argument: --replace") {
			return bareReplaceError(slug, sectionArg(rest), err)
		}
		return err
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
	if flagWasSet(fs, "replace") {
		// A one-line body file ends in a newline; the swapped line doesn't.
		text = strings.TrimRight(text, "\r\n")
	}
	if text == "" && flagWasSet(fs, "replace") && strings.TrimSpace(*replaceFlag) != "" {
		return emptyReplaceError(ctx, slug, section, *replaceFlag)
	}
	if text == "" {
		return fmt.Errorf("append requires --body or --body-file\n\nExamples:\n  issue-cli append <slug> --section \"Design\" --body \"- [ ] edge case covered\"\n  issue-cli append <slug> --section \"Design\" --body-file design.md\n  cat design.md | issue-cli append <slug> --section \"Design\" --body-file -")
	}

	if flagWasSet(fs, "replace") {
		return appendReplace(ctx, slug, section, *replaceFlag, text, force)
	}

	issue, _, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return err
	}

	guard := ownerTickGuard(ctx, issue)
	var before, after string
	var repeated []tracker.CheckboxItem
	onlyRepeats := false
	_, _, err = tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
		text, repeated = skipRepeatedBoxes(body, section, text)
		if len(repeated) > 0 && !hasContent(text) {
			onlyRepeats = true
			return body, false, nil
		}
		next, ok, err := tracker.AppendIssueBody(body, text)
		if strings.TrimSpace(section) != "" {
			level := tracker.SectionLevel(body, section)
			if stray := tracker.StrayHeadings(tracker.AppendSectionText(text, section), level); stray != nil {
				return body, false, strayHeadingsError(issue.Slug, section, level, stray)
			}
			next, ok, err = tracker.AppendIssueBodyToSection(body, section, text, force)
		}
		if err == nil && ok {
			err = guard(body, next)
			before, after = body, next
		}
		return next, ok, err
	})
	if err != nil {
		return writeErr("failed to append", err)
	}
	if onlyRepeats {
		fmt.Fprintf(ctx.Stdout, "Nothing appended to %s: %s already has every box in the body.\n", issue.Slug, repeated[0].Section)
		printSkippedBoxes(ctx, issue.Slug, repeated)
		return nil
	}
	fmt.Fprintf(ctx.Stdout, "✓ Appended to %s\n", issue.Slug)
	printSkippedBoxes(ctx, issue.Slug, repeated)
	printSubheadingNotes(ctx, issue.Slug, section, text, before, after)
	hintSection := section
	if strings.TrimSpace(hintSection) == "" {
		hintSection = "<section>"
	}
	fmt.Fprintf(ctx.Stdout, "Wrong line? issue-cli append %s --section %s --replace '<old line>' --body '<new line>' swaps it.\n", issue.Slug, shell.Quote(hintSection))
	printDesignEditPreview(ctx.Stdout, ctx, issue, before, after)
	return nil
}

// skipRepeatedBoxes drops the body's box lines that the target section
// already has (tracker.SkipRepeatedBoxes): the section is --section, or,
// without it, the "## " heading the body opens with.
func skipRepeatedBoxes(body, section, text string) (string, []tracker.CheckboxItem) {
	if strings.TrimSpace(section) == "" {
		first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
		title, ok := strings.CutPrefix(strings.TrimSpace(first), "## ")
		if !ok {
			return text, nil
		}
		section = title
	}
	return tracker.SkipRepeatedBoxes(body, section, text)
}

// hasContent reports whether text holds a line other than blanks and
// headings: an append of only headings and skipped boxes writes nothing.
func hasContent(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if t != "" && !strings.HasPrefix(t, "#") {
			return true
		}
	}
	return false
}

// printSkippedBoxes names the box lines append left out because the
// section already has them, and the call that ticks them.
func printSkippedBoxes(ctx *Context, slug string, repeated []tracker.CheckboxItem) {
	if len(repeated) == 0 {
		return
	}
	var names, ids []string
	for _, it := range repeated {
		names = append(names, it.ID+" "+it.Label())
		ids = append(ids, it.ID)
	}
	noun, them := "box lines", "them"
	if len(repeated) == 1 {
		noun, them = "box line", "it"
	}
	fmt.Fprintf(ctx.Stdout, "Skipped %d %s %s already has: %s (tick %s with issue-cli check %s %s)\n",
		len(repeated), noun, repeated[0].Section, strings.Join(names, ", "), them, slug, strings.Join(ids, " "))
}

// printSubheadingNotes says which of the body's sub-headings the append put
// its lines under (the section already had them), and warns when the append
// still wrote a heading a second time in one place.
func printSubheadingNotes(ctx *Context, slug, section, text, before, after string) {
	if before == after {
		return
	}
	target := section
	if strings.TrimSpace(target) == "" {
		// Auto-routed: the section is the body's opening heading.
		first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
		target = first
	}
	if merged := tracker.MergedSubheadings(before, after, target, text); len(merged) > 0 {
		fmt.Fprintf(ctx.Stdout, "Merged under the existing %s: no second heading written.\n", strings.Join(merged, ", "))
	}
	if dups := tracker.NewDuplicateHeadings(before, after); len(dups) > 0 {
		fmt.Fprintf(ctx.Stderr, "warning: the issue now has %s twice in one place; see it with issue-cli show %s and keep the first with issue-cli replace %s --section %s --drop-copies (add --body-file <file> to give it new text)\n", strings.Join(dups, ", "), slug, slug, shell.Quote(dups[0]))
	}
}

// appendReplace is append --replace: the one line of section that reads
// old (leading and trailing spaces aside) becomes text, through replace's
// one-line path, so zero or several matches are refused with the section's
// numbered lines.
func appendReplace(ctx *Context, slug, section, old, text string, force bool) error {
	example := "\n\nExample:\n  issue-cli append " + slug + " --section \"Design\" --replace \"- Risk: tbd\" --body \"- Risk: none\""
	switch {
	case strings.Contains(strings.TrimSpace(old), "\n"), strings.TrimSpace(old) != "" && strings.Contains(text, "\n"):
		return multiLineReplaceError(ctx, slug, section, old)
	case strings.TrimSpace(section) == "" && strings.Contains(normalizeEscapedText(strings.TrimSpace(old)), "\n") && sectionHoldingLine(ctx, slug, old) == "":
		return multiLineReplaceError(ctx, slug, section, normalizeEscapedText(old))
	case strings.TrimSpace(section) == "":
		return &usageError{msg: "append --replace needs --section: the line is looked up in one section" + example}
	case force:
		return &usageError{msg: "append --replace takes no --force: the line must already be in the section" + example}
	case strings.TrimSpace(old) == "":
		return bareReplaceError(slug, section, nil)
	}
	re := regexp.MustCompile(`^[ \t]*` + regexp.QuoteMeta(strings.TrimSpace(old)) + `[ \t]*$`)
	err := replaceLine(ctx, slug, section, text, 0, re.String(), false, true)
	if err != nil {
		if strings.Contains(err.Error(), "matches no line") && strings.Contains(normalizeEscapedText(strings.TrimSpace(old)), "\n") {
			// --body reads \n as a line break; --replace takes the line literally.
			return multiLineReplaceError(ctx, slug, section, normalizeEscapedText(old))
		}
		if strings.Contains(err.Error(), "matches no line") {
			if partial := partialReplaceError(ctx, slug, section, old, text); partial != nil {
				return partial
			}
		}
		// Name the line the caller gave, not the regexp built from it.
		msg := strings.Replace(err.Error(), "--match "+strconv.Quote(re.String()), "--replace "+shell.Quote(strings.TrimSpace(old)), 1)
		msg = strings.Replace(msg, "narrow it or pass --line", "give the whole line, or pick one by number: issue-cli replace "+slug+" --section "+shell.Quote(section)+" --line <n> --text '<new line>'", 1)
		if msg != err.Error() {
			return fmt.Errorf("%s", msg)
		}
	}
	return err
}

// partialReplaceError is the refusal of append --replace whose text is only
// part of a line of the section: it names that line and the call with the
// whole line, or, when several lines hold it, those lines (D-1). Nil when no
// line holds the text, or the issue can't be read: the plain no-match
// refusal stands.
func partialReplaceError(ctx *Context, slug, section, old, text string) error {
	issue, _, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(issue.FilePath)
	if err != nil {
		return nil
	}
	want := strings.TrimSpace(old)
	content, at := tracker.SectionLinesAt(issue.BodyRaw, section)
	start := tracker.BodyFirstLine(string(raw)) + at - 1 // the file line of content[0]
	var hits []int
	for i, l := range content {
		if strings.Contains(l, want) {
			hits = append(hits, i)
		}
	}
	quoted, sec := shell.Quote(want), shell.Quote(section)
	switch len(hits) {
	case 0:
		return nil
	case 1:
		return fmt.Errorf("failed to replace: --replace %s is only part of line %d of section %q; replace matches whole lines only:\n%s\n\nWith the whole line:\n  issue-cli append %s --section %s --replace %s --body %s",
			quoted, start+hits[0], section, tracker.NumberLines(content, hits, start), slug, sec, shell.Quote(strings.TrimSpace(content[hits[0]])), shell.Quote(text))
	}
	nums := make([]string, len(hits))
	for i, h := range hits {
		nums[i] = strconv.Itoa(start + h)
	}
	return fmt.Errorf("failed to replace: --replace %s is part of %d lines of section %q (%s); replace matches whole lines only: give the whole line of the one you mean, or pick it by number (issue-cli replace %s --section %s --line <n> --text '<new line>'):\n%s",
		quoted, len(hits), section, strings.Join(nums, ", "), slug, sec, tracker.NumberLines(content, hits, start))
}

// bareReplaceError refuses append --replace without the old line: the caller
// most likely meant to replace the whole section, which is replace --section.
// It names that command and the one-line form, with the slug and section the
// call gave.
func bareReplaceError(slug, section string, err error) error {
	name := "<name>"
	if strings.TrimSpace(section) != "" {
		name = shell.Quote(section)
	}
	return &usageError{err: err, parse: true, msg: "append --replace takes the old line's text: it swaps one line of the section.\n\n" +
		"Whole section:\n  issue-cli replace " + slug + " --section " + name + " --body-file <file>\n" +
		"One line:\n  issue-cli append " + slug + " --section " + name + " --replace '<old line>' --body '<new line>'"}
}

// emptyReplaceError refuses append --replace <line> --body "": one line
// can't be deleted that way, so it names replace --section, filled in with
// --section or else the one section holding the line ("<name>" when none or
// several do). Nothing is written.
func emptyReplaceError(ctx *Context, slug, section, old string) error {
	name := "<name>"
	if strings.TrimSpace(section) != "" {
		name = shell.Quote(section)
	} else if found := sectionHoldingLine(ctx, slug, old); found != "" {
		name = shell.Quote(found)
	}
	return &usageError{msg: "append --replace with an empty --body can't delete a line: it swaps one line for another.\n\n" +
		"To drop the line, write the section without it:\n  issue-cli replace " + slug + " --section " + name + " --body-file <file>"}
}

// multiLineReplaceError refuses append --replace when the old or the new text
// has several lines: it names replace --section, filled in with --section or
// else the one section holding the old text's first line ("<name>" when none
// or several do). Nothing is written.
func multiLineReplaceError(ctx *Context, slug, section, old string) error {
	first, _, _ := strings.Cut(strings.TrimSpace(old), "\n")
	name := "<name>"
	if strings.TrimSpace(section) != "" {
		name = shell.Quote(section)
	} else if found := sectionHoldingLine(ctx, slug, first); found != "" {
		name = shell.Quote(found)
	}
	return &usageError{msg: "append --replace swaps one line for one line: the old and the new text must each be a single line.\n\n" +
		"For more lines, write the whole section (the file holds every line it keeps):\n  issue-cli replace " + slug + " --section " + name + " --body-file <file>"}
}

// sectionHoldingLine is the title of the one "## " section of slug's issue
// with a line reading old (leading and trailing spaces aside); "" when none,
// several, or the issue can't be read.
func sectionHoldingLine(ctx *Context, slug, old string) string {
	issue, _, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return ""
	}
	data, err := os.ReadFile(issue.FilePath)
	if err != nil {
		return ""
	}
	want := strings.TrimSpace(old)
	found := ""
	for _, sec := range tracker.SplitSections(string(data)) {
		for _, line := range strings.Split(sec.Text, "\n") {
			if strings.TrimSpace(line) == want {
				if found != "" && found != sec.Title {
					return ""
				}
				found = sec.Title
				break
			}
		}
	}
	return found
}

// sectionArg is the --section value in args (as --section X or
// --section=X), for a message written when parsing failed; "" when none.
func sectionArg(args []string) string {
	for i, a := range args {
		if a == "--" {
			break
		}
		for _, f := range []string{"--section", "-section"} {
			if v, ok := strings.CutPrefix(a, f+"="); ok {
				return v
			}
			if a == f && i+1 < len(args) {
				return args[i+1]
			}
		}
	}
	return ""
}
