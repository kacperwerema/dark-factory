package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// briefGateProject is a project whose workflow.yaml is the bundled
// template name, with the brand and ICP files the marketing gate reads and
// one issue at brief whose body is body.
func briefGateProject(t *testing.T, name, body string) *tracker.Project {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("templates", "workflow", name+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for rel, content := range map[string]string{
		"workflow.yaml":                  string(raw),
		"departments/marketing/brand.md": "# Brand\n",
		"departments/marketing/icp.md":   "# ICP\n",
		"issues/piece.md":                "---\ntitle: \"Piece\"\nstatus: \"brief\"\ndepartment: \"marketing\"\n---\n\n" + body,
	} {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ISSUE_VIEWER_LEAD_SCOPE", "")
	t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "piece")
	return &tracker.Project{Slug: "proj", Name: "Proj", IssueDir: filepath.Join(root, "issues"), WorkDir: root, WorkflowFile: filepath.Join(root, "workflow.yaml")}
}

func briefTransition(t *testing.T, proj *tracker.Project, to string) (string, error) {
	t.Helper()
	ctx, out, errOut := newTestContext(proj, false)
	err := runTransition(ctx, []string{"piece", "--to", to})
	return out.String() + errOut.String(), err
}

// The brief → draft move needs a written ## Brief, so the Brief boxes merge
// into it rather than arriving as a second, empty ## Brief; and the boxes
// are gated before owner review.
func TestBriefBoxesMergeIntoTheWrittenBriefAndAreGated(t *testing.T) {
	for _, name := range []string{"content", "marketing"} {
		t.Run(name, func(t *testing.T) {
			// No ## Brief yet: the move is refused, and no empty one is added.
			proj := briefGateProject(t, name, "## Context\n\nA post about the autumn festival.\n")
			if out, err := briefTransition(t, proj, "draft"); err == nil {
				t.Fatalf("brief → draft passed without a written ## Brief:\n%s", out)
			} else if msg := out + err.Error(); !strings.Contains(msg, "append piece --section Brief") {
				t.Errorf("refusal names no way to write the brief:\n%s", msg)
			}
			issue := loadLeadIssue(t, proj, "piece")
			if issue.Status != "brief" || strings.Contains(issue.BodyRaw, "## Brief") {
				t.Fatalf("a refused move changed the issue: status %q, body:\n%s", issue.Status, issue.BodyRaw)
			}

			// The brief written under ## Brief: the move merges its boxes there.
			ctx, _, _ := newTestContext(proj, false)
			if err := runAppend(ctx, []string{"piece", "--section", "Brief", "--body", "For parents in Opole, on the site blog; done when it is live with two photos."}); err != nil {
				t.Fatal(err)
			}
			if out, err := briefTransition(t, proj, "draft"); err != nil {
				t.Fatalf("brief → draft refused with a written brief: %v\n%s", err, out)
			}
			issue = loadLeadIssue(t, proj, "piece")
			if n := strings.Count(issue.BodyRaw, "## Brief"); n != 1 {
				t.Fatalf("body has %d ## Brief headings, want 1:\n%s", n, issue.BodyRaw)
			}
			brief, _ := tracker.SectionText(issue.BodyRaw, "Brief")
			if !strings.Contains(brief, "For parents in Opole") || !strings.Contains(brief, "- [ ] Audience and channel stated") {
				t.Fatalf("## Brief lacks the text or the boxes:\n%s", brief)
			}

			// Draft boxes ticked, Brief boxes open: owner review refuses.
			ticked := strings.ReplaceAll(issue.BodyRaw, "- [ ] Full draft", "- [x] Full draft")
			ticked = strings.ReplaceAll(ticked, "- [ ] Facts", "- [x] Facts")
			ticked = strings.ReplaceAll(ticked, "- [ ] Page rules", "- [x] Page rules")
			if err := os.WriteFile(issue.FilePath, []byte(strings.Replace(string(mustRead(t, issue.FilePath)), issue.BodyRaw, ticked, 1)), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := briefTransition(t, proj, "owner review"); err == nil {
				t.Fatalf("draft → owner review passed with the Brief boxes open:\n%s", out)
			}
			all := strings.ReplaceAll(ticked, "- [ ] ", "- [x] ")
			if err := os.WriteFile(issue.FilePath, []byte(strings.Replace(string(mustRead(t, issue.FilePath)), ticked, all, 1)), 0o644); err != nil {
				t.Fatal(err)
			}
			if out, err := briefTransition(t, proj, "owner review"); err != nil {
				t.Fatalf("draft → owner review refused with every box ticked: %v\n%s", err, out)
			}
		})
	}
}
