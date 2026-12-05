package main

import (
	"fmt"
	"github.com/kacperwerema/dark-factory/internal/tokens"
	"io"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/ci"
	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var startCommand = &Command{
	Name:      "start",
	ShortHelp: "*** USE THIS TO BEGIN WORK *** Picks up an issue from any status — claims, advances handoff states, shows checklist + next steps",
	LongHelp: `Pick up an issue at any status: claim it, advance through handoff statuses
when human-approved, and print the checklist + next steps.

Handoff statuses (backlog, human-testing) auto-advance to the next work status
when the matching approval is present — e.g. start on an approved backlog issue
moves it to "in progress" and consumes the approval. This advance is announced
with a prominent AUTO-ADVANCED banner so it is never silent. Without the
approval, start fails without changing anything, unless YOLO is on and would pass the
gate as transition does (see 'issue-cli yolo status'). From any non-handoff status,
start only claims the issue and leaves the status unchanged.

When the approval is missing, tell the human what to approve, then stop and
end your turn. The viewer's approve button nudges your session to resume;
re-run start then.

In the session a dispatch started for the issue (ISSUE_VIEWER_ISSUE_SLUG
names it and its dispatch-prompt.txt is there), start leaves out what that
briefing already holds: the status guidance, the decisions and memories it
carried, the open branches. It prints the claim, the checklist, Next and
what came since: new comments, new decisions, memories the briefing lacks.
The lead's "lead:" comments from before the briefing print too, under
"Lead comments": the briefing holds the body, not the comments.
--full prints everything, as start does anywhere else, with every "lead:"
comment.

Examples:
  issue-cli start <slug>
  issue-cli start <slug> --assignee my-bot
  issue-cli start <slug> --full`,
	Run: runStart,
}

func init() {
	registerCommand(startCommand)
}

func runStart(ctx *Context, args []string) error {
	slug, rest, err := issueSlug(ctx, args, "start")
	if err != nil {
		return err
	}
	fs := newFlagSet("start", ctx)
	assigneeFlag := fs.String("assignee", "", "assignee name (default: derived from slug or AGENT_NAME)")
	fullFlag := fs.Bool("full", false, "print everything, also what the dispatch briefing already holds")
	if err := rejectRemovedWaitFlags(rest); err != nil {
		return err
	}
	if err := parseFlags(ctx, fs, rest); err != nil {
		return err
	}
	assignee := *assigneeFlag

	issue, issues, err := findIssueOrErr(ctx, slug)
	if err != nil {
		return err
	}
	if err := ownIssueOnly(ctx, issues, issue, "start"); err != nil {
		return err
	}
	wf, err := issueWorkflow(ctx, issue)
	if err != nil {
		return err
	}
	if assignee == "" {
		assignee = agentNameForSlug(issue.Slug)
	}

	gate, err := passStartYOLOGate(ctx, wf, issue, issues, assignee)
	if err != nil {
		return err
	}
	started, err := wf.StartIssueOnce(issue.FilePath, slug, assignee)
	if err != nil {
		return yoloRefusal(ctx.Stderr, gate, issue.Status, gate.To, ctx.now(), err)
	}
	issue = started.Issue
	var brief *dispatchBrief
	if !*fullFlag {
		brief = loadDispatchBrief(ctx.Project, issue)
	}
	// Start's output is a briefing: its size goes in the stats sidecar.
	counted := &countingWriter{w: ctx.Stdout}
	stdout := ctx.Stdout
	ctx.Stdout = counted
	defer func() { ctx.Stdout = stdout }()

	fmt.Fprintf(ctx.Stdout, "== Starting work on: %s ==\n", issue.Title)
	// The status after start's own move: Next below reads from it too.
	fmt.Fprintf(ctx.Stdout, "Status: %s%s\n", statusLabel(wf, started.ToStatus), typeLabel(wf))
	if wf.File != "" {
		fmt.Fprintf(ctx.Stdout, "Workflow file: %s\n", issueWorkflowFileLabel(ctx.Project, wf))
	}
	printDepartmentLine(ctx.Stdout, ctx.Project, issue, wf)
	printTypeWarnings(ctx.Stdout, wf, issue)
	printLeadLines(ctx, issue)
	if line := baseLine(issue); line != "" {
		fmt.Fprintln(ctx.Stdout, line)
	}
	printRedRoundsLine(ctx.Stdout, ctx, wf, issue)
	printStartDeps(ctx.Stdout, shipDeps(ctx, issue, issues))
	if line := ci.AgentLine(projectRoot(ctx.Project), wf); line != "" && !brief.hasCILine(line) {
		fmt.Fprintln(ctx.Stdout, line)
	}

	// A start that transitions is always a handoff auto-advance: StartIssueOnce
	// only sets a target status when the from-status is a handoff state. This is
	// the surprising part of `start`, so announce it with an unmissable banner
	// rather than a single quiet "✓ Status →" line.
	advanced := started.Transitioned && started.FromStatus != started.ToStatus
	if advanced {
		printAutoAdvanceBanner(ctx.Stdout, started.FromStatus, started.ToStatus, started.Result.ClearedApproval)
	}

	if advanced {
		printYOLOGate(ctx.Stdout, gate, started.FromStatus, started.ToStatus, ctx.now())
		// routing: stages: start out of the queue into build_from hands the
		// build to a fresh session unless this one runs on the build model.
		if wf.BuildHandoverOnly(started.ToStatus) {
			markFreshSession(ctx, wf, issue, started.FromStatus, started.ToStatus)
		}
	}

	if started.Claimed {
		fmt.Fprintf(ctx.Stdout, "✓ Claimed (assignee: %s)\n", assignee)
	} else if issue.Assignee != "" {
		fmt.Fprintf(ctx.Stdout, "Already claimed by: %s\n", issue.Assignee)
	}

	if !advanced {
		fmt.Fprintf(ctx.Stdout, "Status unchanged (%s is a work status — ready to pick up)\n", started.ToStatus)
	}
	if sections := sectionEffects(started.Result); len(sections) > 0 {
		for _, line := range sections {
			fmt.Fprintf(ctx.Stdout, "✓ %s\n", line)
		}
	} else if started.Result.BodyAppended {
		fmt.Fprintln(ctx.Stdout, "✓ Workflow content appended to issue body")
	}
	// When advanced, the banner already states the approval was consumed.
	if started.Result.ClearedApproval && !advanced {
		fmt.Fprintln(ctx.Stdout, "✓ Approval consumed")
	}

	fmt.Fprintf(ctx.Stdout, "file: %s\n\n", issue.FilePath)

	printWorkflowNextSteps(ctx, wf, issue, issues, brief)
	printCheckScriptHint(ctx.Stdout, ctx.Project, wf, issue)
	var refs, mems []string
	if brief != nil {
		printBriefOverlaps(ctx, brief, issue, issues)
		printStartMainHolds(ctx, brief, issue)
		printStartLeadComments(ctx, brief, issue)
		printBriefComments(ctx.Stdout, brief, issue)
		refs = printBriefDecisions(ctx, brief, issue, issues, started.ToStatus, wf)
		mems = printBriefMemories(ctx.Stdout, ctx, brief, issue)
		fmt.Fprintln(ctx.Stdout)
		fmt.Fprintln(ctx.Stdout, tracker.InjectProject(ctx.Project, briefFootnote))
	} else {
		printStartOverlaps(ctx, issue, issues)
		printStartMainHolds(ctx, nil, issue)
		printStartLeadComments(ctx, nil, issue)
		refs = printStartDecisions(ctx, issue, issues, started.ToStatus, wf)
		mems = printStartMemories(ctx.Stdout, ctx, issue)
		printStartRules(ctx)
		printStartWorkflowReminder(ctx.Stdout, wf)
	}
	b := tracker.Briefing{At: ctx.now(), Kind: tracker.BriefingStart, Status: started.ToStatus, Session: assignee,
		Bytes: counted.n, Tokens: tokens.EstimateBytes(counted.n), Memories: mems, Decisions: refs}
	if err := tracker.RecordBriefing(issue.FilePath, b); err != nil {
		fmt.Fprintf(ctx.Stderr, "warning: start's briefing was not recorded: %v\n", err)
	}
	return nil
}

// countingWriter counts the bytes written through it.
type countingWriter struct {
	w io.Writer
	n int
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += n
	return n, err
}

// passStartYOLOGate passes the gate start's handoff advance needs while YOLO
// is on, as transition does. The gate is judged as if start had already
// claimed the issue: start claims and advances in one step, so an unclaimed
// backlog issue (in design → backlog clears the assignee) still passes.
func passStartYOLOGate(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, issues []*tracker.Issue, assignee string) (yoloGate, error) {
	to := wf.StartTarget(issue.Status)
	if to == "" {
		return yoloGate{}, nil
	}
	candidate := *issue
	if candidate.Assignee == "" {
		candidate.Assignee = assignee
	}
	gate, err := passYOLOGate(ctx, wf, &candidate, issues, to, nil)
	gate.To = to
	return gate, err
}

// printAutoAdvanceBanner renders the prominent notice shown when `start`
// auto-advances a handoff status (backlog, human-testing) to the next work
// status. The advance is the surprising part of `start`, so it gets an
// unmissable block naming from → to and the approval it consumed, instead of a
// single quiet "✓ Status →" line.
func printAutoAdvanceBanner(w io.Writer, from, to string, approvalConsumed bool) {
	fmt.Fprintln(w)
	fmt.Fprintf(w, "⚠ AUTO-ADVANCED  %s → %s\n", from, to)
	if approvalConsumed {
		fmt.Fprintf(w, "  A %q approval was present, so start moved this issue forward and consumed it.\n", to)
	} else {
		fmt.Fprintf(w, "  start moved this issue forward from the %q handoff status.\n", from)
	}
	fmt.Fprintln(w, "  start advances handoff statuses; to only claim, the issue must not be pre-approved.")
	fmt.Fprintln(w)
}

func printStartWorkflowReminder(w io.Writer, wf *tracker.WorkflowConfig) {
	order := wf.GetStatusOrder()
	if len(order) == 0 {
		return
	}
	fmt.Fprintln(w)
	if wf.ActiveType != "" {
		fmt.Fprintf(w, "== Workflow lifecycle (type %s) ==\n", wf.ActiveType)
	} else {
		fmt.Fprintln(w, "== Workflow lifecycle ==")
	}
	fmt.Fprintf(w, "  %s\n", strings.Join(order, " → "))
	fmt.Fprintln(w, "Run 'issue-cli process workflow' or 'issue-cli process transitions' for details.")
}

// printWorkflowNextSteps prints the checklist, the status guidance and
// Next. With a dispatch brief, guidance the brief already holds is left
// out, and so is the tick hint (the brief's step 3 names check by id).
func printWorkflowNextSteps(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, issues []*tracker.Issue, brief *dispatchBrief) {
	w := ctx.Stdout
	total, checked := tracker.CountCheckboxes(issue.BodyRaw)
	if total > 0 {
		fmt.Fprintf(w, "== Checklist (%d/%d) ==\n", checked, total)
		owner := printIssueCheckboxes(ctx, w, issue, issue.BodyRaw)
		if brief == nil {
			printTickHint(w, issue.Slug, issue.BodyRaw, owner)
		}
		fmt.Fprintln(w)
	}

	var prompts []string
	if prompt := wf.StatusPrompt(issue.Status); prompt != "" {
		prompts = append(prompts, prompt)
	}
	prompts, rule := yoloGuidance(ctx, wf, issue.Slug, prompts)
	if brief != nil {
		prompts = brief.lacking(prompts)
		if brief.has(rule) {
			rule = ""
		}
	}
	if len(prompts) > 0 || rule != "" {
		fmt.Fprintln(w, "== Current Status Guidance ==")
		for _, prompt := range prompts {
			fmt.Fprintf(w, "- %s\n", prompt)
		}
		if rule != "" {
			fmt.Fprintf(w, "- %s\n", rule)
		}
		fmt.Fprintln(w)
	}
	if isShipStatus(wf, issue.Status) {
		printShippingBlock(ctx, issue, issues)
	}

	tmpl := wf.TemplateForStatus(issue.Status)
	if tmpl != "" {
		firstLine := strings.SplitN(tmpl, "\n", 2)[0]
		if !strings.Contains(issue.BodyRaw, firstLine) {
			fmt.Fprintln(w, "== Current status template ==")
			fmt.Fprintln(w, tmpl)
			fmt.Fprintln(w)
		}
	}

	next, allOptional, optionals := defaultNextStep(wf, issue.Status)
	if next != "" {
		fmt.Fprintln(w, "== Next ==")
		suffix := ""
		if allOptional {
			suffix = "   (optional — every remaining status is optional)"
		}
		cmd, note := nextStepCommand(wf, issue.Slug, issue.Status, next)
		cmd, note = yoloNextStep(ctx, wf, issue, issue.Status, next, cmd, note)
		fmt.Fprintf(w, "  %s%s\n", cmd, suffix)
		if strings.HasPrefix(cmd, "issue-cli transition ") {
			printCheckHint(w, nextMoveBoxes(wf, issue, next, boxOwners(ctx, issue)), false)
		}
		if note != "" {
			fmt.Fprintf(w, "  %s\n", note)
		}
		requires, sideEffects := issueTransitionContract(wf, issue, issue.Status, next)
		renderNextTransitionContract(w, requires, sideEffects)
		if len(optionals) > 0 {
			fmt.Fprintln(w)
			fmt.Fprintln(w, "Optional side-paths:")
			for _, opt := range optionals {
				fmt.Fprintf(w, "  issue-cli transition %s --to %s\n", issue.Slug, shell.Quote(opt))
			}
		}
		entry := wf.EntryPrompts(issue.Status, next)
		if line := criteriaGuidance(wf, issue, next); line != "" {
			entry = append(entry, line)
		}
		prompts, _ := yoloGuidance(ctx, wf, issue.Slug, entry)
		if brief != nil {
			prompts = brief.lacking(prompts)
		}
		if len(prompts) > 0 {
			fmt.Fprintln(w)
			fmt.Fprintln(w, "== Entry Guidance ==")
			for _, prompt := range prompts {
				fmt.Fprintf(w, "- %s\n", prompt)
			}
		}
	}
}

// renderNextTransitionContract prints the "Requires:" and "Will:" sub-blocks
// under the next-transition command line. Each bucket is omitted when empty so
// transitions with no rules render unchanged.
func renderNextTransitionContract(w io.Writer, requires, sideEffects []string) {
	if len(requires) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "  Requires:")
		for _, r := range requires {
			fmt.Fprintf(w, "    - %s\n", r)
		}
	}
	if len(sideEffects) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "  Will:")
		for _, s := range sideEffects {
			fmt.Fprintf(w, "    - %s\n", s)
		}
	}
}
