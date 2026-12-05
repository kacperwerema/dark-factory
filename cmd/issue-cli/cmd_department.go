package main

import (
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/depttemplate"
	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// departmentListRow is one row of department list.
type departmentListRow struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Kind        string `json:"kind"` // built-in | template | configured
	Description string `json:"description"`
	Workflow    string `json:"workflow,omitempty"`
	Installed   bool   `json:"installed"`
	Add         string `json:"add,omitempty"`
	// Group lists a group's departments (a group template's children, or
	// a configured group's); Parent is the group a department is under.
	Group  []string `json:"group,omitempty"`
	Parent string   `json:"parent,omitempty"`
	// Optional are a group template's departments that can join it later
	// (department add <key> --parent <group>).
	Optional []string `json:"optional,omitempty"`
}

// departmentRows are HQ and Product, each bundled template, then the
// project's departments no template made.
func departmentRows(proj *tracker.Project) []departmentListRow {
	rows := []departmentListRow{
		{Key: "hq", Name: "HQ", Kind: "built-in", Description: "the CEO's room: the business goals the departments roll up into", Installed: true},
		{Key: "product", Name: tracker.ProductName, Kind: "built-in", Description: "the software factory: every issue no other department claims", Workflow: "development", Installed: true},
	}
	byTemplate := map[string]bool{}
	for _, t := range depttemplate.List() {
		r := departmentListRow{Key: t.Key, Name: t.Name, Kind: "template", Description: t.Description, Workflow: t.Workflow, Installed: t.Installed(proj)}
		if t.Group {
			r.Group = append([]string{}, t.Children...)
			r.Optional = append([]string{}, t.Optional...)
		}
		if g := proj.GroupOf(t.Name); g != nil {
			r.Parent = g.Name
		}
		if !r.Installed {
			r.Add = tracker.InjectProject(proj, "issue-cli department add "+t.Key)
		}
		byTemplate[tracker.DepartmentKey(t.Name)] = true
		if d := t.InstalledAs(proj); d != nil {
			byTemplate[tracker.DepartmentKey(d.Name)] = true
		}
		rows = append(rows, r)
	}
	for _, d := range proj.Departments {
		if key := tracker.DepartmentKey(d.Name); !byTemplate[key] {
			r := departmentListRow{Key: key, Name: d.Name, Kind: "configured", Description: d.Role, Workflow: d.Workflow, Installed: true}
			for _, c := range proj.Children(d.Name) {
				r.Group = append(r.Group, tracker.DepartmentKey(c.Name))
			}
			if g := proj.GroupOf(d.Name); g != nil {
				r.Parent = g.Name
			}
			rows = append(rows, r)
		}
	}
	return rows
}

func runDepartmentList(ctx *Context, args []string) error {
	if _, err := parsePositionals(ctx, "department list", args, 0); err != nil {
		return err
	}
	rows := departmentRows(ctx.Project)
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, rows)
	}
	w := ctx.Stdout
	section := ""
	for _, r := range rows {
		head := map[string]string{"built-in": "Built in", "template": "Templates", "configured": "Also in projects.yaml"}[r.Kind]
		if head != section {
			if section != "" {
				fmt.Fprintln(w)
			}
			fmt.Fprintf(w, "== %s ==\n", head)
			section = head
		}
		state := ""
		switch {
		case r.Kind == "template" && r.Installed:
			state = " ✓ installed"
		case r.Kind == "template":
			state = " (not installed)"
		}
		if len(r.Group) > 0 {
			can := ""
			if len(r.Optional) > 0 {
				can = "; can join later: " + strings.Join(r.Optional, ", ")
			}
			state = " (group: " + strings.Join(r.Group, ", ") + can + ")" + state
		}
		if r.Parent != "" {
			state += " · in group " + r.Parent
		}
		fmt.Fprintf(w, "  %-10s %s%s\n", r.Key, r.Name, state)
		desc := r.Description
		if r.Workflow != "" {
			desc += " · workflow: " + r.Workflow
		}
		if desc != "" {
			fmt.Fprintf(w, "             %s\n", desc)
		}
		if r.Add != "" {
			fmt.Fprintf(w, "             add: %s\n", r.Add)
		}
	}
	return nil
}

// refuseWorker stops a worker from editing the owner's projects.yaml.
func refuseWorker(ctx *Context, verb, what string) error {
	issues, _ := tracker.LoadIssues(ctx.Project.IssueDir)
	if me := guardWho(ctx, issues, verb); me.Role == tracker.RoleWorker {
		return fmt.Errorf("workers never %s: it edits the owner's projects.yaml. Ask the CEO on your issue trail (issue-cli comment <slug> \"question: …\")", what)
	}
	return nil
}

func runDepartmentAdd(ctx *Context, args []string) error {
	fs := newFlagSet("department add", ctx)
	parent := fs.String("parent", "", "put the department under this group (a department of the project)")
	dry := fs.Bool("dry-run", false, "print the plan, change nothing")
	commit := fs.Bool("commit", false, "commit the files the add wrote (only those) in the project's git repository")
	partnerPath := fs.String("partner-path", "", "where you install the template's partner program (default: the template's); recorded, never created")
	mission := fs.String("mission", "", "this project's mission for the department (default: the template's sample, marked)")
	var goalFlags multiFlag
	fs.Var(&goalFlags, "goal", "a goal of this project's, <id>=<name>/<target>/<period> (repeatable; given, they are the department's goals)")
	if err := parseFlagsArgs(ctx, fs, args, exactArgs(1, &usageError{msg: "usage: issue-cli department add <template> [--mission \"…\"] [--goal \"<id>=<name>/<target>/<period>\"]... [--parent <group>] [--partner-path <dir>] [--commit] [--dry-run]\nTemplates: " + strings.Join(depttemplate.Keys(), ", ")})); err != nil {
		return err
	}
	proj := ctx.Project
	tmpl, err := depttemplate.Load(fs.Arg(0))
	if err != nil {
		return fmt.Errorf("%v; templates: %s (issue-cli department list)", err, strings.Join(depttemplate.Keys(), ", "))
	}
	var own []tracker.Goal
	for _, f := range goalFlags {
		g, err := depttemplate.ParseGoal(f, tmpl)
		if err != nil {
			return err
		}
		own = append(own, g)
	}
	if !*dry {
		if err := refuseWorker(ctx, "department add", "add departments"); err != nil {
			return err
		}
	}
	plan, err := depttemplate.NewPlanWith(proj, tmpl, depttemplate.Options{Parent: *parent, PartnerPath: *partnerPath, Mission: *mission, Goals: own})
	if err != nil {
		return err
	}
	var gitState addedFiles
	if !*dry {
		if err := plan.Apply(proj); err != nil {
			return err
		}
		gitState = commitAdded(plan, *commit)
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, struct {
			*depttemplate.Plan
			DryRun bool `json:"dry_run"`
			addedFiles
			// PartnerOptions are the partners catalog's row ids for each
			// slot the template fills: listed, never installed.
			PartnerOptions map[string][]string `json:"partner_options,omitempty"`
		}{plan, *dry, gitState, partnerOptions(plan)})
	}
	w := ctx.Stdout
	if *dry {
		fmt.Fprintf(w, "Dry run: department add %s (nothing changed)\n", tmpl.Key)
	} else {
		fmt.Fprintf(w, "✓ Added department %s (template %s)\n", plan.Name, tmpl.Key)
	}
	verb := "Added to"
	if *dry {
		verb = "Would add to"
	}
	printPlan(w, plan, proj, verb, *dry)
	for _, c := range plan.Children {
		fmt.Fprintf(w, "\nIn group %s: department %s (template %s)\n", plan.Name, c.Name, c.Template.Key)
		printPlan(w, c, proj, verb, *dry)
	}
	for _, n := range plan.Reparent {
		if *dry {
			fmt.Fprintf(w, "Would move %s under %s (parent: %s in projects.yaml; its files stay as they are)\n", n, plan.Name, plan.Key)
		} else {
			fmt.Fprintf(w, "Moved %s under %s (parent: %s in projects.yaml; its files stay as they are)\n", n, plan.Name, plan.Key)
		}
	}
	for _, n := range plan.Notes {
		fmt.Fprintln(w, n)
	}
	printInstall(w, plan)
	printHandoffs(w, plan, proj)
	printPartnerOptions(w, plan, proj)
	if *dry {
		args := tmpl.Key
		if *parent != "" {
			args += " --parent " + *parent
		}
		if *partnerPath != "" {
			args += " --partner-path " + *partnerPath
		}
		if *mission != "" {
			args += " --mission " + shell.Quote(*mission)
		}
		for _, g := range own {
			args += " --goal " + shell.Quote(depttemplate.GoalFlag(g))
		}
		fmt.Fprintf(w, "Apply: %s\n", tracker.InjectProject(proj, "issue-cli department add "+args))
		printSamples(w, plan, proj, true)
		return nil
	}
	fmt.Fprintln(w, "Next:")
	for _, c := range []string{
		"issue-cli department show " + plan.Key,
		"issue-cli create --department " + plan.Key + " --title \"<first brief>\"",
		"issue-cli lead spawn --department " + plan.Key,
	} {
		fmt.Fprintf(w, "  %s\n", tracker.InjectProject(proj, c))
	}
	if tmpl.Group {
		fmt.Fprintf(w, "%s is a group: its lead is the lead of its departments' leads. Add another department under it: %s\n", plan.Name,
			tracker.InjectProject(proj, "issue-cli department add <template> --parent "+plan.Key))
	}
	var roles, briefs []string
	files := append([]depttemplate.FileAction{}, plan.Files...)
	for _, c := range plan.Children {
		files = append(files, c.Files...)
	}
	for _, f := range files {
		switch {
		case strings.HasSuffix(f.Path, "/role.md"):
			roles = append(roles, f.Path)
		case strings.Contains(f.Path, "/jobs/"):
			briefs = append(briefs, f.Path)
		case strings.HasPrefix(f.Path, "workflows/"):
			departmentWorkflowNotes(w, proj, plan, tmpl.Workflow, f)
		}
	}
	fmt.Fprintf(w, "Edit %s to say what this department should know", strings.Join(roles, " and "))
	if len(briefs) > 0 {
		fmt.Fprintf(w, ", and each job's brief (%s)", strings.Join(briefs, ", "))
	}
	fmt.Fprintln(w, ".")
	if len(tmpl.Connectors) == 0 {
		fmt.Fprintf(w, "Templates carry no connectors: %s prints the config to add the outside tools it uses.\n",
			tracker.InjectProject(proj, "issue-cli connectors "+plan.Key))
	} else {
		fmt.Fprintf(w, "Its connectors are in the entry, keys as references only: %s shows which are set.\n",
			tracker.InjectProject(proj, "issue-cli connectors "+plan.Key))
	}
	gitState.print(w)
	if depttemplate.ConfigUncommitted(plan.Root, plan.Config) {
		fmt.Fprintf(w, "%s is in this repository and has uncommitted changes, the new department entry among them: commit it too (--commit leaves projects.yaml to you)\n", plan.Config)
	}
	printSamples(w, plan, proj, false)
	return nil
}

// printSamples ends department add with how to set the project's own
// mission and goals, for each department the add wrote with the
// template's samples (marked # sample: replace in projects.yaml).
func printSamples(w io.Writer, plan *depttemplate.Plan, proj *tracker.Project, dry bool) {
	var cmds []string
	for _, p := range append([]*depttemplate.Plan{plan}, plan.Children...) {
		if len(p.Samples) == 0 {
			continue
		}
		cmd := "issue-cli department update " + p.Key
		for _, s := range p.Samples {
			switch s {
			case "mission":
				cmd += ` --mission "…"`
			case "goals":
				cmd += ` --goal "<id>=<name>/<target>/<period>"`
			}
		}
		cmds = append(cmds, tracker.InjectProject(proj, cmd))
	}
	if len(cmds) == 0 {
		return
	}
	lead := "Set this project's own mission and goals (now the template's samples, marked # sample: replace): "
	if dry {
		lead = "The entry would carry the template's sample mission and goals: pass --mission and --goal, or set them after: "
	}
	fmt.Fprintln(w, lead+strings.Join(cmds, " ; "))
}

// printHandoffs prints the handoffs a template's departments usually have,
// for the owner to declare (never written: declared requests: make routing
// refuse every other route), and a group's departments that can join later.
func printHandoffs(w io.Writer, plan *depttemplate.Plan, proj *tracker.Project) {
	for _, p := range append([]*depttemplate.Plan{plan}, plan.Children...) {
		if p.Connections == "" {
			continue
		}
		fmt.Fprintf(w, "\nHandoffs %s usually has, to declare in %s under the project (not written: once requests: are declared, routing refuses every route not listed; merge with any connections: already there):\n%s",
			p.Name, p.Config, indentLines(p.Connections, "  "))
		fmt.Fprintf(w, "Check them: %s\n", tracker.InjectProject(proj, "issue-cli health lint --check departments"))
	}
	for _, o := range plan.Optional {
		fmt.Fprintf(w, "Can join %s later: %s (%s)\n", plan.Name, o.Name,
			tracker.InjectProject(proj, "issue-cli department add "+o.Template+" --parent "+plan.Key))
	}
}

// printInstall prints a template's partner install steps: printed only,
// never run (the partner is a separate program the user installs).
func printInstall(w io.Writer, plan *depttemplate.Plan) {
	pt := plan.Template.Partner
	if pt == nil {
		return
	}
	fmt.Fprintf(w, "\nPartner: %s at %s, pinned to %s (the entry records only the path and the commit; nothing was cloned or run)\n", pt.Name, plan.PartnerPath, pt.Commit)
	if plan.Install != "" {
		fmt.Fprintf(w, "Install steps (run them yourself):\n%s", indentLines(plan.Install, "  "))
	}
}

// addedFiles is what became of the files department add wrote in git.
type addedFiles struct {
	// Untracked are the written files git does not track (relative to the
	// project root); Committed is the commit --commit made of them.
	Untracked []string `json:"untracked,omitempty"`
	Committed string   `json:"committed,omitempty"`
	Commit    string   `json:"commit_command,omitempty"`
	GitError  string   `json:"git_error,omitempty"`
	subject   string
}

// commitAdded finds the files plan wrote that git does not track and, with
// commit, commits exactly those.
func commitAdded(plan *depttemplate.Plan, commit bool) addedFiles {
	var paths []string
	for _, p := range append([]*depttemplate.Plan{plan}, plan.Children...) {
		for _, f := range p.Files {
			if f.State == depttemplate.FileWrite {
				paths = append(paths, f.Path)
			}
		}
	}
	a := addedFiles{subject: "chore(departments): add the " + plan.Name + " department"}
	files, err := depttemplate.Untracked(plan.Root, paths)
	if err != nil {
		a.GitError = err.Error()
		return a
	}
	a.Untracked = files
	if len(files) == 0 {
		if commit && !depttemplate.InRepo(plan.Root) {
			a.GitError = plan.Root + " is not in a git repository: nothing committed"
		}
		return a
	}
	a.Commit = depttemplate.CommitCommand(plan.Root, files, a.subject)
	if commit {
		sha, err := depttemplate.CommitFiles(plan.Root, files, a.subject)
		if err != nil {
			a.GitError = err.Error()
			return a
		}
		a.Committed = sha
	}
	return a
}

func (a addedFiles) print(w io.Writer) {
	switch {
	case a.Committed != "":
		fmt.Fprintf(w, "✓ Committed %s (%d files): %s\n", a.Committed, len(a.Untracked), strings.Join(a.Untracked, ", "))
	case a.GitError != "" && len(a.Untracked) > 0:
		fmt.Fprintf(w, "Not committed (%s). New files git does not track yet: %s\nCommit them: %s\n", a.GitError, strings.Join(a.Untracked, ", "), a.Commit)
	case a.GitError != "":
		fmt.Fprintf(w, "Could not ask git about the new files: %s\n", a.GitError)
	case len(a.Untracked) > 0:
		fmt.Fprintf(w, "New files git does not track yet: %s\nCommit them, so they aren't lost or swept into an unrelated commit: %s\n(or add with --commit next time)\n",
			strings.Join(a.Untracked, ", "), a.Commit)
	}
}

// printPlan prints a plan's files and the projects.yaml entry it adds.
func printPlan(w io.Writer, plan *depttemplate.Plan, proj *tracker.Project, verb string, dry bool) {
	fmt.Fprintf(w, "Files (under %s):\n", plan.Root)
	for _, f := range plan.Files {
		word := map[string]string{
			depttemplate.FileWrite: "write",
			depttemplate.FileSame:  "already there, same as the template",
			depttemplate.FileKeep:  "kept your edited file (differs from the template, not overwritten)",
		}[f.State]
		if f.State == depttemplate.FileWrite && !dry {
			word = "wrote"
		}
		fmt.Fprintf(w, "  %s: %s\n", f.Path, word)
	}
	fmt.Fprintf(w, "%s project %s in %s, under departments:\n%s", verb, proj.Slug, plan.Config, indentLines(plan.Entry, "  "))
}

func indentLines(s, pad string) string {
	var b strings.Builder
	for _, l := range strings.SplitAfter(strings.TrimRight(s, "\n")+"\n", "\n") {
		if l != "" {
			b.WriteString(pad + l)
		}
	}
	return b.String()
}

func runDepartmentRemove(ctx *Context, args []string) error {
	fs := newFlagSet("department remove", ctx)
	dry := fs.Bool("dry-run", false, "say what would change, change nothing")
	if err := parseFlagsArgs(ctx, fs, args, exactArgs(1, &usageError{msg: "usage: issue-cli department remove <name> [--dry-run]"})); err != nil {
		return err
	}
	proj := ctx.Project
	arg := fs.Arg(0)
	switch tracker.DepartmentKey(arg) {
	case "hq", strings.ToLower(tracker.ProductName):
		return fmt.Errorf("%s is built in and can't be removed", arg)
	}
	d := proj.DepartmentByKey(arg)
	if d == nil {
		return fmt.Errorf("no department %q (departments: %s)", arg, strings.Join(proj.DepartmentKeys(), ", "))
	}
	if !*dry {
		if err := refuseWorker(ctx, "department remove", "remove departments"); err != nil {
			return err
		}
	}
	if kids := proj.Children(d.Name); len(kids) > 0 {
		var names []string
		for _, c := range kids {
			names = append(names, tracker.DepartmentKey(c.Name))
		}
		return fmt.Errorf("%s is a group with departments under it (%s); remove them first (issue-cli department remove <name>), or drop their parent: %s in projects.yaml", d.Name, strings.Join(names, ", "), tracker.DepartmentKey(d.Name))
	}
	issues, err := tracker.LoadIssues(proj.IssueDir)
	if err != nil {
		return fmt.Errorf("cannot load issues: %w", err)
	}
	var open []*tracker.Issue
	for _, issue := range issues {
		if proj.DepartmentOf(issue) == d.Name && !proj.IssueDone(issue) {
			open = append(open, issue)
		}
	}
	if len(open) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "department %s has %d open issue(s); move or finish them first:\n", d.Name, len(open))
		for _, issue := range open {
			fmt.Fprintf(&b, "  %s (%s): %s\n", issue.Slug, issue.Status,
				tracker.InjectProject(proj, fmt.Sprintf("issue-cli set-meta %s --key department --value <Department> --status <status>", issue.Slug)))
		}
		return fmt.Errorf("%s", strings.TrimRight(b.String(), "\n"))
	}
	var left []string
	for _, f := range []string{d.Workflow, d.Prompt} {
		if f != "" {
			left = append(left, f)
		}
	}
	if !*dry {
		if err := depttemplate.RemoveEntry(proj.ConfigPath, proj.Slug, d.Name); err != nil {
			return err
		}
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, map[string]any{"removed": d.Name, "config": proj.ConfigPath, "files_left": left, "dry_run": *dry})
	}
	if *dry {
		fmt.Fprintf(ctx.Stdout, "Dry run: would remove department %s from project %s in %s (nothing changed)\n", d.Name, proj.Slug, proj.ConfigPath)
	} else {
		fmt.Fprintf(ctx.Stdout, "✓ Removed department %s from project %s in %s\n", d.Name, proj.Slug, proj.ConfigPath)
	}
	if len(left) > 0 {
		fmt.Fprintf(ctx.Stdout, "Files left in place (delete them by hand if you don't need them): %s\n", strings.Join(left, ", "))
	}
	return nil
}

// departmentWorkflowNotes names the types of work the department's workflow
// file has (a channel each, in the marketing template) and, when add kept an
// edited file, how to put the bundled template next to it to compare.
func departmentWorkflowNotes(w io.Writer, proj *tracker.Project, plan *depttemplate.Plan, template string, f depttemplate.FileAction) {
	if f.State == depttemplate.FileKeep {
		side := strings.TrimSuffix(f.Path, ".yaml") + ".template.yaml"
		fmt.Fprintf(w, "Your %s was kept. To compare it with the %s template, write the template next to it: %s\n", f.Path, template,
			tracker.InjectProject(proj, "issue-cli workflow init --template "+template+" --out "+side))
	}
	wf, err := tracker.LoadWorkflow(filepath.Join(plan.Root, filepath.FromSlash(f.Path)))
	if err != nil || !wf.HasTypes() {
		return
	}
	names := wf.TypeNames()
	names[0] += " (default)"
	fmt.Fprintf(w, "Types of work: %s. Pick one with %s\n", strings.Join(names, ", "),
		tracker.InjectProject(proj, "issue-cli create --department "+plan.Key+" --type <type> --title \"...\""))
}

func runDepartmentUpdate(ctx *Context, args []string) error {
	fs := newFlagSet("department update", ctx)
	dry := fs.Bool("dry-run", false, "say what would change, change nothing")
	side := fs.Bool("side", false, "write the template's text next to each file you edited (<name>.template.md), to compare")
	mission := fs.String("mission", "", "set the department's mission in projects.yaml (only that line changes)")
	var goalFlags, dropFlags multiFlag
	fs.Var(&goalFlags, "goal", "set or add a goal, <id>=<name>/<target>/<period> (repeatable)")
	fs.Var(&dropFlags, "drop-goal", "remove the goal with this id (repeatable)")
	if err := parseFlagsArgs(ctx, fs, args, exactArgs(1, &usageError{msg: "usage: issue-cli department update <name> [--dry-run] [--side]\n       issue-cli department update <name> [--mission \"…\"] [--goal \"<id>=<name>/<target>/<period>\"]... [--drop-goal <id>]... [--dry-run]"})); err != nil {
		return err
	}
	proj := ctx.Project
	d := proj.DepartmentByKey(fs.Arg(0))
	if d == nil {
		return fmt.Errorf("no department %q (departments: %s)", fs.Arg(0), strings.Join(proj.DepartmentKeys(), ", "))
	}
	var tmpl *depttemplate.Template
	for _, t := range depttemplate.List() {
		if got := t.InstalledAs(proj); got != nil && got.Name == d.Name {
			tmpl = t
		}
	}
	missionSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "mission" {
			missionSet = true
		}
	})
	if missionSet || len(goalFlags) > 0 || len(dropFlags) > 0 {
		if *side {
			return &usageError{msg: "--side compares template files; it does not go with --mission, --goal or --drop-goal"}
		}
		own := depttemplate.Own{Drop: dropFlags}
		if missionSet {
			own.Mission = mission
		}
		for _, f := range goalFlags {
			g, err := depttemplate.ParseGoal(f, tmpl)
			if err != nil {
				return err
			}
			own.Goals = append(own.Goals, g)
		}
		return runDepartmentSetOwn(ctx, d, tmpl, own, *dry)
	}
	if tmpl == nil {
		return fmt.Errorf("%s was not added from a bundled template: there is no newer text for it", d.Name)
	}
	u, err := depttemplate.NewUpdate(proj, tmpl)
	if err != nil {
		return err
	}
	if !*dry {
		if err := refuseWorker(ctx, "department update", "update departments"); err != nil {
			return err
		}
		if err := u.Apply(proj); err != nil {
			return err
		}
	}
	var sides []depttemplate.SideFile
	if *side && !*dry {
		if sides, err = u.SideFiles(); err != nil {
			return err
		}
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, map[string]any{"update": u, "dry_run": *dry, "side_files": sides})
	}
	w := ctx.Stdout
	switch {
	case u.Pending() == 0 && u.Edited() == 0:
		fmt.Fprintf(w, "%s is up to date with the %s template.\n", d.Name, tmpl.Key)
	case u.Pending() == 0:
		fmt.Fprintf(w, "Nothing to update in %s: what differs from the %s template is your own text, kept.\n", d.Name, tmpl.Key)
	case *dry:
		fmt.Fprintf(w, "Dry run: department update %s (nothing changed)\n", tracker.DepartmentKey(d.Name))
	default:
		fmt.Fprintf(w, "✓ Updated %s to the %s template's text\n", d.Name, tmpl.Key)
	}
	for _, it := range u.Items {
		word := ""
		switch it.State {
		case depttemplate.UpdateOld:
			word = "updated"
			if *dry {
				word = "would update"
			}
			if !it.File {
				word += fmt.Sprintf(": %q → %q", it.Have, it.Want)
			}
		case depttemplate.UpdateMissing:
			word = "added: a new starter from the template (yours to edit)"
			if *dry {
				word = "would add: a new starter from the template (yours to edit)"
			}
		case depttemplate.UpdateEdited:
			word = "kept: not an earlier template's text (you or workflow upgrade changed it)"
		default:
			continue
		}
		where := it.What
		if !it.File {
			where = it.What + " (" + proj.ConfigPath + ")"
		}
		fmt.Fprintf(w, "  %s: %s\n", where, word)
	}
	for _, s := range sides {
		if s.Kept {
			fmt.Fprintf(w, "Kept %s: it is already there with other text (delete it to get the template's)\n", s.Path)
		} else {
			fmt.Fprintf(w, "Wrote the template's text next to your file: %s (a copy to compare: delete it when done, don't commit it)\n", s.Path)
		}
	}
	if u.Edited() > 0 && !*side {
		fmt.Fprintf(w, "To compare an edited file with the new text: %s\n", tracker.InjectProject(proj, "issue-cli department update "+tracker.DepartmentKey(d.Name)+" --side"))
	}
	if !*dry && u.Pending() > 0 {
		var files []string
		for _, it := range u.Items {
			if it.File && (it.State == depttemplate.UpdateOld || it.State == depttemplate.UpdateMissing) {
				files = append(files, it.What)
			}
		}
		if len(files) > 0 {
			fmt.Fprintf(w, "Commit the new text: %s\n", depttemplate.CommitCommand(proj.Root(), files, "chore(departments): "+d.Name+" to the template's new text"))
		}
	}
	return nil
}

// runDepartmentSetOwn is department update --mission/--goal/--drop-goal:
// the project's own mission and goals, spliced into projects.yaml as text.
func runDepartmentSetOwn(ctx *Context, d *tracker.Department, tmpl *depttemplate.Template, own depttemplate.Own, dry bool) error {
	proj := ctx.Project
	key := tracker.DepartmentKey(d.Name)
	if proj.ConfigPath == "" {
		return fmt.Errorf("this project has no projects.yaml entry; run with --project <name> and a projects config")
	}
	if !dry {
		if err := refuseWorker(ctx, "department update", "update departments"); err != nil {
			return err
		}
		if err := depttemplate.SetOwn(proj.ConfigPath, proj.Slug, d.Name, tmpl, own); err != nil {
			return err
		}
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, map[string]any{"department": d.Name, "config": proj.ConfigPath, "set": own, "dry_run": dry})
	}
	w := ctx.Stdout
	if dry {
		fmt.Fprintf(w, "Dry run: department update %s (nothing changed)\n", key)
	} else {
		fmt.Fprintf(w, "✓ Updated %s's own mission and goals in %s\n", d.Name, proj.ConfigPath)
	}
	would := map[bool]string{true: "would set", false: "set"}[dry]
	if own.Mission != nil {
		fmt.Fprintf(w, "  mission: %s %q\n", would, *own.Mission)
	}
	for _, g := range own.Goals {
		fmt.Fprintf(w, "  goal %s: %s %s\n", g.ID, would, depttemplate.GoalFlag(g))
	}
	for _, id := range own.Drop {
		fmt.Fprintf(w, "  goal %s: %s\n", id, map[bool]string{true: "would remove", false: "removed"}[dry])
	}
	if dry {
		return nil
	}
	if p, err := tracker.LoadProjects(proj.ConfigPath); err == nil {
		for i := range p {
			if p[i].Slug != proj.Slug {
				continue
			}
			for _, s := range depttemplate.SampleFields(&p[i]) {
				if s.Key == key {
					fmt.Fprintf(w, "Still the %s template's sample: %s\n", s.Template.Key, tracker.InjectProject(proj, s.UpdateCommand()))
				}
			}
		}
	}
	return nil
}
