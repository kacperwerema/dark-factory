package viewer

import (
	"encoding/json"
	"html/template"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// EpicTab is an epic's children, by version, for the first tab (named Epic).
type EpicTab struct {
	Done, Total int
	Versions    []EpicVersion
}

// AllDone: every child closed.
func (e *EpicTab) AllDone() bool { return e.Total > 0 && e.Done == e.Total }

// EpicVersion is one version's children of an epic ("none" for no version).
type EpicVersion struct {
	Version     string
	Done, Total int
	Children    []*tracker.Issue
}

// Pct is the version's closed share, for its bar.
func (v EpicVersion) Pct() int {
	if v.Total == 0 {
		return 0
	}
	return v.Done * 100 / v.Total
}

// buildEpicTab groups the epic's children by version, oldest first; within a
// version the open ones come first, furthest along.
func buildEpicTab(wf *tracker.WorkflowConfig, epic *tracker.Issue, issues []*tracker.Issue) *EpicTab {
	if !tracker.IsEpic(epic, issues) {
		return nil
	}
	cs := newCanvasStatuses(wf)
	tab := &EpicTab{}
	byVersion := map[string]*EpicVersion{}
	for _, c := range tracker.EpicChildren(issues, epic.Slug) {
		v := c.Version
		if v == "" {
			v = "none"
		}
		ev := byVersion[v]
		if ev == nil {
			ev = &EpicVersion{Version: v}
			byVersion[v] = ev
		}
		ev.Children = append(ev.Children, c)
		ev.Total++
		tab.Total++
		if cs.closed(c.Status) {
			ev.Done++
			tab.Done++
		}
	}
	for _, ev := range byVersion {
		sort.SliceStable(ev.Children, func(i, j int) bool {
			ci, cj := cs.closed(ev.Children[i].Status), cs.closed(ev.Children[j].Status)
			if ci != cj {
				return !ci
			}
			if pi, pj := cs.pos(ev.Children[i].Status), cs.pos(ev.Children[j].Status); pi != pj {
				return pi > pj
			}
			return ev.Children[i].Slug < ev.Children[j].Slug
		})
		tab.Versions = append(tab.Versions, *ev)
	}
	sort.Slice(tab.Versions, func(i, j int) bool { return compareVersions(tab.Versions[i].Version, tab.Versions[j].Version) < 0 })
	return tab
}

// DetailLead is the project lead the issue reports to: the station's CEO row.
type DetailLead struct {
	Route tracker.LeadRoute
}

func detailLead(proj *tracker.Project, issue *tracker.Issue, issues []*tracker.Issue) DetailLead {
	return DetailLead{Route: tracker.LeadFor(proj, issue, issues, leadLive(proj))}
}

// OptionalApproval describes a transition to an Optional status that requires
// human approval. The station folds these behind their CTA so they
// don't compete with the required-path approval as the default next step.
type OptionalApproval struct {
	Status      string
	Description string
	CTALabel    string
}

type BodyEditResponse struct {
	Status     string `json:"status"`
	Session    string `json:"session,omitempty"`
	Message    string `json:"message,omitempty"`
	Reattached bool   `json:"reattached,omitempty"`
}

var launchIssueBodyEditor = startIssueBodyEditor

// issueApprovals lists the human approvals the issue's current status offers:
// the targets of its outgoing approval-gated transitions, split into the
// required path and optional side statuses (shown behind a CTA). The station
// and approvals.json both read it, so they always offer the same gates.
func issueApprovals(wf *tracker.WorkflowConfig, issue *tracker.Issue) (needs []string, optional []OptionalApproval) {
	for _, t := range wf.Transitions {
		if t.From != issue.Status {
			continue
		}
		requiresApproval := false
		for _, action := range t.Actions {
			if action.Type == "require_human_approval" {
				requiresApproval = true
				break
			}
		}
		if !requiresApproval {
			continue
		}
		target := wf.GetStatus(t.To)
		if target != nil && target.Optional {
			optional = append(optional, OptionalApproval{
				Status:      t.To,
				Description: target.Description,
				CTALabel:    t.CTALabel,
			})
			continue
		}
		needs = append(needs, t.To)
	}
	return needs, optional
}

// ApprovalsJSON is GET /p/<project>/issue/<slug>/approvals.json: the approvals
// the station's stamp offers, for clients outside the
// browser (the issue-approve Claude Code mod's buttons). Approving goes
// through the same POST .../approve the stamp calls.
type ApprovalsJSON struct {
	Slug          string         `json:"slug"`
	Title         string         `json:"title"`
	Status        string         `json:"status"`
	HumanApproval string         `json:"human_approval"`
	Approvals     []ApprovalItem `json:"approvals"`
}

type ApprovalItem struct {
	Status   string `json:"status"`
	Approved bool   `json:"approved"`
	Optional bool   `json:"optional,omitempty"`
}

func (s *Server) handleApprovalsJSON(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string) {
	slug := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, prefix+"/issue/"), "/approvals.json")
	issue := s.findIssueBySlug(proj, slug)
	if issue == nil {
		http.NotFound(w, r)
		return
	}
	needs, optional := issueApprovals(proj.LoadWorkflowForIssue(issue), issue)
	out := ApprovalsJSON{Slug: issue.Slug, Title: issue.Title, Status: issue.Status, HumanApproval: issue.HumanApproval, Approvals: []ApprovalItem{}}
	for _, st := range needs {
		out.Approvals = append(out.Approvals, ApprovalItem{Status: st, Approved: strings.EqualFold(issue.HumanApproval, st)})
	}
	for _, o := range optional {
		out.Approvals = append(out.Approvals, ApprovalItem{Status: o.Status, Approved: strings.EqualFold(issue.HumanApproval, o.Status), Optional: true})
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (s *Server) handleDetail(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string) {
	path := strings.TrimPrefix(r.URL.Path, prefix+"/issue/")
	slug := path
	if slug == "" {
		http.NotFound(w, r)
		return
	}

	issues, err := proj.LoadIssues()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	var found *tracker.Issue
	for _, issue := range issues {
		if issue.Slug == slug {
			found = issue
			break
		}
	}

	if found == nil {
		http.NotFound(w, r)
		return
	}
	// The station (L3) is the issue page, its Timeline and Evidence tabs
	// (?tab=) with it.
	if tab := stationTabKey(r); tab != "" {
		s.handleStationTab(w, r, proj, prefix, found, issues, tab)
		return
	}
	s.handleStation(w, r, proj, prefix, found, issues)
}

// approveThenFor finds, for each required approval that lands on a handoff
// status (backlog, human-testing), the approval its own next step needs, so
// the station can approve both at once ("approve backlog and in progress").
func approveThenFor(wf *tracker.WorkflowConfig, approvals []string) map[string]string {
	out := map[string]string{}
	for _, status := range approvals {
		if !wf.IsHandoffStatus(status) {
			continue
		}
		next := wf.NextRequiredStatus(status)
		if next == "" {
			continue
		}
		if then := wf.RequiredHumanApproval(status, next); then != "" {
			out[status] = then
		}
	}
	return out
}

// commentURLRe matches a URL token at the start of a non-whitespace run:
// either an explicit http(s) scheme, or a bare host.domain/path form
// (at least one dot in the host, then a slash, e.g. github.com/owner/repo).
var commentURLRe = regexp.MustCompile(`^(?:https?://\S+|[A-Za-z0-9][A-Za-z0-9-]*(?:\.[A-Za-z0-9-]+)+/\S*)`)

// linkifyComment escapes a comment string for safe HTML and wraps any URL-ish
// tokens in <a> tags. Trailing punctuation (.,;:!?)]) is kept outside the link
// so "see github.com/x/y." doesn't trap the period inside the href.
func linkifyComment(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	i := 0
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			b.WriteString(template.HTMLEscapeString(string(c)))
			i++
			continue
		}
		j := i
		for j < len(s) && s[j] != ' ' && s[j] != '\t' && s[j] != '\n' && s[j] != '\r' {
			j++
		}
		token := s[i:j]
		if m := commentURLRe.FindString(token); m != "" {
			stripped := strings.TrimRight(m, ".,;:!?)]")
			rest := token[len(stripped):]
			href := stripped
			if !strings.HasPrefix(href, "http://") && !strings.HasPrefix(href, "https://") {
				href = "https://" + href
			}
			b.WriteString(`<a href="`)
			b.WriteString(template.HTMLEscapeString(href))
			b.WriteString(`" target="_blank" rel="noopener noreferrer">`)
			b.WriteString(template.HTMLEscapeString(stripped))
			b.WriteString(`</a>`)
			b.WriteString(template.HTMLEscapeString(rest))
		} else {
			b.WriteString(template.HTMLEscapeString(token))
		}
		i = j
	}
	return b.String()
}

// handleTransitionPreview answers GET /p/<proj>/issue/<slug>/transition?to=<status>
// with the TransitionPreview (steps, allowed/validation_error, declarative
// fields[]). The board and the station's Status field use this to decide whether to open a prompt modal,
// and what to render in it, before POSTing the actual status change.
func (s *Server) handleTransitionPreview(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string) {
	slug := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, prefix+"/issue/"), "/transition")
	if slug == "" {
		http.NotFound(w, r)
		return
	}

	issue := s.findIssueBySlug(proj, slug)
	if issue == nil {
		http.NotFound(w, r)
		return
	}

	to := strings.TrimSpace(r.URL.Query().Get("to"))
	if to == "" {
		http.Error(w, "missing ?to=<status>", http.StatusBadRequest)
		return
	}

	comments := issue.Comments()
	wf := proj.LoadWorkflowForIssue(issue)
	preview := wf.PreviewTransition(issue, issue.Status, to, issue.System, comments)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(preview)
}

func (s *Server) findIssueBySlug(proj *tracker.Project, slug string) *tracker.Issue {
	issues, err := proj.LoadIssues()
	if err != nil {
		return nil
	}
	for _, issue := range issues {
		if issue.Slug == slug {
			return issue
		}
	}
	return nil
}
