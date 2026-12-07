package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/proof"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var uncheckCommand = &Command{
	Name:      "uncheck",
	ShortHelp: "Untick checkboxes by id (several at once)",
	LongHelp: `Turn ticked boxes back into open ones, addressed by their ids from
'issue-cli checklist'. Several ids in one call are all-or-nothing: if any id
does not exist, nothing changes. A box that is already open is reported, not
an error. The boxes keep their position and ids, and their text except a
closing "(N/A: ...)": unticking withdraws the N/A, so a later tick doesn't
keep it.

Examples:
  issue-cli uncheck <slug> D3
  issue-cli uncheck <slug> Im1 Im2

An agent can't untick the owner's boxes: a criterion only the owner can prove
(a playtest judgement step, "(owner)"), a box a guided check left to the
owner, or a Human Testing box. An acceptance criterion whose proof still
passes stays ticked ("Still ticked:"), since that proof would tick it again
at the next transition: prove <slug> <id> --clear drops its prove links,
then uncheck opens it. What uncheck prints is the boxes' final state.

To drop a box: issue-cli check-remove <slug> <id>`,
	Run: runUncheck,
}

func init() {
	registerCommand(uncheckCommand)
}

func runUncheck(ctx *Context, args []string) error {
	slug, rest, err := issueSlug(ctx, args, "uncheck")
	if err != nil {
		return err
	}
	fs := newFlagSet("uncheck", ctx)
	if err := parseFlagsArgs(ctx, fs, rest, minArgs(1, &usageError{msg: fmt.Sprintf("uncheck needs box ids (see issue-cli checklist %s)\n\nExample:\n  issue-cli uncheck %s D3", slug, slug)})); err != nil {
		return err
	}
	issue, _, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return err
	}
	if _, _, _, err := tracker.UncheckBoxes(issue.BodyRaw, fs.Args()); err != nil {
		return fmt.Errorf("%w\n\nNothing was unticked. Run: issue-cli checklist %s", err, issue.Slug)
	}
	report := boxProofReport(ctx, issue)
	if err := refuseOwnerBoxes(ctx, issue, report, fs.Args(), "untick"); err != nil {
		return err
	}

	// A criterion whose proof still passes would be ticked again by the next
	// transition or prove (proof.TickProven): it stays ticked, and the
	// output says so, so what uncheck prints is the box's final state.
	var refs []string
	var kept []tracker.CheckboxItem
	items := tracker.ListCheckboxes(issue.BodyRaw)
	for _, ref := range fs.Args() {
		if it, st := tracker.ResolveCheckboxRef(items, ref); st == tracker.RefFound && it.Checked {
			if c, ok := report.criterion(it.ID); ok && c.Tickable() {
				kept = append(kept, it)
				continue
			}
		}
		refs = append(refs, ref)
	}

	var unticked, already []tracker.CheckboxItem
	newBody := issue.BodyRaw
	if len(refs) > 0 {
		newBody, _, err = tracker.UpdateIssueBody(issue.FilePath, func(body string) (string, bool, error) {
			next, u, a, err := tracker.UncheckBoxes(body, refs)
			if err != nil {
				return body, false, err
			}
			unticked, already = u, a
			return next, next != body, nil
		})
		if err != nil {
			return fmt.Errorf("%w\n\nRun: issue-cli checklist %s", err, issue.Slug)
		}
	}
	for _, it := range unticked {
		fmt.Fprintf(ctx.Stdout, "✓ Unchecked: %s\n", checkboxLabel(it))
	}
	for _, it := range already {
		fmt.Fprintf(ctx.Stdout, "  Already open: %s\n", checkboxLabel(it))
	}
	for _, it := range kept {
		fmt.Fprintf(ctx.Stdout, "  Still ticked: %s (its proof still passes, and the next transition would tick it again)\n    to open it: %s, then uncheck it\n",
			checkboxLabel(it), tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli prove %s %s --clear", issue.Slug, it.ID)))
	}
	total, checked := tracker.CountCheckboxes(newBody)
	fmt.Fprintf(ctx.Stdout, "  Progress: %d/%d\n", checked, total)
	fmt.Fprintf(ctx.Stdout, "file: %s\n", issue.FilePath)
	return nil
}

// boxReport is the proof report behind the box-editing commands: which
// criteria the owner alone proves and which links each criterion has. It is
// empty when the issue's workflow doesn't link criteria to proof.
type boxReport struct {
	proof.Report
	ok bool
}

func boxProofReport(ctx *Context, issue *tracker.Issue) boxReport {
	if !ctx.Project.LoadWorkflowForIssue(issue).ProofRequired(issue) {
		return boxReport{}
	}
	comments, _ := tracker.LoadComments(issue.FilePath)
	return boxReport{Report: proof.Collect(projectRoot(ctx.Project), issue, comments), ok: true}
}

func (r boxReport) criterion(id string) (proof.Criterion, bool) {
	for _, c := range r.Criteria {
		if id != "" && strings.EqualFold(c.ID, id) {
			return c, true
		}
	}
	return proof.Criterion{}, false
}

// refuseOwnerBoxes refuses an agent session changing the owner's boxes;
// the owner, in their own shell, may.
func refuseOwnerBoxes(ctx *Context, issue *tracker.Issue, r boxReport, refs []string, verb string) error {
	who := guardAgent(ctx, "change owner boxes")
	if who == "" {
		return nil
	}
	items := tracker.ListCheckboxes(issue.BodyRaw)
	var hit []string
	for _, ref := range refs {
		it, st := tracker.ResolveCheckboxRef(items, ref)
		if st != tracker.RefFound {
			continue
		}
		if why := r.OwnerBoxWhy(it); why != "" {
			hit = append(hit, ownerHitLine(r.Report, it.ID, it.Label(), why))
		}
	}
	if len(hit) == 0 {
		return nil
	}
	return ownerBoxesError(ctx, issue, who, verb, hit)
}

// ownerHitLine is one box in an owner-box refusal; a box a playtest
// judgement step or a guided check's ask or skip makes the owner's adds how
// to hand it back (proof.Report.OwnerHint).
func ownerHitLine(r proof.Report, id, text, why string) string {
	line := fmt.Sprintf("  %s %s (%s)", id, text, why)
	if hint := r.OwnerHint(id); hint != "" {
		line += "\n    " + hint
	}
	return line
}

// ownerBoxesError is the refusal every owner-box path gives an agent: the
// boxes, who asked, and where the owner ticks them.
func ownerBoxesError(ctx *Context, issue *tracker.Issue, who, verb string, hit []string) error {
	return fmt.Errorf("these boxes are the owner's; %s can't %s them, and nothing changed:\n%s\n\nThe owner ticks them on the Owner checks page:\n  %s\nUnder YOLO they wait in the review queue. Ask on your issue trail:\n  %s",
		who, verb, strings.Join(hit, "\n"), ownerChecksURL(ctx.Project, issue), tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli comment %s \"question: ...\"", issue.Slug)))
}

// ownerTickGuard is the check a body write runs before it lands: for an
// agent session, a write that would tick an owner box (proof.OwnerTicks)
// is refused; for the owner it passes everything. The proof report is
// read once, on the first write that leaves a ticked box.
func ownerTickGuard(ctx *Context, issue *tracker.Issue) func(before, after string) error {
	o := newOwnerTicks(ctx, issue)
	return func(before, after string) error {
		if ticks := o.of(before, after); len(ticks) > 0 {
			return o.refusal(ticks)
		}
		return nil
	}
}

// ownerTicks is ownerTickGuard's test on its own: which owner boxes a
// write would tick, for an agent session (who); nothing for the owner.
// check by ids asks it box by box, to tick the agent's and name the rest.
type ownerTicks struct {
	ctx    *Context
	issue  *tracker.Issue
	who    string
	report *boxReport
}

func newOwnerTicks(ctx *Context, issue *tracker.Issue) *ownerTicks {
	return &ownerTicks{ctx: ctx, issue: issue, who: guardAgent(ctx, "tick owner boxes")}
}

// of is the owner boxes a write from before to after would tick, when an
// agent writes it.
func (o *ownerTicks) of(before, after string) []proof.OwnerItem {
	if o.who == "" {
		return nil
	}
	if _, a := tracker.CountCheckboxes(after); a == 0 {
		return nil
	}
	if o.report == nil {
		o.report = &boxReport{Report: ownerReport(o.ctx, o.issue), ok: true}
	}
	return o.report.OwnerTicks(before, after)
}

// hitLine is one refused box, as the refusal lists it.
func (o *ownerTicks) hitLine(t proof.OwnerItem) string {
	id := t.ID
	if id == "" {
		id = "(new box)"
	}
	return ownerHitLine(o.report.Report, id, t.Text, t.Why)
}

// refusal is the error for a write that ticks ticks.
func (o *ownerTicks) refusal(ticks []proof.OwnerItem) error {
	hit := make([]string, 0, len(ticks))
	for _, t := range ticks {
		hit = append(hit, o.hitLine(t))
	}
	return o.ctx.refuse("owner_box", ownerTickRefusal{ownerBoxesError(o.ctx, o.issue, o.who, "tick", hit)})
}

// ownerReport is the report behind the owner-box test that every tick
// path and every box listing reads (proof.Report.OwnerBoxWhy): read
// whether or not the workflow links criteria to proof, since a playtest
// judgement step or a guided check's owner step is the owner's either way.
// It is the owner part alone (proof.CollectOwners): the commit walk and the
// link checks are the proof's, and a listing never reads them. The
// listing's "(owner's)" marker and the guard's refusal read the same
// report, so they can't disagree.
func ownerReport(ctx *Context, issue *tracker.Issue) proof.Report {
	comments, _ := tracker.LoadComments(issue.FilePath)
	return proof.CollectOwners(projectRoot(ctx.Project), issue, comments)
}

// ownerTickRefusal is ownerTickGuard's refusal, passed through a body
// update unwrapped (writeErr).
type ownerTickRefusal struct{ error }

// writeErr is a body write's error: the owner-box refusal as it is, any
// other under what (as "failed to update: …").
func writeErr(what string, err error) error {
	var r ownerTickRefusal
	if errors.As(err, &r) {
		return r.error
	}
	return fmt.Errorf("%s: %w", what, err)
}
