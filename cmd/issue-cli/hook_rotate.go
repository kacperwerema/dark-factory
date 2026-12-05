package main

import (
	"strings"

	"github.com/kacperwerema/dark-factory/internal/spend"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// hookRotator is the context half of the worker's hook (spend.WorkerHook):
// in a worker's session (ISSUE_VIEWER_ISSUE_SLUG and ISSUE_VIEWER_PROJECT
// set, no lead scope) whose issue's workflow turns workers: rotate_context
// on for it, a last turn over the bound posts the context mark at the
// issue's status and returns the lines that tell the worker to write its
// handoff and stop. It starts and closes nothing: the lead's dispatch
// --fresh starts the new session (agentrun.FreshStartOf). Every failure is
// "": the hook never stands in the worker's way. load reads a project by
// slug (hookProject in the hook).
func hookRotator(getenv func(string) string, load func(slug string) (*tracker.Project, error)) spend.Rotator {
	return func(tokens int64) string {
		slug := strings.TrimSpace(getenv("ISSUE_VIEWER_ISSUE_SLUG"))
		projSlug := strings.TrimSpace(getenv("ISSUE_VIEWER_PROJECT"))
		if slug == "" || projSlug == "" || strings.TrimSpace(getenv("ISSUE_VIEWER_LEAD_SCOPE")) != "" {
			return ""
		}
		proj, err := load(projSlug)
		if err != nil || proj == nil {
			return ""
		}
		issues, err := tracker.LoadIssues(proj.IssueDir)
		if err != nil {
			return ""
		}
		issue := tracker.FindIssue(issues, slug)
		if issue == nil || proj.IssueClosed(issue) {
			return ""
		}
		bound := proj.LoadWorkflowForIssue(issue).WorkerRotateContext(issue)
		if bound <= 0 || tokens <= bound {
			return ""
		}
		// A stage: mark already waiting (a fresh status, or this rotation
		// from a session whose state file is gone) needs no second one.
		if _, _, pending := tracker.PendingStageMark(issue.Comments()); !pending {
			if tracker.AddCommentBy(issue.FilePath, 0, tracker.ContextMarkComment(issue.Status, tokens, bound), "cli", tracker.AgentSessionName(slug)) != nil {
				return ""
			}
		}
		lines := tracker.ContextRotateLines(slug, issue.Status, tokens, bound)
		for i := range lines {
			lines[i] = tracker.InjectProject(proj, lines[i])
		}
		return strings.Join(lines, "\n")
	}
}

// hookProject loads a project by slug from the config any call finds.
func hookProject(slug string) (*tracker.Project, error) {
	proj, _, err := loadProjectOrErr(findConfig("").Path, slug)
	return proj, err
}
