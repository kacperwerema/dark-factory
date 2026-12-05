package viewer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// Report o-20261129-20a1: an experiment waited 17 days on one question:
// comment while its Needs you row showed how long the issue had been in
// its status. A question row counts from the question, in days.
func TestNeedsYouRowShowsDaysOpenForAQuestion(t *testing.T) {
	now := time.Now()
	proj := setupStatusProject(t, now)
	stubAgentsGit(t)
	prev := unsentBugReports
	unsentBugReports = func() int { return 0 }
	t.Cleanup(func() { unsentBugReports = prev })

	path := filepath.Join(proj.IssueDir, "UI", "stale-ask.md")
	if err := os.WriteFile(path, []byte("---\ntitle: \"Stale ask\"\nstatus: \"in progress\"\n---\n\nBody.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The issue entered its status an hour ago; the question is 5 days old.
	stats := `{"transitions":[{"from":"x","to":"in progress","ts":"` + now.Add(-time.Hour).UTC().Format(time.RFC3339) + `","static_tokens":0,"dynamic_tokens":0,"actual_tokens":null}]}`
	if err := os.WriteFile(tracker.StatsSidecarPath(path), []byte(stats), 0o644); err != nil {
		t.Fatal(err)
	}
	asked := now.Add(-5*24*time.Hour - 2*time.Hour)
	if err := tracker.SaveComments(path, []tracker.Comment{{ID: 1, Date: asked.Format(time.RFC3339), Text: "question: keep the experiment running?", Status: "open", Source: "cli", Author: "agent-stale-ask"}}); err != nil {
		t.Fatal(err)
	}

	ts := newTestServer(t, []tracker.Project{proj})
	defer ts.Close()
	code, page := getBody(t, ts.URL+"/p/status/needs-you")
	if code != 200 {
		t.Fatalf("GET needs-you: %d\n%s", code, page)
	}
	i := strings.Index(page, "keep the experiment running?")
	if i < 0 {
		t.Fatalf("no question row for stale-ask:\n%s", page)
	}
	start := strings.LastIndex(page[:i], `class="wb-age"`)
	if start < 0 {
		t.Fatalf("the question row has no age")
	}
	if got := page[start : start+len(`class="wb-age">5 d<`)]; got != `class="wb-age">5 d<` {
		t.Errorf("question row age = %q, want 5 d (the question's age, not the status's 1h)", got)
	}

	// Under a day it keeps the hours; an undatable question keeps the
	// status's age.
	if got := questionAge(3 * time.Hour); got != "3h" {
		t.Errorf("questionAge(3h) = %q", got)
	}
	if got := questionAge(17*24*time.Hour + time.Hour); got != "17 d" {
		t.Errorf("questionAge(17d) = %q", got)
	}
	if err := tracker.SaveComments(path, []tracker.Comment{{ID: 1, Date: "soon", Text: "question: keep the experiment running?", Status: "open", Source: "cli"}}); err != nil {
		t.Fatal(err)
	}
	issues, err := tracker.LoadIssues(proj.IssueDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range needsYouRows(&proj, "", "", openOnly(&proj, issues), now) {
		if r.Kind == "question" && r.Slug == "ui/stale-ask" && r.Age != "1h" {
			t.Errorf("an undatable question's row age = %q, want the status's 1h", r.Age)
		}
	}
}
