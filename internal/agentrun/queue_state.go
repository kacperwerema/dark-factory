package agentrun

import (
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/queue"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Where an active queue item stands (QueueItem.Stands).
const (
	// StandsOpen: not started, an idea or an issue that isn't closed. Only
	// such an item can be next, and only these count to the refill line.
	StandsOpen = "open"
	// StandsStarted: started, its issue not closed.
	StandsStarted = "started"
	// StandsParked: its issue is closed but not shipped, started or not.
	StandsParked = "parked"
	// StandsShipped: its issue is at its last status (QueueReconcile marks
	// the item done).
	StandsShipped = "shipped"
	// StandsNoIssue: no issue has its slug.
	StandsNoIssue = "no issue"
)

// QueueStands is the one answer to "is this queue item open": it says
// where an active item stands, "" for a done or dropped one.
func QueueStands(proj *tracker.Project, issues []*tracker.Issue) func(it queue.Item) string {
	bySlug := make(map[string]*tracker.Issue, len(issues))
	for _, issue := range issues {
		bySlug[strings.ToLower(issue.Slug)] = issue
	}
	closed := tracker.ClosedIssueFunc(proj)
	return func(it queue.Item) string {
		if !it.Active() {
			return ""
		}
		if it.Slug != "" {
			issue, ok := bySlug[strings.ToLower(it.Slug)]
			if !ok {
				return StandsNoIssue
			}
			if closed(issue) {
				if proj.LoadWorkflowForIssue(issue).IsLastStatus(issue.Status) {
					return StandsShipped
				}
				return StandsParked
			}
		}
		if it.State == queue.Started {
			return StandsStarted
		}
		return StandsOpen
	}
}

// QueueCounts is a queue's active items by where they stand. Open, Started,
// Parked and NoIssue add up to the active items.
type QueueCounts struct {
	Open int `json:"open"`
	// Blocked is how many of Open wait on a queue blocker or depends_on.
	Blocked int `json:"blocked"`
	Started int `json:"started"`
	// Live is how many of Started have a live worker.
	Live    int `json:"live"`
	Parked  int `json:"parked"`
	NoIssue int `json:"no_issue,omitempty"`
}

func countQueue(items []QueueItem) QueueCounts {
	var c QueueCounts
	for _, it := range items {
		switch it.Stands {
		case StandsOpen:
			c.Open++
			if it.Blocked {
				c.Blocked++
			}
		case StandsStarted:
			c.Started++
			if it.Live {
				c.Live++
			}
		case StandsParked, StandsShipped:
			c.Parked++
		case StandsNoIssue:
			c.NoIssue++
		}
	}
	return c
}

// String is "2 open (1 blocked) · 3 started (1 live, 2 no live worker) ·
// 5 parked", as the Queue: line, the Queue card and queue list say it.
func (c QueueCounts) String() string {
	s := fmt.Sprintf("%d open", c.Open)
	if c.Blocked > 0 {
		s += fmt.Sprintf(" (%d blocked)", c.Blocked)
	}
	s += fmt.Sprintf(" · %d started", c.Started)
	if c.Started > 0 {
		s += fmt.Sprintf(" (%d live, %d no live worker)", c.Live, c.Started-c.Live)
	}
	s += fmt.Sprintf(" · %d parked", c.Parked)
	if c.NoIssue > 0 {
		s += fmt.Sprintf(" · %d with no issue", c.NoIssue)
	}
	return s
}

// NextReady is the first open item nothing holds, nil when there is none:
// what starts once the machine checks let it.
func (v *QueueVerdict) NextReady() *QueueItem {
	for i := range v.Items {
		if v.Items[i].Stands == StandsOpen && v.Items[i].Hold == "" {
			return &v.Items[i]
		}
	}
	return nil
}
