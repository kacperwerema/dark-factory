package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/ci"
	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/proof"
	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var transitionCommand = &Command{
	Name:      "transition",
	ShortHelp: "Move issue to next status (strict ordering)",
	LongHelp: `Transition an issue to a new status. Use --field key=value for declarative
field answers required by the workflow.

--check <ids> ticks those boxes first, with check's rules and refusals (an
unknown id refuses the call: nothing is ticked, nothing moves; an owner box
or a criterion its proof ticks among other ids is left open with a line and
the rest tick; when nothing ticked, nothing moves), then moves the issue. Several ids follow
one --check (or comma-separated). With --dry-run it previews the move as if
they were ticked and writes nothing. A transition refused only for open
boxes the agent may tick ends with that one call, ids filled in.

--dry-run lists every unmet requirement (checkboxes, comments, fields, human
approval) with the command that fixes each, and changes nothing. Exit 0 when
the transition would succeed, 1 otherwise.

Both print first (a move: right after its ✓ line), under "From the lead since
your last move", every lead: comment posted since the issue's last move
(--json: lead_comments). A real transition warns on each with no reply after
it; it never refuses over one.

A transition that moves prints "✓ <from> → <to>" as its first line (the
lead's comments and the --check lines follow it) and again as its last, after
the memories and the trace line, so the end of the output shows the move. A
refused one prints no ✓ line.

At a human-approval gate, tell the human what to approve, then stop and end
your turn. The viewer's approve button nudges your session to resume; re-run
the transition then.

Examples:
  issue-cli transition <slug> --to "testing"
  issue-cli transition <slug> --to "testing" --check Im1 Im2 TP1
  issue-cli transition <slug> --to "backlog" --dry-run
  issue-cli transition <slug> --to "waiting-for-team-input" --field waiting="design review"`,
	Run:        runTransition,
	ExtraFlags: []string{"check", "field"},
}

func init() {
	registerCommand(transitionCommand)
}

type transitionChecklistItem struct {
	Section string `json:"section,omitempty"`
	Index   int    `json:"index"`
	ID      string `json:"id,omitempty"`
	Text    string `json:"text"`
	// More is the lines indented under the box (CheckboxItem.More).
	More    string `json:"more,omitempty"`
	Checked bool   `json:"checked"`
	// Owner is why the box is the owner's (check refuses an agent), or
	// empty: the same test the tick guard uses.
	Owner string `json:"owner,omitempty"`
}

type transitionOutput struct {
	From           string                    `json:"from"`
	To             string                    `json:"to"`
	Status         string                    `json:"status"`
	StatusOptional bool                      `json:"status_optional,omitempty"`
	Done           bool                      `json:"done,omitempty"`
	Slug           string                    `json:"slug"`
	File           string                    `json:"file"`
	SideEffects    []string                  `json:"side_effects"`
	Checklist      []transitionChecklistItem `json:"checklist"`
	// OwnerChecks is the Owner checks page, set when an open box is the
	// owner's.
	OwnerChecks          string   `json:"owner_checks,omitempty"`
	BodyChanged          bool     `json:"body_changed"`
	CommentsChanged      bool     `json:"comments_changed"`
	Type                 string   `json:"type,omitempty"`
	TypePath             string   `json:"type_path,omitempty"`
	NextStatus           string   `json:"next_status,omitempty"`
	NextStatusOptional   bool     `json:"next_status_optional,omitempty"`
	OptionalNextStatuses []string `json:"optional_next_statuses,omitempty"`
	NextRequires         []string `json:"next_requires,omitempty"`
	NextSideEffects      []string `json:"next_side_effects,omitempty"`
	NextCommand          string   `json:"next_command,omitempty"`
	NextCommandNote      string   `json:"next_command_note,omitempty"`
	// nextBoxes is nextMoveBoxes for NextStatus: the --check hint's ids.
	nextBoxes []string
	Guidance  []string `json:"guidance,omitempty"`
	// YOLORule replaces the guidance's ask and stop sentences while YOLO is on.
	YOLORule string `json:"yolo_rule,omitempty"`
	// LeadComments are the lead: comments posted since the previous move.
	LeadComments []leadComment `json:"lead_comments,omitempty"`
	// OpenQuestions are the worker's questions a move to the last status
	// leaves unanswered.
	OpenQuestions []openQuestion `json:"open_questions,omitempty"`
	// preMove is what printed before the move (lead comments, --check's
	// lines), printed right after the ✓ line; never in --json.
	preMove []byte
}

func runTransition(ctx *Context, args []string) error {
	a, err := parseTransitionArgs(ctx, args)
	if err != nil {
		return err
	}
	issue, issues, wf, err := resolveTransitionIssue(ctx, a)
	if err != nil {
		return err
	}
	hold := holdPreMove(ctx)
	defer hold.release(ctx)
	// "⚠" is part of the report, so stdout (docs/CLI/overview.md, "Which
	// stream a warning is on"); under --json stdout is JSON only.
	typeWarnings := ctx.Stdout
	if ctx.JSONOutput {
		typeWarnings = ctx.Stderr
	}
	printTypeWarnings(typeWarnings, wf, issue)
	// Read before the move writes its row: the window is the previous move's.
	leads := leadCommentsFor(ctx, issue)
	if !ctx.JSONOutput {
		printLeadComments(ctx.Stdout, leadCommentsHeading, leads)
		if len(leads) > 0 {
			fmt.Fprintln(ctx.Stdout)
		}
	}
	if strings.EqualFold(strings.TrimSpace(issue.Status), strings.TrimSpace(a.to)) {
		return printAlreadyAt(ctx, wf, issue)
	}
	if issue, wf, err = epicCloseShortcut(ctx, wf, issue, issues, a); err != nil {
		return err
	}
	setTransitionRules(ctx, wf, issue, issues)

	if a.dryRun {
		return runTransitionDryRunChecks(ctx, wf, issue, issues, a, leads)
	}
	issue, issues, ticked, err := tickTransitionBoxes(ctx, wf, issue, issues, a)
	if err != nil {
		return err
	}
	// A real attempt logs each ledger hold its rules found (refused or
	// passed under YOLO) as a held event, whatever the outcome.
	defer recordDecisionHolds(ctx, wf, issues, issue.Slug, issue.Status, a.to)

	mv, err := applyTransition(ctx, wf, issue, issues, a, ticked)
	if err != nil {
		return err
	}
	ctx.Stdout = hold.stdout
	issue, err = movedTransitionOutput(ctx, wf, issue, a, leads, hold, &mv)
	if err != nil {
		return err
	}
	if err := printTransitionResult(ctx, mv.out); err != nil {
		return err
	}
	fresh := markFreshSession(ctx, wf, issue, mv.from, a.to)
	if !ctx.JSONOutput {
		printAfterMove(ctx, wf, issue, issues, mv, leads, fresh)
	}
	if err := writeAfterMove(ctx, wf, issue, mv); err != nil {
		return err
	}
	finishTransition(ctx, wf, issue, mv)
	return nil
}

// setTransitionRules sets the per-call rules the workflow's checks read:
// YOLO's deferred owner proof and decision holds, and a worker keeping its
// own assignee, or claiming its own unclaimed issue by moving it.
func setTransitionRules(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, issues []*tracker.Issue) {
	wf.DeferOwnerProof = yoloDefersOwnerProof(ctx, issue)
	wf.DeferDecisionHolds = wf.DeferOwnerProof // the same rule: YOLO on, no experiment
	wf.KeepOwnAssignee = isOwnWorker(ctx, issues, issue)
	if wf.KeepOwnAssignee {
		wf.ClaimAs = agentNameForSlug(issue.Slug)
	}
}

// transitionArgs is a transition call's parsed command line.
type transitionArgs struct {
	slug     string
	to       string
	fields   map[string]string
	checkIDs []string
	dryRun   bool
}

// parseTransitionArgs reads the slug, --field, --check, --to (or a
// positional status) and --dry-run.
func parseTransitionArgs(ctx *Context, args []string) (transitionArgs, error) {
	var a transitionArgs
	slug, rest, err := issueSlug(ctx, args, "transition")
	if err != nil {
		return a, err
	}
	a.slug = slug

	// Pre-extract --field flags before FlagSet parsing — flag.FlagSet does not
	// natively support repeated unknown flags, so we collect them ourselves.
	if a.fields, err = parseFieldFlags(rest); err != nil {
		return a, err
	}
	rest = stripFieldFlags(rest)
	if a.checkIDs, rest, _, err = parseCheckFlag(rest); err != nil {
		return a, err
	}

	fs := newFlagSet("transition", ctx)
	toFlag := fs.String("to", "", "destination status")
	dryRun := fs.Bool("dry-run", false, "list every unmet requirement without changing anything")
	if err := rejectRemovedWaitFlags(rest); err != nil {
		return a, err
	}
	if err := parseFlagsArgs(ctx, fs, rest); err != nil {
		return a, err
	}
	a.dryRun = *dryRun
	to := *toFlag
	if to == "" {
		// Accept positional: transition <slug> <status>
		for _, arg := range fs.Args() {
			if !strings.HasPrefix(arg, "--") {
				to = arg
				break
			}
		}
	}
	if to == "" {
		return a, fmt.Errorf("--to is required\n\nExamples:\n  issue-cli transition %s --to \"testing\"\n  issue-cli transition %s --to \"waiting-for-team-input\" --field waiting=\"design review\"", slug, slug)
	}
	a.to = strings.ToLower(to)
	return a, nil
}

// resolveTransitionIssue finds the issue, refuses another worker's, and
// loads its workflow.
func resolveTransitionIssue(ctx *Context, a transitionArgs) (*tracker.Issue, []*tracker.Issue, *tracker.WorkflowConfig, error) {
	issue, issues, err := findIssueOrErr(ctx, a.slug)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := ownIssueOnly(ctx, issues, issue, "transition"); err != nil {
		if wf, wfErr := issueWorkflow(ctx, issue); wfErr == nil && wf.IsSideStatus(a.to) {
			return nil, nil, nil, fmt.Errorf("%w\n\nA duplicate of your issue, or one your change fixes, you may close yourself when your lead asks:\n  %s", err,
				tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli close %s --duplicate-of <your slug>   # or --fixed-by", issue.Slug)))
		}
		return nil, nil, nil, err
	}
	wf, err := issueWorkflow(ctx, issue)
	if err != nil {
		return nil, nil, nil, err
	}
	return issue, issues, wf, nil
}

// preMoveHold holds what prints before the move (the lead's comments,
// --check's lines) until the move's outcome is known: a move prints its ✓
// line first and these after it; a refusal, a dry run or "already at"
// prints them as they were, with no ✓ line.
type preMoveHold struct {
	stdout io.Writer
	buf    *bytes.Buffer
	held   bool
}

func holdPreMove(ctx *Context) *preMoveHold {
	h := &preMoveHold{stdout: ctx.Stdout, buf: &bytes.Buffer{}, held: !ctx.JSONOutput}
	if h.held {
		ctx.Stdout = h.buf
	}
	return h
}

// release puts stdout back and prints what is still held; deferred.
func (h *preMoveHold) release(ctx *Context) {
	if !h.held {
		return
	}
	if ctx.Stdout == h.buf {
		ctx.Stdout = h.stdout
	}
	h.stdout.Write(h.buf.Bytes())
}

// take hands the held lines to the caller, which prints them after the ✓ line.
func (h *preMoveHold) take() []byte {
	h.held = false
	return h.buf.Bytes()
}

// transitionNote is where check's lines and the --check note go: stderr
// under --json.
func transitionNote(ctx *Context) io.Writer {
	if ctx.JSONOutput {
		return ctx.Stderr
	}
	return ctx.Stdout
}

// runTransitionDryRunChecks probes --check's boxes, then lists every unmet
// requirement without changing anything.
func runTransitionDryRunChecks(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, issues []*tracker.Issue, a transitionArgs, leads []leadComment) error {
	if len(a.checkIDs) > 0 {
		var err error
		if issue, err = probeTicked(ctx, issue, a.checkIDs); err != nil {
			return err
		}
		printWarnings(transitionNote(ctx), checkSectionNote(wf, issue.BodyRaw, issue.Status, a.to, a.checkIDs))
	}
	if why := wf.BuildPlanMissing(issue, issue.Status, a.to); why != "" {
		fmt.Fprintf(transitionNote(ctx), "✗ %s\n", why)
	}
	return runTransitionDryRun(ctx, wf, issue, issues, a.slug, a.to, a.fields, leads)
}

// tickTransitionBoxes ticks --check's boxes before the move and re-reads the
// issue; it reports whether it ticked any.
func tickTransitionBoxes(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, issues []*tracker.Issue, a transitionArgs) (*tracker.Issue, []*tracker.Issue, bool, error) {
	if len(a.checkIDs) == 0 {
		return issue, issues, false, nil
	}
	if err := wf.CheckTransitionOrder(issue.Status, a.to); err != nil {
		return nil, nil, false, fmt.Errorf("failed to transition: %w\n\nNothing was ticked", err)
	}
	if err := tickForTransition(ctx, issue, a.checkIDs); err != nil {
		return nil, nil, false, err
	}
	issue, issues, err := findIssueOrErr(ctx, a.slug)
	if err != nil {
		return nil, nil, false, err
	}
	printWarnings(transitionNote(ctx), checkSectionNote(wf, issue.BodyRaw, issue.Status, a.to, a.checkIDs))
	return issue, issues, true, nil
}

// transitionMove is a move that went through: where from, what the workflow
// did, the YOLO gate, and the output built from it.
type transitionMove struct {
	from   string
	result tracker.TransitionResult
	gate   yoloGate
	out    transitionOutput
}

// applyTransition runs the gates (check scripts, red rounds, YOLO) and moves
// the issue's file; a refusal comes back as the error to print.
func applyTransition(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, issues []*tracker.Issue, a transitionArgs, ticked bool) (transitionMove, error) {
	var mv transitionMove
	if p := checkScriptGate(ctx.Project, wf, issue, a.to); p != nil {
		return mv, ctx.refuse("transition/check_script", fmt.Errorf("failed to transition: %s: %s\n\nRun: %s", p.Requirement, p.Message, p.Fix[0]))
	}
	if !wf.IsSideStatus(a.to) {
		if why := boardDataRefusal(ctx, issue); why != "" {
			return mv, ctx.refuse("transition/na_boxes", fmt.Errorf("failed to transition: %s", why))
		}
	}
	if why := wf.BuildPlanMissing(issue, issue.Status, a.to); why != "" {
		return mv, ctx.refuse("transition/build_plan", fmt.Errorf("failed to transition: %s", why))
	}
	tickProvenBeforeGate(ctx, wf, issue, a.to)

	// A side status (parked) is an escape hatch, not the held step: the
	// cap holds the forward checks, so it neither refuses nor counts here.
	var rounds *redRoundsRun
	var err error
	if !wf.IsSideStatus(a.to) {
		if rounds, err = startRedRounds(ctx, wf, issue, a.to); err != nil {
			return mv, err
		}
	}
	if mv.gate, err = passYOLOGate(ctx, wf, issue, issues, a.to, a.fields); err != nil {
		rounds.finish(nil)
		return mv, err
	}
	mv.from, mv.result, err = wf.ApplyTransitionToFileWithFields(issue.FilePath, a.to, a.fields)
	if err = rounds.finish(err); err != nil {
		if ticked {
			err = fmt.Errorf("%w\n\nThe --check boxes stay ticked; the issue stays at %s", err, issue.Status)
		}
		if b := blockedRefusal(mv.gate, "failed to transition", err); b != nil {
			return mv, withOneCallLine(ctx, wf, a.slug, a.to, a.fields, b)
		}
		return mv, withOneCallLine(ctx, wf, a.slug, a.to, a.fields, yoloRefusal(ctx.Stderr, mv.gate, issue.Status, a.to, ctx.now(), fmt.Errorf("failed to transition: %w", err)))
	}
	return mv, nil
}

// movedTransitionOutput re-reads the moved issue and builds mv.out from it,
// taking the held pre-move lines; it returns the re-read issue. moved is the
// issue as read before the move.
func movedTransitionOutput(ctx *Context, wf *tracker.WorkflowConfig, moved *tracker.Issue, a transitionArgs, leads []leadComment, hold *preMoveHold, mv *transitionMove) (*tracker.Issue, error) {
	boardData := tickBoardData(ctx, moved)
	var noRemote string
	if isShipStatus(wf, a.to) {
		noRemote = tickNoRemoteShipping(ctx, moved)
	}
	issue, _, err := findIssueOrErr(ctx, a.slug)
	if err != nil {
		return nil, err
	}
	out := buildTransitionOutput(ctx, wf, issue, mv.from, a.to, mv.result)
	if boardData != "" {
		out.SideEffects = append(out.SideEffects, boardData)
	}
	if noRemote != "" {
		out.SideEffects = append(out.SideEffects, noRemote)
	}
	out.LeadComments = leads
	out.OpenQuestions = openQuestionsAtEnd(wf, issue, out.To)
	out.NextCommand, out.NextCommandNote = yoloNextStep(ctx, wf, issue, issue.Status, out.NextStatus, out.NextCommand, out.NextCommandNote)
	out.Guidance, out.YOLORule = yoloGuidance(ctx, wf, issue.Slug, out.Guidance)
	if mv.gate.Passed {
		out.SideEffects = append(out.SideEffects, "YOLO: gate passed without the owner, marked for review after the fact")
	}
	if mv.result.KeptAssignee {
		out.SideEffects = append(out.SideEffects, fmt.Sprintf("Assignee kept (%s): you are this issue's worker and carry on", issue.Assignee))
	}
	out.preMove = hold.take() // printTransitionResult prints them after the ✓ line
	mv.out = out
	return issue, nil
}

// printAfterMove prints what follows the result block: the YOLO gate, the
// handoff reminder, warnings, the shipping block, footprint and memories.
func printAfterMove(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, issues []*tracker.Issue, mv transitionMove, leads []leadComment, fresh bool) {
	to := mv.out.To
	printYOLOGate(ctx.Stdout, mv.gate, mv.from, to, ctx.now())
	if line := tracker.HandoffReminder(wf); line != "" && mv.out.NextStatus != "" && !fresh && whoAmI(ctx.Project, nil).Role == tracker.RoleWorker {
		fmt.Fprintln(ctx.Stdout, line)
	}
	printWarnings(ctx.Stdout, criteriaWarnings(wf, issue, mv.from, to))
	printWarnings(ctx.Stdout, afterInstallWarnings(wf, issue, to))
	printWarnings(ctx.Stdout, wf.DecisionWarnings())
	printWarnings(ctx.Stdout, leadCommentWarnings(ctx, issue.Slug, leads))
	printWarnings(ctx.Stdout, openQuestionWarnings(ctx, issue.Slug, mv.out.OpenQuestions))
	if isShipStatus(wf, to) {
		if n := shipChangelogMoveNote(ctx, issue); n != "" {
			printWarnings(ctx.Stdout, []string{n})
		}
		fmt.Fprintln(ctx.Stdout)
		printShippingBlock(ctx, issue, issues)
	}
	printTransitionFootprint(ctx.Stdout, ctx, wf, issue)
	printTransitionMemories(ctx.Stdout, ctx, issue)
}

// writeAfterMove writes what the move leaves on the issue: YOLO's owner
// checks and decision holds, who passed human-testing's gate, the clarify
// round, and the playtest archive at the last status.
func writeAfterMove(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, mv transitionMove) error {
	if err := writeYOLOOwnerChecks(ctx, wf, issue, mv.from, mv.out.To, mv.gate.Passed); err != nil {
		return err
	}
	if err := writeYOLODecisionHolds(ctx, wf, issue, mv.from); err != nil {
		return err
	}
	if err := recordGatePasser(ctx, wf, issue, mv.from, mv.out.To); err != nil {
		return err
	}
	if err := clarifyOnTransition(ctx, wf, issue, mv.from, mv.gate.Passed); err != nil {
		return err
	}
	if wf.IsLastStatus(mv.out.To) {
		archivePlaytestRuns(ctx, issue)
	}
	return nil
}

// finishTransition runs the move's side effects outside the issue (handoff,
// trace, queue, post-mortem, worker and worktree) and prints the closing
// hints and the ✓ line again.
func finishTransition(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, mv transitionMove) {
	to := mv.out.To
	endOut := transitionNote(ctx)
	handoffEnded(ctx, endOut, wf, issue.Slug, to)
	writeIssueTrace(ctx, endOut, issue)
	queueMarkShipped(ctx, endOut, wf, issue.Slug, to)
	postmortemAtTransition(ctx, endOut, wf, issue, to)
	closeFinishedWorker(ctx, endOut, issue)
	removeShippedWorktree(ctx, endOut, issue)
	if ctx.JSONOutput {
		return
	}
	if wf.IsLastStatus(to) {
		printCIAfterDone(ctx, wf)
		printMemoryReflection(ctx.Stdout, ctx, issue)
	}
	printCheckScriptHint(ctx.Stdout, ctx.Project, wf, issue)
	if hint := outputsTransitionHint(ctx.Project, issue, wf, to); hint != "" {
		fmt.Fprintln(ctx.Stdout, hint)
	}
	// Again last: memories and the trace line came after the first one,
	// and `| tail -1` should still show that the issue moved.
	fmt.Fprintln(ctx.Stdout, moveLine(mv.from, to))
}

// moveLine is a successful transition's first and last line.
func moveLine(from, to string) string {
	return fmt.Sprintf("✓ %s → %s", from, to)
}

// printAlreadyAt answers a transition to the status the issue is already at:
// nothing to do, so it says so and exits 0 (start may have moved it there).
func printAlreadyAt(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue) error {
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, map[string]any{"slug": issue.Slug, "status": issue.Status, "already": true})
	}
	fmt.Fprintf(ctx.Stdout, "Status is already %s: nothing changed.\n", issue.Status)
	if next := wf.NextRequiredStatus(issue.Status); next != "" {
		fmt.Fprintf(ctx.Stdout, "Next, when its boxes are done:\n  %s\n",
			tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli transition %s --to %s", issue.Slug, shell.Quote(next))))
	}
	return nil
}

// tickProvenBeforeGate ticks the proven acceptance criteria when the
// transition checks proof, so the boxes match what the gate sees, and warns
// about each criterion a judgement step makes the owner's while a test or
// commit link proves it too (proof.Report.Overlaps).
func tickProvenBeforeGate(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, to string) {
	if !wf.TransitionChecksProof(issue.Status, to) || !wf.ProofRequired(issue) {
		return
	}
	comments, _ := tracker.LoadComments(issue.FilePath)
	report := proof.Collect(projectRoot(ctx.Project), issue, comments)
	ticked, err := proof.TickProven(issue.FilePath, report)
	if ctx.JSONOutput {
		return
	}
	for _, o := range report.Overlaps() {
		fmt.Fprintf(ctx.Stdout, "⚠ %s\n", o.Line())
	}
	if err != nil || len(ticked) == 0 {
		return
	}
	fmt.Fprintf(ctx.Stdout, "✓ Ticked %s (proven)\n", strings.Join(ticked, ", "))
}

// printCIAfterDone tells the agent that just shipped that local CI tests
// main without it, so it stops instead of waiting.
func printCIAfterDone(ctx *Context, wf *tracker.WorkflowConfig) {
	if !wf.CI.Enabled() {
		return
	}
	root := ci.RepoRoot(projectRoot(ctx.Project))
	branch, err := ci.ResolveBranch(root, wf.CI)
	if err != nil {
		return
	}
	head, _ := ci.Head(root, branch)
	fmt.Fprintf(ctx.Stdout, "Local CI tests %s at %s by itself: don't wait for it, you are done. If it goes red on your merge, the CEO may re-open this issue (%s).\n",
		branch, gitdir.ShortSHA(head), tracker.InjectProject(ctx.Project, "issue-cli ci status"))
}

// dryRunHint ends a dry run's text: a dry run is a turn that re-reads the
// whole context, and the real call does the same check (workers dry-ran
// about once per issue although the briefing says not to; factory/fewer-
// turns-per-worker-issue-…).
const dryRunHint = "Skip --dry-run next time: transition --to <status> --check <ids> ticks and moves in one call, and a refusal prints this same list."

// runTransitionDryRun reports every unmet requirement for issue → to and
// changes nothing. Exits 1 (silently — the report is the message) when any
// requirement is unmet so scripts can branch on it.
func runTransitionDryRun(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, issues []*tracker.Issue, slug, to string, fields map[string]string, leads []leadComment) error {
	from := issue.Status
	problems, yoloNote := yoloDryRun(ctx, wf, issue, from, to, collectTransitionProblems(ctx, wf, issue, slug, from, to, fields))
	out := dryRunOutput{DryRun: true, Ready: len(problems) == 0, From: from, To: to, Slug: slug, Problems: problems, LeadComments: leads, OpenQuestions: openQuestionsAtEnd(wf, issue, to)}
	if isShipStatus(wf, to) {
		out.Warnings = openDepWarnings(shipDeps(ctx, issue, issues))
	}
	out.Warnings = append(out.Warnings, criteriaWarnings(wf, issue, from, to)...)
	out.Warnings = append(out.Warnings, afterInstallWarnings(wf, issue, to)...)
	out.Warnings = append(out.Warnings, wf.DecisionWarnings()...)
	out.Warnings = append(out.Warnings, openQuestionWarnings(ctx, issue.Slug, out.OpenQuestions)...)
	if out.Ready {
		_, out.SideEffects = nextTransitionContract(wf, from, to)
		out.SideEffects = sectionDryRunEffects(wf, issue, from, to, fields, out.SideEffects)
	}
	if out.Problems == nil {
		out.Problems = []transitionProblem{}
	}

	if ctx.JSONOutput {
		if err := writeJSON(ctx.Stdout, out); err != nil {
			return err
		}
	} else if out.Ready {
		fmt.Fprintf(ctx.Stdout, "✓ Ready: %s → %s (dry run — nothing was changed)\n", from, to)
		if yoloNote != "" {
			fmt.Fprintln(ctx.Stdout, yoloNote)
		}
		for _, h := range wf.DecisionHolds() {
			fmt.Fprintf(ctx.Stdout, "YOLO: %s: %s %s — would pass and go to the after-the-fact queue\n", h.Rule, h.Ref, h.Why)
		}
		printWarnings(ctx.Stdout, out.Warnings)
		renderNextTransitionContract(ctx.Stdout, nil, out.SideEffects)
		fmt.Fprintln(ctx.Stdout, dryRunHint)
	} else {
		fmt.Fprintf(ctx.Stdout, "== Dry run: %s → %s ==\n", from, to)
		printProblemReport(ctx.Stdout, problems)
		printOneCallLine(ctx.Stdout, oneCallLine(ctx, wf, issue, to, fields))
		printWarnings(ctx.Stdout, out.Warnings)
		if yoloNote != "" {
			fmt.Fprintln(ctx.Stdout, yoloNote)
		}
		fmt.Fprintln(ctx.Stdout, "Nothing was changed.")
		fmt.Fprintln(ctx.Stdout, dryRunHint)
	}
	if !out.Ready {
		return &exitCodeError{Code: 1}
	}
	return nil
}

// stripFieldFlags returns args with every "--field" + value pair removed.
// parseFieldFlags has already validated the structure.
func stripFieldFlags(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		if args[i] == "--field" {
			if i+1 < len(args) {
				i++
			}
			continue
		}
		out = append(out, args[i])
	}
	return out
}

// markFreshSession posts the stage: mark when issue entered a session:
// fresh status with its worker live, and tells whoever moved it what
// happens next. It ends and starts nothing: a worker never starts an agent,
// so the lead's dispatch --fresh does (agentrun.FreshStarts). It reports
// whether it marked. A tmux worker is known by ISSUE_VIEWER_ISSUE_SLUG and
// ISSUE_VIEWER_PROJECT and its tmux session; AGENT_NAME is unset there. The
// worker is live when its tmux session is, or when the caller is that worker
// by AGENT_NAME (agent-<slug>), which only a bench sandbox sets: its worker
// runs outside tmux, and bench run starts the next session.
func markFreshSession(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, from, to string) bool {
	if from == to || !wf.IsFreshStatus(to) {
		return false
	}
	// The stages' build_from needs no new session when this one already
	// runs on the build model: a dispatch at the queue started it for the
	// build (routing: stages:).
	if wf.BuildHandoverOnly(to) && wf.OnBuildModel(issue) {
		return false
	}
	name := tracker.AgentSessionName(issue.Slug)
	if os.Getenv("AGENT_NAME") != name && !agentrun.IsLive(ctx.Project, name) {
		return false
	}
	if err := tracker.AddCommentBy(issue.FilePath, 0, tracker.StageMarkComment(to), "cli", commentAuthor(ctx.Project, issue)); err != nil {
		fmt.Fprintf(ctx.Stderr, "warning: the stage: mark was not written (%v): the lead's tick won't offer the fresh session\n", err)
		return false
	}
	w := ctx.Stdout
	if ctx.JSONOutput {
		w = ctx.Stderr
	}
	fmt.Fprintln(w)
	for _, line := range tracker.FreshSessionLines(issue.Slug, to) {
		fmt.Fprintln(w, tracker.InjectProject(ctx.Project, line))
	}
	return true
}
