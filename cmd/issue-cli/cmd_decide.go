package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/partner"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/yolo"
)

var decideCommand = &Command{
	Name:      "decide",
	ShortHelp: "Record a decision as a D-n line under ## Decisions",
	LongHelp: `Record a decision as a dated D-n line under the issue's ## Decisions
section: one made in chat, by a project rule or after a playtest. Questions
themselves stay in chat (Claude Code / Codex); only the outcome is recorded
here. The viewer's
Decisions tab (/p/<project>/decisions) is generated from these lines.

Other issues cite a decision as <slug>#D-n anywhere in their body.
--replaces marks older decisions as replaced by this one; the output lists the
open issues that still cite them, so they can be revised.

  --text       the decision, one line (required)
  --how        how it was made, e.g. "chat", "project rule", "playtest"
               (default "recorded by agent"; must not contain ':')
  --quote      the human's own words, quoted after the text
  --replaces   repeatable: <slug>#D-n (or D-n in this issue) it replaces
  --ref        repeatable: what this decision answers outside the D-n
               scheme, e.g. a lead's provisional N-26; written as
               "(ref N-26)" on the D-n line, shown by show and decisions
  --deferred   the decision is to decide later
  --scope S    whom it reaches: issue (default: this issue, issues below it
               and issues citing it), project, system:<S>,
               department:<key>, type:<t>
  --at "s1, s2"
               the statuses where it matters (default all)
  --hard       the owner's hard rule. Needs the owner's words on the line
               (--quote, not --provisional) and is the owner's act: a
               worker is refused, a lead relays the owner's --quote
  --paths "g1, g2"
               globs a hard decision guards (tracker.MatchGlob: ** any dirs)
  --expires YYYY-MM-DD
               the last day it is in force
  --amend D-n  change only that decision's attribute group: give any of
               --scope, --hard, --soft, --at, --paths, --expires ("" clears
               at, paths, expires; --scope issue resets it). Date, how,
               text, quote and replaces stay byte for byte; a text change
               is a new decision (--replaces). Any change to a hard
               decision is the owner's act, as --hard.
  --renew D-n --expires YYYY-MM-DD
               give a decision with expires: a new last day, before or
               after it passed (logged as renewed). Refused on one let go:
               that is final, replace it instead.
  --let-go D-n close out an expired decision: ended: <today> goes in its
               group (logged as expired); it stays out of force and no
               longer waits on the owner. Renewing or letting go of a hard
               decision is the owner's act, as --hard; the owner's own
               --quote is posted as a decision: comment.
  --provisional
               the decision waits for the owner's words: its how gets
               "provisional" (e.g. "YOLO, provisional"), the Decisions log
               lists it as waiting, and --confirm clears the mark. Under
               YOLO, record every answer you gave yourself this way.
  --confirm    D-n: record the human's --quote on that existing decision
               instead of a new line: its "(provisional…)" mark goes, its
               how ends "confirmed by owner <date>", and its ref and
               citations stay valid. --quote is required. The owner's
               Confirm button in the Decisions log does the same.

The attribute group sits last on the line:
  - **D-4** · 2026-10-31 · chat: Agents merge into local main, "only main" {scope: project; hard; paths: cmd/**}
A decision replacing a hard one is hard with its scope and paths unless
set (--soft drops hard; the owner's act). Every write is logged in
<issues>/.decisions/log.jsonl (refs and groups, no text).

Examples:
  issue-cli decide sim/et-style-objective-format-6v6 \
    --text "The continuous raid becomes an ET-style objective format, 6v6." \
    --how chat --quote "The old continuous raid had no readable tension." \
    --replaces sim/gdd-match-phases#D-1
  issue-cli decide ai/fantasy-classes --deferred --how chat \
    --text "Balance classes once more elements are in place."
  issue-cli decide ai/fantasy-classes --provisional \
    --text "Healers get one slot per team until the owner says otherwise."
  issue-cli decide ai/fantasy-classes --provisional --ref N-26 \
    --text "Follow the lead's N-26: one healer slot per team."
  issue-cli decide ai/fantasy-classes --confirm D-2 \
    --quote "Yes, keep the healer slot."
  issue-cli decide ai/fantasy-classes --amend D-2 --scope system:AI --at "in design"
  issue-cli decide ai/fantasy-classes --amend D-2 --hard --paths "ai/classes/**" \
    --quote "Make the healer slot a hard rule."   # the lead relaying the owner
  issue-cli decide ai/fantasy-classes --renew D-2 --expires 2027-06-30 \
    --quote "Keep it till summer."
  issue-cli decide ai/fantasy-classes --let-go D-2 --quote "Let it go."`,
	Run: runDecide,
}

func init() {
	registerCommand(decideCommand)
	registerCommand(decisionsCommand)
}

type staleCiter struct {
	Slug   string `json:"slug"`
	Status string `json:"status"`
	Cites  string `json:"cites"`
}

type decideOutput struct {
	Decision    tracker.Decision `json:"decision"`
	StaleCiters []staleCiter     `json:"stale_citers"`
	Decisions   string           `json:"decisions_url"`
}

// decideFlags is decide's parsed command line.
type decideFlags struct {
	text, how, quote             *string
	deferred, provisional        *bool
	confirm, amend, renew, letGo *string
	af                           *attrFlags
	replaces, refs               []string
}

// newDecision reports whether any flag that records a new decision is set.
func (f *decideFlags) newDecision() bool {
	return *f.text != "" || *f.how != "" || *f.deferred || *f.provisional || len(f.replaces) > 0 || len(f.refs) > 0
}

func parseDecideFlags(ctx *Context, rest []string) (*decideFlags, error) {
	fs := newFlagSet("decide", ctx)
	f := &decideFlags{
		text:        fs.String("text", "", "the decision, one line"),
		how:         fs.String("how", "", `how it was made: "chat", "project rule", "playtest" (default "recorded by agent")`),
		quote:       fs.String("quote", "", "the human's own words"),
		deferred:    fs.Bool("deferred", false, "the decision is deferred (decide later)"),
		provisional: fs.Bool("provisional", false, "the decision waits for the owner's words (marks its how provisional)"),
		confirm:     fs.String("confirm", "", "D-n: record --quote on this existing decision (clears its provisional mark)"),
		amend:       fs.String("amend", "", "D-n: change only this decision's attribute group (--scope, --hard, --soft, --at, --paths, --expires)"),
		renew:       fs.String("renew", "", "D-n: give this decision a new last day (--expires YYYY-MM-DD)"),
		letGo:       fs.String("let-go", "", "D-n: close out this expired decision (ended: today)"),
	}
	f.af = addAttrFlags(fs)
	fs.Func("replaces", "repeatable: <slug>#D-n (or D-n in this issue) this decision replaces", func(v string) error {
		f.replaces = append(f.replaces, v)
		return nil
	})
	fs.Func("ref", "repeatable: what this decision answers outside the D-n scheme, e.g. a lead's N-26", func(v string) error {
		f.refs = append(f.refs, v)
		return nil
	})
	if err := parseFlags(ctx, fs, rest); err != nil {
		return nil, err
	}
	f.af.visit(fs)
	return f, nil
}

func runDecide(ctx *Context, args []string) error {
	slug, rest, err := issueSlug(ctx, args, "decide")
	if err != nil {
		return err
	}
	f, err := parseDecideFlags(ctx, rest)
	if err != nil {
		return err
	}
	issue, issues, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return err
	}
	if handled, err := runDecideOnExisting(ctx, f, issue, issues); handled {
		return err
	}
	nd, how, err := newDecisionFromFlags(ctx, f, issue)
	if err != nil {
		return err
	}

	index := tracker.BuildDecisionIndex(issues, tracker.ClosedIssueFunc(ctx.Project))
	hardReplaced, err := resolveReplaces(f, issue, index, &nd)
	if err != nil {
		return err
	}
	challenged, err := challengesOnReplaced(ctx, nd.Replaces)
	if err != nil {
		return err
	}
	me, relay, owner, err := decideAuthor(ctx, f, issue, issues, nd, how, hardReplaced, challenged)
	if err != nil {
		return err
	}
	if err := workerScopeRefusal(ctx, me, issue, issues, nd.Attrs.Scope); err != nil {
		return err
	}
	if err := checkAttrs(ctx, issues, nd.Attrs, f.af.set["expires"]); err != nil {
		return err
	}

	d, err := tracker.AddDecisionAs(issue.FilePath, issue.Slug, nd, ctx.now(), decisionWrite(ctx, me, relay))
	if err != nil {
		return fmt.Errorf("failed to record decision: %w", err)
	}
	if len(challenged) > 0 {
		if err := resolveChallenges(ctx, issues, owner, challenged, tracker.ChallengeReplaced, d.Ref, *f.quote); err != nil {
			return fmt.Errorf("recorded %s, but: %w", d.Ref, err)
		}
	}

	stale := staleCitersOf(index, issue, nd.Replaces)
	out := decideOutput{Decision: d, StaleCiters: stale, Decisions: decisionsURL(ctx.Project)}
	if out.StaleCiters == nil {
		out.StaleCiters = []staleCiter{}
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, out)
	}
	printDecided(ctx, issue, index, nd, out, relay, challenged)
	return nil
}

// runDecideOnExisting runs the modes that change a recorded decision
// (--renew, --let-go, --confirm, --amend); handled is false when none is set.
func runDecideOnExisting(ctx *Context, f *decideFlags, issue *tracker.Issue, issues []*tracker.Issue) (handled bool, err error) {
	af := f.af
	renew, letGo := strings.TrimSpace(*f.renew), strings.TrimSpace(*f.letGo)
	if renew != "" || letGo != "" {
		others := f.newDecision() || *f.confirm != "" || *f.amend != ""
		for _, k := range []string{"scope", "at", "paths", "hard", "soft"} {
			others = others || af.set[k]
		}
		switch {
		case renew != "" && letGo != "":
			return true, fmt.Errorf("--renew and --let-go together: renew keeps the decision in force, let go closes it out; pick one")
		case others || (letGo != "" && af.set["expires"]):
			return true, fmt.Errorf("--renew takes only --expires and --quote, --let-go only --quote: they change only the decision's expires: or ended:")
		case renew != "" && strings.TrimSpace(*af.expires) == "":
			return true, fmt.Errorf("--renew %s needs --expires YYYY-MM-DD: the new last day it is in force\n\nExample:\n  issue-cli decide %s --renew %s --expires %s", renew, issue.Slug, renew, ctx.now().AddDate(0, 0, 90).Format("2006-01-02"))
		case renew != "":
			return true, runDecideExpiry(ctx, issue, issues, renew, *f.quote, expiryAct{flag: "--renew", expires: strings.TrimSpace(*af.expires)})
		default:
			return true, runDecideExpiry(ctx, issue, issues, letGo, *f.quote, expiryAct{flag: "--let-go"})
		}
	}
	if strings.TrimSpace(*f.confirm) != "" {
		if f.newDecision() || af.any() || *f.amend != "" {
			return true, fmt.Errorf("--confirm takes only --quote: it records the human's words on %s as it stands (to make it hard after: decide %s --amend %s --hard)", *f.confirm, issue.Slug, *f.confirm)
		}
		return true, runDecideConfirm(ctx, issue, issues, *f.confirm, *f.quote)
	}
	if amend := strings.TrimSpace(*f.amend); amend != "" {
		if *f.text != "" || *f.how != "" {
			return true, fmt.Errorf("--amend changes only %s's attribute group; its text, how and quote stay as recorded. To change what was decided, record a new decision that replaces it:\n  %s",
				amend, tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli decide %s --replaces %s --text \"…\"", issue.Slug, amend)))
		}
		if *f.deferred || *f.provisional || len(f.replaces) > 0 || len(f.refs) > 0 {
			return true, fmt.Errorf("--amend changes only the attribute group (--scope, --hard, --soft, --at, --paths, --expires); --deferred, --provisional, --replaces and --ref make a new decision")
		}
		return true, runDecideAmend(ctx, issue, issues, amend, *f.quote, af)
	}
	return false, nil
}

// newDecisionFromFlags is the decision the flags describe, with its how
// (YOLO, provisional) and attributes, validated.
func newDecisionFromFlags(ctx *Context, f *decideFlags, issue *tracker.Issue) (tracker.NewDecision, string, error) {
	how := *f.how
	if strings.TrimSpace(*f.quote) == "" {
		if _, on, _ := yolo.Active(yoloRoot(ctx.Project), ctx.Project.Slug, ctx.now()); on {
			how = "YOLO" // made without the owner's words while YOLO is on: the Decisions log asks them later
		}
	}
	if *f.provisional {
		how = tracker.MarkProvisional(how)
	}
	nd := tracker.NewDecision{Text: *f.text, How: how, Quote: *f.quote, Deferred: *f.deferred, Refs: f.refs}
	if err := tracker.ValidateNewDecision(nd); err != nil {
		return nd, how, fmt.Errorf("%w\n\nExample:\n  issue-cli decide %s --text \"Gold resets each stage.\" --how chat", err, issue.Slug)
	}
	var err error
	if nd.Attrs, err = f.af.apply(tracker.DecisionAttrs{Scope: tracker.ScopeIssue}); err != nil {
		return nd, how, err
	}
	return nd, how, nil
}

// resolveReplaces fills nd.Replaces from --replaces and returns the hard
// decisions among them, whose hard, scope and paths the new one inherits.
func resolveReplaces(f *decideFlags, issue *tracker.Issue, index *tracker.DecisionIndex, nd *tracker.NewDecision) ([]*tracker.DecisionEntry, error) {
	var hardReplaced []*tracker.DecisionEntry
	for _, raw := range f.replaces {
		ref := tracker.NormalizeDecisionRef(issue.Slug, raw)
		if ref == "" {
			return nil, fmt.Errorf("--replaces %q is not a decision ref; use <slug>#D-n (or D-n in this issue)", raw)
		}
		if index.Lookup(ref) == nil {
			refSlug, _, _ := strings.Cut(ref, "#")
			return nil, fmt.Errorf("--replaces %s: no such decision\n\nList the decisions in that issue:\n  issue-cli decisions --issue %s", ref, refSlug)
		}
		nd.Replaces = append(nd.Replaces, ref)
		if e := index.Lookup(ref); e.Hard {
			hardReplaced = append(hardReplaced, e)
		}
	}
	if err := inheritFromHard(f.af, hardReplaced, nd); err != nil {
		return nil, err
	}
	return hardReplaced, nil
}

// inheritFromHard: a decision replacing a hard one inherits hard, scope and
// paths: unless the command sets them (--soft drops hard: still the owner's
// act).
func inheritFromHard(af *attrFlags, hardReplaced []*tracker.DecisionEntry, nd *tracker.NewDecision) error {
	if len(hardReplaced) == 0 {
		return nil
	}
	if !af.set["hard"] && !af.set["soft"] {
		nd.Attrs.Hard = true
	}
	if !af.set["scope"] {
		scope := hardReplaced[0].ScopeOrDefault()
		for _, e := range hardReplaced[1:] {
			if e.ScopeOrDefault() != scope {
				return fmt.Errorf("--replaces: the hard decisions it replaces have different scopes (%s, %s): set the new one's with --scope", scope, e.ScopeOrDefault())
			}
		}
		nd.Attrs.Scope = scope
	}
	if !af.set["paths"] && nd.Attrs.Hard {
		seen := map[string]bool{}
		for _, e := range hardReplaced {
			for _, p := range e.Paths {
				if !seen[p] {
					seen[p] = true
					nd.Attrs.Paths = append(nd.Attrs.Paths, p)
				}
			}
		}
	}
	return nil
}

// challengesOnReplaced is the open challenges on the decisions replaced:
// replacing a decision with an open challenge answers the challenge, the
// owner's act even for a soft decision.
func challengesOnReplaced(ctx *Context, replaces []string) ([]tracker.Challenge, error) {
	var challenged []tracker.Challenge
	if len(replaces) == 0 {
		return nil, nil
	}
	open, err := tracker.LoadOpenChallenges(ctx.Project.IssueDir)
	if err != nil {
		return nil, err
	}
	for _, ref := range replaces {
		challenged = append(challenged, tracker.ChallengesOn(open, ref)...)
	}
	return challenged, nil
}

// decideAuthor is who records the decision: this session, or the owner
// relayed when the decision is the owner's act (a partner's gate answer, a
// hard decision, replacing a hard or challenged one).
func decideAuthor(ctx *Context, f *decideFlags, issue *tracker.Issue, issues []*tracker.Issue, nd tracker.NewDecision, how string, hardReplaced []*tracker.DecisionEntry, challenged []tracker.Challenge) (Identity, *tracker.DecisionRelay, ownerActRules, error) {
	me := whoAmI(ctx.Project, issues)
	var relay *tracker.DecisionRelay
	var owner ownerActRules
	// The owner's answer to a partner's gate is the owner's act too
	// (docs/departments.md#the-owners-answer): a worker writes the partner's
	// approval only after it, so it can't record it itself.
	partnerAnswer := false
	for _, ref := range nd.Refs {
		partnerAnswer = partnerAnswer || partner.IsAnswerRef(ref)
	}
	if partnerAnswer {
		owner = ownerActFor(ctx, issue, issues, *f.quote)
		if owner.err != nil {
			return me, relay, owner, fmt.Errorf("--ref %s… records the owner's answer to a partner's gate: the owner answers on Needs you or the Station, a lead relays their words with --quote. %w", partner.ApprovedRefPrefix, owner.err)
		}
		me, relay = owner.me, owner.relay
	}
	if nd.Attrs.Hard || len(hardReplaced) > 0 || len(challenged) > 0 {
		owner = ownerActFor(ctx, issue, issues, *f.quote)
		if owner.err != nil {
			if len(hardReplaced) == 0 && !nd.Attrs.Hard {
				return me, relay, owner, ownerChallengeRefusal(owner.err)
			}
			return me, relay, owner, owner.err
		}
		if nd.Attrs.Hard && (*f.provisional || tracker.NeedsOwnerWords(tracker.Decision{How: how, Quote: strings.TrimSpace(*f.quote), Text: nd.Text})) {
			return me, relay, owner, fmt.Errorf("a hard decision needs the owner's words on the line: record it soft (no --hard), get the owner's words (decide %s --confirm D-n --quote \"…\"), then make it hard (decide %s --amend D-n --hard)", issue.Slug, issue.Slug)
		}
		me, relay = owner.me, owner.relay
	}
	return me, relay, owner, nil
}

// staleCitersOf is the open issues other than this one still citing a
// decision it replaces.
func staleCitersOf(index *tracker.DecisionIndex, issue *tracker.Issue, replaces []string) []staleCiter {
	var stale []staleCiter
	for _, ref := range replaces {
		for _, citer := range index.Lookup(ref).CitedOpen {
			if citer.Slug != issue.Slug {
				stale = append(stale, staleCiter{Slug: citer.Slug, Status: citer.Status, Cites: ref})
			}
		}
	}
	return stale
}

// printDecided is decide's text output for a recorded decision.
func printDecided(ctx *Context, issue *tracker.Issue, index *tracker.DecisionIndex, nd tracker.NewDecision, out decideOutput, relay *tracker.DecisionRelay, challenged []tracker.Challenge) {
	d, stale := out.Decision, out.StaleCiters
	fmt.Fprintf(ctx.Stdout, "✓ Recorded %s\n", d.Ref)
	fmt.Fprintln(ctx.Stdout, d.Raw)
	fmt.Fprintln(ctx.Stdout, attrsSummary(d.DecisionAttrs))
	if relay != nil {
		fmt.Fprintf(ctx.Stdout, "Relayed the owner's words in a decision: comment on %s%s.\n", issue.Slug, yoloNote(relay))
	}
	for _, c := range challenged {
		fmt.Fprintf(ctx.Stdout, "Resolved %s's challenge on %s (replaced by %s).\n", c.Issue, c.Ref, d.Ref)
	}
	for _, ref := range nd.Replaces {
		fmt.Fprintf(ctx.Stdout, "Replaced %s.", ref)
		var lines []string
		for _, s := range stale {
			if s.Cites == ref {
				lines = append(lines, fmt.Sprintf("  %s (%s)", s.Slug, s.Status))
			}
		}
		if len(lines) == 0 {
			fmt.Fprintln(ctx.Stdout, " No open issue cites it.")
			continue
		}
		fmt.Fprintln(ctx.Stdout, " Open issues still citing it:")
		fmt.Fprintln(ctx.Stdout, strings.Join(lines, "\n"))
	}
	for _, ref := range nd.Replaces {
		if old := index.Lookup(ref); tracker.NeedsOwnerWords(old.Decision) && old.Slug == issue.Slug {
			fmt.Fprintf(ctx.Stdout, "To only add the human's words to a decision, keep its D-n instead: issue-cli decide %s --confirm %s --quote \"…\"\n", old.Slug, old.ID)
		}
	}
	if len(stale) > 0 {
		fmt.Fprintf(ctx.Stdout, "Next: revise those issues to cite %s, or leave them for the human (they show as stale in %s).\n", d.Ref, out.Decisions)
	}
	fmt.Fprintf(ctx.Stdout, "Cite this decision from dependent issues as %s.\n", d.Ref)
	if d.ScopeOrDefault() == tracker.ScopeIssue && !d.Hard {
		fmt.Fprintf(ctx.Stdout, "It reaches this issue, issues below it and issues citing it. To reach more: %s\n",
			tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli decide %s --amend %s --scope system:<S>", issue.Slug, d.ID)))
	}
}

// runDecideConfirm records the human's words on an existing decision.
func runDecideConfirm(ctx *Context, issue *tracker.Issue, issues []*tracker.Issue, id, quote string) error {
	if strings.TrimSpace(quote) == "" {
		return fmt.Errorf("--confirm needs --quote: the human's own words confirming it\n\nExample:\n  issue-cli decide %s --confirm %s --quote \"Yes, keep it.\"", issue.Slug, id)
	}
	ref := tracker.NormalizeDecisionRef(issue.Slug, id)
	if ref == "" || !strings.HasPrefix(ref, issue.Slug+"#") {
		return fmt.Errorf("--confirm %q: want a D-n of this issue", id)
	}
	_, num, _ := strings.Cut(ref, "#")
	e := tracker.BuildDecisionIndex(issues, tracker.ClosedIssueFunc(ctx.Project)).Lookup(ref)
	switch {
	case e == nil:
		return fmt.Errorf("--confirm %s: no such decision\n\nList the decisions in this issue:\n  issue-cli decisions --issue %s", ref, issue.Slug)
	case e.ReplacedBy != nil:
		return fmt.Errorf("--confirm %s: it is superseded by %s; confirm that one", ref, e.ReplacedBy.Ref)
	}
	// Confirming a challenged decision answers the challenge (keep): the
	// owner's act.
	challenged, err := openChallengesFor(ctx, ref, "")
	if err != nil {
		return err
	}
	me := whoAmI(ctx.Project, issues)
	var owner ownerActRules
	if len(challenged) > 0 {
		if owner = ownerActFor(ctx, issue, issues, quote); owner.err != nil {
			return ownerChallengeRefusal(owner.err)
		}
		me = owner.me
	}
	d, err := tracker.ConfirmDecisionAs(issue.FilePath, issue.Slug, num, quote, false, ctx.now(), decisionWrite(ctx, me, nil))
	if errors.Is(err, tracker.ErrDecisionConfirmed) {
		return fmt.Errorf("--confirm %s: it already has the human's words (no provisional mark); nothing to do", ref)
	}
	if err != nil {
		return fmt.Errorf("failed to confirm decision: %w", err)
	}
	if len(challenged) > 0 {
		if err := resolveChallenges(ctx, issues, owner, challenged, tracker.ChallengeKept, "", quote); err != nil {
			return fmt.Errorf("confirmed %s, but: %w", d.Ref, err)
		}
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, decideOutput{Decision: d, StaleCiters: []staleCiter{}, Decisions: decisionsURL(ctx.Project)})
	}
	fmt.Fprintf(ctx.Stdout, "✓ Confirmed %s\n", d.Ref)
	fmt.Fprintln(ctx.Stdout, d.Raw)
	return nil
}
