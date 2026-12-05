package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/agentrun"
	"github.com/kacperwerema/dark-factory/internal/tracker"
	"github.com/kacperwerema/dark-factory/internal/yolo"
)

// setFrontmatter rewrites one line of an issue file's frontmatter.
func setFrontmatter(t *testing.T, path, old, repl string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	next := strings.Replace(string(raw), old, repl, 1)
	if next == string(raw) {
		t.Fatalf("%s has no %q:\n%s", path, old, raw)
	}
	if err := os.WriteFile(path, []byte(next), 0o644); err != nil {
		t.Fatal(err)
	}
}

// trialTickWorkflow is a report path with an approval after the work
// (testing → human-testing) before its adoption gate (human-testing → done).
const trialTickWorkflow = "statuses:\n  - name: \"idea\"\n  - name: \"in progress\"\n  - name: \"testing\"\n  - name: \"human-testing\"\n  - name: \"done\"\n" +
	"default_type: report\ntypes:\n  report:\n    path: [idea, in progress, testing, human-testing, done]\n" +
	"transitions:\n" +
	"  - from: \"testing\"\n    to: \"human-testing\"\n    actions:\n      - type: \"require_human_approval\"\n" +
	"  - from: \"human-testing\"\n    to: \"done\"\n    actions:\n      - type: \"require_human_approval\"\n"

// A trial filed with create ("Try: …") is labelled trial, and under YOLO
// waits for the owner only at the gate that adopts it: a worker's
// transition and the tick pass its earlier gates and neither passes that
// one (D-1 of
// workflow/a-trial-titled-try-waits-for-the-owner-at-its-adoption-gate-only-and-yolo-passes-the-gates-before-it).
// 2026-11-25: two trials whose question asked the owner to adopt them
// passed human-testing, one each way (646, 647).
func TestTrialWaitsOnlyAtItsAdoptionGate(t *testing.T) {
	t.Run("transition", func(t *testing.T) {
		proj := makeYOLOProject(t)
		t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "")
		ctx, out, _ := newTestContext(proj, false)
		if err := runCreate(ctx, []string{"--title", "Try: a shorter check", "--status", "in design"}); err != nil {
			t.Fatal(err)
		}
		assertContains(t, out.String(), "Labelled trial: a trial, by its title's \"Try:\"; YOLO passes its gates up to the one that adopts it")
		slug := "try-a-shorter-check"
		if got := strings.Join(loadLeadIssue(t, proj, slug).Labels, ","); got != "trial" {
			t.Fatalf("labels = %q, want trial", got)
		}
		t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", slug)
		now := time.Now()
		yoloOn(t, proj, now, time.Hour)
		for _, to := range []string{"backlog", "in progress", "human-testing"} {
			if _, _, err := runYOLOTransition(t, proj, now, slug, "--to", to); err != nil {
				t.Fatalf("YOLO held a trial's gate before its adoption (→ %s): %v", to, err)
			}
		}
		_, _, err := runYOLOTransition(t, proj, now, slug, "--to", "documentation")
		if err == nil || !strings.Contains(err.Error(), yolo.TrialNote) {
			t.Fatalf("YOLO passed a trial's adoption gate, or the refusal doesn't say to stop and ask: %v", err)
		}
		if got := loadLeadIssue(t, proj, slug).Status; got != "human-testing" {
			t.Fatalf("status = %q", got)
		}
	})
	t.Run("tick", func(t *testing.T) {
		proj, live := nightProject(t)
		stubNoStart(t)
		*live = nil
		if err := os.WriteFile(proj.WorkflowFile, []byte(trialTickWorkflow), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, f := range []struct{ title, status string }{
			{"Try: a shorter check", "testing"},
			{"Try: a longer check", "human-testing"},
			{"Retry a failed upload", "human-testing"},
		} {
			ctx, _, _ := newTestContext(proj, false)
			if err := runCreate(ctx, []string{"--title", f.title, "--type", "report"}); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(proj.IssueDir, tracker.Slugify(f.title)+".md")
			issues, _ := tracker.LoadIssues(proj.IssueDir)
			issue := tracker.FindIssue(issues, tracker.Slugify(f.title))
			setFrontmatter(t, path, `status: "`+issue.Status+`"`, "status: \""+f.status+"\"\nassignee: \"agent-x\"")
		}
		origHas := agentrun.HasSession
		agentrun.HasSession = func(string) bool { return false }
		t.Cleanup(func() { agentrun.HasSession = origHas })

		// One tick: one move each; the trial at human-testing stands where
		// the one from testing arrives.
		out, _ := watchTickNews(t, proj, time.Date(2026, 11, 21, 3, 0, 0, 0, time.Local))
		assertContains(t, out, "moved: try-a-shorter-check testing → human-testing (YOLO passed the gate")
		issues, _ := tracker.LoadIssues(proj.IssueDir)
		for slug, want := range map[string]string{"try-a-shorter-check": "human-testing", "try-a-longer-check": "human-testing", "retry-a-failed-upload": "done"} {
			if got := tracker.FindIssue(issues, slug).Status; got != want {
				t.Errorf("%s at %s, want %s\n%s", slug, got, want, out)
			}
		}
	})
}

// create --label and update --label set the owner's labels only, update
// keeps the others, and a title that only contains "try" is no trial.
func TestOwnerLabelsOnCreateAndUpdate(t *testing.T) {
	proj := makeYOLOProject(t)
	t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "")
	run := func(fn func(*Context, []string) error, args ...string) error {
		ctx, _, _ := newTestContext(proj, false)
		return fn(ctx, args)
	}
	for _, args := range [][]string{
		{"--title", "Retry a failed upload"},
		{"--title", "Sketch", "--label", "Design-First", "--label", "design-first"},
		{"--title", "try: lower case", "--label", "experiment"},
	} {
		if err := run(runCreate, append(args, "--status", "in design")...); err != nil {
			t.Fatal(err)
		}
	}
	if err := run(runCreate, "--title", "Routed", "--status", "in design", "--label", "mcp"); err == nil || !strings.Contains(err.Error(), "experiment, trial, design-first") {
		t.Fatalf("create took another label: %v", err)
	}
	for slug, want := range map[string]string{"retry-a-failed-upload": "", "sketch": "design-first", "try-lower-case": "experiment"} {
		if got := strings.Join(loadLeadIssue(t, proj, slug).Labels, ","); got != want {
			t.Errorf("%s labels = %q, want %q", slug, got, want)
		}
	}
	for range 2 {
		if err := run(runUpdate, "sketch", "--label", "experiment"); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(loadLeadIssue(t, proj, "sketch").Labels, ","); got != "design-first,experiment" {
		t.Errorf("after update: %q", got)
	}
	if err := run(runUpdate, "sketch", "--label", "mcp"); err == nil {
		t.Error("update took another label")
	}
}
