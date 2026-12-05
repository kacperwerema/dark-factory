package viewer

import (
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// What a crate says under its slug: title, board.card_fields, score, time in
// status, markers, epic progress, a stopped agent.

// WbCrateDetails is the block under a crate. A done crate has no Age, Progress
// or Stopped.
type WbCrateDetails struct {
	Fields        []BoardCardField
	Score         *tracker.ScoreBreakdown
	Age, AgeTitle string
	AgeOld        bool
	Markers       []Marker
	Progress      *CardProgress
	Stopped       *CardAgent
}

// crateDetails reads a crate's details. It reads ownerAttention for an issue
// when its crate is drawn, not for every issue on the board.
type crateDetails struct {
	proj   *tracker.Project
	prefix string
	now    time.Time
	// wf is the hall's workflow: its card fields and scoring. Each issue's
	// own workflow (wfs) says what is idle and what waits.
	wf     *tracker.WorkflowConfig
	wfs    *tracker.WorkflowMemo
	all    []*tracker.Issue
	marks  *markerCtx
	agents *cardAgents
}

// newCrateDetails is the details for crates of the hall on wf; all is every
// issue of the project, for blocked_on and epics.
func newCrateDetails(p *tracker.Project, prefix string, wf *tracker.WorkflowConfig, all []*tracker.Issue, now time.Time) *crateDetails {
	return &crateDetails{
		proj: p, prefix: prefix, now: now, wf: wf, wfs: p.WorkflowMemo(), all: all,
		marks:  newMarkerCtxFor(p, prefix, all, nil, now),
		agents: &cardAgents{prefix: prefix, projSlug: p.Slug, now: now, workDir: resolveProjectWorkDir(p)},
	}
}

// of is the issue's details. live: a worker carries it. The marker kinds in
// tagged are left out: the crate's own tags say them.
func (cd *crateDetails) of(issue *tracker.Issue, live bool, tagged map[string]bool) *WbCrateDetails {
	view := issueView(issue, nil)
	if cd.wf.HasTypes() {
		view.WorkType = resolvedType(cd.wf, issue)
	}
	d := &WbCrateDetails{Fields: boardCardFields(cd.wf.GetBoardCardFields(), view)}
	if cd.wf.Scoring.Enabled {
		d.Score = tracker.ComputeScore(issue, &cd.wf.Scoring, cd.now)
	}
	if cd.proj.IssueDone(issue) {
		d.Markers = untagged(ciMarkers(cd.marks, issue), tagged)
		return d
	}
	wf := cd.wfs.ForIssue(issue)
	att := attentionWith(cd.proj, issue, wf)
	cd.marks.attention[issue.Slug] = att
	age := cardAgeOf(wf, issue, att, cd.now)
	d.Age, d.AgeTitle, d.AgeOld = age.Text, age.Title, age.Old
	d.Markers = untagged(cardMarkers(cd.marks, issue), tagged)
	d.Progress = epicProgress(cd.proj, cd.prefix, issue, cd.all)
	if !live {
		wt, _, _ := resolveWorktree(cd.agents.workDir, issue.Slug, wf)
		d.Stopped = cd.agents.stopped(wf, issue, wt)
	}
	return d
}

// untagged is the markers whose kind is not in tagged.
func untagged(markers []Marker, tagged map[string]bool) []Marker {
	var out []Marker
	for _, m := range markers {
		if !tagged[m.Kind] {
			out = append(out, m)
		}
	}
	return out
}

// cardAge is a card's time in its status. Old: past staleAfter where work
// should move (not the first status, done or a global side status).
type cardAge struct {
	Since       time.Time
	Text, Title string
	Old         bool
}

// cardAgeOf is how long the issue has been in its status, as the hall
// shows it.
func cardAgeOf(wf *tracker.WorkflowConfig, issue *tracker.Issue, att Attention, now time.Time) cardAge {
	since, approx := att.Since, att.SinceApprox
	if since.IsZero() {
		since, approx = statusSince(issue)
	}
	a := cardAge{Since: since, Text: agoText(now.Sub(since)), Title: "In " + issue.Status + " since " + since.Format("2006-01-02 15:04")}
	if approx {
		a.Title = "Last file change " + since.Format("2006-01-02 15:04") + " (no recorded transition)"
	}
	a.Old = now.Sub(since) >= staleAfter && !idleStatus(wf, issue.Status)
	return a
}
