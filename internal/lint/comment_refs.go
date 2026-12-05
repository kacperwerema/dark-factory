package lint

import (
	"fmt"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// checkCommentRefs names each comment on an open issue citing a decision
// that has no D-n line (tracker.MissingCommentRefs): a number cited from
// recall, which issue-cli comment warns on at write time. Closed issues are
// history and keep their words.
func checkCommentRefs(env *Env) []Finding {
	closed := tracker.ClosedIssueFunc(env.Project)
	var x *tracker.DecisionIndex
	var out []Finding
	for _, issue := range env.Issues {
		if closed(issue) {
			continue
		}
		for _, c := range issue.Comments() {
			if x == nil {
				x = tracker.BuildDecisionIndex(env.Issues, closed)
			}
			for _, m := range tracker.MissingCommentRefs(c.Text, issue.Slug, x) {
				by := tracker.CommentAuthor(c)
				if by == "" {
					by = "no one recorded"
				}
				out = append(out, Finding{
					Where:   fmt.Sprintf("%s comment #%d", issue.Slug, c.ID),
					Message: fmt.Sprintf("the comment (by %s) %s", by, m.Describe()),
					Fix:     fmt.Sprintf(`its author corrects it if it is their latest (issue-cli comment edit %s %d --text "…"), else a new comment names the right ref`, issue.Slug, c.ID),
				})
			}
		}
	}
	return out
}
