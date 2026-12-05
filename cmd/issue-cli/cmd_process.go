package main

import (
	"flag"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var processCommand = &Command{
	Name:      "process",
	ShortHelp: "Learn how this project works (run this first)",
	LongHelp: `Topic-based help. Singular and plural forms are accepted (e.g. both
'transition' and 'transitions' work, 'doc' and 'docs', etc.).

Topics:
  (none)         Show high-level overview
  workflow       Status lifecycle (--type <name> for one type of work,
                 --department <name> for a department's file, --file <path>
                 for a candidate file before it replaces the live one)
  transitions    Transition rules (--system <name>, --type <name>, <issue-slug>,
                 --department <name> or --file <path>)
  format         Issue file format
  testing        Test plan convention
  playtest       Manual checks as runnable sessions (playtest web | game: examples)
  docs           Documentation convention
  systems        Available systems
  schema         workflow.yaml schema
  changes        Release history (changes / changelog / versions)
  references     Issue references

For per-command help (flags, examples) run: issue-cli help <command>`,
	Run:         runProcess,
	Subcommands: processTopics,
}

// processTopics are the canonical topic names normalizeTopic resolves to.
// help and process both record them as their telemetry subcommand.
var processTopics = []string{"workflow", "transitions", "format", "testing", "playtest", "docs", "systems", "schema", "changes", "references"}

func init() {
	registerCommand(processCommand)
}

func runProcess(ctx *Context, args []string) error {
	// Every topic flag is known here, so a flag no topic takes is rejected
	// wherever it appears; each topic then checks its own flags.
	fs := newFlagSet("process", ctx)
	fs.String("type", "", "type of work (workflow, transitions)")
	fs.String("system", "", "system overlay (transitions)")
	fs.String("workflow", "", "alias for --system (transitions)")
	fs.String("department", "", "department with its own workflow file (workflow, transitions)")
	fs.String("file", "", "a candidate workflow file, read only (workflow, transitions)")
	// parseArgs, not parseFlagsArgs: the topic's own parse ends a parseOnly call.
	if err := parseArgs(ctx, fs, args); err != nil {
		return err
	}
	if err := refuseWorkflowPath(fs.Lookup("workflow").Value.String()); err != nil {
		return err
	}
	topic, topicName := "", ""
	var topicArgs []string
	if fs.NArg() > 0 {
		topicName = fs.Arg(0)
		topic = normalizeTopic(topicName)
		topicArgs = withoutTopic(fs, args)
	}
	// Topics that print fixed text take no arguments.
	static := func(text string) error {
		if _, err := parsePositionals(ctx, "process "+topic, topicArgs, 0); err != nil {
			return err
		}
		fmt.Fprint(ctx.Stdout, text)
		return nil
	}
	switch topic {
	case "", "all":
		return static(processOverviewText)
	case "workflow":
		return runProcessWorkflow(ctx, topicArgs)
	case "transitions":
		return runProcessTransitions(ctx, topicArgs)
	case "format":
		return static(processFormatText)
	case "testing":
		return static(processTestingText)
	case "playtest":
		return runProcessPlaytest(ctx, topicArgs)
	case "docs":
		return static(processDocsText)
	case "systems", "schema", "changes":
		if _, err := parsePositionals(ctx, "process "+topic, topicArgs, 0); err != nil {
			return err
		}
		switch topic {
		case "systems":
			return runProcessSystems(ctx)
		case "schema":
			return runProcessSchema(ctx)
		}
		return runProcessChanges(ctx)
	case "references":
		return static(processReferencesText)
	default:
		return fmt.Errorf("unknown topic: %s\n\nAvailable topics: workflow, format, transitions, schema, changes, testing, playtest, docs, systems, references\nFor a specific command run: issue-cli help <command>  (e.g. issue-cli help transition)", topicName)
	}
}

// withoutTopic returns args minus the topic (the first positional), with
// the flags kept for the topic's own parse.
func withoutTopic(fs *flag.FlagSet, args []string) []string {
	ordered := flagsFirst(fs, args)
	for i, a := range ordered {
		if a == "--" {
			return append(append([]string{}, ordered[:i+1]...), ordered[i+2:]...)
		}
	}
	return ordered
}

// normalizeTopic accepts singular/plural and a few legacy aliases so the bot
// can type the obvious thing. The 'transition' singular is the recurring
// stumble — surfacing every form here means we never reject it again.
func normalizeTopic(topic string) string {
	switch strings.ToLower(strings.TrimSpace(topic)) {
	case "workflow", "workflows", "lifecycle", "statuses":
		return "workflow"
	case "transition", "transitions":
		return "transitions"
	case "format", "formats", "frontmatter":
		return "format"
	case "test", "tests", "testing", "test-plan", "testplan":
		return "testing"
	case "playtest", "playtests", "ux-test", "uxtest":
		return "playtest"
	case "doc", "docs", "documentation":
		return "docs"
	case "system", "systems":
		return "systems"
	case "schema", "schemas":
		return "schema"
	case "change", "changes", "changelog", "versions", "release", "releases":
		return "changes"
	case "reference", "references", "refs", "links":
		return "references"
	case "all", "overview", "":
		return ""
	}
	return topic
}

func runProcessWorkflow(ctx *Context, args []string) error {
	fs := newFlagSet("process workflow", ctx)
	typeArg := fs.String("type", "", "show the lifecycle of one type of work")
	deptArg := fs.String("department", "", "show the lifecycle of a department with its own workflow file")
	fileArg := fs.String("file", "", "show a candidate workflow file, read only, before it replaces the live one")
	if err := parseFlags(ctx, fs, args); err != nil {
		return err
	}
	var (
		base      *tracker.WorkflowConfig
		dept      string
		candidate string
		err       error
	)
	switch {
	case strings.TrimSpace(*fileArg) != "":
		if strings.TrimSpace(*deptArg) != "" {
			return fmt.Errorf("--file and --department name two different files: --file shows the candidate as written, --department the department's live file; pass one")
		}
		if base, candidate, err = candidateWorkflow(*fileArg); err != nil {
			return err
		}
	case ctx.Project == nil:
		return fmt.Errorf("process workflow needs a project — pass --project <slug> or run from a project root (or --file <path> to read one workflow file)")
	default:
		if dept, err = departmentFlag(ctx.Project, *deptArg); err != nil {
			return err
		}
		if base, err = ctx.Project.WorkflowFor(dept); err != nil {
			return err
		}
	}
	wf := base
	typeFlag := strings.TrimSpace(*typeArg)
	if typeFlag != "" {
		if err := checkTypeFlag(base, typeFlag); err != nil {
			return err
		}
		wf = base.ForType(typeFlag)
		fmt.Fprintf(ctx.Stdout, "== Status Lifecycle — type %q ==\n", typeFlag)
		if d := base.Types[typeFlag].Description; d != "" {
			fmt.Fprintf(ctx.Stdout, "  %s\n", d)
		}
	} else {
		fmt.Fprintln(ctx.Stdout, "== Status Lifecycle ==")
	}
	if candidate != "" {
		fmt.Fprintf(ctx.Stdout, "Workflow file: %s\n", candidateLabel(candidate))
	} else {
		fmt.Fprintf(ctx.Stdout, "Workflow file: %s\n", issueWorkflowFileLabel(ctx.Project, base))
		printWorkflowDepartments(ctx.Stdout, ctx.Project, dept, "process workflow")
	}
	statusOrder := wf.GetStatusOrder()
	statusDescs := wf.GetStatusDescriptions()
	for i, s := range statusOrder {
		desc := statusDescs[s]
		if i > 0 {
			fmt.Fprint(ctx.Stdout, "  → ")
		} else {
			fmt.Fprint(ctx.Stdout, "  ")
		}
		name := s
		if st := wf.GetStatus(s); st != nil && st.Optional {
			name = s + " (optional)"
		}
		if role := wf.RoleOf(s); role != "" {
			desc = strings.TrimSpace(desc + " [role: " + role + "]")
		}
		if wf.IsFreshStatus(s) {
			desc = strings.TrimSpace(fmt.Sprintf("%s [session: fresh, briefing budget %d tokens]", desc, wf.BriefingBudgetFor(s)))
		}
		if stage := wf.StageShown(s); stage != "" {
			desc = strings.TrimSpace(fmt.Sprintf("%s [%s: %s]", desc, stage, stageModelLabel(wf.StageModelsOn().StageModelFor(stage))))
		}
		if desc != "" {
			fmt.Fprintf(ctx.Stdout, "%-24s  %s\n", name, desc)
		} else {
			fmt.Fprintf(ctx.Stdout, "%s\n", name)
		}
	}
	if typeFlag == "" {
		printTypesBlock(ctx.Stdout, base)
	}
	printEvalsLine(ctx.Stdout, base)
	printFreshLine(ctx.Stdout, wf)
	printStagesLine(ctx.Stdout, wf)
	if candidate != "" {
		printCandidateLint(ctx.Stdout, candidate, ctx.Project, "process workflow")
		return nil
	}
	printLintBlock(ctx.Stdout, base, staleRecordWarning(ctx.Project))
	return nil
}

// stageModelLabel is a stage's model as process workflow shows it.
func stageModelLabel(m string) string {
	if m == "" {
		return "the project's model"
	}
	return m
}

// printStagesLine says what routing: stages: does, when it is on.
func printStagesLine(w io.Writer, wf *tracker.WorkflowConfig) {
	st := wf.StageModelsOn()
	if st == nil {
		return
	}
	fmt.Fprintf(w, "\nrouting stages: %s issues plan on %s and build from %s on %s, which starts a fresh session; leaving the design needs ### %s under ## Design (a Files: line, a test per criterion); a question: in the build sends the next dispatch back to the plan model (docs/agent-dispatch.md#the-model-per-stage).\n",
		strings.Join(st.TypeList(), ", "), stageModelLabel(st.StageModelFor(tracker.StagePlan)), st.BuildFrom, stageModelLabel(st.StageModelFor(tracker.StageBuild)), tracker.BuildPlanSection)
}

// printFreshLine says what session: fresh means, when a status has it.
func printFreshLine(w io.Writer, wf *tracker.WorkflowConfig) {
	for _, s := range wf.Statuses {
		if wf.IsFreshStatus(s.Name) {
			fmt.Fprintln(w, "\nsession: fresh: entering that status, the worker writes HANDOFF.md and ends its turn; the lead's issue-cli dispatch <slug> --fresh starts a new session in the same worktree on a briefing of paths only (docs/workflow.md#fresh-session-per-stage).")
			return
		}
	}
}

// checkTypeFlag rejects --type in a project without types, or an unknown name.
func checkTypeFlag(wf *tracker.WorkflowConfig, typ string) error {
	if !wf.HasTypes() {
		return fmt.Errorf("--type %q: this project defines no types (add a types: block to workflow.yaml; see docs/Workflow/types.md)", typ)
	}
	if _, ok := wf.Types[typ]; !ok {
		return fmt.Errorf("unknown type %q (types: %s)", typ, strings.Join(wf.TypeNames(), ", "))
	}
	return nil
}

// printTypesBlock lists each type of work with its path so agents learn the
// types from process output alone. Prints nothing without types.
func printTypesBlock(w io.Writer, wf *tracker.WorkflowConfig) {
	if !wf.HasTypes() {
		return
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "== Types ==")
	for _, name := range wf.TypeNames() {
		label := name
		if name == wf.DefaultType {
			label += " (default)"
		}
		fmt.Fprintf(w, "  %-18s  %s\n", label, wf.Types[name].Description)
		fmt.Fprintf(w, "  %-18s  %s\n", "", wf.ForType(name).PathLine())
	}
	fmt.Fprintln(w, "An issue's type: frontmatter picks its path. Details: issue-cli process workflow --type <name>; create with --type; change with set-type (first status only; a parent issue to epic at any status).")
}

// printEvalsLine says how runs on this workflow are scored by the
// benchmark: each eval with its score kind and types, or none.
func printEvalsLine(w io.Writer, wf *tracker.WorkflowConfig) {
	fmt.Fprintln(w)
	if len(wf.Evals) == 0 {
		fmt.Fprintln(w, "Evals: none — benchmark runs on this workflow are scored by hidden tests alone; declare evals: to score outputs (docs/benchmark.md#evals)")
		return
	}
	var parts []string
	for _, e := range wf.Evals {
		types := "every other type"
		if len(e.Types) > 0 {
			types = "types " + strings.Join(e.Types, ", ")
		}
		parts = append(parts, fmt.Sprintf("%s (%s, %s)", e.ID, e.ScoreKind(), types))
	}
	fmt.Fprintf(w, "Evals: %s — how issue-cli bench scores a run (docs/benchmark.md#evals)\n", strings.Join(parts, " · "))
}

// printLintBlock prints workflow.yaml warnings: types: and workbench:
// problems, and a stale features: record ("" for none).
func printLintBlock(w io.Writer, wf *tracker.WorkflowConfig, record string) {
	warnings := wf.Lint()
	if record != "" {
		warnings = append(warnings, record)
	}
	if len(warnings) == 0 {
		return
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "== Warnings (workflow.yaml) ==")
	for _, msg := range warnings {
		fmt.Fprintf(w, "  ⚠ %s\n", msg)
	}
	fmt.Fprintln(w, "  Full check (schema, template, placeholders, gates, undated issues): issue-cli health lint")
}

func runProcessSystems(ctx *Context) error {
	if ctx.Project == nil {
		return fmt.Errorf("process systems needs a project — pass --project <slug> or run from a project root")
	}
	proj := ctx.Project
	issues, _ := tracker.LoadIssues(proj.IssueDir)
	_, systems, _, _, _ := tracker.CollectFilterValues(issues)
	subdirSystems := tracker.CollectSubdirSystems(proj.IssueDir)
	seen := map[string]bool{}
	for _, s := range systems {
		seen[s] = true
	}
	for _, s := range subdirSystems {
		if !seen[s] {
			systems = append(systems, s)
			seen[s] = true
		}
	}
	sort.Strings(systems)
	fmt.Fprintln(ctx.Stdout, "== Available Systems ==")
	for _, s := range systems {
		fmt.Fprintf(ctx.Stdout, "  %s\n", s)
	}
	return nil
}

func runProcessTransitions(ctx *Context, args []string) error {
	proj := ctx.Project
	var wf *tracker.WorkflowConfig

	fs := newFlagSet("process transitions", ctx)
	systemArg := fs.String("system", "", "scope the rules to a system overlay")
	workflowArg := fs.String("workflow", "", "alias for --system")
	typeArg := fs.String("type", "", "scope the rules to a type of work")
	deptArg := fs.String("department", "", "the rules of a department with its own workflow file")
	fileArg := fs.String("file", "", "the rules of a candidate workflow file, read only, before it replaces the live one")
	if err := parseFlagsArgs(ctx, fs, args, maxArgs(1)); err != nil {
		return err
	}
	if err := refuseWorkflowPath(*workflowArg); err != nil {
		return err
	}
	candidate := strings.TrimSpace(*fileArg)
	switch {
	case candidate != "" && strings.TrimSpace(*deptArg) != "":
		return fmt.Errorf("--file and --department name two different files: --file shows the candidate as written, --department the department's live file; pass one")
	case candidate != "" && fs.NArg() == 1:
		return fmt.Errorf("--file and an issue slug name two different files: --file shows the candidate as written, the slug its department's live file; pass --type/--system with --file instead")
	case candidate == "" && proj == nil:
		return fmt.Errorf("process transitions needs a project — pass --project <slug> or run from a project root (or --file <path> to read one workflow file)")
	}
	var dept string
	var err error
	if candidate == "" {
		if dept, err = departmentFlag(proj, *deptArg); err != nil {
			return err
		}
	}
	systemFlag := *systemArg
	if systemFlag == "" {
		systemFlag = *workflowArg
	}
	typeFlag := strings.TrimSpace(*typeArg)
	hasIssueRef := fs.NArg() == 1
	issue, system, systemSource, err := transitionsScope(ctx, fs.Arg(0), hasIssueRef, systemFlag)
	if err != nil {
		return err
	}
	var issueSlug string
	if issue != nil {
		dept, issueSlug = proj.DepartmentOf(issue), issue.Slug
	}

	if candidate != "" {
		if wf, candidate, err = candidateWorkflow(candidate); err != nil {
			return err
		}
	} else if wf, err = proj.WorkflowFor(dept); err != nil {
		return err
	}
	if typeFlag != "" {
		if err := checkTypeFlag(wf, typeFlag); err != nil {
			return err
		}
	}
	scoped := wf
	switch {
	case issue != nil:
		scoped = wf.ForIssue(issue)
	case typeFlag != "":
		scoped = wf.ForType(typeFlag).ForSystem(system)
	case strings.TrimSpace(system) != "":
		scoped = wf.ForSystem(system)
	}

	fmt.Fprintln(ctx.Stdout, transitionsHeader(scoped.ActiveType, system, systemSource, issueSlug, typeFlag, hasIssueRef))
	printTransitionsSource(ctx.Stdout, proj, wf, scoped, candidate, dept, hasIssueRef)

	statusOrder := scoped.GetStatusOrder()
	renderTransitions(ctx.Stdout, scoped, statusOrder)
	printTransitionsFooter(ctx.Stdout, scoped, system)
	if candidate != "" {
		printCandidateLint(ctx.Stdout, candidate, proj, "process transitions")
		return nil
	}
	// The Product hall draws this workflow; point the owner at a station.
	if dept == "" && len(statusOrder) > 0 {
		printHallPointer(ctx.Stdout, proj, statusOrder)
	}
	return nil
}

// printTransitionsSource prints which workflow file the rules come from,
// the project's departments when no issue or candidate is named, and a
// note when the rules carry no type.
func printTransitionsSource(w io.Writer, proj *tracker.Project, wf, scoped *tracker.WorkflowConfig, candidate, dept string, hasIssueRef bool) {
	if candidate != "" {
		fmt.Fprintf(w, "Workflow file: %s\n", candidateLabel(candidate))
	} else {
		fmt.Fprintf(w, "Workflow file: %s\n", issueWorkflowFileLabel(proj, wf))
	}
	if !hasIssueRef && candidate == "" {
		printWorkflowDepartments(w, proj, dept, "process transitions")
	}
	if wf.HasTypes() && scoped.ActiveType == "" {
		fmt.Fprintf(w, "(base rules with no type applied; types: %s — pass --type <name> or an issue slug)\n", strings.Join(wf.TypeNames(), ", "))
	}
	fmt.Fprintln(w)
}

// printHallPointer points the owner at the Product hall's stations, gates
// and CI for this workflow.
func printHallPointer(w io.Writer, proj *tracker.Project, statusOrder []string) {
	hall := viewerBaseURL(proj) + "/p/" + proj.Slug + "/hall"
	fmt.Fprintln(w)
	fmt.Fprintf(w, "In the viewer, the Product hall opens each status: %s/station/<status> (e.g. %s/station/%s); gates %s/gate/<status>, CI %s/ci\n", hall, hall, strings.ToLower(fragmentStatus(statusOrder[len(statusOrder)/2])), hall, hall)
}

// transitionsScope is the issue named by the positional (when hasIssueRef)
// and the system the rules are scoped to, with where that system came from.
func transitionsScope(ctx *Context, issueRef string, hasIssueRef bool, systemFlag string) (*tracker.Issue, string, string, error) {
	switch {
	case hasIssueRef:
		issue, _, err := findIssueOrErr(ctx, issueRef)
		if err != nil {
			return nil, "", "", err
		}
		return issue, issue.System, fmt.Sprintf("issue %s", issue.Slug), nil
	case systemFlag != "":
		return nil, systemFlag, fmt.Sprintf("--system %s", systemFlag), nil
	}
	return nil, "", "", nil
}

// transitionsHeader is process transitions' first line: the type, system
// or issue the rules are scoped to.
func transitionsHeader(activeType, system, systemSource, issueSlug, typeFlag string, hasIssueRef bool) string {
	switch {
	case activeType != "" && system != "" && hasIssueRef:
		return fmt.Sprintf("== Transition Rules — type %q, system %q (%s) ==", activeType, system, systemSource)
	case activeType != "" && hasIssueRef:
		return fmt.Sprintf("== Transition Rules — type %q (issue %s; no system overlay) ==", activeType, issueSlug)
	case activeType != "" && system != "":
		return fmt.Sprintf("== Transition Rules — type %q, system %q ==", activeType, system)
	case activeType != "" && typeFlag != "":
		return fmt.Sprintf("== Transition Rules — type %q ==", activeType)
	case hasIssueRef && system != "":
		return fmt.Sprintf("== Transition Rules — system %q (%s) ==", system, systemSource)
	case hasIssueRef:
		return fmt.Sprintf("== Transition Rules — issue %s (no system overlay; project default) ==", issueSlug)
	case system != "":
		return fmt.Sprintf("== Transition Rules — system %q ==", system)
	}
	return "== Transition Rules =="
}

// renderTransitions prints the initial state, then each transition once:
// in the order of the status it goes to, then the rest as written.
func renderTransitions(w io.Writer, scoped *tracker.WorkflowConfig, statusOrder []string) {
	if len(statusOrder) > 0 {
		first := statusOrder[0]
		fmt.Fprintf(w, "  → %-26s  Initial state — title only\n", first)
	}

	rendered := map[string]bool{}
	for _, s := range statusOrder {
		for _, t := range scoped.Transitions {
			if t.To != s {
				continue
			}
			key := t.From + "→" + t.To
			if rendered[key] {
				continue
			}
			rendered[key] = true
			renderTransition(w, t, scoped)
		}
	}
	for _, t := range scoped.Transitions {
		key := t.From + "→" + t.To
		if rendered[key] {
			continue
		}
		rendered[key] = true
		renderTransition(w, t, scoped)
	}
}

// printTransitionsFooter prints the strictness note, the optional and
// global statuses, and, on the default workflow, its system overlays.
func printTransitionsFooter(w io.Writer, scoped *tracker.WorkflowConfig, system string) {
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Transitions are strict — you cannot skip required statuses.")

	var optional []string
	var globalStatuses []string
	for _, st := range scoped.Statuses {
		if st.Optional {
			optional = append(optional, st.Name)
		}
		if st.Global {
			globalStatuses = append(globalStatuses, st.Name)
		}
	}
	if len(optional) > 0 {
		fmt.Fprintf(w, "\nOptional statuses (skippable on forward transitions): %s\n", strings.Join(optional, ", "))
	}
	if len(globalStatuses) > 0 {
		fmt.Fprintf(w, "Global statuses (transitions from them to any status are allowed): %s\n", strings.Join(globalStatuses, ", "))
	}

	if system == "" && len(scoped.Systems) > 0 {
		var names []string
		for name := range scoped.Systems {
			names = append(names, name)
		}
		sort.Strings(names)
		fmt.Fprintln(w)
		fmt.Fprintln(w, "This is the project's default workflow. Per-system overlays are configured for:")
		fmt.Fprintf(w, "  %s\n", strings.Join(names, ", "))
		fmt.Fprintln(w, "Run 'issue-cli process transitions --system <name>' or 'issue-cli process transitions <issue-slug>' to see the rules for a specific workflow.")
	}
}

func renderTransition(w io.Writer, t tracker.WorkflowTransition, wf *tracker.WorkflowConfig) {
	from := t.From
	if from == "" {
		from = "(any)"
	}
	if from == "*" {
		from = "* (any)"
	}
	label := fmt.Sprintf("%s → %s", from, t.To)
	descs := transitionActionDescriptions(t, wf)
	if len(descs) == 0 {
		fmt.Fprintf(w, "  %-28s  (no rules)\n", label)
		return
	}
	fmt.Fprintf(w, "  %-28s  %s\n", label, descs[0])
	for _, d := range descs[1:] {
		fmt.Fprintf(w, "  %-28s    %s\n", "", d)
	}
}

func transitionActionDescriptions(t tracker.WorkflowTransition, wf *tracker.WorkflowConfig) []string {
	var descs []string
	for _, action := range t.Actions {
		desc := tracker.DescribeAction(action, t.To)
		if strings.TrimSpace(desc) == "" {
			continue
		}
		descs = append(descs, desc)
	}
	for _, f := range t.Fields {
		target := strings.TrimSpace(f.Target)
		if target == "" {
			target = "frontmatter"
		}
		qualifier := "Prompts for"
		if f.Required {
			qualifier = "Required"
		}
		switch {
		case target == "frontmatter":
			descs = append(descs, fmt.Sprintf("%s frontmatter field %q (set via `--field %s=…` or `set-meta`)", qualifier, f.Name, f.Name))
		case strings.HasPrefix(target, "section:"):
			section := strings.TrimSpace(strings.TrimPrefix(target, "section:"))
			descs = append(descs, fmt.Sprintf("%s field %q appended to ## %s (set via `--field %s=…`)", qualifier, f.Name, section, f.Name))
		default:
			descs = append(descs, fmt.Sprintf("%s field %q (target: %s)", qualifier, f.Name, target))
		}
	}
	return descs
}

// nextTransitionContract returns the validations/approvals (requires) and the
// side-effects (will) of the transition that would move the issue from
// fromStatus to toStatus, using the same wording as `process transitions`.
// Returns empty slices when no rule applies (or no matching transition exists),
// so callers can render each bucket only when non-empty.
func nextTransitionContract(wf *tracker.WorkflowConfig, fromStatus, toStatus string) (requires, sideEffects []string) {
	t := wf.ResolveTransition(fromStatus, toStatus)
	if t == nil {
		return nil, nil
	}
	for _, d := range transitionActionDescriptions(*t, wf) {
		if strings.HasPrefix(d, "Side-effect:") {
			sideEffects = append(sideEffects, d)
		} else {
			requires = append(requires, d)
		}
	}
	return requires, sideEffects
}

func runProcessSchema(ctx *Context) error {
	w := ctx.Stdout
	fmt.Fprintln(w, "== workflow.yaml schema ==")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Driven off Go struct tags — every field the parser honors appears here.")
	fmt.Fprintln(w, "Edit workflow.yaml at the project root (or demo/workflow.yaml for the demo).")

	for _, section := range tracker.WorkflowSchemaSections() {
		fmt.Fprintln(w)
		fmt.Fprintf(w, "== %s  (struct: %s) ==\n", section.Path, section.Title)
		width := maxFieldWidth(section.Fields)
		for _, f := range section.Fields {
			name := f.Name
			if f.Optional {
				name += "?"
			}
			desc := f.Description
			if desc == "" {
				desc = "(no description)"
			}
			fmt.Fprintf(w, "  %-*s  %-24s  %s\n", width, name, f.Type, desc)
		}
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "== Action types (transitions[].actions[].type) ==")
	wd := maxNamedWidth(tracker.WorkflowActionTypes)
	for _, a := range tracker.WorkflowActionTypes {
		fmt.Fprintf(w, "  %-*s  %s\n", wd, a.Name, a.Description)
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "== Validation rules (actions[].rule when type=validate) ==")
	wd = maxNamedWidth(tracker.WorkflowValidationRules)
	for _, r := range tracker.WorkflowValidationRules {
		fmt.Fprintf(w, "  %-*s  %s\n", wd, r.Name, r.Description)
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "Fields marked with ? are optional (yaml omitempty).")
	fmt.Fprintln(w, "Run 'issue-cli process changes' to see when features were added.")
	return nil
}

func runProcessChanges(ctx *Context) error {
	releases, err := fetchReleases(releasesRepo)
	if err == nil && len(releases) > 0 {
		printReleases(ctx.Stdout, releases)
		return nil
	}
	if err != nil {
		fmt.Fprintf(ctx.Stderr, "warning: could not fetch releases from github (%v); using embedded CHANGELOG.md\n", err)
	}
	printEmbeddedChangelog(ctx.Stdout)
	return nil
}

func printReleases(w io.Writer, releases []githubRelease) {
	fmt.Fprintln(w, "== issue-cli / workflow release history ==")
	fmt.Fprintf(w, "(from https://github.com/%s/releases)\n\n", releasesRepo)
	printed := 0
	for _, r := range releases {
		if r.Draft {
			continue
		}
		title := r.Name
		if title == "" {
			title = r.TagName
		}
		date := r.PublishedAt
		if t, perr := time.Parse(time.RFC3339, date); perr == nil {
			date = t.Format("2006-01-02")
		}
		fmt.Fprintf(w, "## %s — %s\n\n", title, date)
		if body := strings.TrimSpace(r.Body); body != "" {
			fmt.Fprintln(w, body)
			fmt.Fprintln(w)
		}
		printed++
		if printed >= 20 {
			break
		}
	}
	fmt.Fprintln(w, "Run 'issue-cli process schema' to see the current workflow.yaml schema.")
}

func printEmbeddedChangelog(w io.Writer) {
	if strings.TrimSpace(changelogMD) == "" {
		fmt.Fprintln(w, "(no changelog embedded)")
		return
	}
	fmt.Fprintln(w, "== issue-cli / workflow release history (offline) ==")
	fmt.Fprintln(w)
	trimmed, omitted := trimChangelogToVersions(changelogMD, 20)
	fmt.Fprint(w, trimmed)
	if !strings.HasSuffix(trimmed, "\n") {
		fmt.Fprintln(w)
	}
	if omitted > 0 {
		fmt.Fprintf(w, "\n(%d older version entries omitted; see cmd/issue-cli/CHANGELOG.md for the full history)\n", omitted)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Run 'issue-cli process schema' to see the current workflow.yaml schema.")
}

// trimChangelogToVersions keeps the preamble (everything before the first
// "## v" heading) plus the first `max` version sections.
func trimChangelogToVersions(md string, max int) (string, int) {
	lines := strings.Split(md, "\n")
	var preamble, kept []string
	total, seen := 0, 0
	seenFirst := false
	dropping := false
	for _, line := range lines {
		if strings.HasPrefix(line, "## v") {
			total++
			if !seenFirst {
				seenFirst = true
			}
			if seen < max {
				seen++
				dropping = false
			} else {
				dropping = true
				continue
			}
		} else if dropping {
			continue
		}
		if !seenFirst {
			preamble = append(preamble, line)
		} else {
			kept = append(kept, line)
		}
	}
	omitted := total - seen
	if omitted < 0 {
		omitted = 0
	}
	return strings.Join(append(preamble, kept...), "\n"), omitted
}

func maxFieldWidth(fields []tracker.SchemaFieldDoc) int {
	w := 0
	for _, f := range fields {
		n := len(f.Name)
		if f.Optional {
			n++
		}
		if n > w {
			w = n
		}
	}
	return w
}

func maxNamedWidth(items []tracker.SchemaNamedDoc) int {
	w := 0
	for _, i := range items {
		if len(i.Name) > w {
			w = len(i.Name)
		}
	}
	return w
}
