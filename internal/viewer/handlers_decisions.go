package viewer

import (
	"html"
	"html/template"
	"regexp"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The Decisions tab is generated from every issue's `## Decisions` D-n lines
// (written by `issue-cli decide`). It is read-only: nothing here
// writes, and the index is rebuilt from the issue files on each request.

var boldRe = regexp.MustCompile(`\*\*(.+?)\*\*`)

func boldOnly(s string) template.HTML {
	return template.HTML(boldRe.ReplaceAllString(html.EscapeString(s), "<strong>$1</strong>"))
}

func decisionDateLabel(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	if t.Year() == now.Year() {
		return t.Format("2 Jan")
	}
	return t.Format("2 Jan 2006")
}

func matchesDecisionStateFilter(e *tracker.DecisionEntry, state string, now time.Time) bool {
	switch state {
	case "":
		return true
	case tracker.DecisionReplaced:
		return e.ReplacedBy != nil
	case tracker.DecisionProvisional:
		return e.ProvisionalOn(now)
	default:
		return e.State == state
	}
}
