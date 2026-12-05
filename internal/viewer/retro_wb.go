package viewer

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/kacperwerema/dark-factory/internal/retro"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The hall's Retro page (L2, "Retro · sorting room"): the notes agents leave
// in retros/ after an issue, taken apart into findings and sent where they
// change something for good. The view models of its components live here,
// their templates in templates/_workshop_retro.html and their styles in the
// "L2: retro" block of static/workshop-retro.css; templates/retro_wb.html composes
// them.
//
// Findings are derived, not stored: the retrospective an agent writes
// (issue-cli retrospective, briefed in internal/tracker/dispatch.go) has four
// labelled lines — Base workflow, Subsystem workflow for <system>, Missing
// system-specific instructions, Tooling/workflow friction — and each labelled
// line (split further at "(1) … (2) …") is one finding. A note without those
// labels has no findings and is shown as unsorted. Where a finding goes
// follows its label; nothing on disk records that a finding was sent, so a
// finding counts as distributed only when the data says so (the retro is
// processed, or a bug report under bugs/ names its issue) — sends from this
// page are marked in the browser only.

// RetroWbPage is the page.
type RetroWbPage struct {
	Header    WbHeader
	Project   string
	Prefix    string
	Presort   WbRetroPresort
	Loop      WbRetroLoop
	ToSort    WbRetroList
	Processed WbRetroList
	// Selected is the retro in the middle; nil when the project has none.
	Selected *WbRetroView
	Bins     []WbRetroBin
	Pattern  *WbRetroPattern
	// Empty explains a page without retros.
	Empty string
	// Bugs is the Bugs view (?view=bugs): the tool bug reports linked to
	// this project's issues. nil on the sorting room.
	Bugs *WbRetroBugs
	// View switches between the sorting room and the Bugs view.
	View WbSegLinks
}

// WbRetroBugs is the Bugs view: counts, a status filter, one card per bug
// report.
type WbRetroBugs struct {
	Open, Closed int
	Filters      []WbFilterPill
	Cards        []WbRetroBug
	Empty        string
}

// WbRetroBug is one tool bug report and its status buttons (POST
// retros/bug/<file>/status).
type WbRetroBug struct {
	FileName, IssueSlug, IssueURL string
	Tool, When, Description       string
	Status, StatusText, Tone      string
	StatusURL                     string
}

// WbRetroPresort is "Let an agent pre-sort": the Claude | Codex choice and
// the button that dispatches the review agent (POST retros/review).
type WbRetroPresort struct {
	URL, Session, AttachCmd string
	Live                    bool
	Agents                  []string
}

// WbRetroLoop is the loop strip: Done → Retro · N open → bins → Idea on the
// line, and the counters on its right.
type WbRetroLoop struct {
	DoneURL, LineURL string
	Open             int
	Steps            []WbRetroLoopStep
	Processed        int
	LinkedBugs       int
}

// WbRetroLoopStep is one bin on the loop strip.
type WbRetroLoopStep struct {
	Label, URL string
}

// WbRetroList is a column of retros in the left panel.
type WbRetroList struct {
	Key, Title string
	Count      int
	Items      []WbRetroItem
	// More counts the retros past the list; MoreURL shows them all.
	More    int
	MoreURL string
	Empty   string
	// The show-all view (?all=1) pages the list, retroPageSize at a time:
	// Range is "31–60 of 535", NewerURL and OlderURL the pages either side
	// (empty on the first and the last).
	Range              string
	NewerURL, OlderURL string
}

// WbRetroItem is one retro in a list.
type WbRetroItem struct {
	Title, System, Date, URL string
	Findings                 int
	Selected                 bool
}

// WbRetroView is the selected retro.
type WbRetroView struct {
	FileName, Path       string
	Title, System        string
	IssueStatus          string
	When                 string
	IssueURL             string
	Processed            bool
	StatusURL            string
	BodyHTML             string
	Findings             []WbRetroFinding
	Progress             WbRetroProgress
	Unsorted             bool
	CEOLive              bool
	CEOSession, CEOSpawn string
}

// WbRetroProgress is the "Distributed k/n" box and the close/reopen action.
type WbRetroProgress struct {
	Done, Total int
	Segs        []bool
	Processed   bool
	StatusURL   string
	// Key is the retro's file name: the page marks sends from this browser
	// under it.
	Key string
}

// WbRetroFinding is one finding: its kind, what it says and where it goes.
type WbRetroFinding struct {
	Index      int
	Kind, Tone string
	Title      string
	Text       string
	Send       WbRetroSend
}

// WbRetroSend is a finding's "Send to" box: the target and the action — a
// message to the CEO (POST lead/send) — or the state the data shows.
type WbRetroSend struct {
	Bin, Dest string
	CTA       string
	Message   string
	SendURL   string
	Session   string
	Live      bool
	Done      bool
	DoneLabel string
	Key       string
	Index     int
}

// WbRetroBin is a bin on the right: how many findings of this retro go
// there and how many are distributed.
type WbRetroBin struct {
	Key, Title, Sub, URL, Color string
	Done, Total                 int
}

// WbRetroPattern is "A pattern that comes back": a term from this retro that
// other issues' retros mention too.
type WbRetroPattern struct {
	Term       string
	Issues     int
	Example    string
	ExampleURL string
}

const (
	retroListMax = 8
	// retroPageSize is how many retros a list shows per page in the
	// show-all view.
	retroPageSize = 30
	// retroPatternMin is how many other issues' retros must mention a term
	// before it is called a pattern.
	retroPatternMin = 3
)

// retroBins are the bins in the order the page shows them.
var retroBins = []struct{ Key, Title, Sub, Color string }{
	{"docs", "Docs", "system instructions", "#E9D7B5"},
	{"decisions", "Decisions", "a decision to confirm", "#7FD1BF"},
	{"workflow", "Workflow", "a proposed update", "#C5CCD7"},
	{"bugs", "Bugs", "report-bug", "#F8CDD2"},
}

// retroTitleText splits a finding into a title (its first sentence) and the
// rest; a long first sentence is cut and the whole kept as the text.
func retroTitleText(s string) (string, string) {
	s = strings.TrimSpace(s)
	cut := -1
	for _, sep := range []string{". ", "; ", "! ", "? "} {
		if i := strings.Index(s, sep); i > 0 && (cut < 0 || i < cut) {
			cut = i
		}
	}
	title, rest := s, ""
	if cut > 0 {
		title, rest = s[:cut+1], strings.TrimSpace(s[cut+2:])
		title = strings.TrimSuffix(title, ";")
	}
	if utf8.RuneCountInString(title) > 120 {
		t := string([]rune(title)[:100])
		if i := strings.LastIndex(t, " "); i > 60 {
			t = t[:i]
		}
		return retroCap(strings.TrimRight(t, " ,;:") + "…"), "…" + strings.TrimSpace(s[len(t):])
	}
	return retroCap(title), rest
}

// retroFindings derives the findings of one retro.
func retroFindings(r *RetroEntry, filedBug string, ceo WbMessageBox) []WbRetroFinding {
	var out []WbRetroFinding
	system := r.System
	for _, sec := range retro.Sections(r.BodyRaw) {
		if retro.None(sec.Text) {
			continue
		}
		var kind, tone, bin, dest, cta, ask string
		switch {
		case sec.Label == "base workflow":
			kind, tone, bin = "Workflow", "ink", "workflow"
			dest, cta = "Workflow: the base workflow", "Propose an update"
			ask = "Propose an update to the base workflow in workflow.yaml for it; show me the change before applying it."
		case strings.HasPrefix(sec.Label, "subsystem workflow"):
			sys := sec.System
			if sys == "" {
				sys = system
			}
			kind, tone, bin = "System "+orDash(sys), "sys", "workflow"
			dest, cta = "Workflow: "+orDash(sys)+"'s workflow", "Propose an update"
			ask = "Propose an update to the " + orDash(sys) + " system's workflow in workflow.yaml for it; show me the change before applying it."
		case sec.Label == "missing system-specific instructions":
			kind, tone, bin = "System "+orDash(system), "sys", "docs"
			if system == "" {
				kind = "Instructions"
			}
			dest, cta = "Docs: "+orDash(system)+" instructions", "Add to docs"
			ask = "Add it to the docs (the " + orDash(system) + " system's instructions) so the next agent has it."
		default:
			kind, tone, bin = "Tools", "tool", "bugs"
			dest, cta = "Bugs: report-bug", "File a bug report"
			ask = "File it as a tool bug with report-bug, unless it is already filed."
		}
		for _, item := range retro.Items(sec.Text) {
			title, text := retroTitleText(item)
			i := len(out)
			f := WbRetroFinding{Index: i, Kind: kind, Tone: tone, Title: title, Text: text}
			f.Send = WbRetroSend{Bin: bin, Dest: dest, CTA: cta, SendURL: ceo.SendURL, Session: ceo.Session, Live: ceo.Live,
				Key: r.FileName, Index: i,
				Message: fmt.Sprintf("From retro retros/%s (issue %s): %s — %s", r.FileName, orDash(r.IssueSlug), oneLine(item), ask)}
			switch {
			case normalizeRetroReviewStatus(r.ReviewStatus) == "processed":
				f.Send.Done, f.Send.DoneLabel = true, "processed with the retro"
			case bin == "bugs" && filedBug != "":
				f.Send.Done, f.Send.DoneLabel = true, "filed · bugs/"+filedBug
			}
			out = append(out, f)
		}
	}
	return out
}

// retroCap capitalises a title's first letter unless its first word is
// code (check-script, packages/web, prove).
func retroCap(s string) string {
	first, _, _ := strings.Cut(s, " ")
	if strings.ContainsAny(first, "-/._`") {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return s
	}
	return string(unicode.ToUpper(r)) + s[n:]
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// retroTime is when the retro was written: its Date line, else the file's
// time.
func retroTime(r *RetroEntry) time.Time {
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(r.Date)); err == nil {
		return t.Local()
	}
	return r.ModTime
}

func retroTitle(r *RetroEntry) string {
	if strings.TrimSpace(r.IssueTitle) != "" {
		return r.IssueTitle
	}
	return strings.TrimSuffix(r.FileName, ".md")
}

// retroPattern finds the term of the selected retro that the retros of the
// most other issues mention, if at least retroPatternMin do.
func retroPattern(sel *RetroEntry, all []*RetroEntry, stop map[string]bool, link func(*RetroEntry) string) *WbRetroPattern {
	var best *WbRetroPattern
	for _, term := range retro.Terms(retro.SectionsText(sel.BodyRaw), stop) {
		lt := strings.ToLower(term)
		issues := map[string]bool{}
		var example *RetroEntry
		for _, r := range all {
			if r == sel || r.IssueSlug == sel.IssueSlug {
				continue
			}
			if strings.Contains(r.lowerSections(), lt) {
				key := r.IssueSlug
				if key == "" {
					key = r.FileName
				}
				issues[key] = true
				if example == nil {
					example = r
				}
			}
		}
		if len(issues) >= retroPatternMin && (best == nil || len(issues) > best.Issues) {
			best = &WbRetroPattern{Term: term, Issues: len(issues), Example: retroTitle(example), ExampleURL: link(example)}
		}
	}
	return best
}

type retroWbIn struct {
	Proj     *tracker.Project
	Prefix   string
	Header   WbHeader
	Retros   []*RetroEntry
	Bugs     []*ToolBugReportView
	CEO      WbMessageBox
	Selected string
	All      bool
	// Pages are the show-all view's page of each list (to_sort_page,
	// processed_page; 1-based, clamped), keyed by the list's Key.
	Pages      map[string]string
	Presort    WbRetroPresort
	StatusStop []string
	// View is "bugs" for the Bugs view; BugStatus its filter (open by
	// default; "all" shows every report).
	View, BugStatus string
}

// buildRetroWb builds the page from the retros (newest first) and the
// related bug reports.
func buildRetroWb(in retroWbIn) *RetroWbPage {
	prefix := in.Prefix
	nav := retroWbNav{in: &in, base: prefix + "/retros"}
	p := &RetroWbPage{Header: in.Header, Project: in.Proj.Name, Prefix: prefix, Presort: in.Presort}

	open, done := splitRetrosByReview(in.Retros)
	bugFor := map[string]string{}
	for _, b := range in.Bugs {
		if _, ok := bugFor[b.IssueSlug]; !ok && b.IssueSlug != "" {
			bugFor[b.IssueSlug] = b.FileName
		}
	}
	retroWbChrome(p, in, nav.base, len(open), len(done))

	sel := selectedRetro(in.Retros, in.Selected, open, done)
	lists := retroWbLists{nav: nav, sel: sel, ceo: in.CEO, findings: map[string]int{}}
	p.ToSort = lists.list("to_sort", "To sort", open, "Nothing to sort: every retro is processed.")
	p.Processed = lists.list("processed", "Processed", done, "")

	if sel == nil {
		p.Empty = "No retros yet. After every issue the agent writes one with issue-cli retrospective <slug> --body \"…\"; it lands in retros/ and shows up here."
		for _, b := range retroBins {
			p.Bins = append(p.Bins, WbRetroBin{Key: b.Key, Title: b.Title, Sub: b.Sub, Color: b.Color, URL: binURL(b.Key, p.Loop)})
		}
		return p
	}

	p.Selected = retroSelectedView(sel, prefix, nav.base, bugFor[sel.IssueSlug], in.CEO)
	p.Bins = retroSelectedBins(sel, p.Selected.Findings, p.Loop)

	stop := map[string]bool{"issue-cli": true}
	for _, s := range in.StatusStop {
		stop[strings.ToLower(strings.ReplaceAll(s, " ", "-"))] = true
	}
	p.Pattern = retroPattern(sel, in.Retros, stop, nav.link)
	return p
}

// retroWbNav builds the sorting room's links: base is the page's path.
type retroWbNav struct {
	in   *retroWbIn
	base string
}

// pageOf is a list's page in the show-all view, clamped to 1..pages.
func (n retroWbNav) pageOf(key string, count int) int {
	last := max(1, (count+retroPageSize-1)/retroPageSize)
	p, err := strconv.Atoi(n.in.Pages[key])
	if err != nil || p < 1 {
		return 1
	}
	return min(p, last)
}

// query is the show-all view's state: all=1 and each list's page, with
// the page of key set to page (0 leaves them as they are).
func (n retroWbNav) query(retroFile, key string, page int) url.Values {
	q := url.Values{}
	if retroFile != "" {
		q.Set("retro", retroFile)
	}
	if !n.in.All && page == 0 {
		return q
	}
	q.Set("all", "1")
	for k, v := range n.in.Pages {
		if v != "" && v != "1" {
			q.Set(k+"_page", v)
		}
	}
	if key != "" {
		if page > 1 {
			q.Set(key+"_page", strconv.Itoa(page))
		} else {
			q.Del(key + "_page")
		}
	}
	return q
}

// link is a retro's link, keeping the show-all view's state.
func (n retroWbNav) link(r *RetroEntry) string {
	return n.base + "?" + n.query(r.FileName, "", 0).Encode()
}

// splitRetrosByReview splits the retros into those still to sort and the
// processed ones, keeping their order.
func splitRetrosByReview(retros []*RetroEntry) (open, done []*RetroEntry) {
	for _, r := range retros {
		if normalizeRetroReviewStatus(r.ReviewStatus) == "processed" {
			done = append(done, r)
		} else {
			open = append(open, r)
		}
	}
	return open, done
}

// retroWbChrome fills the page's loop strip, its view switch and, in the
// Bugs view, the bug list.
func retroWbChrome(p *RetroWbPage, in retroWbIn, base string, open, done int) {
	prefix := in.Prefix
	p.Loop = WbRetroLoop{DoneURL: prefix + "/hall", LineURL: prefix + "/hall", Open: open, Processed: done, LinkedBugs: len(in.Bugs),
		Steps: []WbRetroLoopStep{{"Docs", prefix + "/docs"}, {"Decisions", prefix + "/decisions"}, {"Workflow", prefix + "/updates"}, {"Bugs", base + "?view=bugs"}}}
	p.View = WbSegLinks{Label: "View", Name: "retro_view", Items: []statsOption{
		{Key: "room", Label: "Sorting room", Href: base, On: in.View != "bugs"},
		{Key: "bugs", Label: fmt.Sprintf("Bugs · %d", len(in.Bugs)), Href: base + "?view=bugs", On: in.View == "bugs"}}}
	if in.View == "bugs" {
		p.Bugs = retroBugs(in.Bugs, prefix, in.BugStatus)
	}
}

// selectedRetro is the selected retro: the one asked for, else the newest
// to sort, else the newest processed.
func selectedRetro(retros []*RetroEntry, want string, open, done []*RetroEntry) *RetroEntry {
	var sel *RetroEntry
	for _, r := range retros {
		if r.FileName == want {
			sel = r
		}
	}
	if sel == nil && len(open) > 0 {
		sel = open[0]
	}
	if sel == nil && len(done) > 0 {
		sel = done[0]
	}
	return sel
}

// retroWbLists builds the To sort and Processed lists; findings caches
// each retro's finding count.
type retroWbLists struct {
	nav      retroWbNav
	sel      *RetroEntry
	ceo      WbMessageBox
	findings map[string]int
}

func (ls retroWbLists) countOf(r *RetroEntry) int {
	n, ok := ls.findings[r.FileName]
	if !ok {
		n = len(retroFindings(r, "", ls.ceo))
		ls.findings[r.FileName] = n
	}
	return n
}

func (ls retroWbLists) list(key, title string, rs []*RetroEntry, empty string) WbRetroList {
	in, base := ls.nav.in, ls.nav.base
	l := WbRetroList{Key: key, Title: title, Count: len(rs), Empty: empty}
	shown := rs
	selFile := ""
	if ls.sel != nil {
		selFile = ls.sel.FileName
	}
	switch {
	case !in.All && len(shown) > retroListMax:
		shown = shown[:retroListMax]
		l.More = len(rs) - retroListMax
		l.MoreURL = base + "?" + url.Values{"all": {"1"}, "retro": {selFile}}.Encode()
		if selFile == "" {
			l.MoreURL = base + "?all=1"
		}
	case in.All && len(rs) > retroPageSize:
		page := ls.nav.pageOf(key, len(rs))
		from, to := (page-1)*retroPageSize, min(page*retroPageSize, len(rs))
		shown = rs[from:to]
		l.Range = fmt.Sprintf("%d–%d of %d", from+1, to, len(rs))
		if page > 1 {
			l.NewerURL = base + "?" + ls.nav.query(selFile, key, page-1).Encode()
		}
		if to < len(rs) {
			l.OlderURL = base + "?" + ls.nav.query(selFile, key, page+1).Encode()
		}
	}
	for _, r := range shown {
		l.Items = append(l.Items, WbRetroItem{Title: retroTitle(r), System: r.System, Date: retroTime(r).Format("2 Jan"),
			URL: ls.nav.link(r), Findings: ls.countOf(r), Selected: r == ls.sel})
	}
	return l
}

// retroSelectedView is the selected retro's reading pane with its
// findings and progress; bug is the bug report filed for its issue.
func retroSelectedView(sel *RetroEntry, prefix, base, bug string, ceo WbMessageBox) *WbRetroView {
	v := &WbRetroView{FileName: sel.FileName, Path: "retros/" + sel.FileName, Title: retroTitle(sel), System: sel.System,
		IssueStatus: sel.Status, When: retroTime(sel).Format("Mon 2 Jan, 15:04"), BodyHTML: sel.BodyHTML,
		Processed: normalizeRetroReviewStatus(sel.ReviewStatus) == "processed",
		StatusURL: base + "/retro/" + url.PathEscape(sel.FileName) + "/status",
		CEOLive:   ceo.Live, CEOSession: ceo.Session, CEOSpawn: ceo.SpawnURL}
	if sel.IssueSlug != "" {
		v.IssueURL = prefix + "/issue/" + sel.IssueSlug
	}
	v.Findings = retroFindings(sel, bug, ceo)
	v.Unsorted = len(v.Findings) == 0
	v.Progress = WbRetroProgress{Total: len(v.Findings), Processed: v.Processed, StatusURL: v.StatusURL, Key: sel.FileName}
	for _, f := range v.Findings {
		v.Progress.Segs = append(v.Progress.Segs, f.Send.Done)
		if f.Send.Done {
			v.Progress.Done++
		}
	}
	return v
}

// retroSelectedBins are the bins with the selected retro's findings
// counted into each.
func retroSelectedBins(sel *RetroEntry, findings []WbRetroFinding, loop WbRetroLoop) []WbRetroBin {
	var bins []WbRetroBin
	for _, b := range retroBins {
		bin := WbRetroBin{Key: b.Key, Title: b.Title, Sub: b.Sub, Color: b.Color, URL: binURL(b.Key, loop)}
		for _, f := range findings {
			if f.Send.Bin == b.Key {
				bin.Total++
				if f.Send.Done {
					bin.Done++
				}
			}
		}
		if b.Key == "decisions" {
			bin.Sub = "no line of the retro note asks for a decision"
		}
		if b.Key == "docs" && sel.System != "" {
			bin.Sub = sel.System + " instructions"
		}
		bins = append(bins, bin)
	}
	return bins
}

// retroBugs is the Bugs view over the related tool bug reports.
func retroBugs(bugs []*ToolBugReportView, prefix, want string) *WbRetroBugs {
	base := prefix + "/retros"
	filter := "open"
	if strings.EqualFold(strings.TrimSpace(want), "all") {
		filter = "all"
	} else if want != "" {
		filter = normalizeBugStatus(want)
	}
	counts := countBugsByStatus(bugs)
	v := &WbRetroBugs{Open: counts["open"], Closed: counts["fixed"] + counts["wontfix"]}
	for _, f := range []struct{ key, label, tone string }{{"open", "Open", "red"}, {"fixed", "Fixed", ""}, {"wontfix", "Won't fix", ""}, {"all", "All", ""}} {
		q := url.Values{"view": {"bugs"}, "bug_status": {f.key}}
		label := f.label
		if f.key != "all" {
			label = fmt.Sprintf("%s · %d", f.label, counts[f.key])
		}
		v.Filters = append(v.Filters, WbFilterPill{Label: label, URL: base + "?" + q.Encode(), On: filter == f.key, Key: "bugs_" + f.key})
	}
	for _, b := range bugs {
		st := normalizeBugStatus(b.Status)
		if filter != "all" && st != filter {
			continue
		}
		c := WbRetroBug{FileName: b.FileName, IssueSlug: b.IssueSlug, Tool: b.Tool, When: b.Timestamp, Description: strings.TrimSpace(b.Description),
			Status: st, StatusText: bugStatusWords(st), Tone: "idle", StatusURL: base + "/bug/" + url.PathEscape(b.FileName) + "/status"}
		if st == "open" {
			c.Tone = "red"
		} else if st == "fixed" {
			c.Tone = "green"
		}
		if b.IssueSlug != "" {
			c.IssueURL = prefix + "/issue/" + b.IssueSlug
		}
		v.Cards = append(v.Cards, c)
	}
	switch {
	case len(bugs) == 0:
		v.Empty = "No tool bug reports name this project's issues. A worker files one with issue-cli report-bug \"…\"; it lands under bugs/ and shows here."
	case len(v.Cards) == 0:
		v.Empty = "No bug report with this status."
	}
	return v
}

// bugStatusWords names a bug report's status as the buttons do.
func bugStatusWords(st string) string {
	switch st {
	case "fixed":
		return "fixed"
	case "wontfix":
		return "won't fix"
	}
	return "open"
}

func binURL(key string, loop WbRetroLoop) string {
	for _, s := range loop.Steps {
		if strings.EqualFold(s.Label, key) {
			return s.URL
		}
	}
	return ""
}

// handleRetroWb serves GET /p/<project>/retros, the Retro page.
func (s *Server) handleRetroWb(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string, retros []*RetroEntry, bugs []*ToolBugReportView) {
	now := time.Now()
	company := s.buildCompany(proj, prefix, now)
	lot := company.Lot
	h := WbHeader{WaitingURL: prefix + "/needs-you", Crumbs: wbCrumbs(2, proj.Name, prefix+"/company"), Working: lot.Working, Idle: lot.Idle, AgentWait: lot.AgentWait, OwnerWait: lot.You,
		DoneWeek: lot.DoneWeek, Waiting: company.Waiting, HideDone: true, Tabs: wbHallTabs(prefix, "retro")}
	h.Crumbs[1].Color = lot.Color
	h.YOLO = headerYOLO(lot.YOLO, prefix)
	h.Crumbs[2] = WbCrumb{Label: "Product hall", URL: prefix + "/hall", Color: companyProductColor}
	if c := wbCIChip(lot.CI, lot.CILine); c != nil {
		h.Chips = append(h.Chips, *c)
	}
	session := tmuxSessionName(proj.Slug + "-retros-review")
	var statuses []string
	if wf := proj.LoadWorkflow(); wf != nil {
		for _, st := range wf.Statuses {
			statuses = append(statuses, st.Name)
		}
	}
	sort.Strings(statuses)
	q := r.URL.Query()
	page := buildRetroWb(retroWbIn{Proj: proj, Prefix: prefix, Header: h, Retros: retros, Bugs: bugs, CEO: company.Message,
		Selected: q.Get("retro"), All: q.Get("all") != "", Pages: map[string]string{"to_sort": q.Get("to_sort_page"), "processed": q.Get("processed_page")}, StatusStop: statuses, View: q.Get("view"), BugStatus: q.Get("bug_status"),
		Presort: WbRetroPresort{URL: prefix + "/retros/review", Session: session, Live: agentSessionLive(proj, session),
			AttachCmd: agentAttachCmd(proj, session), Agents: []string{"claude", "codex"}}})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "retro_wb.html", page); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
