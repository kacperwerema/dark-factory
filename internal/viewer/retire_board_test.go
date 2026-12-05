package viewer

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The hall is the board: /board and /workboard redirect to it, with or
// without the old ?classic=1 (factory/workshop-board-new-ui-l0-l1-l2#D-3).
func TestOldBoardsRedirectToHall(t *testing.T) {
	proj, _ := setupTestProject(t)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	for _, path := range []string{"/board", "/workboard", "/board?system=Auth", "/workboard?group=epic", "/board?classic=1", "/workboard?classic=1&all=1"} {
		resp, err := noFollow.Get(ts.URL + "/p/test-project" + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusFound || resp.Header.Get("Location") != "/p/test-project/hall" {
			t.Errorf("%s: %d → %q, want 302 → /p/test-project/hall", path, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
}

// The sidebar's Board opens the hall; the old boards' entries are gone.
func TestSidebarBoardOpensHall(t *testing.T) {
	proj, _ := setupTestProject(t)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	_, html := getBody(t, ts.URL+"/p/test-project/graph")
	assertContains(t, html,
		`href="/p/test-project/hall"`,
		`href="/p/test-project/graph"`,
		`href="/p/test-project/canvas"`)
	for _, gone := range []string{"nav.tab.board", "nav.tab.workboard", "Classic board", "Workboard"} {
		if strings.Contains(html, gone) {
			t.Errorf("the sidebar still has %q", gone)
		}
	}
}

// Canvas and graph stay classic pages: they still serve, and no Workshop
// Board page links to them.
func TestCanvasAndGraphStayClassic(t *testing.T) {
	proj, _ := setupTestProject(t)
	withMockTmuxSessions(t, nil)
	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()

	for _, path := range []string{"/canvas", "/graph"} {
		if code, _ := getBody(t, ts.URL+"/p/test-project"+path); code != http.StatusOK {
			t.Errorf("%s: status %d", path, code)
		}
	}
	for _, path := range []string{"/", "/hall", "/company", "/status", "/agents", "/systems", "/decisions", "/docs", "/issue/bug-in-login"} {
		code, html := getBody(t, ts.URL+"/p/test-project"+path)
		if code != http.StatusOK {
			t.Errorf("%s: status %d", path, code)
			continue
		}
		if strings.Contains(html, `/p/test-project/canvas`) || strings.Contains(html, `/p/test-project/graph`) {
			t.Errorf("%s: a Workshop Board page links to canvas or graph", path)
		}
	}
}
