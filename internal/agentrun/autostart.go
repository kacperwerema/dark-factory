package agentrun

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/autostart"
	"github.com/kacperwerema/dark-factory/internal/queue"
	"github.com/kacperwerema/dark-factory/internal/routing"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// autostartRank is issue-cli next's priority order.
var autostartRank = map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3, "": 4}

// AutostartCandidates is the project's next order, the way issue-cli next lists its
// backlog: unclaimed backlog issues of the project's version (all versions
// when it has none), departments on their own workflow file left out, by
// priority and then file order. Each says why it can't start now, if so.
// yoloOn lets an issue that only waits on a gate through: YOLO passes it.
func AutostartCandidates(proj *tracker.Project, issues []*tracker.Issue, yoloOn bool) []autostart.Candidate {
	wf := proj.LoadWorkflow()
	var backlog []*tracker.Issue
	for _, issue := range issues {
		if !wf.HasRole(issue.Status, tracker.StatusRoleQueue) || issue.Assignee != "" {
			continue
		}
		if proj.Version != "" && issue.Version != proj.Version {
			continue
		}
		if proj.WorkflowDepartment(issue) != "" {
			continue
		}
		backlog = append(backlog, issue)
	}
	sort.SliceStable(backlog, func(i, j int) bool {
		return autostartRank[backlog[i].Priority] < autostartRank[backlog[j].Priority]
	})
	bySlug := map[string]*tracker.Issue{}
	for _, issue := range issues {
		bySlug[strings.ToLower(issue.Slug)] = issue
	}
	out := make([]autostart.Candidate, 0, len(backlog))
	subs, now := Subscriptions(), time.Now()
	for _, issue := range backlog {
		hold := candidateHold(proj, issue, bySlug, yoloOn)
		if hold == "" {
			// Routing: an issue whose agents are all resting waits; one
			// routed to a resting agent with a free fallback starts there.
			if c := routing.Pick(proj.LoadWorkflowForIssue(issue).Routing, routing.IssueSubject(proj, issue), "", subs, now); c.Hold != "" {
				hold = c.Hold
			}
		}
		out = append(out, autostart.Candidate{Slug: issue.Slug, Hold: hold})
	}
	return out
}

func candidateHold(proj *tracker.Project, issue *tracker.Issue, bySlug map[string]*tracker.Issue, yoloOn bool) string {
	if liveNow(proj, tracker.AgentSessionName(issue.Slug)) {
		return "worker live"
	}
	if hold := StartHold(proj, issue, bySlug); hold != "" {
		return hold
	}
	if !yoloOn {
		comments := issue.Comments()
		if gate := tracker.WaitingOnGate(proj.LoadWorkflowForIssue(issue), issue, comments); gate != "" {
			return "waiting on " + gate
		}
	}
	return ""
}

// LiveWorkers counts the project's live worker sessions (agent-*), without the
// lead. root is the project checkout ForProject scopes standalone sessions to.
// A session whose issue's work is on the shelf, waiting on the owner's review
// (ShelvedReports), doesn't count: it holds no slot while the owner reads.
func LiveWorkers(proj *tracker.Project, root string) int {
	var names []string
	for _, s := range ForProject(proj, root, ListSessions()) {
		if name := BareName(s.Name); strings.HasPrefix(name, "agent-") {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return 0
	}
	var shelved map[string]ShelvedReport
	if proj != nil && proj.IssueDir != "" {
		if issues, err := proj.LoadIssues(); err == nil {
			shelved = ShelvedReports(proj, issues)
		}
	}
	n := 0
	for _, name := range names {
		if _, ok := shelved[name]; !ok {
			n++
		}
	}
	return n
}

// AutostartEvaluate reads what Decide needs for proj and decides: the state under
// stateRoot (the main checkout), mem-guard, the live workers under workRoot
// and the next order. last is the machine-wide last start and share the
// turn between projects (both read under the lock when starting; a nil
// share takes no turn). only, when set, limits the pick to that issue, so
// dispatch --autostart can't start something the next order wouldn't.
// onMain finds a slug's work on main for a --merged queue blocker (nil
// knows no git: such a blocker holds until it is done).
func AutostartEvaluate(proj *tracker.Project, issues []*tracker.Issue, stateRoot, workRoot string, yoloOn bool, last *autostart.Start, share *autostart.Share, only string, onMain func(string) (string, bool), now time.Time) (autostart.Verdict, *autostart.State, error) {
	st, err := autostart.Load(stateRoot, proj.Slug)
	if err != nil {
		return autostart.Verdict{}, nil, err
	}
	in := autostart.Input{Project: proj.Slug, State: st, Last: last, Now: now, Share: share, Weight: proj.Weight()}
	if st.On && !st.Paused {
		ScanLimits(proj, workRoot, now)
		in.Memory = autostart.ReadMemory()
		in.CPU = autostart.ReadLoad()
		in.Workers = LiveWorkers(proj, workRoot)
		in.Candidates = AutostartCandidates(proj, issues, yoloOn)
		holdQueueBlocked(proj, issues, in.Candidates, onMain, now)
		if only != "" {
			in.Candidates = autostartOnly(in.Candidates, only)
		}
	}
	return autostart.Decide(in), st, nil
}

// holdQueueBlocked holds each candidate whose open queue item waits on a
// blocker (queue block): auto-start picks from the backlog, and without
// this it would start an item the queue holds back.
func holdQueueBlocked(proj *tracker.Project, issues []*tracker.Issue, cands []autostart.Candidate, onMain func(string) (string, bool), now time.Time) {
	if !queue.Exists(proj.IssueDir) {
		return
	}
	q, err := queue.Load(proj.IssueDir)
	if err != nil {
		return
	}
	QueueReconcile(proj, issues, q, now)
	isDone := func(slug string) (bool, bool) { return IssueShipped(proj, issues, slug) }
	holds := map[string]string{}
	for _, it := range q.ActiveItems() {
		if it.State != queue.Open || it.Slug == "" || len(it.BlockedOn) == 0 {
			continue
		}
		key := strings.ToLower(it.Slug)
		if _, seen := holds[key]; seen {
			continue
		}
		if hold := BlockerHold(proj, q, &it, isDone, onMain, nil); hold != "" {
			holds[key] = fmt.Sprintf("queue item %d: %s", it.ID, hold)
		}
	}
	for i := range cands {
		if hold, ok := holds[strings.ToLower(cands[i].Slug)]; ok && cands[i].Hold == "" {
			cands[i].Hold = hold
		}
	}
}

func autostartOnly(cands []autostart.Candidate, slug string) []autostart.Candidate {
	for _, c := range cands {
		if strings.EqualFold(c.Slug, slug) {
			return []autostart.Candidate{c}
		}
	}
	return []autostart.Candidate{{Slug: slug, Hold: "not in the next order (auto-start starts unclaimed backlog issues)"}}
}

// StartHold says why issue can't start a worker now, "" when nothing holds
// it: it is closed (done, parked, a side exit), its depends_on names an
// issue that isn't closed (or isn't on the board), or a gate still on its
// way checks a file other work writes that isn't written yet
// (tracker.MissingPrerequisites). bySlug is the board by lower-case slug;
// nil loads it when the issue has a depends_on. Dispatch, the board's ▶,
// auto-start and queue next share it
// (cli/dispatch-does-not-check-state-…#D-1).
func StartHold(proj *tracker.Project, issue *tracker.Issue, bySlug map[string]*tracker.Issue) string {
	if proj.IssueClosed(issue) {
		return "it is " + issue.Status + ": the issue is closed"
	}
	deps := tracker.DependsOn(issue)
	if len(deps) > 0 && bySlug == nil {
		bySlug = map[string]*tracker.Issue{}
		if issues, err := proj.LoadIssues(); err == nil {
			for _, is := range issues {
				bySlug[strings.ToLower(is.Slug)] = is
			}
		}
	}
	for _, dep := range deps {
		d, ok := bySlug[dep]
		if !ok {
			return "depends on " + dep + " (not found)"
		}
		if !proj.IssueClosed(d) {
			return "depends on " + dep + " (" + d.Status + ")"
		}
	}
	if m := tracker.MissingPrerequisites(proj, issue); len(m) > 0 {
		hold := fmt.Sprintf("needs %s, which %s work writes: %s → %s checks it (file_exists)", m[0].Path, m[0].Writer, m[0].From, m[0].To)
		if m[0].Hint != "" {
			hold += "; " + m[0].Hint
		}
		return hold
	}
	return ""
}
