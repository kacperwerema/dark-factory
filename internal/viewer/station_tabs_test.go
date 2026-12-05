package viewer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// TestStationTimelineAndEvidenceTabs: ?tab=timeline and ?tab=evidence draw
// the whole timeline and evidence on the station, as a Workshop Board page
// (gaps G77, G78), and link to no classic page.
func TestStationTimelineAndEvidenceTabs(t *testing.T) {
	p := setupStationProject(t)
	stubAgentsGit(t)
	stubLeadPane(t, "")
	withMockTmuxSessions(t, nil)
	path := filepath.Join(p.IssueDir, "UI", "station.md")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw) + "\n## Acceptance Criteria\n\n- [x] AC1 The panel shows the count\n- [ ] AC2 The link opens the issue\n"
	if err := os.WriteFile(path, []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	stats := `{"transitions":[{"from":"in design","to":"in progress","ts":"2026-10-21T10:30:00Z","approved_at":"2026-10-21T10:29:00Z","approved_words":"Build it"}],"dispatches":[{"at":"2026-10-21T09:00:00Z"}]}`
	if err := os.WriteFile(tracker.StatsSidecarPath(path), []byte(stats), 0644); err != nil {
		t.Fatal(err)
	}
	ts := newTestServer(t, []tracker.Project{p})
	defer ts.Close()
	page := ts.URL + "/p/agents/issue/ui/station"

	shared := []string{
		`/static/workshop.css`, `data-testid="station.title"`, `data-testid="station.belt"`, `data-testid="station.tabs"`,
		`href="/p/agents/issue/ui/station" data-testid="station.tab.station"`, `data-testid="evidence.label"`,
	}
	for _, tab := range []struct {
		key  string
		want []string
	}{
		{"timeline", []string{
			`aria-current="page" data-testid="station.tab.timeline"`, `data-testid="timeline.tab"`, `data-testid="timeline.total"`,
			`data-testid="timeline.working"`, `data-testid="timeline.waiting"`, `data-testid="timeline.idle"`, `data-testid="timeline.rework"`,
			`data-testid="timeline.commits"`, `data-testid="timeline.bar"`, `data-testid="timeline.band" data-status="in progress"`,
			`href="/p/agents/issue/ui/station?tab=timeline&amp;show=cli"`, `data-testid="timeline.filter.all"`, "Life by status",
		}},
		{"evidence", []string{
			`aria-current="page" data-testid="station.tab.evidence"`, `data-testid="evidence.tab"`, `data-testid="evidence.shots"`,
			`data-testid="evidence.criterion.ac1"`, `The panel shows the count`, `data-testid="evidence.criterion.ac2"`,
			`data-testid="evidence.verdict"`, `data-testid="evidence.change"`, `data-testid="evidence.playtest"`, `data-testid="evidence.key"`,
			`data-testid="evidence.watch"`, `data-testid="evidence.stale"`, `href="/p/agents/issue/ui/station?tab=timeline">Timeline</a>`,
		}},
	} {
		code, html := getBody(t, page+"?tab="+tab.key)
		if code != 200 {
			t.Fatalf("%s: status %d", tab.key, code)
		}
		assertContains(t, html, append(shared, tab.want...)...)
		for _, not := range []string{"classic=1", `data-testid="station.classic"`, `data-testid="nav.sidebar"`, "/static/style.css"} {
			if strings.Contains(html, not) {
				t.Errorf("%s tab: has %q", tab.key, not)
			}
		}
		// The menu's other items stay.
		assertContains(t, html, `data-testid="station.rename"`, `data-testid="station.delete"`)
	}

	// The Station's own timeline links go to its tab.
	_, html := getBody(t, page)
	assertContains(t, html, `<a href="/p/agents/issue/ui/station?tab=timeline">The full timeline</a>`)
}
