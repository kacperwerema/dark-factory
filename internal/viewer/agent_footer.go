package viewer

import (
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// staleAfter turns a card's time-in-status amber, outside the first status,
// done and global side statuses (parked).
const staleAfter = 24 * time.Hour

// CardAgent is the card footer: the agent on the issue and what it is doing.
type CardAgent struct {
	State string // working, idle, gate, question, playtest, checks or stopped
	Tone  string // green, grey, amber or stopped (hollow dot)
	Text  string
	Title string
	Href  string
}

// idleStatus reports an idle pile: the first status (the idea pile), done, or
// a global side status such as parked. Idle cards never turn amber with age,
// and the status view folds them to a count tile.
func idleStatus(wf *tracker.WorkflowConfig, status string) bool {
	order := wf.GetStatusOrder()
	if len(order) > 0 && strings.EqualFold(order[0], status) {
		return true
	}
	if wf.IsLastStatus(status) {
		return true
	}
	if st := wf.GetStatus(status); st != nil && st.Global {
		return true
	}
	return false
}

// cardAgents resolves the footer for each card from the project's tmux
// sessions, with the same rules as the agents canvas (workerState).
type cardAgents struct {
	prefix   string
	projSlug string
	now      time.Time
	workDir  string
	live     map[string]bool
}

func newCardAgents(proj *tracker.Project, prefix string, now time.Time) *cardAgents {
	ca := &cardAgents{prefix: prefix, projSlug: proj.Slug, now: now, workDir: resolveProjectWorkDir(proj), live: map[string]bool{}}
	for _, sess := range projectSessions(proj) {
		ca.live[agentrun.BareName(sess.Name)] = true
	}
	return ca
}

// footer is the card's agent line, or nil when no agent applies (none live,
// and nothing unfinished left behind).
func (ca *cardAgents) footer(wf *tracker.WorkflowConfig, issue *tracker.Issue, att Attention) *CardAgent {
	name := tracker.AgentSessionName(issue.Slug)
	href := ca.prefix + "/agents?agent=" + name
	wt, _, _ := resolveWorktree(ca.workDir, issue.Slug, wf)
	if !ca.live[name] {
		return ca.stopped(wf, issue, wt)
	}
	comments := issue.Comments()
	call, known := lastCliCall(ca.projSlug, agentLogPaths(ca.workDir, wt, name, issue.Assignee)...)
	state, _ := workerState(wf, issue, comments, call, known, ca.now)
	// The canvas calls any pending approval "at gate"; on a card only a ready
	// gate waits on the owner, otherwise the agent is still at work.
	if state == "at-gate" && (att.Gate == nil || !att.Gate.Ready) {
		state = "working"
		if known && ca.now.Sub(call.At) >= agentIdleAfter {
			state = "idle"
		}
	}
	if (state == "working" || state == "idle" || state == "at-gate") && att.PlaytestDue {
		state = "playtest"
	} else if (state == "working" || state == "idle" || state == "at-gate") && att.ChecksDue {
		state = "checks"
	}
	a := &CardAgent{State: state, Href: href, Title: name}
	if known {
		a.Title = name + " · last issue-cli call " + call.At.Local().Format("15:04") + ": " + call.Cmd
	}
	lastText := ""
	if known {
		lastText = " · last call " + agoText(ca.now.Sub(call.At)) + " ago"
		if ca.now.Sub(call.At) < time.Minute {
			lastText = " · last call just now"
		}
	}
	switch state {
	case "question":
		a.Tone, a.Text = "amber", "agent asked you a question"
	case "at-gate":
		a.State, a.Tone, a.Text = "gate", "amber", "agent waiting on your approval"
	case "playtest":
		a.Tone, a.Text = "amber", "agent waiting on your playtest"
	case "checks":
		a.Tone, a.Text = "amber", "agent waiting on your checks"
	case "idle":
		a.Tone, a.Text = "grey", "agent idle"+lastText
		a.Title += " (no issue-cli call for " + agoText(ca.now.Sub(call.At)) + ")"
	default:
		a.Tone, a.Text = "green", "agent working"+lastText
	}
	return a
}

// stopped is the agent line of an issue nobody works on: work was started (an
// active status, or its worktree wt is still there) and no session runs.
func (ca *cardAgents) stopped(wf *tracker.WorkflowConfig, issue *tracker.Issue, wt string) *CardAgent {
	if wf.IsLastStatus(issue.Status) {
		return nil
	}
	if !activeStatus(wf, issue.Status) && (wt == "" || !fileExists(wt)) {
		return nil
	}
	name := tracker.AgentSessionName(issue.Slug)
	return &CardAgent{State: "stopped", Tone: "stopped", Text: "agent stopped · not running", Href: ca.prefix + "/agents?agent=" + name,
		Title: name + " has no tmux session; dispatch it again from the issue"}
}
