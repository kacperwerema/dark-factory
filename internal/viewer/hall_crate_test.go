package viewer

import (
	"html"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// hallCrateHTML cuts one crate's row (its link and the block under it) out of
// the hall: from its link to the next crate, or the end of its station.
func hallCrateHTML(t *testing.T, page, slug string) string {
	t.Helper()
	for _, row := range strings.Split(page, `<div class="wb-crate-row">`)[1:] {
		if strings.Contains(row, `<span class="wb-crate-slug">`+slug+`</span>`) {
			row, _, _ = strings.Cut(row, `<div class="wb-hst-who"`)
			return row
		}
	}
	t.Fatalf("no crate %s", slug)
	return ""
}

var (
	tagRE     = regexp.MustCompile(`<[^>]*>`)
	markerRE  = regexp.MustCompile(`(?s)data-testid="marker\.([a-z-]+)"[^>]*>(.*?)</(?:a|span)>`)
	hallBitRE = regexp.MustCompile(`(?s)data-testid="hall\.crate\.field">(.*?)</span>`)
	scoreRE   = regexp.MustCompile(`⚡ [0-9.]+`)
	hallAgeRE = regexp.MustCompile(`<span class="wb-crate-age( wb-crate-age--old)?" [^>]*>([^<]*)</span>`)
)

// texts is the first group of each match, without markup.
func texts(re *regexp.Regexp, s string) []string {
	var out []string
	for _, m := range re.FindAllStringSubmatch(s, -1) {
		out = append(out, html.UnescapeString(strings.TrimSpace(tagRE.ReplaceAllString(m[1], ""))))
	}
	return out
}

// The hall's crates say what the classic cards said: the board's fields and
// score, the workboard's markers, time in status, epic progress and stopped
// agent; and the stations their badges.
func TestHallCratesShowTheirDetails(t *testing.T) {
	now := time.Now()
	f := markerFixture(t, now)
	wf, err := os.ReadFile(f.proj.WorkflowFile)
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Replace(string(wf), `- name: "idea"`, "- name: \"idea\"\n    optional: true\n    global: true", 1)
	if text == string(wf) {
		t.Fatal("the fixture's workflow has no idea status to mark")
	}
	text += "\nboard:\n  card_fields: [system, labels, priority, type, team]\nscoring:\n  enabled: true\n  formula:\n    priority:\n      high: 40\n"
	if err := os.WriteFile(f.proj.WorkflowFile, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	f.paths["fields"] = writeWorkbenchIssue(t, f.proj.IssueDir, "fields", "in progress", "priority: \"high\"\nteam: \"blue\"\nlabels:\n  - one\n  - two\n", "A card with every field.")
	stubAgentsGit(t)
	stubLeadPane(t, "")
	withMockTmuxSessions(t, []AgentSession{{Name: "agent-asked"}})
	ts := newTestServer(t, []tracker.Project{f.proj})
	defer ts.Close()

	code, hall := getBody(t, ts.URL+"/p/wb/hall")
	if code != http.StatusOK {
		t.Fatalf("hall %d", code)
	}
	if strings.Contains(hall, "ZgotmplZ") {
		t.Error("html/template rejected a value (ZgotmplZ)")
	}
	// Crates past the hall's cap are on their station's page.
	crate := func(slug, status string) string {
		if strings.Contains(hall, `<span class="wb-crate-slug">`+slug+`</span>`) {
			return hallCrateHTML(t, hall, slug)
		}
		_, part := getBody(t, ts.URL+"/p/wb/hall/station/"+hallPartKey(status))
		return hallCrateHTML(t, part, slug)
	}

	// The wants are what the classic cards showed of these issues when the
	// pages went. A question is the crate's ? tag. An empty age is a fresh
	// file: not old.
	seen := map[string]bool{}
	for _, want := range []struct{ slug, status, fields, score, age, markers, parts string }{
		{"ready", "in design", "Economy", "", "3 h", "gate approve backlog · 3 h", ""},
		{"unready", "in design", "Economy", "", "", "", ""},
		{"waits", "in progress", "Economy", "", "2 d old", "blocked-on blocked on ready", "epic|stopped"},
		{"freed", "backlog", "Economy", "", "", "unblocked child-done done|blocked-on blocked on nope (not found)", ""},
		{"revise", "backlog", "Economy|needs-revision", "", "", "needs-revision needs revision", ""},
		{"revise-why", "backlog", "Economy", "", "", "needs-revision needs revision · D-5", ""},
		{"epic", "in progress", "Economy", "", "", "gate approve done", "epic|stopped"},
		{"asked", "in progress", "Economy", "", "", "", ""},
		{"fields", "in progress", "Economy|one|two|high|blue", "⚡ 40", "", "gate approve done", "stopped"},
		{"other", "backlog", "Economy", "", "", "", ""},
	} {
		c := crate(want.slug, want.status)
		if got := strings.Join(texts(hallBitRE, c), "|"); got != want.fields {
			t.Errorf("%s: fields %q, want %q", want.slug, got, want.fields)
		}
		if got := scoreRE.FindString(c); got != want.score {
			t.Errorf("%s: score %q, want %q", want.slug, got, want.score)
		}
		age := ""
		if m := hallAgeRE.FindStringSubmatch(c); m != nil {
			age = m[2]
			if m[1] != "" {
				age += " old"
			}
		}
		if age != want.age && (want.age != "" || age == "" || strings.HasSuffix(age, " old")) {
			t.Errorf("%s: time %q, want %q", want.slug, age, want.age)
		}
		var marks []string
		for _, m := range markerRE.FindAllStringSubmatch(c, -1) {
			seen[m[1]] = true
			marks = append(marks, strings.TrimSuffix(m[1]+" "+m[2], " · now"))
		}
		if got := strings.Join(marks, "|"); got != want.markers {
			t.Errorf("%s: markers %q, want %q", want.slug, got, want.markers)
		}
		var parts []string
		for _, part := range []string{"epic", "stopped"} {
			if strings.Contains(c, "hall.crate."+part) {
				parts = append(parts, part)
			}
		}
		if got := strings.Join(parts, "|"); got != want.parts {
			t.Errorf("%s: parts %q, want %q", want.slug, got, want.parts)
		}
		// The details' links stand outside the crate's own link.
		link, _, _ := strings.Cut(c, "</a>")
		if strings.Count(link, "<a ") != 1 {
			t.Errorf("%s: a link inside the crate's link:\n%s", want.slug, link)
		}
	}
	for _, kind := range []string{"gate", "blocked-on", "unblocked", "needs-revision"} {
		if !seen[kind] {
			t.Errorf("no fixture issue shows marker %s, so this test proves nothing about it", kind)
		}
	}

	// "waits" is two days in progress: old.
	if c := crate("waits", "in progress"); !strings.Contains(c, "wb-crate-age--old") {
		t.Errorf("waits is not old:\n%s", c)
	}
	if c := crate("fields", "in progress"); !strings.Contains(c, ">blue<") || !strings.Contains(c, ">one<") || !strings.Contains(c, ">two<") || !strings.Contains(c, ">high<") || scoreRE.FindString(c) != "⚡ 40" {
		t.Errorf("fields lacks its fields:\n%s", c)
	}

	// The badges: idea is optional and global, the others neither.
	for _, b := range []string{"hall.station.optional", "hall.station.global"} {
		if n := strings.Count(hall, `data-testid="`+b+`"`); n != 1 {
			t.Errorf("%s drawn %d times on the hall, want 1 (idea)", b, n)
		}
		_, part := getBody(t, ts.URL+"/p/wb/hall/station/idea")
		if !strings.Contains(part, b) {
			t.Errorf("the idea station's page lacks %s", b)
		}
	}
}

// A department file that does not load shows its error on the hall;
// Product's hall and the switch still work.
func TestHallWorkflowErrorBanner(t *testing.T) {
	p := hallDeptProject(t)
	if err := os.WriteFile(p.Departments[0].Workflow, []byte("statuses: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := hallEditServer(t, p)
	code, page := getBody(t, base+"/p/agents/hall?department=marketing")
	if code != http.StatusOK {
		t.Fatalf("hall of a broken file: %d\n%s", code, page)
	}
	m := regexp.MustCompile(`role="alert" data-testid="hall\.error">([^<]*)</div>`).FindStringSubmatch(page)
	if m == nil || !strings.Contains(m[1], "department Marketing") || !strings.Contains(m[1], "marketing.yaml") {
		t.Errorf("the hall's error is %q:\n%s", m, page)
	}
	if !strings.Contains(page, `data-testid="hall.switch"`) || strings.Contains(page, `data-testid="hall.line"`) {
		t.Error("the broken hall keeps the switch and draws no line")
	}
	// A station of it still answers the error; Product's hall has no banner.
	if code, _ := getBody(t, base+"/p/agents/hall/station/draft?department=marketing"); code != http.StatusInternalServerError {
		t.Errorf("a station of a broken file: %d, want 500", code)
	}
	if _, prod := getBody(t, base+"/p/agents/hall"); strings.Contains(prod, "hall.error") || !strings.Contains(prod, `data-testid="hall.line"`) {
		t.Error("Product's hall shows the banner or lost its line")
	}
}

// The switch filters the hall: each side draws its own workflow's issues and
// none of the other's.
func TestHallSwitchFilters(t *testing.T) {
	p := hallDeptProject(t)
	// Marketing's line shares a status with Product's, so the status alone
	// can't keep the two apart.
	if err := os.WriteFile(p.Departments[0].Workflow, []byte("statuses:\n  - name: \"brief\"\n  - name: \"in progress\"\n  - name: \"done\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	post := "---\ntitle: \"Spring post\"\nstatus: \"in progress\"\ndepartment: Marketing\n---\n\nBody.\n"
	if err := os.WriteFile(filepath.Join(p.IssueDir, "spring-post.md"), []byte(post), 0o644); err != nil {
		t.Fatal(err)
	}
	base := hallEditServer(t, p)
	slugs := func(url string) map[string]bool {
		_, page := getBody(t, url)
		out := map[string]bool{}
		for _, m := range regexp.MustCompile(`<span class="wb-crate-slug">([^<]*)</span>`).FindAllStringSubmatch(page, -1) {
			out[m[1]] = true
		}
		return out
	}
	_, prod := getBody(t, base+"/p/agents/hall")
	sw := regexp.MustCompile(`(?s)data-testid="hall.switch">(.*?)</nav>`).FindStringSubmatch(prod)
	if sw == nil {
		t.Fatal("no switch on Product's hall")
	}
	to := regexp.MustCompile(`href="([^"]*)"`).FindStringSubmatch(sw[1])
	if to == nil {
		t.Fatalf("the switch links nowhere:\n%s", sw[1])
	}
	product, marketing := slugs(base+"/p/agents/hall"), slugs(base+html.UnescapeString(to[1]))
	if len(marketing) != 1 || !marketing["spring-post"] {
		t.Errorf("Marketing's hall draws %v, want spring-post alone", marketing)
	}
	if len(product) == 0 || product["spring-post"] {
		t.Errorf("Product's hall draws %v, want its own issues only", product)
	}
}
