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
