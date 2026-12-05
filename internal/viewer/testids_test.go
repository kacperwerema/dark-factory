package viewer

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/kacperwerema/dark-factory/internal/testids"
)

// pageTestIDs scans the pages' sources for the data-testids they declare:
// templates and static scripts, by file.
func pageTestIDs(t *testing.T, templates, static fs.FS) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, src := range []struct {
		fsys fs.FS
		glob string
		scan func(string) []string
	}{
		{templates, "templates/*.html", testids.ScanTemplate},
		{static, "static/*.js", testids.ScanScript},
	} {
		files, err := fs.Glob(src.fsys, src.glob)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			text, err := fs.ReadFile(src.fsys, f)
			if err != nil {
				t.Fatal(err)
			}
			out[f] = src.scan(string(text))
		}
	}
	return out
}

// TestTemplateTestIDs keeps the pages and internal/testids in step: every
// data-testid a template or static script declares must be listed, and every
// listed id must be used by some template or script. Playtest sessions
// validate their targets against the list, so drift here would let a session
// point at nothing.
func TestTemplateTestIDs(t *testing.T) {
	var used []string
	for f, ids := range pageTestIDs(t, templateFS, staticFS) {
		for _, id := range ids {
			used = append(used, id)
			if !testids.Known(id) {
				t.Errorf("%s: data-testid %q is not listed in internal/testids/ (one file per page)", f, id)
			}
		}
	}
	for _, entry := range testids.IDs {
		found := false
		for _, id := range used {
			if testids.Compatible(entry, id) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("internal/testids lists %q but no template or static script uses it", entry)
		}
	}
}

// TestStaticScriptTestIDsAreScanned: an id only a static script names is
// found, so TestTemplateTestIDs wants it listed and counts it as used; an id
// a script only looks up is not.
func TestStaticScriptTestIDsAreScanned(t *testing.T) {
	got := pageTestIDs(t, fstest.MapFS{}, fstest.MapFS{"static/x.js": {Data: []byte(`
a.setAttribute('data-testid', 'page.attr');
b = el('p', { role: 'status', 'data-testid': 'page.map' });
c.dataset.testid = 'page.row.' + i;
d.innerHTML = '<b data-testid="page.markup"></b>';
document.querySelector('[data-testid="page.lookup"]');
`)}})["static/x.js"]
	slices.Sort(got)
	if want := []string{"page.attr", "page.map", "page.markup", "page.row.*"}; !slices.Equal(got, want) {
		t.Errorf("drawn ids = %v, want %v", got, want)
	}

	// The board's own: station.js draws the dispatch override, and no
	// template does.
	ids := pageTestIDs(t, templateFS, staticFS)
	if !slices.Contains(ids["static/station.js"], "station.dispatch.force") {
		t.Errorf("static/station.js ids = %v, want station.dispatch.force", ids["static/station.js"])
	}
}

// TestFixtureTestIDs does the same for testids.FixtureIDs against the
// scenario project pages (playtest/scenarios/*/root/**/*.html), which
// sessions check by opening the raw page.
func TestFixtureTestIDs(t *testing.T) {
	var used []string
	err := filepath.WalkDir(repoPath("playtest", "scenarios"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") || !strings.Contains(filepath.ToSlash(path), "/root/") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, id := range testids.ScanTemplate(string(src)) {
			used = append(used, id)
			if !slices.Contains(testids.FixtureIDs, id) {
				t.Errorf("%s: data-testid %q is not listed in testids.FixtureIDs", path, id)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range testids.FixtureIDs {
		if !slices.Contains(used, entry) {
			t.Errorf("testids.FixtureIDs lists %q but no scenario page uses it", entry)
		}
	}
}

// TestStubTestIDs checks testids.StubIDs against the playtest stubs that
// draw them (setAttribute('data-testid', …) in cmd/playtest/assets/stubs).
func TestStubTestIDs(t *testing.T) {
	files, err := filepath.Glob(repoPath("cmd", "playtest", "assets", "stubs", "*.js"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no stubs: %v", err)
	}
	drawn := regexp.MustCompile(`setAttribute\('data-testid', '([^']+)'\)`)
	var used []string
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range drawn.FindAllStringSubmatch(string(src), -1) {
			used = append(used, m[1])
			if !slices.Contains(testids.StubIDs, m[1]) {
				t.Errorf("%s draws data-testid %q, not listed in testids.StubIDs", f, m[1])
			}
		}
	}
	for _, entry := range testids.StubIDs {
		if !slices.Contains(used, entry) {
			t.Errorf("testids.StubIDs lists %q but no stub draws it", entry)
		}
	}
}
