package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

const closedBugTitle = "Retrospective lands on the wrong issue"

// closedBugFixture is an engine checkout (the issues folder's parent) with a
// cli-bug reported, fixed on main by a commit with its Refs: line, and
// closed. before is a build cut before the fix, after one that holds it.
type closedBugFixture struct {
	*reportBugFixture
	closed        *tracker.Issue
	fix           string
	before, after string
}

func newClosedBugFixture(t *testing.T) *closedBugFixture {
	t.Helper()
	f := &closedBugFixture{reportBugFixture: newReportBugFixture(t, "", engineEntry), before: "v0.1.0", after: "v0.2.0"}
	withVersion(t, f.before)
	gitAt(t, f.dir, "init", "-q", "-b", "main")
	f.commit(t, "cmd/issue-cli/retro.go", "package main\n", "feat: retro")
	gitAt(t, f.dir, "tag", f.before)
	f.run(t, false, closedBugTitle)
	f.closed = f.cliBugs(t)[0]
	f.fix = f.commit(t, "cmd/issue-cli/retro.go", "package main\n\n// fixed\n", "fix(cli): the right issue\n\nRefs: "+f.closed.Slug+"\n\nCo-Authored-By: t <t@t>")
	gitAt(t, f.dir, "tag", f.after)
	f.setStatus(t, f.closed, "done")
	return f
}

// commit writes one file and commits it alone, returning its short SHA.
func (f *closedBugFixture) commit(t *testing.T, file, text, msg string) string {
	t.Helper()
	path := filepath.Join(f.dir, file)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	gitAt(t, f.dir, "add", file)
	gitAt(t, f.dir, "commit", "-q", "-m", msg)
	return gitAt(t, f.dir, "rev-parse", "--short=7", "HEAD")
}

func (f *closedBugFixture) setStatus(t *testing.T, issue *tracker.Issue, status string) {
	t.Helper()
	if err := tracker.UpdateIssueFrontmatter(issue.FilePath, tracker.IssueUpdate{Status: &status}); err != nil {
		t.Fatal(err)
	}
}

// reportFrom reports the closed bug again from a build.
func (f *closedBugFixture) reportFrom(t *testing.T, build string) (map[string]any, string) {
	t.Helper()
	withVersion(t, build)
	out := f.run(t, true, closedBugTitle)
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	return got, out
}

func (f *closedBugFixture) wantAgain(t *testing.T, build string) {
	t.Helper()
	got, out := f.reportFrom(t, build)
	if got["result"] != "created" || got["fix"] != nil {
		t.Fatalf("a report from %s should file an (again) issue: %s", build, out)
	}
	again := tracker.FindIssue(f.cliBugs(t), got["slug"].(string))
	if again == nil || again.Title != closedBugTitle+" (again)" {
		t.Fatalf("again issue = %+v", again)
	}
	if comments, _ := tracker.LoadComments(f.closed.FilePath); len(comments) != 0 {
		t.Fatalf("the closed issue got comments: %+v", comments)
	}
}

func (f *closedBugFixture) wantComment(t *testing.T, build string, on *tracker.Issue) tracker.Comment {
	t.Helper()
	before := len(f.cliBugs(t))
	got, out := f.reportFrom(t, build)
	if got["result"] != "commented" || got["slug"] != on.Slug || got["matched"] != "fixed" {
		t.Fatalf("a report from %s should be a comment on %s: %s", build, on.Slug, out)
	}
	if n := len(f.cliBugs(t)); n != before {
		t.Fatalf("issues = %d, want %d: no (again) issue", n, before)
	}
	comments, _ := tracker.LoadComments(on.FilePath)
	if len(comments) == 0 {
		t.Fatalf("no comment on %s", on.Slug)
	}
	return comments[len(comments)-1]
}

func TestReportBugFromBuildWithoutTheFixCommentsOnTheClosedIssue(t *testing.T) {
	f := newClosedBugFixture(t)
	c := f.wantComment(t, f.before, f.closed)
	for _, want := range []string{"report: " + closedBugTitle, "kestrel:combat/heat-overflow", "- issue-cli: v0.1.0 ",
		"Fixed on main by `" + f.closed.Slug + "`", "v0.1.0 lacks:\n- " + f.fix + " fix(cli): the right issue"} {
		if !strings.Contains(c.Text, want) {
			t.Errorf("comment missing %q:\n%s", want, c.Text)
		}
	}
	issue := tracker.FindIssue(f.cliBugs(t), f.closed.Slug)
	if issue.Status != "done" || hasLabel(issue, "maybe-fixed") {
		t.Errorf("the closed issue changed: status %q labels %v", issue.Status, issue.Labels)
	}

	out := f.run(t, false, closedBugTitle)
	for _, want := range []string{"✓ Already fixed: added your report to closed cli-bug issue " + f.closed.Slug, "Your build v0.1.0 lacks its fix:\n  - " + f.fix + " fix(cli): the right issue", "go build -o ./issue-cli ./cmd/issue-cli"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}
}

func TestReportBugFromBuildWithTheFixFilesAgain(t *testing.T) {
	f := newClosedBugFixture(t)
	f.wantAgain(t, f.after)
}

func TestReportBugFromUnknownBuildFilesAgain(t *testing.T) {
	for _, build := range []string{"dev", "v9.9.9", ""} {
		t.Run("build "+build, func(t *testing.T) {
			f := newClosedBugFixture(t)
			f.wantAgain(t, build)
		})
	}
}

// A release branch carries the fix as a cherry-picked copy under another SHA.
func TestReportBugFromReleaseWithThePickedFixFilesAgain(t *testing.T) {
	f := newClosedBugFixture(t)
	gitAt(t, f.dir, "checkout", "-q", "-b", "release/v0.1", f.before)
	f.commit(t, "cmd/issue-cli/other.go", "package main\n", "chore: release only")
	gitAt(t, f.dir, "cherry-pick", "-x", f.fix)
	gitAt(t, f.dir, "tag", "v0.1.1")
	gitAt(t, f.dir, "checkout", "-q", "main")
	f.wantAgain(t, "v0.1.1")
}

// Commits that land after the fix and change nothing compiled in (docs,
// tests, the changelog) are not the fix: a build with the fix still files.
func TestReportBugLaterDocsCommitIsNotTheFix(t *testing.T) {
	f := newClosedBugFixture(t)
	refs := "\n\nRefs: " + f.closed.Slug
	f.commit(t, "docs/retro.md", "x\n", "docs: retro"+refs)
	f.commit(t, "cmd/issue-cli/retro_test.go", "package main\n", "test: retro"+refs)
	f.commit(t, "cmd/issue-cli/CHANGELOG.md", "x\n", "docs(changelog): retro"+refs)
	f.wantAgain(t, f.after)
}

// Closed with no commit on main (a won't-do, or an unlanded branch): no fix
// to compare with.
func TestReportBugClosedWithoutALandedFixFilesAgain(t *testing.T) {
	f := newClosedBugFixture(t)
	gitAt(t, f.dir, "branch", "work/"+f.closed.Slug)
	gitAt(t, f.dir, "reset", "-q", "--hard", f.before)
	f.wantAgain(t, f.before)
}

// The real (again) issues: the closed match is parked as a duplicate and the
// fix is on the issue it duplicates.
func TestReportBugFollowsADuplicateToItsFix(t *testing.T) {
	for _, key := range []string{"duplicate_of", "fixed_by"} {
		t.Run(key, func(t *testing.T) {
			f := newClosedBugFixture(t)
			dup := f.parkAs(t, "parked", key, f.closed.Slug)
			got := f.wantComment(t, f.before, dup)
			if !strings.Contains(got.Text, "Fixed on main by `"+f.closed.Slug+"`") {
				t.Errorf("comment does not name the fixing issue:\n%s", got.Text)
			}
		})
	}
}

// An open target's commits are not a fix yet, and a loop of links ends.
func TestReportBugDuplicateWithoutAClosedFixFilesAgain(t *testing.T) {
	t.Run("open target", func(t *testing.T) {
		f := newClosedBugFixture(t)
		f.parkAs(t, "parked", "duplicate_of", f.closed.Slug)
		f.setStatus(t, f.closed, "testing")
		if got, out := f.reportFrom(t, f.before); got["result"] != "created" {
			t.Fatalf("want an (again) issue: %s", out)
		}
	})
	t.Run("loop", func(t *testing.T) {
		f := newClosedBugFixture(t)
		dup := f.parkAs(t, "parked", "duplicate_of", f.closed.Slug)
		if err := tracker.SetFrontmatterField(f.closed.FilePath, "duplicate_of", dup.Slug, false); err != nil {
			t.Fatal(err)
		}
		gitAt(t, f.dir, "reset", "-q", "--hard", f.before)
		if got, out := f.reportFrom(t, f.before); got["result"] != "created" {
			t.Fatalf("want an (again) issue: %s", out)
		}
	})
}

// A closed "(again)" is a closing issue too: a build with the first fix and
// without the second comments on the "(again)".
func TestReportBugFromBuildBetweenTwoFixesCommentsOnTheAgain(t *testing.T) {
	f := newClosedBugFixture(t)
	f.wantAgain(t, f.after)
	var again *tracker.Issue
	for _, is := range f.cliBugs(t) {
		if is.Slug != f.closed.Slug {
			again = is
		}
	}
	f.commit(t, "cmd/issue-cli/retro.go", "package main\n\n// fixed twice\n", "fix(cli): really\n\nRefs: "+again.Slug)
	f.setStatus(t, again, "done")
	f.wantComment(t, f.after, again)
}

// parkAs makes f.closed's title belong to a second, closed cli-bug that
// links to f.closed by key, and gives f.closed another title.
func (f *closedBugFixture) parkAs(t *testing.T, status, key, target string) *tracker.Issue {
	t.Helper()
	other := "The whole retrospective goes astray"
	// Pinned: the slug follows the title otherwise, away from the Refs: line.
	pin := tracker.BaseSlug(f.closed)
	if err := tracker.UpdateIssueFrontmatter(f.closed.FilePath, tracker.IssueUpdate{Title: &other, Slug: &pin}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(filepath.Dir(f.closed.FilePath), "parked-copy.md")
	text := "---\ntitle: \"" + closedBugTitle + "\"\nslug: \"parked-copy\"\nstatus: \"" + status + "\"\nsystem: \"CLI\"\ntype: \"bugfix\"\nlabels:\n  - \"cli-bug\"\n" + key + ": \"" + target + "\"\n---\nbody\n"
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, is := range f.cliBugs(t) {
		if is.FilePath == path {
			return is
		}
	}
	t.Fatal("parked copy not loaded")
	return nil
}
