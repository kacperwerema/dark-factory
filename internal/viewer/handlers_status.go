package viewer

import (
	"bytes"
	"html/template"
	"net/http"
	"regexp"
	"time"

	"github.com/yuin/goldmark"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// loadStatus builds the Status model for a request. A tmux failure only
// drops the agent columns.
func (s *Server) loadStatus(proj *tracker.Project, prefix string) (*StatusModel, error) {
	m, _, _, err := s.loadStatusWith(proj, prefix)
	return m, err
}

// loadStatusWith is loadStatus that also returns the issues and agents it
// read (agents nil without tmux), for the Report built on the same model.
func (s *Server) loadStatusWith(proj *tracker.Project, prefix string) (*StatusModel, []*tracker.Issue, *AgentsModel, error) {
	issues, err := proj.LoadIssues()
	if err != nil {
		return nil, nil, nil, err
	}
	agents, _ := s.buildAgentsModel(proj, prefix)
	m := buildStatus(proj, issues, agents, time.Now())
	if m.Prefix != prefix { // no agents model: the rows need their links
		m.Prefix = prefix
		m.NeedsYou = needsYouRowsWith(proj, "", prefix, m.Waiting, m.AsOf)
	}
	m.AutoStart = autostartView(proj, issues, prefix, m.AsOf)
	m.Queue = queueView(proj, issues, prefix, m.AsOf)
	m.Jobs = jobsStatusLine(viewerJobs(proj, issues, m.AsOf))
	m.Nightly = nightlyStatusLine(proj)
	m.Deploy = deployMarkdownLine(proj, proj.LoadWorkflow())
	if agents != nil {
		m.Agents = agentsStatusLine(agents.Subscriptions)
	}
	if len(proj.Departments) > 0 {
		m.HQReport = hqReportURL(m.Prefix) + ".md"
	}
	if proj.Slug == s.engine {
		s.addEngineSoak(m.ReleaseWait, proj, issues)
	}
	if proj.Slug == s.engine {
		m.Behind = projectBehind(proj, Version)
	}
	m.Push = s.pushStatusLine()
	return m, issues, agents, nil
}

// addEngineSoak puts the soak row on the engine's release candidate, if it
// has one.
func (s *Server) addEngineSoak(rw *ReleaseWait, proj *tracker.Project, issues []*tracker.Issue) {
	if rw != nil && rw.Milestone != nil && rw.Milestone.Candidate != nil {
		rw.Milestone.addSoak(soakInput{projects: s.projects, issues: issues, cs: newCanvasStatuses(proj.LoadWorkflow()), viewer: Version})
	}
}

// handleStatusMD serves the Status model as markdown: the stand-up the lead
// pastes, and what "Copy as markdown" copies.
func (s *Server) handleStatusMD(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string) {
	m, err := s.loadStatusCached(proj, prefix)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Write([]byte(statusMarkdown(m)))
}

// handleStatus answers /status: the project's own page with
// workbench.status_page, else (and as its Built-in tab, ?view=builtin) the
// Report (report.go).
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string) {
	if proj.LoadWorkflow().Workbench.StatusPage != "" && r.URL.Query().Get("view") != "builtin" {
		s.handleStatusProjectPage(w, r, proj, prefix)
		return
	}
	s.handleReport(w, r, proj, prefix)
}

// renderMarkdown renders lead-written markdown; raw HTML in it is dropped.
func renderMarkdown(text string) string {
	var buf bytes.Buffer
	if err := goldmark.New().Convert([]byte(text), &buf); err != nil {
		return template.HTMLEscapeString(text)
	}
	return buf.String()
}

var codeSpanRe = regexp.MustCompile(`<code>([^<]+)</code>`)

// linkCodeSlugs links `slug` code spans that name an issue to its page.
func linkCodeSlugs(html, prefix string, issues []*tracker.Issue) string {
	known := map[string]bool{}
	for _, issue := range issues {
		known[issue.Slug] = true
	}
	return codeSpanRe.ReplaceAllStringFunc(html, func(m string) string {
		slug := codeSpanRe.FindStringSubmatch(m)[1]
		if !known[slug] {
			return m
		}
		return `<a href="` + prefix + `/issue/` + slug + `">` + m + `</a>`
	})
}
