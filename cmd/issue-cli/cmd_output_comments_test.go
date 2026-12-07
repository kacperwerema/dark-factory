package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kacperwerema/dark-factory/internal/outputs"
	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// AC5: agents read the owner's comments, answer them and add the version
// that answers them, all through issue-cli.
func TestOutputCommentsReplyRevise(t *testing.T) {
	asLead(t)
	proj := outputsProject(t)
	v1 := filepath.Join(t.TempDir(), "brand.md")
	mustWrite(t, v1, "# Brand\n\n## Lines\n\nB. A dark factory with one light on: yours.\n\nC. Run the company.\n")
	o := addOutput(t, proj, "--issue", "seo-pass", "--title", "Brand", "--kind", "report", "--file", v1)
	id := shortID(o.ID)
	run := func(args ...string) (string, error) {
		ctx, out := goalsCtx(t, proj, false)
		err := runOutput(ctx, args)
		return out.String(), err
	}

	s, err := run("comments", id)
	if err != nil {
		t.Fatal(err)
	}
	assertAll(t, s, "0 open, 0 resolved", "No comments yet. The owner comments on the reader page: ", "/p/acme/shelf/read/"+o.ID)

	now := time.Now()
	whole, _ := outputs.AddComment(proj, o.ID, outputs.Anchor{}, "Lead with what I settle.", tracker.OwnerAuthor, 1, now)
	gone, _ := outputs.AddComment(proj, o.ID, outputs.Anchor{Heading: "lines", HeadingText: "Lines", Quote: "Run the company."}, "Drop C.", tracker.OwnerAuthor, 1, now)
	kept, _ := outputs.AddComment(proj, o.ID, outputs.Anchor{Heading: "lines", HeadingText: "Lines", Quote: "one light on: yours."}, "B is the one.", tracker.OwnerAuthor, 1, now)
	if _, err := outputs.Resolve(proj, o.ID, whole.ID, tracker.OwnerAuthor, false, now); err != nil {
		t.Fatal(err)
	}

	s, _ = run("show", id)
	assertAll(t, s, "Comments: 2 open, 1 resolved · issue-cli output comments "+id)
	s, _ = run("comments", id)
	assertAll(t, s, "== Comments on "+id+" v1: Brand · 2 open, 1 resolved ==",
		gone.ID+" [open] v1 · under Lines", "  > Run the company.", "  owner, ", ": Drop C.",
		"issue-cli output reply "+id+" <thread>", "issue-cli output revise "+id+" --file")
	if strings.Contains(s, whole.ID) {
		t.Error("resolved thread listed without --all")
	}
	s, _ = run("comments", id, "--all")
	assertAll(t, s, whole.ID+" [resolved] v1 · whole document")

	// The worker answers and revises: the passage it dropped falls back to
	// its heading; the kept one stays.
	t.Setenv("ISSUE_VIEWER_LEAD_SCOPE", "")
	t.Setenv("ISSUE_VIEWER_ISSUE_SLUG", "seo-pass")
	s, err = run("reply", id, gone.ID, "--text", "v2 drops C.")
	if err != nil {
		t.Fatal(err)
	}
	assertAll(t, s, "✓ Replied on "+gone.ID, "as "+tracker.AgentSessionName("seo-pass"), "#thread-"+gone.ID)
	if _, err := run("reply", id, "c-zzzz", "--text", "x"); err == nil || !strings.Contains(err.Error(), "no thread") {
		t.Errorf("unknown thread: %v", err)
	}
	v2 := filepath.Join(t.TempDir(), "brand.md")
	mustWrite(t, v2, "# Brand\n\n## Lines\n\nB. A dark factory with one light on: yours.\n")
	s, err = run("revise", id, "--file", v2, "--note", "drops C")
	if err != nil {
		t.Fatal(err)
	}
	assertAll(t, s, "✓ "+id+" is at v2, back in review: Brand", " v2 [review] report · Brand", "💬 2 open", "?view=changes")
	s, _ = run("comments", id)
	assertAll(t, s, kept.ID+" [open] v1 · under Lines\n", gone.ID+" [open] v1 · under Lines; the passage is not in v2", "seo-pass")
	if _, err := run("revise", id); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Errorf("revise without --file: %v", err)
	}
}

// output revise --append-section makes a version from the new section alone,
// from --body, a file or stdin.
func TestOutputReviseAppendSection(t *testing.T) {
	asLead(t)
	proj := outputsProject(t)
	src := filepath.Join(t.TempDir(), "report.md")
	mustWrite(t, src, "# Report\n\ntext\n")
	o := addOutput(t, proj, "--issue", "seo-pass", "--title", "Report", "--kind", "report", "--file", src)
	id := shortID(o.ID)
	run := func(stdin string, args ...string) (string, error) {
		ctx, out := goalsCtx(t, proj, false)
		ctx.Stdin = strings.NewReader(stdin)
		err := runOutput(ctx, append([]string{"revise", id}, args...))
		return out.String(), err
	}

	s, err := run("", "--append-section", "Follow-ups", "--body", `- one\n- two`, "--note", "adds follow-ups")
	if err != nil {
		t.Fatal(err)
	}
	assertAll(t, s, "✓ "+id+" is at v2, back in review: Report", "?view=changes")
	if _, err := run("uses `x` (raw \\n)\n", "--append-section", "Notes", "--body-file", "-"); err != nil {
		t.Fatal(err)
	}
	ctx, out := goalsCtx(t, proj, false)
	if err := runOutput(ctx, []string{"show", id, "--text"}); err != nil {
		t.Fatal(err)
	}
	assertContains(t, out.String(), "# Report\n\ntext\n\n## Follow-ups\n\n- one\n- two\n\n## Notes\n\nuses `x` (raw \\n)\n")

	if _, err := run("", "--append-section", "notes", "--body", "x"); err == nil || !strings.Contains(err.Error(), "already has the heading") {
		t.Errorf("existing heading: %v", err)
	}
	for _, args := range [][]string{
		{"--append-section", "New"},
		{"--append-section", "New", "--body", "x", "--file", src},
		{"--body", "x"},
		{"--file", src, "--body", "x"},
	} {
		if _, err := run("", args...); err == nil || !strings.Contains(err.Error(), "--append-section \"<heading>\"") {
			t.Errorf("%v: %v, want the usage", args, err)
		}
	}
	if _, err := run("", "--append-section", "New", "--body", "x", "--body-file", "-"); err == nil || !strings.Contains(err.Error(), "together with --body-file") {
		t.Errorf("--body with --body-file: %v", err)
	}
}

func assertAll(t *testing.T, s string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		assertContains(t, s, w)
	}
}

// output revise takes a --path output, by --append-section as a project
// lead ran it (2026-11-26) and by --file: the path's file is kept as v1 and
// the output names where it came from.
func TestOutputRevisePathOutput(t *testing.T) {
	asLead(t)
	proj := outputsProject(t)
	o := addOutput(t, proj, "--issue", "seo-pass", "--title", "Report", "--kind", "report", "--path", "docs/report.md")
	id := shortID(o.ID)
	run := func(args ...string) (string, error) {
		ctx, out := goalsCtx(t, proj, false)
		err := runOutput(ctx, args)
		return out.String(), err
	}
	s, err := run("revise", id, "--append-section", "Follow-ups", "--body", "- one", "--note", "adds follow-ups")
	if err != nil {
		t.Fatal(err)
	}
	assertAll(t, s, "✓ "+id+" is at v2, back in review: Report", "(v1 from docs/report.md)", "?view=changes")
	v1, err := os.ReadFile(filepath.Join(proj.Root(), "docs", "report.md"))
	if err != nil {
		t.Fatal(err)
	}
	s, err = run("show", id, "--text")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s, string(v1)) || !strings.HasSuffix(s, "## Follow-ups\n\n- one\n") {
		t.Errorf("v2 = %q, want the path's file then the section", s)
	}
	v3 := filepath.Join(t.TempDir(), "report.md")
	mustWrite(t, v3, "# Report v3\n")
	if s, err = run("revise", id, "--file", v3); err != nil {
		t.Fatal(err)
	}
	assertAll(t, s, "✓ "+id+" is at v3")
}

// output revise --keep-approval --quote keeps an approved output approved, so
// publish works without a second approval; a plain revise of an approved
// output says it dropped the approval and how to keep it (reported
// 2026-12-05 from another project).
func TestOutputReviseKeepApproval(t *testing.T) {
	asLead(t)
	proj := outputsProject(t)
	src := filepath.Join(t.TempDir(), "post.md")
	mustWrite(t, src, "# Post\n\nv1\n")
	o := addOutput(t, proj, "--issue", "seo-pass", "--title", "Post", "--kind", "report", "--file", src)
	id := shortID(o.ID)
	run := func(args ...string) (string, error) {
		ctx, out := goalsCtx(t, proj, false)
		err := runOutput(ctx, append([]string{"revise", id}, args...))
		return out.String(), err
	}
	if _, err := outputs.Review(proj, o.ID, outputs.StateApproved, "ok", "on the shelf", tracker.OwnerAuthor, time.Now()); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, src, "# Post\n\nv2\n")
	if _, err := run("--file", src, "--quote", "x"); err == nil || !strings.Contains(err.Error(), "--quote goes with --keep-approval") {
		t.Errorf("--quote alone: %v", err)
	}
	if _, err := run("--file", src, "--keep-approval"); err == nil || !strings.Contains(err.Error(), "needs --quote") {
		t.Errorf("--keep-approval alone: %v", err)
	}
	s, err := run("--file", src, "--keep-approval", "--quote", "match main, then publish")
	if err != nil {
		t.Fatal(err)
	}
	assertAll(t, s, "✓ "+id+" is at v2, still approved (approval kept", " v2 [approved] report · Post")
	s, err = run("--append-section", "Sources", "--body", "- one", "--keep-approval", "--quote", "add the sources")
	if err != nil {
		t.Fatal(err)
	}
	assertAll(t, s, "is at v3, still approved")
	s, err = run("--append-section", "More", "--body", "- two")
	if err != nil {
		t.Fatal(err)
	}
	assertAll(t, s, "is at v4, back in review", "⚠ It was approved: this revise dropped the approval", "--keep-approval --quote")
	if _, err := run("--append-section", "Again", "--body", "x", "--keep-approval", "--quote", "y"); err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Errorf("keep on an output in review: %v", err)
	}
}
