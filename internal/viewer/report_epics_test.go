package viewer

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// reportEpicsPage renders the wb/epics card of a Report.
func reportEpicsPage(t *testing.T, e *WbEpics) string {
	t.Helper()
	tmpl, err := serverTemplates()
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := tmpl.ExecuteTemplate(&b, "wb/epics", e); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// TestReportEpicsListsEveryOpenEpicByArea: the Report lists each open epic
// under its area, a finished one with the close hint, and no card without
// epics.
func TestReportEpicsListsEveryOpenEpicByArea(t *testing.T) {
	cs := newCanvasStatuses(groupsWorkflow())
	issues := []*tracker.Issue{
		{Slug: "ui/e1", Title: "Finished epic", Status: "idea", System: "UI", Type: "epic"},
		{Slug: "ui/e2", Title: "Going epic", Status: "in progress", System: "UI", Type: "epic"},
		{Slug: "data/e3", Title: "Waiting epic", Status: "idea", System: "Data", Type: "epic"},
		iss("ui/a", "done", "UI", "0.1", "ui/e1"),
		iss("ui/b", "done", "UI", "0.2", "ui/e1"),
		iss("ui/c", "done", "UI", "0.1", "ui/e2"),
		iss("ui/d", "idea", "UI", "0.2", "ui/e2"),
		iss("data/f", "idea", "Data", "0.2", "data/e3"),
	}
	var epics []EpicProgress
	for _, i := range issues[:3] {
		epics = append(epics, EpicProgress{Issue: i})
	}
	epics[2].Running = 2
	m := &StatusModel{EpicsByArea: buildEpicsView(cs, issues, epics, "0.1", "")}
	card := reportEpics(m, "p", "/p/p")
	if card == nil || card.First().Key != epicsAll {
		t.Fatalf("card = %+v, want every version first", card)
	}
	html := reportEpicsPage(t, card)

	// The visible panel: each area fold with exactly its own epics.
	i := strings.Index(html, `data-testid="report.epics.panel.all"`)
	if i < 0 || strings.HasSuffix(strings.SplitN(html[i:], ">", 2)[0], "hidden") {
		t.Fatalf("the All panel is missing or hidden:\n%s", html)
	}
	all := html[i:]
	slug := regexp.MustCompile(`data-testid="report\.epic\.((?:ui|data)/e\d)"`)
	got := map[string][]string{}
	for _, part := range strings.Split(all, `data-testid="report.epics.area.`)[1:] {
		area := part[:strings.Index(part, `"`)]
		for _, s := range slug.FindAllStringSubmatch(part, -1) {
			got[area] = append(got[area], s[1])
		}
	}
	if fmt.Sprint(got) != fmt.Sprint(map[string][]string{"ui": {"ui/e1", "ui/e2"}, "data": {"data/e3"}}) {
		t.Errorf("epics by area = %v", got)
	}
	assertContains(t, all, `href="/p/p/issue/ui/e1" data-testid="report.epic.close.ui/e1"`, `data-testid="report.epic.running.data/e3"`, ">2 running<")
	if n := strings.Count(all, `data-testid="report.epic.close.`); n != 1 {
		t.Errorf("%d close hints in the All panel, want only the finished epic's", n)
	}
	// In 0.1's panel e2 has all of its own children done, but goes on in 0.2.
	p1 := html[strings.Index(html, `data-testid="report.epics.panel.0_1"`):strings.Index(html, `data-testid="report.epics.panel.0_2"`)]
	assertContains(t, p1, `data-testid="report.epic.later.ui/e2"`, "+1 → 0.2", `data-testid="report.epic.close.ui/e1"`)
	if strings.Contains(p1, `report.epic.close.ui/e2`) {
		t.Error("close hint on an epic with an open child in another version")
	}
	if reportEpics(&StatusModel{}, "p", "/p/p") != nil {
		t.Error("a card without epics")
	}
}

// TestReportPageCarriesTheEpicsCard: the page itself renders the card and
// its script; past the cap an area folds the rest.
func TestReportPageCarriesTheEpicsCard(t *testing.T) {
	page := getReport(t, setupStatusProject(t, time.Now()))
	assertContains(t, page, `data-testid="report.epics"`, `data-testid="report.epics.area.ui"`, `data-testid="report.epic.ui/epic"`,
		`href="/p/status/issue/ui/epic"`, `src="/static/workshop-report.js"`)
	if strings.Contains(page, "more open epics") {
		t.Error("Where we are still lists the top epics")
	}

	cs := newCanvasStatuses(groupsWorkflow())
	var issues []*tracker.Issue
	var epics []EpicProgress
	for i := 0; i < capAreaEpics+2; i++ {
		e := &tracker.Issue{Slug: fmt.Sprintf("ui/e%d", i), Title: "E", Status: "idea", System: "UI", Type: "epic"}
		issues, epics = append(issues, e), append(epics, EpicProgress{Issue: e})
	}
	html := reportEpicsPage(t, reportEpics(&StatusModel{EpicsByArea: buildEpicsView(cs, issues, epics, "", "")}, "p", "/p/p"))
	assertContains(t, html, "+2 more in ui", `data-testid="report.epics.area.ui.more"`)
	if strings.Contains(html, `data-testid="report.epics.version"`) {
		t.Error("a Version select with only the All panel")
	}
}
