package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// makeReportAtHumanTesting builds a report-shaped project: one issue at
// human-testing whose move to done needs the human's approval, already
// stamped in its frontmatter (the viewer's button with no words leaves
// human_approval and no comment).
func makeReportAtHumanTesting(t *testing.T, comments string) (*tracker.Project, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "issues", "Factory")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	wf := `statuses:
  - name: "in progress"
  - name: "human-testing"
  - name: "done"
transitions:
  - from: "in progress"
    to: "human-testing"
  - from: "human-testing"
    to: "done"
    actions:
      - type: "require_human_approval"
        status: "done"
`
	if err := os.WriteFile(filepath.Join(root, "workflow.yaml"), []byte(wf), 0644); err != nil {
		t.Fatal(err)
	}
	body := "---\ntitle: \"Report\"\nstatus: \"human-testing\"\nsystem: \"Factory\"\ntype: \"report\"\nhuman_approval: \"done\"\n---\n\nA report.\n" + comments
	if err := os.WriteFile(filepath.Join(dir, "report.md"), []byte(body), 0644); err != nil {
		t.Fatal(err)
	}
	return &tracker.Project{Slug: "proj", Name: "Proj", IssueDir: filepath.Join(root, "issues"), WorkDir: root, WorkflowFile: filepath.Join(root, "workflow.yaml")}, "factory/report"
}

func approvalComments(t *testing.T, proj *tracker.Project, slug string) []tracker.Comment {
	t.Helper()
	issue := loadLeadIssue(t, proj, slug)
	if issue.Status != "done" {
		t.Fatalf("status = %q, want done", issue.Status)
	}
	comments, err := tracker.LoadComments(issue.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	var out []tracker.Comment
	for _, c := range comments {
		if _, ok := tracker.ParseApprovalComment(c.Text); ok {
			out = append(out, c)
		}
	}
	return out
}

// A report closed from human-testing on an approval stamped with no words
// leaves an approval: comment naming who passed the gate; one already there
// is not written twice. Both done and transition --to done do it.
func TestDoneFromHumanTestingWritesAnApprovalComment(t *testing.T) {
	t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "")
	t.Setenv("ISSUE_VIEWER_LEAD_SCOPE", "project")
	moves := map[string]func(ctx *Context, slug string) error{
		"done":       func(ctx *Context, slug string) error { return runDone(ctx, []string{slug}) },
		"transition": func(ctx *Context, slug string) error { return runTransition(ctx, []string{slug, "--to", "done"}) },
	}
	for name, move := range moves {
		t.Run(name+"/none yet", func(t *testing.T) {
			proj, slug := makeReportAtHumanTesting(t, "")
			ctx, _, _ := newTestContext(proj, false)
			if err := move(ctx, slug); err != nil {
				t.Fatal(err)
			}
			got := approvalComments(t, proj, slug)
			if len(got) != 1 {
				t.Fatalf("approval comments = %d, want 1: %+v", len(got), got)
			}
			c := got[0]
			if c.Author != "lead-proj" || !strings.HasSuffix(c.Text, " — recorded by lead-proj") {
				t.Errorf("comment doesn't name its author: author %q, text %q", c.Author, c.Text)
			}
			a, _ := tracker.ParseApprovalComment(c.Text)
			if !a.Approves("done") || len(a.Statuses) != 1 || a.How != "no words saved · from human-testing" || a.Words != "" {
				t.Errorf("parsed = %+v, want no words, how naming human-testing, → done", a)
			}
		})
		t.Run(name+"/already there", func(t *testing.T) {
			existing := "\n<!-- issue-viewer-comments\n" +
				`{"id":1,"block":0,"date":"2026-11-21T08:00:00+01:00","text":"approval: \"read it, fine\" (viewer, 2026-11-21) → done","status":"open","source":"app","author":"owner"}` +
				"\n-->\n"
			proj, slug := makeReportAtHumanTesting(t, existing)
			ctx, _, _ := newTestContext(proj, false)
			if err := move(ctx, slug); err != nil {
				t.Fatal(err)
			}
			got := approvalComments(t, proj, slug)
			if len(got) != 1 || !strings.Contains(got[0].Text, `"read it, fine"`) {
				t.Fatalf("approval comments = %+v, want only the owner's", got)
			}
		})
	}
}

// Only the gate out of human-testing records its passer: an approval gate
// elsewhere is left as it was.
func TestRecordGatePasserSkipsOtherGates(t *testing.T) {
	proj, slug := makeReportAtHumanTesting(t, "")
	ctx, _, _ := newTestContext(proj, false)
	issue := loadLeadIssue(t, proj, slug)
	wf := proj.LoadWorkflowForIssue(issue)
	if err := recordGatePasser(ctx, wf, issue, "in progress", "human-testing"); err != nil {
		t.Fatal(err)
	}
	comments, _ := tracker.LoadComments(issue.FilePath)
	if len(comments) != 0 {
		t.Fatalf("comments = %+v, want none", comments)
	}
}
