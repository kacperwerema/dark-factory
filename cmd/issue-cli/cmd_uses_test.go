package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/uses"
)

// usesRun runs `uses` with args and returns what it printed.
func usesRun(t *testing.T, asJSON bool, args ...string) string {
	t.Helper()
	ctx, out, _ := testContext(newTestProject(t))
	ctx.JSONOutput = asJSON
	if err := runUses(ctx, args); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// TestUsesListsEverySessionAndTestOnThisRepo compares `uses` with a plain
// text search of this repository's own sessions and tests, for a route and
// for a test id.
func TestUsesListsEverySessionAndTestOnThisRepo(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	var files []string
	for _, glob := range []string{"playtest/sessions/*.yaml", "internal/viewer/*_test.go"} {
		got, err := filepath.Glob(filepath.Join(root, glob))
		if err != nil || len(got) == 0 {
			t.Fatalf("%s: %d files, %v", glob, len(got), err)
		}
		files = append(files, got...)
	}
	for name, re := range map[string]*regexp.Regexp{
		"/needs-you":      regexp.MustCompile(`/p/[^/\s"]+/needs-you(["?#\s]|$)`),
		"decisions.empty": regexp.MustCompile(`(^|[^\w.])decisions\.empty([^\w.]|$)`),
		"issues.nomatch":  regexp.MustCompile(`(^|[^\w.])issues\.nomatch([^\w.]|$)`),
	} {
		var results []uses.Result
		if err := json.Unmarshal([]byte(usesRun(t, true, name, "--root", root)), &results); err != nil || len(results) != 1 {
			t.Fatalf("%s: %v, %d results", name, err, len(results))
		}
		listed := map[string]map[int]bool{}
		for _, g := range results[0].Groups {
			for _, h := range g.Hits {
				if listed[h.File] == nil {
					listed[h.File] = map[int]bool{}
				}
				listed[h.File][h.Line] = true
			}
		}
		found := 0
		for _, f := range files {
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			rel, err := filepath.Rel(root, f)
			if err != nil {
				t.Fatal(err)
			}
			rel = filepath.ToSlash(rel)
			for i, line := range strings.Split(string(src), "\n") {
				if !re.MatchString(line) {
					continue
				}
				found++
				if !listed[rel][i+1] {
					t.Errorf("uses %s misses %s:%d: %s", name, rel, i+1, strings.TrimSpace(line))
				}
			}
		}
		if found == 0 {
			t.Errorf("no session or viewer test names %s any more: pick another name for this test", name)
		}
	}
}

func TestUsesSaysWhenNobodyNamesIt(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "a.html"), `<a href="{{.Prefix}}/status/more" data-testid="issues.count">`+"\n")
	out := usesRun(t, false, "/gone", "issues.coun", "/status", "issues.count", "--root", root)
	for _, want := range []string{
		"Nothing names route /gone in 1 files.",
		"Nothing names test id issues.coun in 1 files.\nClosest listed id: issues.count\n",
		"Nothing names route /status in 1 files.\nBelow it: 1 line more, issue-cli uses '/status/'\n",
		"== test id issues.count: 1 line (1 files read) ==\nSessions: none\nTests: none\nTemplates: 1 line in 1 file\n  a.html:1  <a href",
	} {
		assertContains(t, out, want)
	}
}

func TestUsesRefusesWhatIsNoName(t *testing.T) {
	for _, args := range [][]string{{}, {"status"}} {
		ctx, _, _ := testContext(newTestProject(t))
		if err := runUses(ctx, args); err == nil {
			t.Errorf("uses %v passed", args)
		}
	}
}

// usesFixture is a checkout that names /status, /api/issues and
// page.area.element in every way uses reads: each group, the holes a name is
// built with, a shell loop, a step and a func, things below the name, a
// literal that starts it and near misses.
var usesFixture = map[string]string{
	"playtest/sessions/a.yaml": "session: a\nsteps:\n  - id: TP1\n    act:\n      - open: /p/{project}/status\n      - click: page.area.element\n" +
		"  - id: TP2\n    act:\n      - http: { path: \"/api/issues?limit=1\", contains: a }\n      - open: /p/{project}/status/more\n      - click: page.area.element.child\n",
	"playtest/scenarios/s/seed.sh": "curl \"$base/api/issues\"\nfor r in status status.json; do curl \"$base/p/x/$r\"; done\n",
	"internal/v/a_test.go":         "package v\n\nfunc TestStatus(t *testing.T) {\n\tget(ts.URL + \"/p/wb/status\")\n\tget(\"/api/issues\")\n\tfind(t, \"page.area.element\")\n}\n\n// /status is the page.\nvar x = 1\n",
	"internal/v/a.go":              "package v\n\nfunc route(rest string) {\n\tswitch {\n\tcase rest == \"status\":\n\tcase strings.HasPrefix(rest, \"status/\"):\n\t}\n\thref := prefix + \"/status\"\n\tid := \"page.area.\" + name\n\tu := fmt.Sprintf(\"/p/%s/status\", slug)\n\tmux.Handle(\"/api/issues\", h)\n\tmux.Handle(\"/api/issues/\", h)\n}\n",
	"internal/v/templates/a.html":  "<a href=\"{{.Prefix}}/status\" data-testid=\"page.area.element\">\n<a href=\"{{.Prefix}}/status-old\">\n</status>\n<b data-testid=\"page.area.elements\">\n",
	"internal/v/static/a.js":       "fetch(`/p/${slug}/status`)\nfetch('/api/issues?x=' + q)\nel.dataset.testid = 'page.area.' + id\n",
	"internal/v/static/a.css":      "/* /status */\n[data-testid=\"page.area.element\"] { color: red }\n",
	"scripts/check.sh":             "curl -s \"${base:-http://localhost:8080}/api/issues\"\ncurl \"$base/p/x/status?x=1\"\n",
	"docs/status.md":               "# Status\n\n`/p/<project>/status` shows it; see docs/status and internal/x/status.\nhttp://127.0.0.1:8080/api/issues answers JSON.\nThe page.area.element id.\n",
	"README.md":                    "Open /status.\n",
	"other/notes.md":               "/status here is not read.\n",
	"node_modules/x/a.js":          "'/status'\n",
}

// TestUsesOutputIsGolden holds what uses prints for a fixed checkout, text
// and JSON, byte for byte: a faster scan must print the same.
// USES_GOLDEN=update rewrites testdata/uses-golden.txt.
func TestUsesOutputIsGolden(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	for f, src := range usesFixture {
		full := filepath.Join(root, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, full, src)
	}
	args := []string{"/status", "/api/issues", "page.area.element", "--root", root}
	got := usesRun(t, false, args...) + "\n" + usesRun(t, true, args...)
	golden := filepath.Join("testdata", "uses-golden.txt")
	if os.Getenv("USES_GOLDEN") == "update" {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("uses printed\n%s\nwant (%s)\n%s", got, golden, want)
	}
}
