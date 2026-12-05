package viewer

import (
	"net/http"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

type GraphStatusNode struct {
	Name            string
	Description     string
	RequireApproval bool
	Optional        bool
	Issues          []*GraphIssueNode
}

type GraphIssueNode struct {
	Slug         string
	Title        string
	System       string
	Priority     string
	Assignee     string
	DaysInStatus int
	IsStale      bool
	IsVeryStale  bool
}

type GraphData struct {
	Prefix      string
	ProjectName string
	StatusNodes []*GraphStatusNode
	Systems     []string
	System      string
	ShowDone    bool
	HideEmpty   bool
	TotalIssues int
	WorkTypes   []WorkTypeOption
	WorkType    string
}

func (s *Server) handleGraph(w http.ResponseWriter, r *http.Request, proj *tracker.Project, prefix string) {
	issues, err := proj.LoadIssues()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	_, base, keep, _ := viewWorkflow(proj, r)
	issues = keepIssues(issues, keep)
	// ?type= draws that type's path, its approval markers and its issues.
	typeFilter := r.URL.Query().Get("type")
	wf := base
	if typeFilter != "" && base.HasTypes() {
		wf = base.ForType(typeFilter)
		issues = filterByType(issues, base, typeFilter)
	}

	approvalRequired := map[string]bool{}
	for _, t := range wf.Transitions {
		for _, a := range t.Actions {
			if a.Type == "require_human_approval" {
				target := strings.TrimSpace(a.Status)
				if target == "" {
					target = t.To
				}
				approvalRequired[target] = true
			}
		}
	}

	systemFilter := r.URL.Query().Get("system")
	showDone := r.URL.Query().Get("done") == "1"
	hideEmpty := r.URL.Query().Get("hide_empty") == "1"

	systemSet := map[string]bool{}
	for _, issue := range issues {
		if issue.System != "" {
			systemSet[issue.System] = true
		}
	}
	var systems []string
	for sys := range systemSet {
		systems = append(systems, sys)
	}
	systems = mergeSubdirSystems(systems, proj.IssueDir)

	now := time.Now()
	statusOrder := wf.GetStatusOrder()
	statusDescs := wf.GetStatusDescriptions()

	nodeMap := map[string]*GraphStatusNode{}
	for _, name := range statusOrder {
		optional := false
		if s := wf.GetStatus(name); s != nil {
			optional = s.Optional
		}
		nodeMap[name] = &GraphStatusNode{
			Name:            name,
			Description:     statusDescs[name],
			RequireApproval: approvalRequired[name],
			Optional:        optional,
		}
	}

	totalIssues := 0
	for _, issue := range issues {
		if !showDone && proj.IssueDone(issue) {
			continue
		}
		if systemFilter != "" && !strings.EqualFold(issue.System, systemFilter) {
			continue
		}
		totalIssues++

		days := int(now.Sub(issue.ModTime).Hours() / 24)
		node := &GraphIssueNode{
			Slug:         issue.Slug,
			Title:        issue.Title,
			System:       issue.System,
			Priority:     issue.Priority,
			Assignee:     issue.Assignee,
			DaysInStatus: days,
			IsStale:      days >= 7,
			IsVeryStale:  days >= 14,
		}

		status := issue.Status
		if status == "" {
			status = "none"
		}
		if sn, ok := nodeMap[status]; ok {
			sn.Issues = append(sn.Issues, node)
		} else {
			nodeMap[status] = &GraphStatusNode{Name: status, Issues: []*GraphIssueNode{node}}
		}
	}

	var nodes []*GraphStatusNode
	for _, name := range statusOrder {
		if !showDone && wf.IsLastStatus(name) {
			continue
		}
		if sn, ok := nodeMap[name]; ok {
			if hideEmpty && len(sn.Issues) == 0 {
				continue
			}
			nodes = append(nodes, sn)
		}
	}

	data := GraphData{
		Prefix:      prefix,
		ProjectName: proj.Name,
		StatusNodes: nodes,
		Systems:     systems,
		System:      systemFilter,
		ShowDone:    showDone,
		HideEmpty:   hideEmpty,
		TotalIssues: totalIssues,
		WorkTypes:   workTypeOptions(base),
		WorkType:    typeFilter,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := s.tmpl.ExecuteTemplate(w, "graph.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
