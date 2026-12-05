package viewer

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// setupStationApprovals is a project whose design status has a handoff gate
// (backlog, then in progress), a direct one and two optional ones (one with
// its own label), one issue with a table and one at a status that has only an
// optional gate. The gate into in progress is owner_only.
func setupStationApprovals(t *testing.T) tracker.Project {
	t.Helper()
	dir := t.TempDir()
	issues := filepath.Join(dir, "issues")
	if err := os.MkdirAll(issues, 0755); err != nil {
		t.Fatal(err)
	}
	gate := func(from, to, extra string, ownerOnly bool) string {
		g := fmt.Sprintf("  - from: %q\n    to: %q\n%s    actions:\n      - type: \"require_human_approval\"\n        status: %q\n", from, to, extra, to)
		if ownerOnly {
			g += "        owner_only: true\n"
		}
		return g
	}
	wf := `statuses:
  - name: "in design"
  - name: "backlog"
  - name: "in progress"
  - name: "experiment"
    optional: true
    description: "Try it first"
  - name: "waiting"
    optional: true
    description: "Parked on a team"
  - name: "done"

transitions:
` + gate("in design", "backlog", "", false) + gate("in design", "in progress", "", true) + gate("in design", "experiment", "", true) +
		gate("in design", "waiting", "    cta_label: \"Block on the platform team\"\n", false) +
		gate("backlog", "in progress", "", true) + gate("in progress", "waiting", "", false)
	wfPath := filepath.Join(dir, "workflow.yaml")
	write := func(path, s string) {
		if err := os.WriteFile(path, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(wfPath, wf)
	write(filepath.Join(issues, "gated.md"), "---\ntitle: \"Gated\"\nstatus: \"in design\"\n---\n\nFirst block.\n\nSecond block.\n\n> quoted\n>\n> ## Not a section\n\n## Findings\n\nThe rows:\n\n<!-- data statuses=open,resolved tiers=critical,nice -->\n\n## After\n\nLast block.\n")
	write(filepath.Join(issues, "divert.md"), "---\ntitle: \"Divert\"\nstatus: \"in progress\"\n---\n\nBody.\n")
	return tracker.Project{Name: "Test", Slug: "test", IssueDir: issues, WorkflowFile: wfPath}
}

// TestStationOffersOptionalApprovalsAndApproveThen (G64): the stamp offers
// each required approval, approve-then under the
// handoff status only, and each optional approval in its own fold.
func TestStationOffersOptionalApprovalsAndApproveThen(t *testing.T) {
	p := setupStationApprovals(t)
	withMockTmuxSessions(t, nil)
	ts := newTestServer(t, []tracker.Project{p})
	defer ts.Close()
	url := ts.URL + "/p/test/issue/gated"

	_, html := getBody(t, url)
	assertContains(t, html,
		`id="approve-in-progress" data-testid="station.stamp.option.in_progress"`,
		`id="approve-backlog" data-testid="station.stamp.option.backlog"`,
		`id="approve-then-backlog" data-testid="station.stamp.then.backlog"`,
		`value="backlog" data-then="in progress">I approve backlog, and then in progress`,
		`data-testid="station.stamp.optional.experiment"`, `<summary>Divert to experiment: Try it first</summary>`,
		`<summary>Block on the platform team</summary>`, `id="approve-waiting"`,
	)
	if strings.Contains(html, `station.stamp.then.in_progress`) || strings.Contains(html, `class="wb-stamp-divert" open`) {
		t.Error("approve-then is for a handoff status only, and an unset optional approval starts folded")
	}
	// Approve-then, as the stamp posts it, shows as stamped.
	pagePost(t, url+"/approve", `{"status":"backlog","then":"in progress","words":""}`)
	_, html = getBody(t, url)
	assertContains(t, html, `value="backlog" data-then="in progress" checked data-stamped`, `Take the stamp back`)
	if strings.Contains(html, `value="backlog" checked`) {
		t.Error("the plain approval is marked as well as approve-then")
	}
	// An optional approval opens its fold.
	pagePost(t, url+"/approve", `{"status":"waiting","then":""}`)
	_, html = getBody(t, url)
	assertContains(t, html, `<details class="wb-stamp-divert" open data-testid="station.stamp.optional.waiting">`, `value="waiting" checked data-stamped`)

	// Only an optional approval: a quiet panel, a stamp, nothing to send back.
	_, html = getBody(t, ts.URL+"/p/test/issue/divert")
	assertContains(t, html, `Optional moves`, `type="checkbox" name="status" value="waiting"`, `data-testid="station.stamp.go"`)
	if strings.Contains(html, `wb-move--on`) || strings.Contains(html, `station.stamp.back`) {
		t.Error("an optional approval must not read as waiting on the owner")
	}
}

// TestStationApprovalsRefuseWithoutTheOwner: every choice the stamp
// offers, owner_only ones included, posted by a caller without the owner's
// credential is refused and writes nothing; the owner's own cookie passes.
func TestStationApprovalsRefuseWithoutTheOwner(t *testing.T) {
	p := setupStationApprovals(t)
	withMockTmuxSessions(t, nil)
	srv, err := NewServer([]tracker.Project{p})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(p.IssueDir, "gated.md")
	before, _ := os.ReadFile(path)
	bodies := []string{
		`{"status":"backlog","then":"","words":"go"}`,
		`{"status":"backlog","then":"in progress","words":"go"}`,
		`{"status":"in progress","then":""}`,
		`{"status":"experiment","then":""}`,
		`{"status":"waiting","then":""}`,
	}
	from := func() map[string]string {
		return map[string]string{"Sec-Fetch-Site": "same-origin", "Sec-Fetch-Mode": "cors", "Origin": "http://127.0.0.1:8080", "Referer": "http://127.0.0.1:8080/p/test/issue/gated"}
	}
	callers := map[string]struct {
		headers func() map[string]string
		cookies []*http.Cookie
	}{
		"a worker's curl": {headers: func() map[string]string { return nil }},
		"forged browser":  {headers: from},
		"made-up cookie":  {headers: from, cookies: []*http.Cookie{{Name: ownerCookie, Value: strings.Repeat("ab", 32)}}},
	}
	for name, c := range callers {
		for _, body := range bodies {
			rec := ownerDo(srv, "POST", "/p/test/issue/gated/approve", body, c.headers(), c.cookies...)
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), ownerRefused) {
				t.Errorf("%s: %s = %d %q, want 403", name, body, rec.Code, rec.Body)
			}
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Fatalf("a refused approval changed the issue:\n%s", after)
	}
	// The owner passes, with the follow-up.
	rec := ownerDo(srv, "POST", "/p/test/issue/gated/approve", bodies[1], from(), pairOwner(t, srv))
	var got approvalResponse
	json.NewDecoder(rec.Body).Decode(&got)
	if rec.Code != 200 || got.HumanApproval != "backlog" || got.QueuedApproval != "in progress" {
		t.Errorf("the owner's approve-then = %d %+v", rec.Code, got)
	}
}

// TestStationBodyCommentsAndDataTable (G76): the body says which block each
// part starts at, a comment on a block is
// read and saved from the station, and the data table is drawn at its marker.
func TestStationBodyCommentsAndDataTable(t *testing.T) {
	p := setupStationApprovals(t)
	withMockTmuxSessions(t, nil)
	path := filepath.Join(p.IssueDir, "gated.md")
	for _, e := range [][3]string{{"A <b>row</b>", "open", "critical"}, {"Another", "odd", ""}} {
		if _, err := tracker.AddEntryWithTier(path, e[0], e[1], e[2]); err != nil {
			t.Fatal(err)
		}
	}
	if err := tracker.SetEntryComment(path, 1, "see github.com/o/r/pull/7."); err != nil {
		t.Fatal(err)
	}
	ts := newTestServer(t, []tracker.Project{p})
	defer ts.Close()
	url := ts.URL + "/p/test/issue/gated"

	_, html := getBody(t, url)
	assertContains(t, html,
		`data-comments-url="/p/test/issue/gated/comments"`, `<script src="/static/station-body.js"></script>`,
		// Blocks 0-2 and the quote's heading is no section: Findings is block 3.
		`data-block-start="0"`, `data-testid="station.fullbody.section.findings"`, `data-block-start="4"`,
		// 4 the line, 5 the table, 6 After's heading.
		`data-block-start="7"`,
		`data-bd="/p/test/issue/gated/data/"`, `data-testid="station.data.row.1"`, `A &lt;b&gt;row&lt;/b&gt;`,
		`data-testid="station.data.tier.1"`, `<option value="critical" selected>critical</option>`,
		`<option value="odd" selected>odd</option>`, `href="https://github.com/o/r/pull/7" target="_blank"`,
	)
	for _, bad := range []string{`classic`, `data-bd-slot`, `section.not_a_section`} {
		if strings.Contains(html, bad) {
			t.Errorf("the station's body still has %q", bad)
		}
	}
	// The table sits between its section's line and the next section.
	line, table, after := strings.Index(html, "The rows:"), strings.Index(html, `data-testid="station.data"`), strings.Index(html, `id="body-after"`)
	if !(line < table && table < after) {
		t.Errorf("the table is not at its marker: line %d, table %d, next section %d", line, table, after)
	}

	// A comment on block 4, as the station posts it, and what it reads back.
	resp := pagePost(t, url+"/comments", `{"block":4,"text":"Say which rows"}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("comment = %d", resp.StatusCode)
	}
	_, list := getBody(t, url+"/comments")
	var got []tracker.Comment
	if err := json.Unmarshal([]byte(list), &got); err != nil || len(got) != 1 || got[0].Block != 4 || got[0].Text != "Say which rows" {
		t.Fatalf("comments = %s (%v)", list, err)
	}

	// Rows with no marker follow the body; no rows and no marker, no table.
	divert := filepath.Join(p.IssueDir, "divert.md")
	if _, html := getBody(t, ts.URL+"/p/test/issue/divert"); strings.Contains(html, `data-testid="station.data"`) {
		t.Error("a table without rows or marker")
	}
	if _, err := tracker.AddEntryWithTier(divert, "Only", "open", ""); err != nil {
		t.Fatal(err)
	}
	if _, html := getBody(t, ts.URL+"/p/test/issue/divert"); !strings.Contains(html, `data-testid="station.data.row.1"`) || strings.Contains(html, `station.data.tier_filter`) {
		t.Error("rows with no marker: want the table after the body, no tier")
	}
}

// An empty body has block 0, "No description provided.": issue-cli writes an
// issue's comments there, so on the station they keep a place
// (ui/remove-the-classic-issue-page-classic1#D-1). A body of one HTML comment
// is as empty. A comment past the end of the body is drawn by
// static/station-body.js (playtest classic-issue-removed).
func TestStationEmptyBodyKeepsBlockZero(t *testing.T) {
	p, _ := setupTestProject(t)
	for name, body := range map[string]string{"bare": "", "hidden": "<!-- a note -->\n", "heading": "## Only a heading\n"} {
		if err := os.WriteFile(filepath.Join(p.IssueDir, name+".md"), []byte("---\ntitle: \""+name+"\"\nstatus: \"idea\"\n---\n\n"+body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	withMockTmuxSessions(t, nil)
	ts := newTestServer(t, []tracker.Project{p})
	defer ts.Close()
	const block0 = `<div class="wb-md wb-st-md" data-block-start="0"><p>No description provided.</p></div>`
	for _, name := range []string{"bare", "hidden"} {
		_, html := getBody(t, ts.URL+"/p/test-project/issue/"+name)
		if strings.Count(html, "data-block-start=") != 1 || !strings.Contains(html, block0) {
			t.Errorf("%s: want one block, 0, No description provided.", name)
		}
	}
	if _, html := getBody(t, ts.URL+"/p/test-project/issue/heading"); strings.Contains(html, "No description provided") {
		t.Error("a body with a heading is not empty")
	}
}
