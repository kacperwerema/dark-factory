package viewer

import (
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/connections"
	"github.com/kacperwerema/dark-factory/internal/goals"
	"github.com/kacperwerema/dark-factory/internal/outputs"
	"github.com/kacperwerema/dark-factory/internal/period"
	"github.com/kacperwerema/dark-factory/internal/spend"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The company (L1) is one project as a building: HQ with the CEO and the
// Product department, the software factory, whose line is the project's
// workflow.yaml. Other departments come later: each will be a new pillar
// with its own agents. Design: issues/Factory/designs/workshop-board/L1.

// companyHQColor and companyProductColor are the two departments' colours
// from the design system.
const (
	companyHQColor      = "#F2B233"
	companyProductColor = "#3D7BF7"
)

// companyRadioMax is how many of the CEO's lines the Radio shows, and how
// many progress: and question: comments below them.
const companyRadioMax = 8

// companyStationBots is how many robots a station draws before "+N".
const companyStationBots = 3

// companyQueueRows is how many "To review after YOLO" rows the panel lists;
// the rest are on the review page.
const companyQueueRows = 6

// companyGoals is how many goals the header shows: HQ's configured goals,
// else the open epics that stand in for them.
const companyGoals = 2

// companyRoomGoals is how many goals a department room shows.
const companyRoomGoals = 3

// CompanyData is the whole L1 page.
type CompanyData struct {
	Header WbHeader
	Lot    MapLot
	// Departments is how many departments the project has (HQ and Product).
	Departments int
	HQ          WbRoomHQ
	Product     WbRoomFactory
	// Rooms are the departments projects.yaml adds; none by default.
	Rooms   []WbRoomDept
	NewDept WbNewDeptTile
	// Added is the line after a department was added from the tile.
	Added string
	// Waiting is how many rows wait on the owner.
	Waiting int
	// NeedsYou is needsYouRows: every row Waiting counts, in its order (the
	// floor's rail lists its first rows).
	NeedsYou []WbQueueCard
	Radio    []WbMessage
	Message  WbMessageBox
	// Toggle is Board | Report, on the title line (the header is full here).
	Toggle []WbViewTab
	// YOLOQueue is "To review after YOLO": the passes the owner has not
	// reviewed; YOLOMore how many more than listed.
	YOLOQueue []WbYOLORow
	YOLOMore  int
	// YOLOReviewURL is the review page, where the whole queue is reviewed.
	YOLOReviewURL string
	// Connections are the lines between the rooms (connections_view.go);
	// nil without departments.
	Connections *WbConnections
}

// buildCompany reuses the project's lot from the map and adds the factory
// line, the goals and the Radio.
func (s *Server) buildCompany(p *tracker.Project, prefix string, now time.Time) CompanyData {
	color := s.lotColor(p)
	lot, all := s.buildLot(p, color, now)
	// The lot read the issues and the agents a moment ago.
	agents := lot.agents
	if prefix != "/p/"+p.Slug || agents == nil {
		agents, _ = s.buildAgentsModel(p, prefix)
	}
	c := &companyBuild{
		p: p, prefix: prefix, now: now, color: color, lot: lot,
		issues: lot.issues, agents: agents, wf: p.LoadWorkflow(),
		rep: goals.Resolve(p, now), flag: projectFlag(p),
	}
	c.sp = companySpend(p, c.issues, now)
	d := CompanyData{Lot: lot, Departments: 2, Waiting: len(all), NeedsYou: all}
	c.header(&d, len(all))
	var hqShelf *WbHQShelf
	c.shelf, hqShelf, _ = companyShelf(p, prefix, now)
	d.HQ = c.hq(hqShelf)
	workers, deptWorkers := c.splitWorkers()
	d.Product = c.product(workers)
	d.Rooms = c.rooms(deptWorkers)
	c.connectionsAndHandoffs(&d)
	d.Departments = 2 + len(p.Departments)

	d.NewDept = newDeptTile(p, prefix)
	if lot.CEO.Live {
		if pane, err := agentrun.CaptureHistory(agentrun.Target(p, tracker.LeadSessionName(p)), leadChatScrollback); err == nil {
			d.Radio = leadRadio(cleanPane(pane), lot.CEO.Session, companyRadioMax)
		}
	}
	// The CEO's pane lines have no time: they stay on top, live; the
	// comments follow newest first.
	d.Radio = append(d.Radio, radioComments(p, prefix, c.issues, now, companyRadioMax)...)
	d.Message = ceoMessageBox(lot, prefix)
	return d
}

// companyBuild is what buildCompany's steps share: the project, its lot,
// issues, agents, workflow, goals and spend, read once.
type companyBuild struct {
	p      *tracker.Project
	prefix string
	now    time.Time
	color  string
	lot    MapLot
	issues []*tracker.Issue
	agents *AgentsModel
	wf     *tracker.WorkflowConfig
	rep    *goals.Report
	sp     *spend.Report
	flag   string
	shelf  map[string]*WbShelfLink
}

// header fills the page's header, the Board | Report toggle, the YOLO
// switch and the "To review after YOLO" rows.
func (c *companyBuild) header(d *CompanyData, waiting int) {
	p, prefix, lot := c.p, c.prefix, c.lot
	d.Header = WbHeader{
		Crumbs:  wbCrumbs(1, p.Name, prefix+"/company"),
		Goals:   companyHeaderGoals(p, c.rep, c.issues, c.color),
		Waiting: waiting, WaitingURL: prefix + "/needs-you", Working: lot.Working, Idle: lot.Idle, AgentWait: lot.AgentWait, OwnerWait: lot.You, DoneWeek: lot.DoneWeek,
	}
	d.Header.Crumbs[1].Color = c.color
	d.Header.Crumbs[2] = WbCrumb{Label: "Hall", URL: prefix + "/hall"}
	d.Toggle = wbViewToggle(prefix, "board")
	d.Header.YOLO = wbYOLO(lot.YOLO, prefix)
	if y := d.Header.YOLO; y != nil {
		y.Switch = true
		if !y.On {
			y.Dialog = yoloDialog(p, c.wf)
		}
	}
	d.YOLOQueue, d.YOLOMore = yoloQueueRows(lot.YOLO, prefix, companyQueueRows)
	if len(d.YOLOQueue) > 0 {
		d.YOLOReviewURL = prefix + "/yolo/review"
	}
}

// hq is the HQ room: the CEO's desk, its counts, actions, goals and spend.
func (c *companyBuild) hq(shelf *WbHQShelf) WbRoomHQ {
	p, prefix := c.p, c.prefix
	open, backlog := 0, 0
	for _, issue := range c.issues {
		if !p.IssueDone(issue) {
			open++
		}
		if c.wf.HasRole(issue.Status, tracker.StatusRoleQueue) {
			backlog++
		}
	}
	hq := WbRoomHQ{
		Box:  connections.HQ,
		Head: WbRoomHead{Title: "HQ · CEO", Color: companyHQColor, Meta: "1/1 desk", ID: "hq"},
		Desk: WbCEODesk{CEO: c.lot.CEO, Color: c.color, ChatURL: prefix + "/lead", SpawnURL: prefix + "/lead/spawn"},
		Open: open,
		Foot: []WbFootItem{{Text: fmt.Sprintf("%d open", open)}, {Text: fmt.Sprintf("queue: %d in backlog", backlog)}, {Text: "Crew →", URL: prefix + "/agents"}, {Text: "Report →", URL: hqReportURL(prefix), Title: "HQ report: every department in one line"}, hqMemoryFoot(p, prefix)},
	}
	hq.Actions = projectActions(c.wf, prefix)
	if c.rep.HQ != nil {
		hq.Mission = c.rep.HQ.Mission
		hq.Goals = companyRollUp(p, c.rep.HQ, c.color)
	}
	hq.Spend = roomSpend(c.sp, spend.HQ, prefix, c.flag)
	hq.Shelf = shelf
	return hq
}

// splitWorkers sorts the workers by department: Product's go on its line,
// the others' (by lower-cased department name) sit in their department's
// room.
func (c *companyBuild) splitWorkers() ([]AgentNode, map[string][]AgentNode) {
	var workers []AgentNode
	deptWorkers := map[string][]AgentNode{}
	if c.agents == nil {
		return workers, deptWorkers
	}
	for _, w := range c.agents.Workers {
		dept := ""
		if w.Issue != nil {
			if issue := tracker.FindIssue(c.issues, w.Issue.Slug); issue != nil {
				dept = strings.ToLower(c.p.DepartmentOf(issue))
			}
		}
		if dept == "" {
			workers = append(workers, w)
		} else {
			deptWorkers[dept] = append(deptWorkers[dept], w)
		}
	}
	return workers, deptWorkers
}

// product is Product's room, the software factory with its line.
func (c *companyBuild) product(workers []AgentNode) WbRoomFactory {
	p, prefix, lot, issues := c.p, c.prefix, c.lot, c.issues
	// What waits on the owner, read once: Product, the groups and the
	// departments' lines each take their share.
	product := WbRoomFactory{
		Box:      connections.Product,
		Head:     WbRoomHead{Title: "Product · software factory", Color: companyProductColor, Meta: ""},
		Stations: companyStations(c.wf, productIssues(p, issues), workers, waitsOf(lot.waits, func(i *tracker.Issue) bool { return len(p.Departments) == 0 || p.DepartmentOf(i) == "" })),
		Waiting:  lot.Waiting,
		Open:     openCount(p, productIssues(p, issues)),
		YOLO:     lot.YOLO,
		HallURL:  prefix + "/hall",
		Foot:     []WbFootItem{{Text: fmt.Sprintf("✓ %d this week", lot.DoneWeek), Tone: "green"}},
	}
	if c.rep.Product != nil {
		product.Mission, product.Goals = c.rep.Product.Mission, roomGoals(c.rep.Product, companyProductColor)
		product.AllGoals = roomGoalsAll(c.rep.Product, companyProductColor)
	}
	product.Shelf = c.shelf[goals.ProductKey]
	product.Spend = roomSpend(c.sp, spend.Product, prefix, c.flag)
	if chip := wbCIChip(lot.CI, lot.CILine); chip != nil {
		product.Head.Chips = append(product.Head.Chips, *chip)
	}
	product.Head.Chips = append(product.Head.Chips, WbChip{Tone: "idle", Text: plural(len(workers), "worker", "workers")})
	return product
}

// rooms are the departments' rooms, a group's inside the group's, each
// group with its week.
func (c *companyBuild) rooms(deptWorkers map[string][]AgentNode) []WbRoomDept {
	p, prefix, now := c.p, c.prefix, c.now
	// Whether each department's lead is live, from the session list the
	// agents model read: a tmux has-session per room was 15 process starts
	// a render.
	var leadLive map[string]bool
	if c.agents != nil {
		leadLive = map[string]bool{}
		for _, l := range c.agents.DepartmentLeads {
			leadLive[l.Name] = l.Live
		}
	}
	allJobs := viewerJobs(p, c.issues, now)
	// One goroutine per room: a room whose lead's liveness is unknown asks
	// tmux, and one after another 15 departments waited on 15 tmux calls.
	built := make([]WbRoomDept, len(p.Departments))
	var wg sync.WaitGroup
	for i, dept := range p.Departments {
		wg.Add(1)
		go func(i int, dept tracker.Department) {
			defer wg.Done()
			room := companyDeptRoom(p, prefix, dept, i, c.issues, deptWorkers[strings.ToLower(dept.Name)], c.lot.waits, leadLive, now)
			room.Jobs = deptJobLines(prefix, dept.Name, allJobs, now)
			if o := c.rep.Find(goals.DeptKey(dept.Name)); o != nil {
				room.Mission, room.Goals = o.Mission, roomGoals(o, deptColorOf(p, dept, i))
				room.AllGoals = roomGoalsAll(o, deptColorOf(p, dept, i))
			}
			room.Shelf = c.shelf[outputs.DeptKey(dept.Name)]
			room.Connectors = roomConnectors(p, prefix, dept.Name, now)
			room.Box = tracker.DepartmentKey(dept.Name)
			room.Spend = roomSpend(c.sp, room.Box, prefix, c.flag)
			built[i] = room
		}(i, dept)
	}
	wg.Wait()
	byName := map[string]WbRoomDept{}
	for i, dept := range p.Departments {
		byName[dept.Name] = built[i]
	}
	rooms := companyGroupRooms(p, c.lot.waits, byName)
	var addWeek func(r *WbRoomDept)
	addWeek = func(r *WbRoomDept) {
		if len(r.Children) == 0 {
			return
		}
		if g := p.DepartmentByKey(r.Box); g != nil {
			r.Week = roomWeek(p, prefix, *g)
		}
		for i := range r.Children {
			addWeek(&r.Children[i])
		}
	}
	for i := range rooms {
		addWeek(&rooms[i])
	}
	return rooms
}

// connectionsAndHandoffs adds the lines between the rooms, each room's
// connection and health feet, and the handoffs.
func (c *companyBuild) connectionsAndHandoffs(d *CompanyData) {
	p, prefix, now := c.p, c.prefix, c.now
	edges := connections.Load(p, c.issues, now)
	d.Connections = companyConnections(p, prefix, edges)
	counts := connections.CountsByBox(edges)
	if f := connFoot(prefix, connections.HQ, counts); f != nil {
		d.HQ.Foot = append(d.HQ.Foot, *f)
	}
	if f := connFoot(prefix, connections.Product, counts); f != nil {
		d.Product.Foot = append(d.Product.Foot, *f)
	}
	snap := newestHealth(p, now)
	for i := range d.Rooms {
		addConnFoot(&d.Rooms[i], prefix, counts)
		addDeptFoot(&d.Rooms[i], snap, prefix)
	}
	handoffs := roomHandoffs(p, prefix, c.issues, now)
	d.HQ.Handoffs, d.Product.Handoffs = handoffs[connections.HQ], handoffs[connections.Product]
	for i := range d.Rooms {
		addRoomHandoffs(&d.Rooms[i], handoffs)
	}
}

// projectActions are the workflow's project_actions as HQ shows them.
func projectActions(wf *tracker.WorkflowConfig, prefix string) []WbProjectAction {
	var out []WbProjectAction
	for _, a := range wf.ProjectActions {
		agent := strings.TrimSpace(a.Agent)
		if agent == "" {
			agent = "claude"
		}
		out = append(out, WbProjectAction{ID: a.ID, Label: a.Label, Agent: agent, URL: prefix + "/action/" + url.PathEscape(a.ID)})
	}
	return out
}

// ceoMessageBox is the box that writes to the lot's CEO.
func ceoMessageBox(lot MapLot, prefix string) WbMessageBox {
	return WbMessageBox{Session: lot.CEO.Session, SendURL: prefix + "/lead/send", Live: lot.CEO.Live, SpawnURL: prefix + "/lead/spawn"}
}

// companyGroupRooms puts the rooms in projects.yaml order, a group's
// departments' rooms inside the group's room (nested groups inside theirs),
// which counts what waits on the owner across them.
func companyGroupRooms(p *tracker.Project, waits []WaitingItem, rooms map[string]WbRoomDept) []WbRoomDept {
	// room is dept's room with its departments' rooms inside, a nested
	// group's own inside it (factory/nested-groups-…#D-1).
	var room func(dept tracker.Department) WbRoomDept
	room = func(dept tracker.Department) WbRoomDept {
		r := rooms[dept.Name]
		kids := p.Children(dept.Name)
		if len(kids) == 0 {
			return r
		}
		r.Waiting = len(waitsOf(waits, func(i *tracker.Issue) bool { return p.InScope(dept.Name, p.DepartmentOf(i)) }))
		for _, c := range kids {
			r.Children = append(r.Children, room(c))
		}
		r.Head.Meta = plural(len(kids), "department", "departments") + " · " + r.Head.Meta
		// The group's head is drawn by .wb-room--group's --group token.
		r.Head.ID, r.Head.Color = "group", ""
		return r
	}
	var out []WbRoomDept
	for _, dept := range p.Departments {
		if p.GroupOf(dept.Name) != nil {
			continue
		}
		out = append(out, room(dept))
	}
	return out
}

// waitsOf is the rows of waits whose issue keep takes, in their order.
func waitsOf(waits []WaitingItem, keep func(*tracker.Issue) bool) []WaitingItem {
	var out []WaitingItem
	for _, w := range waits {
		if keep(w.Issue) {
			out = append(out, w)
		}
	}
	return out
}

// companyDeptRoom is a department projects.yaml adds, as a room: its
// workers at their desks, its role, its open and done work.
// leadLive says which department leads are live (by session name); nil
// asks tmux.
func companyDeptRoom(p *tracker.Project, prefix string, dept tracker.Department, i int, issues []*tracker.Issue, workers []AgentNode, waits []WaitingItem, leadLive map[string]bool, now time.Time) WbRoomDept {
	open, done := 0, 0
	var own []*tracker.Issue
	for _, issue := range issues {
		if p.DepartmentOf(issue) != dept.Name {
			continue
		}
		own = append(own, issue)
		if !p.IssueDone(issue) {
			open++
		} else if at, _ := doneAt(issue); !at.Before(period.DaysBack(now, mapDoneDays)) {
			done++
		}
	}
	var robots []WbRobot
	for _, w := range workers {
		robots = append(robots, workerRobot(w))
	}
	lead := tracker.DepartmentLeadName(p, dept.Name)
	live, known := leadLive[lead]
	if !known {
		live = agentrun.IsLive(p, lead)
	}
	q := chatQuery(&dept)
	room := WbRoomDept{
		Head: WbRoomHead{Title: dept.Name, Color: deptColorOf(p, dept, i), Meta: plural(len(workers), "agent", "agents")},
		Lead: WbDeptLead{
			Who: chatWho(&dept), Session: lead, Live: live, Color: deptColorOf(p, dept, i),
			ChatURL: prefix + "/lead" + q, SpawnURL: prefix + "/lead/spawn" + q,
		},
		Crew: wbCrew(robots),
		Role: dept.Role,
		Open: open,
		Foot: []WbFootItem{{Text: fmt.Sprintf("✓ %d this week", done), Tone: "green"}, {Text: fmt.Sprintf("%d open", open)}},
	}
	if len(dept.Systems) > 0 {
		room.Systems = strings.Join(dept.Systems, ", ")
	}
	if f := roomPartner(p, dept, own); f != nil {
		room.Foot = append(room.Foot, *f)
	}
	// A department on its own workflow file shows that file's line.
	if strings.TrimSpace(dept.Workflow) != "" {
		room.WorkflowFile = filepath.Base(dept.Workflow)
		room.HallURL = hallURLOf(prefix, dept.Name)
		if wf, err := p.WorkflowFor(dept.Name); err != nil {
			room.WorkflowError = err.Error()
			room.Head.Chips = append(room.Head.Chips, WbChip{Tone: "red", Text: "workflow error"})
		} else {
			room.Stations = companyStations(wf, openOnly(p, own), workers, waitsOf(waits, func(i *tracker.Issue) bool { return p.DepartmentOf(i) == dept.Name }))
		}
	}
	return room
}

// openCount is how many of issues have not finished, as a room's foot
// counts them.
func openCount(p *tracker.Project, issues []*tracker.Issue) int {
	n := 0
	for _, issue := range issues {
		if !p.IssueDone(issue) {
			n++
		}
	}
	return n
}

// openOnly is the issues that have not finished their workflow. Parked
// issues stay in: an owner's question on one still waits.
func openOnly(p *tracker.Project, issues []*tracker.Issue) []*tracker.Issue {
	var out []*tracker.Issue
	for _, issue := range issues {
		if !p.IssueDone(issue) {
			out = append(out, issue)
		}
	}
	return out
}

// companyHeaderGoals is HQ's configured goals, else the open epics.
func companyHeaderGoals(p *tracker.Project, rep *goals.Report, issues []*tracker.Issue, color string) []WbGoal {
	if rep.HQ == nil || len(rep.HQ.Goals) == 0 {
		return companyGoalsOf(p, issues, color)
	}
	var out []WbGoal
	for _, g := range rep.HQ.Goals {
		if len(out) == companyGoals {
			break
		}
		out = append(out, goalChip(g, color))
	}
	return out
}

// companyRollUp is HQ's goals, each with the department goals rolling up
// into it in their department's colour.
func companyRollUp(p *tracker.Project, hq *goals.Owner, color string) []WbHQGoal {
	colors := map[string]string{tracker.ProductName: companyProductColor}
	for i, d := range p.Departments {
		colors[d.Name] = deptColorOf(p, d, i)
	}
	var out []WbHQGoal
	for _, g := range hq.Goals {
		row := WbHQGoal{Goal: goalChip(g, color)}
		for _, c := range g.Children {
			chip := goalChip(c, colors[c.Owner])
			chip.Progress.Label = c.Owner + " · " + c.Label()
			row.Children = append(row.Children, chip)
		}
		out = append(out, row)
	}
	return out
}

// roomGoals is a department's first goals as chips.
func roomGoals(o *goals.Owner, color string) []WbGoal {
	all := roomGoalsAll(o, color)
	return all[:min(len(all), companyRoomGoals)]
}

// roomGoalsAll is every goal of o, for the floor's inspector.
func roomGoalsAll(o *goals.Owner, color string) []WbGoal {
	var out []WbGoal
	for _, g := range o.Goals {
		out = append(out, goalChip(g, color))
	}
	return out
}

// goalChip is a configured goal as a goal chip: "30 / 40" and its
// progress; the tooltip says why it is muted (stale, unreadable).
func goalChip(g *goals.Goal, color string) WbGoal {
	chip := WbGoal{Color: color, Progress: WbProgress{Label: g.Label(), Done: g.Pct(), Total: 100}, Text: g.ValueText()}
	if t := g.TargetText(); t != "" && g.NoValueSince == "" {
		chip.Text += " / " + t
	}
	var title []string
	if g.RolledUp {
		chip.Text = fmt.Sprintf("%d%%", g.Pct())
		title = append(title, fmt.Sprintf("mean progress of %d department goals", g.RolledFrom))
	}
	switch {
	case g.Err != "":
		chip.Off = true
		title = append(title, g.Err)
	case g.NoValueSince != "":
		chip.Off = true
		title = append(title, fmt.Sprintf("%s: job %s missed a run", g.ValueText(), g.Job))
	case g.Stale:
		chip.Off = true
		title = append(title, "stale: from "+g.Date)
	case g.Value == nil && !g.RolledUp:
		if g.Manual() {
			title = append(title, "no value yet: "+g.SetCommand())
		}
	}
	chip.Title = strings.Join(title, " · ")
	return chip
}

// companyGoalsOf is the open epics furthest along, as the header's goals
// when HQ has no goals configured.
func companyGoalsOf(p *tracker.Project, issues []*tracker.Issue, color string) []WbGoal {
	var goals []WbGoal
	for _, issue := range issues {
		if p.IssueDone(issue) || !tracker.IsEpic(issue, issues) {
			continue
		}
		g := WbGoal{Color: color, Progress: WbProgress{Label: issue.Title}}
		for _, c := range tracker.EpicChildren(issues, issue.Slug) {
			g.Progress.Total++
			if p.IssueDone(c) {
				g.Progress.Done++
			}
		}
		if g.Progress.Total > 0 {
			goals = append(goals, g)
		}
	}
	sort.SliceStable(goals, func(i, j int) bool {
		a, b := goals[i].Progress, goals[j].Progress
		return a.Done*b.Total > b.Done*a.Total
	})
	if len(goals) > companyGoals {
		goals = goals[:companyGoals]
	}
	return goals
}

// lineStop is one stop of the factory line read from workflow.yaml: a
// status, whether the owner approves entry into it (a gate stands before
// it) and whether it is the owner's own station (human testing).
type lineStop struct {
	Name, Key, Description string
	Gated, Owner           bool
}

// factoryLine is the project's workflow.yaml as the factory line: every
// status up to done (parked is off the line; optional statuses are stations
// too). Shared by the company's line (L1) and the hall (L2).
func factoryLine(wf *tracker.WorkflowConfig) []lineStop {
	gated := map[string]bool{}
	for _, t := range wf.Transitions {
		for _, a := range t.Actions {
			if a.Type == "require_human_approval" {
				target := a.Status
				if target == "" {
					target = t.To
				}
				gated[statusKey(target)] = true
			}
		}
	}
	var out []lineStop
	for _, st := range wf.Statuses {
		k := statusKey(st.Name)
		if tracker.IsClosedStatus(wf, st.Name) {
			continue
		}
		owner := strings.Contains(k, "human")
		out = append(out, lineStop{Name: st.Name, Key: k, Description: st.Description, Gated: gated[k] && !owner, Owner: owner})
	}
	return out
}

// workerRobot is a live worker as a robot.
func workerRobot(w AgentNode) WbRobot {
	r := WbRobot{State: "working", Label: w.Name}
	if w.Issue != nil {
		r.Label = w.Issue.Slug
	}
	switch w.State {
	case "idle":
		r.State = "idle"
	case "at-gate", "question":
		r.State = "you"
	}
	return r
}

// companyStations is the factory line with how many issues stand at each
// stop and the robots working them; a gate counts the issues ready for the
// owner's approval.
func companyStations(wf *tracker.WorkflowConfig, issues []*tracker.Issue, workers []AgentNode, waiting []WaitingItem) []WbStation {
	atGate := map[string]int{}
	for _, it := range waiting {
		if it.Kind == "gate" {
			atGate[statusKey(it.Target)]++
		}
	}
	count := map[string]int{}
	for _, issue := range issues {
		count[statusKey(issue.Status)]++
	}
	robots := map[string][]WbRobot{}
	for _, w := range workers {
		if w.Issue != nil {
			robots[statusKey(w.Issue.Status)] = append(robots[statusKey(w.Issue.Status)], workerRobot(w))
		}
	}
	var out []WbStation
	for _, stop := range factoryLine(wf) {
		if stop.Gated {
			out = append(out, WbStation{Label: "gate", Title: "Your approval to enter " + stop.Name, Gate: true, Count: atGate[stop.Key]})
		}
		label := stop.Name
		if stop.Owner {
			label = "human test"
		}
		out = append(out, WbStation{Label: label, Title: stop.Description, Count: count[stop.Key], Crew: wbCrewOf(robots[stop.Key], companyStationBots), Owner: stop.Owner})
	}
	return out
}

// leadRadio is the lead's newest message paragraphs, newest first: what the
// CEO said, for the Radio.
func leadRadio(pane, session string, n int) []WbMessage {
	paras := paneParagraphs(pane)
	var out []WbMessage
	for i := len(paras) - 1; i >= 0 && len(out) < n; i-- {
		para := paras[i]
		if !strings.HasPrefix(para, "⏺") {
			continue
		}
		text := strings.TrimSpace(strings.TrimPrefix(para, "⏺"))
		if text == "" || toolCall.MatchString(text) {
			continue
		}
		out = append(out, WbMessage{From: session, To: "you", Initials: "CEO", Tone: "ceo", Text: clipRunes(markdownMarks.ReplaceAllString(text, ""), 400)})
	}
	return out
}
