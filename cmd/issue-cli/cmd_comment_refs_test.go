package main

import (
	"os"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// withDecisions gives the sample issue D-1…D-4 under ## Decisions.
func withDecisions(t *testing.T, issuePath string) {
	t.Helper()
	body := readFile(t, issuePath) + "\n\n## Decisions\n" +
		"- **D-1** · 2026-11-01 · chat: One.\n" +
		"- **D-2** · 2026-11-01 · chat: Two.\n" +
		"- **D-3** · 2026-11-01 · chat: Three.\n" +
		"- **D-4** · 2026-11-02 · chat: Four.\n"
	if err := os.WriteFile(issuePath, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// AC1: the comment is written as given and exits 0; a warning names the
// missing D-n, the D-ids the issue has and the --amend fix.
func TestCommentWarnsOnMissingDecisionRef(t *testing.T) {
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	withDecisions(t, issuePath)

	ctx, stdout, _ := newTestContext(proj, false)
	if err := runComment(ctx, []string{slug, "--text", "progress: followed D-5"}); err != nil {
		t.Fatalf("comment refused: %v", err)
	}
	out := stdout.String()
	assertContains(t, out, "✓ Comment added to "+slug)
	assertContains(t, out, "warning: this comment cites D-5, but ## Decisions of "+slug+" has no D-5 (it has D-1…D-4); correct it: issue-cli comment "+slug+" --amend")
	assertContains(t, out, "--amend --text \"…\" (another issue's decision: name it, <issue>#D-5)")
	comments, _ := tracker.LoadComments(issuePath)
	if len(comments) != 1 || comments[0].Text != "progress: followed D-5" {
		t.Fatalf("comment not written as given: %+v", comments)
	}

	ctx, stdout, _ = newTestContext(proj, false)
	if err := runComment(ctx, []string{slug, "--text", "progress: followed D-4 and D-1"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout.String(), "warning:") {
		t.Errorf("existing refs warned:\n%s", stdout.String())
	}
}

// Another issue's decision, named once as <issue>#D-n or with its slug
// shortened by an ellipsis, warns nowhere in the comment.
func TestCommentCitingAnotherIssuesDecisionDoesNotWarn(t *testing.T) {
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	withDecisions(t, issuePath)
	other := strings.TrimSuffix(issuePath, ".md") + "-brand-foundation-geo.md"
	if err := os.WriteFile(other, []byte("---\ntitle: brand-foundation-geo\nstatus: \"in progress\"\nsystem: CLI\n---\n## Decisions\n- **D-1** · 2026-11-01 · chat: A.\n- **D-32** · 2026-11-01 · chat: B.\n- **D-40** · 2026-11-01 · chat: C.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	otherSlug := "cli/brand-foundation-geo"
	for _, text := range []string{
		"lead: ship day (" + otherSlug + "#D-40). Release day 7.12 (D-40: 1 post/day)",
		"handoff: owner's ask (cli/brand…#D-32): no stamp",
	} {
		ctx, stdout, _ := newTestContext(proj, false)
		if err := runComment(ctx, []string{slug, "--text", text}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(stdout.String(), "warning:") {
			t.Errorf("%q warned:\n%s", text, stdout.String())
		}
	}
}

// AC2: --amend and comment edit warn the same way on the corrected text.
func TestCommentEditWarnsOnMissingDecisionRef(t *testing.T) {
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	withDecisions(t, issuePath)
	if err := tracker.AddCommentBy(issuePath, 0, "progress: per D-4", "cli", "agent-calc-other"); err != nil {
		t.Fatal(err)
	}
	asWorker(t) // agent-calc-other

	for _, args := range [][]string{
		{slug, "--amend", "--text", "progress: per D-5"},
		{"edit", slug, "last", "--text", "progress: per D-6"},
	} {
		ctx, stdout, _ := newTestContext(proj, false)
		if err := runComment(ctx, args); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		want := "D-5"
		if args[0] == "edit" {
			want = "D-6"
		}
		assertContains(t, stdout.String(), "edited by agent-calc-other")
		assertContains(t, stdout.String(), "warning: this comment cites "+want+", but ## Decisions of "+slug+" has no "+want)
	}
}
