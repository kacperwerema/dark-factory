package main

import (
	"strings"
	"testing"

	"github.com/kacperwerema/dark-factory/internal/tracker"
)

// prove --help shows a test title with spaces, quoted, both as a --test
// value and in a Proves: trailer: with only Go names (TestProveList) in the
// help, a worker with a node:test title concluded it can't be linked and
// fell back to --commit (fundacja-oko, 2026-12-05).
func TestProveHelpShowsAQuotedTitleWithSpaces(t *testing.T) {
	help := proveCommand.LongHelp
	for _, want := range []string{
		`issue-cli prove <slug> <AC-id> --test "<test title>"`,
		`Proves: AC2 "shows the count"`,
	} {
		if !strings.Contains(help, want) {
			t.Errorf("prove --help lacks %q", want)
		}
	}
}

// A node:test title with spaces and letters outside ASCII links through
// --test, is found in its test file, and --run runs it and ticks the box.
func TestProveTestTakesANodeTestTitleWithSpaces(t *testing.T) {
	const title = "poprawny YAML nie daje problemów"
	proj, issuePath, worktree := makeSuiteFixture(t, "true")
	commitInWorktree(t, worktree, map[string]string{
		"test/lint.test.mjs": "import { test } from 'node:test';\ntest('" + title + "', () => {});\n",
	}, "test: lint")
	ctx, stdout, _ := newTestContext(proj, false)
	if err := runProve(ctx, []string{"cli/sample", "AC1", "--test", title}); err != nil {
		t.Fatalf("prove --test %q: %v", title, err)
	}
	assertContains(t, stdout.String(), "✗ test "+title+" (prove) — no tests: report")
	stdout.Reset()
	if err := runProve(ctx, []string{"cli/sample", "AC1", "--test", title, "--run"}); err != nil {
		t.Fatalf("prove --test %q --run: %v\n%s", title, err, stdout.String())
	}
	assertContains(t, stdout.String(), "✓ "+title+" (test/lint.test.mjs)")
	assertContains(t, stdout.String(), "✓ test "+title+" (prove) — reported after the last change")
	comments, _ := tracker.LoadComments(issuePath)
	if len(comments) != 1 || !strings.Contains(comments[0].Text, title) {
		t.Errorf("comments = %+v, want one tests: comment naming %q", comments, title)
	}
}
