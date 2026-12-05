package main

import (
	"fmt"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// A worker's question: is open until the owner or a lead answers it. On
// ui/classic-page-gaps (2026-10-31) YOLO's approvals landed within 3
// minutes of one; the tick read the newest comment only, so nobody
// answered and the epic closed. Whether the worker waits at its prompt now
// is another question, and idle.go and reclaim.go still ask that of the
// newest comment: a YOLO worker asks and goes on.

// recordKinds are the comment kinds (commentKind) that record what
// happened: the engine or an agent writes them, and none answers a
// question whoever signs it. Every yolo- kind is one too.
var recordKinds = map[string]bool{
	"approval": true, "dispatch": true, "takeover": true, "rejected": true,
	"progress": true, "tests": true, "docs": true, "risk": true, "report": true,
	"critique": true, "playtest": true, "ci": true, "retro": true, "balance": true,
	"stage": true, "session": true, "closed": true, "stopped": true, "reprompt": true,
	"experiment": true, "postmortem": true, "owner-check": true, "handoff": true,
	"ask": true, "challenge": true, "challenge-resolved": true,
	"partner-approved": true, "partner-sent-back": true,
}

// answersQuestions is whether c can answer the worker's questions before
// it: words of the owner's, a lead's or an unsigned shell's that are no
// record.
func answersQuestions(c tracker.Comment) bool {
	if author := tracker.CommentAuthor(c); author != "" && !askedByALead(author) {
		return false
	}
	kind := commentKind(c.Text)
	return !recordKinds[kind] && !strings.HasPrefix(kind, "yolo-")
}

// openWorkerQuestions are the workers' question: comments nobody answered
// and nobody marked done, oldest first. The owner's and leads' own
// questions are not a worker's.
func openWorkerQuestions(comments []tracker.Comment) []tracker.Comment {
	var open []tracker.Comment
	for _, c := range comments {
		_, asks := commentAfter(c, "question:")
		switch {
		case asks && !askedByALead(tracker.CommentAuthor(c)):
			if c.Status != "done" {
				open = append(open, c)
			}
		case answersQuestions(c):
			open = nil
		}
	}
	return open
}

// openQuestion is an unanswered worker's question as transition's --json
// carries it.
type openQuestion struct {
	ID     int    `json:"id"`
	Date   string `json:"date"`
	Author string `json:"author,omitempty"`
	Text   string `json:"text"`
}

// openQuestionsAtEnd are the questions a move to to leaves unanswered: the
// tick drops a closed issue's, so the move names them. None before the
// last status.
func openQuestionsAtEnd(wf *tracker.WorkflowConfig, issue *tracker.Issue, to string) []openQuestion {
	if !wf.IsLastStatus(to) {
		return nil
	}
	var out []openQuestion
	for _, c := range openWorkerQuestions(issue.Comments()) {
		text, _ := commentAfter(c, "question:")
		out = append(out, openQuestion{ID: c.ID, Date: c.Date, Author: tracker.CommentAuthor(c), Text: text})
	}
	return out
}

// openQuestionWarnings are the move's lines naming them: warnings, never a
// refusal.
func openQuestionWarnings(ctx *Context, slug string, questions []openQuestion) []string {
	var out []string
	for _, q := range questions {
		who := ""
		if q.Author != "" {
			who = " (" + q.Author + ")"
		}
		out = append(out, fmt.Sprintf("question #%d%s has no answer: %s: the tick stops listing it once the issue is closed, so answer it (%s) or file what it asks",
			q.ID, who, q.Text, tracker.InjectProject(ctx.Project, `issue-cli comment `+slug+` "answer: …"`)))
	}
	return out
}
