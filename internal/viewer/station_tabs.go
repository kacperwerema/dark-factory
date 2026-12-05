package viewer

import (
	"html"
	"html/template"
	"net/http"
	"net/url"
	"path/filepath"
	"time"

	"github.com/kacperwerema/dark-factory/internal/proof"
	"github.com/kacperwerema/dark-factory/internal/timeline"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The station's tabs: Station (station.go), Timeline (?tab=timeline: where
// an issue's time went, its life by status) and Evidence (?tab=evidence: is
// it proven). The three share the station's head and the tab strip. Models
// in timeline.go and evidence.go.

// StationHead is what every station tab starts with.
type StationHead struct {
	Header   WbHeader
	Title    WbIssueTitle
	Belt     WbBelt
	Time     WbTimeSplit
	Tabs     []WbStationTab
	IssueURL string
}

// WbStationTab is one tab of the strip. Count is the life's length or the
// proven count; Tone colours it (green, amber or gray).
type WbStationTab struct {
	Key, Label, URL string
	Count, Tone     string
	On              bool
}

// StationTabData is the Timeline or the Evidence tab; the other is nil.
type StationTabData struct {
	StationHead
	Prefix, Slug    string
	TabLabel        string
	Timeline        *Timeline
	TimelineFilters []timelineFilterLink
	EvidenceLabel   EvidenceLabel
	Evidence        *EvidenceTab
}

type timelineFilterLink struct {
	Key, Label, URL string
	On              bool
	Count           int
}

// stationTabKey is the tab GET /issue/<slug> asks for: "timeline" or
// "evidence", else "" (the Station).
func stationTabKey(r *http.Request) string {
	switch q := r.URL.Query().Get("tab"); q {
	case "timeline", "evidence":
		return q
	}
	return ""
}

// stationRead is what the station's tabs read, once.
type stationRead struct {
	wf      *tracker.WorkflowConfig
	targets []string
	// optional are the approvals into an optional status (G64).
	optional []OptionalApproval
	cache    *timeline.Cache
	src      timelineSources
	tl       Timeline
	att      Attention
	wt       string
	footer   *CardAgent
	tab      IssueTab
	report   proof.Report
	root     string
	total    string
}

func (s *Server) handleStationTab(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string, issue *tracker.Issue, issues []*tracker.Issue, tab string) {
	data := s.buildStationTab(proj, prefix, issue, issues, tab, r.URL.Query().Get("show"), time.Now())
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "station_tab.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (s *Server) buildStationTab(p *tracker.Project, prefix string, issue *tracker.Issue, issues []*tracker.Issue, tab, show string, now time.Time) StationTabData {
	rd := s.readStation(p, prefix, issue, issues, "", now)
	d := StationTabData{
		StationHead:   s.stationHead(p, prefix, issue, rd, tab, now),
		Prefix:        prefix,
		Slug:          issue.Slug,
		EvidenceLabel: evidenceLabel(rd.report, rd.wf.ProofRequired(issue)),
	}
	if tab == "evidence" {
		d.TabLabel = "Evidence"
		d.Evidence = loadEvidenceTab(rd.cache, p, prefix, issue, rd.wf, rd.report)
		return d
	}
	d.TabLabel = "Timeline"
	tl := stationTimelineTab(p, issue, rd, show, now)
	d.Timeline = &tl
	base := d.IssueURL + "?tab=timeline"
	for _, f := range timelineFilters {
		u := base
		if f.Key != showAll {
			u += "&show=" + f.Key
		}
		link := timelineFilterLink{Key: f.Key, Label: f.Label, URL: u, On: f.Key == tl.Show}
		if f.Key == showCLI {
			link.Count = tl.Calls
		}
		d.TimelineFilters = append(d.TimelineFilters, link)
	}
	return d
}

// stationTimelineTab is the whole timeline under the chosen filter, with the
// By stage table.
func stationTimelineTab(p *tracker.Project, issue *tracker.Issue, rd stationRead, show string, now time.Time) Timeline {
	src := rd.src
	if src.Prompt == "" && len(src.Calls) > 0 {
		// Dispatched before the prompt was saved: rebuild it as the agent
		// saw it, at the status it started from.
		issueCopy := *issue
		if len(src.Transitions) > 0 {
			issueCopy.Status = src.Transitions[0].From
		}
		src.Prompt = buildAgentPrompt(p, &issueCopy, rd.wf, "", "") + "\n\n(reconstructed: no dispatch-prompt.txt was saved)"
	}
	tl := buildTimeline(src, timelineInput{Status: issue.Status, Now: now, Show: show, WF: rd.wf, OpenGated: len(rd.targets) > 0})
	fillStages(&tl, p, issue, src, now)
	return tl
}

// readStation reads what the station's tabs share: the timeline's sources,
// the owner's attention, the agent's last call, the issue tab's path and the
// proofs.
func (s *Server) readStation(p *tracker.Project, prefix string, issue *tracker.Issue, issues []*tracker.Issue, show string, now time.Time) stationRead {
	wf := p.LoadWorkflowForIssue(issue)
	targets, optional := issueApprovals(wf, issue)
	cache := timeline.NewCache()
	src := loadTimelineSources(cache, p, issue, wf)
	tl := buildTimeline(src, timelineInput{Status: issue.Status, Now: now, Show: show, WF: wf, OpenGated: len(targets) > 0})
	att := ownerAttention(p, issue)
	ca := newCardAgents(p, prefix, now)
	wt, _, _ := resolveWorktree(ca.workDir, issue.Slug, wf)
	call, known := lastCliCall(p.Slug, agentLogPaths(ca.workDir, wt, tracker.AgentSessionName(issue.Slug), issue.Assignee)...)
	footer := ca.footer(wf, issue, att)
	root, mdDir := projectRoot(p), filepath.Dir(issue.FilePath)
	tab := buildIssueTab(issueTabInput{
		Project: p.Slug, Issue: issue, WF: wf, Src: src, TL: tl, Att: att, Targets: targets,
		Parent: tracker.FindIssue(issues, tracker.ParentSlug(issue)), Footer: footer,
		Epic: epicProgress(p, prefix, issue, issues),
		Call: call, Known: known, Now: now, Prefix: prefix,
		ImgSrc: func(path string) string {
			if m := imgSrcRe.FindStringSubmatch(rewriteRelativeImages(`<img src="`+template.HTMLEscapeString(path)+`">`, prefix, mdDir, root)); m != nil {
				return html.UnescapeString(m[2])
			}
			return path
		},
	})
	report := evidenceReportWith(cache, p, issue, src.Comments)
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	}
	return stationRead{wf: wf, targets: targets, optional: optional, cache: cache, src: src, tl: tl, att: att, wt: wt, footer: footer,
		tab: tab, report: report, root: root, total: timelineTotalLabel(p, issue)}
}

// stationHead is the head every tab shows: the header, the title, the belt,
// where the time goes and the tab strip. on is the open tab ("" the Station).
func (s *Server) stationHead(p *tracker.Project, prefix string, issue *tracker.Issue, rd stationRead, on string, now time.Time) StationHead {
	issueURL := prefix + "/issue/" + issue.Slug
	hallURL := prefix + "/hall?agent=" + url.QueryEscape(issue.Slug) + "#agent"
	d := StationHead{IssueURL: issueURL}

	// The header: Map › project › Hall › Station.
	company := s.buildCompany(p, prefix, now)
	lot := company.Lot
	d.Header = WbHeader{WaitingURL: prefix + "/needs-you", Working: lot.Working, Idle: lot.Idle, AgentWait: lot.AgentWait, OwnerWait: lot.You, Waiting: company.Waiting, HideDone: true}
	d.Header.Crumbs = append(wbCrumbs(1, p.Name, prefix+"/company"), WbCrumb{Label: "Station", Current: true})
	d.Header.Crumbs[1] = WbCrumb{Label: p.Name, URL: prefix + "/company", Color: lot.Color}
	d.Header.YOLO = headerYOLO(lot.YOLO, prefix)
	d.Header.Crumbs[2] = WbCrumb{Label: "Hall", URL: hallURL, Color: companyProductColor}
	if c := wbCIChip(lot.CI, lot.CILine); c != nil {
		d.Header.Chips = append(d.Header.Chips, *c)
	}

	d.Title = stationTitle(rd.wf, issue)
	d.Title.EditURL, d.Title.DeleteURL, d.Title.StoreURL, d.Title.Prefix = issueURL, issueURL+"/delete", prefix+"/", prefix
	d.Title.NvimURL = issueURL + "/edit-in-nvim"
	d.Belt = stationBelt(rd.wf, issue, rd.tab.Path, rd.att, hallURL)
	d.Time = stationTime(rd.tl)
	d.Tabs = stationTabs(issueURL, on, rd.total, evidenceLabel(rd.report, rd.wf.ProofRequired(issue)))
	return d
}

func stationTabs(issueURL, on, total string, proven EvidenceLabel) []WbStationTab {
	return []WbStationTab{
		{Key: "station", Label: "Station", URL: issueURL, On: on == ""},
		{Key: "timeline", Label: "Timeline", URL: issueURL + "?tab=timeline", Count: total, Tone: "gray", On: on == "timeline"},
		{Key: "evidence", Label: "Evidence", URL: issueURL + "?tab=evidence", Count: proven.Text, Tone: proven.Class, On: on == "evidence"},
	}
}
