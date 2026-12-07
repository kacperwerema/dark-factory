package agentrun

import (
	"fmt"
	"path/filepath"
	"time"

	"github.com/kacperwerema/dark-factory/internal/briefing"
	"github.com/kacperwerema/dark-factory/internal/routing"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// StatusWaitingOnGate is the Response status of a dispatch refused because
// the issue only waits on the owner's approval.
const StatusWaitingOnGate = "waiting-on-gate"

// StatusHeld is the Response status of a dispatch refused because the issue
// can't start: it is closed, waits on an open depends_on, or a gate on its
// way needs a file other work writes (StartHold); Response.Hold says which.
const StatusHeld = "held"

// DispatchSpec builds the launch spec for issue's worker: what ▶ on the board
// and `issue-cli dispatch` both start, from the same prompt
// (briefing.BuildDispatchPrompt), session and worktree. workDir is the project
// checkout the worktree is resolved against. The caller starts the spec with
// Start.
//
// refused is non-nil when no worker session is live and force is off, and
// the issue can't start (StartHold: closed, an open depends_on, a missing
// prerequisite file; Status held), or it waits on the
// owner's approval and nothing else (tracker.WaitingOnGate), and force is off:
// a worker started there would only stop at the same gate. Start nothing and
// return refused as the response. A live session is never refused: Start
// re-attaches to it.
//
// agentType is the owner's explicit agent (--agent, an action's agent:);
// "" routes it by the workflow's routing: rules (RouteAgent), and spec.Route
// says which and why. A Route.Hold (every agent resting) still starts the
// routed agent here, with a warning: auto-start checks Hold and holds.
func DispatchSpec(proj *tracker.Project, issue *tracker.Issue, agentType, workDir string, force bool) (spec Spec, refused *Response) {
	if workDir == "" {
		workDir = ProjectWorkDir(proj)
	}
	wf := proj.LoadWorkflowForIssue(issue)
	session := tracker.AgentSessionName(issue.Slug)
	if !force && !IsLive(proj, session) {
		if hold := StartHold(proj, issue, nil); hold != "" {
			return Spec{}, &Response{
				Status:  StatusHeld,
				Session: tracker.AgentDisplayName(proj, session),
				Hold:    hold,
				Steps: []Step{{
					Name:   "Held: " + hold,
					Status: "error",
					Detail: "a new worker would only stop there; nothing was started. Dispatch anyway: " + tracker.InjectProject(proj, "issue-cli dispatch "+issue.Slug+" --force"+QuoteHint),
				}},
			}
		}
		comments, _ := tracker.LoadComments(issue.FilePath)
		if gate := tracker.WaitingOnGate(wf, issue, comments); gate != "" {
			return Spec{}, &Response{
				Status:  StatusWaitingOnGate,
				Session: tracker.AgentDisplayName(proj, session),
				Gate:    gate,
				Steps: []Step{{
					Name:   "Waiting on the owner's approval for " + gate,
					Status: "error",
					Detail: fmt.Sprintf("everything else %s → %s needs is done, so a new worker would only stop at the gate; nothing was started. Approve it, or dispatch anyway (%s)", issue.Status, gate, tracker.InjectProject(proj, "issue-cli dispatch "+issue.Slug+" --force"+QuoteHint)),
				}},
			}
		}
	}
	dp := briefing.BuildDispatchPrompt(proj, issue, wf, workDir, func(name string) bool { return IsLive(proj, name) })
	route := RouteAgent(proj, wf, workDir, routing.IssueSubject(proj, issue), agentType, time.Now())
	return Spec{
		Session:      session,
		Prompt:       dp.Prompt,
		AgentType:    route.Agent,
		Route:        &route,
		IssueSlug:    issue.Slug,
		WorkDir:      workDir,
		Worktree:     tracker.IssueWorktree(workDir, issue, wf),
		Workflow:     wf,
		RepromptHint: RepromptHint(proj, issue.Slug),
		Decisions:    workerInjected(tracker.BriefingDispatch, issue.Slug, dp.DecisionRefs),
		Briefing:     workerBriefing(tracker.BriefingDispatch, issue, dp),
	}, nil
}

// RepromptHint is the command that re-sends issue slug's current briefing
// into its live worker session.
func RepromptHint(proj *tracker.Project, slug string) string {
	return tracker.InjectProject(proj, "issue-cli dispatch "+slug+" --reprompt"+QuoteHint)
}

// QuoteHint ends every issue-cli dispatch command the hints print: dispatch
// starts nothing without the human's words.
const QuoteHint = ` --quote "<the human's words>"`

// Reprompt pastes issue's current briefing into its live worker session (see
// Paste): Status "reprompted" when it arrived, "no-session" when no worker is
// running. A session that is only a shell has no worker: the briefing would
// run as commands, so nothing is pasted. workDir is the project checkout, as
// for DispatchSpec.
func Reprompt(proj *tracker.Project, issue *tracker.Issue, workDir string) Response {
	if workDir == "" {
		workDir = ProjectWorkDir(proj)
	}
	session := tracker.AgentSessionName(issue.Slug)
	if target := Target(proj, session); HasSession(target) && BareShell(target) {
		name := tracker.AgentDisplayName(proj, session)
		return Response{Status: "no-session", Session: name, Steps: []Step{{
			Name:   "No live agent session",
			Status: "error",
			Detail: fmt.Sprintf("%s is only a shell: its agent exited, and nothing was pasted; dispatch the issue instead, which replaces the session: %s", name, tracker.InjectProject(proj, "issue-cli dispatch "+issue.Slug+QuoteHint)),
		}}}
	}
	dp := briefing.BuildDispatchPrompt(proj, issue, proj.LoadWorkflowForIssue(issue), workDir, func(name string) bool { return IsLive(proj, name) })
	textFile := filepath.Join(workDir, ".agent-logs", session, "dispatch-prompt.txt")
	response := Paste(proj, session, dp.Prompt, textFile, RepromptHint(proj, issue.Slug))
	switch response.Status {
	case "sent":
		response.Status = "reprompted"
		if in := workerInjected(tracker.BriefingReprompt, issue.Slug, dp.DecisionRefs); in != nil {
			tracker.WarnInjected(proj.IssueDir, *in, time.Now())
		}
		b := workerBriefing(tracker.BriefingReprompt, issue, dp)
		b.At = time.Now()
		recordBriefing(proj, issue.Slug, *b, &response.Steps)
	case "no-session":
		response.Steps = []Step{{
			Name:   "No live agent session",
			Status: "error",
			Detail: fmt.Sprintf("%s is not running; dispatch the issue instead: %s", response.Session, tracker.InjectProject(proj, "issue-cli dispatch "+issue.Slug+QuoteHint)),
		}}
	}
	return response
}

// workerBriefing is the briefing record of dp sent as kind; its time is
// set when it is sent.
func workerBriefing(kind string, issue *tracker.Issue, dp tracker.DispatchPrompt) *tracker.Briefing {
	b := tracker.NewBriefing(kind, issue.Status, tracker.AgentSessionName(issue.Slug), dp.Prompt, dp.MemoryIDs, dp.DecisionRefs, time.Time{})
	return &b
}

// workerInjected is the injected event for a worker briefing on slug; nil
// when its block carried no decision.
func workerInjected(briefing, slug string, refs []string) *tracker.Injected {
	if len(refs) == 0 {
		return nil
	}
	return &tracker.Injected{Briefing: briefing, Issue: slug, Refs: refs,
		Actor: tracker.DecisionActor{Name: tracker.AgentSessionName(slug), Role: string(tracker.RoleWorker)}}
}
