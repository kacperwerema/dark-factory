package main

import (
	"flag"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var decisionsCommand = &Command{
	Name:      "decisions",
	ShortHelp: "List the project's decisions index (D-n lines, citations, replaced/stale)",
	LongHelp: `List every D-n decision in the project, newest first, with its state:
active, deferred, replaced, or stale (replaced but still cited by open issues).

  --system S       only decisions recorded in issues of system S
  --state X        active | expired | deferred | replaced | stale | provisional
                   (expired: past its expires: day, not replaced; an
                   expired hard one waits on the owner until renewed or
                   let go, and the listing prints both commands;
                   provisional: active, marked YOLO or provisional, not
                   confirmed by the owner)
  --issue <slug>   only decisions recorded in this issue (also
                   decisions <slug>)
  --in-force <slug>
                   the decisions in force for that issue: not replaced,
                   deferred or expired, at: naming its status, and a scope
                   that reaches it (own, parent, cites, system, department,
                   type, project); hard first. Reads only.
  --status S       with --in-force: at status S (default the issue's own)
  --touched <slug> the decisions_respected audit: the hard decisions whose
                   paths: the issue's branch changes. Reads only.
                   --in-force and --touched with no slug (or "") take the
                   session's issue (ISSUE_VIEWER_ISSUE_SLUG).
  --lead ceo|<department>
                   the decisions in force for a lead: project scope for the
                   CEO, project and department:<key> for a department's
                   lead (at: not filtered). Reads only.

issue-cli decisions log [--ref <slug>#D-n] [--issue <slug>] [--since YYYY-MM-DD] [--json]
                   the audit log (<issues>/.decisions/log.jsonl) in time
                   order: recorded, amended, confirmed, replaced, the
                   briefings that carried a decision (injected), the gates
                   a decision held (held: refused, or passed under YOLO).
                   Writes that did not land are left out. Reads only.

issue-cli decisions drift [--record] [--since <commit>] [--json]
                   the drift sweep, as markdown: open issues citing
                   replaced or expired refs; hard decisions whose paths:
                   changed on main since the last sweep in commits whose
                   issue (a Refs: line, else the work branch that made it)
                   doesn't cite them; "Settled rules" lines in the docs
                   naming replaced or expired refs (file:line); provisional
                   decisions older than 14 days that reach beyond their
                   issue. Reads only; --record also moves the last-sweep
                   mark (<issues>/.decisions/drift.json) to main's head, as
                   the decision-drift job (brief: builtin:decision-drift)
                   does. No mark: main's last 14 days.

start, show and the worker and lead briefings carry the capped view of
--in-force (--lead for leads) as "Decisions in force": hard ones always,
soft ones up to decisions: brief_cap: (12), the rest as a count line. The
lead briefs list each hard one as its ref and title and the soft ones as one
count line naming --lead.

The same index is the viewer's Decisions tab (/p/<project>/decisions).

Examples:
  issue-cli decisions --state stale
  issue-cli decisions --issue sim/gdd-match-phases --json
  issue-cli decisions sim/gdd-match-phases
  issue-cli decisions --in-force sim/creep-camps --status "in progress"
  issue-cli decisions --lead ceo
  issue-cli decisions log --ref sim/gdd-match-phases#D-2 --since 2026-10-01`,
	Run: runDecisions,
}

type decisionRow struct {
	tracker.Decision
	State       string   `json:"state"`
	System      string   `json:"system"`
	Status      string   `json:"issue_status"`
	ReplacedBy  string   `json:"replaced_by,omitempty"`
	CitedOpen   []string `json:"cited_by_open"`
	CitedClosed int      `json:"cited_by_closed"`
	// WaitsOnOwner: an expired hard decision nobody renewed or let go.
	WaitsOnOwner bool `json:"waits_on_owner,omitempty"`
}

// bareSlugFlags writes each of the named slug flags that has no value
// (last, or followed by another flag or "--") as --name=, so the parse
// doesn't take the next flag, or the "--" flagsFirst adds, as its slug.
func bareSlugFlags(args []string, names ...string) []string {
	out := slices.Clone(args)
	for i, a := range out {
		if a == "--" {
			break
		}
		if !isFlagToken(a) || strings.Contains(a, "=") || !slices.Contains(names, strings.TrimLeft(a, "-")) {
			continue
		}
		if i+1 == len(out) || out[i+1] == "--" || isFlagToken(out[i+1]) {
			out[i] = "--" + strings.TrimLeft(a, "-") + "="
		}
	}
	return out
}

// sessionSlugFlag fills a slug flag given with no value (or the empty one
// "$ISSUE_VIEWER_ISSUE_SLUG" expands to outside a session) from the
// session's issue; with no session it asks for the slug.
func sessionSlugFlag(ctx *Context, fs *flag.FlagSet, name string, val *string) error {
	set := false
	fs.Visit(func(f *flag.Flag) { set = set || f.Name == name })
	if !set || strings.TrimSpace(*val) != "" {
		return nil
	}
	own := ownSlugEnv()
	if own == "" {
		return &usageError{msg: fmt.Sprintf("--%s: give the issue's slug: issue-cli decisions --%s <slug> (no session issue: %s is unset)", name, name, tracker.OwnSlugEnv)}
	}
	noteOwnSlug(ctx, own)
	*val = own
	return nil
}

func runDecisions(ctx *Context, args []string) error {
	if len(args) > 0 && args[0] == "log" {
		return runDecisionsLog(ctx, args[1:])
	}
	if len(args) > 0 && args[0] == "drift" {
		return runDecisionsDrift(ctx, args[1:])
	}
	fs := newFlagSet("decisions", ctx)
	f := decisionsFlags{
		system:  fs.String("system", "", "only decisions recorded in issues of this system"),
		state:   fs.String("state", "", "active | expired | deferred | replaced | stale | provisional"),
		issue:   fs.String("issue", "", "only decisions recorded in this issue"),
		inForce: fs.String("in-force", "", "<slug>: the decisions in force for this issue"),
		status:  fs.String("status", "", "with --in-force: at this status (default the issue's own)"),
		lead:    fs.String("lead", "", "ceo|<department>: the decisions in force for that lead"),
		touched: fs.String("touched", "", "<slug>: the hard decisions whose paths: the issue's branch changes (the decisions_respected audit)"),
	}
	if err := parseFlagsArgs(ctx, fs, bareSlugFlags(args, "in-force", "touched"), maxArgs(1)); err != nil {
		return err
	}
	for _, sf := range []struct {
		name string
		val  *string
	}{{"in-force", f.inForce}, {"touched", f.touched}} {
		if err := sessionSlugFlag(ctx, fs, sf.name, sf.val); err != nil {
			return err
		}
	}
	// decisions <slug> is --issue <slug>, the way decide <slug> names one.
	switch fs.NArg() {
	case 0:
	case 1:
		pos := fs.Arg(0)
		if *f.issue != "" && !strings.EqualFold(strings.TrimSpace(*f.issue), strings.TrimSpace(pos)) {
			return fmt.Errorf("decisions %s --issue %s: name one issue", pos, *f.issue)
		}
		*f.issue = pos
	}
	if handled, err := runDecisionsMode(ctx, f); handled {
		return err
	}
	if *f.status != "" {
		return fmt.Errorf("--status goes with --in-force <slug>")
	}
	state := strings.ToLower(strings.TrimSpace(*f.state))
	switch state {
	case "", tracker.DecisionActive, tracker.DecisionExpired, tracker.DecisionDeferred, tracker.DecisionReplaced, tracker.DecisionStale, tracker.DecisionProvisional:
	default:
		return fmt.Errorf("--state %q: want active, expired, deferred, replaced, stale or provisional", *f.state)
	}
	rows, recorded, err := decisionRows(ctx, *f.system, *f.issue, state)
	if err != nil {
		return err
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, rows)
	}
	printDecisionRows(ctx, rows, recorded)
	return nil
}

// decisionsFlags are the decisions command's flags.
type decisionsFlags struct {
	system, state, issue, inForce, status, lead, touched *string
}

// runDecisionsMode runs --touched, --lead or --in-force, whichever is given
// (in that order), after checking it was given only with the flags it
// takes; handled is false when none is.
func runDecisionsMode(ctx *Context, f decisionsFlags) (handled bool, err error) {
	if slug := strings.TrimSpace(*f.touched); slug != "" {
		if *f.system != "" || *f.state != "" || *f.issue != "" || *f.inForce != "" || *f.status != "" || *f.lead != "" {
			return true, fmt.Errorf("--touched takes only --json")
		}
		return true, runDecisionsTouched(ctx, slug)
	}
	if lead := strings.TrimSpace(*f.lead); lead != "" {
		if *f.system != "" || *f.state != "" || *f.issue != "" || *f.inForce != "" || *f.status != "" {
			return true, fmt.Errorf("--lead takes only --json")
		}
		return true, runDecisionsLead(ctx, lead)
	}
	if strings.TrimSpace(*f.inForce) != "" {
		if *f.system != "" || *f.state != "" || *f.issue != "" {
			return true, fmt.Errorf("--in-force takes only --status and --json")
		}
		return true, runDecisionsInForce(ctx, strings.TrimSpace(*f.inForce), strings.TrimSpace(*f.status))
	}
	return false, nil
}

// decisionRows are the recorded decisions matching the system, issue and
// state filters (each empty for any); recorded is how many there are in all.
func decisionRows(ctx *Context, system, issue, state string) (rows []decisionRow, recorded int, err error) {
	today := ctx.now()

	issues, err := tracker.LoadIssues(ctx.Project.IssueDir)
	if err != nil {
		return nil, 0, fmt.Errorf("cannot load issues: %w", err)
	}
	onlyIssue := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(issue), ".md"))
	if onlyIssue != "" {
		found := false
		for _, i := range issues {
			if i.Slug == onlyIssue {
				found = true
				break
			}
		}
		if !found {
			if _, _, err := findIssueOrErr(ctx, onlyIssue); err != nil {
				return nil, 0, err
			}
		}
	}

	index := tracker.BuildDecisionIndex(issues, tracker.ClosedIssueFunc(ctx.Project))
	rows = []decisionRow{}
	for _, e := range index.Entries {
		if system != "" && !strings.EqualFold(e.Issue.System, system) {
			continue
		}
		if onlyIssue != "" && e.Slug != onlyIssue {
			continue
		}
		if !matchesDecisionState(e, state, today) {
			continue
		}
		row := decisionRow{Decision: e.Decision, State: e.StateOn(today), WaitsOnOwner: e.WaitsOnOwner(today), System: e.Issue.System, Status: e.Issue.Status, CitedOpen: []string{}, CitedClosed: len(e.CitedClosed)}
		if e.ReplacedBy != nil {
			row.ReplacedBy = e.ReplacedBy.Ref
		}
		for _, c := range e.CitedOpen {
			row.CitedOpen = append(row.CitedOpen, c.Slug)
		}
		rows = append(rows, row)
	}
	return rows, len(index.Entries), nil
}

// printDecisionRows prints the decisions list; recorded is how many
// decisions there are before the filters, for the empty list's line.
func printDecisionRows(ctx *Context, rows []decisionRow, recorded int) {
	if len(rows) == 0 {
		if recorded == 0 {
			fmt.Fprintln(ctx.Stdout, "No decisions recorded yet. Record one with: issue-cli decide <slug> --text \"...\"")
		} else {
			fmt.Fprintln(ctx.Stdout, "No decisions match these filters.")
		}
		return
	}
	fmt.Fprintf(ctx.Stdout, "== Decisions (%d) ==\n", len(rows))
	stale := 0
	for _, r := range rows {
		fmt.Fprintf(ctx.Stdout, "%s · %s · %s · cited %d open/%d closed\n", r.Ref, r.Date.Format("2006-01-02"), decisionStateLabel(r), len(r.CitedOpen), r.CitedClosed)
		fmt.Fprintf(ctx.Stdout, "    %s\n", truncateRunes(r.Text, 120))
		if r.WaitsOnOwner {
			fmt.Fprintf(ctx.Stdout, "    renew: %s\n    let go: %s\n",
				tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli decide %s --renew %s --expires YYYY-MM-DD --quote \"…\"", r.Slug, r.ID)),
				tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli decide %s --let-go %s --quote \"…\"", r.Slug, r.ID)))
		}
		if len(r.Refs) > 0 {
			fmt.Fprintf(ctx.Stdout, "    ref %s\n", strings.Join(r.Refs, ", "))
		}
		if r.ReplacedBy != "" {
			fmt.Fprintf(ctx.Stdout, "    replaced by %s\n", r.ReplacedBy)
		}
		if r.State == tracker.DecisionStale {
			fmt.Fprintf(ctx.Stdout, "    still cited by: %s\n", strings.Join(r.CitedOpen, ", "))
			stale++
		}
	}
	if stale > 0 {
		fmt.Fprintln(ctx.Stdout, tracker.InjectProject(ctx.Project, driftHint))
	}
}

// decisionStateLabel is a decision row's state with its marks: when it
// expired or was let go, owner's words, hard, waiting, scope.
func decisionStateLabel(r decisionRow) string {
	state := r.State
	if state == tracker.DecisionStale {
		state = "replaced · stale"
	}
	if r.State == tracker.DecisionExpired {
		state += " after " + r.Expires
		if r.Ended != "" {
			state += " · let go " + r.Ended
		}
	}
	if r.State == tracker.DecisionActive && tracker.NeedsOwnerWords(r.Decision) {
		state += " · needs owner's words"
	}
	if r.Hard {
		state += " · hard"
	}
	if r.WaitsOnOwner {
		state += " · waits for the owner"
	}
	if sc := r.ScopeOrDefault(); sc != tracker.ScopeIssue {
		state += " · scope " + sc
	}
	return state
}

func matchesDecisionState(e *tracker.DecisionEntry, state string, today time.Time) bool {
	switch state {
	case "":
		return true
	case tracker.DecisionReplaced:
		return e.ReplacedBy != nil
	case tracker.DecisionProvisional:
		return e.ProvisionalOn(today)
	default:
		return e.StateOn(today) == state
	}
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// decisionsURL links the viewer's Decisions tab.
func decisionsURL(proj *tracker.Project) string {
	base := viewerBaseURL(proj)
	if proj != nil {
		return fmt.Sprintf("%s/p/%s/decisions", base, proj.Slug)
	}
	return base + "/decisions"
}

// printReplacedCitations warns when the issue builds on decisions that have
// since been replaced, so a re-dispatched agent knows the issue needs revision.
func printReplacedCitations(ctx *Context, issue *tracker.Issue, issues []*tracker.Issue) {
	if !strings.Contains(issue.BodyRaw, "#D-") {
		return
	}
	index := tracker.BuildDecisionIndex(issues, nil)
	var lines []string
	for _, e := range index.Cited(issue.Slug) {
		if e.ReplacedBy != nil && e.Slug != issue.Slug {
			lines = append(lines, fmt.Sprintf("  %s → replaced by %s: %s", e.Ref, e.ReplacedBy.Ref, truncateRunes(e.ReplacedBy.Text, 100)))
		}
	}
	if len(lines) == 0 {
		return
	}
	fmt.Fprintf(ctx.Stdout, "== Cites replaced decisions (%d) ==\n", len(lines))
	fmt.Fprintln(ctx.Stdout, strings.Join(lines, "\n"))
	fmt.Fprintln(ctx.Stdout, "Revise this issue to follow the newer decisions and cite them instead.")
	fmt.Fprintln(ctx.Stdout)
}

type inForceRow struct {
	decisionRow
	Why string `json:"why"`
}

// runDecisionsInForce lists the decisions in force for one issue at a
// status: what reaches it by scope and at:, hard first. It only reads.
func runDecisionsInForce(ctx *Context, slug, status string) error {
	pinClock(ctx)
	issue, list, index, err := inForceIndex(ctx, slug, status)
	if err != nil {
		return err
	}
	if status == "" {
		status = issue.Status
	}
	if len(list) == 0 && !ctx.JSONOutput {
		fmt.Fprintf(ctx.Stdout, "None in force for %s at %s. A decision reaches an issue by its scope:\n  %s\n", issue.Slug, status,
			tracker.InjectProject(ctx.Project, "issue-cli decide <slug> --amend D-n --scope system:<S>|project|department:<key>|type:<t>"))
		printExpiredReaching(ctx, index, issue, status)
		return nil
	}
	if err := printInForce(ctx, list, fmt.Sprintf("%s at %s", issue.Slug, status)); err != nil || ctx.JSONOutput {
		return err
	}
	printExpiredReaching(ctx, index, issue, status)
	return nil
}

// printExpiredReaching notes the decisions that would reach the issue but
// have expired, with the command that lists them.
func printExpiredReaching(ctx *Context, index *tracker.DecisionIndex, issue *tracker.Issue, status string) {
	today := ctx.now()
	n := 0
	for _, f := range tracker.InForce(index, issue, status, tracker.InForceOptions{Department: ctx.Project.DepartmentOf}) {
		if f.Entry.ExpiredOn(today) {
			n++
		}
	}
	if n > 0 {
		fmt.Fprintf(ctx.Stdout, "%s out of force by its expires: date: %s\n", pluralWord(n, "1 more decision is", fmt.Sprintf("%d more decisions are", n)),
			tracker.InjectProject(ctx.Project, "issue-cli decisions --state expired"))
	}
}

// runDecisionsLead lists the decisions in force for a lead: ceo, or a
// department's key. It only reads.
func runDecisionsLead(ctx *Context, lead string) error {
	dept := ""
	if !strings.EqualFold(lead, "ceo") {
		d := ctx.Project.DepartmentByKey(lead)
		if d == nil {
			return fmt.Errorf("--lead %q: want ceo or a department key (issue-cli department list)", lead)
		}
		dept = d.Name
	}
	issues, err := tracker.LoadIssues(ctx.Project.IssueDir)
	if err != nil {
		return fmt.Errorf("cannot load issues: %w", err)
	}
	index := tracker.BuildDecisionIndex(issues, tracker.ClosedIssueFunc(ctx.Project))
	list := tracker.InForceLead(index, dept, ctx.now())
	label := "the CEO (project scope)"
	if dept != "" {
		label = fmt.Sprintf("the %s lead (project and department:%s)", dept, tracker.DepartmentKey(dept))
	}
	if len(list) == 0 && !ctx.JSONOutput {
		fmt.Fprintf(ctx.Stdout, "None in force for %s. A decision reaches a lead by its scope:\n  %s\n", label,
			tracker.InjectProject(ctx.Project, "issue-cli decide <slug> --amend D-n --scope project|department:<key>"))
		return nil
	}
	return printInForce(ctx, list, label)
}

// inForceList is InForce for slug at status ("" the issue's own), with the
// project's department lookup and today's date: the one list start, show,
// the briefing and decisions --in-force all read.
func inForceList(ctx *Context, slug, status string) (*tracker.Issue, []tracker.InForceEntry, error) {
	issue, list, _, err := inForceIndex(ctx, slug, status)
	return issue, list, err
}

// inForceIndex is inForceList with the index it read.
func inForceIndex(ctx *Context, slug, status string) (*tracker.Issue, []tracker.InForceEntry, *tracker.DecisionIndex, error) {
	issue, issues, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return nil, nil, nil, err
	}
	if status == "" {
		status = issue.Status
	}
	index := tracker.BuildDecisionIndex(issues, tracker.ClosedIssueFunc(ctx.Project))
	return issue, tracker.InForce(index, issue, status, tracker.InForceOptions{Department: ctx.Project.DepartmentOf, Today: ctx.now()}), index, nil
}

// printInForce prints an in-force list in full (or as JSON), hard first.
func printInForce(ctx *Context, list []tracker.InForceEntry, label string) error {
	rows := []inForceRow{}
	hard := 0
	for _, f := range list {
		e := f.Entry
		row := inForceRow{decisionRow: decisionRow{Decision: e.Decision, State: e.State, System: e.Issue.System, Status: e.Issue.Status, CitedOpen: []string{}, CitedClosed: len(e.CitedClosed)}, Why: f.Why}
		for _, c := range e.CitedOpen {
			row.CitedOpen = append(row.CitedOpen, c.Slug)
		}
		if e.Hard {
			hard++
		}
		rows = append(rows, row)
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, rows)
	}
	fmt.Fprintf(ctx.Stdout, "== Decisions in force for %s (%d: %d hard) ==\n", label, len(rows), hard)
	for _, r := range rows {
		strength := "soft"
		if r.Hard {
			strength = "hard"
		}
		fmt.Fprintf(ctx.Stdout, "%s · %s · %s · %s\n", r.Ref, strength, r.ScopeOrDefault(), r.Why)
		fmt.Fprintf(ctx.Stdout, "    %s\n", truncateRunes(r.Text, 120))
	}
	return nil
}
