package viewer

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The decisions log (L2, a tab of the Product hall): every issue's
// `## Decisions` D-n lines, grouped by day and then by issue. Nobody edits
// it; agents and the CEO add a line with `issue-cli decide`. A decision
// without the owner's words (or still marked provisional) is boxed orange:
// Confirm records their words on it (decisions_confirm.go), Question it goes
// to the CEO through /lead/send. Design: issues/Factory/designs/workshop-board/L2-decisions.

// Who-filter values (?who=).
const (
	decisionsWhoWords = "words"
	decisionsWhoAlone = "alone"
)

// decisionsCitedMax is how many citing issues a row links before "+N".
const decisionsCitedMax = 3

// decisionsDrawMax is how many decisions the first page draws, newest first,
// in whole issue cards: a day past it is one line until it is opened
// (?open=<day>). The log only grows, and drawing 1728 decisions took 7.5 MB.
const decisionsDrawMax = 60

// decisionsOpenAll as ?open= draws every day.
const decisionsOpenAll = "all"

// decisionsDayKey is a day in ?open=, ?part= and the day's id.
const decisionsDayKey = "2006-01-02"

// DecisionsWbData is the whole decisions log page.
type DecisionsWbData struct {
	Header     WbHeader
	Count      WbStat
	Summary    WbSummaryBox
	Search     WbSearchBar
	Days       []WbDecisionDay
	OpenAllURL string // every day drawn, while some are folded
	Total      int    // every decision in the project
	NoMatch    bool   // decisions exist, none passes the filters
	ClearURL   string
	BySystem   WbBars
	Hygiene    WbNumbers
	HygieneTip string
	Add        WbCommandCard
	Message    WbMessageBox
}

// WbSummaryBox is a one-line verdict in a box: a tick when OK, a warning
// otherwise.
type WbSummaryBox struct {
	Text, Key string
	OK        bool
}

// WbSearchBar is a GET search box with filter pills. Keep carries the
// other filters through a search; Key names it (search.<Key>).
type WbSearchBar struct {
	Action, Name, Value, Placeholder, Key string
	Keep                                  []WbHiddenField
	Filters                               []WbFilterPill
}

// WbHiddenField is a hidden form field.
type WbHiddenField struct{ Name, Value string }

// WbFilterPill is a filter as a link. Tone "you" marks the owner's filter
// (orange); a pill with Remove is an applied filter to drop. Key names it
// (filter.<Key>).
type WbFilterPill struct {
	Label, URL, Tone, Key string
	On, Remove            bool
}

// WbDecisionDay is one day of the log. Fold is what of it is not drawn.
type WbDecisionDay struct {
	Label, Key string
	Threads    []WbDecisionThread
	Fold       *WbDecisionFold
}

// WbDecisionFold is the line of a day's cards not drawn: a link that draws
// them (URL, without JavaScript), or the day alone for the page to put in
// place (PartURL). Rest: the day's first cards are drawn.
type WbDecisionFold struct {
	Key, Label, URL, PartURL   string
	Issues, Decisions, Waiting int
	Rest                       bool
}

// WbDecisionThread is one issue's decisions on a day.
type WbDecisionThread struct {
	Title, Slug, URL  string
	System, SystemURL string
	Status            string
	Rows              []WbDecisionRow
}

// WbDecisionRow is one D-n line.
type WbDecisionRow struct {
	ID, Ref    string
	Text       template.HTML
	Quote      string
	By, ByTone string // ByTone: ceo, agent or other
	Cited      []WbLink
	CitedMore  int
	// CitedOpen is how many of the citing issues are still open (they come
	// first in Cited, each labelled with its status).
	CitedOpen  int
	RefersTo   []WbLink
	ReplacedBy *WbLink
	// ReplacedOn is the day the replacing decision was recorded.
	ReplacedOn string
	// Date is the day it was recorded, shown where no day label groups the
	// rows (a system page's recent decisions).
	Date         string
	Also         string
	State        WbChip
	Confirm      *WbConfirm
	Slug         string
	Stale, Faded bool
	// YOLO: recorded while YOLO was on, without the owner's words.
	YOLO bool
	// Hard: the owner's hard rule; Scope: its scope when not "issue".
	Hard  bool
	Scope string
	// MakeHardURL: an active soft decision with the owner's words, which
	// the owner may make hard (the confirm endpoint with hard).
	MakeHardURL string
}

// WbLink is a labelled link.
type WbLink struct{ Label, URL string }

// WbConfirm is the orange box on a decision still waiting for the owner:
// Confirm posts their words (optional) to ConfirmURL; Question it fills the
// message box with QuestionText for the owner to finish, so it needs the CEO
// Live. Provisional: it has words already (relayed), but is not confirmed.
type WbConfirm struct {
	ConfirmURL, QuestionText string
	Provisional, Live        bool
}

// WbBars is a titled list of labelled bars (a count per row).
type WbBars struct {
	Title, Empty, Key string
	Rows              []WbCountBar
	// More are the rows past the first ones, folded under "+N more".
	More []WbCountBar
}

// WbCountBar is one bar: Pct of the longest row.
type WbCountBar struct {
	Label, URL string
	Count, Pct int
	On         bool
}

// WbCommandCard is a titled note with the command to run.
type WbCommandCard struct {
	Title, Text, Command, Key string
}

func (s *Server) handleDecisionsWb(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string) {
	issues, err := proj.LoadIssues()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	index := tracker.BuildDecisionIndex(issues, tracker.ClosedIssueFunc(proj))
	now := time.Now()
	q := r.URL.Query()
	data := buildDecisionsWb(index.Entries, prefix, decisionsFilter{
		Query:  strings.TrimSpace(q.Get("q")),
		Who:    q.Get("who"),
		System: q.Get("system"),
		State:  strings.ToLower(q.Get("state")),
		Open:   q["open"],
		Part:   q.Get("part"),
	}, now)
	if q.Has("part") && len(data.Days) == 0 {
		http.NotFound(w, r)
		return
	}
	lot, waiting := s.decisionsLot(proj, now)
	data.Header = WbHeader{WaitingURL: prefix + "/needs-you", Crumbs: wbCrumbs(2, proj.Name, prefix+"/company"), Tabs: wbHallTabs(prefix, "decisions"), Working: lot.Working, Idle: lot.Idle, AgentWait: lot.AgentWait, OwnerWait: lot.You, Waiting: waiting, HideDone: true}
	data.Header.Crumbs[1].Color = lot.Color
	data.Header.YOLO = headerYOLO(lot.YOLO, prefix)
	// Decisions is a tab of the hall: the hall stays the current level.
	data.Header.Crumbs[2] = WbCrumb{Label: "Product hall", Current: true, Color: companyProductColor}
	data.Message = WbMessageBox{Session: lot.CEO.Session, SendURL: prefix + "/lead/send", SpawnURL: prefix + "/lead/spawn", Live: lot.CEO.Live}
	for di := range data.Days {
		for ti := range data.Days[di].Threads {
			for _, row := range data.Days[di].Threads[ti].Rows {
				if row.Confirm != nil {
					row.Confirm.Live = lot.CEO.Live
				}
			}
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if q.Has("part") {
		if err := s.tmpl.ExecuteTemplate(w, "wb/decision-day", data.Days[0]); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
		return
	}
	if err := s.tmpl.ExecuteTemplate(w, "decisions_wb.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// decisionsLot is the project's lot (counts, CEO) and how much waits on the
// owner, for the header and the message box.
func (s *Server) decisionsLot(p *tracker.Project, now time.Time) (MapLot, int) {
	color := p.Color
	if color == "" {
		for i := range s.projects {
			if s.projects[i].Slug == p.Slug {
				color = mapProjectColors[i%len(mapProjectColors)]
			}
		}
	}
	lot, queue := s.buildLot(p, color, now)
	return lot, len(queue)
}

// decisionsFilter is the page's query: search text, whose words, system and
// state (links from Systems use them). Open are the days drawn whole; Part
// is the one day asked for alone. Neither goes into a filter's link.
type decisionsFilter struct {
	Query, Who, System, State string
	Open                      []string
	Part                      string
}

func (f decisionsFilter) values() url.Values {
	v := url.Values{}
	for k, val := range map[string]string{"q": f.Query, "who": f.Who, "system": f.System, "state": f.State} {
		if val != "" {
			v.Set(k, val)
		}
	}
	return v
}

func (f decisionsFilter) url(prefix string) string {
	if v := f.values(); len(v) > 0 {
		return prefix + "/decisions?" + v.Encode()
	}
	return prefix + "/decisions"
}

// opens reports whether a day is drawn whole.
func (f decisionsFilter) opens(day string) bool {
	return f.Part == day || slices.Contains(f.Open, day) || slices.Contains(f.Open, decisionsOpenAll)
}

// openURL is the page with these days drawn whole besides its first cards.
func (f decisionsFilter) openURL(prefix string, days ...string) string {
	v := f.values()
	v["open"] = days
	return prefix + "/decisions?" + v.Encode()
}

// partURL is one day alone, with this page's filters.
func (f decisionsFilter) partURL(prefix, day string) string {
	v := f.values()
	v.Set("part", day)
	return prefix + "/decisions?" + v.Encode()
}

func (f decisionsFilter) match(e *tracker.DecisionEntry, now time.Time) bool {
	if f.System != "" && !strings.EqualFold(e.Issue.System, f.System) {
		return false
	}
	if !matchesDecisionStateFilter(e, f.State, now) {
		return false
	}
	switch f.Who {
	case decisionsWhoWords:
		if tracker.NeedsOwnerWords(e.Decision) {
			return false
		}
	case decisionsWhoAlone:
		if !tracker.NeedsOwnerWords(e.Decision) {
			return false
		}
	}
	if f.Query == "" {
		return true
	}
	hay := strings.ToLower(strings.Join([]string{e.Ref, e.Text, e.Quote, e.How, e.AlsoConsidered, e.Issue.Title, e.Issue.System}, "\n"))
	for _, word := range strings.Fields(strings.ToLower(f.Query)) {
		if !strings.Contains(hay, word) {
			return false
		}
	}
	return true
}

// buildDecisionsWb lays out the log from the index's entries (newest
// first): the counts over every decision, the rows that pass f.
func buildDecisionsWb(entries []*tracker.DecisionEntry, prefix string, f decisionsFilter, now time.Time) DecisionsWbData {
	d := DecisionsWbData{Total: len(entries), ClearURL: prefix + "/decisions"}
	var active, deferred, replaced, stale, cited int
	systems := map[string]int{}
	for _, e := range entries {
		switch e.State {
		case tracker.DecisionActive:
			active++
		case tracker.DecisionDeferred:
			deferred++
		case tracker.DecisionStale:
			stale++
		}
		if e.ReplacedBy != nil {
			replaced++
		}
		if len(e.CitedOpen)+len(e.CitedClosed) > 0 {
			cited++
		}
		if e.Issue.System != "" {
			systems[e.Issue.System]++
		}
	}

	d.Count = WbStat{Value: fmt.Sprint(len(entries)), Label: "decisions"}
	switch {
	case len(entries) == 0:
	case active == len(entries):
		d.Count.Label += " · all active"
	default:
		d.Count.Label += fmt.Sprintf(" · %d active", active)
	}
	d.Summary = WbSummaryBox{Text: fmt.Sprintf("%d superseded · %d stale citations", replaced, stale), OK: stale == 0, Key: "decisions"}

	d.Search = WbSearchBar{Action: prefix + "/decisions", Name: "q", Value: f.Query, Placeholder: "e.g. pantry, limit, label", Key: "decisions"}
	for _, k := range []struct{ name, val string }{{"who", f.Who}, {"system", f.System}, {"state", f.State}} {
		if k.val != "" {
			d.Search.Keep = append(d.Search.Keep, WbHiddenField{Name: k.name, Value: k.val})
		}
	}
	for _, p := range []struct{ who, label, tone string }{
		{"", "All", ""},
		{decisionsWhoWords, "With your words", ""},
		{decisionsWhoAlone, "Without your words · to confirm", "you"},
	} {
		g := f
		g.Who = p.who
		id := p.who
		if id == "" {
			id = "all"
		}
		d.Search.Filters = append(d.Search.Filters, WbFilterPill{Label: p.label, URL: g.url(prefix), Tone: p.tone, On: f.Who == p.who, Key: "who_" + id})
	}
	// State: set one, or press it again to clear.
	for _, st := range []struct {
		key, label string
		n          int
	}{{tracker.DecisionActive, "Active", active}, {tracker.DecisionDeferred, "Deferred", deferred}, {tracker.DecisionReplaced, "Superseded", replaced}, {tracker.DecisionStale, "Stale citations", stale}} {
		g := f
		on := f.State == st.key
		g.State = st.key
		if on {
			g.State = ""
		}
		d.Search.Filters = append(d.Search.Filters, WbFilterPill{Label: fmt.Sprintf("%s · %d", st.label, st.n), URL: g.url(prefix), On: on, Key: "state_" + st.key})
	}
	if f.System != "" {
		g := f
		g.System = ""
		d.Search.Filters = append(d.Search.Filters, WbFilterPill{Label: "System: " + f.System, URL: g.url(prefix), Remove: true, Key: "clear_system"})
	}
	// A state the pills don't name (an old link) still gets a way out.
	if f.State != "" && !knownDecisionState(f.State) {
		g := f
		g.State = ""
		d.Search.Filters = append(d.Search.Filters, WbFilterPill{Label: "State: " + f.State, URL: g.url(prefix), Remove: true, Key: "clear_state"})
	}

	d.Days = decisionsDays(entries, prefix, f, now)
	for i := range d.Days {
		if d.Days[i].Fold != nil {
			d.OpenAllURL = f.openURL(prefix, decisionsOpenAll)
		}
	}
	d.NoMatch = len(entries) > 0 && len(d.Days) == 0

	d.BySystem = WbBars{Title: "By system", Empty: "No decision sits in an issue with a system yet.", Key: "decisions_by_system"}
	maxN := 0
	for name, n := range systems {
		g := f
		g.System = name
		d.BySystem.Rows = append(d.BySystem.Rows, WbCountBar{Label: name, Count: n, URL: g.url(prefix), On: strings.EqualFold(name, f.System)})
		maxN = max(maxN, n)
	}
	sort.Slice(d.BySystem.Rows, func(i, j int) bool {
		a, b := d.BySystem.Rows[i], d.BySystem.Rows[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Label < b.Label
	})
	for i := range d.BySystem.Rows {
		d.BySystem.Rows[i].Pct = d.BySystem.Rows[i].Count * 100 / maxN
	}

	citedValue := "none yet"
	if cited > 0 {
		citedValue = plural(cited, "decision", "decisions")
	}
	staleTone := "green"
	if stale > 0 {
		staleTone = "red"
	}
	d.Hygiene = WbNumbers{Title: "Log hygiene", Rows: []WbFact{
		{Label: "Active", Value: fmt.Sprint(active)},
		{Label: "Deferred", Value: fmt.Sprint(deferred)},
		{Label: "Superseded", Value: fmt.Sprint(replaced)},
		{Label: "Stale citations", Value: fmt.Sprint(stale), Tone: staleTone},
		{Label: "Cited by other issues", Value: citedValue},
	}}
	example := "a D-n"
	if len(entries) > 0 {
		example = entries[0].ID
	}
	d.HygieneTip = "A decision nobody cites is easy to lose. When an agent cites " + example + " in a new issue, the log shows it still holds the code in line."
	d.Add = WbCommandCard{Title: "Add a decision", Text: "Tell the CEO in chat, or an agent records it itself. Cite one from another issue as <slug>#D-n; replace one with issue-cli decide <slug> --replaces <slug>#D-n --text \"…\".", Command: "issue-cli decide <slug> --text \"…\"", Key: "decide"}
	return d
}

// decisionsDays is the entries that pass f, by day and then by issue in
// order of first appearance. Cards are drawn newest first up to
// decisionsDrawMax decisions; the rest of each day is its fold, whole days
// open ones excepted. Opening a day doesn't change what the others draw.
func decisionsDays(entries []*tracker.DecisionEntry, prefix string, f decisionsFilter, now time.Time) []WbDecisionDay {
	type card struct{ entries []*tracker.DecisionEntry }
	type dayCards struct {
		key   string
		date  time.Time
		cards []*card
		of    map[string]*card
	}
	var groups []*dayCards
	for _, e := range entries {
		if !f.match(e, now) {
			continue
		}
		key := e.Date.Format(decisionsDayKey)
		if len(groups) == 0 || groups[len(groups)-1].key != key {
			groups = append(groups, &dayCards{key: key, date: e.Date, of: map[string]*card{}})
		}
		g := groups[len(groups)-1]
		c := g.of[e.Slug]
		if c == nil {
			c = &card{}
			g.of[e.Slug] = c
			g.cards = append(g.cards, c)
		}
		c.entries = append(c.entries, e)
	}

	// Only days the log has stay in the links.
	var opened []string
	for _, g := range groups {
		if slices.Contains(f.Open, g.key) {
			opened = append(opened, g.key)
		}
	}

	var days []WbDecisionDay
	drawn := 0
	for _, g := range groups {
		day := WbDecisionDay{Label: decisionsDayLabel(g.date, now), Key: g.key}
		fold := WbDecisionFold{Key: g.key, Label: day.Label}
		for _, c := range g.cards {
			first := drawn < decisionsDrawMax
			if first {
				drawn += len(c.entries)
			}
			if first || f.opens(g.key) {
				if f.Part == "" || f.Part == g.key {
					day.Threads = append(day.Threads, decisionsThread(c.entries, prefix, f, now))
				}
				continue
			}
			fold.Issues++
			fold.Decisions += len(c.entries)
			for _, e := range c.entries {
				if decisionWaits(e, now) {
					fold.Waiting++
				}
			}
		}
		if fold.Issues > 0 {
			open := append(slices.Clone(opened), g.key)
			slices.Sort(open)
			fold.URL = f.openURL(prefix, open...) + "#day-" + g.key
			fold.PartURL = f.partURL(prefix, g.key)
			fold.Rest = len(day.Threads) > 0
			day.Fold = &fold
		}
		if f.Part == "" || f.Part == g.key {
			days = append(days, day)
		}
	}
	return days
}

// decisionsThread is one issue's decisions on a day.
func decisionsThread(entries []*tracker.DecisionEntry, prefix string, f decisionsFilter, now time.Time) WbDecisionThread {
	e := entries[0]
	th := WbDecisionThread{Title: e.Issue.Title, Slug: e.Slug, URL: prefix + "/issue/" + e.Slug, System: e.Issue.System, Status: e.Issue.Status}
	if th.Title == "" {
		th.Title = e.Slug
	}
	if th.System != "" {
		g := f
		g.System = th.System
		th.SystemURL = g.url(prefix)
	}
	for _, e := range entries {
		th.Rows = append(th.Rows, decisionsRow(e, prefix, now))
	}
	return th
}

// decisionWaits reports whether a decision asks for the owner's words: only
// one still in force does.
func decisionWaits(e *tracker.DecisionEntry, now time.Time) bool {
	return e.ActiveOn(now) && tracker.NeedsOwnerWords(e.Decision)
}

// knownDecisionState reports whether a state has its own filter pill.
func knownDecisionState(st string) bool {
	switch st {
	case tracker.DecisionActive, tracker.DecisionDeferred, tracker.DecisionReplaced, tracker.DecisionStale:
		return true
	}
	return false
}

// decisionsRow is one entry as a row of the log.
func decisionsRow(e *tracker.DecisionEntry, prefix string, now time.Time) WbDecisionRow {
	row := WbDecisionRow{ID: e.ID, Ref: e.Ref, Text: boldOnly(e.Text), Quote: e.Quote, Also: e.AlsoConsidered, Slug: e.Slug}
	row.By, row.ByTone = decisionsBy(e.How)
	row.YOLO = yoloDecision(e.How)
	cites := append(append([]*tracker.Issue(nil), e.CitedOpen...), e.CitedClosed...)
	for i, c := range cites {
		if i == decisionsCitedMax {
			row.CitedMore = len(cites) - decisionsCitedMax
			break
		}
		label := c.Slug
		if c.Status != "" {
			label += " (" + c.Status + ")"
		}
		row.Cited = append(row.Cited, WbLink{Label: label, URL: prefix + "/issue/" + c.Slug})
	}
	row.CitedOpen = len(e.CitedOpen)
	for _, ref := range e.Replaces {
		slug, id, _ := strings.Cut(ref, "#")
		label := ref
		if slug == e.Slug {
			label = id
		}
		row.RefersTo = append(row.RefersTo, WbLink{Label: label, URL: prefix + "/issue/" + slug})
	}
	if r := e.ReplacedBy; r != nil {
		label := r.Ref
		if r.Slug == e.Slug {
			label = r.ID
		}
		row.ReplacedBy = &WbLink{Label: label, URL: prefix + "/issue/" + r.Slug}
		if !r.Date.IsZero() {
			row.ReplacedOn = r.Date.Format("2006-01-02")
		}
	}
	switch e.State {
	case tracker.DecisionActive:
		row.State = WbChip{Tone: "green", Text: "active"}
	case tracker.DecisionDeferred:
		row.State = WbChip{Tone: "idle", Text: "deferred"}
	case tracker.DecisionReplaced:
		row.State, row.Faded = WbChip{Tone: "idle", Text: "superseded"}, true
	case tracker.DecisionStale:
		row.State, row.Stale = WbChip{Tone: "red", Text: "superseded · still cited"}, true
	}
	row.Hard = e.Hard
	if sc := e.ScopeOrDefault(); sc != tracker.ScopeIssue {
		row.Scope = sc
	}
	if e.ActiveOn(now) && !e.Hard && !tracker.NeedsOwnerWords(e.Decision) {
		row.MakeHardURL = decisionConfirmURL(prefix, e.Slug, e.ID)
	}
	if decisionWaits(e, now) {
		row.Confirm = &WbConfirm{
			ConfirmURL:   decisionConfirmURL(prefix, e.Slug, e.ID),
			Provisional:  e.Quote != "",
			QuestionText: fmt.Sprintf("I question %s (%q): ", e.Ref, e.Text),
		}
	}
	return row
}

// decisionsBy is who recorded a decision, from its how: the CEO in its chat
// ("lead chat" in older records), an agent, or the how as written.
func decisionsBy(how string) (string, string) {
	low := strings.ToLower(how)
	switch {
	case strings.Contains(low, "ceo chat"), strings.Contains(low, "lead chat"):
		return "CEO chat", "ceo"
	case low == "" || strings.Contains(low, "agent"):
		return "agent", "agent"
	case yoloDecision(how):
		return "agent in YOLO", "agent"
	}
	return how, "other"
}

// decisionsDayLabel is a day of the log: "Thu 29 Oct", with the year when
// it is not this one.
func decisionsDayLabel(t, now time.Time) string {
	if t.Year() == now.Year() {
		return t.Format("Mon 2 Jan")
	}
	return t.Format("Mon 2 Jan 2006")
}
