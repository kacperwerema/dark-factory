package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

var listCommand = &Command{
	Name:      "list",
	ShortHelp: "List issues with filters",
	LongHelp: `List issues. Filters: --status (open|closed|<name>), --system, --assignee,
--version, --type (projects with types of work), --department (projects.yaml
departments:; product is the rest), --parent <epic> (the epic's children:
parent:, or the legacy umbrella:), --sort score.

When the project sets a version, list shows only that version by default.
--all drops that default and lists every issue in every status and version;
filters you pass still apply (list --all --status done). --parent drops it
too: an epic's children are listed whatever their version.`,
	Run: runList,
}

func init() {
	registerCommand(listCommand)
}

// listJSONIssue wraps tracker.Issue with scoring fields for `list --json`.
// Score and ScoreBreakdown are populated only when scoring is enabled in the
// workflow config; otherwise they marshal as null so consumers can treat
// missing scoring uniformly.
type listJSONIssue struct {
	*tracker.Issue
	Score          *float64                `json:"Score"`
	ScoreBreakdown *tracker.ScoreBreakdown `json:"ScoreBreakdown"`
}

// listFilter is what list keeps: each set field must match.
type listFilter struct {
	status, system, assignee, parent, typ string
	deptSet                               bool
	dept                                  string
	version                               string
	defaultVersion                        bool // version is the project's, not a flag
	wf                                    *tracker.WorkflowConfig
	proj                                  *tracker.Project
	closed                                func(*tracker.Issue) bool
}

func runList(ctx *Context, args []string) error {
	fs := newFlagSet("list", ctx)
	statusFlag := fs.String("status", "", "filter by status (open|closed|<name>)")
	systemFlag := fs.String("system", "", "filter by system")
	categoryFlag := fs.String("category", "", "alias for --system")
	assigneeFlag := fs.String("assignee", "", "filter by assignee")
	versionFlag := fs.String("version", "", "filter by version (defaults to project version)")
	sortFlag := fs.String("sort", "", "sort key (score)")
	typeFlag := fs.String("type", "", "filter by type of work (untyped issues count as default_type)")
	deptFlag := fs.String("department", "", "filter by department (projects.yaml departments:; product for the rest)")
	parentFlag := fs.String("parent", "", "<epic>: only that epic's children (parent:, or the legacy umbrella:)")
	allFlag := fs.Bool("all", false, "every status and version: drop the default project-version filter")
	if err := parseFlags(ctx, fs, args); err != nil {
		return err
	}

	proj := ctx.Project
	issues, err := tracker.LoadIssues(proj.IssueDir)
	if err != nil {
		return fmt.Errorf("cannot load issues: %w", err)
	}

	f := listFilter{status: *statusFlag, system: *systemFlag, assignee: *assigneeFlag, version: *versionFlag, deptSet: *deptFlag != "", proj: proj}
	if f.system == "" {
		f.system = *categoryFlag
	}
	f.parent = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(*parentFlag), ".md"))
	if f.parent != "" && tracker.FindIssue(issues, f.parent) == nil && len(tracker.EpicChildren(issues, f.parent)) == 0 {
		// Neither an issue nor anyone's parent: a typo, not an empty epic.
		if _, _, err := findIssueOrErr(ctx, f.parent); err != nil {
			return err
		}
	}
	if f.version == "" && proj.Version != "" && !*allFlag && f.parent == "" {
		f.version = proj.Version
		f.defaultVersion = true
	}
	if f.dept, err = departmentFlag(proj, *deptFlag); err != nil {
		return err
	}
	if f.wf, err = proj.WorkflowFor(f.dept); err != nil {
		return err
	}
	f.typ = strings.TrimSpace(*typeFlag)
	if f.typ != "" {
		if err := checkTypeFlag(f.wf, f.typ); err != nil {
			return err
		}
	}
	f.closed = tracker.ClosedIssueFunc(proj)

	filtered, hiddenByVersion := f.apply(issues)
	wf := f.wf
	scoringOn := wf != nil && wf.Scoring.Enabled
	if scoringOn {
		sortListByScore(ctx, wf, filtered, *sortFlag)
	}
	if ctx.JSONOutput {
		return writeListJSON(ctx, wf, filtered, scoringOn)
	}
	printList(ctx, wf, filtered)
	if hiddenByVersion > 0 {
		fmt.Fprintf(ctx.Stdout, "\n%d issues (version %s; %d more in other versions: issue-cli list --all)\n", len(filtered), f.version, hiddenByVersion)
		return nil
	}
	fmt.Fprintf(ctx.Stdout, "\n%d issues\n", len(filtered))
	return nil
}

// apply keeps the issues the filter matches, and counts the ones only the
// project's default version hid.
func (f listFilter) apply(issues []*tracker.Issue) ([]*tracker.Issue, int) {
	var filtered []*tracker.Issue
	hiddenByVersion := 0
	for _, issue := range issues {
		if !f.matches(issue) {
			continue
		}
		// Last, so the footer counts only issues the version alone hid.
		if f.version != "" && issue.Version != f.version {
			if f.defaultVersion {
				hiddenByVersion++
			}
			continue
		}
		filtered = append(filtered, issue)
	}
	return filtered, hiddenByVersion
}

// matches is every filter but the version.
func (f listFilter) matches(issue *tracker.Issue) bool {
	if f.status != "" {
		switch strings.ToLower(f.status) {
		case "open":
			if f.closed(issue) {
				return false
			}
		case "closed":
			if !f.closed(issue) {
				return false
			}
		default:
			if !strings.EqualFold(issue.Status, f.status) {
				return false
			}
		}
	}
	if f.system != "" && !strings.EqualFold(issue.System, f.system) {
		return false
	}
	if f.deptSet && f.proj.DepartmentOf(issue) != f.dept {
		return false
	}
	if f.parent != "" && !strings.EqualFold(tracker.ParentSlug(issue), f.parent) {
		return false
	}
	if f.assignee != "" && issue.Assignee != f.assignee {
		return false
	}
	if f.typ != "" {
		if t, _ := f.wf.ResolveType(issue.Type); t != f.typ {
			return false
		}
	}
	return true
}

// sortListByScore sorts by score, highest first, when --sort score asks
// or the workflow's scoring sorts by score by default.
func sortListByScore(ctx *Context, wf *tracker.WorkflowConfig, filtered []*tracker.Issue, sortBy string) {
	applySort := strings.ToLower(strings.TrimSpace(sortBy))
	if applySort == "" && strings.EqualFold(wf.Scoring.DefaultSort, "score_desc") {
		applySort = "score"
	}
	if applySort != "score" && applySort != "score_desc" {
		return
	}
	now := ctx.Now()
	scores := make(map[*tracker.Issue]float64, len(filtered))
	for _, iss := range filtered {
		if bd := tracker.ComputeScore(iss, &wf.Scoring, now); bd != nil {
			scores[iss] = bd.Total
		}
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		return scores[filtered[i]] > scores[filtered[j]]
	})
}

// writeListJSON is list --json: each issue with its score when scoring is on.
func writeListJSON(ctx *Context, wf *tracker.WorkflowConfig, filtered []*tracker.Issue, scoringOn bool) error {
	entries := make([]listJSONIssue, 0, len(filtered))
	now := ctx.Now()
	for _, issue := range filtered {
		entry := listJSONIssue{Issue: issue}
		if scoringOn {
			if bd := tracker.ComputeScore(issue, &wf.Scoring, now); bd != nil {
				total := bd.Total
				entry.Score = &total
				entry.ScoreBreakdown = bd
			}
		}
		entries = append(entries, entry)
	}
	return writeJSON(ctx.Stdout, entries)
}

// printList prints one line per issue, with its type when the workflow
// has types of work.
func printList(ctx *Context, wf *tracker.WorkflowConfig, filtered []*tracker.Issue) {
	for _, issue := range filtered {
		a := ""
		if issue.Assignee != "" {
			a = " claimed by " + issue.Assignee
		}
		if wf.HasTypes() {
			t, _ := wf.ResolveType(issue.Type)
			fmt.Fprintf(ctx.Stdout, "  [%-13s] %-45s %-10s %-8s%s\n", issue.Status, issue.Slug, issue.System, t, a)
			continue
		}
		fmt.Fprintf(ctx.Stdout, "  [%-13s] %-45s %-10s%s\n", issue.Status, issue.Slug, issue.System, a)
	}
}
