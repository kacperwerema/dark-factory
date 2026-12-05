package main

import (
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/yolo"
)

// scanIdle and markReprompted read and keep the idle spells; seams so
// tests can move the clock without tmux.
var (
	scanIdle       = agentrun.ScanIdle
	markReprompted = agentrun.MarkReprompted
)

// idleLine is what a report says about one idle worker: news is a line
// for the lead, the rest (a re-sent briefing) is said but wakes nobody.
type idleLine struct {
	session, words string
	key, text      string
	news           bool
}

// idleWorkers names the workers at their idle prompt IdleLimit or longer
// whose issue is at a working status and waits on nobody, and with
// reprompt re-sends each its briefing once per spell (the tick's call). A
// worker already re-sent one at this status is left to the lead.
func idleWorkers(ctx *Context, issues []*tracker.Issue, reprompt bool) []idleLine {
	proj := ctx.Project
	if proj == nil {
		return nil
	}
	if issues == nil {
		var err error
		if issues, err = proj.LoadIssues(); err != nil {
			return nil
		}
	}
	now := ctx.now()
	_, yoloOn, _ := yolo.Active(yoloRoot(proj), proj.Slug, now)
	bySession := map[string]*tracker.Issue{}
	for _, issue := range issues {
		bySession[tracker.AgentSessionName(issue.Slug)] = issue
	}
	working := func(session string) (string, bool) {
		issue := bySession[session]
		if issue == nil || idleWaitsOnSomeone(proj, issue, yoloOn) {
			return "", false
		}
		return issue.Status, true
	}
	root := projectRoot(proj)
	var out []idleLine
	for _, w := range scanIdle(proj, root, now, working) {
		key := fmt.Sprintf("idle:%s:%d", w.Session, w.Since.Unix())
		ask := ": attach and see why, or stop it"
		if !reprompt || w.Reprompted {
			out = append(out, idleLine{session: w.Session, words: w.Words(), key: key, text: "⚠ " + w.Session + " " + w.Words() + ask, news: true})
			continue
		}
		issue := bySession[w.Session]
		resp := repromptWorker(proj, issue, root)
		if resp.Status != "reprompted" {
			why := resp.Status
			for _, s := range resp.Steps {
				if s.Status == "error" {
					why = s.Detail
				}
			}
			out = append(out, idleLine{session: w.Session, words: w.Words(), key: key + ":failed", text: fmt.Sprintf("⚠ %s %s; re-sending its briefing failed (%s)%s", w.Session, w.Words(), why, ask), news: true})
			continue
		}
		markReprompted(root, w.Session, w.Status)
		note := fmt.Sprintf("reprompt: %s %s; the tick re-sent its briefing (once per idle spell; a second spell at %s is the lead's)", w.Session, w.Words(), w.Status)
		_ = tracker.AddCommentBy(issue.FilePath, 0, note, "cli", commentAuthor(proj, issue))
		out = append(out, idleLine{session: w.Session, words: w.Words(), key: key, text: fmt.Sprintf("↻ %s %s: re-sent its briefing once; a second idle spell at %s is yours", w.Session, w.Words(), w.Status)})
	}
	return out
}

// idleWaitsOnSomeone reports whether issue's worker is right to sit at its
// prompt: the issue is closed or parked, at the owner's own testing, at a
// gate the owner passes (any ready gate with YOLO off, one YOLO never
// passes with it on), or its newest comment is a question: nobody answered.
func idleWaitsOnSomeone(proj *tracker.Project, issue *tracker.Issue, yoloOn bool) bool {
	if proj.IssueClosed(issue) || tracker.IsParkedStatus(issue.Status) {
		return true
	}
	comments := issue.Comments()
	if n := len(comments); n > 0 && strings.HasPrefix(strings.ToLower(strings.TrimSpace(comments[n-1].Text)), "question:") {
		return true
	}
	wf := proj.LoadWorkflowForIssue(issue)
	if wf == nil {
		return false
	}
	if !yoloOn && wf.HasRole(issue.Status, tracker.StatusRoleOwnerTest) {
		return true
	}
	if gate := tracker.WaitingOnGate(wf, issue, comments); gate != "" {
		next, _ := tracker.NextGate(wf, issue)
		return !yoloOn || !yolo.Eligible(wf, issue, issue.Status, next)
	}
	return false
}
