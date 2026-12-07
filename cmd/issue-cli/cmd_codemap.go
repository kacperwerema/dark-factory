package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/codemap"
	"github.com/kacperwerema/dark-factory/internal/gitdir"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/workflowupgrade"
)

var codemapCommand = &Command{
	Name:      "codemap",
	ShortHelp: "The code map: contexts by layer, imports between them, upward imports",
	LongHelp: `Print the project's code map (workbench.layers and workbench.contexts in
workflow.yaml, docs/workbench-files.md#code-map): each layer from the top,
its contexts with their packages and lines, the imports between contexts,
the imports that point up a layer (new ones first, with the file and line
that imports, and the known ones listed under leaks:), and the packages no
context lists. Imports are read from the source with go/parser; a project
without go.mod has a map of paths: only.

Run from another worktree of the project's repository (a worker's), it
reads that worktree, so imports the branch adds or drops count; elsewhere
it reads the project's checkout (main), cached per main head. --root <dir>
reads another checkout instead.

Examples:
  issue-cli codemap
  issue-cli codemap --root .
  issue-cli codemap --json`,
	Run: runCodemap,
}

var affectedCommand = &Command{
	Name:      "affected",
	ShortHelp: "A branch's footprint on the code map: contexts it works in and reaches",
	LongHelp: `Show what a change reaches through the code map: the packages it changes,
the packages that import them directly or not, the contexts it works in
(the changed packages' own, the contexts each changed viewer or CLI file
imports, the contexts a changed non-Go file's paths: match), the other
contexts it reaches, the binaries to rebuild and the changed packages that
import up a layer (Watch). In the dark-factory repo it ends with the
catalog impact: the catalog entries whose sources: the changed files and
the files the issue's body names match (the ones catalog-check will name),
with the catalog-bump command and the Catalog: n/a line to write, so a
design names them before the build, and each bundled template whose stamp
needs a bump. It holds for those files only: a file added to the plan
later needs another look.

With <slug> the files are the issue's work branch's changes since it left
main (the diff decisions_respected reads); a dispatched worker may leave
its own slug out (ISSUE_VIEWER_ISSUE_SLUG) when it gives no --files.
<slug> with --files is both: the branch's files and the ones you still mean
to change. The slug may come before --files or among its words.
--project may come after the command here too.
Before the branch has changes (in design), the paths the body names are
the files. --files takes several files as words (--files a b), comma
separated (--files a,b) or with --files repeated, or - for one file per
line on stdin (git diff --name-only);
./, absolute, file:line and file#Symbol forms are read as the file, and a
name that is no path in the checkout is listed as such.
The map is built from the worktree you run in when it is another worktree
of the project's repository (a worker's: imports the branch adds count),
else from the project's checkout (main); --root <dir> reads another one.

Examples:
  issue-cli affected <slug>
  issue-cli affected --files internal/tracker/issue.go docs/workflow.md
  issue-cli affected <slug> --files internal/tracker/issue.go
  git diff --name-only main... | issue-cli affected --files -
  issue-cli affected <slug> --json`,
	Run:         runAffected,
	LateProject: true,
}

func init() {
	registerCommand(codemapCommand)
	registerCommand(affectedCommand)
}

// codemapRoot is root, or with none given the project's folder in the
// worktree holding the cwd when that is another worktree of the project's
// repository (cwdWorktreeOf): a worker's codemap and affected read its
// branch, not main. "" is the project's checkout.
func codemapRoot(ctx *Context, root string) string {
	if root != "" {
		return root
	}
	return cwdWorktreeOf(ctx.Project.Root())
}

// cwdWorktreeOf is dir's path in the worktree holding the process's cwd,
// when that worktree is another one of the repository holding dir (same git
// common dir); "" outside git, in another repository or in dir's own
// checkout.
func cwdWorktreeOf(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	dirTop, dirCommon, ok := gitCheckout(abs)
	if !ok {
		return ""
	}
	top, common, ok := gitCheckout("")
	if !ok || common != dirCommon || top == dirTop {
		return ""
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(dirTop, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.Join(top, rel)
}

// codemapFor builds the map of root (the project's checkout when empty):
// cached per main head for the project's own, fresh for another root.
func codemapFor(ctx *Context, root string) (*codemap.Map, string, error) {
	if root == "" {
		wf := ctx.Project.LoadWorkflow()
		if wf == nil || !codemap.Configured(wf.Workbench) {
			return nil, "", errNoContexts(ctx.Project.Root())
		}
		return codemap.ForProject(ctx.Project, wf)
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, "", err
	}
	wf, err := tracker.LoadWorkflow(filepath.Join(abs, "workflow.yaml"))
	if err != nil {
		return nil, "", err
	}
	if wf == nil || !codemap.Configured(wf.Workbench) {
		return nil, "", errNoContexts(abs)
	}
	m, err := codemap.Build(abs, wf.Workbench)
	return m, "", err
}

func errNoContexts(root string) error {
	return fmt.Errorf("no code map: %s has no workbench.contexts in workflow.yaml. Add layers and contexts (docs/workbench-files.md#code-map), or see issue-cli workflow upgrade for the code-map entry", filepath.Join(root, "workflow.yaml"))
}

func runCodemap(ctx *Context, args []string) error {
	fs := newFlagSet("codemap", ctx)
	root := fs.String("root", "", "read this checkout instead of the project's (a worktree: --root .)")
	if err := parseFlags(ctx, fs, args); err != nil {
		return err
	}
	dir := codemapRoot(ctx, *root)
	m, sha, err := codemapFor(ctx, dir)
	if err != nil {
		return err
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, codemapJSON(m, sha, dir))
	}
	printCodemap(ctx.Stdout, m, sha, dir)
	return nil
}

type codemapOut struct {
	*codemap.Map
	Main     string          `json:"main,omitempty"`
	Root     string          `json:"root,omitempty"`
	Between  []codemap.Count `json:"between"`
	Upward   []codemapEdge   `json:"upward"`
	Unmapped []string        `json:"unmapped"`
}

type codemapEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	File  string `json:"file"`
	Line  int    `json:"line"`
	Known bool   `json:"known"`
}

func codemapJSON(m *codemap.Map, sha, root string) codemapOut {
	out := codemapOut{Map: m, Main: sha, Root: root, Between: m.Between(), Upward: []codemapEdge{}, Unmapped: m.Unmapped()}
	if out.Between == nil {
		out.Between = []codemap.Count{}
	}
	if out.Unmapped == nil {
		out.Unmapped = []string{}
	}
	for _, e := range m.Upward() {
		out.Upward = append(out.Upward, codemapEdge{From: e.From, To: e.To, File: e.File, Line: e.Line, Known: e.Known})
	}
	return out
}

func printCodemap(w io.Writer, m *codemap.Map, sha, root string) {
	where := ""
	switch {
	case sha != "":
		where = " (main at " + gitdir.ShortSHA(sha) + ")"
	case root != "":
		where = " (worktree " + root + ")"
	}
	fmt.Fprintf(w, "== Code map%s: %d packages, %d contexts, %d layers ==\n", where, len(m.Packages), len(m.Contexts), len(m.Layers))
	if !m.HasGo {
		fmt.Fprintln(w, "No go.mod: the map has no import graph; affected maps files by paths: only.")
	}
	for i := len(m.Layers) - 1; i >= 0; i-- {
		l := m.Layers[i]
		shared := ""
		if l.Shared {
			shared = " (shared)"
		}
		fmt.Fprintf(w, "\n%s%s\n", l.Name, shared)
		for _, c := range m.Contexts {
			if c.Level != l.Level {
				continue
			}
			fmt.Fprintf(w, "  %s [%s] · %d packages · %d lines\n", c.Name, c.Key, len(c.Packages), c.Lines)
			if c.Summary != "" {
				fmt.Fprintf(w, "    %s\n", c.Summary)
			}
			if len(c.Packages) > 0 {
				fmt.Fprintf(w, "    %s\n", strings.Join(c.Packages, ", "))
			}
		}
	}
	var stray []string
	for _, c := range m.Contexts {
		if c.Level < 0 {
			stray = append(stray, c.Name+" (layer "+c.Layer+")")
		}
	}
	if len(stray) > 0 {
		fmt.Fprintf(w, "\nOn no layer: %s\n", strings.Join(stray, ", "))
	}
	if b := m.Between(); len(b) > 0 {
		fmt.Fprintln(w, "\nImports between contexts (package imports, from → to):")
		for _, c := range b {
			up := ""
			if c.Up {
				up = "  ↑ up a layer"
			}
			fmt.Fprintf(w, "  %s → %s: %d%s\n", c.From, c.To, c.N, up)
		}
	}
	up := m.Upward()
	fmt.Fprintf(w, "\nUpward imports: %d\n", len(up))
	for _, e := range up {
		state := "NEW"
		if e.Known {
			state = "known leak"
		}
		fmt.Fprintf(w, "  %s → %s (%s → %s) · %s · %s:%d\n", e.From, e.To, e.FromName, e.ToName, state, e.File, e.Line)
	}
	un := m.Unmapped()
	fmt.Fprintf(w, "\nUnmapped packages: %d\n", len(un))
	for _, d := range un {
		fmt.Fprintf(w, "  %s\n", d)
	}
	for _, l := range m.StaleLeaks() {
		fmt.Fprintf(w, "Stale leak: %s -> %s no longer happens\n", l.From, l.To)
	}
}

type affectedOut struct {
	Slug string `json:"slug,omitempty"`
	Main string `json:"main,omitempty"`
	// Root is the checkout the map is from when it is not the project's
	// (--root, or the worktree affected runs in).
	Root string `json:"root,omitempty"`
	Base string `json:"base,omitempty"`
	Head string `json:"head,omitempty"`
	codemap.Footprint
	Names map[string]string `json:"names"`
	// Planned are the paths the issue's body names (plannedFiles); Catalog
	// the entries the changed and planned files turn red in catalog-check.
	// Both only in the dark-factory repo, where the catalog is.
	Planned []string                       `json:"planned,omitempty"`
	Catalog []workflowupgrade.PlannedEntry `json:"catalog,omitempty"`
	// CatalogTemplates are the bundled templates among them (their stamps
	// need a bump), NotInCheckout the --files that are no file there.
	CatalogTemplates []string `json:"catalog_templates,omitempty"`
	NotInCheckout    []string `json:"not_in_checkout,omitempty"`
	// Guards are the guard tests the files meet past the catalog
	// (fileGuards), dark-factory repo only.
	Guards []fileGuard `json:"guards,omitempty"`
}

const affectedExamples = "\n\nExamples:\n  issue-cli affected <slug>\n  issue-cli affected --files internal/tracker/issue.go docs/workflow.md\n  issue-cli affected <slug> --files internal/tracker/issue.go"

// splitSlugs parts words into issues' slugs and files: after --files a word
// is a file, so only a whole slug is taken for an issue.
func splitSlugs(ctx *Context, words []string) (slugs, files []string, err error) {
	issues, err := tracker.LoadIssues(ctx.Project.IssueDir)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot load issues: %w", err)
	}
	for _, w := range words {
		if slices.ContainsFunc(issues, func(i *tracker.Issue) bool { return strings.EqualFold(i.Slug, w) }) {
			slugs = append(slugs, w)
		} else {
			files = append(files, w)
		}
	}
	return slugs, files, nil
}

func runAffected(ctx *Context, args []string) error {
	slug := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		slug, args = args[0], args[1:]
	}
	fs := newFlagSet("affected", ctx)
	var filesFlag multiFlag
	fs.Var(&filesFlag, "files", "changed files, comma or space separated (words after it are more files; repeatable), or - for stdin (one per line)")
	root := fs.String("root", "", "read this checkout's map instead of the project's (a worktree: --root .)")
	if err := parseFlagsArgs(ctx, fs, args, func(fs *flag.FlagSet) error {
		for _, v := range filesFlag {
			if v != "" {
				return nil // the words are files
			}
		}
		if slug != "" && fs.NArg() > 0 || fs.NArg() > 1 {
			return unexpectedArgError(fs, fs.Arg(fs.NArg()-1))
		}
		return nil
	}); err != nil {
		return err
	}
	var given []string // the files, as --files values and the words after them
	for _, v := range filesFlag {
		if v != "" {
			given = append(given, v)
		}
	}
	if rest := fs.Args(); len(rest) > 0 {
		if len(given) > 0 {
			// --files a b: the shell made a word of each file.
			slugs, files, err := splitSlugs(ctx, rest)
			if err != nil {
				return err
			}
			if slug != "" {
				slugs = append([]string{slug}, slugs...)
			}
			if len(slugs) > 1 {
				return errors.New("affected takes one <slug>: " + strings.Join(slugs, ", ") + " are issues" + affectedExamples)
			}
			if len(slugs) == 1 {
				slug = slugs[0]
			}
			given = append(given, files...)
		} else {
			slug = rest[0]
		}
	}
	if slug == "" && len(given) == 0 {
		// A dispatched worker leaves its own slug out, as with show or check.
		if own := ownSlugEnv(); own != "" {
			noteOwnSlug(ctx, own)
			slug = own
		}
	}
	if slug == "" && len(given) == 0 {
		return errors.New("affected needs <slug> or --files <list>: none given" + affectedExamples)
	}
	out := affectedOut{Slug: slug, Root: codemapRoot(ctx, *root)}
	catRoot := ctx.Project.Root()
	if out.Root != "" {
		catRoot = out.Root
	}
	var files []string
	if slug != "" {
		issue, _, err := findIssueOrErr(ctx, slug)
		if err != nil {
			return err
		}
		out.Slug = issue.Slug
		out.Planned = plannedFiles(catRoot, issue.BodyRaw)
		d, err := tracker.BranchChanges(ctx.Project.TelemetryRoot(), issue)
		if err != nil {
			return err
		}
		if d.Warn != "" && len(d.Files) == 0 && len(out.Planned) == 0 && len(given) == 0 {
			return errors.New(strings.Replace(d.Warn, "decisions_respected: ", "affected: ", 1) + "; pass --files instead")
		}
		files, out.Base, out.Head = d.Files, d.Base, d.Head
		if len(files) == 0 {
			// In design nothing is changed yet: the planned files are the footprint.
			files = out.Planned
		}
	}
	if len(given) > 0 {
		roots := affectedRoots(catRoot)
		var listed []string
		for _, v := range given {
			listed = append(listed, splitFiles(v, ctx.Stdin)...)
		}
		listed = repoPaths(listed, roots)
		out.NotInCheckout = notInCheckout(listed, roots)
		files = unionFiles(files, listed)
	}
	m, sha, err := codemapFor(ctx, out.Root)
	if err != nil {
		return err
	}
	out.Main = sha
	out.Footprint = m.Affected(files)
	impact, hasCatalog := affectedCatalog(catRoot, unionFiles(files, out.Planned))
	impact.planned, impact.unknown, impact.slug = out.Planned, out.NotInCheckout, out.Slug
	out.Catalog, out.CatalogTemplates = impact.entries, impact.templates
	if hasCatalog {
		out.Guards = affectedGuards(impact.files)
	}
	out.Names = map[string]string{}
	for _, c := range m.Contexts {
		out.Names[c.Key] = c.Name
	}
	if ctx.JSONOutput {
		return writeJSON(ctx.Stdout, out)
	}
	printAffected(ctx.Stdout, m, out)
	if hasCatalog {
		printAffectedCatalog(ctx.Stdout, impact)
		printAffectedGuards(ctx.Stdout, out.Guards)
	}
	return nil
}

// unionFiles is a, then the paths of b that a lacks.
func unionFiles(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range append(append([]string(nil), a...), b...) {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

func splitFiles(s string, stdin io.Reader) []string {
	if s == "-" {
		if stdin == nil {
			stdin = os.Stdin
		}
		var out []string
		sc := bufio.NewScanner(stdin)
		for sc.Scan() {
			if f := strings.TrimSpace(sc.Text()); f != "" {
				out = append(out, f)
			}
		}
		return out
	}
	return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' || r == '\t' })
}

func ctxNames(m *codemap.Map, keys []string) string {
	if len(keys) == 0 {
		return "none"
	}
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = m.ContextName(k)
	}
	return strings.Join(names, ", ")
}

func printAffected(w io.Writer, m *codemap.Map, out affectedOut) {
	fp := out.Footprint
	head := "== Footprint"
	if out.Slug != "" {
		head += " of " + out.Slug
		if out.Base != "" {
			head += fmt.Sprintf(" (%s...%s)", gitdir.ShortSHA(out.Base), gitdir.ShortSHA(out.Head))
		}
	}
	fmt.Fprintf(w, "%s: %d files ==\n", head, len(fp.Files))
	fmt.Fprintf(w, "Changed: %d packages, %d more reached\n", len(fp.Changed), len(fp.Reached))
	fmt.Fprintf(w, "Works in: %s\n", ctxNames(m, fp.WorksIn))
	fmt.Fprintf(w, "Reaches: %s\n", ctxNames(m, fp.Reaches))
	bins := fp.Binaries
	if len(bins) == 0 {
		bins = []string{"none"}
	}
	fmt.Fprintf(w, "Rebuild: %s\n", strings.Join(bins, ", "))
	if len(fp.Watch) > 0 {
		fmt.Fprintf(w, "Watch: %s import up a layer (issue-cli codemap lists the edges)\n", strings.Join(fp.Watch, ", "))
	}
	if len(fp.Changed) > 0 {
		fmt.Fprintf(w, "\nChanged packages: %s\n", strings.Join(fp.Changed, ", "))
	}
	if len(fp.Reached) > 0 {
		fmt.Fprintln(w, "Reached, by context:")
		by := map[string][]string{}
		for _, d := range fp.Reached {
			by[m.Packages[d].Context] = append(by[m.Packages[d].Context], d)
		}
		for _, c := range m.Contexts {
			if ds := by[c.Key]; len(ds) > 0 {
				fmt.Fprintf(w, "  %s: %s\n", c.Name, strings.Join(ds, ", "))
				delete(by, c.Key)
			}
		}
		if ds := by[""]; len(ds) > 0 {
			fmt.Fprintf(w, "  unmapped: %s\n", strings.Join(ds, ", "))
		}
	}
	printFileContexts(w, m, "Surface files and the contexts they import:", fp.Surface)
	printFileContexts(w, m, "Mapped by paths:", fp.ByPaths)
	printFileContexts(w, m, "New packages (not on the map's tree):", fp.New)
	if len(fp.Tests) > 0 {
		fmt.Fprintf(w, "Tests (reach nothing): %d\n", len(fp.Tests))
	}
	if len(fp.Other) > 0 {
		other := append([]string(nil), fp.Other...)
		sort.Strings(other)
		fmt.Fprintf(w, "Not mapped: %s\n", strings.Join(other, ", "))
	}
	switch {
	case fp.NoGo:
		fmt.Fprintln(w, "No go.mod: no import graph, files mapped by paths: only.")
	case out.Main != "":
		fmt.Fprintf(w, "Map from main at %s: imports the branch adds count once it merges (run it in the branch's worktree to count them).\n", gitdir.ShortSHA(out.Main))
	case out.Root != "":
		fmt.Fprintf(w, "Map from the worktree %s: imports it adds count.\n", out.Root)
	}
}

func printFileContexts(w io.Writer, m *codemap.Map, title string, rows []codemap.FileContext) {
	if len(rows) == 0 {
		return
	}
	fmt.Fprintln(w, title)
	for _, r := range rows {
		fmt.Fprintf(w, "  %s → %s\n", r.File, ctxNames(m, r.Contexts))
	}
}

// printTransitionFootprint is one line after a transition into a verify or
// owner-test status when the project has a code map: what the branch works
// in and reaches, and the command that shows the rest. Nothing otherwise.
func printTransitionFootprint(w io.Writer, ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue) {
	if wf == nil || !codemap.Configured(wf.Workbench) {
		return
	}
	if !wf.HasRole(issue.Status, tracker.StatusRoleVerify) && !wf.HasRole(issue.Status, tracker.StatusRoleOwnerTest) {
		return
	}
	f, err := codemap.ForIssue(ctx.Project, wf, issue)
	if err != nil || f == nil || len(f.Files) == 0 {
		return
	}
	fmt.Fprintf(w, "Footprint: works in %s; reaches %d more packages in %s%s — %s\n", ctxNames(f.Map, f.WorksIn), len(f.Reached), ctxNames(f.Map, f.Reaches), watchNote(f.Watch),
		tracker.InjectProject(ctx.Project, "issue-cli affected "+issue.Slug))
}

func watchNote(watch []string) string {
	if len(watch) == 0 {
		return ""
	}
	return "; watch " + strings.Join(watch, ", ") + " (imports up a layer)"
}
