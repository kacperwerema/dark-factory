package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
	"gopkg.in/yaml.v3"
)

// errAmbiguousProject is returned by loadProjectOrErr when the configured
// projects.yaml has more than one project and the caller did not pass
// --project. The dispatcher in main.go checks for this with errors.Is so it
// can keep `help` and `process` working in multi-project setups while every
// other command fails loud with a list of the configured slugs.
var errAmbiguousProject = errors.New("ambiguous project — pass --project")

// errProjectNotFound is what resolveFromConfig returns for a --project the
// config doesn't list; runTraced adds where that config came from.
var errProjectNotFound = errors.New("not found in config")

// loadProjectOrErr resolves the active project and returns the full
// configured project list alongside it.
//
// Resolution order:
//  1. Explicit --project always wins. We consult projects.yaml even when the
//     cwd has its own ./issues/ — a bot inside one project workdir must still
//     be able to query a sibling project by passing --project <slug>.
//  2. No --project + a local ./issues/ → bootstrap mode synthesizes a single
//     project from cwd. Single-project semantics; --project is unused.
//  3. No --project + no local ./issues/ → consult projects.yaml. >1 project
//     in that file returns errAmbiguousProject so the bot fails loud instead
//     of silently using projects[0].
func loadProjectOrErr(configPath, projectSlug string) (*tracker.Project, []tracker.Project, error) {
	if projectSlug != "" {
		return resolveFromConfig(configPath, projectSlug)
	}
	if info, err := os.Stat("./issues"); err == nil && info.IsDir() {
		return resolveBootstrap(configPath)
	}
	return resolveFromConfig(configPath, "")
}

// resolveBootstrap synthesizes a single-project config from cwd when ./issues
// exists. Version and workflow come from, in order: ./project.yaml,
// ./workflow.yaml (workflow only), then the one configured project whose
// workdir or issues path is this directory, which also gives its
// departments, company: and Product entry. Several matches fail loud with
// errAmbiguousProject when the workflow still depends on them; projects that
// do not match cwd never contribute anything.
func resolveBootstrap(configPath string) (*tracker.Project, []tracker.Project, error) {
	docsDir := "./docs"
	if info, err := os.Stat(docsDir); err != nil || !info.IsDir() {
		docsDir = ""
	}
	cwd, _ := os.Getwd()
	name := filepath.Base(cwd)
	proj := &tracker.Project{
		Name:     name,
		Slug:     tracker.Slugify(name),
		IssueDir: "./issues",
		DocsDir:  docsDir,
	}
	if data, err := os.ReadFile("project.yaml"); err == nil {
		var local tracker.Project
		if yaml.Unmarshal(data, &local) == nil {
			proj.Version = local.Version
			proj.WorkflowFile = local.WorkflowFile
		}
	}
	if proj.WorkflowFile == "" && isRegularFile("workflow.yaml") {
		proj.WorkflowFile = "workflow.yaml"
	}
	projects, err := tracker.LoadProjects(configPath)
	if err != nil {
		return proj, []tracker.Project{*proj}, nil
	}
	matches := projectsAtDir(projects, cwd)
	switch {
	case len(matches) == 1:
		// The departments, HQ and Product config (projects.yaml only).
		proj.Departments, proj.Company, proj.Product = matches[0].Departments, matches[0].Company, matches[0].Product
		if proj.Version == "" {
			proj.Version = matches[0].Version
		}
		if proj.WorkflowFile == "" {
			proj.WorkflowFile = matches[0].WorkflowFile
		}
	case len(matches) > 1 && proj.WorkflowFile == "":
		return nil, matches, fmt.Errorf("%w: several configured projects match %s\n%s", errAmbiguousProject, cwd, formatProjectList(matches, ""))
	}
	return proj, []tracker.Project{*proj}, nil
}

// projectsAtDir returns the configured projects whose workdir is dir or whose
// issues directory is dir/issues.
func projectsAtDir(projects []tracker.Project, dir string) []tracker.Project {
	dir = canonicalPath(dir)
	issues := filepath.Join(dir, "issues")
	var out []tracker.Project
	for _, p := range projects {
		if (p.WorkDir != "" && canonicalPath(p.WorkDir) == dir) || (p.IssueDir != "" && canonicalPath(p.IssueDir) == issues) {
			out = append(out, p)
		}
	}
	return out
}

// canonicalPath makes a path absolute and resolves symlinks where it can, so
// a configured path and os.Getwd compare equal however they were spelled.
func canonicalPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	return filepath.Clean(p)
}

// resolveFromConfig reads projects.yaml and resolves projectSlug against it.
// An empty slug triggers the fail-loud / silent-fallback decision based on
// project count.
func resolveFromConfig(configPath, projectSlug string) (*tracker.Project, []tracker.Project, error) {
	if configPath == "" {
		return nil, nil, errNoConfig
	}
	projects, err := tracker.LoadProjects(configPath)
	if err != nil {
		return nil, nil, fmt.Errorf("cannot load config %s: %w\n\nEither run from a project root with an issues/ directory, or use --config <path>", configPath, err)
	}
	if projectSlug != "" {
		for i := range projects {
			if projects[i].Slug == projectSlug {
				return &projects[i], projects, nil
			}
		}
		return nil, projects, fmt.Errorf("project %q %w %s\n%s", projectSlug, errProjectNotFound, configPath, formatProjectList(projects, ""))
	}
	if len(projects) == 0 {
		return nil, projects, fmt.Errorf("no projects configured in %s", configPath)
	}
	if len(projects) > 1 {
		// A worktree (or subfolder) of one configured project's checkout
		// picks that project: its git common dir is the project's.
		if matches := projectsInCheckout(projects, ""); len(matches) == 1 {
			for i := range projects {
				if projects[i].Slug == matches[0].Slug {
					return &projects[i], projects, nil
				}
			}
		}
		// Fail loud: silent fallback to projects[0] is the bug this code
		// solves. projects.yaml has no default project, so none is marked.
		return nil, projects, fmt.Errorf("%w\n%s", errAmbiguousProject, formatProjectList(projects, ""))
	}
	return &projects[0], projects, nil
}

// projectsInCheckout returns the configured projects whose root folder is in
// the same git repository as dir ("" for the cwd): the same git common dir,
// so a linked worktree of a project's checkout matches that project. Nothing
// matches outside git.
func projectsInCheckout(projects []tracker.Project, dir string) []tracker.Project {
	_, common, ok := gitCheckout(dir)
	if !ok {
		return nil
	}
	var out []tracker.Project
	for i := range projects {
		if projects[i].WorkDir == "" && projects[i].IssueDir == "" {
			continue
		}
		root := projects[i].Root()
		if info, err := os.Stat(root); root == "" || err != nil || !info.IsDir() {
			continue
		}
		if _, c, ok := gitCheckout(root); ok && c == common {
			out = append(out, projects[i])
		}
	}
	return out
}

// formatProjectList renders a fixed-format enumeration of configured project
// slugs for the agent-facing error messages. defaultSlug, when non-empty, is
// marked "(default)" so the bot knows which project the silent fallback would
// have chosen historically. The leading "Available projects:" line and
// trailing hint are part of the contract — tests and bots match on them.
func formatProjectList(projects []tracker.Project, defaultSlug string) string {
	if len(projects) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("Available projects:\n")
	for _, p := range projects {
		if p.Slug == defaultSlug {
			fmt.Fprintf(&b, "  %s (default)\n", p.Slug)
		} else {
			fmt.Fprintf(&b, "  %s\n", p.Slug)
		}
	}
	b.WriteString("\nRetry with: issue-cli --project <slug> ...")
	return b.String()
}

// agentNameForSlug returns the assignee name used by `start` and `claim` when
// the user does not pass --assignee: the worker's session name
// (agent-<slug>), which is also its SendMessage address. The AGENT_NAME env
// var, if set by a dispatched session, takes precedence.
func agentNameForSlug(slug string) string {
	if name := os.Getenv("AGENT_NAME"); name != "" {
		return name
	}
	return tracker.AgentSessionName(slug)
}

// ownIssueOnly refuses a worker acting on any issue but its own: a worker runs
// its one issue's workflow and stops. Leads, humans and workers whose issue
// is unknown pass. verb names the command for the message.
func ownIssueOnly(ctx *Context, issues []*tracker.Issue, issue *tracker.Issue, verb string) error {
	me := whoAmI(ctx.Project, issues)
	if me.Role == tracker.RoleWorker && me.Slug != "" && !strings.EqualFold(issue.Slug, me.Slug) {
		me = guardWho(ctx, issues, verb)
	}
	if me.Role != tracker.RoleWorker || me.Slug == "" {
		return nil
	}
	own := me.Slug
	if found := tracker.FindIssue(issues, own); found != nil {
		own = found.Slug
	}
	if issue.Slug == own {
		return nil
	}
	return fmt.Errorf("you work on %s only; ask the CEO. %s %s changed nothing.\n\nA worker runs its own issue's workflow and stops: it doesn't start, claim or move another issue. Ask on your issue trail:\n  %s",
		own, verb, issue.Slug, tracker.InjectProject(ctx.Project, fmt.Sprintf("issue-cli comment %s \"question: ...\"", own)))
}

// isOwnWorker reports whether the caller is issue's own worker, by the same
// identity ownIssueOnly checks: a worker whose issue is known and is issue.
func isOwnWorker(ctx *Context, issues []*tracker.Issue, issue *tracker.Issue) bool {
	me := whoAmI(ctx.Project, issues)
	if me.Role != tracker.RoleWorker || me.Slug == "" {
		return false
	}
	own := me.Slug
	if found := tracker.FindIssue(issues, own); found != nil {
		own = found.Slug
	}
	return issue.Slug == own
}

// projectRoot returns the directory used as the project root for sidecar
// artifacts (retros/, bugs/). Falls back to cwd when neither WorkDir nor
// IssueDir is configured.
func projectRoot(proj *tracker.Project) string {
	if proj != nil && proj.WorkDir != "" {
		return proj.WorkDir
	}
	if proj != nil && proj.IssueDir != "" {
		if abs, err := filepath.Abs(proj.IssueDir); err == nil {
			return filepath.Dir(abs)
		}
		return filepath.Dir(proj.IssueDir)
	}
	cwd, _ := os.Getwd()
	return cwd
}

// sanitizePathPart strips characters unsuitable for a filename component.
func sanitizePathPart(s string) string {
	r := strings.NewReplacer("/", "-", "\\", "-", " ", "-", ":", "-", "\t", "-")
	return r.Replace(strings.TrimSpace(s))
}

// normalizeEscapedText converts escape sequences embedded in flag values
// (`\n`, `\r\n`, `\r`, `\t`) into real control characters. Used by every
// subcommand that accepts free-form body/text input.
func normalizeEscapedText(s string) string {
	if s == "" {
		return ""
	}
	replacer := strings.NewReplacer(
		`\r\n`, "\n",
		`\n`, "\n",
		`\r`, "\r",
		`\t`, "\t",
	)
	return replacer.Replace(s)
}

// resolveBodyInput returns the final body text for commands that accept a body
// from a flag (--body/--text), a file (--body-file <path>), or stdin
// (--body-file -).
//
// The motivation is shell quoting: when a body is passed inline as
// --body "<text>", backticks and parentheses inside the value are interpreted
// by the caller's shell before issue-cli runs, corrupting inline code spans and
// parentheticals. Reading the body from a file or stdin delivers it as raw
// bytes that never pass through a shell word.
//
// inlineText is the already-normalized value from --body/--text (the caller is
// responsible for running normalizeEscapedText); inlineSet reports whether any
// inline flag was explicitly provided so a conflict with --body-file can be
// rejected. When bodyFileSet is true the body is read verbatim — no escape
// normalization — from the file, or from ctx.Stdin when bodyFile is "-".
func resolveBodyInput(ctx *Context, inlineText string, inlineSet bool, bodyFile string, bodyFileSet bool) (string, error) {
	if !bodyFileSet {
		return inlineText, nil
	}
	if inlineSet {
		return "", fmt.Errorf("cannot use --body/--text together with --body-file")
	}
	if bodyFile == "-" {
		raw, err := io.ReadAll(ctx.Stdin)
		if err != nil {
			return "", fmt.Errorf("failed to read body from stdin: %w", err)
		}
		return string(raw), nil
	}
	raw, err := os.ReadFile(bodyFile)
	if err != nil {
		return "", fmt.Errorf("failed to read body file %s: %w", bodyFile, err)
	}
	return string(raw), nil
}

// parseFieldFlags collects repeated `--field key=value` flags into a map.
// Used by `transition` to supply declarative fields[] answers inline.
func parseFieldFlags(args []string) (map[string]string, error) {
	out := map[string]string{}
	for i := 0; i < len(args); i++ {
		if args[i] != "--field" {
			continue
		}
		if i+1 >= len(args) {
			return nil, fmt.Errorf("--field requires a key=value argument")
		}
		kv := args[i+1]
		idx := strings.IndexByte(kv, '=')
		if idx <= 0 {
			return nil, fmt.Errorf("--field expects key=value, got %q", kv)
		}
		key := strings.TrimSpace(kv[:idx])
		val := normalizeEscapedText(kv[idx+1:])
		if key == "" {
			return nil, fmt.Errorf("--field key cannot be empty (got %q)", kv)
		}
		out[key] = val
		i++
	}
	return out, nil
}

// writeJSON emits v as indented JSON to w. Replaces the package-level
// outputJSON helper that wrote to os.Stdout unconditionally.
func writeJSON(w io.Writer, v interface{}) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// printCheckboxes lists every checkbox grouped by its "## " section, each line
// prefixed with the box's id ("D3") so callers know what to pass to `check`.
// Boxes before any section heading show their index instead. Boxes inside
// fenced code blocks are skipped. owner, when not nil, says why a box is the
// owner's (boxOwners): such a box reads "HT1 [ ] (owner's) …". It reports
// whether an open box was marked.
func printCheckboxes(w io.Writer, body string, owner func(tracker.CheckboxItem) string) bool {
	const noSection = "\x00"
	lastSection := noSection
	marked := false
	for _, it := range tracker.ListCheckboxes(body) {
		if it.Section != lastSection {
			lastSection = it.Section
			header := it.Section
			if header == "" {
				header = "(no section)"
			}
			fmt.Fprintf(w, "## %s\n", header)
		}
		mark := " "
		if it.Checked {
			mark = "x"
		}
		prefix := ""
		if owner != nil && owner(it) != "" {
			prefix = ownerMark
			marked = marked || !it.Checked
		}
		if it.ID != "" {
			fmt.Fprintf(w, "  %s [%s] %s%s\n", it.ID, mark, prefix, it.Label())
		} else {
			fmt.Fprintf(w, "  %d. [%s] %s%s\n", it.Index, mark, prefix, it.Text)
		}
		printBoxMore(w, it.More)
	}
	return marked
}

// printBoxMore prints the lines written under a box (CheckboxItem.More).
func printBoxMore(w io.Writer, more string) {
	if more == "" {
		return
	}
	for _, line := range strings.Split(more, "\n") {
		fmt.Fprintf(w, "      %s\n", line)
	}
}

// ownerMark is what a box listing puts before an owner box's text.
const ownerMark = "(owner's) "

// ownerFooter is the line under a box listing that marked an open owner
// box: what the marker means and where the owner ticks it.
func ownerFooter(url string) string {
	return "(owner's) boxes wait for the owner: check refuses them; they tick them on the Owner checks page: " + url
}

// boxOwners is the owner-box test for issue's boxes, the one the tick
// guard uses (ownerReport's OwnerBoxWhy): why a box is the owner's, or "".
func boxOwners(ctx *Context, issue *tracker.Issue) func(tracker.CheckboxItem) string {
	return ownerReport(ctx, issue).OwnerBoxWhy
}

// printIssueCheckboxes is printCheckboxes for one of issue's bodies with
// its owner boxes marked, and the footer when an open one was. It returns
// the owner test it used, for printTickHint.
func printIssueCheckboxes(ctx *Context, w io.Writer, issue *tracker.Issue, body string) func(tracker.CheckboxItem) string {
	owner := boxOwners(ctx, issue)
	if printCheckboxes(w, body, owner) {
		fmt.Fprintln(w, ownerFooter(ownerChecksURL(ctx.Project, issue)))
	}
	return owner
}

// printTickHint tells the reader how to tick boxes by id when any box with an
// id is still open that isn't the owner's (owner, when not nil). Printed under checklist listings so agents discover the
// id form where they first see the boxes.
func printTickHint(w io.Writer, slug, body string, owner func(tracker.CheckboxItem) string) {
	for _, it := range tracker.ListCheckboxes(body) {
		if !it.Checked && it.ID != "" && (owner == nil || owner(it) == "") {
			fmt.Fprintf(w, "Tick done boxes by id, several at once: issue-cli check %s <id> [<id>...]\n", slug)
			fmt.Fprintf(w, "Box text wrong? issue-cli check-edit %s <id> --text \"...\" (untick: issue-cli uncheck %s <id>; drop, other ids stay: issue-cli check-remove %s <id>; add one: issue-cli check-add %s --section \"<name>\" --text \"...\")\n", slug, slug, slug, slug)
			return
		}
	}
}

// sortByPriority sorts issues in place using the provided rank map. Stable
// across equal priorities.
func sortByPriority(issues []*tracker.Issue, ranks map[string]int) {
	sort.SliceStable(issues, func(i, j int) bool { return ranks[issues[i].Priority] < ranks[issues[j].Priority] })
}

// statusLabel returns the status name, appending " (optional)" when the
// workflow marks it skippable.
func statusLabel(wf *tracker.WorkflowConfig, status string) string {
	if wf == nil || status == "" {
		return status
	}
	if s := wf.GetStatus(status); s != nil && s.Optional {
		return status + " (optional)"
	}
	return status
}

// capitalize returns s with its first byte uppercased. Empty string returns
// empty.
func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
