package viewer

import (
	"fmt"
	"github.com/kacperwerema/dark-factory/internal/codemap"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/autostart"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// navView is one entry in the project sidebar. navViews is the only place a
// view is listed: adding a view is one entry here plus its handler, and every
// project template picks it up through the shared sidebar partial.
type navView struct {
	Key   string // active key a template passes to `sidebar`; also the test id suffix
	Label string
	Path  string // appended to the project prefix
	More  bool   // listed under the collapsed More group
	// Show, when set, hides the entry for projects it returns false for.
	Show func(s *Server, proj *tracker.Project) bool
}

// navViews in display order. Systems shows whenever an issue has a system or
// workbench.systems is set (ui/workbench-sidebar-and-system-pages#D-2, replacing
// the visibility clause of this issue's D-2); sidebarNav decides, since it has
// the issues.
var navViews = []navView{
	{Key: "status", Label: "Status", Path: "/status"},
	// Lead chat: the project lead's pane, a message box and what waits on you.
	{Key: "lead", Label: "Lead chat", Path: "/lead"},
	{Key: "health", Label: "Health", Path: "/health", Show: func(s *Server, p *tracker.Project) bool {
		return isGitCheckout(projectRoot(p))
	}},
	{Key: "systems", Label: "Systems", Path: "/systems"},
	// Code map: contexts, layers and imports (codemap_view.go), with
	// workbench.contexts only.
	{Key: "codemap", Label: "Code map", Path: "/codemap", Show: func(s *Server, p *tracker.Project) bool {
		return codemap.Configured(p.LoadWorkflow().Workbench)
	}},
	// Board opens the hall (factory/retire-board-canvas-graph#D-1).
	{Key: "hall", Label: "Board", Path: "/hall"},
	{Key: "list", Label: "List", Path: "/"},
	{Key: "balance", Label: "Balance", Path: "/balance", Show: func(s *Server, p *tracker.Project) bool {
		return p.LoadWorkflow().Workbench.HasBalance()
	}},
	{Key: "metrics", Label: "Metrics", Path: "/metrics", Show: func(s *Server, p *tracker.Project) bool {
		return hasMetricsOrTuning(p) || isGitCheckout(projectRoot(p))
	}},
	{Key: "decisions", Label: "Decisions", Path: "/decisions"},
	// Updates: workflow features the project could adopt (D-6). Hidden for a
	// built-in or `template: custom` workflow.
	{Key: "updates", Label: "Updates", Path: "/updates", Show: func(s *Server, p *tracker.Project) bool {
		return projectUpgradePlan(p) != nil
	}},
	{Key: "docs", Label: "Docs", Path: "/docs"},
	{Key: "graph", Label: "Graph", Path: "/graph", More: true},
	{Key: "canvas", Label: "Canvas", Path: "/canvas", More: true},
	{Key: "agents", Label: "Agents", Path: "/agents", More: true},
	{Key: "retros", Label: "Retros", Path: "/retros", More: true},
	{Key: "stats", Label: "Stats", Path: "/stats", More: true},
	{Key: "github", Label: "GitHub", Path: "/github", More: true, Show: func(s *Server, p *tracker.Project) bool {
		return p.SupportsGitHub
	}},
}

// NavItem is one rendered sidebar entry.
type NavItem struct {
	Key    string
	Label  string
	Href   string
	Active bool
	Note   string // muted text on the right: a count, "1 running"
	Live   bool   // Note is a running-agents count (green)
	Alert  bool   // Note is a problem count (red), e.g. "3 off"
	// Attention marks Note as things waiting on the owner (amber chip).
	Attention bool
	// NoteHref makes the note its own link (Status: the Needs you list).
	NoteHref string
}

// NavCount is one row of a page's screen panel.
type NavCount struct {
	Name   string
	Count  int
	Href   string
	Detail string // shown under the name in mono (a path) instead of a count
}

// NavPanel is a page's own screen panel in the sidebar: a label, rows, an
// optional legend and a note. Pages attach it with withPanel.
type NavPanel struct {
	Label  string
	Rows   []NavCount
	Legend bool // the Branches tab's overlap legend
	Note   string
}

// Nav is everything the sidebar partial renders for one page.
type Nav struct {
	Prefix         string
	ProjectName    string
	Version        string
	Open           int
	Main           []NavItem
	More           []NavItem
	MoreActive     bool // the active view is in More, so the group starts open
	ActiveBots     int
	ProjectActions []tracker.CustomAction
	Panel          *NavPanel // the page's screen panel
	// Pages are the workbench.pages entries, indented under Status.
	Pages []NavItem
	// YOLO is the hazard line while YOLO is on, and the after-the-fact
	// queue until the owner reviewed it (yolo_view.go).
	YOLO *YOLOBand
	// AutoStart is the project's auto-start while it is on: one line under
	// YOLO, linking the Report's card. Read from the state file only.
	AutoStart *autostart.State
}

// sidebarNav builds the sidebar for the project behind prefix, with active
// naming the current view (a navViews key, or "" for pages like issue detail).
// Templates call it as {{template "sidebar" (sidebar .Prefix "graph")}}.
func (s *Server) sidebarNav(prefix, active string) Nav {
	proj := s.projectInFlight(strings.TrimPrefix(prefix, "/p/"))
	if proj == nil {
		return Nav{Prefix: prefix}
	}
	issues, _ := proj.LoadIssues()
	_, activeBots := sessionsByIssueSlug(proj, issues)

	open := 0
	var openIssues []*tracker.Issue
	systemNames := map[string]bool{}
	for _, issue := range issues {
		if name := strings.TrimSpace(issue.System); name != "" {
			systemNames[strings.ToLower(name)] = true
		}
		if proj.IssueDone(issue) {
			continue
		}
		open++
		openIssues = append(openIssues, issue)
	}

	for name := range proj.LoadWorkflow().Workbench.Systems {
		systemNames[strings.ToLower(name)] = true
	}

	nav := Nav{
		Prefix:         prefix,
		ProjectName:    proj.Name,
		Version:        proj.Version,
		Open:           open,
		ActiveBots:     activeBots,
		ProjectActions: proj.LoadWorkflow().ProjectActions,
		YOLO:           yoloBand(proj, issues, time.Now()),
	}
	if st, err := autostart.Load(ciRootFor(proj), proj.Slug); err == nil && st.On {
		nav.AutoStart = st
	}
	for i, p := range proj.LoadWorkflow().Workbench.Pages {
		key := fmt.Sprintf("page/%d", i)
		nav.Pages = append(nav.Pages, NavItem{Key: fmt.Sprint(i), Label: p.Title, Href: fmt.Sprintf("%s/pages/%d", prefix, i), Active: active == key})
	}
	if nav.Version != "" && !strings.HasPrefix(nav.Version, "v") {
		nav.Version = "v" + nav.Version
	}

	for _, v := range navViews {
		if v.Show != nil && !v.Show(s, proj) {
			continue
		}
		if v.Key == "systems" && len(systemNames) == 0 {
			continue
		}
		item := NavItem{Key: v.Key, Label: v.Label, Href: prefix + v.Path, Active: v.Key == active}
		switch v.Key {
		case "status":
			if n := needsYouCount(proj, prefix, openIssues); n > 0 {
				item.Note, item.Attention = fmt.Sprint(n), true
				item.NoteHref = prefix + "/needs-you"
			}
		case "health":
			item.Note = healthNavNote(proj)
		case "updates":
			if note := updatesNavNote(proj); note != "" {
				item.Note, item.Attention = note, true
			}
		case "systems":
			item.Note = fmt.Sprint(len(systemNames))
		case "list":
			item.Note = fmt.Sprint(open)
		case "lead":
			if leadListed(proj) {
				item.Note, item.Live = "live", true
			}
		case "agents":
			if activeBots > 0 {
				item.Note, item.Live = fmt.Sprintf("%d running", activeBots), true
			}
		case "metrics":
			if !hasMetricsOrTuning(proj) {
				item.Label = "Branches"
			}
			if note := metricsNavNote(proj); note != "" {
				item.Note, item.Alert = note, true
			}
		}
		if v.More {
			nav.More = append(nav.More, item)
			nav.MoreActive = nav.MoreActive || item.Active
		} else {
			nav.Main = append(nav.Main, item)
		}
	}

	return nav
}

// leadListed reports whether the project lead is among the project's listed
// tmux sessions (listTmuxSessions, so tests stub it with the rest).
func leadListed(proj *tracker.Project) bool {
	name := tracker.LeadSessionName(proj)
	for _, sess := range projectSessions(proj) {
		if agentrun.BareName(sess.Name) == name {
			return true
		}
	}
	return false
}

func hasMetricsOrTuning(p *tracker.Project) bool {
	wb := p.LoadWorkflow().Workbench
	return wb.Metrics != (tracker.WorkbenchMetrics{}) || len(wb.Tuning) > 0
}

// isGitCheckout reports whether root has a .git directory or file (a
// worktree), without running git.
func isGitCheckout(root string) bool {
	_, err := os.Stat(filepath.Join(root, ".git"))
	return err == nil
}
