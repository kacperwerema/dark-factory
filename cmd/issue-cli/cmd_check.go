package main

import (
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/proof"
	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var checkCommand = &Command{
	Name:      "check",
	ShortHelp: "Check off checkboxes by id (several at once), text, or section + index",
	LongHelp: `Mark checkboxes as checked. Address them by:

  ids            issue-cli check <slug> D3 D4 AC1      (several in one call)
  long id        issue-cli check <slug> "Design#3"
  whole section  issue-cli check <slug> --section "Design" --all
  text           issue-cli check <slug> "Code changes complete"
  index          issue-cli check <slug> --section "Design" --index 2
  position       issue-cli check <slug> --index 5

Run 'issue-cli checklist <slug>' to see each box's id. An id is the section's
initials plus the box's 1-based index in that section: D3 is the 3rd box under
"## Design", AC2 the 2nd under "## Acceptance Criteria". When two sections share
initials, the later one gets more letters of its first word (Documentation is
"Do" when Design holds "D"). Ids are case-insensitive and stable: indexes count
checked and unchecked boxes, and new sections are appended, so a box's id never
changes as work progresses.

Several ids in one call are all-or-nothing: if any id does not exist, nothing
is ticked. A box that is already checked is reported, not an error.
Acceptance criteria under the proof gate are the exception: among other ids
they are skipped with one "Not ticked" line each and the rest are ticked; the
call fails only when it ticked nothing (criteria alone, or every other box
already done).

A text query matches a box whose label contains it (case-insensitive). If it
matches more than one unchecked box, check errors and lists the candidates
with their ids. Flags may come before or after the ids or text.

A box that doesn't fit the change: tick it with its N/A reason, in a named form
  issue-cli check <slug> T4 --na "no page changes"
Several ids take the one reason, all or nothing: check <slug> T4 TP2 --na "..."
The forms:
` + tracker.NAFormsHelp("  ") + `
An agent never ticks an owner box (Human Testing, "(owner)", owner-only
criteria, a playtest judgement step, a box a guided check left to the
owner; checklist shows it as "HT1 [ ] (owner's) …"): check, and
append/replace/update writing [x] into one, refuse it, and check --na can't
skip it. Among other ids it is left open with one "✗ Not ticked, the
owner's" line and the rest are ticked; the call fails only when it ticked
nothing. Leave it for the owner; they tick it on the Owner checks page or
in their own shell.

check writes no text: a note handed to it is refused with the calls to run
instead. Put a note in with
  issue-cli append <slug> --section "<name>" --body "..."
then tick. A section the issue doesn't have is refused too: append creates it.

To change a box's text instead of ticking it: issue-cli check-edit <slug> <id> --text "..."
To untick a box: issue-cli uncheck <slug> <id>
To drop a box (the other boxes keep their ids): issue-cli check-remove <slug> <id>`,
	Run: runCheck,
}

func init() {
	registerCommand(checkCommand)
}

func runCheck(ctx *Context, args []string) error {
	slug, rest, err := issueSlug(ctx, args, "check")
	if err != nil {
		return err
	}
	fs := newFlagSet("check", ctx)
	sectionFlag := fs.String("section", "", "section to scope the match to (\"## <name>\")")
	indexFlag := fs.Int("index", 0, "1-based stable index of the checkbox within the section (or whole body)")
	allFlag := fs.Bool("all", false, "check every open box in --section")
	naFlag := fs.String("na", "", "tick boxes by id as not applicable, with the one reason in a named form")
	if err := refuseCheckNote(ctx, slug, fs, rest); err != nil {
		return err
	}
	if err := parseFlagsArgs(ctx, fs, rest); err != nil {
		return err
	}
	section := strings.TrimSpace(*sectionFlag)
	positional := fs.Args()
	query := strings.Join(positional, " ")

	if *naFlag != "" && (*allFlag || *indexFlag != 0 || section != "" || len(positional) == 0) {
		return naRefusal("--na ticks boxes by id\n\nExample:\n  issue-cli check %s T4 --na \"no page changes\"", slug)
	}
	if *allFlag {
		if section == "" {
			return fmt.Errorf("--all requires --section\n\nExample:\n  issue-cli check %s --section \"Design\" --all", slug)
		}
		if *indexFlag != 0 || query != "" {
			return fmt.Errorf("--all ticks a whole section; do not combine it with --index, ids or text")
		}
	}
	if !*allFlag && *indexFlag == 0 && query == "" {
		return fmt.Errorf("check requires checkbox ids, a text query, or --index\n\nExamples:\n  issue-cli check %s D1 D2          # ids from 'issue-cli checklist %s'\n  issue-cli check %s \"Code changes complete\"\n  issue-cli check %s --section \"Design\" --all", slug, slug, slug, slug)
	}
	if *indexFlag != 0 && query != "" {
		return fmt.Errorf("pass either a text query or --index, not both")
	}

	issue, _, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return err
	}
	if section != "" && !tracker.HasSection(issue.BodyRaw, section) {
		return missingSectionError(ctx, issue, section)
	}

	refs := section == "" && *naFlag == "" && !*allFlag && *indexFlag == 0 && looksLikeRefs(issue.BodyRaw, positional)
	var proofOnly []string
	if refs {
		// Mixed ids: the plain ones are ticked, the criteria are skipped
		// with a line each. Only criteria alone refuse the call.
		if keep, crit := splitCriteriaRefs(ctx, issue, positional); len(crit) > 0 && len(keep) > 0 {
			positional, proofOnly = keep, crit
		}
	}
	if err := refuseCriteria(ctx, issue, section, *indexFlag, *allFlag, positional, query); err != nil {
		if *naFlag != "" {
			err = naRefusal("%v", err)
		}
		return ctx.refuse("check/criteria_by_proof", err)
	}

	switch {
	case *naFlag != "":
		return ctx.refuse("check/na", checkNA(ctx, issue, positional, normalizeEscapedText(*naFlag)))
	case *allFlag:
		return checkSectionAll(ctx, issue, section)
	case *indexFlag != 0:
		return checkByIndex(ctx, issue, section, *indexFlag)
	case refs:
		return checkByRefs(ctx, issue, positional, proofOnly)
	}
	return checkByText(ctx, issue, section, query)
}

// looksLikeRefs reports whether args should be read as checkbox ids rather
// than a text query: every arg is shaped like an id (or a loose box's number:
// "2", "#2") and at least one names a box or section of this issue. A lone
// word such as "phase1" whose letters name no section stays a text query, and
// so does a number when no box sits above the first heading.
func looksLikeRefs(body string, args []string) bool {
	if len(args) == 0 {
		return false
	}
	items := tracker.ListCheckboxes(body)
	known := false
	for _, a := range args {
		if !tracker.IsCheckboxRefShaped(a) && !tracker.IsLooseRefShaped(a) {
			return false
		}
		if _, st := tracker.ResolveCheckboxRef(items, a); st != tracker.RefNotARef {
			known = true
		}
	}
	return known
}

// checkboxLabel renders a checkbox as "<id> [Section #index] text" (or
// "[#index] text" when the box sits before any section heading).
func checkboxLabel(it tracker.CheckboxItem) string {
	if it.Section == "" {
		return fmt.Sprintf("[#%d] %s", it.Index, it.Label())
	}
	label := fmt.Sprintf("[%s #%d] %s", it.Section, it.Index, it.Label())
	if it.ID != "" {
		label = it.ID + " " + label
	}
	return label
}

// printCheckResult reports what a check call changed: one line per ticked or
// already-checked box, overall progress plus progress of each touched section,
// and the issue file.
func printCheckResult(w io.Writer, issue *tracker.Issue, newBody string, ticked, already []tracker.CheckboxItem) {
	for _, it := range ticked {
		fmt.Fprintf(w, "✓ Checked: %s\n", checkboxLabel(it))
	}
	for _, it := range already {
		fmt.Fprintf(w, "  Already checked: %s\n", checkboxLabel(it))
	}
	total, checked := tracker.CountCheckboxes(newBody)
	var sections []string
	seen := map[string]bool{}
	for _, it := range append(append([]tracker.CheckboxItem{}, ticked...), already...) {
		if it.Section == "" || seen[it.Section] {
			continue
		}
		seen[it.Section] = true
		st, sc := tracker.CountCheckboxesInSection(newBody, it.Section)
		sections = append(sections, fmt.Sprintf("%s %d/%d", it.Section, sc, st))
	}
	if len(sections) > 0 {
		fmt.Fprintf(w, "  Progress: %d/%d (%s)\n", checked, total, strings.Join(sections, ", "))
	} else {
		fmt.Fprintf(w, "  Progress: %d/%d\n", checked, total)
	}
	fmt.Fprintf(w, "file: %s\n", issue.FilePath)
}

// splitCriteriaRefs splits ids into the ones check may tick and the
// unchecked acceptance criteria among them, which the proof gate ticks
// (none when the gate doesn't cover the issue).
func splitCriteriaRefs(ctx *Context, issue *tracker.Issue, refs []string) (keep, criteria []string) {
	if !ctx.Project.LoadWorkflowForIssue(issue).ProofRequired(issue) {
		return refs, nil
	}
	items := tracker.ListCheckboxes(issue.BodyRaw)
	for _, ref := range refs {
		if it, st := tracker.ResolveCheckboxRef(items, ref); st == tracker.RefFound && !it.Checked && tracker.IsCriteriaSection(it.Section) {
			criteria = append(criteria, it.ID)
			continue
		}
		keep = append(keep, ref)
	}
	return keep, criteria
}

// checkByRefs ticks the boxes refs name. proofOnly are criteria the call
// named but the proof gate ticks: each gets a line. For an agent, an owner
// box among the ids is left open with a line of its own and the rest are
// ticked. The call fails when it ticked nothing: with the owner-box
// refusal when an owner box was named, else the criteria's.
func checkByRefs(ctx *Context, issue *tracker.Issue, refs, proofOnly []string) error {
	owners := newOwnerTicks(ctx, issue)
	ff := fastForwardTickGuard(ctx, issue)
	var ticked, already []tracker.CheckboxItem
	var refused []proof.OwnerItem
	var unknown []string
	newBody, _, err := tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
		items := tracker.ListCheckboxes(body)
		seen := map[int]bool{}
		var lines []int
		for _, ref := range refs {
			it, st := tracker.ResolveCheckboxRef(items, ref)
			if st != tracker.RefFound {
				unknown = append(unknown, ref)
				continue
			}
			if seen[it.Line] {
				continue
			}
			seen[it.Line] = true
			if it.Checked {
				already = append(already, it)
				continue
			}
			// The guard's own test, one box at a time: the owner's boxes
			// stay open, the agent's tick.
			if hit := owners.of(body, tracker.CheckLines(body, []int{it.Line})); len(hit) > 0 {
				refused = append(refused, hit...)
				continue
			}
			ticked = append(ticked, it)
			lines = append(lines, it.Line)
		}
		if len(unknown) > 0 {
			return body, false, nil
		}
		if len(lines) == 0 {
			if len(refused) > 0 {
				return body, false, owners.refusal(refused)
			}
			return body, false, nil
		}
		next := tracker.CheckLines(body, lines)
		if hit := owners.of(body, next); len(hit) > 0 {
			return body, false, owners.refusal(hit) // the backstop
		}
		return next, true, ff(body, next)
	})
	if err != nil {
		return writeErr("failed to update", err)
	}
	if len(unknown) > 0 {
		fmt.Fprintf(ctx.Stdout, "No checkbox with id %s — nothing was ticked.\n\n", strings.Join(unknown, ", "))
		fmt.Fprintln(ctx.Stdout, "Checkboxes:")
		printIssueCheckboxes(ctx, ctx.Stdout, issue, newBody)
		return fmt.Errorf("unknown checkbox id(s): %s", strings.Join(unknown, ", "))
	}
	for i := range ticked {
		ticked[i].Checked = true
	}
	printCheckResult(ctx.Stdout, issue, newBody, ticked, already)
	for _, t := range refused {
		fmt.Fprintf(ctx.Stdout, "✗ Not ticked, the owner's: %s\n", strings.TrimSpace(owners.hitLine(t)))
	}
	if len(refused) > 0 {
		fmt.Fprintf(ctx.Stdout, "  The owner ticks it on the Owner checks page (under YOLO it waits in the review queue): %s\n", ownerChecksURL(ctx.Project, issue))
	}
	for _, id := range proofOnly {
		fmt.Fprintf(ctx.Stdout, "✗ Not ticked: %s is ticked by its proof, not by hand (issue-cli prove %s --list)\n", id, issue.Slug)
	}
	if len(proofOnly) > 0 && len(ticked) == 0 {
		return ctx.refuse("check/criteria_by_proof", fmt.Errorf("nothing was ticked: acceptance criteria are ticked by their proof, not by hand: %s\n\nSee what proves each one and what is missing:\n  issue-cli prove %s --list", strings.Join(proofOnly, ", "), issue.Slug))
	}
	return nil
}

// checkNA ticks boxes as not applicable: the reason, in a named form
// (tracker.NAForms), goes into each box's text. All or nothing: one box it
// can't tick refuses the call. The owner's boxes are refused: an N/A never
// takes a box from the owner. A shipping box that says "or none" is ticked
// with its text unchanged and the reason becomes a comment: "none" is one of
// the box's own answers, not an N/A.
func checkNA(ctx *Context, issue *tracker.Issue, refs []string, reason string) error {
	reason = strings.TrimSpace(reason)
	boxes, unknown := resolveNABoxes(issue.BodyRaw, refs)
	if len(unknown) > 0 {
		list := strings.Join(unknown, ", ")
		fmt.Fprintf(ctx.Stdout, "No checkbox with id %s — nothing was ticked.\n\nCheckboxes:\n", list)
		printIssueCheckboxes(ctx, ctx.Stdout, issue, issue.BodyRaw)
		return naRefusal("unknown checkbox id: %s", list)
	}
	report := boxProofReport(ctx, issue)
	for _, b := range boxes {
		if err := refuseNABox(ctx, issue, report, b, reason); err != nil {
			if len(boxes) > 1 {
				return &exitCodeError{Code: 1, Msg: err.Error() + "\n\nNothing changed: the other boxes of the call were not ticked either."}
			}
			return err
		}
	}

	var ticked, already, orNone []tracker.CheckboxItem
	newBody, _, err := tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
		next := body
		var lines []int
		for _, b := range boxes {
			if orNoneBox(b.item) {
				orNone = append(orNone, b.item)
				if b.item.Checked {
					already = append(already, b.item)
					continue
				}
				ticked = append(ticked, b.item)
				lines = append(lines, b.item.Line)
				continue
			}
			edited, item, err := tracker.EditCheckboxText(next, b.ref, tracker.WithNA(b.item.Label(), reason))
			if err != nil {
				return body, false, err
			}
			next = edited
			ticked = append(ticked, item)
			lines = append(lines, item.Line)
		}
		if len(lines) == 0 {
			return body, false, nil
		}
		return tracker.CheckLines(next, lines), true, nil
	})
	if err != nil {
		return naRefusal("%v\n\nRun: issue-cli checklist %s", err, issue.Slug)
	}
	// The lines as they read now, with the reason in them.
	now := map[int]tracker.CheckboxItem{}
	for _, it := range tracker.ListCheckboxes(newBody) {
		now[it.Line] = it
	}
	for i, it := range ticked {
		if cur, ok := now[it.Line]; ok {
			ticked[i] = cur
		}
	}
	printCheckResult(ctx.Stdout, issue, newBody, ticked, already)
	for _, it := range orNone {
		text := fmt.Sprintf("progress: %s ticked as none: %s", it.ID, reason)
		if err := tracker.AddCommentBy(issue.FilePath, 0, text, "cli", commentAuthor(ctx.Project, issue)); err != nil {
			return err
		}
		fmt.Fprintf(ctx.Stdout, "✓ %s says \"or none\": ticked as it is, the reason is a comment (%s)\n", it.ID, text)
	}
	return nil
}

// naBox is one box of a check --na call: the id as typed, and its box.
type naBox struct {
	ref  string
	item tracker.CheckboxItem
}

// resolveNABoxes finds the boxes refs name, each once, and the refs that
// name none.
func resolveNABoxes(body string, refs []string) (boxes []naBox, unknown []string) {
	items := tracker.ListCheckboxes(body)
	seen := map[int]bool{}
	for _, ref := range refs {
		it, st := tracker.ResolveCheckboxRef(items, ref)
		if st != tracker.RefFound {
			unknown = append(unknown, ref)
			continue
		}
		if !seen[it.Line] {
			seen[it.Line] = true
			boxes = append(boxes, naBox{ref, it})
		}
	}
	return boxes, unknown
}

// refuseNABox is why --na can't tick a box with this reason, nil when it can.
func refuseNABox(ctx *Context, issue *tracker.Issue, report boxReport, b naBox, reason string) error {
	it := b.item
	if why := report.OwnerBoxWhy(it); why != "" {
		hint := ""
		if h := report.OwnerHint(it.ID); h != "" {
			hint = "\n\n" + h + "."
		}
		return naRefusal("%s is the owner's box (%s): an N/A can't skip it, and nothing changed. Leave it for the owner; under YOLO it waits in the review queue.%s\n\nAsk on your issue trail if it really doesn't apply:\n  %s",
			it.ID, why, hint, tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli comment %s \"question: ...\"", issue.Slug)))
	}
	if orNoneBox(it) {
		if reason == "" {
			return naRefusal("%s says \"or none\": give the reason it is none, e.g. --na \"no check scripts on this branch\"", it.ID)
		}
		return nil
	}
	if tracker.IsNABoardDataOnly(reason) && !(tracker.IsCodeOnlyBox(it) && boardDataOnly(ctx, issue)) {
		return naRefusal("%s: %q fits only the code-only boxes (tests, ux-test, changelog) of a tweak whose branch changes no file", it.ID, tracker.NABoardDataOnly)
	}
	if tracker.NANoForm(it.Section) && !tracker.IsNABoardDataOnly(reason) && !noRemoteNA(ctx, it, reason) && !isShipChangelogBox(issue.BodyRaw, it) {
		return naRefusal("%s is a %s box: shipping steps have no N/A form. Tick it plainly when it's done (a box that says \"or none\" is ticked as it is). The exceptions: a push or PR box in a repo with no git remote takes --na %s, a tweak whose branch changes no file has its changelog box ticked N/A (the move into shipping ticks both itself), and the changelog box of a branch that rightly has no entry takes --na with the reason (ship --no-changelog ticks it itself):\n  %s",
			it.ID, it.Section, shell.Quote(tracker.NANoGitRemote), tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli check %s %s", issue.Slug, it.ID)))
	}
	if p := tracker.CheckNA(reason); p != "" {
		return naRefusal("%s.\n\nWrite it in one of these forms:\n%s\n\nExample:\n  issue-cli check %s %s --na \"no page changes\"",
			p, tracker.NAFormsHelp("  "), issue.Slug, b.ref)
	}
	return nil
}

// orNoneBox reports whether --na ticks a box as it is: a shipping box whose
// text ends in "or none".
func orNoneBox(it tracker.CheckboxItem) bool {
	return tracker.NANoForm(it.Section) && endsInOrNone(it.Label())
}

// endsInOrNone reports whether a box's text ends in "or none" (a shipping
// step like "Check scripts … removed before the merge, or none"): "none"
// is one of its answers, so check --na ticks it as it is.
func endsInOrNone(label string) bool {
	l := strings.ToLower(strings.TrimRight(strings.TrimSpace(label), ".;:!)"))
	return strings.HasSuffix(l, " or none") || strings.HasSuffix(l, ",or none")
}

// naRefusal is every check --na refusal: it exits non-zero and starts
// with "✗ not ticked:", so a refused N/A never reads as a tick.
func naRefusal(format string, args ...any) error {
	return &exitCodeError{Code: 1, Msg: "✗ not ticked: " + fmt.Sprintf(format, args...)}
}

func checkSectionAll(ctx *Context, issue *tracker.Issue, section string) error {
	guard := checkTickGuard(ctx, issue)
	var ticked, inSection []tracker.CheckboxItem
	newBody, _, err := tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
		var lines []int
		for _, it := range tracker.ListCheckboxes(body) {
			if !strings.EqualFold(it.Section, section) {
				continue
			}
			inSection = append(inSection, it)
			if !it.Checked {
				ticked = append(ticked, it)
				lines = append(lines, it.Line)
			}
		}
		if len(lines) == 0 {
			return body, false, nil
		}
		next := tracker.CheckLines(body, lines)
		return next, true, guard(body, next)
	})
	if err != nil {
		return writeErr("failed to update", err)
	}
	if len(inSection) == 0 {
		fmt.Fprintf(ctx.Stdout, "No checkboxes in section %q\n\n", section)
		fmt.Fprintln(ctx.Stdout, "Checkboxes:")
		printIssueCheckboxes(ctx, ctx.Stdout, issue, newBody)
		return fmt.Errorf("no checkboxes in section %q", section)
	}
	name := inSection[0].Section
	if len(ticked) == 0 {
		fmt.Fprintf(ctx.Stdout, "Nothing to check: section %q already complete (%d/%d)\n", name, len(inSection), len(inSection))
		fmt.Fprintf(ctx.Stdout, "file: %s\n", issue.FilePath)
		return nil
	}
	for i := range ticked {
		ticked[i].Checked = true
	}
	printCheckResult(ctx.Stdout, issue, newBody, ticked, nil)
	return nil
}

func checkByIndex(ctx *Context, issue *tracker.Issue, section string, index int) error {
	guard := checkTickGuard(ctx, issue)
	var matched tracker.CheckboxItem
	var already, ok bool
	newBody, _, err := tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
		updated, item, was, found := tracker.CheckByIndex(body, section, index)
		matched, already, ok = item, was, found
		return updated, found && !was, guard(body, updated)
	})
	if err != nil {
		return writeErr("failed to update", err)
	}
	if !ok {
		scope := "the body"
		if section != "" {
			scope = fmt.Sprintf("section %q", section)
		}
		fmt.Fprintf(ctx.Stdout, "No checkbox at index %d in %s\n\n", index, scope)
		fmt.Fprintln(ctx.Stdout, "Checkboxes:")
		printIssueCheckboxes(ctx, ctx.Stdout, issue, newBody)
		return fmt.Errorf("no checkbox at index %d in %s", index, scope)
	}
	if already {
		printCheckResult(ctx.Stdout, issue, newBody, nil, []tracker.CheckboxItem{matched})
		return nil
	}
	matched.Checked = true
	printCheckResult(ctx.Stdout, issue, newBody, []tracker.CheckboxItem{matched}, nil)
	return nil
}

func checkByText(ctx *Context, issue *tracker.Issue, section, query string) error {
	matches := tracker.MatchUncheckedByText(issue.BodyRaw, section, query)
	switch len(matches) {
	case 0:
		scope := ""
		if section != "" {
			scope = fmt.Sprintf(" in section %q", section)
		}
		fmt.Fprintf(ctx.Stdout, "No unchecked item matching \"%s\"%s\n\n", query, scope)
		fmt.Fprintln(ctx.Stdout, "Unchecked items:")
		printUncheckedItems(ctx.Stdout, issue.BodyRaw)
		return fmt.Errorf("no unchecked item matched %q", query)
	case 1:
		// fall through to the single-match check below
	default:
		fmt.Fprintf(ctx.Stdout, "Ambiguous: %d unchecked boxes match \"%s\":\n", len(matches), query)
		for _, it := range matches {
			fmt.Fprintf(ctx.Stdout, "  %s\n", checkboxLabel(it))
		}
		first := matches[0]
		if first.ID != "" {
			fmt.Fprintf(ctx.Stdout, "\nRe-run with the box's id, e.g.:\n  issue-cli check %s %s\n", issue.Slug, first.ID)
		} else {
			fmt.Fprintf(ctx.Stdout, "\nRe-run with the exact box, e.g.:\n  issue-cli check %s --index %d\n", issue.Slug, first.Index)
		}
		return fmt.Errorf("%q is ambiguous — %d unchecked boxes match", query, len(matches))
	}

	target := matches[0]
	guard := checkTickGuard(ctx, issue)
	newBody, _, err := tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
		updated, _, _, found := tracker.CheckByIndex(body, target.Section, target.Index)
		return updated, found, guard(body, updated)
	})
	if err != nil {
		return writeErr("failed to update", err)
	}
	target.Checked = true
	printCheckResult(ctx.Stdout, issue, newBody, []tracker.CheckboxItem{target}, nil)
	return nil
}

// printUncheckedItems lists every unchecked box with its id and
// [Section #index] label.
func printUncheckedItems(w io.Writer, body string) {
	for _, it := range tracker.ListCheckboxes(body) {
		if !it.Checked {
			fmt.Fprintf(w, "  %s\n", checkboxLabel(it))
		}
	}
}

// refuseCriteria stops check from ticking an acceptance criterion while the
// proof gate covers the issue: a criterion is ticked by its proof (prove).
func refuseCriteria(ctx *Context, issue *tracker.Issue, section string, index int, all bool, positional []string, query string) error {
	wf := ctx.Project.LoadWorkflowForIssue(issue)
	if !wf.ProofRequired(issue) {
		return nil
	}
	items := tracker.ListCheckboxes(issue.BodyRaw)
	var hit []string
	switch {
	case all:
		if tracker.IsCriteriaSection(section) {
			for _, it := range tracker.Criteria(issue.BodyRaw) {
				if !it.Checked {
					hit = append(hit, it.ID)
				}
			}
		}
	case index != 0:
		if _, it, already, ok := tracker.CheckByIndex(issue.BodyRaw, section, index); ok && !already && tracker.IsCriteriaSection(it.Section) {
			hit = append(hit, it.ID)
		}
	case section == "" && looksLikeRefs(issue.BodyRaw, positional):
		for _, ref := range positional {
			if it, st := tracker.ResolveCheckboxRef(items, ref); st == tracker.RefFound && tracker.IsCriteriaSection(it.Section) && !it.Checked {
				hit = append(hit, it.ID)
			}
		}
	default:
		if m := tracker.MatchUncheckedByText(issue.BodyRaw, section, query); len(m) == 1 && tracker.IsCriteriaSection(m[0].Section) {
			hit = append(hit, m[0].ID)
		}
	}
	if len(hit) == 0 {
		return nil
	}
	return fmt.Errorf("acceptance criteria are ticked by their proof, not by hand: %s\n\nSee what proves each one and what is missing:\n  issue-cli prove %s --list\nA criterion is ticked as soon as one of its links passes.\n%s", strings.Join(hit, ", "), issue.Slug, proof.AfterShipHint(issue.Slug))
}

// noteFlags are append's flags for a note, which check is often handed by
// mistake: check ticks boxes and writes nothing.
var noteFlags = []string{"body", "body-file"}

// refuseCheckNote refuses a check call that carries a note (--body or
// --body-file) before the flag parse can call it an unknown flag: the
// refusal prints the append call that writes the note and the check call
// that ticks the boxes, both filled in from the call. A probe flag set with
// check's flags plus the note flags reads the call; one that doesn't parse
// is left to the real parse.
func refuseCheckNote(ctx *Context, slug string, fs *flag.FlagSet, args []string) error {
	probe := flag.NewFlagSet(fs.Name(), flag.ContinueOnError)
	probe.SetOutput(io.Discard)
	fs.VisitAll(func(f *flag.Flag) { probe.Var(f.Value, f.Name, f.Usage) })
	// The probe writes into check's own flag values; the real parse sets
	// them again from the same args.
	notes := map[string]*string{}
	for _, name := range noteFlags {
		notes[name] = probe.String(name, "", "")
	}
	if err := probe.Parse(flagsFirst(probe, args)); err != nil {
		return nil
	}
	used := ""
	for _, name := range noteFlags {
		if flagWasSet(probe, name) {
			used = name
			break
		}
	}
	if used == "" {
		return nil
	}
	section := `"<section>"`
	if f := probe.Lookup("section"); f != nil && strings.TrimSpace(f.Value.String()) != "" {
		section = shell.Quote(strings.TrimSpace(f.Value.String()))
	}
	appendCall := fmt.Sprintf("issue-cli append %s --section %s --%s %s", shell.Quote(slug), section, used, shell.Quote(normalizeEscapedText(*notes[used])))
	checkCall := "issue-cli check " + shell.Quote(slug)
	for _, a := range withoutNoteFlags(probe, args) {
		checkCall += " " + shell.Quote(a)
	}
	return &usageError{msg: tracker.InjectProject(ctx.Project, fmt.Sprintf(
		"✗ check takes no note (--%s), and nothing was ticked: check ticks boxes, append writes text.\n\nWrite the note with append, then tick:\n  %s\n  %s\nappend --section creates the section when the issue has none.",
		used, appendCall, checkCall))}
}

// withoutNoteFlags is args without the note flags and their values: the
// check call as it would run without the note.
func withoutNoteFlags(probe *flag.FlagSet, args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return append(out, args[i:]...)
		}
		if isFlagToken(a) {
			name, _, hasValue := strings.Cut(strings.TrimLeft(a, "-"), "=")
			if slices.Contains(noteFlags, name) {
				if !hasValue && i+1 < len(args) && !namesFlag(probe, args[i+1]) {
					i++
				}
				continue
			}
		}
		out = append(out, a)
	}
	return out
}

// missingSectionError answers check --section on an issue with no heading of
// that name: check ticks boxes already written, and append --section creates
// the section with its boxes.
func missingSectionError(ctx *Context, issue *tracker.Issue, section string) error {
	have := "none"
	if names := tracker.BoxSections(issue.BodyRaw); len(names) > 0 {
		have = strings.Join(names, ", ")
	}
	return fmt.Errorf("%s", tracker.InjectProject(ctx.Project, fmt.Sprintf(
		"✗ %s has no \"## %s\" section, and nothing was ticked: check ticks boxes already in the issue, append creates it.\n\nWrite the section with its boxes, then tick them:\n  issue-cli append %s --section %s --body %s\n  issue-cli checklist %s\nSections: %s",
		issue.Slug, section, shell.Quote(issue.Slug), shell.Quote(section), shell.Quote("- [ ] ..."), shell.Quote(issue.Slug), have)))
}
