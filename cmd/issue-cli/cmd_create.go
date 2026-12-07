package main

import (
	"flag"
	"fmt"
	"github.com/kacperwerema/dark-factory/internal/goalwork"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/connections"
	"github.com/kacperwerema/dark-factory/internal/privacy"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
)

var createCommand = &Command{
	Name:      "create",
	ShortHelp: "Create a new issue",
	LongHelp: `Create a new issue file in the issues directory (or in issues/<system>/ when
--system is supplied). Only allows statuses earlier than backlog.

A --system named after a department does not put the issue in it: unless the
department lists that system, create warns and the issue is Product's; pass
--department to file it there.

--body gives the issue its first text in the same call (written above the
status template's sections); --body-file <path> (or - for stdin) reads it
raw, as append does, so backticks and $ survive the shell.

--parent <epic> writes parent: (the epic it belongs to); a slug that isn't
an epic on the board (type epic, or already another issue's parent) is
refused.

--label experiment, --label trial or --label design-first (repeatable)
writes labels: the markers that keep an issue's gates the owner's under
YOLO (experiment: every gate; trial: only the gate that adopts it). A title
starting "Try:" (a trial, as a sweep or a post-mortem proposes one) is
labelled trial by itself. On an issue already filed: update <slug> --label.

--goal <key> writes goal: (the projects.yaml goal it serves: hq/clients,
marketing/pages, or a bare id only one owner has); an unknown key is
refused with the keys the project has. The goal-without-work lint check
and the queue's out-of-work line name goals no open issue serves.

In a dark-factory checkout (the workflow catalog is there), a name from the
private-names list in the title or slug leaves the slug, pinned with slug:,
and create warns: a slug goes into the branch and every Refs: line, which
make leak-check scans. The title keeps the name.

create warns when a done issue may already hold the new one: its brief's
first lines name the same sweep source and item (an output id such as
o-20261117-f9bc, "report f9bc", the report issue's slug, or "from <slug>"
or "found by <slug>" for another issue's finding, and "item N",
"follow-up N" or "finding N"), one title of 3 or more words is the start
of the other, or its title shares at least 5 words and half of the
shorter title's. It names the done issues and the close --fixed-by line.
An open issue from the same source and item (a child already filed for
that finding) warns with the close --duplicate-of line. It never refuses.

create also warns when the title's key terms (its 6 rarest words, each in
at most 3% of the board's titles) are in another issue's title, open or
done, an active queue idea or a line of the changelog's ## Unreleased: 3
of them name it. It lists the 3 best and the line for the best one:
close --duplicate-of for an open issue, close --fixed-by for a done one
or a shipped line, queue link for a queue idea.

create warns when a chore's body names a code file under cmd/,
internal/, scripts/ or playtest/, or any other file the project's folder
has (workflow.yaml, a department's role.md; not issues/ or a dot folder):
a chore commits nothing. The warning has the set-type line; it never
refuses.

When workflow.yaml defines types of work, --type picks the issue's path
(default: default_type); the issue starts at that type's first status.

An issue one department files for another records who asked:
requested_by: is filled from the department lead or the worker (on another
department's issue) that runs create, or set with --requested-by <dept|hq>.
The company page draws it as a request between the two rooms. When
projects.yaml declares connections: requests:, a department lead or worker
asking off those routes is refused with the routes it has.

The title may come as the one positional instead of --title:
create "Fix heat overflow" --system Combat is create --title "Fix heat
overflow" --system Combat. Unquoted words, or a positional beside --title,
are refused with the --title "…" form.

Example:
  issue-cli create --title "Fix heat overflow" --system Combat --status idea
  issue-cli create "Fix heat overflow" --system Combat --type bugfix
  issue-cli create --title "Bigger play cards" --system UI --type tweak
  issue-cli create --title "Try: search reads comments" --system CLI
  issue-cli create --title "Ten client case studies" --goal hq/clients
  issue-cli create --title "Board: card colours" --system UI --parent ui/board-redesign
  issue-cli create --title "Engine: brand fields" --system Factory --requested-by marketing
  issue-cli create --department marketing --title "Spring menu post" --body "## Brief\n\nWhat and why."`,
	Run: runCreate,
}

func init() {
	registerCommand(createCommand)
}

func runCreate(ctx *Context, args []string) error {
	fs := newFlagSet("create", ctx)
	titleFlag := fs.String("title", "", "issue title (required)")
	systemFlag := fs.String("system", "", "system / category")
	statusFlag := fs.String("status", "", "initial status")
	priorityFlag := fs.String("priority", "", "priority")
	typeFlag := fs.String("type", "", "type of work (when workflow.yaml defines types:)")
	deptFlag := fs.String("department", "", "department (projects.yaml departments:): the issue walks its workflow file")
	requestedFlag := fs.String("requested-by", "", "the department (or hq) that asked for it; filled from a department lead or worker when unset")
	bodyFlag := fs.String("body", "", "the issue's first text, above the status template")
	bodyFileFlag := fs.String("body-file", "", "read the body from a file (or - for stdin); avoids shell mangling")
	parentFlag := fs.String("parent", "", parentFlagHelp)
	goalFlag := fs.String("goal", "", "the goal it serves (a projects.yaml goal key: hq/clients); writes goal:")
	var labelFlag multiFlag
	fs.Var(&labelFlag, "label", ownerLabelFlagHelp)
	if err := parseFlagsArgs(ctx, fs, args, func(fs *flag.FlagSet) error {
		return createTitleRefusal(fs, *titleFlag, fs.Args())
	}); err != nil {
		return err
	}
	if fs.NArg() == 1 {
		*titleFlag = fs.Arg(0)
	}
	body, err := resolveBodyInput(ctx, normalizeEscapedText(*bodyFlag), flagWasSet(fs, "body"), *bodyFileFlag, flagWasSet(fs, "body-file"))
	if err != nil {
		return err
	}
	if *titleFlag == "" {
		return fmt.Errorf("--title is required (or the title as the one positional)\n\nExample:\n  issue-cli create --title \"Fix heat overflow\" --system Combat --status idea")
	}
	labels, err := checkOwnerLabels(labelFlag)
	if err != nil {
		return fmt.Errorf("create: %w", err)
	}
	var extra [][2]string
	if flagWasSet(fs, "parent") {
		issues, err := ctx.Project.LoadIssues()
		if err != nil {
			return err
		}
		parent, err := checkParent(issues, *parentFlag, "")
		if err != nil {
			return fmt.Errorf("create: %w", err)
		}
		extra = append(extra, [2]string{"parent", parent})
	}
	if flagWasSet(fs, "goal") {
		key, err := goalwork.Check(ctx.Project, *goalFlag, ctx.now())
		if err != nil {
			return fmt.Errorf("create: %w", err)
		}
		extra = append(extra, [2]string{goalwork.Field, key})
	}
	_, err = writeNewIssue(ctx, newIssueSpec{
		Title: *titleFlag, System: *systemFlag, Status: *statusFlag, Priority: *priorityFlag,
		Type: *typeFlag, Department: *deptFlag, RequestedBy: *requestedFlag, Body: body,
		Extra: extra, Labels: labels,
	})
	return err
}

// createTitleRefusal lets create take its title as the one positional
// (create "Fix heat overflow" --system Combat), as agents type it: words, the
// positionals parsed. Several words, or one beside --title, are refused with
// the --title form.
func createTitleRefusal(fs *flag.FlagSet, title string, words []string) error {
	switch {
	case len(words) == 0:
		return nil
	case title != "":
		return &usageError{msg: fmt.Sprintf("create: the title is given twice: --title %s and %s\n\nPass one: issue-cli create --title %s …%s",
			hintValue(title), hintValue(words[0]), hintValue(title), helpHint(fs))}
	case len(words) > 1:
		joined := strings.Join(words, " ")
		return &usageError{msg: fmt.Sprintf("create: unexpected arguments %s: a title with spaces needs quotes\n\nRun: issue-cli create --title %s …%s",
			hintValue(joined), hintValue(joined), helpHint(fs))}
	}
	return nil
}

// newIssueSpec is what create writes; handoff fills Extra and Body too.
type newIssueSpec struct {
	Title, System, Status, Priority, Type, Department, RequestedBy string
	// Extra are frontmatter fields written after requested_by:, in order.
	Extra [][2]string
	// Body goes before the status template.
	Body string
	// Labels are written to labels:; a "Try:" title adds trial.
	Labels []string
}

// newIssue is the file writeNewIssue made.
type newIssue struct {
	File, Slug, Department, RequestedBy string
}

// writeNewIssue checks spec, writes the issue file and prints create's
// lines.
func writeNewIssue(ctx *Context, spec newIssueSpec) (*newIssue, error) {
	title, system := spec.Title, spec.System
	proj := ctx.Project
	dept, err := departmentFlag(proj, spec.Department)
	if err != nil {
		return nil, err
	}
	if spec.Department == "" {
		dept = proj.DepartmentOf(&tracker.Issue{System: system})
	}
	base, err := proj.WorkflowFor(dept)
	if err != nil {
		return nil, err
	}
	me := whoAmI(proj, nil)
	requestedBy, err := requestedByFor(proj, me, spec.RequestedBy, dept)
	if err != nil {
		return nil, err
	}
	route, err := checkRoute(proj, me, requestedBy, deptBox(dept))
	if err != nil {
		return nil, fmt.Errorf("create: %w", err)
	}
	typ, err := newIssueType(base, spec.Type)
	if err != nil {
		return nil, err
	}
	// The type's path decides which statuses exist; the backlog cut-off is
	// the base position so a type without backlog still can't start late.
	wf := base.ForType(typ)
	status, err := newIssueStatus(base, wf, typ, spec.Status)
	if err != nil {
		return nil, err
	}

	dir := proj.IssueDir
	if system != "" {
		dir = filepath.Join(dir, system)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, fmt.Errorf("failed to create system directory: %w", err)
		}
	}

	slug, private, filename := newIssueFile(proj, system, title)
	if _, err := os.Stat(filename); err == nil {
		return nil, fmt.Errorf("issue already exists: %s\nUse 'update' to modify existing issues.", filename)
	}

	n := newIssueFields{slug: slug, private: private, status: status, typ: typ, dept: dept, requestedBy: requestedBy,
		labels: withTrialLabel(title, spec.Labels), tmpl: wf.TemplateForStatus(status), route: route}
	content := newIssueContent(ctx, spec, n)
	if err := tracker.CheckIssueFrontmatter(content); err != nil {
		return nil, fmt.Errorf("failed to create issue: %w", err)
	}
	if err := os.WriteFile(filename, []byte(content), 0644); err != nil {
		return nil, fmt.Errorf("failed to create issue: %w", err)
	}

	display := slug
	if system != "" {
		display = strings.ToLower(system) + "/" + slug
	}
	printNewIssue(ctx, spec, base, wf, n, filename, display)
	return &newIssue{File: filename, Slug: display, Department: dept, RequestedBy: requestedBy}, nil
}

// newIssueFields is what writeNewIssue worked out for the file beside the
// spec.
type newIssueFields struct {
	slug, status, typ, dept, requestedBy string
	// private is the private-names lines the title hit (newIssueFile).
	private []int
	labels  []string
	// tmpl is the status's template, "" for none.
	tmpl  string
	route *connections.Decl
}

// newIssueType checks the --type flag against base's types and resolves
// it (the default type when it is empty).
func newIssueType(base *tracker.WorkflowConfig, typeFlag string) (string, error) {
	typ := strings.TrimSpace(typeFlag)
	if typ != "" {
		if !base.HasTypes() {
			return "", fmt.Errorf("--type %q: this project defines no types (add a types: block to workflow.yaml; see docs/Workflow/types.md)", typ)
		}
		if _, ok := base.Types[typ]; !ok {
			return "", fmt.Errorf("unknown type %q (types: %s)", typ, strings.Join(base.TypeNames(), ", "))
		}
	}
	typ, _ = base.ResolveType(typ)
	return typ, nil
}

// newIssueStatus is the status a new issue starts at: status, or the
// type's first one when it is empty, refused when it sits at or past
// backlog.
func newIssueStatus(base, wf *tracker.WorkflowConfig, typ, status string) (string, error) {
	statusOrder := wf.GetStatusOrder()
	if status == "" {
		status = "idea"
		for _, s := range statusOrder {
			if s != "none" {
				status = s
				break
			}
		}
	}

	idx := base.GetStatusIndex(status)
	backlogIdx := base.GetStatusIndex(base.RoleStatus(tracker.StatusRoleQueue))
	if backlogIdx == -1 {
		backlogIdx = 3
	}
	// A type's first status is where its issues start, however far down the
	// base list it sits (the marketing template's channels start at brief,
	// after the brand foundation's statuses).
	first := len(statusOrder) > 0 && status == statusOrder[0] && typ != ""
	if first || (idx != -1 && idx < backlogIdx && wf.GetStatusIndex(status) != -1) {
		return status, nil
	}
	var allowed []string
	for _, s := range statusOrder {
		if s == "none" {
			continue
		}
		if base.GetStatusIndex(s) < backlogIdx {
			allowed = append(allowed, "\""+s+"\"")
		}
	}
	if len(allowed) == 0 {
		// Nothing sits before backlog: an empty "allowed:" list would
		// leave the reader guessing (retro 20261031-051750).
		return "", fmt.Errorf("cannot create issue with status %q — the workflow needs a status before backlog to create issues in (add one, such as \"idea\", above \"backlog\" in statuses:)", status)
	}
	if typ != "" {
		return "", fmt.Errorf("cannot create a %s issue with status %q — allowed: %s", typ, status, strings.Join(allowed, ", "))
	}
	return "", fmt.Errorf("cannot create issue with status %q — allowed: %s", status, strings.Join(allowed, ", "))
}

// newIssueContent is the new issue's file: frontmatter, body and the
// status's template.
func newIssueContent(ctx *Context, spec newIssueSpec, n newIssueFields) string {
	var content strings.Builder
	content.WriteString("---\n")
	content.WriteString(fmt.Sprintf("title: \"%s\"\n", strings.ReplaceAll(spec.Title, "\"", "\\\"")))
	if len(n.private) > 0 {
		content.WriteString(fmt.Sprintf("slug: \"%s\"\n", n.slug))
	}
	content.WriteString(fmt.Sprintf("status: \"%s\"\n", n.status))
	content.WriteString(tracker.CreatedLine(ctx.now()))
	if spec.System != "" {
		content.WriteString(fmt.Sprintf("system: \"%s\"\n", spec.System))
	}
	if spec.Priority != "" {
		content.WriteString(fmt.Sprintf("priority: \"%s\"\n", spec.Priority))
	}
	if n.typ != "" {
		content.WriteString(fmt.Sprintf("type: \"%s\"\n", n.typ))
	}
	if spec.Department != "" && n.dept != "" {
		content.WriteString(fmt.Sprintf("department: \"%s\"\n", n.dept))
	}
	if n.requestedBy != "" {
		content.WriteString(fmt.Sprintf("%s: \"%s\"\n", connections.RequestedByField, connections.BoxName(ctx.Project, n.requestedBy)))
	}
	if len(n.labels) > 0 {
		content.WriteString("labels:\n")
		for _, l := range n.labels {
			content.WriteString(fmt.Sprintf("  - \"%s\"\n", l))
		}
	}
	for _, kv := range spec.Extra {
		content.WriteString(fmt.Sprintf("%s: \"%s\"\n", kv[0], strings.ReplaceAll(kv[1], "\"", "\\\"")))
	}
	content.WriteString("---\n")
	if spec.Body != "" {
		content.WriteString("\n" + strings.TrimRight(spec.Body, "\n") + "\n")
	}

	if n.tmpl != "" {
		content.WriteString("\n")
		content.WriteString(n.tmpl)
		content.WriteString("\n")
	} else {
		content.WriteString("\n")
	}
	return content.String()
}

// printNewIssue prints create's lines for the issue it wrote to filename.
func printNewIssue(ctx *Context, spec newIssueSpec, base, wf *tracker.WorkflowConfig, n newIssueFields, filename, display string) {
	proj, system, typ, requestedBy := ctx.Project, spec.System, n.typ, n.requestedBy
	fmt.Fprintf(ctx.Stdout, "✓ Created: %s\n", filename)
	fmt.Fprintf(ctx.Stdout, "file: %s\n", filename)
	fmt.Fprintf(ctx.Stdout, "  Slug: %s\n", display)
	for _, l := range n.labels {
		why := "YOLO passes none of its gates; the owner adopts it"
		switch {
		case l == tracker.DesignFirstLabel:
			why = "the owner sees the design before the build, even in YOLO"
		case l == tracker.TrialLabel:
			why = "YOLO passes its gates up to the one that adopts it, which waits for the owner"
			if !tracker.IsTrial(spec.Labels) {
				why = "a trial, by its title's \"Try:\"; " + why
			}
		}
		fmt.Fprintf(ctx.Stdout, "  Labelled %s: %s\n", l, why)
	}
	if len(n.private) > 0 {
		fmt.Fprintf(ctx.Stdout, "  ⚠ The title names a private project (line %s of the private-names list): the slug leaves it out, so the branch and every Refs: line stay clean for make leak-check. The title keeps it; the slug is pinned with slug:.\n", joinInts(n.private))
	}
	if base.File != "" {
		fmt.Fprintf(ctx.Stdout, "  Department: %s (workflow %s: %s)\n", base.Department, base.File, base.StatusNames())
	}
	if typ != "" {
		fmt.Fprintf(ctx.Stdout, "  Type: %s%s\n", typ, otherTypesNote(base, typ, spec.Type == "", display, n.status))
		fmt.Fprintf(ctx.Stdout, "  Path: %s\n", wf.PathLine())
	}
	if name := proj.UnfiledDepartment(&tracker.Issue{System: system}); name != "" && spec.Department == "" {
		fmt.Fprintf(ctx.Stdout, "  ⚠ System %s names a department, but this issue is Product's: %s's systems: don't list it.\n", system, name)
		fmt.Fprintf(ctx.Stdout, "  For %s's work: issue-cli set-meta %s --key department --value %s (or create with --department %s)\n", name, display, name, name)
	}
	if requestedBy != "" {
		fmt.Fprintf(ctx.Stdout, "  Requested by %s: drawn as a request %s → %s on the company page (issue-cli connections)\n",
			connections.BoxName(proj, requestedBy), connections.BoxName(proj, requestedBy), connections.BoxName(proj, deptBox(n.dept)))
		if len(spec.Extra) == 0 {
			fmt.Fprintf(ctx.Stdout, "  Tip: issue-cli handoff %s --title … --why … also records the route, and tells you when it's done (issue-cli handoffs).\n", deptBox(n.dept))
		}
		if note := routeNote(proj, n.route); note != "" {
			fmt.Fprintln(ctx.Stdout, note)
		}
	}
	if n.tmpl != "" {
		fmt.Fprintln(ctx.Stdout, "✓ Template checkboxes added to issue body")
	}
	if issues, err := proj.LoadIssues(); err == nil {
		twins := findDoneTwins(proj, issues, display, spec.Title, spec.Body)
		warnDoneTwins(ctx.Stdout, display, twins)
		warned := map[string]bool{}
		for _, t := range twins {
			warned[t.Slug] = true
		}
		terms, matches := findKeyTermMatches(proj, issues, display, spec.Title, warned)
		warnKeyTerms(ctx.Stdout, display, terms, matches)
	}
	warnChoreCode(ctx.Stdout, display, choreCodeFiles(proj.Root(), typ, spec.Body))
}

// newIssueFile is where create writes an issue titled title in system: its
// slug (private names left out, see privateFreeSlug), the private-names
// lines that hit, and the file path.
func newIssueFile(proj *tracker.Project, system, title string) (string, []int, string) {
	dir := proj.IssueDir
	if system != "" {
		dir = filepath.Join(dir, system)
	}
	slug, private := privateFreeSlug(proj, tracker.Slugify(title), title)
	return slug, private, filepath.Join(dir, slug+".md")
}

// privateFreeSlug drops the owner's private names (privacy.PrivateNames)
// from a new issue's slug where the leak scan runs: a checkout with the
// workflow catalog, as the commit-msg hook's warning decides. A sweep or
// report named after another project would otherwise carry its name into
// the branch and every Refs: line (report 7ab1 item 8). Elsewhere a
// project names itself all the time, and the slug stays. private are the
// list's lines that hit; none means slug is unchanged.
func privateFreeSlug(proj *tracker.Project, slug, title string) (string, []int) {
	entries, err := os.ReadDir(filepath.Join(proj.Root(), filepath.FromSlash(workflowupgrade.CatalogPath)))
	if err != nil || len(entries) == 0 {
		return slug, nil
	}
	names, _ := privacy.PrivateNames()
	return privacy.CleanSlug(slug, title, names)
}

func joinInts(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ", ")
}

// otherTypesNote tells the agent which other types exist and how to switch,
// so types are discoverable from create output alone.
func otherTypesNote(wf *tracker.WorkflowConfig, typ string, defaulted bool, slug, status string) string {
	var others []string
	for _, n := range wf.TypeNames() {
		if n != typ {
			others = append(others, n)
		}
	}
	if len(others) == 0 {
		return ""
	}
	prefix := ""
	if defaulted {
		prefix = "default; "
	}
	if status != wf.FirstStatus(typ) {
		return fmt.Sprintf(" (%salso: %s; only a human can change it past %q)", prefix, strings.Join(others, ", "), wf.FirstStatus(typ))
	}
	return fmt.Sprintf(" (%salso: %s — issue-cli set-type %s <type> while at %s)", prefix, strings.Join(others, ", "), slug, status)
}

// deptBox is the connections box of a department name ("" is Product).
func deptBox(dept string) string {
	if dept == "" {
		return connections.Product
	}
	return tracker.DepartmentKey(dept)
}

// requestedByFor is the box that asks for a new issue of department dept:
// --requested-by when given (checked), else the caller's department when it
// is a department lead or a worker on another department's issue; "" when
// that is the issue's own box, or nobody (the CEO, a shell).
func requestedByFor(proj *tracker.Project, me Identity, flag, dept string) (string, error) {
	to := deptBox(dept)
	if flag = strings.TrimSpace(flag); flag != "" {
		from := connections.ResolveBox(proj, flag)
		if from == "" {
			return "", fmt.Errorf("--requested-by %q: no such department (one of: %s)", flag, strings.Join(connections.Boxes(proj), ", "))
		}
		if from == to {
			return "", nil
		}
		return from, nil
	}
	if len(proj.Departments) == 0 {
		return "", nil
	}
	from := ""
	switch {
	case me.Role == tracker.RoleDepartmentLead && me.Department != "":
		from = connections.ResolveBox(proj, me.Department)
	case me.Role == tracker.RoleWorker && me.Slug != "":
		issues, _ := tracker.LoadIssues(proj.IssueDir)
		if own := tracker.FindIssue(issues, me.Slug); own != nil {
			from = connections.BoxOf(proj, own)
		}
	}
	if from == to {
		return "", nil
	}
	return from, nil
}
