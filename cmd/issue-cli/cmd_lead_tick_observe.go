package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/jobs"
	"github.com/kacperwerema/dark-factory/internal/jsonfile"
	"github.com/kacperwerema/dark-factory/internal/outputs"
	"github.com/kacperwerema/dark-factory/internal/spend"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/viewerstate"
)

// leadContextLook is how far back a lead's transcript may have changed to
// count: an older one is a lead that is gone.
const leadContextLook = 2 * 24 * time.Hour

// leadContextDir is where the tick looks for transcripts; a var for tests.
var leadContextDir = spend.DefaultProjectsDir

// leadTickContext says to rotate when lead's last turn read more tokens
// than the project's leads.rotate_context_tokens (150k by default), once
// per crossing: over is whether the last reading was over, and it returns
// the next state's. A reading at or under the bound (a rotated lead's
// fresh session) re-arms the line. Every wake re-reads the whole context,
// so a big lead costs on each tick (docs/patterns/lead-session.md#rotate).
// A lead with no Claude Code transcript (a Codex lead) says nothing and
// keeps over as it was.
func leadTickContext(ctx *Context, t *leadTicker, lead string, over bool) bool {
	bound := tracker.LeadsConfig{}.RotateContext()
	if wf := ctx.Project.LoadWorkflow(); wf != nil {
		bound = wf.Leads.RotateContext()
	}
	if bound <= 0 {
		return false
	}
	n, _, ok := spend.LastContext(leadContextDir(), projectRoot(ctx.Project), lead, t.now.Add(-leadContextLook))
	if !ok {
		return over
	}
	if n <= bound {
		return false
	}
	if !over {
		t.note(fmt.Sprintf("lead context %dk: rotate (%s): %s (docs/patterns/lead-session.md#rotate)", n/1000, lead, tracker.InjectProject(ctx.Project, "issue-cli lead rotate")))
	}
	return true
}

// observeStatusNews says why an issue's new status needs someone ("" when
// it is a plain move the lead holds for the next news): it is ready for a
// gate's approval and waits on nothing else (the owner's, or the lead's to
// pass under YOLO), it is
// at the owner's own testing, or it was parked.
func observeStatusNews(proj *tracker.Project, issue *tracker.Issue) string {
	wf := proj.LoadWorkflowForIssue(issue)
	switch {
	case wf == nil:
		return ""
	case wf.HasRole(issue.Status, tracker.StatusRoleOwnerTest):
		return "the owner's to test"
	case tracker.IsParkedStatus(issue.Status):
		return "parked"
	}
	if gate := tracker.WaitingOnGate(wf, issue, issue.Comments()); gate != "" {
		return "waits on the " + gate + " gate"
	}
	return ""
}

// leadObserveState is what one --observe tick leaves for the next.
type leadObserveState struct {
	Said  map[string]time.Time `json:"said"`
	Since time.Time            `json:"since"`
	// Statuses are the scope's issues' statuses at the last tick.
	Statuses map[string]string `json:"statuses"`
	// Shelf are the scope's output ids; Threads each shelf comment
	// thread's message count.
	Shelf   map[string]bool `json:"shelf"`
	Threads map[string]int  `json:"threads"`
	// Live are the scope's worker sessions live at the last tick.
	Live        map[string]bool `json:"live"`
	ContextOver bool            `json:"context_over,omitempty"`
}

// leadObservePath is the observe tick's own state: it never shares said
// keys with the CEO's tick. "" without a state dir.
func leadObservePath(proj *tracker.Project, dept string) string {
	d := viewerstate.Dir()
	if d == "" {
		return ""
	}
	scope := "all"
	if dept != "" {
		scope = tracker.DepartmentKey(dept)
	}
	return filepath.Join(d, "lead-tick", proj.Slug+".observe-"+scope+".json")
}

// leadObserveOnce is one read-only tick for dept ("" the whole project):
// it starts nothing, closes nothing and runs no prune; it says the scope's
// due jobs, status moves, new shelf items and comment messages, new issue
// comments by anyone but me, and worker sessions that ended. The first
// tick takes the baseline and says only due jobs.
func leadObserveOnce(ctx *Context, dept, me string) (tickCount, error) {
	proj := ctx.Project
	issues, err := tracker.LoadIssues(proj.IssueDir)
	if err != nil {
		return tickCount{}, fmt.Errorf("cannot load issues: %w", err)
	}
	path := leadObservePath(proj, dept)
	prev := loadLeadObserveState(path)
	o := &leadObserver{
		proj:  proj,
		dept:  dept,
		prev:  prev,
		first: prev.Since.IsZero(),
		t:     &leadTicker{w: ctx.Stdout, prev: leadTickState{Said: prev.Said}, seen: map[string]time.Time{}, now: ctx.now(), watch: true},
	}
	o.next = leadObserveState{Since: o.t.now, Statuses: map[string]string{}, Shelf: map[string]bool{}, Threads: map[string]int{}, Live: map[string]bool{}}

	o.dueJobs(ctx, issues)
	var scoped []*tracker.Issue
	for _, issue := range issues {
		if o.in(proj.DepartmentOf(issue)) {
			scoped = append(scoped, issue)
		}
	}
	o.issueNews(scoped, me)
	o.shelfNews()
	o.endedWorkers(scoped)

	lead := tracker.LeadSessionName(proj)
	if dept != "" {
		lead = tracker.DepartmentLeadName(proj, dept)
	}
	o.next.ContextOver = leadTickContext(ctx, o.t, lead, prev.ContextOver)
	if _, err := renderLeadState(ctx, lead, issues); err != nil {
		o.t.fail("state", err)
	}
	o.next.Said = o.t.seen

	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
			if err := jsonfile.Write(path, o.next, 0o644); err != nil {
				fmt.Fprintf(ctx.Stderr, "warning: saving the observe state: %v\n", err)
			}
		}
	}
	return o.t.count(), nil
}

// loadLeadObserveState is the last tick's state at path (empty when there
// is none), with Said never nil.
func loadLeadObserveState(path string) leadObserveState {
	prev := leadObserveState{}
	if path != "" {
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, &prev)
		}
	}
	if prev.Said == nil {
		prev.Said = map[string]time.Time{}
	}
	return prev
}

// leadObserver is one observe tick: the scope, the last tick's state, the
// state it leaves and the lines it says.
type leadObserver struct {
	proj       *tracker.Project
	dept       string
	prev, next leadObserveState
	first      bool // no last tick: take the baseline
	t          *leadTicker
}

// in reports whether owner (a department, "" for Product) is in the scope.
func (o *leadObserver) in(owner string) bool {
	if o.dept == "" {
		return true
	}
	if strings.TrimSpace(owner) == "" {
		owner = "Product"
	}
	return o.proj.InScope(o.dept, owner)
}

// dueJobs says the scope's due jobs, once per period; whoever starts them,
// it isn't this tick.
func (o *leadObserver) dueJobs(ctx *Context, issues []*tracker.Issue) {
	if len(jobs.List(o.proj)) == 0 {
		return
	}
	jin, err := jobInput(ctx, nil)
	if err != nil {
		return
	}
	for _, s := range jobs.Evaluate(o.proj, issues, jin) {
		if s.Due && !s.LastOpen && o.in(s.Department) {
			o.t.say("job:"+s.Key+":"+s.Period, fmt.Sprintf("job: %s is due (%s): %s", s.Key, s.Period, tracker.InjectProject(o.proj, "issue-cli job run "+s.Key)))
		}
	}
}

// issueNews says the scoped issues' status moves and their comments since
// the last tick by anyone but me, oldest first.
func (o *leadObserver) issueNews(scoped []*tracker.Issue, me string) {
	from := o.prev.Since.Truncate(time.Second).Add(-time.Second)
	type line struct {
		at        time.Time
		key, text string
	}
	var news []line
	for _, issue := range scoped {
		o.next.Statuses[issue.Slug] = issue.Status
		if o.first {
			continue
		}
		say := o.t.held
		if why := observeStatusNews(o.proj, issue); why != "" {
			say = func(line string) { o.t.note(line + " (" + why + ")") }
		}
		if was, ok := o.prev.Statuses[issue.Slug]; ok && was != issue.Status {
			say(fmt.Sprintf("status: %s %s → %s", issue.Slug, was, issue.Status))
		} else if !ok {
			say(fmt.Sprintf("status: %s new at %s", issue.Slug, issue.Status))
		}
		for _, c := range issue.Comments() {
			who := tracker.CommentAuthor(c)
			at, ok := tracker.CommentTime(c.Date)
			if !ok || at.Before(from) || (me != "" && who == me) {
				continue
			}
			news = append(news, line{at, fmt.Sprintf("comment:%s:%d", issue.Slug, c.ID), fmt.Sprintf("comment: %s %s: %s", issue.Slug, valueOr(who, "someone"), observeSnippet(c.Text))})
		}
	}
	sort.SliceStable(news, func(i, j int) bool { return news[i].at.Before(news[j].at) })
	for _, n := range news {
		o.t.say(n.key, n.text)
	}
}

// observeSnippet is text on one line, cut to 100 runes.
func observeSnippet(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 100 {
		text = string(r[:100]) + "…"
	}
	return text
}

// shelfNews says the scope's new shelf outputs and new comment messages.
func (o *leadObserver) shelfNews() {
	list, _ := outputs.Load(o.proj)
	titles := map[string]string{}
	for _, out := range list {
		if !o.in(out.Name) && !o.in(out.Department) {
			continue
		}
		o.next.Shelf[out.ID] = true
		titles[out.ID] = out.Title
		if !o.first && !o.prev.Shelf[out.ID] {
			o.t.note(fmt.Sprintf("shelf: %s %q (%s)", valueOr(out.Name, out.Department), out.Title, out.ID))
		}
	}
	threads, _ := outputs.LoadComments(o.proj)
	for id, ts := range threads {
		if _, ok := titles[id]; !ok {
			continue
		}
		for _, th := range ts {
			o.next.Threads[th.ID] = len(th.Messages)
			if o.first || len(th.Messages) <= o.prev.Threads[th.ID] || len(th.Messages) == 0 {
				continue
			}
			m := th.Messages[len(th.Messages)-1]
			o.t.note(fmt.Sprintf("shelf comment: %q (%s) %s: %s", titles[id], id, valueOr(m.By, "someone"), observeSnippet(m.Text)))
		}
	}
}

// endedWorkers says the scoped issues' worker sessions that ended since
// the last tick.
func (o *leadObserver) endedWorkers(scoped []*tracker.Issue) {
	live := liveSessionNames(o.proj)
	for _, issue := range scoped {
		name := tracker.AgentSessionName(issue.Slug)
		if live[name] {
			o.next.Live[name] = true
			continue
		}
		if o.prev.Live[name] {
			o.t.held(fmt.Sprintf("ended: %s (%s at %s)", name, issue.Slug, issue.Status))
		}
	}
}
