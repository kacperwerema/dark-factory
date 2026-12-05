package uses

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// lineMatch is how one line of a file with ext names arg.
func lineMatch(t *testing.T, arg, file, line string) match {
	t.Helper()
	n, err := Parse(arg)
	if err != nil {
		t.Fatal(err)
	}
	if !anyKey([]Name{n}, line) {
		return none
	}
	if n.Kind == Route {
		norm := normalise
		if filepath.Ext(file) == ".sh" {
			norm = shellNormalise
		}
		return n.matchRoutes(routeTokens(norm(line), filepath.Ext(file) == ".go"))
	}
	return n.matchIDs(idTokens(normalise(line)))
}

func TestRouteMatches(t *testing.T) {
	for _, c := range []struct {
		arg, file, line string
		want            match
	}{
		{"/status", "s.yaml", `- open: /p/{project}/status`, exact},
		{"/p/acme/status", "s.yaml", `- open: "/p/{project}/status"`, exact},
		{"/status", "s.yaml", `- http: { path: "/p/{project}/status?x=1", contains: a }`, exact},
		{"/status", "a_test.go", `getBody(t, ts.URL+"/p/wb/status")`, exact},
		{"/status", "a.go", `href := prefix + "/status"`, exact},
		{"/status", "a.go", `"/p/"+slug+"/status"`, exact},
		{"/status", "a.go", `fmt.Sprintf("/p/%s/status", slug)`, exact},
		{"/status", "a.html", `<a href="{{.Prefix}}/status">`, exact},
		{"/status", "a.js", "fetch(`/p/${slug}/status`)", exact},
		{"/status", "a.md", "`/p/<project>/status` shows", exact},
		{"/status", "a.md", "http://127.0.0.1:8080/p/x/status", exact},
		{"/status", "a.go", `case rest == "status" && r.Method == http.MethodGet:`, exact},
		{"/hall/", "a.go", `strings.HasPrefix(rest, "hall/station/")`, exact},
		{"/hall", "a.go", `strings.HasPrefix(rest, "hall/station/")`, below},
		{"/status", "s.yaml", `- open: /p/{project}/status.json`, none},
		{"/status", "s.yaml", `- open: /p/{project}/status-old`, none},
		{"/status", "s.yaml", `- open: /p/{project}/issue/status`, none},
		{"/status", "a.md", "see docs/status and internal/x/status", none},
		{"/section", "a.html", "</section>", none},
		{"/status", "a.html", `<a href="{{.Prefix}}/{{.Page}}">`, none},
		{"/nobody", "a.css", "/* ---- a ---- */", none},
		{"/issue/ui/gated", "a.go", `get("/p/wb/issue/" + slug)`, start},
		{"/issue/*/gated", "s.yaml", "- open: /p/{project}/issue/ui/gated", exact},
		{"?classic=1", "s.yaml", "- open: /p/{project}/issue/a?tab=x&classic=1", exact},
		{"?classic=1", "a.go", `url + "?classic=1"`, exact},
		{"?classic=1", "s.yaml", "- open: /p/{project}/issue/a?classic=10", none},
		{"/board?classic=1", "a.html", `href="{{.Prefix}}/board?all=1&amp;classic=1"`, exact},
		{"/board?classic=1", "s.yaml", "- open: /p/{project}/board", none},
		{"/status", "a.sh", `curl "$base/p/sec/status"`, exact},
		{"/status", "a.sh", `curl "${BASE}/p/$slug/status"`, exact},
		{"/status", "a.sh", `curl "${BASE:-http://127.0.0.1:8080}/p/x/status"`, exact},
		{"/status", "a.sh", `curl "http://127.0.0.1:$port/status"`, exact},
		{"/status", "a.sh", `curl "$(base_url)/p/x/status"`, exact},
		{"/status", "a.sh", `curl "$1/status"`, exact},
		{"/status", "a.sh", `curl "$base"/p/x/status`, exact},
		{"/issue/*/approve", "a.sh", `curl "$base/p/sec/issue/$slug/approve"`, exact},
		{"?classic=1", "a.sh", `curl "$url?classic=1"`, exact},
		{"/status", "a.sh", `curl "$base/p/sec/$route"`, none},
		{"/status", "a.sh", `sh scripts/status`, none},
	} {
		if got := lineMatch(t, c.arg, c.file, c.line); got != c.want {
			t.Errorf("%s in %s: got %d, want %d", c.arg, c.line, got, c.want)
		}
	}
}

func TestIDMatches(t *testing.T) {
	for _, c := range []struct {
		arg, line string
		want      match
	}{
		{"hall.head", `- click: hall.head`, exact},
		{"hall.head", `- check: { visible: [hall.head, hall.foot] }`, exact},
		{"hall.head", `layout_ignore: [hall.head]`, exact},
		{"hall.head", `<h1 data-testid="hall.head">`, exact},
		{"hall.head", `document.querySelector('[data-testid="hall.head"]')`, exact},
		{"hall.head", `- click: hall.head.title`, below},
		{"hall.head.", `- click: hall.head.title`, exact},
		{"hall.", `- click: hall.head.title`, exact},
		{"hall.head", `- click: hall.header`, none},
		{"hall.head", `- click: old.hall.head`, none},
		{"hall.head", `b.Text = "back to the hall."`, none},
		{"hall.row.a.name", `<b data-testid="hall.row.{{tid .Slug}}.name">`, exact},
		{"hall.row.*.name", `- click: hall.row.some-slug.name`, exact},
		{"hall.row.#", `- click: hall.row.3`, exact},
		{"hall.row.#", `- click: hall.row.first`, none},
		{"hall.row.a.name", "`hall.row.`+id+`.name`", start},
		{"hall.row.a", `el.dataset.testid = 'hall.row.' + id`, start},
		{"hall.row.a", `fmt.Sprintf("hall.row.%s", id)`, exact},
	} {
		if got := lineMatch(t, c.arg, "x", c.line); got != c.want {
			t.Errorf("%s in %s: got %d, want %d", c.arg, c.line, got, c.want)
		}
	}
}

func TestParseRefusesWhatIsNeither(t *testing.T) {
	for _, arg := range []string{"status", "Hall.Head", "/", "/p/x/", "?", ""} {
		if n, err := Parse(arg); err == nil {
			t.Errorf("Parse(%q) = %+v, want an error", arg, n)
		}
	}
}

func TestScanGroupsWithStepAndFunc(t *testing.T) {
	root := t.TempDir()
	var files []string
	for f, src := range map[string]string{
		"playtest/sessions/a.yaml":  "session: a\nsteps:\n  - id: TP2\n    act:\n      - open: /p/{project}/hall\n      - click: hall.head\n  - id: TP3\n    act:\n      - open: /p/{project}/hall/ci\n",
		"internal/v/a_test.go":      "package v\n\nfunc TestHall(t *testing.T) {\n\tget(\"/p/x/hall\")\n}\n\n// /hall is the board.\nvar x = 1\n",
		"internal/v/a.html":         "<b data-testid=\"hall.head\">\n",
		"node_modules/x/a.js":       "'/hall'\n",
		"playtest/scenarios/s/a.md": "nothing\n",
	} {
		full := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		files = append(files, f, f) // an unmerged file is listed twice
	}
	files = append(files, "internal/v/deleted.go")
	var names []Name
	for _, a := range []string{"/hall", "hall.head", "hall.gone"} {
		n, err := Parse(a)
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	got, err := Scan(root, files, names)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, r := range got {
		lines = append(lines, fmt.Sprintf("%s %s files=%d below=%d", r.Kind, r.Name, r.Files, r.BelowLines))
		for _, g := range r.Groups {
			lines = append(lines, g.Group)
			for _, h := range g.Hits {
				lines = append(lines, fmt.Sprintf("  %s:%d %s", h.File, h.Line, h.In))
			}
		}
	}
	want := []string{
		"route /hall files=4 below=1",
		"Sessions", "  playtest/sessions/a.yaml:5 TP2",
		"Tests", "  internal/v/a_test.go:4 TestHall", "  internal/v/a_test.go:7 ",
		"test id hall.head files=4 below=0",
		"Sessions", "  playtest/sessions/a.yaml:6 TP2",
		"Tests",
		"Templates", "  internal/v/a.html:1 ",
		"test id hall.gone files=4 below=0",
		"Sessions", "Tests",
	}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}

func TestGroupOfShellScripts(t *testing.T) {
	for file, want := range map[string]string{
		"scripts/security-check.sh":             Shell,
		"install.sh":                            Shell,
		"internal/checks/lib/steps.sh":          Shell,
		"playtest/scenarios/a/files/check.sh":   Scenarios,
		"playtest/scenarios/a/files/check.yaml": Scenarios,
		"node_modules/x/a.sh":                   "",
		"a/vendor/x/a.sh":                       "",
		"a.js":                                  Scripts,
		"Makefile":                              "",
		".github/workflows/ci.yml":              "",
	} {
		if got := GroupOf(file); got != want {
			t.Errorf("GroupOf(%s) = %q, want %q", file, got, want)
		}
	}
}

// shellLines is the lines of a shell script with src that name arg.
func shellLines(t *testing.T, arg, src string) []int {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.sh"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	n, err := Parse(arg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Scan(root, []string{"a.sh"}, []Name{n})
	if err != nil {
		t.Fatal(err)
	}
	lines := []int{}
	for _, g := range got[0].Groups {
		for _, h := range g.Hits {
			if g.Group != Shell {
				t.Errorf("%s:%d is in %s", h.File, h.Line, g.Group)
			}
			lines = append(lines, h.Line)
		}
	}
	return lines
}

func TestShellLoopOverRoutes(t *testing.T) {
	const src = `for route in retros/review lead.json \
	"issue/probe/approve"; do
	curl "$base/p/sec/$route"
done
for f in docs/status yolo/on; do
	cat "$repo/$f"
done
for p in data.json a.json; do
	curl "$base/p/sec/page-raw/$p"
done
echo lead.json
`
	for arg, want := range map[string][]int{
		"/retros/review":        {1},
		"/lead.json":            {1},
		"/issue/*/approve":      {2},
		"/yolo/on":              {}, // a file loop: its variable follows no /p/<project>/
		"/page-raw/data.json":   {9},
		"/data.json":            {},
		"/issue/probe/dispatch": {},
	} {
		if got := shellLines(t, arg, src); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: lines %v, want %v", arg, got, want)
		}
	}
}

// TestScanListsSecurityCheck reads this repository's own security check: the
// routes it requests, straight and in a loop, are listed.
func TestScanListsSecurityCheck(t *testing.T) {
	src, err := os.ReadFile("../../scripts/security-check.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range []string{"/issues/create", "/lead.json", "/retros/review", "/owner/pair", "/issue/*/yolo-review"} {
		if len(shellLines(t, arg, string(src))) == 0 {
			t.Errorf("uses %s lists no line of scripts/security-check.sh", arg)
		}
	}
}
