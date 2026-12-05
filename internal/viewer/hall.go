package viewer

import (
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/ci"
	"github.com/kacperwerema/dark-factory/internal/period"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The hall (L2) is Product's factory floor: the stations of workflow.yaml as
// a snake line (along the top to the right, back along the bottom to the
// left), the owner's gates between them, a crate per issue carried by its
// worker, the CI scanner, the parking and the stage still to build (retro and
// feedback). On the right, the selected agent and the hall in numbers.
// Design: issues/Factory/designs/workshop-board/L2.

// hallCrates is how many crates a station draws before "+N more".
const hallCrates = 4

// hallParking is how many parked issues the parking lists.
const hallParking = 4

// HallData is the whole L2 page.
type HallData struct {
	Header  WbHeader
	Lot     MapLot
	Top     []WbHallStop
	Bottom  []WbHallStop
	Done    WbDoneStation
	CI      *WbCIScanner
	Parking WbParking
	Retro   WbPlanCard
	Agent   *WbAgentPanel
	Numbers WbNumbers
	Message WbMessageBox
	// Label is the hall's name ("Product hall", "Marketing hall"), File
	// the workflow file its stations come from; Switch the switcher
	// between Product's and the departments' workflows (nil without
	// department files); Types every type's path.
	Label, File string
	Dept        string
	Switch      *WbHallSwitch
	Types       []WbHallType
	// WorkflowError is why the department's workflow file did not load: a
	// banner instead of the line.
	WorkflowError string
}

func (s *Server) handleHall(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string) {
	sc, err := hallScopeOf(proj, prefix, r)
	if err != nil && sc == nil {
		hallScopeError(w, err)
		return
	}
	data := s.buildHall(proj, sc, r.URL.Query().Get("agent"), time.Now())
	if err != nil {
		data.WorkflowError = err.Error()
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "hall.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) buildHall(p *tracker.Project, sc *hallScope, selected string, now time.Time) HallData {
	prefix := sc.prefix
	company := s.buildCompany(p, prefix, now)
	lot := company.Lot
	all, _ := p.LoadIssues()
	sort.Slice(all, func(i, j int) bool { return all[i].Slug < all[j].Slug })
	wf := sc.WF
	agents, _ := s.buildAgentsModel(p, prefix)
	// A hall holds its own workflow's issues: Product's hall takes those of
	// a department without a workflow file too, a department's hall only its
	// own.
	issues := sc.issues(all)
	open := openOnly(p, issues)
	waiting := waitingOnOwner(p, open)

	d := HallData{Lot: lot, Message: company.Message, Label: sc.Label, Dept: sc.Dept, Switch: hallSwitch(p, sc), Types: hallTypes(sc)}
	d.File = "workflow.yaml"
	if sc.File != "" {
		d.File = hallEditFileName(p, sc.File)
	}
	d.Header = WbHeader{WaitingURL: prefix + "/needs-you", Crumbs: wbCrumbs(2, p.Name, prefix+"/company"), Working: lot.Working, Idle: lot.Idle, AgentWait: lot.AgentWait, OwnerWait: lot.You, DoneWeek: lot.DoneWeek, Waiting: company.Waiting, HideDone: true, Tabs: wbHallTabs(prefix, "line")}
	d.Header.Crumbs[1].Color = lot.Color
	d.Header.YOLO = headerYOLO(lot.YOLO, prefix)
	d.Header.Crumbs[2] = WbCrumb{Label: sc.Label, Current: true, Color: sc.Color}
	if c := wbCIChip(lot.CI, lot.CILine); c != nil {
		d.Header.Chips = append(d.Header.Chips, *c)
	}

	hc := newHallContext(p, prefix, open, agents, waiting, now)
	hc.query = sc.Query
	hc.details = newCrateDetails(p, prefix, wf, all, now)
	ci, blamed, workerOf, byStatus := hc.ci, hc.blamed, hc.workerOf, hc.byStatus
	atGate := map[string]int{}
	for _, it := range waiting {
		if it.Kind == "gate" {
			atGate[statusKey(it.Target)]++
		}
	}

	// The default selection: whoever waits on the owner, else whoever works.
	picked := selected != ""
	if selected == "" {
		for _, issue := range open {
			if w, ok := workerOf[strings.ToLower(issue.Slug)]; ok && workerRobot(w).State == "you" {
				selected = issue.Slug
				break
			}
		}
	}
	if selected == "" {
		for _, issue := range open {
			if _, ok := workerOf[strings.ToLower(issue.Slug)]; ok {
				selected = issue.Slug
				break
			}
		}
	}

	// In YOLO the gates stand raised, and a crate that passed one keeps the
	// yellow marker to the end of the line.
	raised := lot.YOLO != nil && lot.YOLO.On
	var stops []WbHallStop
	for _, stop := range factoryLine(wf) {
		if stop.Gated {
			stops = append(stops, WbHallStop{Gate: &WbGateCard{Name: "Gate", Status: stop.Name, Waiting: atGate[stop.Key], Raised: raised, URL: sc.url("gate", stop.Name)}})
		}
		st := &WbHallStation{Name: stationName(stop), Status: stop.Name, Who: stop.Description, Owner: stop.Owner, URL: sc.url("station", stop.Name)}
		st.Optional, st.Global = statusBadges(wf, stop.Name)
		here := hc.sorted(byStatus[stop.Key])
		st.Count = len(here)
		for i, issue := range here {
			if i == hallCrates {
				st.More = len(here) - hallCrates
				break
			}
			st.Crates = append(st.Crates, hc.crate(issue, selected))
		}
		stops = append(stops, WbHallStop{Station: st})
	}
	half := (len(stops) + 1) / 2
	d.Top, d.Bottom = stops[:half], stops[half:]

	doneWeek := lot.DoneWeek
	d.Done = WbDoneStation{Who: "merged to main; releases are cut from here"}
	if sc.Dept != "" {
		doneWeek = hallDoneWeek(p, issues, now)
		d.Done.Who = "finished: out, with the link and the numbers recorded"
		if st := wf.GetStatus("done"); st != nil && st.Description != "" {
			d.Done.Who = st.Description
		}
		// A department's hall has no CI scanner: CI runs on Product's main.
		ci = nil
	}
	d.Done.Count, d.Done.Stack = doneWeek, make([]int, min(doneWeek, 9))
	if wfHasStatus(wf, "done") {
		d.Done.URL = sc.url("station", "done")
	}

	if ci != nil {
		d.CI = &WbCIScanner{Red: ci.IsRed(), Command: "make validate", Branch: ci.Branch, Issue: ci.RedIssue, URL: prefix + "/hall/ci"}
		if ci.Failed != "" {
			d.CI.Command = ci.Failed
		}
		if n := len(ci.Failures); n > 0 {
			d.CI.Detail = fmt.Sprintf("%d failing", n)
		}
	}

	if wfHasStatus(wf, "parked") {
		d.Parking.URL = sc.url("station", "parked")
		d.Parking.Optional, d.Parking.Global = statusBadges(wf, "parked")
	}
	for _, issue := range issues {
		if !tracker.IsParkedStatus(issue.Status) {
			continue
		}
		d.Parking.Count++
		if len(d.Parking.Items) < hallParking {
			reason := ownerAttention(p, issue).ParkReason
			if reason == "" {
				reason = "no reason recorded"
			}
			d.Parking.Items = append(d.Parking.Items, WbParked{Slug: issue.Slug, URL: prefix + "/issue/" + issue.Slug, Reason: reason})
		}
	}

	if sc.Dept == "" {
		d.Retro = WbPlanCard{
			Label: "MISSING STAGE · TO BUILD", Title: "Retro and feedback",
			Text:     "You already have retros/, report-bug, Stats and the Timeline. Put them into a station that closes the loop: done → idea.",
			LinkText: "See the retros", LinkURL: prefix + "/retros", TestID: "retro",
		}
	}

	if selected != "" {
		if issue := tracker.FindIssue(issues, selected); issue != nil {
			d.Agent = hallAgentPanel(p, prefix, wf, issue, workerOf, blamed, ci != nil, now)
			// Only the owner's own pick addresses the box, and never with
			// approval words: one stray Enter must not approve anything.
			if picked {
				d.Message.Prefill = issue.Slug + ": "
			}
		}
	}

	d.Numbers = hallNumbers(p, issues, waiting, doneWeek, now)
	return d
}

// wfHasStatus reports whether workflow.yaml has the status.
func wfHasStatus(wf *tracker.WorkflowConfig, status string) bool {
	for _, st := range wf.Statuses {
		if statusKey(st.Name) == statusKey(status) {
			return true
		}
	}
	return false
}

// statusBadges is whether the workflow marks the status optional and global.
func statusBadges(wf *tracker.WorkflowConfig, status string) (optional, global bool) {
	if st := wf.GetStatus(status); st != nil {
		return st.Optional, st.Global
	}
	return false, false
}

// stationName is the station's sign: the status in words.
func stationName(stop lineStop) string {
	if stop.Owner {
		return "Human test"
	}
	name := stop.Name
	return strings.ToUpper(name[:1]) + name[1:]
}

// hallContext is what the hall knows about each open issue: its worker,
// whether it asks the owner, whether CI blames it, whether it passed a gate
// in YOLO. The hall and its part pages draw crates from it.
type hallContext struct {
	prefix   string
	now      time.Time
	ci       *ci.State
	workerOf map[string]AgentNode
	question map[string]bool
	blamed   map[string]bool
	marked   map[string]bool
	byStatus map[string][]*tracker.Issue
	// query is the hall's ?department= ("" for Product), kept on the
	// crates' links back to the hall.
	query string
	// details reads what each crate says under its slug; noAgents: the
	// agents could not be read, so none is called stopped.
	details  *crateDetails
	noAgents bool
}

func newHallContext(p *tracker.Project, prefix string, open []*tracker.Issue, agents *AgentsModel, waiting []WaitingItem, now time.Time) *hallContext {
	hc := &hallContext{prefix: prefix, now: now, workerOf: map[string]AgentNode{}, question: map[string]bool{}, blamed: map[string]bool{}, byStatus: map[string][]*tracker.Issue{}, noAgents: agents == nil}
	if agents != nil {
		for _, w := range agents.Workers {
			if w.Issue != nil {
				hc.workerOf[strings.ToLower(w.Issue.Slug)] = w
			}
		}
	}
	for _, it := range waiting {
		if it.Kind == "question" {
			hc.question[strings.ToLower(it.Issue.Slug)] = true
		}
	}
	hc.ci, _ = ciState(p)
	if hc.ci.IsRed() {
		for _, slug := range hc.ci.Blamed {
			hc.blamed[strings.ToLower(slug)] = true
		}
		if hc.ci.RedIssue != "" {
			hc.blamed[strings.ToLower(hc.ci.RedIssue)] = true
		}
	}
	hc.marked = yoloMarked(open)
	for _, issue := range open {
		hc.byStatus[statusKey(issue.Status)] = append(hc.byStatus[statusKey(issue.Status)], issue)
	}
	return hc
}

// sorted orders a station's issues: crates with a worker first, those
// waiting on the owner on top.
func (hc *hallContext) sorted(here []*tracker.Issue) []*tracker.Issue {
	sort.SliceStable(here, func(i, j int) bool {
		return crateRank(hc.workerOf, here[i]) < crateRank(hc.workerOf, here[j])
	})
	return here
}

// crate is one issue as a crate, carried by its worker if it has one.
func (hc *hallContext) crate(issue *tracker.Issue, selected string) WbCrate {
	key := strings.ToLower(issue.Slug)
	c := WbCrate{Slug: issue.Slug, Title: issue.Title, URL: hc.hallAgentURL(issue.Slug), Question: hc.question[key], CI: hc.blamed[key], YOLO: hc.marked[key], Selected: strings.EqualFold(issue.Slug, selected)}
	if w, ok := hc.workerOf[key]; ok {
		r := workerRobot(w)
		c.Robot = &r
		if r.State == "idle" && w.LastCall != "" {
			if at, err := time.Parse(time.RFC3339, w.LastCall); err == nil {
				c.Note = "last issue-cli " + shortDuration(hc.now.Sub(at)) + " ago — a long build?"
			}
		}
	}
	if hc.details != nil {
		c.Details = hc.details.of(issue, c.Robot != nil || hc.noAgents, map[string]bool{"question": c.Question, "ci-red": c.CI})
	}
	return c
}

// crateRank orders crates on a station: waiting on the owner, working,
// idle, no worker.
func crateRank(workerOf map[string]AgentNode, issue *tracker.Issue) int {
	w, ok := workerOf[strings.ToLower(issue.Slug)]
	if !ok {
		return 3
	}
	switch workerRobot(w).State {
	case "you":
		return 0
	case "working":
		return 1
	}
	return 2
}

// hallAgentPanel is the selected issue and its worker: where it is on the
// line, its session and worktree, its checklist, proofs and review.
func hallAgentPanel(p *tracker.Project, prefix string, wf *tracker.WorkflowConfig, issue *tracker.Issue, workerOf map[string]AgentNode, blamed map[string]bool, hasCI bool, now time.Time) *WbAgentPanel {
	a := &WbAgentPanel{Slug: issue.Slug, Title: issue.Title, URL: prefix + "/issue/" + issue.Slug, Robot: WbRobot{State: "idle", Label: issue.Slug}, StateLabel: "No worker", Session: tracker.LeadSessionName(p)}
	w, live := workerOf[strings.ToLower(issue.Slug)]
	if live {
		a.Robot = workerRobot(w)
		a.StateLabel = strings.ToUpper(a.Robot.StateLabel()[:1]) + a.Robot.StateLabel()[1:]
		if w.Gate != "" {
			a.StateLabel += " · gate " + w.Gate
		}
		a.Facts = append(a.Facts, WbFact{Label: "tmux", Value: w.Name, Mono: true})
		if w.LastCall != "" {
			if at, err := time.Parse(time.RFC3339, w.LastCall); err == nil {
				a.Facts = append(a.Facts, WbFact{Label: "issue-cli", Value: shortDuration(now.Sub(at)) + " ago · " + clipRunes(w.LastCmd, 60)})
			}
		}
	}
	a.Facts = append(a.Facts, WbFact{Label: "status", Value: issue.Status, Mono: true})
	if path, _, ok := tracker.ResolveWorktree(projectRoot(p), issue.Slug, wf); ok {
		if rel, err := filepath.Rel(projectRoot(p), path); err == nil {
			path = rel
		}
		a.Facts = append(a.Facts, WbFact{Label: "worktree", Value: path, Mono: true})
	}
	if hasCI {
		if blamed[strings.ToLower(issue.Slug)] {
			a.Facts = append(a.Facts, WbFact{Label: "CI", Value: "red since it landed", Tone: "red"})
		} else {
			a.Facts = append(a.Facts, WbFact{Label: "CI", Value: "not blamed for red", Tone: "green"})
		}
	}

	// Where the issue is on the line: done, now, still to come.
	reached := true
	for _, stop := range factoryLine(wf) {
		step := WbPathStep{Status: stop.Name, Tone: "todo"}
		switch {
		case strings.EqualFold(stop.Name, issue.Status):
			step.Tone, reached = "now", false
		case reached:
			step.Tone = "done"
		}
		a.Path = append(a.Path, step)
	}

	total, checked := tracker.CountCheckboxes(issue.BodyRaw)
	a.Stats = append(a.Stats, WbStat{Value: fmt.Sprintf("%d/%d", checked, total), Label: "checklist"})
	store, _ := tracker.LoadData(issue.FilePath)
	proofs := 0
	for _, links := range store.Proofs {
		proofs += len(links)
	}
	a.Stats = append(a.Stats, WbStat{Value: fmt.Sprint(proofs), Label: "proofs"})
	resolved := 0
	for _, e := range store.Entries {
		if strings.Contains(strings.ToLower(e.Status), "resolved") || strings.Contains(e.Status, "✅") {
			resolved++
		}
	}
	a.Stats = append(a.Stats, WbStat{Value: fmt.Sprintf("%d/%d", resolved, len(store.Entries)), Label: "review resolved"})
	return a
}

// hallNumbers is the hall over the last 7 days: done, the average time from
// created to done, and where work waits longest on the owner.
func hallNumbers(p *tracker.Project, issues []*tracker.Issue, waiting []WaitingItem, doneWeek int, now time.Time) WbNumbers {
	n := WbNumbers{Title: "The hall in numbers · 7 days"}
	n.Rows = append(n.Rows, WbFact{Label: "Done", Value: fmt.Sprint(doneWeek)})
	var sum time.Duration
	count := 0
	for _, issue := range issues {
		if !p.IssueDone(issue) {
			continue
		}
		at, _ := doneAt(issue)
		created, err := time.ParseInLocation("2006-01-02", issue.Created, time.Local)
		if err != nil || at.Before(period.DaysBack(now, mapDoneDays)) || at.Before(created) {
			continue
		}
		sum += at.Sub(created)
		count++
	}
	if count > 0 {
		n.Rows = append(n.Rows, WbFact{Label: "Avg. created → done", Value: fmt.Sprintf("%.1f days", sum.Hours()/24/float64(count))})
	}
	if len(waiting) > 0 {
		oldest := waiting[0]
		for _, it := range waiting {
			if it.Since.Before(oldest.Since) {
				oldest = it
			}
		}
		where := "gate " + oldest.Target
		if oldest.Kind != "gate" {
			where = oldest.Kind
		}
		n.Rows = append(n.Rows, WbFact{Label: "Waits longest on you", Value: where + " · " + shortDuration(now.Sub(oldest.Since)), Tone: "you"})
	}
	return n
}

// hallAgentURL is the hall with slug's crate picked.
func (hc *hallContext) hallAgentURL(slug string) string {
	if hc.query != "" {
		return hc.prefix + "/hall" + hc.query + "&agent=" + slug + "#agent"
	}
	return hc.prefix + "/hall?agent=" + slug + "#agent"
}

// hallDoneWeek is how many of issues finished in the last 7 days.
func hallDoneWeek(p *tracker.Project, issues []*tracker.Issue, now time.Time) int {
	n := 0
	for _, issue := range issues {
		if !p.IssueDone(issue) {
			continue
		}
		if at, ok := doneAt(issue); ok && !at.Before(period.DaysBack(now, mapDoneDays)) {
			n++
		}
	}
	return n
}
