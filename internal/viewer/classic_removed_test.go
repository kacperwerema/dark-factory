package viewer

import (
	"io/fs"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The classic list, company page, agents canvas, Decisions, Updates, Health,
// Stats, Retros, Docs, Systems, Status and issue pages, the board and the
// workboard are gone
// (factory/workshop-board-new-ui-l0-l1-l2#D-3): ?classic=1 on their routes
// answers the Workshop Board page.
func TestRemovedClassicPagesAnswerTheWorkshopPage(t *testing.T) {
	// Systems, with a system, a family and an unknown name.
	f := setupSystemsProject(t)
	noBranches(t)
	// Decisions, Updates, Health, Stats, Retros and Docs.
	upd := updatesProject(t)
	ts := newTestServer(t, []tracker.Project{f.proj, upd})
	defer ts.Close()

	const page = "/p/test-project"
	for _, c := range []struct {
		path, testid string
		status       int
	}{
		{page + "/", "issues.page", http.StatusOK},
		{page + "/issue/bug-in-login", "station.fullbody", http.StatusOK},
		{page + "/issue/bug-in-login?tab=timeline", "timeline.tab", http.StatusOK},
		{page + "/issue/bug-in-login?tab=evidence", "evidence.tab", http.StatusOK},
		{page + "/board", "hall.line", http.StatusOK},
		{page + "/board?system=Core&hide_empty=1", "hall.line", http.StatusOK},
		{page + "/workboard", "hall.line", http.StatusOK},
		{page + "/workboard?group=epic&all=1", "hall.line", http.StatusOK},
		{page + "/company", "floor.plan", http.StatusOK},
		{page + "/agents", "crew.chart", http.StatusOK},
		{page + "/decisions", "hall.tab.decisions", http.StatusOK},
		{page + "/updates", "upd.page", http.StatusOK},
		{"/updates", "updates_overview.page", http.StatusOK},
		{page + "/health", "health.page", http.StatusOK},
		{page + "/status", "report.page", http.StatusOK},
		{page + "/stats", "stats.page", http.StatusOK},
		{"/stats", "stats.overview", http.StatusOK},
		{page + "/retros", "retro.page", http.StatusOK},
		{page + "/docs", "docs.binder", http.StatusOK},
		{page + "/docs/getting-started", "docs.reader", http.StatusOK},
		{page + "/systems", "systems.wb.page", http.StatusOK},
		{"/p/rd/systems/AI", "system.wb.page", http.StatusOK},
		{"/p/rd/systems/AI/Play%20calls", "system.wb.page", http.StatusOK},
		{"/p/rd/systems/Nope", "systems.wb.notfound", http.StatusNotFound},
	} {
		for _, q := range []string{"?classic=1", "?range=7d&classic=1", "?view=builtin&classic=1"} {
			if strings.Contains(c.path, "?") {
				q = "&" + q[1:]
			}
			resp, body := getResp(t, ts.URL+c.path+q)
			if resp.StatusCode != c.status {
				t.Errorf("%s%s: status %d, want %d", c.path, q, resp.StatusCode, c.status)
			}
			if !strings.Contains(body, `data-testid="`+c.testid+`"`) || !strings.Contains(body, "/static/workshop.css") {
				t.Errorf("%s%s is not the Workshop Board page (want %s)", c.path, q, c.testid)
			}
			if strings.Contains(body, `data-testid="nav.sidebar"`) {
				t.Errorf("%s%s still renders a classic page", c.path, q)
			}
			// Links built in Go, which the template scan can't see.
			if m := removedClassicLink.FindString(body); m != "" {
				t.Errorf("%s%s links a removed classic page: %s", c.path, q, m)
			}
		}
	}
}

// A department's old board opens the department's hall; a department without
// a workflow file, or no department at all, opens Product's, which holds
// those issues.
func TestRemovedBoardsOpenTheDepartmentsHall(t *testing.T) {
	p := hallDeptProject(t)
	p.Departments = append(p.Departments, tracker.Department{Name: "Support", Systems: []string{"Help"}})
	base := hallEditServer(t, p)
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, old := range []string{"/board", "/workboard"} {
		for _, c := range []struct{ query, hall, label string }{
			{"?classic=1&department=Marketing", "/hall?department=marketing", "Marketing hall"},
			{"?department=marketing", "/hall?department=marketing", "Marketing hall"},
			{"?classic=1&department=Support", "/hall", "Product hall"},
			{"?classic=1&department=Nope", "/hall", "Product hall"},
			{"?classic=1", "/hall", "Product hall"},
		} {
			resp, err := noFollow.Get(base + "/p/agents" + old + c.query)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if got := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || got != "/p/agents"+c.hall {
				t.Errorf("%s%s: %d to %q, want 302 to %s", old, c.query, resp.StatusCode, got, c.hall)
			}
			code, page := getBody(t, base+"/p/agents"+old+c.query)
			if code != http.StatusOK || !strings.Contains(page, `data-testid="hall.line"`) || !strings.Contains(page, c.label) {
				t.Errorf("%s%s: %d, not the %s", old, c.query, code, c.label)
			}
		}
	}
}

// removedClassicLink is a template or script line that sends someone to a
// removed classic page: its route with classic=1, or a Classic view link.
var removedClassicLink = regexp.MustCompile(`/(decisions|updates|health|stats|status|retros|docs|systems|company|agents|issue|board|workboard)\b[^"'\s>]*[?&]classic=1|\}\}/\?[^"'\s>]*classic=1|"\?classic=1|data-testid="(report|station)\.classic"|\{\{\.ClassicURL\}\}" data-testid="(crew|decisions|docs|floor|health|issues|retro|stats|system\.wb|systems\.wb|upd|updates_overview)\.classic"`)

// The classic pages that stay carry the sidebar and Go-built links, which the
// template scan below can't see.
func TestRemainingClassicPagesLinkNoClassicBoard(t *testing.T) {
	proj, _ := setupTestProject(t)
	proj.SupportsGitHub = true
	withMockTmuxSessions(t, nil)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()
	for _, path := range []string{"/graph", "/canvas", "/metrics", "/balance", "/github", "/hall", "/", "/needs-you"} {
		_, body := getBody(t, ts.URL+"/p/test-project"+path)
		if m := removedClassicLink.FindString(body); m != "" {
			t.Errorf("%s links a removed classic page: %s", path, m)
		}
		if strings.Contains(body, `href="/p/test-project/board`) || strings.Contains(body, `href="/p/test-project/workboard`) {
			t.Errorf("%s links an old board", path)
		}
	}
}

func TestNoTemplateLinksToARemovedClassicPage(t *testing.T) {
	for _, dir := range []struct {
		fs   fs.FS
		glob string
	}{{templateFS, "templates/*.html"}, {staticFS, "static/*.js"}} {
		files, err := fs.Glob(dir.fs, dir.glob)
		if err != nil || len(files) == 0 {
			t.Fatalf("%s: %d files, %v", dir.glob, len(files), err)
		}
		for _, f := range files {
			data, err := fs.ReadFile(dir.fs, f)
			if err != nil {
				t.Fatal(err)
			}
			if m := removedClassicLink.FindString(string(data)); m != "" {
				t.Errorf("%s links a removed classic page: %s", f, m)
			}
		}
	}
	for _, bad := range []string{`<a href="{{.Prefix}}/decisions?classic=1"`, `href="/stats?range=7d&classic=1"`, `<a href="{{.ClassicURL}}" data-testid="docs.classic">`,
		`<a href="{{.ClassicURL}}" data-testid="crew.classic">`, `<a href="{{.Prefix}}/?classic=1&amp;new=1"`, `<a href="?classic=1"`, `href="{{.Prefix}}/agents?classic=1"`, `{{.Prefix}}/company?classic=1`,
		`href="{{.Prefix}}/status?classic=1"`, `{{.Prefix}}/issue/{{.Slug}}?classic=1`, `href="{{.ClassicURL}}" data-testid="station.classic"`, `{{.Prefix}}/status?view=builtin&classic=1`, `{{.Prefix}}/board?classic=1&system=x`, `{{.Prefix}}/workboard?classic=1`, `<a href="{{.Classic}}" data-testid="report.classic">`} {
		if !removedClassicLink.MatchString(bad) {
			t.Errorf("the scan misses %s", bad)
		}
	}
	for _, ok := range []string{`{{.Prefix}}/issue/{{.Slug}}`, `{{.Prefix}}/issue/{{.Slug}}?from=board`, `{{.Prefix}}/hall?department=marketing`} {
		if removedClassicLink.MatchString(ok) {
			t.Errorf("the scan flags a page that stays: %s", ok)
		}
	}
}
