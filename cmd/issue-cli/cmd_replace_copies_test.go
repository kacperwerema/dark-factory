package main

import (
	"os"
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// The report's walk: a block that opens with its heading twice is written
// once, and an issue that already has two copies is put right with replace
// --drop-copies
// (cli/append-without-section-of-a-body-that-starts-with-clarify-on-an-issue).
func TestReplaceDropCopiesPutsADoubledSectionRight(t *testing.T) {
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	ctx, _, stderr := newTestContext(proj, false)
	if err := runAppend(ctx, []string{slug, "--body", "## Clarify\n## Clarify\n\n### Q1. x"}); err != nil {
		t.Fatalf("append: %v", err)
	}
	body := issueBody(t, issuePath)
	if n := strings.Count(body, "\n## Clarify\n"); n != 1 {
		t.Fatalf("%d ## Clarify headings in\n%s", n, body)
	}
	if strings.Contains(stderr.String(), "warning:") {
		t.Errorf("unexpected warning: %s", stderr.String())
	}

	// An issue from before the fix.
	if err := os.WriteFile(issuePath, []byte(readFile(t, issuePath)+"\n## Clarify\n\n- [ ] left over\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, _, _ = newTestContext(proj, false)
	err := runReplace(ctx, []string{slug, "--section", "Clarify", "--body", "### Q1. y"})
	if err == nil || !strings.Contains(err.Error(), "--drop-copies") {
		t.Fatalf("replace on two copies: %v, want a refusal naming --drop-copies", err)
	}
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runReplace(ctx, []string{slug, "--section", "Clarify", "--drop-copies"}); err != nil {
		t.Fatalf("replace --drop-copies: %v", err)
	}
	body = issueBody(t, issuePath)
	if n := strings.Count(body, "\n## Clarify\n"); n != 1 || !strings.Contains(body, "### Q1. x") || strings.Contains(body, "left over") {
		t.Fatalf("%d ## Clarify headings in\n%s", n, body)
	}
	assertContains(t, stdout.String(), "dropped: ## Clarify (line ")
	// The box that went with the copy is named, as a replace names it.
	assertContains(t, stdout.String(), "left over")

	ctx, _, _ = newTestContext(proj, false)
	if err := runReplace(ctx, []string{slug, "--section", "Clarify", "--drop-copies"}); err == nil || !strings.Contains(err.Error(), "no second copy") {
		t.Fatalf("second --drop-copies: %v", err)
	}
}

func TestReplaceDropCopiesTakesANewBodyAndNoOneLineFlags(t *testing.T) {
	proj, slug, issuePath := makeSimpleProject(t, "in progress")
	if err := os.WriteFile(issuePath, []byte(readFile(t, issuePath)+"\n## Clarify\n## Clarify\n\nold\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, extra := range [][]string{{"--line", "1", "--body", "x"}, {"--match", "o", "--body", "x"}, {"--force"}, {"--body", ""}} {
		ctx, _, _ := newTestContext(proj, false)
		before := readFile(t, issuePath)
		if err := runReplace(ctx, append([]string{slug, "--section", "Clarify", "--drop-copies"}, extra...)); err == nil {
			t.Errorf("--drop-copies %v was not refused", extra)
		}
		if readFile(t, issuePath) != before {
			t.Errorf("--drop-copies %v wrote the issue", extra)
		}
	}
	ctx, _, _ := newTestContext(proj, false)
	if err := runReplace(ctx, []string{slug, "--section", "Clarify", "--drop-copies", "--body", "new"}); err != nil {
		t.Fatal(err)
	}
	body := issueBody(t, issuePath)
	if text, _ := tracker.SectionText(body, "Clarify"); text != "new" || strings.Count(body, "## Clarify") != 1 {
		t.Fatalf("Clarify = %q in\n%s", text, body)
	}
}
