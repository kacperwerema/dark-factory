package main

import (
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// gatePasserHow is the how of the approval: comment a move out of
// human-testing writes when the approval it used left no words: an approval
// stamped with none (the viewer's button or Needs you with an empty box).
//
//	no words saved · from <status>
func gatePasserHow(from string) string {
	return "no words saved · from " + from
}

// recordGatePasser leaves an approval: comment naming who passed the
// from → to gate when the issue left the owner-test status (human-testing)
// through an approval and no approval: comment names to yet: the passer and
// the words then stay on the trail, so time waiting at the gate can be
// counted by who it waited on. The approval's words, if any were saved, are
// in that existing comment; one written here says none were. A YOLO pass or
// approve already wrote one, so nothing is duplicated.
func recordGatePasser(ctx *Context, wf *tracker.WorkflowConfig, issue *tracker.Issue, from, to string) error {
	if wf == nil || !wf.HasRole(from, tracker.StatusRoleOwnerTest) {
		return nil
	}
	required := wf.RequiredHumanApproval(from, to)
	if required == "" {
		return nil
	}
	comments, err := tracker.LoadComments(issue.FilePath)
	if err != nil {
		return err
	}
	if hasApprovalFor(comments, required) {
		return nil
	}
	author := commentAuthor(ctx.Project, issue)
	comment := tracker.ApprovalComment("", gatePasserHow(from), ctx.now().Format("2006-01-02"), required)
	if author != "" {
		comment += " — recorded by " + author
	}
	if err := tracker.AddCommentBy(issue.FilePath, 0, comment, "cli", author); err != nil {
		return fmt.Errorf("writing the approval comment: %w", err)
	}
	return nil
}

// hasApprovalFor reports whether an approval: comment names status. The
// older form that names none is not counted: it was written for an earlier
// gate as often as for this one.
func hasApprovalFor(comments []tracker.Comment, status string) bool {
	for _, c := range comments {
		a, ok := tracker.ParseApprovalComment(c.Text)
		if !ok {
			continue
		}
		for _, s := range a.Statuses {
			if strings.EqualFold(s, status) {
				return true
			}
		}
	}
	return false
}
