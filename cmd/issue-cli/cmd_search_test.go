package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/shell"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// searchProject has an issue matching TestFlaky in its body, one only in its
// comments, one in both and one nowhere.
func searchProject(t *testing.T, commentOnly int) *tracker.Project {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "issues")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string, comments ...string) {
		var cs []tracker.Comment
		for i, text := range comments {
			cs = append(cs, tracker.Comment{ID: i + 1, Date: fmt.Sprintf("2026-11-%02dT10:00:00+01:00", 20+i), Text: text, Status: "open", Author: "agent-x"})
		}
		mustWrite(t, filepath.Join(dir, name+".md"), fmt.Sprintf("---\ntitle: %q\nstatus: \"done\"\n---\n\n%s\n\n%s", name, body, tracker.SerializeComments(cs)))
	}
	write("in-body", "TestFlaky fails", "nothing")
	write("in-both", "TestFlaky fails", "tests: TestFlaky red once")
	write("nowhere", "quiet", "quiet")
	if commentOnly > 0 {
		texts := make([]string, commentOnly)
		for i := range texts {
			texts[i] = fmt.Sprintf("tests: run %d\nTestFlaky red once, green on the re-run", i+1)
		}
		write("a-only-comment", "quiet", texts...)
	}
	return &tracker.Project{Name: "test", Slug: "test", IssueDir: dir}
}

func searchOut(t *testing.T, proj *tracker.Project, jsonOut bool, args ...string) string {
	t.Helper()
	ctx, stdout, _ := newTestContext(proj, jsonOut)
	if err := runSearch(ctx, args); err != nil {
		t.Fatal(err)
	}
	return stdout.String()
}

func TestSearchCommentsListsCommentOnlyIssuesLast(t *testing.T) {
	out := searchOut(t, searchProject(t, 5), false, "--comments", "testflaky")
	head := strings.Index(out, "== In comments only: 1 issue ==")
	if head < 0 || strings.Index(out, "in-body") > head || strings.Index(out, "in-both") > head || strings.Index(out, "a-only-comment") < head {
		t.Fatalf("comment-only issues should come after the others:\n%s", out)
	}
	if strings.Count(out, "in-both") != 1 || strings.Contains(out, "nowhere") {
		t.Errorf("an issue listed twice or without a match:\n%s", out)
	}
	for _, want := range []string{
		"#5 2026-11-24 agent-x: tests: run 5 TestFlaky red once, green on the re-run\n", "#3 ", "+2 more",
	} {
		assertContains(t, out, want)
	}
	if strings.Contains(out, "#2 ") {
		t.Errorf("more than %d comments listed:\n%s", searchHitsShown, out)
	}
}

func TestSearchHintsAtCommentOnlyIssues(t *testing.T) {
	with, without := searchOut(t, searchProject(t, 1), false, "TestFlaky"), searchOut(t, searchProject(t, 0), false, "TestFlaky")
	if want := without + "1 more issue matches only in a comment: issue-cli search --comments " + shell.Quote("TestFlaky") + "\n"; with != want {
		t.Errorf("plain search should be its rows and one hint line:\n%s\nwant\n%s", with, want)
	}
	out := searchOut(t, searchProject(t, 1), false, "green on the re-run")
	assertContains(t, out, "No issues matching")
	assertContains(t, out, "issue-cli search --comments 'green on the re-run'")
}

func TestSearchCommentsJSON(t *testing.T) {
	plain, none := searchOut(t, searchProject(t, 1), true, "TestFlaky"), searchOut(t, searchProject(t, 0), true, "TestFlaky")
	var a, b []map[string]any
	if err := json.Unmarshal([]byte(plain), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(none), &b); err != nil {
		t.Fatal(err)
	}
	if len(a) != 2 || len(b) != 2 || strings.Contains(plain, "comment_hits") {
		t.Errorf("--json without --comments changed:\n%s", plain)
	}
	var rows []struct {
		Slug string
		Hits []commentHit `json:"comment_hits"`
	}
	if err := json.Unmarshal([]byte(searchOut(t, searchProject(t, 5), true, "--comments", "TestFlaky")), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[2].Slug != "a-only-comment" || len(rows[2].Hits) != 5 || rows[2].Hits[0].ID != 5 || rows[0].Hits != nil {
		t.Errorf("--comments --json rows = %+v", rows)
	}
}

// A systems: overlay replaces a status prompt, so every system is checked.
func TestTestingPromptSendsARedOnceTestToSearchComments(t *testing.T) {
	wf := engineWorkflow(t)
	for _, sys := range []string{"", "API", "UI", "CLI", "Workflow", "Factory"} {
		w := wf
		if sys != "" {
			w = wf.ForSystem(sys)
		}
		if p := w.StatusPrompt("testing"); !strings.Contains(p, "red once and green on the re-run") || !strings.Contains(p, "issue-cli search --comments <TestName>") {
			t.Errorf("testing prompt (system %q) doesn't name search --comments:\n%s", sys, p)
		}
	}
}
